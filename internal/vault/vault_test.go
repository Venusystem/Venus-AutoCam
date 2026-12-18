package vault

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func newAES(t *testing.T) (Store, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "vault.json")
	s, err := OpenAES(path, filepath.Join(dir, "vault.key"))
	if err != nil {
		t.Fatal(err)
	}
	return s, path
}

func TestRoundTrip(t *testing.T) {
	s, path := newAES(t)
	want := Credential{Username: "operator", Password: "s3cret-for-test"}
	if err := s.Put("nvr-1", want); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("cam-2", Credential{Username: "viewer"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get("nvr-1")
	if err != nil || got != want {
		t.Fatalf("round trip mismatch: err=%v", err)
	}
	refs, err := s.List()
	if err != nil || strings.Join(refs, ",") != "cam-2,nvr-1" {
		t.Fatalf("list = %v, %v", refs, err)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), want.Password) || strings.Contains(string(raw), want.Username) {
		t.Fatal("vault file contains plaintext")
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(path)
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("vault mode = %v", st.Mode().Perm())
		}
	}
	if err := s.Delete("nvr-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("nvr-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete err = %v", err)
	}
}

func TestMissingAndInvalidRef(t *testing.T) {
	s, _ := newAES(t)
	if _, err := s.Get("absent"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing ref err = %v", err)
	}
	if err := s.Delete("absent"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing err = %v", err)
	}
	for _, ref := range []string{"", "../x", "a b", strings.Repeat("a", 200)} {
		if err := s.Put(ref, Credential{Username: "u"}); !errors.Is(err, ErrInvalidRef) {
			t.Fatalf("ref %q accepted", ref)
		}
	}
}

func TestTamperDetection(t *testing.T) {
	s, path := newAES(t)
	if err := s.Put("a", Credential{Username: "u", Password: "p1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("b", Credential{Username: "u", Password: "p2"}); err != nil {
		t.Fatal(err)
	}
	var f vaultFile
	raw, _ := os.ReadFile(path)
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	// Copy an intact blob onto another reference: must fail (ref is bound as AAD).
	f.Entries["c"] = append([]byte(nil), f.Entries["b"]...)
	// Flip one ciphertext bit.
	f.Entries["a"][len(f.Entries["a"])-1] ^= 1
	raw, _ = json.Marshal(f)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"a", "c"} {
		if _, err := s.Get(ref); !errors.Is(err, ErrTampered) {
			t.Fatalf("ref %s: err = %v, want tamper", ref, err)
		}
	}
}

func TestWrongKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "vault.json")
	s, _ := OpenAES(path, filepath.Join(dir, "k1"))
	if err := s.Put("a", Credential{Username: "u", Password: "p"}); err != nil {
		t.Fatal(err)
	}
	other, err := OpenAES(path, filepath.Join(dir, "k2"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Get("a"); !errors.Is(err, ErrTampered) {
		t.Fatalf("wrong key err = %v", err)
	}
}

func TestKeyFilePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions only")
	}
	dir := t.TempDir()
	key := filepath.Join(dir, "vault.key")
	if _, err := OpenAES(filepath.Join(dir, "v.json"), key); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(key)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("key mode = %v", st.Mode().Perm())
	}
	os.Chmod(key, 0o644)
	if _, err := OpenAES(filepath.Join(dir, "v.json"), key); err == nil {
		t.Fatal("group/world readable key accepted")
	}
}

func TestCredentialRedaction(t *testing.T) {
	c := Credential{Username: "admin", Password: "hunter2"}
	for _, s := range []string{fmt.Sprint(c), fmt.Sprintf("%+v", c), fmt.Sprintf("%#v", c), fmt.Sprintf("%v", &c)} {
		if strings.Contains(s, "hunter2") || strings.Contains(s, "admin") {
			t.Fatalf("credential leaked via formatting: %s", s)
		}
	}
	b, _ := json.Marshal(struct{ C Credential }{c})
	if strings.Contains(string(b), "hunter2") {
		t.Fatal("credential leaked via JSON")
	}
}

func TestWipe(t *testing.T) {
	b := []byte("secret")
	Wipe(b)
	for _, x := range b {
		if x != 0 {
			t.Fatal("not wiped")
		}
	}
}

func TestServiceSIDMatchesWindowsDerivation(t *testing.T) {
	// Published SID of NT SERVICE\TrustedInstaller (sc showsid TrustedInstaller).
	if got := serviceSID("TrustedInstaller"); got != "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464" {
		t.Fatalf("TrustedInstaller SID %s", got)
	}
	if serviceSID("venusguardagent") != ServiceAccountSID() {
		t.Fatal("service SID must be case-insensitive")
	}
}
