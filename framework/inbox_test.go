package binnenkern_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// waiting adds an inbox, figures and marks to the list fixture.
func waiting(t *testing.T, change func(app map[string]any)) string {
	t.Helper()
	dir := listing(t)
	decode := func(s string) (v any) {
		if e := json.Unmarshal([]byte(s), &v); e != nil {
			t.Fatal(e)
		}
		return v
	}
	rewrite := func(name string, v any, change func()) {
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
	var model []any
	rewrite("registry.json", &model, func() {
		model = append(model, decode(`{"route":"marks","table":"mark_ibm","fields":[
			{"name":"ibm_id","label":"Mark ID","type":"integer","description":"Mark ID."},
			{"name":"ibm_version","label":"Version","type":"integer","description":"Version."},
			{"name":"ibm_usr_fk","label":"Person","type":"integer","description":"Person."},
			{"name":"ibm_item","label":"Item","type":"string","description":"Item."},
			{"name":"ibm_read","label":"Read","type":"boolean","description":"Read."},
			{"name":"ibm_until","label":"Until","type":"date","description":"Until.","optional":true}]}`))
	})
	app := map[string]any{}
	rewrite("app.json", &app, func() {
		app["Views"].(map[string]any)["orders"].(map[string]any)["draft"] = decode(`[{"Field":"sor_status","Op":"eq","Values":["Draft"]}]`)
		app["Actions"].(map[string]any)["confirm_order"].(map[string]any)["DifferentFrom"] = "sor_usr_fk"
		app["Inbox"] = decode(`{"Marks":{"Resource":"marks","Person":"ibm_usr_fk","Item":"ibm_item","Read":"ibm_read","Until":"ibm_until"},"Sources":[
			{"Name":"drafts","Label":"Orders to confirm","Resource":"orders","Scope":"draft","Actions":["confirm_order"],"Due":"sor_date","Detail":"sor_usr_fk"},
			{"Name":"mine","Label":"My drafts","Resource":"orders","Scope":"draft","Owner":"sor_usr_fk","Due":"sor_date","Ahead":0},
			{"Name":"unpaid","Label":"Invoices to collect","Resource":"invoices","Scope":"open","Actions":["record_payment"],"Value":"inv_due"}]}`)
		app["Homes"] = decode(`{"admin":[{"Label":"Drafts","Resource":"orders","Scope":"draft","Sum":"sor_total"}],"seller":[{"Label":"My drafts","Resource":"orders","Scope":"draft","Owner":"sor_usr_fk","Alert":true}]}`)
		if change != nil {
			change(app)
		}
	})
	page := `<main id="app" live>{{(inbox).count}} waiting, {{(inbox).unread}} new:{{range (inbox).items}} {{.key}}={{.when}}={{.detail}}{{end}}; figures{{range figures}} {{.label}} {{.value}} of {{.count}} at {{.href}} {{.alert}}{{end}}; {{tally "orders" "draft"}} {{tallied "orders" "draft" "sor_total"}}</main>`
	if e := os.WriteFile(filepath.Join(dir, "pages", "desk.html"), []byte(page), 0o600); e != nil {
		t.Fatal(e)
	}
	if e := os.MkdirAll(filepath.Join(dir, "pages", "orders"), 0o755); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dir, "pages", "orders", "[id].html"), []byte(`<main source="orders" record=":id" live>{{sor_name}}</main>`), 0o600); e != nil {
		t.Fatal(e)
	}
	return dir
}

