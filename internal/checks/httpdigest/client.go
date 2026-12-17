package httpdigest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"
)

// ErrAuthFailed means the device rejected our credentials.
var ErrAuthFailed = errors.New("digest: authentication failed")

// ErrAuthBackoff means a recent authentication failure suppressed this request
// to avoid triggering the device's account/IP lockout.
var ErrAuthBackoff = errors.New("digest: authentication recently failed; backing off")

// DefaultAuthBackoff is how long a Client refuses to retry after the device
// rejected credentials. Hikvision devices lock an account or source IP after a
// small number of failed logins, so repeated scheduled probes must not hammer
// them with bad credentials.
const DefaultAuthBackoff = 10 * time.Minute

// Client performs requests with Digest authentication, reusing the server
// nonce across requests (incrementing nc) until the server marks it stale.
// A Client is safe for concurrent use and is intended to be kept per device.
type Client struct {
	HTTP     *http.Client
	Username string
	Password string
	// AuthBackoff overrides DefaultAuthBackoff; negative disables the backoff.
	AuthBackoff time.Duration

	mu         sync.Mutex
	chal       *params
	nc         uint32
	failedAt   time.Time
	failedCred string
	now        func() time.Time
}

func (c *Client) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *Client) backoff() time.Duration {
	if c.AuthBackoff == 0 {
		return DefaultAuthBackoff
	}
	return c.AuthBackoff
}

// credKey detects credential changes (vault edits) so backoff resets.
func (c *Client) credKey() string { return c.Username + "\x00" + c.Password }

// Do sends method/url with an optional body, answering Digest challenges. The
// caller must close the returned response body.
func (c *Client) Do(ctx context.Context, method, url string, body []byte, header http.Header) (*http.Response, error) {
	c.mu.Lock()
	if !c.failedAt.IsZero() && c.failedCred == c.credKey() && c.backoff() > 0 && c.clock().Sub(c.failedAt) < c.backoff() {
		c.mu.Unlock()
		return nil, ErrAuthBackoff
	}
	c.mu.Unlock()

	// fresh is true once this call obtained its own challenge. A rejection of a
	// digest built from a fresh challenge means bad credentials; a rejection of
	// a reused nonce (e.g. device rebooted and forgot it) earns one retry.
	fresh := false
	for attempt := 0; attempt < 3; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		for k, v := range header {
			req.Header[k] = v
		}
		sentAuth := c.authorize(req)
		resp, err := c.HTTP.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusUnauthorized {
			return resp, nil
		}
		chs := ParseChallenges(resp.Header.Values("WWW-Authenticate"))
		drain(resp)
		p, stale, err := selectChallenge(chs)
		if err != nil {
			return nil, err
		}
		if sentAuth && fresh && !stale {
			c.markFailed()
			return nil, ErrAuthFailed
		}
		fresh = true
		c.mu.Lock()
		c.chal, c.nc = &p, 0
		c.mu.Unlock()
	}
	c.markFailed()
	return nil, ErrAuthFailed
}

func (c *Client) authorize(req *http.Request) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.chal == nil {
		return false
	}
	c.nc++
	req.Header.Set("Authorization", authorization(*c.chal, c.Username, c.Password, req.Method, req.URL.RequestURI(), c.nc, newCnonce()))
	return true
}

func (c *Client) markFailed() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.chal = nil
	c.failedAt = c.clock()
	c.failedCred = c.credKey()
}

// drain discards a small amount of body so the connection can be reused.
func drain(resp *http.Response) {
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
}
