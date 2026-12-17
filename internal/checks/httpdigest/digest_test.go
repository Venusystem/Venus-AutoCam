package httpdigest

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// RFC 7616 §3.9.1 test vectors: an independent check of the digest maths.
func TestRFC7616Vectors(t *testing.T) {
	base := params{
		realm: "http-auth@example.org",
		nonce: "7ypf/xlj9XXwfDPEoM4URrv/xwf94BcCAzFZH4GiTo0v",
		qop:   "auth",
	}
	cnonce := "f2/wE4q74E6zIJEtWaHKaf5wv/H5QzzpXusqGemxURZJ"
	cases := map[string]string{
		"MD5":     "8ca523f5e9506fed4657c9700eebdbec",
		"SHA-256": "753927fa0e85d155564e2e272a28d1802ca10daf4496794697cf8db5856cb6c1",
	}
	for name, want := range cases {
		p := base
		p.alg, _ = lookupAlgorithm(name)
		got := response(p, "Mufasa", "Circle of Life", "GET", "/dir/index.html", "00000001", cnonce)
		if got != want {
			t.Errorf("%s: got %s want %s", name, got, want)
		}
	}
}

func TestParseChallenges(t *testing.T) {
	h := []string{
		`Digest realm="r\"q", qop="auth,auth-int", algorithm=SHA-256, nonce="n1", opaque="o", Basic realm="b"`,
		`Digest realm="r", nonce="n2", algorithm=MD5`,
	}
	chs := ParseChallenges(h)
	if len(chs) != 3 {
		t.Fatalf("got %d challenges: %+v", len(chs), chs)
	}
	if chs[0].Params["realm"] != `r"q` || chs[0].Params["qop"] != "auth,auth-int" || chs[1].Scheme != "Basic" {
		t.Fatalf("bad parse: %+v", chs)
	}
	p, _, err := selectChallenge(chs)
	if err != nil || p.alg.name != "SHA-256" || p.qop != "auth" {
		t.Fatalf("selected %+v err %v", p, err)
	}
	if _, _, err := selectChallenge(ParseChallenges([]string{`Basic realm="x"`})); !errors.Is(err, ErrUnsupportedChallenge) {
		t.Fatal("basic-only must be unsupported")
	}
	if _, _, err := selectChallenge(ParseChallenges([]string{`Digest realm="x", nonce="n", qop="auth-int"`})); err == nil {
		t.Fatal("auth-int-only must be unsupported")
	}
}

func newServer(t *testing.T, v *Verifier, hits *int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(v.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(hits, 1)
		b, _ := io.ReadAll(r.Body)
		w.Write(append([]byte("ok:"), b...))
	})))
	t.Cleanup(srv.Close)
	return srv
}

func TestHandshakeAndNonceReuse(t *testing.T) {
	for _, alg := range []string{"SHA-256", "MD5", "MD5-sess", "SHA-256-sess"} {
		t.Run(alg, func(t *testing.T) {
			var hits int32
			v := &Verifier{Realm: "sim", Username: "u", Password: "p", Algorithms: []string{alg}}
			srv := newServer(t, v, &hits)
			c := &Client{HTTP: srv.Client(), Username: "u", Password: "p"}
			for i := 0; i < 3; i++ {
				resp, err := c.Do(context.Background(), http.MethodPost, srv.URL+"/x?y=1", []byte("body"), nil)
				if err != nil {
					t.Fatal(err)
				}
				b, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if string(b) != "ok:body" {
					t.Fatalf("body %q", b)
				}
			}
			if c.nc != 3 {
				t.Fatalf("nonce not reused, nc=%d", c.nc)
			}
		})
	}
}

func TestStaleNonce(t *testing.T) {
	var hits int32
	v := &Verifier{Realm: "sim", Username: "u", Password: "p"}
	srv := newServer(t, v, &hits)
	c := &Client{HTTP: srv.Client(), Username: "u", Password: "p"}
	if resp, err := c.Do(context.Background(), "GET", srv.URL+"/", nil, nil); err != nil {
		t.Fatal(err)
	} else {
		resp.Body.Close()
	}
	v.ExpireNonces()
	resp, err := c.Do(context.Background(), "GET", srv.URL+"/", nil, nil)
	if err != nil {
		t.Fatalf("stale renegotiation failed: %v", err)
	}
	resp.Body.Close()
	if c.nc != 1 {
		t.Fatalf("expected new nonce with nc=1, got %d", c.nc)
	}
}

func TestForgottenNonceRetriesOnce(t *testing.T) {
	var hits int32
	v := &Verifier{Realm: "sim", Username: "u", Password: "p"}
	srv := newServer(t, v, &hits)
	c := &Client{HTTP: srv.Client(), Username: "u", Password: "p"}
	resp, _ := c.Do(context.Background(), "GET", srv.URL+"/", nil, nil)
	resp.Body.Close()
	v.mu.Lock()
	v.nonces = nil // simulated device reboot: nonce unknown, no stale flag
	v.mu.Unlock()
	resp, err := c.Do(context.Background(), "GET", srv.URL+"/", nil, nil)
	if err != nil {
		t.Fatalf("reboot recovery failed: %v", err)
	}
	resp.Body.Close()
}

func TestBadCredentialsAndBackoff(t *testing.T) {
	var hits int32
	v := &Verifier{Realm: "sim", Username: "u", Password: "p"}
	srv := newServer(t, v, &hits)
	var requests int32
	base := srv.Client()
	counting := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		atomic.AddInt32(&requests, 1)
		return base.Transport.RoundTrip(r)
	})}
	now := time.Unix(1000, 0)
	c := &Client{HTTP: counting, Username: "u", Password: "wrong", now: func() time.Time { return now }}
	if _, err := c.Do(context.Background(), "GET", srv.URL+"/", nil, nil); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("err = %v", err)
	}
	if requests != 2 {
		t.Fatalf("expected 2 requests (challenge + one attempt), got %d", requests)
	}
	if _, err := c.Do(context.Background(), "GET", srv.URL+"/", nil, nil); !errors.Is(err, ErrAuthBackoff) {
		t.Fatalf("expected backoff, got %v", err)
	}
	if requests != 2 {
		t.Fatal("backoff must not contact the device")
	}
	c.Password = "p" // credential changed in vault: backoff resets
	resp, err := c.Do(context.Background(), "GET", srv.URL+"/", nil, nil)
	if err != nil {
		t.Fatalf("after credential change: %v", err)
	}
	resp.Body.Close()
	if hits != 1 {
		t.Fatalf("handler hits = %d", hits)
	}
}

func TestReplayRejected(t *testing.T) {
	v := &Verifier{Realm: "sim", Username: "u", Password: "p"}
	var captured string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok, _ := v.Verify(r)
		if !ok {
			v.Challenge(w, false)
			return
		}
		captured = r.Header.Get("Authorization")
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client(), Username: "u", Password: "p"}
	resp, err := c.Do(context.Background(), "GET", srv.URL+"/a", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	req, _ := http.NewRequest("GET", srv.URL+"/a", nil)
	req.Header.Set("Authorization", captured)
	resp, _ = srv.Client().Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatal("replayed nc accepted")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
