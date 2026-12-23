# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

**Cask Watch** is a multi-state spirits inventory tracker that monitors rare bourbon availability across ABC stores. It features:
- Go-based tracker querying multiple state/county APIs (Virginia ABC + Wake County NC)
- JSON output consumed by an interactive Google Maps visualization
- Run locally only (see "Local-Only Operation" below); optional local Docker build

## Local-Only Operation

This fork runs the tracker and map **locally only**. Nothing is deployed or published:
- The `Deploy to Cloudflare Pages`, `Refresh Inventory` and `Release` workflows are disabled in GitHub and must not be enabled or triggered.
- CI (`.github/workflows/main.yml`) only runs tests; it builds and publishes no Docker images.
- Do not run the tracker in CI or trigger workflows that contact VA ABC or Wake ABC. Each local run makes ~381 VA ABC requests, so run it deliberately.
- The local server's "Refresh this store now" button contacts VA ABC for one store; never call that endpoint from tests or scripts (tests stub `http.DefaultTransport`).

## Build & Run Commands

### Local Development

```bash
# Build the tracker
go build -o tracker ./cmd/tracker

# Run Virginia ABC only (default)
./tracker

# Run both Virginia + Wake County
./tracker -va -wake

# Run Wake County only
./tracker -va=false -wake

# Custom output locations
./tracker -output-va my-va.json -output-nc my-nc.json

# Print a text report after the run (no map needed)
./tracker -report

# Turn fetching off: no network requests, files left unchanged.
# Summarizes the existing files (and how old they are)...
./tracker -fetch=false
# ...or prints the full report from them
./tracker -fetch=false -report

# Filter the report by product name/ID, or by NC listing type
./tracker -fetch=false -report -report-product blanton
./tracker -fetch=false -report -report-listing Allocation

# Rare bottles only, by category, or by bottle size (VA)
./tracker -fetch=false -report -report-rare
./tracker -fetch=false -report -report-category scotch -report-size 750ml

# Live progress panel on a terminal (line every 10% when piped); turn off with
./tracker -progress=false

# Override request delays (default 1s): fixed, or a random range per request
./tracker -va-delay 2s
./tracker -va-delay 1s-3s -wake -wake-delay 1s-3s

# VA ABC product codes per request (default and maximum 200).
# Each store takes one request per batch; lower it if VA ABC rejects long requests.
./tracker -va-batch-size 100

# Custom product/store lists (VA ABC only)
./tracker -products custom-products.json -stores custom-stores
```

### Docker

Optional; no images are published, so build locally:
```bash
docker build -t bourbontracker .

# Run (as non-root) and save inventory files to ./out
mkdir -p out
docker run --rm --user "$(id -u):$(id -g)" -v "$(pwd)/out:/app/out" bourbontracker

# With custom flags
docker run --rm --user "$(id -u):$(id -g)" -v "$(pwd)/out:/app/out" bourbontracker -va -wake
```

### Web Visualization

```bash
# Serve the map and store pages locally (after running tracker)
go run ./cmd/server                 # -va-delay 1s-3s, -cooldown 2m, -addr 127.0.0.1:8001

# Open http://localhost:8000 in browser
```

