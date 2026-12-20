package main

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/ddbrain/bourbontracker/pkg/tracker"
)

// Terminal control sequences. The dashboard uses only these, so it needs no
// third-party TUI library.
const (
	hideCursor = "\x1b[?25l"
	showCursor = "\x1b[?25h"
	clearLine  = "\r\x1b[2K"
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

const (
	dashboardWidth = 60 // every line fits in a standard 80-column terminal
	recentNotices  = 3
)

// dashboard draws a fixed-height progress panel that redraws in place.
// Notices (retries, warnings) go into its "Recent" box instead of scrolling.
type dashboard struct {
	out    io.Writer
	title  string
	delay  string
	color  bool
	now    func() time.Time
	ticker time.Duration

	mu      sync.Mutex
	start   time.Time
	p       tracker.Progress
	notices []string
	frame   int
	drawn   int // lines drawn last time, to move back over them

	stop chan struct{}
	done chan struct{}
	sigs chan os.Signal
}

func newDashboard(out io.Writer, title, delay string) *dashboard {
	return &dashboard{
		out: out, title: title, delay: delay, now: time.Now, ticker: 120 * time.Millisecond,
		color: os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb",
	}
}

// Start draws the panel and keeps the spinner moving until Stop.
func (d *dashboard) Start() {
	d.mu.Lock()
	d.start = d.now()
	fmt.Fprint(d.out, hideCursor)
	d.drawLocked(false, nil)
	d.mu.Unlock()

	d.stop, d.done = make(chan struct{}), make(chan struct{})
	// Restore the cursor if the run is interrupted.
	d.sigs = make(chan os.Signal, 1)
	signal.Notify(d.sigs, os.Interrupt, syscall.SIGTERM)
	go func() {
		defer close(d.done)
		tick := time.NewTicker(d.ticker)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				d.mu.Lock()
				d.frame++
				d.drawLocked(false, nil)
				d.mu.Unlock()
			case <-d.sigs:
				fmt.Fprint(d.out, showCursor+"\n")
				os.Exit(130)
			case <-d.stop:
				return
			}
		}
	}()
}

// Stop draws the final state (done or failed) and restores the cursor.
func (d *dashboard) Stop(err error) {
	close(d.stop)
	<-d.done
	signal.Stop(d.sigs)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.drawLocked(true, err)
	fmt.Fprint(d.out, showCursor)
}

func (d *dashboard) Progress(p tracker.Progress) {
	d.mu.Lock()
	d.p = p
	d.mu.Unlock()
}

func (d *dashboard) Notice(msg string) {
	d.mu.Lock()
	d.notices = append(d.notices, tracker.SanitizeText(msg, tracker.MaxTextRunes))
	if len(d.notices) > recentNotices {
		d.notices = d.notices[len(d.notices)-recentNotices:]
	}
	d.mu.Unlock()
}

func (d *dashboard) drawLocked(final bool, err error) {
	lines := d.render(final, err)
	var b strings.Builder
	if d.drawn > 0 {
		fmt.Fprintf(&b, "\x1b[%dA", d.drawn)
	}
	for _, line := range lines {
		b.WriteString(clearLine + line + "\n")
	}
	d.drawn = len(lines)
	io.WriteString(d.out, b.String())
}

