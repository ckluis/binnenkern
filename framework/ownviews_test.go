package binnenkern_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

const viewsShown = `<main id="app" source=":list" live>{{$m := listMode .route}}mode={{$m.mode}} by={{$m.by}}{{range $m.modes}} {{.name}}{{end}}
{{if eq $m.mode "board"}}{{$b := listBoard .route .allRows}}on {{$b.field}}{{range $b.lanes}}
lane {{.label}}|{{.count}}|{{.put}}|{{if .add}}add{{end}}|{{if .more}}more{{end}}|{{range .cards}}{{.title}}{{if .moves}}*{{end}}{{range .details}} {{.label}}={{.text}}{{end}};{{end}}.{{end}}
groups{{range groupBy .route}} {{.label}}{{end}}.{{end}}
{{if eq $m.mode "calendar"}}{{$c := listCalendar .route .allRows}}{{$c.month}} by {{$c.label}} total {{$c.total}} undated {{$c.undated}}{{range $c.weeks}}{{range .days}}{{if or .cards .today}}
{{.day}}|{{.put}}|{{range .cards}}{{if .}}{{.title}}{{if .begins}}[{{end}}{{if .ends}}]{{end}}{{if .shows}}!{{end}}{{if .moves}}*{{.until}}+{{.length}}{{end}};{{else}}-;{{end}}{{end}}{{.more}}.{{end}}{{end}}{{end}}{{end}}</main>`

// A list of an administrator shows as a board by a choice and as a calendar by
// a day, and opens the way the administrator chose.
func TestOwnListViews(t *testing.T) {
	a, again, o := openLists(t)
	if e := os.WriteFile(filepath.Join(o.Dir, "pages", "_list", "index.html"), []byte(viewsShown), 0o600); e != nil {
		t.Fatal(e)
	}
	a = again()
	x := a.lists(200, `{"op":"add","name":"Vehicles","roles":{"clerk":"write","chief":"read","seller":"own"}}`)
	has(t, x.Text, `"laneFields":[{"label":"Owner"`, `"dayFields":[]`)
	a.lists(422, `{"op":"change","list":"x_vehicles","lanes":"x0a_name"}`)
	a.lists(422, `{"op":"change","list":"x_vehicles","day":"x0a_active"}`)
	a.lists(422, `{"op":"change","list":"x_vehicles","opens":"globe"}`)
	for _, body := range []string{
		`{"op":"add","resource":"x_vehicles","kind":"choice","label":"State","choices":["Ordered","In use","7"],"listed":true}`,
		`{"op":"add","resource":"x_vehicles","kind":"yesno","label":"Leased","limited":true,"seen":["clerk"]}`,
		`{"op":"add","resource":"x_vehicles","kind":"date","label":"Away","listed":true}`,
		`{"op":"add","resource":"x_vehicles","kind":"date","label":"Back"}`,
	} {
		a.own(200, body)
	}
	for _, body := range []string{
		`{"x0a_name":"Van","x0a_x_state":"In use","x0a_x_away":"2026-07-10","x0a_x_back":"2026-07-14"}`,
		`{"x0a_name":"Truck","x0a_x_state":"In use","x0a_x_away":"2026-07-14","x0a_x_leased":true}`,
		`{"x0a_name":"Bike","x0a_x_state":"7"}`,
		`{"x0a_name":"Boat","x0a_x_away":"2026-06-01","x0a_x_back":"2026-06-30"}`,
	} {
		a.made("x_vehicles", "x0a", body)
	}
	has(t, a.get("/x_vehicles"), "mode=list by= list board calendar")
	// Without a choice of the administrator, a choice comes before a link.
	has(t, a.get("/x_vehicles?mode=board"), "mode=board by=State", "on x0a_x_state", "lane Ordered|0|x0a_x_state=Ordered|add||.",
		"lane In use|2|x0a_x_state=In&#43;use|add||", "Van* ", "Away=Jul 10", "lane 7|1|", "lane Without state|1|x0a_x_state=|||Boat*", "groups Owner State Leased.")
	has(t, a.get("/x_vehicles?mode=board&q=bike"), "lane In use|0|", "lane 7|1|")
	has(t, a.get("/x_vehicles?mode=board&group=x0a_x_leased"), "by=Leased", "lane Yes|1|x0a_x_leased=true|", "lane No|")
	// A field that a board cannot go by leaves the usual one.
	has(t, a.get("/x_vehicles?mode=board&group=x0a_x_away"), "by=State")
	a.lists(422, `{"op":"change","list":"x_vehicles","day":"x0a_x_away","until":"x0a_x_away"}`)
	a.lists(200, `{"op":"change","list":"x_vehicles","opens":"calendar","lanes":"x0a_x_leased","day":"x0a_x_away","until":"x0a_x_back"}`)
	a = again()
	has(t, a.get("/x_vehicles?mode=board"), "by=Leased")
	has(t, a.get("/x_vehicles?mode=list"), "mode=list")
	page := a.get("/x_vehicles")
	has(t, page, "mode=calendar", "July 2026 by Away total 3 undated 1",
		"2026-06-29|x0a_x_away=2026-06-29|Boat!*2026-06-30+29;0.", "2026-06-30|x0a_x_away=2026-06-30|Boat]*2026-06-30+29;0.",
		"2026-07-10|x0a_x_away=2026-07-10|Van[!*2026-07-14+4;0.", "2026-07-13|x0a_x_away=2026-07-13|Van!*",
		"2026-07-14|x0a_x_away=2026-07-14|Van]*2026-07-14+4;Truck[]!*+0;0.", "2026-07-15|x0a_x_away=2026-07-15|0.")
	has(t, a.get("/x_vehicles?month=2026-06"), "June 2026", "2026-06-01|x0a_x_away=2026-06-01|Boat[!")
	has(t, a.get("/x_vehicles?month=never"), "July 2026")
	has(t, a.get("/x_vehicles?day=x0a_x_back"), "by Back total 2 undated 2", "2026-07-14|x0a_x_back=2026-07-14|Van[]!")
	// Whoever only reads moves nothing, and a field that a role does not see
	// divides nothing for it.
	without := func(page string, words ...string) {
		t.Helper()
		for _, word := range words {
			if strings.Contains(page, word) {
				t.Fatal(word, page)
			}
		}
	}
	a.token = "chief"
	page = a.get("/x_vehicles?mode=board")
	has(t, page, "by=State", "lane In use|2||||", "groups Owner State.")
	without(page, "*", "Leased")
	has(t, a.get("/x_vehicles?mode=board&group=x0a_x_leased"), "by=State")
	without(a.get("/x_vehicles"), "*", "x0a_x_away=")
	a.token = "seller"
	has(t, a.get("/x_vehicles?mode=board"), "lane In use|0|")
	a.token = "clerk"
	has(t, a.get("/x_vehicles?mode=board"), "by=Leased", "Van* ")
	// A field in the archive gives way to the next one.
	a.token = "admin"
	a.own(200, `{"op":"archive","field":"x0a_x_leased"}`)
	has(t, a.get("/x_vehicles?mode=board"), "by=State")
	a.own(200, `{"op":"archive","field":"x0a_x_away"}`)
	a.own(200, `{"op":"archive","field":"x0a_x_back"}`)
	has(t, a.get("/x_vehicles"), "mode=list by= list board\n")
	a.lists(200, `{"op":"change","list":"x_vehicles","name":"Cars"}`)
}

