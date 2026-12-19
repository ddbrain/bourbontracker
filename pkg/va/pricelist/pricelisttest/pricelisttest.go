// Package pricelisttest writes small synthetic VA ABC price lists for tests.
package pricelisttest

import (
	"archive/zip"
	"fmt"
	"os"
	"strings"
	"testing"
)

// Header is the price list's column header row.
var Header = []string{"Code", "Item Name", "Size", "Proof", "", "New Product", "VA Product", "One Time Buy", "Seasonal Item", "Price", "CloseOut"}

// Row returns a product row.
func Row(code, name, size, price string) []string {
	return []string{code, name, size, "90", "", "", "", "", "N", price, ""}
}

// WriteXLSX writes a minimal .xlsx whose first sheet holds a
// "Reported as of" line for reportDate (MM-DD-YYYY) followed by rows. All
// cells are shared strings, as in VA ABC's files.
func WriteXLSX(t testing.TB, file, reportDate string, rows ...[]string) {
	t.Helper()
	rows = append([][]string{{"Reported as of " + reportDate + "  9:08:43 AM"}}, rows...)
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	var shared []string
	var sheet strings.Builder
	sheet.WriteString(`<?xml version="1.0" encoding="UTF-8"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	for r, row := range rows {
		fmt.Fprintf(&sheet, `<row r="%d">`, r+1)
		for c, v := range row {
			if v == "" {
				continue
			}
			fmt.Fprintf(&sheet, `<c r="%c%d" t="s"><v>%d</v></c>`, 'A'+c, r+1, len(shared))
			shared = append(shared, v)
		}
		sheet.WriteString(`</row>`)
	}
	sheet.WriteString(`</sheetData></worksheet>`)
	var sst strings.Builder
	sst.WriteString(`<?xml version="1.0" encoding="UTF-8"?><sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	for _, s := range shared {
		fmt.Fprintf(&sst, `<si><t>%s</t></si>`, esc.Replace(s))
	}
	sst.WriteString(`</sst>`)

	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for _, part := range [][2]string{
		{"xl/workbook.xml", `<?xml version="1.0"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Sheet1" sheetId="1" r:id="rId1"/></sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`},
		{"xl/sharedStrings.xml", sst.String()},
		{"xl/worksheets/sheet1.xml", sheet.String()},
	} {
		w, err := zw.Create(part[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(part[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}
