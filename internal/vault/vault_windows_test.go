//go:build windows

package vault

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// The vault must be machine-scoped (readable by the agent service, not only by
// the administrator who stored it) and its file DACL must not inherit the
// ProgramData default that lets every local user read.
func TestWindowsVaultSchemeAndFileACL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vault.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Put("nvr", Credential{Username: "admin", Password: "pw"}); err != nil {
		t.Fatal(err)
	}
	if c, err := s.Get("nvr"); err != nil || c.Password != "pw" {
		t.Fatalf("round trip: %v", err)
	}
	raw, _ := os.ReadFile(path)
	var f struct{ Scheme string }
	if err := json.Unmarshal(raw, &f); err != nil || f.Scheme != "dpapi-machine" {
		t.Fatalf("scheme %q, err %v", f.Scheme, err)
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	sddl := sd.String()
	t.Log(sddl)
	if !strings.HasPrefix(sddl, "D:P") {
		t.Errorf("DACL must be protected (no inheritance): %s", sddl)
	}
	for _, broad := range []string{";;;BU)", ";;;WD)", ";;;AU)", ";;;IU)"} {
		if strings.Contains(sddl, broad) {
			t.Errorf("vault readable by a broad group %s: %s", broad, sddl)
		}
	}
	if !strings.Contains(sddl, ServiceAccountSID()+")") {
		t.Errorf("service account %s missing: %s", ServiceAccountSID(), sddl)
	}
}
