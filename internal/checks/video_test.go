package checks

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Venusystem/venus-guard/internal/model"
)

func TestMeanAbsDiff(t *testing.T) {
	a := []byte{0, 10, 20, 30}
	b := []byte{0, 12, 18, 30}
	if d, err := MeanAbsDiff(a, b); err != nil || d != 1 {
		t.Fatalf("%v %v", d, err)
	}
	if _, err := MeanAbsDiff(a, b[:2]); err == nil {
		t.Fatal("size mismatch accepted")
	}
	if r := interpretFrozen(a, a, 0.5); r.Status != model.Fail {
		t.Fatalf("%+v", r)
	}
	if r := interpretFrozen(a, b, 0.5); r.Status != model.Pass {
		t.Fatalf("%+v", r)
	}
}

func TestRTSPURLCredentials(t *testing.T) {
	a := Adapter{
		Creds: mapCreds{"nvr": {Username: "viewer", Password: "p@ss:w/rd"}},
		Devices: NewDeviceMap([]model.Device{
			{ID: "nvr", Kind: "nvr", Address: "192.0.2.10", CredentialRef: "nvr"},
		}),
	}
	cam := model.Device{ID: "c", Kind: "camera", ParentID: "nvr", RTSP: "rtsp://192.0.2.10:554/Streaming/Channels/301"}
	u, _, ok := a.rtspURL(cam)
	if !ok || !strings.HasPrefix(u, "rtsp://viewer:p%40ss%3Aw%2Frd@192.0.2.10:554/") {
		t.Fatalf("parent credential not applied: ok=%v", ok)
	}
	cam.RTSP = "rtsp://192.0.2.99/stream"
	if u, _, _ := a.rtspURL(cam); strings.Contains(u, "viewer") {
		t.Fatal("parent credential leaked to a different host")
	}
	cam.RTSP = "rtsp://admin:x@192.0.2.10/"
	if _, r, ok := a.rtspURL(cam); ok || r.Status != model.Unknown || strings.Contains(r.Detail, "admin") {
		t.Fatalf("embedded credentials must be refused without echo: %+v", r)
	}
	cam.RTSP = "rtsp://192.0.2.10/"
	cam.CredentialRef = "absent"
	if _, r, ok := a.rtspURL(cam); ok || r.Status != model.Unknown {
		t.Fatalf("%+v", r)
	}
	if _, r, ok := (Adapter{}).rtspURL(model.Device{}); ok || r.Status != model.Unknown {
		t.Fatalf("%+v", r)
	}
}

func makeVideo(t *testing.T, source string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "clip.mkv")
	cmd := exec.Command("ffmpeg", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", source, "-t", "6", "-c:v", "mpeg4", "-q:v", "3", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg generate: %v %s", err, out)
	}
	return path
}

func TestGrabFramesFromFile(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	moving := makeVideo(t, "testsrc2=size=320x240:rate=10")
	frames, err := grabFrames(ctx, "ffmpeg", moving, 3*time.Second, 2, frozenWidth, frozenHeight)
	if err != nil {
		t.Fatal(err)
	}
	if r := interpretFrozen(frames[0], frames[1], defaultFrozenThreshold); r.Status != model.Pass {
		t.Fatalf("moving video: %+v", r)
	}
	static := makeVideo(t, "color=c=gray:size=320x240:rate=10")
	frames, err = grabFrames(ctx, "ffmpeg", static, 3*time.Second, 2, frozenWidth, frozenHeight)
	if err != nil {
		t.Fatal(err)
	}
	if r := interpretFrozen(frames[0], frames[1], defaultFrozenThreshold); r.Status != model.Fail {
		t.Fatalf("static video: %+v", r)
	}
}
