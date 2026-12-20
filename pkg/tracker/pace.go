package tracker

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"time"
)

// Default request delays: the time between the starts of two requests to
// the same site. One second keeps each site at one request per second.
const (
	DefaultVADelay   = time.Second
	DefaultWakeDelay = time.Second
	// MinRequestDelay stops a typo such as -va-delay 1ms from hammering a
	// site the trackers have no permission to load-test.
	MinRequestDelay = 100 * time.Millisecond
	// MaxRequestDelay catches typos such as -va-delay 1s-3h.
	MaxRequestDelay = 10 * time.Minute
)

// Delay is the time between request starts: fixed (Min == Max) or a random
// duration from Min to Max, chosen again before each request. As a flag it
// is written "1s" or "1s-3s".
type Delay struct {
	Min, Max time.Duration
}

// FixedDelay returns a Delay that is always d.
func FixedDelay(d time.Duration) Delay { return Delay{Min: d, Max: d} }

// Random reports whether the delay varies between requests.
func (d Delay) Random() bool { return d.Max > d.Min }

// String formats the delay as accepted by Set: "1s" or "1s-3s".
func (d Delay) String() string {
	if d.Random() {
		return d.Min.String() + "-" + d.Max.String()
	}
	return d.Min.String()
}

// Set parses "1s", "750ms" or a range such as "1s-3s" (flag.Value).
func (d *Delay) Set(s string) error {
	s = strings.TrimSpace(s)
	minText, maxText, isRange := strings.Cut(s, "-")
	parsed, err := time.ParseDuration(strings.TrimSpace(minText))
	v := FixedDelay(parsed)
	if err == nil && isRange {
		v.Max, err = time.ParseDuration(strings.TrimSpace(maxText))
	}
	if err != nil {
		if isRange {
			return fmt.Errorf("invalid delay range %q (want e.g. 1s-3s, with a unit on both numbers)", s)
		}
		return fmt.Errorf("invalid delay %q (want e.g. 1s, 750ms or a range such as 1s-3s)", s)
	}
	if err := v.Validate(); err != nil {
		return err
	}
	*d = v
	return nil
}

// Validate checks the delay is within MinRequestDelay..MaxRequestDelay and
// that a range runs from low to high.
func (d Delay) Validate() error {
	if d.Min < MinRequestDelay {
		return fmt.Errorf("request delay %v is below the minimum of %v", d.Min, MinRequestDelay)
	}
	if d.Max < d.Min {
		return fmt.Errorf("request delay range %v-%v must run from low to high", d.Min, d.Max)
	}
	if d.Max > MaxRequestDelay {
		return fmt.Errorf("request delay %v is above the maximum of %v", d.Max, MaxRequestDelay)
	}
	return nil
}

// ValidateRequestDelay rejects fixed delays outside the allowed range.
func ValidateRequestDelay(d time.Duration) error { return FixedDelay(d).Validate() }

// Pacer spaces out request starts. It is safe for concurrent use, so
// parallel workers share one rate limit instead of each sleeping on its own.
type Pacer struct {
	mu     sync.Mutex
	delay  Delay
	next   time.Time
	now    func() time.Time
	sleep  func(time.Duration)
	random func(n int64) int64 // uniform in [0, n)
}

// NewPacer returns a Pacer that starts one request per delay. A random delay
// is chosen again for each gap.
func NewPacer(delay Delay) *Pacer {
	return &Pacer{delay: delay, now: time.Now, sleep: time.Sleep, random: rand.Int64N}
}

// gap returns the time to leave before the next request start.
func (p *Pacer) gap() time.Duration {
	if !p.delay.Random() {
		return p.delay.Min
	}
	return p.delay.Min + time.Duration(p.random(int64(p.delay.Max-p.delay.Min)+1))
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
	p.next = start.Add(p.gap())
	p.mu.Unlock()

	if d := start.Sub(now); d > 0 {
		p.sleep(d)
	}
}
