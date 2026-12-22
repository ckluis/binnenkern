package binnenkern_test

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// Set BK_THEN_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestSaveAndRun(t *testing.T) {
	o := bk.Options{Dir: quoting(t, func(app map[string]any) {
		seller := app["Policies"].(map[string]any)["seller"].(map[string]any)
		seller["Create"], seller["Edit"] = []any{"orders"}, []any{"orders"}
		seller["Shared"] = []any{"users", "products"}
		app["Actions"].(map[string]any)["take_order"] = map[string]any{"Description": "Confirm and invoice.", "Resource": "orders", "Require": map[string]any{"sor_status": "Draft"}, "Set": map[string]any{"sor_status": "Confirmed"}}
		app["Lifecycles"].(map[string]any)["sor_status"].(map[string]any)["Via"].(map[string]any)["Confirmed"] = []any{"confirm_order", "take_order"}
		app["Workflows"].(map[string]any)["take_order"] = map[string]any{"Resource": "orders", "On": "take_order", "Steps": []any{map[string]any{"Do": "invoice_order"}}}
		app["Prints"].(map[string]any)["orders"].(map[string]any)["Paper"] = "80mm"
	}), DatabaseURL: os.Getenv("BK_THEN_TEST_DATABASE")}
	if o.DatabaseURL != "" {
		o.InitDatabase = true
		x, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
		o.InitDatabase = false
	}
	o.Identities = []bk.Identity{{Login: "ben", User: 2, Role: "seller", Secret: "ben"}, {Login: "admin", User: 1, Role: "admin", Secret: "admin"}}
	a := open(t, o)
	a.token = "ben"
	order := `{"sor_name":"Chair","sor_date":"2026-02-01","sor_usr_fk":2,"order_lines":[{"sol_prd_fk":2,"sol_quantity":1,"sol_price":50}]}`

	// One request writes the order down and confirms it.
	has(t, a.do("POST", "/api/orders?then=confirm_order", order, 200), `"sor_id":2`, `"sor_status":"Confirmed"`)
	// What the role may not run, what is for other records and what asks for
	// more is refused, and then the order is not there either.
	a.do("POST", "/api/orders?then=invoice_order", order, 403)
	a.do("POST", "/api/orders?then=record_payment", order, 403)
	a.do("POST", "/api/orders?then=nothing", order, 403)
	has(t, a.do("POST", "/api/orders?then=ship_order", order, 422), "asks for more")
	has(t, a.do("PATCH", "/api/orders/2?then=confirm_order", `{"sor_version":2}`, 422), "named action")
	a.do("GET", "/api/orders/3", "", 404)
	has(t, a.get("/api/orders/2"), `"sor_name":"Chair"`)

	// The workflow of the action runs in the same step.
	a.token = "admin"
	has(t, a.do("POST", "/api/orders?then=take_order", order, 200), `"sor_id":3`, `"sor_status":"Invoiced"`)
	if made := a.get("/api/invoices"); strings.Count(made, `"inv_id":`) != 1 {
		t.Fatal(made)
	}
	a.do("PATCH", "/api/orders/1?then=confirm_order", `{"sor_version":9}`, 409)
	has(t, a.do("PATCH", "/api/orders/1?then=confirm_order", `{"sor_version":1,"sor_name":"Opening"}`, 200), "Confirmed", `"sor_name":"Opening"`)

	// A form and an assistant name the action in their own way.
	a.token = "ben"
	form := "sor_name=Lamp&sor_date=2026-02-02&sor_usr_fk=2&order_lines=yes&order_lines[0][sol_prd_fk]=2&order_lines[0][sol_quantity]=1&order_lines[0][sol_price]=20&_then=confirm_order"
	a.do("POST", "/actions/orders", form, 303)
	has(t, a.get("/api/orders/4"), "Lamp", "Confirmed")
	has(t, a.rpc("tools/list", "{}"), `"then":{"description"`, `"enum":["confirm_order"]`)
	has(t, a.rpc("tools/call", `{"name":"create_orders","arguments":`+strings.Replace(order, "{", `{"then":"confirm_order",`, 1)+`}`), "Confirmed")
	has(t, a.get("/openapi.json"), `"name":"then"`)

	// A request that is sent again is answered once, with or without a database.
	again := func(key, name string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://localhost/actions/orders", strings.NewReader(strings.Replace(form, "Lamp", name, 1)))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Accept", "application/json")
		r.Header.Set("Authorization", "Bearer ben")
		r.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		return w
	}
	has(t, again("one", "Rug").Body.String(), `"sor_id":6`)
	if w := again("one", "Rug"); w.Code != 200 || w.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatal(w.Code, w.Body)
	}
	if w := again("one", "Other"); w.Code != 409 {
		t.Fatal(w.Code, w.Body)
	}
	a.do("GET", "/api/orders/7", "", 404)

	// A receipt is one page from a roll, as long as it needs to be.
	page := a.get("/app/print/orders/2?paper=A4")
	has(t, page, "/print.css?paper=80mm", ">58mm</a>")
	without(t, page, ">Letter</a>")
	has(t, a.get("/print.css?paper=80mm"), "size:80mm auto", "--paper:80mm")
	without(t, a.get("/print.css?paper=80mm"), "counter(pages)", "margin:16mm")
	pdf := a.get("/app/print/orders/2?pdf=1&paper=58mm")
	has(t, pdf, "/Count 1", "MediaBox[0 0 164.41 ")
}
