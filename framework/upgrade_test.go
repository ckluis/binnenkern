package binnenkern_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

type object = map[string]any

func edit(t *testing.T, path string, v any, change func()) {
	t.Helper()
	b, e := os.ReadFile(path)
	if e == nil {
		e = json.Unmarshal(b, v)
	}
	if e != nil {
		t.Fatal(e)
	}
	change()
	if b, e = json.Marshal(v); e == nil {
		e = os.WriteFile(path, b, 0o600)
	}
	if e != nil {
		t.Fatal(e)
	}
}

// books copies the test app. The next version of it weighs products, keeps
// their stock in an account of its own and allows several invoices per order.
func books(t *testing.T) (string, func(weight any)) {
	t.Helper()
	dir := t.TempDir()
	if e := os.CopyFS(dir, os.DirFS("testdata/books")); e != nil {
		t.Fatal(e)
	}
	return dir, func(weight any) {
		var model []struct {
			Route  string   `json:"route"`
			Table  string   `json:"table"`
			Alias  string   `json:"alias"`
			Fields []object `json:"fields"`
		}
		edit(t, filepath.Join(dir, "registry.json"), &model, func() {
			for i := range model {
				r := &model[i]
				add := func(name, typ, ref string, more object) {
					f := object{"name": name, "type": typ, "label": name, "description": "Added in version two."}
					if ref != "" {
						f["ref"] = ref
					}
					for k, v := range more {
						f[k] = v
					}
					// New fields can sit between the old ones.
					r.Fields = append(r.Fields[:3:3], append([]object{f}, r.Fields[3:]...)...)
				}
				switch r.Route {
				case "products":
					add("prd_weight", "number", "", object{"default": weight})
					add("prd_lac_stock_fk", "integer", "accounts", object{"default": 1300})
				case "order_lines":
					add("sol_weight", "number", "", object{"from": "sol_prd_fk.prd_weight", "default": 0})
					add("sol_load", "number", "", object{"formula": "sol_quantity * sol_weight"})
					// What people typed before is worked out from now on.
					for _, f := range r.Fields {
						if f["name"] == "sol_discount" {
							delete(f, "default")
							f["formula"] = "sol_weight"
						}
					}
				case "orders":
					add("sor_load", "number", "", object{"formula": "sum(sol_load)"})
					add("sor_note", "string", "", object{"optional": true})
				case "invoices":
					for _, f := range r.Fields {
						if f["name"] == "inv_sor_fk" {
							delete(f, "unique")
							f["optional"] = true
						}
					}
				}
			}
		})
		var app object
		edit(t, filepath.Join(dir, "app.json"), &app, func() {
			// This action relies on the one invoice of an order.
			delete(app["Actions"].(object), "pay_order")
			delete(app["Workflows"].(object), "pay_order")
			app["Lifecycles"].(object)["inv_status"].(object)["Via"].(object)["Paid"] = "record_payment"
			app["Records"] = object{"accounts": []object{{"lac_id": 1000, "lac_name": "Bank"}, {"lac_id": 1300, "lac_name": "Stock"}}}
		})
	}
}

// Both kinds of storage end with the same records.
func upgradedBooks(t *testing.T, a *suite) {
	t.Helper()
	has(t, a.get("/api/accounts/1300"), `"lac_name":"Stock"`)
	has(t, a.get("/api/accounts/1000"), `"lac_name":"Cash"`)
	has(t, a.get("/api/products/2"), `"prd_lac_stock_fk":1300`, `"prd_version":2`, `"prd_weight":2.5`)
	// Order 2 was written by the earlier version: 3 racks and a one-off line.
	has(t, a.get("/api/orders/2"), `"sol_weight":2.5`, `"sol_weight":0`, `"sol_discount":2.5`, `"sor_load":7.5`, `"sor_name":"Before"`)
	a.do("PATCH", "/api/orders/2", `{"sor_version":1,"sor_name":"Stale"}`, 409)
	has(t, a.do("PATCH", "/api/orders/2", `{"sor_version":2,"sor_name":"After","sor_note":"Checked"}`, 200), `"sor_note":"Checked"`)
	has(t, a.do("POST", "/api/orders", `{"sor_name":"New","sor_usr_fk":1,"order_lines":[{"sol_prd_fk":2,"sol_quantity":4}]}`, 200), `"sor_load":10`)
}

