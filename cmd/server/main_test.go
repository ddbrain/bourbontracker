package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ddbrain/bourbontracker/pkg/tracker"
)

type stubTransport func(*http.Request) (*http.Response, error)

func (f stubTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// stubVA answers VA ABC requests with the given status and body; no request leaves the test.
func stubVA(t *testing.T, status int, body string) *atomic.Int32 {
	t.Helper()
	var calls atomic.Int32
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = stubTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "www.abc.virginia.gov" {
			t.Errorf("unexpected request to %s", r.URL)
		}
		calls.Add(1)
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})
	return &calls
}

const vaResponse = `{"products":[
	{"productId":"018006","storeInfo":{"latitude":37.5,"longitude":-77.4,"quantity":5,"storeId":32}},
	{"productId":"021538","storeInfo":{"latitude":37.5,"longitude":-77.4,"quantity":0,"storeId":32}}
],"url":"/stores/32"}`

func newTestServer(t *testing.T) (*server, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("stores", "32\n33\n")
	write("products.json", `[{"code":"018006","name":"Buffalo Trace Bourbon","price":28.99},{"code":"021538","name":"Stagg"}]`)
	write("index.html", "<h1>map</h1>")
	write("site-nav.css", ".site-nav{}")
	write("logo.svg", "<svg/>")
	write("subscriptions.json", `{"secret":true}`)
	os.Mkdir(filepath.Join(dir, ".git"), 0o755)
	write(".git/config", "secret")
	old := []tracker.InventoryItem{
		{ProductID: "021538", StoreID: "32", State: "VA", Quantity: 1},
		{ProductID: "018006", StoreID: "33", State: "VA", Quantity: 2},
	}
	if err := tracker.SaveInventory(filepath.Join(dir, "inventory-va.json"), old); err != nil {
		t.Fatal(err)
	}
	s := &server{
		dir:           dir,
		productsFile:  filepath.Join(dir, "products.json"),
		storesFile:    filepath.Join(dir, "stores"),
		inventoryFile: filepath.Join(dir, "inventory-va.json"),
		delay:         tracker.FixedDelay(tracker.MinRequestDelay),
		cooldown:      time.Minute,
		lastRefresh:   map[string]time.Time{},
		now:           time.Now,
	}
	return s, s.routes()
}

