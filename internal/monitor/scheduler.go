// Package monitor schedules device checks on bounded, independent worker lanes.
//
// Design points:
//   - Each lane (tcp, video, api) has its own fixed worker pool so slow video
//     probes can never starve connectivity checks.
//   - Every task's first run is staggered across its interval by a stable hash
//     of device ID + check ID, so restarts do not produce a thundering herd.
//   - Runs are fixed-rate (drift free) with a small symmetric jitter.
//   - A task is never queued or run twice concurrently.
//   - The scheduler tracks how far behind schedule the worst task is (lag).
package monitor

import (
	"context"
	"hash/fnv"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/Venusystem/venus-guard/internal/checks"
	"github.com/Venusystem/venus-guard/internal/model"
)

// Task is one check on one device.
type Task struct {
	Device model.Device
	Check  model.Check
}

// Outcome is the result of running (or skipping) a task.
type Outcome struct {
	Task   Task
	Result model.Result
	// At is when the result was produced (UTC).
	At time.Time
	// Skipped is true when the probe was not run because Options.Skip
	// supplied the result (for example, parent NVR unavailable).
	Skipped bool
}

// Lane names.
const (
	LaneTCP   = "tcp"
	LaneVideo = "video"
	LaneAPI   = "api"
)

// Default lane sizes.
const (
	DefaultTCPWorkers   = 32
	DefaultAPIWorkers   = 8
	DefaultVideoWorkers = 4
	DefaultJitter       = 0.05
)

// LaneFor routes a check type to a lane: tcp to the tcp lane; rtsp and
// frozen-video to the video lane; everything else to the api lane.
func LaneFor(checkType string) string {
	switch checkType {
	case model.CheckTCP:
		return LaneTCP
	case model.CheckRTSP, model.CheckFrozenVideo:
		return LaneVideo
	default:
		return LaneAPI
	}
}

// Options configures a Scheduler. The zero value uses production defaults.
type Options struct {
	// Lanes sets worker counts; zero fields use the defaults (32/8/4).
	Lanes model.Lanes
	// Unit is the real duration of one configured "second" in
	// interval_seconds and timeout_seconds. Default time.Second; tests use
	// a smaller unit to time-scale schedules.
	Unit time.Duration
	// Jitter is the symmetric random offset applied to each run, as a
	// fraction of the interval. Zero means DefaultJitter; negative disables.
	Jitter float64
	// Skip, when set, is consulted before a due task is dispatched. If it
	// returns true the probe is not run and the returned result is consumed
	// as the task's outcome.
	Skip func(Task) (model.Result, bool)
}

// Stats is a point-in-time view of the scheduler.
type Stats struct {
	Tasks   int
	Queued  int
	Running int
	// MaxLag is how far behind schedule the worst task is: for a task that
	// is due or queued, now minus its due time; for a running task, how late
	// it started.
	MaxLag time.Duration
}

type taskState int

const (
	stateIdle taskState = iota
	stateQueued
	stateRunning
)

type slot struct {
	task     Task
	lane     string
	interval time.Duration
	timeout  time.Duration
	base     time.Time // drift-free schedule anchor
	due      time.Time // base plus jitter
	state    taskState
	started  time.Time
	startLag time.Duration
}

// Scheduler runs tasks on bounded lanes. Create it with New.
type Scheduler struct {
	runner checks.Runner
	opts   Options
	mu     sync.Mutex
	slots  []slot
}

// New prepares a scheduler for the given tasks.
func New(tasks []Task, runner checks.Runner, opts Options) *Scheduler {
	if opts.Unit <= 0 {
		opts.Unit = time.Second
	}
	if opts.Jitter == 0 {
		opts.Jitter = DefaultJitter
	}
	if opts.Jitter < 0 {
		opts.Jitter = 0
	}
	if opts.Lanes.TCP <= 0 {
		opts.Lanes.TCP = DefaultTCPWorkers
	}
	if opts.Lanes.API <= 0 {
		opts.Lanes.API = DefaultAPIWorkers
	}
	if opts.Lanes.Video <= 0 {
		opts.Lanes.Video = DefaultVideoWorkers
	}
	s := &Scheduler{runner: runner, opts: opts, slots: make([]slot, len(tasks))}
	for i, t := range tasks {
		interval := time.Duration(t.Check.Interval) * opts.Unit
		if interval <= 0 {
			interval = 60 * opts.Unit
		}
		timeout := time.Duration(t.Check.Timeout) * opts.Unit
		if timeout <= 0 {
			timeout = interval
		}
		s.slots[i] = slot{task: t, lane: LaneFor(t.Check.Type), interval: interval, timeout: timeout}
	}
	return s
}

// StaggerFraction returns a stable value in [0,1) for a device/check pair,
// used to spread first runs across the interval.
func StaggerFraction(deviceID, checkID string) float64 {
	h := fnv.New64a()
	h.Write([]byte(deviceID))
	h.Write([]byte{0})
	h.Write([]byte(checkID))
	return float64(h.Sum64()%1_000_000) / 1_000_000
}

// Run is the compatibility entry point: production defaults, no skip hook.
func Run(ctx context.Context, tasks []Task, runner checks.Runner, consume func(Outcome) error) error {
	return New(tasks, runner, Options{}).Run(ctx, consume)
}

