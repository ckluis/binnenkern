package binnenkern

import (
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSpanCountsBack(t *testing.T) {
	day, _ := dated("2027-03-31")
	for want, s := range map[string]Span{"2027-04-30": {Months: "m"}, "2027-02-28": {Months: "m", Before: true}} {
		if got := s.of(day, 1); got != want {
			t.Errorf("%+v gives %s, not %s", s, got, want)
		}
	}
	if got := (&Span{Days: "d", Before: true}).of(day, 60); got != "2027-01-30" {
		t.Error("60 days before:", got)
	}
}

func TestPeriodsIn(t *testing.T) {
	for _, x := range []struct{ from, through, next, step, want string }{
		{"2027-01-01", "2027-01-31", "2027-01-01", "1m", "1"},
		{"2027-01-15", "2027-01-31", "2027-02-01", "1m", "17/31"},
		{"2027-01-15", "2027-02-28", "2027-02-01", "1m", "48/31"},
		{"2027-01-10", "2027-01-20", "2027-02-01", "1m", "11/31"},
		{"2027-01-01", "2027-06-30", "2027-07-01", "3m", "2"},
		{"2027-01-04", "2027-01-08", "2027-01-11", "7d", "5/7"},
		{"2028-01-01", "2028-12-31", "2028-01-01", "12m", "1"},
		{"2027-03-02", "2027-03-01", "2027-03-01", "1m", "0"},
	} {
		from, _ := dated(x.from)
		through, _ := dated(x.through)
		next, _ := dated(x.next)
		want, _ := new(big.Rat).SetString(x.want)
		if got := periodsIn(from, through, next, x.step, 0); got.Cmp(want) != 0 {
			t.Errorf("%s to %s by %s: %s, not %s", x.from, x.through, x.step, got.RatString(), x.want)
		}
	}
	// Periods that aim for the 31st stay whole in shorter months.
	from, _ := dated("2027-02-28")
	through, _ := dated("2027-03-30")
	if got := periodsIn(from, through, from, "1m", 31); got.Cmp(big.NewRat(1, 1)) != 0 {
		t.Error(got.RatString())
	}
}

// leases is an application with agreements that bill lines by the period and by
// what was used.
func leases(t *testing.T, changes ...string) string {
	t.Helper()
	dir := t.TempDir()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	money, maybe := `,"unit":"USD","minimum":0`, `,"optional":true`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("leases", "lease_lse", "lse", field("lse_name", "string", ""), field("lse_status", "string", `,"enum":["Active","Paused","Ended"],"default":"Active"`), field("lse_every", "string", `,"enum":["Week","Month","Quarter"],"default":"Month"`),
			field("lse_when", "string", `,"enum":["Ahead","Later"],"default":"Ahead"`), field("lse_start", "date", maybe), field("lse_since", "date", maybe), field("lse_log", "string", `,"optional":true,"derived":true,"limit":4000`), field("lse_next", "date", maybe), field("lse_day", "integer", maybe), field("lse_until", "date", maybe),
			field("lse_rise", "number", `,"default":0`), field("lse_rises", "date", maybe), field("lse_raised", "date", maybe),
			field("lse_each", "number", `,"formula":"sum(lsl_amount)"`+money), field("lse_monthly", "number", `,"formula":"lse_each * is(lse_status, Active)"`+money)),
		table("lease_lines", "lease_line_lsl", "lsl", field("lsl_lse_fk", "integer", ""), field("lsl_position", "integer", ""), field("lsl_name", "string", ""), field("lsl_kind", "string", `,"enum":["Fixed","Used"],"default":"Fixed"`),
			field("lsl_quantity", "number", `,"default":1,"minimum":0`), field("lsl_free", "number", `,"default":0`), field("lsl_price", "number", money), field("lsl_from", "date", maybe), field("lsl_until", "date", maybe), field("lsl_billed", "date", maybe), field("lsl_over", "boolean", `,"default":false`),
			field("lsl_rise", "number", `,"follows":"lsl_lse_fk.lse_rise","derived":true,"optional":true`), field("lsl_later", "number", `,"formula":"lsl_price * (100 + lsl_rise) / 100"`+money), field("lsl_before", "number", maybe+money), field("lsl_raised", "date", maybe),
			field("lsl_amount", "number", `,"formula":"lsl_quantity * lsl_price * is(lsl_kind, Fixed) * (1 - lsl_over)"`+money)),
		table("dues", "due_due", "due", field("due_lse_fk", "integer", ""), field("due_lsl_fk", "integer", maybe+`,"cleared":true`), field("due_kind", "string", `,"enum":["Period","Used","More"]`), field("due_from", "date", ""), field("due_through", "date", ""),
			field("due_share", "number", `,"default":1`), field("due_price", "number", `,"default":0`+money), field("due_left", "boolean", `,"default":false`), field("due_bil_fk", "integer", maybe), field("due_state", "string", `,"enum":["Draft","Sent","Cancelled"],"follows":"due_bil_fk.bil_status","derived":true,"optional":true`),
			field("due_now", "number", maybe), field("due_free", "number", `,"follows":"due_lsl_fk.lsl_free","while":"planned","keep":true,"derived":true,"optional":true`),
			field("due_to", "number", `,"default":0`), field("due_was", "number", `,"default":0,"from":"due_lsl_fk.lsl_quantity"`), field("due_used", "number", `,"formula":"sum(use_count)"`), field("due_over", "number", `,"formula":"max(0, due_used - max(0, due_free - due_taken))"`), field("due_paid", "number", `,"default":0`), field("due_taken", "number", `,"default":0`), field("due_part", "number", `,"default":1`), field("due_more", "number", `,"formula":"max(0, due_to - due_paid)"`),
			field("due_quantity", "number", `,"formula":"(due_now * is(due_kind, Period) + due_over * is(due_kind, Used) + due_more * is(due_kind, More)) * due_part"`)),
		table("uses", "use_use", "use", field("use_lsl_fk", "integer", ""), field("use_due_fk", "integer", `,"optional":true,"derived":true`), field("use_date", "date", ""), field("use_count", "number", `,"minimum":0`)),
		table("bills", "bill_bil", "bil", field("bil_lse_fk", "integer", ""), field("bil_status", "string", `,"enum":["Draft","Sent","Cancelled"],"default":"Draft"`), field("bil_date", "date", ""), field("bil_amount", "number", `,"formula":"sum(bln_amount)"`+money)),
		table("bill_lines", "bill_line_bln", "bln", field("bln_bil_fk", "integer", ""), field("bln_position", "integer", ""), field("bln_name", "string", ""), field("bln_from", "date", ""), field("bln_through", "date", ""), field("bln_quantity", "number", ""), field("bln_price", "number", money), field("bln_amount", "number", `,"formula":"bln_quantity * bln_price"`+money)),
		table("steps", "step_stp", "stp", field("stp_lse_fk", "integer", ""), field("stp_day", "date", ""), field("stp_kind", "string", `,"enum":["New","Again","More","Less","Paused","Ended","Rise"]`), field("stp_before", "number", `,"unit":"USD"`), field("stp_after", "number", `,"unit":"USD"`), field("stp_change", "number", `,"unit":"USD","signed":true`)),
		table("runs", "run_run", "run", field("run_schedule", "string", ""), field("run_status", "string", `,"enum":["Running","Ran","Paused","Resumed"]`), field("run_day", "date", ""), field("run_at", "string", ""), field("run_usr_fk", "integer", maybe), field("run_done", "integer", ""), field("run_failed", "integer", ""), field("run_detail", "string", `,"optional":true,"limit":4000`)),
	}, ",") + "]"
	app := `{"name":"Leases","home":"/leases","IdentityResource":"users","DefaultUser":1,"AccountingCurrency":"USD",
	"Lines":{"lease_lines":{"Parent":"leases","Link":"lsl_lse_fk","Position":"lsl_position","Minimum":1},"bill_lines":{"Parent":"bills","Link":"bln_bil_fk","Position":"bln_position","Minimum":1}},
	"Views":{"leases":{"active":[{"Field":"lse_status","Op":"eq","Values":["Active"]}],"going":[{"Field":"lse_status","Op":"not","Values":["Ended"]}],"paused":[{"Field":"lse_status","Op":"eq","Values":["Paused"]}]},
		"dues":{"planned":[{"Field":"due_bil_fk","Op":"missing"},{"Field":"due_left","Op":"eq","Values":["false"]}],"open":[{"Field":"due_left","Op":"eq","Values":["false"]},{"Field":"due_state","Op":"not","Values":["Draft","Sent"]},{"Field":"due_share","Op":"gt","Values":["0"]}]}},
	"Billings":{"dues":{"Link":"due_lse_fk","Line":"due_lsl_fk","Kind":"due_kind","From":"due_from","Through":"due_through","Share":"due_share","Price":"due_price","Quantity":"due_quantity","Number":"due_now","Was":"due_was","To":"due_to","Paid":"due_paid","Part":"due_part","Document":"due_bil_fk","State":"due_state","Again":["Cancelled"],"Left":"due_left",
		"Kinds":{"Period":"Period","Usage":"Used","Extra":"More"},
		"Agreement":{"Schedule":"bills","Scope":"going","Start":"lse_start","Since":"lse_since","Log":"lse_log","When":"lse_when","Later":"Later","Fixed":["lse_name"]},
		"Lines":{"Resource":"lease_lines","Quantity":"lsl_quantity","Price":"lsl_price","Billed":"lsl_billed","Kind":"lsl_kind","Used":"Used","From":"lsl_from","Until":"lsl_until","Over":"lsl_over","Next":{"Price":"lsl_later","Day":"lse_rises"},"Last":{"Price":"lsl_before","Day":"lsl_raised"}},
		"Usage":{"Resource":"uses","Line":"use_lsl_fk","Charge":"use_due_fk","Date":"use_date","Free":"due_free","Taken":"due_taken"}}},
	"Trends":{"steps":{"Of":"stp_lse_fk","Day":"stp_day","Kind":"stp_kind","Before":"stp_before","After":"stp_after","Change":"stp_change","Value":"lse_monthly","Start":"lse_start","New":"New","Again":"Again","More":"More","Less":"Less","Stopped":"Ended","Ends":{"paused":"Paused"},"Causes":{"lse_raised":"Rise"}}},
	"Actions":{
		"bill":{"Description":"Make the next bill.","Resource":"leases","Scope":"active","Creates":{"Create":"bills","Filled":true,"Values":{"bil_lse_fk":"$lse_id","bil_date":"$lse_next"},"Lines":[{"Into":"bill_lines","Each":"dues","Link":"due_lse_fk","Scope":"open","Marks":"due_bil_fk","Nonzero":"bln_quantity","Values":{"bln_name":"$due_lsl_fk.lsl_name","bln_from":"$due_from","bln_through":"$due_through","bln_quantity":"$due_quantity","bln_price":"$due_price"}}]}},
		"raise":{"Description":"Raise the prices.","Resource":"leases","Scope":"going","Set":{"lse_raised":"$lse_rises"}},
		"extend":{"Description":"Change a number.","Resource":"leases","Scope":"going","Inputs":["due_lsl_fk","due_to","due_from"],"Choices":{"due_lsl_fk":{"Match":{"lsl_lse_fk":"$lse_id"}}},"Creates":{"Create":"dues","Values":{"due_lse_fk":"$lse_id","due_kind":"More","due_through":"$lse_next"}}},
		"pause":{"Description":"Pause.","Resource":"leases","Scope":"active","Set":{"lse_status":"Paused"}},
		"resume":{"Description":"Go on.","Resource":"leases","Scope":"paused","Inputs":["lse_next"],"Set":{"lse_status":"Active"}},
		"skip":{"Description":"Leave it out.","Resource":"dues","Scope":"open","Set":{"due_left":true}},
		"cancel":{"Description":"Cancel a bill.","Resource":"bills","Set":{"bil_status":"Cancelled"}}},
	"Workflows":{
		"raised":{"Resource":"leases","On":"raise","Steps":[{"Each":"lease_lines","Of":"lease_lines","Set":{"lsl_before":"$lsl_price","lsl_raised":"$lse_rises","lsl_price":"$lsl_later"}}]},
		"extended":{"Resource":"leases","On":"extend","Steps":[{"Of":"$new.dues.due_lsl_fk","Set":{"lsl_quantity":"$new.dues.due_to"}}]},
		"resumed":{"Resource":"leases","On":"resume","Steps":[{"Set":{"lse_since":"$lse_next"}}]}},
	"Schedules":{"Page":"schedules","Log":{"Resource":"runs","Schedule":"run_schedule","Status":"run_status","Day":"run_day","At":"run_at","Person":"run_usr_fk","Done":"run_done","Failed":"run_failed","Detail":"run_detail"},"Items":{
		"rises":{"Label":"Rises","Resource":"leases","Scope":"going","Do":"raise","Date":"lse_rises","Repeat":{"Length":"12m","First":{"From":["lse_start","lse_next"],"With":"lse_rise"}}},
		"bills":{"Label":"Bills","Resource":"leases","Scope":"active","Do":"bill","Date":"lse_next","Repeat":{"Every":"lse_every","Steps":{"Week":"7d","Month":"1m","Quarter":"3m"},"Day":"lse_day","Until":"lse_until","Rest":true,"Last":{"lse_status":"Ended"}}}}}}`
	for i := 0; i+1 < len(changes); i += 2 {
		if !strings.Contains(app+model, changes[i]) {
			t.Fatal("nothing to change: ", changes[i])
		}
		app, model = strings.Replace(app, changes[i], changes[i+1], 1), strings.Replace(model, changes[i], changes[i+1], 1)
	}
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": `{"users":[{"id":1,"version":1,"name":"Ada"}]}`,
		"pages/leases/index.html": `<main source="leases" live>{{len .rows}}</main>`, "pages/schedules.html": `<main live>{{range schedules}}{{.label}}{{end}}</main>`} {
		path := filepath.Join(dir, name)
		if e := os.MkdirAll(filepath.Dir(path), 0o700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(path, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

func TestBillingsAreChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"Line":"due_lsl_fk"`, `"Line":"due_bil_fk"`, "a link to a line"},
		{`"Through":"due_through"`, `"Through":"due_share"`, "right fields"},
		{`"Quantity":"due_quantity"`, `"Quantity":"due_kind"`, "right fields"},
		{`"State":"due_state"`, `"State":"due_kind"`, "its state"},
		{`"Usage":"Used","Extra"`, `"Extra"`, "what was used"},
		{`"Extra":"More"`, `"Extra":"Less"`, "no kind Less"},
		{`"Schedule":"bills"`, `"Schedule":"bill"`, "needs the schedule"},
		{`"Scope":"going","Start"`, `"Scope":"gone","Start"`, "agreements that go on"},
		{`"Log":"lse_log"`, `"Log":"lse_next"`, "a text for its pauses"},
		{`"Free":"due_free",`, ``, "what is free"}, {`"Taken":"due_taken"`, `"Taken":"due_kind"`, "what was billed before"},
		{`"To":"due_to",`, ``, "what was paid of it"},
		{`"Part":"due_part"`, `"Part":"due_kind"`, "a part of a period"},
		{`"Fixed":["lse_name"]`, `"Fixed":["lse_colour"]`, "cannot fix"},
		{`"Later":"Later"`, `"Later":"Never"`, "when a period is billed"},
		{`"Billed":"lsl_billed"`, `"Billed":"lsl_name"`, "last day on its lines"},
		{`"Over":"lsl_over"`, `"Over":"lsl_name"`, "lines that are over"},
		{`"Day":"lse_rises"`, `"Day":"lse_name"`, "a change of price"},
		{`"Used":"Used"`, `"Used":"Spent"`, "counts what was used"},
		{`"Date":"use_date"`, `"Date":"use_count"`, "a day on what was used"},
		{`"Length":"12m"`, `"Length":"a year"`, "one length"},
		{`"With":"lse_rise"`, `"With":"lse_name"`, "can be empty"},
		{`"From":["lse_start","lse_next"]`, `"From":["lse_start","lse_raised"]`, "starts from a date"},
		{`"Value":"lse_monthly"`, `"Value":"lse_name"`, "a number to follow"},
		{`"Ended","Ends"`, `"Over","Ends"`, "no reason Over"},
		{`"paused":"Paused"},"Causes"`, `"asleep":"Paused"},"Causes"`, "unknown view asleep"},
		{`"lse_raised":"Rise"`, `"lse_lifted":"Rise"`, "unknown cause"},
	} {
		a, e := Open(Options{Dir: leases(t, x[0], x[1]), CheckOnly: true})
		if e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// Set BK_BILLINGS_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestBillings(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	o := Options{Dir: leases(t), DatabaseURL: os.Getenv("BK_BILLINGS_TEST_DATABASE"), Now: func() time.Time { return now }, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}}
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
	open := func() desk {
		t.Helper()
		a, e := Open(o)
		if e != nil {
			t.Fatal(e)
		}
		a.stopSchedules()
		<-a.schedulesDone
		a.stopSchedules = nil
		return desk{t, a}
	}
	d := open()
	defer func() { d.a.Close() }()
	until := func(day string) {
		t.Helper()
		now, _ = time.Parse(time.DateOnly, day)
		now = now.Add(12 * time.Hour)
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
	lease := func(body string) int {
		t.Helper()
		d.post("boss", "/api/leases", body, 200)
		return d.a.state.last("leases")
	}
	act := func(name, route string, id int, more string, status int) string {
		t.Helper()
		return d.post("boss", "/api/actions/"+name, fmt.Sprintf(`{"id":%d,"version":%v%s}`, id, d.a.state.find(route, id)["version"], more), status)
	}
	// dues writes the open charges of a lease as "line kind from through quantity x price".
	dues := func(id int) string {
		var out []string
		for _, y := range d.a.state.where("dues", d.a.resource("dues").field("due_lse_fk").Key, float64(id)) {
			if y[d.a.resource("dues").field("due_bil_fk").Key] == nil && y["left"] != true {
				r := d.a.resource("dues")
				k := func(name string) any { return y[r.field(name).Key] }
				out = append(out, fmt.Sprintf("%v %v %v..%v %v x %v", d.a.state.find("lease_lines", num(k("due_lsl_fk")))["name"], k("due_kind"), k("due_from"), k("due_through"), plain(k("due_quantity")), plain(k("due_price"))))
			}
		}
		return strings.Join(out, "; ")
	}
	bills := func(id int) string {
		var out []string
		r, l := d.a.resource("bills"), d.a.resource("bill_lines")
		for _, y := range d.a.state.where("bills", r.field("bil_lse_fk").Key, float64(id)) {
			text := fmt.Sprintf("%v %v:", y[r.field("bil_date").Key], plain(y[r.field("bil_amount").Key]))
			for _, z := range d.a.lineRows(d.a.state, "bill_lines", num(y["id"])) {
				text += fmt.Sprintf(" %v %v..%v %vx%v", z[l.field("bln_name").Key], z[l.field("bln_from").Key], z[l.field("bln_through").Key], plain(z[l.field("bln_quantity").Key]), plain(z[l.field("bln_price").Key]))
			}
			out = append(out, text)
		}
		return strings.Join(out, "; ")
	}
	steps := func(id int) string {
		var out []string
		r := d.a.resource("steps")
		for _, y := range d.a.state.where("steps", r.field("stp_lse_fk").Key, float64(id)) {
			out = append(out, fmt.Sprintf("%v %v %v", y[r.field("stp_day").Key], y[r.field("stp_kind").Key], plain(y[r.field("stp_change").Key])))
		}
		return strings.Join(out, "; ")
	}
	is := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Fatalf("%s:\n got %s\nwant %s", what, got, want)
		}
	}
	use := func(line, count int, day string) {
		t.Helper()
		d.post("boss", "/api/uses", fmt.Sprintf(`{"use_lsl_fk":%d,"use_count":%d,"use_date":%q}`, line, count, day), 200)
	}

	// Ten seats from the middle of the month and calls after the fact, billed on the first.
	id := lease(`{"lse_name":"Seats","lse_start":"2026-12-15","lse_next":"2027-01-01","lse_rise":10,"lse_rises":"2027-03-01","lease_lines":[{"lsl_name":"Seat","lsl_quantity":10,"lsl_price":31},{"lsl_name":"Call","lsl_kind":"Used","lsl_free":100,"lsl_price":2}]}`)
	is("first plan", dues(id), "Seat Period 2026-12-15..2027-01-31 10 x 48; Call Used 2026-12-15..2026-12-31 0 x 2")
	is("first step", steps(id), "2026-12-20 New 310")
	use(2, 90, "2026-12-16")
	use(2, 30, "2026-12-31")
	use(2, 500, "2027-01-01")
	is("usage", dues(id), "Seat Period 2026-12-15..2027-01-31 10 x 48; Call Used 2026-12-15..2026-12-31 20 x 2")
	d.post("boss", "/api/dues", fmt.Sprintf(`{"due_lse_fk":%d,"due_kind":"Period","due_from":"2027-01-01","due_through":"2027-01-01"}`, id), 422)

	until("2027-01-01")
	is("first bill", bills(id), "2027-01-01 520: Seat 2026-12-15..2027-01-31 10x48 Call 2026-12-15..2026-12-31 20x2")
	if got := d.a.state.find("uses", 1); got == nil {
		t.Fatal("no usage")
	}
	d.send("boss", "PATCH", "/api/uses/1", "application/json", strings.NewReader(`{"use_version":2,"use_count":9}`), 422)
	is("second plan", dues(id), "Seat Period 2027-02-01..2027-02-28 10 x 31; Call Used 2027-01-01..2027-01-31 400 x 2")

	// Four more seats from the 22nd: the ten days that are billed already go along.
	now = now.AddDate(0, 0, 20)
	act("extend", "leases", id, `,"due_lsl_fk":1,"due_to":14,"due_from":"2027-01-22"`, 200)
	is("more seats", dues(id), "Seat Period 2027-02-01..2027-02-28 14 x 31; Call Used 2027-01-01..2027-01-31 400 x 2; Seat More 2027-01-22..2027-01-31 4 x 10")
	// Fewer seats take over on their day. What is billed stays.
	act("extend", "leases", id, `,"due_lsl_fk":1,"due_to":12,"due_from":"2027-01-25"`, 200)
	is("fewer seats", dues(id), "Seat Period 2027-02-01..2027-02-28 12 x 31; Call Used 2027-01-01..2027-01-31 400 x 2; Seat More 2027-01-22..2027-01-24 4 x 3; Seat More 2027-01-25..2027-01-31 2 x 7")
	act("extend", "leases", id, `,"due_lsl_fk":1,"due_to":15,"due_from":"2027-01-23"`, 422)
	is("steps", steps(id), "2026-12-20 New 310; 2027-01-21 More 124; 2027-01-21 Less -62")
	until("2027-02-01")
	is("second bill", strings.Split(bills(id), "; ")[1], "2027-02-01 1198: Seat 2027-02-01..2027-02-28 12x31 Call 2027-01-01..2027-01-31 400x2 Seat 2027-01-22..2027-01-24 4x3 Seat 2027-01-25..2027-01-31 2x7")

	// The new price counts from March, and calls of February keep the old one.
	use(2, 101, "2027-02-10")
	is("before the rise", dues(id), "Seat Period 2027-03-01..2027-03-31 12 x 34.1; Call Used 2027-02-01..2027-02-28 1 x 2")
	until("2027-03-01")
	is("bill with the rise", strings.Split(bills(id), "; ")[2], "2027-03-01 411.2: Seat 2027-03-01..2027-03-31 12x34.1 Call 2027-02-01..2027-02-28 1x2")
	is("after the rise", dues(id), "Seat Period 2027-04-01..2027-04-30 12 x 34.1; Call Used 2027-03-01..2027-03-31 0 x 2.2")
	if got := steps(id); !strings.HasSuffix(got, "2027-03-01 Rise 37.2") {
		t.Fatal(got)
	}
	if got := argString(d.a.state.find("leases", id), d.a.resource("leases").field("lse_rises").Key); got != "2028-03-01" {
		t.Fatal(got)
	}

	// What was on a cancelled bill goes along with the next one, unless it is left out.
	billed := 0
	correct := func(more, status int) {
		t.Helper()
		r := d.a.resource("uses")
		x := d.a.state.find("uses", billed)
		d.send("boss", "PATCH", fmt.Sprintf("/api/uses/%d", billed), "application/json", strings.NewReader(fmt.Sprintf(`{"use_version":%v,"use_count":%d}`, x["version"], num(x[r.field("use_count").Key])+more)), status)
	}
	for _, x := range d.a.state.where("uses", d.a.resource("uses").field("use_lsl_fk").Key, 2.0) {
		billed = num(x["id"])
	}
	correct(1, 422)
	act("cancel", "bills", 3, "", 200)
	correct(1, 200)
	correct(-1, 200)
	use(2, 5, "2027-02-11")
	until("2027-04-01")
	is("bill after a cancelled one", strings.Split(bills(id), "; ")[3], "2027-04-01 830.4: Seat 2027-03-01..2027-03-31 12x34.1 Call 2027-02-01..2027-02-28 6x2 Seat 2027-04-01..2027-04-30 12x34.1")
	act("cancel", "bills", 4, "", 200)
	leave := func(id int, before string) {
		t.Helper()
		r := d.a.resource("dues")
		for _, y := range slices.Clone(d.a.state.where("dues", r.field("due_lse_fk").Key, float64(id))) {
			if y[r.field("due_bil_fk").Key] == nil && y["left"] != true && argString(y, r.field("due_from").Key) < before {
				act("skip", "dues", num(y["id"]), "", 200)
			}
		}
	}
	leave(id, "2027-04-01")

	// Nothing is billed for the time of a pause.
	act("pause", "leases", id, "", 200)
	now = now.AddDate(0, 2, 0)
	act("resume", "leases", id, `,"lse_next":"2027-06-15"`, 200)
	is("after a pause", dues(id), "Call Used 2027-04-01..2027-04-14 0 x 2.2; Seat Period 2027-06-15..2027-07-14 12 x 34.1; Call Used 2027-04-15..2027-05-14 0 x 2.2; Call Used 2027-05-15..2027-06-14 0 x 2.2") // Seat Period 2027-06-15..2027-07-14 12 x 34.1")
	if got := steps(id); !strings.HasSuffix(got, "2027-04-01 Paused -409.2; 2027-06-01 Again 409.2") {
		t.Fatal(got)
	}
	until("2027-06-15")

	// It ends in the middle of a period, and what was used until then is billed.
	d.patch("boss", fmt.Sprintf("/api/leases/%d", id), fmt.Sprintf(`{"lse_version":%v,"lse_until":"2027-07-24"}`, d.a.state.find("leases", id)["version"]))
	use(2, 150, "2027-07-20")
	d.post("boss", "/api/uses", `{"use_lsl_fk":2,"use_count":150,"use_date":"2027-07-29"}`, 422)
	until("2027-07-15")
	is("last period", dues(id), "Call Used 2027-07-15..2027-07-24 50 x 2.2")
	until("2027-08-15")
	if got := bills(id); !strings.HasSuffix(got, "; 2027-08-15 110: Call 2027-07-15..2027-07-24 50x2.2") {
		t.Fatal(got)
	}
	x := d.a.state.find("leases", id)
	if x["status"] != "Ended" || x[d.a.resource("leases").field("lse_next").Key] != nil || dues(id) != "" {
		t.Fatal(x, dues(id))
	}

	// Billed when it is over, by the quarter. Without anything to bill there is no bill.
	id = lease(`{"lse_name":"Water","lse_every":"Quarter","lse_when":"Later","lse_start":"2027-09-01","lse_next":"2027-10-01","lease_lines":[{"lsl_name":"Pump","lsl_price":92}]}`)
	is("billed later", dues(id), "Pump Period 2027-09-01..2027-09-30 1 x 30")
	idle := lease(`{"lse_name":"Idle","lse_start":"2027-09-01","lse_next":"2027-10-01","lease_lines":[{"lsl_name":"Trip","lsl_kind":"Used","lsl_free":3,"lsl_price":7}]}`)
	line := num(d.a.lineRows(d.a.state, "lease_lines", idle)[0]["id"])
	use(line, 2, "2027-09-03")
	until("2027-10-01")
	is("bill of the quarter", bills(id), "2027-10-01 30: Pump 2027-09-01..2027-09-30 1x30")
	is("no bill", bills(idle), "")
	use(line, 4, "2027-10-02")
	is("free ones start afresh", dues(idle), "Trip Used 2027-10-01..2027-10-31 1 x 7")

	// Changes on later days count from those days: more within a period, less from the next one.
	plan := lease(`{"lse_name":"Plan","lse_start":"2027-10-01","lse_next":"2027-11-01","lease_lines":[{"lsl_name":"Desk","lsl_quantity":2,"lsl_price":30}]}`)
	desk := num(d.a.lineRows(d.a.state, "lease_lines", plan)[0]["id"])
	for _, x := range []string{`"due_to":5,"due_from":"2027-11-16"`, `"due_to":4,"due_from":"2027-11-20"`, `"due_to":6,"due_from":"2027-12-01"`, `"due_to":9,"due_from":"2028-01-31"`} {
		act("extend", "leases", plan, fmt.Sprintf(`,"due_lsl_fk":%d,%s`, desk, x), 200)
	}
	is("later changes", dues(plan), "Desk Period 2027-10-01..2027-11-30 2 x 60; Desk More 2027-11-16..2027-11-19 3 x 4; Desk More 2027-11-20..2027-11-30 2 x 11; Desk More 2027-12-01..2027-12-01 0 x 0; Desk More 2028-01-31..2028-01-31 0 x 0")
	until("2027-11-01")
	is("bill with a later change", bills(plan), "2027-11-01 154: Desk 2027-10-01..2027-11-30 2x60 Desk 2027-11-16..2027-11-19 3x4 Desk 2027-11-20..2027-11-30 2x11")
	is("the change after it", dues(plan), "Desk More 2028-01-31..2028-01-31 0 x 0; Desk Period 2027-12-01..2027-12-31 6 x 30")
	until("2028-01-01")
	is("the last change", strings.Split(bills(plan), "; ")[2], "2028-01-01 182.91: Desk 2028-01-31..2028-01-31 3x0.97 Desk 2028-01-01..2028-01-31 6x30")

	// A line for some time ends by itself, and one that comes later joins the next bill.
	some := lease(`{"lse_name":"Some","lse_start":"2027-12-01","lse_next":"2028-02-01","lease_lines":[{"lsl_name":"Set-up","lsl_price":10,"lsl_until":"2028-02-10"},{"lsl_name":"Room","lsl_price":50}]}`)
	is("from the first day", dues(some), "Set-up Period 2027-12-01..2028-02-10 1 x 23.45; Room Period 2027-12-01..2028-02-29 1 x 150")
	until("2028-02-01")
	x = d.a.state.find("leases", some)
	first := d.a.lineRows(d.a.state, "lease_lines", some)
	d.patch("boss", fmt.Sprintf("/api/leases/%d", some), fmt.Sprintf(`{"lse_version":%v,"lease_lines":[{"lsl_id":%v,"lsl_name":"Set-up","lsl_price":10,"lsl_until":"2028-02-10"},{"lsl_id":%v,"lsl_name":"Room","lsl_price":50},{"lsl_name":"Lamp","lsl_price":4}]}`, x["version"], first[0]["id"], first[1]["id"]))
	is("a line that joins", dues(some), "Room Period 2028-03-01..2028-03-31 1 x 50; Lamp Period 2028-03-01..2028-03-31 1 x 4")
	is("steps of a line that ends", steps(some), "2028-01-01 New 60; 2028-02-01 Less -10; 2028-02-01 More 4")

	// An agreement from before this was kept begins on its next date, and a restart changes nothing.
	old := lease(`{"lse_name":"Old","lse_next":"2028-02-01","lease_lines":[{"lsl_name":"Rent","lsl_price":80}]}`)
	is("without a start", dues(old), "Rent Period 2028-02-01..2028-02-29 1 x 80")
	before := steps(old) + dues(old) + dues(idle) + dues(id)
	if o.DatabaseURL != "" || o.File != "" {
		d.a.Close()
		d = open()
		is("after a restart", steps(old)+dues(old)+dues(idle)+dues(id), before)
	}
	// The first rise is a number of whole years after the start, and lies ahead.
	// Without a rise there is no such day.
	rises := func(body string) string {
		t.Helper()
		return argString(d.a.state.find("leases", lease(body)), d.a.resource("leases").field("lse_rises").Key)
	}
	is("a first rise", rises(`{"lse_name":"R1","lse_start":"2025-08-31","lse_next":"2028-03-01","lse_rise":5,"lease_lines":[{"lsl_name":"Rent","lsl_price":8}]}`), "2028-08-31")
	is("a first rise by the next bill", rises(`{"lse_name":"R2","lse_next":"2028-03-01","lse_rise":5,"lease_lines":[{"lsl_name":"Rent","lsl_price":8}]}`), "2029-03-01")
	is("a rise with a day", rises(`{"lse_name":"R3","lse_next":"2028-03-01","lse_rise":5,"lse_rises":"2028-05-01","lease_lines":[{"lsl_name":"Rent","lsl_price":8}]}`), "2028-05-01")
	is("no rise", rises(`{"lse_name":"R4","lse_start":"2027-08-31","lse_next":"2028-03-01","lease_lines":[{"lsl_name":"Rent","lsl_price":8}]}`), "")
	// More of it within the days that were billed elsewhere is on the first bill.
	rent := num(d.a.lineRows(d.a.state, "lease_lines", old)[0]["id"])
	act("extend", "leases", old, fmt.Sprintf(`,"due_lsl_fk":%d,"due_to":3,"due_from":"2028-01-16"`, rent), 200)
	is("more before the first bill", dues(old), "Rent Period 2028-02-01..2028-02-29 3 x 80; Rent More 2028-01-16..2028-01-31 2 x 41.29")
}
