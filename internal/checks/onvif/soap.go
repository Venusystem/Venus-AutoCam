package onvif

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Venusystem/venus-guard/internal/checks/httpdigest"
)

const (
	nsDevice     = "http://www.onvif.org/ver10/device/wsdl"
	envelopeHead = `<?xml version="1.0" encoding="UTF-8"?><s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="` + nsDevice + `">`
	maxBody      = 1 << 20
)

// ErrNotAuthorized means the device rejected the credentials (SOAP fault
// ter:NotAuthorized, or HTTP Digest rejection).
var ErrNotAuthorized = errors.New("onvif: not authorized")

// ErrTooLarge means the response exceeded the size limit.
var ErrTooLarge = errors.New("onvif: response exceeds size limit")

// Fault is a SOAP 1.2 fault.
type Fault struct {
	Code    string
	Subcode string
	Reason  string
}

func (f *Fault) Error() string { return "onvif: SOAP fault " + f.Code + "/" + f.Subcode }

// Client calls the ONVIF device service at Endpoint
// (typically http://host/onvif/device_service).
type Client struct {
	Endpoint string
	HTTP     *http.Client
	Username string
	Password string

	once   sync.Once
	digest *httpdigest.Client

	mu     sync.Mutex
	offset time.Duration // device clock minus local clock
	now    func() time.Time
}

func (c *Client) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// call posts a SOAP request. With auth, a WS-Security UsernameToken is added
// and HTTP Digest challenges (used by some ONVIF 2.x devices) are answered.
func (c *Client) call(ctx context.Context, action, body string, auth bool) ([]byte, error) {
	var env strings.Builder
	env.WriteString(envelopeHead)
	if auth && c.Username != "" {
		c.mu.Lock()
		created := c.clock().Add(c.offset)
		c.mu.Unlock()
		env.WriteString("<s:Header>" + securityHeader(c.Username, c.Password, created) + "</s:Header>")
	}
	env.WriteString("<s:Body>" + body + "</s:Body></s:Envelope>")
	header := http.Header{}
	header.Set("Content-Type", `application/soap+xml; charset=utf-8; action="`+action+`"`)

	var resp *http.Response
	var err error
	if auth && c.Username != "" {
		c.once.Do(func() {
			c.digest = &httpdigest.Client{HTTP: c.httpClient(), Username: c.Username, Password: c.Password}
		})
		resp, err = c.digest.Do(ctx, http.MethodPost, c.Endpoint, []byte(env.String()), header)
		if errors.Is(err, httpdigest.ErrAuthFailed) || errors.Is(err, httpdigest.ErrAuthBackoff) {
			return nil, fmt.Errorf("%w (%v)", ErrNotAuthorized, err)
		}
	} else {
		var req *http.Request
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, bytes.NewReader([]byte(env.String())))
		if err == nil {
			req.Header = header
			resp, err = c.httpClient().Do(req)
		}
	}
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxBody {
		return nil, ErrTooLarge
	}
	if f := parseFault(b); f != nil {
		if isAuthFault(f) {
			return nil, fmt.Errorf("%w (%s)", ErrNotAuthorized, f.Subcode)
		}
		return nil, f
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, ErrNotAuthorized
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("onvif: HTTP %d", resp.StatusCode)
	}
	return b, nil
}

func isAuthFault(f *Fault) bool {
	s := strings.ToLower(f.Subcode)
	return strings.HasSuffix(s, "notauthorized") || strings.HasSuffix(s, "failedauthentication")
}

type envelope struct {
	Body struct {
		Inner []byte `xml:",innerxml"`
		Fault *struct {
			Code struct {
				Value   string `xml:"Value"`
				Subcode struct {
					Value string `xml:"Value"`
				} `xml:"Subcode"`
			} `xml:"Code"`
			Reason struct {
				Text string `xml:"Text"`
			} `xml:"Reason"`
		} `xml:"Fault"`
	} `xml:"Body"`
}

func parseFault(b []byte) *Fault {
	var e envelope
	if xml.Unmarshal(b, &e) != nil || e.Body.Fault == nil {
		return nil
	}
	f := e.Body.Fault
	return &Fault{Code: f.Code.Value, Subcode: f.Code.Subcode.Value, Reason: f.Reason.Text}
}

// decodeBody unmarshals the SOAP body's content into v.
func decodeBody(b []byte, v any) error {
	var e envelope
	if err := xml.Unmarshal(b, &e); err != nil {
		return fmt.Errorf("onvif: invalid envelope: %w", err)
	}
	if err := xml.Unmarshal(e.Body.Inner, v); err != nil {
		return fmt.Errorf("onvif: invalid body: %w", err)
	}
	return nil
}
