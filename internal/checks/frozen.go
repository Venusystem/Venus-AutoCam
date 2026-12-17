package checks

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/Venusystem/venus-guard/internal/model"
)

// Frozen-video detection compares two small grayscale frames captured a few
// seconds apart. A mean absolute pixel difference below the threshold is
// reported as frozen.
//
// FALSE-POSITIVE RISK: a genuinely static scene (empty corridor at night,
// camera without on-screen clock) with a clean encoder can produce nearly
// identical frames. Hikvision's OSD clock changes every second and usually
// keeps the difference above zero, but downscaling dilutes it. The check is
// therefore disabled by default in profiles, uses a conservative default
// threshold, and should only be enabled per camera after UAT on that scene.
// Recommended failure_threshold >= 3 so a single static moment never alerts.
const (
	defaultFrozenGap       = 3 * time.Second
	defaultFrozenThreshold = 0.5 // mean |Δ| on a 0–255 scale
	frozenWidth            = 160
	frozenHeight           = 90
)

// MeanAbsDiff returns the mean absolute difference of two equal-length 8-bit
// grayscale frames, on a 0–255 scale.
func MeanAbsDiff(a, b []byte) (float64, error) {
	if len(a) != len(b) || len(a) == 0 {
		return 0, errors.New("frames must be non-empty and equal size")
	}
	var sum uint64
	for i := range a {
		d := int(a[i]) - int(b[i])
		if d < 0 {
			d = -d
		}
		sum += uint64(d)
	}
	return float64(sum) / float64(len(a)), nil
}

// grabFrames decodes `count` frames at least `gap` apart from input, scaled to
// w×h grayscale, using ffmpeg's select filter and raw output on stdout. The
// variable-frame-rate output mode (-fps_mode vfr, ffmpeg >= 5.1) is required:
// with constant-rate output ffmpeg would duplicate frames to fill the gap and
// every stream would look frozen.
func grabFrames(ctx context.Context, ffmpeg, input string, gap time.Duration, count, w, h int) ([][]byte, error) {
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error"}
	if strings.HasPrefix(input, "rtsp://") {
		args = append(args, "-rtsp_transport", "tcp")
	}
	secs := strconv.FormatFloat(gap.Seconds(), 'f', 3, 64)
	filter := fmt.Sprintf("select='isnan(prev_selected_t)+gte(t-prev_selected_t\\,%s)',scale=%d:%d,format=gray", secs, w, h)
	args = append(args, "-i", input, "-an", "-sn", "-dn", "-vf", filter, "-fps_mode", "vfr",
		"-frames:v", strconv.Itoa(count), "-f", "rawvideo", "-pix_fmt", "gray", "pipe:1")
	out, err := exec.CommandContext(ctx, ffmpeg, args...).Output() // stderr discarded
	if err != nil {
		return nil, errors.New("ffmpeg frame capture failed")
	}
	size := w * h
	if len(out) != size*count {
		return nil, fmt.Errorf("captured %d bytes, want %d", len(out), size*count)
	}
	frames := make([][]byte, count)
	for i := range frames {
		frames[i] = out[i*size : (i+1)*size]
	}
	return frames, nil
}

func (a Adapter) frozen(ctx context.Context, d model.Device, c model.Check) model.Result {
	opts := parseOptions(c.Path)
	streamURL, r, ok := a.rtspURL(d)
	if !ok {
		return r
	}
	bin, found := binary(a.FFmpeg, "ffmpeg")
	if !found {
		return result(model.Unknown, "FFmpeg not installed")
	}
	gap := opts.duration("gap", defaultFrozenGap, time.Second, 30*time.Second)
	threshold := opts.float("threshold", defaultFrozenThreshold, 0, 255)
	frames, err := grabFrames(ctx, bin, streamURL, gap, 2, frozenWidth, frozenHeight)
	if err != nil {
		// Stream availability is the rtsp check's job; do not double-report.
		return result(model.Unknown, "Could not capture frames for freeze analysis")
	}
	return interpretFrozen(frames[0], frames[1], threshold)
}

func interpretFrozen(a, b []byte, threshold float64) model.Result {
	mad, err := MeanAbsDiff(a, b)
	if err != nil {
		return result(model.Unknown, "Frame comparison failed")
	}
	if mad < threshold {
		return result(model.Fail, fmt.Sprintf("Video appears frozen (frame difference %.2f below %.2f)", mad, threshold))
	}
	return result(model.Pass, fmt.Sprintf("Video changing (frame difference %.2f)", mad))
}