// Stats returns the current scheduler statistics. Safe for concurrent use.
func (s *Scheduler) Stats() Stats {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Stats{Tasks: len(s.slots)}
	for i := range s.slots {
		sl := &s.slots[i]
		var lag time.Duration
		switch sl.state {
		case stateRunning:
			st.Running++
			lag = sl.startLag
		case stateQueued:
			st.Queued++
			lag = now.Sub(sl.due)
		default:
			if !sl.due.IsZero() {
				lag = now.Sub(sl.due)
			}
		}
		if lag > st.MaxLag {
			st.MaxLag = lag
		}
	}
	return st
}

func (s *Scheduler) jitter(interval time.Duration) time.Duration {
	if s.opts.Jitter == 0 {
		return 0
	}
	span := float64(interval) * s.opts.Jitter
	return time.Duration((rand.Float64()*2 - 1) * span)
}

// Run executes tasks until ctx is cancelled or consume returns an error.
// consume is always called from the Run goroutine, never concurrently.
func (s *Scheduler) Run(ctx context.Context, consume func(Outcome) error) error {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
	}()

	sizes := map[string]int{LaneTCP: s.opts.Lanes.TCP, LaneAPI: s.opts.Lanes.API, LaneVideo: s.opts.Lanes.Video}
	perLane := map[string]int{}
	for i := range s.slots {
		perLane[s.slots[i].lane]++
	}
	// Each queue can hold every task of its lane, and a task is queued at
	// most once, so dispatch never blocks.
	queues := map[string]chan int{}
	workers := 0
	for lane, n := range sizes {
		queues[lane] = make(chan int, perLane[lane]+1)
		workers += n
	}
	results := make(chan indexed, workers)

	for lane, n := range sizes {
		for w := 0; w < n; w++ {
			wg.Add(1)
			go func(q chan int) {
				defer wg.Done()
				s.worker(ctx, q, results)
			}(queues[lane])
		}
	}

	start := time.Now()
	s.mu.Lock()
	for i := range s.slots {
		sl := &s.slots[i]
		offset := time.Duration(StaggerFraction(sl.task.Device.ID, sl.task.Check.ID) * float64(sl.interval))
		sl.base = start.Add(offset)
		sl.due = sl.base
	}
	s.mu.Unlock()

	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case r := <-results:
			s.finish(r.idx, r.outcome.At)
			if e := consume(r.outcome); e != nil {
				return e
			}
		case <-timer.C:
			skipped := s.dispatch(queues)
			for _, o := range skipped {
				if e := consume(o); e != nil {
					return e
				}
			}
		}
		// Re-arm for the earliest idle task; a finished task may now be due
		// earlier than the previously armed wake-up.
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(s.nextWake())
	}
}

// dispatch queues every idle task that is due and returns outcomes for
// tasks that the Skip hook answered without probing.
func (s *Scheduler) dispatch(queues map[string]chan int) []Outcome {
	now := time.Now()
	var skipped []Outcome
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.slots {
		sl := &s.slots[i]
		if sl.state != stateIdle || now.Before(sl.due) {
			continue
		}
		if s.opts.Skip != nil {
			if r, skip := s.opts.Skip(sl.task); skip {
				at := time.Now().UTC()
				s.rescheduleLocked(sl, at)
				skipped = append(skipped, Outcome{Task: sl.task, Result: r, At: at, Skipped: true})
				continue
			}
		}
		sl.state = stateQueued
		queues[sl.lane] <- i
	}
	return skipped
}

type indexed struct {
	idx     int
	outcome Outcome
}

func (s *Scheduler) worker(ctx context.Context, q chan int, results chan<- indexed) {
	for {
		select {
		case <-ctx.Done():
			return
		case i := <-q:
			s.mu.Lock()
			sl := &s.slots[i]
			sl.state = stateRunning
			sl.started = time.Now()
			sl.startLag = sl.started.Sub(sl.due)
			if sl.startLag < 0 {
				sl.startLag = 0
			}
			task, timeout := sl.task, sl.timeout
			s.mu.Unlock()

			probeCtx, stop := context.WithTimeout(ctx, timeout)
			r := s.runner.Probe(probeCtx, task.Device, task.Check)
			stop()

			select {
			case results <- indexed{idx: i, outcome: Outcome{Task: task, Result: r, At: time.Now().UTC()}}:
			case <-ctx.Done():
				return
			}
		}
	}
}

func (s *Scheduler) finish(i int, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rescheduleLocked(&s.slots[i], at)
}

// rescheduleLocked advances the drift-free anchor by one interval. If the
// task overran (anchor already in the past) it is re-anchored to now.
func (s *Scheduler) rescheduleLocked(sl *slot, now time.Time) {
	sl.state = stateIdle
	sl.base = sl.base.Add(sl.interval)
	if sl.base.Before(now) {
		sl.base = now
	}
	sl.due = sl.base.Add(s.jitter(sl.interval))
}

func (s *Scheduler) nextWake() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	var next time.Time
	for i := range s.slots {
		sl := &s.slots[i]
		if sl.state != stateIdle {
			continue
		}
		if next.IsZero() || sl.due.Before(next) {
			next = sl.due
		}
	}
	if next.IsZero() {
		return time.Hour
	}
	d := time.Until(next)
	if d < 0 {
		d = 0
	}
	return d
}
