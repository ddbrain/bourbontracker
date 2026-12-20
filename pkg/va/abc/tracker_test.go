package abc

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ddbrain/bourbontracker/pkg/tracker"
)

type stubTransport func(*http.Request) (*http.Response, error)

func (f stubTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestExhaustedStoreRetriesRejectPartialInventory(t *testing.T) {
	for _, status := range []int{400, 429, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			calls := map[string]int{}
			stubHTTP(t, func(r *http.Request) (*http.Response, error) {
				store := r.URL.Query().Get("storeNumbers")
				calls[store]++
				if store == "2" {
					return response(status, "unavailable"), nil
				}
				return response(200, `{"products":[{"productId":"P","storeInfo":{"latitude":37.54,"longitude":-77.43,"quantity":7,"storeId":1}}]}`), nil
			})
			tr := testTracker([]string{"1", "2", "3"})
			items, err := tr.Track()
			if err == nil || items != nil || calls["2"] != 5 || calls["3"] != 0 {
				t.Fatalf("incomplete inventory accepted: items=%v err=%v calls=%v", items, err, calls)
			}
		})
	}
}

func TestStoreRecoversWithinRetryBudget(t *testing.T) {
	calls := 0
	stubHTTP(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return response(503, "unavailable"), nil
		}
		return response(200, `{"products":[]}`), nil
	})
	items, err := testTracker([]string{"1"}).Track()
	if err != nil || len(items) != 0 || calls != 2 {
		t.Fatalf("items=%v err=%v calls=%d", items, err, calls)
	}
}

func TestNonexistentStoreDoesNotBlockActiveStores(t *testing.T) {
	body, err := os.ReadFile("testdata/nonexistent-store.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, stores := range [][]string{{"325", "1", "3"}, {"1", "325", "3"}, {"1", "3", "325"}} {
		t.Run(strings.Join(stores, ","), func(t *testing.T) {
			calls := map[string]int{}
			stubHTTP(t, func(r *http.Request) (*http.Response, error) {
				store := r.URL.Query().Get("storeNumbers")
				calls[store]++
				if store == "325" {
					return response(400, string(body)), nil
				}
				return response(200, `{"products":[{"productId":"P","storeInfo":{"latitude":37.54,"longitude":-77.43,"quantity":7}}]}`), nil
			})
			items, err := testTracker(stores).Track()
			if err != nil || len(items) != 2 || !reflect.DeepEqual(calls, map[string]int{"1": 1, "325": 1, "3": 1}) {
				t.Fatalf("items=%v err=%v calls=%v", items, err, calls)
			}
			for _, item := range items {
				if item.StoreID == "325" {
					t.Fatal("nonexistent store produced inventory")
				}
			}
		})
	}
}

func TestPaddedNonexistentStoreResponse(t *testing.T) {
	body, err := os.ReadFile("testdata/nonexistent-store-78.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !isNonexistentStore(400, body, "78") {
		t.Fatal("did not recognize store 078 for requested store 78")
	}
	if isNonexistentStore(400, body, "77") || isNonexistentStore(503, body, "78") ||
		isNonexistentStore(400, []byte("No Store exists for store number '0078'"), "78") {
		t.Fatal("accepted an unverified store response")
	}
}

func TestNonexistentStoreResponseMustBeExact(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		want       bool
	}{
		{"verified response", "No Store exists for store number &#39;325&#39;", 400, true},
		{"plain text", "No Store exists for store number '325'", 400, true},
		{"whitespace", "\nNo Store exists for store number &#39;325&#39;\r\n", 400, true},
		{"different store", "No Store exists for store number &#39;32&#39;", 400, false},
		{"missing store", "No Store exists", 400, false},
		{"unknown 400", "Invalid product code", 400, false},
		{"empty 400", "", 400, false},
		{"HTML page", "<html>No Store exists for store number &#39;325&#39;</html>", 400, false},
		{"extra message", "No Store exists for store number &#39;325&#39;: service unavailable", 400, false},
		{"server failure", "No Store exists for store number &#39;325&#39;", 503, false},
		{"rate limited", "No Store exists for store number &#39;325&#39;", 429, false},
		{"not found", "No Store exists for store number &#39;325&#39;", 404, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isNonexistentStore(tc.status, []byte(tc.body), "325"); got != tc.want {
				t.Fatalf("recognized=%v want=%v", got, tc.want)
			}
			if !tc.want {
				stubHTTP(t, func(r *http.Request) (*http.Response, error) { return response(tc.status, tc.body), nil })
				if items, err := testTracker([]string{"325"}).Track(); err == nil || items != nil {
					t.Fatalf("unverified store response accepted: items=%v err=%v", items, err)
				}
			}
		})
	}
}

