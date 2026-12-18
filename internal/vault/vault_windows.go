//go:build windows

package vault

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// dpapiSealer protects entries with the Windows Data Protection API in
// LOCAL-MACHINE scope, and every vault file write applies a protected DACL
// (SYSTEM and Administrators full control, the NT SERVICE\VenusGuardAgent
// account read, the writing account full control; see restrictFile).
//
// Why machine scope: the agent runs as the per-service virtual account, while
// credentials are entered by an administrator (`discover vault -set`). With
// current-user scope the service could not decrypt anything an administrator
// stored; a Windows end-to-end run showed every authenticated check reporting
// "Credential unavailable in vault". Machine scope lets any process that can
// READ the file decrypt it, so the file DACL is the access control: only
// SYSTEM, administrators and the agent service can read it. Local
// administrators can recover the credentials, as they could with user scope
// (they control the service account). A copy of the file is useless on
// another computer.
//
// The reference name is passed as optional entropy, binding each blob to its ref.
type dpapiSealer struct{}

const dpapiScheme = "dpapi-machine"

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
	err := windows.CryptProtectData(blobOf(plaintext), nil, blobOf(entropy), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN|windows.CRYPTPROTECT_LOCAL_MACHINE, &out)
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

// Open opens the platform default vault: a JSON file of DPAPI (local-machine)
// protected entries whose own DACL restricts reading (restrictFile).
func Open(path string) (Store, error) {
	return &fileStore{path: path, sealer: dpapiSealer{}}, nil
}

// DefaultScheme names the scheme Open uses on this platform.
const DefaultScheme = dpapiScheme
