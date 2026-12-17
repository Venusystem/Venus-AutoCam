package checks

import (
	"context"
	"encoding/json"
	"net/url"
	"os/exec"
	"strings"

	"github.com/Venusystem/venus-guard/internal/model"
)

// rtspURL builds the stream URL with credentials from the vault.
//
// Credential exposure: ffprobe/ffmpeg accept RTSP credentials only as URL
// userinfo (there is no stdin/env/file option for the rtsp protocol), so the
// password is present in the child process's command line for the few seconds
// the probe runs. On Windows, other processes running as the SAME account,
// SYSTEM and administrators can read another process's command line (e.g. via
// WMI/Process Explorer); standard users cannot read processes of a different
// account. On Linux /proc/<pid>/cmdline is world-readable unless /proc is
// mounted with hidepid. Mitigations: run the agent as a dedicated low-privilege
// account, use a view-only device account for streaming, and never log the
// command or URL (this code returns fixed details and discards stderr).
//
// Resolution: the device's own CredentialRef, else — for a camera whose RTSP
// URL points at its parent NVR — the NVR's CredentialRef.
func (a Adapter) rtspURL(d model.Device) (string, model.Result, bool) {
	if d.RTSP == "" {
		return "", result(model.Unknown, "No RTSP URL configured"), false
	}
	u, err := url.Parse(d.RTSP)
	if err != nil || u.Scheme != "rtsp" || u.Host == "" {
		return "", result(model.Unknown, "Invalid RTSP URL configuration"), false
	}
	if u.User != nil {
		return "", result(model.Unknown, "RTSP URL must not embed credentials; use credential_ref"), false
	}
	owner := d
	if d.CredentialRef == "" && d.ParentID != "" && a.Devices != nil {
		if p, ok := a.Devices.Device(d.ParentID); ok && p.Address == u.Hostname() {
			owner = p
		}
	}
	cred, detail := a.credentialFor(owner)
	if detail != "" {
		return "", result(model.Unknown, detail), false
	}
	if cred != nil {
		u.User = url.UserPassword(cred.Username, cred.Password)
	}
	return u.String(), model.Result{}, true
}

func binary(configured, def string) (string, bool) {
	if configured == "" {
		configured = def
	}
	_, err := exec.LookPath(configured)
	return configured, err == nil
}

// video decodes at least one frame with ffprobe. Frames must be decoded, not
// merely advertised in SDP.
func (a Adapter) video(ctx context.Context, d model.Device) model.Result {
	streamURL, r, ok := a.rtspURL(d)
	if !ok {
		return r
	}
	bin, found := binary(a.FFprobe, "ffprobe")
	if !found {
		return result(model.Unknown, "FFprobe not installed")
	}
	// Bounded by the scheduler's per-check deadline via ctx.
	cmd := exec.CommandContext(ctx, bin, "-v", "error", "-rtsp_transport", "tcp", "-read_intervals", "%+3",
		"-select_streams", "v:0", "-show_frames", "-show_entries", "frame=media_type", "-of", "json", streamURL)
	out, err := cmd.Output() // stderr discarded: it may echo the URL
	if err != nil {
		return result(model.Fail, "Video probe failed or timed out")
	}
	var frames struct {
		Frames []struct {
			MediaType string `json:"media_type"`
		} `json:"frames"`
	}
	if json.Unmarshal(out, &frames) != nil {
		return result(model.Unknown, "Invalid FFprobe output")
	}
	for _, f := range frames.Frames {
		if strings.EqualFold(f.MediaType, "video") {
			return result(model.Pass, "Decoded video frame")
		}
	}
	return result(model.Fail, "No decoded video frame")
}
