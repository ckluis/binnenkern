package binnenkern_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// quoting adds offers that turn into invoices, one company record and a
// printed order to the books fixture.
func quoting(t *testing.T, change func(app map[string]any)) string {
	t.Helper()
	dir := listing(t)
	load := func(name string, v any) {
		b, e := os.ReadFile(filepath.Join(dir, name))
		if e == nil {
			e = json.Unmarshal(b, v)
		}
		if e != nil {
			t.Fatal(e)
		}
	}
	save := func(name string, v any) {
		b, e := json.Marshal(v)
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
	load("registry.json", &model)
	model = append(model, decode(`{"route":"offers","table":"offer_off","fields":[
		{"name":"off_id","label":"Offer ID","type":"integer","description":"Offer ID."},
		{"name":"off_version","label":"Version","type":"integer","description":"Version."},
		{"name":"off_name","label":"Name","type":"string","description":"Name."},
		{"name":"off_status","label":"Status","type":"string","enum":["Open","Accepted"],"default":"Open","description":"Status."},
		{"name":"off_sor_fk","label":"Order","type":"integer","optional":true,"description":"Order."}]}`),
		decode(`{"route":"company","table":"company_cpy","fields":[
		{"name":"cpy_id","label":"Company ID","type":"integer","description":"Company ID."},
		{"name":"cpy_version","label":"Version","type":"integer","description":"Version."},
		{"name":"cpy_name","label":"Name","type":"string","description":"Name."}]}`))
	save("registry.json", model)
	app := map[string]any{}
	load("app.json", &app)
	app["Singles"] = decode(`["company"]`)
	app["Prints"] = decode(`{"orders":{"Component":"order-print","Name":"sor_usr_fk","Paper":"Letter"}}`)
	app["Actions"].(map[string]any)["accept_offer"] = decode(`{"Description":"Accept an offer.","Resource":"offers","Require":{"off_status":"Open"},"Set":{"off_status":"Accepted"}}`)
	app["Workflows"].(map[string]any)["accept_offer"] = decode(`{"Resource":"offers","On":"accept_offer","Steps":[{"Of":"$off_sor_fk","Do":"invoice_order"},{"Emit":"Offer accepted"}]}`)
	if change != nil {
		change(app)
	}
	save("app.json", app)
	if e := os.MkdirAll(filepath.Join(dir, "components"), 0o755); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dir, "components", "order-print.html"), []byte(`{{with single "company"}}[{{cpy_name}}]{{else}}[no company]{{end}} {{.number}} {{sor_name}} {{fullDate .sor_date}}:{{range lines "order_lines" .id}} {{.sol_name}}{{end}} <a href="/entries/1">journal</a>`), 0o600); e != nil {
		t.Fatal(e)
	}
	return dir
}

