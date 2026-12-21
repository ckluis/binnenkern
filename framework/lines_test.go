package binnenkern_test

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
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