func do(h http.Handler, method, path string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://localhost:8000"+path, nil)
	for k, v := range headers {
		if k == "Host" {
			req.Host = v
		} else {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

var fromPage = map[string]string{"Origin": "http://localhost:8000", "Content-Type": "application/json"}

func TestServesOnlyPageFiles(t *testing.T) {
	_, h := newTestServer(t)
	for path, want := range map[string]int{
		"/":                   200,
		"/index.html":         200,
		"/logo.svg":           200,
		"/inventory-va.json":  200,
		"/subscriptions.json": 404,
		"/.git/config":        404,
		"/stores":             404,
		"/../stores":          307, // ServeMux redirects to the cleaned path, then 404
		"/products.json/../x": 307,
		"/store.html":         404, // allowed name, but missing here
		"/%2e%2e/etc/passwd":  404,
		"/sub/logo.svg":       404,
		"/site-nav.css":       200,
	} {
		if rec := do(h, "GET", path, nil); rec.Code != want {
			t.Errorf("GET %s = %d, want %d", path, rec.Code, want)
		}
	}
	if ct := do(h, "GET", "/site-nav.css", nil).Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/css") {
		t.Errorf("site-nav.css Content-Type = %q", ct)
	}
	rec := do(h, "GET", "/index.html", nil)
	if rec.Header().Get("Cache-Control") != "no-cache" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers: %v", rec.Header())
	}
}

func TestRejectsOtherHostsAndCrossSitePosts(t *testing.T) {
	_, h := newTestServer(t)
	if rec := do(h, "GET", "/index.html", map[string]string{"Host": "evil.example:8000"}); rec.Code != 403 {
		t.Errorf("DNS-rebinding host allowed: %d", rec.Code)
	}
	if rec := do(h, "GET", "/index.html", map[string]string{"Host": "127.0.0.1:8000"}); rec.Code != 200 {
		t.Errorf("127.0.0.1 rejected: %d", rec.Code)
	}
	for name, headers := range map[string]map[string]string{
		"no origin":    {"Content-Type": "application/json"},
		"other origin": {"Origin": "https://evil.example", "Content-Type": "application/json"},
		"form post":    {"Origin": "http://localhost:8000", "Content-Type": "application/x-www-form-urlencoded"},
	} {
		if rec := do(h, "POST", "/api/va/stores/32/refresh", headers); rec.Code != 403 {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
}

func TestRefreshReplacesOneStore(t *testing.T) {
	s, h := newTestServer(t)
	calls := stubVA(t, 200, vaResponse)

	rec := do(h, "GET", "/api/va/stores/32", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"021538"`) {
		t.Fatalf("saved items: %d %s", rec.Code, rec.Body)
	}

	rec = do(h, "POST", "/api/va/stores/32/refresh", fromPage)
	if rec.Code != 200 {
		t.Fatalf("refresh: %d %s", rec.Code, rec.Body)
	}
	var got struct{ Items []tracker.InventoryItem }
	json.Unmarshal(rec.Body.Bytes(), &got)
	if len(got.Items) != 1 || got.Items[0].ProductID != "018006" || got.Items[0].Price != 28.99 || calls.Load() != 1 {
		t.Fatalf("items %+v after %d requests", got.Items, calls.Load())
	}
	saved, err := tracker.LoadInventory(s.inventoryFile)
	if err != nil {
		t.Fatal(err)
	}
	stores := map[string]string{}
	for _, it := range saved {
		stores[it.StoreID] += it.ProductID + ","
	}
	if stores["32"] != "018006," || stores["33"] != "018006," {
		t.Fatalf("saved inventory: %v", stores)
	}
	if rec := do(h, "GET", "/api/va/stores/32", nil); strings.Contains(rec.Body.String(), `"021538"`) {
		t.Fatalf("store endpoint not reloaded: %s", rec.Body)
	}

	rec = do(h, "POST", "/api/va/stores/32/refresh", fromPage)
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" || calls.Load() != 1 {
		t.Fatalf("cooldown: %d %s", rec.Code, rec.Body)
	}
}

func TestRefreshErrors(t *testing.T) {
	s, h := newTestServer(t)
	calls := stubVA(t, 400, "No Store exists for store number '33'")
	if rec := do(h, "POST", "/api/va/stores/99/refresh", fromPage); rec.Code != 404 {
		t.Errorf("unlisted store: %d", rec.Code)
	}
	if rec := do(h, "POST", "/api/va/stores/12345/refresh", fromPage); rec.Code != 400 {
		t.Errorf("bad store number: %d", rec.Code)
	}
	before, _ := os.ReadFile(s.inventoryFile)
	if rec := do(h, "POST", "/api/va/stores/33/refresh", fromPage); rec.Code != 502 {
		t.Errorf("upstream failure: %d %s", rec.Code, rec.Body)
	}
	if after, _ := os.ReadFile(s.inventoryFile); string(after) != string(before) {
		t.Error("a failed refresh changed the inventory file")
	}
	s.refreshing.Lock()
	rec := do(h, "POST", "/api/va/stores/32/refresh", fromPage)
	s.refreshing.Unlock()
	if rec.Code != 429 {
		t.Errorf("concurrent refresh: %d", rec.Code)
	}
	if calls.Load() != 1 {
		t.Errorf("%d upstream requests, want 1", calls.Load())
	}
}

func TestStatusAndLoopbackCheck(t *testing.T) {
	_, h := newTestServer(t)
	rec := do(h, "GET", "/api/status", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"refresh":true`) || !strings.Contains(rec.Body.String(), `"requestsPerStore":1`) {
		t.Fatalf("status: %d %s", rec.Code, rec.Body)
	}
	for addr, ok := range map[string]bool{
		"127.0.0.1:8000": true, "localhost:8000": true, "[::1]:8000": true,
		"0.0.0.0:8000": false, ":8000": false, "192.168.1.5:8000": false, "example.com:80": false,
	} {
		if err := checkLoopback(addr); (err == nil) != ok {
			t.Errorf("checkLoopback(%s) = %v", addr, err)
		}
	}
}

func TestRefreshProgress(t *testing.T) {
	s, h := newTestServer(t)
	var seen []refreshProgress
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = stubTransport(func(r *http.Request) (*http.Response, error) {
		// Ask for progress while the VA ABC request is in flight.
		rec := do(h, "GET", "/api/refresh/progress", nil)
		var p refreshProgress
		json.Unmarshal(rec.Body.Bytes(), &p)
		seen = append(seen, p)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(vaResponse)), Header: http.Header{}}, nil
	})
	if rec := do(h, "GET", "/api/refresh/progress", nil); !strings.Contains(rec.Body.String(), `"active":false`) {
		t.Fatalf("idle progress: %s", rec.Body)
	}
	if rec := do(h, "POST", "/api/va/stores/32/refresh", fromPage); rec.Code != 200 {
		t.Fatalf("refresh: %d %s", rec.Code, rec.Body)
	}
	if len(seen) != 1 || !seen[0].Active || seen[0].Store != "32" || seen[0].Phase != "requesting" ||
		seen[0].Requests != 1 || seen[0].Total != 1 || seen[0].Started.IsZero() {
		t.Fatalf("progress during refresh: %+v", seen)
	}
	if s.progress.Active {
		t.Fatal("progress still active after the refresh")
	}
	if rec := do(h, "GET", "/api/status", nil); !strings.Contains(rec.Body.String(), `"delayAverageMs":100`) {
		t.Fatalf("status: %s", rec.Body)
	}
}

func TestDoesNotFollowSymlinksOutOfDir(t *testing.T) {
	s, h := newTestServer(t)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{
		"evil.svg":          outside,       // asset name pointing outside -dir
		"inventory-nc.json": "/etc/passwd", // allowlisted page file pointing outside
		"inside.svg":        "logo.svg",    // relative link inside -dir: allowed
	} {
		if err := os.Symlink(target, filepath.Join(s.dir, name)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	for path, want := range map[string]int{"/evil.svg": 404, "/inventory-nc.json": 404, "/inside.svg": 200} {
		rec := do(h, "GET", path, nil)
		if rec.Code != want || strings.Contains(rec.Body.String(), "secret") || strings.Contains(rec.Body.String(), "root:") {
			t.Errorf("GET %s = %d %q, want %d", path, rec.Code, rec.Body.String(), want)
		}
	}
}
