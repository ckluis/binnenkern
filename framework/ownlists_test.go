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
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

const listShown = `<title>{{title .route}}</title><main id="app" source=":list" live>{{range .rows}}<a href="/:list/{{index . (fieldname ":list" "id")}}">{{code ":list"}}-{{index . (fieldname ":list" "id")}} {{index . (fieldname ":list" "name")}}</a>{{end}}</main>`
const recordShown = `<main id="content" source=":list" record=":id" live><h1>{{recordTitle .route .id}}</h1>{{$x := .}}{{range recordParts .route}}[{{.name}}:{{range .fields}} {{.Label}}={{cell . $x}}{{end}}]{{end}}{{range linkedHere .route .id}}<p>{{.name}} {{.total}}{{range .rows}} {{.number}} {{.title}}{{end}}</p>{{end}}</main>`

func (a *suite) lists(status int, body string) (x struct {
	List, Name, One, Code, Archived string
	Records, Fields                 int
	Text                            string
}) {
	a.t.Helper()
	x.Text = a.do("POST", "/api/own-lists", body, status)
	if status == 200 {
		if e := json.Unmarshal([]byte(x.Text), &x); e != nil {
			a.t.Fatal(e, x.Text)
		}
	}
	return x
}

func withListPages(t *testing.T, dir string) {
	t.Helper()
	for name, text := range map[string]string{"index.html": listShown, "[id].html": recordShown} {
		file := filepath.Join(dir, "pages", "_list", name)
		if e := os.MkdirAll(filepath.Dir(file), 0o700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(file, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
}

// openLists opens a house with the pages for lists, and again gives another
// start of the same.
func openLists(t *testing.T, change ...string) (a *suite, again func() *suite, o bk.Options) {
	t.Helper()
	dir := countingHouse(t, ownHouse(append([]string{`"Links":["users","goods"]}`, `"Links":["users","goods","customers"],"Lists":{"Places":["Sales"],"Icons":["truck","tag"]}}`,
		`"Pages":["buys"],"Edit":["buys"]`, `"Pages":["buys","menu"],"Edit":["buys"]`}, change...)...)...)
	withListPages(t, dir)
	if e := os.WriteFile(filepath.Join(dir, "pages", "menu.html"), []byte(`{{range menuLists}}{{.name}} at {{.place}};{{end}}`), 0o600); e != nil {
		t.Fatal(e)
	}
	o = bk.Options{Dir: dir, DatabaseURL: os.Getenv("BK_FIGURES_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC) }}
	for i, role := range []string{"admin", "seller", "chief", "clerk"} {
		o.Identities = append(o.Identities, bk.Identity{Login: role, User: i + 1, Role: role, Secret: role})
	}
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
	} else {
		first := o
		first.InitDatabase = true
		x, e := bk.Open(first)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
		o.KeepRows = -1
	}
	again = func() *suite {
		t.Helper()
		a := open(t, o)
		a.token = "admin"
		return a
	}
	return again(), again, o
}

// An administrator adds a list. It has pages, records, filters, an export and a
// place in the menu, and it is there after a restart.
func TestOwnLists(t *testing.T) {
	a, again, _ := openLists(t)
	x := a.lists(200, `{"op":"add","name":"Vehicles","about":"What we drive.","icon":"truck","place":"Sales","roles":{"clerk":"write","chief":"read","seller":"own"}}`)
	if x.List != "x_vehicles" || x.One != "Vehicle" || x.Code != "VEH" {
		t.Fatal(x)
	}
	plate := a.own(200, `{"op":"add","resource":"x_vehicles","kind":"text","label":"Plate","listed":true,"required":true}`)
	if plate.Field != "x0a_x_plate" {
		t.Fatal(plate)
	}
	a.own(200, `{"op":"add","resource":"x_vehicles","kind":"link","label":"Customer","to":"customers","group":"Rented out"}`)
	a.own(200, `{"op":"add","resource":"customers","kind":"link","label":"Favourite","to":"x_vehicles"}`)
	a.do("POST", "/api/x_vehicles", `{"x0a_name":"Van"}`, 422)
	for i, name := range []string{"Van", "Truck", "Bike"} {
		if id := a.made("x_vehicles", "x0a", fmt.Sprintf(`{"x0a_name":%q,"x0a_x_plate":"P-%d","x0a_cus_x_customer_fk":%d}`, name, i, 1+i%2)); id != i+1 {
			t.Fatal(id)
		}
	}
	a.do("PATCH", "/api/customers/3", `{"cus_version":1,"cus_x0a_x_favourite_fk":2}`, 200)
	look := func() {
		t.Helper()
		has(t, a.get("/x_vehicles"), "<title>Vehicles</title>", "VEH-1 Van")
		without(t, a.get("/x_vehicles?where=x0a_x_plate:eq:P-1"), "Van")
		has(t, a.get("/x_vehicles?where=x0a_x_plate:eq:P-1"), "Truck")
		has(t, a.get("/x_vehicles/2"), "<h1>Truck</h1>", "[: Name=Truck", "In use=Yes", "[Rented out: Customer=Mill]", "<p>Customers 1 CUS-3 Walk in</p>")
		has(t, a.get("/export/x_vehicles?sort=-x0a_name"), "Plate", "VEH-1,", "P-2")
		has(t, a.get("/api/commands?q=veh-3"), `"number":"VEH-3"`, `"noun":"Vehicle"`, `"href":"/x_vehicles/3"`)
		has(t, a.get("/api/commands?q=tru"), `"title":"Truck"`)
		has(t, a.get("/menu"), "Vehicles at Sales;")
		has(t, a.get("/api/own-lists"), `"records":3`, `"fields":2`)
	}
	look()
	a = again()
	look()

	// Two links from one list say which is which.
	a.own(200, `{"op":"add","resource":"customers","kind":"link","label":"Old one","to":"x_vehicles"}`)
	has(t, a.get("/x_vehicles/2"), "<p>Customers, favourite 1 CUS-3 Walk in</p><p>Customers, old one 0</p>")
	a.own(200, `{"op":"archive","field":"cus_x0a_x_old_one_fk"}`)

	// What each role may do with it.
	for role, status := range map[string]int{"clerk": 200, "chief": 403, "seller": 200} {
		a.token = role
		a.do("POST", "/api/x_vehicles", fmt.Sprintf(`{"x0a_name":"Of %s","x0a_x_plate":"X"}`, role), status)
	}
	a.token = "clerk"
	has(t, a.get("/x_vehicles"), "Van", "Of seller")
	has(t, a.get("/menu"), "Vehicles at Sales;")
	a.token = "seller"
	has(t, a.get("/x_vehicles"), "Of seller")
	without(t, a.get("/x_vehicles"), "Van", "Of clerk")
	a.do("GET", "/x_vehicles/1", "", 404)
	a.do("POST", "/api/x_vehicles", `{"x0a_name":"For Ada","x0a_x_plate":"X","x0a_usr_fk":1}`, 403)
	a.token = "chief"
	has(t, a.get("/x_vehicles/1"), "Van")
	for _, path := range []string{"/api/own-lists", "/api/layouts?resource=buys", "/api/own-versions"} {
		a.do("GET", path, "", 403)
		a.do("POST", path, `{"op":"add","name":"Mine"}`, 403)
	}
	a.token = "admin"
	a.lists(200, `{"op":"change","list":"x_vehicles","name":"Fleet","roles":{"clerk":"read"}}`)
	has(t, a.get("/x_vehicles"), "<title>Fleet</title>")
	a.token = "chief"
	a.do("GET", "/x_vehicles", "", 404)
	a.token = "clerk"
	a.do("POST", "/api/x_vehicles", `{"x0a_name":"New","x0a_x_plate":"X"}`, 403)
}

// A list goes into the archive with its records, and an empty one can go away.
func TestOwnListLife(t *testing.T) {
	a, again, _ := openLists(t)
	refuse := func(want, body string) {
		t.Helper()
		if x := a.lists(422, body); !strings.Contains(x.Text, want) {
			t.Fatal(x.Text)
		}
	}
	a.lists(200, `{"op":"add","name":"Vehicles","roles":{"clerk":"write"}}`)
	refuse("already", `{"op":"add","name":"vehicles"}`)
	refuse("already", `{"op":"add","name":"Customers"}`)
	refuse("belong to other records", `{"op":"add","name":"Cusps","code":"CUS"}`)
	refuse("three letters", `{"op":"add","name":"Other","code":"V1"}`)
	refuse("no role", `{"op":"add","name":"Other","roles":{"boss":"read"}}`)
	refuse("read, write or own", `{"op":"add","name":"Other","roles":{"clerk":"all"}}`)
	refuse("no picture", `{"op":"add","name":"Other","icon":"x"}`)
	refuse("no heading", `{"op":"add","name":"Other","place":"x"}`)
	refuse("a name", `{"op":"add","name":" - "}`)
	refuse("expected add", `{"op":"grow","list":"x_vehicles"}`)
	a.lists(404, `{"op":"change","list":"x_other"}`)
	a.lists(404, `{"op":"archive","list":"customers"}`)
	if x := a.lists(200, `{"op":"add","name":"Verhalen über 7 Häuser"}`); x.List != "x_verhalen_uber_7_hauser" || x.Code != "VER" {
		t.Fatal(x)
	}
	a.own(200, `{"op":"add","resource":"customers","kind":"link","label":"Car","to":"x_vehicles"}`)
	id := a.made("x_vehicles", "x0a", `{"x0a_name":"Van"}`)
	a.do("PATCH", "/api/customers/1", fmt.Sprintf(`{"cus_version":1,"cus_x0a_x_car_fk":%d}`, id), 200)
	refuse("Car of customers links to this list", `{"op":"archive","list":"x_vehicles"}`)
	refuse("before you delete", `{"op":"delete","list":"x_vehicles"}`)
	a.own(200, `{"op":"archive","field":"cus_x0a_x_car_fk"}`)
	if x := a.lists(200, `{"op":"archive","list":"x_vehicles"}`); x.Archived != "2026-07-15" {
		t.Fatal(x)
	}
	refuse("records", `{"op":"delete","list":"x_vehicles"}`)
	refuse("back into use", `{"op":"change","list":"x_vehicles","name":"Cars"}`)
	if f := a.own(422, `{"op":"restore","field":"cus_x0a_x_car_fk"}`); !strings.Contains(f.Label, "Take that list back") {
		t.Fatal(f.Label)
	}
	a.do("GET", "/x_vehicles", "", 404)
	a.do("POST", "/api/x_vehicles", `{"x0a_name":"Truck"}`, 422)
	a.token = "clerk"
	a.do("GET", "/api/x_vehicles", "", 404)
	a.token = "admin"
	a = again()
	a.lists(200, `{"op":"restore","list":"x_vehicles"}`)
	a.own(200, `{"op":"restore","field":"cus_x0a_x_car_fk"}`)
	has(t, a.get("/x_vehicles/1"), "Van", "CUS-1 Harbor")

	a.lists(200, `{"op":"order","lists":["x_verhalen_uber_7_hauser","x_vehicles"]}`)
	if text := a.get("/menu"); strings.Index(text, "Verhalen") > strings.Index(text, "Vehicles") {
		t.Fatal(text)
	}
	a.lists(200, `{"op":"archive","list":"x_verhalen_uber_7_hauser"}`)
	a.lists(200, `{"op":"delete","list":"x_verhalen_uber_7_hauser"}`)
	a = again()
	without(t, a.get("/api/own-lists"), "Verhalen")
	has(t, a.get("/x_vehicles/1"), "Van")
}

// The page sends a form, with a choice for every role.
func TestOwnListForm(t *testing.T) {
	a, _, _ := openLists(t)
	send := func(form url.Values) {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/own-lists", strings.NewReader(form.Encode()))
		r.Host = "localhost"
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Accept", "text/html")
		r.Header.Set("Authorization", "Bearer admin")
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		if w.Code != 303 {
			t.Fatal(w.Code, w.Body)
		}
	}
	send(url.Values{"op": {"add"}, "name": {"Contracts"}, "_map": {"roles"}, "roles.clerk": {"write"}, "roles.chief": {"none"}})
	has(t, a.get("/api/own-lists"), `"roles":{"clerk":"write"}`, `"code":"CON"`)
	a.token = "clerk"
	a.do("POST", "/api/x_contracts", `{"x0a_name":"One"}`, 200)
}

// The form and the page of a record follow what an administrator arranged, and a
// field that a role does not get is gone everywhere.
func TestLayouts(t *testing.T) {
	a, again, o := openLists(t)
	if e := os.WriteFile(filepath.Join(o.Dir, "pages", "menu.html"), []byte(`{{range formParts (query "of") (query "id")}}{{$h := .Headings}}{{if .More}}more{{else}}first{{end}}{{range .Fields}}{{with index $h .Name}} <{{.}}>{{end}} {{.Name}}{{end}};{{end}}|{{range recordParts (query "of")}}{{.name}}:{{range .fields}} {{.Name}}{{end}};{{end}}{{if query "id"}}|{{laidOut (query "of")}} {{range placedParts (query "of") (query "id") (query "but")}}{{.name}}:{{range .fields}} {{.Name}}{{end}};{{end}}{{end}}`), 0o600); e != nil {
		t.Fatal(e)
	}
	a = again()
	a.own(200, `{"op":"add","resource":"buys","kind":"text","label":"Gate","required":true}`)
	a.own(200, `{"op":"add","resource":"buys","kind":"text","label":"Note"}`)
	save := func(status int, layout string) string {
		t.Helper()
		return a.do("POST", "/api/layouts", fmt.Sprintf(`{"op":"save","resource":"buys","layout":%s}`, layout), status)
	}
	save(200, `{"parts":[{"name":"What","fields":["buy_name","buy_x_note"]},{"name":"When","fields":["buy_day"]}],"short":["buy_x_note"],"away":{"clerk":["buy_tem_fk"]}}`)
	form := func(of string) string { return a.get("/menu?of=" + of) }
	look := func() {
		t.Helper()
		has(t, form("buys"), "first &lt;What> buy_name buy_x_note &lt;When> buy_x_gate;more &lt;When> buy_day buy_tem_fk buy_status;")
		has(t, form("buys&id=1"), "first buy_version &lt;What> buy_name buy_x_note &lt;When> buy_day buy_tem_fk buy_status buy_x_gate")
		has(t, form("buys"), "|What: buy_name buy_x_note;When: buy_day buy_tem_fk buy_status buy_x_gate;")
	}
	look()
	id := a.made("buys", "buy", `{"buy_name":"Rope","buy_day":"2026-07-03","buy_tem_fk":1,"buy_x_gate":"7","buy_lines":[{"byl_act_fk":2,"byl_amount":5}]}`)
	// The page of this record has its fields under those headings. The title is
	// not among them, and neither is what the page shows somewhere else.
	placed := func(but string) string {
		page := form(fmt.Sprintf("buys&id=%d&but=%s", id, but))
		return page[strings.LastIndex(page, "|"):]
	}
	if got, want := placed(""), "|true When: buy_day buy_tem_fk buy_status buy_x_gate;"; got != want {
		t.Error(got, want)
	}
	if got, want := placed("buy_day+buy_status"), "|true When: buy_tem_fk buy_x_gate;"; got != want {
		t.Error(got, want)
	}
	if got := form("buys&id=99"); !strings.HasSuffix(got, "|true ") {
		t.Error(got)
	}
	a.token = "clerk"
	at := fmt.Sprintf("/api/buys/%d", id)
	without(t, a.get(at), "buy_tem_fk")
	without(t, a.get("/export/buys"), "North")
	without(t, form("buys"), "buy_tem_fk")
	a.do("PATCH", at, `{"buy_version":1,"buy_tem_fk":2}`, 422)
	a.token = "chief"
	has(t, a.get(at), "buy_tem_fk")
	a.token = "admin"
	a = again()
	look()

	// Somebody tries another order in the preview, and nothing is saved.
	try := url.QueryEscape(`{"parts":[{"name":"","fields":["buy_day","buy_name"]}]}`)
	has(t, form("buys&_layout="+try), "first buy_day buy_name")
	look()
	a.token = "clerk"
	without(t, form("buys&_layout="+try), "first buy_day")
	a.token = "admin"

	for want, layout := range map[string]string{
		"no field buy_other":    `{"parts":[{"fields":["buy_other"]}]}`,
		"has it twice":          `{"parts":[{"fields":["buy_day","buy_day"]}]}`,
		"no field buy_id":       `{"parts":[{"fields":["buy_id"]}]}`,
		"name of the record":    `{"away":{"chief":["buy_name"]}}`,
		"need it to drop":       `{"away":{"clerk":["buy_day"]}}`,
		"does not see buys":     `{"away":{"seller":["buy_day"]}}`,
		"has parts, short and":  `{"columns":3}`,
		"cannot start with":     `{"short":["buy_version"]}`,
		"cannot add a record":   `{"away":{"clerk":["buy_x_gate"]}}`,
		"60 characters at most": fmt.Sprintf(`{"parts":[{"name":%q,"fields":["buy_day"]}]}`, strings.Repeat("a", 61)),
	} {
		if text := save(422, layout); !strings.Contains(text, want) {
			t.Error(want, text)
		}
	}
	a.do("POST", "/api/layouts", `{"op":"save","resource":"users","layout":{}}`, 422)
	has(t, a.get("/api/layouts?resource=buys"), `"changed":true`, `"away":["clerk"]`, `"keeps":["chief","clerk"]`)
	a.do("POST", "/api/layouts", `{"op":"reset","resource":"buys"}`, 200)
	has(t, form("buys"), "first buy_id buy_version buy_name buy_tem_fk")
	a.token = "clerk"
	has(t, a.get(at), "buy_tem_fk")
}

// Going back keeps every value. What came later waits in the archive.
func TestOwnVersions(t *testing.T) {
	a, again, _ := openLists(t)
	versions := func() (out []struct {
		ID           int
		Message, By  string
		At           string
		Now, Changed bool
	}) {
		t.Helper()
		if e := json.Unmarshal([]byte(a.get("/api/own-versions")), &out); e != nil {
			t.Fatal(e)
		}
		return
	}
	a.lists(200, `{"op":"add","name":"Vehicles","roles":{"clerk":"write"}}`)
	a.own(200, `{"op":"add","resource":"x_vehicles","kind":"choice","label":"Fuel","choices":["Diesel","Power"]}`)
	a.do("POST", "/api/layouts", `{"op":"save","resource":"buys","layout":{"parts":[{"fields":["buy_day"]}]}}`, 200)
	then := versions()[0].ID
	if v := versions(); !v[0].Now || v[0].Message != "Change the form of buys" || v[0].By == "" || v[1].Now || v[0].At == "" {
		t.Fatal(v)
	}
	a.lists(200, `{"op":"add","name":"Contracts"}`)
	a.lists(200, `{"op":"change","list":"x_vehicles","name":"Cars","one":"Car","roles":{}}`)
	a.own(200, `{"op":"add","resource":"x_vehicles","kind":"text","label":"Plate"}`)
	a.own(200, `{"op":"change","field":"x0a_x_fuel","label":"Drive","choices":[{"name":"Electric","was":"Power"},{"name":"Diesel"}]}`)
	a.do("POST", "/api/layouts", `{"op":"reset","resource":"buys"}`, 200)
	a.made("x_vehicles", "x0a", `{"x0a_name":"Van","x0a_x_plate":"P","x0a_x_fuel":"Electric"}`)
	a.made("x_contracts", "x0b", `{"x0b_name":"Lease"}`)
	a = again()
	has(t, a.do("POST", "/api/own-versions", fmt.Sprintf(`{"version":%d}`, then), 200), `"changed":true`)
	look := func() {
		t.Helper()
		has(t, a.get("/api/own-lists"), `"name":"Vehicles"`, `"roles":{"clerk":"write"}`, `"archived":[{`, `"name":"Contracts"`)
		has(t, a.get("/api/own-fields?resource=x_vehicles"), `"label":"Fuel"`, `"name":"Electric"`, `"archived":"2026-07-15"`)
		has(t, a.get("/api/layouts?resource=buys"), `"changed":true`)
		if x := a.one("x_vehicles/1"); x["x0a_x_fuel"] != "Electric" || x["x0a_x_plate"] != nil {
			t.Fatal(x)
		}
	}
	look()
	a = again()
	look()
	if v := versions(); v[0].Message != "Go back to: Change the form of buys" {
		t.Fatal(v[0])
	}
	has(t, a.do("POST", "/api/own-versions", fmt.Sprintf(`{"version":%d}`, then), 200), `"changed":false`)
	a.do("POST", "/api/own-versions", `{"version":99999}`, 404)
	// And forward again.
	a.do("POST", "/api/own-versions", fmt.Sprintf(`{"version":%d}`, versions()[1].ID), 200)
	if x := a.one("x_vehicles/1"); x["x0a_x_plate"] != "P" {
		t.Fatal(x)
	}
	has(t, a.get("/x_contracts/1"), "Lease")
}

// The application cannot use the names that are kept for an administrator.
func TestOwnListNames(t *testing.T) {
	for _, change := range [][2]string{
		{`"route":"teams","table":"team_tem"`, `"route":"x_teams","table":"team_tem"`},
		{`"OwnFields":{`, `"OwnFields":{"Lists":3,`},
	} {
		dir := countingHouse(t, ownHouse(change[0], change[1])...)
		if x, e := bk.Open(bk.Options{Dir: dir}); e == nil {
			x.Close()
			t.Error("accepted:", change[1])
		}
	}
	a, _ := house(t, ownHouse()...)
	a.do("GET", "/api/own-lists", "", 404)
}

// Every company has the same lists. The records of a shared one are the same
// too, and an administrator changes them in the first company alone.
func TestOwnListsOfCompanies(t *testing.T) {
	a, stop, o := dealer(t, `"Singles":["firm"],`, `"Singles":["firm"],"OwnFields":{"Resources":["customers","orders"],"Links":["users","places"],"Lists":{}},`)
	withListPages(t, o.Dir)
	a.lists(200, `{"op":"add","name":"Contracts","shared":true}`)
	a.do("POST", "/api/companies", `{"name":"Harbour North","word":"harbour-north"}`, 200)
	a.lists(200, `{"op":"add","name":"Vehicles"}`)
	a.own(200, `{"op":"add","resource":"x_vehicles","kind":"text","label":"Plate"}`)
	a.made("x_contracts", "x0a", `{"x0a_name":"Lease"}`)
	a.made("x_vehicles", "x0b", `{"x0b_name":"Van","x0b_x_plate":"P"}`)
	has(t, a.get("/harbour-north/x_contracts/1"), "Lease")
	without(t, a.get("/harbour-north/x_vehicles"), "Van")
	a.do("POST", "/harbour-north/api/x_vehicles", `{"x0b_name":"Boat","x0b_x_plate":"Q"}`, 200)
	without(t, a.get("/x_vehicles"), "Boat")
	for _, path := range []string{"own-lists", "layouts", "own-versions"} {
		if text := a.do("POST", "/harbour-north/api/"+path, `{"op":"add","name":"Mine","resource":"orders","version":1}`, 422); !strings.Contains(text, "Tools & Co") {
			t.Fatal(text)
		}
	}
	a.do("POST", "/api/layouts", `{"op":"save","resource":"x_vehicles","layout":{"parts":[{"name":"Car","fields":["x0b_x_plate","x0b_name"]}]}}`, 200)
	has(t, a.get("/harbour-north/x_vehicles/1"), "[Car: Plate=Q Name=Boat")
	stop()
	a, _ = trade(t, o)
	has(t, a.get("/harbour-north/x_vehicles/1"), "[Car: Plate=Q Name=Boat")
	// The second company saves while the first changes its lists.
	busy, enough := make(chan bool), make(chan bool)
	go func() {
		defer close(busy)
		for i := 0; ; i++ {
			select {
			case <-enough:
				return
			default:
			}
			r := httptest.NewRequest("POST", "http://localhost/harbour-north/api/x_vehicles", strings.NewReader(fmt.Sprintf(`{"x0b_name":"Boat %d"}`, i)))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Authorization", "Bearer "+a.token)
			w := httptest.NewRecorder()
			if a.h.ServeHTTP(w, r); w.Code != 200 {
				t.Errorf("%d %s", w.Code, w.Body.String())
			}
		}
	}()
	a.lists(200, `{"op":"add","name":"Empty"}`)
	a.lists(200, `{"op":"archive","list":"x_empty"}`)
	close(enough)
	<-busy
	if x := a.lists(422, `{"op":"delete","list":"x_empty"}`); !strings.Contains(x.Text, "another company") {
		t.Fatal(x.Text)
	}
	a.lists(200, `{"op":"archive","list":"x_vehicles"}`)
	a.do("GET", "/harbour-north/x_vehicles", "", 404)
	a.lists(200, `{"op":"restore","list":"x_vehicles"}`)
	has(t, a.get("/harbour-north/x_vehicles"), "Boat")
}

// Another server with the same database has a new list at once, and leaves it in
// the database when it is long.
func TestOwnListsOfTwoServers(t *testing.T) {
	if os.Getenv("BK_FIGURES_TEST_DATABASE") == "" {
		t.Skip("needs PostgreSQL")
	}
	a, again, _ := openLists(t)
	b := again()
	a.lists(200, `{"op":"add","name":"Vehicles","roles":{"clerk":"write"}}`)
	a.own(200, `{"op":"add","resource":"x_vehicles","kind":"choice","label":"Fuel","choices":["Diesel","Power"]}`)
	b.token = "clerk"
	b.made("x_vehicles", "x0a", `{"x0a_name":"Van","x0a_x_fuel":"Power"}`)
	b.token = "admin"
	b.own(200, `{"op":"add","resource":"customers","kind":"link","label":"Car","to":"x_vehicles"}`)
	b.do("POST", "/api/layouts", `{"op":"save","resource":"x_vehicles","layout":{"parts":[{"name":"First","fields":["x0a_x_fuel"]}]}}`, 200)
	a.do("PATCH", "/api/customers/1", `{"cus_version":1,"cus_x0a_x_car_fk":1}`, 200)
	has(t, a.get("/x_vehicles/1"), "[First: Fuel=Power", "Customers 1 CUS-1 Harbor")
	c := again()
	for _, x := range []*suite{a, b, c} {
		has(t, x.get("/x_vehicles?where=x0a_x_fuel:eq:Power"), "Van")
	}
	b.own(200, `{"op":"archive","field":"cus_x0a_x_car_fk"}`)
	b.lists(200, `{"op":"archive","list":"x_vehicles"}`)
	a.do("GET", "/x_vehicles", "", 404)
	b.lists(200, `{"op":"add","name":"Empty"}`)
	b.lists(200, `{"op":"archive","list":"x_empty"}`)
	b.lists(200, `{"op":"delete","list":"x_empty"}`)
	without(t, a.get("/api/own-lists"), "Empty")
	has(t, again().get("/api/own-lists"), "Vehicles")
}

// shown writes the parts of a form in one line. A star is needed, an equals sign
// calculated, and brackets hold what a new record does not start with.
func (a *suite) shown(route string) string {
	a.t.Helper()
	var x struct {
		Parts []struct {
			Name   string
			Fields []struct {
				Field                     string
				Needed, Calculated, Short bool
			}
		}
	}
	if e := json.Unmarshal([]byte(a.get("/api/layouts?resource="+route)), &x); e != nil {
		a.t.Fatal(e)
	}
	var out []string
	for _, p := range x.Parts {
		for i, f := range p.Fields {
			name := f.Field
			if f.Needed {
				name += "*"
			}
			if f.Calculated {
				name += "="
			}
			if !f.Short {
				name = "(" + name + ")"
			}
			if i == 0 {
				name = p.Name + ": " + name
			}
			out = append(out, name)
		}
	}
	return strings.Join(out, " ")
}

// The order of a form, for a list of the application and an added one, with and
// without headings, and with fields that come after it was arranged.
func TestLayoutOrder(t *testing.T) {
	a, _, _ := openLists(t)
	is := func(route, want string) {
		t.Helper()
		if got := a.shown(route); got != want {
			t.Errorf("%s\n got %s\nwant %s", route, got, want)
		}
	}
	save := func(status int, route, layout string) string {
		t.Helper()
		return a.do("POST", "/api/layouts", fmt.Sprintf(`{"op":"save","resource":%q,"layout":%s}`, route, layout), status)
	}
	field := func(route, label, group, more string) {
		t.Helper()
		a.own(200, fmt.Sprintf(`{"op":"add","resource":%q,"kind":"text","label":%q,"group":%q%s}`, route, label, group, more))
	}
	is("buys", ": buy_name* buy_tem_fk buy_day buy_status")
	field("buys", "Gate", "Site", "")
	field("buys", "Note", "", "")
	field("buys", "Lamp", "Site", `,"required":true`)
	is("buys", ": buy_name* buy_tem_fk buy_day buy_status Site: buy_x_gate buy_x_lamp* More: buy_x_note")
	a.lists(200, `{"op":"add","name":"Vehicles"}`)
	field("x_vehicles", "Plate", "", "")
	field("x_vehicles", "Check", "Upkeep", "")
	field("x_vehicles", "Fuel", "", "")
	a.own(200, `{"op":"add","resource":"x_vehicles","kind":"number","label":"Cost"}`)
	a.own(200, `{"op":"add","resource":"x_vehicles","kind":"formula","label":"Twice","formula":"[Cost] * 2"}`)
	is("x_vehicles", ": x0a_name* x0a_x_plate x0a_x_fuel x0a_x_cost x0a_x_twice= x0a_active x0a_usr_fk Upkeep: x0a_x_check")
	save(200, "x_vehicles", `{"parts":[{"name":"  First   things ","fields":["x0a_x_fuel","x0a_name"]},{"name":"None","fields":[]}],"short":["x0a_x_fuel"]}`)
	is("x_vehicles", "First things: x0a_x_fuel x0a_name* (x0a_active) (x0a_usr_fk) (x0a_x_plate) (x0a_x_cost) (x0a_x_twice=) Upkeep: (x0a_x_check)")
	field("x_vehicles", "Later", "", "")
	field("x_vehicles", "Tyres", "Upkeep", "")
	is("x_vehicles", "First things: x0a_x_fuel x0a_name* (x0a_active) (x0a_usr_fk) (x0a_x_plate) (x0a_x_cost) (x0a_x_twice=) (x0a_x_later) Upkeep: (x0a_x_check) (x0a_x_tyres)")
	save(200, "x_vehicles", `{}`)
	is("x_vehicles", ": x0a_name* x0a_x_plate x0a_x_fuel x0a_x_cost x0a_x_twice= x0a_x_later x0a_active x0a_usr_fk Upkeep: x0a_x_check x0a_x_tyres")

	dir := countingHouse(t, ownHouse()...)
	rewrite(t, filepath.Join(dir, "app.json"), func(v any) {
		app := v.(map[string]any)
		show, _ := app["Presentation"].(map[string]any)
		if show == nil {
			show = map[string]any{}
			app["Presentation"] = show
		}
		show["customers"] = map[string]any{"Columns": []string{"cus_grp_fk", "cus_name"}}
		show["buys"] = map[string]any{"Short": []string{"buy_day", "buy_name"}, "Unasked": []string{"buy_status"}, "Later": []string{"buy_tem_fk"}}
	})
	a = open(t, bk.Options{Dir: dir})
	is("customers", ": cus_grp_fk cus_name*")
	is("buys", ": buy_day buy_name* (buy_tem_fk)")
	field("buys", "Note", "", "")
	field("customers", "Note", "", "")
	is("customers", ": cus_grp_fk cus_name* More: cus_x_note")
	is("buys", ": buy_day buy_name* (buy_tem_fk) More: buy_x_note")
	save(200, "buys", `{"parts":[{"name":"Only","fields":["buy_day"]}],"short":["buy_day"]}`)
	is("buys", "Only: buy_day buy_name* (buy_tem_fk) (buy_x_note)")
}

// What the page with forms may and may not ask, and what stays as it was.
func TestLayoutLimits(t *testing.T) {
	a, _, _ := openLists(t)
	send := func(status int, body string) string {
		t.Helper()
		return a.do("POST", "/api/layouts", body, status)
	}
	parts := func(n int) string {
		return `{"op":"save","resource":"buys","layout":{"parts":[{"name":"` + strings.Repeat("a", 60) + `","fields":["buy_day"]}` + strings.Repeat(`,{"fields":[]}`, n-1) + `]}}`
	}
	before := a.get("/api/own-versions")
	has(t, send(422, `{"op":"save","resource":"x_none","layout":{}}`), "choose which form")
	has(t, send(422, `{"op":"turn","resource":"buys"}`), "expected save or reset")
	has(t, send(422, parts(31)), "room for")
	has(t, send(422, `{"op":"save","resource":"buys","layout":{"away":{"clerk":["buy_none"]}}}`), "no field buy_none")
	has(t, send(422, `{"op":"save","resource":"buys","layout":{"away":{"boss":["buy_day"]}}}`), "does not see")
	send(200, `{"op":"save","resource":"buys","layout":{}}`)
	send(200, `{"op":"reset","resource":"buys"}`)
	if after := a.get("/api/own-versions"); after != before {
		t.Fatal("nothing changed, and yet there is a version", after)
	}
	// The page sends the layout as text. The order of the fields that a role does
	// not get makes no difference, and a role without any is not kept.
	a.own(200, `{"op":"add","resource":"buys","kind":"text","label":"Note"}`)
	send(200, `{"op":"save","resource":"buys","layout":"{\"away\":{\"clerk\":[\"buy_x_note\",\"buy_tem_fk\",\"buy_x_note\"],\"chief\":[]}}"}`)
	count := strings.Count(a.get("/api/own-versions"), `"id"`)
	send(200, `{"op":"save","resource":"buys","layout":{"away":{"clerk":["buy_tem_fk","buy_x_note"]}}}`)
	if n := strings.Count(a.get("/api/own-versions"), `"id"`); n != count {
		t.Fatal("the same layout made a version", n, count)
	}
	has(t, a.get("/api/layouts?resource=buys"), `"away":["clerk"]`)
	without(t, a.get("/api/layouts?resource=buys"), `"away":["chief"`)
	send(200, `{"op":"save","resource":"buys","layout":{}}`)
	without(t, a.get("/api/layouts?resource=buys"), `"changed":true`)
	send(200, parts(30))
	has(t, a.get("/api/layouts"), `{"changed":true,"route":"buys"}`, `{"changed":false,"route":"customers"}`)
	a.lists(200, `{"op":"add","name":"Vehicles"}`)
	has(t, a.get("/api/layouts"), `"route":"x_vehicles"`)
	a.lists(200, `{"op":"archive","list":"x_vehicles"}`)
	without(t, a.get("/api/layouts"), `"route":"x_vehicles"`)
}

// What a list may be called, and which numbers its records get.
func TestOwnListWords(t *testing.T) {
	a, _, _ := openLists(t)
	refuse := func(want, body string) {
		t.Helper()
		if x := a.lists(422, body); !strings.Contains(x.Text, want) {
			t.Error(want, "in", x.Text)
		}
	}
	add := func(name string) (string, string) {
		t.Helper()
		x := a.lists(200, fmt.Sprintf(`{"op":"add","name":%q}`, name))
		return x.One, x.Code
	}
	refuse("name can have 40", fmt.Sprintf(`{"op":"add","name":%q}`, strings.Repeat("a", 41)))
	refuse("name can have 40", `{"op":"add","name":5}`)
	refuse("name can have 40", `{"op":"add","name":"a\u0007b"}`)
	refuse("about can have 200", fmt.Sprintf(`{"op":"add","name":"Vans","about":%q}`, strings.Repeat("a", 201)))
	refuse("one record is called", `{"op":"add","name":"Vans","one":"7"}`)
	refuse("for each role", `{"op":"add","name":"Vans","roles":"all"}`)
	for _, x := range [][3]string{{strings.Repeat("b", 40), strings.Repeat("b", 40), "BBB"}, {"Batteries", "Battery", "BAT"}, {"Boxes", "Box", "BOX"}, {"Boxes for Zoë", "Boxes for Zoë", "BOE"}, {"Glass", "Glass", "GLA"}, {"Bus", "Bus", "BUS"}, {"Ed", "Ed", "EDX"}, {"NDAs", "NDA", "NDA"}} {
		if one, code := add(x[0]); one != x[1] || code != x[2] {
			t.Errorf("%s is %s, %s", x[0], one, code)
		}
	}
	if x := a.lists(200, `{"op":"add","name":"Carts","code":"qqz","one":"Trolley"}`); x.Code != "QQZ" || x.One != "Trolley" {
		t.Fatal(x)
	}
	// Keeping its own name and code is not a clash, and the archive gives a name free.
	a.lists(200, `{"op":"change","list":"x_carts","name":"Carts","code":"QQZ","about":"On wheels"}`)
	a.lists(200, `{"op":"archive","list":"x_carts"}`)
	if x := a.lists(200, `{"op":"archive","list":"x_carts"}`); x.Archived == "" {
		t.Fatal(x)
	}
	if x := a.lists(200, `{"op":"add","name":"Carts"}`); x.List == "x_carts" || x.Code == "QQZ" {
		t.Fatal(x)
	}
	refuse("already", `{"op":"restore","list":"x_carts"}`)
	// A field that points at a list goes first.
	a.lists(200, `{"op":"add","name":"Vans"}`)
	a.own(200, `{"op":"add","resource":"x_boxes","kind":"link","label":"Van","to":"x_vans"}`)
	a.own(200, `{"op":"archive","field":"`+a.fieldOf("x_boxes", "Van")+`"}`)
	a.lists(200, `{"op":"archive","list":"x_vans"}`)
	refuse("delete the field Van of boxes first", `{"op":"delete","list":"x_vans"}`)
	for i := 0; ; i++ {
		if x := a.do("GET", "/api/own-lists", "", 200); strings.Contains(x, `"room":0`) {
			break
		} else if i > 100 {
			t.Fatal("there is always room")
		}
		add(fmt.Sprintf("Spare %c%c", 'a'+i/26, 'a'+i%26))
	}
	refuse("there is room for", `{"op":"add","name":"One too many"}`)
}

func (a *suite) fieldOf(route, label string) string {
	a.t.Helper()
	var x struct {
		Fields []struct{ Name, Field, Label string }
	}
	if e := json.Unmarshal([]byte(a.get("/api/own-fields?resource="+route)), &x); e != nil {
		a.t.Fatal(e)
	}
	for _, f := range x.Fields {
		if f.Label == label {
			return f.Name + f.Field
		}
	}
	a.t.Fatal("no field", label, a.get("/api/own-fields?resource="+route))
	return ""
}

// A list can link to itself and to others, and each record shows its own links.
func TestOwnListLinks(t *testing.T) {
	a, _, o := openLists(t)
	if e := os.WriteFile(filepath.Join(o.Dir, "pages", "menu.html"), []byte(`all:{{range menuLists}}{{.name}} {{end}};sales:{{range menuLists "Sales"}}{{.name}} {{end}};none:{{range menuLists ""}}{{.name}} {{end}};`), 0o600); e != nil {
		t.Fatal(e)
	}
	a.lists(200, `{"op":"add","name":"Vehicles","place":"Sales","roles":{"clerk":"read"}}`)
	a.lists(200, `{"op":"add","name":"Trips"}`)
	has(t, a.get("/menu"), "all:Vehicles Trips ;sales:Vehicles ;none:Trips ;")
	a.own(200, `{"op":"add","resource":"x_vehicles","kind":"link","label":"Pulled by","to":"x_vehicles"}`)
	a.own(200, `{"op":"add","resource":"x_trips","kind":"link","label":"With","to":"x_vehicles"}`)
	a.own(200, `{"op":"add","resource":"x_trips","kind":"link","label":"For","to":"customers"}`)
	a.made("x_vehicles", "x0a", `{"x0a_name":"Truck"}`)
	a.made("x_vehicles", "x0a", `{"x0a_name":"Trailer","x0a_x0a_x_pulled_by_fk":1}`)
	a.made("x_trips", "x0b", `{"x0b_name":"North","x0b_x0a_x_with_fk":2,"x0b_cus_x_for_fk":1}`)
	has(t, a.get("/x_vehicles/1"), "<p>Vehicles 1 VEH-2 Trailer</p><p>Trips 0</p></main>")
	has(t, a.get("/x_vehicles/2"), "<p>Vehicles 0</p><p>Trips 1 TRI-1 North</p></main>")
	// Somebody who does not see the trips does not hear of them.
	a.token = "clerk"
	has(t, a.get("/menu"), "all:Vehicles ;")
	without(t, a.get("/x_vehicles/2"), "Trips")
	a.token = "admin"
	// A link from an archived list, or from the list itself, is not in the way.
	if x := a.lists(422, `{"op":"archive","list":"x_vehicles"}`); !strings.Contains(x.Text, "With of trips") {
		t.Fatal(x.Text)
	}
	a.lists(200, `{"op":"archive","list":"x_trips"}`)
	without(t, a.get("/x_vehicles/2"), "Trips")
	a.lists(200, `{"op":"archive","list":"x_vehicles"}`)
}
