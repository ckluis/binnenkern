package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// listing extends the books fixture with a list page, actions that run on
// several orders, and records that keep saved views.
func listing(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if e := os.CopyFS(dir, os.DirFS("testdata/books")); e != nil {
		t.Fatal(e)
	}
	edit := func(name string, v any, change func()) {
		b, e := os.ReadFile(filepath.Join(dir, name))
		if e == nil {
			e = json.Unmarshal(b, v)
		}
		if e == nil {
			change()
			b, e = json.Marshal(v)
		}
		if e == nil {
			e = os.WriteFile(filepath.Join(dir, name), b, 0o600)
		}
		if e != nil {
			t.Fatal(e)
		}
	}
	decode := func(s string) (v any) {
		if e := json.Unmarshal([]byte(s), &v); e != nil {
			t.Fatal(e)
		}
		return v
	}
	var model []any
	edit("registry.json", &model, func() {
		model = append(model, decode(`{"route":"saved_views","table":"view_viw","fields":[
			{"name":"viw_id","label":"View ID","type":"integer","description":"View ID."},
			{"name":"viw_version","label":"Version","type":"integer","description":"Version."},
			{"name":"viw_name","label":"Name","type":"string","description":"Name."},
			{"name":"viw_page","label":"Page","type":"string","description":"Page."},
			{"name":"viw_query","label":"Address","type":"string","description":"Address.","optional":true},
			{"name":"viw_usr_fk","label":"Saved by","type":"integer","description":"Saved by."},
			{"name":"viw_shared","label":"Shared","type":"boolean","description":"Shared."},
			{"name":"viw_removed","label":"Removed","type":"boolean","description":"Removed."}]}`))
	})
	app := map[string]any{}
	edit("app.json", &app, func() {
		app["SavedViews"] = decode(`{"Resource":"saved_views","Name":"viw_name","Page":"viw_page","Query":"viw_query","Owner":"viw_usr_fk","Shared":"viw_shared","Removed":"viw_removed"}`)
		app["Presentation"].(map[string]any)["orders"].(map[string]any)["List"] = decode(`["sor_name","sor_usr_fk","sor_status","sor_total"]`)
		actions := app["Actions"].(map[string]any)
		for _, name := range []string{"confirm_order", "ship_order", "pay_order"} {
			actions[name].(map[string]any)["Batch"] = true
		}
		seller := app["Policies"].(map[string]any)["seller"].(map[string]any)
		seller["Pages"] = decode(`["orders"]`)
	})
	if e := os.MkdirAll(filepath.Join(dir, "pages"), 0o755); e != nil {
		t.Fatal(e)
	}
	page := `<main id="app" source="orders" live>{{len .allRows}} orders:{{range .rows}} {{sor_id}}[{{runs "orders" .sor_id}}]{{end}};
columns{{range columns "orders"}} {{.name}}{{end}};
filters{{range activeFilters "orders"}} {{.label}} {{.op}} {{.value}} <a href="{{.without}}">x</a>{{end}};
batches{{range batches "orders"}} {{.name}}{{range .fields}} {{.Name}}={{.Default}}{{end}}{{range .own}} own:{{.Name}}{{end}}{{end}};
views{{range savedViews "orders"}} {{.id}}:{{.name}}:{{.href}}:{{.shared}}:{{.mine}}:{{.by}}:{{.active}}{{end}};
all{{range listFields "orders"}} {{.name}}{{end}}</main>`
	if e := os.WriteFile(filepath.Join(dir, "pages", "orders.html"), []byte(page), 0o600); e != nil {
		t.Fatal(e)
	}
	return dir
}

