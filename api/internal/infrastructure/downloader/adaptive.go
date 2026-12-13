package downloader

import (
	"sync"
	"time"
)

type adaptiveController struct {
	mu           sync.Mutex
	enabled      bool
	evalInterval time.Duration

	target      int
	maxAllowed  int
	peak        int
	bestSpeed   float64
	bestConns   int
	locked      bool
	lastEvalAt  time.Time
	lastBytes   int64
	cooldownEnd time.Time
}

func newAdaptiveController(enabled bool, initial, maxConns int, evalInterval time.Duration) *adaptiveController {
	if initial < 1 {
		initial = 1
	}
	if maxConns < initial {
		maxConns = initial
	}
	if evalInterval <= 0 {
		evalInterval = 1200 * time.Millisecond
	}
	now := time.Now()
	return &adaptiveController{
		enabled:      enabled,
		evalInterval: evalInterval,
		target:       initial,
		maxAllowed:   maxConns,
		peak:         initial,
		bestConns:    initial,
		lastEvalAt:   now,
	}
}

func (a *adaptiveController) DesiredWorkers(now time.Time) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	if now.Before(a.cooldownEnd) && a.target > 1 {
		return 1
	}
	return a.target
}

func (a *adaptiveController) PeakConnections() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.peak
}

func (a *adaptiveController) Evaluate(totalDownloaded int64, now time.Time) (target int, speedBytesPerSec float64) {
	a.mu.Lock()
	defer a.mu.Unlock()

	elapsed := now.Sub(a.lastEvalAt)
	if elapsed <= 0 {
		return a.target, a.bestSpeed
	}
	delta := totalDownloaded - a.lastBytes
	if delta < 0 {
		delta = 0
	}
	speedBytesPerSec = float64(delta) / elapsed.Seconds()

	if elapsed < a.evalInterval {
		return a.target, speedBytesPerSec
	}

	a.lastEvalAt = now
	a.lastBytes = totalDownloaded

	if !a.enabled || a.locked || now.Before(a.cooldownEnd) {
		return a.target, speedBytesPerSec
	}

	if delta == 0 && a.bestSpeed == 0 {
		return a.target, 0
	}

	if a.bestSpeed == 0 && delta > 0 {
		a.bestSpeed = speedBytesPerSec
		a.bestConns = a.target
		a.target = nextConcurrencyStep(a.target, a.maxAllowed)
		if a.target > a.peak {
			a.peak = a.target
		}
		return a.target, speedBytesPerSec
	}

	if speedBytesPerSec >= a.bestSpeed*1.10 {
		a.bestSpeed = speedBytesPerSec
		a.bestConns = a.target
		if a.target < a.maxAllowed {
			a.target = nextConcurrencyStep(a.target, a.maxAllowed)
			if a.target > a.peak {
				a.peak = a.target
			}
		} else {
			a.locked = true
		}
	} else if speedBytesPerSec < a.bestSpeed*0.90 || a.target > a.bestConns {

		a.target = a.bestConns
		a.locked = true
	} else {
		a.locked = true
	}

	return a.target, speedBytesPerSec
}

func (a *adaptiveController) RecordRateLimit(retryAfter time.Duration, now time.Time) time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.target > 1 {
		a.target = max(1, a.target/2)
	}
	if a.target < a.maxAllowed {
		a.maxAllowed = a.target
	}
	if a.bestConns > a.target {
		a.bestConns = a.target
	}
	a.locked = true

	delay := retryAfter
	if delay < 250*time.Millisecond {
		delay = 500 * time.Millisecond
	}
	if delay > 30*time.Second {
		delay = 30 * time.Second
	}
	until := now.Add(delay)
	if until.After(a.cooldownEnd) {
		a.cooldownEnd = until
	}
	return delay
}

func (a *adaptiveController) RecordTransientError() {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.target > 1 {
		a.target--
	}
	if a.bestConns > a.target {
		a.bestConns = a.target
	}
	a.locked = true
}

func nextConcurrencyStep(current, maxAllowed int) int {
	var next int
	switch {
	case current < 2:
		next = 2
	case current < 4:
		next = 4
	case current < 8:
		next = 8
	case current < 12:
		next = 12
	default:
		next = current + 4
	}
	if next > maxAllowed {
		return maxAllowed
	}
	return next
}
