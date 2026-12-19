package pricelist

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// xlsxOpts tweaks the synthetic workbook for negative tests.
type xlsxOpts struct {
	sheetTarget string // relationship target for the sheet
	badShared   bool   // first text cell points past the shared strings
	inline      bool   // store text as inline strings instead of shared
}

// writeXLSX builds a minimal workbook whose first sheet holds rows.
// Cells that are all digits and start with "#" are written as numbers.
func writeXLSX(t *testing.T, file string, rows [][]string, o xlsxOpts) {
	t.Helper()
	if o.sheetTarget == "" {
		o.sheetTarget = "worksheets/sheet1.xml"
	}
	var shared []string
	var sheet strings.Builder
	sheet.WriteString(`<?xml version="1.0" encoding="UTF-8"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	for r, row := range rows {
		fmt.Fprintf(&sheet, `<row r="%d">`, r+1)
		for c, v := range row {
			ref := fmt.Sprintf("%c%d", 'A'+c, r+1)
			switch {
			case v == "":
				fmt.Fprintf(&sheet, `<c r="%s"/>`, ref)
			case strings.HasPrefix(v, "#"):
				fmt.Fprintf(&sheet, `<c r="%s"><v>%s</v></c>`, ref, v[1:])
			case o.inline:
				fmt.Fprintf(&sheet, `<c r="%s" t="inlineStr"><is><t>%s</t></is></c>`, ref, xmlEscape(v))
			default:
				idx := len(shared)
				if o.badShared {
					idx = 99999
				}
				shared = append(shared, v)
				fmt.Fprintf(&sheet, `<c r="%s" t="s"><v>%d</v></c>`, ref, idx)
			}
		}
		sheet.WriteString(`</row>`)
	}
	sheet.WriteString(`</sheetData></worksheet>`)

	var sst strings.Builder
	sst.WriteString(`<?xml version="1.0" encoding="UTF-8"?><sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	for _, s := range shared {
		fmt.Fprintf(&sst, `<si><t>%s</t></si>`, xmlEscape(s))
	}
	sst.WriteString(`</sst>`)

	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, body := range map[string]string{
		"xl/workbook.xml": `<?xml version="1.0"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Sheet1" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="` + o.sheetTarget + `"/></Relationships>`,
		"xl/sharedStrings.xml":     sst.String(),
		"xl/worksheets/sheet1.xml": sheet.String(),
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

var header = []string{"Code", "Item Name", "Size", "Proof", "", "New Product", "VA Product", "One Time Buy", "Seasonal Item", "Price", "CloseOut"}

func sampleRows(date string) [][]string {
	return [][]string{
		{"Reported as of " + date + "\u00a0 9:08:43 AM"},
		{"ARMAGNAC/BRANDY/COGNAC"},
		header,
		{"047547", "Ansac VS Cognac", "1L", "80", "", "", "", "", "N", "34.99", ""},
		{"AMERICAN WHISKEY"},
		header,
		{"018006", "Buffalo Trace Bourbon", "750ml", "90", "", "", "", "", "N", "28.99", ""},
		{"018016", "Buffalo Trace Bourbon", "50ml", "90", "", "", "", "", "N", "3.99", ""},
		{"#21538", "Stagg Bourbon", "750ml", "130", "", "", "", "OTB", "N", "64.99", ""},
		{"018006", "Duplicate Row", "750ml", "90", "", "", "", "", "N", "1.00", ""},
		{"016834", "Blade_x001B_[31m and Bow\t22 Year", "750ml", "92", "", "New Product", "", "", "Y", "not-a-price", "C"},
		{"SCOTCH WHISKY"},
		{"004084", "Aberlour 12 Year Single Malt Scotch", "1.75L", "86", "", "", "", "", "N", "66.99", ""},
		{"MOONSHINE"},
		{"099001", "Virginia Lightning", "750ml", "100", "", "", "VA", "", "N", "19.99", ""},
		{"Virginia Alcoholic Beverage Control Authority"},
	}
}

func TestParse(t *testing.T) {
	for _, inline := range []bool{false, true} {
		file := filepath.Join(t.TempDir(), "q4.xlsx")
		writeXLSX(t, file, sampleRows("10-02-2026"), xlsxOpts{inline: inline})
		pl, err := Parse(file)
		if err != nil {
			t.Fatal(err)
		}
		if pl.ReportDate.Format("2006-01-02") != "2026-10-02" || pl.Quarter() != "Q4 2026" || pl.Label() != "price-list-2026-Q4" {
			t.Fatalf("date/quarter: %v %s %s", pl.ReportDate, pl.Quarter(), pl.Label())
		}
		if len(pl.Items) != 7 || pl.Skipped != 1 {
			t.Fatalf("inline=%v: %d items, %d skipped: %+v", inline, len(pl.Items), pl.Skipped, pl.Items)
		}
		by := map[string]Item{}
		for _, it := range pl.Items {
			by[it.Code] = it
		}
		if it := by["018006"]; it.Name != "Buffalo Trace Bourbon" || it.Category != "AMERICAN WHISKEY" || it.SizeML != 750 || it.Price != 28.99 {
			t.Fatalf("Buffalo Trace: %+v", it)
		}
		if it, ok := by["021538"]; !ok || !it.OneTimeBuy {
			t.Fatalf("numeric code cell not padded or OTB lost: %+v", it)
		}
		if it := by["016834"]; it.Name != "Blade[31m and Bow 22 Year" || !it.New || !it.Seasonal || !it.Closeout || it.Price != 0 {
			t.Fatalf("sanitizing/flags/bad price: %+v", it)
		}
		if it := by["004084"]; it.SizeML != 1750 || it.Category != "SCOTCH WHISKY" {
			t.Fatalf("1.75L scotch: %+v", it)
		}
	}
}

func TestParseRejectsBadFiles(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]func(file string){
		"not a zip": func(file string) { os.WriteFile(file, []byte("PK? no"), 0o600) },
		"no report date": func(file string) {
			writeXLSX(t, file, sampleRows("10-02-2026")[1:], xlsxOpts{})
		},
		"no header": func(file string) {
			writeXLSX(t, file, [][]string{{"Reported as of 10-02-2026"}, {"018006", "Buffalo Trace"}}, xlsxOpts{})
		},
		"sheet outside worksheets/": func(file string) {
			writeXLSX(t, file, sampleRows("10-02-2026"), xlsxOpts{sheetTarget: "../../../etc/passwd"})
		},
		"bad shared string": func(file string) {
			writeXLSX(t, file, sampleRows("10-02-2026"), xlsxOpts{badShared: true})
		},
	}
	for name, make := range cases {
		file := filepath.Join(dir, strings.NewReplacer(" ", "-", "/", "").Replace(name)+".xlsx")
		make(file)
		if _, err := Parse(file); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSizeLimits(t *testing.T) {
	file := filepath.Join(t.TempDir(), "q4.xlsx")
	writeXLSX(t, file, sampleRows("10-02-2026"), xlsxOpts{})
	for name, limit := range map[string]*int64{"file": &maxFileBytes, "sheet": &maxSheetBytes, "shared strings": &maxSharedStringsBytes} {
		saved := *limit
		*limit = 100
		_, err := Parse(file)
		*limit = saved
		if err == nil || !strings.Contains(err.Error(), "100") {
			t.Errorf("%s limit not enforced: %v", name, err)
		}
	}
	savedRows := maxRows
	maxRows = 3
	defer func() { maxRows = savedRows }()
	if _, err := Parse(file); err == nil || !strings.Contains(err.Error(), "rows") {
		t.Errorf("row limit not enforced: %v", err)
	}
}

func TestNewestPicksLatestReportDate(t *testing.T) {
	dir := t.TempDir()
	writeXLSX(t, filepath.Join(dir, "zzz-old.xlsx"), sampleRows("07-01-2026"), xlsxOpts{})
	writeXLSX(t, filepath.Join(dir, "aaa-new.xlsx"), sampleRows("10-02-2026"), xlsxOpts{})
	os.WriteFile(filepath.Join(dir, "junk.xlsx"), []byte("nope"), 0o600)
	os.WriteFile(filepath.Join(dir, "~$aaa-new.xlsx"), []byte("lock"), 0o600)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o600)
	pl, warnings, err := Newest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(pl.Path) != "aaa-new.xlsx" || len(warnings) != 1 || !strings.Contains(warnings[0], "junk.xlsx") {
		t.Fatalf("picked %s, warnings %v", pl.Path, warnings)
	}
	if _, _, err := Newest(t.TempDir()); err == nil {
		t.Fatal("empty dir accepted")
	}
}

func TestSuperseded(t *testing.T) {
	pl := &PriceList{ReportDate: time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)}
	for now, want := range map[string]bool{"2026-12-31": false, "2027-01-01": true, "2026-09-30": false} {
		d, _ := time.Parse("2006-01-02", now)
		if got := pl.Superseded(d); got != want {
			t.Errorf("Superseded(%s) = %v, want %v", now, got, want)
		}
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]float64{"375ml": 375, "1L": 1000, "1.75L": 1750, ".75l": 750} {
		if got, err := ParseSize(in); err != nil || got != want {
			t.Errorf("ParseSize(%q) = %v, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "12oz", "big"} {
		if _, err := ParseSize(bad); err == nil {
			t.Errorf("ParseSize(%q) accepted", bad)
		}
	}
}
