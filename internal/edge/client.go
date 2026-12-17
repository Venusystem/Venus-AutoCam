package edge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/update"
)

// StatusError is a non-2xx cloud response.
type StatusError struct {
	Status     int
	Code       string // contract error code, e.g. "suspended"
	RetryAfter time.Duration
}

func (e *StatusError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("cloud HTTP %d (%s)", e.Status, e.Code)
	}
	return fmt.Sprintf("cloud HTTP %d", e.Status)
}

// ValidateCloudURL requires HTTPS except plain HTTP to loopback for development.
func ValidateCloudURL(raw string) error {
	u, e := url.Parse(raw)
	if e != nil || u.Host == "" {
		return errors.New("cloud_url is not a valid URL")
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" {
		if ip := net.ParseIP(u.Hostname()); ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return errors.New("cloud must be HTTPS except loopback development")
}

func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		// Never follow redirects with the bearer token.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Client speaks the agent protocol (docs/API_CONTRACT.md "Agent protocol").
type Client struct {
	base    string
	http    *http.Client
	creds   *Credentials
	version string
}

// NewClient creates a protocol client. base must already be validated.
func NewClient(base string, creds *Credentials, version string, hc *http.Client) *Client {
	if hc == nil {
		hc = newHTTPClient()
	}
	return &Client{base: strings.TrimRight(base, "/"), http: hc, creds: creds, version: version}
}

// HeartbeatRequest is the heartbeat body.
type HeartbeatRequest struct {
	Version            string  `json:"version"`
	UptimeSeconds      int64   `json:"uptime_seconds"`
	QueueDepth         int     `json:"queue_depth"`
	Devices            int     `json:"devices"`
	Checks             int     `json:"checks"`
	MaxCheckLagSeconds float64 `json:"max_check_lag_seconds"`
	HeapBytes          uint64  `json:"heap_bytes"`
}

// HeartbeatResponse is the heartbeat reply.
type HeartbeatResponse struct {
	OK            bool  `json:"ok"`
	Rotate        bool  `json:"rotate"`
	PolicyVersion int64 `json:"policy_version"`
}

// Heartbeat posts liveness and local statistics.
func (c *Client) Heartbeat(ctx context.Context, body HeartbeatRequest) (HeartbeatResponse, error) {
	var out HeartbeatResponse
	e := c.authed(ctx, http.MethodPost, "/v1/agent/heartbeat", body, &out)
	return out, e
}

// Events posts an ordered batch (≤100). Any 2xx acknowledges all of them.
func (c *Client) Events(ctx context.Context, events []model.Event) error {
	return c.authed(ctx, http.MethodPost, "/v1/agent/events", events, nil)
}

// Rotate asks for a new token. The old token stays valid until the new one
// is first used.
func (c *Client) Rotate(ctx context.Context) (string, error) {
	var out struct {
		Token string `json:"token"`
	}
	if e := c.authed(ctx, http.MethodPost, "/v1/agent/rotate", struct{}{}, &out); e != nil {
		return "", e
	}
	if strings.TrimSpace(out.Token) == "" {
		return "", errors.New("rotate response has no token")
	}
	return out.Token, nil
}

// UpdateInfo fetches the update manifest; nil means no update (204).
func (c *Client) UpdateInfo(ctx context.Context) (*update.Info, error) {
	var info update.Info
	got, e := c.authedStatus(ctx, http.MethodGet, "/v1/agent/update", nil, &info)
	if e != nil || got == http.StatusNoContent {
		return nil, e
	}
	return &info, nil
}

func (c *Client) authed(ctx context.Context, method, path string, body, out any) error {
	_, e := c.authedStatus(ctx, method, path, body, out)
	return e
}

func (c *Client) authedStatus(ctx context.Context, method, path string, body, out any) (int, error) {
	token := c.creds.Token()
	status, e := doJSON(ctx, c.http, method, c.base+path, token, c.version, body, out)
	var se *StatusError
	if errors.As(e, &se) && se.Status == http.StatusUnauthorized && c.creds.Rejected(token) {
		token = c.creds.Token()
		status, e = doJSON(ctx, c.http, method, c.base+path, token, c.version, body, out)
	}
	if e == nil {
		c.creds.Accepted(token)
	}
	return status, e
}

// doJSON sends body as JSON (nil body sends none) and decodes a 2xx JSON
// response into out (if non-nil and the response has content).
func doJSON(ctx context.Context, hc *http.Client, method, endpoint, token, version string, body, out any) (int, error) {
	var rd io.Reader
	if body != nil {
		b, e := json.Marshal(body)
		if e != nil {
			return 0, e
		}
		rd = bytes.NewReader(b)
	}
	req, e := http.NewRequestWithContext(ctx, method, endpoint, rd)
	if e != nil {
		return 0, e
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "venus-agent/"+version)
	resp, e := hc.Do(req)
	if e != nil {
		return 0, scrubURLError(e)
	}
	defer resp.Body.Close()
	limited := io.LimitReader(resp.Body, 1<<20)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		se := &StatusError{Status: resp.StatusCode}
		var eb struct {
			Error string `json:"error"`
		}
		if json.NewDecoder(limited).Decode(&eb) == nil {
			se.Code = eb.Error
		}
		if s, e := strconv.Atoi(resp.Header.Get("Retry-After")); e == nil && s > 0 {
			se.RetryAfter = time.Duration(s) * time.Second
		}
		return resp.StatusCode, se
	}
	if out != nil && resp.StatusCode != http.StatusNoContent {
		if e = json.NewDecoder(limited).Decode(out); e != nil && !errors.Is(e, io.EOF) {
			return resp.StatusCode, fmt.Errorf("decode %s response: %w", req.URL.Path, e)
		}
	}
	_, _ = io.Copy(io.Discard, limited)
	return resp.StatusCode, nil
}

// scrubURLError keeps the operation and cause but drops nothing secret: the
// token is a header, never part of the URL. Kept as a single place to
// adjust if that ever changes.
func scrubURLError(e error) error {
	var ue *url.Error
	if errors.As(e, &ue) {
		return fmt.Errorf("%s %s: %w", ue.Op, redactURL(ue.URL), ue.Err)
	}
	return e
}

func redactURL(raw string) string {
	u, e := url.Parse(raw)
	if e != nil {
		return "(url)"
	}
	u.User = nil
	u.RawQuery = ""
	return u.String()
}

// EnrollResponse is the enrollment reply.
type EnrollResponse struct {
	AgentID string `json:"agent_id"`
	Token   string `json:"token"`
}

// enroll calls POST /v1/agent/enroll (no auth).
func enroll(ctx context.Context, hc *http.Client, base, code, hostname, version string) (EnrollResponse, error) {
	var out EnrollResponse
	body := map[string]string{"code": code, "hostname": hostname, "version": version}
	_, e := doJSON(ctx, hc, http.MethodPost, strings.TrimRight(base, "/")+"/v1/agent/enroll", "", version, body, &out)
	if e != nil {
		return out, e
	}
	if out.AgentID == "" || strings.TrimSpace(out.Token) == "" {
		return out, errors.New("enroll response missing agent_id or token")
	}
	return out, nil
}
