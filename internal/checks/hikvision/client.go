// Package hikvision is a Hikvision ISAPI client: transport (Digest auth, TLS,
// limits), response parsing, and interpretation into model.Result values.
//
// All parsers were written against Hikvision's published ISAPI documentation
// and synthetic fixtures; none has been validated against real devices yet.
package hikvision

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/Venusystem/venus-guard/internal/checks/httpdigest"
)

// DefaultMaxBody bounds every response body read from a device.
const DefaultMaxBody = 1 << 20

// ErrTooLarge means a response exceeded the configured size limit.
var ErrTooLarge = errors.New("hikvision: response exceeds size limit")

// ErrRedirect means the device answered with a redirect, which is never followed.
var ErrRedirect = errors.New("hikvision: unexpected redirect")

// HTTPError is a non-2xx device response, with the parsed ISAPI ResponseStatus
// when the body contained one.
type HTTPError struct {
	StatusCode int
	Status     *ResponseStatus
}

func (e *HTTPError) Error() string {
	if e.Status != nil {
		return fmt.Sprintf("hikvision: HTTP %d (%s/%s)", e.StatusCode, e.Status.StatusString, e.Status.SubStatusCode)
	}
	return fmt.Sprintf("hikvision: HTTP %d", e.StatusCode)
}

// NotSupported reports whether the device said the resource is unsupported.
func (e *HTTPError) NotSupported() bool {
	if e.Status != nil && e.Status.NotSupported() {
		return true
	}
	return e.StatusCode == http.StatusNotFound || e.StatusCode == http.StatusNotImplemented
}

// Credential is the login used for Digest authentication.
type Credential struct {
	Username string
	Password string
}

// Client talks ISAPI to one device endpoint. It is safe for concurrent use and
// should be reused so the Digest nonce (and lockout backoff) persist.
type Client struct {
	base    string // scheme://host:port
	http    *http.Client
	digest  *httpdigest.Client // nil when no credential is configured
	MaxBody int64
}

// NewClient builds a client for base (e.g. "https://10.0.0.5:443"). tlsPolicy
// is used for https bases. cred may be nil for unauthenticated access.
func NewClient(base string, cred *Credential, tlsPolicy TLSPolicy) (*Client, error) {
	tlsCfg, err := tlsPolicy.TLSConfig()
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{
		Proxy:                 nil, // device traffic stays on the local network
		TLSClientConfig:       tlsCfg,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	hc := &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	c := &Client{base: base, http: hc, MaxBody: DefaultMaxBody}
	if cred != nil {
		c.digest = &httpdigest.Client{HTTP: hc, Username: cred.Username, Password: cred.Password}
	}
	return c, nil
}

// Get fetches path and returns the bounded body of a 2xx response.
func (c *Client) Get(ctx context.Context, path string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, path, nil)
}

// Post sends an XML body to path and returns the bounded 2xx response body.
func (c *Client) Post(ctx context.Context, path string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, path, body)
}

func (c *Client) do(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	url := c.base + path
	header := http.Header{}
	if body != nil {
		header.Set("Content-Type", "application/xml; charset=UTF-8")
	}
	var resp *http.Response
	var err error
	if c.digest != nil {
		resp, err = c.digest.Do(ctx, method, url, body, header)
	} else {
		var req *http.Request
		req, err = http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
		if err == nil {
			req.Header = header
			resp, err = c.http.Do(req)
		}
	}
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := readLimited(resp.Body, c.MaxBody)
	if err != nil {
		return nil, err
	}
	switch {
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return nil, ErrRedirect
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		herr := &HTTPError{StatusCode: resp.StatusCode}
		var rs ResponseStatus
		if xml.Unmarshal(b, &rs) == nil && rs.XMLName.Local == "ResponseStatus" {
			herr.Status = &rs
		}
		return nil, herr
	}
	return b, nil
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	if limit <= 0 {
		limit = DefaultMaxBody
	}
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, ErrTooLarge
	}
	return b, nil
}
