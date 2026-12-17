// Package checks runs one health check against one device and interprets the
// outcome as PASS / FAIL / UNKNOWN / NOT_SUPPORTED.
//
// Rule: authentication failures, unsupported endpoints and misconfiguration are
// UNKNOWN or NOT_SUPPORTED, never FAIL. Only genuine device faults or
// unreachability are FAIL. Connectivity never implies recording health.
package checks

import (
	"context"
	"net"
	"strconv"
	"time"

	"github.com/Venusystem/venus-guard/internal/checks/hikvision"
	"github.com/Venusystem/venus-guard/internal/model"
)

// Runner probes a device for one check.
type Runner interface {
	Probe(context.Context, model.Device, model.Check) model.Result
}

// Adapter implements Runner for all supported check types. The zero value
// works for credential-free checks; set the optional fields to enable
// authenticated and parent-NVR checks.
type Adapter struct {
	// FFprobe / FFmpeg binaries; default to "ffprobe" / "ffmpeg" on PATH.
	FFprobe string
	FFmpeg  string
	// Creds resolves model.Device.CredentialRef (typically VaultSource(store)).
	Creds CredentialSource
	// Devices resolves a camera's ParentID so channel/recording checks can
	// query the parent NVR with the NVR's address and credential.
	Devices DeviceDirectory
	// TLS holds per-device HTTPS policy keyed by device ID. A device with a
	// policy is contacted over HTTPS.
	TLS map[string]hikvision.TLSPolicy
	// Sessions caches per-device API clients so Digest nonces and the
	// authentication-failure backoff persist across probes. Strongly
	// recommended for the agent: without it every probe re-handshakes and a
	// wrong password is retried on every interval.
	Sessions *Sessions
	// Now overrides the clock (tests).
	Now func() time.Time
}

func result(s, d string) model.Result { return model.Result{Status: s, Detail: d} }

func (a Adapter) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

// Probe runs check c against device d.
func (a Adapter) Probe(ctx context.Context, d model.Device, c model.Check) model.Result {
	switch c.Type {
	case model.CheckTCP:
		return tcpProbe(ctx, d, c)
	case model.CheckISAPI:
		return a.deviceInfo(ctx, d, c)
	case model.CheckHikChannel:
		return a.channelStatus(ctx, d, c)
	case model.CheckHikDisk:
		return a.diskHealth(ctx, d, c)
	case model.CheckRecording:
		return a.recording(ctx, d, c)
	case model.CheckVideoLoss:
		return videoLoss()
	case model.CheckRTSP:
		return a.video(ctx, d)
	case model.CheckFrozenVideo:
		return a.frozen(ctx, d, c)
	case model.CheckONVIF:
		return a.onvifProbe(ctx, d, c)
	default:
		return result(model.Unsupported, "Adapter capability not implemented")
	}
}

func tcpProbe(ctx context.Context, d model.Device, c model.Check) model.Result {
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(d.Address, strconv.Itoa(c.Port)))
	if err != nil {
		return result(model.Fail, "TCP connection failed")
	}
	conn.Close()
	return result(model.Pass, "TCP reachable")
}

// videoLoss: Hikvision exposes video loss as an alarm event (alertStream /
// event triggers), not as a documented pollable status resource that we could
// verify. Subscribing to the continuous alert stream conflicts with the
// "no continuous ingestion" rule, so the check is explicitly not supported.
// Channel status (NVR) and frozen-video cover the observable failure modes.
func videoLoss() model.Result {
	return result(model.Unsupported, "Video-loss status polling not supported; use channel status or frozen-video")
}
