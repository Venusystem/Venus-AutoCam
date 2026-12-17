package hikvision

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Venusystem/venus-guard/internal/checks/httpdigest"
	"github.com/Venusystem/venus-guard/internal/model"
)

func res(status, detail string) model.Result { return model.Result{Status: status, Detail: detail} }

// InterpretDeviceInfo: a parsed authenticated DeviceInfo is PASS. Details carry
// model and firmware (not serial numbers, which are inventory data).
func InterpretDeviceInfo(d DeviceInfo) model.Result {
	detail := "Device info received: " + strings.TrimSpace(d.Model)
	if fw := strings.TrimSpace(d.FirmwareVersion); fw != "" {
		detail += " firmware " + fw
	}
	return res(model.Pass, detail)
}

// Channel detect results that are informational while online, or explain an
// offline channel. Values from the ISAPI InputProxyChannelStatus schema.
var detectReasons = map[string]string{
	"connect":                 "connected",
	"connecting":              "connecting",
	"ipcstreamfail":           "camera stream failed",
	"ipcdisconnect":           "camera disconnected",
	"netunreachable":          "network unreachable",
	"notexist":                "camera does not exist",
	"errorusernameorpasswd":   "NVR cannot log in to camera (credentials)",
	"userlocked":              "camera locked the NVR's account",
	"usernotexist":            "camera user does not exist",
	"ipaddrconflictwithdev":   "IP address conflict with NVR",
	"ipaddrconflicwithipc":    "IP address conflict with another camera",
	"oversysbandwidth":        "NVR incoming bandwidth exceeded",
	"domainerror":             "domain name error",
	"ipcstreamtypenotsupport": "stream type not supported",
	"ipcresolutionnotsupport": "resolution not supported",
	"ipcunregistered":         "camera not registered",
	"ipcnotactivated":         "camera not activated",
	"poeportdetecting":        "PoE port detecting",
	"unknownerror":            "unknown error",
}

func detectReason(s string) string {
	s = strings.TrimSpace(s)
	if r, ok := detectReasons[strings.ToLower(s)]; ok {
		return r
	}
	if s == "" {
		return "no reason reported"
	}
	return s
}

// InterpretChannel maps one NVR channel's status to a camera result:
//   - channel absent from the list: UNKNOWN (configuration mismatch)
//   - online=true: PASS
//   - online=false: FAIL with the NVR's reason, including NVR->camera login
//     problems, because the NVR cannot record that camera either way.
func InterpretChannel(l ChannelStatusList, channel int) model.Result {
	ch, ok := l.Find(channel)
	if !ok {
		return res(model.Unknown, fmt.Sprintf("Channel %d not configured on NVR", channel))
	}
	online, parsed := ch.IsOnline()
	if !parsed {
		return res(model.Unknown, fmt.Sprintf("Channel %d: unrecognised online value", channel))
	}
	if online {
		return res(model.Pass, fmt.Sprintf("Channel %d online", channel))
	}
	return res(model.Fail, fmt.Sprintf("Channel %d offline on NVR: %s", channel, detectReason(ch.DetectResult)))
}

// InterpretChannelSummary is the NVR-level view of all IP channels. When
// failOnOffline is true any offline channel makes the NVR result FAIL; when
// false the NVR result is PASS with the offline list in the detail (use this
// when every camera is configured individually, to avoid duplicate alerts).
func InterpretChannelSummary(l ChannelStatusList, failOnOffline bool) model.Result {
	if len(l.Channels) == 0 {
		return res(model.Unknown, "NVR reported no IP channels")
	}
	var offline []string
	unknown := 0
	for _, ch := range l.Channels {
		online, ok := ch.IsOnline()
		switch {
		case !ok:
			unknown++
		case !online:
			offline = append(offline, strings.TrimSpace(ch.ID))
		}
	}
	sortNumeric(offline)
	total := len(l.Channels)
	if len(offline) == 0 {
		if unknown > 0 {
			return res(model.Unknown, fmt.Sprintf("%d of %d channels report an unrecognised state", unknown, total))
		}
		return res(model.Pass, fmt.Sprintf("All %d channels online", total))
	}
	detail := fmt.Sprintf("%d of %d channels offline: %s", len(offline), total, strings.Join(offline, ", "))
	if failOnOffline {
		return res(model.Fail, detail)
	}
	return res(model.Pass, detail)
}

func sortNumeric(ids []string) {
	sort.Slice(ids, func(i, j int) bool {
		a, ea := strconv.Atoi(ids[i])
		b, eb := strconv.Atoi(ids[j])
		if ea == nil && eb == nil {
			return a < b
		}
		return ids[i] < ids[j]
	})
}

// HDD status semantics (ISAPI hdd schema: "ok, unformatted, error, idle,
// mismatch, offline, smartFailed, reparing, formating, notexist..."; the list
// is explicitly open-ended). Our interpretation — UNVERIFIED on hardware:
//
//	ok, idle (spun down / hibernating)            -> healthy
//	error, smartFailed, offline, notexist,
//	mismatch (disk from another device/array),
//	unformatted (cannot record until formatted)   -> FAIL
//	reparing/repairing, formating/formatting      -> UNKNOWN (transient)
//	anything else                                  -> UNKNOWN (undocumented)
//
// Free space is reported but never fails the check: NVRs normally overwrite the
// oldest footage, so a full disk is the expected steady state.
var (
	hddHealthy   = map[string]bool{"ok": true, "idle": true}
	hddFault     = map[string]bool{"error": true, "smartfailed": true, "offline": true, "notexist": true, "mismatch": true, "unformatted": true}
	hddTransient = map[string]bool{"reparing": true, "repairing": true, "formating": true, "formatting": true}
)

