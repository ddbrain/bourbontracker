// Package pricelist reads Virginia ABC's quarterly price list (.xlsx) and
// turns it into products.json entries.
//
// The sheet is laid out as a printed report: a "Reported as of MM-DD-YYYY"
// line, category heading rows (only the first column filled, e.g.
// "AMERICAN WHISKEY"), and a "Code / Item Name / Size / ..." header row
// repeated on every page, with products between them.
package pricelist

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ddbrain/bourbontracker/pkg/tracker"
)

// Item is one product row from the price list.
type Item struct {
	Code       string
	Name       string
	Size       string
	SizeML     float64 // 0 if the size is not in ml or L (e.g. "12oz")
	Category   string  // the heading the row appears under
	Price      float64
	OneTimeBuy bool
	Seasonal   bool
	Closeout   bool
	New        bool
}

// PriceList is one parsed price-list file.
type PriceList struct {
	Path       string
	ReportDate time.Time
	Items      []Item
	// Skipped counts product rows dropped as invalid or duplicate.
	Skipped int
}

// Label identifies the list's quarter, e.g. "price-list-2026-Q4". It is
// stored as each generated product's source.
func (pl *PriceList) Label() string {
	y, q := quarter(pl.ReportDate)
	return fmt.Sprintf("price-list-%d-Q%d", y, q)
}

// Quarter returns e.g. "Q4 2026".
func (pl *PriceList) Quarter() string {
	y, q := quarter(pl.ReportDate)
	return fmt.Sprintf("Q%d %d", q, y)
}

// Superseded reports whether now is in a later quarter than the list, so a
// newer list has probably been published.
func (pl *PriceList) Superseded(now time.Time) bool {
	y1, q1 := quarter(pl.ReportDate)
	y2, q2 := quarter(now)
	return y2*4+q2 > y1*4+q1
}

func quarter(t time.Time) (int, int) { return t.Year(), (int(t.Month())-1)/3 + 1 }

var (
	reportDatePattern = regexp.MustCompile(`Reported as of (\d{2})-(\d{2})-(\d{4})`)
	codePattern       = regexp.MustCompile(`^[0-9]{1,6}$`)
	sizePattern       = regexp.MustCompile(`(?i)^(\d*\.?\d+)\s*(ml|l)$`)
)

// MaxPrice is the highest price accepted from a price list.
const MaxPrice = 100000

// Parse reads one price-list file.
func Parse(file string) (*PriceList, error) {
	rows, err := readFirstSheet(file)
	if err != nil {
		return nil, err
	}
	pl := &PriceList{Path: file}

	for i := 0; i < len(rows) && i < 50 && pl.ReportDate.IsZero(); i++ {
		for _, cell := range rows[i] {
			if m := reportDatePattern.FindStringSubmatch(cell); m != nil {
				d, err := time.Parse("01-02-2006", m[1]+"-"+m[2]+"-"+m[3])
				if err == nil {
					pl.ReportDate = d
				}
			}
		}
	}
	if pl.ReportDate.IsZero() {
		return nil, fmt.Errorf("%s: no \"Reported as of\" date found; is this a VA ABC price list?", file)
	}

	cols, err := findColumns(rows)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	cell := func(row []string, name string) string {
		i, ok := cols[name]
		if !ok || i >= len(row) {
			return ""
		}
		return strings.TrimSpace(row[i])
	}

	seen := map[string]bool{}
	category := ""
	for _, row := range rows {
		code := cell(row, "Code")
		name := cell(row, "Item Name")
		switch {
		case code == "" || code == "Code" || strings.HasPrefix(code, "Reported as of"):
			continue
		case codePattern.MatchString(code):
			// Codes are stored as text; pad in case a cell was numeric.
			code = fmt.Sprintf("%06s", code)
			item := Item{
				Code:       code,
				Name:       tracker.SanitizeText(name, tracker.MaxTextRunes),
				Size:       tracker.SanitizeText(cell(row, "Size"), 20),
				Category:   category,
				OneTimeBuy: cell(row, "One Time Buy") != "",
				Seasonal:   strings.EqualFold(cell(row, "Seasonal Item"), "Y"),
				Closeout:   cell(row, "CloseOut") != "",
				New:        cell(row, "New Product") != "",
			}
			if seen[code] || item.Name == "" || category == "" {
				pl.Skipped++
				continue
			}
			if p, err := strconv.ParseFloat(cell(row, "Price"), 64); err == nil && p >= 0 && p <= MaxPrice {
				item.Price = p
			}
			item.SizeML = sizeML(item.Size)
			seen[code] = true
			pl.Items = append(pl.Items, item)
		case name == "":
			// A heading row: only the first column is filled.
			category = tracker.SanitizeText(code, 60)
		}
	}
	if len(pl.Items) == 0 {
		return nil, fmt.Errorf("%s: no products found", file)
	}
	return pl, nil
}

// findColumns locates the header row and maps column names to indexes.
func findColumns(rows [][]string) (map[string]int, error) {
	for _, row := range rows {
		cols := map[string]int{}
		for i, c := range row {
			if c = strings.TrimSpace(c); c != "" {
				if _, dup := cols[c]; !dup {
					cols[c] = i
				}
			}
		}
		if _, ok := cols["Code"]; !ok {
			continue
		}
		for _, need := range []string{"Item Name", "Size", "Price"} {
			if _, ok := cols[need]; !ok {
				return nil, fmt.Errorf("header row has no %q column", need)
			}
		}
		return cols, nil
	}
	return nil, fmt.Errorf("no header row with a \"Code\" column")
}

// sizeML converts "750ml", "1.75L" or "1L" to millilitres; 0 if unknown.
func sizeML(size string) float64 {
	m := sizePattern.FindStringSubmatch(strings.TrimSpace(size))
	if m == nil {
		return 0
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	if strings.EqualFold(m[2], "l") {
		v *= 1000
	}
	return v
}

// ParseSize converts a size flag such as "375ml" or "1L" to millilitres.
func ParseSize(s string) (float64, error) {
	if v := sizeML(s); v > 0 {
		return v, nil
	}
	return 0, fmt.Errorf("invalid size %q (want e.g. 375ml or 1.75L)", s)
}

// Newest parses every .xlsx file in dir and returns the one with the latest
// report date. Files that cannot be parsed are returned as warnings.
func Newest(dir string) (*PriceList, []string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	var lists []*PriceList
	var warnings []string
	for _, e := range entries {
		name := e.Name()
		// Skip Excel's "~$" lock files and anything that isn't a regular .xlsx.
		if !e.Type().IsRegular() || strings.HasPrefix(name, "~$") || !strings.EqualFold(filepath.Ext(name), ".xlsx") {
			continue
		}
		pl, err := Parse(filepath.Join(dir, name))
		if err != nil {
			warnings = append(warnings, err.Error())
			continue
		}
		lists = append(lists, pl)
	}
	if len(lists) == 0 {
		return nil, warnings, fmt.Errorf("no readable VA ABC price list (.xlsx) in %s", dir)
	}
	sort.Slice(lists, func(i, j int) bool { return lists[i].ReportDate.After(lists[j].ReportDate) })
	return lists[0], warnings, nil
}
