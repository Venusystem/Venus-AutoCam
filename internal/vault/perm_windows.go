//go:build windows

package vault

// isChmodUnsupported: on Windows os.Chmod only toggles the read-only bit, and
// access control comes from the directory ACL set by the installer.
func isChmodUnsupported(error) bool { return true }

// checkKeyPermissions is a no-op on Windows: the AES development vault relies on
// the directory ACL there. Production Windows installs use DPAPI (Open).
func checkKeyPermissions(string) error { return nil }
