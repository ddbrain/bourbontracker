package pricelist

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ddbrain/bourbontracker/pkg/va/abc"
)

func TestRareRulesMatch(t *testing.T) {
	r, err := ParseRareRules([]byte("# comment\n\nE H Taylor\nFour Roses + Limited Edition  # annual\nVan Winkle\n"))
	if err != nil || r.Len() != 3 {
		t.Fatalf("rules=%d err=%v", r.Len(), err)
	}
	for name, want := range map[string]bool{
		"E. H. Taylor Jr. Amaranth":                   true,
		"Eh Taylor Jr. Single Barrel Select":          true,
		"Four Roses 2027 Limited Edition Small Batch": true,
		"Four Roses Small Batch Bourbon":              false, // needs both terms
		"PAPPY VAN WINKLE 15":                         true,
		"Old Taylor Kentucky Bourbon":                 false,
		"":                                            false,
	} {
		if got := r.Match(name); got != want {
			t.Errorf("Match(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestRareRulesRejectBadInput(t *testing.T) {
	for _, in := range []string{
		"+ ++ !!",
		strings.Repeat("a", maxRareRuneLen+1),
		strings.Repeat("x\n", maxRareRules+1),
	} {
		if _, err := ParseRareRules([]byte(in)); err == nil {
			t.Errorf("accepted %.20q", in)
		}
	}
}

func TestLoadRareRules(t *testing.T) {
	dir := t.TempDir()
	if r, err := LoadRareRules(filepath.Join(dir, "missing.txt")); err != nil || r.Len() != 0 {
		t.Fatalf("missing file: %d %v", r.Len(), err)
	}
	big := filepath.Join(dir, "big.txt")
	os.WriteFile(big, []byte(strings.Repeat("# padding\n", maxRareFileBytes/10+1)), 0o644)
	if _, err := LoadRareRules(big); err == nil {
		t.Fatal("oversized file accepted")
	}
}

func TestCheckedInRareNamesLoad(t *testing.T) {
	r, err := LoadRareRules("../../../" + DefaultRareNamesFile)
	if err != nil || r.Len() == 0 {
		t.Fatalf("rules=%d err=%v", r.Len(), err)
	}
}

func TestMergeFlagsOnlyAddedProductsRare(t *testing.T) {
	rules, _ := ParseRareRules([]byte("Stagg\nBlade + Bow\nBuffalo Trace\n"))
	opts := defaultOpts()
	opts.Rare = rules
	existing := []abc.Product{
		{Code: "018006", Name: "Buffalo Trace", Rare: true}, // flag kept through the refresh
		{Code: "021538", Name: "Stagg Bourbon"},             // matches, but unmarked by you: stays unmarked
	}
	out, ch := Merge(existing, parsedSample(t), opts)
	rare := map[string]bool{}
	for _, p := range out {
		rare[p.Code] = p.Rare
	}
	if !rare["018006"] || rare["021538"] || !rare["016834"] || rare["004084"] {
		t.Fatalf("rare flags %v", rare)
	}
	if len(ch.NewRare) != 1 || ch.NewRare[0].Code != "016834" {
		t.Fatalf("NewRare %+v", ch.NewRare)
	}
}
