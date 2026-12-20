package wake

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ddbrain/bourbontracker/pkg/tracker"
)

type stubTransport func(*http.Request) (*http.Response, error)

func (f stubTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTrackSelection(t *testing.T) {
	for _, tc := range []struct {
		name  string
		set   bool
		codes []string
		want  map[string]int
	}{
		{"default all", false, nil, map[string]int{"A": 1, "B": 1}},
		{"explicit nil", true, nil, map[string]int{}},
		{"explicit empty", true, []string{}, map[string]int{}},
		{"subset", true, []string{"B"}, map[string]int{"B": 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			calls := map[string]int{}
			tr := &Tracker{products: map[string]NCProduct{"A": {}, "B": {}}, client: &http.Client{Transport: stubTransport(func(r *http.Request) (*http.Response, error) {
				if err := r.ParseForm(); err != nil {
					return nil, err
				}
				code := r.Form.Get("productSearch")
				mu.Lock()
				calls[code]++
				mu.Unlock()
				return response(200, noMatchHTML), nil
			})}}
			if tc.set {
				tr.SetProductsToTrack(tc.codes)
			}
			items, err := tr.Track()
			if err != nil || len(items) != 0 {
				t.Fatalf("items=%v err=%v", items, err)
			}
			mu.Lock()
			defer mu.Unlock()
			if !reflect.DeepEqual(calls, tc.want) {
				t.Fatalf("calls=%v want=%v", calls, tc.want)
			}
		})
	}
}

func TestTrackRejectsUnknownSelection(t *testing.T) {
	tr := &Tracker{products: map[string]NCProduct{"A": {}}}
	tr.SetProductsToTrack([]string{"missing"})
	if _, err := tr.Track(); err == nil {
		t.Fatal("unknown selection succeeded")
	}
}

func TestTrackRejectsPartialRefresh(t *testing.T) {
	tr := &Tracker{products: map[string]NCProduct{"00026": {}, "failed": {}}, client: &http.Client{Transport: stubTransport(func(r *http.Request) (*http.Response, error) {
		if err := r.ParseForm(); err != nil {
			return nil, err
		}
		if r.Form.Get("productSearch") == "failed" {
			return response(503, "unavailable"), nil
		}
		data, err := os.ReadFile("testdata/in-stock.html")
		if err != nil {
			return nil, err
		}
		return response(200, string(data)), nil
	})}}
	items, err := tr.Track()
	if err == nil || items != nil || !strings.Contains(err.Error(), "1 of 2 products failed") {
		t.Fatalf("partial refresh accepted: items=%v err=%v", items, err)
	}
}

func TestParseVerifiedResponses(t *testing.T) {
	for _, tc := range []struct {
		file, code string
		want       int
	}{
		{"in-stock.html", "00026", 16},
		{"out-of-stock.html", "19730", 0},
		{"no-match.html", "17536", 0},
	} {
		t.Run(tc.file, func(t *testing.T) {
			data, err := os.ReadFile("testdata/" + tc.file)
			if err != nil {
				t.Fatal(err)
			}
			items, err := (&Tracker{}).parseSearchResults(tc.code, NCProduct{ListingType: "Listed"}, string(data))
			if err != nil || len(items) != tc.want {
				t.Fatalf("items=%d want=%d err=%v", len(items), tc.want, err)
			}
			for _, item := range items {
				if item.ProductID != tc.code || item.Quantity <= 0 || item.ListingType != "Listed" {
					t.Fatalf("unexpected item: %+v", item)
				}
			}
		})
	}
}

func TestParseRejectsUnknownOrIncompleteResponses(t *testing.T) {
	for name, body := range map[string]string{
		"maintenance":          "<html><body>Temporarily unavailable</body></html>",
		"empty container":      `<div id="productSearchResults"></div>`,
		"unscoped no match":    `<p>Sorry, your search did not return any results.</p>`,
		"missing inventory":    productHTML("00026", ""),
		"wrong product":        productHTML("99999", `<p class="out-of-stock">All Locations Out of Stock</p>`),
		"changed out of stock": productHTML("00026", `<p class="out-of-stock">Service error</p>`),
		"bad quantity":         productHTML("00026", `<div class="inventory-collapse"><ul><li><span class="address">7200 Sandy Fork Rd.</span><span class="quantity">Unavailable</span></li></ul></div>`),
		"missing address":      productHTML("00026", `<div class="inventory-collapse"><ul><li><span class="quantity">1 in stock</span></li></ul></div>`),
		"partial parse":        productHTML("00026", `<div class="inventory-collapse"><ul><li><span class="address">7200 Sandy Fork Rd.</span><span class="quantity">1 in stock</span></li><li>Unavailable</li></ul></div>`),
	} {
		t.Run(name, func(t *testing.T) {
			items, err := (&Tracker{}).parseSearchResults("00026", NCProduct{}, body)
			if err == nil || items != nil {
				t.Fatalf("unsafe response accepted: items=%v err=%v", items, err)
			}
		})
	}
}

const noMatchHTML = `<div id="productSearchResults"><p>Sorry, your search did not return any results.</p></div>`

func productHTML(code, inventory string) string {
	return fmt.Sprintf(`<div id="productSearchResults"><div class="wake-product"><h4>Fixture</h4><small>PLU: %s</small>%s</div></div>`, code, inventory)
}

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func TestUntrustedStoreRecordsAreDropped(t *testing.T) {
	page := `<div id="productSearchResults"><div class="wake-product">
		<h4>Blantons<script>alert(1)</script>` + "\x1b[31m\u202e" + `</h4><small>PLU: 00026</small>
		<div class="inventory-collapse"><ul>
			<li><span class="address">7200 Sandy Fork Rd.<br/>Raleigh, NC 27609</span><span class="quantity">10 in stock</span></li>
			<li><span class="address">1 Attacker Way<br/>Nowhere, NC 00000</span><span class="quantity">5 in stock</span></li>
			<li><span class="address"><img src=x onerror=alert(1)></span><span class="quantity">5 in stock</span></li>
			<li><span class="address">3320 Olympia Dr.<br/>Raleigh, NC 27603</span><span class="quantity">999999 in stock</span></li>
		</ul></div></div></div>`
	items, err := (&Tracker{}).parseSearchResults("00026", NCProduct{ListingType: "Allocation"}, page)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("only the known store with a plausible quantity should survive, got %+v", items)
	}
	got := items[0]
	if got.StoreID != "7200 Sandy Fork Rd. Raleigh, NC 27609" || got.Quantity != 10 || got.Location.Latitude == 0 {
		t.Fatalf("unexpected surviving record %+v", got)
	}
	if got.ProductName != "Blanton'salert(1)[31m" {
		t.Fatalf("product name not sanitized: %q", got.ProductName)
	}
}