`cmd/server` (stdlib only) serves an allowlist of page files (`pageFiles` plus root svg/png/ico) with `Cache-Control: no-cache`, and refreshes one VA store on `POST /api/va/stores/{id}/refresh` (progress for the page's overlay at `GET /api/refresh/progress`) (each click contacts VA ABC: one request per product batch). Keep its protections: files opened with `os.OpenInRoot` (no symlinks out of `-dir`), loopback-only `-addr`, loopback `Host` check (DNS rebinding), POSTs need the page's own `Origin` and `Content-Type: application/json` (CSRF), one refresh at a time, per-store cooldown, failed refreshes leave `inventory-va.json` unchanged (`tracker.SaveInventory` is atomic). `python3 -m http.server` still works for the map but has no refresh.

The products page (`products.html` + `products.js`) edits products.json through `cmd/server/products.go`: `GET /api/products`, `PATCH /api/products/{code}` (rare/keep/retired only; never delete), `GET /api/pricelist?q=`, `POST /api/products` (adds from the newest price list; rare-names rules apply). Edits are serialized, saved with `SaveProducts`, and keep `products.json.bak`. Request bodies are strict, size-capped JSON.

### CI

CI runs the Go tests (`go test -race ./...`) and the UI tests (`node --test 'test/**/*.test.cjs'`) on pushes and PRs to `main`. Check results with:

```bash
gh run list --repo ddbrain/bourbontracker --workflow CI --limit 5
```

## Architecture

### Tracker System (Go)

**Modular Plugin Architecture**: Each state/county implements a common `tracker.Tracker` interface:

```go
type Tracker interface {
    Name() string                          // e.g., "VA ABC", "NC Wake County"
    Track() ([]InventoryItem, error)       // Query inventory
    ProductCodes() []string                // Product IDs to search
    StoreCount() int                       // Number of locations
}
```

**Key Design Principles**:
- **Error Isolation**: One tracker failure doesn't stop others
- **Different APIs per Region**: VA uses REST API, Wake County uses HTML scraping
- **Unified Output**: All trackers write to common `inventory.json` format
- **Rate Limiting**: Built-in delays and exponential backoff to respect APIs

**File Structure**:
```
pkg/
├── tracker/tracker.go          # Common interface + InventoryItem struct
├── tracker/progress.go         # Progress/Reporter: trackers report progress and notices
├── report/report.go            # Text report for -report (grouped by product name + size)
├── va/abc/tracker.go           # VA ABC REST API implementation
└── nc/wake/tracker.go          # Wake County HTML scraping implementation
```

**Critical Implementation Details**:

1. **Product Name Normalization** (`pkg/tracker/tracker.go:NormalizeProductName()`):
   - Standardizes product names across different sources
   - Handles variations like "Blantons" → "Blanton's"
   - Normalizes year suffixes and bottle sizes
   - Essential for consistent filtering in the UI

2. **VA ABC Tracker** (`pkg/va/abc/tracker.go`):
   - Uses numeric product codes (e.g., `018006` for Buffalo Trace) from `products.json`, loaded and validated by `pkg/va/abc/products.go` (array of `Product`, or the legacy code-to-name object); `status: "retired"` codes are never requested; `rare: true` flags hard-to-find bottles (set by hand, `go run ./cmd/va-products -mark-rare`, or for newly added codes only, the name rules in `rare-names.txt`) and is copied into items as `bt.rare`; the report and the map (`loadProductCatalog()` in `app.js`) read the current products.json for price/rare/size/category, falling back to the values saved in each item
   - `products.json` is generated each quarter by `go run ./cmd/va-products` from VA ABC's downloaded price list in `price-lists/` (gitignored). `pkg/va/pricelist` is a stdlib-only, size-capped `.xlsx` reader (treat the file as untrusted) plus merge rules: never delete or change status, keep `source: manual` values; `-min-price` (default 60, `defaultMinPrice`) skips new items priced below it unless a rare name rule matches (existing entries are never removed)
   - Stale tracking (`pkg/va/abc/stale.go`): the API echoes unknown codes with quantity 0, so it can't detect retired codes. After each complete pull `va-product-status.json` records last-in-stock per code (any store, any pull size counts); only pulls of >= `-stale-min-stores` (default 50) stores count as evidence of absence, and the stale span is measured between those wide pulls; `-review-stale` (TTY only, no network) lets the user retire or keep candidates. Pulls must never edit `products.json` or prompt.
   - Queries API: `https://www.abc.virginia.gov/webapi/inventory/mystore`
   - Product codes sent in sorted batches of up to 200 per request (`-va-batch-size`); a store counts only when all its batches succeed
   - 1s between request starts by default (`-va-delay`, fixed `2s` or random range `1s-3s`; `tracker.Delay` / `tracker.Pacer`), exponential backoff on errors
   - Skips stores after 5 consecutive failures
   - Returns coordinates from API

3. **Wake County Tracker** (`pkg/nc/wake/tracker.go`):
   - Uses product names (not codes) for search
   - POST requests to `https://wakeabc.com/search-results`
   - Parses HTML with goquery: `<div class="wake-product">`
   - Coordinates must be manually geocoded (see `pkg/nc/wake/geocoding.go`)
   - Product IDs prefixed with `wake-` to avoid conflicts

4. **CLI progress** (`cmd/tracker/dashboard.go`): trackers send progress and notices to a `tracker.Reporter` (`SetReporter`) instead of printing. On a terminal the dashboard redraws a fixed panel in place with stdlib ANSI sequences (no TUI dependency); otherwise `lineReporter` prints every 10%. Text shown in the panel must be sanitized (notices can echo upstream data).

### Frontend (JavaScript/HTML)

**Structure**: `index.html` holds the markup and CSS; map logic lives in `app.js`, helpers shared with the store page in `common.js` (loaded first). `products.html` + `products.js` the products page, `store.html` + `store.js` the store page (`store.html?state=VA&id=32`), with a stricter CSP (same-origin scripts and connections only). The page's Content-Security-Policy (a `<meta>` tag in `index.html`) forbids inline scripts and `on*=` event handler attributes, so never add either: attach handlers in `startApp()` in `app.js`. `_headers` sets the remaining security headers on Cloudflare Pages.

**Key Features**:
- **IP Geolocation**: Auto-selects closest region using ipapi.co
- **Region Filtering**: VA vs NC-Wake County
- **Product Filtering**: Multi-select dropdown with normalized names
- **Detail Filters** (VA only, hidden for NC): rare only, category and size (menus built from loaded inventory by `populateDetailSelectors()`; sizes sorted by ml), min/max price; `matchesDetailFilters()` applies to both markers and the product list
- **List View**: `setView()` toggles map/list (remembered in localStorage); `renderList()` draws at most 1,000 rows, all values as text. With no API key or a Maps load/auth failure, `useListOnly()` loads inventory into the list
- **Zip Search**: `filterByLocation()` looks zips up in `zip-centroids.json` (Census ZCTA centroids, built by `scripts/build-zip-centroids.py`; validated on load) so zips never leave the browser; radius filter + distance sort/column
- **Store Grouping**: Multiple products at same location collapsed into one marker
- **Color Coding**: Green (>10 items), Orange (6-10), Red (1-5)

**API Key Handling**:
- The Google Maps JavaScript API key is public by design (the browser must send it to Google); protect it with HTTP referrer and API restrictions in Google Cloud Console, not by hiding it
- Deployment writes the key into `<meta name="google-maps-api-key">` in `index.html` and removes the local-only `config.js` tag (`.github/workflows/deploy-cloudflare.yml`, "Prepare deployment" step)
- Local development defines `GOOGLE_MAPS_API_KEY` in the gitignored `config.js`; `getMapsApiKey()` in `app.js` reads the meta tag first, then `config.js`
- Mailgun, Cloudflare and subscriptions tokens are server-side secrets and must never reach the frontend

**Important Functions**:
- `setDefaultRegionByLocation()`: Haversine distance calculation to nearest region
- `applyFilters()`: Combined region + product filtering logic
- `NormalizeProductName()`: Must match Go implementation for consistency

### Deployment Pipeline (disabled)

Inherited from upstream and **disabled** in this fork (local-only operation). `deploy-cloudflare.yml`, `inventory-refresh.yml` and `release.yml` remain for reference only; no deployment secrets are configured. Do not enable them.

## Adding a New State/County Tracker

1. **Create tracker package**:
```bash
mkdir -p pkg/<state>/<county>
```

2. **Implement interface** in `pkg/<state>/<county>/tracker.go`:
```go
package yourtracker

import "github.com/ddbrain/bourbontracker/pkg/tracker"

type Tracker struct {
    config tracker.Config
}

func New() (*Tracker, error) { ... }
func (t *Tracker) Name() string { return "Your Tracker" }
func (t *Tracker) Track() ([]tracker.InventoryItem, error) { ... }
func (t *Tracker) ProductCodes() []string { ... }
func (t *Tracker) StoreCount() int { ... }
```

3. **Register in `cmd/tracker/main.go`**:
```go
// Add flag
enableYourTracker = flag.Bool("yourtracker", false, "Enable your tracker")

// Add initialization
if *enableYourTracker {
    t, err := yourtracker.New()
    if err != nil {
        log.Fatalf("Failed to initialize: %v", err)
    }
    trackers = append(trackers, t)
}
```

4. **Update UI** in `index.html`:
   - Add region to `REGION_CENTERS` constant
   - Add option to `#region-select` dropdown

5. **Important**: Use `tracker.NormalizeProductName()` for all product names

## Testing

- Go: `go test -race ./...` (offline; HTTP is stubbed, no requests reach VA ABC or Wake ABC). Covers tracker parsing, untrusted-input validation, the redirect policy, text sanitization and alert emails.
- UI: `node --test 'test/**/*.test.cjs'` (Node built-ins only) exercises `app.js`, including XSS and prototype-pollution regressions, and checks `index.html` has no inline scripts.
- Both run in CI on every push and PR to `main`.

## Git Conventions

**Commit Messages**: Use conventional commits format:
- `feat:` - New features
- `fix:` - Bug fixes
- `docs:` - Documentation changes
- `ci:` - CI/CD changes

**Committer**: Use your own configured git identity (`git config user.name` / `user.email`); do not override the author or committer.

**Never commit**:
- API keys or secrets
- `config.js` (gitignored - contains Google Maps API key)
- `inventory.json` (generated output)

## Common Gotchas

1. **Cloudflare Access and static files**: Every file the page loads (`app.js`, SVGs, inventory JSON) must be copied into `deploy/` by the deploy workflow; a missing file returns Access's login page instead of the resource. Don't inline scripts to work around this: the CSP blocks them.

2. **CORS errors with inventory.json**: File must be served via HTTP server, not `file://` protocol.

3. **Product name mismatches**: UI filter won't work if Go normalization differs from frontend. Always use `NormalizeProductName()`.

4. **Wake County coordinates missing**: New stores require manual geocoding via `scripts/update-wake-geocoding.sh`.

5. **Rate limiting**: VA ABC API will return 429/503 if requests are too fast. Keep request delays at or above the defaults in `pkg/tracker/pace.go`; never go below `MinRequestDelay` (100ms).

6. **Mixed content warnings**: Always use HTTPS URLs for marker icons, not HTTP.

## Dependencies

- **Go**: 1.26
- **goquery**: HTML parsing for Wake County scraper
- **Google Maps JavaScript API**: Frontend visualization (allowed hosts in the CSP follow Google's Maps CSP guide)
- **Cloudflare Pages**: Hosting with OAuth protection
- **ipapi.co**: Free IP geolocation API

## Monitoring

Nothing is deployed, so there is nothing to monitor beyond CI results (see "CI" above).
