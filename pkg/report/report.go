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
	"github.com/ddbrain/bourbontracker/pkg/va/pricelist"
)

// Options filters the items included in a report. Empty fields match all.
type Options struct {
	// Product matches a case-insensitive substring of the product name or ID.
	Product string
	// Listing matches a listing type exactly, ignoring case. Only NC items
	// carry a listing type, so setting it excludes VA items.
	Listing string
	// Category matches a case-insensitive substring of the category, e.g.
	// "scotch" or "american". Only VA items carry a category.
	Category string
	// Size matches a bottle size, e.g. "750ml" or "1.75L". Sizes are compared
	// by volume when both parse, so "750 ML" matches "750ml".
	Size string
	// RareOnly keeps only products flagged rare in products.json.
	RareOnly bool
	// Catalog holds the current products.json details by product code. When
	// an item's code is listed, its rare flag, size and category come from
	// here, so edits to products.json show without a new pull.
	Catalog map[string]ProductInfo
}

// ProductInfo is the products.json data the report uses.
type ProductInfo struct {
	Size, Category string
	Rare           bool
	Price          float64
}

type row struct {
	state, store, listing string
	quantity              int
}

type product struct {
	name, size, category string
	rare                 bool
	price                float64
	total                int
	rows                 []row
}

// Write prints items grouped by product name and bottle size (VA ABC uses
// one name for every size), the products with the most bottles first. Text from the inventory files is sanitized again before printing,
// because files written by older versions may hold unvalidated upstream data
// and terminal control sequences must never reach the user's terminal.
func Write(w io.Writer, items []tracker.InventoryItem, opts Options) error {
	productFilter := strings.ToLower(strings.TrimSpace(opts.Product))
	listingFilter := strings.TrimSpace(opts.Listing)
	categoryFilter := strings.ToLower(strings.TrimSpace(opts.Category))
	sizeFilter := strings.TrimSpace(opts.Size)

	byKey := make(map[string]*product)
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
		size, category, rare, price := clean(item.Size), clean(item.Category), item.Rare, item.Price
		if info, ok := opts.Catalog[item.ProductID]; ok && item.State == "VA" {
			rare = info.Rare
			if info.Price > 0 {
				price = info.Price
			}
			if info.Size != "" {
				size = clean(info.Size)
			}
			if info.Category != "" {
				category = clean(info.Category)
			}
		}
		if opts.RareOnly && !rare {
			continue
		}
		if categoryFilter != "" && !strings.Contains(strings.ToLower(category), categoryFilter) {
			continue
		}
		if sizeFilter != "" && !sameSize(size, sizeFilter) {
			continue
		}

		key := name + "\x00" + size
		p := byKey[key]
		if p == nil {
			p = &product{name: name, size: size, category: category}
			byKey[key] = p
		}
		// One flagged code marks the group (a name and size can span codes).
		p.rare = p.rare || rare
		if price > 0 && price <= maxPrice && (p.price == 0 || price < p.price) {
			p.price = price // lowest price when codes in a group differ
		}
		p.total += item.Quantity
		p.rows = append(p.rows, row{
			state:    orDash(clean(item.State)),
			store:    storeLabel(item),
			listing:  orDash(listing),
			quantity: item.Quantity,
		})
	}

	if len(byKey) == 0 {
		_, err := fmt.Fprintln(w, "No inventory matches the report filters.")
		return err
	}

	products := make([]*product, 0, len(byKey))
	for _, p := range byKey {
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
		if products[i].name != products[j].name {
			return products[i].name < products[j].name
		}
		return products[i].size < products[j].size
	})

	bottles, stores, rare := 0, 0, 0
	for _, p := range products {
		bottles += p.total
		stores += len(p.rows)
		if p.rare {
			rare++
		}
		if _, err := fmt.Fprintf(w, "\n%s: %s at %s\n", heading(p), plural(p.total, "bottle"), plural(len(p.rows), "store")); err != nil {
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
	rareNote := ""
	if rare > 0 && !opts.RareOnly {
		rareNote = fmt.Sprintf(" (%d rare)", rare)
	}
	_, err := fmt.Fprintf(w, "\n%s%s, %s, %s in stock.\n",
		plural(len(products), "product"), rareNote, plural(bottles, "bottle"), plural(stores, "store listing"))
	return err
}

// maxPrice matches the products.json limit; larger values are bad data.
const maxPrice = 100000

// heading is a product's title line: "[RARE] Name (750ml, AMERICAN WHISKEY, $82.99)".
func heading(p *product) string {
	var details []string
	// Older product names sometimes end in the size ("Blantons 375ml").
	if p.size != "" && !strings.HasSuffix(strings.ToLower(p.name), strings.ToLower(p.size)) {
		details = append(details, p.size)
	}
	if p.category != "" {
		details = append(details, p.category)
	}
	if p.price > 0 {
		details = append(details, fmt.Sprintf("$%.2f", p.price))
	}
	h := p.name
	if len(details) > 0 {
		h += " (" + strings.Join(details, ", ") + ")"
	}
	if p.rare {
		h = "[RARE] " + h
	}
	return h
}

// sameSize compares bottle sizes by volume, falling back to text.
func sameSize(a, b string) bool {
	x, errA := pricelist.ParseSize(a)
	y, errB := pricelist.ParseSize(b)
	if errA == nil && errB == nil {
		return x == y
	}
	norm := func(s string) string { return strings.ToLower(strings.ReplaceAll(s, " ", "")) }
	return norm(a) == norm(b)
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
