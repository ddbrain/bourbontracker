package report

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/ddbrain/bourbontracker/pkg/tracker"
)

func fixture() []tracker.InventoryItem {
	return []tracker.InventoryItem{
		{ProductName: "Blanton's Gold", ProductID: "016850", State: "VA", StoreID: "32", Quantity: 2},
		{ProductName: "Blanton's Gold", ProductID: "016850", State: "VA", StoreID: "101", Quantity: 5},
		{ProductName: "Weller 12", ProductID: "wake-00026", State: "NC", County: "Wake", StoreID: "7200 Sandy Fork Rd. Raleigh, NC 27609", ListingType: "Allocation", Quantity: 9},
		{ProductName: "Eagle Rare", ProductID: "017766", State: "VA", StoreID: "7", Quantity: 1},
		{ProductName: "Old Stock", ProductID: "1", State: "VA", StoreID: "8", Quantity: 0},
	}
}

func render(t *testing.T, items []tracker.InventoryItem, opts Options) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Write(&buf, items, opts); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestGroupsAndSortsByQuantity(t *testing.T) {
	out := render(t, fixture(), Options{})

	weller := strings.Index(out, "Weller 12: 9 bottles at 1 store")
	blantons := strings.Index(out, "Blanton's Gold: 7 bottles at 2 stores")
	eagle := strings.Index(out, "Eagle Rare: 1 bottle at 1 store")
	if weller < 0 || blantons < 0 || eagle < 0 || !(weller < blantons && blantons < eagle) {
		t.Fatalf("products missing or not sorted by total quantity:\n%s", out)
	}
	if strings.Index(out, "Store 101") > strings.Index(out, "Store 32") {
		t.Fatalf("stores not sorted by quantity within a product:\n%s", out)
	}
	if !strings.Contains(out, "7200 Sandy Fork Rd. Raleigh, NC 27609") || !strings.Contains(out, "Allocation") {
		t.Fatalf("NC address or listing type missing:\n%s", out)
	}
	if strings.Contains(out, "Old Stock") {
		t.Fatalf("zero-quantity item was reported:\n%s", out)
	}
	if !strings.Contains(out, "3 products, 17 bottles, 4 store listings in stock.") {
		t.Fatalf("summary line wrong:\n%s", out)
	}
}

func TestProductFilterMatchesNameOrIDIgnoringCase(t *testing.T) {
	out := render(t, fixture(), Options{Product: "blanton"})
	if !strings.Contains(out, "Blanton's Gold") || strings.Contains(out, "Weller") || strings.Contains(out, "Eagle") {
		t.Fatalf("name filter wrong:\n%s", out)
	}
	out = render(t, fixture(), Options{Product: "017766"})
	if !strings.Contains(out, "Eagle Rare") || strings.Contains(out, "Blanton") {
		t.Fatalf("ID filter wrong:\n%s", out)
	}
}

func TestListingFilterExcludesVA(t *testing.T) {
	out := render(t, fixture(), Options{Listing: "allocation"})
	if !strings.Contains(out, "Weller 12") || strings.Contains(out, "Blanton") {
		t.Fatalf("listing filter wrong:\n%s", out)
	}
}

func TestNoMatches(t *testing.T) {
	for _, items := range [][]tracker.InventoryItem{nil, fixture()} {
		out := render(t, items, Options{Product: "pappy"})
		if out != "No inventory matches the report filters.\n" {
			t.Fatalf("unexpected output: %q", out)
		}
	}
}

func TestControlCharactersNeverReachTheTerminal(t *testing.T) {
	items := []tracker.InventoryItem{{
		ProductName: "Evil\x1b]0;pwned\x07\tName\u202e",
		State:       "NC\x1b[2J",
		StoreID:     "1 Main St\r\nFAKE ROW",
		ListingType: "Listed\x00",
		Quantity:    3,
	}}
	out := render(t, items, Options{})
	for _, bad := range []string{"\x1b", "\x07", "\x00", "\r", "\u202e", "\t"} {
		if strings.Contains(out, bad) {
			t.Fatalf("output contains %q:\n%q", bad, out)
		}
	}
	if strings.Count(out, "\n") != strings.Count(render(t, fixture()[3:4], Options{}), "\n") {
		t.Fatalf("injected newline added a row:\n%q", out)
	}
}

func TestNewest(t *testing.T) {
	a := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	b := a.Add(time.Hour)
	if got := Newest([]tracker.InventoryItem{{Timestamp: b}, {Timestamp: a}}); !got.Equal(b) {
		t.Fatalf("Newest = %v, want %v", got, b)
	}
	if !Newest(nil).IsZero() {
		t.Fatal("Newest(nil) should be zero")
	}
}

