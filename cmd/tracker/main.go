package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"io/ioutil"
	"log"
	"os"
	"time"

	"github.com/ddbrain/bourbontracker/pkg/nc/wake"
	"github.com/ddbrain/bourbontracker/pkg/report"
	"github.com/ddbrain/bourbontracker/pkg/tracker"
	vaabc "github.com/ddbrain/bourbontracker/pkg/va/abc"
)

var (
	storesFile     = flag.String("stores", "stores", "Path to stores file (VA ABC)")
	productsFile   = flag.String("products", "products.json", "Path to products file (VA ABC)")
	ncProductsFile = flag.String("nc-products", "nc-products.json", "Path to NC products file (Wake County)")
	outputVAFile   = flag.String("output-va", "inventory-va.json", "Path to VA output JSON file")
	outputNCFile   = flag.String("output-nc", "inventory-nc.json", "Path to NC output JSON file")
	enableVA       = flag.Bool("va", true, "Enable Virginia ABC tracker")
	enableWake     = flag.Bool("wake", false, "Enable Wake County NC tracker")
	vaDelay        = delayFlag("va-delay", tracker.DefaultVADelay, "Time between VA ABC request starts: fixed, e.g. 2s, or a random range, e.g. 1s-3s (minimum 100ms)")
	vaBatchSize    = flag.Int("va-batch-size", vaabc.DefaultBatchSize, "VA ABC product codes per request (1-200); lower it if VA ABC rejects long requests")
	wakeDelay      = delayFlag("wake-delay", tracker.DefaultWakeDelay, "Time between wakeabc.com request starts: fixed, e.g. 2s, or a random range, e.g. 1s-3s (minimum 100ms)")
	showReport     = flag.Bool("report", false, "Print a text report of the inventory files (with -va=false and no -wake, makes no network requests)")
	reportProduct  = flag.String("report-product", "", "Report only products whose name or ID contains this text (case-insensitive)")
	reportListing  = flag.String("report-listing", "", "Report only this NC listing type, e.g. Allocation (excludes VA)")
	showProgress   = flag.Bool("progress", true, "Show live progress: a dashboard on a terminal, a line every 10% otherwise")
	reportRare     = flag.Bool("report-rare", false, "Report only products marked \"rare\" in the VA products file")
	reportCategory = flag.String("report-category", "", "Report only VA categories containing this text, e.g. scotch or american (case-insensitive)")
	reportSize     = flag.String("report-size", "", "Report only this bottle size, e.g. 750ml or 1.75L")
	vaStatusFile   = flag.String("va-status", "va-product-status.json", "Path to the VA stale-tracking status file (when each code was last in stock)")
	staleDays      = flag.Int("stale-days", vaabc.DefaultStaleDays, "Suggest retiring VA codes with no stock at any store for this many days")
	staleMinStores = flag.Int("stale-min-stores", vaabc.DefaultStaleMinStores, "Only pulls checking at least this many stores count as evidence a VA code is out of stock everywhere")
	reviewStale    = flag.Bool("review-stale", false, "Interactively retire or keep VA codes that look stale, then exit (no network requests)")
	fetch          = flag.Bool("fetch", true, "Request fresh inventory from VA ABC / wakeabc.com. -fetch=false makes no network requests, leaves the inventory files unchanged and summarizes them (add -report for details)")
)

type inventoryOutput struct {
	label string
	path  string
	items []tracker.InventoryItem
}

