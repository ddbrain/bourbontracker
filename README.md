# Cask Watch

<p align="center">
  <img src="logo.svg" alt="Cask Watch Logo" width="400"/>
</p>

[![CI](https://github.com/ddbrain/bourbontracker/actions/workflows/main.yml/badge.svg)](https://github.com/ddbrain/bourbontracker/actions/workflows/main.yml)
[![Release](https://img.shields.io/github/v/release/ddbrain/bourbontracker)](https://github.com/ddbrain/bourbontracker/releases)
[![Go Version](https://img.shields.io/github/go-mod/go-version/ddbrain/bourbontracker)](https://github.com/ddbrain/bourbontracker/blob/main/go.mod)
[![License](https://img.shields.io/github/license/ddbrain/bourbontracker)](https://github.com/ddbrain/bourbontracker/blob/main/LICENSE)

Track rare bourbon and spirits availability across multiple states' ABC stores with real-time inventory monitoring, smart caching, and interactive map visualization.

> **v2.0.0** - Now tracking **48,850+ items** across Virginia ABC and North Carolina with intelligent caching and listing type filters!

## Features

- 🗺️ **Interactive Google Maps visualization** - See spirits inventory on a color-coded map with geocoded locations
- 🌎 **Multi-state support** - Virginia ABC (390 stores) + North Carolina Wake County (15 stores)
- 🧠 **Smart caching** - Intelligent request optimization reduces API calls by 80% on scheduled runs
- 🏷️ **Listing type filters** - Filter NC products by Limited, Allocation, Listed, Barrel, Christmas
- 🔎 **Rare, category, size and price filters** - Narrow VA results to rare bottles, a whiskey category, a bottle size or a price range
- 📋 **List view** - A sortable table of the same results (product, size, price, quantity, store link); works without a Maps API key
- 📍 **Zip code search** - Show stores within 5–100 miles of a VA or NC zip code, nearest first
- 📊 **Comprehensive tracking** - 48,850+ items including rare allocations (Pappy, Blanton's, Buffalo Trace, etc.)
- ⚡ **Optimized performance** - Conservative rate limiting prevents 429 errors
- 🔒 **Secure** - API keys stored in gitignored config files
- 🐳 **Containerized** - Docker image with multi-arch support (amd64/arm64)
- 🔧 **Modular architecture** - Easy to add new states/counties

## Visualization Options

### Option 1: Google Maps (Simple, Recommended)

Interactive map showing spirits locations and quantities. Perfect for local use or simple deployments.

**Quick Start:**
```bash
# Copy config template and add your Google Maps API key
cp config.example.js config.js
# Edit config.js and add your API key

# Build the tracker
go build -o tracker ./cmd/tracker

# Run tracker to generate inventory data (Virginia ABC only)
./tracker

# Run with Wake County NC included
./tracker -va -wake

# Start the local server (serves the map and store pages; Ctrl+C to stop)
go run ./cmd/server

# Open http://localhost:8000 in your browser
```

**Products page:** the **Products** link on the map (or http://localhost:8000/products.html) shows everything in `products.json`, with search and filters for status, rare, category and size. With the local server you can tick **Rare** or **Keep**, **Retire** or **Restore** a bottle (nothing is deleted; retired bottles are skipped on pulls), and **Add a bottle** from the newest price list in `price-lists/` (bottles matching `rare-names.txt` are flagged rare automatically). Each change is saved to `products.json` right away, keeping the previous version as `products.json.bak`; the map and report pick it up on the next reload. `products.json` is tracked in git, so commit changes you want to keep.

**Store pages:** click **Store page** in a map popup, or a store number in the list view, to see everything that store has in stock: search, rare only, sort by price or quantity, plus links to VA ABC's own store page and directions. **Refresh this store now** asks VA ABC for just that store (about one request per 200 products, `-va-delay` apart; 3 for a ~500-product list, 10 for all whiskey) and saves the result into `inventory-va.json`, so the map shows it too. While it runs, an overlay shows a progress bar ("Sending request 4 of 10 to VA ABC"), elapsed time and an estimate of time left, then the result. One refresh runs at a time, and each store can be refreshed once a minute (`-cooldown`). Wake County stores show their saved inventory only.

The server only listens on this computer (`-addr` must be a loopback address), serves just the page files (never `.git`, `subscriptions.json` or price lists), and tells the browser not to reuse old copies, so a plain reload always shows new code. Refresh requests are accepted only from the page itself. `python3 -m http.server 8000` still works for the map, without live refresh.

**Filters and list view:** the rare, category, size and price filters use VA data only (Wake County items have no price, category, size or rare flag), so they're hidden when North Carolina is selected. The **List** button shows the filtered results as a table, sortable by product, price, quantity, store number or distance. With no Maps API key in `config.js`, or if Google Maps fails to load, the page opens in the list view.

**Zip code search:** zip codes are looked up in `zip-centroids.json`, served with the page, so they're never sent anywhere. It holds the US Census Bureau's zip code area (ZCTA) centroids for VA, NC and nearby areas; distances are straight-line from the zip area's center. To rebuild it, download the Census ZCTA Gazetteer file, unzip it, and run `python3 -I scripts/build-zip-centroids.py 2024_Gaz_zcta_national.txt > zip-centroids.json`.

See [MAP_USAGE.md](MAP_USAGE.md) for detailed setup instructions.

**Screenshots:**

<p align="center">
  <img src="screenshots/map-overview.png" alt="Map Overview" width="800"/>
  <br/>
  <em>Interactive Google Maps view showing spirits inventory across Virginia ABC stores</em>
</p>

<p align="center">
  <img src="screenshots/product-filter.png" alt="Product Filter" width="800"/>
  <br/>
  <em>Product filter dropdown with multi-select capability</em>
</p>

<p align="center">
  <img src="screenshots/store-detail.png" alt="Store Detail" width="600"/>
  <br/>
  <em>Store marker showing product details and quantities</em>
</p>

### Option 2: Elasticsearch + Kibana (Advanced)

Full ELK stack deployment for historical data, time-series analysis, and alerting. Ideal for production Kubernetes environments.

The app outputs inventory data in JSON format which is picked up by Filebeat and shipped to an Elasticsearch cluster. End-to-end Kubernetes manifests are included in the `k8s/` directory.

See Architecture section below for details.

---

Inspired by https://github.com/misfitlabs/pappytracker

# VA Product List (`products.json`)
An array of products. Only `code` (VA ABC's 6-digit product code) and `name` are required:
```json
[
  {"code": "018006", "name": "Buffalo Trace Bourbon", "size": "750ml",
   "category": "AMERICAN WHISKEY", "price": 28.99, "source": "price-list-2026-Q4"},
  {"code": "020150", "name": "Pappy Van Winkle 15yr", "source": "manual", "keep": true, "rare": true},
  {"code": "021540", "name": "Stagg Jr.", "status": "retired",
   "retired_on": "2026-12-19", "retired_reason": "not in price list"}
]
```
- `status: "retired"` keeps the entry for the record but stops requesting it.
- `keep: true` marks a code you never want suggested for retirement (e.g. lottery bottles).
- `rare: true` marks a hard-to-find bottle (allocated, limited or lottery releases). You set it; price-list updates never change it. See [Rare bottles](#rare-bottles).
- `size`, `category`, `rare` and `price` are copied into inventory records as `bt.size` / `bt.category` / `bt.rare` / `bt.price`. The report and the map take these from the current `products.json` when they can read it (so a new price list or rare flag shows without a new pull), and fall back to the values saved at pull time.
- The original format, an object of code to name (`{"018006": "Buffalo Trace"}`), still works.
- Codes must be 6 digits and unique; unknown fields are rejected to catch typos.

## Updating the product list each quarter
VA ABC publishes a price list every quarter. To turn it into `products.json`:
1. Download the quarterly price list **(Excel)** from VA ABC's [Product List Downloads](https://www.abc.virginia.gov/products/products-faqs/product-downloads) page into `price-lists/`. The folder is gitignored; older files can stay.
2. Preview, then apply:
   ```bash
   go run ./cmd/va-products -dry-run   # show what would change
   go run ./cmd/va-products            # update products.json (previous version -> products.json.bak)
   ```
It uses the price list with the newest "Reported as of" date, and warns if a newer quarter has probably been published. By default it selects every whiskey heading (American, blended, Canadian, Irish, other, scotch; not moonshine) at 375ml and up. Change that with `-categories` and `-min-size`.

New bottles priced under $60 are skipped by default, unless their name matches a rule in `rare-names.txt`, so the quarterly update doesn't refill the list with everyday bottles. (`products.json` was trimmed the same way: non-rare bottles under $60 were removed, leaving about 890.) Change the floor with `-min-price`, for example `-min-price 99.99` for pricier bottles only, or `-min-price 0` to add every bottle. VA ABC sells allocated bottles (Blanton's, Weller, E.H. Taylor) at MSRP, often under $60, so mark those rare to keep them. The floor only limits what gets added: bottles already in `products.json` are never removed by `va-products`.

The merge never deletes anything or changes a code's status:
- New codes are added.
- Existing codes are refreshed with the list's name, size, category and price.
- `"source": "manual"` entries keep your values; only their blanks are filled.
- Retired codes stay retired, even if they reappear in the list.
- Codes missing from the list are kept and reported, and the stale tracker handles them.

It reads only the downloaded file; nothing is fetched.

Tracking more codes costs requests: about 1,900 whiskey codes is 10 VA requests per store per pull (200 codes each).

## Rare bottles
Flag the bottles you hunt for, by code, then report only those:
```bash
go run ./cmd/va-products -mark-rare 018416,022086,020150   # previous file -> products.json.bak
go run ./cmd/va-products -unmark-rare 018006
go run ./cmd/va-products -list-rare
./tracker -fetch=false -report -report-rare
```
Codes must already be in `products.json`; nothing is written if any code is unknown.

When `va-products` adds new codes from a price list, it flags those whose names match a rule in [`rare-names.txt`](rare-names.txt) (e.g. `Van Winkle`, `Four Roses + Limited Edition`), so next year's release is caught automatically. Matching ignores case, spaces and punctuation. Existing entries keep their flag, so a bottle you unmark stays unmarked. Use `-rare-names` for a different file. The report reads `products.json`, so a flag shows without a new pull. Rare bottles are often out of stock for months; mark them `"keep": true` too if you don't want the stale tracker to suggest retiring them.

## Stale codes
The VA ABC API answers every code it is asked about, even made-up ones, with a quantity (0 when it has none), so it can't tell you a code is retired. Instead, after every complete VA pull the tracker records in `va-product-status.json` when each code was last in stock at **any** store:
- One bottle at one store keeps a code fresh. Pulls of any size record stock they find.
- Only **wide** pulls, checking at least 50 stores (`-stale-min-stores`), count as evidence that a code is out of stock everywhere. Smaller pulls' zeros are ignored.
- A code is listed at the end of a pull once wide pulls spanning 30 days (`-stale-days`) have found no stock anywhere since it was last seen. Days with only small pulls never count.
- Pulls that fail partway are never recorded.
- "Anywhere" means the stores in your store list. Tip: pull nearby stores daily for shopping and the full list weekly for stale tracking.

Pulls never change `products.json`. To act on the list:
```bash
./tracker -review-stale        # interactive; no network requests
```
For each code, choose **r**etire (kept in the file with the date and reason, never requested again), **k**eep (`"keep": true`, never suggested again, e.g. lottery bottles), **s**kip, or **q**uit. The previous file is saved as `products.json.bak`. To undo a retirement, set `"status"` back to `""`.

# Generate List of Stores
```bash
go run ./cmd/generate-store-list   # probes VA ABC store numbers 0-499 (~500 requests); overwrites ./stores
```

# Run the Tracker

## Command Line Options
```bash
# Virginia ABC only (default)
./tracker

# Virginia ABC + Wake County NC
./tracker -va -wake

# Wake County NC only
./tracker -va=false -wake

# Custom output files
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

# Only rare bottles, a category, or a bottle size (VA)
./tracker -fetch=false -report -report-rare
./tracker -fetch=false -report -report-category scotch
./tracker -fetch=false -report -report-size 750ml

# Progress: on a terminal, a live panel shows the current store out of the
# total, a progress bar, bottles found, retries and time left. Piped or under
# cron it prints a line every 10% instead. Turn both off with:
./tracker -progress=false

# Time between request starts (default 1s for both; 100ms minimum, 10m maximum).
# A range picks a random gap before each request, e.g. 1.37s, 2.81s...
./tracker -va-delay 2s
./tracker -va-delay 1s-3s -wake -wake-delay 1s-3s

# VA ABC product codes per request (default and maximum 200).
# Each store takes one request per batch; lower it if VA ABC rejects long requests.
./tracker -va-batch-size 100

# Custom product list (for VA ABC)
./tracker -products my-products.json

# Custom store list (for VA ABC)
./tracker -stores my-stores
```

## Supported Regions

### Virginia ABC (`-va`)
- **Stores**: 390 across Virginia
- **Method**: REST API at `abc.virginia.gov`
- **Product IDs**: Numeric codes (e.g., `018006` for Buffalo Trace)
- **Products Tracked**: ~48 curated rare/allocated spirits
- **Coordinates**: Yes (latitude/longitude for each store)

### Wake County NC (`-wake`)
- **Stores**: 15 across Wake County
- **Method**: HTML parsing via web scraping at `wakeabc.com`
- **Product Search**: NC Codes from state warehouse (e.g., `18006` for Buffalo Trace)
- **Products Tracked**: All 3,167 products from NC ABC warehouse catalog
- **Listing Types**: Limited, Allocation, Listed, Barrel, Christmas
- **Coordinates**: Yes (geocoded latitude/longitude for all 15 stores)
- **Smart Caching**:
  - "Listed" products: Update every 24 hours
  - Limited/Allocation/Barrel/Christmas: Update hourly
  - Result: 80% reduction in API requests on scheduled runs

### Performance Stats
- **Total Items**: 48,850+ tracked across both states
- **Fresh Deployment**: ~36 minutes (full scan of all products)
- **Scheduled Runs**: ~3-5 minutes (with smart caching)
- **Rate Limiting**: 3 searches in flight sharing one pacer; 1s between request starts by default, fixed or a random range (`-wake-delay`)

See [ARCHITECTURE.md](ARCHITECTURE.md) for details on adding new states/counties.

## Run using Docker (optional)
No prebuilt images are published; build one locally from the Dockerfile.
```bash
docker build -t bourbontracker .

# Run and save inventory-va.json to ./out
mkdir -p out
docker run --rm --user "$(id -u):$(id -g)" -v "$(pwd)/out:/app/out" bourbontracker

# Add tracker flags after the image name, e.g. VA + Wake County
docker run --rm --user "$(id -u):$(id -g)" -v "$(pwd)/out:/app/out" bourbontracker -va -wake
```

**Note:** The container runs as a non-root user and writes `inventory-va.json` and `inventory-nc.json` to `/app/out`. Mounting `./out` there keeps them on your host for the Google Maps visualization (and reuses `inventory-nc.json` as the Wake County cache on the next run). `--user` lets the container write to a directory owned by your host account.
# Architecture in Kubernetes
 <img src="bourbontracker.png">
