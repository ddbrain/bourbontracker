package tracker

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveLoadAndReplaceStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inventory.json")
	items := []InventoryItem{
		{ProductID: "1", StoreID: "32", State: "VA", Quantity: 1},
		{ProductID: "2", StoreID: "33", State: "VA", Quantity: 2},
		{ProductID: "3", StoreID: "32", State: "NC", Quantity: 3},
		{ProductID: "4", StoreID: "32", State: "VA", Quantity: 4},
	}
	if err := SaveInventory(path, items); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadInventory(path)
	if err != nil || len(loaded) != 4 {
		t.Fatalf("loaded %d items, err %v", len(loaded), err)
	}
	got := ReplaceStore(loaded, "VA", "32", []InventoryItem{{ProductID: "5", StoreID: "32", State: "VA"}})
	var ids string
	for _, it := range got {
		ids += it.ProductID
	}
	if ids != "235" {
		t.Fatalf("after replace: %s", ids)
	}
	if err := SaveInventory(path, nil); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "[]" {
		t.Fatalf("nil saved as %q", data)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("temporary files left behind: %v", entries)
	}
	os.WriteFile(path, []byte("{"), 0o644)
	if _, err := LoadInventory(path); err == nil {
		t.Fatal("bad JSON accepted")
	}
}
