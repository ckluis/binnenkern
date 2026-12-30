package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// reporting adds reports and dashboards to the counting house, and an agent who
// sees only their own sales.
func reporting(t testing.TB, change ...string) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(name[4:], "_", " "), kind, more)
	}
	kept := func(route, p string) string {
		return fmt.Sprintf(`{"route":%q,"table":"kept_%s","fields":[%s]},`, route, p, strings.Join([]string{field(p+"_id", "integer", ""), field(p+"_version", "integer", ""), field(p+"_name", "string", ""), field(p+"_body", "string", `,"optional":true`), field(p+"_usr_fk", "integer", ""), field(p+"_shared", "string", `,"optional":true`), field(p+"_removed", "boolean", `,"default":false`)}, ","))
	}
	shelf := func(route, p, body string) string {
		return fmt.Sprintf(`"Resource":%q,"Name":"%s_name",%q:"%s_body","Owner":"%s_usr_fk","Shared":"%s_shared","Removed":"%s_removed"`, route, p, body, p, p, p, p)
	}
	dir := countingHouse(t, append([]string{
		`{"route":"groups"`, kept("own_reports", "rep") + kept("own_boards", "brd") + `{"route":"groups"`,
		`{"name":"sal_status"`, field("sal_done", "date", `,"optional":true`) + "," + field("sal_paid", "boolean", `,"default":false`) + "," + field("sal_secret", "string", `,"optional":true,"privacy":{"class":"personal","subject":"buyer","purpose":"delivery"}`) + `,{"name":"sal_status"`,
		`"Envelopes":{`, `"Presentation":{"sales":{"Views":["sent"]}},"OwnReports":{` + shelf("own_reports", "rep", "Query") + `,"Page":"report","Ready":{"units":{"Name":"Units by good","Query":"on=sale_lines&by=sln_god_fk&sum=sln_count:sum"},"speed":{"Name":"Days to finish","Query":"on=sales&sum=sal_day..sal_done:avg&dated=sal_day&period=thisYear","Roles":["agent"]}},"Boards":{` + shelf("own_boards", "brd", "Tiles") + `,"Page":"board","Ready":{"start":{"Name":"Start","Tiles":[{"report":"units","wide":2},{"report":"speed","wide":1}]}}}},"Envelopes":{`,
		`"Views":{`, `"Views":{"sales":{"sent":[{"Field":"sal_status","Op":"eq","Values":["Sent"]}]},`,
		`"Policies":{`, `"Policies":{"agent":{"Shared":["users","goods"],"Owner":{"sales":"sal_usr_fk"},"Pages":["sales","report","board"],"Hidden":{"sale_lines":["sln_cost"]}},`,
	}, change...)...)
	for name, text := range map[string]string{
		"pages/sales/index.html": `<main id="app" source="sales" live>{{len .allRows}} sales{{range activeFilters "sales"}} [{{.label}} {{.op}} {{.value}}]{{end}}</main>`,
		"pages/sales/[id].html":  `<main id="app">Sale {{.sal_id}}</main>`,
		"pages/report.html": `<main id="app" live>{{$p := ownReportPage}}{{range $p.Reports}}<a href="{{.Href}}">{{.Name}}</a>{{if .Mine}} mine{{end}}{{range .Roles}} {{.}}{{end}};{{end}}
{{with $p.Problem}}problem: {{.}}{{end}}{{with $p.CalcProblem}}calculation: {{.}}{{end}}{{if $p.Missing}}missing{{end}}{{if $p.Changed}}changed{{end}}{{with $p.For}}for {{.Name}} at {{$p.At}} {{$p.Title}} query {{$p.Query}}{{range $p.Charts}} <a href="{{.Href}}">{{.Key}}</a>{{end}}{{range $p.Keep}} keeps {{.}}{{end}}{{end}}
{{with $p.Answer}}<h1>{{.Title}}</h1>{{.Draw 5}}{{.Href}}{{range .Rows}}<li><a href="{{.Href}}">{{.Label}}</a>{{range .Values}} {{.Text}}{{end}}</li>{{end}}{{end}}
sources{{range $p.Sources}} {{.Key}}{{end}}; by{{range $p.AddBy}} {{.Title}}:{{range .Entries}} {{.Key}}{{end}}{{end}}; sum{{range $p.AddSum}} {{.Label}}:{{range .Ways}} {{.Key}}{{end}}{{end}};</main>`,
		"pages/board.html": `<main id="app" live>{{$b := ownBoard}}{{$b.Board.Name}}{{if $b.Missing}}missing{{end}} hidden {{$b.Hidden}}{{range $b.Tiles}} [{{.At}} {{.Name}} {{.Wide}} {{.Gone}}{{if .Always}}always{{end}}{{with .Answer}}{{.Draw 4}}{{range .Total.Values}}={{.Text}}{{end}}{{end}}{{with .Card}} {{.kind}} {{.number}} {{range .fields}} {{.}}{{end}}{{end}}{{if .Own}} own {{.Own}}{{end}}{{range .Periods}}{{if .Active}} on {{.Label}}{{end}}{{end}}{{with .Change}} <a href="{{.}}">change</a>{{end}}{{range .Fields}}{{if .Active}} +{{.Key}}{{end}}{{end}}{{if $b.Edit}} key {{.Report}}{{end}}]{{end}}</main>`,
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
func reportingHouse(t *testing.T) (*suite, func(...string)) {
	t.Helper()
	o := bk.Options{Dir: reporting(t), DatabaseURL: os.Getenv("BK_FIGURES_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC) }}
	for i, role := range []string{"admin", "agent", "chief", "clerk"} {
		o.Identities = append(o.Identities, bk.Identity{Login: role, User: i + 1, Role: role, Secret: role})
	}
	return bothWays(t, o)
}

func (a *suite) send(path string, form url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "http://localhost"+path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Authorization", "Bearer "+a.token)
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	return w
}

// keep sends a form of a report or a board.
func (a *suite) keep(path string, form url.Values, want int) map[string]any {
	a.t.Helper()
	w := a.send(path, form)
	if w.Code != want {
		a.t.Fatalf("%s %v returned %d: %s", path, form, w.Code, w.Body.String())
	}
	x := map[string]any{}
	json.Unmarshal(w.Body.Bytes(), &x)
	return x
}

// An agent gets no report that chooses, groups or counts by what a company
// marked as personal, also not one that a person keeps. The person does.
func TestReportsForAgentsKeepPersonalFields(t *testing.T) {
	o := bk.Options{Dir: reporting(t, `"OwnReports":{`, `"OwnFields":{"Resources":["sales"]},"OwnReports":{`), DatabaseURL: os.Getenv("BK_FIGURES_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC) }}
	o.Identities = []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}
	a, again := bothWays(t, o)
	a.token = "admin"
	a.do("POST", "/api/own-fields", `{"op":"add","resource":"sales","kind":"text","label":"Illness","personal":true}`, 200)
	a.do("POST", "/api/own-fields", `{"op":"add","resource":"sales","kind":"number","label":"Weight","personal":true}`, 200)
	a.sale(1, 1, "2026-07-01", "Sent", sold(1, 2, 10, 5))
	sale := a.one("sales/1")
	a.do("PATCH", "/api/sales/1", fmt.Sprintf(`{"sal_version":%v,"sal_x_illness":"BROKENLEG","sal_x_weight":8317}`, sale["sal_version"]), 200)
	const chosen = "on=sales&where=sal_x_illness:has:BROKEN"
	a.keep("/own-reports", url.Values{"name": {"Unwell"}, "query": {chosen}}, 200)
	again()
	has(t, a.get("/api/own-reports?"+chosen), `"count":1`)
	call := func(name, in string) string {
		return strings.ReplaceAll(a.do("POST", "/mcp", fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, name, in), 200), `\"`, `"`)
	}
	for _, in := range []string{`"where":["sal_x_illness:has:BROKEN"]`, `"where":["1~sal_x_illness:has:BROKEN","1~sal_status:is:Sent"]`, `"where":["sal_x_weight:gt:8000"]`, `"where":["sal_x_illness:present"]`, `"where":["sal_secret:present"]`, `"by":["sal_x_illness"]`, `"sum":["sal_x_weight:sum"]`, `"sum":["=[sal_x_weight:sum]*1||Z"]`} {
		if got := call("report", `{"on":"sales",`+in+`}`); !strings.Contains(got, `"isError":true`) {
			t.Errorf("a report with %s gives %s", in, got)
		}
	}
	if got := call("report", `{"report":"1"}`); !strings.Contains(got, "private field") {
		t.Error("a kept report gives", got)
	}
	if got := call("report_choices", `{}`); strings.Contains(got, "BROKEN") || !strings.Contains(got, "Units by good") {
		t.Error(got)
	}
	if got := call("report", `{"on":"sales","q":"brokenleg"}`); !strings.Contains(got, `"count":0`) {
		t.Error("words find", got)
	}
	if got := call("report", `{"on":"sales","by":["sal_status"]}`); strings.Contains(got, `"isError":true`) || strings.Contains(got, `"count":0,`) {
		t.Error(got)
	}
}

// asked shortens a report to its groups and numbers.
func (a *suite) asked(query string) string {
	a.t.Helper()
	x := a.one("own-reports?" + query)
	var out []string
	row := func(y map[string]any) string {
		text := fmt.Sprint(y["label"])
		for _, key := range []string{"cells", "values", "before"} {
			list, _ := y[key].([]any)
			for i, v := range list {
				text += map[bool]string{true: " ", false: "/"}[i == 0] + plain(v.(map[string]any)["number"])
			}
		}
		return text
	}
	for _, y := range x["rows"].([]any) {
		out = append(out, row(y.(map[string]any)))
	}
	if len(out) == 0 {
		return row(x["total"].(map[string]any))
	}
	return strings.Join(out, "; ")
}
func plain(v any) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprint(v)
}

// Set BK_FIGURES_TEST_DATABASE to compare with PostgreSQL.
func TestOwnReports(t *testing.T) {
	a, check := reportingHouse(t)
	sale := func(customer, person int, day, done, status string, paid bool, lines ...string) {
		t.Helper()
		x := map[string]any{"sal_cus_fk": customer, "sal_status": status, "sal_paid": paid}
		if person > 0 {
			x["sal_usr_fk"] = person
		}
		if day != "" {
			x["sal_day"] = day
		}
		if done != "" {
			x["sal_done"] = done
		}
		var own []any
		for _, l := range lines {
			var one any
			if e := json.Unmarshal([]byte(l), &one); e != nil {
				t.Fatal(e)
			}
			own = append(own, one)
		}
		x["sale_lines"] = own
		b, _ := json.Marshal(x)
		a.do("POST", "/api/sales", string(b), 200)
	}
	sale(1, 2, "2026-07-01", "2026-07-05", "Sent", true, sold(1, 2, 200, 120), sold(3, 10, 50, 20))
	sale(1, 1, "2026-07-10", "2026-07-11", "Sent", false, sold(2, 1, 300.10, 180.05))
	sale(2, 2, "2026-07-14", "", "Sent", false, sold(1, 1, 100, 60), sold(0, 1, 25, 0))
	sale(3, 0, "", "", "Sent", true, sold(3, 4, 20, 8))
	sale(3, 2, "2026-07-02", "2026-07-12", "Draft", false, sold(1, 9, 900, 540))
	sale(1, 2, "2026-06-01", "2026-06-02", "Sent", true, sold(1, 1, 100, 60))
	sale(2, 1, "2026-04-28", "2026-05-08", "Sent", true, sold(1, 5, 500, 300))
	sale(2, 1, "2025-07-03", "2025-07-09", "Sent", true, sold(2, 2, 600, 360))

	const lines = "on=sale_lines&sum=sln_amount:sum"
	for _, x := range [][2]string{
		{"on=sales", "Total 8"},
		{"on=sales&by=sal_cus_fk", "Harbor 3; Mill 3; Walk in 2"},
		{"on=sales&by=sal_cus_fk&sort=name", "Harbor 3; Mill 3; Walk in 2"},
		{"on=sales&by=sal_cus_fk&sort=-name", "Walk in 2; Mill 3; Harbor 3"},
		{"on=sales&by=sal_cus_fk&sort=count", "Walk in 2; Harbor 3; Mill 3"},
		{"on=sales&by=sal_cus_fk.cus_grp_fk", "Dealers 6; Without cus · grp 2"},
		{"on=sales&by=sal_status", "Draft 1; Sent 7"},
		{"on=sales&by=sal_paid", "Yes 5; No 3"},
		{"on=sales&scope=sent&by=sal_status", "Sent 7"},
		{"on=sales&sum=sal_paid:share", "Total 62.5"},
		{"on=sales&sum=sal_cus_fk:unique&by=sal_usr_fk", "Bo 3; Ada 2; Without usr 1"},
		// Months without sales keep their place, and no day comes last.
		{"on=sales&by=sal_day:month&where=sal_day:gte:2026-01-01", "April 2026 1; May 2026 0; June 2026 1; July 2026 4"},
		{"on=sales&by=sal_day:quarter", "Q3 2025 1; Q4 2025 0; Q1 2026 0; Q2 2026 2; Q3 2026 4; Without day 1"},
		{"on=sales&by=sal_day:year", "2025 1; 2026 6; Without day 1"},
		{"on=sales&by=sal_day:week&dated=sal_day&period=thisMonth", "Week of Jun 29, 2026 2; Week of Jul 6, 2026 1; Week of Jul 13, 2026 1"},
		{"on=sales&by=sal_day:day&dated=sal_day&period=2026-07-01..2026-07-03", "Jul 1, 2026 1; Jul 2, 2026 1"},
		// How long work takes counts only what is finished.
		{"on=sales&sum=sal_day..sal_done:avg&sum=sal_day..sal_done:med&sum=sal_day..sal_done:min&sum=sal_day..sal_done:max", "Total 5.333333/5/1/10"},
		{"on=sales&by=sal_cus_fk&sum=sal_day..sal_done:med", "Walk in 10; Mill 8; Harbor 1"},
		{lines + "&by=sln_god_fk", "Saw 1800; Drill 900.1; Line 70; Without god 25"},
		{lines + "&sum=sln_count:max&by=sln_god_fk&limit=2", "Saw 1800/9; Drill 900.1/2; Other (2) 95/-"},
		{lines + "&by=sln_god_fk.god_kind", "Tool 2700.1; Rope 70; Without god · kind 25"},
		{lines + "&by=sln_sal_fk.sal_day:month&dated=sln_sal_fk.sal_day&period=thisYear", "April 2026 500; May 2026 0; June 2026 100; July 2026 1575.1"},
		{lines + "&by=sln_sal_fk.sal_cus_fk&by=sln_status", "Mill 0/1225 1225; Walk in 900/20 920; Harbor 0/650.1 650.1"},
		{"on=sale_lines&scope=sent&by=sln_sal_fk.sal_cus_fk&sum=sln_amount:sum&sum=sln_amount:avg&sum=count", "Mill 1225/306.25/4; Harbor 650.1/162.525/4; Walk in 20/20/1"},
		// A month that still runs is compared with as many days of the other.
		{"on=sales&by=sal_cus_fk&dated=sal_day&period=thisMonth&compare=prior", "Harbor 2 1; Mill 1 0; Walk in 1 0"},
		{"on=sales&by=sal_day:month&dated=sal_day&period=thisQuarter&compare=prior", "July 2026 4 0"},
		{"on=sales&dated=sal_day&period=thisMonth&compare=year", "Total 4 1"},
		{"report=units", "Line 14; Saw 18; Drill 3; Without god 1"},
	} {
		if x[0] == "report=units" {
			x[1] = "Saw 18; Line 14; Drill 3; Without god 1"
		}
		if got := a.asked(x[0]); got != x[1] {
			t.Errorf("%s\n got %s\nwant %s", x[0], got, x[1])
		}
	}
	// What an address cannot mean is refused, in the same words as what
	// somebody cannot see.
	for _, bad := range []string{"on=nothing", "on=own_reports", "on=sales&by=sal_nothing", "on=sales&by=sal_secret", "on=sales&by=sal_day:hour", "on=sales&by=sal_cus_fk:month", "on=sales&by=sal_status&by=sal_status", "on=sales&by=sal_status&by=sal_paid&by=sal_usr_fk", "on=sales&sum=sal_status:sum", "on=sales&sum=sal_id:sum", "on=sales&sum=sal_day..sal_cus_fk:avg", "on=sales&period=thisMonth", "on=sales&dated=sal_day&period=soon", "on=sales&dated=sal_cus_fk", "on=sales&scope=gone", "on=sales&sort=sal_id", "on=sales&chart=pie", "on=sales&where=sal_day:in:x", "on=sales&compare=ever", "on=sales&where=sal_cus_fk.cus_name:has:x"} {
		has(t, a.do("GET", "/api/own-reports?"+bad, "", 422), "no longer exists or that you cannot see")
	}
	a.do("GET", "/api/own-reports?report=nothing", "", 404)

	// Every group leads to its records, and the list counts the same ones.
	for _, query := range []string{"on=sales&by=sal_cus_fk", "on=sales&by=sal_cus_fk.cus_grp_fk&where=sal_status:eq:Sent", "on=sales&by=sal_status&where=sal_status:eq:Sent&where=sal_status:eq:Draft", "on=sales&by=sal_day:week&dated=sal_day&period=thisYear", "on=sales&by=sal_day:quarter&scope=sent", "on=sales&by=sal_paid&q=harbor", "on=sales&by=sal_usr_fk"} {
		x := a.one("own-reports?" + query)
		for _, y := range x["rows"].([]any) {
			row := y.(map[string]any)
			has(t, a.get(row["href"].(string)), fmt.Sprintf(">%v sales", row["values"].([]any)[0].(map[string]any)["number"]))
		}
	}
	has(t, a.get("/sales?where=sal_cus_fk.cus_grp_fk:eq:1"), "6 sales", "[cus · grp is Dealers]")

	// An agent counts only their own sales, and cannot name what is hidden.
	a.token = "agent"
	for _, x := range [][2]string{
		{"on=sales&by=sal_cus_fk.cus_name", ""},
		{"on=sales&by=sal_status", "Draft 1; Sent 3"},
		{lines + "&by=sln_god_fk", "Saw 1300; Line 50; Without god 25"},
		{"report=speed", "Total 5"},
	} {
		if x[1] == "" {
			a.do("GET", "/api/own-reports?"+x[0], "", 422)
		} else if got := a.asked(x[0]); got != x[1] {
			t.Errorf("agent %s\n got %s\nwant %s", x[0], got, x[1])
		}
	}
	for _, bad := range []string{"on=sale_lines&sum=sln_cost:sum", "on=customers", "on=buys", "on=sales&where=sal_cus_fk.cus_grp_fk:eq:1"} {
		has(t, a.do("GET", "/api/own-reports?"+bad, "", 422), "no longer exists or that you cannot see")
	}
	page := a.get("/report?on=sale_lines")
	has(t, page, "sources sale_lines sales;", "sln_amount:sum")
	without(t, page, "sln_cost", "cus_grp_fk")
	a.token = "chief"
	a.do("GET", "/report", "", 404)
	a.do("POST", "/own-reports", `name=x&query=on%3Dcustomers`, 403)

	// The page draws the chart, and leaves out what people cannot see.
	a.token = "admin"
	page = a.get("/report?" + lines + "&by=sln_god_fk")
	has(t, page, "<h1>Total amount by god</h1>", "bk-bars", ">Saw</span>", "$1,800.00", "sources buy_lines buys customers sale_lines sales;", "sln_sal_fk.sal_cus_fk")
	without(t, page, "sal_secret", "own_reports")
	has(t, a.get("/report?on=sales&by=sal_day:month&sum=sal_day..sal_done:avg&sum=sal_day..sal_done:med&chart=line"), "<svg", `class="bk-c2" d="M`)
	has(t, a.get("/report?on=sales&by=sal_status&chart=share"), "bk-whole", "87.5%")
	has(t, a.get("/report?on=customers&by=cus_gone"), "problem:")
	has(t, a.do("GET", "/report?on=sales&daysFrom=sal_day&daysUntil=sal_done", "", 303))
	without(t, a.get("/report?on=sales&by=sal_day:month&by=sal_status"), "style=")
	csv := a.get("/api/own-reports?format=csv&" + lines + "&by=sln_sal_fk.sal_day:month&by=sln_status")
	has(t, csv, "\ufeffsal · day,Draft,Sent,Total\r\n2025-07-01,0,600,600\r\n", "\r\nWithout sal · day,0,20,20\r\n")

	var paths []string
	for _, on := range []string{
		"on=sales&by=sal_cus_fk&by=sal_status&sum=count&sum=sal_day..sal_done:med", "on=sales&by=sal_day:week&by=sal_usr_fk", "on=sales&q=mill&by=sal_status", "on=sales&where=sal_usr_fk:has:bo", "on=sales&where=sal_cus_fk.cus_grp_fk:missing", "on=sales&where=sal_cus_fk.cus_name:eq:Mill&by=sal_paid", "on=sales&where=sal_cus_fk.cus_grp_fk:not:1",
		lines + "&by=sln_god_fk&by=sln_sal_fk.sal_day:month&sum=sln_count:min", lines + "&scope=sent&by=sln_sal_fk.sal_day:quarter&by=sln_sal_fk.sal_cus_fk", lines + "&scope=sent&dated=sln_sal_fk.sal_day&period=2026-07-02..2026-07-14&compare=prior", lines + "&scope=sent&by=sln_sal_fk.sal_usr_fk&dated=sln_sal_fk.sal_day&period=lastMonth", "on=sales&dated=sal_day&period=2030", "on=sales&by=sal_status&dated=sal_day&period=2030", "on=buys&by=buy_day:day", "on=customers&by=cus_name&by=cus_grp_fk",
	} {
		paths = append(paths, "/api/own-reports?"+on)
	}
	check(append(paths, "/board?board=start", "/report?report=units")...)
	a.token = "agent"
	check("/api/own-reports?on=sales&by=sal_day:month&by=sal_status", "/api/own-reports?"+lines+"&scope=sent&by=sln_god_fk&sum=sln_amount:avg", "/api/own-reports?"+lines+"&by=sln_sal_fk.sal_usr_fk", "/board?board=start", "/report?report=speed")
}

// Any question gives the same answer from memory and from PostgreSQL.
func TestOwnReportsAgree(t *testing.T) {
	if os.Getenv("BK_FIGURES_TEST_DATABASE") == "" {
		t.Skip("set BK_FIGURES_TEST_DATABASE to an empty database")
	}
	a, check := reportingHouse(t)
	dice := rand.New(rand.NewPCG(7, 11))
	for i := range 60 {
		var lines []string
		for range 1 + dice.IntN(3) {
			lines = append(lines, sold(dice.IntN(4), 1+dice.IntN(9), float64(dice.IntN(90000))/100, float64(dice.IntN(900))/100))
		}
		day := ""
		if dice.IntN(9) > 0 {
			day = time.Date(2026, 1, 1+dice.IntN(300), 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
		}
		a.sale(1+dice.IntN(3), dice.IntN(4), day, []string{"Sent", "Sent", "Draft"}[i%3], lines...)
	}
	bys := []string{"sln_god_fk", "sln_god_fk.god_kind", "sln_sal_fk.sal_cus_fk", "sln_sal_fk.sal_usr_fk", "sln_sal_fk.sal_day:month", "sln_sal_fk.sal_day:week", "sln_sal_fk.sal_day:quarter", "sln_status", "sln_sal_fk.sal_paid"}
	sums := []string{"count", "sln_amount:sum", "sln_amount:avg", "sln_amount:med", "sln_count:max", "sln_count:min", "sln_god_fk:unique",
		"=[sln_amount:sum]/[sln_count:sum]||Each", "=[sln_amount:sum]/total([sln_amount:sum])|%|Part", "=max([sln_amount:avg],[sln_amount:med])-[sln_amount:min]*2|1|Odd", "=up([count]/3)||Boxes"}
	var paths []string
	for range 120 {
		q := url.Values{"on": {"sale_lines"}}
		for _, i := range dice.Perm(len(bys))[:dice.IntN(3)] {
			q.Add("by", bys[i])
		}
		for _, i := range dice.Perm(len(sums))[:1+dice.IntN(3)] {
			q.Add("sum", sums[i])
		}
		if dice.IntN(2) == 0 {
			q.Set("scope", "sent")
		}
		if dice.IntN(2) == 0 {
			q.Set("dated", "sln_sal_fk.sal_day")
			q.Set("period", []string{"thisYear", "lastMonth", "last90Days", "2026-Q1", "..2026-05-05"}[dice.IntN(5)])
			q.Set("compare", []string{"", "prior", "year"}[dice.IntN(3)])
		}
		if dice.IntN(3) == 0 {
			q.Set("where", "sln_amount:gte:200")
		}
		if dice.IntN(3) == 0 {
			q.Set("limit", "2")
		}
		if dice.IntN(3) == 0 {
			q.Set("sort", q["sum"][len(q["sum"])-1])
		}
		paths = append(paths, "/api/own-reports?"+q.Encode())
	}
	for _, who := range []string{"admin", "agent"} {
		a.token = who
		check(paths...)
	}
}

// A report works numbers out from others, for each group and again for the total.
func TestCalculatedNumbers(t *testing.T) {
	a, check := reportingHouse(t)
	a.sale(1, 2, "2026-07-01", "Sent", sold(1, 2, 200, 120), sold(3, 10, 50, 20))
	a.sale(2, 1, "2026-07-10", "Sent", sold(2, 1, 300, 180))
	a.sale(3, 2, "2026-06-01", "Sent", sold(3, 4, 0, 8))
	ask := func(sum string, more ...string) string {
		q := url.Values{"on": {"sale_lines"}, "sum": {sum}}
		for i := 0; i < len(more); i += 2 {
			q.Add(more[i], more[i+1])
		}
		return q.Encode()
	}
	const margin = "=([sln_amount:sum]-[sln_cost:sum])/[sln_amount:sum]||Margin"
	by := []string{"by", "sln_sal_fk.sal_cus_fk"}
	var paths []string
	for _, x := range [][2]string{
		// The margin of everything is no sum of margins, and nothing sold has none.
		{ask(margin), "Total 40.363636"},
		{ask(margin, by...), "Harbor 44; Mill 40; Walk in -"},
		{ask(margin, append(by, "sort", margin)...), "Mill 40; Harbor 44; Walk in -"},
		{ask("=[sln_amount:sum]-[sln_cost:sum]||Profit", by...), "Mill 120; Harbor 110; Walk in -8"},
		{ask("=[sln_amount:sum]/total([sln_amount:sum])||Part", by...), "Mill 54.545455; Harbor 45.454545; Walk in 0"},
		{ask("=[sln_amount:sum]/[sln_count:sum]||Each", by...), "Mill 300; Harbor 20.833333; Walk in 0"},
		{ask("=[sln_amount:sum]/[sln_cost:sum]|1|Times", by...), "Harbor 1.785714; Mill 1.666667; Walk in 0"},
		{ask("=up([count]*3/2)||Boxes", by...), "Harbor 3; Mill 2; Walk in 2"},
		{ask("=max([sln_count:max],3)||Most", by...), "Harbor 10; Walk in 4; Mill 3"},
		{ask("sln_amount:sum", append(by, "sum", margin, "dated", "sln_sal_fk.sal_day", "period", "thisMonth")...), "Mill 300/40; Harbor 250/44"},
	} {
		if got := a.asked(x[0]); got != x[1] {
			t.Errorf("%s\n got %s\nwant %s", x[0], got, x[1])
		}
		paths = append(paths, "/api/own-reports?"+x[0])
	}
	// What makes no sense says why.
	for _, x := range [][2]string{
		{"=[sln_amount:sum]*[sln_cost:sum]||x", "means nothing"},
		{"=[sln_amount:sum]|%|x", "cannot be a percentage"},
		{"=[sln_amount:sum]/||x", "does not work"},
		{"=[sln_gone:sum]/2||x", ""}, {"=5||x", ""}, {"=[count]+sln_amount||x", ""}, {"=" + strings.Repeat("(", 300) + "[count]||x", ""}, {"=[count]|9|x", ""}, {"=[=[count]||y]||x", ""},
	} {
		has(t, a.do("GET", "/api/own-reports?"+ask(x[0]), "", 422), x[1])
	}
	// The form turns what people write into an address.
	form := func(text, name string, more ...string) string {
		return "/report?" + ask("sln_amount:sum", append([]string{"calcText", text, "calcName", name, "calcShow", ""}, more...)...)
	}
	a.do("GET", form("([Total amount] − [Total cost]) ÷ [Total amount]", "Margin"), "", 303)
	has(t, a.get(form("[Total gold] / 2", "Odd")), "Total gold")
	has(t, a.get(form("[Total amount] / 2", "")), "name")

	// Who cannot see what something cost gets no margin, not even by its address.
	a.token = "agent"
	for _, sum := range []string{margin, "=[sln_cost:sum]||x", "=[count]/total([sln_cost:sum])||x"} {
		has(t, a.do("GET", "/api/own-reports?"+ask(sum), "", 422), "no longer exists or that you cannot see")
	}
	without(t, a.get(form("[Total cost]", "Cost")), "20.00", "120.00")
	if got := a.asked(ask("=[sln_amount:sum]/total([sln_amount:sum])||Part", by...)); got != "#1 100; #3 0" {
		t.Error("the whole holds what the agent cannot see:", got)
	}
	a.token = "admin"
	check(paths...)
}

func TestKeptReports(t *testing.T) {
	a, _ := reportingHouse(t)
	a.sale(1, 2, "2026-07-01", "Sent", sold(1, 2, 200, 120))
	a.sale(2, 1, "2026-05-01", "Sent", sold(2, 1, 50, 20))
	post := a.keep
	kept := post("/own-reports", url.Values{"name": {"By customer"}, "query": {"sum=count&on=sales&by=sal_cus_fk&page=3"}}, 200)
	if kept["shared"] != "" || num(kept["id"]) != 1 {
		t.Fatal(kept)
	}
	post("/own-reports", url.Values{"name": {"x"}, "query": {"on=sales&by=sal_gone"}}, 422)
	post("/own-reports", url.Values{"query": {"on=sales"}}, 422)
	post("/own-reports", url.Values{"name": {"x"}, "query": {"on=sales"}, "shared": {"nobody"}}, 422)
	has(t, a.get("/report"), `<a href="/app/report?report=1">By customer</a> mine;`, "Units by good", "Days to finish")
	has(t, a.get("/report?report=1"), "<h1>Sales by cus</h1>", "Harbor")
	without(t, a.get("/report?report=1"), "changed")
	has(t, a.get("/report?report=1&on=sales&by=sal_status"), "changed")

	// Others see nothing of it until it is shared, and never what it counts for
	// somebody else.
	a.token = "agent"
	without(t, a.get("/report"), "By customer")
	has(t, a.get("/report?report=1"), "missing")
	post("/own-reports/1", url.Values{"name": {"Mine"}}, 404)
	a.token = "admin"
	post("/own-reports/1", url.Values{"shared": {"", "agent", "clerk"}, "query": {"on=sales&by=sal_status"}}, 200)
	has(t, a.get("/report"), "By customer</a> mine")
	a.token = "agent"
	has(t, a.get("/report?report=1"), ">Sent</a> 1</li>")
	post("/own-reports/1", url.Values{"name": {"Mine"}}, 404)
	post("/own-reports/1", url.Values{"remove": {"yes"}}, 404)
	// One that counts what the agent cannot see is not there for them.
	a.token = "admin"
	post("/own-reports", url.Values{"name": {"Costs"}, "query": {"on=sale_lines&sum=sln_cost:sum"}, "shared": {"*"}}, 200)
	a.token = "agent"
	without(t, a.get("/report"), "Costs")
	post("/own-reports", url.Values{"name": {"My sales"}, "query": {"on=sales&dated=sal_day&period=lastMonth"}, "shared": {"*"}}, 200)

	// A dashboard shows each reader their own numbers.
	a.token = "admin"
	board := post("/own-boards", url.Values{"name": {"Week"}, "add": {"1"}}, 200)
	at := fmt.Sprintf("/own-boards/%d", num(board["id"]))
	post(at, url.Values{"add": {"2"}}, 200)
	post(at, url.Values{"add": {"3"}}, 200)
	post(at, url.Values{"add": {"gone"}}, 422)
	has(t, a.get("/board?board=1"), "Week hidden 0", "[0 By customer 2", "[1 Costs 1", "=$140.00", "[2 My sales 1", "=0]")
	has(t, a.get("/board?board=1&period=thisYear"), "[1 Costs 1 always", "=2]")
	post(at, url.Values{"tile": {"2"}, "report": {"3"}, "move": {"0"}}, 200)
	post(at, url.Values{"tile": {"2"}, "report": {"3"}, "move": {"0"}}, 409)
	post(at, url.Values{"tile": {"0"}, "report": {"3"}, "wide": {"4"}}, 200)
	has(t, a.get("/board?board=1"), "[0 My sales 4", "[1 By customer 2", "[2 Costs 1")
	post(at, url.Values{"order": {"2,1"}}, 409)
	post(at, url.Values{"order": {"2,1,0"}}, 200)
	has(t, a.get("/board?board=1"), "[0 Costs 1", "[2 My sales 4")
	a.token = "agent"
	has(t, a.get("/board?board=1"), "missing")
	a.token = "admin"
	post(at, url.Values{"shared": {"*"}}, 200)
	a.token = "agent"
	page := a.get("/board?board=1&period=thisYear")
	has(t, page, "Week hidden 1", "=1]")
	without(t, page, "Costs")
	post(at, url.Values{"tile": {"0"}, "report": {"2"}, "drop": {"yes"}}, 404)
	copied := post("/own-boards", url.Values{"name": {"Mine"}, "copy": {"start"}}, 200)
	has(t, a.get(fmt.Sprintf("/board?board=%d", num(copied["id"]))), "Mine hidden 0", "Units by good 2", "Days to finish 1")

	// What is removed leaves the board of the others, and tells its maker.
	a.token = "admin"
	post("/own-reports/1", url.Values{"remove": {"yes"}}, 200)
	has(t, a.get("/board?board=1"), "This report was removed.")
	has(t, a.get("/report?report=1"), "missing")
	post("/own-reports/1", url.Values{"name": {"Back"}}, 404)
	a.token = "agent"
	has(t, a.get("/board?board=1"), "hidden 2")

	// Agents and programs ask the same questions.
	a.token = "admin"
	answer := a.do("POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"report","arguments":{"on":"sales","by":["sal_status"],"sum":["count"]}}}`, 200)
	has(t, answer, `Sent`, `sales`)
	answer = a.do("POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"report_choices","arguments":{"on":"sales"}}}`, 200)
	has(t, answer, "sal_cus_fk", "sal_day..sal_done")
	without(t, answer, "sal_secret")
}

func TestOwnReportDefinitions(t *testing.T) {
	for _, x := range [][3]string{
		{`by=sln_god_fk&sum`, `by=sln_gone&sum`, "cannot group by"},
		{`sum=sln_count:sum`, `sum=sln_count:most`, "cannot work out"},
		{`on=sale_lines&by`, `on=lines&by`, "is about nothing"},
		{`&dated=sal_day&period`, `&date=sal_day&period`, "unknown part"},
		{`{"report":"units","wide":2}`, `{"report":"gone","wide":2}`, "invalid tile"},
		{`{"report":"units","wide":2}`, `{"report":"units","wide":7}`, "invalid tile"},
		{`"Page":"board"`, `"Page":"report"`, "a page of their own"},
		{`"Roles":["agent"]`, `"Roles":["nobody"]`, "invalid ready report"},
		{`"Shared":["users","goods"]`, `"Shared":["users","goods","own_reports"]`, "on their page only"},
		{`"Owner":"rep_usr_fk"`, `"Owner":"rep_name"`, "invalid field"},
	} {
		a, e := bk.Open(bk.Options{Dir: reporting(t, x[0], x[1]), CheckOnly: true})
		if e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// Charts and canvases arrive in one style sheet, so neither may style a class
// of the other.
func TestChartsAndCanvasesShareNoClass(t *testing.T) {
	classes := func(file string) map[string]bool {
		raw, e := os.ReadFile(file)
		if e != nil {
			t.Fatal(e)
		}
		out := map[string]bool{}
		for _, x := range regexp.MustCompile(`\.bk-[a-z][a-z0-9-]*`).FindAllString(string(raw), -1) {
			out[x] = true
		}
		return out
	}
	charts, canvas := classes("charts.css"), classes("canvas.css")
	if len(charts) == 0 || len(canvas) == 0 {
		t.Fatal("no classes found")
	}
	for x := range charts {
		if canvas[x] {
			t.Error("both style", x)
		}
	}
}

// Numbers, charts and records can be made on a dashboard itself. Each keeps its
// own period when it has one, and every reader sees only what they may.
func TestBoardCards(t *testing.T) {
	a, _ := reportingHouse(t)
	post := a.keep
	a.sale(1, 2, "2026-07-01", "Sent", sold(1, 2, 200, 120))
	a.sale(2, 1, "2026-05-01", "Sent", sold(2, 1, 50, 20))
	key := func(i int) string {
		t.Helper()
		page := a.get("/board?board=1&edit=yes")
		x := regexp.MustCompile(fmt.Sprintf(`(?s)\[%d [^\]]* key ([^\]]+)\]`, i)).FindStringSubmatch(page)
		if x == nil {
			t.Fatalf("no tile %d in %s", i, page)
		}
		return x[1]
	}
	a.token = "admin"
	post("/own-boards", url.Values{"name": {"Week"}}, 200)
	const at = "/own-boards/1"
	post(at, url.Values{"query": {"on=sales&dated=sal_day&period=thisYear&chart=number"}, "title": {" Sales  now "}}, 200)
	post(at, url.Values{"query": {"on=sales&dated=sal_day&period=thisYear"}}, 200)
	post(at, url.Values{"query": {"on=nothing"}}, 422)
	post(at, url.Values{"query": {"on=sales"}, "title": {strings.Repeat("x", 81)}}, 422)
	has(t, a.get("/board?board=1"), "[0 Sales now 1", "[1 ")
	without(t, a.get("/report"), "Sales now")
	both := a.get("/board?board=1&period=lastMonth")
	if strings.Count(both, "=0") != 2 {
		t.Error("the period of the dashboard does not reach both numbers", both)
	}
	// One of them keeps its own.
	post(at, url.Values{"tile": {"0"}, "report": {key(0)}, "period": {"thisYear"}}, 200)
	post(at, url.Values{"tile": {"0"}, "report": {key(0)}, "period": {"whenever"}}, 422)
	post(at, url.Values{"tile": {"0"}, "report": {"other"}, "period": {""}}, 409)
	one := a.get("/board?board=1&period=lastMonth")
	if strings.Count(one, "=0") != 1 || !strings.Contains(one, "own ") {
		t.Error("the number has no period of its own", one)
	}
	// The builder shows that period, and saving it as it is changes nothing below.
	post(at, url.Values{"tile": {"0"}, "report": {key(0)}, "query": {"on=sales&dated=sal_day&period=thisYear&chart=number"}, "title": {"Sales now"}}, 200)
	post(at, url.Values{"tile": {"0"}, "report": {key(0)}, "period": {"lastMonth"}}, 200)
	post(at, url.Values{"tile": {"0"}, "report": {key(0)}, "query": {"on=sales&dated=sal_day&period=lastMonth&chart=number"}, "title": {"Sales now"}}, 200)
	post(at, url.Values{"tile": {"0"}, "report": {key(0)}, "period": {""}}, 200)
	has(t, a.get("/board?board=1"), "[0 Sales now 1 <div class=\"bk-figures\"><div class=\"bk-figure\"><b>2</b>")
	// Every day is a choice too, and stays one after the builder.
	post(at, url.Values{"tile": {"0"}, "report": {key(0)}, "period": {"lastYear"}}, 200)
	old := key(0)
	post(at, url.Values{"tile": {"0"}, "report": {old}, "query": {"on=sales&dated=sal_day&chart=number"}, "title": {"Sales now"}}, 200)
	has(t, a.get("/board?board=1&period=lastMonth"), "<b>2</b>", "own Always")
	post(at, url.Values{"tile": {"0"}, "report": {old}, "query": {"on=sales"}}, 409)
	post(at, url.Values{"tile": {"0"}, "report": {key(0)}, "period": {"thisYear"}}, 200)
	post(at, url.Values{"tile": {"1"}, "report": {key(1)}, "chart": {"table"}}, 200)
	post(at, url.Values{"tile": {"1"}, "report": {key(1)}, "chart": {"cake"}}, 422)

	// The builder opens the card again, and all its links stay with it.
	where := fmt.Sprintf("/report?board=1&tile=0&at=%s", url.QueryEscape(key(0)))
	page := a.get(where)
	has(t, page, "for Week at 0 Sales now", "period=thisYear", "board=1", "tile=0", "keeps map[name:board value:1]")
	has(t, a.get("/report?board=1&tile=0&at=other"), "missing")
	has(t, a.get("/report?board=9"), "missing")
	post(at, url.Values{"tile": {"0"}, "report": {key(0)}, "query": {"on=sales&by=sal_status&dated=sal_day&period=lastYear"}, "title": {"By status"}}, 200)
	has(t, a.get("/board?board=1&edit=yes"), "[0 By status 1", "own ")
	post(at, url.Values{"tile": {"0"}, "report": {"gone"}, "query": {"on=sales"}}, 409)

	// A record, with the fields that somebody chooses.
	post(at, url.Values{"record": {"some name", "sal-1"}}, 200)
	post(at, url.Values{"record": {"http://localhost/sales/1"}}, 200)
	post(at, url.Values{"record": {"SAL-9999"}}, 422)
	post(at, url.Values{"record": {"own_reports/1"}}, 422)
	has(t, a.get("/board?board=1"), "record SAL-1")
	post(at, url.Values{"tile": {"2"}, "report": {key(2)}, "fields": {"", "sal_status"}}, 200)
	post(at, url.Values{"tile": {"2"}, "report": {key(2)}, "fields": {"sal_gone"}}, 422)
	has(t, a.get("/board?board=1&edit=yes"), "SAL-1  sal_status", "+sal_status")

	// What the agent may not see is not there, and is not named. The second sale
	// belongs to somebody else.
	post(at, url.Values{"record": {"SAL-2"}}, 200)
	post(at, url.Values{"query": {"on=sale_lines&sum=sln_cost:sum"}, "title": {"Costs"}}, 200)
	post(at, url.Values{"shared": {"*"}}, 200)
	a.token = "agent"
	seen := a.get("/board?board=1")
	without(t, seen, "Costs", "sln_cost")
	has(t, seen, "hidden ", "record SAL-1")
	without(t, seen, "SAL-2")
	post(at, url.Values{"query": {"on=sales"}}, 404)
	has(t, a.get("/report?board=1"), "missing")
	// A copy has nothing of it either.
	mine := num(post("/own-boards", url.Values{"copy": {"1"}, "name": {"Mine"}}, 200)["id"])
	copied := a.get(fmt.Sprintf("/board?board=%d&edit=yes", mine))
	without(t, copied, "Costs", "sln_cost", "gone")
	has(t, copied, "By status", "record SAL-1", "hidden 0")
}
