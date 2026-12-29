package binnenkern_test

import (
	"database/sql"
	"encoding/json"
	"maps"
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
				case "accounts":
					add("lac_does", "string", "", object{"optional": true, "derived": true, "unique": true})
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
			app["Records"] = object{"accounts": []object{{"lac_id": 1000, "lac_name": "Bank", "lac_does": "bank"}, {"lac_id": 1300, "lac_name": "Stock"}}}
		})
	}
}

// Both kinds of storage end with the same records.
func upgradedBooks(t *testing.T, a *suite) {
	t.Helper()
	has(t, a.get("/api/accounts/1300"), `"lac_name":"Stock"`)
	has(t, a.get("/api/accounts/1000"), `"lac_name":"Cash"`)
	// Its number was taken, and its mark tells that it is there already.
	if s := a.get("/api/accounts"); strings.Count(s, `"Bank"`) != 1 {
		t.Fatal(s)
	}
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
	read := map[string]bool{}
	if os.Getenv("BK_KEEP") == "0" {
		// Every list stays in PostgreSQL, and passes by a few records at a time.
		o.KeepRows, o.WholeReads = -1, func(route, who string) {
			read[route] = true
			t.Log(route, who)
		}
	}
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
	has(t, string(b), `"accounts":2`, `"products":3`, `"orders":2`, "field:prd_weight")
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

	// A change that is not about the records reads none of them, and one that
	// is about a list reads that one.
	reads := func(base int64, change func(config, model any)) map[string]bool {
		t.Helper()
		x, e := engine.Catalog("export", "", 0, 0)
		if e != nil {
			t.Fatal(e)
		}
		b, _ := json.Marshal(x)
		var s object
		json.Unmarshal(b, &s)
		change(s["config"], s["entities"])
		b, _ = json.Marshal(s)
		file := filepath.Join(t.TempDir(), "next.json")
		if e = os.WriteFile(file, b, 0o600); e != nil {
			t.Fatal(e)
		}
		clear(read)
		if _, e = engine.Catalog("extend", file, base, 0); e != nil {
			t.Fatal(e)
		}
		return maps.Clone(read)
	}
	add := func(model any, route string, f object) {
		for _, r := range model.([]any) {
			if r := r.(object); r["route"] == route {
				r["fields"] = append(r["fields"].([]any), f)
			}
		}
	}
	version := func() int64 {
		x, e := engine.Catalog("history", "", 0, 0)
		if e != nil {
			t.Fatal(e)
		}
		return x.([]bk.Row)[0]["id"].(int64)
	}
	if got := reads(version(), func(config, _ any) { config.(object)["Home"] = "/app/orders" }); len(got) != 0 {
		t.Fatalf("a page read %v", got)
	}
	if got := reads(version(), func(_, model any) {
		add(model, "order_lines", object{"name": "sol_seen", "key": "seen", "type": "string", "label": "Seen", "description": "Seen.", "optional": true, "limit": 20})
	}); len(got) != 0 {
		t.Fatalf("an empty field read %v", got)
	}
	got := reads(version(), func(_, model any) {
		add(model, "order_lines", object{"name": "sol_twice", "key": "twice", "type": "number", "label": "Twice", "description": "Twice.", "optional": true, "formula": "sol_quantity * 2"})
	})
	if o.KeepRows < 0 && (!got["order_lines"] || got["payments"]) {
		t.Fatalf("a calculation read %v", got)
	}
	has(t, running.get("/api/orders/2"), `"sol_twice"`)
	a.do("POST", "/api/orders", strings.Replace(before, "Before", "Later", 1), 200)
	has(t, running.get("/api/orders/3"), `"sol_twice"`)

	// An offline check looks at all of them.
	clear(read)
	o.CheckOnly = true
	offline, e := bk.Open(o)
	if e != nil {
		t.Fatal(e)
	}
	defer offline.Close()
	if o.KeepRows < 0 && (!read["orders"] || !read["order_lines"]) {
		t.Fatalf("the check read only %v", read)
	}
	for _, c := range offline.Checks() {
		if !c.Pass {
			t.Error(c.Name, c.Actual)
		}
	}
}

// reformed gives the test app another way to work out the net amount.
func reformed(t *testing.T, dir, formula string) {
	t.Helper()
	var model []object
	edit(t, filepath.Join(dir, "registry.json"), &model, func() {
		for _, r := range model {
			for _, f := range r["fields"].([]any) {
				if f := f.(object); f["name"] == "sol_net" {
					f["formula"] = formula
				}
			}
		}
	})
}

