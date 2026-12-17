// Package edge is the on-site agent: it schedules checks, keeps state and an
// ordered outbox in SQLite, and talks to the cloud over the agent protocol.
//
// Goroutines (all independent so one stalled call cannot delay another):
//   - scheduler: runs checks and saves outcomes (state + outbox, atomic)
//   - heartbeat: POST /v1/agent/heartbeat every 30s, handles rotation
//   - flush: POST /v1/agent/events in ordered batches, delete after ack
//   - compact: enforces the outbox row cap
//   - update: polls GET /v1/agent/update when a public key is configured
//
// Cloud failures (401, 403 suspended, 429, 5xx, network) never stop local
// monitoring; events keep buffering and are replayed in order later.
package edge

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/Venusystem/venus-guard/internal/checks"
	"github.com/Venusystem/venus-guard/internal/checks/hikvision"
	"github.com/Venusystem/venus-guard/internal/edge/tokenstore"
	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/monitor"
	"github.com/Venusystem/venus-guard/internal/update"
	"github.com/Venusystem/venus-guard/internal/vault"
)

// Defaults for Options.
const (
	DefaultHeartbeatInterval = 30 * time.Second
	DefaultFlushInterval     = 5 * time.Second
	DefaultCompactInterval   = time.Minute
	DefaultUpdateInterval    = 6 * time.Hour
	DefaultParentCheckID     = "connectivity"
	ParentUnavailableDetail  = "parent NVR unavailable"
	SelfUnreachableDetail    = "device unreachable; see connectivity check"
)

// Options carries runtime dependencies. Zero durations use the defaults.
type Options struct {
	Version     string
	Credentials *Credentials
	HTTPClient  *http.Client
	// Runner probes devices; nil uses checks.Adapter.
	Runner checks.Runner

	HeartbeatInterval time.Duration
	FlushInterval     time.Duration
	CompactInterval   time.Duration
	UpdateInterval    time.Duration
	BackoffBase       time.Duration
	// Unit scales check intervals/timeouts (tests); zero means one second.
	Unit time.Duration

	// UpdatePublicKey enables signed updates when non-nil.
	UpdatePublicKey ed25519.PublicKey
	// ExePath is the running binary (staging target for updates).
	ExePath string
	// AllowHTTPUpdateForTest permits http:// update downloads. Tests only.
	AllowHTTPUpdateForTest bool
}

// TokenPath returns the configured or default token path.
func TokenPath(c model.Config) string {
	if c.TokenPath != "" {
		return c.TokenPath
	}
	return tokenstore.DefaultPath(c.Database)
}

// BuildTasks expands devices x enabled profile checks.
func BuildTasks(c model.Config, profiles []model.Profile) []monitor.Task {
	byID := map[string]model.Profile{}
	for _, p := range profiles {
		byID[p.ID] = p
	}
	var tasks []monitor.Task
	for _, d := range c.Devices {
		for _, ch := range byID[d.Profile].Checks {
			if ch.Enabled {
				tasks = append(tasks, monitor.Task{Device: d, Check: ch})
			}
		}
	}
	return tasks
}

// VaultPath returns the configured or default credential vault path.
func VaultPath(c model.Config) string {
	if c.VaultPath != "" {
		return c.VaultPath
	}
	return filepath.Join(filepath.Dir(c.Database), "vault.json")
}

// NewAdapter builds the check adapter once per agent run: credential vault,
// device directory (for parent NVR lookups), per-device TLS policy and the
// shared session cache.
func NewAdapter(c model.Config) (checks.Adapter, error) {
	store, e := vault.Open(VaultPath(c))
	if e != nil {
		return checks.Adapter{}, fmt.Errorf("open credential vault: %w", e)
	}
	var tlsPolicies map[string]hikvision.TLSPolicy
	if len(c.DeviceTLS) > 0 {
		tlsPolicies = make(map[string]hikvision.TLSPolicy, len(c.DeviceTLS))
		for id, t := range c.DeviceTLS {
			tlsPolicies[id] = hikvision.TLSPolicy{CAFile: t.CAFile, PinSHA256: t.PinSHA256}
		}
	}
	return checks.Adapter{
		FFprobe:  c.FFprobe,
		FFmpeg:   c.FFmpeg,
		Creds:    checks.VaultSource(store),
		Devices:  checks.NewDeviceMap(c.Devices),
		TLS:      tlsPolicies,
		Sessions: checks.NewSessions(),
	}, nil
}

