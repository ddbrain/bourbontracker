package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ddbrain/bourbontracker/pkg/va/abc"
	plt "github.com/ddbrain/bourbontracker/pkg/va/pricelist/pricelisttest"
)

var q4 = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

func setup(t *testing.T, products string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	os.Mkdir(filepath.Join(dir, "price-lists"), 0o755)
	plt.WriteXLSX(t, filepath.Join(dir, "price-lists", "q3.xlsx"), "07-01-2026",
		[]string{"AMERICAN WHISKEY"}, plt.Header, plt.Row("018006", "Old Name From Q3", "750ml", "27.99"))
	plt.WriteXLSX(t, filepath.Join(dir, "price-lists", "q4.xlsx"), "10-02-2026",
		[]string{"AMERICAN WHISKEY"}, plt.Header,
		plt.Row("018006", "Buffalo Trace Bourbon", "750ml", "28.99"),
		plt.Row("018016", "Buffalo Trace Bourbon", "50ml", "3.99"),
		plt.Row("021538", "Stagg Bourbon", "750ml", "64.99"),
		[]string{"MOONSHINE"}, plt.Row("099001", "Virginia Lightning", "750ml", "19.99"))
	if products != "" {
		os.WriteFile(filepath.Join(dir, "products.json"), []byte(products), 0o644)
	}
	return dir
}

func runIn(t *testing.T, dir string, now time.Time, args ...string) (string, string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	args = append([]string{"-price-lists", filepath.Join(dir, "price-lists"), "-products", filepath.Join(dir, "products.json")}, args...)
	err := run(args, &out, &errOut, now)
	return out.String(), errOut.String(), err
}

func TestUpdatesFromNewestListWithBackup(t *testing.T) {
	legacy := `{"018006":"Buffalo Trace","021540":"Stagg Jr."}`
	dir := setup(t, legacy)
	out, errOut, err := runIn(t, dir, q4)
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}
	for _, want := range []string{"q4.xlsx", "(Q4 2026)", "Added:     1 (AMERICAN WHISKEY 1)", "018006  Buffalo Trace -> Buffalo Trace Bourbon", "021540  Stagg Jr.", "Saved", ".bak"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(errOut, "WARNING") {
		t.Errorf("unexpected warning: %s", errOut)
	}
	if backup, _ := os.ReadFile(filepath.Join(dir, "products.json.bak")); string(backup) != legacy {
		t.Fatalf("backup is not the original: %s", backup)
	}
	products, err := abc.LoadProducts(filepath.Join(dir, "products.json"))
	if err != nil {
		t.Fatal(err)
	}
	var codes []string
	for _, p := range products {
		codes = append(codes, p.Code)
	}
	// 50ml and moonshine left out; the unlisted legacy code is kept.
	if got := strings.Join(codes, ","); got != "018006,021538,021540" {
		t.Fatalf("codes %s", got)
	}

	// A second run changes nothing.
	out, _, err = runIn(t, dir, q4)
	if err != nil || !strings.Contains(out, "No changes") {
		t.Fatalf("second run: %v\n%s", err, out)
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	dir := setup(t, `{"018006":"Buffalo Trace"}`)
	out, _, err := runIn(t, dir, q4, "-dry-run")
	if err != nil || !strings.Contains(out, "Dry run") {
		t.Fatalf("%v\n%s", err, out)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "products.json")); string(got) != `{"018006":"Buffalo Trace"}` {
		t.Fatalf("dry run changed products.json: %s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "products.json.bak")); err == nil {
		t.Fatal("dry run wrote a backup")
	}
}

func TestCreatesMissingProductsFile(t *testing.T) {
	dir := setup(t, "")
	if _, _, err := runIn(t, dir, q4, "-min-size", "50ml", "-categories", "american whiskey,moonshine", "-min-price", "0"); err != nil {
		t.Fatal(err)
	}
	products, err := abc.LoadProducts(filepath.Join(dir, "products.json"))
	if err != nil || len(products) != 4 {
		t.Fatalf("got %d products, err %v", len(products), err)
	}
	if _, err := os.Stat(filepath.Join(dir, "products.json.bak")); err == nil {
		t.Fatal("backup written for a new file")
	}
}

func TestWarnsWhenANewerListIsLikelyOut(t *testing.T) {
	dir := setup(t, `{"018006":"Buffalo Trace"}`)
	_, errOut, err := runIn(t, dir, time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC), "-dry-run")
	if err != nil || !strings.Contains(errOut, "this is the Q4 2026 list but it is now Q1 2027") {
		t.Fatalf("%v\n%s", err, errOut)
	}
}

func TestErrors(t *testing.T) {
	dir := setup(t, `{"18006":"bad code"}`)
	if _, _, err := runIn(t, dir, q4); err == nil || !strings.Contains(err.Error(), "invalid product code") {
		t.Fatalf("bad products.json accepted: %v", err)
	}
	empty := t.TempDir()
	err := run([]string{"-price-lists", empty, "-products", filepath.Join(empty, "p.json")}, &bytes.Buffer{}, &bytes.Buffer{}, q4)
	if err == nil || !strings.Contains(err.Error(), "product-downloads") {
		t.Fatalf("missing price list should point to the downloads page: %v", err)
	}
	if _, _, err := runIn(t, dir, q4, "-min-size", "12oz"); err == nil {
		t.Fatal("bad -min-size accepted")
	}
	for _, bad := range []string{"-1", "NaN", "Inf", "100001"} {
		if _, _, err := runIn(t, dir, q4, "-min-price", bad); err == nil {
			t.Fatalf("-min-price %s accepted", bad)
		}
	}
}

