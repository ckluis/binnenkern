package binnenkern

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// machines lose their value month by month. They can be repaired, sold in the
// middle of a month, and their books can be closed.
func machines(t *testing.T, change ...string) string {
	t.Helper()
	dir := t.TempDir()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	const optional, usd = `,"optional":true`, `,"unit":"USD","default":0,"minimum":0`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("things", "thing_thg", "thg", field("thg_name", "string", ""), field("thg_status", "string", `,"enum":["Draft","Used","Gone"],"default":"Used"`), field("thg_price", "number", usd), field("thg_rest", "number", usd),
			field("thg_start", "date", `,"default":"$today"`), field("thg_months", "integer", `,"default":12,"minimum":1,"maximum":600`), field("thg_every", "string", `,"enum":["Month","Quarter","Year"],"default":"Month"`),
			field("thg_method", "string", `,"enum":["Even","Falling","By hand"],"default":"Even"`), field("thg_rate", "number", `,"default":40,"minimum":0`), field("thg_through", "date", optional),
			field("thg_next", "date", optional), field("thg_part", "number", `,"unit":"USD","minimum":0`+optional), field("thg_end", "date", optional),
			field("thg_booked", "number", `,"unit":"USD","formula":"sum(prt_amount, booked)"`), field("thg_value", "number", `,"unit":"USD","minimum":0,"formula":"thg_price - thg_booked"`)),
		table("parts", "part_prt", "prt", field("prt_thg_fk", "integer", ""), field("prt_position", "integer", ""), field("prt_status", "string", `,"enum":["Planned","Booked","Reversed"],"default":"Planned"`), field("prt_from", "date", ""), field("prt_date", "date", ""),
			field("prt_amount", "number", usd), field("prt_left", "number", usd), field("prt_first", "boolean", `,"default":false`)),
		table("notes", "note_not", "not", field("not_prt_fk", "integer", ""), field("not_date", "date", `,"default":"$today"`), field("not_amount", "number", usd)),
		table("ends", "end_enx", "enx", field("enx_thg_fk", "integer", ""), field("enx_date", "date", `,"default":"$today"`)),
		table("closings", "closing_clo", "clo", field("clo_end", "date", "")),
		table("runs", "run_run", "run", field("run_schedule", "string", ""), field("run_status", "string", `,"enum":["Running","Ran","Paused","Resumed"]`), field("run_day", "date", ""), field("run_at", "string", ""), field("run_usr_fk", "integer", optional), field("run_done", "integer", ""), field("run_failed", "integer", ""), field("run_detail", "string", `,"optional":true,"limit":4000`)),
	}, ",") + "]"
	app := `{"name":"Machines","home":"/things","IdentityResource":"users","DefaultUser":1,
	"Views":{"things":{"here":[{"Field":"thg_status","Op":"eq","Values":["Draft","Used"]}]},"parts":{"booked":[{"Field":"prt_status","Op":"eq","Values":["Booked"]}],"next":[{"Field":"prt_first","Op":"eq","Values":["true"]}]}},
	"Locks":{"books":{"Resource":"closings","Date":"clo_end","Dates":["not_date"]}},
	"Spreads":{"parts":{"Link":"prt_thg_fk","Position":"prt_position","Status":"prt_status","From":"prt_from","Date":"prt_date","Amount":"prt_amount","Left":"prt_left","First":"prt_first","Lock":"books",
		"Document":{"Value":"thg_value","Rest":"thg_rest","Start":"thg_start","Months":"thg_months","Every":"thg_every","Steps":{"Month":1,"Quarter":3,"Year":12},"Method":"thg_method","Methods":{"Even":"even","Falling":"declining"},"Rate":"thg_rate","Through":"thg_through","Next":"thg_next","Amount":"thg_part","End":"thg_end","Scope":"here"}}},
	"Actions":{"book":{"Description":"Book it.","Resource":"parts","Set":{"prt_status":"Booked"}},
		"sell":{"Description":"Sell it.","Resource":"things","Scope":"here","Inputs":["enx_date"],"Creates":{"Create":"ends","Values":{"enx_thg_fk":"$thg_id"}}},
		"finish":{"Description":"Book all of it.","Resource":"things","Scope":"here"},
		"restart":{"Description":"It was a mistake.","Resource":"things","Scope":"here"}},
	"Workflows":{"booking":{"Resource":"parts","On":"book","Steps":[{"Create":{"Create":"notes","Values":{"not_prt_fk":"$prt_id","not_date":"$prt_date","not_amount":"$prt_amount"}}}]},
		"selling":{"Resource":"things","On":"sell","Steps":[{"Book":{"Spread":"parts","Through":"$new.ends.enx_date"}},{"Create":{"Create":"notes","If":"$new.parts.prt_amount","Values":{"not_prt_fk":"$new.parts","not_date":"$new.ends.enx_date","not_amount":"$new.parts.prt_amount"}}},{"Set":{"thg_status":"Gone"}}]},
		"finishing":{"Resource":"things","On":"finish","Steps":[{"Book":{"Spread":"parts","Through":"$today","All":true}}]},
		"restarting":{"Resource":"things","On":"restart","Steps":[{"Book":{"Spread":"parts","Reverse":true}}]}},
	"Schedules":{"Log":{"Resource":"runs","Schedule":"run_schedule","Status":"run_status","Day":"run_day","At":"run_at","Person":"run_usr_fk","Done":"run_done","Failed":"run_failed","Detail":"run_detail"},"Items":{
		"parts":{"Label":"Parts","Resource":"parts","Scope":"next","Do":"book","Date":"prt_date","Past":true}}}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": `{"users":[{"id":1,"version":1,"name":"Ada"}]}`, "pages/things/index.html": `<main source="things" live>{{len .rows}}</main>`} {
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

func TestSpreadsAreChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"Link":"prt_thg_fk"`, `"Link":"prt_date"`, "a link to its record"},
		{`"From":"prt_from"`, `"From":"prt_amount"`, "right fields"},
		{`"Status":"prt_status","From"`, `"Status":"prt_position","From"`, "Planned and Booked"},
		{`"Through":"thg_through"`, `"Through":"thg_start"`, "booked through"},
		{`"maximum":600`, `"maximum":6000`, "1200 months"},
		{`"Rest":"thg_rest"`, `"Rest":"thg_name"`, "numbers for the rest"},
		{`"Quarter":3`, `"Quarter":4`, "12 months for Quarter"},
		{`"Falling":"declining"`, `"Falling":"steep"`, "cannot use the method"},
		{`"End":"thg_end"`, `"End":"thg_start"`, "cannot keep"},
		{`"Scope":"here"}}`, `"Scope":"there"}}`, "unknown view"},
		{`"Lock":"books"`, `"Lock":"doors"`, "unknown lock"},
		{`"Spread":"parts","Through":"$today"`, `"Spread":"notes","Through":"$today"`, "finishing"},
		{`"Reverse":true`, `"Reverse":true,"Through":"$today"`, "restarting"},
		{`"Booked","Reversed"]`, `"Booked"]`, "restarting"},
		{`"Through":"$new.ends.enx_date"`, `"Through":"$thg_name"`, "selling"},
	} {
		a, e := Open(Options{Dir: machines(t, x[0], x[1]), CheckOnly: true})
		if e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// Set BK_SPREADS_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestSpreads(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	o := Options{Dir: machines(t), DatabaseURL: os.Getenv("BK_SPREADS_TEST_DATABASE"), Now: func() time.Time { return now }, HoldSchedules: true,
		Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}}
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
	parts := func(id int) (out []Row) {
		for _, x := range d.a.state.where("parts", d.a.resource("parts").field("prt_thg_fk").Key, float64(id)) {
			out = append(out, x)
		}
		for i := range out {
			for j := i + 1; j < len(out); j++ {
				if num(out[j]["position"]) < num(out[i]["position"]) {
					out[i], out[j] = out[j], out[i]
				}
			}
		}
		return out
	}
	// plan writes the parts of a thing as "date amount", booked ones with a star.
	plan := func(id int) string {
		var out []string
		for _, x := range parts(id) {
			star := ""
			if x["status"] == "Booked" {
				star = "*"
			} else if x["status"] == "Reversed" {
				star = "-"
			}
			out = append(out, fmt.Sprintf("%s%s %v", star, plain(x["date"])[2:], x["amount"]))
		}
		return strings.Join(out, ", ")
	}
	thing := func(id int) Row { return d.a.state.find("things", id) }
	is := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Fatalf("%s\n got %s\nwant %s", what, got, want)
		}
	}
	total := func(id int, want float64) {
		t.Helper()
		n := 0.0
		for _, x := range parts(id) {
			n += x["amount"].(float64)
		}
		if n = tidy(n); n != want {
			t.Fatalf("the parts of %d add up to %v, not %v", id, n, want)
		}
	}
	add := func(name, more string) {
		t.Helper()
		d.post("boss", "/api/things", `{"thg_name":"`+name+`"`+more+`}`, 200)
	}
	do := func(action string, id int, more string, want int) string {
		t.Helper()
		route := d.a.config.Actions[action].Resource
		return d.post("boss", "/api/actions/"+action, fmt.Sprintf(`{"id":%d,"version":%d%s}`, id, num(d.a.state.find(route, id)["version"]), more), want)
	}
	patch := func(id int, more string) {
		t.Helper()
		d.send("boss", "PATCH", fmt.Sprintf("/api/things/%d", id), "application/json", strings.NewReader(fmt.Sprintf(`{"thg_version":%d,%s}`, num(thing(id)["version"]), more)), 200)
	}

	// The first and the last month count by their days. Cents are never lost.
	add("Press", `,"thg_price":1000,"thg_rest":100,"thg_start":"2026-11-16","thg_months":3`)
	is("part months", plan(1), "26-11-30 150, 26-12-31 300, 27-01-31 300, 27-02-15 150")
	total(1, 900)
	if x := thing(1); x["next"] != "2026-11-30" || x["part"] != 150.0 || x["end"] != "2027-02-15" {
		t.Fatal(x)
	}
	add("Lathe", `,"thg_price":100,"thg_start":"2027-01-01","thg_months":7`)
	total(2, 100)
	add("Van", `,"thg_price":12000,"thg_start":"2026-11-01","thg_months":14,"thg_every":"Quarter"`)
	is("quarters", plan(3), "26-12-31 1714.29, 27-03-31 2571.43, 27-06-30 2571.43, 27-09-30 2571.43, 27-12-31 2571.42")
	add("Laptop", `,"thg_price":1000,"thg_start":"2026-01-01","thg_months":48,"thg_every":"Year","thg_method":"Falling"`)
	is("declining, then even", plan(4), "26-12-31 400, 27-12-31 240, 28-12-31 180, 29-12-31 180")
	add("Vase", `,"thg_price":500,"thg_method":"By hand"`)
	is("nothing planned", plan(5), "")

	// Nobody writes the parts, and they are booked in order.
	d.post("boss", "/api/parts", `{"prt_thg_fk":1,"prt_position":9,"prt_from":"2026-11-01","prt_date":"2026-11-01","prt_amount":5}`, 422)
	list := parts(1)
	d.send("boss", "PATCH", fmt.Sprintf("/api/parts/%d", num(list[0]["id"])), "application/json", strings.NewReader(`{"prt_version":1,"prt_amount":5}`), 422)
	if s := do("book", num(list[1]["id"]), "", 422); !strings.Contains(s, "Nov 30, 2026 first") {
		t.Fatal(s)
	}
	d.send("boss", "PATCH", fmt.Sprintf("/api/parts/%d", num(list[0]["id"])), "application/json", strings.NewReader(fmt.Sprintf(`{"prt_version":%d,"prt_status":"Booked"}`, num(list[0]["version"]))), 422)
	is("not booked by hand", plan(1), "26-11-30 150, 26-12-31 300, 27-01-31 300, 27-02-15 150")
	do("book", num(list[0]["id"]), "", 200)
	is("booked", plan(1), "*26-11-30 150, 26-12-31 300, 27-01-31 300, 27-02-15 150")
	if x := thing(1); x["value"] != 850.0 || x["through"] != "2026-11-30" || x["next"] != "2026-12-31" {
		t.Fatal(x)
	}
	do("book", num(list[0]["id"]), "", 422)

	// A new value or a longer life only touches what is still to come.
	patch(1, `"thg_price":1300`)
	is("more value", plan(1), "*26-11-30 150, 26-12-31 420, 27-01-31 420, 27-02-15 210")
	patch(1, `"thg_months":2`)
	is("shorter", plan(1), "*26-11-30 150, 26-12-31 700, 27-01-15 350")
	patch(1, `"thg_months":1`)
	is("over already", plan(1), "*26-11-30 150, 26-12-15 1050")
	patch(1, `"thg_months":3,"thg_price":1000`)
	total(1, 900)

	// The schedule also books what lies before its first day, one after another.
	settle := func() {
		t.Helper()
		for n := 0; ; n++ {
			more, e := d.a.runSchedules()
			if e != nil || n > 100 {
				t.Fatal(n, e)
			}
			if !more {
				return
			}
		}
	}
	add("Saw", `,"thg_price":600,"thg_start":"2026-07-01","thg_months":6`)
	settle()
	is("scheduled", plan(6), "*26-07-31 100, *26-08-31 100, *26-09-30 100, *26-10-31 100, *26-11-30 100, 26-12-31 100")
	numbered := func(id int) {
		t.Helper()
		for i, x := range parts(id) {
			if num(x["position"]) != i+1 {
				t.Fatalf("part %d of %d has number %v", i+1, id, x["position"])
			}
		}
	}
	numbered(1)
	numbered(6)
	if n := len(d.a.state.all("notes")); n != 6 {
		t.Fatal(n, "notes")
	}

	// Closed months move to the first open one.
	add("Drill", `,"thg_price":600,"thg_start":"2026-11-01","thg_months":6,"thg_method":"By hand"`)
	now = time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC)
	d.post("boss", "/api/closings", `{"clo_end":"2026-12-31"}`, 200)
	is("closing plans again", plan(6), "*26-07-31 100, *26-08-31 100, *26-09-30 100, *26-10-31 100, *26-11-30 100, 27-01-31 100")
	patch(7, `"thg_method":"Even"`)
	is("closed months", plan(7), "27-01-31 300, 27-02-28 100, 27-03-31 100, 27-04-30 100")
	if x := parts(7)[0]; x["from"] != "2026-11-01" || x["left"] != 300.0 {
		t.Fatal(x)
	}

	// A sale books the days up to it. What came before cannot be undone.
	now = time.Date(2027, 1, 20, 12, 0, 0, 0, time.UTC)
	do("sell", 2, `,"enx_date":"2027-01-10"`, 200)
	if x := parts(2); len(x) != 1 || x[0]["status"] != "Booked" || x[0]["amount"] != 4.61 || thing(2)["value"] != 95.39 {
		t.Fatal(plan(2), thing(2))
	}
	settle()
	if s := do("sell", 1, `,"enx_date":"2026-11-10"`, 422); !strings.Contains(s, "booked through Nov 30, 2026") {
		t.Fatal(s)
	}
	// A plan can also stay as it is when something leaves before its last part.
	one := d.a.config.Workflows["selling"].Steps[0].Book
	one.Behind = true
	do("sell", 1, `,"enx_date":"2026-11-10"`, 200)
	one.Behind = false
	is("left early", plan(1), "*26-11-30 150")
	do("finish", 7, "", 200)
	is("all at once", plan(7), "*27-01-20 600")
	if x := thing(7); x["value"] != 0.0 || x["next"] != nil || x["end"] != nil {
		t.Fatal(x)
	}
	do("finish", 7, "", 200)
	// Taking it back starts the plan over, and what was booked stays in sight.
	do("restart", 7, "", 200)
	is("taken back", plan(7), "-27-01-20 600, 27-01-31 300, 27-02-28 100, 27-03-31 100, 27-04-30 100")
	if x := thing(7); x["value"] != 600.0 || x["through"] != nil || x["next"] != "2027-01-31" {
		t.Fatal(x)
	}
	do("finish", 7, "", 200)
	is("and again", plan(7), "-27-01-20 600, *27-01-20 600")
	do("restart", 7, "", 200)
	do("restart", 7, "", 200)

	// What a sale books comes after the parts that were booked before it.
	add("Plane", `,"thg_price":600,"thg_start":"2027-01-01","thg_months":6`)
	now = time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	settle()
	do("sell", 8, `,"enx_date":"2027-03-31"`, 200)
	is("sold after two parts", plan(8), "*27-01-31 100, *27-02-28 100, *27-03-31 100")
	numbered(8)

	// A year loses a part of what something was worth when that year began, also
	// when it is planned again halfway.
	add("Boat", `,"thg_price":1200,"thg_start":"2027-01-01","thg_months":60,"thg_method":"Falling"`)
	settle()
	const boat = "*27-01-31 40, *27-02-28 40, 27-03-31 40, 27-04-30 40, "
	is("declining by the month", plan(9)[:len(boat)], boat)
	patch(9, `"thg_months":61`)
	is("declining, planned again", plan(9)[:len(boat)], boat)

	// Nothing moves when it opens again.
	before := plan(1) + plan(3) + plan(4) + plan(7) + fmt.Sprint(d.a.state.Revision)
	d.a.Close()
	if a, e = Open(o); e != nil {
		t.Fatal(e)
	}
	d = desk{t, a}
	is("opened again", plan(1)+plan(3)+plan(4)+plan(7)+fmt.Sprint(d.a.state.Revision), before)
}
