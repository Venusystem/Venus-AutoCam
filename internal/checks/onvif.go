package checks

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"

	"github.com/Venusystem/venus-guard/internal/checks/hikvision"
	"github.com/Venusystem/venus-guard/internal/checks/onvif"
	"github.com/Venusystem/venus-guard/internal/model"
)

// onvifProbe PASSes only when authenticated GetDeviceInformation succeeds.
// The device service path defaults to /onvif/device_service; HTTPS follows the
// same per-device TLS policy as ISAPI.
func (a Adapter) onvifProbe(ctx context.Context, d model.Device, c model.Check) model.Result {
	opts := parseOptions(c.Path)
	cred, detail := a.credentialFor(d)
	if detail != "" {
		return result(model.Unknown, detail)
	}
	if cred == nil {
		return result(model.Unknown, "ONVIF check requires a credential_ref")
	}
	policy, hasPolicy := a.TLS[d.ID]
	scheme := "http"
	if hasPolicy || c.Port == 443 {
		scheme = "https"
	}
	port := c.Port
	if port == 0 {
		port = 80
		if scheme == "https" {
			port = 443
		}
	}
	tlsCfg, err := policy.TLSConfig()
	if err != nil {
		return result(model.Unknown, "Invalid TLS configuration")
	}
	hc := &http.Client{
		Transport:     &http.Transport{Proxy: nil, TLSClientConfig: tlsCfg},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer hc.CloseIdleConnections()
	cl := &onvif.Client{
		Endpoint: scheme + "://" + net.JoinHostPort(d.Address, strconv.Itoa(port)) + opts.pathOr("/onvif/device_service"),
		HTTP:     hc,
		Username: cred.Username,
		Password: cred.Password,
	}
	// Best effort: devices that refuse unauthenticated time queries still work
	// when clocks are already in sync.
	cl.SyncTime(ctx)
	info, err := cl.GetDeviceInformation(ctx)
	var fault *onvif.Fault
	switch {
	case err == nil:
		return result(model.Pass, "ONVIF device information received: "+info.Model)
	case errors.Is(err, onvif.ErrNotAuthorized):
		return result(model.Unknown, "ONVIF authentication failed")
	case errors.As(err, &fault):
		return result(model.Unknown, "ONVIF fault: "+truncate(fault.Subcode, 64))
	case hikvision.IsNetworkError(err):
		return result(model.Fail, "ONVIF service unreachable")
	}
	return result(model.Unknown, "Unexpected ONVIF response")
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
