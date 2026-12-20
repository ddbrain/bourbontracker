package abc

import (
	"bufio"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ddbrain/bourbontracker/pkg/tracker"
)

// Tracker implements the tracker.Tracker interface for Virginia ABC
type Tracker struct {
	config       tracker.Config
	stores       []string
	products     map[string]Product // active products by code
	retired      int                // retired products skipped on pulls
	storeRetries map[int]int
	waitTime     int
	batchSize    int // product codes per request; 0 means DefaultBatchSize
	reporter     tracker.Reporter
}

// Each comma between codes is sent as %2C, so a 6-digit code costs 9
// characters of query string. 200 codes stay under the 2,048-character
// query limit that many servers (including IIS by default) enforce.
const (
	DefaultBatchSize = 200
	MaxBatchSize     = 200
)

// payloadIn represents the Virginia ABC API response
type payloadIn struct {
	Products []struct {
		ProductID string `json:"productId"`
		StoreInfo struct {
			Distance    interface{} `json:"distance"`
			Latitude    float64     `json:"latitude"`
			Longitude   float64     `json:"longitude"`
			PhoneNumber struct {
				AreaCode             string `json:"AreaCode"`
				FormattedPhoneNumber string `json:"FormattedPhoneNumber"`
				LineNumber           string `json:"LineNumber"`
				Prefix               string `json:"Prefix"`
			} `json:"phoneNumber"`
			Quantity int `json:"quantity"`
			StoreID  int `json:"storeId"`
		} `json:"storeInfo"`
	} `json:"products"`
	URL string `json:"url"`
}

// New creates a new Virginia ABC tracker
func New(storesFile, productsFile string) (*Tracker, error) {
	t := &Tracker{
		config:       tracker.DefaultConfig(),
		storeRetries: make(map[int]int),
		waitTime:     1,
	}
	t.config.RequestDelay = tracker.FixedDelay(tracker.DefaultVADelay)

	// Load stores
	if err := t.loadStores(storesFile); err != nil {
		return nil, fmt.Errorf("failed to load stores: %w", err)
	}

	// Load products
	if err := t.loadProducts(productsFile); err != nil {
		return nil, fmt.Errorf("failed to load products: %w", err)
	}

	return t, nil
}

// loadStores reads the store list from a file
func (t *Tracker) loadStores(filename string) error {
	file, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		t.stores = append(t.stores, scanner.Text())
	}

	return scanner.Err()
}

// loadProducts reads the product list. Retired products are counted but
// never requested.
func (t *Tracker) loadProducts(filename string) error {
	products, err := LoadProducts(filename)
	if err != nil {
		return err
	}
	t.products = make(map[string]Product, len(products))
	for _, p := range products {
		if p.Retired() {
			t.retired++
			continue
		}
		t.products[p.Code] = p
	}
	return nil
}

// RetiredCount is the number of retired products skipped on pulls.
func (t *Tracker) RetiredCount() int { return t.retired }

// Name returns the tracker name
func (t *Tracker) Name() string {
	return "VA ABC"
}

// SetRequestDelay sets the time between request starts, fixed or random.
func (t *Tracker) SetRequestDelay(d tracker.Delay) error {
	if err := d.Validate(); err != nil {
		return err
	}
	t.config.RequestDelay = d
	return nil
}

// RequestDelay returns the time between request starts.
func (t *Tracker) RequestDelay() tracker.Delay { return t.config.RequestDelay }

// SetBatchSize sets how many product codes go in one request (1 to MaxBatchSize).
func (t *Tracker) SetBatchSize(n int) error {
	if n < 1 || n > MaxBatchSize {
		return fmt.Errorf("batch size %d must be between 1 and %d", n, MaxBatchSize)
	}
	t.batchSize = n
	return nil
}

// ProductCodes returns the list of product codes
func (t *Tracker) ProductCodes() []string {
	codes := make([]string, 0, len(t.products))
	for code := range t.products {
		codes = append(codes, code)
	}
	return codes
}

// OnlyStores limits the next Track to the given stores, which must be in the
// store list. The local server uses it to refresh one store.
func (t *Tracker) OnlyStores(ids ...string) error {
	known := make(map[string]bool, len(t.stores))
	for _, s := range t.stores {
		known[strings.TrimSpace(s)] = true
	}
	for _, id := range ids {
		if !known[id] {
			return fmt.Errorf("store %q is not in the store list", id)
		}
	}
	t.stores = append([]string(nil), ids...)
	return nil
}

