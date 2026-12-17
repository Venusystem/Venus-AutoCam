package edge

import (
	"context"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Venusystem/venus-guard/internal/edge/tokenstore"
	"github.com/Venusystem/venus-guard/internal/model"
)

func eventually(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// device is a loopback TCP listener standing in for a camera/NVR port; it
// can be stopped and restarted on the same port to simulate an outage.
type device struct {
	t    *testing.T
	addr string
	ln   net.Listener
}

func newDevice(t *testing.T) *device {
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	d := &device{t: t, addr: ln.Addr().String(), ln: ln}
	go d.accept(ln)
	t.Cleanup(func() { d.stop() })
	return d
}

func (d *device) accept(ln net.Listener) {
	for {
		c, e := ln.Accept()
		if e != nil {
			return
		}
		c.Close()
	}
}

func (d *device) port() int {
	_, p, _ := net.SplitHostPort(d.addr)
	n, _ := strconv.Atoi(p)
	return n
}

func (d *device) stop() {
	if d.ln != nil {
		d.ln.Close()
		d.ln = nil
	}
}

func (d *device) start() {
	ln, e := net.Listen("tcp", d.addr)
	if e != nil {
		d.t.Fatal(e)
	}
	d.ln = ln
	go d.accept(ln)
}

func e2eConfig(t *testing.T, cloudURL string, port int) (model.Config, []model.Profile) {
	dir := t.TempDir()
	profiles := []model.Profile{{ID: "sim", Checks: []model.Check{{
		ID: "connectivity", Type: "tcp", Port: port, Interval: 1, Timeout: 1, Failures: 1, Recoveries: 1, Enabled: true,
	}}}}
	c := model.Config{
		CloudURL: cloudURL,
		Database: filepath.Join(dir, "edge.db"),
		Devices: []model.Device{
			{ID: "nvr-01", Name: "NVR", Kind: "nvr", Profile: "sim", Address: "127.0.0.1"},
			{ID: "cam-01", Name: "Cam", Kind: "camera", ParentID: "nvr-01", Profile: "sim", Address: "127.0.0.1"},
		},
	}
	return c, profiles
}

func fastOptions(creds *Credentials) Options {
	return Options{
		Version:           "1.0.0-test",
		Credentials:       creds,
		HeartbeatInterval: 100 * time.Millisecond,
		FlushInterval:     100 * time.Millisecond,
		CompactInterval:   100 * time.Millisecond,
		BackoffBase:       50 * time.Millisecond,
		Unit:              100 * time.Millisecond,
	}
}

func countStatus(evs []model.Event, device, status string) int {
	n := 0
	for _, ev := range evs {
		if ev.DeviceID == device && ev.Status == status {
			n++
		}
	}
	return n
}

// TestEndToEndEnrollHeartbeatOfflineReplay proves: enroll -> heartbeat ->
// events -> token rotation -> cloud outage with local buffering -> device
// outage and recovery recorded while offline -> ordered replay without
// duplicates.
func TestEndToEndEnrollHeartbeatOfflineReplay(t *testing.T) {
	cloud := newFakeCloud(t)
	dev := newDevice(t)
	c, p := e2eConfig(t, cloud.srv.URL, dev.port())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Enroll.
	id, e := Enroll(ctx, c, "CODE-1", EnrollOptions{Version: "1.0.0-test", Hostname: "site-pc"})
	if e != nil || id != "agent-1" {
		t.Fatalf("enroll: %q %v", id, e)
	}
	if _, e = Enroll(ctx, c, "CODE-1", EnrollOptions{Version: "1.0.0-test"}); e == nil || !strings.Contains(e.Error(), "already enrolled") {
		t.Fatalf("second enroll must be refused: %v", e)
	}
	set := tokenstore.Open(TokenPath(c))
	creds, e := LoadCredentials(set, "")
	if e != nil {
		t.Fatal(e)
	}
	firstToken := creds.Token()

	done := make(chan error, 1)
	go func() { done <- Run(ctx, c, p, fastOptions(creds)) }()

	// Heartbeat and initial PASS events.
	eventually(t, 10*time.Second, "heartbeats and PASS events", func() bool {
		hb, evs, _, _ := cloud.snapshot()
		return hb >= 2 && countStatus(evs, "nvr-01", model.Pass) == 1 && countStatus(evs, "cam-01", model.Pass) == 1
	})
	cloud.mu.Lock()
	hb := cloud.heartbeats[len(cloud.heartbeats)-1]
	cloud.mu.Unlock()
	if hb.Version != "1.0.0-test" || hb.Devices != 2 || hb.Checks != 2 || hb.HeapBytes == 0 {
		t.Fatalf("heartbeat body %+v", hb)
	}

	// Rotation: old token stays valid until the new one is used once.
	cloud.set(func(f *fakeCloud) { f.rotateNext = true })
	eventually(t, 10*time.Second, "rotation completes", func() bool {
		cloud.mu.Lock()
		defer cloud.mu.Unlock()
		return cloud.rotations == 1 && !cloud.tokens[firstToken] && len(cloud.pendingRot) == 0
	})
	eventually(t, 5*time.Second, "rotated token stored", func() bool {
		stored, e := set.Main.Load()
		return e == nil && stored != firstToken && stored == creds.Token()
	})
	if _, e := set.Pending.Load(); e == nil {
		t.Fatal("pending token file should be removed after promotion")
	}

	// Cloud outage, then device outage and recovery while offline.
	cloud.set(func(f *fakeCloud) { f.offline = true })
	_, before, _, _ := cloud.snapshot()
	dev.stop()
	local, e := OpenStore(ctx, c.Database) // second reader on the same file
	if e != nil {
		t.Fatal(e)
	}
	defer local.Close()
	eventually(t, 10*time.Second, "FAIL events buffered locally", func() bool {
		n, _ := local.Depth(ctx)
		return n >= 2
	})
	dev.start()
	eventually(t, 10*time.Second, "recovery events buffered locally", func() bool {
		n, _ := local.Depth(ctx)
		return n >= 4
	})
	if _, evs, _, _ := cloud.snapshot(); len(evs) != len(before) {
		t.Fatal("events delivered while cloud offline")
	}
	if v, _ := local.Get(ctx, kvHeartbeatRes); !strings.Contains(v, "server error") {
		t.Fatalf("heartbeat status not recorded: %q", v)
	}

	// Cloud returns: replay in order, no duplicates, queue drained.
	cloud.set(func(f *fakeCloud) { f.offline = false })
	eventually(t, 15*time.Second, "replay drains queue", func() bool {
		n, _ := local.Depth(ctx)
		_, evs, _, _ := cloud.snapshot()
		return n == 0 && countStatus(evs, "nvr-01", model.Fail) >= 1 && countStatus(evs, "cam-01", model.Pass) >= 2
	})
	_, evs, dups, outOfOrder := cloud.snapshot()
	if dups != 0 || outOfOrder {
		t.Fatalf("duplicates=%d outOfOrder=%v", dups, outOfOrder)
	}
	for i := 1; i < len(evs); i++ {
		if evs[i].Seq <= evs[i-1].Seq {
			t.Fatalf("seq not increasing at %d: %d then %d", i, evs[i-1].Seq, evs[i].Seq)
		}
	}
	// Per device the replayed history is PASS, FAIL, PASS.
	for _, d := range []string{"nvr-01", "cam-01"} {
		var hist []string
		for _, ev := range evs {
			if ev.DeviceID == d {
				hist = append(hist, ev.Status)
			}
		}
		if strings.Join(hist, ",") != "PASS,FAIL,PASS" {
			t.Fatalf("%s history %v", d, hist)
		}
	}
	t.Logf("delivered %d events, 0 duplicates; history PASS,FAIL,PASS per device", len(evs))

	cancel()
	if e := <-done; e != nil {
		t.Fatalf("Run returned %v", e)
	}
}

// A stalled event POST must not delay heartbeats.
func TestHeartbeatIndependentOfStalledFlush(t *testing.T) {
	cloud := newFakeCloud(t)
	cloud.set(func(f *fakeCloud) { f.tokens["static"] = true; f.eventsDelay = 10 * time.Second })
	dev := newDevice(t)
	c, p := e2eConfig(t, cloud.srv.URL, dev.port())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, c, p, fastOptions(StaticCredentials("static"))) }()
	time.Sleep(1500 * time.Millisecond)
	hb, evs, _, _ := cloud.snapshot()
	cancel()
	<-done
	if len(evs) != 0 {
		t.Fatal("events should still be stalled")
	}
	// 100ms interval over ~1.5s: expect well over 5 heartbeats.
	if hb < 8 {
		t.Fatalf("only %d heartbeats while flush stalled", hb)
	}
	t.Logf("%d heartbeats in 1.5s while event POST stalled", hb)
}

