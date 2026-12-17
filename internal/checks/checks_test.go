package checks

import (
	"context"
	"github.com/Venusystem/venus-guard/internal/model"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestTCP(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	port := l.Addr().(*net.TCPAddr).Port
	a := Adapter{}
	d := model.Device{Address: "127.0.0.1"}
	c := model.Check{Type: "tcp", Port: port}
	if a.Probe(context.Background(), d, c).Status != model.Pass {
		t.Fatal("expected TCP pass")
	}
	l.Close()
	if a.Probe(context.Background(), d, c).Status != model.Fail {
		t.Fatal("expected TCP fail")
	}
}
func TestISAPI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth" {
			w.WriteHeader(401)
			return
		}
		w.Write([]byte("<DeviceInfo><model>SIM</model></DeviceInfo>"))
	}))
	defer srv.Close()
	host, p, e := net.SplitHostPort(srv.Listener.Addr().String())
	if e != nil {
		t.Fatal(e)
	}
	port, _ := strconv.Atoi(p)
	a := Adapter{}
	d := model.Device{Address: host}
	c := model.Check{Type: "isapi", Path: "/info", Port: port}
	if a.Probe(context.Background(), d, c).Status != model.Pass {
		t.Fatal("expected device info")
	}
	c.Path = "/auth"
	if a.Probe(context.Background(), d, c).Status != model.Unknown {
		t.Fatal("authentication must not show offline")
	}
}
