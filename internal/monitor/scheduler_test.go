package monitor

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Venusystem/venus-guard/internal/model"
)

// fake is a runner that records concurrency per lane and per task and the
// start time of every probe.
type fake struct {
	delay map[string]time.Duration // by check type

	mu       sync.Mutex
	active   map[string]int // by lane
	max      map[string]int
	perTask  map[string]int // concurrent runs of one task
	overlap  bool
	starts   map[string][]time.Time
	totalRun atomic.Int64
}

func newFake(delay map[string]time.Duration) *fake {
	return &fake{
		delay:   delay,
		active:  map[string]int{},
		max:     map[string]int{},
		perTask: map[string]int{},
		starts:  map[string][]time.Time{},
	}
}

func (f *fake) Probe(ctx context.Context, d model.Device, c model.Check) model.Result {
	lane := LaneFor(c.Type)
	key := d.ID + "/" + c.ID
	f.mu.Lock()
	f.active[lane]++
	if f.active[lane] > f.max[lane] {
		f.max[lane] = f.active[lane]
	}
	f.perTask[key]++
	if f.perTask[key] > 1 {
		f.overlap = true
	}
	f.starts[key] = append(f.starts[key], time.Now())
	f.mu.Unlock()
	f.totalRun.Add(1)

	select {
	case <-ctx.Done():
	case <-time.After(f.delay[c.Type]):
	}

	f.mu.Lock()
	f.active[lane]--
	f.perTask[key]--
	f.mu.Unlock()
	return model.Result{Status: model.Pass}
}

func TestLaneFor(t *testing.T) {
	cases := map[string]string{
		"tcp":                      LaneTCP,
		"rtsp":                     LaneVideo,
		"frozen-video":             LaneVideo,
		"isapi":                    LaneAPI,
		"onvif":                    LaneAPI,
		"hikvision-channel-status": LaneAPI,
		"":                         LaneAPI,
	}
	for typ, want := range cases {
		if got := LaneFor(typ); got != want {
			t.Errorf("LaneFor(%q)=%q want %q", typ, got, want)
		}
	}
}

func TestStaggerIsStableAndSpread(t *testing.T) {
	a := StaggerFraction("cam-001", "connectivity")
	if a != StaggerFraction("cam-001", "connectivity") {
		t.Fatal("stagger must be deterministic")
	}
	buckets := make([]int, 10)
	for i := 0; i < 1000; i++ {
		f := StaggerFraction(fmt.Sprintf("cam-%03d", i), "connectivity")
		if f < 0 || f >= 1 {
			t.Fatalf("fraction out of range: %v", f)
		}
		buckets[int(f*10)]++
	}
	for i, n := range buckets {
		// Uniform would be 100 per bucket; allow a wide margin.
		if n < 50 || n > 150 {
			t.Fatalf("bucket %d has %d of 1000; stagger is not spread: %v", i, n, buckets)
		}
	}
}

// Test64VideoTasksBounded: 64 video tasks never exceed the video lane size.
// Behaviour change: first runs are now staggered across the interval, so the
// test uses a scaled time unit instead of waiting a real minute.
func Test64VideoTasksBounded(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var tasks []Task
	for i := 0; i < 64; i++ {
		tasks = append(tasks, Task{model.Device{ID: fmt.Sprint(i)}, model.Check{ID: "video", Type: "rtsp", Interval: 60, Timeout: 1}})
	}
	f := newFake(map[string]time.Duration{"rtsp": 25 * time.Millisecond})
	count := 0
	s := New(tasks, f, Options{Unit: 10 * time.Millisecond})
	e := s.Run(ctx, func(Outcome) error {
		count++
		if count == 64 {
			cancel()
		}
		return nil
	})
	if e != nil || count != 64 || f.max[LaneVideo] > DefaultVideoWorkers {
		t.Fatalf("count=%d concurrency=%d err=%v", count, f.max[LaneVideo], e)
	}
}

func TestNoOverlapWhenProbeExceedsInterval(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	tasks := []Task{{model.Device{ID: "d"}, model.Check{ID: "slow", Type: "isapi", Interval: 1, Timeout: 10}}}
	// Probe takes 5 intervals.
	f := newFake(map[string]time.Duration{"isapi": 50 * time.Millisecond})
	s := New(tasks, f, Options{Unit: 10 * time.Millisecond})
	if e := s.Run(ctx, func(Outcome) error { return nil }); e != nil {
		t.Fatal(e)
	}
	if f.overlap {
		t.Fatal("same task ran concurrently")
	}
	if f.totalRun.Load() < 3 {
		t.Fatalf("expected back-to-back runs, got %d", f.totalRun.Load())
	}
}

