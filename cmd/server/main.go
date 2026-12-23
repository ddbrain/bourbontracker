// Command server serves the map, store and products pages on this computer,
// refreshes one VA ABC store's inventory on request, and edits products.json
// from the products page.
//
//	go run ./cmd/server            # then open http://localhost:8000
//
// It has no authentication, so it only listens on a loopback address. Only
// the page's own files are served (not the whole folder), every response
// tells the browser to check for changes, and the refresh endpoint accepts
// requests only from the page itself.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ddbrain/bourbontracker/pkg/tracker"
	vaabc "github.com/ddbrain/bourbontracker/pkg/va/abc"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8000", "Address to listen on (loopback only)")
	dir := flag.String("dir", ".", "Folder holding index.html, the scripts and the inventory files")
	products := flag.String("products", "products.json", "VA ABC products file")
	stores := flag.String("stores", "stores", "VA ABC store list")
	inventory := flag.String("output-va", "inventory-va.json", "VA inventory file to update (inside -dir to show on the map)")
	priceLists := flag.String("price-lists", "price-lists", "Folder of VA ABC price lists, for adding products on the products page")
	rareNames := flag.String("rare-names", "rare-names.txt", "Name rules that flag added products rare")
	cooldown := flag.Duration("cooldown", time.Minute, "Minimum time between refreshes of the same store")
	delay := tracker.FixedDelay(tracker.DefaultVADelay)
	flag.Var(&delay, "va-delay", "Time between VA ABC requests: fixed (2s) or random range (1s-3s)")
	flag.Parse()
	if flag.NArg() > 0 {
		log.Fatalf("unexpected arguments: %s", strings.Join(flag.Args(), " "))
	}
	if err := checkLoopback(*addr); err != nil {
		log.Fatal(err)
	}
	if *cooldown < 10*time.Second {
		log.Fatal("-cooldown must be at least 10s")
	}
	s := &server{
		dir:           *dir,
		productsFile:  *products,
		storesFile:    *stores,
		inventoryFile: *inventory,
		delay:         delay,
		cooldown:      *cooldown,
		lastRefresh:   map[string]time.Time{},
		now:           time.Now,
		products: &productEditor{
			productsFile:  *products,
			priceListsDir: *priceLists,
			rareNamesFile: *rareNames,
			today:         func() string { return time.Now().Format("2006-01-02") },
		},
	}
	srv := &http.Server{
		Addr:              *addr,
		Handler:           s.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      15 * time.Minute, // a refresh can back off for a while
		IdleTimeout:       2 * time.Minute,
	}
	log.Printf("Serving %s on http://%s (VA delay %s, Ctrl+C to stop)", *dir, *addr, delay)
	log.Fatal(srv.ListenAndServe())
}

// checkLoopback rejects addresses other computers could reach: the server
// has no authentication and can make requests to VA ABC.
func checkLoopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("-addr: %w", err)
	}
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("-addr %s: only loopback addresses (127.0.0.1, ::1, localhost) are allowed", addr)
}

type server struct {
	dir           string
	productsFile  string
	storesFile    string
	inventoryFile string
	delay         tracker.Delay
	cooldown      time.Duration
	now           func() time.Time
	products      *productEditor

	refreshing sync.Mutex // one VA ABC refresh at a time

	mu          sync.Mutex // guards the fields below
	lastRefresh map[string]time.Time
	cache       storeCache
	progress    refreshProgress
}

// refreshProgress is what the store page shows while a refresh runs.
type refreshProgress struct {
	Active   bool      `json:"active"`
	Store    string    `json:"store,omitempty"`
	Phase    string    `json:"phase,omitempty"` // "requesting" or "saving"
	Requests int       `json:"requests"`        // requests started so far
	Total    int       `json:"total"`           // requests this refresh needs
	Retries  int       `json:"retries"`         // requests retried after an error response
	Started  time.Time `json:"started,omitempty"`
}

// storeCache holds the VA inventory grouped by store, reloaded when the file changes.
type storeCache struct {
	modTime time.Time
	size    int64
	byStore map[string][]tracker.InventoryItem
}

// Files the pages load. Nothing else in the folder (such as .git,
// subscriptions.json or price lists) is served.
var pageFiles = map[string]bool{
	"index.html": true, "store.html": true, "products.html": true,
	"app.js": true, "common.js": true, "store.js": true, "products.js": true, "config.js": true,
	"products.json": true, "inventory-va.json": true, "inventory-nc.json": true,
	"zip-centroids.json": true, "site-nav.css": true,
}

