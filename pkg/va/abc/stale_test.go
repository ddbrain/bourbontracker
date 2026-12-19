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
	s.Record(staleFixture(), codes, []tracker.InventoryItem{
		{ProductID: "018006", StoreID: "32", Quantity: 3},
		{ProductID: "018006", StoreID: "101", Quantity: 1},
		{ProductID: "021540", StoreID: "32", Quantity: 0},
	}, 380, day("2026-11-01"))
	s.Record(staleFixture(), codes, nil, 20, day("2026-12-19"))
	if s.StoresChecked != 20 {
		t.Fatalf("StoresChecked = %d, want 20", s.StoresChecked)
	}

	bt, stagg := s.Codes["018006"], s.Codes["021540"]
	if bt.FirstChecked != "2026-11-01" || bt.LastChecked != "2026-12-19" || bt.LastInStock != "2026-11-01" || bt.StoresLast != 0 {
		t.Fatalf("Buffalo Trace status wrong: %+v", bt)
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

func TestStaleCandidates(t *testing.T) {
	s := &StatusFile{Codes: map[string]CodeStatus{
		"018006": {FirstChecked: "2026-10-01", LastChecked: "2026-12-19", LastInStock: "2026-11-01"}, // 48 days
		"021540": {FirstChecked: "2026-10-01", LastChecked: "2026-12-19"},                            // never: 79 days
		"020150": {FirstChecked: "2026-01-01", LastChecked: "2026-12-19"},                            // keep
		"000612": {FirstChecked: "2026-01-01", LastChecked: "2026-06-01"},                            // retired
	}}
	s.StoresChecked = 20
	got := StaleCandidates(staleFixture(), s, day("2026-12-19"), 30)
	if len(got) != 2 || got[0].Product.Code != "021540" || got[0].DaysNoStock != 79 || got[1].Product.Code != "018006" || got[1].DaysNoStock != 48 {
		t.Fatalf("candidates: %+v", got)
	}
	if !strings.Contains(got[0].Reason(), "never in stock at any of the 20 stores checked") || !strings.Contains(got[1].Reason(), "last in stock 2026-11-01") {
		t.Fatalf("reasons: %q / %q", got[0].Reason(), got[1].Reason())
	}
	if got := StaleCandidates(staleFixture(), s, day("2026-12-19"), 60); len(got) != 1 {
		t.Fatalf("60-day threshold: %+v", got)
	}
	// In stock on the latest pull: never a candidate.
	s.Codes["021540"] = CodeStatus{FirstChecked: "2026-01-01", LastChecked: "2026-12-19", LastInStock: "2026-12-19", StoresLast: 2}
	// Newly tracked: not observed long enough.
	s.Codes["018006"] = CodeStatus{FirstChecked: "2026-12-10", LastChecked: "2026-12-19"}
	if got := StaleCandidates(staleFixture(), s, day("2026-12-19"), 30); len(got) != 0 {
		t.Fatalf("unexpected candidates: %+v", got)
	}
}

func TestStatusFileRoundTripAndValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "status.json")
	if s, err := LoadStatus(path); err != nil || len(s.Codes) != 0 {
		t.Fatalf("missing file: %v %+v", err, s)
	}
	s := &StatusFile{Codes: map[string]CodeStatus{}}
	s.Record(staleFixture(), []string{"018006"}, nil, 1, day("2026-12-19"))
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
	s := &StatusFile{Codes: map[string]CodeStatus{"021540": {FirstChecked: "2026-01-01", LastChecked: "2026-11-30"}}}
	items := []tracker.InventoryItem{{ProductID: "021540", StoreID: "377", Quantity: 1}}
	for i := 0; i < 379; i++ {
		items = append(items, tracker.InventoryItem{ProductID: "021540", StoreID: fmt.Sprint(i), Quantity: 0})
	}
	s.Record(staleFixture(), []string{"021540"}, items, 380, day("2026-12-19"))
	if st := s.Codes["021540"]; st.LastInStock != "2026-12-19" || st.StoresLast != 1 {
		t.Fatalf("one bottle at one store not counted: %+v", st)
	}
	if got := StaleCandidates(staleFixture(), s, day("2026-12-19"), 30); len(got) != 0 {
		t.Fatalf("code in stock at one store was suggested: %+v", got)
	}
	// 31 days of all-zero pulls later it becomes a candidate.
	s.Record(staleFixture(), []string{"021540"}, nil, 380, day("2027-01-19"))
	if got := StaleCandidates(staleFixture(), s, day("2027-01-19"), 30); len(got) != 1 || got[0].DaysNoStock != 31 {
		t.Fatalf("expected one candidate after 31 days: %+v", got)
	}
}
