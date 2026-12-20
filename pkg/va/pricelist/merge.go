package pricelist

import (
	"sort"
	"strings"

	"github.com/ddbrain/bourbontracker/pkg/va/abc"
)

// DefaultCategories are the price-list headings selected by default: every
// whiskey section. MOONSHINE is listed separately by VA ABC and left out.
var DefaultCategories = []string{
	"AMERICAN WHISKEY", "BLENDED WHISKEY", "CANADIAN WHISKY",
	"IRISH WHISKEY", "OTHER WHISKEY", "SCOTCH WHISKY",
}

// DefaultMinSize is the smallest bottle selected by default.
const DefaultMinSize = "375ml"

// Options selects which price-list items become products.
type Options struct {
	Categories []string // headings to include, compared case-insensitively
	MinML      float64  // smallest bottle; sizes not in ml/L are excluded
	// MinPrice skips items priced below it unless Rare matches their name,
	// so allocated bottles sold at MSRP are still added. 0 means no limit.
	// Products already in products.json are never removed by it.
	MinPrice float64
	// Rare flags newly added products whose names match. Existing entries
	// keep their flag, so a bottle you unmark stays unmarked.
	Rare RareRules
}

// Select returns the items matching opts.
func Select(pl *PriceList, opts Options) []Item {
	want := map[string]bool{}
	for _, c := range opts.Categories {
		want[strings.ToUpper(strings.TrimSpace(c))] = true
	}
	var out []Item
	for _, it := range pl.Items {
		if !want[strings.ToUpper(it.Category)] || it.SizeML <= 0 || it.SizeML < opts.MinML {
			continue
		}
		if opts.MinPrice > 0 && it.Price < opts.MinPrice && !opts.Rare.Match(it.Name) {
			continue
		}
		out = append(out, it)
	}
	return out
}

// Rename records a product whose name changed to the price list's.
type Rename struct {
	Code, From, To string
}

// Changes summarizes a merge.
type Changes struct {
	Added     []abc.Product // selected items not in products.json
	Renamed   []Rename      // names replaced by the price list's
	Dropped   []abc.Product // came from an earlier price list, missing from this one (kept)
	NotListed []abc.Product // older entries not in this price list (kept)
	Returned  []abc.Product // retired codes that are back in the selection (still retired)
	NewRare   []abc.Product // added products flagged rare by Options.Rare
	Refreshed int           // existing entries updated from the price list
}

// Merge updates existing products from the price list and adds the selected
// items that are missing. It never removes an entry or changes its status:
//
//   - "manual" entries are yours: only their empty size, category or price
//     are filled in.
//   - Other entries found anywhere in the price list get its name, size,
//     category, price and source; status, keep, rare and retirement are kept.
//   - Entries missing from the price list are kept unchanged and reported,
//     so the stale tracker and -review-stale decide what to retire.
func Merge(existing []abc.Product, pl *PriceList, opts Options) ([]abc.Product, Changes) {
	all := make(map[string]Item, len(pl.Items))
	for _, it := range pl.Items {
		all[it.Code] = it
	}
	selected := Select(pl, opts)
	inSelection := make(map[string]bool, len(selected))
	for _, it := range selected {
		inSelection[it.Code] = true
	}

	var ch Changes
	label := pl.Label()
	have := make(map[string]bool, len(existing))
	out := make([]abc.Product, 0, len(existing)+len(selected))
	for _, p := range existing {
		have[p.Code] = true
		it, listed := all[p.Code]
		switch {
		case p.Source == "manual":
			if listed {
				if p.Size == "" {
					p.Size = it.Size
				}
				if p.Category == "" {
					p.Category = it.Category
				}
				if p.Price == 0 {
					p.Price = it.Price
				}
			}
		case listed:
			if p.Name != it.Name {
				ch.Renamed = append(ch.Renamed, Rename{Code: p.Code, From: p.Name, To: it.Name})
			}
			p.Name, p.Size, p.Category, p.Price, p.Source = it.Name, it.Size, it.Category, it.Price, label
			ch.Refreshed++
			if p.Retired() && inSelection[p.Code] {
				ch.Returned = append(ch.Returned, p)
			}
		case p.Retired():
			// Already retired and gone from the list: nothing to report.
		case strings.HasPrefix(p.Source, "price-list-"):
			ch.Dropped = append(ch.Dropped, p)
		default:
			ch.NotListed = append(ch.NotListed, p)
		}
		out = append(out, p)
	}
	for _, it := range selected {
		if have[it.Code] {
			continue
		}
		p := abc.Product{Code: it.Code, Name: it.Name, Size: it.Size, Category: it.Category, Price: it.Price, Source: label}
		if opts.Rare.Match(p.Name) {
			p.Rare = true
			ch.NewRare = append(ch.NewRare, p)
		}
		out = append(out, p)
		ch.Added = append(ch.Added, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, ch
}