func TestMarkAndUnmarkRare(t *testing.T) {
	dir := setup(t, `[{"code":"018006","name":"Buffalo Trace Bourbon","size":"750ml"},{"code":"021538","name":"Stagg Bourbon","rare":true}]`)
	path := filepath.Join(dir, "products.json")
	original, _ := os.ReadFile(path)

	out, _, err := runIn(t, dir, q4, "-mark-rare", "018006", "-unmark-rare", "021538", "-dry-run")
	if err != nil || !strings.Contains(out, "rare       018006  Buffalo Trace Bourbon (750ml)") || !strings.Contains(out, "not rare   021538") {
		t.Fatalf("dry run: %v\n%s", err, out)
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(now, original) {
		t.Fatal("dry run changed products.json")
	}

	// No price list is needed to set flags.
	os.RemoveAll(filepath.Join(dir, "price-lists"))
	if out, _, err = runIn(t, dir, q4, "-mark-rare", " 018006 ,", "-unmark-rare", "021538"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	products, err := abc.LoadProducts(path)
	if err != nil {
		t.Fatal(err)
	}
	if !products[0].Rare || products[1].Rare {
		t.Fatalf("flags not saved: %+v", products)
	}
	if backup, _ := os.ReadFile(path + ".bak"); !bytes.Equal(backup, original) {
		t.Fatal("no backup of the original")
	}

	out, _, err = runIn(t, dir, q4, "-list-rare")
	if err != nil || !strings.Contains(out, "018006  Buffalo Trace Bourbon (750ml)") || !strings.Contains(out, "1 of 2 products") {
		t.Fatalf("list: %v\n%s", err, out)
	}

	// Rare survives a price-list update.
	setup2 := setup(t, "")
	os.Rename(filepath.Join(setup2, "price-lists"), filepath.Join(dir, "price-lists"))
	if _, errOut, err := runIn(t, dir, q4); err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}
	if products, _ = abc.LoadProducts(path); !products[0].Rare {
		t.Fatalf("price-list update cleared rare: %+v", products[0])
	}
}

func TestMarkRareRejectsUnknownCodes(t *testing.T) {
	dir := setup(t, `[{"code":"018006","name":"Buffalo Trace Bourbon"}]`)
	original, _ := os.ReadFile(filepath.Join(dir, "products.json"))
	for _, args := range [][]string{
		{"-mark-rare", "018006,999999"},
		{"-mark-rare", "018006", "-unmark-rare", "018006"},
		{"-mark-rare", "018006", "stray"},
	} {
		if _, _, err := runIn(t, dir, q4, args...); err == nil {
			t.Errorf("%v: expected an error", args)
		}
	}
	if now, _ := os.ReadFile(filepath.Join(dir, "products.json")); !bytes.Equal(now, original) {
		t.Fatal("products.json changed after an error")
	}
}

func TestRareNamesFlagNewProducts(t *testing.T) {
	dir := setup(t, `[{"code":"018006","name":"Buffalo Trace Bourbon"}]`)
	rules := filepath.Join(dir, "rare-names.txt")
	os.WriteFile(rules, []byte("Stagg\n"), 0o644)
	out, errOut, err := runIn(t, dir, q4, "-rare-names", rules)
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}
	if !strings.Contains(out, "Added and flagged rare by name rules: 1") || !strings.Contains(out, "021538  Stagg Bourbon (750ml)") {
		t.Fatalf("output:\n%s", out)
	}
	products, _ := abc.LoadProducts(filepath.Join(dir, "products.json"))
	for _, p := range products {
		if p.Rare != (p.Code == "021538") {
			t.Errorf("%s rare=%v", p.Code, p.Rare)
		}
	}

	os.WriteFile(rules, []byte("+\n"), 0o644)
	if _, _, err := runIn(t, dir, q4, "-rare-names", rules); err == nil {
		t.Fatal("bad rules file accepted")
	}
}

func TestMinPriceKeepsRareBottles(t *testing.T) {
	dir := setup(t, "")
	rules := filepath.Join(dir, "rare-names.txt")
	os.WriteFile(rules, []byte("Stagg\n"), 0o644)
	out, errOut, err := runIn(t, dir, q4, "-rare-names", rules, "-min-price", "99.99")
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}
	if !strings.Contains(out, "priced $99.99 and up or rare by name: 1 products (1 cheaper skipped)") {
		t.Fatalf("output:\n%s", out)
	}
	products, _ := abc.LoadProducts(filepath.Join(dir, "products.json"))
	if len(products) != 1 || products[0].Code != "021538" || !products[0].Rare {
		t.Fatalf("products: %+v", products)
	}
}

func TestDefaultMinPriceSkipsEverydayBottles(t *testing.T) {
	// No -min-price: new bottles under $60 are skipped unless a rare rule matches.
	dir := setup(t, "")
	out, errOut, err := runIn(t, dir, q4)
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}
	if !strings.Contains(out, "priced $60.00 and up or rare by name: 1 products (1 cheaper skipped)") {
		t.Fatalf("output:\n%s", out)
	}
	products, _ := abc.LoadProducts(filepath.Join(dir, "products.json"))
	if len(products) != 1 || products[0].Code != "021538" {
		t.Fatalf("products: %+v", products)
	}

	// A rare-names rule still lets a cheap bottle in.
	dir = setup(t, "")
	rules := filepath.Join(dir, "rare-names.txt")
	os.WriteFile(rules, []byte("Buffalo Trace\n"), 0o644)
	if _, errOut, err := runIn(t, dir, q4, "-rare-names", rules); err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}
	products, _ = abc.LoadProducts(filepath.Join(dir, "products.json"))
	if len(products) != 2 || products[0].Code != "018006" || !products[0].Rare {
		t.Fatalf("products: %+v", products)
	}
}
