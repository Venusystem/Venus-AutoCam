package cloud

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

type apiError struct {
	Status  int
	Code    string
	Message string
}

func (e *apiError) Error() string { return e.Message }

func errInvalid(msg string) error   { return &apiError{400, "invalid", msg} }
func errForbidden(msg string) error { return &apiError{403, "forbidden", msg} }
func errConflict(msg string) error  { return &apiError{409, "conflict", msg} }
func errLimit(msg string) error     { return &apiError{409, "limit_exceeded", msg} }

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func replyRaw(w http.ResponseWriter, raw []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(raw)
}

func fail(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": code, "message": message})
}

// failErr maps an error to a response without leaking internal details.
func failErr(w http.ResponseWriter, err error) {
	var ae *apiError
	switch {
	case errors.As(err, &ae):
		fail(w, ae.Status, ae.Code, ae.Message)
	case errors.Is(err, errNotFound):
		fail(w, 404, "not_found", "Not found")
	default:
		log.Printf("internal error: %v", err)
		fail(w, 500, "internal", "Internal error")
	}
}

// decode reads a bounded JSON body and rejects unknown fields.
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errInvalid("Invalid request body")
	}
	if dec.Decode(new(any)) != io.EOF {
		return errInvalid("Invalid request body")
	}
	return nil
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func bearer(r *http.Request) string {
	v := r.Header.Get("Authorization")
	if !strings.HasPrefix(v, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(v, "Bearer "))
}

// rateLimiter is an in-process token bucket keyed by caller. It protects a
// single replica; put infrastructure rate limiting in front of multi-replica
// deployments.
type rateLimiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
	last    time.Time
}

type bucket struct {
	tokens float64
	at     time.Time
}

func newRateLimiter() *rateLimiter { return &rateLimiter{buckets: map[string]*bucket{}} }

// allow permits burst requests, refilling at perMinute.
func (l *rateLimiter) allow(key string, perMinute, burst float64) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.last) > time.Minute {
		for k, b := range l.buckets {
			if now.Sub(b.at) > 10*time.Minute {
				delete(l.buckets, k)
			}
		}
		l.last = now
	}
	b := l.buckets[key]
	if b == nil {
		b = &bucket{tokens: burst, at: now}
		l.buckets[key] = b
	}
	b.tokens += now.Sub(b.at).Minutes() * perMinute
	if b.tokens > burst {
		b.tokens = burst
	}
	b.at = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// bufferedWriter holds a handler's response until the handler (and therefore
// its transaction commit) has succeeded, so a failed commit can never be
// reported to the client as success.
type bufferedWriter struct {
	w      http.ResponseWriter
	status int
	body   []byte
}

func (b *bufferedWriter) Header() http.Header { return b.w.Header() }

func (b *bufferedWriter) WriteHeader(status int) {
	if b.status == 0 {
		b.status = status
	}
}

func (b *bufferedWriter) Write(p []byte) (int, error) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	b.body = append(b.body, p...)
	return len(p), nil
}

// run executes h with a buffered response; on error the buffered output is
// discarded and the error is rendered instead.
func run(w http.ResponseWriter, h func(http.ResponseWriter) error) {
	buf := &bufferedWriter{w: w}
	if err := h(buf); err != nil {
		for _, k := range []string{"Content-Disposition", "Content-Type"} {
			w.Header().Del(k)
		}
		failErr(w, err)
		return
	}
	if buf.status == 0 {
		buf.status = http.StatusOK
	}
	w.WriteHeader(buf.status)
	w.Write(buf.body)
}
