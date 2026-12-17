// Package tokenstore persists the agent's cloud bearer token.
//
// On Windows the token is encrypted with DPAPI (CryptProtectData). The
// service's own token uses current-user scope: the service runs as its own
// virtual account (NT SERVICE\VenusGuardAgent), so only that account can
// decrypt it. Because enrollment is usually run by an administrator, not by
// the service account, `enroll` writes a machine-scope "import" blob that
// the service converts to a user-scope blob and deletes on first start.
//
// On other platforms the token is a plain file with mode 0600; this is for
// development and the Linux test environment only.
//
// Implementations must never log the token.
package tokenstore

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrNotFound means no token is stored at the path.
var ErrNotFound = errors.New("token not stored")

// Store loads and saves one token.
type Store interface {
	Load() (string, error)
	Save(token string) error
	Delete() error
	Path() string
}

// Set is the group of token files the agent uses.
type Set struct {
	// Main is the active token.
	Main Store
	// Pending holds a freshly rotated token until it is first accepted.
	Pending Store
	// Import is written by enrollment when the enrolling user may not be the
	// service account (Windows); the service moves it into Main.
	Import Store
}

// Open returns the token set rooted at path (main), path+".pending" and
// path+".import".
func Open(path string) Set {
	return Set{
		Main:    newUserStore(path),
		Pending: newUserStore(path + ".pending"),
		Import:  newMachineStore(path + ".import"),
	}
}

// EnrollmentStore returns where `enroll` should write a new token.
func (s Set) EnrollmentStore() Store {
	if enrollViaImport {
		return s.Import
	}
	return s.Main
}

// DefaultPath returns the default token path for a database path.
func DefaultPath(database string) string {
	return filepath.Join(filepath.Dir(database), defaultFileName)
}

// writeAtomic writes data to a temporary file in the same directory and
// renames it over path, so a crash never leaves a truncated token.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, e := os.CreateTemp(dir, ".token-*")
	if e != nil {
		return fmt.Errorf("create temp token file: %w", e)
	}
	tmp := f.Name()
	cleanup := func() { _ = os.Remove(tmp) }
	if e = f.Chmod(0o600); e != nil && !isWindows {
		f.Close()
		cleanup()
		return e
	}
	if _, e = f.Write(data); e != nil {
		f.Close()
		cleanup()
		return e
	}
	if e = f.Sync(); e != nil {
		f.Close()
		cleanup()
		return e
	}
	if e = f.Close(); e != nil {
		cleanup()
		return e
	}
	if e = os.Rename(tmp, path); e != nil {
		cleanup()
		return e
	}
	return nil
}

func readFile(path string) ([]byte, error) {
	b, e := os.ReadFile(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	return b, e
}

func deleteFile(path string) error {
	e := os.Remove(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	return e
}

func validToken(t string) error {
	if strings.TrimSpace(t) == "" {
		return errors.New("empty token")
	}
	if strings.ContainsAny(t, "\r\n") {
		return errors.New("token contains line breaks")
	}
	return nil
}
