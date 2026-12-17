package hikvision_test

import (
	"context"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Venusystem/venus-guard/internal/checks/hikvision"
	"github.com/Venusystem/venus-guard/internal/checks/hikvision/hiksim"
	"github.com/Venusystem/venus-guard/internal/model"
)

func simServer(t *testing.T) (*hiksim.Device, *httptest.Server) {
	t.Helper()
	dev := hiksim.New(hiksim.Options{Channels: 4, Username: "operator", Password: "test-only-pass"})
	srv := httptest.NewServer(dev.Handler())
	t.Cleanup(srv.Close)
	return dev, srv
}

func TestDigestDeviceInfo(t *testing.T) {
	_, srv := simServer(t)
	c, err := hikvision.NewClient(srv.URL, &hikvision.Credential{Username: "operator", Password: "test-only-pass"}, hikvision.TLSPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.Get(context.Background(), hikvision.PathDeviceInfo)
	if err != nil {
		t.Fatal(err)
	}
	info, err := hikvision.ParseDeviceInfo(b)
	if err != nil || info.Model != "SIM-NVR" {
		t.Fatalf("%+v %v", info, err)
	}
}

func TestBadCredentialsUnknown(t *testing.T) {
	_, srv := simServer(t)
	c, _ := hikvision.NewClient(srv.URL, &hikvision.Credential{Username: "operator", Password: "wrong"}, hikvision.TLSPolicy{})
	_, err := c.Get(context.Background(), hikvision.PathDeviceInfo)
	r := hikvision.InterpretError(err)
	if r.Status != model.Unknown || r.Detail != "Authentication failed" {
		t.Fatalf("%+v (%v)", r, err)
	}
	_, err = c.Get(context.Background(), hikvision.PathDeviceInfo)
	if r := hikvision.InterpretError(err); r.Status != model.Unknown || !strings.Contains(r.Detail, "lockout") {
		t.Fatalf("second attempt should back off: %+v", r)
	}
}

func TestNoCredentialUnknown(t *testing.T) {
	_, srv := simServer(t)
	c, _ := hikvision.NewClient(srv.URL, nil, hikvision.TLSPolicy{})
	_, err := c.Get(context.Background(), hikvision.PathDeviceInfo)
	if r := hikvision.InterpretError(err); r.Status != model.Unknown {
		t.Fatalf("%+v", r)
	}
}

func TestUnreachableFail(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	c, _ := hikvision.NewClient(url, nil, hikvision.TLSPolicy{})
	_, err := c.Get(context.Background(), hikvision.PathDeviceInfo)
	if r := hikvision.InterpretError(err); r.Status != model.Fail {
		t.Fatalf("%+v (%v)", r, err)
	}
}

func TestNotSupportedAndLimits(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/big":
			w.Write([]byte(strings.Repeat("x", 2048)))
		case "/redirect":
			http.Redirect(w, r, "http://198.51.100.1/", http.StatusFound)
		case "/forbidden":
			w.WriteHeader(http.StatusForbidden)
		default:
			b, _ := os.ReadFile(filepath.Join("testdata", "response_notsupport.xml"))
			w.WriteHeader(http.StatusForbidden)
			w.Write(b)
		}
	}))
	defer srv.Close()
	c, _ := hikvision.NewClient(srv.URL, nil, hikvision.TLSPolicy{})
	c.MaxBody = 1024
	cases := map[string]string{
		"/ISAPI/ContentMgmt/search": model.Unsupported,
		"/big":                      model.Unknown,
		"/redirect":                 model.Unknown,
		"/forbidden":                model.Unknown,
	}
	for path, want := range cases {
		_, err := c.Get(context.Background(), path)
		if r := hikvision.InterpretError(err); r.Status != want {
			t.Errorf("%s: %+v (%v)", path, r, err)
		}
	}
	_, err := c.Get(context.Background(), "/big")
	if !errors.Is(err, hikvision.ErrTooLarge) {
		t.Fatalf("size limit: %v", err)
	}
}

func TestRecordingSearch(t *testing.T) {
	dev, srv := simServer(t)
	c, _ := hikvision.NewClient(srv.URL, &hikvision.Credential{Username: "operator", Password: "test-only-pass"}, hikvision.TLSPolicy{})
	q := hikvision.RecordingQuery{Channel: 2, Freshness: 10 * time.Minute, Now: time.Now()}
	ev, err := c.SearchRecordings(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	if r := hikvision.InterpretRecording(ev, 2, q.Freshness); r.Status != model.Pass {
		t.Fatalf("recording: %+v", r)
	}
	dev.SetChannel(2, true, false, "")
	ev, _ = c.SearchRecordings(context.Background(), q)
	if r := hikvision.InterpretRecording(ev, 2, q.Freshness); r.Status != model.Fail {
		t.Fatalf("no recording: %+v", r)
	}
	q.Channel = 40
	ev, _ = c.SearchRecordings(context.Background(), q)
	if r := hikvision.InterpretRecording(ev, 40, q.Freshness); r.Status != model.Unknown {
		t.Fatalf("invalid track: %+v", r)
	}
	dev.SetSearchSupported(false)
	_, err = c.SearchRecordings(context.Background(), q)
	if r := hikvision.InterpretError(err); r.Status != model.Unsupported {
		t.Fatalf("unsupported: %+v", r)
	}
}

func writeCertPEM(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "device.pem")
	b := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTLSVerificationAndPin(t *testing.T) {
	dev := hiksim.New(hiksim.Options{})
	srv := httptest.NewTLSServer(dev.Handler())
	defer srv.Close()
	ca := writeCertPEM(t, srv)
	pin := hikvision.Fingerprint(srv.Certificate())

	// Untrusted certificate: verification fails, reported as UNKNOWN.
	c, _ := hikvision.NewClient(srv.URL, nil, hikvision.TLSPolicy{})
	_, err := c.Get(context.Background(), hikvision.PathDeviceInfo)
	if r := hikvision.InterpretError(err); r.Status != model.Unknown || !strings.Contains(r.Detail, "TLS") {
		t.Fatalf("untrusted: %+v (%v)", r, err)
	}
	// Trusted CA + matching pin.
	c, err = hikvision.NewClient(srv.URL, nil, hikvision.TLSPolicy{CAFile: ca, PinSHA256: strings.ToUpper(pin)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(context.Background(), hikvision.PathDeviceInfo); err != nil {
		t.Fatalf("pinned: %v", err)
	}
	// Trusted CA, wrong pin.
	wrong := strings.Repeat("ab", 32)
	c, _ = hikvision.NewClient(srv.URL, nil, hikvision.TLSPolicy{CAFile: ca, PinSHA256: wrong})
	_, err = c.Get(context.Background(), hikvision.PathDeviceInfo)
	if r := hikvision.InterpretError(err); r.Status != model.Unknown || !strings.Contains(r.Detail, "pinned") {
		t.Fatalf("pin mismatch: %+v (%v)", r, err)
	}
	if _, err := hikvision.NormalizePin("zz"); err == nil {
		t.Fatal("invalid pin accepted")
	}
}