// Set BK_PRINTS_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestPrintsAndFollowUps(t *testing.T) {
	o := bk.Options{Dir: quoting(t, nil), DatabaseURL: os.Getenv("BK_PRINTS_TEST_DATABASE")}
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
	a.do("POST", "/api/orders", `{"sor_name":"<b>Desk</b>","sor_date":"2026-02-01","sor_usr_fk":1,"order_lines":[{"sol_prd_fk":2,"sol_quantity":1,"sol_price":50}]}`, 200)

	// Paper shows one record, or every record of a list on its own pages.
	page := a.get("/app/print/orders/1")
	has(t, page, "<title>SOR-1 Ben</title>", "[no company] SOR-1 Opening order ", "/print.css?paper=Letter", `class="bk-sheet"`, `href="/app/orders/1"`)
	has(t, a.get("/print.css?paper=Letter"), "size:letter", "--paper:8.5in")
	has(t, a.get("/print.css?paper=x}"), "size:a4", "counter(pages)")
	without(t, a.get("/print.css?several=yes"), "counter(pages)")
	has(t, a.get("/app/print/orders/1?paper=A4"), "/print.css?paper=A4")
	page = a.get("/app/print/orders")
	has(t, page, "2 documents", "Feb 1, 2026", "several=yes", "&lt;b&gt;Desk")
	if strings.Count(page, "<article") != 2 {
		t.Fatal(page)
	}
	has(t, a.get("/app/print/orders?where=sor_id:eq:9"), "Nothing to print")
	a.do("GET", "/app/print/orders?where=sor_total:gte:x", "", 422)
	for _, path := range []string{"/app/print/orders/9", "/app/print/orders/x", "/app/print/entries/1", "/app/print/order_lines", "/app/print/"} {
		a.do("GET", path, "", 404)
	}

	// There is one company, and a second is refused.
	a.do("POST", "/api/company", `{"cpy_name":"Acme"}`, 200)
	has(t, a.do("POST", "/api/company", `{"cpy_name":"Other"}`, 422), "there is one company already")
	has(t, a.get("/app/print/orders/1"), "[Acme]")

	// A role prints its own records and learns nothing about the company it
	// cannot read. Links it cannot follow lose their address.
	a.token = "ben"
	page = a.get("/app/print/orders/1")
	has(t, page, "[no company] SOR-1", "<a>journal</a>")
	a.do("GET", "/app/print/orders/2", "", 404)
	without(t, a.get("/app/print/orders"), "Desk")
	a.token = "books"
	a.do("GET", "/app/print/orders/1", "", 404)

	// An accepted offer runs the order's own action, with what that starts.
	a.token = "admin"
	a.do("POST", "/api/actions/confirm_order", `{"id":2,"version":1}`, 200)
	for _, body := range []string{`{"off_name":"One","off_sor_fk":2}`, `{"off_name":"Same order","off_sor_fk":2}`, `{"off_name":"No order"}`} {
		a.do("POST", "/api/offers", body, 200)
	}
	a.do("POST", "/api/actions/accept_offer", `{"id":1,"version":1}`, 200)
	has(t, a.get("/api/orders/2"), `"sor_status":"Invoiced"`)
	if made := a.get("/api/invoices"); strings.Count(made, `"inv_id":`) != 1 {
		t.Fatal(made)
	}
	// The order is past that step, and the third offer has none.
	a.do("POST", "/api/actions/accept_offer", `{"id":2,"version":1}`, 200)
	a.do("POST", "/api/actions/accept_offer", `{"id":3,"version":1}`, 200)
	if made := a.get("/api/invoices"); strings.Count(made, `"inv_id":`) != 1 {
		t.Fatal(made)
	}
	var log struct {
		Runs []struct {
			ID      int
			Name    string
			Status  string
			History []string
		} `json:"runs"`
	}
	if e := json.Unmarshal([]byte(a.get("/api/workflows")), &log); e != nil {
		t.Fatal(e)
	}
	var got []string
	for i, run := range log.Runs {
		if run.ID != i+1 || run.Status != "done" {
			t.Fatal(log.Runs)
		}
		got = append(got, run.Name+": "+strings.Join(run.History, ", "))
	}
	if s := strings.Join(got, "\n"); !strings.HasPrefix(s, "accept_offer: ran invoice_order, Offer accepted\ninvoice: created ") || !strings.HasSuffix(s, "accept_offer: skipped invoice_order, Offer accepted\naccept_offer: no orders, Offer accepted") {
		t.Fatal(s)
	}
}

func TestFollowUpsCannotLoop(t *testing.T) {
	for name, step := range map[string]string{
		"starts itself again": `{"Do":"accept_offer"}`,
		"invalid workflow":    `{"Of":"$off_sor_fk","Do":"pay_order"}`,
	} {
		dir := quoting(t, func(app map[string]any) {
			var v any
			if e := json.Unmarshal([]byte(`{"Resource":"offers","On":"accept_offer","Steps":[`+step+`]}`), &v); e != nil {
				t.Fatal(e)
			}
			app["Workflows"].(map[string]any)["accept_offer"] = v
		})
		if _, e := bk.Open(bk.Options{Dir: dir}); e == nil || !strings.Contains(e.Error(), name) {
			t.Fatal(name, e)
		}
	}
}
