// Package report renders inventory snapshots as a plain-text table for the
// terminal, as an alternative to the map UI.
package report

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ddbrain/bourbontracker/pkg/tracker"
)

// Options filters the items included in a report. Empty fields match all.
type Options struct {
	// Product matches a case-insensitive substring of the product name or ID.
	Product string
	// Listing matches a listing type exactly, ignoring case. Only NC items
	// carry a listing type, so setting it excludes VA items.
	Listing string
}

type row struct {
	state, store, listing string
	quantity              int
}

type product struct {
	name  string
	total int
	rows  []row
}

// Write prints items grouped by product, the products with the most bottles
// first. Text from the inventory files is sanitized again before printing,
// because files written by older versions may hold unvalidated upstream data
// and terminal control sequences must never reach the user's terminal.
func Write(w io.Writer, items []tracker.InventoryItem, opts Options) error {
	productFilter := strings.ToLower(strings.TrimSpace(opts.Product))
	listingFilter := strings.TrimSpace(opts.Listing)

	byName := make(map[string]*product)
	for _, item := range items {
		if item.Quantity <= 0 {
			continue
		}
		name := clean(item.ProductName)
		id := clean(item.ProductID)
		if name == "" {
			name = id
		}
		if name == "" {
			name = "(unnamed product)"
		}
		listing := clean(item.ListingType)
		if productFilter != "" &&
			!strings.Contains(strings.ToLower(name), productFilter) &&
			!strings.Contains(strings.ToLower(id), productFilter) {
			continue
		}
		if listingFilter != "" && !strings.EqualFold(listing, listingFilter) {
			continue
		}

		p := byName[name]
		if p == nil {
			p = &product{name: name}
			byName[name] = p
		}
		p.total += item.Quantity
		p.rows = append(p.rows, row{
			state:    orDash(clean(item.State)),
			store:    storeLabel(item),
			listing:  orDash(listing),
			quantity: item.Quantity,
		})
	}

	if len(byName) == 0 {
		_, err := fmt.Fprintln(w, "No inventory matches the report filters.")
		return err
	}

	products := make([]*product, 0, len(byName))
	for _, p := range byName {
		sort.Slice(p.rows, func(i, j int) bool {
			a, b := p.rows[i], p.rows[j]
			if a.quantity != b.quantity {
				return a.quantity > b.quantity
			}
			if a.state != b.state {
				return a.state < b.state
			}
			return a.store < b.store
		})
		products = append(products, p)
	}
	sort.Slice(products, func(i, j int) bool {
		if products[i].total != products[j].total {
			return products[i].total > products[j].total
		}
		return products[i].name < products[j].name
	})

	bottles, stores := 0, 0
	for _, p := range products {
		bottles += p.total
		stores += len(p.rows)
		if _, err := fmt.Fprintf(w, "\n%s: %s at %s\n", p.name, plural(p.total, "bottle"), plural(len(p.rows), "store")); err != nil {
			return err
		}
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "  STATE\tSTORE\tQTY\tLISTING")
		for _, r := range p.rows {
			fmt.Fprintf(tw, "  %s\t%s\t%d\t%s\n", r.state, r.store, r.quantity, r.listing)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(w, "\n%s, %s, %s in stock.\n",
		plural(len(products), "product"), plural(bottles, "bottle"), plural(stores, "store listing"))
	return err
}

// Newest returns the most recent item timestamp, or the zero time if none.
func Newest(items []tracker.InventoryItem) time.Time {
	var newest time.Time
	for _, item := range items {
		if item.Timestamp.After(newest) {
			newest = item.Timestamp
		}
	}
	return newest
}

func storeLabel(item tracker.InventoryItem) string {
	store := clean(item.StoreID)
	if store == "" {
		return "-"
	}
	// VA store IDs are bare numbers; NC Wake store IDs are street addresses.
	if item.State == "VA" {
		return "Store " + store
	}
	return store
}

// clean strips control characters (including tabs, which would break the
// table layout) and caps the length.
func clean(s string) string {
	return tracker.SanitizeText(s, tracker.MaxTextRunes)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func plural(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