// Agent is one running edge process.
type Agent struct {
	cfg         model.Config
	opts        Options
	store       *Store
	client      *Client
	sched       *monitor.Scheduler
	tasks       int
	started     time.Time
	parentCheck string

	mu           sync.Mutex
	parentFailed map[string]bool // NVR device ID -> parent check is FAIL
	selfFailed   map[string]bool // any device ID -> its own parent check (connectivity) is FAIL
}

// Run starts the agent and blocks until ctx is cancelled, a fatal local
// error occurs, or a verified update is staged (returns update.ErrStaged).
func Run(ctx context.Context, c model.Config, profiles []model.Profile, opts Options) error {
	if opts.Credentials == nil {
		return ErrNotEnrolled
	}
	if e := ValidateCloudURL(c.CloudURL); e != nil {
		return e
	}
	store, e := OpenStore(ctx, c.Database)
	if e != nil {
		return fmt.Errorf("open local database: %w", e)
	}
	defer store.Close()
	a, e := newAgent(ctx, c, profiles, opts, store)
	if e != nil {
		return e
	}
	return a.run(ctx)
}

func newAgent(ctx context.Context, c model.Config, profiles []model.Profile, opts Options, store *Store) (*Agent, error) {
	setDefault(&opts.HeartbeatInterval, DefaultHeartbeatInterval)
	setDefault(&opts.FlushInterval, DefaultFlushInterval)
	setDefault(&opts.CompactInterval, DefaultCompactInterval)
	setDefault(&opts.BackoffBase, 2*time.Second)
	if c.UpdateCheckMinutes > 0 {
		setDefault(&opts.UpdateInterval, time.Duration(c.UpdateCheckMinutes)*time.Minute)
	}
	setDefault(&opts.UpdateInterval, DefaultUpdateInterval)
	if c.UpdateCheckMinutes < 0 {
		opts.UpdatePublicKey = nil
	}
	if opts.Runner == nil {
		adapter, e := NewAdapter(c)
		if e != nil {
			return nil, e
		}
		opts.Runner = adapter
	}
	a := &Agent{
		cfg:          c,
		opts:         opts,
		store:        store,
		client:       NewClient(c.CloudURL, opts.Credentials, opts.Version, opts.HTTPClient),
		started:      time.Now(),
		parentCheck:  c.ParentCheckID,
		parentFailed: map[string]bool{},
		selfFailed:   map[string]bool{},
	}
	if a.parentCheck == "" {
		a.parentCheck = DefaultParentCheckID
	}
	if e := a.loadParentStates(ctx); e != nil {
		return nil, e
	}
	tasks := BuildTasks(c, profiles)
	a.tasks = len(tasks)
	a.sched = monitor.New(tasks, opts.Runner, monitor.Options{Lanes: c.Lanes, Unit: opts.Unit, Skip: a.skip})
	return a, nil
}

func setDefault(d *time.Duration, v time.Duration) {
	if *d <= 0 {
		*d = v
	}
}

func (a *Agent) run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
	}()
	updateErr := make(chan error, 1)
	start := func(fn func(context.Context)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn(ctx)
		}()
	}
	start(a.heartbeatLoop)
	start(a.flushLoop)
	start(a.compactLoop)
	if a.opts.UpdatePublicKey != nil {
		start(func(ctx context.Context) {
			if e := a.updateLoop(ctx); e != nil {
				updateErr <- e
				cancel()
			}
		})
	}
	e := a.sched.Run(ctx, a.consume)
	select {
	case ue := <-updateErr:
		return ue
	default:
	}
	return e
}

// consume saves an outcome. Results already produced when shutdown starts
// are still persisted (the save ignores cancellation).
func (a *Agent) consume(o monitor.Outcome) error {
	o = a.gateParent(o)
	st, e := a.store.SaveResult(context.WithoutCancel(context.Background()), o)
	if e != nil {
		return fmt.Errorf("save check result: %w", e)
	}
	if o.Task.Check.ID == a.parentCheck {
		a.mu.Lock()
		a.selfFailed[o.Task.Device.ID] = st.Status == model.Fail
		if o.Task.Device.Kind == "nvr" {
			a.parentFailed[o.Task.Device.ID] = st.Status == model.Fail
		}
		a.mu.Unlock()
	}
	return nil
}

func (a *Agent) loadParentStates(ctx context.Context) error {
	rows, e := a.store.States(ctx)
	if e != nil {
		return e
	}
	nvr := map[string]bool{}
	for _, d := range a.cfg.Devices {
		if d.Kind == "nvr" {
			nvr[d.ID] = true
		}
	}
	for _, r := range rows {
		if r.CheckID != a.parentCheck {
			continue
		}
		a.selfFailed[r.DeviceID] = r.State.Status == model.Fail
		if nvr[r.DeviceID] {
			a.parentFailed[r.DeviceID] = r.State.Status == model.Fail
		}
	}
	return nil
}