var (
	assetPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*\.(svg|png|ico)$`)
	storeIDPattern = regexp.MustCompile(`^[0-9]{1,4}$`)
)

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("GET /api/va/stores/{id}", s.handleStore)
	mux.HandleFunc("POST /api/va/stores/{id}/refresh", s.handleRefresh)
	mux.HandleFunc("GET /api/refresh/progress", s.handleProgress)
	if s.products != nil {
		s.products.routes(mux)
	}
	mux.HandleFunc("GET /", s.handleFile)
	return s.guard(mux)
}

// guard adds security headers and rejects requests whose Host is not this
// computer (DNS rebinding) and cross-site POSTs (CSRF).
func (s *server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-cache")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "frame-ancestors 'none'")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		if !loopbackHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get("Origin") != "http://"+r.Host || r.Header.Get("Content-Type") != "application/json" {
				writeError(w, http.StatusForbidden, "requests must come from the page itself")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func loopbackHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func (s *server) handleFile(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	}
	if !pageFiles[name] && !assetPattern.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	// OpenInRoot refuses paths that leave -dir, including through symlinks,
	// so a link named like an asset can't serve files from elsewhere.
	f, err := os.OpenInRoot(s.dir, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, name, info.ModTime(), f)
}

func (s *server) handleStatus(w http.ResponseWriter, r *http.Request) {
	requests := 0
	if t, err := vaabc.New(s.storesFile, s.productsFile); err == nil {
		requests = t.RequestsPerStore()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"refresh":          true,
		"requestsPerStore": requests,
		"delay":            s.delay.String(),
		"delayAverageMs":   int64((s.delay.Min + s.delay.Max) / 2 / time.Millisecond),
		"cooldownSeconds":  int(s.cooldown / time.Second),
	})
}

// handleStore returns one VA store's saved items, so the store page doesn't
// have to download the whole inventory file.
func (s *server) handleStore(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !storeIDPattern.MatchString(id) {
		writeError(w, http.StatusBadRequest, "invalid store number")
		return
	}
	items, err := s.storeItems(id)
	if err != nil {
		log.Printf("reading %s: %v", s.inventoryFile, err)
		writeError(w, http.StatusInternalServerError, "the inventory file could not be read")
		return
	}
	if items == nil {
		items = []tracker.InventoryItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"storeId": id, "items": items})
}

func (s *server) storeItems(id string) ([]tracker.InventoryItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	info, err := os.Stat(s.inventoryFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if s.cache.byStore == nil || !info.ModTime().Equal(s.cache.modTime) || info.Size() != s.cache.size {
		inventory, err := tracker.LoadInventory(s.inventoryFile)
		if err != nil {
			return nil, err
		}
		byStore := make(map[string][]tracker.InventoryItem)
		for _, item := range inventory {
			if item.State == "VA" {
				byStore[item.StoreID] = append(byStore[item.StoreID], item)
			}
		}
		s.cache = storeCache{modTime: info.ModTime(), size: info.Size(), byStore: byStore}
	}
	return s.cache.byStore[id], nil
}

// handleRefresh asks VA ABC for one store's current inventory and replaces
// that store's items in the inventory file.
func (s *server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !storeIDPattern.MatchString(id) {
		writeError(w, http.StatusBadRequest, "invalid store number")
		return
	}
	if !s.refreshing.TryLock() {
		writeError(w, http.StatusTooManyRequests, "Another store is being refreshed. Try again when it finishes.")
		return
	}
	defer s.refreshing.Unlock()

	s.mu.Lock()
	wait := s.lastRefresh[id].Add(s.cooldown).Sub(s.now())
	if wait > 0 {
		s.mu.Unlock()
		seconds := int(wait/time.Second) + 1
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		writeError(w, http.StatusTooManyRequests, fmt.Sprintf("Store %s was refreshed recently. Try again in %d seconds.", id, seconds))
		return
	}
	s.lastRefresh[id] = s.now() // count failed attempts too, so errors aren't retried in a tight loop
	s.mu.Unlock()

	t, err := vaabc.New(s.storesFile, s.productsFile)
	if err != nil {
		log.Printf("refresh store %s: %v", id, err)
		writeError(w, http.StatusInternalServerError, "the product or store list could not be read")
		return
	}
	if err := t.OnlyStores(id); err != nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf("Store %s is not in the VA ABC store list.", id))
		return
	}
	if err := t.SetRequestDelay(s.delay); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	t.SetReporter(progressReporter{s})
	s.setProgress(refreshProgress{Active: true, Store: id, Phase: "requesting", Total: t.RequestsPerStore(), Started: s.now().UTC()})
	defer s.setProgress(refreshProgress{})
	log.Printf("Refreshing VA store %s (%d requests)...", id, t.RequestsPerStore())
	items, err := t.Track()
	if err != nil {
		log.Printf("refresh store %s failed: %s", id, tracker.SanitizeText(err.Error(), 300))
		writeError(w, http.StatusBadGateway, "VA ABC did not return this store's inventory. Try again later.")
		return
	}

	s.mu.Lock()
	s.progress.Phase = "saving"
	err = s.replaceStore(id, items)
	s.mu.Unlock()
	if err != nil {
		log.Printf("saving store %s: %v", id, err)
		writeError(w, http.StatusInternalServerError, "the inventory file could not be updated")
		return
	}
	log.Printf("Store %s refreshed: %d products in stock", id, len(items))
	if items == nil {
		items = []tracker.InventoryItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"storeId": id, "refreshedAt": s.now().UTC(), "items": items})
}

// replaceStore swaps one store's items in the inventory file. Callers hold s.mu.
func (s *server) replaceStore(id string, items []tracker.InventoryItem) error {
	inventory, err := tracker.LoadInventory(s.inventoryFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := tracker.SaveInventory(s.inventoryFile, tracker.ReplaceStore(inventory, "VA", id, items)); err != nil {
		return err
	}
	s.cache = storeCache{} // reload on next read
	return nil
}

func (s *server) handleProgress(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	p := s.progress
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, p)
}

func (s *server) setProgress(p refreshProgress) {
	s.mu.Lock()
	s.progress = p
	s.mu.Unlock()
}

// progressReporter records a refresh's progress for the store page and prints
// tracker notices (which can echo upstream text) to the server log.
type progressReporter struct{ s *server }

func (r progressReporter) Progress(p tracker.Progress) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if r.s.progress.Active {
		r.s.progress.Requests, r.s.progress.Retries = p.Requests, p.Retries
	}
}

func (progressReporter) Notice(msg string) { log.Print(tracker.SanitizeText(msg, 300)) }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("writing response: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
