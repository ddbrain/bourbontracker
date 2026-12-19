package abc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"time"

	"github.com/ddbrain/bourbontracker/pkg/tracker"
)

// Product status values.
const (
	StatusActive  = ""        // tracked on every pull
	StatusRetired = "retired" // kept for the record, never requested
)

// Product is one entry in products.json.
//
// The file is a JSON array of these. The original format, an object mapping
// code to name ({"018006": "Buffalo Trace"}), is still accepted on load.
type Product struct {
	Code     string  `json:"code"`               // VA ABC 6-digit product code
	Name     string  `json:"name"`               // display name
	Size     string  `json:"size,omitempty"`     // e.g. "750ml", "1.75L"
	Category string  `json:"category,omitempty"` // VA ABC price-list section, e.g. "AMERICAN WHISKEY"
	Price    float64 `json:"price,omitempty"`    // regular shelf price in dollars
	// Source records where the entry came from: a price list such as
	// "price-list-2026-Q4", or "manual" for bottles added by hand.
	Source string `json:"source,omitempty"`
	Status string `json:"status,omitempty"` // StatusActive or StatusRetired
	// Keep marks a code you never want suggested for retirement, such as a
	// lottery bottle that is out of stock most of the year.
	Keep bool `json:"keep,omitempty"`
	// Rare marks a hard-to-find bottle (allocated, limited or lottery
	// releases). It is set by hand or with va-products -mark-rare, never by
	// the price list, and lets the report show only rare bottles.
	Rare          bool   `json:"rare,omitempty"`
	RetiredOn     string `json:"retired_on,omitempty"` // YYYY-MM-DD
	RetiredReason string `json:"retired_reason,omitempty"`
}

// Retired reports whether the product is excluded from pulls.
func (p Product) Retired() bool { return p.Status == StatusRetired }

var vaCodePattern = regexp.MustCompile(`^[0-9]{6}$`)

// Limits for a products file. The file may be generated from a third-party
// price list, so it is validated like any other untrusted input.
const (
	maxProductsFileBytes = 16 << 20
	maxProducts          = 20000
	maxPrice             = 100000
)

// LoadProducts reads a products file in either format and validates it.
func LoadProducts(path string) ([]Product, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := tracker.ReadLimited(f, maxProductsFileBytes)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	products, err := ParseProducts(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return products, nil
}

// ParseProducts decodes and validates products JSON in either format.
func ParseProducts(data []byte) ([]Product, error) {
	data = bytes.TrimSpace(data)
	var products []Product
	switch {
	case bytes.HasPrefix(data, []byte("[")):
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields() // catch typos such as "staus"
		if err := dec.Decode(&products); err != nil {
			return nil, fmt.Errorf("parsing products: %w", err)
		}
	case bytes.HasPrefix(data, []byte("{")):
		var legacy map[string]string
		if err := json.Unmarshal(data, &legacy); err != nil {
			return nil, fmt.Errorf("parsing legacy code-to-name products: %w", err)
		}
		for code, name := range legacy {
			products = append(products, Product{Code: code, Name: name})
		}
		sortProducts(products)
	default:
		return nil, fmt.Errorf("products must be a JSON array or a code-to-name object")
	}
	if err := validateProducts(products); err != nil {
		return nil, err
	}
	return products, nil
}

func validateProducts(products []Product) error {
	if len(products) > maxProducts {
		return fmt.Errorf("%d products exceeds the limit of %d", len(products), maxProducts)
	}
	seen := make(map[string]bool, len(products))
	for i := range products {
		p := &products[i]
		if !vaCodePattern.MatchString(p.Code) {
			return fmt.Errorf("invalid product code %q (want 6 digits)", p.Code)
		}
		if seen[p.Code] {
			return fmt.Errorf("duplicate product code %s", p.Code)
		}
		seen[p.Code] = true
		p.Name = tracker.SanitizeText(p.Name, tracker.MaxTextRunes)
		p.Size = tracker.SanitizeText(p.Size, 20)
		p.Category = tracker.SanitizeText(p.Category, 60)
		p.Source = tracker.SanitizeText(p.Source, 60)
		p.RetiredReason = tracker.SanitizeText(p.RetiredReason, tracker.MaxTextRunes)
		if p.Name == "" {
			return fmt.Errorf("product %s has no name", p.Code)
		}
		if p.Price < 0 || p.Price > maxPrice {
			return fmt.Errorf("product %s has implausible price %v", p.Code, p.Price)
		}
		switch p.Status {
		case StatusActive, StatusRetired:
		default:
			return fmt.Errorf("product %s has unknown status %q (want %q or empty)", p.Code, p.Status, StatusRetired)
		}
		if p.RetiredOn != "" {
			if _, err := time.Parse("2006-01-02", p.RetiredOn); err != nil {
				return fmt.Errorf("product %s has invalid retired_on %q (want YYYY-MM-DD)", p.Code, p.RetiredOn)
			}
		}
	}
	return nil
}

// SaveProducts writes products as a sorted, indented JSON array. It writes a
// temporary file and renames it, so a crash never leaves a half-written file.
func SaveProducts(path string, products []Product) error {
	if err := validateProducts(products); err != nil {
		return err
	}
	sorted := append([]Product(nil), products...)
	sortProducts(sorted)
	data, err := json.MarshalIndent(sorted, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func sortProducts(products []Product) {
	sort.Slice(products, func(i, j int) bool { return products[i].Code < products[j].Code })
}