func TestAllStoresMissingRejectsEmptySnapshot(t *testing.T) {
	stubHTTP(t, func(r *http.Request) (*http.Response, error) {
		return response(400, "No Store exists for store number '"+r.URL.Query().Get("storeNumbers")+"'"), nil
	})
	items, err := testTracker([]string{"1", "2"}).Track()
	if err == nil || items != nil || !strings.Contains(err.Error(), "no stores returned inventory") {
		t.Fatalf("unverified empty inventory accepted: items=%v err=%v", items, err)
	}
}

func TestNonexistentStoreAndConfirmedZeroStockCanSucceed(t *testing.T) {
	stubHTTP(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("storeNumbers") == "325" {
			return response(400, "No Store exists for store number &#39;325&#39;"), nil
		}
		return response(200, `{"products":[]}`), nil
	})
	items, err := testTracker([]string{"325", "32"}).Track()
	if err != nil || len(items) != 0 {
		t.Fatalf("confirmed zero stock rejected: items=%v err=%v", items, err)
	}
}

func TestRejectsUnrecognizedSuccessBody(t *testing.T) {
	for _, body := range []string{`{}`, `{"products":null}`, `<html>Maintenance</html>`} {
		t.Run(body, func(t *testing.T) {
			stubHTTP(t, func(r *http.Request) (*http.Response, error) { return response(200, body), nil })
			if _, err := testTracker([]string{"1"}).Track(); err == nil {
				t.Fatal("invalid response accepted")
			}
		})
	}
}

func stubHTTP(t *testing.T, f stubTransport) {
	t.Helper()
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = f
}

func testTracker(stores []string) *Tracker {
	// Zero delay/backoff makes the real retry loop fast in offline tests.
	return &Tracker{config: tracker.Config{MaxRetries: 5}, stores: stores, products: map[string]Product{"P": {Code: "P", Name: "Fixture"}}, storeRetries: map[int]int{}}
}

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}

func TestUntrustedRecordsAreDropped(t *testing.T) {
	body := `{"products":[
		{"productId":"P","storeInfo":{"latitude":37.54,"longitude":-77.43,"quantity":7}},
		{"productId":"__proto__","storeInfo":{"latitude":37.54,"longitude":-77.43,"quantity":7}},
		{"productId":"<img src=x onerror=alert(1)>","storeInfo":{"latitude":37.54,"longitude":-77.43,"quantity":7}},
		{"productId":"P","storeInfo":{"latitude":0,"longitude":0,"quantity":7}},
		{"productId":"P","storeInfo":{"latitude":51.5,"longitude":-0.12,"quantity":7}},
		{"productId":"P","storeInfo":{"latitude":37.54,"longitude":-77.43,"quantity":999999999}}
	]}`
	stubHTTP(t, func(r *http.Request) (*http.Response, error) { return response(200, body), nil })
	items, err := testTracker([]string{"1"}).Track()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ProductID != "P" || items[0].Quantity != 7 || items[0].ProductName != "Fixture" {
		t.Fatalf("only the valid record should survive, got %+v", items)
	}
}

