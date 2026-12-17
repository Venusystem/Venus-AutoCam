package monitor

import (
	"context"
	"github.com/Venusystem/venus-guard/internal/checks"
	"github.com/Venusystem/venus-guard/internal/model"
	"sync"
	"time"
)

type Task struct {
	Device model.Device
	Check  model.Check
}
type Outcome struct {
	Task   Task
	Result model.Result
	At     time.Time
}

// Independent bounded pools prevent video timeouts from starving connectivity.
func Run(ctx context.Context, tasks []Task, runner checks.Runner, consume func(Outcome) error) error {
	type lane struct {
		q chan Task
		n int
	}
	lanes := map[string]lane{"tcp": {make(chan Task, 128), 32}, "rtsp": {make(chan Task, 128), 4}, "api": {make(chan Task, 128), 8}}
	results := make(chan Outcome, 44)
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	for _, l := range lanes {
		for i := 0; i < l.n; i++ {
			wg.Add(1)
			go func(q chan Task) {
				defer wg.Done()
				for {
					select {
					case <-ctx.Done():
						return
					case t := <-q:
						x, stop := context.WithTimeout(ctx, time.Duration(t.Check.Timeout)*time.Second)
						r := runner.Probe(x, t.Device, t.Check)
						stop()
						select {
						case results <- Outcome{t, r, time.Now().UTC()}:
						case <-ctx.Done():
							return
						}
					}
				}
			}(l.q)
		}
	}
	due := make([]time.Time, len(tasks))
	index := map[string]int{}
	busy := map[int]bool{}
	key := func(t Task) string { return t.Device.ID + "\x00" + t.Check.ID }
	now := time.Now()
	for i, t := range tasks {
		index[key(t)] = i
		due[i] = now.Add(time.Duration(i%10) * time.Second)
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case r := <-results:
			i := index[key(r.Task)]
			busy[i] = false
			due[i] = r.At.Add(time.Duration(r.Task.Check.Interval) * time.Second)
			if e := consume(r); e != nil {
				return e
			}
		case now := <-ticker.C:
			for i, t := range tasks {
				if busy[i] || now.Before(due[i]) {
					continue
				}
				k := t.Check.Type
				if k != "tcp" && k != "rtsp" {
					k = "api"
				}
				select {
				case lanes[k].q <- t:
					busy[i] = true
				default:
				}
			}
		}
	}
}
