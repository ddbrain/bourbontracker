package tracker

import (
	"fmt"
	"os"
)

// Progress describes how far a Track call has got.
type Progress struct {
	Unit     string // what Done and Total count: "store" or "product"
	Done     int    // units finished (successfully or not)
	Total    int    // units in this run
	Current  string // the unit being worked on, e.g. a store number
	Requests int    // requests started so far
	Found    int    // inventory items found so far
	Failed   int    // units that failed or were skipped
	Retries  int    // requests retried after an error response
}

// Reporter receives progress and notices (retries, warnings) during Track.
// Implementations must be safe for concurrent use.
type Reporter interface {
	Progress(Progress)
	Notice(string)
}

// Notify sends a notice to r, or prints it to stderr when r is nil.
func Notify(r Reporter, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if r == nil {
		fmt.Fprintln(os.Stderr, msg)
		return
	}
	r.Notice(msg)
}

// Report sends progress to r if it is set.
func Report(r Reporter, p Progress) {
	if r != nil {
		r.Progress(p)
	}
}
