package checks

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Venusystem/venus-guard/internal/checks/hikvision/hiksim"
	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/vault"
)

type mapCreds map[string]vault.Credential

func (m mapCreds) Lookup(ref string) (vault.Credential, bool) {
	c, ok := m[ref]
	return c, ok
}

type fixture struct {
	dev     *hiksim.Device
	adapter Adapter
	nvr     model.Device
	camera  model.Device
	port    int
}

func newFixture(t *testing.T, password string) fixture {
	t.Helper()
	dev := hiksim.New(hiksim.Options{Channels: 4, Username: "operator", Password: "test-only-pass"})
	srv := httptest.NewServer(dev.Handler())
	t.Cleanup(srv.Close)
	host, p, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(p)
	nvr := model.Device{ID: "nvr-1", Name: "NVR", Kind: "nvr", Address: host, CredentialRef: "nvr-1"}
	cam := model.Device{ID: "cam-3", Name: "Cam 3", Kind: "camera", ParentID: "nvr-1", Channel: 3, Address: "192.0.2.13"}
	a := Adapter{
		Creds:    mapCreds{"nvr-1": {Username: "operator", Password: password}},
		Devices:  NewDeviceMap([]model.Device{nvr, cam}),
		Sessions: NewSessions(),
	}
	return fixture{dev: dev, adapter: a, nvr: nvr, camera: cam, port: port}
}

func (f fixture) probe(d model.Device, typ, path string) model.Result {
	return f.adapter.Probe(context.Background(), d, model.Check{Type: typ, Port: f.port, Path: path})
}

func TestDigestDeviceInfoCheck(t *testing.T) {
	f := newFixture(t, "test-only-pass")
	if r := f.probe(f.nvr, model.CheckISAPI, ""); r.Status != model.Pass || !strings.Contains(r.Detail, "SIM-NVR") {
		t.Fatalf("%+v", r)
	}
}

func TestBadCredentialsUnknown(t *testing.T) {
	f := newFixture(t, "wrong-password")
	r := f.probe(f.nvr, model.CheckISAPI, "")
	if r.Status != model.Unknown || r.Detail != "Authentication failed" {
		t.Fatalf("%+v", r)
	}
	// Channel check for a camera shares the NVR session: backed off, still UNKNOWN.
	if r := f.probe(f.camera, model.CheckHikChannel, ""); r.Status != model.Unknown {
		t.Fatalf("%+v", r)
	}
}

func TestMissingCredentialUnknown(t *testing.T) {
	f := newFixture(t, "test-only-pass")
	f.adapter.Creds = mapCreds{}
	if r := f.probe(f.nvr, model.CheckHikDisk, ""); r.Status != model.Unknown || !strings.Contains(r.Detail, "Credential unavailable") {
		t.Fatalf("%+v", r)
	}
	f.adapter.Creds = nil
	if r := f.probe(f.nvr, model.CheckHikDisk, ""); r.Status != model.Unknown {
		t.Fatalf("%+v", r)
	}
}

func TestChannelStatusPerCamera(t *testing.T) {
	f := newFixture(t, "test-only-pass")
	if r := f.probe(f.camera, model.CheckHikChannel, ""); r.Status != model.Pass {
		t.Fatalf("online: %+v", r)
	}
	f.dev.SetChannel(3, false, false, "netUnreachable")
	if r := f.probe(f.camera, model.CheckHikChannel, ""); r.Status != model.Fail || !strings.Contains(r.Detail, "network unreachable") {
		t.Fatalf("offline: %+v", r)
	}
	if r := f.probe(f.nvr, model.CheckHikChannel, ""); r.Status != model.Fail || !strings.Contains(r.Detail, "1 of 4") {
		t.Fatalf("nvr summary: %+v", r)
	}
	if r := f.probe(f.nvr, model.CheckHikChannel, "#summary=info"); r.Status != model.Pass {
		t.Fatalf("nvr info summary: %+v", r)
	}
	other := f.camera
	other.Channel = 9
	if r := f.probe(other, model.CheckHikChannel, ""); r.Status != model.Unknown {
		t.Fatalf("unconfigured channel: %+v", r)
	}
	orphan := f.camera
	orphan.ParentID = "missing"
	if r := f.probe(orphan, model.CheckHikChannel, ""); r.Status != model.Unknown {
		t.Fatalf("missing parent: %+v", r)
	}
	standalone := model.Device{ID: "c", Kind: "camera", Address: "127.0.0.1"}
	if r := f.probe(standalone, model.CheckHikChannel, ""); r.Status != model.Unsupported {
		t.Fatalf("standalone camera: %+v", r)
	}
}