// A formula that changed counts for the records of a file too, with everything
// that is worked out from it. Without a change nothing is worked out again.
func TestUpgradeFormula(t *testing.T) {
	dir, _ := books(t)
	o := bk.Options{Dir: dir, File: filepath.Join(t.TempDir(), "state.json")}
	a := open(t, o)
	a.do("POST", "/api/orders", before, 200)
	has(t, a.get("/api/orders/2"), `"sol_net":59.97`, `"sor_net":64.97`, `"sor_version":1`)

	reformed(t, dir, "sol_quantity * sol_price * 2")
	a = open(t, o)
	has(t, a.get("/api/orders/2"), `"sol_net":119.94`, `"sor_net":129.94`, `"sor_version":2`)
	a.do("PATCH", "/api/orders/2", `{"sor_version":1,"sor_name":"Stale"}`, 409)
	a.do("PATCH", "/api/orders/1", `{"sor_version":2,"sor_name":"First"}`, 200)

	// The value below is one that no formula gives. It stays while the
	// definitions do, so opening did not go over the records.
	saved := func(change func(object)) {
		t.Helper()
		var s object
		edit(t, o.File, &s, func() { change(s) })
	}
	net := func(s object) object {
		for _, x := range s["rows"].(object)["orders"].([]any) {
			if x := x.(object); x["id"] == 2.0 {
				return x
			}
		}
		t.Fatal("order 2 is not in the file")
		return nil
	}
	saved(func(s object) { net(s)["net"] = 7.0 })
	has(t, open(t, o).get("/api/orders/2"), `"sor_net":7,`, `"sor_version":2`)

	// A file from before says nothing about its formulas.
	saved(func(s object) {
		if s["worked"] == nil {
			t.Fatal("the file does not say which formulas it has")
		}
		delete(s, "worked")
	})
	has(t, open(t, o).get("/api/orders/2"), `"sor_net":129.94`, `"sor_version":3`)

	// A value that the new formula may not give stops the start, and leaves the
	// file as it is.
	was, _ := os.ReadFile(o.File)
	reformed(t, dir, "sol_quantity * sol_price * (0 - 1)")
	if _, e := bk.Open(o); e == nil {
		t.Fatal("a net amount below zero was accepted")
	} else {
		t.Log(e)
	}
	if now, _ := os.ReadFile(o.File); string(now) != string(was) {
		t.Fatal("the file changed")
	}
}

// A database made from a file of an earlier version gets the values of today.
// Set BK_IMPORT_TEST_DATABASE to an empty database.
func TestImportFormula(t *testing.T) {
	url := os.Getenv("BK_IMPORT_TEST_DATABASE")
	if url == "" {
		t.Skip("set BK_IMPORT_TEST_DATABASE")
	}
	dir, _ := books(t)
	o := bk.Options{Dir: dir, File: filepath.Join(t.TempDir(), "state.json")}
	open(t, o).do("POST", "/api/orders", before, 200)
	reformed(t, dir, "sol_quantity * sol_price * 2")
	o.DatabaseURL, o.InitDatabase, o.ImportState = url, true, true
	for range 2 {
		a, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		has(t, (&suite{t, a.Handler(), ""}).get("/api/orders/2"), `"sol_net":119.94`, `"sor_net":129.94`)
		a.Close()
		o.InitDatabase, o.ImportState = false, false
	}

	// A value that went wrong before is worked out again when somebody asks to
	// look at every record.
	db, e := sql.Open("pgx", url)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var table string
	if e = db.QueryRow("SELECT format('%I.%I', table_schema, table_name) FROM information_schema.columns WHERE column_name='sor_net'").Scan(&table); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("UPDATE " + table + " SET sor_net=7 WHERE sor_id=2"); e != nil {
		t.Fatal(e)
	}
	o.CheckOnly, o.Trusted, o.Whole = true, true, true
	a, e := bk.Open(o)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(must(a.Catalog("plan", "", 0, 0)))
	var plan struct {
		Version int64
		Records map[string]int
	}
	json.Unmarshal(b, &plan)
	if plan.Records["orders"] != 1 {
		t.Fatal(string(b))
	}
	must(a.Catalog("extend", "", plan.Version, 0))
	a.Close()
	o.CheckOnly, o.Trusted, o.Whole = false, false, false
	if a, e = bk.Open(o); e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	has(t, (&suite{t, a.Handler(), ""}).get("/api/orders/2"), `"sor_net":129.94`)
}
