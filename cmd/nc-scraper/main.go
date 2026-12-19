package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/ddbrain/bourbontracker/pkg/nc/wake"
	"github.com/ddbrain/bourbontracker/pkg/tracker"
)

var (
	outputFile = flag.String("output", "nc-products.json", "Output JSON file")
	listingType = flag.String("listing", "", "Filter by listing type (Limited, Allocation, Listed, Barrel, Christmas)")
	minCases   = flag.Int("min-cases", 0, "Minimum cases available to include")
)

func main() {
	flag.Parse()

	fmt.Fprintf(os.Stderr, "Fetching NC ABC warehouse stock data...\n")

	client := tracker.NewHTTPClient(2 * time.Minute)
	resp, err := client.Get("https://abc2.nc.gov/StoresBoards/Stocks")
	if err != nil {
		log.Fatalf("Failed to fetch stock page: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Fatalf("Unexpected status code: %d", resp.StatusCode)
	}

	body, err := tracker.ReadLimited(resp.Body, tracker.MaxPageResponseBytes)
	if err != nil {
		log.Fatalf("Failed to read response: %v", err)
	}

	products, err := parseStockPage(string(body))
	if err != nil {
		log.Fatalf("Failed to parse stock page: %v", err)
	}

	// Apply filters
	filtered := filterProducts(products)

	fmt.Fprintf(os.Stderr, "Found %d products (filtered from %d total)\n", len(filtered), len(products))

	// Write to JSON
	data, err := json.MarshalIndent(filtered, "", "  ")
	if err != nil {
		log.Fatalf("Failed to marshal JSON: %v", err)
	}

	if err := os.WriteFile(*outputFile, data, 0644); err != nil {
		log.Fatalf("Failed to write output file: %v", err)
	}

	fmt.Fprintf(os.Stderr, "Wrote %d products to %s\n", len(filtered), *outputFile)

	// Print summary by listing type
	typeCount := make(map[string]int)
	for _, p := range filtered {
		typeCount[p.ListingType]++
	}

	fmt.Fprintf(os.Stderr, "\nBreakdown by Listing Type:\n")
	for listType, count := range typeCount {
		fmt.Fprintf(os.Stderr, "  %s: %d\n", listType, count)
	}
}

func parseStockPage(html string) ([]wake.NCProduct, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return nil, fmt.Errorf("failed to parse HTML: %w", err)
	}

	var products []wake.NCProduct

	// Find the stock table and parse rows
	doc.Find("table tbody tr").Each(func(i int, row *goquery.Selection) {
		cols := row.Find("td")
		if cols.Length() < 7 {
			return // Skip rows without enough columns
		}

		// Extract data from columns. Every cell comes from abc2.nc.gov, so text is
		// sanitized and each row is validated before it can reach nc-products.json.
		cell := func(i int) string { return tracker.SanitizeText(cols.Eq(i).Text(), tracker.MaxTextRunes) }
		ncCode := cell(0)
		brandName := cell(1)
		listingType := cell(2)
		availableText := cell(3)
		size := cell(4)
		supplier := cell(6)

		// Parse available quantity
		available := 0
		if availableText != "" {
			available, _ = strconv.Atoi(strings.ReplaceAll(availableText, ",", ""))
		}

		// Skip empty rows
		if ncCode == "" || brandName == "" {
			return
		}

		product := wake.NCProduct{
			NCCode:      ncCode,
			BrandName:   brandName,
			ListingType: listingType,
			Size:        size,
			Available:   available,
			Supplier:    supplier,
		}

		if err := wake.ValidateProduct(product); err != nil {
			fmt.Fprintf(os.Stderr, "Skipping row %d: %v\n", i, err)
			return
		}

		products = append(products, product)
	})

	return products, nil
}

func filterProducts(products []wake.NCProduct) []wake.NCProduct {
	var filtered []wake.NCProduct

	for _, p := range products {
		// Filter by listing type if specified
		if *listingType != "" && !strings.EqualFold(p.ListingType, *listingType) {
			continue
		}

		// Filter by minimum cases
		if p.Available < *minCases {
			continue
		}

		filtered = append(filtered, p)
	}

	return filtered
}