func TestDiskHealth(t *testing.T) {
	f := newFixture(t, "test-only-pass")
	if r := f.probe(f.nvr, model.CheckHikDisk, ""); r.Status != model.Pass {
		t.Fatalf("%+v", r)
	}
	f.dev.SetHDD("error")
	if r := f.probe(f.nvr, model.CheckHikDisk, ""); r.Status != model.Fail {
		t.Fatalf("%+v", r)
	}
}

func TestRecordingSearch(t *testing.T) {
	f := newFixture(t, "test-only-pass")
	if r := f.probe(f.camera, model.CheckRecording, "#freshness=15m"); r.Status != model.Pass || !strings.Contains(r.Detail, "15m") {
		t.Fatalf("recording: %+v", r)
	}
	f.dev.SetChannel(3, true, false, "")
	if r := f.probe(f.camera, model.CheckRecording, ""); r.Status != model.Fail {
		t.Fatalf("no recordings: %+v", r)
	}
	f.dev.SetSearchSupported(false)
	if r := f.probe(f.camera, model.CheckRecording, ""); r.Status != model.Unsupported {
		t.Fatalf("not supported: %+v", r)
	}
	if r := f.probe(f.nvr, model.CheckRecording, ""); r.Status != model.Unknown {
		t.Fatalf("nvr-level: %+v", r)
	}
	if r := f.probe(f.camera, model.CheckRecording, "#device_tz=bogus"); r.Status != model.Unknown {
		t.Fatalf("bad tz: %+v", r)
	}
}

func TestRecording404NotSupported(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	host, p, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(p)
	d := model.Device{ID: "cam", Kind: "camera", Address: host}
	r := Adapter{}.Probe(context.Background(), d, model.Check{Type: model.CheckRecording, Port: port})
	if r.Status != model.Unsupported {
		t.Fatalf("%+v", r)
	}
}

func TestVideoLossNotSupported(t *testing.T) {
	r := Adapter{}.Probe(context.Background(), model.Device{}, model.Check{Type: model.CheckVideoLoss})
	if r.Status != model.Unsupported {
		t.Fatalf("%+v", r)
	}
}

func TestUnreachableISAPIFail(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	r := Adapter{}.Probe(context.Background(), model.Device{ID: "x", Address: "127.0.0.1"}, model.Check{Type: model.CheckISAPI, Port: port})
	if r.Status != model.Fail {
		t.Fatalf("%+v", r)
	}
}

func TestOptions(t *testing.T) {
	o := parseOptions("/ISAPI/x#freshness=5m&threshold=2.5&bad=%zz")
	if o.pathOr("d") != "/ISAPI/x" {
		t.Fatal(o.path)
	}
	o = parseOptions("/p#freshness=5m&threshold=2.5")
	if o.duration("freshness", 0, 0, 1e18) != 5*60*1e9 || o.float("threshold", 0, 0, 10) != 2.5 || o.str("x", "def") != "def" {
		t.Fatalf("%+v", o)
	}
	if parseOptions("#gap=99h").duration("gap", 3, 1, 10) != 3 {
		t.Fatal("out-of-range not defaulted")
	}
	if parseOptions("").pathOr("/default") != "/default" {
		t.Fatal("default path")
	}
}