// Set BK_LISTS_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestLists(t *testing.T) {
	o := bk.Options{Dir: listing(t), DatabaseURL: os.Getenv("BK_LISTS_TEST_DATABASE")}
	if o.DatabaseURL != "" {
		o.InitDatabase = true
		x, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
		o.InitDatabase = false
	}
	o.Identities = []bk.Identity{{Login: "ben", User: 2, Role: "seller", Secret: "ben"}, {Login: "books", User: 1, Role: "books", Secret: "books"}, {Login: "admin", User: 1, Role: "admin", Secret: "admin"}}
	a := open(t, o)
	a.token = "admin"
	order := func(name, day, user, price string) {
		a.do("POST", "/api/orders", `{"sor_name":"`+name+`","sor_date":"`+day+`","sor_usr_fk":`+user+`,"order_lines":[{"sol_prd_fk":2,"sol_quantity":1,"sol_price":`+price+`}]}`, 200)
	}
	order("=HYPERLINK(1)", "2026-02-01", "1", "50")
	order("Zürich, office", "2026-02-15", "2", "900")
	order("Paris office", "2026-03-31", "1", "1000.5")

	// Conditions on different fields narrow a list, and values of one widen it.
	list := func(q ...string) string {
		v := url.Values{}
		for i := 0; i < len(q); i += 2 {
			v.Add(q[i], q[i+1])
		}
		return a.get("/orders?" + v.Encode())
	}
	for _, c := range []struct {
		want string
		q    []string
	}{
		{"4 orders", nil},
		{"2 orders: 3", []string{"where", "sor_name:has:OFFICE"}},
		{"1 orders: 4", []string{"where", "sor_name:has:office", "where", "sor_total:gte:1000"}},
		{"2 orders: 1[confirm_order] 3", []string{"where", "sor_usr_fk:has:ben"}},
		{"2 orders: 2[confirm_order] 4", []string{"where", "sor_usr_fk:eq:1"}},
		{"2 orders: 2[confirm_order] 3", []string{"where", "sor_date:in:2026-02"}},
		{"2 orders: 1[confirm_order] 4", []string{"where", "sor_id:eq:1", "where", "sor_id:eq:4"}},
		// One of the conditions with the same number is enough.
		{"3 orders: 1[confirm_order] 2[confirm_order] 4", []string{"where", "1~sor_total:gte:1000", "where", "1~sor_total:lte:300"}},
		{"3 orders: 1[confirm_order] 3[confirm_order] 4", []string{"where", "1~sor_total:gte:1000", "where", "1~sor_usr_fk:eq:2"}},
		{"1 orders: 3", []string{"where", "1~sor_total:gte:1000", "where", "1~sor_usr_fk:eq:2", "where", "sor_name:has:rich"}},
		{"1 orders: 4", []string{"where", "1~sor_total:gte:1000", "where", "1~sor_usr_fk:eq:2", "where", "2~sor_date:in:2026-03", "where", "2~sor_name:eq:nothing"}},
		{"0 orders", []string{"where", "sor_status:not:Draft"}},
		{"0 orders", []string{"where", "sor_date:gte:nextMonthStart"}},
		{"4 orders: 2[confirm_order] 4[confirm_order] 1[confirm_order] 3", []string{"sort", "sor_usr_fk"}},
		{"4 orders: 1[confirm_order] 3[confirm_order] 2[confirm_order] 4", []string{"sort", "-sor_usr_fk"}},
	} {
		has(t, list(c.q...), c.want)
	}
	has(t, list("where", "sor_total:gte:900", "sor_usr_fk", "2"), "1 orders: 3", "Total at least $900.00", `href="/app/orders?sor_usr_fk=2"`, "is Ben", `href="/app/orders?where=sor_total%3Agte%3A900"`)
	// Programs and agents narrow a list with the same conditions.
	ids := func(q string, code int) string {
		var rows []map[string]any
		text := a.do("GET", "/api/orders"+q, "", code)
		if code != 200 {
			return text
		}
		if e := json.Unmarshal([]byte(text), &rows); e != nil {
			t.Fatal(e)
		}
		out := ""
		for _, x := range rows {
			out += fmt.Sprint(x["sor_id"], " ")
		}
		return out
	}
	for q, want := range map[string]string{
		"": "1 2 3 4 ", "?where=sor_name:has:OFFICE": "3 4 ", "?where=sor_name:has:office&limit=1": "3 ", "?where=sor_name:has:office&after=3": "4 ",
		"?where=sor_name:has:office&where=sor_total:gte:1000": "4 ", "?where=1~sor_total:gte:1000&where=1~sor_usr_fk:eq:2&limit=2": "1 3 ", "?where=sor_status:not:Draft": "",
	} {
		if got := ids(q, 200); got != want {
			t.Errorf("%s gives %q, not %q", q, got, want)
		}
	}
	ids("?where=sor_total:gte:lots", 422)
	ids("?where=sor_secret:eq:1", 422)
	ids("/1?where=sor_id:eq:1", 400)
	has(t, list("cols", "sor_date,sor_name,nothing"), "columns sor_date sor_name;", "all sor_date sor_name sor_status")
	has(t, list(), "columns sor_name sor_usr_fk sor_status sor_total;")
	// A condition that does not work must not quietly show everything.
	for _, bad := range []string{"sor_total:gte:lots", "sor_total:gte:NaN", "sor_name", "sor_name:has:", "sor_secret:eq:1", "sor_version:eq:1", "sor_status:eq:Gone", "sor_date:gte:soon", "sor_date:in:2026-13", "sor_status:has:Dr", "sor_name:missing:x", "0~sor_name:has:x", "1~", "x~sor_name:has:x", "1~sor_total:gte:lots", "1~2~sor_name:has:x"} {
		a.do("GET", "/orders?where="+url.QueryEscape(bad), "", 422)
		a.do("GET", "/export/orders?where="+url.QueryEscape(bad), "", 422)
	}
	// The form puts a condition beside the one it is opened from. The values of
	// one field go along, because they already are one condition.
	joined := func(q, want string) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "http://localhost/orders?"+q, nil)
		r.Header.Set("Authorization", "Bearer admin")
		a.h.ServeHTTP(w, r)
		to, e := url.Parse(w.Header().Get("Location"))
		if e != nil || w.Code != 303 || strings.Join(to.Query()["where"], " ") != want {
			t.Errorf("%s gives %d %s, want %s", q, w.Code, w.Header().Get("Location"), want)
		}
	}
	joined("where=sor_total:gte:900&where=sor_usr_fk:eq:1&filter=sor_name&op=has&value=x&either=1", "1~sor_name:has:x 1~sor_usr_fk:eq:1 sor_total:gte:900")
	joined("where=1~sor_total:gte:900&where=1~sor_usr_fk:eq:1&filter=sor_name&op=missing&either=0", "1~sor_name:missing 1~sor_total:gte:900 1~sor_usr_fk:eq:1")
	joined("where=1~sor_total:gte:900&where=sor_id:eq:1&where=sor_id:eq:2&filter=sor_name&op=has&value=x&either=2", "1~sor_total:gte:900 2~sor_id:eq:1 2~sor_id:eq:2 2~sor_name:has:x")
	joined("where=sor_total:gte:900&filter=sor_name&op=has&value=x&either=", "sor_name:has:x sor_total:gte:900")
	joined("where=sor_total:gte:900&filter=sor_name&op=has&value=x&either=7", "sor_name:has:x sor_total:gte:900")
	has(t, list("where", "1~sor_total:gte:900", "where", "sor_id:eq:4", "where", "1~sor_id:eq:1"), "Total at least $900.00", `>x</a> Order ID is 1 <a`, `where=1~sor_total%3Agte%3A900&amp;where=1~sor_id%3Aeq%3A1"`)
	has(t, a.get("/export/orders?cols=sor_date&where=1~sor_id:eq:3&where=1~sor_total:gte:1000"), "SOR-3,2026-02-15\r\nSOR-4,2026-03-31\r\n")
	// Plain forms work without a script.
	a.do("GET", "/orders?filter=sor_status&op=eq&value=Draft&value=Confirmed&page=3&q=x", "", 303)
	a.do("GET", "/orders?cols=sor_name&cols=sor_date", "", 303)

	// A file holds the same rows and columns, and no text runs as a formula.
	file := a.get("/export/orders?sort=sor_id")
	has(t, file, "\ufeffNumber,Name,", "SOR-1,Opening order,Ben,Draft,300.00\r\n", "SOR-2,'=HYPERLINK(1),Ada,Draft,50.00\r\n", `SOR-3,"Zürich, office",Ben,`, ",1000.50\r\n")
	has(t, a.get("/export/orders?cols=sor_date&where=sor_id:eq:3"), "Number,Date\r\nSOR-3,2026-02-15\r\n")
	a.do("GET", "/export/order_lines", "", 404)
	a.do("GET", "/export/none", "", 404)

	// A role gets the rows, actions and files of its own records.
	a.token = "ben"
	has(t, list(), "2 orders: 1[confirm_order] 3[confirm_order];", "batches confirm_order ship_order shp_date=")
	without(t, list(), "pay_order")
	file = a.get("/export/orders")
	has(t, file, "SOR-1,", "SOR-3,")
	without(t, file, "SOR-2", "SOR-4")
	has(t, a.get("/export/orders?where=sor_id:eq:2"), "Number,")
	without(t, a.get("/export/orders?where=sor_id:eq:2"), "SOR-2")
	a.do("GET", "/export/entries", "", 404)
	a.do("GET", "/export/saved_views", "", 404)

	// Every record is its own decision. One that no longer fits is named.
	each := func(name string, status int, form ...string) string {
		v := url.Values{}
		for i := 0; i < len(form); i += 2 {
			v.Add(form[i], form[i+1])
		}
		return post(t, a, "/api/actions/"+name+"/each", v, status)
	}
	out := each("confirm_order", 200, "_rows", "1:1", "_rows", "3:9", "_rows", "2:1")
	has(t, out, `"done":[{"id":1,"title":"SOR-1 Opening order"}]`, "SOR-3 Zürich, office", "changed since the list was loaded", `"title":"SOR-2"`, "not available")
	without(t, out, "HYPERLINK")
	each("confirm_order", 200, "_rows", "3:1")
	each("pay_order", 403, "_rows", "1:2")
	each("invoice_order", 403, "_rows", "1:2")
	each("confirm_order", 422)
	each("confirm_order", 422, "_rows", "1:2", "_rows", "1:2")
	each("confirm_order", 422, "_rows", "1:2", "sor_total", "5")
	// Lines that nobody chose go in full.
	out = each("ship_order", 200, "_rows", "1:2", "_rows", "3:2", "shp_date", "2026-04-01")
	has(t, out, `"failed":[]`, "SOR-1", "SOR-3")
	a.token = "admin"
	has(t, a.get("/api/shipments"), `"shp_sor_fk":1`, `"shp_sor_fk":3`, "2026-04-01")
	r := httptest.NewRequest("POST", "http://localhost/api/actions/confirm_order/each", strings.NewReader(`{"rows":[{"id":2,"version":1},{"id":4,"version":1}]}`))
	r.Header.Set("Authorization", "Bearer admin")
	if o.DatabaseURL != "" {
		r.Header.Set("Idempotency-Key", "confirm-both")
	}
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	has(t, w.Body.String(), `"failed":[]`)
	for _, id := range []string{"2", "4"} {
		a.do("POST", "/api/actions/invoice_order", `{"id":`+id+`,"version":2}`, 200)
	}
	// Each record gets its own suggested amount and the shared reference,
	// which must be unique here and so ends with the number of the record.
	has(t, list(), "pay_order pay_reference= own:pay_amount own:pay_date")
	has(t, each("pay_order", 200, "_rows", "2:3", "_rows", "4:3", "pay_reference", "Run 7"), `"failed":[]`)
	paid := a.get("/api/payments")
	has(t, paid, `"pay_amount":50,`, `"pay_amount":1000.5,`)
	has(t, paid, "Run 7-SOR-2", "Run 7-SOR-4")

	// A view belongs to the person who saved it until it is shared.
	save := func(path string, status int, form ...string) string {
		v := url.Values{}
		for i := 0; i < len(form); i += 2 {
			v.Add(form[i], form[i+1])
		}
		return post(t, a, path, v, status)
	}
	a.token = "ben"
	save("/views", 200, "name", "My offices", "page", "orders", "query", "where=sor_name:has:office&page=4")
	mine := "1:My offices:/orders?where=sor_name%3Ahas%3Aoffice:false:true:Ben:"
	has(t, list(), mine+"false")
	has(t, list("where", "sor_name:has:office"), mine+"true")
	save("/views", 422, "name", "", "page", "orders")
	save("/views", 422, "name", "Broken", "page", "orders", "query", "where=sor_total:gte:x")
	save("/views", 422, "name", "Closed page", "page", "entries")
	a.do("GET", "/views", "", 405)
	a.token = "admin"
	without(t, list(), "My offices")
	save("/views/1", 404, "remove", "yes")
	a.token = "ben"
	save("/views/1", 200, "shared", "yes")
	a.token = "admin"
	has(t, list(), "My offices", ":true:false:Ben")
	save("/views", 200, "name", "Large", "page", "orders", "query", "where=sor_total:gte:900", "shared", "yes")
	a.token = "ben"
	has(t, list(), "2:Large:", "true:false:Ada")
	save("/views/2", 404, "name", "Mine now")
	// The same name replaces the address, and removing hides the view.
	save("/views", 200, "name", "my OFFICES", "page", "orders", "query", "cols=sor_name")
	has(t, list(), "1:my OFFICES:/orders?cols=sor_name:true:true")
	save("/views/1", 200, "remove", "yes")
	without(t, list(), "OFFICES")
	a.token = "books"
	a.do("GET", "/api/saved_views", "", 404)
}
