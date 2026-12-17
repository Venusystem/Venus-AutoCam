//go:build !windows

package tokenstore

import (
	"errors"
	"strings"
)

const (
	defaultFileName = "agent-token"
	enrollViaImport = false
	isWindows       = false
)

// fileStore keeps the token in a 0600 file. Development / non-Windows only.
type fileStore struct{ path string }

func newUserStore(path string) Store    { return fileStore{path} }
func newMachineStore(path string) Store { return fileStore{path} }

func (f fileStore) Path() string { return f.path }

func (f fileStore) Load() (string, error) {
	b, e := readFile(f.path)
	if e != nil {
		return "", e
	}
	t := strings.TrimSpace(string(b))
	if t == "" {
		return "", errors.New("stored token is empty")
	}
	return t, nil
}

func (f fileStore) Save(token string) error {
	if e := validToken(token); e != nil {
		return e
	}
	return writeAtomic(f.path, []byte(token))
}

func (f fileStore) Delete() error { return deleteFile(f.path) }
