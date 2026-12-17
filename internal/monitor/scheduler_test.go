package monitor

import (
	"context"
	"fmt"
	"github.com/Venusystem/venus-guard/internal/model"
	"sync/atomic"
	"testing"
	"time"
)

type fake struct{ active, max atomic.Int32 }

func (f *fake) Probe(ctx context.Context, d model.Device, c model.Check) model.Result {
	a := f.active.Add(1)
	defer f.active.Add(-1)
	for {
		m := f.max.Load()
		if a <= m || f.max.CompareAndSwap(m, a) {
			break
		}
	}
	select {
	case <-ctx.Done():
	case <-time.After(25 * time.Millisecond):
	}
	return model.Result{Status: model.Pass}
}
func Test64VideoTasksBounded(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var tasks []Task
	for i := 0; i < 64; i++ {
		tasks = append(tasks, Task{model.Device{ID: fmt.Sprint(i)}, model.Check{ID: "video", Type: "rtsp", Interval: 60, Timeout: 1}})
	}
	f := &fake{}
	count := 0
	e := Run(ctx, tasks, f, func(Outcome) error {
		count++
		if count == 64 {
			cancel()
		}
		return nil
	})
	if e != nil || count != 64 || f.max.Load() > 4 {
		t.Fatalf("count=%d concurrency=%d err=%v", count, f.max.Load(), e)
	}
}
