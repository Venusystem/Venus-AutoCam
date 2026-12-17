package checks

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"github.com/Venusystem/venus-guard/internal/model"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
)

type Runner interface {
	Probe(context.Context, model.Device, model.Check) model.Result
}

// Manufacturer adapters separate capability discovery from health interpretation.
type Hikvision interface {
	DeviceInfo(context.Context, model.Device) model.Result
	ChannelStatus(context.Context, model.Device) model.Result
	StorageHealth(context.Context, model.Device) model.Result
	RecordingHealth(context.Context, model.Device) model.Result
}
type ONVIF interface {
	Discover(context.Context, string) ([]string, error)
	Capabilities(context.Context, model.Device) model.Result
}
type Adapter struct{ FFprobe string }

func result(s, d string) model.Result { return model.Result{Status: s, Detail: d} }
func (a Adapter) Probe(ctx context.Context, d model.Device, c model.Check) model.Result {
	switch c.Type {
	case "tcp":
		conn, e := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(d.Address, strconv.Itoa(c.Port)))
		if e != nil {
			return result(model.Fail, "TCP connection failed")
		}
		conn.Close()
		return result(model.Pass, "TCP reachable")
	case "isapi":
		return a.isapi(ctx, d, c)
	case "rtsp":
		return a.video(ctx, d)
	default:
		return result(model.Unsupported, "Adapter capability not implemented")
	}
}

// Only unauthenticated device-info validation is provided. Real devices usually require Digest.
func (a Adapter) isapi(ctx context.Context, d model.Device, c model.Check) model.Result {
	port := c.Port
	if port == 0 {
		port = 80
	}
	u := url.URL{Scheme: "http", Host: net.JoinHostPort(d.Address, strconv.Itoa(port)), Path: c.Path}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if e != nil {
		return result(model.Unknown, "Invalid ISAPI config")
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, e := client.Do(req)
	if e != nil {
		return result(model.Fail, "ISAPI unreachable")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return result(model.Unknown, "Authentication required; Digest adapter pending")
	}
	if resp.StatusCode == 404 || resp.StatusCode == 501 {
		return result(model.Unsupported, "Endpoint unavailable")
	}
	if resp.StatusCode != 200 {
		return result(model.Unknown, fmt.Sprintf("ISAPI HTTP %d", resp.StatusCode))
	}
	var info struct {
		XMLName xml.Name
		Model   string `xml:"model"`
	}
	if xml.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&info) != nil || info.XMLName.Local != "DeviceInfo" || info.Model == "" {
		return result(model.Unknown, "Unexpected device-info response")
	}
	return result(model.Pass, "Device info received")
}
func (a Adapter) video(ctx context.Context, d model.Device) model.Result {
	u, e := url.Parse(d.RTSP)
	if e != nil || u.Scheme != "rtsp" || u.Host == "" || u.User != nil {
		return result(model.Unknown, "Configure credential-free RTSP URL; secure authenticated probe pending")
	}
	binary := a.FFprobe
	if binary == "" {
		binary = "ffprobe"
	}
	if _, e := exec.LookPath(binary); e != nil {
		return result(model.Unknown, "FFprobe not installed")
	}
	// Bounded by scheduler deadline; frames must be decoded, not merely advertised.
	cmd := exec.CommandContext(ctx, binary, "-v", "error", "-rtsp_transport", "tcp", "-read_intervals", "%+3", "-select_streams", "v:0", "-show_frames", "-show_entries", "frame=media_type", "-of", "json", u.String())
	b, e := cmd.Output()
	if e != nil {
		return result(model.Fail, "Video probe failed or timed out")
	}
	var frames struct {
		Frames []struct {
			MediaType string `json:"media_type"`
		} `json:"frames"`
	}
	if json.Unmarshal(b, &frames) != nil {
		return result(model.Unknown, "Invalid FFprobe output")
	}
	for _, f := range frames.Frames {
		if strings.EqualFold(f.MediaType, "video") {
			return result(model.Pass, "Decoded video frame")
		}
	}
	return result(model.Fail, "No decoded video frame")
}
