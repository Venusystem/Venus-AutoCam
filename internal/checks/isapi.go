package checks

import (
	"context"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/Venusystem/venus-guard/internal/checks/hikvision"
	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/vault"
)

// Sessions caches ISAPI clients per target device, endpoint and credential.
type Sessions struct {
	mu      sync.Mutex
	entries map[string]*session
}

type session struct {
	cred   vault.Credential
	hasCrd bool
	client *hikvision.Client
}

// NewSessions returns an empty client cache.
func NewSessions() *Sessions { return &Sessions{entries: map[string]*session{}} }

// isapiTarget is the device an ISAPI request is sent to plus the channel of
// interest (0 for device-level checks).
type isapiTarget struct {
	device  model.Device
	channel int
	viaNVR  bool
}

// resolveTarget routes channel-scoped checks for NVR-recorded cameras to the
// parent NVR. A camera with ParentID uses the NVR's address, port, TLS policy
// and credential, and its own Channel number.
func (a Adapter) resolveTarget(d model.Device) (isapiTarget, string) {
	if d.ParentID == "" {
		return isapiTarget{device: d, channel: d.Channel}, ""
	}
	if a.Devices == nil {
		return isapiTarget{}, "Parent NVR lookup not configured"
	}
	parent, ok := a.Devices.Device(d.ParentID)
	if !ok {
		return isapiTarget{}, "Parent NVR not found in configuration"
	}
	if d.Channel < 1 {
		return isapiTarget{}, "Camera has no NVR channel configured"
	}
	return isapiTarget{device: parent, channel: d.Channel, viaNVR: true}, ""
}

// client returns a (possibly cached) ISAPI client for the target device.
func (a Adapter) client(target model.Device, c model.Check, opts options) (*hikvision.Client, model.Result, bool) {
	cred, detail := a.credentialFor(target)
	if detail != "" {
		return nil, result(model.Unknown, detail), false
	}
	policy, hasPolicy := a.TLS[target.ID]
	scheme := opts.str("scheme", "")
	if scheme == "" {
		scheme = "http"
		if hasPolicy || c.Port == 443 {
			scheme = "https"
		}
	}
	if scheme != "http" && scheme != "https" {
		return nil, result(model.Unknown, "Invalid scheme option"), false
	}
	port := c.Port
	if port == 0 {
		port = 80
		if scheme == "https" {
			port = 443
		}
	}
	base := scheme + "://" + net.JoinHostPort(target.Address, strconv.Itoa(port))
	var hc *hikvision.Credential
	if cred != nil {
		hc = &hikvision.Credential{Username: cred.Username, Password: cred.Password}
	}
	if a.Sessions == nil {
		cl, err := hikvision.NewClient(base, hc, policy)
		if err != nil {
			return nil, result(model.Unknown, "Invalid TLS configuration"), false
		}
		return cl, model.Result{}, true
	}
	key := target.ID + "|" + base + "|" + target.CredentialRef
	a.Sessions.mu.Lock()
	defer a.Sessions.mu.Unlock()
	if s := a.Sessions.entries[key]; s != nil && s.hasCrd == (cred != nil) && (cred == nil || s.cred == *cred) {
		return s.client, model.Result{}, true
	}
	cl, err := hikvision.NewClient(base, hc, policy)
	if err != nil {
		return nil, result(model.Unknown, "Invalid TLS configuration"), false
	}
	s := &session{client: cl, hasCrd: cred != nil}
	if cred != nil {
		s.cred = *cred
	}
	a.Sessions.entries[key] = s
	return cl, model.Result{}, true
}

func (a Adapter) deviceInfo(ctx context.Context, d model.Device, c model.Check) model.Result {
	opts := parseOptions(c.Path)
	cl, r, ok := a.client(d, c, opts)
	if !ok {
		return r
	}
	b, err := cl.Get(ctx, opts.pathOr(hikvision.PathDeviceInfo))
	if err != nil {
		return hikvision.InterpretError(err)
	}
	info, err := hikvision.ParseDeviceInfo(b)
	if err != nil {
		return result(model.Unknown, "Unexpected device-info response")
	}
	return hikvision.InterpretDeviceInfo(info)
}

func (a Adapter) channelStatus(ctx context.Context, d model.Device, c model.Check) model.Result {
	opts := parseOptions(c.Path)
	target, problem := a.resolveTarget(d)
	if problem != "" {
		return result(model.Unknown, problem)
	}
	if !target.viaNVR && d.Kind != "nvr" {
		return result(model.Unsupported, "Channel status applies to NVRs and NVR-recorded cameras")
	}
	cl, r, ok := a.client(target.device, c, opts)
	if !ok {
		return r
	}
	b, err := cl.Get(ctx, opts.pathOr(hikvision.PathChannelStatus))
	if err != nil {
		return hikvision.InterpretError(err)
	}
	list, err := hikvision.ParseChannelStatus(b)
	if err != nil {
		return result(model.Unknown, "Unexpected channel-status response")
	}
	if target.viaNVR {
		return hikvision.InterpretChannel(list, target.channel)
	}
	return hikvision.InterpretChannelSummary(list, opts.str("summary", "fail") != "info")
}

// diskHealth always queries the device itself (an NVR's disks or a camera's
// own SD card), never the parent.
func (a Adapter) diskHealth(ctx context.Context, d model.Device, c model.Check) model.Result {
	opts := parseOptions(c.Path)
	cl, r, ok := a.client(d, c, opts)
	if !ok {
		return r
	}
	b, err := cl.Get(ctx, opts.pathOr(hikvision.PathHDD))
	if err != nil {
		return hikvision.InterpretError(err)
	}
	list, err := hikvision.ParseHDDList(b)
	if err != nil {
		return result(model.Unknown, "Unexpected storage response")
	}
	return hikvision.InterpretHDD(list)
}

// Default and bounds for the recording freshness window.
const (
	defaultFreshness = 10 * time.Minute
	minFreshness     = time.Minute
	maxFreshness     = 24 * time.Hour
)

func (a Adapter) recording(ctx context.Context, d model.Device, c model.Check) model.Result {
	opts := parseOptions(c.Path)
	target, problem := a.resolveTarget(d)
	if problem != "" {
		return result(model.Unknown, problem)
	}
	if !target.viaNVR {
		if d.Kind == "nvr" {
			return result(model.Unknown, "recording-search runs per camera channel; configure it on camera devices")
		}
		if target.channel == 0 {
			target.channel = 1 // standalone camera: local storage track 101
		}
	}
	mode := hikvision.TimeMode{}
	if tz := opts.str("device_tz", ""); tz != "" {
		loc, err := hikvision.ParseOffset(tz)
		if err != nil {
			return result(model.Unknown, "Invalid device_tz option")
		}
		if loc != time.UTC {
			mode.LocalOffset = loc
		}
	}
	cl, r, ok := a.client(target.device, c, opts)
	if !ok {
		return r
	}
	freshness := opts.duration("freshness", defaultFreshness, minFreshness, maxFreshness)
	ev, err := cl.SearchRecordings(ctx, hikvision.RecordingQuery{Channel: target.channel, Freshness: freshness, Mode: mode, Now: a.now()})
	if err != nil {
		return hikvision.InterpretError(err)
	}
	return hikvision.InterpretRecording(ev, target.channel, freshness)
}
