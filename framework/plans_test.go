package binnenkern

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// workshop is an application with jobs, their steps on a timeline, hours that
// are entered by the week, and bills that cover those hours.
func workshop(t *testing.T, on string, change ...string) string {
	t.Helper()
	dir := t.TempDir()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("jobs", "job_job", "job", field("job_name", "string", ""), field("job_open", "boolean", `,"default":true`), field("job_rate", "number", `,"default":80`), field("job_cost", "number", `,"optional":true`)),
		table("steps", "step_stp", "stp", field("stp_name", "string", ""), field("stp_job_fk", "integer", `,"optional":true`), field("stp_start", "date", `,"optional":true`), field("stp_end", "date", ""), field("stp_done", "boolean", `,"default":false`),
			field("stp_stp_after_fk", "integer", `,"optional":true,"agrees":{"stp_job_fk":"stp_job_fk"}`)),
		table("hours", "hour_hrs", "hrs", field("hrs_day", "date", ""), field("hrs_usr_fk", "integer", `,"default":"$me"`), field("hrs_job_fk", "integer", ""), field("hrs_stp_fk", "integer", `,"optional":true,"agrees":{"hrs_job_fk":"stp_job_fk"}`),
			field("hrs_amount", "number", `,"minimum":0.01,"maximum":24`), field("hrs_rate", "number", `,"optional":true,"from":"hrs_job_fk.job_rate"`),
			field("hrs_bil_fk", "integer", `,"optional":true,"derived":true`), field("hrs_billed", "string", `,"optional":true,"derived":true,"enum":["Draft","Sent","Void"],"follows":"hrs_bil_fk.bil_status"`)),
		table("bills", "bill_bil", "bil", field("bil_name", "string", ""), field("bil_job_fk", "integer", ""), field("bil_status", "string", `,"enum":["Draft","Sent","Void"],"default":"Draft"`), field("bil_until", "date", `,"optional":true`)),
		table("bill_rows", "bill_row_brw", "brw", field("brw_bil_fk", "integer", ""), field("brw_position", "integer", ""), field("brw_name", "string", ""), field("brw_quantity", "number", ""), field("brw_price", "number", "")),
	}, ",") + "]"
	app := `{"name":"Studio","home":"/jobs","IdentityResource":"users","DefaultUser":1,
	"Views":{"jobs":{"open":[{"Field":"job_open","Op":"eq","Values":["true"]}]},"steps":{"ready":[{"Field":"stp_done","Op":"eq","Values":["true"]}],"ours":[{"Field":"stp_job_fk","Op":"present"}]},
		"hours":{"free":[{"Field":"hrs_billed","Op":"not","Values":["Draft","Sent"]}],"week":[{"Field":"hrs_day","Op":"gte","Values":["weekStart"]}]}},
	"Lines":{"bill_rows":{"Parent":"bills","Link":"brw_bil_fk","Position":"brw_position","Minimum":1}},
	"Lifecycles":{"hrs_billed":{"Resource":"hours","Editable":["Void"],"Frozen":["hrs_amount","hrs_day","hrs_job_fk"]}},
	"Plans":{"steps":{"Start":"stp_start","End":"stp_end","After":"stp_stp_after_fk","Done":"ready","Weekdays":true}},
	"Weeks":{"hours":{"Day":"hrs_day","Value":"hrs_amount","Person":"hrs_usr_fk","Rows":["hrs_job_fk","hrs_stp_fk"]}},
	"Actions":{"bill":{"Description":"Bill the hours of a job.","Resource":"jobs","Scope":"open","Inputs":["bil_until"],"Creates":{"Create":"bills","Values":{"bil_name":"$job_name","bil_job_fk":"$job_id"},"Lines":[
		{"Into":"bill_rows","Each":"hours","Link":"hrs_job_fk","Scope":"free","Until":{"hrs_day":"bil_until"},"Marks":"hrs_bil_fk","Merge":true,"Adds":["brw_quantity"],"Values":{"brw_name":"Hours","brw_quantity":"$hrs_amount","brw_price":"$hrs_rate"}}]}}},
	"Policies":{"maker":{"Shared":["users","jobs","steps"],"Owner":{"hours":"hrs_usr_fk"},"Create":["hours"],"Edit":["hours","steps"],"Pages":["jobs","steps","hours"],"Hidden":{"jobs":["job_cost","job_rate"],"hours":["hrs_rate"]},"Only":{"steps":"ours"}}}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": `{"users":[{"id":1,"version":1,"name":"Ada"},{"id":2,"version":1,"name":"Ben"}]}`,
		"pages/jobs/index.html":  `<main source="jobs" live>{{range .rows}}{{.job_name}}{{end}}</main>`,
		"pages/steps/index.html": `<main source="steps" live>{{with timeline "steps" .rows ""}}{{.Scale}} {{len .Bars}} {{len .Paths}} {{len .Undated}}{{end}}</main>`,
		"pages/hours/index.html": `<main live>{{with week "hours"}}{{.Total}} {{range .Rows}}[{{.Key}}]{{end}}{{end}}</main>`} {
		path := filepath.Join(dir, name)
		if e := os.MkdirAll(filepath.Dir(path), 0o755); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(path, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

func TestPlansAreChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"Start":"stp_start","End":"stp_end"`, `"Start":"stp_end","End":"stp_end"`, "needs a start and an end"},
		{`"After":"stp_stp_after_fk"`, `"After":"stp_job_fk"`, "to come after"},
		{`"Done":"ready"`, `"Done":"other"`, "view of what is done"},
		{`"Rows":["hrs_job_fk","hrs_stp_fk"]`, `"Rows":["hrs_day"]`, "cannot be about hrs_day"},
		{`"Rows":["hrs_job_fk","hrs_stp_fk"]`, `"Rows":["hrs_stp_fk"]`, "does not ask for hrs_job_fk"},
		{`"follows":"hrs_bil_fk.bil_status"`, `"follows":"hrs_bil_fk.bil_name2"`, "cannot follow"},
		{`"agrees":{"hrs_job_fk":"stp_job_fk"}`, `"agrees":{"hrs_job_fk":"stp_name"}`, "cannot agree"},
		{`"Marks":"hrs_bil_fk"`, `"Marks":"hrs_stp_fk"`, "bill"},
		{`"Weekdays":true`, `"Weekdays":false`, ""},
		{`"Until":{"hrs_day":"bil_until"}`, `"Until":{"hrs_day":"bil_name"}`, "bill"},
		{`"Hidden":{"jobs":["job_cost","job_rate"]`, `"Hidden":{"jobs":["job_name"]`, "cannot do without job_name"},
		{`"Hidden":{"jobs":["job_cost","job_rate"]`, `"Hidden":{"bills":["bil_name"]`, "cannot see"},
		{`"Only":{"steps":"ours"}`, `"Only":{"hours":"free"}`, "shared hours"},
		{`"Create":["hours"]`, `"Create":["hours"],"Actions":[]`, ""},
	} {
		a, e := Open(Options{Dir: workshop(t, "", x[0], x[1]), File: filepath.Join(t.TempDir(), "s.json")})
		if e == nil {
			a.Close()
		}
		if (e == nil) != (x[2] == "") || e != nil && !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// A value cannot follow a calculated one that it counts towards, whether through
// a formula, a total, the view of a total or another value that follows.
func TestFollowingInACircle(t *testing.T) {
	job := func(formula string) string {
		return `{"name":"job_spent","label":"spent","type":"number","description":"A field.","formula":"` + formula + `"},{"name":"job_open"`
	}
	hours := `{"name":"hrs_left","label":"left","type":"number","description":"A field.","optional":true,"derived":true,"follows":"hrs_job_fk.job_spent"},
		{"name":"hrs_worth","label":"worth","type":"number","description":"A field.","formula":"hrs_amount * hrs_left"},{"name":"hrs_bil_fk"`
	for _, x := range [][2]string{
		{"sum(hrs_amount)", ""},
		{"sum(hrs_amount, free)", ""},
		{"sum(hrs_left)", "depends on it"},
		{"sum(hrs_worth)", "depends on it"},
		{"job_rate + sum(hrs_worth)", "depends on it"},
		{"sum(hrs_amount, behind)", "depends on it"},
	} {
		a, e := Open(Options{Dir: workshop(t, "", `{"name":"job_open"`, job(x[0]), `{"name":"hrs_bil_fk"`, hours, `"week":[`, `"behind":[{"Field":"hrs_left","Op":"gte","Values":["1"]}],"week":[`), File: filepath.Join(t.TempDir(), "s.json")})
		if e == nil {
			a.Close()
		}
		if (e == nil) != (x[1] == "") || e != nil && !strings.Contains(e.Error(), x[1]) {
			t.Errorf("%s: %v", x[0], e)
		}
	}
}

// Set BK_PLANS_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestPlansAndWeeks(t *testing.T) {
	o := Options{Dir: workshop(t, ""), DatabaseURL: os.Getenv("BK_PLANS_TEST_DATABASE"), Identities: []Identity{
		{Login: "boss", User: 1, Role: "admin", Secret: "boss"}, {Login: "maker", User: 2, Role: "maker", Secret: "maker"}}}
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
	} else {
		first := o
		first.InitDatabase = true
		x, e := Open(first)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
	}
	a, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	d := desk{t, a}
	defer func() { d.a.Close() }()
	step := func(id int) string {
		x := d.a.state.find("steps", id)
		return argString(x, "start") + " " + argString(x, "end")
	}
	patch := func(who, route string, id int, body string, want int) string {
		t.Helper()
		x := d.a.state.find(route, id)
		s, _ := d.send(who, "PATCH", fmt.Sprintf("/api/%s/%d", route, id), "application/json", strings.NewReader(fmt.Sprintf(`{"%s_version":%v,%s}`, d.a.resource(route).prefix(), x["version"], body)), want)
		return s
	}

	// A chain of steps. 2027-03-01 is a Monday.
	d.post("boss", "/api/jobs", `{"job_name":"Website","job_cost":40}`, 200)
	d.post("boss", "/api/jobs", `{"job_name":"Brochure","job_rate":60}`, 200)
	d.post("boss", "/api/steps", `{"stp_name":"Draw","stp_job_fk":1,"stp_start":"2027-03-01","stp_end":"2027-03-03"}`, 200)
	d.post("boss", "/api/steps", `{"stp_name":"Build","stp_job_fk":1,"stp_start":"2027-03-04","stp_end":"2027-03-08","stp_stp_after_fk":1}`, 200)
	d.post("boss", "/api/steps", `{"stp_name":"Launch","stp_job_fk":1,"stp_end":"2027-03-09","stp_stp_after_fk":2}`, 200)
	d.post("boss", "/api/steps", `{"stp_name":"Own","stp_end":"2027-03-09"}`, 200)
	holds(t, d.post("boss", "/api/steps", `{"stp_name":"Early","stp_job_fk":1,"stp_start":"2027-03-02","stp_end":"2027-03-05","stp_stp_after_fk":1}`, 422), "has to be after 2027-03-03")
	holds(t, d.post("boss", "/api/steps", `{"stp_name":"Other","stp_job_fk":2,"stp_end":"2027-03-20","stp_stp_after_fk":1}`, 422), "Draw has another")
	holds(t, patch("boss", "steps", 1, `"stp_stp_after_fk":3`, 422), "already waits")
	// Two days later: the next one keeps its three working days over a weekend.
	patch("boss", "steps", 1, `"stp_start":"2027-03-03","stp_end":"2027-03-05"`, 200)
	if step(2) != "2027-03-08 2027-03-10" || step(3) != " 2027-03-11" {
		t.Fatal(step(2), step(3))
	}
	// Moving back leaves the others. Finished steps stay too.
	patch("boss", "steps", 1, `"stp_start":"2027-03-01","stp_end":"2027-03-02"`, 200)
	if step(2) != "2027-03-08 2027-03-10" {
		t.Fatal(step(2))
	}
	patch("boss", "steps", 3, `"stp_done":true`, 200)
	patch("boss", "steps", 2, `"stp_end":"2027-03-20"`, 200)
	if step(3) != " 2027-03-11" {
		t.Fatal(step(3))
	}
	holds(t, patch("boss", "steps", 2, `"stp_start":"2027-03-22","stp_end":"2027-03-20"`, 422), "is after")
	patch("boss", "steps", 2, `"stp_start":"2027-03-22"`, 200)
	if step(2) != "2027-03-22 2027-03-22" {
		t.Fatal(step(2))
	}
	holds(t, d.get("boss", "/steps", 200), " 4 2 0")

	// This role sees steps of jobs only, and no money.
	if s := d.get("maker", "/api/steps", 200); strings.Contains(s, "Own") || !strings.Contains(s, "Launch") {
		t.Fatal(s)
	}
	d.get("maker", "/api/steps/4", 404)
	holds(t, d.get("maker", "/steps", 200), " 3 2 0")
	lacks(t, d.get("maker", "/api/jobs", 200), "job_cost", "job_rate")
	lacks(t, d.get("maker", "/api/jobs/1", 200), "job_cost", "job_rate")

	// A week of hours. Every cell is one record.
	const week = "2027-03-01"
	d.form("maker", "/api/week/hours", 200, "start", week, "row", "1-1", "row", "2-0", "cell.1-1.0", "7,5", "was.1-1.0", "", "cell.1-1.1", "1:30", "was.1-1.1", "", "cell.2-0.4", "2", "was.2-0.4", "")
	var sheet struct {
		Total float64
		Rows  []struct {
			Key   string
			Total float64
		}
	}
	read := func() {
		t.Helper()
		sheet.Rows = nil
		if e := json.Unmarshal([]byte(d.get("maker", "/api/week/hours?start=2027-03-06", 200)), &sheet); e != nil {
			t.Fatal(e)
		}
	}
	if read(); sheet.Total != 11 || len(sheet.Rows) != 2 || sheet.Rows[0].Total != 9 {
		t.Fatal(sheet)
	}
	if x := d.a.state.find("hours", 1); x["rate"] != 80.0 {
		t.Fatal(x)
	}
	lacks(t, d.get("maker", "/api/hours", 200), "hrs_rate")
	d.form("maker", "/api/week/hours", 200, "start", week, "cell.1-1.0", "8", "was.1-1.0", "7.5", "cell.1-1.1", "", "was.1-1.1", "1.5")
	if read(); sheet.Total != 10 || len(d.a.state.all("hours")) != 2 {
		t.Fatal(sheet)
	}
	// Someone with an old page overwrites nothing, and a bad cell saves nothing.
	d.form("maker", "/api/week/hours", 409, "start", week, "cell.1-1.0", "6", "was.1-1.0", "7.5")
	d.form("maker", "/api/week/hours", 422, "start", week, "cell.1-1.0", "6", "was.1-1.0", "8", "cell.1-1.1", "x", "was.1-1.1", "")
	d.form("maker", "/api/week/hours", 422, "start", week, "cell.1-1.0", "25", "was.1-1.0", "8")
	holds(t, d.form("maker", "/api/week/hours", 422, "start", week, "row", "2-1", "cell.2-1.0", "1", "was.2-1.0", ""), "Draw has another")
	if read(); sheet.Total != 10 {
		t.Fatal(sheet)
	}
	holds(t, d.get("maker", "/hours?start=2027-03-08&copy=1&add=2-0&set.1=4", 200), "[1-1]", "[2-0]", "[2-4]")
	// Nobody writes hours for another person here.
	d.form("maker", "/api/week/hours", 403, "start", week, "person", "1", "row", "1-0", "cell.1-0.0", "1", "was.1-0.0", "")

	// A bill takes the hours up to its last day, one line for each rate.
	d.form("boss", "/api/week/hours", 200, "start", week, "row", "1-0", "cell.1-0.0", "1", "was.1-0.0", "", "cell.1-0.5", "3", "was.1-0.5", "")
	patch("boss", "jobs", 1, `"job_rate":90`, 200)
	d.form("boss", "/api/week/hours", 200, "start", week, "row", "1-0", "cell.1-0.1", "2", "was.1-0.1", "")
	bill := func(until string, want int) string {
		t.Helper()
		return d.post("boss", "/api/actions/bill", fmt.Sprintf(`{"id":1,"version":%v,"bil_until":%q}`, d.a.state.find("jobs", 1)["version"], until), want)
	}
	bill("2027-03-03", 200)
	lines := func(id int) string {
		var out []string
		for _, x := range d.a.state.where("bill_rows", d.a.resource("bill_rows").field("brw_bil_fk").Key, float64(id)) {
			out = append(out, fmt.Sprint(x["quantity"], "x", x["price"]))
		}
		return strings.Join(out, " ")
	}
	if got := lines(1); got != "9 x 80 2 x 90" && got != "9x80 2x90" {
		t.Fatal(got)
	}
	holds(t, bill("2027-03-03", 422), "nothing is left")
	holds(t, patch("maker", "hours", 1, `"hrs_amount":3`, 422), "fixed")
	d.form("maker", "/api/week/hours", 422, "start", week, "cell.1-1.0", "3", "was.1-1.0", "8")
	d.form("maker", "/api/week/hours", 422, "start", week, "cell.1-1.0", "", "was.1-1.0", "8")
	// A void bill gives its hours back.
	patch("boss", "bills", 1, `"bil_status":"Sent"`, 200)
	if x := d.a.state.find("hours", 1); x["billed"] != "Sent" {
		t.Fatal(x)
	}
	patch("boss", "bills", 1, `"bil_status":"Void"`, 200)
	patch("maker", "hours", 1, `"hrs_amount":4`, 200)
	bill("2027-03-31", 200)
	if got := strings.ReplaceAll(lines(2), " x ", "x"); got != "8x80 2x90" {
		t.Fatal(got)
	}
	d.a.Close()
	if a, e = Open(o); e != nil {
		t.Fatal(e)
	}
	d.a = a
	if x := d.a.state.find("hours", 1); x["billed"] != "Draft" || num(x[d.a.resource("hours").field("hrs_bil_fk").Key]) != 2 {
		t.Fatal(x)
	}
	if got := weekOf("2027-03-07"); got != week || weekOf(week) != week || time.Now().IsZero() {
		t.Fatal(got)
	}
}