func main() {
	flag.Parse()

	if *staleDays < 1 {
		log.Fatalf("Invalid -stale-days %d: must be at least 1", *staleDays)
	}
	if *staleMinStores < 1 {
		log.Fatalf("Invalid -stale-min-stores %d: must be at least 1", *staleMinStores)
	}
	if *reviewStale {
		if !isTerminal(os.Stdin) {
			log.Fatal("-review-stale needs an interactive terminal; it asks a question for each stale code")
		}
		if err := runReview(os.Stdin, os.Stdout, time.Now()); err != nil {
			log.Fatalf("Stale review failed: %v", err)
		}
		return
	}

	if !*fetch {
		fmt.Fprintln(os.Stderr, "Fetching disabled (-fetch=false): no network requests; inventory files are left unchanged.")
		if err := showInventoryFiles(*showReport); err != nil {
			log.Fatalf("Failed to read inventory files: %v", err)
		}
		return
	}

	var vaInventory []tracker.InventoryItem
	var ncInventory []tracker.InventoryItem

	// Run VA tracker
	if *enableVA {
		va, err := vaabc.New(*storesFile, *productsFile)
		if err != nil {
			log.Fatalf("Failed to initialize VA ABC tracker: %v", err)
		}
		if err := va.SetRequestDelay(*vaDelay); err != nil {
			log.Fatalf("Invalid -va-delay: %v", err)
		}
		if err := va.SetBatchSize(*vaBatchSize); err != nil {
			log.Fatalf("Invalid -va-batch-size: %v", err)
		}

		fmt.Fprintf(os.Stderr, "Running %s tracker...\n", va.Name())
		fmt.Fprintf(os.Stderr, "  Stores: %d\n", va.StoreCount())
		fmt.Fprintf(os.Stderr, "  Products: %d", len(va.ProductCodes()))
		if n := va.RetiredCount(); n > 0 {
			fmt.Fprintf(os.Stderr, " (%d retired, skipped)", n)
		}
		fmt.Fprintln(os.Stderr)
		fmt.Fprintf(os.Stderr, "  Request delay: %s\n", describeDelay(va.RequestDelay()))
		fmt.Fprintf(os.Stderr, "  Requests: %d (%d per store)\n", va.StoreCount()*va.RequestsPerStore(), va.RequestsPerStore())

		reporter, finish := startProgress(va.Name(), describeDelay(va.RequestDelay()))
		va.SetReporter(reporter)
		startTime := time.Now()
		items, err := va.Track()
		duration := time.Since(startTime)
		finish(err)

		if err != nil {
			log.Fatalf("ERROR: %s tracker failed: %v\n", va.Name(), err)
		}

		fmt.Fprintf(os.Stderr, "  Completed in %v\n", duration)
		fmt.Fprintf(os.Stderr, "  Found %d items\n", len(items))

		vaInventory = items

		if err := writeInventory(inventoryOutput{
			label: "VA",
			path:  *outputVAFile,
			items: vaInventory,
		}); err != nil {
			log.Fatalf("Failed to write VA inventory file: %v", err)
		}

		// The inventory is already saved, so a status problem only warns.
		if err := updateStaleStatus(va.ProductCodes(), items, va.StoreCount(), time.Now()); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: stale tracking not updated: %v\n", err)
		}
	}

	// Run Wake County tracker
	if *enableWake {
		// Load existing NC inventory for caching
		existingNCInventory := loadExistingInventory(*outputNCFile)

		wakeTracker, err := wake.New(*ncProductsFile)
		if err != nil {
			log.Fatalf("Failed to initialize Wake County tracker: %v", err)
		}
		if err := wakeTracker.SetRequestDelay(*wakeDelay); err != nil {
			log.Fatalf("Invalid -wake-delay: %v", err)
		}

		// Determine which products need updating based on age and listing type
		productsToUpdate := getProductsNeedingUpdate(wakeTracker, existingNCInventory)
		wakeTracker.SetProductsToTrack(productsToUpdate)

		fmt.Fprintf(os.Stderr, "Running %s tracker...\n", wakeTracker.Name())
		fmt.Fprintf(os.Stderr, "  Stores: %d\n", wakeTracker.StoreCount())
		fmt.Fprintf(os.Stderr, "  Products: %d (updating %d)\n", len(wakeTracker.ProductCodes()), len(productsToUpdate))
		fmt.Fprintf(os.Stderr, "  Request delay: %s\n", describeDelay(wakeTracker.RequestDelay()))

		reporter, finish := startProgress(wakeTracker.Name(), describeDelay(wakeTracker.RequestDelay()))
		wakeTracker.SetReporter(reporter)
		startTime := time.Now()
		items, err := wakeTracker.Track()
		duration := time.Since(startTime)
		finish(err)

		if err != nil {
			log.Fatalf("ERROR: %s tracker failed; cached inventory unchanged: %v", wakeTracker.Name(), err)
		}
		fmt.Fprintf(os.Stderr, "  Completed in %v\n", duration)
		fmt.Fprintf(os.Stderr, "  Found %d items\n", len(items))

		// Track succeeds only when every selected product was refreshed. Include
		// successful zero-stock products when removing their previous records.
		ncInventory = mergeInventory(existingNCInventory, items, productsToUpdate)

		if err := writeInventory(inventoryOutput{
			label: "NC",
			path:  *outputNCFile,
			items: ncInventory,
		}); err != nil {
			log.Fatalf("Failed to write NC inventory file: %v", err)
		}
	}

	if !*enableVA && !*enableWake {
		if *showReport {
			if err := printReport(); err != nil {
				log.Fatalf("Failed to print report: %v", err)
			}
			return
		}
		log.Fatal("No trackers enabled. Use -va or -wake flags, or -report to read existing files.")
	}

	fmt.Fprintf(os.Stderr, "\n")
	totalItems := len(vaInventory) + len(ncInventory)
	fmt.Printf("Found %d items in stock across all trackers\n", totalItems)
	if *enableVA {
		fmt.Fprintf(os.Stderr, "  VA: %d items\n", len(vaInventory))
	}
	if *enableWake {
		fmt.Fprintf(os.Stderr, "  NC: %d items\n", len(ncInventory))
	}

	if *showReport {
		if err := printReport(); err != nil {
			log.Fatalf("Failed to print report: %v", err)
		}
	}
}

