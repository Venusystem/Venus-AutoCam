package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Venusystem/venus-guard/internal/checks"
	"github.com/Venusystem/venus-guard/internal/checks/hikvision/hiksim"
	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/vault"
)

type creds map[string]vault.Credential

func (c creds) Lookup(ref string) (vault.Credential, bool) { v, ok := c[ref]; return v, ok }

// TestPipeline drives the Adapter against the simulator handler, injecting
// faults through /control exactly as a developer would with curl.
func TestPipeline(t *testing.T) {
	dev := hiksim.New(hiksim.Options{Channels: 4, Username: "admin", Password: "sim-pass"})
	srv := httptest.NewServer(hikHandler(dev))
	defer srv.Close()
	host, p, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(p)
	nvr := model.Device{ID: "sim-nvr", Kind: "nvr", Address: host, CredentialRef: "sim-nvr"}
	cam := model.Device{ID: "sim-cam-3", Kind: "camera", ParentID: "sim-nvr", Channel: 3, Address: host}
	a := checks.Adapter{Creds: creds{"sim-nvr": {Username: "admin", Password: "sim-pass"}}, Devices: checks.NewDeviceMap([]model.Device{nvr, cam}), Sessions: checks.NewSessions()}
	probe := func(d model.Device, typ string) model.Result {
		return a.Probe(context.Background(), d, model.Check{Type: typ, Port: port})
	}
	control := func(q string) {
		resp, err := http.Post(srv.URL+"/control?"+q, "", nil)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("control %s: %v %v", q, err, resp)
		}
		resp.Body.Close()
	}
	for _, typ := range []string{model.CheckISAPI, model.CheckHikDisk, model.CheckHikChannel} {
		if r := probe(nvr, typ); r.Status != model.Pass {
			t.Fatalf("%s healthy: %+v", typ, r)
		}
	}
	if r := probe(cam, model.CheckRecording); r.Status != model.Pass {
		t.Fatalf("recording healthy: %+v", r)
	}
	control("channel=3&state=offline")
	if r := probe(cam, model.CheckHikChannel); r.Status != model.Fail {
		t.Fatalf("channel offline: %+v", r)
	}
	if r := probe(cam, model.CheckRecording); r.Status != model.Fail {
		t.Fatalf("offline channel cannot record: %+v", r)
	}
	control("channel=3&state=online&recording=off")
	if r := probe(cam, model.CheckRecording); r.Status != model.Fail {
		t.Fatalf("recording off: %+v", r)
	}
	control("hdd=error")
	if r := probe(nvr, model.CheckHikDisk); r.Status != model.Fail {
		t.Fatalf("hdd error: %+v", r)
	}
	control("search=unsupported")
	if r := probe(cam, model.CheckRecording); r.Status != model.Unsupported {
		t.Fatalf("search unsupported: %+v", r)
	}
	resp, err := http.Post(srv.URL+"/control?channel=x", "", nil)
	if err != nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad control accepted: %v", resp.StatusCode)
	}
	resp.Body.Close()
	// ISAPI endpoints stay Digest-protected.
	resp, _ = http.Get(srv.URL + "/ISAPI/System/deviceInfo")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(resp.Header.Get("WWW-Authenticate"), "Digest") {
		t.Fatalf("deviceInfo not protected: %d", resp.StatusCode)
	}
}

func TestLegacyHandlerUnchanged(t *testing.T) {
	srv := httptest.NewServer(legacyHandler())
	defer srv.Close()
	host, p, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(p)
	r := checks.Adapter{}.Probe(context.Background(), model.Device{ID: "s", Address: host}, model.Check{Type: "isapi", Port: port, Path: "/ISAPI/System/deviceInfo"})
	if r.Status != model.Pass {
		t.Fatalf("%+v", r)
	}
}

func TestIsLoopback(t *testing.T) {
	for addr, want := range map[string]bool{"127.0.0.1:1": true, "localhost:1": true, "[::1]:1": true, "0.0.0.0:1": false, ":8081": false, "192.168.1.5:80": false} {
		if isLoopback(addr) != want {
			t.Errorf("%s", addr)
		}
	}
}
