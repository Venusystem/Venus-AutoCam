package edge

import (
	"math/rand/v2"
	"time"
)

// MaxBackoff caps retry delays for cloud calls.
const MaxBackoff = 5 * time.Minute

// backoff is exponential backoff with "equal jitter": the delay is half the
// exponential step plus a random amount up to the other half, capped at Max.
type backoff struct {
	Base time.Duration
	Max  time.Duration
	n    int
}

func (b *backoff) Next() time.Duration {
	max := b.Max
	if max <= 0 {
		max = MaxBackoff
	}
	d := b.Base
	for i := 0; i < b.n && d < max; i++ {
		d *= 2
	}
	if d > max {
		d = max
	}
	b.n++
	half := d / 2
	return half + time.Duration(rand.Int64N(int64(half)+1))
}

func (b *backoff) Reset() { b.n = 0 }