const before = `{"sor_name":"Before","sor_usr_fk":1,"order_lines":[{"sol_prd_fk":1,"sol_quantity":3},{"sol_name":"Freight","sol_price":5}]}`

func TestUpgradeFile(t *testing.T) {
	dir, next := books(t)
	o := bk.Options{Dir: dir, File: filepath.Join(t.TempDir(), "state.json")}
	a := open(t, o)
	a.do("POST", "/api/orders", before, 200)
	saved, e := os.ReadFile(o.File)
	if e != nil {
		t.Fatal(e)
	}
	next(nil)
	if _, e = bk.Open(o); e == nil || !strings.Contains(e.Error(), "3 saved products have no prd_weight") {
		t.Fatal(e)
	}
	dir, next = books(t)
	next(2.5)
	o.Dir, o.CheckOnly = dir, true
	open(t, o)
	if b, _ := os.ReadFile(o.File); string(b) != string(saved) {
		t.Fatal("a check changed the saved file")
	}
	o.CheckOnly = false
	upgradedBooks(t, open(t, o))
	has(t, open(t, o).get("/api/orders/2"), `"sor_load":7.5`, `"sor_name":"After"`, `"sor_version":3`)

	// A new workspace gets the reference records too.
	has(t, open(t, bk.Options{Dir: dir}).get("/api/accounts"), `"lac_name":"Stock"`)
}

// Set BK_UPGRADE_TEST_DATABASE to an empty database.
func TestUpgradeDatabase(t *testing.T) {
	url := os.Getenv("BK_UPGRADE_TEST_DATABASE")
	if url == "" {
		t.Skip("set BK_UPGRADE_TEST_DATABASE")
	}
	dir, next := books(t)
	o := bk.Options{Dir: dir, DatabaseURL: url, InitDatabase: true}
	start := func() (*bk.Engine, *suite) {
		t.Helper()
		a, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(a.Close)
		return a, &suite{t, a.Handler(), ""}
	}
	first, _ := start()
	first.Close()
	o.InitDatabase = false
	engine, a := start()
	_, running := start()
	a.do("POST", "/api/orders", before, 200)
	has(t, running.get("/api/orders/2"), "Before")
	revision := a.get("/api/revision")

	plan := func(op string, base int64) (object, error) {
		x, e := engine.Catalog(op, "", base, 0)
		b, _ := json.Marshal(x)
		out := object{}
		json.Unmarshal(b, &out)
		return out, e
	}
	next(nil)
	if _, e := plan("plan", 0); e == nil || !strings.Contains(e.Error(), "no prd_weight") {
		t.Fatal(e)
	}
	o.Dir, next = books(t)
	next(2.5)
	for _, name := range []string{"app.json", "registry.json"} {
		b, e := os.ReadFile(filepath.Join(o.Dir, name))
		if e == nil {
			e = os.WriteFile(filepath.Join(dir, name), b, 0o600)
		}
		if e != nil {
			t.Fatal(e)
		}
	}
	p, e := plan("plan", 0)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(p)
	has(t, string(b), `"accounts":1`, `"products":3`, `"orders":2`, "field:prd_weight")
	if a.get("/api/revision") != revision {
		t.Fatal("a plan changed the database")
	}
	if missing := engine.Behind(); !slices.Contains(missing, "prd_weight") {
		t.Fatal(missing)
	}
	if _, e = plan("extend", int64(p["version"].(float64))); e != nil {
		t.Fatal(e)
	}
	// The other process follows without a restart, and a new one agrees.
	has(t, running.get("/api/orders/2"), `"sor_load":7.5`)
	upgradedBooks(t, running)
	has(t, a.get("/api/orders/2"), `"sor_name":"After"`)
	follower, again := start()
	if missing := follower.Behind(); len(missing) != 0 {
		t.Fatal(missing)
	}
	has(t, again.get("/api/orders/2"), `"sor_load":7.5`, `"sor_name":"After"`)
	if p, e = plan("plan", 0); e != nil || len(p["changes"].([]any)) != 0 || p["records"] != nil {
		t.Fatalf("nothing should be left to upgrade: %v %v", p, e)
	}
}
