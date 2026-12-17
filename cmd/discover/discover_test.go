package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Venusystem/venus-guard/internal/checks/hikvision/hiksim"
	"github.com/Venusystem/venus-guard/internal/vault"
)

func TestExpandCIDR(t *testing.T) {
	hosts, err := expandCIDR("192.168.1.0/24", false)
	if err != nil || len(hosts) != 254 || hosts[0].String() != "192.168.1.1" {
		t.Fatalf("%d %v", len(hosts), err)
	}
	if hosts, err := expandCIDR("10.0.0.0/22", false); err != nil || len(hosts) != 1022 {
		t.Fatalf("/22: %d %v", len(hosts), err)
	}
	for _, bad := range []string{"10.0.0.0/21", "8.8.8.0/24", "2001:db8::/120", "nonsense", "172.15.255.0/23"} {
		if _, err := expandCIDR(bad, false); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	if _, err := expandCIDR("198.51.100.0/24", true); err != nil {
		t.Errorf("-allow-public not honoured: %v", err)
	}
	if hosts, _ := expandCIDR("127.0.0.1/32", false); len(hosts) != 1 {
		t.Errorf("/32: %v", hosts)
	}
}

func TestParsePorts(t *testing.T) {
	p, err := parsePorts("554, 80,80,8000")
	if err != nil || len(p) != 3 || p[0] != 80 {
		t.Fatalf("%v %v", p, err)
	}
	for _, bad := range []string{"", "0", "70000", "a", "1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17"} {
		if _, err := parsePorts(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestScanLocalListener(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	open := l.Addr().(*net.TCPAddr).Port
	closedL, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := closedL.Addr().(*net.TCPAddr).Port
	closedL.Close()
	got := scan(context.Background(), []netip.Addr{netip.MustParseAddr("127.0.0.1")}, []int{open, closed}, 4, time.Second)
	if len(got) != 1 || len(got[0].OpenPorts) != 1 || got[0].OpenPorts[0] != open {
		t.Fatalf("%+v", got)
	}
}

func TestProbeISAPIGeneratesDevices(t *testing.T) {
	dev := hiksim.New(hiksim.Options{Channels: 3, Username: "operator", Password: "test-only-pass"})
	srv := httptest.NewServer(dev.Handler())
	defer srv.Close()
	_, p, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(p)
	vpath := filepath.Join(t.TempDir(), "vault.json")
	store, _ := vault.Open(vpath)
	store.Put("site-nvr", vault.Credential{Username: "operator", Password: "test-only-pass"})

	var out, errOut bytes.Buffer
	args := []string{"-cidr", "127.0.0.1/32", "-ports", p, "-probe-isapi", "-credential-ref", "site-nvr", "-vault", vpath, "-isapi-port", strconv.Itoa(port)}
	if err := run(args, nil, &out, &errOut); err != nil {
		t.Fatalf("%v %s", err, errOut.String())
	}
	if strings.Contains(out.String(), "test-only-pass") {
		t.Fatal("password printed")
	}
	var r Report
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Candidates) != 1 || r.Candidates[0].ISAPI == nil || r.Candidates[0].ISAPI.Channels != 3 {
		t.Fatalf("%s", out.String())
	}
	if len(r.Devices) != 4 || r.Devices[0].Kind != "nvr" || r.Devices[3].Channel != 3 || r.Devices[3].ParentID != r.Devices[0].ID || r.Devices[0].CredentialRef != "site-nvr" {
		t.Fatalf("devices: %+v", r.Devices)
	}

	// Wrong credential: reported per candidate, no devices.
	store.Put("site-nvr", vault.Credential{Username: "operator", Password: "nope"})
	out.Reset()
	if err := run(args, nil, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	r = Report{}
	json.Unmarshal(out.Bytes(), &r)
	if r.Candidates[0].Error != "Authentication failed" || len(r.Devices) != 0 {
		t.Fatalf("%s", out.String())
	}
}

const goodCSV = `id,name,kind,parent_id,profile,address,channel,credential_ref,rtsp
nvr-1,Main NVR,nvr,,hikvision-nvr,192.168.1.10,,site-nvr,
cam-1,Entrance,camera,nvr-1,hikvision-camera,192.168.1.21,1,,rtsp://192.168.1.10:554/Streaming/Channels/101
cam-2,Car park,camera,nvr-1,hikvision-camera,cam2.local,2,,
`

func TestImportCSV(t *testing.T) {
	profiles := map[string]bool{"hikvision-nvr": true, "hikvision-camera": true}
	devs, err := importCSV(strings.NewReader(goodCSV), profiles)
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 3 || devs[1].Channel != 1 || devs[1].ParentID != "nvr-1" || devs[0].CredentialRef != "site-nvr" || devs[1].RTSP == "" {
		t.Fatalf("%+v", devs)
	}
	bad := `id,name,kind,parent_id,profile,address,channel,credential_ref,rtsp
nvr-1,Main NVR,nvr,,hikvision-nvr,192.168.1.10,3,site-nvr,
cam-1,,camera,nvr-9,unknown,bad address!,0,bad ref,rtsp://u:p@host/
cam-1,Dup,switch,cam-1,hikvision-camera,10.0.0.1,1,,
cam-3,A,camera,nvr-1,hikvision-camera,10.0.0.3,4,,
cam-4,B,camera,nvr-1,hikvision-camera,10.0.0.4,4,,
`
	_, err = importCSV(strings.NewReader(bad), profiles)
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("expected validation error, got %v", err)
	}
	joined := strings.Join(ve.Problems, "\n")
	for _, want := range []string{"line 2: an nvr cannot", "line 3: name required", "unknown profile", "invalid address", "invalid credential_ref", "channel must be", "without credentials", "duplicate id", "kind must be", "is not an nvr", "channel 4 of nvr-1 already used"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "u:p") {
		t.Error("rtsp credentials echoed in errors")
	}
	if _, err := importCSV(strings.NewReader("id,name\nx,y\n"), nil); err == nil {
		t.Fatal("missing columns accepted")
	}
}

func TestVaultCommand(t *testing.T) {
	vpath := filepath.Join(t.TempDir(), "v.json")
	var out, errOut bytes.Buffer
	if err := run([]string{"vault", "-vault", vpath, "-set", "nvr-1", "-user", "op"}, strings.NewReader("pw-123\n"), &out, &errOut); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := run([]string{"vault", "-vault", vpath, "-list"}, nil, &out, &errOut); err != nil || out.String() != "nvr-1\n" {
		t.Fatalf("%q %v", out.String(), err)
	}
	store, _ := vault.Open(vpath)
	if c, err := store.Get("nvr-1"); err != nil || c.Password != "pw-123" || c.Username != "op" {
		t.Fatal("stored credential mismatch")
	}
	if err := run([]string{"vault", "-vault", vpath, "-delete", "nvr-1"}, nil, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"vault", "-vault", vpath, "-set", "x", "-user", "u"}, strings.NewReader(""), &out, &errOut); err == nil {
		t.Fatal("empty password accepted")
	}
}

func TestScanRequiresMode(t *testing.T) {
	var out, errOut bytes.Buffer
	if err := run(nil, nil, &out, &errOut); err == nil {
		t.Fatal("no mode accepted")
	}
	if err := run([]string{"-cidr", "8.8.8.0/24"}, nil, &out, &errOut); err == nil || !strings.Contains(err.Error(), "not a private") {
		t.Fatalf("public range: %v", err)
	}
}