func TestSkipHookAvoidsProbe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tasks := []Task{
		{model.Device{ID: "cam"}, model.Check{ID: "recording", Type: "recording-search", Interval: 1, Timeout: 1}},
		{model.Device{ID: "cam"}, model.Check{ID: "connectivity", Type: "tcp", Interval: 1, Timeout: 1}},
	}
	f := newFake(nil)
	skip := func(t Task) (model.Result, bool) {
		if t.Check.ID == "recording" {
			return model.Result{Status: model.Unknown, Detail: "parent NVR unavailable"}, true
		}
		return model.Result{}, false
	}
	seen := map[string]Outcome{}
	s := New(tasks, f, Options{Unit: 10 * time.Millisecond, Skip: skip})
	e := s.Run(ctx, func(o Outcome) error {
		seen[o.Task.Check.ID] = o
		if len(seen) == 2 {
			cancel()
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	rec := seen["recording"]
	if !rec.Skipped || rec.Result.Status != model.Unknown {
		t.Fatalf("recording outcome: %+v", rec)
	}
	if seen["connectivity"].Skipped {
		t.Fatal("direct check must still be probed")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.starts["cam/recording"]) != 0 {
		t.Fatal("skipped check must not be probed")
	}
}

// TestFleet256x2 is a synthetic, time-scaled load test: 256 devices x 2
// checks (tcp + rtsp) with a fake runner. One configured second = 10ms, so
// a 30s tcp interval is 300ms and a 60s video interval is 600ms. It checks
// that lanes stay bounded, that every task's first run lands within its
// interval and that gaps between runs stay within interval*(1+2*jitter)
// plus scheduling slack. Numbers are synthetic, not field measurements.
func TestFleet256x2(t *testing.T) {
	if testing.Short() {
		t.Skip("time-scaled load test")
	}
	const unit = 10 * time.Millisecond
	const tcpInterval, videoInterval = 30, 60
	var tasks []Task
	for i := 0; i < 256; i++ {
		d := model.Device{ID: fmt.Sprintf("cam-%03d", i)}
		tasks = append(tasks,
			Task{d, model.Check{ID: "connectivity", Type: "tcp", Interval: tcpInterval, Timeout: 3}},
			Task{d, model.Check{ID: "video", Type: "rtsp", Interval: videoInterval, Timeout: 12}},
		)
	}
	// Video lane load: 256 * 6ms / 4 workers = 384ms per 600ms interval.
	f := newFake(map[string]time.Duration{"tcp": 5 * time.Millisecond, "rtsp": 6 * time.Millisecond})
	lanes := model.Lanes{TCP: 32, API: 8, Video: 4}
	s := New(tasks, f, Options{Unit: unit, Lanes: lanes})

	run := 3 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), run)
	defer cancel()
	var maxLag time.Duration
	var lagMu sync.Mutex
	go func() {
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				st := s.Stats()
				lagMu.Lock()
				if st.MaxLag > maxLag {
					maxLag = st.MaxLag
				}
				lagMu.Unlock()
			}
		}
	}()
	start := time.Now()
	if e := s.Run(ctx, func(Outcome) error { return nil }); e != nil {
		t.Fatal(e)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if f.max[LaneTCP] > lanes.TCP || f.max[LaneVideo] > lanes.Video || f.max[LaneAPI] > 0 {
		t.Fatalf("lane bound exceeded: %v", f.max)
	}
	if f.overlap {
		t.Fatal("a task overlapped itself")
	}
	// Slack covers timer resolution, -race overhead and the queue wait
	// inherent in 4 video workers.
	const slack = 150 * time.Millisecond
	worstFirst, worstGapRatio := 0.0, 0.0
	for _, task := range tasks {
		key := task.Device.ID + "/" + task.Check.ID
		interval := time.Duration(task.Check.Interval) * unit
		st := f.starts[key]
		if len(st) == 0 {
			t.Fatalf("%s never ran", key)
		}
		first := st[0].Sub(start)
		if first > interval+slack {
			t.Fatalf("%s first run after %v (interval %v)", key, first, interval)
		}
		if r := float64(first) / float64(interval); r > worstFirst {
			worstFirst = r
		}
		for i := 1; i < len(st); i++ {
			gap := st[i].Sub(st[i-1])
			limit := time.Duration(float64(interval)*(1+2*DefaultJitter)) + slack
			if gap > limit {
				t.Fatalf("%s gap %v exceeds %v", key, gap, limit)
			}
			if r := float64(gap) / float64(interval); r > worstGapRatio {
				worstGapRatio = r
			}
		}
	}
	lagMu.Lock()
	defer lagMu.Unlock()
	t.Logf("SYNTHETIC (fake runner, 1s=10ms): %d tasks, %d probes in %v; max concurrency tcp=%d video=%d; "+
		"worst first-run at %.2f of interval; worst gap %.2f of interval; max observed lag %v (scaled)",
		len(tasks), f.totalRun.Load(), run, f.max[LaneTCP], f.max[LaneVideo], worstFirst, worstGapRatio, maxLag)
}
