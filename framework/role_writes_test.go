package binnenkern_test

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// roleApp is the books fixture with pages, and with direct writes for sellers.
func roleApp(t *testing.T, seller map[string]any) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata/books")); err != nil {
		t.Fatal(err)
	}
	change := func(name string, edit func(v any)) {
		b, err := os.ReadFile(filepath.Join(dir, name))
		var v any
		if err == nil {
			err = json.Unmarshal(b, &v)
		}
		if err != nil {
			t.Fatal(err)
		}
		edit(v)
		if b, err = json.Marshal(v); err == nil {
			err = os.WriteFile(filepath.Join(dir, name), b, 0600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	change("app.json", func(v any) {
		p := v.(map[string]any)["Policies"].(map[string]any)["seller"].(map[string]any)
		p["Shared"] = []string{"users", "products"}
		for k, x := range seller {
			p[k] = x
		}
	})
	change("registry.json", func(v any) {
		for _, r := range v.([]any) {
			for _, f := range r.(map[string]any)["fields"].([]any) {
				if f := f.(map[string]any); f["name"] == "sor_date" {
					f["private"] = true
				}
			}
		}
	})
	for name, body := range map[string]string{
		"orders/index.html": `<main source="orders" live>{{range .rows}}<p>{{.sor_name}}</p>{{end}}{{if may "create" "orders"}}<a>New order</a>{{end}}{{if may "open" "entries"}}<a>Journal</a>{{end}}</main>`,
		"orders/[id].html":  `<main source="orders" record=":id" live><h1>{{.sor_name}}</h1><i>date {{.sor_date}}</i>{{if editable "orders" .id}}<b>editing</b>{{end}}{{range lines "order_lines" .id}}<p>{{.sol_name}} on {{with .links.sol_lac_fk}}{{.lac_name}}{{end}}</p>{{end}}{{range related "inv_sor_fk" .id}}<p>invoice</p>{{end}}{{len (rows "entries")}} entries{{len (lines "entry_lines" 1)}}</main>`,
		"entries.html":      `<main source="entries" live>all entries</main>`,
		"invoices.html":     `<main source="invoices" live>all invoices</main>`,
		"desk.html":         `<main live>{{range rows "orders"}}{{range commands "orders" .sor_id}}<p>{{.label}}</p>{{end}}{{end}}{{(principal).Login}} <a class="x" data-open href="/entries/1">JRN-1</a> <a data-open href="/orders/1?tab=edit">SOR-1</a> <a href="/help">Help</a></main>`,
	} {
		file := filepath.Join(dir, "pages", name)
		err := os.MkdirAll(filepath.Dir(file), 0700)
		if err == nil {
			err = os.WriteFile(file, []byte(body), 0600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "public"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "public", "app.css"), []byte("body{}"), 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

var team = []bk.Identity{
	{Login: "ada", User: 1, Role: "admin", Secret: "ada"},
	{Login: "ben", User: 2, Role: "seller", Secret: "ben"},
	{Login: "cat", User: 1, Role: "books", Secret: "cat"},
}

func (a *suite) status(method, path, body string) int {
	r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+a.token)
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	return w.Code
}

func TestRolePages(t *testing.T) {
	a := open(t, bk.Options{Dir: roleApp(t, map[string]any{"Pages": []string{"orders", "desk"}, "Create": []string{"orders"}, "Edit": []string{"orders"}}), Identities: team})
	a.token = "ada"
	a.do("POST", "/api/orders", `{"sor_name":"Private deal","sor_usr_fk":1,"order_lines":[{"sol_prd_fk":1}]}`, 200)
	has(t, a.get("/orders"), "Private deal", "Opening order", "New order", "Journal")
	has(t, a.get("/orders/1"), "date 2026", "on Services")

	a.token = "ben"
	page := a.get("/orders")
	has(t, page, "Opening order", "New order", "/live.js")
	without(t, page, "Private deal", "Journal")
	// Hidden fields, hidden links and hidden documents are empty, not errors.
	page = a.get("/orders/1")
	has(t, page, "<h1>Opening order</h1>", "date </i>", "editing", "<p>Setup on </p>", "0 entries0")
	without(t, page, "2026-01-05", "Services")
	has(t, a.get("/desk"), "Confirm order", "ben", `<a class="x">JRN-1</a>`, `<a data-open href="/app/orders/1?tab=edit">`, `href="/app/help"`)
	has(t, a.do("GET", "/", "", 302), "")
	a.get("/static/app.css")
	a.do("GET", "/orders/2", "", 404)
	without(t, a.get("/work"), "Private deal")
	for _, path := range []string{"/entries", "/invoices", "/studio", "/api/snapshot", "/api/orders/2", "/activity?resource=orders&id=1"} {
		if code := a.status("GET", path, ""); code != 403 && code != 404 {
			t.Fatalf("%s returned %d", path, code)
		}
	}

	// A role without pages keeps the plain workspace, and gets no assets.
	a.token = "cat"
	without(t, a.get("/entries"), "all entries")
	a.do("GET", "/static/app.css", "", 404)
}

func TestRoleWrites(t *testing.T) {
	a := open(t, bk.Options{Dir: roleApp(t, map[string]any{"Create": []string{"orders"}, "Edit": []string{"orders"}}), Identities: team})
	a.token = "ada"
	a.do("POST", "/api/orders", `{"sor_name":"Private deal","sor_usr_fk":1,"order_lines":[{"sol_prd_fk":1}]}`, 200)
	revision := a.get("/api/revision")

	a.token = "ben"
	tools := a.rpc("tools/list", "{}")
	has(t, tools, "create_orders", "update_orders")
	without(t, tools, "create_products", "update_users", "create_order_lines")
	for _, c := range []struct {
		method, path, body string
		status             int
	}{
		// Only the listed records, and only what this role can see.
		{"POST", "/api/products", `{"prd_name":"Free","prd_price":0}`, 403},
		{"PATCH", "/api/products/1", `{"prd_version":1,"prd_price":0}`, 403},
		{"PATCH", "/api/users/2", `{"usr_version":1,"usr_name":"Boss"}`, 403},
		{"POST", "/api/order_lines", `{"sol_sor_fk":1,"sol_name":"Loose","sol_price":1}`, 403},
		{"PATCH", "/api/orders/2", `{"sor_version":1,"sor_name":"Mine"}`, 404},
		{"PATCH", "/api/orders/1", `{"sor_version":1,"sor_date":"2027-01-01"}`, 422},
		{"PATCH", "/api/orders/1", `{"sor_version":1,"sor_total":1}`, 422},
		{"PATCH", "/api/orders/1", `{"sor_version":1,"sor_status":"Confirmed"}`, 422},
		{"PATCH", "/api/orders/1", `{"sor_version":1,"order_lines":[{"sol_id":2}]}`, 422},
		{"PATCH", "/api/orders/1", `{"sor_version":1,"order_lines":[{"sol_id":1,"sol_lac_fk":4000}]}`, 422},
		// Nobody creates an order for a colleague or gives one away.
		{"POST", "/api/orders", `{"sor_name":"For Ada","sor_usr_fk":1,"order_lines":[{"sol_prd_fk":1}]}`, 403},
		{"PATCH", "/api/orders/1", `{"sor_version":1,"sor_usr_fk":1}`, 403},
		{"POST", "/api/batch", `{"revision":1,"changes":[{"route":"orders","id":1,"note":"x"}]}`, 403},
	} {
		if code := a.status(c.method, c.path, c.body); code != c.status {
			t.Errorf("%s %s %s returned %d, wanted %d", c.method, c.path, c.body, code, c.status)
		}
	}
	post(t, a, "/actions/orders/1", url.Values{"_action": {"note"}, "_text": {"Hello"}}, 403)
	post(t, a, "/actions/orders", url.Values{"_action": {"bulk"}, "_rows": {"1:1"}, "sor_name": {"All"}}, 403)
	if got := a.get("/api/revision"); got != revision {
		t.Fatal("a refused write was stored")
	}

	// Terms come from records the role cannot open, such as the account.
	form := url.Values{"sor_name": {"Racks"}, "sor_usr_fk": {"2"}, "order_lines": {""}, "order_lines[0][sol_prd_fk]": {"1"}, "order_lines[0][sol_quantity]": {"2"}}
	calculate := url.Values{"_resource": {"orders"}}
	for k, v := range form {
		calculate[k] = v
	}
	preview := post(t, a, "/query/calculate", calculate, 200)
	has(t, preview, `"text":"$39.98"`, `"problem":""`)
	without(t, preview, "sor_date")
	calculate["order_lines[0][sol_lac_fk]"] = []string{"4000"}
	has(t, post(t, a, "/query/calculate", calculate, 200), "record not found")
	calculate["_id"] = []string{"2"}
	post(t, a, "/query/calculate", calculate, 404)
	post(t, a, "/query/calculate", url.Values{"_resource": {"products"}}, 403)
	saved := post(t, a, "/actions/orders", form, 200)
	has(t, saved, `"sor_id":3`, `"sor_net":39.98`, `"sol_lac_fk":4000`)
	without(t, saved, "sor_date")
	has(t, a.do("PATCH", "/api/orders/3", `{"sor_version":1,"order_lines":[{"sol_id":3,"sol_quantity":1,"sol_lac_fk":4000},{"sol_prd_fk":2}]}`, 200), `"sor_net":169.99`)
	a.do("PATCH", "/api/orders/3", `{"sor_version":1,"sor_name":"Late"}`, 409)
	has(t, a.rpc("tools/call", `{"name":"create_orders","arguments":{"sor_name":"By an agent","sor_usr_fk":2,"order_lines":[{"sol_prd_fk":2}]}}`), "By an agent")
	has(t, a.do("POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"update_orders","arguments":{"sor_id":2,"sor_version":1,"sor_name":"Mine"}}}`, 200), "record not found", `"isError":true`)

	// The books role has no direct writes at all.
	a.token = "cat"
	a.do("POST", "/api/orders", `{"sor_name":"X","sor_usr_fk":1}`, 403)
	a.do("POST", "/api/entries", `{"jrn_name":"X"}`, 403)
	post(t, a, "/query/calculate", url.Values{"_resource": {"entries"}}, 403)
}

func TestRoleAccessDefinitions(t *testing.T) {
	for name, bad := range map[string]map[string]any{
		"hidden page":     {"Pages": []string{"entries"}},
		"reserved page":   {"Pages": []string{"studio"}},
		"hidden record":   {"Create": []string{"entries"}},
		"unknown record":  {"Edit": []string{"nothing"}},
		"document line":   {"Edit": []string{"order_lines"}},
		"workflow record": {"Shared": []string{"users", "products", "invoices"}, "Create": []string{"invoices"}},
	} {
		if a, err := bk.Open(bk.Options{Dir: roleApp(t, bad)}); err == nil {
			a.Close()
			t.Errorf("accepted a %s", name)
		} else if !strings.Contains(err.Error(), "role seller cannot") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A role can type what it never reads back, such as the number of a gift card.
func TestRoleEnters(t *testing.T) {
	a := open(t, bk.Options{Dir: roleApp(t, map[string]any{"Create": []string{"orders"}, "Edit": []string{"orders"}, "Hidden": map[string]any{"orders": []string{"sor_date"}}, "Enters": map[string]any{"orders": []string{"sor_date"}}}), Identities: team})
	date := func() string {
		a.token = "ada"
		text := a.get("/api/orders/1")
		a.token = "ben"
		return text
	}
	a.token = "ben"
	without(t, a.do("PATCH", "/api/orders/1", `{"sor_version":1,"sor_date":"2027-01-02"}`, 200), "sor_date", "2027")
	has(t, date(), `"sor_date":"2027-01-02"`)
	// Its form is empty, because it could not show what was there.
	a.do("PATCH", "/api/orders/1", `{"sor_version":2,"sor_name":"Renamed","sor_date":""}`, 200)
	a.do("POST", "/actions/orders/1", "sor_version=3&sor_date=&sor_name=Again", 303)
	has(t, date(), `"sor_date":"2027-01-02"`, "Again")
	a.do("PATCH", "/api/orders/1", `{"sor_version":4,"sor_name":"Once more","sor_date":null}`, 200)
	has(t, date(), `"sor_date":"2027-01-02"`, "Once more")
	a.do("POST", "/actions/orders/1", "sor_version=5&sor_date=2027-03-04", 303)
	has(t, date(), `"sor_date":"2027-03-04"`)
	a.do("PATCH", "/api/orders/1", `{"sor_version":6,"sor_total":1}`, 422)
	for _, path := range []string{"/api/orders", "/api/orders/1", "/api/orders?sor_date=2027-03-04", "/api/fields"} {
		without(t, a.get(path), "sor_date", "2027-03")
	}
}
