package tracker

import (
	"fmt"
	"sync"
	"time"
)

// Default request delays: the minimum time between the starts of two
// requests to the same site. They keep each site at or below the request
// rate the trackers used before delays were configurable.
const (
	DefaultVADelay   = 500 * time.Millisecond // at most 2 requests/second
	DefaultWakeDelay = 400 * time.Millisecond // at most 2.5 requests/second
	// MinRequestDelay stops a typo such as -va-delay 1ms from hammering a
	// site the trackers have no permission to load-test.
	MinRequestDelay = 100 * time.Millisecond
)

// ValidateRequestDelay rejects delays below MinRequestDelay.
func ValidateRequestDelay(d time.Duration) error {
	if d < MinRequestDelay {
		return fmt.Errorf("request delay %v is below the minimum of %v", d, MinRequestDelay)
	}
	return nil
}

// Pacer spaces out request starts. It is safe for concurrent use, so
// parallel workers share one rate limit instead of each sleeping on its own.
type Pacer struct {
	mu       sync.Mutex
	interval time.Duration
	next     time.Time
	now      func() time.Time
	sleep    func(time.Duration)
}

// NewPacer returns a Pacer that allows one request start per interval.
func NewPacer(interval time.Duration) *Pacer {
	return &Pacer{interval: interval, now: time.Now, sleep: time.Sleep}
}

// Wait blocks until the caller may start its next request. The first call
// returns immediately.
func (p *Pacer) Wait() {
	p.mu.Lock()
	now := p.now()
	start := p.next
	if start.Before(now) {
		start = now
	}
	p.next = start.Add(p.interval)
	p.mu.Unlock()

	if d := start.Sub(now); d > 0 {
		p.sleep(d)
	}
}