func TestNewRejectsInvalidProductEntries(t *testing.T) {
	for name, entry := range map[string]string{
		"non-numeric code": `{"nc_code":"__proto__","brand_name":"x","listing_type":"Listed"}`,
		"markup in code":   `{"nc_code":"<img src=x>","brand_name":"x","listing_type":"Listed"}`,
		"empty code":       `{"nc_code":"","brand_name":"x","listing_type":"Listed"}`,
		"unknown listing":  `{"nc_code":"00026","brand_name":"x","listing_type":"<b>Rare</b>"}`,
		"missing listing":  `{"nc_code":"00026","brand_name":"x"}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "nc-products.json")
			if err := os.WriteFile(path, []byte("["+entry+"]"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := New(path); err == nil {
				t.Fatal("invalid product entry was accepted")
			}
		})
	}
}

func TestCheckedInProductListIsValid(t *testing.T) {
	if _, err := New("../../../nc-products.json"); err != nil {
		t.Fatal(err)
	}
}

func TestParallelSearchesShareOneRequestDelay(t *testing.T) {
	var mu sync.Mutex
	var starts []time.Time
	products := map[string]NCProduct{}
	for i := 0; i < 5; i++ {
		products[fmt.Sprint(i)] = NCProduct{}
	}
	tr := &Tracker{products: products, client: &http.Client{Transport: stubTransport(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		starts = append(starts, time.Now())
		mu.Unlock()
		return response(200, noMatchHTML), nil
	})}}
	if err := tr.SetRequestDelay(tracker.FixedDelay(tracker.MinRequestDelay)); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Track(); err != nil {
		t.Fatal(err)
	}
	sort.Slice(starts, func(i, j int) bool { return starts[i].Before(starts[j]) })
	for i := 1; i < len(starts); i++ {
		if gap := starts[i].Sub(starts[i-1]); gap < tracker.MinRequestDelay-5*time.Millisecond {
			t.Fatalf("searches %d and %d started %v apart; want at least %v", i-1, i, gap, tracker.MinRequestDelay)
		}
	}
}

func TestWakeRequestDelayValidation(t *testing.T) {
	tr := &Tracker{}
	tr.config.RequestDelay = tracker.FixedDelay(tracker.DefaultWakeDelay)
	if err := tr.SetRequestDelay(tracker.FixedDelay(10 * time.Millisecond)); err == nil || tr.RequestDelay() != tracker.FixedDelay(tracker.DefaultWakeDelay) {
		t.Fatalf("10ms accepted or changed the delay: err=%v", err)
	}
	if err := tr.SetRequestDelay(tracker.FixedDelay(2 * time.Second)); err != nil || tr.RequestDelay() != tracker.FixedDelay(2*time.Second) {
		t.Fatalf("2s rejected: err=%v", err)
	}
}

type recordingReporter struct {
	mu       sync.Mutex
	progress []tracker.Progress
	notices  []string
}

func (r *recordingReporter) Progress(p tracker.Progress) {
	r.mu.Lock()
	r.progress = append(r.progress, p)
	r.mu.Unlock()
}

func (r *recordingReporter) Notice(msg string) {
	r.mu.Lock()
	r.notices = append(r.notices, msg)
	r.mu.Unlock()
}

func TestTrackReportsProductProgress(t *testing.T) {
	products := map[string]NCProduct{}
	for i := 0; i < 7; i++ {
		products[fmt.Sprint(i)] = NCProduct{BrandName: fmt.Sprintf("Bottle %d", i)}
	}
	tr := &Tracker{products: products, client: &http.Client{Transport: stubTransport(func(r *http.Request) (*http.Response, error) {
		return response(200, noMatchHTML), nil
	})}}
	tr.config.RequestDelay = tracker.Delay{}
	rec := &recordingReporter{}
	tr.SetReporter(rec)
	if _, err := tr.Track(); err != nil {
		t.Fatal(err)
	}
	last := rec.progress[len(rec.progress)-1]
	if last.Unit != "product" || last.Done != 7 || last.Total != 7 || last.Requests != 7 || last.Current != "" {
		t.Fatalf("final progress %+v", last)
	}
	sawName := false
	for _, p := range rec.progress {
		if strings.HasPrefix(p.Current, "Bottle ") {
			sawName = true
		}
	}
	if !sawName || !strings.Contains(strings.Join(rec.notices, "\n"), "Searching 7/7 products") {
		t.Fatalf("progress names or notices missing: %+v %q", rec.progress, rec.notices)
	}
}
