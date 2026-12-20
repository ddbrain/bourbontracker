package abc

import (
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ddbrain/bourbontracker/pkg/tracker"
)

func TestParseLegacyProducts(t *testing.T) {
	got, err := ParseProducts([]byte(`{"018006":"Buffalo Trace","016850":"Blantons"}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []Product{{Code: "016850", Name: "Blantons"}, {Code: "018006", Name: "Buffalo Trace"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestParseProductsArray(t *testing.T) {
	got, err := ParseProducts([]byte(`[
		{"code":"018006","name":"Buffalo Trace Bourbon","size":"750ml","category":"AMERICAN WHISKEY","price":28.99,"source":"price-list-2026-Q4"},
		{"code":"021540","name":"Stagg Jr.","status":"retired","retired_on":"2026-12-19","retired_reason":"not in price list","keep":false}]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Size != "750ml" || got[0].Price != 28.99 || !got[1].Retired() || got[0].Retired() {
		t.Fatalf("unexpected products: %+v", got)
	}
}

func TestParseProductsRejectsBadInput(t *testing.T) {
	for name, in := range map[string]string{
		"short code":     `{"18006":"Buffalo Trace"}`,
		"7-digit code":   `[{"code":"0953565","name":"X"}]`,
		"injected code":  `[{"code":"018006,999999","name":"X"}]`,
		"duplicate":      `[{"code":"018006","name":"A"},{"code":"018006","name":"B"}]`,
		"no name":        `[{"code":"018006","name":"\u0007 "}]`,
		"bad status":     `[{"code":"018006","name":"A","status":"retierd"}]`,
		"typo field":     `[{"code":"018006","name":"A","staus":"retired"}]`,
		"negative price": `[{"code":"018006","name":"A","price":-1}]`,
		"bad date":       `[{"code":"018006","name":"A","retired_on":"12/19/2026"}]`,
		"not json":       `018006`,
	} {
		if _, err := ParseProducts([]byte(in)); err == nil {
			t.Errorf("%s: accepted %s", name, in)
		}
	}
}

func TestProductTextIsSanitized(t *testing.T) {
	got, err := ParseProducts([]byte(`[{"code":"018006","name":"Evil\u001b[2J\tName","size":"750ml\r\n"}]`))
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Name != "Evil[2J Name" || got[0].Size != "750ml" {
		t.Fatalf("not sanitized: %q %q", got[0].Name, got[0].Size)
	}
}

func TestSaveProductsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "products.json")
	in := []Product{
		{Code: "021540", Name: "Stagg Jr.", Status: StatusRetired, RetiredOn: "2026-12-19"},
		{Code: "018006", Name: "Buffalo Trace Bourbon", Size: "750ml", Source: "manual", Keep: true},
	}
	if err := SaveProducts(path, in); err != nil {
		t.Fatal(err)
	}
	out, err := LoadProducts(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0].Code != "018006" || !out[0].Keep || !out[1].Retired() {
		t.Fatalf("round trip lost data or order: %+v", out)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("temporary file left behind")
	}
	if err := SaveProducts(path, []Product{{Code: "bad", Name: "X"}}); err == nil {
		t.Fatal("saved an invalid product")
	}
}

func TestCheckedInProductsFileLoads(t *testing.T) {
	products, err := LoadProducts(filepath.Join("..", "..", "..", "products.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(products) == 0 {
		t.Fatal("no products")
	}
}

func TestRetiredProductsAreNotRequested(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "stores"), []byte("32\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "products.json"), []byte(`[
		{"code":"018006","name":"Buffalo Trace Bourbon","size":"750ml","category":"AMERICAN WHISKEY","rare":true,"price":28.99},
		{"code":"021540","name":"Stagg Jr.","status":"retired"}]`), 0o600)
	tr, err := New(filepath.Join(dir, "stores"), filepath.Join(dir, "products.json"))
	if err != nil {
		t.Fatal(err)
	}
	tr.config.RequestDelay = tracker.Delay{}
	if tr.RetiredCount() != 1 || len(tr.ProductCodes()) != 1 {
		t.Fatalf("retired=%d active=%v", tr.RetiredCount(), tr.ProductCodes())
	}
	stubHTTP(t, func(r *http.Request) (*http.Response, error) {
		if codes := r.URL.Query().Get("productCodes"); strings.Contains(codes, "021540") {
			t.Errorf("retired code requested: %s", codes)
		}
		return response(200, `{"products":[{"productId":"018006","storeInfo":{"latitude":37.54,"longitude":-77.43,"quantity":3}}]}`), nil
	})
	items, err := tr.Track()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Size != "750ml" || items[0].Category != "AMERICAN WHISKEY" || !items[0].Rare || items[0].Price != 28.99 {
		t.Fatalf("size/category/rare not carried into inventory: %+v", items)
	}
	if items[0].StoreURL != "https://www.abc.virginia.gov/stores/32" {
		t.Fatalf("store link %q", items[0].StoreURL)
	}
}
