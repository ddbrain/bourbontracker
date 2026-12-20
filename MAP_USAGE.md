# Google Maps Visualization Setup

## Overview

The tracker has been modified to output inventory data to a JSON file that can be visualized on a Google Map instead of sending to Elasticsearch/Kibana.

## Changes Made

### 1. Tracker JSON output
- Now collects all inventory data in memory during execution
- Outputs to `inventory-va.json` (and `inventory-nc.json` with `-wake`), formatted JSON arrays
- Still only includes items with quantity > 0
- Prints summary: "Found X items in stock across all stores"

### 2. Map page (`index.html` + `app.js`)
- Standalone HTML file with embedded Google Maps visualization
- Features:
  - Interactive map centered on Virginia
  - **Product filter dropdown** - Select specific bourbons to display on the map
  - Color-coded markers (green = high stock, orange = medium, red = low)
  - Click markers to see product details
  - Statistics dashboard showing total items, unique products, stores, and last update
  - Responsive design
  - Groups multiple products at the same store location
  - Real-time filtering with "Select All" and "Clear Filter" buttons


## How to Use

### Step 1: Get a Google Maps API Key

1. Go to https://console.cloud.google.com/
2. Create or select a project
3. Enable the "Maps JavaScript API"
4. Create an API key under "APIs & Services" → "Credentials"
5. (Optional) Restrict the API key to your domain

### Step 2: Configure API Key (Secure Method)

Copy the example config file and add your API key:

```bash
cp config.example.js config.js
```

Then edit `config.js` and replace `YOUR_API_KEY_HERE` with your actual API key:

```javascript
const GOOGLE_MAPS_API_KEY = 'YOUR_ACTUAL_API_KEY';
```

**Important:** `config.js` is in `.gitignore` and will NOT be committed to version control, keeping your API key secure.

### Step 3: Run the Tracker

**Local execution:**
```bash
go build -o tracker ./cmd/tracker
./tracker
```

This will create `inventory-va.json` in the current directory (`inventory-nc.json` too with `-wake`).

**Docker execution:**
```bash
docker build -t bourbontracker .
mkdir -p out
docker run --rm --user "$(id -u):$(id -g)" -v "$(pwd)/out:/app/out" bourbontracker
```

The `-v` flag mounts `./out` so `inventory-va.json` and `inventory-nc.json` are written to your host machine.

### Step 4: View the Map

The map needs to be served through a web server (browsers block loading local JSON files for security reasons).

**Local Development (Recommended):**

Start the local server in the project directory:

```bash
# Recommended: serves the map and store pages, with live store refresh
go run ./cmd/server

# Or Python 3 (map only, no live refresh)
python3 -m http.server 8000

# Or Python 2
python -m SimpleHTTPServer 8000

# Or if you have Node.js
npx http-server -p 8000
```

Then open your browser to: **http://localhost:8000/**

Opening `index.html` directly as a file (`file://`) does not work: the browser blocks loading the inventory files. Don't work around it by launching the browser with security flags such as `--allow-file-access-from-files`; use the local server above.

**For Web Hosting:**
- Upload `index.html`, `app.js`, `config.js`, the SVG logos and the inventory JSON files to the same directory on your web server
- Access via your domain (e.g., https://yourdomain.com/)

## Automated Updates

### Option 1: Cron Job (Local)

Create a cron job to run the tracker periodically:

```bash
# Run every 15 minutes
*/15 * * * * cd /path/to/bourbontracker && ./tracker
```

### Option 2: Kubernetes CronJob

If you want to keep using Kubernetes but serve the map differently:

1. Mount a persistent volume to the pod
2. Write `inventory-va.json` / `inventory-nc.json` to the volume
3. Serve the volume via a simple web server (nginx, caddy, etc.)

Example nginx configuration:
```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: nginx-config
data:
  default.conf: |
    server {
      listen 80;
      root /data;
      location / {
        autoindex on;
      }
    }
```

### Option 3: GitHub Pages (Simple Static Hosting)

> Not used by this fork, which runs locally only (Option 1). Kept for reference.

1. Create a GitHub repository
2. Push `index.html`, `app.js` and the inventory JSON files
3. Enable GitHub Pages in repository settings
4. Set up GitHub Actions to run the tracker and commit updates

## Map Features

### Product Filter
Filter the map to show only specific bourbon products:
- **Dropdown menu** displays all available products sorted by total quantity
- Each product shows format: "Product Name (X bottles at Y locations)"
- **Multi-select** - Hold Ctrl/Cmd to select multiple products
- **Select All** button - View all products at once
- **Clear Filter** button - Reset to show all inventory
- Map and statistics update in real-time when filter changes
- Only shows stores that have the selected product(s)

Example use cases:
- Find all stores with Pappy Van Winkle
- Compare availability of Buffalo Trace vs Blanton's
- Focus on high-demand allocated items only

### Marker Colors
- **Green**: Store has > 10 items in stock
- **Orange**: Store has 6-10 items in stock
- **Red**: Store has 1-5 items in stock

### Info Windows
Click any marker to see:
- Store number
- All products in stock at that location
- Quantity for each product (color-coded)
- Product ID
- Direct link to ABC website for that product/store

### Statistics Bar
Shows real-time stats:
- Total items in stock across all stores
- Number of unique products available
- Number of stores with inventory
- Timestamp of last data update

## Differences from Elasticsearch/Kibana

### Advantages
- Simpler setup (just HTML + JSON file)
- No infrastructure needed (Elasticsearch, Filebeat, Kibana)
- Can host anywhere (S3, GitHub Pages, any web server)
- Faster load times for small datasets
- Better for snapshot/current state visualization

### Limitations
- No historical data (only shows latest run)
- No search/filter capabilities
- No time-series analysis
- No alerting built-in
- Manual refresh needed (reload page)

## Re-enabling Elasticsearch (Optional)

If you want both visualizations:

1. Keep the JSON file output
2. Add back the line-by-line stdout output:

```go
if pOut.Quantity > 0 {
    // For Elasticsearch
    pOutJSON, _ := json.Marshal(pOut)
    fmt.Println(string(pOutJSON))

    // For map visualization
    allInventory = append(allInventory, item)
}
```

This way Filebeat can still collect logs while the map uses the JSON file.

## Troubleshooting

### Map shows "Loading..." forever
- Check browser console for errors
- Verify `inventory-va.json` exists in the same directory as `index.html`
- Confirm JSON file is valid (not empty, proper format)

### Map shows "Failed to load inventory data"
- **Most common cause**: Opening `index.html` directly as a file (file:// URL) instead of through a web server
  - **Solution**: Start a local web server: `python3 -m http.server 8000` and access via http://localhost:8000/
- Ensure the inventory JSON files are in the same directory as `index.html`
- Verify the tracker completed successfully
- Check browser console for CORS or fetch errors

### No markers appear on map
- Check that `inventory-va.json` has items with quantity > 0 (`./tracker -fetch=false` summarizes it)
- Look for JavaScript errors in browser console
- Verify lat/lon coordinates are valid

### Map doesn't load at all
- Verify your Google Maps API key is valid
- Check if Maps JavaScript API is enabled in Google Cloud Console
- Look for API key errors in browser console

## Next Steps

Consider adding:
- Product filtering (show only specific bourbons)
- Search functionality
- Export to CSV
- Email alerts when specific products come in stock
- Historical comparison (store previous runs)
