package edge

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Venusystem/venus-guard/internal/edge/tokenstore"
	"github.com/Venusystem/venus-guard/internal/update"
)

func TestLoadCredentialsOrder(t *testing.T) {
	dir := t.TempDir()
	set := tokenstore.Open(filepath.Join(dir, "agent-token"))
	if _, e := LoadCredentials(set, ""); !errors.Is(e, ErrNotEnrolled) {
		t.Fatalf("want ErrNotEnrolled, got %v", e)
	}
	c, e := LoadCredentials(set, "dev-token")
	if e != nil || c.Token() != "dev-token" || c.CanRotate() {
		t.Fatal("development fallback must be used and must not rotate")
	}
	// Enrollment hand-off is migrated into the main store.
	if e = set.Import.Save("enrolled"); e != nil {
		t.Fatal(e)
	}
	c, e = LoadCredentials(set, "dev-token")
	if e != nil || c.Token() != "enrolled" || !c.CanRotate() {
		t.Fatalf("import not used: %v", e)
	}
	if _, e = set.Import.Load(); !errors.Is(e, tokenstore.ErrNotFound) {
		t.Fatal("import file must be deleted after migration")
	}
	if tok, _ := set.Main.Load(); tok != "enrolled" {
		t.Fatal("import not moved to main")
	}
}

// An interrupted rotation leaves a pending token; if the cloud rejects it the
// agent falls back to the previous token and keeps working.
func TestPendingTokenRejectedFallsBack(t *testing.T) {
	cloud := newFakeCloud(t)
	cloud.set(func(f *fakeCloud) { f.tokens["good-old"] = true })
	set := tokenstore.Open(filepath.Join(t.TempDir(), "agent-token"))
	set.Main.Save("good-old")
	set.Pending.Save("never-issued")
	creds, e := LoadCredentials(set, "")
	if e != nil || creds.Token() != "never-issued" {
		t.Fatal("pending token should be tried first")
	}
	client := NewClient(cloud.srv.URL, creds, "1.0.0", nil)
	if _, e = client.Heartbeat(context.Background(), HeartbeatRequest{}); e != nil {
		t.Fatalf("heartbeat should succeed after fallback: %v", e)
	}
	if creds.Token() != "good-old" {
		t.Fatal("did not fall back to previous token")
	}
	if _, e = set.Pending.Load(); !errors.Is(e, tokenstore.ErrNotFound) {
		t.Fatal("rejected pending token must be removed")
	}
}

func TestUpdateLoopStagesSignedUpdateAndStops(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	payload := []byte("new agent build")
	sum := sha256.Sum256(payload)
	sha := hex.EncodeToString(sum[:])
	cloud := newFakeCloud(t)
	cloud.set(func(f *fakeCloud) {
		f.tokens["static"] = true
		f.binary = payload
		f.update = &update.Info{
			Version:   "1.1.0",
			URL:       f.srv.URL + "/download",
			SHA256:    sha,
			Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, update.SignedMessage("1.1.0", sha))),
		}
	})
	dev := newDevice(t)
	c, p := e2eConfig(t, cloud.srv.URL, dev.port())
	exe := filepath.Join(t.TempDir(), "venus-agent.exe")
	os.WriteFile(exe, []byte("current"), 0o700)
	opts := fastOptions(StaticCredentials("static"))
	opts.Version = "1.0.0"
	opts.UpdatePublicKey = pub
	opts.ExePath = exe
	opts.AllowHTTPUpdateForTest = true
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	e := Run(ctx, c, p, opts)
	if !errors.Is(e, update.ErrStaged) {
		t.Fatalf("want ErrStaged, got %v", e)
	}
	if b, _ := os.ReadFile(update.StagedPath(exe)); string(b) != string(payload) {
		t.Fatal("staged binary missing")
	}
	if b, _ := os.ReadFile(exe); string(b) != "current" {
		t.Fatal("running binary must not be replaced by the agent itself")
	}
}
