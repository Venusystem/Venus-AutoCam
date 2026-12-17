//go:build windows

package vault

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// dpapiSealer protects entries with the Windows Data Protection API in
// CURRENT-USER scope (CRYPTPROTECT_LOCAL_MACHINE is deliberately not set).
//
// Why user scope: machine-scope blobs can be decrypted by any process on the
// host, including every local user. The Venus Guard agent runs as a dedicated
// service account, so user scope limits decryption to processes running as that
// account (and to SYSTEM/administrators who can impersonate it or read its
// profile's master keys — DPAPI is not a defence against local administrators).
//
// Operational consequences:
//   - Entries must be written by a process running AS THE SERVICE ACCOUNT;
//     entries written by an interactive administrator cannot be read by the
//     service. The installer/edge tooling must run the vault writer under that
//     account.
//   - The account's user profile must be loadable (the SCM loads it for services).
//   - Resetting the account's password administratively (not changing it) can
//     make existing blobs undecryptable; re-enter credentials after such a reset.
//
// The reference name is passed as optional entropy, binding each blob to its ref.
type dpapiSealer struct{}

const dpapiScheme = "dpapi-user"

func (dpapiSealer) scheme() string { return dpapiScheme }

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
	Wipe(src)
	return dst
}

func (dpapiSealer) seal(ref string, plaintext []byte) ([]byte, error) {
	if len(plaintext) == 0 {
		return nil, errors.New("vault: empty plaintext")
	}
	entropy := []byte(ref)
	var out windows.DataBlob
	err := windows.CryptProtectData(blobOf(plaintext), nil, blobOf(entropy), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	if err != nil {
		return nil, err
	}
	return takeBlob(&out), nil
}

func (dpapiSealer) open(ref string, blob []byte) ([]byte, error) {
	if len(blob) == 0 {
		return nil, ErrTampered
	}
	entropy := []byte(ref)
	var out windows.DataBlob
	err := windows.CryptUnprotectData(blobOf(blob), nil, blobOf(entropy), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	if err != nil {
		return nil, ErrTampered
	}
	return takeBlob(&out), nil
}

// Open opens the platform default vault: a JSON file of DPAPI (current-user)
// protected entries. The file should live in a directory ACL'd to the service
// account and administrators; the installer owns that ACL.
func Open(path string) (Store, error) {
	return &fileStore{path: path, sealer: dpapiSealer{}}, nil
}

// DefaultScheme names the scheme Open uses on this platform.
const DefaultScheme = dpapiScheme