func TestRequestDelaySpacesStoreRequests(t *testing.T) {
	var starts []time.Time
	stubHTTP(t, func(r *http.Request) (*http.Response, error) {
		starts = append(starts, time.Now())
		return response(200, `{"products":[]}`), nil
	})
	tr := testTracker([]string{"1", "2", "3"})
	if err := tr.SetRequestDelay(tracker.FixedDelay(tracker.MinRequestDelay)); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Track(); err != nil {
		t.Fatal(err)
	}
	if len(starts) != 3 {
		t.Fatalf("got %d requests, want 3", len(starts))
	}
	for i := 1; i < len(starts); i++ {
		if gap := starts[i].Sub(starts[i-1]); gap < tracker.MinRequestDelay-5*time.Millisecond {
			t.Fatalf("request %d started %v after the previous one; want at least %v", i, gap, tracker.MinRequestDelay)
		}
	}
}

func TestRequestDelayDefaultsAndValidation(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(dir+"/stores", []byte("1\n"), 0o600)
	os.WriteFile(dir+"/products.json", []byte(`{"000001":"Fixture"}`), 0o600)
	tr, err := New(dir+"/stores", dir+"/products.json")
	if err != nil {
		t.Fatal(err)
	}
	if tr.RequestDelay() != tracker.FixedDelay(tracker.DefaultVADelay) {
		t.Fatalf("default delay %v, want %v", tr.RequestDelay(), tracker.DefaultVADelay)
	}
	if err := tr.SetRequestDelay(tracker.FixedDelay(time.Millisecond)); err == nil || tr.RequestDelay() != tracker.FixedDelay(tracker.DefaultVADelay) {
		t.Fatalf("1ms accepted or changed the delay: err=%v delay=%v", err, tr.RequestDelay())
	}
}

// batchTracker returns a tracker for the given stores with n product codes.
func batchTracker(stores []string, n int) *Tracker {
	tr := testTracker(stores)
	tr.products = map[string]Product{}
	for i := 0; i < n; i++ {
		code := fmt.Sprintf("%06d", i)
		tr.products[code] = Product{Code: code, Name: fmt.Sprintf("Product %d", i)}
	}
	return tr
}

func inStock(codes []string) string {
	var parts []string
	for _, c := range codes {
		parts = append(parts, fmt.Sprintf(`{"productId":%q,"storeInfo":{"latitude":37.54,"longitude":-77.43,"quantity":1}}`, c))
	}
	return `{"products":[` + strings.Join(parts, ",") + `]}`
}

func TestProductCodesAreBatched(t *testing.T) {
	seen := map[string]int{}
	requests := 0
	stubHTTP(t, func(r *http.Request) (*http.Response, error) {
		requests++
		if len(r.URL.RawQuery) > 2048 {
			t.Errorf("query is %d characters; want <= 2048", len(r.URL.RawQuery))
		}
		codes := strings.Split(r.URL.Query().Get("productCodes"), ",")
		if len(codes) > DefaultBatchSize {
			t.Errorf("batch has %d codes; want <= %d", len(codes), DefaultBatchSize)
		}
		for _, c := range codes {
			seen[c]++
		}
		return response(200, inStock(codes)), nil
	})
	tr := batchTracker([]string{"32"}, 450)
	if got := tr.RequestsPerStore(); got != 3 {
		t.Fatalf("RequestsPerStore = %d, want 3", got)
	}
	items, err := tr.Track()
	if err != nil {
		t.Fatal(err)
	}
	if requests != 3 || len(seen) != 450 || len(items) != 450 {
		t.Fatalf("requests=%d distinct codes=%d items=%d; want 3, 450, 450", requests, len(seen), len(items))
	}
	for c, n := range seen {
		if n != 1 {
			t.Fatalf("code %s sent %d times", c, n)
		}
	}
}

func TestFailedBatchRetriesOnlyThatBatch(t *testing.T) {
	var batches []string
	failed := false
	stubHTTP(t, func(r *http.Request) (*http.Response, error) {
		codes := r.URL.Query().Get("productCodes")
		batches = append(batches, codes[:6])
		if strings.HasPrefix(codes, "000002") && !failed {
			failed = true
			return response(503, "busy"), nil
		}
		return response(200, inStock(strings.Split(codes, ","))), nil
	})
	tr := batchTracker([]string{"32"}, 5)
	if err := tr.SetBatchSize(2); err != nil {
		t.Fatal(err)
	}
	items, err := tr.Track()
	if err != nil || len(items) != 5 {
		t.Fatalf("items=%d err=%v", len(items), err)
	}
	want := []string{"000000", "000002", "000002", "000004"}
	if !reflect.DeepEqual(batches, want) {
		t.Fatalf("batches %v, want %v", batches, want)
	}
}

