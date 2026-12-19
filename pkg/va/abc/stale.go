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

// DefaultStaleMinStores is the fewest stores a pull must check to count as
// evidence that a code is out of stock everywhere. Smaller pulls still
// record stock they find, but their zeros are ignored.
const DefaultStaleMinStores = 50

const dateLayout = "2006-01-02"

// CodeStatus is what the tracker has observed about one product code.
type CodeStatus struct {
	FirstChecked string `json:"first_checked"`           // first complete pull that requested it
	LastChecked  string `json:"last_checked"`            // most recent complete pull that requested it
	LastInStock  string `json:"last_in_stock,omitempty"` // most recent pull, of any size, where a store had it
	StoresLast   int    `json:"stores_in_stock_last"`    // stores with stock on the last pull
	// First and most recent "wide" pulls (at least the minimum number of
	// stores) that requested the code. Only wide pulls show absence.
	FirstWideChecked string `json:"first_wide_checked,omitempty"`
	LastWideChecked  string `json:"last_wide_checked,omitempty"`
}

// StatusFile is va-product-status.json.
type StatusFile struct {
	Updated string `json:"updated"`
	// StoresChecked is how many stores the last pull checked. "No stock
	// anywhere" only covers the stores in the store list.
	StoresChecked int `json:"stores_checked"`
	// WideStores is how many stores the most recent wide pull checked, and
	// MinStores the minimum a pull needed to count as wide.
	WideStores int                   `json:"wide_pull_stores,omitempty"`
	MinStores  int                   `json:"min_stores,omitempty"`
	Codes      map[string]CodeStatus `json:"codes"`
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
		for _, d := range []string{st.LastInStock, st.FirstWideChecked, st.LastWideChecked} {
			if d != "" {
				dates = append(dates, d) // optional
			}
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
// a quantity above zero. The pull counts as wide, and its zeros as evidence
// of absence, only if storesChecked >= minStores. Codes no longer in
// products are dropped. It reports whether the pull was wide.
func (s *StatusFile) Record(products []Product, requested []string, items []tracker.InventoryItem, storesChecked, minStores int, now time.Time) bool {
	today := now.Format(dateLayout)
	wide := storesChecked >= minStores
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
		if wide {
			if st.FirstWideChecked == "" {
				st.FirstWideChecked = today
			}
			st.LastWideChecked = today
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
	s.MinStores = minStores
	if wide {
		s.WideStores = storesChecked
	}
	return wide
}

// Candidate is an active product suggested for retirement.
type Candidate struct {
	Product       Product
	Status        CodeStatus
	DaysNoStock   int // span of wide pulls that found no stock anywhere
	StoresChecked int // stores checked by the most recent wide pull
}

// Reason describes why the product is a candidate.
func (c Candidate) Reason() string {
	where := "any store"
	if c.StoresChecked > 0 {
		where = fmt.Sprintf("any of the %d stores checked", c.StoresChecked)
	}
	if c.Status.LastInStock == "" {
		return fmt.Sprintf("never in stock at %s, over %d days of pulls", where, c.DaysNoStock)
	}
	return fmt.Sprintf("no stock at %s for %d days (last in stock %s)", where, c.DaysNoStock, c.Status.LastInStock)
}

// StaleCandidates returns active, non-kept products that wide pulls have
// found out of stock everywhere for at least staleDays, most days first.
//
// The span runs from the later of the last time any pull saw stock and the
// first wide pull, to the most recent wide pull. So stock seen by a small
// pull resets it, a code is never a candidate before wide pulls have covered
// staleDays, and days with only small pulls never count as proof.
func StaleCandidates(products []Product, s *StatusFile, staleDays int) []Candidate {
	var out []Candidate
	for _, p := range products {
		if p.Retired() || p.Keep {
			continue
		}
		st, ok := s.Codes[p.Code]
		if !ok || st.StoresLast > 0 || st.FirstWideChecked == "" {
			continue
		}
		since := st.FirstWideChecked
		if st.LastInStock > since { // YYYY-MM-DD compares as text
			since = st.LastInStock
		}
		from, err1 := time.Parse(dateLayout, since)
		to, err2 := time.Parse(dateLayout, st.LastWideChecked)
		if err1 != nil || err2 != nil || !to.After(from) {
			continue
		}
		if days := int(to.Sub(from).Hours() / 24); days >= staleDays {
			out = append(out, Candidate{Product: p, Status: st, DaysNoStock: days, StoresChecked: s.WideStores})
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
