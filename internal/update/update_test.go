package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func signed(t *testing.T, priv ed25519.PrivateKey, version string, payload []byte) Info {
	t.Helper()
	sum := sha256.Sum256(payload)
	sha := hex.EncodeToString(sum[:])
	sig := ed25519.Sign(priv, SignedMessage(version, sha))
	return Info{Version: version, SHA256: sha, Signature: base64.StdEncoding.EncodeToString(sig)}
}

func keys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	return pub, priv
}

func TestVerifyValidSignature(t *testing.T) {
	pub, priv := keys(t)
	info := signed(t, priv, "1.2.3", []byte("binary"))
	if e := Verify(info, pub); e != nil {
		t.Fatalf("valid manifest rejected: %v", e)
	}
}

func TestVerifyRejectsTampering(t *testing.T) {
	pub, priv := keys(t)
	otherPub, _ := keys(t)
	good := signed(t, priv, "1.2.3", []byte("binary"))

	tamperedVersion := good
	tamperedVersion.Version = "1.2.4"
	tamperedHash := good
	tamperedHash.SHA256 = strings.Repeat("0", 64)
	badSig := good
	badSig.Signature = base64.StdEncoding.EncodeToString(make([]byte, 64))

	cases := map[string]struct {
		info Info
		key  ed25519.PublicKey
	}{
		"version":   {tamperedVersion, pub},
		"sha256":    {tamperedHash, pub},
		"signature": {badSig, pub},
		"wrong key": {good, otherPub},
		"no key":    {good, nil},
		"v prefix":  {signed(t, priv, "v1.2.3", []byte("binary")), pub},
	}
	for name, c := range cases {
		if Verify(c.info, c.key) == nil {
			t.Errorf("%s: tampered manifest accepted", name)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	ordered := []string{"0.9.9", "1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "1.0.1", "1.1.0", "2.0.0", "v10.0.0"}
	for i := 0; i+1 < len(ordered); i++ {
		c, e := CompareStrings(ordered[i], ordered[i+1])
		if e != nil || c != -1 {
			t.Errorf("%s < %s: got %d %v", ordered[i], ordered[i+1], c, e)
		}
	}
	if c, _ := CompareStrings("1.0.0+build.5", "1.0.0"); c != 0 {
		t.Error("build metadata must not affect precedence")
	}
	for _, bad := range []string{"1.0", "1.0.0.0", "01.0.0", "a.b.c", "1.0.0-"} {
		if _, e := ParseVersion(bad); e == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// fixture runs a fake cloud serving a manifest and a binary.
func fixture(t *testing.T, info Info, payload []byte) (*Updater, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(payload)
	}))
	t.Cleanup(srv.Close)
	info.URL = srv.URL + "/agent.exe"
	dir := t.TempDir()
	exe := filepath.Join(dir, "venus-agent.exe")
	if e := os.WriteFile(exe, []byte("old"), 0o700); e != nil {
		t.Fatal(e)
	}
	u := &Updater{
		Fetch:            func(context.Context) (*Info, error) { return &info, nil },
		CurrentVersion:   "1.0.0",
		ExePath:          exe,
		AllowHTTPForTest: true,
	}
	return u, exe
}

func TestStageAndApplyValidUpdate(t *testing.T) {
	pub, priv := keys(t)
	payload := []byte("new binary")
	u, exe := fixture(t, signed(t, priv, "1.1.0", payload), payload)
	u.PublicKey = pub
	v, e := u.CheckAndStage(context.Background())
	if e != nil || v != "1.1.0" {
		t.Fatalf("stage: %q %v", v, e)
	}
	// Staging again is a no-op (no restart loop).
	if v, e = u.CheckAndStage(context.Background()); e != nil || v != "" {
		t.Fatalf("re-stage: %q %v", v, e)
	}
	got, e := ApplyStaged(exe, pub, "1.0.0")
	if e != nil || got != "1.1.0" {
		t.Fatalf("apply: %q %v", got, e)
	}
	b, _ := os.ReadFile(exe)
	if string(b) != "new binary" {
		t.Fatalf("binary not swapped: %q", b)
	}
	if b, _ := os.ReadFile(exe + ".old"); string(b) != "old" {
		t.Fatal("previous binary not kept")
	}
}

func TestStageRejectsHashMismatch(t *testing.T) {
	pub, priv := keys(t)
	u, exe := fixture(t, signed(t, priv, "1.1.0", []byte("signed")), []byte("served-different"))
	u.PublicKey = pub
	if _, e := u.CheckAndStage(context.Background()); e == nil || !strings.Contains(e.Error(), "sha256") {
		t.Fatalf("expected sha256 mismatch, got %v", e)
	}
	if _, e := os.Stat(StagedPath(exe)); !os.IsNotExist(e) {
		t.Fatal("tampered binary must not be staged")
	}
}

func TestStageRejectsDowngradeAndSameVersion(t *testing.T) {
	pub, priv := keys(t)
	for _, v := range []string{"0.9.0", "1.0.0", "1.0.0-rc.1"} {
		u, _ := fixture(t, signed(t, priv, v, []byte("x")), []byte("x"))
		u.PublicKey = pub
		if _, e := u.CheckAndStage(context.Background()); e == nil || !strings.Contains(e.Error(), "not newer") {
			t.Errorf("%s: expected downgrade refusal, got %v", v, e)
		}
	}
}

func TestStageRejectsPlainHTTP(t *testing.T) {
	pub, priv := keys(t)
	u, _ := fixture(t, signed(t, priv, "1.1.0", []byte("x")), []byte("x"))
	u.PublicKey = pub
	u.AllowHTTPForTest = false
	if _, e := u.CheckAndStage(context.Background()); e == nil || !strings.Contains(e.Error(), "HTTPS") {
		t.Fatalf("expected HTTPS refusal, got %v", e)
	}
}

func TestApplyRejectsTamperedStagedFile(t *testing.T) {
	pub, priv := keys(t)
	payload := []byte("new binary")
	u, exe := fixture(t, signed(t, priv, "1.1.0", payload), payload)
	u.PublicKey = pub
	if _, e := u.CheckAndStage(context.Background()); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(StagedPath(exe), []byte("evil"), 0o700); e != nil {
		t.Fatal(e)
	}
	if _, e := ApplyStaged(exe, pub, "1.0.0"); e == nil {
		t.Fatal("tampered staged binary applied")
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Fatal("current binary modified")
	}
}

func TestResolvePublicKey(t *testing.T) {
	pub, _ := keys(t)
	enc := base64.StdEncoding.EncodeToString(pub)
	k, e := ResolvePublicKey(enc)
	if e != nil || !k.Equal(pub) {
		t.Fatal("config key not used")
	}
	if k, e := ResolvePublicKey(""); k != nil || e != nil {
		t.Fatal("empty key should disable updates")
	}
	if _, e := ResolvePublicKey("not-base64!"); e == nil {
		t.Fatal("bad key accepted")
	}
	old := BuildPublicKey
	defer func() { BuildPublicKey = old }()
	other, _ := keys(t)
	BuildPublicKey = base64.StdEncoding.EncodeToString(other)
	if k, _ := ResolvePublicKey(enc); !k.Equal(other) {
		t.Fatal("compiled-in key must take precedence")
	}
}
