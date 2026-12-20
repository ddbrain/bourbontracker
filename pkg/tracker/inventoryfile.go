package tracker

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// LoadInventory reads an inventory file written by SaveInventory.
func LoadInventory(path string) ([]InventoryItem, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var items []InventoryItem
	if err := json.Unmarshal(data, &items); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return items, nil
}

// SaveInventory writes items as indented JSON. It writes a temporary file in
// the same folder and renames it into place, so readers such as the map see
// the old file or the new one, never a partial write.
func SaveInventory(path string, items []InventoryItem) error {
	if items == nil {
		items = []InventoryItem{}
	}
	data, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// ReplaceStore returns inventory with every item of the given state and store
// replaced by fresh. Other stores' items keep their order.
func ReplaceStore(inventory []InventoryItem, state, storeID string, fresh []InventoryItem) []InventoryItem {
	out := make([]InventoryItem, 0, len(inventory)+len(fresh))
	for _, item := range inventory {
		if item.State == state && item.StoreID == storeID {
			continue
		}
		out = append(out, item)
	}
	return append(out, fresh...)
}
