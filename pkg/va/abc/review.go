package abc

import (
	"bufio"
	"fmt"
	"io"
	"strings"
	"time"
)

// ReviewResult counts the decisions made in a review.
type ReviewResult struct {
	Retired, Kept, Skipped int
	Quit                   bool
}

// Changed reports whether any product was modified.
func (r ReviewResult) Changed() bool { return r.Retired+r.Kept > 0 }

// Review asks about each candidate on out and reads one answer per line
// from in: r(etire), k(eep), s(kip) or q(uit). It returns products with the
// decisions applied; the input slice is not modified. End of input stops the
// review like q, keeping the decisions made so far.
func Review(in io.Reader, out io.Writer, products []Product, cands []Candidate, now time.Time) ([]Product, ReviewResult, error) {
	updated := append([]Product(nil), products...)
	index := make(map[string]int, len(updated))
	for i, p := range updated {
		index[p.Code] = i
	}
	var res ReviewResult
	sc := bufio.NewScanner(in)
	for n, c := range cands {
		i, ok := index[c.Product.Code]
		if !ok {
			continue
		}
		p := &updated[i]
		fmt.Fprintf(out, "\n[%d/%d] %s  %s", n+1, len(cands), p.Code, p.Name)
		if p.Size != "" {
			fmt.Fprintf(out, " (%s)", p.Size)
		}
		fmt.Fprintf(out, "\n  %s\n", c.Reason())
	ask:
		for {
			fmt.Fprint(out, "  [r]etire, [k]eep (never ask again), [s]kip for now, [q]uit? ")
			if !sc.Scan() {
				if err := sc.Err(); err != nil {
					return updated, res, err
				}
				fmt.Fprintln(out)
				res.Quit = true
				return updated, res, nil
			}
			switch strings.ToLower(strings.TrimSpace(sc.Text())) {
			case "r", "retire":
				p.Status = StatusRetired
				p.RetiredOn = now.Format(dateLayout)
				p.RetiredReason = c.Reason()
				res.Retired++
				break ask
			case "k", "keep":
				p.Keep = true
				res.Kept++
				break ask
			case "s", "skip", "":
				res.Skipped++
				break ask
			case "q", "quit":
				res.Quit = true
				return updated, res, nil
			default:
				fmt.Fprintln(out, "  Please answer r, k, s or q.")
			}
		}
	}
	return updated, res, nil
}
