package tracker

import (
	"sort"
	"sync"
	"testing"
	"time"
)

func TestPacerSpacesRequestStarts(t *testing.T) {
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var slept []time.Duration
	p := NewPacer(500 * time.Millisecond)
	p.now = func() time.Time { return clock }
	p.sleep = func(d time.Duration) { slept = append(slept, d); clock = clock.Add(d) }

	p.Wait() // first request: no wait
	clock = clock.Add(100 * time.Millisecond)
	p.Wait() // 100ms elapsed: wait the remaining 400ms
	clock = clock.Add(2 * time.Second)
	p.Wait() // slow request: no extra wait

	want := []time.Duration{400 * time.Millisecond}
	if len(slept) != len(want) || slept[0] != want[0] {
		t.Fatalf("slept %v, want %v", slept, want)
	}
}

func TestPacerIsSharedAcrossGoroutines(t *testing.T) {
	const interval, workers = 20 * time.Millisecond, 6
	p := NewPacer(interval)
	var mu sync.Mutex
	var starts []time.Time
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.Wait()
			mu.Lock()
			starts = append(starts, time.Now())
			mu.Unlock()
		}()
	}
	wg.Wait()
	sort.Slice(starts, func(i, j int) bool { return starts[i].Before(starts[j]) })
	// Allow a little scheduler jitter below the interval.
	if total := starts[len(starts)-1].Sub(starts[0]); total < (workers-1)*interval-5*time.Millisecond {
		t.Fatalf("%d starts spanned %v; want at least %v", workers, total, (workers-1)*interval)
	}
}

func TestValidateRequestDelay(t *testing.T) {
	if err := ValidateRequestDelay(50 * time.Millisecond); err == nil {
		t.Fatal("50ms should be rejected")
	}
	for _, d := range []time.Duration{MinRequestDelay, DefaultVADelay, DefaultWakeDelay, 5 * time.Second} {
		if err := ValidateRequestDelay(d); err != nil {
			t.Fatalf("%v rejected: %v", d, err)
		}
	}
}
