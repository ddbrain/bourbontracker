package main

import "testing"

func TestParseStockPageValidatesRows(t *testing.T) {
	row := func(cells ...string) string {
		html := "<tr>"
		for _, c := range cells {
			html += "<td>" + c + "</td>"
		}
		return html + "</tr>"
	}
	page := "<table><tbody>" +
		row("00026", "Blanton's\x1b[31m\u202e Gold", "Allocation", "12", "750ml", "", "Sazerac") +
		row("__proto__", "Fake", "Listed", "1", "750ml", "", "x") +
		row("12; DROP", "Not numeric", "Listed", "1", "750ml", "", "x") +
		row("00027", "Unknown type", "<img src=x onerror=alert(1)>", "1", "750ml", "", "x") +
		"</tbody></table>"
	products, err := parseStockPage(page)
	if err != nil {
		t.Fatal(err)
	}
	if len(products) != 1 {
		t.Fatalf("only the valid row should survive, got %+v", products)
	}
	if p := products[0]; p.NCCode != "00026" || p.BrandName != "Blanton's[31m Gold" || p.Available != 12 {
		t.Fatalf("unexpected product %+v", p)
	}
}
