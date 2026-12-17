package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// aesSealer seals entries with AES-256-GCM. The reference is used as additional
// authenticated data so blobs cannot be swapped between references.
//
// This scheme is for development and Linux hosts only: the key file is protected
// solely by file permissions (0600), so anyone who can read both the key file and
// the vault can decrypt it. Windows production installs use DPAPI.
type aesSealer struct{ aead cipher.AEAD }

const aesScheme = "aes-256-gcm"

func (aesSealer) scheme() string { return aesScheme }

func (s aesSealer) seal(ref string, plaintext []byte) ([]byte, error) {
	nonce := make([]byte, s.aead.NonceSize(), s.aead.NonceSize()+len(plaintext)+s.aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return s.aead.Seal(nonce, nonce, plaintext, []byte(ref)), nil
}

func (s aesSealer) open(ref string, blob []byte) ([]byte, error) {
	n := s.aead.NonceSize()
	if len(blob) < n+s.aead.Overhead() {
		return nil, ErrTampered
	}
	return s.aead.Open(nil, blob[:n], blob[n:], []byte(ref))
}

// OpenAES opens (or creates) an AES-256-GCM vault at path using a 32-byte key
// stored in keyPath. A missing key file is created with mode 0600. This is the
// default on non-Windows platforms and is intended for development and Linux
// hosts; it is not a substitute for an OS key store.
func OpenAES(path, keyPath string) (Store, error) {
	key, err := loadOrCreateKey(keyPath)
	if err != nil {
		return nil, err
	}
	defer Wipe(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &fileStore{path: path, sealer: aesSealer{aead: aead}}, nil
}

func loadOrCreateKey(keyPath string) ([]byte, error) {
	key, err := os.ReadFile(keyPath)
	if err == nil {
		if len(key) != 32 {
			Wipe(key)
			return nil, errors.New("vault: key file must contain exactly 32 bytes")
		}
		if err := checkKeyPermissions(keyPath); err != nil {
			Wipe(key)
			return nil, err
		}
		return key, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("vault: read key: %w", err)
	}
	key = make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	// O_EXCL: never overwrite a key that appeared concurrently.
	f, err := os.OpenFile(keyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		Wipe(key)
		return nil, fmt.Errorf("vault: create key: %w", err)
	}
	if _, err := f.Write(key); err != nil {
		f.Close()
		Wipe(key)
		return nil, fmt.Errorf("vault: write key: %w", err)
	}
	if err := f.Close(); err != nil {
		Wipe(key)
		return nil, err
	}
	return key, nil
}
