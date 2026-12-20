package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ddbrain/bourbontracker/pkg/tracker"
)

func testDashboard() (*dashboard, *bytes.Buffer, *time.Time) {
	var buf bytes.Buffer
	clock := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	d := newDashboard(&buf, "VA ABC", "random 1s to 3s")
	d.color = false
	d.now = func() time.Time { return clock }
	d.start = clock
	return d, &buf, &clock
}

func TestDashboardRender(t *testing.T) {
	d, _, clock := testDashboard()
	idle := d.render(false, nil)

	d.Progress(tracker.Progress{Unit: "store", Done: 123, Total: 380, Current: "425", Requests: 124, Found: 512, Failed: 1, Retries: 2})
	*clock = clock.Add(2*time.Minute + 3*time.Second)
	d.Notice("first")
	d.Notice("HTTP 503 for store 77\x1b[2J")
	d.Notice("third")
	d.Notice("fourth")
	lines := d.render(false, nil)
	out := strings.Join(lines, "\n")

	if len(lines) != len(idle) {
		t.Fatalf("panel height changed: %d then %d", len(idle), len(lines))
	}
	for _, want := range []string{
		"Cask Watch · VA ABC", "Store 124 of 380 · #425", "32%",
		"Requests 124", "random 1s to 3s", "512 in stock", "1 (2 retries)",
		"Elapsed  2m3s", "Left     ~4m17s", "HTTP 503 for store 77", "fourth",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "first") {
		t.Errorf("only the last %d notices are kept:\n%s", recentNotices, out)
	}
	if strings.ContainsRune(out, '\x1b') {
		t.Errorf("escape sequence from a notice reached the panel: %q", out)
	}
	for _, line := range lines {
		if n := utf8.RuneCountInString(line); n > dashboardWidth {
			t.Errorf("line is %d runes wide (max %d): %q", n, dashboardWidth, line)
		}
	}
	if !strings.Contains(lines[2], strings.Repeat("█", 19)) || strings.Contains(lines[2], strings.Repeat("█", 20)) {
		t.Errorf("bar not 32%% full: %q", lines[2])
	}
}

func TestDashboardFinalStates(t *testing.T) {
	d, _, _ := testDashboard()
	d.Progress(tracker.Progress{Unit: "store", Done: 380, Total: 380, Found: 1108})
	if out := strings.Join(d.render(true, nil), "\n"); !strings.Contains(out, "✓ Done: 380 of 380 stores") || !strings.Contains(out, "100%") {
		t.Errorf("done state:\n%s", out)
	}
	if out := strings.Join(d.render(true, errors.New("incomplete refresh: store 7 failed")), "\n"); !strings.Contains(out, "✗ Failed: incomplete refresh") {
		t.Errorf("failed state:\n%s", out)
	}
}

func TestDashboardColorKeepsLayout(t *testing.T) {
	d, _, _ := testDashboard()
	d.Progress(tracker.Progress{Unit: "store", Done: 10, Total: 100})
	plain := d.render(false, nil)
	d.color = true
	colored := d.render(false, nil)
	for i := range plain {
		if stripANSI(colored[i]) != plain[i] {
			t.Errorf("line %d differs once colors are removed:\n%q\n%q", i, stripANSI(colored[i]), plain[i])
		}
	}
}

func TestDashboardRedrawsInPlace(t *testing.T) {
	d, buf, _ := testDashboard()
	d.drawLocked(false, nil)
	first := buf.Len()
	if strings.Contains(buf.String(), "\x1b[") && strings.Contains(buf.String()[:first], "A\r") {
		t.Fatal("first draw moved the cursor up")
	}
	d.drawLocked(false, nil)
	if !strings.Contains(buf.String()[first:], "\x1b[10A") {
		t.Fatalf("second draw did not move back over the 10-line panel: %q", buf.String()[first:first+10])
	}
}

func TestDashboardStartStop(t *testing.T) {
	d, buf, _ := testDashboard()
	d.ticker = time.Millisecond
	d.Start()
	time.Sleep(20 * time.Millisecond)
	d.Progress(tracker.Progress{Unit: "store", Done: 1, Total: 1})
	d.Stop(nil)
	out := buf.String()
	if !strings.HasPrefix(out, hideCursor) || !strings.HasSuffix(out, showCursor) {
		t.Fatalf("cursor not hidden then restored: %q ... %q", out[:10], out[len(out)-10:])
	}
	if !strings.Contains(out, "✓ Done: 1 of 1 stores") {
		t.Fatal("final state not drawn")
	}
}

func TestLineReporterPrintsEveryTenPercent(t *testing.T) {
	var buf bytes.Buffer
	l := &lineReporter{out: &buf, title: "VA ABC"}
	for i := 0; i <= 380; i++ {
		l.Progress(tracker.Progress{Unit: "store", Done: i, Total: 380, Found: i * 3})
	}
	l.Notice("Got HTTP 503\x1b[31m for store 7")
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 11 {
		t.Fatalf("want 10 progress lines and 1 notice, got %d:\n%s", len(lines), buf.String())
	}
	if !strings.Contains(lines[0], "VA ABC: 38/380 stores (10%), 114 in stock") || !strings.Contains(lines[9], "380/380 stores (100%)") {
		t.Fatalf("progress lines:\n%s", buf.String())
	}
	if strings.ContainsRune(buf.String(), '\x1b') {
		t.Fatal("escape sequence printed")
	}
}
