//go:build windows

package tokenstore

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	defaultFileName = "agent-token.dpapi"
	enrollViaImport = true
	isWindows       = true
)

// entropy binds blobs to this purpose; it is not a secret.
var entropy = []byte("VenusGuard agent token v1")

// dpapiStore keeps a DPAPI-encrypted token. machine selects
// CRYPTPROTECT_LOCAL_MACHINE scope (any local account can decrypt, so the
// file ACL is the real protection); otherwise current-user scope.
type dpapiStore struct {
	path    string
	machine bool
}

func newUserStore(path string) Store    { return dpapiStore{path: path} }
func newMachineStore(path string) Store { return dpapiStore{path: path, machine: true} }

func (d dpapiStore) Path() string { return d.path }

func (d dpapiStore) Load() (string, error) {
	blob, e := readFile(d.path)
	if e != nil {
		return "", e
	}
	plain, e := unprotect(blob)
	if e != nil {
		return "", fmt.Errorf("decrypt token %s: %w", d.path, e)
	}
	t := string(plain)
	if validToken(t) != nil {
		return "", errors.New("stored token is invalid")
	}
	return t, nil
}

func (d dpapiStore) Save(token string) error {
	if e := validToken(token); e != nil {
		return e
	}
	var flags uint32 = windows.CRYPTPROTECT_UI_FORBIDDEN
	if d.machine {
		flags |= windows.CRYPTPROTECT_LOCAL_MACHINE
	}
	blob, e := protect([]byte(token), flags)
	if e != nil {
		return fmt.Errorf("encrypt token: %w", e)
	}
	return writeAtomic(d.path, blob)
}

func (d dpapiStore) Delete() error { return deleteFile(d.path) }

func blobOf(b []byte) *windows.DataBlob {
	if len(b) == 0 {
		return &windows.DataBlob{}
	}
	return &windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
}

func takeBlob(out *windows.DataBlob) []byte {
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	src := unsafe.Slice(out.Data, out.Size)
	dst := make([]byte, len(src))
	copy(dst, src)
	// Wipe the system-allocated plaintext/ciphertext copy before freeing.
	for i := range src {
		src[i] = 0
	}
	return dst
}

func protect(plain []byte, flags uint32) ([]byte, error) {
	var out windows.DataBlob
	if e := windows.CryptProtectData(blobOf(plain), nil, blobOf(entropy), 0, nil, flags, &out); e != nil {
		return nil, e
	}
	return takeBlob(&out), nil
}

func unprotect(blob []byte) ([]byte, error) {
	var out windows.DataBlob
	if e := windows.CryptUnprotectData(blobOf(blob), nil, blobOf(entropy), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); e != nil {
		return nil, e
	}
	return takeBlob(&out), nil
}