// delayFlag defines a request-delay flag that accepts "2s" or "1s-3s".
func delayFlag(name string, def time.Duration, usage string) *tracker.Delay {
	d := tracker.FixedDelay(def)
	flag.Var(&d, name, usage)
	return &d
}

// describeDelay prints a delay for the run header.
func describeDelay(d tracker.Delay) string {
	if d.Random() {
		return fmt.Sprintf("random %v to %v", d.Min, d.Max)
	}
	return d.Min.String()
}

// printReport reads the VA and NC inventory files, whether or not this run
// refreshed them, and prints a report to stdout.
func printReport() error { return showInventoryFiles(true) }

// showInventoryFiles summarizes the VA and NC inventory files and, if
// withReport is set, prints the full report. A missing file is noted and
// skipped; an unreadable or malformed one is an error.
func showInventoryFiles(withReport bool) error {
	var all []tracker.InventoryItem
	found := false
	for _, src := range []struct{ label, path string }{{"VA", *outputVAFile}, {"NC", *outputNCFile}} {
		data, err := os.ReadFile(src.path)
		if os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "%s: %s not found, skipping\n", src.label, src.path)
			continue
		}
		if err != nil {
			return fmt.Errorf("reading %s: %w", src.path, err)
		}
		var items []tracker.InventoryItem
		if err := json.Unmarshal(data, &items); err != nil {
			return fmt.Errorf("parsing %s: %w", src.path, err)
		}
		found = true
		updated := "unknown"
		if newest := report.Newest(items); !newest.IsZero() {
			updated = fmt.Sprintf("%s (%s ago)", newest.Local().Format("2006-01-02 15:04 MST"),
				time.Since(newest).Round(time.Minute))
		}
		fmt.Printf("%s data: %s, %d items, newest %s\n", src.label, src.path, len(items), updated)
		all = append(all, items...)
	}
	if !found {
		return fmt.Errorf("no inventory files found (looked for %s and %s)", *outputVAFile, *outputNCFile)
	}
	if !withReport {
		fmt.Println("Add -report for a per-product table.")
		return nil
	}
	return report.Write(os.Stdout, all, report.Options{
		Product:  *reportProduct,
		Listing:  *reportListing,
		Category: *reportCategory,
		Size:     *reportSize,
		RareOnly: *reportRare,
		Catalog:  reportCatalog(),
	})
}

