package vault

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

const fileVersion = 1

type vaultFile struct {
	Version int               `json:"version"`
	Scheme  string            `json:"scheme"`
	Entries map[string][]byte `json:"entries"` // base64 via encoding/json
}

func (f *vaultFile) refs() []string {
	refs := make([]string, 0, len(f.Entries))
	for ref := range f.Entries {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	return refs
}

// readFile loads the vault; a missing file is an empty vault.
func readFile(path, scheme string) (*vaultFile, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &vaultFile{Version: fileVersion, Scheme: scheme, Entries: map[string][]byte{}}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("vault: read: %w", err)
	}
	var f vaultFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("vault: corrupt file: %w", err)
	}
	if f.Version != fileVersion {
		return nil, fmt.Errorf("vault: unsupported version %d", f.Version)
	}
	if f.Scheme != scheme {
		return nil, fmt.Errorf("vault: %s uses scheme %q but this build reads %q; delete the file and store the credentials again with `discover vault -set`", path, f.Scheme, scheme)
	}
	if f.Entries == nil {
		f.Entries = map[string][]byte{}
	}
	return &f, nil
}

// writeFile replaces the vault atomically: write a temp file in the same
// directory, fsync, then rename over the original.
func writeFile(path string, f *vaultFile) error {
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(path, b, 0o600)
}

func atomicWrite(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("vault: mkdir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".vault-*.tmp")
	if err != nil {
		return fmt.Errorf("vault: temp file: %w", err)
	}
	name := tmp.Name()
	cleanup := func() { tmp.Close(); os.Remove(name) }
	if err := tmp.Chmod(perm); err != nil && !isChmodUnsupported(err) {
		cleanup()
		return fmt.Errorf("vault: chmod: %w", err)
	}
	// Restrict access before any secret material is written.
	if err := restrictFile(name); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("vault: write: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("vault: sync: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return fmt.Errorf("vault: close: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return fmt.Errorf("vault: rename: %w", err)
	}
	return nil
}
