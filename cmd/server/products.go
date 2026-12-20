package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"

	vaabc "github.com/ddbrain/bourbontracker/pkg/va/abc"
	"github.com/ddbrain/bourbontracker/pkg/va/pricelist"
)

// Product management for the products page. Edits follow the va-products
// rules: nothing is deleted (retire instead), and each save keeps the
// previous file as products.json.bak.

var productCodePattern = regexp.MustCompile(`^[0-9]{6}$`)

const (
	maxEditBody     = 4 << 10
	maxSearchLength = 100
	maxSearchResult = 50
	retiredByPage   = "retired on the products page"
)

type productEditor struct {
	productsFile  string
	priceListsDir string
	rareNamesFile string
	today         func() string // YYYY-MM-DD

	mu sync.Mutex // one products.json edit at a time
}

func (e *productEditor) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/products", e.handleList)
	mux.HandleFunc("PATCH /api/products/{code}", e.handleEdit)
	mux.HandleFunc("POST /api/products", e.handleAdd)
	mux.HandleFunc("GET /api/pricelist", e.handleSearch)
}

func (e *productEditor) handleList(w http.ResponseWriter, r *http.Request) {
	products, err := vaabc.LoadProducts(e.productsFile)
	if err != nil {
		log.Printf("reading %s: %v", e.productsFile, err)
		writeError(w, http.StatusInternalServerError, "products.json could not be read")
		return
	}
	resp := map[string]any{"products": products, "priceList": nil}
	if pl, err := e.priceList(); err == nil {
		resp["priceList"] = map[string]any{"quarter": pl.Quarter(), "label": pl.Label(), "items": len(pl.Items)}
	}
	writeJSON(w, http.StatusOK, resp)
}

// productEdit holds the fields a PATCH may change; nil means unchanged.
type productEdit struct {
	Rare    *bool `json:"rare"`
	Keep    *bool `json:"keep"`
	Retired *bool `json:"retired"`
}

func (e *productEditor) handleEdit(w http.ResponseWriter, r *http.Request) {
	code := r.PathValue("code")
	if !productCodePattern.MatchString(code) {
		writeError(w, http.StatusBadRequest, "invalid product code")
		return
	}
	var edit productEdit
	if err := decodeBody(w, r, &edit); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if edit.Rare == nil && edit.Keep == nil && edit.Retired == nil {
		writeError(w, http.StatusBadRequest, "nothing to change")
		return
	}
	var updated vaabc.Product
	status, err := e.update(func(products []vaabc.Product) ([]vaabc.Product, error) {
		for i := range products {
			p := &products[i]
			if p.Code != code {
				continue
			}
			if edit.Rare != nil {
				p.Rare = *edit.Rare
			}
			if edit.Keep != nil {
				p.Keep = *edit.Keep
			}
			if edit.Retired != nil && *edit.Retired != p.Retired() {
				if *edit.Retired {
					p.Status, p.RetiredOn, p.RetiredReason = vaabc.StatusRetired, e.today(), retiredByPage
				} else {
					p.Status, p.RetiredOn, p.RetiredReason = vaabc.StatusActive, "", ""
				}
			}
			updated = *p
			return products, nil
		}
		return nil, errNotFound
	})
	if err != nil {
		writeError(w, status, err.Error())
		return
	}
	log.Printf("products.json: %s %s (rare=%v keep=%v retired=%v)", updated.Code, updated.Name, updated.Rare, updated.Keep, updated.Retired())
	writeJSON(w, http.StatusOK, updated)
}

type productAdd struct {
	Code string `json:"code"`
	Rare bool   `json:"rare"`
}