// Records from before a value was followed take it when they are read, chains
// stay together on a timeline, and one kind of open cost is enough for a bill.
func TestFollowedValuesAndChains(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.json")
	steps := `,{"Into":"bill_rows","Each":"steps","Link":"stp_job_fk","Scope":"unbilled","Marks":"stp_bil_fk","Values":{"brw_name":"$stp_name","brw_quantity":1,"brw_price":5}}]}}}`
	change := []string{`"brw_price":"$hrs_rate"}}]}}}`, `"brw_price":"$hrs_rate"}}` + steps,
		`"steps":{"ready"`, `"steps":{"unbilled":[{"Field":"stp_done","Op":"eq","Values":["true"]},{"Field":"stp_bil_fk","Op":"missing"}],"ready"`,
		`{"name":"stp_done"`, `{"name":"stp_bil_fk","label":"Bill","type":"integer","description":"A field.","optional":true,"derived":true},{"name":"stp_done"`}
	a, e := Open(Options{Dir: workshop(t, "", change...), File: file})
	if e != nil {
		t.Fatal(e)
	}
	d := desk{t, a}
	d.post("", "/api/jobs", `{"job_name":"Website"}`, 200)
	for _, x := range []string{`"First","stp_start":"2027-03-01","stp_end":"2027-03-02"`, `"Between","stp_start":"2027-03-02","stp_end":"2027-03-02"`, `"Second","stp_start":"2027-03-03","stp_end":"2027-03-04","stp_stp_after_fk":1`} {
		d.post("", "/api/steps", `{"stp_job_fk":1,"stp_name":`+x+`}`, 200)
	}
	plan, e := a.laidOut("steps", []Row{{"stp_id": 1.0}, {"stp_id": 2.0}, {"stp_id": 3.0}}, "")
	if e != nil {
		t.Fatal(e)
	}
	order := ""
	for _, b := range plan.Bars {
		order += fmt.Sprint(b.ID)
	}
	if order != "132" {
		t.Fatal(order)
	}
	bill := func(want int) {
		t.Helper()
		d.post("", "/api/actions/bill", fmt.Sprintf(`{"id":1,"version":%v,"bil_until":"2027-03-31"}`, a.state.find("jobs", 1)["version"]), want)
	}
	bill(409)
	d.send("", "PATCH", "/api/steps/1", "application/json", strings.NewReader(`{"stp_version":1,"stp_done":true}`), 200)
	bill(200)
	// Hours of a step that is on an earlier bill go on the next one.
	d.post("", "/api/hours", `{"hrs_day":"2027-03-01","hrs_job_fk":1,"hrs_stp_fk":1,"hrs_amount":2}`, 200)
	bill(200)
	if x := a.state.find("hours", 1); x["billed"] != "Draft" || num(x[a.resource("hours").field("hrs_bil_fk").Key]) != 2 {
		t.Fatal(x)
	}
	a.Close()
	data, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	old := strings.ReplaceAll(string(data), `"billed":"Draft"`, `"billed":null`)
	if old == string(data) {
		t.Fatal("nothing was followed")
	}
	os.WriteFile(file, []byte(old), 0o600)
	if a, e = Open(Options{Dir: workshop(t, "", append(change, `"Edit":["hours","steps"]`, `"Edit":["hours"]`)...), File: file}); e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	if x := a.state.find("hours", 1); x["billed"] != "Draft" {
		t.Fatal(x)
	}
}

