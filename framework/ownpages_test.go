package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

const arrangements = `"OwnPages":{"Resource":"page_layouts","Page":"plo_page","Owner":"plo_usr_fk","Role":"plo_role","Body":"plo_body"},`

// arranging is the house with reports, where the page of a customer has parts.
// An agent sees customers and only their own sales. They see no costs, nothing
// that came back and no group of a customer.
func arranging(t *testing.T, change ...string) string {
	t.Helper()
	const maybe = `,"optional":true`
	field := func(name, more string) string {
		return fmt.Sprintf(`{"name":"plo_%s","label":%q,"description":"A field.",%s}`, name, name, more)
	}
	dir := reporting(t, append([]string{
		`{"route":"groups"`, `{"route":"page_layouts","table":"page_layout_plo","fields":[` + strings.Join([]string{field("id", `"type":"integer"`), field("version", `"type":"integer"`), field("page", `"type":"string"`), field("usr_fk", `"type":"integer"`+maybe), field("role", `"type":"string"`+maybe), field("body", `"type":"string","limit":60000`+maybe)}, ",") + `]},{"route":"groups"`,
		`"OwnReports":{`, arrangements + `"OwnReports":{`,
		`"Shared":["users","goods"],"Owner":{"sales":"sal_usr_fk"},"Pages":["sales","report","board"],"Hidden":{`, `"Shared":["users","goods","customers"],"Owner":{"sales":"sal_usr_fk"},"Pages":["sales","report","board","customers"],"Hidden":{"customers":["cus_grp_fk"],`,
	}, change...)...)
	for name, text := range map[string]string{
		"pages/customers/[id].html": `<main id="app" source="customers" live><h1>{{.cus_name}}</h1>{{with arrangeHere}}<a href="{{.}}">Arrange</a>{{end}}
<div class="grid" data-parts><div data-column="main"><p>Careful</p><h4 data-part="details">Details <b>1</b></h4><p>Name {{.cus_name}}</p><section data-part="orders" data-part-title="Orders placed"><h4>Orders</h4></section>{{if hasField "customers" "cus_grp_fk"}}<h4 data-part="group">Group</h4><p>Grouped</p>{{end}}</div>
<div data-column="side"><h4 data-part="files">Files</h4><p>No files</p><h4 data-part="notes">Notes</h4><p>No notes</p></div></div><footer>End</footer></main>`,
		"pages/sales/[id].html":         `<main id="app">Sale {{.sal_id}}</main>`,
		"pages/sales/index.html":        `<main id="app" source="sales" live><div data-parts><div data-column="top"><p data-part="count">{{len .allRows}} sales</p></div></div></main>`,
		"components/own-page-bar.html":  `<nav>for {{.role}}:{{.for}} version={{.version}} own={{.own}};{{range .roles}} who={{.role}}{{end}}; fields{{range .fields}} {{.field}}{{end}}; lists{{range .lists}} {{.on}}{{with .also}}/{{.}}{{end}}{{end}}; reports{{range .reports}} {{.name}}{{end}};</nav>`,
		"components/own-page-part.html": `<div class="part" data-arrange-part="{{.part}}"{{if .off}} data-off{{end}}{{with .card}} data-card="{{.}}"{{end}}><i>{{.title}}{{with .on}} on {{.}}{{end}}</i>{{.inner}}</div>`,
		"components/own-page-card.html": `{{$c := .}}<aside>{{.kind}} {{.name}}|{{.label}}:{{range .fields}} {{.}}={{index $c.row .}}{{end}}{{range .rows}} <a href="{{.href}}">{{.number}} {{.title}}</a>{{end}} total {{.total}} {{with .href}}all {{.}}{{end}} {{with .answer}}answer{{range .Total.Values}}={{.Text}}{{end}}{{end}}{{.html}}</aside>`,
		"pages/board.html":              `<main id="app" live>{{$b := ownBoard}}{{$b.Board.Name}} hidden {{$b.Hidden}} mark {{$b.Mark}} first{{range $b.First}} {{.role}}{{if .active}}!{{end}}{{end}};{{range $b.Tiles}} [{{.At}} {{.Name}} {{.Gone}} key {{.Report}}{{with .Card}}{{template "own-page-card" .}}{{end}}{{with .Answer}} counts{{end}}]{{end}}{{range $b.Lists}}<a>{{.name}} {{.card}}</a>{{end}}</main>`,
	} {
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
func arrangingHouse(t *testing.T, change ...string) (*suite, func(...string)) {
	t.Helper()
	return houseIn(t, arranging(t, change...))
}
func houseIn(t *testing.T, dir string) (*suite, func(...string)) {
	t.Helper()
	o := bk.Options{Dir: dir, DatabaseURL: os.Getenv("BK_FIGURES_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC) }}
	for i, role := range []string{"admin", "agent", "chief", "clerk"} {
		o.Identities = append(o.Identities, bk.Identity{Login: role, User: i + 1, Role: role, Secret: role})
	}
	return bothWays(t, o)
}

type laidPart struct {
	Part string         `json:"part"`
	Off  bool           `json:"off,omitempty"`
	Card map[string]any `json:"card,omitempty"`
}

var aPart = regexp.MustCompile(`data-arrange-part="([^"]+)"( data-off)?`)

// spread writes an arrangement: "main: a b -c | side: d", where a minus hides.
// A name that starts with card: stands for the card of that name in cards.
func spread(t *testing.T, text string, cards map[string]string) string {
	t.Helper()
	out := map[string][]laidPart{}
	for _, column := range strings.Split(text, "|") {
		name, rest, _ := strings.Cut(strings.TrimSpace(column), ":")
		list := []laidPart{}
		for _, part := range strings.Fields(rest) {
			x := laidPart{Part: strings.TrimPrefix(part, "-"), Off: strings.HasPrefix(part, "-")}
			if card := cards[x.Part]; card != "" {
				if e := json.Unmarshal([]byte(card), &x.Card); e != nil {
					t.Fatal(e)
				}
			}
			list = append(list, x)
		}
		out[name] = list
	}
	body, _ := json.Marshal(map[string]any{"columns": out})
	return string(body)
}
func (a *suite) lay(page, role string, version int, placed string, want int, more ...string) map[string]any {
	a.t.Helper()
	form := url.Values{"page": {page}, "role": {role}, "version": {fmt.Sprint(version)}, "placed": {placed}}
	for i := 0; i+1 < len(more); i += 2 {
		form.Add(more[i], more[i+1])
	}
	return a.keep("/own-pages", form, want)
}

// laid gives the parts of a page that is being arranged, in their order.
func (a *suite) laid(path string) string {
	a.t.Helper()
	out := []string{}
	for _, m := range aPart.FindAllStringSubmatch(a.get(path), -1) {
		out = append(out, map[bool]string{true: "-"}[m[2] != ""]+m[1])
	}
	return strings.Join(out, " ")
}

// inOrder checks that a page has these texts, one after the other.
func inOrder(t *testing.T, page string, want ...string) {
	t.Helper()
	at := 0
	for _, text := range want {
		i := strings.Index(page[at:], text)
		if i < 0 {
			t.Fatalf("%q does not come after the others in %s", text, page)
		}
		at += i + len(text)
	}
}

func TestOwnPages(t *testing.T) {
	a, again := arrangingHouse(t)
	const page = "/customers/1"
	usual := a.get(page)
	inOrder(t, usual, `href="/app/customers/1?arrange=yes"`, "Careful", "Details", "Orders", "Grouped", "No files", "No notes", "End")
	without(t, usual, "data-arranged", "<nav>")

	// Arranging shows every part, and nobody else's page changes by it.
	open := a.get(page + "?arrange=yes")
	has(t, open, "data-arranged", "for :Only me version=0 own=false;", "<i>Details</i>", "<i>Orders placed</i>", " who=*", " who=agent")
	without(t, open, ">Arrange</a>", "who=clerk")
	if got := a.laid(page + "?arrange=yes"); got != "details orders group files notes" {
		t.Fatal(got)
	}
	a.lay(page, "", 0, spread(t, "main: notes orders -group | side: files details", nil), 200)
	again()
	mine := a.get(page)
	inOrder(t, mine, "data-arranged", "Careful", "No notes", "Orders", "No files", "Details", "Name Harbor", "End")
	without(t, mine, "Grouped", "Group</h4>")
	// It counts for every record of the list, and stays when nothing is sent.
	inOrder(t, a.get("/customers/2"), "No notes", "Orders", "No files", "Details")
	if got := a.laid(page + "?arrange=yes"); got != "notes orders -group files details" {
		t.Fatal(got)
	}
	// Two windows do not overwrite each other.
	a.lay(page, "", 0, spread(t, "main: details", nil), 409)
	a.lay(page, "", 1, spread(t, "main: orders notes -group | side: files details", nil), 200)
	inOrder(t, a.get(page), "Orders", "No notes", "No files")

	// For somebody else it is still the usual page.
	a.token = "agent"
	inOrder(t, a.get(page), "Careful", "Details", "Orders", "No files", "No notes")
	without(t, a.get(page), "data-arranged", "Grouped")
	has(t, a.get(page+"?arrange=yes"), "for : version=0 own=false;; fields")
	// Only an administrator arranges for others. Asking shows the own page.
	a.lay(page, "agent", 0, spread(t, "main: notes", nil), 403)
	a.lay(page, "*", 0, spread(t, "main: notes", nil), 403)
	has(t, a.get(page+"?arrange=chief"), "for : version=0 own=false;; fields")

	// The page of a role counts for whoever has none of their own, and that of
	// everybody for the roles without one.
	a.token = "admin"
	a.lay(page, "*", 0, spread(t, "main: notes details", nil), 200)
	a.lay(page, "agent", 0, spread(t, "main: orders details | side: notes", nil), 200)
	a.lay(page, "clerk", 0, spread(t, "main: orders", nil), 422)
	a.lay(page, "nobody", 0, spread(t, "main: orders", nil), 422)
	inOrder(t, a.get(page), "Orders", "No notes", "No files")
	has(t, a.get(page+"?arrange=agent"), "for agent:Agent version=1 own=true")
	has(t, a.get(page+"?arrange=chief"), "for chief:Chief version=0 own=false")
	a.token = "agent"
	inOrder(t, a.get(page), "Orders", "Details", "No files", "No notes")
	a.lay(page, "", 0, spread(t, "main: details | side: notes files orders", nil), 200)
	inOrder(t, a.get(page), "Details", "No notes", "No files", "Orders")
	a.token = "chief"
	inOrder(t, a.get(page), "No notes", "Details", "Orders", "No files")

	// Back to what the role has, then to the usual page.
	a.token = "agent"
	a.lay(page, "", 0, "", 409, "reset", "yes")
	a.lay(page, "", 1, "", 200, "reset", "yes")
	inOrder(t, a.get(page), "Orders", "Details", "No files", "No notes")
	a.token = "admin"
	a.lay(page, "agent", 1, "", 200, "reset", "yes")
	a.lay(page, "*", 1, "", 200, "reset", "yes")
	a.token = "agent"
	without(t, a.get(page), "data-arranged")
	// After a reset it starts again from the version that is there.
	has(t, a.get(page+"?arrange=yes"), "version=2 own=false")
	a.lay(page, "", 2, spread(t, "main: orders details", nil), 200)
	again()
	inOrder(t, a.get(page), "Orders", "Details")

	// Nobody reads or writes an arrangement as a record.
	for _, token := range []string{"agent", "chief"} {
		a.token = token
		a.do("GET", "/api/page_layouts", "", 404)
		a.do("POST", "/api/page_layouts", `{"plo_page":"/customers/:id","plo_role":"admin"}`, 403)
	}
}

// What the reader does not see stays where it was when they save, and a part
// that a later version adds gets a place.
func TestOwnPagesKeepWhatTheReaderDoesNotSee(t *testing.T) {
	a, _ := arrangingHouse(t)
	const page = "/customers/1"
	a.token = "agent"
	a.lay(page, "", 0, spread(t, "main: orders gone details | side: notes files", nil), 200)
	if got := a.laid(page + "?arrange=yes"); got != "orders details notes files" {
		t.Fatal(got)
	}
	a.lay(page, "", 1, spread(t, "main: details orders | side: files notes", nil), 200)
	body := func(id int) string {
		t.Helper()
		a.token = "admin"
		return fmt.Sprint(a.one(fmt.Sprintf("page_layouts/%d", id))["plo_body"])
	}
	has(t, body(1), `[{"part":"details"},{"part":"orders"},{"part":"gone"}]`)
	// The administrator sees the group too: it comes after the part before it.
	a.lay(page, "*", 0, spread(t, "main: orders details | side: notes files", nil), 200)
	if got := a.laid(page + "?arrange=*"); got != "orders group details notes files" {
		t.Fatal(got)
	}
}

func TestOwnPagesRefuse(t *testing.T) {
	a, _ := arrangingHouse(t)
	const page = "/customers/1"
	many := "main:"
	for i := range 81 {
		many += fmt.Sprintf(" p%d", i)
	}
	cards, full := map[string]string{}, "main:"
	for i := range 25 {
		name := fmt.Sprintf("card:%d", i)
		cards[name], full = `{"kind":"text","text":"x"}`, full+" "+name
	}
	for _, placed := range []string{"", "{}", "[]", `{"columns":null}`, `{"columns":{"main":[]},"first":"1"}`, `{"columns":{"main":[]},"other":1}`, `{"columns":{"Main one":[]}}`, `{"columns":{"main":[{"part":""}]}}`, `{"columns":{"main":[{"part":"a\u0000"}]}}`,
		spread(t, "main: details | side: details", nil), spread(t, many, nil), spread(t, full, cards), strings.Repeat(" ", 60001), spread(t, "main: details", map[string]string{"details": `{"kind":"text","text":"x"}`})} {
		a.lay(page, "", 0, placed, 422)
	}
	// A card that the server does not know comes from another arrangement.
	a.lay(page, "", 0, spread(t, "main: card:x", nil), 409)
	for _, card := range []string{`{"kind":"text"}`, `{"kind":"text","text":"` + strings.Repeat("x", 2001) + `"}`, `{"kind":"other"}`, `{"kind":"fields"}`, `{"kind":"fields","fields":["cus_gone"]}`, `{"kind":"fields","fields":["cus_id"]}`, `{"kind":"fields","fields":["cus_name","cus_name"]}`,
		`{"kind":"list","on":"nothing"}`, `{"kind":"list","on":"sales","link":"sal_usr_fk"}`, `{"kind":"list","on":"backs","link":"bak_cus_fk"}`, `{"kind":"list","on":"sales","query":"scope=gone"}`, `{"kind":"report","report":"none"}`, `{"kind":"report","report":"units","link":"sln_god_fk"}`, `{"kind":"text","text":"x","name":"` + strings.Repeat("n", 81) + `"}`} {
		a.lay(page, "", 0, spread(t, "main: card:x", map[string]string{"card:x": card}), 422)
		a.keep("/own-pages/card", url.Values{"page": {page}, "card": {card}}, 422)
	}
	a.keep("/own-pages/card", url.Values{"page": {page}, "card": {`{"kind":"text","text":"x","more":1}`}}, 422)
	for _, path := range []string{"/customers/99", "/nothing", "/customers/1/2", "/page_layouts/1", ""} {
		a.lay(path, "", 0, spread(t, "main: details", nil), 404)
		a.keep("/own-pages/card", url.Values{"page": {path}, "card": {`{"kind":"text","text":"x"}`}}, 404)
	}
	a.do("GET", "/own-pages", "", 405)
	// A page that somebody does not see cannot be arranged, nor a record.
	a.sale(1, 1, "2026-07-01", "Sent", sold(1, 1, 10, 5))
	a.token = "agent"
	a.lay("/buys", "", 0, spread(t, "main: details", nil), 404)
	a.lay("/sales/1", "", 0, spread(t, "main: details", nil), 404)
	a.token = "wrong"
	a.lay(page, "", 0, spread(t, "main: details", nil), 401)
	a.token = "admin"
	if got := a.do("GET", "/api/page_layouts", "", 200); strings.Contains(got, "plo_page") {
		t.Fatal("something was kept:", got)
	}
}

// A card shows each reader what their own role sees. Of a card with nothing for
// them, they hear nothing at all.
func TestCardsOnOwnPages(t *testing.T) {
	a, again := arrangingHouse(t)
	const page = "/customers/1"
	a.sale(1, 1, "2026-07-01", "Sent", sold(1, 3, 500, 77))
	a.sale(1, 2, "2026-07-02", "Sent", sold(1, 1, 100, 20))
	a.sale(2, 2, "2026-07-03", "Sent", sold(2, 1, 40, 9))
	a.keep("/own-reports", url.Values{"name": {"Topsecret costs"}, "query": {"on=sale_lines&sum=sln_cost:sum"}, "shared": {"*"}}, 200)
	a.keep("/own-reports", url.Values{"name": {"Number of sales"}, "query": {"on=sales"}, "shared": {"*"}}, 200)
	a.keep("/own-reports", url.Values{"name": {"Only for me"}, "query": {"on=sales"}}, 200)
	open := a.get(page + "?arrange=agent")
	has(t, open, "fields cus_name cus_grp_fk;", " sales", "Number of sales")
	cards := map[string]string{
		"card:sales":  `{"kind":"list","on":"sales","link":"sal_cus_fk"}`,
		"card:group":  `{"kind":"fields","name":"Hush group","fields":["cus_grp_fk"]}`,
		"card:both":   `{"kind":"fields","name":"About","fields":["cus_name","cus_grp_fk"]}`,
		"card:costs":  `{"kind":"report","report":"1"}`,
		"card:number": `{"kind":"report","report":"2","link":"sal_cus_fk"}`,
		"card:own":    `{"kind":"report","report":"3"}`,
		"card:text":   `{"kind":"text","name":"Mind","text":"Call **first** <script>alert(1)</script>"}`,
		"card:off":    `{"kind":"text","name":"Later","text":"Not now"}`,
	}
	a.lay(page, "*", 0, spread(t, "main: card:sales details card:group card:both card:costs card:number card:own card:text -card:off", cards), 200)
	again()
	all := a.get(page)
	inOrder(t, all, "Careful", "list |", "total 2", "Details", "Hush group", "Topsecret costs", "=$106.00", "Number of sales", "=2", "Only for me", "Mind", "<strong>first</strong>")
	without(t, all, "Not now", "<script>alert")

	a.token = "agent"
	theirs := a.get(page)
	without(t, theirs, "Not now")
	has(t, theirs, "total 1", "About|: cus_name=Harbor", "Number of sales|: total 0", "answer=1", "Mind")
	for _, path := range []string{page, page + "?arrange=yes"} {
		without(t, a.get(path), "Hush", "cus_grp_fk", "Topsecret")
	}
	// In what they arrange, such a card has no more than its place.
	open = a.get(page + "?arrange=yes")
	has(t, open, "A card with nothing to show here", `data-arrange-part="card:costs"`)
	without(t, open, "sln_cost", "Hush", "data-card")
	// They save it with their own order. The card stays what it was.
	a.lay(page, "", 0, spread(t, "main: card:text card:costs details", nil), 200)
	inOrder(t, a.get(page), "total 1", "Mind", "Details")
	a.token = "admin"
	has(t, fmt.Sprint(a.one("page_layouts/2")["plo_body"]), `{"part":"card:costs","card":{"kind":"report","report":"1"}}`)
	// A card that they took off does not come back.
	a.token = "agent"
	a.lay(page, "", 1, spread(t, "main: card:text details", nil), 200, "gone", "card:costs", "gone", "card:sales")
	if got := a.laid(page + "?arrange=yes"); strings.Contains(got, "card:costs") || strings.Contains(got, "card:sales") || !strings.Contains(got, "card:group") {
		t.Fatal(got)
	}

	// They add only what they see themselves, by any road.
	for _, card := range []string{cards["card:group"], cards["card:costs"], cards["card:own"], `{"kind":"list","on":"backs","link":"bak_cus_fk"}`, `{"kind":"list","on":"bills"}`} {
		a.keep("/own-pages/card", url.Values{"page": {page}, "card": {card}}, 422)
		a.lay(page, "", 2, spread(t, "main: card:new", map[string]string{"card:new": card}), 422)
	}
	bar := open[strings.Index(open, "<nav>"):strings.Index(open, "</nav>")]
	without(t, bar, "backs", "bills", "cus_grp_fk", "costs", "Only for me")
	drawn := a.keepText("/own-pages/card", url.Values{"page": {page}, "card": {cards["card:number"]}})
	has(t, drawn, `data-arrange-part="card:`, "answer=1", "data-card=")

	// The page of a list has no fields and no lists that belong to it.
	a.token = "admin"
	has(t, a.get("/sales?arrange=yes"), "fields;", "sales/Sent")
	a.lay("/sales", "", 0, spread(t, "top: card:x count", map[string]string{"card:x": `{"kind":"list","on":"sales","query":"scope=sent&sort=-sal_day"}`}), 200)
	inOrder(t, a.get("/sales"), "total 3", "3 sales")
	a.lay("/sales", "", 1, spread(t, "top: card:x count", map[string]string{"card:x": cards["card:sales"]}), 422)
	a.lay("/sales", "", 1, spread(t, "top: card:x count", map[string]string{"card:x": cards["card:both"]}), 422)

	// A report that is gone leaves the page of everybody.
	a.keep("/own-reports/2", url.Values{"remove": {"yes"}}, 200)
	without(t, a.get(page), "Number of sales")
}

// A dashboard has lists and texts between its reports, and one can open first.
func TestCardsOnBoards(t *testing.T) {
	a, again := arrangingHouse(t)
	a.sale(1, 1, "2026-07-01", "Sent", sold(1, 3, 500, 77))
	a.sale(1, 2, "2026-07-02", "Sent", sold(1, 1, 100, 20))
	post := a.keep
	has(t, a.get("/board"), "Start hidden", "first  * admin agent;")
	made := post("/own-boards", url.Values{"name": {"Week"}, "shared": {"agent"}}, 200)
	at := fmt.Sprintf("/own-boards/%d", num(made["id"]))
	post(at, url.Values{"card": {`{"kind":"list","on":"sales","query":"scope=sent"}`}}, 200)
	post(at, url.Values{"card": {`{"kind":"list","on":"customers"}`}}, 200)
	post(at, url.Values{"card": {`{"kind":"list","on":"backs"}`}}, 422)
	post(at, url.Values{"card": {`{"kind":"list","on":"sales","link":"sal_cus_fk"}`}}, 422)
	post(at, url.Values{"card": {`{"kind":"fields","fields":["cus_name"]}`}}, 422)
	post(at, url.Values{"text": {"yes"}, "heading": {"Mind"}, "said": {"Checked on **Monday**"}}, 200)
	post(at, url.Values{"text": {"yes"}, "said": {" "}}, 422)
	post(at, url.Values{"add": {"units"}}, 200)
	board := fmt.Sprintf("/board?board=%d", num(made["id"]))
	again()
	inOrder(t, a.get(board), "Week hidden 0", "[0 Sales · Sent", "total 2", "[1 Customers", "[2 Mind", "<strong>Monday</strong>", "[3 Units by good", "counts")
	post(at, url.Values{"order": {"2,0,1,3"}}, 200)
	inOrder(t, a.get(board), "[0 Mind", "[1 Sales", "[2 Customers", "[3 Units")
	// Each reader gets their own rows.
	a.token = "agent"
	has(t, a.get(board), "Sales · Sent", "total 1 ")
	without(t, a.get(board), "total 2 all /app/sales")

	// Which one opens first: for a role, and then for oneself.
	first := func(role, version, board string, want int, more ...string) {
		t.Helper()
		form := url.Values{"page": {"/board"}, "role": {role}, "version": {version}, "first": {board}}
		for _, x := range more {
			form.Set(x, "yes")
		}
		post("/own-pages", form, want)
	}
	first("agent", "0", "1", 403)
	a.token = "admin"
	first("chief", "0", "1", 422)
	first("*", "0", "1", 404)
	first("agent", "0", "gone", 404)
	a.token = "agent"
	has(t, a.get("/board"), "Week hidden")
	a.token = "admin"
	first("agent", "0", "start", 200)
	has(t, a.get("/board?board=start"), "agent!;")
	a.token = "agent"
	has(t, a.get("/board"), "Start hidden", "first ;")
	first("", "0", "1", 200)
	again()
	has(t, a.get("/board"), "Week hidden", "first !;")
	has(t, a.get("/board?board=start"), "Start hidden")
	first("", "0", "", 409, "reset")
	first("", "1", "", 200, "reset")
	has(t, a.get("/board"), "Start hidden")
	// Whoever cannot see their first one any more gets the usual one.
	first("", "2", "1", 200)
	has(t, a.get("/board"), "Week hidden")
	a.token = "admin"
	post(at, url.Values{"shared": {""}}, 200)
	a.token = "agent"
	has(t, a.get("/board"), "Start hidden")
}

func (a *suite) keepText(path string, form url.Values) string {
	a.t.Helper()
	w := a.send(path, form)
	if w.Code != 200 {
		a.t.Fatalf("%s returned %d: %s", path, w.Code, w.Body.String())
	}
	return w.Body.String()
}

// A list on a card that names a field the reader does not see shows nothing. It
// must not show other records, or tell about the field.
func TestCardsKeepHiddenFieldsHidden(t *testing.T) {
	a, again := arrangingHouse(t, `"Views":{"sales":`, `"Views":{"customers":{"grouped":[{"Field":"cus_grp_fk","Op":"present"}]},"sales":`)
	const page = "/customers/1"
	board := a.keep("/own-boards", url.Values{"name": {"Week"}, "shared": {"agent"}}, 200)
	at := fmt.Sprintf("/own-boards/%d", num(board["id"]))
	cards, order := map[string]string{}, "main:"
	for i, query := range []string{"cus_grp_fk=1", "cus_grp_fk=missing", "sort=-cus_grp_fk", "sort=cus_name,cus_grp_fk", "group=cus_grp_fk", "where=cus_grp_fk:eq:1", "where=1~cus_name:has:a%26where=1~cus_grp_fk:eq:1", "sort=cus_name%26sort=cus_grp_fk", "sort=--cus_grp_fk", "sort=cus_grp_fk.nope", "period=cus_grp_fk", "scope=grouped", "sal_secret=Secretperson", "where=sal_secret:eq:Secretperson"} {
		on := "customers"
		if strings.Contains(query, "sal_") {
			on = "sales"
		}
		name := fmt.Sprintf("card:%d", i)
		cards[name] = fmt.Sprintf(`{"kind":"list","name":"Quiet %d","on":%q,"query":%q}`, i, on, strings.ReplaceAll(query, "%26", "&"))
		order += " " + name
		a.keep(at, url.Values{"card": {cards[name]}}, 200)
	}
	a.lay(page, "*", 0, spread(t, order, cards), 200)
	again()
	shown := fmt.Sprintf("/board?board=%d", num(board["id"]))
	has(t, a.get(page), "Quiet 0", "Quiet 13", "/customers?cus_grp_fk=1")
	has(t, a.get(shown), "Quiet 0", "Quiet 13", "hidden 0")
	a.token = "agent"
	for _, path := range []string{page, page + "?arrange=yes", shown} {
		without(t, a.get(path), "Quiet", "cus_grp", "Secretperson")
	}
	has(t, a.get(shown), "hidden 14")
	for _, card := range cards {
		a.keep("/own-pages/card", url.Values{"page": {page}, "card": {card}}, 422)
	}
	// What a list does not know is not kept.
	a.lay(page, "", 0, spread(t, "main: card:x", map[string]string{"card:x": `{"kind":"list","on":"customers","query":"bogus=Secretword&cols=cus_name&sort=cus_name"}`}), 200)
	has(t, a.get(page), "/customers?sort=cus_name")
	without(t, a.get(page), "Secretword", "bogus")
}

// What nobody sees any more never keeps somebody from saving.
func TestOwnPagesHaveRoom(t *testing.T) {
	a, _ := arrangingHouse(t)
	const page = "/customers/1"
	old := "main:"
	for i := range 78 {
		old += fmt.Sprintf(" old%d", i)
	}
	a.lay(page, "", 0, spread(t, old, nil), 200)
	a.lay(page, "", 1, spread(t, "main: orders details group | side: notes files", nil), 200)
	inOrder(t, a.get(page), "Orders", "Details", "Grouped", "No notes", "No files")
	cards, full := map[string]string{}, "main:"
	for i := range 24 {
		name := fmt.Sprintf("card:%d", i)
		cards[name], full = `{"kind":"text","text":"`+strings.Repeat("<", 2000)+`"}`, full+" "+name
	}
	has(t, a.keepText("/own-pages/card", url.Values{"page": {page}, "card": {cards["card:1"]}}), "&lt;&lt;")
	form := url.Values{"page": {page}, "placed": {spread(t, full, cards)}}
	if w := a.send("/own-pages", form); w.Code != 422 || !strings.Contains(w.Body.String(), "too much on the cards") {
		t.Fatal(w.Code, w.Body.String())
	}
}

// Two windows that take the same card off a dashboard take off one.
func TestCardsOnBoardsOnce(t *testing.T) {
	a, _ := arrangingHouse(t)
	at := fmt.Sprintf("/own-boards/%d", num(a.keep("/own-boards", url.Values{"name": {"Week"}}, 200)["id"]))
	for _, said := range []string{"One", "Two", "Three"} {
		a.keep(at, url.Values{"text": {"yes"}, "said": {said}}, 200)
	}
	key := regexp.MustCompile(`\[0 [^\]]*key (card:[0-9a-f]+)`).FindStringSubmatch(a.get("/board?board=1"))[1]
	a.keep(at, url.Values{"tile": {"0"}, "report": {""}, "drop": {"yes"}}, 409)
	a.keep(at, url.Values{"tile": {"0"}, "report": {key}, "drop": {"yes"}}, 200)
	a.keep(at, url.Values{"tile": {"0"}, "report": {key}, "drop": {"yes"}}, 409)
	has(t, a.get("/board?board=1"), "Two", "Three")
}

// A page that draws its parts only on one of its tabs has a link only there, and
// the link keeps the tab.
func TestArrangeLinkNeedsParts(t *testing.T) {
	dir := arranging(t)
	if e := os.WriteFile(filepath.Join(dir, "pages/customers/[id].html"), []byte(`<main id="app">Start {{with arrangeHere}}<a class="x" href="{{.}}"><b>Arrange</b></a>{{end}} middle{{if eq (query "tab") "more"}}<div data-parts><div data-column="main"><p data-part="one">First</p><p data-part="two">Second</p></div></div>{{end}}</main>`), 0o600); e != nil {
		t.Fatal(e)
	}
	a := open(t, bk.Options{Dir: dir, File: filepath.Join(t.TempDir(), "state.json"), HoldSchedules: true, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}})
	a.token = "admin"
	has(t, a.get("/customers/1"), "Start  middle")
	without(t, a.get("/customers/1")+a.get("/customers/1?find=two+words&tab=no"), "Arrange")
	has(t, a.get("/customers/1?tab=more"), `href="/app/customers/1?arrange=yes&amp;tab=more"`)
	has(t, a.get("/customers/1?arrange=yes&tab=more"), "<nav>", `data-arrange-part="two"`)
	made := a.lay("/customers/1?tab=more", "", 0, spread(t, "main: two one", nil), 200)
	if made["href"] != "/customers/1?tab=more" {
		t.Fatal(made)
	}
	inOrder(t, a.get("/customers/2?tab=more"), "Second", "First")
}

// A drag from an older page, and one of two equal cards, change nothing.
func TestDraggingOnBoardsOnce(t *testing.T) {
	a, _ := arrangingHouse(t)
	at := fmt.Sprintf("/own-boards/%d", num(a.keep("/own-boards", url.Values{"name": {"Week"}}, 200)["id"]))
	for _, said := range []string{"Same", "Same", "Three"} {
		a.keep(at, url.Values{"text": {"yes"}, "said": {said}}, 200)
	}
	mark := func() string {
		return regexp.MustCompile(`mark ([0-9a-f]+)`).FindStringSubmatch(a.get("/board?board=1"))[1]
	}
	was := mark()
	a.keep(at, url.Values{"order": {"2,0,1"}, "was": {was}}, 200)
	a.keep(at, url.Values{"order": {"2,0,1"}, "was": {was}}, 409)
	inOrder(t, a.get("/board?board=1"), "Three", "Same", "Same")
	key := regexp.MustCompile(`\[1 [^\]]*key (card:[0-9a-f]+ 2)`).FindStringSubmatch(a.get("/board?board=1"))[1]
	a.keep(at, url.Values{"tile": {"1"}, "report": {key}, "drop": {"yes"}}, 200)
	a.keep(at, url.Values{"tile": {"1"}, "report": {key}, "drop": {"yes"}}, 409)
	has(t, a.get("/board?board=1"), "Same", "Three")
}

// A shared list that sorts or narrows by a field that somebody does not see is
// not there for them, and a hidden column is left out.
func TestSharedListsKeepHiddenFieldsHidden(t *testing.T) {
	saved := `{"route":"saved_views","table":"view_viw","fields":[
		{"name":"viw_id","label":"View ID","type":"integer","description":"View ID."},
		{"name":"viw_version","label":"Version","type":"integer","description":"Version."},
		{"name":"viw_name","label":"Name","type":"string","description":"Name."},
		{"name":"viw_page","label":"Page","type":"string","description":"Page."},
		{"name":"viw_query","label":"Address","type":"string","description":"Address.","optional":true},
		{"name":"viw_usr_fk","label":"Saved by","type":"integer","description":"Saved by."},
		{"name":"viw_shared","label":"Shared","type":"boolean","description":"Shared."},
		{"name":"viw_removed","label":"Removed","type":"boolean","description":"Removed."}]},{"route":"groups"`
	a, _ := arrangingHouse(t, `{"route":"groups"`, saved, `"OwnPages":{`, `"SavedViews":{"Resource":"saved_views","Name":"viw_name","Page":"viw_page","Query":"viw_query","Owner":"viw_usr_fk","Shared":"viw_shared","Removed":"viw_removed"},"OwnPages":{`)
	for name, query := range map[string]string{"By group": "sort=-cus_grp_fk", "One group": "cus_grp_fk=1", "Columns": "cols=cus_name,cus_grp_fk", "By name": "sort=cus_name", "Per day": "mode=calendar&day=cus_grp_fk"} {
		a.keep("/views", url.Values{"page": {"customers"}, "name": {name}, "query": {query}, "shared": {"yes"}}, 200)
	}
	board := func() string {
		id := num(a.keep("/own-boards", url.Values{"name": {"Lists"}}, 200)["id"])
		return a.get(fmt.Sprintf("/board?board=%d&edit=yes", id))
	}
	a.keep("/views", url.Values{"page": {"sales"}, "name": {"One buyer"}, "query": {"sal_secret=Secretperson"}, "shared": {"yes"}}, 200)
	has(t, board(), "By group", "One group", "Columns", "By name", "cus_grp_fk")
	a.token = "agent"
	page := board()
	has(t, page, "Columns", "By name")
	without(t, page, "By group", "One group", "Per day", "cus_grp", "One buyer", "Secretperson")
}

// A view whose rule uses a field that a role does not see is not there for that
// role. Its records would be the wrong ones, and the right ones would tell what
// is in the field.
func TestViewsThatARoleHasNot(t *testing.T) {
	dir := arranging(t, `"Views":{"sales":`, `"Views":{"customers":{"grouped":[{"Field":"cus_grp_fk","Op":"present"}],"loose":[{"Field":"cus_grp_fk","Op":"missing"}],"other":[{"Field":"cus_grp_fk","Op":"not","Values":["9"]}],"named":[{"Field":"cus_name","Op":"present"}]},"sales":`)
	if e := os.WriteFile(filepath.Join(dir, "pages/customers/index.html"), []byte(`<main id="app" source="customers" live>{{len .allRows}} shown, {{tally "customers" "grouped"}} and {{len (scope (rows "customers") "customers" "other")}} counted</main>`), 0600); e != nil {
		t.Fatal(e)
	}
	a, again := houseIn(t, dir)
	again()
	without(t, a.get("/customers"), " 0 counted")
	views := []string{"grouped", "loose", "other"}
	for _, scope := range append(views, "named") {
		a.do("GET", "/export/customers?scope="+scope, "", 200)
		a.do("GET", "/customers?scope="+scope, "", 200)
		a.do("GET", "/api/own-reports?on=customers&sum=count&scope="+scope, "", 200)
	}
	a.token = "agent"
	has(t, a.do("GET", "/customers?scope=named", "", 200), "shown, 0 and 0 counted")
	a.do("GET", "/export/customers?scope=named", "", 200)
	a.do("GET", "/api/own-reports?on=customers&sum=count&scope=named", "", 200)
	for _, scope := range views {
		page := a.do("GET", "/customers?scope="+scope, "", 422)
		has(t, page, "This view uses something that is not shown to you.", `/customers">Show the whole list`)
		without(t, page+a.do("GET", "/export/customers?scope="+scope, "", 422), "cus_grp", "Secretperson")
		a.do("GET", "/api/own-reports?on=customers&sum=count&scope="+scope, "", 422)
	}
}

// The server chooses what fits a link by itself. A hidden field in that view
// does not switch off its other rules, so what fits is found in a long list too.
func TestChoicesOfAViewWithAHiddenField(t *testing.T) {
	a, again := arrangingHouse(t, `{"name":"sal_cus_fk",`, `{"name":"sal_cus_fk","fits":"usable",`, `"Views":{"sales":`, `"Views":{"customers":{"usable":[{"Field":"cus_name","Op":"not","Values":["Old"]},{"Field":"cus_grp_fk","Op":"not","Values":["2"]}]},"sales":`)
	for i := range 230 {
		name := "Old"
		if i > 226 {
			name = fmt.Sprint("Zed ", i-226)
		}
		a.do("POST", "/api/customers", fmt.Sprintf(`{"cus_name":%q}`, name), 200)
	}
	again()
	for _, who := range []string{"admin", "agent"} {
		a.token = who
		w := a.send("/query/references", url.Values{"resource": {"sales"}, "field": {"sal_cus_fk"}, "q": {""}})
		if w.Code != 200 {
			t.Fatal(who, w.Code, w.Body.String())
		}
		has(t, w.Body.String(), "Harbor", "Zed 1", "Zed 2", "Zed 3")
		without(t, w.Body.String(), "Old")
	}
}

// A report that chooses by a hidden field would have the wrong numbers, so a
// role cannot be given one.
func TestReportsNeedWhatTheyChooseBy(t *testing.T) {
	report := `"Reports":{"grouped":{"Description":"Customers in a group.","Metrics":{},"Collections":{"now":{"Resource":"sales","Scope":"mine","Sum":"sal_id"}}}},"Views":{"sales":{"mine":[{"Field":"sal_done","Op":"present"}],`
	for hidden, wrong := range map[string]string{"": "", `"sales":["sal_done"],`: "role agent needs sal_done for the report grouped"} {
		dir := arranging(t, `"Views":{"sales":{`, report, `"Hidden":{"customers":["cus_grp_fk"],`, `"Reports":["grouped"],"Hidden":{"customers":["cus_grp_fk"],`+hidden)
		x, e := bk.Open(bk.Options{Dir: dir, CheckOnly: true})
		if e == nil {
			x.Close()
		}
		if (e == nil) != (wrong == "") || e != nil && !strings.Contains(e.Error(), wrong) {
			t.Errorf("%q: %v, and not %q", hidden, e, wrong)
		}
	}
}
