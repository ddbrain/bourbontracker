package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	vaabc "github.com/ddbrain/bourbontracker/pkg/va/abc"
	plt "github.com/ddbrain/bourbontracker/pkg/va/pricelist/pricelisttest"
)

func newProductsServer(t *testing.T) (*server, http.Handler) {
	t.Helper()
	s, _ := newTestServer(t)
	dir := s.dir
	os.Mkdir(filepath.Join(dir, "price-lists"), 0o755)
	plt.WriteXLSX(t, filepath.Join(dir, "price-lists", "q4.xlsx"), "10-02-2026",
		[]string{"AMERICAN WHISKEY"}, plt.Header,
		plt.Row("018006", "Buffalo Trace Bourbon", "750ml", "28.99"),
		plt.Row("016523", "Angels Envy Bourbon Single Tawny Barrel", "750ml", "129.99"),
		plt.Row("021600", "E H Taylor Jr Barrel Proof Bourbon", "750ml", "84.99"))
	os.WriteFile(filepath.Join(dir, "rare-names.txt"), []byte("E H Taylor\n"), 0o644)
	s.products = &productEditor{
		productsFile:  s.productsFile,
		priceListsDir: filepath.Join(dir, "price-lists"),
		rareNamesFile: filepath.Join(dir, "rare-names.txt"),
		today:         func() string { return "2026-12-20" },
	}
	return s, s.routes()
}

func send(h http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://localhost:8000"+path, strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func loadTestProducts(t *testing.T, s *server) map[string]vaabc.Product {
	t.Helper()
	products, err := vaabc.LoadProducts(s.productsFile)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]vaabc.Product{}
	for _, p := range products {
		by[p.Code] = p
	}
	return by
}

func TestProductsListAndEdit(t *testing.T) {
	s, h := newProductsServer(t)
	rec := send(h, "GET", "/api/products", "", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"quarter":"Q4 2026"`) || !strings.Contains(rec.Body.String(), `"018006"`) {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}

	before, _ := os.ReadFile(s.productsFile)
	rec = send(h, "PATCH", "/api/products/018006", `{"rare":true,"keep":true}`, fromPage)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"rare":true`) {
		t.Fatalf("edit: %d %s", rec.Code, rec.Body)
	}
	if p := loadTestProducts(t, s)["018006"]; !p.Rare || !p.Keep {
		t.Fatalf("saved: %+v", p)
	}
	if bak, _ := os.ReadFile(s.productsFile + ".bak"); string(bak) != string(before) {
		t.Fatal("products.json.bak is not the previous version")
	}

	send(h, "PATCH", "/api/products/018006", `{"retired":true}`, fromPage)
	if p := loadTestProducts(t, s)["018006"]; !p.Retired() || p.RetiredOn != "2026-12-20" || p.RetiredReason != retiredByPage || !p.Rare {
		t.Fatalf("retired: %+v", p)
	}
	send(h, "PATCH", "/api/products/018006", `{"retired":false,"rare":false}`, fromPage)
	if p := loadTestProducts(t, s)["018006"]; p.Retired() || p.RetiredOn != "" || p.RetiredReason != "" || p.Rare || !p.Keep {
		t.Fatalf("restored: %+v", p)
	}
}

func TestProductEditRejectsBadInput(t *testing.T) {
	s, h := newProductsServer(t)
	before, _ := os.ReadFile(s.productsFile)
	for name, c := range map[string]struct {
		path, body string
		headers    map[string]string
		want       int
	}{
		"unknown code":   {"/api/products/999999", `{"rare":true}`, fromPage, 404},
		"bad code":       {"/api/products/18006", `{"rare":true}`, fromPage, 400},
		"unknown field":  {"/api/products/018006", `{"rare":true,"name":"x"}`, fromPage, 400},
		"empty edit":     {"/api/products/018006", `{}`, fromPage, 400},
		"not json":       {"/api/products/018006", `rare=true`, fromPage, 400},
		"two objects":    {"/api/products/018006", `{"rare":true}{"rare":false}`, fromPage, 400},
		"wrong type":     {"/api/products/018006", `{"rare":"yes"}`, fromPage, 400},
		"huge body":      {"/api/products/018006", `{"rare":true,"x":"` + strings.Repeat("a", 5000) + `"}`, fromPage, 400},
		"cross-site":     {"/api/products/018006", `{"rare":true}`, map[string]string{"Origin": "https://evil.example", "Content-Type": "application/json"}, 403},
		"no origin":      {"/api/products/018006", `{"rare":true}`, map[string]string{"Content-Type": "application/json"}, 403},
		"form post type": {"/api/products/018006", `{"rare":true}`, map[string]string{"Origin": "http://localhost:8000", "Content-Type": "text/plain"}, 403},
	} {
		if rec := send(h, "PATCH", c.path, c.body, c.headers); rec.Code != c.want {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if after, _ := os.ReadFile(s.productsFile); string(after) != string(before) {
		t.Error("a rejected edit changed products.json")
	}
}

func TestAddFromPriceList(t *testing.T) {
	s, h := newProductsServer(t)
	rec := send(h, "GET", "/api/pricelist?q=tawny+angels", "", nil)
	var found struct {
		Items []map[string]any
		Total int
	}
	json.Unmarshal(rec.Body.Bytes(), &found)
	if rec.Code != 200 || found.Total != 1 || found.Items[0]["code"] != "016523" {
		t.Fatalf("search: %d %s", rec.Code, rec.Body)
	}
	if rec := send(h, "GET", "/api/pricelist?q=buffalo", "", nil); !strings.Contains(rec.Body.String(), `"total":0`) {
		t.Fatalf("bottles already listed must not be offered: %s", rec.Body)
	}
	if rec := send(h, "GET", "/api/pricelist?q=a", "", nil); rec.Code != 400 {
		t.Fatalf("one-letter search: %d", rec.Code)
	}

	rec = send(h, "POST", "/api/products", `{"code":"016523","rare":true}`, fromPage)
	if rec.Code != 201 {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	rec = send(h, "POST", "/api/products", `{"code":"021600"}`, fromPage)
	if rec.Code != 201 {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	by := loadTestProducts(t, s)
	if p := by["016523"]; !p.Rare || p.Price != 129.99 || p.Source != "price-list-2026-Q4" || p.Size != "750ml" {
		t.Fatalf("added: %+v", p)
	}
	if !by["021600"].Rare {
		t.Fatal("rare-names rules not applied to an added product")
	}
	for body, want := range map[string]int{
		`{"code":"016523"}`: 409, // already listed
		`{"code":"123456"}`: 404, // not on the price list
		`{"code":"16523"}`:  400,
	} {
		if rec := send(h, "POST", "/api/products", body, fromPage); rec.Code != want {
			t.Errorf("add %s: %d %s", body, rec.Code, rec.Body)
		}
	}
}

func TestProductsWithoutPriceList(t *testing.T) {
	s, h := newProductsServer(t)
	os.RemoveAll(s.products.priceListsDir)
	if rec := send(h, "GET", "/api/products", "", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"priceList":null`) {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	if rec := send(h, "GET", "/api/pricelist?q=tawny", "", nil); rec.Code != 503 {
		t.Fatalf("search: %d", rec.Code)
	}
}
