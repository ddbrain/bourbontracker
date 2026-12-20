package pricelist

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/ddbrain/bourbontracker/pkg/va/abc"
)

func parsedSample(t *testing.T) *PriceList {
	t.Helper()
	file := filepath.Join(t.TempDir(), "q4.xlsx")
	writeXLSX(t, file, sampleRows("10-02-2026"), xlsxOpts{})
	pl, err := Parse(file)
	if err != nil {
		t.Fatal(err)
	}
	return pl
}

func defaultOpts() Options { return Options{Categories: DefaultCategories, MinML: 375} }

func TestSelect(t *testing.T) {
	var codes []string
	for _, it := range Select(parsedSample(t), defaultOpts()) {
		codes = append(codes, it.Code)
	}
	// No cognac (category), no 50ml, no moonshine.
	if got := strings.Join(codes, ","); got != "018006,021538,016834,004084" {
		t.Fatalf("selected %s", got)
	}
}

func TestSelectMinPrice(t *testing.T) {
	rare, err := ParseRareRules([]byte("Buffalo Trace\n"))
	if err != nil {
		t.Fatal(err)
	}
	opts := defaultOpts()
	opts.MinPrice = 60
	opts.Rare = rare
	var codes []string
	for _, it := range Select(parsedSample(t), opts) {
		codes = append(codes, it.Code)
	}
	// Buffalo Trace ($28.99) stays as rare; Blade and Bow has no price.
	if got := strings.Join(codes, ","); got != "018006,021538,004084" {
		t.Fatalf("selected %s", got)
	}

	// Existing cheap products are kept; only new ones are filtered.
	opts.Rare = RareRules{}
	out, ch := Merge([]abc.Product{{Code: "018006", Name: "Buffalo Trace"}}, parsedSample(t), opts)
	if len(out) != 3 || out[1].Code != "018006" || len(ch.Added) != 2 {
		t.Fatalf("out %+v added %+v", out, ch.Added)
	}
}

func TestMerge(t *testing.T) {
	existing := []abc.Product{
		{Code: "018006", Name: "Buffalo Trace", Keep: true},                                         // legacy: refreshed + renamed, keep stays
		{Code: "021538", Name: "My Stagg", Source: "manual"},                                        // manual: name kept, blanks filled
		{Code: "016834", Name: "Blade and Bow", Status: abc.StatusRetired, RetiredOn: "2026-11-01"}, // retired, back in list
		{Code: "021540", Name: "Stagg Jr."},                                                         // legacy, not listed
		{Code: "018374", Name: "Four Roses LE 2025", Source: "price-list-2026-Q3"},                  // dropped from list
		{Code: "000612", Name: "Old Forester Birthday", Status: abc.StatusRetired},                  // retired, not listed: silent
		{Code: "047547", Name: "Cognac I added"},                                                    // listed but not selected: refreshed
	}
	out, ch := Merge(existing, parsedSample(t), defaultOpts())
	by := map[string]abc.Product{}
	for _, p := range out {
		by[p.Code] = p
	}
	if len(out) != 8 {
		t.Fatalf("got %d products: %+v", len(out), out)
	}
	if p := by["018006"]; p.Name != "Buffalo Trace Bourbon" || p.Size != "750ml" || p.Category != "AMERICAN WHISKEY" || p.Source != "price-list-2026-Q4" || !p.Keep {
		t.Fatalf("legacy entry: %+v", p)
	}
	if p := by["021538"]; p.Name != "My Stagg" || p.Source != "manual" || p.Size != "750ml" || p.Price != 64.99 {
		t.Fatalf("manual entry: %+v", p)
	}
	if p := by["016834"]; !p.Retired() || p.RetiredOn != "2026-11-01" || p.Size != "750ml" {
		t.Fatalf("retired entry lost status: %+v", p)
	}
	if p := by["021540"]; p.Name != "Stagg Jr." || p.Retired() {
		t.Fatalf("unlisted legacy entry changed: %+v", p)
	}
	if p := by["047547"]; p.Category != "ARMAGNAC/BRANDY/COGNAC" {
		t.Fatalf("listed non-whiskey entry not refreshed: %+v", p)
	}
	if p, ok := by["004084"]; !ok || p.Source != "price-list-2026-Q4" {
		t.Fatalf("new scotch not added: %+v", p)
	}
	if len(ch.Added) != 1 || ch.Added[0].Code != "004084" {
		t.Fatalf("added: %+v", ch.Added)
	}
	if len(ch.Returned) != 1 || ch.Returned[0].Code != "016834" {
		t.Fatalf("returned: %+v", ch.Returned)
	}
	if len(ch.Dropped) != 1 || ch.Dropped[0].Code != "018374" || len(ch.NotListed) != 1 || ch.NotListed[0].Code != "021540" {
		t.Fatalf("dropped %+v not listed %+v", ch.Dropped, ch.NotListed)
	}
	renamed := map[string]string{}
	for _, r := range ch.Renamed {
		renamed[r.Code] = r.From + " -> " + r.To
	}
	if renamed["018006"] != "Buffalo Trace -> Buffalo Trace Bourbon" || renamed["021538"] != "" || ch.Refreshed != 3 {
		t.Fatalf("renamed %v refreshed %d", renamed, ch.Refreshed)
	}
	for i := 1; i < len(out); i++ {
		if out[i-1].Code >= out[i].Code {
			t.Fatal("output not sorted by code")
		}
	}
}

// TestRealPriceList checks the downloaded list when it is present locally.
// Price lists are gitignored, so CI skips this.
func TestRealPriceList(t *testing.T) {
	pl, _, err := Newest(filepath.Join("..", "..", "..", "price-lists"))
	if err != nil {
		t.Skip("no local price list:", err)
	}
	if len(pl.Items) < 1000 || pl.Skipped != 0 {
		t.Fatalf("%s: %d items, %d skipped", pl.Path, len(pl.Items), pl.Skipped)
	}
	t.Logf("%s (%s): %d items, %d selected", filepath.Base(pl.Path), pl.Quarter(), len(pl.Items), len(Select(pl, Options{Categories: DefaultCategories, MinML: 375})))
}
