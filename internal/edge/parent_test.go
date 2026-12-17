package edge

import (
	"context"
	"testing"
	"time"

	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/monitor"
)

type noRunner struct{}

func (noRunner) Probe(context.Context, model.Device, model.Check) model.Result {
	return model.Result{Status: model.Unsupported}
}

func parentFixture() (model.Config, []model.Profile) {
	ck := func(id, typ string) model.Check {
		return model.Check{ID: id, Type: typ, Interval: 1, Timeout: 1, Failures: 1, Recoveries: 1, Enabled: true}
	}
	profiles := []model.Profile{
		{ID: "nvr", Checks: []model.Check{ck("connectivity", "tcp")}},
		{ID: "cam", Checks: []model.Check{
			ck("connectivity", "tcp"),
			ck("video", "rtsp"),
			ck("onvif", "onvif"),
			ck("channel", "hikvision-channel-status"),
			ck("recording", "recording-search"),
			ck("video-loss", "video-loss"),
		}},
	}
	c := model.Config{
		CloudURL: "http://127.0.0.1:1",
		Database: ":memory:",
		Devices: []model.Device{
			{ID: "nvr-01", Name: "NVR", Kind: "nvr", Profile: "nvr", Address: "127.0.0.1"},
			{ID: "cam-01", Name: "Cam", Kind: "camera", ParentID: "nvr-01", Profile: "cam", Address: "127.0.0.1"},
			{ID: "cam-02", Name: "Standalone", Kind: "camera", Profile: "cam", Address: "127.0.0.1"},
		},
	}
	return c, profiles
}

func taskFor(c model.Config, p []model.Profile, dev, check string) monitor.Task {
	for _, t := range BuildTasks(c, p) {
		if t.Device.ID == dev && t.Check.ID == check {
			return t
		}
	}
	panic("no task " + dev + "/" + check)
}

func TestParentNVRFailMakesViaNVRChecksUnknown(t *testing.T) {
	ctx := context.Background()
	c, p := parentFixture()
	store := openMem(t)
	a, e := newAgent(ctx, c, p, Options{Credentials: StaticCredentials("t"), Runner: noRunner{}}, store)
	if e != nil {
		t.Fatal(e)
	}
	nvrConn := taskFor(c, p, "nvr-01", "connectivity")
	save := func(task monitor.Task, status string) {
		t.Helper()
		if e := a.consume(monitor.Outcome{Task: task, Result: model.Result{Status: status, Detail: "probe"}, At: time.Now()}); e != nil {
			t.Fatal(e)
		}
	}

	// NVR healthy: nothing skipped.
	save(nvrConn, model.Pass)
	if _, skip := a.skip(taskFor(c, p, "cam-01", "recording")); skip {
		t.Fatal("must not skip while NVR is PASS")
	}

	save(nvrConn, model.Fail)
	for _, id := range []string{"channel", "recording", "video-loss"} {
		r, skip := a.skip(taskFor(c, p, "cam-01", id))
		if !skip || r.Status != model.Unknown || r.Detail != ParentUnavailableDetail {
			t.Errorf("%s: want UNKNOWN %q, got skip=%v %+v", id, ParentUnavailableDetail, skip, r)
		}
	}
	for _, id := range []string{"connectivity", "video", "onvif"} {
		if _, skip := a.skip(taskFor(c, p, "cam-01", id)); skip {
			t.Errorf("direct check %s must still run", id)
		}
	}
	// A camera without a parent is unaffected.
	if _, skip := a.skip(taskFor(c, p, "cam-02", "recording")); skip {
		t.Error("camera without parent must not be gated")
	}

	// In-flight FAIL raced with NVR failure: stored as UNKNOWN.
	save(taskFor(c, p, "cam-01", "channel"), model.Fail)
	// Direct check FAIL stays FAIL.
	save(taskFor(c, p, "cam-01", "connectivity"), model.Fail)
	states := map[string]CheckRow{}
	rows, _ := store.States(ctx)
	for _, r := range rows {
		states[r.DeviceID+"/"+r.CheckID] = r
	}
	if r := states["cam-01/channel"]; r.State.Status != model.Unknown || r.Detail != ParentUnavailableDetail {
		t.Fatalf("channel state %+v", r)
	}
	if r := states["cam-01/connectivity"]; r.State.Status != model.Fail {
		t.Fatalf("direct connectivity state %+v", r)
	}
	evs, _ := store.Pending(ctx, 100)
	var sawUnknown bool
	for _, ev := range evs {
		if ev.DeviceID == "cam-01" && ev.CheckID == "channel" {
			if ev.Status == model.Fail {
				t.Fatal("via-NVR FAIL leaked to the outbox while NVR down")
			}
			sawUnknown = ev.Status == model.Unknown && ev.Detail == ParentUnavailableDetail
		}
	}
	if !sawUnknown {
		t.Fatal("expected UNKNOWN parent-unavailable event")
	}

	// State survives a restart.
	b, e := newAgent(ctx, c, p, Options{Credentials: StaticCredentials("t"), Runner: noRunner{}}, store)
	if e != nil {
		t.Fatal(e)
	}
	if _, skip := b.skip(taskFor(c, p, "cam-01", "recording")); !skip {
		t.Fatal("parent FAIL state not restored from check_state")
	}

	// NVR recovers: via-NVR checks run again.
	save(nvrConn, model.Pass)
	if _, skip := a.skip(taskFor(c, p, "cam-01", "recording")); skip {
		t.Fatal("must resume after NVR recovers")
	}
	if o := a.gateParent(monitor.Outcome{Task: taskFor(c, p, "cam-01", "channel"), Result: model.Result{Status: model.Fail}}); o.Result.Status != model.Fail {
		t.Fatal("FAIL must pass through when NVR is up")
	}
}

func TestNewAdapterWiresVaultDevicesAndTLS(t *testing.T) {
	dir := t.TempDir()
	c, _ := parentFixture()
	c.Database = dir + "/edge.db"
	c.FFmpeg = "/opt/ffmpeg"
	c.DeviceTLS = map[string]model.DeviceTLS{"nvr-01": {CAFile: "ca.pem", PinSHA256: "ab"}}
	a, e := NewAdapter(c)
	if e != nil {
		t.Fatal(e)
	}
	if a.Creds == nil || a.Sessions == nil || a.FFmpeg != "/opt/ffmpeg" {
		t.Fatalf("adapter not wired: %+v", a)
	}
	if d, ok := a.Devices.Device("nvr-01"); !ok || d.Kind != "nvr" {
		t.Fatal("device directory missing NVR")
	}
	if p := a.TLS["nvr-01"]; p.CAFile != "ca.pem" || p.PinSHA256 != "ab" {
		t.Fatalf("tls policy %+v", p)
	}
	if VaultPath(c) != dir+"/vault.json" {
		t.Fatalf("default vault path %s", VaultPath(c))
	}
}
