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
	p := NewPacer(FixedDelay(500 * time.Millisecond))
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
	p := NewPacer(FixedDelay(interval))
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

func TestRandomDelayPicksEachGapInRange(t *testing.T) {
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var slept []time.Duration
	p := NewPacer(Delay{Min: time.Second, Max: 3 * time.Second})
	p.now = func() time.Time { return clock }
	p.sleep = func(d time.Duration) { slept = append(slept, d); clock = clock.Add(d) }
	picks := []int64{0, int64(2 * time.Second), int64(750 * time.Millisecond), 0}
	var asked []int64
	p.random = func(n int64) int64 { asked = append(asked, n); v := picks[0]; picks = picks[1:]; return v }

	for i := 0; i < 4; i++ {
		p.Wait()
	}
	want := []time.Duration{time.Second, 3 * time.Second, 1750 * time.Millisecond}
	if len(slept) != len(want) {
		t.Fatalf("slept %v, want %v", slept, want)
	}
	for i := range want {
		if slept[i] != want[i] {
			t.Fatalf("slept %v, want %v", slept, want)
		}
	}
	// The whole range, both ends included, down to the nanosecond.
	if asked[0] != int64(2*time.Second)+1 {
		t.Fatalf("random range %d", asked[0])
	}
}

func TestRandomDelayStaysInRange(t *testing.T) {
	p := NewPacer(Delay{Min: time.Second, Max: 3 * time.Second})
	seen := map[bool]bool{}
	for i := 0; i < 2000; i++ {
		g := p.gap()
		if g < time.Second || g > 3*time.Second {
			t.Fatalf("gap %v outside 1s-3s", g)
		}
		seen[g%time.Second != 0] = true
	}
	if !seen[true] {
		t.Fatal("no fractional-second gaps")
	}
}

func TestDelayFlagParsing(t *testing.T) {
	for in, want := range map[string]Delay{
		"1s":         FixedDelay(time.Second),
		"750ms":      FixedDelay(750 * time.Millisecond),
		"1s-3s":      {time.Second, 3 * time.Second},
		" 1.5s - 4s": {1500 * time.Millisecond, 4 * time.Second},
		"2s-2s":      FixedDelay(2 * time.Second),
		"500ms-1m":   {500 * time.Millisecond, time.Minute},
	} {
		var d Delay
		if err := d.Set(in); err != nil || d != want {
			t.Errorf("Set(%q) = %v, %v; want %v", in, d, err, want)
		}
	}
	for _, in := range []string{"", "fast", "1-3s", "1s-", "3s-1s", "50ms", "50ms-1s", "1s-11m", "-1s"} {
		d := FixedDelay(time.Second)
		if err := d.Set(in); err == nil || d != FixedDelay(time.Second) {
			t.Errorf("Set(%q) accepted or changed the value: %v %v", in, d, err)
		}
	}
	if s := (Delay{time.Second, 3 * time.Second}).String(); s != "1s-3s" {
		t.Errorf("String() = %q", s)
	}
	if s := FixedDelay(time.Second).String(); s != "1s" {
		t.Errorf("String() = %q", s)
	}
}