// InterpretHDD aggregates all disks into one result.
func InterpretHDD(l HDDList) model.Result {
	if len(l.Disks) == 0 {
		return res(model.Unknown, "No local disks reported (network storage is not evaluated)")
	}
	var faults, transient, unknown []string
	var capacity, free float64
	for _, d := range l.Disks {
		st := strings.TrimSpace(d.Status)
		label := fmt.Sprintf("disk %s %s", strings.TrimSpace(d.ID), st)
		key := strings.ToLower(st)
		switch {
		case hddHealthy[key]:
			capacity += d.Capacity
			free += d.FreeSpace
		case hddFault[key]:
			faults = append(faults, label)
		case hddTransient[key]:
			transient = append(transient, label)
		default:
			unknown = append(unknown, label)
		}
	}
	switch {
	case len(faults) > 0:
		return res(model.Fail, "Storage fault: "+strings.Join(faults, "; "))
	case len(transient) > 0:
		return res(model.Unknown, "Storage maintenance in progress: "+strings.Join(transient, "; "))
	case len(unknown) > 0:
		return res(model.Unknown, "Unrecognised disk status: "+strings.Join(unknown, "; "))
	}
	return res(model.Pass, fmt.Sprintf("%d disk(s) healthy, %.0f GB free of %.0f GB", len(l.Disks), free/1024, capacity/1024))
}

// InterpretRecording turns search evidence into a result. Only fresh segments
// PASS; connectivity alone never implies recording.
func InterpretRecording(ev RecordingEvidence, channel int, freshness time.Duration) model.Result {
	window := freshness.Round(time.Minute)
	switch ev.Outcome {
	case "invalid-track":
		return res(model.Unknown, fmt.Sprintf("Recording track %s rejected by device (channel misconfigured?)", TrackID(channel)))
	case "no-matches":
		return res(model.Fail, fmt.Sprintf("No recording found for channel %d in the last %s", channel, window))
	}
	if ev.Fresh {
		return res(model.Pass, fmt.Sprintf("Recording present for channel %d within the last %s", channel, window))
	}
	if ev.LatestEnd.IsZero() {
		return res(model.Unknown, fmt.Sprintf("Recording segments for channel %d have unparseable times", channel))
	}
	return res(model.Fail, fmt.Sprintf("Latest recording for channel %d ended %s, outside the %s window", channel, ev.LatestEnd.UTC().Format(time.RFC3339), window))
}

// InterpretError maps transport/protocol errors. Authentication, unsupported
// endpoints, TLS policy and malformed responses are UNKNOWN or NOT_SUPPORTED;
// only network-level unreachability is FAIL. Details never include URLs,
// credentials or raw device bodies.
func InterpretError(err error) model.Result {
	var herr *HTTPError
	var certErr *tls.CertificateVerificationError
	var hostErr x509.HostnameError
	var authorityErr x509.UnknownAuthorityError
	var invalidErr x509.CertificateInvalidError
	switch {
	case errors.Is(err, httpdigest.ErrAuthFailed):
		return res(model.Unknown, "Authentication failed")
	case errors.Is(err, httpdigest.ErrAuthBackoff):
		return res(model.Unknown, "Authentication failed recently; retry suppressed to avoid device lockout")
	case errors.Is(err, httpdigest.ErrUnsupportedChallenge):
		return res(model.Unknown, "Device offered no supported Digest authentication")
	case errors.As(err, &herr):
		switch {
		case herr.NotSupported():
			return res(model.Unsupported, "Endpoint not supported by device")
		case herr.StatusCode == 401:
			return res(model.Unknown, "Authentication required; no credential configured")
		case herr.StatusCode == 403:
			return res(model.Unknown, "Access denied; account lacks permission")
		default:
			return res(model.Unknown, fmt.Sprintf("Device returned HTTP %d", herr.StatusCode))
		}
	case errors.Is(err, ErrTooLarge):
		return res(model.Unknown, "Device response exceeded size limit")
	case errors.Is(err, ErrRedirect):
		return res(model.Unknown, "Device redirected; redirects are not followed (check scheme/port)")
	case errors.Is(err, ErrPinMismatch):
		return res(model.Unknown, "TLS certificate does not match pinned fingerprint")
	case errors.As(err, &certErr), errors.As(err, &hostErr), errors.As(err, &authorityErr), errors.As(err, &invalidErr):
		return res(model.Unknown, "TLS certificate verification failed (check CA/pin configuration)")
	case IsNetworkError(err):
		return res(model.Fail, "Device unreachable")
	}
	return res(model.Unknown, "Unexpected device response")
}

// IsNetworkError reports dial failures, resets and timeouts: the conditions
// that indicate a device is genuinely unreachable.
func IsNetworkError(err error) bool {
	var opErr *net.OpError
	if errors.As(err, &opErr) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