// An edited or new component shows on the next request, unless the server was
// told that its files stay as they are.
func TestPagesFollowTheirFiles(t *testing.T) {
	for _, fixed := range []bool{false, true} {
		dir := workshop(t, "")
		part := filepath.Join(dir, "components", "job-line.html")
		write := func(path, text string) {
			t.Helper()
			os.MkdirAll(filepath.Dir(path), 0o755)
			if e := os.WriteFile(path, []byte(text), 0o600); e != nil {
				t.Fatal(e)
			}
		}
		write(part, `first {{template "deeper" .}}{{define "deeper"}}{{range .rows}}{{.job_name}}{{end}}{{end}}`)
		write(filepath.Join(dir, "pages", "jobs", "index.html"), `<main source="jobs" live>{{template "job-line" .}}</main>`)
		a, e := Open(Options{Dir: dir, File: filepath.Join(t.TempDir(), "s.json"), FixedPages: fixed})
		if e != nil {
			t.Fatal(e)
		}
		d := desk{t, a}
		d.post("", "/api/jobs", `{"job_name":"Website"}`, 200)
		holds(t, d.get("", "/jobs", 200), "first Website")
		holds(t, d.get("", "/jobs", 200), "first Website")
		write(part, `other {{len .rows}}`)
		want := "other 1"
		if fixed {
			want = "first Website"
		}
		holds(t, d.get("", "/jobs", 200), want)
		a.Close()
	}
}

