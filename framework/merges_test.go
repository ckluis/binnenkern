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

// doubled is an application in which a customer and a person can be there twice.
func doubled(t testing.TB, change ...string) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(strings.TrimSuffix(name[4:], "_fk"), "_", " "), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	const optional, personal = `,"optional":true`, `,"privacy":{"class":"personal","subject":"contact","purpose":"sales"}`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("customers", "customer_cus", "cus", field("cus_name", "string", ""), field("cus_city", "string", optional), field("cus_site", "string", optional+`,"unique":true`), field("cus_kind", "string", `,"enum":["Shop","Works"],"default":"Shop"`), field("cus_rank", "string", optional), field("cus_cus_parent_fk", "integer", optional),
			field("cus_limit", "number", `,"derived":true,"optional":true`), field("cus_owes", "number", `,"formula":"sum(ord_amount)"`), field("cus_most", "number", `,"formula":"1000 - cus_owes","minimum":0,"refusal":"More is open than that."`)),
		table("persons", "person_per", "per", field("per_name", "string", personal), field("per_cus_fk", "integer", ""), field("per_email", "string", optional+personal), field("per_job", "string", optional)),
		table("orders", "order_ord", "ord", field("ord_name", "string", ""), field("ord_cus_fk", "integer", ""), field("ord_per_fk", "integer", optional+`,"agrees":{"ord_cus_fk":"per_cus_fk"}`), field("ord_rank", "string", `,"derived":true,"optional":true,"follows":"ord_cus_fk.cus_rank"`), field("ord_city", "string", optional+`,"from":"ord_cus_fk.cus_city"`), field("ord_amount", "number", "")),
		table("bills", "bill_bil", "bil", field("bil_name", "string", ""), field("bil_cus_fk", "integer", ""), field("bil_ord_fk", "integer", optional), field("bil_amount", "number", ""), field("bil_rank", "string", `,"derived":true,"optional":true,"follows":"bil_cus_fk.cus_rank"`), field("bil_paid", "number", `,"formula":"sum(rcl_amount)"`)),
		table("receipts", "receipt_rcp", "rcp", field("rcp_name", "string", ""), field("rcp_cus_fk", "integer", ""), field("rcp_total", "number", `,"formula":"sum(rcl_amount)"`)),
		table("receipt_lines", "receipt_line_rcl", "rcl", field("rcl_rcp_fk", "integer", ""), field("rcl_position", "integer", `,"derived":true`), field("rcl_bil_fk", "integer", ""), field("rcl_amount", "number", ""), field("rcl_cus_fk", "integer", `,"derived":true,"optional":true,"follows":"rcl_rcp_fk.rcp_cus_fk"`)),
		table("tours", "tour_tou", "tou", field("tou_name", "string", ""), field("tou_stops", "string", optional+`,"many":"customers"`)),
		table("messages", "message_msg", "msg", field("msg_about", "string", `,"any":true`), field("msg_text", "string", `,"limit":4000,"privacy":{"class":"text","subject":"employee","purpose":"operations"}`), field("msg_usr_fk", "integer", ""), field("msg_at", "string", ""), field("msg_edited", "string", optional), field("msg_removed", "boolean", "")),
		table("mentions", "mention_mnt", "mnt", field("mnt_msg_fk", "integer", ""), field("mnt_target", "string", `,"any":true`)),
		table("follows", "follow_flw", "flw", field("flw_usr_fk", "integer", ""), field("flw_about", "string", `,"any":true`), field("flw_seen", "integer", ""), field("flw_muted", "boolean", "")),
	}, ",") + "]"
	app := `{"name":"Doubled","home":"/customers","IdentityResource":"users","DefaultUser":1,"Lines":{"receipt_lines":{"Parent":"receipts","Link":"rcl_rcp_fk","Position":"rcl_position"}},
	"Merges":{"customers":{"Alike":[["cus_name"],["cus_site"]],"Typos":["cus_name"],"Same":["cus_kind"]},"persons":{"Alike":[["per_email"],["per_name","per_cus_fk"]],"Same":["per_cus_fk"]}},
	"Discussions":{"Messages":{"Resource":"messages","About":"msg_about","Text":"msg_text","Author":"msg_usr_fk","At":"msg_at","Edited":"msg_edited","Removed":"msg_removed"},"Mentions":{"Resource":"mentions","Message":"mnt_msg_fk","Target":"mnt_target"},"Follows":{"Resource":"follows","Person":"flw_usr_fk","About":"flw_about","Seen":"flw_seen","Muted":"flw_muted"}},
	"Policies":{"seller":{"Pages":["customers","persons","merge"],"Shared":["users","customers","persons"],"Create":["customers"],"Edit":["customers","persons"],"Merge":["customers"]},
	"reader":{"Pages":["customers","merge"],"Shared":["customers"],"Edit":["customers"]}}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	seed := `{"users":[{"id":1,"version":1,"name":"Ada"},{"id":2,"version":1,"name":"Ben"}],
	"customers":[{"id":1,"version":1,"name":"Harbor Foods","kind":"Shop","rank":"A"},{"id":2,"version":1,"name":"Harbour Foods Ltd","kind":"Shop","city":"Boston","site":"harbor.example","rank":"B","limit":50,"cus_parent_fk":1},
		{"id":3,"version":1,"name":"Mill","kind":"Works","cus_parent_fk":2},{"id":4,"version":1,"name":"Mill Inc.","kind":"Shop"},{"id":5,"version":1,"name":"Forma","kind":"Shop"}],
	"persons":[{"id":1,"version":1,"name":"Ann Bee","cus_fk":1,"email":"ann@harbor.example"},{"id":2,"version":1,"name":"A. Bee","cus_fk":2,"email":"Ann@Harbor.example","job":"Buyer"}],
	"orders":[{"id":1,"version":1,"name":"One","cus_fk":1,"per_fk":1,"amount":400,"city":"Salem"},{"id":2,"version":1,"name":"Two","cus_fk":2,"per_fk":2,"amount":300,"city":"Lynn"},{"id":3,"version":1,"name":"Three","cus_fk":3,"amount":900}],
	"bills":[],"receipts":[],"receipt_lines":[],"tours":[{"id":1,"version":1,"name":"North","stops":"1,2,5"},{"id":2,"version":1,"name":"South","stops":"2,3"}],"messages":[],"mentions":[],"follows":[]}`
	dir := t.TempDir()
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": seed,
		"pages/customers/index.html": `<p>All</p>`,
		"pages/customers/[id].html":  `<main source="customers" record=":id" live>{{.cus_name}} {{range twins "customers" .cus_id}}twin {{.cus_name}};{{end}}{{range activity "customers" .cus_id}}[{{.number}} {{.text}}{{range .changes}} {{.label}}={{.from}}{{end}}]{{end}}</main>`,
		"pages/persons/[id].html":    `<main source="persons" record=":id" live>{{range activity "persons" .per_id}}[{{.number}} {{.text}}{{range .changes}} {{.label}}={{.from}}{{if .private}}private{{end}}{{end}}]{{end}}</main>`,
		"pages/merge/index.html":     `{{with duplicates "customers"}}{{.count}}{{end}}`} {
		file := filepath.Join(dir, name)
		if e := os.MkdirAll(filepath.Dir(file), 0o700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(file, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

func TestMergeRules(t *testing.T) {
	for _, x := range [][3]string{
		{`"Merges":{"customers"`, `"Merges":{"nothing":{"Alike":[["cus_name"]]},"customers"`, "records of nothing cannot be merged"},
		{`"Merges":{"customers"`, `"Merges":{"users":{"Alike":[["usr_name"]]},"customers"`, "records of users cannot be merged"},
		{`"Merges":{"customers"`, `"Merges":{"messages":{"Alike":[["msg_text"]]},"customers"`, "records of messages cannot be merged"},
		{`[["cus_name"],["cus_site"]]`, `[]`, "records of customers cannot be merged"},
		{`["cus_site"]]`, `[]]`, "needs fields that are alike"},
		{`["cus_site"]]`, `["cus_owes"]]`, "cannot compare cus_owes"},
		{`"Typos":["cus_name"]`, `"Typos":["cus_city"]`, "typing errors in cus_city"},
		{`"Same":["cus_kind"]`, `"Same":["cus_owes"]`, "instead of cus_owes"},
		{`"Same":["cus_kind"]`, `"Same":["cus_kind"],"Undo":-1`, "taken back for 1 to 3660 days"},
		{`"Same":["cus_kind"]`, `"Same":["cus_kind"],"Along":{"persons":[]}`, "persons cannot be merged along with customers"},
		{`"Merge":["customers"]`, `"Merge":["orders"]`, "role seller cannot merge orders"},
		{`"Edit":["customers","persons"],"Merge"`, `"Edit":["persons"],"Merge"`, "role seller cannot merge customers"},
	} {
		if a, e := bk.Open(bk.Options{Dir: doubled(t, x[0], x[1]), File: filepath.Join(t.TempDir(), "s.json")}); e == nil {
			a.Close()
			t.Error("accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Error(x[1], e)
		}
	}
}

// Set BK_LINES_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestMerges(t *testing.T) {
	o := bk.Options{Dir: doubled(t), DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE"), HoldSchedules: true}
	for _, x := range []string{"admin", "seller", "reader"} {
		o.Identities = append(o.Identities, bk.Identity{Login: x, User: 1, Role: x, Secret: x})
	}
	a, check := bothWays(t, o)
	form := func(path string, pairs ...string) *httptest.ResponseRecorder {
		t.Helper()
		in := url.Values{}
		for i := 0; i < len(pairs); i += 2 {
			in.Add(pairs[i], pairs[i+1])
		}
		r := httptest.NewRequest("POST", "http://localhost"+path, strings.NewReader(in.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Authorization", "Bearer "+a.token)
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		return w
	}
	for _, text := range []string{"First", "Second"} {
		if w := form("/api/discussions", "about", "customers/2", "text", text); w.Code >= 400 {
			t.Fatal(w.Body.String())
		}
	}
	if w := form("/api/discussions", "about", "customers/1", "text", "See CUS-2"); w.Code >= 400 {
		t.Fatal(w.Body.String())
	}

	// Both ways of writing a name, and an address of a person, give two away.
	pairs := func(route string) string {
		t.Helper()
		var x struct {
			Count int
			Pairs []struct{ Keep, Other struct{ ID, Links int } }
		}
		if e := json.Unmarshal([]byte(a.get("/api/merges/"+route)), &x); e != nil {
			t.Fatal(e)
		}
		return fmt.Sprint(x.Count, x.Pairs)
	}
	if got := pairs("customers"); !strings.HasPrefix(got, "2 ") || !strings.Contains(got, "{2 ") || !strings.Contains(got, "{4 ") {
		t.Error(got)
	}
	if got := pairs("persons"); got != "1 [{{1 1} {2 1}}]" {
		t.Error(got)
	}
	if o.DatabaseURL == "" {
		// A list that stays in PostgreSQL is not read whole for one page.
		has(t, a.get("/customers/1"), "twin Harbour Foods Ltd;")
	}
	if w := form("/api/merges/customers", "keep", "3", "other", "4", "apart", "yes"); w.Code != 303 || w.Header().Get("Location") != "/app/merge?resource=customers" {
		t.Error(w.Code, w.Header())
	}
	if got := pairs("customers"); !strings.HasPrefix(got, "1 ") {
		t.Error(got)
	}
	without(t, a.get("/customers/3"), "twin")

	// Nothing happens before somebody agrees.
	side := a.get("/api/merges/customers?keep=1&other=2")
	has(t, side, `"problem":""`, `"name":"cus_city","other":"Boston","stays":false,"taken":true`, `"choice":true,"keep":"A","label":"rank","name":"cus_rank","other":"B"`, `"name":"cus_limit","other":"50","stays":true`, `{"count":1,"name":"Persons","route":"persons"}`, `"route":"orders"`, `"route":"tours"`)
	has(t, a.get("/api/merges/customers?keep=3&other=4"), "a different kind, so they stay apart")
	a.do("GET", "/api/customers/2", "", 200)

	// Roles need a right of their own.
	body := func(keep, other int, more string) string {
		return fmt.Sprintf(`{"keep":%d,"other":%d,"keep_version":%v,"other_version":%v%s}`, keep, other, a.one(fmt.Sprintf("customers/%d", keep))["cus_version"], a.one(fmt.Sprintf("customers/%d", other))["cus_version"], more)
	}
	a.token = "reader"
	a.do("GET", "/api/merges/customers", "", 403)
	a.do("POST", "/api/merges/customers", body(1, 2, ""), 403)
	a.token = "seller"
	a.do("GET", "/api/merges/persons", "", 403)
	has(t, a.get("/api/merges/customers?keep=1&other=2"), `"rest":5`)
	a.do("POST", "/api/merges/customers", `{"keep":1,"other":2}`, 409)
	has(t, a.do("POST", "/api/merges/customers", body(1, 2, `,"take":["cus_limit"]`), 422), "unknown or reserved field cus_limit")
	has(t, a.do("POST", "/api/merges/customers", body(3, 4, ""), 422), "stay apart")
	has(t, a.do("POST", "/api/merges/customers", body(1, 1, ""), 422), "two different records")
	a.do("POST", "/api/merges/customers", `{"keep":1,"other":99}`, 404)

	// Everything belongs to the first one, with its totals.
	has(t, a.do("POST", "/api/merges/customers", body(1, 2, `,"take":["cus_rank"]`), 200), `"merged":2`)
	has(t, a.get("/customers/1"), "[CUS-2 Merged CUS-2 into CUS-1 name=Harbour Foods Ltd")
	a.token = "admin"
	holds(t, a.one("customers/1"), map[string]any{"cus_name": "Harbor Foods", "cus_city": "Boston", "cus_site": "harbor.example", "cus_rank": "B", "cus_owes": 700, "cus_most": 300, "cus_limit": nil})
	holds(t, a.one("customers/3"), map[string]any{"cus_cus_parent_fk": 1})
	holds(t, a.one("orders/1"), map[string]any{"ord_rank": "B", "ord_city": "Salem"})
	holds(t, a.one("orders/2"), map[string]any{"ord_cus_fk": 1, "ord_rank": "B", "ord_city": "Lynn"})
	holds(t, a.one("persons/2"), map[string]any{"per_cus_fk": 1})
	holds(t, a.one("tours/1"), map[string]any{"tou_stops": "1,5"})
	holds(t, a.one("tours/2"), map[string]any{"tou_stops": "1,3"})
	if rows := a.list("messages"); len(rows) != 3 || rows[0]["msg_about"] != "customers/1" || rows[1]["msg_about"] != "customers/1" {
		t.Error(rows)
	}
	if rows := a.list("follows"); len(rows) != 1 || rows[0]["flw_about"] != "customers/1" || rows[0]["flw_seen"] != 3.0 {
		t.Error(rows)
	}
	has(t, a.get("/customers/1"), "[CUS-2 Merged CUS-2 into CUS-1 name=Harbour Foods Ltd cus parent=Harbor Foods]", "[CUS-1 Updated city, rank, site")
	without(t, a.get("/customers/1"), "twin")

	// The old address and number lead to it, and the number is never used again.
	r := httptest.NewRequest("GET", "http://localhost/customers/2?x=1", nil)
	r.Header.Set("Authorization", "Bearer admin")
	w := httptest.NewRecorder()
	if a.h.ServeHTTP(w, r); w.Code != 302 || w.Header().Get("Location") != "/app/customers/1?x=1" {
		t.Error(w.Code, w.Header())
	}
	a.do("GET", "/api/customers/2", "", 302)
	a.do("GET", "/api/customers/98", "", 404)
	a.do("POST", "/api/merges/customers", `{"keep":2,"other":1}`, 404)
	if w := form("/api/discussions", "about", "CUS-2", "text", "Still here"); w.Code >= 400 {
		t.Error(w.Body.String())
	}
	if n := a.made("customers", "cus", `{"cus_name":"New","cus_kind":"Works"}`); n != 6 {
		t.Error(n)
	}

	// A total that does not fit holds it up, and says so before.
	has(t, a.get("/api/merges/customers?keep=3&other=6"), `"problem":""`)
	a.made("orders", "ord", `{"ord_name":"Big","ord_cus_fk":6,"ord_amount":500}`)
	has(t, a.get("/api/merges/customers?keep=3&other=6"), "More is open than that.")
	has(t, a.do("POST", "/api/merges/customers", body(3, 6, ""), 422), "More is open than that.")

	// Now both persons are at one customer. What one of them was called stays out
	// of the history, and goes with the rest when personal data is removed.
	if w := form("/api/merges/persons", "keep", "1", "other", "2", "keep_version", plainly(a.one("persons/1")["per_version"]), "other_version", plainly(a.one("persons/2")["per_version"]), "take.per_name", "keep"); w.Code != 303 || w.Header().Get("Location") != "/app/persons/1" {
		t.Fatal(w.Code, w.Body.String())
	}
	holds(t, a.one("persons/1"), map[string]any{"per_name": "Ann Bee", "per_job": "Buyer"})
	holds(t, a.one("orders/2"), map[string]any{"ord_per_fk": 1})
	has(t, a.get("/persons/1"), "[PER-2 Merged PER-2 into PER-1 name=private email=private]")
	check("/api/customers/1", "/api/orders", "/api/tours", "/api/follows", "/customers/1", "/persons/1", "/api/merges/customers")
	var plan map[string]any
	if e := json.Unmarshal([]byte(a.do("POST", "/api/privacy/cleanup", `{"operation":"pseudonymize","resource":"persons","id":1}`, 200)), &plan); e != nil {
		t.Fatal(e)
	}
	a.do("POST", "/api/privacy/cleanup", fmt.Sprintf(`{"operation":"pseudonymize","resource":"persons","id":1,"confirm":%q,"revision":%v}`, plan["confirmation"], plan["revision"]), 200)
	has(t, a.get("/persons/1"), "[PER-2 [removed]]")
}

func plainly(v any) string { return fmt.Sprint(v) }

// Companies that share a list merge together, and each moves its own records.
func TestMergesOfCompanies(t *testing.T) {
	a, _, _ := dealer(t, `"Singles":["firm"],`, `"Singles":["firm"],"Merges":{"customers":{"Alike":[["cus_name"]]}},`)
	a.do("POST", "/api/companies", `{"name":"Harbour North"}`, 200)
	in := "/harbour-north"
	a.do("POST", "/api/customers", `{"cus_name":"Boston Tool"}`, 200)
	a.do("POST", in+"/api/orders", `{"ord_name":"Theirs","ord_cus_fk":2,"ord_god_fk":2,"ord_count":1}`, 200)
	a.do("POST", "/api/orders", `{"ord_name":"Ours","ord_cus_fk":2,"ord_god_fk":2,"ord_count":1}`, 200)
	merge := func(at string, keep, other int) {
		t.Helper()
		of := func(id int) any {
			var x map[string]any
			if e := json.Unmarshal([]byte(a.get(fmt.Sprintf("%s/api/customers/%d", at, id))), &x); e != nil {
				t.Fatal(e)
			}
			return x["cus_version"]
		}
		a.do("POST", at+"/api/merges/customers", fmt.Sprintf(`{"keep":%d,"other":%d,"keep_version":%v,"other_version":%v}`, keep, other, of(keep), of(other)), 200)
	}
	merge("", 1, 2)
	has(t, a.get("/api/orders"), `"ord_name":"Ours"`)
	has(t, a.get(in+"/api/orders"), `"ord_cus_fk":1`, `"ord_name":"Theirs"`)
	without(t, a.get(in+"/api/orders"), `"ord_cus_fk":2`)
	has(t, a.get(in+"/api/customers/1"), `"cus_owes":9.5`)
	a.do("GET", in+"/api/customers/2", "", 302)

	// It works from the second company as well.
	a.do("POST", in+"/api/customers", `{"cus_name":"Mill"}`, 200)
	a.do("POST", "/api/orders", `{"ord_name":"More","ord_cus_fk":3,"ord_god_fk":2,"ord_count":2}`, 200)
	merge(in, 1, 3)
	without(t, a.get("/api/orders"), `"ord_cus_fk":3`)
	has(t, a.get("/api/customers/1"), `"cus_owes":228.5`)
	a.do("GET", "/api/customers/3", "", 302)
}

// Each customer can have one card. Two customers who both have one become one
// with one card, on which everything of both adds up.
func TestMergesAlong(t *testing.T) {
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.TrimSuffix(name[4:], "_fk"), kind, more)
	}
	cards := `{"route":"cards","table":"card_crd","fields":[` + strings.Join([]string{field("crd_id", "integer", ""), field("crd_version", "integer", ""), field("crd_name", "string", `,"bare":true,"unique":true,"default":"$code"`), field("crd_cus_fk", "integer", `,"unique":true`), field("crd_status", "string", `,"enum":["Open","Shut"],"default":"Open"`),
		field("crd_points", "number", `,"formula":"sum(stm_in) - sum(stm_out)","minimum":0,"refusal":"There are not that many."`)}, ",") + `]},
	{"route":"stamps","table":"stamp_stm","fields":[` + strings.Join([]string{field("stm_id", "integer", ""), field("stm_version", "integer", ""), field("stm_crd_fk", "integer", ""), field("stm_in", "number", `,"default":0`), field("stm_out", "number", `,"default":0`)}, ",") + `]},`
	o := bk.Options{Dir: doubled(t, `"Same":["cus_kind"]`, `"Same":["cus_kind"],"Along":{"cards":["crd_status"]}`, `{"route":"tours"`, cards+`{"route":"tours"`), DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE"), HoldSchedules: true}
	o.Identities = []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}
	a, check := bothWays(t, o)
	a.token = "admin"
	for _, x := range []string{`{"crd_cus_fk":1}`, `{"crd_cus_fk":2,"crd_status":"Shut"}`, `{"crd_cus_fk":4}`} {
		a.do("POST", "/api/cards", x, 200)
	}
	for _, x := range []string{`{"stm_crd_fk":2,"stm_in":50}`, `{"stm_crd_fk":2,"stm_out":45}`, `{"stm_crd_fk":1,"stm_in":10}`} {
		a.do("POST", "/api/stamps", x, 200)
	}
	// What a card is called is as good as money, so a refusal leaves it out.
	code := fmt.Sprint(a.one("cards/1")["crd_name"])
	if text := a.do("POST", "/api/stamps", `{"stm_crd_fk":1,"stm_out":11}`, 422); strings.Contains(text, code) || !strings.Contains(text, "not that many") {
		t.Fatal(text)
	}
	merge := func(keep, other, status int) string {
		t.Helper()
		return a.do("POST", "/api/merges/customers", fmt.Sprintf(`{"keep":%d,"other":%d,"keep_version":%v,"other_version":%v}`, keep, other, a.one(fmt.Sprintf("customers/%d", keep))["cus_version"], a.one(fmt.Sprintf("customers/%d", other))["cus_version"]), status)
	}
	has(t, merge(1, 2, 422), "the status differs")
	a.do("PATCH", "/api/cards/2", fmt.Sprintf(`{"crd_version":%v,"crd_status":"Open"}`, a.one("cards/2")["crd_version"]), 200)
	has(t, a.get("/api/merges/customers?keep=1&other=2"), `"lasting":"cards"`)
	has(t, a.get("/api/merges/customers?keep=5&other=4"), `"lasting":""`)
	merge(1, 2, 200)
	// Only one of these two has a card, so it goes along by itself.
	merge(5, 4, 200)
	check("/api/cards", "/api/stamps", "/api/customers")
	if x := a.one("cards/1"); x["crd_points"] != 15.0 || x["crd_cus_fk"] != 1.0 {
		t.Fatal(x)
	}
	if x := a.one("cards/3"); x["crd_cus_fk"] != 5.0 {
		t.Fatal(x)
	}
	// Nobody can tell what is left of whom on a card that was two, so those two
	// customers stay together. A card that only went along goes back.
	has(t, a.get("/api/merges/customers?undo=2"), "their cards became one as well")
	undo := func(other, keep, status int) string {
		t.Helper()
		return a.do("POST", "/api/merges/customers", fmt.Sprintf(`{"undo":%d,"keep_version":%v}`, other, a.one(fmt.Sprintf("customers/%d", keep))["cus_version"]), status)
	}
	has(t, undo(2, 1, 422), "their cards became one as well")
	if text := a.get("/api/merges/customers?recent=1"); strings.Contains(text, `"id":2`) || !strings.Contains(text, `"id":4`) {
		t.Fatal(text)
	}
	undo(4, 5, 200)
	check("/api/cards", "/api/stamps", "/api/customers")
	if x := a.one("cards/3"); x["crd_cus_fk"] != 4.0 {
		t.Fatal(x)
	}
}
