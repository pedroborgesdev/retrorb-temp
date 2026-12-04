package downloader

import (
	"context"
	"sync"
	"time"
)

// byteRateLimiter implements a thread-safe token bucket limiter for aggregate download throughput.
type byteRateLimiter struct {
	mu          sync.Mutex
	bytesPerSec float64
	burst       float64
	tokens      float64
	last        time.Time
}

func newByteRateLimiter(bytesPerSec int64) *byteRateLimiter {
	if bytesPerSec <= 0 {
		return nil
	}
	burst := float64(bytesPerSec) / 4
	const minBurst = float64(128 * 1024)
	if burst < minBurst {
		burst = minBurst
	}
	if burst > float64(bytesPerSec) {
		burst = float64(bytesPerSec)
	}
	return &byteRateLimiter{
		bytesPerSec: float64(bytesPerSec),
		burst:       burst,
		tokens:      burst,
		last:        time.Now(),
	}
}

// WaitN blocks until n bytes of bandwidth quota are available or ctx is cancelled.
func (l *byteRateLimiter) WaitN(ctx context.Context, n int) error {
	if l == nil || n <= 0 {
		return nil
	}
	need := float64(n)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		l.mu.Lock()
		now := time.Now()
		elapsed := now.Sub(l.last).Seconds()
		if elapsed > 0 {
			l.tokens += elapsed * l.bytesPerSec
			if l.tokens > l.burst {
				l.tokens = l.burst
			}
			l.last = now
		}
		if l.tokens >= need {
			l.tokens -= need
			l.mu.Unlock()
			return nil
		}
		deficit := need - l.tokens
		waitDur := time.Duration((deficit / l.bytesPerSec) * float64(time.Second))
		if waitDur < time.Millisecond {
			waitDur = time.Millisecond
		}
		l.mu.Unlock()

		timer := time.NewTimer(waitDur)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
