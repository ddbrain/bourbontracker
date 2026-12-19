package abc

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ddbrain/bourbontracker/pkg/tracker"
)

func day(s string) time.Time {
	t, err := time.Parse(dateLayout, s)
	if err != nil {
		panic(err)
	}
	return t.Add(15 * time.Hour) // mid-afternoon, like a real pull
}

func staleFixture() []Product {
	return []Product{
		{Code: "018006", Name: "Buffalo Trace Bourbon", Size: "750ml"},
		{Code: "021540", Name: "Stagg Jr."},
		{Code: "020150", Name: "Pappy 15", Keep: true},
		{Code: "000612", Name: "Old Forester Birthday", Status: StatusRetired},
	}
}

func TestRecordTracksLastInStock(t *testing.T) {
	s := &StatusFile{Codes: map[string]CodeStatus{"999998": {FirstChecked: "2026-01-01", LastChecked: "2026-01-01"}}}
	codes := []string{"018006", "021540", "020150"}
	if !s.Record(staleFixture(), codes, []tracker.InventoryItem{
		{ProductID: "018006", StoreID: "32", Quantity: 3},
		{ProductID: "018006", StoreID: "101", Quantity: 1},
		{ProductID: "021540", StoreID: "32", Quantity: 0},
	}, 380, 50, day("2026-11-01")) {
		t.Fatal("380-store pull not counted as wide")
	}
	if s.Record(staleFixture(), codes, nil, 20, 50, day("2026-12-19")) {
		t.Fatal("20-store pull counted as wide")
	}
	if s.StoresChecked != 20 || s.WideStores != 380 || s.MinStores != 50 {
		t.Fatalf("file counts wrong: %+v", s)
	}
	bt, stagg := s.Codes["018006"], s.Codes["021540"]
	if bt.FirstChecked != "2026-11-01" || bt.LastChecked != "2026-12-19" || bt.LastInStock != "2026-11-01" || bt.StoresLast != 0 {
		t.Fatalf("Buffalo Trace status wrong: %+v", bt)
	}
	if bt.FirstWideChecked != "2026-11-01" || bt.LastWideChecked != "2026-11-01" {
		t.Fatalf("small pull changed wide dates: %+v", bt)
	}
	if stagg.LastInStock != "" {
		t.Fatalf("zero-quantity item counted as in stock: %+v", stagg)
	}
	if _, ok := s.Codes["999998"]; ok {
		t.Fatal("code no longer in products was kept")
	}
	if _, ok := s.Codes["000612"]; ok {
		t.Fatal("retired code that was not requested gained a status")
	}
}

// wide returns a status seen by wide pulls from first to last, with no stock.
func wide(first, last, inStock string) CodeStatus {
	return CodeStatus{FirstChecked: first, LastChecked: last, FirstWideChecked: first, LastWideChecked: last, LastInStock: inStock}
}

func TestStaleCandidates(t *testing.T) {
	s := &StatusFile{WideStores: 380, Codes: map[string]CodeStatus{
		"018006": wide("2026-10-01", "2026-12-19", "2026-11-01"), // 48 days since stock
		"021540": wide("2026-10-01", "2026-12-19", ""),           // never: 79 days
		"020150": wide("2026-01-01", "2026-12-19", ""),           // keep
		"000612": wide("2026-01-01", "2026-06-01", ""),           // retired
	}}
	got := StaleCandidates(staleFixture(), s, 30)
	if len(got) != 2 || got[0].Product.Code != "021540" || got[0].DaysNoStock != 79 || got[1].Product.Code != "018006" || got[1].DaysNoStock != 48 {
		t.Fatalf("candidates: %+v", got)
	}
	if !strings.Contains(got[0].Reason(), "never in stock at any of the 380 stores checked") || !strings.Contains(got[1].Reason(), "last in stock 2026-11-01") {
		t.Fatalf("reasons: %q / %q", got[0].Reason(), got[1].Reason())
	}
	if got := StaleCandidates(staleFixture(), s, 60); len(got) != 1 {
		t.Fatalf("60-day threshold: %+v", got)
	}
}

func TestStaleNeedsWidePulls(t *testing.T) {
	cases := map[string]CodeStatus{
		// Only small pulls ever: no evidence of absence at all.
		"only small pulls": {FirstChecked: "2026-01-01", LastChecked: "2026-12-19"},
		// Wide pulls cover only 9 days; 70 more days of small pulls don't count.
		"short wide span": {FirstChecked: "2026-10-01", LastChecked: "2026-12-19", FirstWideChecked: "2026-10-01", LastWideChecked: "2026-10-10"},
		// A small pull saw stock after the last wide pull: no wide pull has confirmed absence since.
		"stock after last wide pull": {FirstChecked: "2026-10-01", LastChecked: "2026-12-19", FirstWideChecked: "2026-10-01", LastWideChecked: "2026-12-01", LastInStock: "2026-12-10"},
		// In stock on the latest pull.
		"in stock now": {FirstChecked: "2026-01-01", LastChecked: "2026-12-19", FirstWideChecked: "2026-01-01", LastWideChecked: "2026-12-19", LastInStock: "2026-12-19", StoresLast: 2},
		// Newly tracked by wide pulls.
		"new": wide("2026-12-10", "2026-12-19", ""),
	}
	for name, st := range cases {
		s := &StatusFile{WideStores: 380, Codes: map[string]CodeStatus{"021540": st}}
		if got := StaleCandidates(staleFixture(), s, 30); len(got) != 0 {
			t.Errorf("%s: unexpected candidate %+v", name, got)
		}
	}
	// Stock seen by a small pull resets the span; wide pulls 31 days later flag it.
	s := &StatusFile{WideStores: 380, Codes: map[string]CodeStatus{"021540": wide("2026-01-01", "2027-01-19", "2026-12-19")}}
	if got := StaleCandidates(staleFixture(), s, 30); len(got) != 1 || got[0].DaysNoStock != 31 {
		t.Fatalf("expected a 31-day candidate: %+v", got)
	}
}

func TestStatusFileRoundTripAndValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "status.json")
	if s, err := LoadStatus(path); err != nil || len(s.Codes) != 0 {
		t.Fatalf("missing file: %v %+v", err, s)
	}
	s := &StatusFile{Codes: map[string]CodeStatus{}}
	s.Record(staleFixture(), []string{"018006"}, nil, 380, 50, day("2026-12-19"))
	if err := SaveStatus(path, s); err != nil {
		t.Fatal(err)
	}
	back, err := LoadStatus(path)
	if err != nil || back.Codes["018006"].FirstChecked != "2026-12-19" {
		t.Fatalf("round trip: %v %+v", err, back)
	}
	for name, body := range map[string]string{
		"bad code":   `{"codes":{"18006":{"first_checked":"2026-12-19","last_checked":"2026-12-19"}}}`,
		"no date":    `{"codes":{"018006":{"last_checked":"2026-12-19"}}}`,
		"bad date":   `{"codes":{"018006":{"first_checked":"12/19/2026","last_checked":"2026-12-19"}}}`,
		"bad stock":  `{"codes":{"018006":{"first_checked":"2026-12-19","last_checked":"2026-12-19","last_in_stock":"soon"}}}`,
		"neg stores": `{"codes":{"018006":{"first_checked":"2026-12-19","last_checked":"2026-12-19","stores_in_stock_last":-1}}}`,
		"not json":   `nope`,
	} {
		os.WriteFile(path, []byte(body), 0o600)
		if _, err := LoadStatus(path); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestReviewAppliesDecisions(t *testing.T) {
	products := staleFixture()
	cands := []Candidate{
		{Product: products[1], DaysNoStock: 79},
		{Product: products[0], Status: CodeStatus{LastInStock: "2026-11-01"}, DaysNoStock: 48},
	}
	var out bytes.Buffer
	got, res, err := Review(strings.NewReader("huh\nr\nk\n"), &out, products, cands, day("2026-12-19"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Retired != 1 || res.Kept != 1 || res.Quit || !res.Changed() {
		t.Fatalf("result %+v", res)
	}
	if !got[1].Retired() || got[1].RetiredOn != "2026-12-19" || !strings.Contains(got[1].RetiredReason, "never in stock") {
		t.Fatalf("retire not applied: %+v", got[1])
	}
	if !got[0].Keep || got[0].Retired() {
		t.Fatalf("keep not applied: %+v", got[0])
	}
	if products[1].Retired() || products[0].Keep {
		t.Fatal("input slice was modified")
	}
	if !strings.Contains(out.String(), "Please answer r, k, s or q.") || !strings.Contains(out.String(), "[1/2] 021540  Stagg Jr.") {
		t.Fatalf("prompt output:\n%s", out.String())
	}
}

func TestReviewQuitAndEndOfInput(t *testing.T) {
	products := staleFixture()
	cands := []Candidate{{Product: products[1], DaysNoStock: 79}, {Product: products[0], DaysNoStock: 48}}
	for input, wantRetired := range map[string]int{"r\nq\n": 1, "r\n": 1, "": 0, "s\ns\n": 0} {
		got, res, err := Review(strings.NewReader(input), &bytes.Buffer{}, products, cands, day("2026-12-19"))
		if err != nil || res.Retired != wantRetired || got[0].Retired() {
			t.Fatalf("input %q: res=%+v err=%v", input, res, err)
		}
	}
}

func TestOneStoreWithStockKeepsACodeFresh(t *testing.T) {
	s := &StatusFile{Codes: map[string]CodeStatus{"021540": wide("2026-01-01", "2026-11-30", "")}}
	items := []tracker.InventoryItem{{ProductID: "021540", StoreID: "377", Quantity: 1}}
	for i := 0; i < 379; i++ {
		items = append(items, tracker.InventoryItem{ProductID: "021540", StoreID: fmt.Sprint(i), Quantity: 0})
	}
	s.Record(staleFixture(), []string{"021540"}, items, 380, 50, day("2026-12-19"))
	if st := s.Codes["021540"]; st.LastInStock != "2026-12-19" || st.StoresLast != 1 {
		t.Fatalf("one bottle at one store not counted: %+v", st)
	}
	if got := StaleCandidates(staleFixture(), s, 30); len(got) != 0 {
		t.Fatalf("code in stock at one store was suggested: %+v", got)
	}
	// A small pull with no stock does not move it toward stale...
	s.Record(staleFixture(), []string{"021540"}, nil, 10, 50, day("2027-01-05"))
	if got := StaleCandidates(staleFixture(), s, 30); len(got) != 0 {
		t.Fatalf("small pull counted as evidence: %+v", got)
	}
	// ...but a wide pull 31 days after the stock was seen does.
	s.Record(staleFixture(), []string{"021540"}, nil, 380, 50, day("2027-01-19"))
	if got := StaleCandidates(staleFixture(), s, 30); len(got) != 1 || got[0].DaysNoStock != 31 {
		t.Fatalf("expected one candidate after 31 days: %+v", got)
	}
}
