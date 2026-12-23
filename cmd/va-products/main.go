// Command va-products updates products.json from Virginia ABC's quarterly
// price list. It reads a downloaded .xlsx file and makes no network requests.
//
//	go run ./cmd/va-products            # newest list in price-lists/
//	go run ./cmd/va-products -dry-run   # show the changes only
//	go run ./cmd/va-products -mark-rare 016850,018416   # flag bottles as rare
//	go run ./cmd/va-products -list-rare
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/ddbrain/bourbontracker/pkg/va/abc"
	"github.com/ddbrain/bourbontracker/pkg/va/pricelist"
)

// defaultMinPrice keeps the quarterly update from adding everyday bottles:
// new bottles under $60 are skipped unless a rare-names rule matches.
// products.json was trimmed the same way (non-rare bottles under $60 removed).
const defaultMinPrice = 60

const downloadsPage = "https://www.abc.virginia.gov/products/products-faqs/product-downloads"

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr, time.Now()); err != nil {
		fmt.Fprintln(os.Stderr, "va-products:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer, now time.Time) error {
	flags := flag.NewFlagSet("va-products", flag.ContinueOnError)
	flags.SetOutput(stderr)
	dir := flags.String("price-lists", "price-lists", "Folder of downloaded VA ABC price lists (.xlsx); the newest report date is used")
	file := flags.String("price-list", "", "Use this price list file instead of the newest in -price-lists")
	productsFile := flags.String("products", "products.json", "products.json to update (created if missing)")
	categories := flags.String("categories", strings.Join(pricelist.DefaultCategories, ","), "Comma-separated price-list headings to include")
	minSize := flags.String("min-size", pricelist.DefaultMinSize, "Smallest bottle to include, e.g. 375ml or 1L")
	minPrice := flags.Float64("min-price", defaultMinPrice, "Skip new bottles priced below this unless the -rare-names rules match; 0 = no limit. Existing products are kept")
	dryRun := flags.Bool("dry-run", false, "Show the changes without writing products.json")
	verbose := flags.Bool("v", false, "List every added and renamed product")
	markRare := flags.String("mark-rare", "", "Comma-separated product codes to flag as rare (edits -products only; no price list needed)")
	unmarkRare := flags.String("unmark-rare", "", "Comma-separated product codes to clear the rare flag from")
	listRare := flags.Bool("list-rare", false, "List the products flagged as rare and exit")
	rareNames := flags.String("rare-names", pricelist.DefaultRareNamesFile, "Name rules: newly added products whose names match are flagged rare (missing file = none)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	if *listRare {
		return listRareProducts(stdout, *productsFile)
	}
	if *markRare != "" || *unmarkRare != "" {
		return setRare(stdout, *productsFile, *markRare, *unmarkRare, *dryRun)
	}
	minML, err := pricelist.ParseSize(*minSize)
	if err != nil {
		return err
	}
	if !(*minPrice >= 0 && *minPrice <= pricelist.MaxPrice) {
		return fmt.Errorf("-min-price must be between 0 and %d", pricelist.MaxPrice)
	}
	opts := pricelist.Options{MinML: minML, MinPrice: *minPrice}
	for _, c := range strings.Split(*categories, ",") {
		if c = strings.TrimSpace(c); c != "" {
			opts.Categories = append(opts.Categories, c)
		}
	}
	if len(opts.Categories) == 0 {
		return errors.New("-categories is empty")
	}
	if opts.Rare, err = pricelist.LoadRareRules(*rareNames); err != nil {
		return err
	}

	// Pick the price list.
	var pl *pricelist.PriceList
	if *file != "" {
		if pl, err = pricelist.Parse(*file); err != nil {
			return err
		}
	} else {
		var warnings []string
		pl, warnings, err = pricelist.Newest(*dir)
		for _, w := range warnings {
			fmt.Fprintln(stderr, "WARNING: skipping unreadable file:", w)
		}
		if err != nil {
			return fmt.Errorf("%w\nDownload the quarterly price list (Excel) from %s into %s/", err, downloadsPage, *dir)
		}
	}
	fmt.Fprintf(stdout, "Using %s\n  Reported %s (%s): %d products\n", pl.Path, pl.ReportDate.Format("2006-01-02"), pl.Quarter(), len(pl.Items))
	if pl.Skipped > 0 {
		fmt.Fprintf(stdout, "  Skipped %d invalid or duplicate rows\n", pl.Skipped)
	}
	if pl.Superseded(now) {
		cur := &pricelist.PriceList{ReportDate: now}
		fmt.Fprintf(stderr, "WARNING: this is the %s list but it is now %s; a newer list is probably available at %s\n", pl.Quarter(), cur.Quarter(), downloadsPage)
	}
	selected := pricelist.Select(pl, opts)
	fmt.Fprintf(stdout, "Selecting %s at %s and up", strings.Join(opts.Categories, ", "), *minSize)
	if opts.MinPrice > 0 {
		noLimit := opts
		noLimit.MinPrice = 0
		skipped := len(pricelist.Select(pl, noLimit)) - len(selected)
		fmt.Fprintf(stdout, ", priced $%.2f and up or rare by name: %d products (%d cheaper skipped)\n", opts.MinPrice, len(selected), skipped)
	} else {
		fmt.Fprintf(stdout, ": %d products\n", len(selected))
	}

	// Load the current products (either format).
	original, err := os.ReadFile(*productsFile)
	var existing []abc.Product
	switch {
	case errors.Is(err, fs.ErrNotExist):
		fmt.Fprintf(stdout, "%s does not exist yet; creating it\n", *productsFile)
	case err != nil:
		return err
	default:
		if existing, err = abc.ParseProducts(original); err != nil {
			return fmt.Errorf("%s: %w", *productsFile, err)
		}
	}

	merged, ch := pricelist.Merge(existing, pl, opts)
	printChanges(stdout, *productsFile, ch, *verbose)

	active, retired := 0, 0
	for _, p := range merged {
		if p.Retired() {
			retired++
		} else {
			active++
		}
	}
	batches := (active + abc.DefaultBatchSize - 1) / abc.DefaultBatchSize
	fmt.Fprintf(stdout, "\nResult: %d products (%d active, %d retired): %d VA requests per store per pull at the default batch size.\n", len(merged), active, retired, batches)

	if *dryRun {
		fmt.Fprintf(stdout, "Dry run: %s not changed.\n", *productsFile)
		return nil
	}
	return save(stdout, *productsFile, original, merged)
}

// save writes products to path, keeping the previous contents as path.bak.
// It writes nothing when the result is identical to original.
func save(stdout io.Writer, path string, original []byte, products []abc.Product) error {
	tmp, err := os.CreateTemp("", "va-products-*.json")
	if err != nil {
		return err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	if err := abc.SaveProducts(tmp.Name(), products); err != nil {
		return err
	}
	updated, err := os.ReadFile(tmp.Name())
	if err != nil {
		return err
	}
	if bytes.Equal(updated, original) {
		fmt.Fprintf(stdout, "No changes: %s is already up to date.\n", path)
		return nil
	}
	if original != nil {
		backup := path + ".bak"
		if err := os.WriteFile(backup, original, 0o644); err != nil {
			return fmt.Errorf("writing backup %s: %w", backup, err)
		}
		defer fmt.Fprintf(stdout, "Previous version saved as %s.\n", backup)
	}
	if err := abc.SaveProducts(path, products); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Saved %s.\n", path)
	return nil
}

func printChanges(w io.Writer, productsFile string, ch pricelist.Changes, verbose bool) {
	const shown = 10
	list := func(n int, each func(i int)) {
		for i := 0; i < n; i++ {
			if i == shown && !verbose {
				fmt.Fprintf(w, "      ...and %d more (-v lists all)\n", n-shown)
				return
			}
			each(i)
		}
	}
	fmt.Fprintf(w, "\nChanges to %s:\n", productsFile)

	byCat := map[string]int{}
	for _, p := range ch.Added {
		byCat[p.Category]++
	}
	var cats []string
	for c, n := range byCat {
		cats = append(cats, fmt.Sprintf("%s %d", c, n))
	}
	sort.Strings(cats)
	fmt.Fprintf(w, "  Added:     %d", len(ch.Added))
	if len(cats) > 0 {
		fmt.Fprintf(w, " (%s)", strings.Join(cats, ", "))
	}
	fmt.Fprintln(w)
	if verbose {
		list(len(ch.Added), func(i int) {
			p := ch.Added[i]
			fmt.Fprintf(w, "      %s  %s (%s)\n", p.Code, p.Name, p.Size)
		})
	}
	fmt.Fprintf(w, "  Refreshed: %d existing entries (name, size, category, price)\n", ch.Refreshed)
	if len(ch.Renamed) > 0 {
		fmt.Fprintf(w, "  Renamed:   %d\n", len(ch.Renamed))
		list(len(ch.Renamed), func(i int) {
			r := ch.Renamed[i]
			fmt.Fprintf(w, "      %s  %s -> %s\n", r.Code, r.From, r.To)
		})
	}
	section := func(title string, ps []abc.Product) {
		if len(ps) == 0 {
			return
		}
		fmt.Fprintf(w, "  %s: %d\n", title, len(ps))
		list(len(ps), func(i int) { fmt.Fprintf(w, "      %s  %s\n", ps[i].Code, ps[i].Name) })
	}
	section("Not in this price list (kept; the stale tracker flags them if they stay out of stock)", ch.NotListed)
	section("Dropped from the price list since the last update (kept)", ch.Dropped)
	section(`Retired but back in the price list (still retired; set "status" to "" to track again)`, ch.Returned)
	if len(ch.NewRare) > 0 {
		fmt.Fprintf(w, "  Added and flagged rare by name rules: %d\n", len(ch.NewRare))
		list(len(ch.NewRare), func(i int) {
			p := ch.NewRare[i]
			fmt.Fprintf(w, "      %s  %s (%s)\n", p.Code, p.Name, p.Size)
		})
	}
}

// splitCodes parses a comma-separated list of product codes.
func splitCodes(list string) []string {
	var codes []string
	for _, c := range strings.Split(list, ",") {
		if c = strings.TrimSpace(c); c != "" {
			codes = append(codes, c)
		}
	}
	return codes
}

// setRare sets or clears the rare flag on existing products. Every code must
// already be in the file; nothing is written if any is unknown.
func setRare(stdout io.Writer, path, mark, unmark string, dryRun bool) error {
	original, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	products, err := abc.ParseProducts(original)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	index := make(map[string]int, len(products))
	for i, p := range products {
		index[p.Code] = i
	}
	want := map[string]bool{}
	for _, c := range splitCodes(mark) {
		want[c] = true
	}
	for _, c := range splitCodes(unmark) {
		if want[c] {
			return fmt.Errorf("code %s is in both -mark-rare and -unmark-rare", c)
		}
		want[c] = false
	}
	var unknown []string
	for c := range want {
		if _, ok := index[c]; !ok {
			unknown = append(unknown, c)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return fmt.Errorf("not in %s (run va-products first to add them): %s", path, strings.Join(unknown, ", "))
	}
	codes := make([]string, 0, len(want))
	for c := range want {
		codes = append(codes, c)
	}
	sort.Strings(codes)
	for _, c := range codes {
		p := &products[index[c]]
		switch {
		case p.Rare == want[c]:
			fmt.Fprintf(stdout, "  unchanged  %s  %s\n", p.Code, describe(*p))
		case want[c]:
			fmt.Fprintf(stdout, "  rare       %s  %s\n", p.Code, describe(*p))
		default:
			fmt.Fprintf(stdout, "  not rare   %s  %s\n", p.Code, describe(*p))
		}
		p.Rare = want[c]
	}
	if dryRun {
		fmt.Fprintf(stdout, "Dry run: %s not changed.\n", path)
		return nil
	}
	return save(stdout, path, original, products)
}

func listRareProducts(stdout io.Writer, path string) error {
	products, err := abc.LoadProducts(path)
	if err != nil {
		return err
	}
	n := 0
	for _, p := range products {
		if !p.Rare {
			continue
		}
		n++
		status := ""
		if p.Retired() {
			status = "  (retired)"
		}
		fmt.Fprintf(stdout, "  %s  %s%s\n", p.Code, describe(p), status)
	}
	fmt.Fprintf(stdout, "%d of %d products in %s are rare.\n", n, len(products), path)
	return nil
}

func describe(p abc.Product) string {
	if p.Size == "" {
		return p.Name
	}
	return p.Name + " (" + p.Size + ")"
}