// reportCatalog loads the VA products file so the report shows the current
// rare flags, sizes and categories, even for inventory pulled before they
// were set. Without a readable file, the details saved in each item are used.
func reportCatalog() map[string]report.ProductInfo {
	products, err := vaabc.LoadProducts(*productsFile)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "WARNING: %v; using the rare flags saved with the inventory\n", err)
		}
		return nil
	}
	catalog := make(map[string]report.ProductInfo, len(products))
	for _, p := range products {
		catalog[p.Code] = report.ProductInfo{Size: p.Size, Category: p.Category, Rare: p.Rare, Price: p.Price}
	}
	return catalog
}

func writeInventory(output inventoryOutput) error {
	if output.items == nil {
		output.items = []tracker.InventoryItem{}
	}
	inventoryJSON, err := json.MarshalIndent(output.items, "", "  ")
	if err != nil {
		return err
	}

	if err := ioutil.WriteFile(output.path, inventoryJSON, 0644); err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "  Written to %s\n", output.path)
	return nil
}

// loadExistingInventory loads the existing inventory file
func loadExistingInventory(filename string) []tracker.InventoryItem {
	data, err := ioutil.ReadFile(filename)
	if err != nil {
		// File doesn't exist or can't be read, return empty inventory
		fmt.Fprintf(os.Stderr, "No existing inventory found, will create fresh data\n")
		return []tracker.InventoryItem{}
	}

	var inventory []tracker.InventoryItem
	if err := json.Unmarshal(data, &inventory); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to parse existing inventory: %v\n", err)
		return []tracker.InventoryItem{}
	}

	return inventory
}

// getProductsNeedingUpdate determines which NC products need updating
func getProductsNeedingUpdate(wakeTracker *wake.Tracker, existingInventory []tracker.InventoryItem) []string {
	// Build map of product ID -> latest timestamp
	productTimestamps := make(map[string]time.Time)
	productListingTypes := make(map[string]string)

	for _, item := range existingInventory {
		// Only consider NC Wake County items
		if item.State != "NC" || item.County != "Wake" {
			continue
		}

		productID := item.ProductID
		if ts, exists := productTimestamps[productID]; !exists || item.Timestamp.After(ts) {
			productTimestamps[productID] = item.Timestamp
			productListingTypes[productID] = item.ListingType
		}
	}

	// Determine which products need updating
	var productsToUpdate []string
	now := time.Now()

	// Load NC products to get all product codes
	allProducts := wakeTracker.ProductCodes()

	for _, ncCode := range allProducts {
		timestamp, exists := productTimestamps[ncCode]
		if !exists {
			// Never tracked before, needs update
			productsToUpdate = append(productsToUpdate, ncCode)
			continue
		}

		listingType := productListingTypes[ncCode]
		age := now.Sub(timestamp)

		// "Listed" products: update every 24 hours
		// Other types (Limited, Allocation, Barrel, Christmas): update every hour
		needsUpdate := false
		if listingType == "Listed" {
			needsUpdate = age > 24*time.Hour
		} else {
			needsUpdate = age > 1*time.Hour
		}

		if needsUpdate {
			productsToUpdate = append(productsToUpdate, ncCode)
		}
	}

	return productsToUpdate
}

// mergeInventory replaces only successfully refreshed Wake products, including
// those with zero stock. Call only after the entire selected refresh succeeds.
func mergeInventory(existing, new []tracker.InventoryItem, refreshedProducts []string) []tracker.InventoryItem {
	updatedProducts := make(map[string]bool)
	for _, code := range refreshedProducts {
		updatedProducts[code] = true
	}

	// Allocate only for retained items, without summing input lengths or
	// reserving space for records that will be discarded.
	merged := make([]tracker.InventoryItem, 0)
	for _, item := range existing {
		// Skip NC items that were updated
		if item.State == "NC" && item.County == "Wake" && updatedProducts[item.ProductID] {
			continue
		}
		// Keep VA items and NC items that weren't updated
		merged = append(merged, item)
	}

	// Add all new items
	merged = append(merged, new...)

	return merged
}