// The head of a timeline shows days, weeks or months, and where weekends are.
func TestTimelineScales(t *testing.T) {
	a, e := Open(Options{Dir: workshop(t, ""), File: filepath.Join(t.TempDir(), "s.json")})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	for _, x := range []struct {
		scale       string
		day, breaks int
	}{{"days", 30, 1}, {"weeks", 14, 1}, {"months", 5, 0}} {
		l, e := a.laidOut("steps", nil, x.scale)
		if e != nil {
			t.Fatal(e)
		}
		from, _ := dated(l.From)
		until, _ := dated(l.Until)
		days := int(until.Sub(from).Hours()/24) + 1
		if l.Scale != x.scale || l.Day != x.day || l.Width != days*x.day || from.Weekday() != time.Monday || until.Weekday() != time.Sunday {
			t.Fatal(x.scale, l.Scale, l.Day, l.Width, l.From, l.Until)
		}
		ticks := map[string]int{"days": days, "weeks": days / 7}[x.scale]
		if len(l.Ticks) != ticks || len(l.Breaks) != x.breaks*days/7 || len(l.Months) == 0 {
			t.Fatal(x.scale, days, len(l.Ticks), len(l.Breaks), len(l.Months))
		}
		for n, b := range l.Breaks {
			if b.X != (5+7*n)*x.day || b.Width != 2*x.day {
				t.Fatal(x.scale, n, b)
			}
		}
	}
}