func sizedFixture() []tracker.InventoryItem {
	return []tracker.InventoryItem{
		{ProductName: "Blanton's Single Barrel Bourbon", ProductID: "016850", State: "VA", StoreID: "32", Quantity: 2, Size: "750ml", Category: "AMERICAN WHISKEY", Rare: true},
		{ProductName: "Blanton's Single Barrel Bourbon", ProductID: "016845", State: "VA", StoreID: "32", Quantity: 4, Size: "375ml", Category: "AMERICAN WHISKEY"},
		{ProductName: "Lagavulin 16 Year", ProductID: "012345", State: "VA", StoreID: "7", Quantity: 3, Size: "750ml", Category: "SCOTCH WHISKY"},
		{ProductName: "Weller 12", ProductID: "wake-00026", State: "NC", StoreID: "Raleigh", ListingType: "Allocation", Quantity: 9},
	}
}

func TestGroupsByNameAndSize(t *testing.T) {
	out := render(t, sizedFixture(), Options{})
	for _, want := range []string{
		"[RARE] Blanton's Single Barrel Bourbon (750ml, AMERICAN WHISKEY): 2 bottles at 1 store",
		"\nBlanton's Single Barrel Bourbon (375ml, AMERICAN WHISKEY): 4 bottles at 1 store",
		"Lagavulin 16 Year (750ml, SCOTCH WHISKY)",
		"\nWeller 12: 9 bottles",
		"4 products (1 rare), 18 bottles",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}

func TestSizeNotRepeatedWhenInName(t *testing.T) {
	items := []tracker.InventoryItem{{ProductName: "Blantons 375ml", ProductID: "016845", State: "VA", StoreID: "1", Quantity: 1, Size: "375ml"}}
	if out := render(t, items, Options{}); !strings.Contains(out, "\nBlantons 375ml: 1 bottle") {
		t.Fatalf("size repeated:\n%s", out)
	}
}

func TestRareCategoryAndSizeFilters(t *testing.T) {
	only := func(out string, names ...string) {
		t.Helper()
		got := 0
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, " bottle") && strings.Contains(line, " at ") {
				got++
			}
		}
		if got != len(names) {
			t.Errorf("want %d products, got %d:\n%s", len(names), got, out)
		}
		for _, n := range names {
			if !strings.Contains(out, n) {
				t.Errorf("missing %q:\n%s", n, out)
			}
		}
	}
	only(render(t, sizedFixture(), Options{RareOnly: true}), "[RARE] Blanton's Single Barrel Bourbon (750ml")
	only(render(t, sizedFixture(), Options{Category: "scotch"}), "Lagavulin")
	only(render(t, sizedFixture(), Options{Size: "375 ML"}), "(375ml")
	only(render(t, sizedFixture(), Options{Size: "0.75L"}), "(750ml, AMERICAN", "Lagavulin")
	only(render(t, sizedFixture(), Options{Product: "blanton", Size: "750ml", Category: "american"}), "[RARE] Blanton's")
	if out := render(t, sizedFixture(), Options{RareOnly: true, Category: "scotch"}); !strings.Contains(out, "No inventory matches") {
		t.Errorf("expected no matches:\n%s", out)
	}
}

func TestCatalogOverridesItemDetails(t *testing.T) {
	catalog := map[string]ProductInfo{
		"016850": {Size: "750ml", Category: "AMERICAN WHISKEY", Rare: false}, // unmarked since the pull
		"012345": {Rare: true},                                               // marked since the pull
		"00026":  {Rare: true},                                               // NC items never use the VA catalog
	}
	out := render(t, sizedFixture(), Options{RareOnly: true, Catalog: catalog})
	if !strings.Contains(out, "[RARE] Lagavulin 16 Year (750ml, SCOTCH WHISKY)") || strings.Contains(out, "Blanton") || strings.Contains(out, "Weller") {
		t.Fatalf("catalog not applied:\n%s", out)
	}
}

func TestPriceInHeading(t *testing.T) {
	items := []tracker.InventoryItem{
		{ProductName: "Blanton's Single Barrel Bourbon", ProductID: "016850", State: "VA", StoreID: "1", Quantity: 1, Size: "750ml", Price: 82.99},
		{ProductName: "Stagg", ProductID: "021538", State: "VA", StoreID: "1", Quantity: 1, Price: 1e9}, // bad data: not shown
		{ProductName: "Weller 12", ProductID: "wake-1", State: "NC", StoreID: "x", Quantity: 1},
	}
	out := render(t, items, Options{})
	if !strings.Contains(out, "Blanton's Single Barrel Bourbon (750ml, $82.99):") || strings.Contains(out, "1000000000") || !strings.Contains(out, "\nStagg: 1 bottle") {
		t.Fatalf("prices:\n%s", out)
	}
	// products.json has the latest price; an old pull's price is replaced.
	out = render(t, items, Options{Catalog: map[string]ProductInfo{"016850": {Price: 84.99}}})
	if !strings.Contains(out, "(750ml, $84.99)") {
		t.Fatalf("catalog price not used:\n%s", out)
	}
}