// updateStaleStatus records a complete VA pull in the status file and
// lists codes that now look stale. It never changes products.json.
func updateStaleStatus(requested []string, items []tracker.InventoryItem, storesChecked int, now time.Time) error {
	products, err := vaabc.LoadProducts(*productsFile)
	if err != nil {
		return err
	}
	status, err := vaabc.LoadStatus(*vaStatusFile)
	if err != nil {
		return err
	}
	if !status.Record(products, requested, items, storesChecked, *staleMinStores, now) {
		fmt.Fprintf(os.Stderr, "Stale tracking: this pull checked %d stores (fewer than -stale-min-stores %d), so it only records stock it found; its zeros don't count toward retiring codes.\n",
			storesChecked, *staleMinStores)
	}
	if err := vaabc.SaveStatus(*vaStatusFile, status); err != nil {
		return err
	}
	cands := vaabc.StaleCandidates(products, status, *staleDays)
	if len(cands) == 0 {
		return nil
	}
	fmt.Fprintf(os.Stderr, "\n%d VA codes look retired (no stock in pulls of %d+ stores for %d+ days):\n", len(cands), *staleMinStores, *staleDays)
	const shown = 10
	for i, c := range cands {
		if i == shown {
			fmt.Fprintf(os.Stderr, "  ...and %d more\n", len(cands)-shown)
			break
		}
		fmt.Fprintf(os.Stderr, "  %s  %-40s %s\n", c.Product.Code, c.Product.Name, c.Reason())
	}
	fmt.Fprintln(os.Stderr, "Run ./tracker -review-stale to retire or keep them.")
	return nil
}

// runReview asks about each stale VA code and saves the decisions to
// products.json, keeping the previous file as products.json.bak.
func runReview(in io.Reader, out io.Writer, now time.Time) error {
	original, err := os.ReadFile(*productsFile)
	if err != nil {
		return err
	}
	products, err := vaabc.ParseProducts(original)
	if err != nil {
		return fmt.Errorf("%s: %w", *productsFile, err)
	}
	status, err := vaabc.LoadStatus(*vaStatusFile)
	if err != nil {
		return err
	}
	if len(status.Codes) == 0 {
		fmt.Fprintf(out, "No stale-tracking data yet (%s). Codes become reviewable after %d days of pulls checking %d+ stores.\n", *vaStatusFile, *staleDays, *staleMinStores)
		return nil
	}
	cands := vaabc.StaleCandidates(products, status, *staleDays)
	if len(cands) == 0 {
		fmt.Fprintf(out, "No stale VA codes: none has gone %d+ days without stock in pulls of %d+ stores (or they are marked keep).\n", *staleDays, status.MinStores)
		return nil
	}
	fmt.Fprintf(out, "%d VA codes have had no stock for %d+ days in pulls of %d+ stores (latest such pull checked %d stores).\n", len(cands), *staleDays, status.MinStores, status.WideStores)
	fmt.Fprintln(out, "\"No stock\" only covers the stores in your store list; a bottle elsewhere would not be seen.")
	fmt.Fprintln(out, "Retired codes stay in products.json but are no longer requested; set \"status\" back to \"\" to undo.")
	updated, res, err := vaabc.Review(in, out, products, cands, now)
	if err != nil {
		return err
	}
	if !res.Changed() {
		fmt.Fprintln(out, "\nNo changes made.")
		return nil
	}
	backup := *productsFile + ".bak"
	if err := os.WriteFile(backup, original, 0o644); err != nil {
		return fmt.Errorf("writing backup %s: %w", backup, err)
	}
	if err := vaabc.SaveProducts(*productsFile, updated); err != nil {
		return err
	}
	fmt.Fprintf(out, "\nRetired %d, kept %d, skipped %d. Saved %s (previous version in %s).\n",
		res.Retired, res.Kept, res.Skipped, *productsFile, backup)
	return nil
}

// isTerminal reports whether f is an interactive terminal.
func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