// Bars can stand under the record they belong to, with days of their own.
func TestTimelineGroupsAndMarks(t *testing.T) {
	marks := `"Weekdays":true,"Group":"stp_job_fk","Marks":{"Resource":"hours","Link":"hrs_stp_fk","Date":"hrs_day","Done":"free"}}}`
	a, e := Open(Options{Dir: workshop(t, "", `"Weekdays":true}}`, marks), File: filepath.Join(t.TempDir(), "s.json"), Now: func() time.Time { return time.Date(2026, 7, 15, 9, 0, 0, 0, time.UTC) }})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	add := func(route string, x Row) {
		t.Helper()
		if _, e := a.write(*a.resource(route), 0, x, ""); e != nil {
			t.Fatal(e)
		}
	}
	for _, name := range []string{"Late job", "Early job"} {
		add("jobs", Row{"job_name": name})
	}
	step := func(name string, job any, from, until string) {
		add("steps", Row{"stp_name": name, "stp_job_fk": job, "stp_start": from, "stp_end": until})
	}
	step("Alone", nil, "2026-07-01", "2026-07-02")
	step("Second", 1.0, "2026-07-20", "2026-07-22")
	step("First", 2.0, "2026-07-10", "2026-07-30")
	step("Third", 1.0, "2026-07-13", "2026-07-14")
	add("hours", Row{"hrs_day": "2026-08-20", "hrs_job_fk": 1.0, "hrs_stp_fk": 2.0, "hrs_amount": 2.0, "hrs_usr_fk": 1.0})
	var rows []Row
	for _, x := range a.state.all("steps") {
		rows = append(rows, a.context(*a.resource("steps"), x, 0))
	}
	l, e := a.laidOut("steps", rows, "days")
	if e != nil {
		t.Fatal(e)
	}
	var got []string
	for _, b := range l.Bars {
		got = append(got, fmt.Sprintf("%s|%s|%d", b.Heading, b.Title, b.Index))
	}
	if text := strings.Join(got, " "); text != "Early job|First|1 Late job|Third|3 |Second|4 Without job fk|Alone|6" || l.Rows != 7 {
		t.Fatal(text, l.Rows)
	}
	b := l.Bars[2]
	from, _ := dated(l.From)
	day, _ := dated("2026-08-20")
	if len(b.Marks) != 1 || !b.Marks[0].Done || b.Marks[0].X != int(day.Sub(from).Hours()/24)*30+15 || b.Marks[0].Y != planHead+4*planRow+planRow/2 || l.Until < "2026-08-20" {
		t.Fatal(b.Marks, l.Until)
	}
	for _, change := range []string{`"Group":"stp_name"`, `"Group":"stp_stp_after_fk"`, `"Link":"hrs_job_fk"`, `"Date":"hrs_amount"`, `"Done":"nothing"`} {
		was := map[string]string{"Gr": `"Group":"stp_job_fk"`, "Li": `"Link":"hrs_stp_fk"`, "Da": `"Date":"hrs_day"`, "Do": `"Done":"free"`}[change[1:3]]
		if x, e := Open(Options{Dir: workshop(t, "", `"Weekdays":true}}`, strings.Replace(marks, was, change, 1)), File: filepath.Join(t.TempDir(), "s.json")}); e == nil {
			x.Close()
			t.Error("accepted", change)
		}
	}
}

