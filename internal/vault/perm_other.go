//go:build !windows

package vault

import (
	"fmt"
	"os"
)

func isChmodUnsupported(error) bool { return false }

// checkKeyPermissions refuses key files readable by group or others.
func checkKeyPermissions(keyPath string) error {
	st, err := os.Stat(keyPath)
	if err != nil {
		return err
	}
	if st.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("vault: key file %s must not be accessible by group/others (mode %v)", keyPath, st.Mode().Perm())
	}
	return nil
}

// restrictFile is a no-op outside Windows: the file is created 0600.
func restrictFile(string) error { return nil }
