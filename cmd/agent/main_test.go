package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/service"
	"github.com/Venusystem/venus-guard/internal/vault"
)

func writeConfig(t *testing.T, cloudURL string) string {
	t.Helper()
	dir := t.TempDir()
	profiles := []model.Profile{{ID: "sim", Checks: []model.Check{{ID: "connectivity", Type: "tcp", Port: 1, Interval: 5, Timeout: 1, Failures: 1, Recoveries: 1, Enabled: true}}}}
	cfg := model.Config{
		CloudURL:     cloudURL,
		ProfilesFile: "profiles.json",
		Database:     "data/edge.db",
		Devices:      []model.Device{{ID: "nvr-01", Name: "NVR", Kind: "nvr", Profile: "sim", Address: "127.0.0.1"}},
	}
	os.MkdirAll(filepath.Join(dir, "data"), 0o755)
	b, _ := json.Marshal(profiles)
	os.WriteFile(filepath.Join(dir, "profiles.json"), b, 0o644)
	b, _ = json.Marshal(cfg)
	path := filepath.Join(dir, "agent.local.json")
	os.WriteFile(path, b, 0o644)
	return path
}

func TestLoadConfigResolvesRelativePaths(t *testing.T) {
	path := writeConfig(t, "https://cloud.example.com")
	c, p, e := loadConfig(path)
	if e != nil {
		t.Fatal(e)
	}
	dir := filepath.Dir(path)
	if c.Database != filepath.Join(dir, "data", "edge.db") || c.ProfilesFile != filepath.Join(dir, "profiles.json") || len(p) != 1 {
		t.Fatalf("paths not resolved: %+v", c)
	}
}

func TestVersionAndUnknownCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := realMain([]string{"version"}, &out, &errOut); code != 0 || strings.TrimSpace(out.String()) != version {
		t.Fatalf("version: %d %q", code, out.String())
	}
	if code := realMain([]string{"bogus"}, &out, &errOut); code != 2 {
		t.Fatalf("unknown command exit %d", code)
	}
}

func TestRunRequiresEnrollment(t *testing.T) {
	t.Setenv("VENUS_AGENT_TOKEN", "")
	path := writeConfig(t, "https://cloud.example.com")
	var out, errOut bytes.Buffer
	if code := realMain([]string{"-config", path}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "not enrolled") {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
}

func TestEnrollThenStatusShowsNoSecrets(t *testing.T) {
	const token = "secret-token-value-0123456789abcdef"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/agent/enroll" {
			http.NotFound(w, r)
			return
		}
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		if body["code"] != "ABC-123" || body["version"] != version || body["hostname"] == "" {
			w.WriteHeader(401)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"agent_id": "agent-42", "token": token})
	}))
	defer srv.Close()
	path := writeConfig(t, srv.URL)
	var out, errOut bytes.Buffer
	if code := realMain([]string{"enroll", "-config", path, "-code", "ABC-123"}, &out, &errOut); code != 0 {
		t.Fatalf("enroll exit %d: %s", code, errOut.String())
	}
	if strings.Contains(out.String(), token) {
		t.Fatal("enroll printed the token")
	}
	out.Reset()
	if code := realMain([]string{"status", "-config", path}, &out, &errOut); code != 0 {
		t.Fatalf("status exit %d: %s", code, errOut.String())
	}
	s := out.String()
	if strings.Contains(s, token) || !strings.Contains(s, "agent-42") || !strings.Contains(s, "Queue depth:       0") || !strings.Contains(s, "Token stored:      yes") {
		t.Fatalf("unexpected status output:\n%s", s)
	}
}

// The vault grants read access to the service account by name; it must be
// the account this binary installs the service as.
func TestVaultServiceNameMatchesService(t *testing.T) {
	if vault.ServiceName != service.Name {
		t.Fatalf("vault.ServiceName %q != service.Name %q", vault.ServiceName, service.Name)
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, os.ErrInvalid }

// Under the Windows SCM stderr is invalid; log lines must still reach the file.
func TestLogReachesFileWhenConsoleFails(t *testing.T) {
	var file bytes.Buffer
	w := fileFirst{file: &file, console: brokenWriter{}}
	if n, err := w.Write([]byte("venus-agent starting\n")); err != nil || n != 21 {
		t.Fatalf("write: n=%d err=%v", n, err)
	}
	if file.String() != "venus-agent starting\n" {
		t.Fatalf("file got %q", file.String())
	}
}
