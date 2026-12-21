package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

func post(t *testing.T, a *suite, path string, form url.Values, status int) string {
	t.Helper()
	r := httptest.NewRequest("POST", "http://localhost"+path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Accept", "application/json")
	if a.token != "" {
		r.Header.Set("Authorization", "Bearer "+a.token)
	}
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s returned %d, wanted %d: %.300s", path, w.Code, status, w.Body.String())
	}
	return w.Body.String()
}
func without(t *testing.T, s string, words ...string) {
	t.Helper()
	for _, w := range words {
		if strings.Contains(s, w) {
			t.Fatalf("unexpected %q in %.400s", w, s)
		}
	}
}

// One order runs from draft to paid through every surface that can write it.
// Set BK_LINES_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestDocumentLines(t *testing.T) {
	o := bk.Options{Dir: "testdata/books", DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE")}
	if o.DatabaseURL != "" {
		o.InitDatabase = true
		x, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
		o.InitDatabase = false
	}
	o.Identities = []bk.Identity{
		{Login: "ada", User: 1, Role: "admin", Secret: "ada"},
		{Login: "ben", User: 2, Role: "seller", Secret: "ben"},
		{Login: "cat", User: 1, Role: "books", Secret: "cat"},
	}
	a := open(t, o)
	a.token = "ada"
	has(t, a.get("/api/orders/1"), `"sor_total":300`, `"order_lines":[{`)

	// Product terms are copied, amounts are exact and rounded once per line.
	has(t, a.do("POST", "/api/orders", `{"sor_name":"Racks","sor_usr_fk":1,"order_lines":[
		{"sol_prd_fk":1,"sol_quantity":3,"sol_discount":12.5},{"sol_prd_fk":2},{"sol_name":"Freight","sol_price":0.1,"sol_quantity":3}]}`, 200),
		`"sol_name":"Rack"`, `"sol_net":52.47`, `"sol_tax":4.66`, `"sol_net":0.3`, `"sor_net":202.77`, `"sor_total":207.43`, `"sor_status":"Draft"`)
	revision := a.get("/api/revision")

	// Refusals leave the document as it was.
	a.do("POST", "/api/orders", `{"sor_name":"Empty","sor_usr_fk":1}`, 422)
	a.do("POST", "/api/orders", `{"sor_name":"Set total","sor_usr_fk":1,"sor_total":1,"order_lines":[{"sol_prd_fk":1}]}`, 422)
	a.do("POST", "/api/order_lines", `{"sol_sor_fk":2,"sol_name":"Loose","sol_price":1}`, 422)
	a.do("PATCH", "/api/order_lines/2", `{"sol_price":1,"sol_version":1}`, 422)
	has(t, a.do("PATCH", "/api/orders/2", `{"sor_version":1,"order_lines":[{"sol_id":1}]}`, 422), "line 1 does not belong")
	has(t, a.do("PATCH", "/api/orders/2", `{"sor_version":1,"order_lines":[{"sol_id":2},{"sol_name":"No price"}]}`, 422), "line 2 requires sol_price")
	has(t, a.do("PATCH", "/api/orders/2", `{"sor_version":1,"order_lines":[]}`, 422), "at least 1 line")
	if got := a.get("/api/revision"); got != revision {
		t.Fatal("a refused document was stored")
	}

	// A preview uses the same rules and stores nothing.
	form := url.Values{"_resource": {"orders"}, "_id": {"2"}, "sor_version": {"1"}, "sor_name": {"Racks"}, "order_lines": {""},
		"order_lines[0][sol_id]": {"2"}, "order_lines[0][sol_quantity]": {"10"},
		"order_lines[4][sol_prd_fk]": {"2"}, "order_lines[4][sol_price]": {""}, "order_lines[4][sol_quantity]": {"1"},
		"order_lines[7][sol_name]": {""}, "order_lines[7][sol_quantity]": {"1"}}
	has(t, post(t, a, "/query/calculate", form, 200), `"text":"$174.91"`, `"_row":4`, `"sol_price":{"input":"150.00","text":"$150.00"}`, `"sol_rate":{"input":"8.875"`, `"problem":""`)
	if got := a.get("/api/revision"); got != revision {
		t.Fatal("a preview was stored")
	}

	// The browser form replaces the lines: one changed, one added, two removed.
	form.Del("_resource")
	form.Del("_id")
	var saved struct {
		Version float64 `json:"sor_version"`
		Total   float64 `json:"sor_net"`
		Lines   []struct {
			ID       int `json:"sol_id"`
			Position int `json:"sol_position"`
		} `json:"order_lines"`
	}
	if e := json.Unmarshal([]byte(post(t, a, "/actions/orders/2", form, 200)), &saved); e != nil {
		t.Fatal(e)
	}
	if saved.Version != 2 || saved.Total != 324.91 || len(saved.Lines) != 2 || saved.Lines[1].ID != 5 || saved.Lines[1].Position != 2 {
		t.Fatal("unexpected document", saved)
	}
	post(t, a, "/actions/orders/2", form, 409)
	a.do("GET", "/api/order_lines/3", "", 404)
	// A removed identifier is never given to another line.
	a.do("PATCH", "/api/orders/2", `{"sor_version":2,"order_lines":[{"sol_id":2}]}`, 200)
	has(t, a.do("PATCH", "/api/orders/2", `{"sor_version":3,"order_lines":[{"sol_id":2},{"sol_prd_fk":2},{"sol_prd_fk":1,"sol_lac_fk":4100}]}`, 200), `"sol_lac_fk":4100`, `"sol_id":6`, `"sol_id":7`)
	if o.DatabaseURL != "" {
		// A second process that saw the earlier lines must drop them as well.
		b := open(t, o)
		b.token = "ada"
		a.do("PATCH", "/api/orders/2", `{"sor_version":4,"order_lines":[{"sol_id":2},{"sol_id":6}]}`, 200)
		without(t, b.get("/api/orders/2"), `"sol_id":7`)
		has(t, b.do("PATCH", "/api/orders/2", `{"sor_version":5,"sor_name":"Rack rollout"}`, 200), `"sor_total":340.43`)
	} else {
		a.do("PATCH", "/api/orders/2", `{"sor_version":4,"order_lines":[{"sol_id":2},{"sol_id":6}]}`, 200)
		a.do("PATCH", "/api/orders/2", `{"sor_version":5,"sor_name":"Rack rollout"}`, 200)
	}

	// Confirmation closes the draft, invoicing copies it and posts one entry.
	a.do("POST", "/api/actions/confirm_order", `{"id":2,"version":6}`, 200)
	a.do("PATCH", "/api/orders/2", `{"sor_version":7,"order_lines":[{"sol_id":2}]}`, 422)
	a.do("POST", "/api/actions/invoice_order", `{"id":2,"version":7}`, 200)
	has(t, a.get("/api/invoices/1"), `"inv_total":340.43`, `"inv_due":340.43`, `"ivl_name":"Sales tax"`)
	has(t, a.get("/api/entries/1"), `"jln_credit":15.52`, `"jln_credit":174.91`, `"jln_credit":150`, `"jrn_total":340.43`)

	// Payments may be partial. They cannot exceed the balance or be repeated.
	a.token = "cat"
	pay := func(version, amount, ref string, status int) string {
		return a.do("POST", "/api/actions/record_payment", `{"id":1,"version":`+version+`,"pay_amount":`+amount+`,"pay_date":"2026-02-01","pay_reference":"`+ref+`"}`, status)
	}
	has(t, a.get("/invoices/1"), `value="340.43"`, "<caption>Invoice lines</caption>", "<td>$150.00</td>")
	without(t, a.get("/work"), `href="/invoice_lines"`)
	pay("1", "400", "B-0", 422)
	has(t, pay("1", "100.43", "B-1", 200), `"inv_due":240`, `"inv_status":"Open"`)
	pay("1", "100.43", "B-2", 409)
	pay("2", "1", "B-1", 422)
	has(t, pay("2", "240", "B-3", 200), `"inv_due":0`, `"inv_status":"Paid"`)
	pay("3", "1", "B-4", 409)
	has(t, a.get("/api/reports/balances"), `"Label":"Receivables","Left":340.43,"Right":340.43,"Net":0.00`, `"Net":-174.91`, `"less":680.86`)

	// A manual entry balances or is refused.
	a.token = "ada"
	has(t, a.do("POST", "/api/entries", `{"jrn_name":"Fee","entry_lines":[{"jln_lac_fk":4000,"jln_debit":5},{"jln_lac_fk":1000,"jln_credit":4.99}]}`, 422), "Debit 5.00 and Credit 4.99 must be equal")
	a.do("POST", "/api/entries", `{"jrn_name":"Fee","entry_lines":[{"jln_lac_fk":4000,"jln_debit":5},{"jln_lac_fk":1000,"jln_credit":5}]}`, 200)
	a.do("PATCH", "/api/entries/4", `{"jrn_version":1,"entry_lines":[]}`, 422)

	// The contract describes lines inside their document and nowhere else.
	tools := a.rpc("tools/list", "{}")
	without(t, tools, "create_order_lines", "update_order_lines", "update_entries")
	has(t, tools, "create_orders", `"order_lines":{"description"`)
	has(t, a.rpc("tools/call", `{"name":"create_orders","arguments":{"sor_name":"By agent","sor_usr_fk":2,"order_lines":[{"sol_prd_fk":2}]}}`), `"sor_total":150`)
	has(t, a.do("POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"create_orders","arguments":{"sor_name":"By agent","sor_usr_fk":2,"order_lines":[{"sol_total":2}]}}}`, 200), "line 1: unknown argument")

	// Lines follow the access to their document.
	a.token = "ben"
	has(t, a.get("/api/orders/1"), `"sol_name":"Setup"`)
	a.do("GET", "/api/orders/2", "", 404)
	a.do("GET", "/api/order_lines/2", "", 404)
	without(t, a.get("/api/order_lines"), `"sol_sor_fk":2`)
	has(t, a.get("/api/order_lines"), `"sol_sor_fk":1`)
}

func TestLineDefinitions(t *testing.T) {
	for _, bad := range [][2]string{
		{`"sum(sol_net)"`, `"sum(sol_name)"`},
		{`"sum(sol_net)"`, `"sor_total - sor_tax"`},
		{`"sol_net * sol_rate / 100"`, `"sol_net * (sol_rate / 100"`},
		{`"sol_net * sol_rate / 100"`, `"sum(sol_net)"`},
		{`"sol_prd_fk.prd_price"`, `"sol_prd_fk.prd_name"`},
		{`"Link": "sol_sor_fk"`, `"Link": "sol_prd_fk"`},
		{`"jln_debit",
        "jln_credit"`, `"jln_debit",
        "jln_debit"`},
		{`"Editable": [
        "Draft"`, `"Editable": [
        "Open"`},
		{`"$new.invoices"`, `"$new.payments"`},
		{`"Each": "order_lines"`, `"Each": "entry_lines"`},
		{`"$inv_due"`, `"$inv_status"`},
		{`"Less": "jln_credit"`, `"Less": "jln_debit"`},
		{`"shl_quantity * shl_stocked"`, `"shl_quantity * sum(shl_stocked)"`},
		{`"ratio(prd_worth, prd_onhand)"`, `"ratio(prd_worth)"`},
		{`"shl_sol_fk": "$sol_id"`, `"shl_sol_fk": 1`},
		{`"If": "$shl_taken"`, `"If": "$sol_open"`},
		{`"Each": "shipment_lines"`, `"Each": "invoice_lines"`},
		{`"$invoices.inv_due"`, `"$invoices.inv_status"`},
		{`"$invoices"`, `"$shipments"`},
		{`"Of": "invoices"`, `"Of": "shipments"`},
		{`"$new.payments.pay_inv_fk"`, `"$new.payments.pay_amount"`},
		{`"$new.payments.pay_inv_fk"`, `"$new.invoices.inv_sor_fk"`},
		{`"inv_sor_fk": "$sor_id"
          }`, `"inv_sor_fk": "$sor_name"
          }`},
		{`"Scope": "open"`, `"Scope": "late"`},
	} {
		dir := t.TempDir()
		if err := os.CopyFS(dir, os.DirFS("testdata/books")); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, name := range []string{"/app.json", "/registry.json"} {
			raw, err := os.ReadFile(dir + name)
			if err != nil {
				t.Fatal(err)
			}
			if changed := strings.Replace(string(raw), bad[0], bad[1], 1); changed != string(raw) {
				found = true
				if err = os.WriteFile(dir+name, []byte(changed), 0600); err != nil {
					t.Fatal(err)
				}
			}
		}
		if !found {
			t.Fatal("fixture no longer contains", bad[0])
		}
		if a, err := bk.Open(bk.Options{Dir: dir}); err == nil {
			a.Close()
			t.Fatal("accepted", bad[1])
		}
	}
}

// An order leaves in two shipments. The caller chooses the lines, stock goes
// out at its average cost, and the order closes with the last of them.
func TestChosenLines(t *testing.T) {
	o := bk.Options{Dir: "testdata/books", DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE")}
	if o.DatabaseURL != "" {
		o.InitDatabase = true
	}
	o.Identities = []bk.Identity{{Login: "ada", User: 1, Role: "admin", Secret: "ada"}, {Login: "ben", User: 2, Role: "seller", Secret: "ben"}}
	a := open(t, o)
	a.token = "ada"
	has(t, a.get("/api/products/3"), `"prd_average":3.333333`, `"prd_onhand":3`, `"prd_worth":10`)
	has(t, a.get("/api/products/1"), `"prd_average":0`)
	a.do("POST", "/api/orders", `{"sor_name":"Bins","sor_usr_fk":2,"order_lines":[{"sol_prd_fk":3,"sol_quantity":5},{"sol_prd_fk":2,"sol_quantity":2},{"sol_name":"Freight","sol_price":5,"sol_lac_fk":4100}]}`, 200)
	a.do("POST", "/api/actions/confirm_order", `{"id":2,"version":1}`, 200)
	revision := a.get("/api/revision")
	ship := func(version, lines string, status int) string {
		return a.do("POST", "/api/actions/ship_order", `{"id":2,"version":`+version+`,"shp_date":"2026-02-01"`+lines+`}`, status)
	}
	has(t, ship("2", "", 422), "Bin: On hand cannot go below zero")
	has(t, ship("2", `,"shipment_lines":[{"shl_sol_fk":2,"shl_quantity":6}]`, 422), "Bin: Not shipped cannot go below zero")
	has(t, ship("2", `,"shipment_lines":[{"shl_sol_fk":1,"shl_quantity":1}]`, 422), "line 1 does not match")
	has(t, ship("2", `,"shipment_lines":[{"shl_sol_fk":[1],"shl_quantity":1}]`, 422), "line 1 does not match")
	has(t, ship("2", `,"shipment_lines":[{"shl_sol_fk":2,"shl_quantity":1},{"shl_sol_fk":2,"shl_quantity":1}]`, 422), "line 2 does not match")
	has(t, ship("2", `,"shipment_lines":[{"shl_sol_fk":2}]`, 422), "line 1 requires a valid Quantity")
	has(t, ship("2", `,"shipment_lines":[{"shl_sol_fk":2,"shl_quantity":1,"shl_average":9}]`, 422), "unknown argument shl_average")
	has(t, ship("2", `,"shipment_lines":[{"shl_sol_fk":2,"shl_quantity":0}]`, 422), "at least 1 line")
	has(t, ship("2", `,"shipment_lines":[]`, 422), "at least 1 line")
	if got := a.get("/api/revision"); got != revision {
		t.Fatal("a refused shipment was stored")
	}

	// The workspace of a role offers the same choice as a form.
	a.token = "ben"
	has(t, a.get("/orders/2"), `name="shipment_lines[0][shl_quantity]"`, `value="5"`, "Freight")
	has(t, a.rpc("tools/list", "{}"), "act_ship_order", `"shl_sol_fk"`)
	form := url.Values{"id": {"2"}, "version": {"2"}, "shp_date": {"2026-02-01"}, "shipment_lines": {""},
		"shipment_lines[0][shl_sol_fk]": {"2"}, "shipment_lines[0][shl_quantity]": {""}}
	has(t, post(t, a, "/api/actions/ship_order", form, 422), "line 1 requires a valid Quantity")
	form.Set("shipment_lines[0][shl_quantity]", "2")
	form.Set("shipment_lines[1][shl_sol_fk]", "3")
	form.Set("shipment_lines[1][shl_quantity]", "0")
	// Preview the form while it is half filled in.
	a.token = "ada"
	revision = a.get("/api/revision")
	try := url.Values{"id": {"2"}, "version": {"2"}, "shp_date": {""}, "shipment_lines": {""},
		"shipment_lines[0][shl_sol_fk]": {"2"}, "shipment_lines[0][shl_quantity]": {"2"}}
	has(t, post(t, a, "/api/actions/ship_order/preview", try, 200), `"shipments":{`, `"shp_cost":{"input":"6.67","text":"$6.67"}`, `"entries":{`, `"sor_open":{"input":"6"`, `"problem":""`)
	try.Set("shipment_lines[0][shl_quantity]", "4")
	has(t, post(t, a, "/api/actions/ship_order/preview", try, 200), `"problem":"Bin: On hand cannot go below zero"`)
	try.Set("shipment_lines[0][shl_quantity]", "")
	has(t, post(t, a, "/api/actions/ship_order/preview", try, 200), `"problem":"line 1 requires a valid Quantity"`)
	a.do("POST", "/api/actions/ship_order/preview", `{"id":2,"version":1}`, 409)
	a.do("POST", "/api/actions/ship_order/preview", `{"id":99,"version":1}`, 404)
	a.do("POST", "/api/actions/invent/preview", `{"id":2,"version":2}`, 403)
	// A seller has no access to shipments or the journal, before or after.
	a.token = "ben"
	seen := a.do("POST", "/api/actions/ship_order/preview", `{"id":2,"version":2,"shipment_lines":[{"shl_sol_fk":2,"shl_quantity":1}]}`, 200)
	has(t, seen, `"made":{}`, `"sor_open":{"input":"7"`)
	a.do("POST", "/api/actions/record_payment/preview", `{"id":1,"version":1}`, 403)
	a.token = "ada"
	if got := a.get("/api/revision"); got != revision {
		t.Fatal("a preview was stored")
	}
	a.token = "ben"
	has(t, post(t, a, "/api/actions/ship_order", form, 200), `"sor_open":6`, `"sor_status":"Confirmed"`)
	a.token = "ada"
	has(t, a.get("/api/shipments/1"), `"shl_cost":6.67`, `"shp_cost":6.67`)
	has(t, a.get("/api/products/3"), `"prd_onhand":1`, `"prd_worth":3.33`)
	has(t, a.get("/api/entries/1"), `"jln_credit":6.67`, `"jln_debit":6.67`)
	ship("2", "", 409)

	// The last unit takes the rest of the value, whatever rounding came before.
	a.do("POST", "/api/moves", `{"mov_prd_fk":3,"mov_in":2,"mov_added":8}`, 200)
	version := "4"
	has(t, a.rpc("tools/call", `{"name":"act_ship_order","arguments":{"id":2,"version":3,"shp_date":"2026-02-02","shipment_lines":[{"shl_sol_fk":2,"shl_quantity":3}]}}`), `"sor_open":3`)
	has(t, a.get("/api/products/3"), `"prd_average":0`, `"prd_onhand":0`, `"prd_worth":0`)
	// Leaving the lines out ships everything that is left. Nothing here is
	// stocked, so no goods move and no cost is posted.
	has(t, ship(version, "", 200), `"sor_open":0`, `"sor_status":"Shipped"`)
	a.do("GET", "/api/moves/5", "", 404)
	a.do("GET", "/api/entries/3", "", 404)
	has(t, a.get("/api/shipments/3"), `"shl_sol_fk":3`, `"shl_sol_fk":4`)
	without(t, a.get("/api/shipments/3"), `"shl_sol_fk":2`)
}

// An order has one invoice. An action on the order can read it, pay it and
// close it without naming it.
func TestCounterpart(t *testing.T) {
	a := open(t, bk.Options{Dir: "testdata/books"})
	a.do("POST", "/api/actions/confirm_order", `{"id":1,"version":1}`, 200)
	pay := func(version, reference, amount string, status int) string {
		return a.do("POST", "/api/actions/pay_order", `{"id":1,"version":`+version+`,"pay_date":"2026-02-01","pay_reference":"`+reference+`","pay_amount":`+amount+`}`, status)
	}
	pay("2", "ACH-1", "1", 409)
	a.do("POST", "/api/actions/invoice_order", `{"id":1,"version":2}`, 200)
	var invoice struct {
		Due float64 `json:"inv_due"`
	}
	if e := json.Unmarshal([]byte(a.get("/api/invoices/1")), &invoice); e != nil || invoice.Due < 2 {
		t.Fatal(e, invoice.Due)
	}
	has(t, pay("3", "ACH-1", fmt.Sprint(invoice.Due+1), 422), "cannot go below zero")
	pay("3", "ACH-1", "1", 200)
	has(t, a.get("/api/invoices/1"), `"inv_paid":1`, `"inv_status":"Open"`)
	pay("4", "ACH-2", fmt.Sprint(invoice.Due-1), 200)
	has(t, a.get("/api/invoices/1"), `"inv_due":0`, `"inv_status":"Paid"`)
}

// The caller picks one of the records that fit, and the workflow changes it.
func TestChoices(t *testing.T) {
	a := open(t, bk.Options{Dir: "testdata/books"})
	pay := func(order, version, invoice, reference, amount string, status int) string {
		return a.do("POST", "/api/actions/pay_chosen", `{"id":`+order+`,"version":`+version+`,"pay_inv_fk":`+invoice+`,"pay_date":"2026-02-01","pay_reference":"`+reference+`","pay_amount":`+amount+`}`, status)
	}
	has(t, a.get("/api/capabilities?resource=orders&id=1"), "There is no invoice to choose.")
	a.do("POST", "/api/orders", `{"sor_name":"Second","sor_date":"2026-01-06","sor_usr_fk":2,"order_lines":[{"sol_prd_fk":2,"sol_quantity":1}]}`, 200)
	for _, id := range []string{"1", "2"} {
		a.do("POST", "/api/actions/confirm_order", `{"id":`+id+`,"version":1}`, 200)
		a.do("POST", "/api/actions/invoice_order", `{"id":`+id+`,"version":2}`, 200)
	}
	has(t, a.get("/api/capabilities?resource=orders&id=2"), `"options":{"pay_inv_fk":[{"id":2,`)
	has(t, pay("2", "3", "1", "ACH-1", "1", 422), "does not fit this record")
	has(t, a.do("POST", "/api/actions/pay_chosen/preview", `{"id":2,"version":3,"pay_inv_fk":1,"pay_amount":1}`, 200), "does not fit this record")
	pay("2", "3", "2", "ACH-1", "150", 200)
	has(t, a.get("/api/invoices/2"), `"inv_due":0`, `"inv_status":"Paid"`)
	has(t, a.get("/api/invoices/1"), `"inv_paid":0`, `"inv_status":"Open"`)
	pay("2", "4", "2", "ACH-2", "1", 409)
}

// A state can be reached through more than one action.
func TestActionNames(t *testing.T) {
	var l bk.Lifecycle
	text := `{"Via":{"Paid":["pay","credit"],"Void":"void"},"Resource":"invoices","Allowed":null,"Required":null}`
	if e := json.Unmarshal([]byte(text), &l); e != nil {
		t.Fatal(e)
	}
	b, e := json.Marshal(l)
	if e != nil || string(b) != text {
		t.Fatalf("%v: %s", e, b)
	}
	for _, bad := range []string{`{"Via":{"Paid":[]}}`, `{"Via":{"Paid":3}}`} {
		if json.Unmarshal([]byte(bad), &l) == nil {
			t.Fatal("accepted", bad)
		}
	}
}

// Previews read the workspace at the same time as others do.
func TestPreviewTogether(t *testing.T) {
	a := open(t, bk.Options{Dir: "testdata/books"})
	var group sync.WaitGroup
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			for range 20 {
				r := httptest.NewRequest("POST", "http://localhost/api/actions/confirm_order/preview", strings.NewReader(`{"id":1,"version":1}`))
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				a.h.ServeHTTP(w, r)
				if w.Code != 200 || !strings.Contains(w.Body.String(), "Confirmed") {
					t.Errorf("%d %s", w.Code, w.Body.String())
				}
			}
		}()
	}
	group.Wait()
	has(t, a.get("/api/orders/1"), `"sor_status":"Draft"`)
}
