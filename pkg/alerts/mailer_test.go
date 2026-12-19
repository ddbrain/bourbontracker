package alerts

import (
	"strings"
	"testing"

	"github.com/ddbrain/bourbontracker/pkg/tracker"
)

func TestEmailBodies(t *testing.T) {
	htmlTmpl, textTmpl, err := loadTemplates()
	if err != nil {
		t.Fatal(err)
	}
	data := EmailData{
		SubscriberID: "user1",
		TotalChanges: 2,
		Items: []tracker.InventoryItem{
			{ProductName: "Blanton's Gold", StoreID: "32", Quantity: 3, State: "VA", StoreURL: "https://www.abc.virginia.gov/stores/store-32"},
			{ProductName: `<script>alert(1)</script>`, StoreID: "7200 Sandy Fork Rd. Raleigh, NC 27609", Quantity: 1, State: "NC", County: "Wake", StoreURL: "javascript:alert(1)"},
		},
		Timestamp: "now",
	}
	htmlBody, textBody, err := renderBodies(htmlTmpl, textTmpl, data)
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(textBody, "Blanton's Gold") || strings.Contains(textBody, "&#39;") {
		t.Errorf("plain-text body is HTML-escaped:\n%s", textBody)
	}
	if strings.Contains(htmlBody, "<script>") || !strings.Contains(htmlBody, "&lt;script&gt;") {
		t.Errorf("HTML body does not escape product names")
	}
	if strings.Contains(htmlBody, `href="javascript:`) {
		t.Errorf("HTML body links a javascript: URL")
	}
}
