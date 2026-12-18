//go:build windows

package vault

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// isChmodUnsupported: on Windows os.Chmod only toggles the read-only bit, and
// access control comes from the directory ACL set by the installer.
func isChmodUnsupported(error) bool { return true }

// checkKeyPermissions is a no-op on Windows: the AES development vault relies on
// the directory ACL there. Production Windows installs use DPAPI (Open).
func checkKeyPermissions(string) error { return nil }

// restrictFile gives a vault file a protected DACL, independent of the
// directory it is in (the vault may be written before install-service sets
// the data directory ACL): SYSTEM and Administrators full control, the writing
// account full control, and the agent's service account read. Inheritance is
// blocked so a permissive parent (ProgramData grants Users read) cannot widen it.
func restrictFile(path string) error {
	tok := windows.GetCurrentProcessToken()
	u, err := tok.GetTokenUser()
	if err != nil {
		return fmt.Errorf("vault: current user: %w", err)
	}
	sddl := "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;" + u.User.Sid.String() + ")(A;;FR;;;" + ServiceAccountSID() + ")"
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return fmt.Errorf("vault: security descriptor: %w", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("vault: dacl: %w", err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		return fmt.Errorf("vault: set file ACL: %w", err)
	}
	return nil
}