func (a *Agent) parentDown(t monitor.Task) bool {
	if t.Device.ParentID == "" || !t.Check.RoutesViaParent() {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.parentFailed[t.Device.ParentID]
}

// skip answers via-NVR checks without probing while the parent NVR's
// connectivity is FAIL. Direct checks (tcp/rtsp/onvif to the camera's own
// address) always run.
func (a *Agent) skip(t monitor.Task) (model.Result, bool) {
	if a.parentDown(t) {
		return model.Result{Status: model.Unknown, Detail: ParentUnavailableDetail}, true
	}
	return model.Result{}, false
}

// gateParent covers the race where the NVR failed while a via-NVR probe was
// in flight: a FAIL is reported as UNKNOWN instead.
//
// It also stops one outage from looking like several faults: while a
// device's own connectivity check is FAIL, a FAIL from any of its other
// checks (typically "Device unreachable" from ISAPI) says nothing about disks
// or channels, so it is reported as UNKNOWN. The connectivity check carries
// the outage. Only checks that contact the device itself are gated: a
// camera's via-NVR answers stay meaningful when the camera is down. Devices
// without a connectivity check are not gated.
func (a *Agent) gateParent(o monitor.Outcome) monitor.Outcome {
	if o.Result.Status != model.Fail {
		return o
	}
	if a.parentDown(o.Task) {
		o.Result = model.Result{Status: model.Unknown, Detail: ParentUnavailableDetail}
		return o
	}
	direct := o.Task.Device.ParentID == "" || !o.Task.Check.RoutesViaParent()
	if direct && o.Task.Check.ID != a.parentCheck {
		a.mu.Lock()
		down := a.selfFailed[o.Task.Device.ID]
		a.mu.Unlock()
		if down {
			o.Result = model.Result{Status: model.Unknown, Detail: SelfUnreachableDetail}
		}
	}
	return o
}

func (a *Agent) heartbeatBody(ctx context.Context) HeartbeatRequest {
	depth, e := a.store.Depth(ctx)
	if e != nil {
		depth = -1
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return HeartbeatRequest{
		Version:            a.opts.Version,
		UptimeSeconds:      int64(time.Since(a.started).Seconds()),
		QueueDepth:         depth,
		Devices:            len(a.cfg.Devices),
		Checks:             a.tasks,
		MaxCheckLagSeconds: a.sched.Stats().MaxLag.Seconds(),
		HeapBytes:          ms.HeapAlloc,
	}
}

// outcomeClass classifies a cloud call result for logging and status.
func outcomeClass(e error) string {
	if e == nil {
		return "ok"
	}
	var se *StatusError
	if errors.As(e, &se) {
		switch {
		case se.Status == http.StatusUnauthorized:
			return "rejected (401): agent token invalid or revoked"
		case se.Status == http.StatusForbidden:
			if se.Code == "suspended" {
				return "suspended (403): company suspended"
			}
			return "forbidden (403)"
		case se.Status == http.StatusTooManyRequests:
			return "rate limited (429)"
		case se.Status >= 500:
			return fmt.Sprintf("server error (%d)", se.Status)
		}
		return fmt.Sprintf("HTTP %d", se.Status)
	}
	return "network error"
}

// logTransition logs only when the class of result changes, so an outage
// produces one line instead of one per retry.
func logTransition(prev *string, what string, e error) {
	cls := outcomeClass(e)
	if cls == *prev {
		return
	}
	defer func() { *prev = cls }()
	if e == nil {
		if *prev != "" {
			log.Printf("%s restored", what)
		}
		return
	}
	var se *StatusError
	switch {
	case errors.As(e, &se) && se.Status == http.StatusUnauthorized:
		log.Printf("%s: agent token rejected/revoked; monitoring continues locally, retrying with backoff", what)
	case errors.As(e, &se) && se.Status == http.StatusForbidden:
		log.Printf("%s: %s; monitoring and buffering continue locally, retrying with backoff", what, cls)
	default:
		log.Printf("%s failed: %s (%v); retrying with backoff", what, cls, e)
	}
}

func retryDelay(b *backoff, e error) time.Duration {
	d := b.Next()
	var se *StatusError
	if errors.As(e, &se) && se.RetryAfter > d {
		d = se.RetryAfter
	}
	if d > MaxBackoff {
		d = MaxBackoff
	}
	return d
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (a *Agent) heartbeatLoop(ctx context.Context) {
	bo := backoff{Base: a.opts.BackoffBase}
	prev := ""
	for {
		resp, e := a.client.Heartbeat(ctx, a.heartbeatBody(ctx))
		if ctx.Err() != nil {
			return
		}
		at := now()
		kv := []string{kvHeartbeatAt, at, kvHeartbeatRes, outcomeClass(e)}
		if e == nil {
			kv = append(kv, kvHeartbeatOKAt, at)
		}
		if se := a.store.Set(ctx, kv...); se != nil && ctx.Err() == nil {
			log.Printf("record heartbeat status: %v", se)
		}
		logTransition(&prev, "heartbeat", e)
		delay := a.opts.HeartbeatInterval
		if e == nil {
			bo.Reset()
			if resp.Rotate {
				a.rotate(ctx)
			}
		} else {
			delay = retryDelay(&bo, e)
		}
		if !sleep(ctx, delay) {
			return
		}
	}
}

func (a *Agent) rotate(ctx context.Context) {
	if !a.opts.Credentials.CanRotate() {
		log.Print("cloud requested token rotation, but the token comes from a development fallback (or a rotation is in progress); skipping")
		return
	}
	tok, e := a.client.Rotate(ctx)
	if e != nil {
		log.Printf("token rotation failed: %s; will retry on a later heartbeat", outcomeClass(e))
		return
	}
	if e = a.opts.Credentials.BeginRotation(tok); e != nil {
		log.Printf("could not store rotated token: %v", e)
		return
	}
	_ = a.store.Set(ctx, kvTokenRotated, now())
	log.Print("token rotation started; new token will be confirmed on next use")
}

func (a *Agent) flushLoop(ctx context.Context) {
	bo := backoff{Base: a.opts.BackoffBase}
	prev := ""
	for {
		n, e := a.flushOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if n > 0 || e != nil {
			if se := a.store.Set(ctx, kvFlushAt, now(), kvFlushRes, outcomeClass(e)); se != nil && ctx.Err() == nil {
				log.Printf("record flush status: %v", se)
			}
		}
		logTransition(&prev, "event delivery", e)
		delay := a.opts.FlushInterval
		switch {
		case e != nil:
			delay = retryDelay(&bo, e)
		case n == Batch:
			bo.Reset()
			delay = 0 // more queued; keep draining in order
		default:
			bo.Reset()
		}
		if !sleep(ctx, delay) {
			return
		}
	}
}

// flushOnce sends the oldest batch and deletes it only after a 2xx.
func (a *Agent) flushOnce(ctx context.Context) (int, error) {
	events, e := a.store.Pending(ctx, Batch)
	if e != nil || len(events) == 0 {
		return 0, e
	}
	if e = a.client.Events(ctx, events); e != nil {
		return 0, e
	}
	// Acknowledged: delete even if shutdown started, to avoid resending.
	if e = a.store.Ack(context.WithoutCancel(ctx), events[len(events)-1].Seq); e != nil {
		return 0, e
	}
	return len(events), nil
}

func (a *Agent) compactLoop(ctx context.Context) {
	for {
		n, e := a.store.Compact(ctx, a.cfg.OutboxMaxRows)
		if ctx.Err() != nil {
			return
		}
		if e != nil {
			log.Printf("outbox compaction failed: %v", e)
		} else if n > 0 {
			log.Printf("outbox above cap: dropped %d superseded UNKNOWN/PASS events (latest per check kept)", n)
		}
		if !sleep(ctx, a.opts.CompactInterval) {
			return
		}
	}
}

func (a *Agent) updateLoop(ctx context.Context) error {
	u := &update.Updater{
		Fetch:            a.client.UpdateInfo,
		HTTP:             a.opts.HTTPClient,
		PublicKey:        a.opts.UpdatePublicKey,
		CurrentVersion:   a.opts.Version,
		ExePath:          a.opts.ExePath,
		AllowHTTPForTest: a.opts.AllowHTTPUpdateForTest,
	}
	if u.ExePath == "" {
		log.Print("updates disabled: executable path unknown")
		return nil
	}
	for {
		v, e := u.CheckAndStage(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if e != nil {
			log.Printf("update check: %v", e)
		} else if v != "" {
			_ = a.store.Set(ctx, kvStagedUpdate, v)
			log.Printf("verified update %s staged next to the binary; exiting with code %d for the updater", v, update.ExitCodeUpdateStaged)
			return fmt.Errorf("%w (version %s)", update.ErrStaged, v)
		}
		if !sleep(ctx, a.opts.UpdateInterval) {
			return nil
		}
	}
}