func (e *productEditor) handleAdd(w http.ResponseWriter, r *http.Request) {
	var add productAdd
	if err := decodeBody(w, r, &add); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !productCodePattern.MatchString(add.Code) {
		writeError(w, http.StatusBadRequest, "invalid product code")
		return
	}
	pl, err := e.priceList()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "No price list found in "+e.priceListsDir+"/.")
		return
	}
	var item *pricelist.Item
	for i := range pl.Items {
		if pl.Items[i].Code == add.Code {
			item = &pl.Items[i]
			break
		}
	}
	if item == nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf("%s is not on the %s price list.", add.Code, pl.Quarter()))
		return
	}
	rules, err := pricelist.LoadRareRules(e.rareNamesFile)
	if err != nil {
		log.Printf("reading %s: %v", e.rareNamesFile, err)
	}
	added := vaabc.Product{
		Code: item.Code, Name: item.Name, Size: item.Size, Category: item.Category, Price: item.Price,
		Source: pl.Label(), Rare: add.Rare || rules.Match(item.Name),
	}
	status, err := e.update(func(products []vaabc.Product) ([]vaabc.Product, error) {
		for _, p := range products {
			if p.Code == added.Code {
				return nil, errAlreadyListed
			}
		}
		return append(products, added), nil
	})
	if err != nil {
		writeError(w, status, err.Error())
		return
	}
	log.Printf("products.json: added %s %s (rare=%v)", added.Code, added.Name, added.Rare)
	writeJSON(w, http.StatusCreated, added)
}

// handleSearch finds price-list bottles to add: matches on name or code,
// excluding codes already in products.json.
func (e *productEditor) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len([]rune(q)) < 2 || len([]rune(q)) > maxSearchLength {
		writeError(w, http.StatusBadRequest, "search for 2 to 100 characters")
		return
	}
	pl, err := e.priceList()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "No price list found in "+e.priceListsDir+"/.")
		return
	}
	have := map[string]bool{}
	if products, err := vaabc.LoadProducts(e.productsFile); err == nil {
		for _, p := range products {
			have[p.Code] = true
		}
	}
	words := strings.Fields(strings.ToLower(q))
	matches := []map[string]any{}
	total := 0
	for _, it := range pl.Items {
		if have[it.Code] || !matchesWords(it, words) {
			continue
		}
		total++
		if len(matches) < maxSearchResult {
			matches = append(matches, map[string]any{
				"code": it.Code, "name": it.Name, "size": it.Size, "category": it.Category, "price": it.Price,
			})
		}
	}
	sort.SliceStable(matches, func(i, j int) bool { return matches[i]["name"].(string) < matches[j]["name"].(string) })
	writeJSON(w, http.StatusOK, map[string]any{"quarter": pl.Quarter(), "items": matches, "total": total})
}

// matchesWords reports whether every word appears in the item's name or code.
func matchesWords(it pricelist.Item, words []string) bool {
	text := strings.ToLower(it.Name) + " " + it.Code
	for _, w := range words {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}

func (e *productEditor) priceList() (*pricelist.PriceList, error) {
	pl, _, err := pricelist.Newest(e.priceListsDir)
	return pl, err
}

var (
	errNotFound      = errors.New("that product code is not in products.json")
	errAlreadyListed = errors.New("that product is already in products.json")
)

// update loads products.json, applies change, and saves it, keeping the
// previous file as products.json.bak. It returns an HTTP status with errors.
func (e *productEditor) update(change func([]vaabc.Product) ([]vaabc.Product, error)) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	original, err := os.ReadFile(e.productsFile)
	if err != nil {
		log.Printf("reading %s: %v", e.productsFile, err)
		return http.StatusInternalServerError, errors.New("products.json could not be read")
	}
	products, err := vaabc.ParseProducts(original)
	if err != nil {
		log.Printf("parsing %s: %v", e.productsFile, err)
		return http.StatusInternalServerError, errors.New("products.json is not valid; fix it with va-products or by hand")
	}
	products, err = change(products)
	switch {
	case errors.Is(err, errNotFound):
		return http.StatusNotFound, err
	case errors.Is(err, errAlreadyListed):
		return http.StatusConflict, err
	case err != nil:
		return http.StatusBadRequest, err
	}
	if err := os.WriteFile(e.productsFile+".bak", original, 0o644); err != nil {
		log.Printf("writing backup: %v", err)
		return http.StatusInternalServerError, errors.New("the backup products.json.bak could not be written")
	}
	if err := vaabc.SaveProducts(e.productsFile, products); err != nil {
		log.Printf("saving %s: %v", e.productsFile, err)
		return http.StatusInternalServerError, errors.New("products.json could not be saved")
	}
	return http.StatusOK, nil
}

// decodeBody reads a small JSON object, rejecting unknown fields.
func decodeBody(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxEditBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errors.New("the request body is not valid")
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("the request body is not valid")
	}
	return nil
}
