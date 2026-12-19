package abc

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/ddbrain/bourbontracker/pkg/tracker"
)

// The VA ABC API answers every requested code, even made-up ones, with a
// quantity (0 when it has none), so it cannot say whether a code is retired.
// The stale tracker instead records, after every complete pull, when each
// code was last in stock anywhere. Codes with no stock for long enough are
// suggested for retirement; only the user retires them (see Review).

// DefaultStaleDays is how long a code must go without stock at any store
// before it is suggested for retirement.
const DefaultStaleDays = 30

const dateLayout = "2006-01-02"

// CodeStatus is what the tracker has observed about one product code.
type CodeStatus struct {
	FirstChecked string `json:"first_checked"`           // first complete pull that requested it
	LastChecked  string `json:"last_checked"`            // most recent complete pull that requested it
	LastInStock  string `json:"last_in_stock,omitempty"` // most recent pull where any store had it
	StoresLast   int    `json:"stores_in_stock_last"`    // stores with stock on the last pull
}

// StatusFile is va-product-status.json.
type StatusFile struct {
	Updated string `json:"updated"`
	// StoresChecked is how many stores the last pull checked. "No stock
	// anywhere" only covers the stores in the store list.
	StoresChecked int                   `json:"stores_checked"`
	Codes         map[string]CodeStatus `json:"codes"`
}

// LoadStatus reads a status file. A missing file is an empty status.
func LoadStatus(path string) (*StatusFile, error) {
	s := &StatusFile{Codes: map[string]CodeStatus{}}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := tracker.ReadLimited(f, maxProductsFileBytes)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	if err := json.Unmarshal(data, s); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if s.Codes == nil {
		s.Codes = map[string]CodeStatus{}
	}
	for code, st := range s.Codes {
		if !vaCodePattern.MatchString(code) {
			return nil, fmt.Errorf("%s: invalid product code %q", path, code)
		}
		dates := []string{st.FirstChecked, st.LastChecked} // required
		if st.LastInStock != "" {
			dates = append(dates, st.LastInStock) // optional
		}
		for _, d := range dates {
			if _, err := time.Parse(dateLayout, d); err != nil {
				return nil, fmt.Errorf("%s: product %s has missing or invalid date %q", path, code, d)
			}
		}
		if st.StoresLast < 0 {
			return nil, fmt.Errorf("%s: product %s has negative store count", path, code)
		}
	}
	return s, nil
}

// SaveStatus writes the status file atomically.
func SaveStatus(path string, s *StatusFile) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Record updates the status after a complete pull of the requested codes
// across storesChecked stores. A code counts as in stock if any store had
// a quantity above zero. Codes no longer in products are dropped.
func (s *StatusFile) Record(products []Product, requested []string, items []tracker.InventoryItem, storesChecked int, now time.Time) {
	today := now.Format(dateLayout)
	stores := map[string]map[string]bool{}
	for _, it := range items {
		if it.Quantity > 0 {
			if stores[it.ProductID] == nil {
				stores[it.ProductID] = map[string]bool{}
			}
			stores[it.ProductID][it.StoreID] = true
		}
	}
	for _, code := range requested {
		st := s.Codes[code]
		if st.FirstChecked == "" {
			st.FirstChecked = today
		}
		st.LastChecked = today
		st.StoresLast = len(stores[code])
		if st.StoresLast > 0 {
			st.LastInStock = today
		}
		s.Codes[code] = st
	}
	known := make(map[string]bool, len(products))
	for _, p := range products {
		known[p.Code] = true
	}
	for code := range s.Codes {
		if !known[code] {
			delete(s.Codes, code)
		}
	}
	s.Updated = today
	s.StoresChecked = storesChecked
}

// Candidate is an active product suggested for retirement.
type Candidate struct {
	Product     Product
	Status      CodeStatus
	DaysNoStock   int // days since last in stock, or since first checked if never
	StoresChecked int // stores checked by the latest pull
}

// Reason describes why the product is a candidate.
func (c Candidate) Reason() string {
	where := "any store"
	if c.StoresChecked > 0 {
		where = fmt.Sprintf("any of the %d stores checked", c.StoresChecked)
	}
	if c.Status.LastInStock == "" {
		return fmt.Sprintf("never in stock at %s in %d days of tracking", where, c.DaysNoStock)
	}
	return fmt.Sprintf("no stock at %s for %d days (last in stock %s)", where, c.DaysNoStock, c.Status.LastInStock)
}

// StaleCandidates returns active, non-kept products with no stock anywhere
// for at least staleDays, most days first. Codes the tracker has not
// observed for staleDays yet are never candidates.
func StaleCandidates(products []Product, s *StatusFile, now time.Time, staleDays int) []Candidate {
	today, _ := time.Parse(dateLayout, now.Format(dateLayout))
	var out []Candidate
	for _, p := range products {
		if p.Retired() || p.Keep {
			continue
		}
		st, ok := s.Codes[p.Code]
		if !ok || st.StoresLast > 0 {
			continue
		}
		since := st.LastInStock
		if since == "" {
			since = st.FirstChecked
		}
		t, err := time.Parse(dateLayout, since)
		if err != nil {
			continue
		}
		if days := int(today.Sub(t).Hours() / 24); days >= staleDays {
			out = append(out, Candidate{Product: p, Status: st, DaysNoStock: days, StoresChecked: s.StoresChecked})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].DaysNoStock != out[j].DaysNoStock {
			return out[i].DaysNoStock > out[j].DaysNoStock
		}
		return out[i].Product.Code < out[j].Product.Code
	})
	return out
}