// render returns the panel's lines. The line count never changes, so each
// redraw exactly covers the previous one.
func (d *dashboard) render(final bool, err error) []string {
	p := d.p
	elapsed := d.now().Sub(d.start).Round(time.Second)
	style := func(code, s string) string {
		if !d.color {
			return s
		}
		return "\x1b[" + code + "m" + s + "\x1b[0m"
	}
	unit := p.Unit
	if unit == "" {
		unit = "item"
	}

	pct := 0
	if p.Total > 0 {
		pct = p.Done * 100 / p.Total
	}
	var status string
	switch {
	case final && err != nil:
		status = style("31", "✗") + " Failed: " + fit(err.Error(), dashboardWidth-10)
	case final:
		status = style("32", "✓") + fmt.Sprintf(" Done: %d of %d %ss", p.Done, p.Total, unit)
	default:
		spin := style("36", spinnerFrames[d.frame%len(spinnerFrames)])
		current := ""
		if p.Current != "" {
			current = " · " + fit(p.Current, 24)
			if unit == "store" {
				current = " · #" + fit(p.Current, 8)
			}
		}
		n := p.Done + 1
		if n > p.Total {
			n = p.Total
		}
		status = fmt.Sprintf("%s %s %d of %d%s", spin, capitalize(unit), n, p.Total, current)
	}
	status = padRight(status, dashboardWidth-6, d.color) + fmt.Sprintf("%4d%%", pct)

	left := "-"
	switch {
	case final:
		left = "0s"
	case p.Done > 0 && p.Total > p.Done:
		left = "~" + (elapsed / time.Duration(p.Done) * time.Duration(p.Total-p.Done)).Round(time.Second).String()
	}

	label := func(s string) string { return style("2", fmt.Sprintf("%-9s", s)) }
	row := func(l1, v1, l2, v2 string) string {
		return " " + label(l1) + fmt.Sprintf("%-19s", v1) + label(l2) + v2
	}
	failed := fmt.Sprintf("%d", p.Failed)
	if p.Retries > 0 {
		failed += fmt.Sprintf(" (%d retries)", p.Retries)
	}

	lines := []string{
		" " + style("1", "Cask Watch · "+d.title),
		" " + status,
		" " + style("32", bar(p.Done, p.Total, dashboardWidth-1)),
		row("Requests", fmt.Sprintf("%d", p.Requests), "Delay", fit(d.delay, 22)),
		row("Found", fmt.Sprintf("%d in stock", p.Found), "Skipped", failed),
		row("Elapsed", elapsed.String(), "Left", left),
		" " + style("2", "Recent"),
	}
	for i := 0; i < recentNotices; i++ {
		if i < len(d.notices) {
			lines = append(lines, "   "+fit(d.notices[i], dashboardWidth-3))
		} else {
			lines = append(lines, "")
		}
	}
	return lines
}

func bar(done, total, width int) string {
	filled := 0
	if total > 0 {
		filled = done * width / total
	}
	if filled > width {
		filled = width
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

// fit shortens s to at most n runes, ending in "…" when cut.
func fit(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// padRight pads s to n visible runes, ignoring color sequences.
func padRight(s string, n int, color bool) string {
	visible := s
	if color {
		visible = stripANSI(s)
	}
	if pad := n - utf8.RuneCountInString(visible); pad > 0 {
		return s + strings.Repeat(" ", pad)
	}
	return s
}

func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b {
			for i < len(s) && s[i] != 'm' {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// lineReporter is used when stderr is not a terminal (cron, log files): it
// prints notices as plain lines and progress every 10%, with no redrawing.
type lineReporter struct {
	out   io.Writer
	title string

	mu       sync.Mutex
	lastStep int
}

func (l *lineReporter) Progress(p tracker.Progress) {
	if p.Total == 0 {
		return
	}
	step := p.Done * 10 / p.Total
	l.mu.Lock()
	defer l.mu.Unlock()
	if step <= l.lastStep {
		return
	}
	l.lastStep = step
	fmt.Fprintf(l.out, "  %s: %d/%d %ss (%d%%), %d in stock\n", l.title, p.Done, p.Total, p.Unit, p.Done*100/p.Total, p.Found)
}

func (l *lineReporter) Notice(msg string) {
	fmt.Fprintln(l.out, "  "+tracker.SanitizeText(msg, tracker.MaxTextRunes))
}

// startProgress picks how to show a tracker's progress: the dashboard on a
// terminal, plain lines otherwise, or nothing extra with -progress=false.
// The returned function must be called with Track's error when it returns.
func startProgress(title, delay string) (tracker.Reporter, func(error)) {
	if !*showProgress {
		return nil, func(error) {}
	}
	if !isTerminal(os.Stderr) {
		return &lineReporter{out: os.Stderr, title: title}, func(error) {}
	}
	d := newDashboard(os.Stderr, title, delay)
	d.Start()
	return d, d.Stop
}