func TestNonexistentStoreInLaterBatchDropsItsEarlierItems(t *testing.T) {
	stubHTTP(t, func(r *http.Request) (*http.Response, error) {
		store, codes := r.URL.Query().Get("storeNumbers"), r.URL.Query().Get("productCodes")
		if store == "78" && strings.HasPrefix(codes, "000002") {
			return response(400, "No Store exists for store number &#39;078&#39;"), nil
		}
		return response(200, inStock(strings.Split(codes, ","))), nil
	})
	tr := batchTracker([]string{"78", "32"}, 4)
	if err := tr.SetBatchSize(2); err != nil {
		t.Fatal(err)
	}
	items, err := tr.Track()
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.StoreID != "32" {
			t.Fatalf("kept item from nonexistent store: %+v", it)
		}
	}
	if len(items) != 4 {
		t.Fatalf("got %d items from store 32, want 4", len(items))
	}
}

func TestSetBatchSizeBounds(t *testing.T) {
	tr := testTracker(nil)
	for _, n := range []int{0, -1, MaxBatchSize + 1} {
		if err := tr.SetBatchSize(n); err == nil {
			t.Fatalf("batch size %d accepted", n)
		}
	}
	if err := tr.SetBatchSize(MaxBatchSize); err != nil {
		t.Fatal(err)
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

func TestTrackReportsProgressAndNotices(t *testing.T) {
	body, err := os.ReadFile("testdata/nonexistent-store.txt")
	if err != nil {
		t.Fatal(err)
	}
	failedOnce := false
	stubHTTP(t, func(r *http.Request) (*http.Response, error) {
		switch store := r.URL.Query().Get("storeNumbers"); {
		case store == "325":
			return response(400, string(body)), nil
		case store == "3" && !failedOnce:
			failedOnce = true
			return response(503, "busy"), nil
		}
		return response(200, `{"products":[{"productId":"P","storeInfo":{"latitude":37.54,"longitude":-77.43,"quantity":7}}]}`), nil
	})
	rec := &recordingReporter{}
	tr := testTracker([]string{"1", "325", "3"})
	tr.SetReporter(rec)
	items, err := tr.Track()
	if err != nil || len(items) != 2 {
		t.Fatalf("items=%v err=%v", items, err)
	}

	last := rec.progress[len(rec.progress)-1]
	want := tracker.Progress{Unit: "store", Done: 3, Total: 3, Requests: 4, Found: 2, Failed: 1, Retries: 1}
	if last != want {
		t.Fatalf("final progress %+v, want %+v", last, want)
	}
	sawStore := map[string]bool{}
	for _, p := range rec.progress {
		sawStore[p.Current] = true
		if p.Done > p.Total || p.Unit != "store" {
			t.Fatalf("bad progress %+v", p)
		}
	}
	if !sawStore["1"] || !sawStore["325"] || !sawStore["3"] {
		t.Fatalf("stores not reported as current: %v", sawStore)
	}
	notices := strings.Join(rec.notices, "\n")
	if !strings.Contains(notices, "store 325 does not exist") || !strings.Contains(notices, "Got HTTP 503 for store 3") {
		t.Fatalf("notices not sent to the reporter: %q", notices)
	}
}

func TestOnlyStores(t *testing.T) {
	dir := t.TempDir()
	stores := filepath.Join(dir, "stores")
	products := filepath.Join(dir, "products.json")
	os.WriteFile(stores, []byte("32\n33\n"), 0o644)
	os.WriteFile(products, []byte(`[{"code":"018006","name":"Buffalo Trace"}]`), 0o644)
	tr, err := New(stores, products)
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.OnlyStores("34"); err == nil {
		t.Fatal("unknown store accepted")
	}
	if err := tr.OnlyStores("33"); err != nil || tr.StoreCount() != 1 {
		t.Fatalf("err %v, %d stores", err, tr.StoreCount())
	}
}