// SetReporter sends progress and notices to r instead of stderr.
func (t *Tracker) SetReporter(r tracker.Reporter) { t.reporter = r }

// StoreCount returns the number of stores
func (t *Tracker) StoreCount() int {
	return len(t.stores)
}

// Track queries all stores and returns inventory items. Product codes are
// sent in batches (see SetBatchSize), so each store takes one request per batch.
func (t *Tracker) Track() ([]tracker.InventoryItem, error) {
	var inventory []tracker.InventoryItem
	refreshedStores := 0
	batches := t.codeBatches()

	pacer := tracker.NewPacer(t.config.RequestDelay)
	progress := tracker.Progress{Unit: "store", Total: len(t.stores)}
	defer func() { tracker.Report(t.reporter, progress) }()
stores:
	for h := 0; h < len(t.stores); h++ {
		progress.Done, progress.Current, progress.Found = h, t.stores[h], len(inventory)
		tracker.Report(t.reporter, progress)
		// Keep a store's items only once every batch for it has succeeded.
		var storeItems []tracker.InventoryItem
		for b := 0; b < len(batches); b++ {
			pacer.Wait()
			progress.Requests++
			tracker.Report(t.reporter, progress)

			client := tracker.NewHTTPClient(t.config.Timeout)
			req, err := http.NewRequest("GET", "https://www.abc.virginia.gov/webapi/inventory/mystore", nil)
			if err != nil {
				return nil, err
			}

			req.Header.Add("Content-type", "application/json")
			req.Header.Add("Accept", "application/json")
			req.Header.Add("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
			req.Header.Add("Referer", "https://www.abc.virginia.gov/")

			q := req.URL.Query()
			q.Add("storeNumbers", t.stores[h])
			q.Add("productCodes", strings.Join(batches[b], ","))
			req.URL.RawQuery = q.Encode()

			resp, err := client.Do(req)
			if err != nil {
				return nil, err
			}

			body, err := tracker.ReadLimited(resp.Body, tracker.MaxAPIResponseBytes)
			resp.Body.Close()
			if err != nil {
				return nil, err
			}

			// Handle non-200 responses
			if resp.StatusCode != 200 {
				// The checked-in store list can outlive a store. Only this exact,
				// store-specific API response confirms that it is no longer in the
				// inventory catalog. Other HTTP 400s remain refresh failures.
				if isNonexistentStore(resp.StatusCode, body, t.stores[h]) {
					tracker.Notify(t.reporter, "VA ABC confirms store %s does not exist; excluding it from this refresh", t.stores[h])
					progress.Failed++
					continue stores
				}
				t.storeRetries[h]++
				progress.Retries++
				tracker.Notify(t.reporter, "Got HTTP %d for store %s, batch %d/%d (retry %d, backoff %ds)",
					resp.StatusCode, t.stores[h], b+1, len(batches), t.storeRetries[h], t.waitTime)

				// Missing stores make this snapshot incomplete. Never publish the
				// successful subset as if it were a complete inventory refresh.
				if t.storeRetries[h] >= t.config.MaxRetries {
					return nil, fmt.Errorf("incomplete refresh: store %s failed after %d attempts (HTTP %d)",
						t.stores[h], t.storeRetries[h], resp.StatusCode)
				}

				time.Sleep(time.Duration(t.waitTime) * time.Second)
				t.waitTime = t.waitTime * 2
				if t.waitTime > 512 {
					t.waitTime = 512 // Cap backoff
				}
				b-- // Retry this batch
				continue
			}

			// Gradually reduce backoff on success
			if t.waitTime > 1 {
				t.waitTime = t.waitTime / 2
			}

			// Parse response
			var pIn payloadIn
			if err := json.Unmarshal(body, &pIn); err != nil {
				return nil, fmt.Errorf("failed to parse response for store %s: %w", t.stores[h], err)
			}
			if pIn.Products == nil {
				return nil, fmt.Errorf("missing products in response for store %s", t.stores[h])
			}
			storeItems = append(storeItems, t.convert(h, pIn)...)
		}
		refreshedStores++
		inventory = append(inventory, storeItems...)
	}
	progress.Done, progress.Current, progress.Found = len(t.stores), "", len(inventory)

	// An all-missing response could indicate an upstream catalog outage.
	// Do not replace the entire inventory with an unverified empty snapshot.
	if len(t.stores) > 0 && refreshedStores == 0 {
		return nil, fmt.Errorf("incomplete refresh: no stores returned inventory")
	}
	return inventory, nil
}

// convert turns one API response into inventory items. Every field comes
// from the VA ABC API, so records that fail validation are dropped and logged.
func (t *Tracker) convert(h int, pIn payloadIn) []tracker.InventoryItem {
	var items []tracker.InventoryItem
	for i := range pIn.Products {
		p := pIn.Products[i]
		if p.StoreInfo.Quantity <= 0 {
			continue // Skip items with no quantity
		}
		product, requested := t.products[p.ProductID]
		if !requested {
			tracker.Notify(t.reporter, "WARNING: VA ABC returned unrequested product %q for store %s; dropping it", p.ProductID, t.stores[h])
			continue
		}
		if p.StoreInfo.Quantity > tracker.MaxQuantity {
			tracker.Notify(t.reporter, "WARNING: VA ABC returned implausible quantity %d for product %s at store %s; dropping it", p.StoreInfo.Quantity, p.ProductID, t.stores[h])
			continue
		}
		if !inVirginia(p.StoreInfo.Latitude, p.StoreInfo.Longitude) {
			tracker.Notify(t.reporter, "WARNING: VA ABC returned coordinates outside Virginia (%v, %v) for store %s; dropping product %s", p.StoreInfo.Latitude, p.StoreInfo.Longitude, t.stores[h], p.ProductID)
			continue
		}

		storeID, _ := strconv.Atoi(t.stores[h])
		items = append(items, tracker.InventoryItem{
			Timestamp:   time.Now(),
			ProductName: tracker.NormalizeProductName(product.Name),
			ProductID:   p.ProductID,
			Location: tracker.Location{
				Latitude:  p.StoreInfo.Latitude,
				Longitude: p.StoreInfo.Longitude,
			},
			Quantity: p.StoreInfo.Quantity,
			StoreID:  strconv.Itoa(storeID),
			// VA ABC's own store link (the API's "url" field is "/stores/32").
			StoreURL: fmt.Sprintf("https://www.abc.virginia.gov/stores/%d", storeID),
			State:    "VA",
			County:   "",
			Size:     product.Size,
			Category: product.Category,
			Rare:     product.Rare,
			Price:    product.Price,
		})
	}
	return items
}

// codeBatches splits the product codes, sorted for repeatable requests, into
// groups of at most the batch size.
func (t *Tracker) codeBatches() [][]string {
	codes := t.ProductCodes()
	sort.Strings(codes)
	size := t.batchSize
	if size <= 0 {
		size = DefaultBatchSize
	}
	var batches [][]string
	for len(codes) > 0 {
		n := size
		if n > len(codes) {
			n = len(codes)
		}
		batches = append(batches, codes[:n])
		codes = codes[n:]
	}
	if len(batches) == 0 {
		batches = [][]string{nil} // no products: still verify each store
	}
	return batches
}

// RequestsPerStore is the number of requests each store takes.
func (t *Tracker) RequestsPerStore() int { return len(t.codeBatches()) }

// Virginia's bounding box (about 36.54–39.47°N, 75.24–83.68°W) with a small margin.
const (
	minLatitude  = 36.0
	maxLatitude  = 40.0
	minLongitude = -84.0
	maxLongitude = -75.0
)

// inVirginia reports whether API-supplied coordinates are plausibly a Virginia store,
// so a hostile response cannot place markers anywhere on the map.
func inVirginia(lat, lon float64) bool {
	return lat >= minLatitude && lat <= maxLatitude && lon >= minLongitude && lon <= maxLongitude
}

func isNonexistentStore(status int, body []byte, store string) bool {
	if status != http.StatusBadRequest {
		return false
	}
	const message = "No Store exists for store number '%s'"
	got := strings.TrimSpace(html.UnescapeString(string(body)))
	if got == fmt.Sprintf(message, store) {
		return true
	}
	// ABC can echo short numeric store IDs padded to three digits (78 as 078).
	if len(store) == 0 || len(store) >= 3 || strings.Trim(store, "0123456789") != "" {
		return false
	}
	return got == fmt.Sprintf(message, strings.Repeat("0", 3-len(store))+store)
}
