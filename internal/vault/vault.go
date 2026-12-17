// Package vault stores device credentials on the edge host.
//
// Credentials are referenced from configuration by name (model.Device.CredentialRef)
// and never appear in configuration files, events, logs or cloud traffic.
//
// Each entry is sealed individually and bound to its reference name, so a sealed
// blob copied to another reference fails to open. The file format is JSON:
//
//	{"version":1,"scheme":"dpapi-user"|"aes-256-gcm","entries":{"<ref>":"<base64 blob>"}}
//
// Platform defaults (see Open):
//   - Windows: DPAPI, current-user scope (vault_windows.go).
//   - Other platforms: AES-256-GCM with a local key file (development/Linux only).
package vault

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sync"
)

// ErrNotFound is returned when a reference has no stored credential.
var ErrNotFound = errors.New("vault: credential not found")

// ErrTampered is returned when a stored entry cannot be authenticated or decrypted.
var ErrTampered = errors.New("vault: entry failed integrity check")

// ErrInvalidRef is returned for reference names outside the allowed character set.
var ErrInvalidRef = errors.New("vault: invalid credential reference")

// Credential is a username/password pair for a device. Its String, GoString and
// MarshalJSON methods redact the content so it cannot leak through logging.
type Credential struct {
	Username string
	Password string
}

const redacted = "vault.Credential{<redacted>}"

// String redacts the credential for %v / %s / %+v formatting.
func (Credential) String() string { return redacted }

// GoString redacts the credential for %#v formatting.
func (Credential) GoString() string { return redacted }

// MarshalJSON refuses to serialise secrets accidentally.
func (Credential) MarshalJSON() ([]byte, error) { return json.Marshal(redacted) }

// Store is the credential vault interface used by the agent and tools.
type Store interface {
	Get(ref string) (Credential, error)
	Put(ref string, c Credential) error
	Delete(ref string) error
	List() ([]string, error)
}

// sealer encrypts and authenticates one entry. The ref is bound as associated
// data (AES-GCM) or optional entropy (DPAPI).
type sealer interface {
	scheme() string
	seal(ref string, plaintext []byte) ([]byte, error)
	open(ref string, blob []byte) ([]byte, error)
}

var refPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@-]{0,127}$`)

// ValidRef reports whether ref is an acceptable reference name.
func ValidRef(ref string) bool { return refPattern.MatchString(ref) }

// plainCredential is the serialised form inside a sealed blob only.
type plainCredential struct {
	Username string `json:"u"`
	Password string `json:"p"`
}

// fileStore implements Store over a JSON file using a platform sealer.
type fileStore struct {
	mu     sync.Mutex
	path   string
	sealer sealer
}

func (s *fileStore) Get(ref string) (Credential, error) {
	if !ValidRef(ref) {
		return Credential{}, ErrInvalidRef
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := readFile(s.path, s.sealer.scheme())
	if err != nil {
		return Credential{}, err
	}
	blob, ok := f.Entries[ref]
	if !ok {
		return Credential{}, ErrNotFound
	}
	plain, err := s.sealer.open(ref, blob)
	if err != nil {
		return Credential{}, ErrTampered
	}
	defer Wipe(plain)
	var pc plainCredential
	if err := json.Unmarshal(plain, &pc); err != nil {
		return Credential{}, ErrTampered
	}
	return Credential{Username: pc.Username, Password: pc.Password}, nil
}

func (s *fileStore) Put(ref string, c Credential) error {
	if !ValidRef(ref) {
		return ErrInvalidRef
	}
	if c.Username == "" {
		return errors.New("vault: username required")
	}
	plain, err := json.Marshal(plainCredential{Username: c.Username, Password: c.Password})
	if err != nil {
		return err
	}
	defer Wipe(plain)
	blob, err := s.sealer.seal(ref, plain)
	if err != nil {
		return fmt.Errorf("vault: seal: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := readFile(s.path, s.sealer.scheme())
	if err != nil {
		return err
	}
	f.Entries[ref] = blob
	return writeFile(s.path, f)
}

func (s *fileStore) Delete(ref string) error {
	if !ValidRef(ref) {
		return ErrInvalidRef
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := readFile(s.path, s.sealer.scheme())
	if err != nil {
		return err
	}
	if _, ok := f.Entries[ref]; !ok {
		return ErrNotFound
	}
	delete(f.Entries, ref)
	return writeFile(s.path, f)
}

func (s *fileStore) List() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := readFile(s.path, s.sealer.scheme())
	if err != nil {
		return nil, err
	}
	return f.refs(), nil
}

// Wipe overwrites a byte slice that held secret material. Go strings cannot be
// wiped, so this only reduces, not eliminates, secret lifetime in memory.
func Wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