// 401 and 403 keep local monitoring and buffering running, with backoff.
func TestRejectedAndSuspendedKeepMonitoring(t *testing.T) {
	for _, status := range []int{401, 403} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			cloud := newFakeCloud(t)
			cloud.set(func(f *fakeCloud) { f.status = status })
			dev := newDevice(t)
			c, p := e2eConfig(t, cloud.srv.URL, dev.port())
			ctx, cancel := context.WithCancel(context.Background())
			opts := fastOptions(StaticCredentials("whatever"))
			opts.BackoffBase = 400 * time.Millisecond
			done := make(chan error, 1)
			go func() { done <- Run(ctx, c, p, opts) }()
			local, e := OpenStore(ctx, c.Database)
			if e != nil {
				t.Fatal(e)
			}
			defer local.Close()
			eventually(t, 5*time.Second, "events buffered", func() bool {
				n, _ := local.Depth(ctx)
				return n >= 2
			})
			dev.stop()
			eventually(t, 5*time.Second, "FAIL buffered while cloud refuses", func() bool {
				n, _ := local.Depth(ctx)
				return n >= 4
			})
			time.Sleep(time.Second)
			cancel()
			if e := <-done; e != nil {
				t.Fatal(e)
			}
			// Backoff: without it, 100ms heartbeats would make ~20+ attempts.
			cloud.mu.Lock()
			accepted, attempts := len(cloud.heartbeats), cloud.attempts["/v1/agent/heartbeat"]
			cloud.mu.Unlock()
			if accepted != 0 || attempts > 10 {
				t.Fatalf("accepted=%d attempts=%d; expected backoff", accepted, attempts)
			}
			t.Logf("HTTP %d: %d heartbeat attempts with backoff; local events kept buffering", status, attempts)
			res, _ := local.Get(context.Background(), kvHeartbeatRes)
			want := map[int]string{401: "rejected (401)", 403: "suspended (403)"}[status]
			if !strings.HasPrefix(res, want) {
				t.Fatalf("heartbeat result %q want prefix %q", res, want)
			}
		})
	}
}

// The installer writes a config with no devices; the agent must still
// start, open the vault and heartbeat.
func TestZeroDevicesStillHeartbeats(t *testing.T) {
	cloud := newFakeCloud(t)
	cloud.set(func(f *fakeCloud) { f.tokens["static"] = true })
	c := model.Config{CloudURL: cloud.srv.URL, Database: filepath.Join(t.TempDir(), "edge.db")}
	if e := model.Validate(c, nil); e != nil {
		t.Fatalf("empty device list must validate: %v", e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, c, nil, fastOptions(StaticCredentials("static"))) }()
	eventually(t, 5*time.Second, "heartbeat with zero devices", func() bool {
		cloud.mu.Lock()
		defer cloud.mu.Unlock()
		return len(cloud.heartbeats) >= 2 && cloud.heartbeats[0].Devices == 0 && cloud.heartbeats[0].Checks == 0
	})
	cancel()
	if e := <-done; e != nil {
		t.Fatal(e)
	}
}