// A list of the application has a calendar when people see a day in it.
func TestListCalendars(t *testing.T) {
	dir := listing(t)
	page := `<main id="app" source=":p" live>{{onCalendar "orders"}} {{onCalendar "invoices"}} {{with listCalendar "orders" .allRows}}{{.month}} by {{.label}} total {{.total}}{{range .weeks}}{{range .days}}{{$d := .day}}{{range .cards}}{{if .}} {{$d}} {{.title}}/{{.about}}{{if .moves}}*{{end}}{{end}}{{end}}{{end}}{{end}}{{end}}</main>`
	if e := os.WriteFile(filepath.Join(dir, "pages", "orders.html"), []byte(strings.Replace(page, ":p", "orders", 1)), 0o600); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(dir, "app.json")
	before, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	with := func(more string) bk.Options {
		if e := os.WriteFile(file, []byte(strings.Replace(string(before), `"orders":{"List"`, `"orders":{`+more+`"List"`, 1)), 0o600); e != nil {
			t.Fatal(e)
		}
		return bk.Options{Dir: dir, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}}
	}
	for _, bad := range []string{`"Day":"sor_name",`, `"Day":"nothing",`, `"Until":"sor_date",`, `"Day":"sor_date","Until":"sor_date",`} {
		if x, e := bk.Open(with(bad)); e == nil {
			x.Close()
			t.Errorf("%s is accepted", bad)
		}
	}
	a := open(t, with(`"Day":"sor_date","Party":"sor_usr_fk",`))
	a.token = "admin"
	a.do("POST", "/api/orders", `{"sor_name":"Paris office","sor_date":"2026-03-31","sor_usr_fk":2,"order_lines":[{"sol_prd_fk":2,"sol_quantity":1,"sol_price":5}]}`, 200)
	has(t, a.get("/orders?month=2026-03"), "true false March 2026 by ", "2026-03-31 Paris office/Ben")
	has(t, a.get("/orders?month=2026-03&where=sor_name:has:rome"), "total 0")
	// Without a day in the list, the page does not offer it.
	a = open(t, with(""))
	a.token = "admin"
	has(t, a.get("/orders"), "false false ")
}