// Groups that form a tree stand below each other, each with the time that
// everything in it takes. A closed one leaves out what is below it.
func TestTimelineNestedGroups(t *testing.T) {
	dir := workshop(t, "", `"Weekdays":true}}`, `"Weekdays":true,"Group":"stp_job_fk","Due":"job_until"}},"Trees":{"jobs":{"Parent":"job_job_above_fk"}}`,
		`{"name":"job_open",`, `{"name":"job_job_above_fk","label":"above","type":"integer","description":"A field.","optional":true},{"name":"job_until","label":"until","type":"date","description":"A field.","optional":true},{"name":"job_open",`)
	a, e := Open(Options{Dir: dir, File: filepath.Join(t.TempDir(), "s.json"), Now: func() time.Time { return time.Date(2026, 7, 15, 9, 0, 0, 0, time.UTC) }})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	add := func(route string, x Row) {
		t.Helper()
		if _, e := a.write(*a.resource(route), 0, x, ""); e != nil {
			t.Fatal(e)
		}
	}
	add("jobs", Row{"job_name": "House", "job_until": "2026-07-25"})
	add("jobs", Row{"job_name": "Roof", "job_job_above_fk": 1.0, "job_until": "2026-08-31"})
	add("jobs", Row{"job_name": "Tiles", "job_job_above_fk": 2.0, "job_until": "2090-01-01"})
	add("jobs", Row{"job_name": "Walls", "job_job_above_fk": 1.0})
	add("jobs", Row{"job_name": "Garden"})
	add("jobs", Row{"job_name": "Empty", "job_job_above_fk": 1.0})
	step := func(name string, job any, from, until string) {
		add("steps", Row{"stp_name": name, "stp_job_fk": job, "stp_start": from, "stp_end": until})
	}
	step("Lay", 3.0, "2026-07-20", "2026-07-31")
	step("Build", 4.0, "2026-07-06", "2026-07-10")
	step("Dig", 5.0, "2026-07-01", "2026-07-02")
	step("Loose", nil, "2026-06-01", "2026-06-02")
	var rows []Row
	for _, x := range a.state.all("steps") {
		rows = append(rows, a.context(*a.resource("steps"), x, 0))
	}
	drawn := func(more ...any) (*Timeline, string) {
		t.Helper()
		l, e := a.laidOut("steps", rows, "weeks", more...)
		if e != nil {
			t.Fatal(e)
		}
		var got []string
		for i, x := range l.Lines {
			if g := x.Heading; g != nil {
				got = append(got, fmt.Sprintf("%s/%d/%d", g.Title, g.Deep, g.Count))
				if g.Index != i || g.Y != planHead+i*planRow+planRow/2 {
					t.Fatal(i, g)
				}
				continue
			}
			got = append(got, "-"+x.Bar.Title)
			if x.Bar.Index != i {
				t.Fatal(i, x.Bar)
			}
		}
		if len(got) != l.Rows || l.Height != planHead+l.Rows*planRow {
			t.Fatal(got, l.Rows)
		}
		return l, strings.Join(got, " ")
	}
	l, text := drawn("")
	if text != "Garden/0/1 -Dig House/0/2 Walls/1/1 -Build Roof/1/1 Tiles/2/1 -Lay Without job fk/0/1 -Loose" {
		t.Fatal(text)
	}
	house, tiles := l.Headings[1], l.Headings[4]
	if house.From != "2026-07-06" || house.Until != "2026-07-31" || !house.Over || house.Width != 26*14 || house.Due.X < 0 || house.Record["job_name"] != "House" || l.Headings[3].Over || tiles.Due.X != -1 || l.Until > "2027-01-01" {
		t.Fatal(house, tiles, l.Until)
	}
	if _, text = drawn("2"); text != "Garden/0/1 -Dig House/0/2 Walls/1/1 -Build Roof/1/1 Without job fk/0/1 -Loose" {
		t.Fatal(text)
	}
	if l, text = drawn("1,5,x"); text != "Garden/0/1 House/0/2 Without job fk/0/1 -Loose" || !l.Headings[1].Shut || l.Headings[1].Width != 26*14 {
		t.Fatal(text)
	}
	rows = rows[:1]
	if _, text = drawn("", 2.0); text != "Roof/0/1 Tiles/1/1 -Lay" {
		t.Fatal(text)
	}
	// A target that would make the timeline too long has no place on it.
	add("steps", Row{"stp_name": "Long", "stp_job_fk": 4.0, "stp_start": "2026-07-06", "stp_end": "2035-06-30"})
	if _, e := a.write(*a.resource("jobs"), 4, Row{"job_version": 1.0, "job_until": "2037-01-01"}, ""); e != nil {
		t.Fatal(e)
	}
	rows = append(rows, a.context(*a.resource("steps"), a.state.find("steps", 5), 0))
	if l, _ = drawn(""); l.Until > "2036-01-01" {
		t.Fatal(l.Until)
	}
	// Work below a group that does not count stays out of those above it.
	p := a.config.Plans["steps"]
	p.Counted, a.config.Views = "counted", map[string]map[string][]Condition{"jobs": {"counted": {{Field: "job_name", Op: "not", Values: []string{"Roof"}}}}}
	groups := a.planGroups(a.resource("steps"), p, []Bar{{Group: 3, From: "2026-07-20", Until: "2026-07-31"}, {Group: 4, From: "2026-07-06", Until: "2026-07-10"}, {Group: 3, From: "2026-06-20", Until: "2026-07-31"}}, 0)
	if g := groups[0]; len(groups) != 4 || g.Title != "House" || g.Count != 1 || g.From != "2026-07-06" || g.Until != "2026-07-10" || g.Over {
		t.Fatal(groups)
	}
	// There is room for some bars only, and a closed group takes none of it.
	rows = nil
	for range 450 {
		rows = append(rows, a.context(*a.resource("steps"), a.state.find("steps", 1), 0))
	}
	rows = append(rows, a.context(*a.resource("steps"), a.state.find("steps", 2), 0))
	if l, _ = drawn(""); len(l.Bars) != mostPlanned || l.More != 51 || l.Headings[0].Count != 451 || len(l.Undated) != 0 {
		t.Fatal(len(l.Bars), l.More, l.Headings)
	}
	if l, _ = drawn("2"); len(l.Bars) != 1 || l.More != 0 {
		t.Fatal(len(l.Bars), l.More)
	}
	for _, change := range []string{`"Due":"job_name"`, `"Due":"nothing"`} {
		if x, e := Open(Options{Dir: workshop(t, "", `"Weekdays":true}}`, `"Weekdays":true,"Group":"stp_job_fk",`+change+`}}`), File: filepath.Join(t.TempDir(), "s.json")}); e == nil {
			x.Close()
			t.Error("accepted", change)
		}
	}
}
