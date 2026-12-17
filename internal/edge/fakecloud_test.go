package edge

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/update"
)

// fakeCloud implements the agent side of docs/API_CONTRACT.md "Agent
// protocol" closely enough to exercise the agent: single-use enrollment
// codes, bearer tokens, rotation with "old valid until new first used",
// ordered event ingestion with seq dedupe, and switchable failure modes.
type fakeCloud struct {
	t   *testing.T
	srv *httptest.Server

	mu          sync.Mutex
	codes       map[string]bool
	tokens      map[string]bool // valid tokens
	pendingRot  map[string]string
	nextToken   int
	rotateNext  bool
	offline     bool // events and heartbeats return 503
	status      int  // when non-zero, every authed call returns it
	eventsDelay time.Duration
	heartbeats  []HeartbeatRequest
	hbTimes     []time.Time
	events      []model.Event
	seqCount    map[int64]int
	lastSeq     int64
	outOfOrder  bool
	rotations   int
	attempts    map[string]int // by path, including rejected calls
	update      *update.Info   // served by GET /v1/agent/update when set
	binary      []byte         // served at /download
}

func newFakeCloud(t *testing.T) *fakeCloud {
	f := &fakeCloud{t: t, codes: map[string]bool{"CODE-1": true}, tokens: map[string]bool{}, pendingRot: map[string]string{}, seqCount: map[int64]int{}, attempts: map[string]int{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/agent/enroll", f.enroll)
	mux.HandleFunc("POST /v1/agent/heartbeat", f.authed(f.heartbeat))
	mux.HandleFunc("POST /v1/agent/events", f.authed(f.eventsHandler))
	mux.HandleFunc("POST /v1/agent/rotate", f.authed(f.rotate))
	mux.HandleFunc("GET /v1/agent/update", f.authed(func(w http.ResponseWriter, r *http.Request, _ string) {
		f.mu.Lock()
		info := f.update
		f.mu.Unlock()
		if info == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeJSON(w, 200, info)
	}))
	mux.HandleFunc("GET /download", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Write(f.binary)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeCloud) issue() string {
	f.nextToken++
	return fmt.Sprintf("tok-%02d-%s", f.nextToken, strings.Repeat("x", 32))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeCloud) enroll(w http.ResponseWriter, r *http.Request) {
	var body struct{ Code, Hostname, Version string }
	if json.NewDecoder(r.Body).Decode(&body) != nil {
		writeJSON(w, 400, map[string]string{"error": "invalid"})
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.codes[body.Code] || body.Hostname == "" || body.Version == "" {
		writeJSON(w, 401, map[string]string{"error": "unauthorized"})
		return
	}
	delete(f.codes, body.Code)
	tok := f.issue()
	f.tokens[tok] = true
	writeJSON(w, 200, EnrollResponse{AgentID: "agent-1", Token: tok})
}

func (f *fakeCloud) authed(h func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		f.mu.Lock()
		f.attempts[r.URL.Path]++
		status, offline := f.status, f.offline
		valid := f.tokens[tok]
		if valid {
			// First use of a rotated token revokes the old one.
			for old, nw := range f.pendingRot {
				if nw == tok {
					delete(f.tokens, old)
					delete(f.pendingRot, old)
				}
			}
		}
		f.mu.Unlock()
		switch {
		case status != 0:
			code := map[int]string{401: "unauthorized", 403: "suspended", 429: "rate_limited"}[status]
			writeJSON(w, status, map[string]string{"error": code})
		case offline:
			writeJSON(w, 503, map[string]string{"error": "internal"})
		case !valid:
			writeJSON(w, 401, map[string]string{"error": "unauthorized"})
		default:
			h(w, r, tok)
		}
	}
}

func (f *fakeCloud) heartbeat(w http.ResponseWriter, r *http.Request, _ string) {
	var hb HeartbeatRequest
	_ = json.NewDecoder(r.Body).Decode(&hb)
	f.mu.Lock()
	f.heartbeats = append(f.heartbeats, hb)
	f.hbTimes = append(f.hbTimes, time.Now())
	rot := f.rotateNext
	f.rotateNext = false
	f.mu.Unlock()
	writeJSON(w, 200, HeartbeatResponse{OK: true, Rotate: rot, PolicyVersion: 1})
}

func (f *fakeCloud) rotate(w http.ResponseWriter, r *http.Request, tok string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	nw := f.issue()
	f.tokens[nw] = true
	f.pendingRot[tok] = nw
	f.rotations++
	writeJSON(w, 200, map[string]string{"token": nw})
}

func (f *fakeCloud) eventsHandler(w http.ResponseWriter, r *http.Request, _ string) {
	var evs []model.Event
	decodeErr := json.NewDecoder(r.Body).Decode(&evs)
	// Body fully read: the server now notices client disconnects.
	f.mu.Lock()
	delay := f.eventsDelay
	f.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
	}
	if decodeErr != nil || len(evs) > Batch {
		writeJSON(w, 400, map[string]string{"error": "invalid"})
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, ev := range evs {
		f.seqCount[ev.Seq]++
		if f.seqCount[ev.Seq] > 1 {
			continue // idempotent ingestion, but counted as a duplicate
		}
		if ev.Seq <= f.lastSeq {
			f.outOfOrder = true
		}
		f.lastSeq = ev.Seq
		f.events = append(f.events, ev)
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (f *fakeCloud) set(fn func(*fakeCloud)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *fakeCloud) snapshot() (hb int, events []model.Event, dups int, outOfOrder bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, n := range f.seqCount {
		if n > 1 {
			dups += n - 1
		}
	}
	return len(f.heartbeats), append([]model.Event(nil), f.events...), dups, f.outOfOrder
}
