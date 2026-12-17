package main

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/Venusystem/venus-guard/internal/checks/hikvision"
	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/vault"
)

type isapiProber struct {
	cred   hikvision.Credential
	ref    string
	scheme string
	port   int
}

func newISAPIProber(vaultPath, ref, scheme string, port int) (*isapiProber, error) {
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("-isapi-scheme must be http or https")
	}
	store, err := vault.Open(vaultPath)
	if err != nil {
		return nil, err
	}
	c, err := store.Get(ref)
	if err != nil {
		return nil, fmt.Errorf("credential %q: %w", ref, err)
	}
	return &isapiProber{cred: hikvision.Credential{Username: c.Username, Password: c.Password}, ref: ref, scheme: scheme, port: port}, nil
}

// enrich queries ISAPI on candidates with the ISAPI port open and appends
// generated device entries. Hosts are probed sequentially, each at most once,
// so a wrong credential produces one failed login per host (Hikvision devices
// lock out after repeated failures).
func (p *isapiProber) enrich(ctx context.Context, r *Report) {
	for i := range r.Candidates {
		c := &r.Candidates[i]
		if !hasPort(c.OpenPorts, p.port) {
			continue
		}
		info, channels, err := p.probe(ctx, c.Address)
		if err != nil {
			c.Error = hikvision.InterpretError(err).Detail
			continue
		}
		c.ISAPI = info
		devs, notes := devicesFor(c.Address, p.ref, info, channels)
		r.Devices = append(r.Devices, devs...)
		r.Notes = append(r.Notes, notes...)
	}
	if len(r.Devices) > 0 {
		r.Notes = append(r.Notes, "Generated entries are suggestions: review IDs, names, profiles and addresses before adding them to the agent config.")
	}
}

func hasPort(ports []int, p int) bool {
	for _, x := range ports {
		if x == p {
			return true
		}
	}
	return false
}

func (p *isapiProber) probe(ctx context.Context, addr string) (*ISAPIInfo, []hikvision.InputChannel, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	base := p.scheme + "://" + net.JoinHostPort(addr, strconv.Itoa(p.port))
	cl, err := hikvision.NewClient(base, &p.cred, hikvision.TLSPolicy{})
	if err != nil {
		return nil, nil, err
	}
	b, err := cl.Get(ctx, hikvision.PathDeviceInfo)
	if err != nil {
		return nil, nil, err
	}
	di, err := hikvision.ParseDeviceInfo(b)
	if err != nil {
		return nil, nil, err
	}
	info := &ISAPIInfo{Model: di.Model, Firmware: di.FirmwareVersion, DeviceType: di.DeviceType, Serial: di.SerialNumber}
	if !di.IsRecorder() {
		return info, nil, nil
	}
	b, err = cl.Get(ctx, hikvision.PathChannels)
	if err != nil {
		return info, nil, nil // channel list optional; NVR entry still useful
	}
	list, err := hikvision.ParseInputChannels(b)
	if err != nil {
		return info, nil, nil
	}
	info.Channels = len(list.Channels)
	return info, list.Channels, nil
}

func slug(addr string) string { return strings.NewReplacer(".", "-", ":", "-").Replace(addr) }

// devicesFor builds config entries: an NVR plus one camera per IP channel, or a
// single standalone camera.
func devicesFor(addr, ref string, info *ISAPIInfo, channels []hikvision.InputChannel) ([]model.Device, []string) {
	var notes []string
	if !strings.Contains(strings.ToUpper(info.DeviceType), "NVR") && !strings.Contains(strings.ToUpper(info.DeviceType), "DVR") {
		return []model.Device{{
			ID: "cam-" + slug(addr), Name: info.Model + " " + addr, Kind: "camera", Profile: "hikvision-camera",
			Address: addr, CredentialRef: ref, RTSP: "rtsp://" + net.JoinHostPort(addr, "554") + "/Streaming/Channels/101",
		}}, nil
	}
	nvrID := "nvr-" + slug(addr)
	devs := []model.Device{{ID: nvrID, Name: info.Model + " " + addr, Kind: "nvr", Profile: "hikvision-nvr", Address: addr, CredentialRef: ref}}
	for _, ch := range channels {
		n, err := strconv.Atoi(strings.TrimSpace(ch.ID))
		if err != nil || n < 1 {
			notes = append(notes, fmt.Sprintf("%s: skipped channel with id %q", addr, ch.ID))
			continue
		}
		camAddr := strings.TrimSpace(ch.IPAddress)
		if net.ParseIP(camAddr) == nil {
			camAddr = addr
			notes = append(notes, fmt.Sprintf("%s channel %d: camera IP unknown; address set to the NVR (connectivity checks will test the NVR)", addr, n))
		}
		name := strings.TrimSpace(ch.Name)
		if name == "" {
			name = fmt.Sprintf("Channel %d", n)
		}
		devs = append(devs, model.Device{
			ID: fmt.Sprintf("%s-ch%02d", nvrID, n), Name: name, Kind: "camera", ParentID: nvrID, Profile: "hikvision-camera",
			Address: camAddr, Channel: n,
			RTSP: fmt.Sprintf("rtsp://%s/Streaming/Channels/%d01", net.JoinHostPort(addr, "554"), n),
		})
	}
	if len(channels) > 0 {
		notes = append(notes, addr+": camera RTSP URLs use the conventional NVR path /Streaming/Channels/<n>01 (unverified for this model); cameras inherit the NVR credential for NVR-hosted streams.")
	}
	return devs, notes
}