// Set BK_INBOX_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestInbox(t *testing.T) {
	o := bk.Options{Dir: waiting(t, func(app map[string]any) {
		seller := app["Policies"].(map[string]any)["seller"].(map[string]any)
		seller["Pages"], seller["Home"] = []any{"orders", "desk"}, "desk"
	}), DatabaseURL: os.Getenv("BK_INBOX_TEST_DATABASE")}
	if o.DatabaseURL != "" {
		o.InitDatabase = true
		x, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
		o.InitDatabase = false
	}
	o.Identities = []bk.Identity{{Login: "ben", User: 2, Role: "seller", Secret: "ben"}, {Login: "ada", User: 1, Role: "seller", Secret: "ada"}, {Login: "books", User: 1, Role: "books", Secret: "books"}, {Login: "admin", User: 1, Role: "admin", Secret: "admin"}}
	a := open(t, o)
	a.token = "admin"
	soon := time.Now().UTC().AddDate(0, 0, 3).Format(time.DateOnly)
	a.do("POST", "/api/orders", `{"sor_name":"Later order","sor_date":"`+soon+`","sor_usr_fk":2,"order_lines":[{"sol_prd_fk":2,"sol_quantity":1,"sol_price":50}]}`, 200)
	a.do("POST", "/api/orders", `{"sor_name":"Own order","sor_date":"2026-01-09","sor_usr_fk":1,"order_lines":[{"sol_prd_fk":2,"sol_quantity":1,"sol_price":70}]}`, 200)

	// Nobody is asked to confirm an order of their own, and the most urgent
	// item comes first.
	has(t, a.get("/desk"), "3 waiting, 3 new: drafts/1=late=Ben mine/3=late= drafts/2=soon=Ben;", "Drafts $420 of 3 at /orders?scope=draft false", "; 3 420")
	a.token = "ben"
	has(t, a.get("/desk"), "1 waiting, 1 new: mine/1=late=;", "My drafts 2 of 2 at /orders?scope=draft&amp;sor_usr_fk=2 true", "; 2 350")
	has(t, a.do("GET", "/api/inbox", "", 200), `"number":"SOR-1"`, `"href":"/orders/1"`, `"count":1`)
	a.token = "books"
	has(t, a.do("GET", "/api/inbox", "", 200), `"count":0`)

	mark := func(do, item, until string, want int) string {
		t.Helper()
		r := httptest.NewRequest("POST", "http://localhost/api/inbox", strings.NewReader("do="+do+"&item="+item+"&until="+until))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Authorization", "Bearer "+a.token)
		r.Header.Set("Accept", "application/json")
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", do, item, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	a.token = "admin"
	has(t, mark("read", "drafts/1", "", 200), `"done":1`)
	has(t, mark("read", "drafts/1", "", 200), `"done":0`)
	has(t, a.get("/desk"), "3 waiting, 2 new")
	mark("unread", "drafts/1", "", 200)
	has(t, a.get("/desk"), "3 waiting, 3 new")
	// An item that is put off comes back as something new.
	mark("read", "drafts/1", "", 200)
	mark("snooze", "drafts/1", "2026-01-01", 422)
	mark("snooze", "drafts/1", "whenever", 422)
	has(t, mark("snooze", "drafts/1", "nextMonthStart", 200), `"done":1`)
	mark("snooze", "drafts/1", soon, 200)
	has(t, a.get("/desk"), "2 waiting, 2 new: mine/3")
	has(t, a.do("GET", "/api/inbox", "", 200), `"until":"`+soon+`"`)
	mark("wake", "drafts/1", "", 200)
	has(t, a.get("/desk"), "3 waiting, 3 new: drafts/1")
	// The marks of one person say nothing about another, and only what waits
	// can be marked.
	mark("snooze", "mine/3", soon, 200)
	has(t, mark("read", "unpaid/9", "", 200), `"done":0`)
	mark("steal", "drafts/1", "", 422)
	mark("read", "", "", 200)
	a.token = "ben"
	has(t, a.get("/desk"), "1 waiting, 1 new")
	has(t, mark("read", "drafts/1", "", 200), `"done":0`)
	a.do("GET", "/api/marks", "", 404)

	// The item goes away with the work.
	a.token = "admin"
	a.do("POST", "/api/actions/confirm_order", `{"id":1,"version":1}`, 200)
	has(t, a.get("/desk"), "1 waiting, 1 new: drafts/2")
	r := httptest.NewRequest("POST", "http://localhost/api/inbox", strings.NewReader("do=read&item=drafts/2"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Authorization", "Bearer admin")
	r.Header.Set("Referer", "http://localhost/app/desk")
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/app/desk" {
		t.Fatalf("form %d %s", w.Code, w.Header().Get("Location"))
	}

	// The command menu names what a record allows, and why something is not.
	has(t, a.do("GET", "/api/commands?resource=orders&id=1", "", 200), `"number":"SOR-1"`, `"label":"Ship order"`, `"name":"confirm_order"`, "Not possible while status is Confirmed.")
	// What does not fit now comes after what does.
	if first := a.do("GET", "/api/commands?resource=orders&id=1", "", 200); strings.Index(first, `"name":"ship_order"`) > strings.Index(first, `"name":"confirm_order"`) {
		t.Fatalf("an action that does not fit comes before one that does: %s", first)
	}
	has(t, a.do("GET", "/api/commands?q=sor-3", "", 200), `"title":"Own order"`)
	has(t, a.do("GET", "/api/commands?q=LATER", "", 200), `"href":"/orders/2"`)
	a.do("GET", "/api/commands?resource=orders&id=99", "", 404)
	a.do("POST", "/api/commands", "{}", 405)
	a.token = "ben"
	menu := a.do("GET", "/api/commands?resource=orders&id=1&q=order", "", 200)
	has(t, menu, `"name":"ship_order"`, "Later order")
	if strings.Contains(menu, "pay_order") || strings.Contains(menu, "Own order") {
		t.Fatalf("the menu shows what this role cannot see: %s", menu)
	}
	a.do("GET", "/api/commands?resource=orders&id=3", "", 404)
	has(t, a.do("POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"inbox","arguments":{}}}`, 200), `\"marks\":true`, `\"count\":0`)
}

func TestInboxWorkspace(t *testing.T) {
	o := bk.Options{Dir: waiting(t, func(app map[string]any) {
		app["home"] = "/desk"
		seller := app["Policies"].(map[string]any)["seller"].(map[string]any)
		delete(seller, "Pages")
		delete(seller, "Home")
	}), Identities: []bk.Identity{{Login: "ben", User: 2, Role: "seller", Secret: "ben"}}}
	a := open(t, o)
	a.token = "ben"
	// A role without pages starts with what waits, even when the start page of
	// the application is not a list.
	has(t, a.get("/"), "Waiting for you", "My drafts", "Late · 2026-01-05")
}

func TestInboxDefinitions(t *testing.T) {
	for want, change := range map[string]func(app map[string]any){
		"invalid inbox source": func(app map[string]any) { source(app)["Scope"] = "nothing" },
		"names action":         func(app map[string]any) { source(app)["Actions"] = []any{"record_payment"} },
		"needs a page":         func(app map[string]any) { source(app)["Link"] = "https://example.com" },
		"unknown field":        func(app map[string]any) { source(app)["Link"] = "/orders/{sor_none}" },
		"invalid field":        func(app map[string]any) { source(app)["Due"] = "sor_name" },
		"inbox marks through": func(app map[string]any) {
			app["Policies"].(map[string]any)["books"].(map[string]any)["Shared"] = []any{"accounts", "entries", "invoices", "marks"}
		},
		"unknown role": func(app map[string]any) {
			app["Homes"].(map[string]any)["nobody"] = []any{map[string]any{"Label": "x", "Resource": "orders"}}
		},
		"invalid figure": func(app map[string]any) {
			app["Homes"].(map[string]any)["admin"] = []any{map[string]any{"Label": "x", "Resource": "orders", "Sum": "sor_name"}}
		},
	} {
		if _, e := bk.Open(bk.Options{Dir: waiting(t, change)}); e == nil || !strings.Contains(e.Error(), want) {
			t.Errorf("want %q, got %v", want, e)
		}
	}
}
func source(app map[string]any) map[string]any {
	return app["Inbox"].(map[string]any)["Sources"].([]any)[0].(map[string]any)
}
