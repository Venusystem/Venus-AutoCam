package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSignVerifyRoundTrip(t *testing.T) {
	seed := bytes.Repeat([]byte{7}, ed25519.SeedSize)
	key := ed25519.NewKeyFromSeed(seed)
	sum := sha256.Sum256([]byte("agent"))
	hexSum := hex.EncodeToString(sum[:])

	m, err := Sign(key, "1.2.3", "https://example.com/a.exe", hexSum)
	if err != nil {
		t.Fatal(err)
	}
	pub := key.Public().(ed25519.PublicKey)
	if err := Verify(pub, m); err != nil {
		t.Fatalf("verify: %v", err)
	}
	// The signed message must be exactly "version\nsha256".
	sig, _ := base64.StdEncoding.DecodeString(m.Signature)
	if !ed25519.Verify(pub, []byte("1.2.3\n"+hexSum), sig) {
		t.Fatal("signature is not over version\\nsha256")
	}
	// Tampering with either field must fail.
	bad := m
	bad.Version = "1.2.4"
	if Verify(pub, bad) == nil {
		t.Fatal("tampered version verified")
	}
	bad = m
	bad.SHA256 = strings.Repeat("0", 64)
	if Verify(pub, bad) == nil {
		t.Fatal("tampered sha256 verified")
	}
}

func TestSignRejectsBadInput(t *testing.T) {
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	good := strings.Repeat("a", 64)
	cases := []struct{ v, url, sum string }{
		{"v1.2.3", "https://x/a", good},
		{"1.2.3", "http://x/a", good},
		{"1.2.3", "https://x/a", strings.Repeat("A", 64)},
		{"1.2.3", "https://x/a", "abc"},
	}
	for _, c := range cases {
		if _, err := Sign(key, c.v, c.url, c.sum); err == nil {
			t.Errorf("expected error for %+v", c)
		}
	}
}

func TestParsePrivateKeyFormats(t *testing.T) {
	seed := bytes.Repeat([]byte{1}, ed25519.SeedSize)
	full := ed25519.NewKeyFromSeed(seed)
	for _, raw := range [][]byte{seed, full} {
		k, err := ParsePrivateKey(base64.StdEncoding.EncodeToString(raw))
		if err != nil || !k.Equal(full) {
			t.Fatalf("parse %d bytes: %v", len(raw), err)
		}
	}
	if _, err := ParsePrivateKey(base64.StdEncoding.EncodeToString([]byte("short"))); err == nil {
		t.Fatal("short key accepted")
	}
	corrupt := append([]byte(nil), full...)
	corrupt[40] ^= 1
	if _, err := ParsePrivateKey(base64.StdEncoding.EncodeToString(corrupt)); err == nil {
		t.Fatal("inconsistent 64-byte key accepted")
	}
}

func TestCLIEndToEnd(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "k")
	var out bytes.Buffer
	if err := run([]string{"-genkey", "-private-out", keyFile}, &out); err != nil {
		t.Fatal(err)
	}
	pub := strings.TrimPrefix(strings.TrimSpace(out.String()), "UPDATE_SIGNING_PUBLIC_KEY=")
	st, _ := os.Stat(keyFile)
	// Mode bits are only meaningful on Unix; on Windows Go reports 0666 for any
	// writable file and access is governed by NTFS ACLs, so the key must be
	// kept as a CI secret only (docs/SECURITY.md), never generated on a shared PC.
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		t.Fatalf("private key file mode %v is too open", st.Mode())
	}
	priv, _ := os.ReadFile(keyFile)
	bin := filepath.Join(dir, "venus-agent.exe")
	os.WriteFile(bin, []byte("binary"), 0o644)
	manifest := filepath.Join(dir, "m.json")

	t.Setenv("UPDATE_SIGNING_PRIVATE_KEY", "")
	if err := run([]string{"-version", "1.0.0", "-file", bin, "-url", "https://x/a.exe", "-out", manifest}, &out); err == nil {
		t.Fatal("signed without a key")
	}
	t.Setenv("UPDATE_SIGNING_PRIVATE_KEY", strings.TrimSpace(string(priv)))
	if err := run([]string{"-version", "1.0.0", "-file", bin, "-url", "https://x/a.exe", "-out", manifest}, &out); err != nil {
		t.Fatal(err)
	}
	var m Manifest
	b, _ := os.ReadFile(manifest)
	if err := json.Unmarshal(b, &m); err != nil || m.Version != "1.0.0" {
		t.Fatalf("manifest %s: %v", b, err)
	}
	out.Reset()
	if err := run([]string{"-verify", manifest, "-file", bin, "-public-key", pub}, &out); err != nil {
		t.Fatalf("verify: %v", err)
	}
	os.WriteFile(bin, []byte("tampered"), 0o644)
	if err := run([]string{"-verify", manifest, "-file", bin, "-public-key", pub}, &out); err == nil {
		t.Fatal("tampered binary verified")
	}
}
