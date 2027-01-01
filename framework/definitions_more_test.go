package binnenkern

import (
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Two lists of an API, line by line: what breaks a program that was written for
// the first, and what is only new.
func TestCompareAPILineByLine(t *testing.T) {
	const post, record = "POST /api/orders", "record orders"
	for _, x := range []struct {
		name          string
		before, after string
		breaks, added string
	}{
		{"a wider number", "takes n as integer", "takes n as number", "", "takes n as number"},
		{"a whole number that is a text now", "takes n as integer", "takes n as string", "gone: takes n as integer", "takes n as string"},
		{"a day that may be any text", "takes n as date", "takes n as string", "", "takes n as string"},
		{"a day that is a number now", "takes n as date", "takes n as number", "gone: takes n as date", "takes n as number"},
		{"an answer that is more exact", "gives n as number", "gives n as integer", "", "gives n as integer"},
		{"an answer of another kind", "gives n as number", "gives n as string", "gone: gives n as number", "gives n as string"},
		{"a text that is a number now", "gives n as string", "gives n as integer", "gone: gives n as string", "gives n as integer"},
		{"a limit on what had none", "takes n as string", "takes n as string|limits n by maxLength 5", "new: limits n by maxLength 5", ""},
		{"a limit on something new", "takes n as string", "takes n as string|takes m as string|limits m by maxLength 5", "", "takes m as string|limits m by maxLength 5"},
		{"a wider limit", "takes n as string|limits n by maxLength 5", "takes n as string|limits n by maxLength 6", "", "limits n by maxLength 6"},
		{"a narrower limit", "takes n as string|limits n by maxLength 5", "takes n as string|limits n by maxLength 4", "new: limits n by maxLength 4", ""},
		{"something new that has to be there", "takes n as string", "takes n as string|needs m", "new: needs m", ""},
		{"something new inside something new", "takes n as string", "takes n as string|needs m.part", "", "needs m.part"},
	} {
		lines := func(text string) []string {
			out := []string{post + ": exists"}
			for _, line := range strings.Split(text, "|") {
				out = append(out, post+": "+line)
			}
			return out
		}
		plain := func(list []string) string {
			return strings.ReplaceAll(strings.Join(list, "|"), post+": ", "")
		}
		out, e := compareAPI(lines(x.before), lines(x.after))
		if e != nil || plain(out.Breaks) != x.breaks || plain(out.Added) != x.added || len(out.Retired) > 0 {
			t.Errorf("%s: %+v %v", x.name, out, e)
		}
	}
	// Every field of a list that is gone is named, because another answer can
	// have been the only one that told it. Of an operation one line says it all.
	before := []string{post + ": exists", post + ": takes n as string", record + ": gives n as string", record + ": gives m as string", "GET /api/orders: exists"}
	out, e := compareAPI(before, before[4:])
	if want := []string{"gone: " + before[0], "gone: " + before[2], "gone: " + before[3]}; e != nil || !slices.Equal(out.Breaks, want) {
		t.Errorf("%+v %v", out, e)
	}
	for _, x := range [][2][]string{{nil, before}, {{record + ": gives n as string"}, before}, {{"no line"}, before}, {before, append(slices.Clone(before), "no line")}} {
		if _, e := compareAPI(x[0], x[1]); e == nil {
			t.Error("compared", x)
		}
	}
}

// A blank in a text that somebody else gets names nothing that is kept apart.
func TestBlanksLeaveOutWhatIsKeptApart(t *testing.T) {
	app := func() *Engine {
		a := rulingApp()
		a.state = State{Rows: map[string][]Row{"firms": {{"id": 1.0, "name": "Harbor", "secret": "4711"}}, "rules": {{"id": 1.0, "name": "Silent rule"}}, "tasks": {{"id": 1.0, "name": "Pump", "code": "Seven", "frm_fk": 1.0}}}}
		return a
	}
	for _, x := range [][2]string{{"tasks.tsk_code", "Seven"}, {"tasks.tsk_frm_fk.frm_secret", "4711"}} {
		if got := app().blankValue(x[0], "tasks/1"); got != x[1] {
			t.Fatal(got)
		}
		for name, change := range map[string]func(f *Field){"private": func(f *Field) { f.Private = true }, "restricted": func(f *Field) { f.Privacy = &DataPolicy{Class: "restricted"} }, "personal": secret, "a text about people": written} {
			a := app()
			f := a.resource("tasks").field("tsk_code")
			if strings.Contains(x[0], "secret") {
				f = a.resource("firms").field("frm_secret")
			}
			change(f)
			if got := a.blankValue(x[0], "tasks/1"); got != "" {
				t.Errorf("%s of %s: %q", x[0], name, got)
			}
		}
	}
	// The lists that the application keeps for itself stay closed, also behind a
	// link.
	a := app()
	for _, path := range []string{"rules.rul_name", "@about"} {
		if got := a.blankValue(path, "rules/1"); got != "" {
			t.Errorf("%s: %q", path, got)
		}
	}
	a.resource("tasks").field("tsk_frm_fk").Ref = "rules"
	for _, path := range []string{"tasks.tsk_frm_fk.rul_name", "tasks.tsk_frm_fk"} {
		if got := a.blankValue(path, "tasks/1"); got != "" {
			t.Errorf("%s: %q", path, got)
		}
	}
}

// An address of a report that somebody typed or kept names only what is there.
func TestReportsThatAreWrong(t *testing.T) {
	a := rulingApp()
	a.config.Views = map[string]map[string][]Condition{"tasks": {"due": {{Field: "tsk_due", Op: "present"}}}}
	tasks := a.resource("tasks")
	tasks.field("tsk_name").Enum = []string{"Pump", "Tap"}
	for text, want := range map[string]string{
		"": "", "by=tsk_name&sum=count&scope=due&dated=tsk_due": "", "dated=tsk_name": `no day "tsk_name"`, "dated=tsk_nothing": `no day "tsk_nothing"`, "dated=tsk_frm_fk.frm_born": "", "dated=tsk_frm_fk.frm_name": "no day",
		"scope=late": `no view "late"`, "by=tsk_nothing": "cannot group by", "sum=tsk_nothing": "cannot work out", "strange=1": `unknown part "strange"`,
	} {
		q, e := url.ParseQuery(text)
		if e != nil {
			t.Fatal(e)
		}
		if e = a.checkReport(tasks, q); want == "" && e != nil || want != "" && (e == nil || !strings.Contains(e.Error(), want)) {
			t.Errorf("%s: %v", text, e)
		}
	}
	tasks.field("tsk_due").Private = true
	if e := a.checkReport(tasks, url.Values{"dated": {"tsk_due"}}); e == nil {
		t.Error("a day that nobody may see says when")
	}
}

// makingApp makes a bill with lines out of an order with lines.
func makingApp() *Engine {
	return byHand(Config{Lines: map[string]Lines{"order_lines": {Parent: "orders", Link: "orl_ord_fk", Position: "orl_place"}, "bill_lines": {Parent: "bills", Link: "bil_bll_fk", Position: "bil_place"}}},
		rough("orders", "ord", "name", "most:number", "day:date"), rough("order_lines", "orl", "ord_fk>orders", "place:integer", "name", "count:number", "left:number", "orl_fk>order_lines?"),
		rough("bills", "bll", "name", "ord_fk>orders?"), rough("bill_lines", "bil", "bll_fk>bills", "place:integer", "name", "count:number", "other:number", "orl_fk>order_lines?"))
}

// Lines that an action adds or copies are right before anybody presses it.
func TestRecordsMadeByActionsAreChecked(t *testing.T) {
	type change = func(rule *LineRule)
	a := makingApp()
	orders := a.resource("orders")
	values := func() Row { return Row{"bil_name": "$orl_name", "bil_count": "$orl_count"} }
	create := func(change change) bool {
		rule := LineRule{Into: "bill_lines", Each: "order_lines", Nonzero: "bil_count", Inputs: []string{"bil_count"}, Upto: []string{"$orl_count"}, Values: values()}
		rule.Values["bil_orl_fk"] = "$orl_id"
		change(&rule)
		return a.checkCreate(orders, &Rule{Create: "bills", Values: Row{"bll_name": "$ord_name"}, Lines: []LineRule{rule}}, nil)
	}
	for _, x := range []struct {
		name   string
		want   bool
		change change
	}{
		{"as it is", true, func(r *LineRule) {}},
		{"less what was billed", true, func(r *LineRule) { r.Less = []string{"$orl_left"} }},
		{"less without a limit", false, func(r *LineRule) { r.Less, r.Upto = []string{"$orl_left"}, nil }},
		{"less a text", false, func(r *LineRule) { r.Less = []string{"$orl_name"} }},
		{"no limit at all", true, func(r *LineRule) { r.Upto = nil }},
		{"within the whole order", true, func(r *LineRule) { r.Within = "$orl_ord_fk.ord_most" }},
		{"within something of the line", false, func(r *LineRule) { r.Within = "$orl_left" }},
		{"within a name", false, func(r *LineRule) { r.Within = "$orl_ord_fk.ord_name" }},
		{"within something that is not there", false, func(r *LineRule) { r.Within = "$orl_ord_fk.ord_gone" }},
		{"within and no limit", false, func(r *LineRule) { r.Within, r.Upto = "$orl_ord_fk.ord_most", nil }},
		{"a limit that is no field", false, func(r *LineRule) { r.Upto = []string{"5"} }},
		{"lines of another document", false, func(r *LineRule) {
			r.Into, r.Nonzero, r.Inputs, r.Values = "order_lines", "orl_count", []string{"orl_count"}, Row{"orl_name": "$orl_name", "orl_count": "$orl_count", "orl_orl_fk": "$orl_id"}
		}},
		{"the link of a line", false, func(r *LineRule) { r.Values["bil_bll_fk"] = 1.0 }},
		{"no link to the line it came from", false, func(r *LineRule) { delete(r.Values, "bil_orl_fk") }},
		{"a name for a number", false, func(r *LineRule) { r.Values["bil_count"] = "$orl_name" }},
		{"a sum of what is not added together", false, func(r *LineRule) { r.Adds = []string{"bil_count"} }},
	} {
		if got := create(x.change); got != x.want {
			t.Errorf("a new record, %s: %v", x.name, got)
		}
	}

	// An action on a bill adds lines to that same bill.
	a = makingApp()
	bills := a.resource("bills")
	a.model[1].Fields = append(a.model[1].Fields, Field{Name: "orl_bll_fk", Key: "bll_fk", Type: "integer", Ref: "bills", Optional: true})
	for _, x := range []struct {
		name   string
		want   bool
		change change
	}{
		{"as it is", true, func(r *LineRule) {}},
		{"inputs", false, func(r *LineRule) { r.Inputs = []string{"bil_count"} }},
		{"two amounts", false, func(r *LineRule) { r.Net = []string{"bil_count", "bil_other"} }},
		{"days until", false, func(r *LineRule) { r.Until = map[string]string{"orl_day": "bll_day"} }},
		{"days since", false, func(r *LineRule) { r.Since = map[string]string{"orl_day": "bll_day"} }},
		{"a limit", false, func(r *LineRule) { r.Upto = []string{"$orl_count"} }},
		{"less", false, func(r *LineRule) { r.Less = []string{"$orl_count"} }},
		{"sums", false, func(r *LineRule) { r.Adds = []string{"bil_count"} }},
		{"together", false, func(r *LineRule) { r.Merge = true }},
		{"parts", false, func(r *LineRule) { r.Parts = &LineParts{} }},
		{"a mark", false, func(r *LineRule) { r.Marks = "orl_bll_fk" }},
		{"spread", false, func(r *LineRule) { r.Spread = "bll_name" }},
		{"the rest", false, func(r *LineRule) { r.Rest = "bll_name" }},
		{"per", false, func(r *LineRule) { r.Per = "$orl_count" }},
		{"at most", false, func(r *LineRule) { r.Most = "$orl_count" }},
		{"within", false, func(r *LineRule) { r.Within = "$orl_ord_fk.ord_most" }},
		{"no lines to read", false, func(r *LineRule) { r.Each = "" }},
		{"no number that says which", false, func(r *LineRule) { r.Nonzero = "" }},
		{"a number without a value", false, func(r *LineRule) { delete(r.Values, "bil_count") }},
		{"a text that says which", false, func(r *LineRule) { r.Nonzero = "bil_name" }},
		{"its place", false, func(r *LineRule) { r.Values["bil_place"] = 1.0 }},
		{"its bill", false, func(r *LineRule) { r.Values["bil_bll_fk"] = 1.0 }},
		{"lines of something else", false, func(r *LineRule) {
			r.Into, r.Nonzero, r.Values = "order_lines", "orl_count", Row{"orl_name": "$orl_name", "orl_count": "$orl_count"}
		}},
	} {
		rule := LineRule{Into: "bill_lines", Each: "order_lines", Link: "orl_bll_fk", Nonzero: "bil_count", Values: values()}
		x.change(&rule)
		if got := a.checkAdd(rule, bills, nil); got != x.want {
			t.Errorf("more lines, %s: %v", x.name, got)
		}
	}
}

// Whoever saves a record can only link to what is there.
func TestLinksThatSomebodySavesAreThere(t *testing.T) {
	a := makingApp()
	a.state = State{Rows: map[string][]Row{"orders": {{"id": 1.0, "name": "One"}}, "bills": {{"id": 1.0, "name": "Old", "ord_fk": 9.0}}, "bill_lines": {{"id": 1.0, "bll_fk": 1.0}}}}
	bills := *a.resource("bills")
	link := a.resource("bills").field("bll_ord_fk")
	for _, x := range []struct {
		name      string
		id        int
		in        Row
		byDefault any
		want      string
	}{
		{"one that is there", 0, Row{"bll_ord_fk": 1.0}, nil, ""},
		{"one that is not there", 0, Row{"bll_ord_fk": 9.0}, nil, "record not found"},
		{"half a number", 0, Row{"bll_ord_fk": 1.5}, nil, "record not found"},
		{"none", 0, Row{"bll_ord_fk": nil}, nil, ""},
		{"the one it had", 1, Row{"bll_ord_fk": 9.0}, nil, ""},
		{"another that is not there", 1, Row{"bll_ord_fk": 8.0}, nil, "record not found"},
		{"a field that is not there", 0, Row{"bll_gone": 1.0}, nil, "unknown or reserved field bll_gone"},
		{"a record that is not there", 7, Row{"bll_name": "x"}, nil, missing.Error()},
		{"what a new record gets anyway", 0, Row{"bll_ord_fk": 9.0}, 9.0, ""},
		{"not what a new record gets", 0, Row{"bll_ord_fk": 8.0}, 9.0, "record not found"},
		{"what only a new record gets", 1, Row{"bll_ord_fk": 7.0}, 7.0, "record not found"},
	} {
		link.Default, link.Optional = x.byDefault, x.byDefault == nil
		e := a.checkRoleInput(bills, x.id, x.in)
		if x.want == "" && e != nil || x.want != "" && (e == nil || !strings.Contains(strings.ToLower(e.Error()), x.want)) {
			t.Errorf("%s: %v", x.name, e)
		}
	}
}

// Rules between the fields of one record name fields that fit.
func TestFieldsThatWaitForOthersAreChecked(t *testing.T) {
	app := func() *Engine {
		return byHand(Config{}, rough("jobs", "job", "name?", "stop:boolean", "left:number", "plan:number?", "jobs_fk>jobs?"))
	}
	check := func(a *Engine) error {
		r := a.resource("jobs")
		for i := range r.Fields {
			if e := a.checkLinks(r, r.Fields[i], nil); e != nil {
				return e
			}
		}
		return nil
	}
	fixed := func(f *Field) { f.Fixed = "job_stop" }
	rests := func(f *Field) { f.Rests = "job_left" }
	both := func(list ...func(f *Field)) func(a *Engine) {
		return on("jobs", "job_plan", func(f *Field) {
			for _, change := range list {
				change(f)
			}
		})
	}
	derived := func(f *Field) { f.Derived = true }
	refusesEach(t, app, check, []spoiled{
		{"fixed by another", both(fixed), ""},
		{"fixed by nothing", both(func(f *Field) { f.Fixed = "job_gone" }), "cannot be fixed by job_gone"},
		{"fixed by a secret", func(a *Engine) { both(fixed)(a); on("jobs", "job_stop", secret)(a) }, "cannot be fixed"},
		{"fixed and filled in by rules", both(fixed, derived), "cannot be fixed"},
		{"fixed and worked out", both(fixed, reckoned), "cannot be fixed"},
		{"waits for another", both(rests), ""},
		{"waits for nothing", both(func(f *Field) { f.Rests = "job_gone" }), "cannot wait for job_gone"},
		{"waits for a text", both(func(f *Field) { f.Rests = "job_name" }), "cannot wait for job_name"},
		{"waits for a secret", func(a *Engine) { both(rests)(a); on("jobs", "job_left", secret)(a) }, "cannot wait"},
		{"waits and is filled in by rules", both(rests, derived), "cannot wait"},
		{"waits and is worked out", both(rests, reckoned), "cannot wait"},
		{"waits for itself", both(func(f *Field) { f.Rests = "job_plan" }), "cannot wait for job_plan"},
		{"loose without a link", both(func(f *Field) { f.Loose = true }), "cannot be loose"},
		{"cleared and no line", on("jobs", "job_jobs_fk", func(f *Field) { f.Cleared = true }), "cannot be cleared"},
	})
}

// More mistakes in a portal and in online payments, each found at the start.
func TestMoreOfPortalsAndPaymentsIsChecked(t *testing.T) {
	for _, x := range []struct {
		app            func(t *testing.T, change ...string) string
		old, new, want string
	}{
		{portalApp, `"Address":"psn_email","Party"`, `"Address":"psn_nothing","Party"`, "email address of a person"},
		{portalApp, `"Address":"psn_email","Party"`, `"Address":"psn_shp_fk","Party"`, "email address of a person"},
		{portalApp, `"Forms":{"question"`, `"Forms":{"A question"`, "for a form"},
		{answersApp, `"Answers":{"costs"`, `"Answers":{"Your costs"`, "for a page with answers"},
		{payingApp, `"name":"onl_key","label":"Key","type":"string","description":"A field.","derived":true,"unique":true`, `"name":"onl_key","label":"Key","type":"string","description":"A field.","derived":true`, "the keys have to be unique"},
		{payingApp, `"name":"mov_key","label":"Key","type":"string","description":"A field.","derived":true,"unique":true`, `"name":"mov_key","label":"Key","type":"string","description":"A field.","derived":true`, "the keys have to be unique"},
		{payingApp, `"name":"onl_method","label":"Method","type":"string","description":"A field.","derived":true,"optional":true`, `"name":"onl_method","label":"Method","type":"string","description":"A field.","derived":true`, "\"onl_method\" of online cannot keep what the provider says"},
		{payingApp, `"name":"onl_method","label":"Method","type":"string","description":"A field.","derived":true,"optional":true`, `"name":"onl_method","label":"Method","type":"string","description":"A field.","optional":true`, "\"onl_method\" of online cannot keep what the provider says"},
		{payingApp, `"AccountingCurrency":"USD"`, `"AccountingCurrency":""`, "a portal and an accounting currency"},
	} {
		a, e := Open(Options{Dir: x.app(t, x.old, x.new), File: filepath.Join(t.TempDir(), "state.json"), HoldSchedules: true})
		if e == nil {
			a.Close()
		}
		if e == nil || !strings.Contains(e.Error(), x.want) {
			t.Errorf("%s: %v", x.new, e)
		}
	}
}

// The old name of a person leaves the conversations of the assistant when they
// get another one, are forgotten or become somebody else, even when a colleague
// has the same. After a deletion, or another name in a list that the application
// keeps for itself, it stays while somebody still has it.
func TestNamesThatNobodyHasAnyMore(t *testing.T) {
	type rows = map[int]string
	for _, x := range []struct {
		name                     string
		before, after            rows
		kept, later              rows
		became                   map[int]int
		assistant, leaves, stays string
	}{
		{name: "another name", before: rows{1: "Ada Long"}, after: rows{1: "Bea Long"}, leaves: "Ada Long"},
		{name: "another name, and a colleague has the old one", before: rows{1: "Ada Long", 2: "Ada Long"}, after: rows{1: "Bea Long", 2: "Ada Long"}, leaves: "Ada Long"},
		{name: "the same name in capitals", before: rows{1: "Ada Long"}, after: rows{1: "ADA LONG"}, stays: "Ada Long"},
		{name: "deleted", before: rows{1: "Ada Long"}, after: rows{}, leaves: "Ada Long"},
		{name: "deleted, and a colleague has the same", before: rows{1: "Ada Long", 2: "Ada Long"}, after: rows{2: "Ada Long"}, stays: "Ada Long"},
		{name: "both deleted", before: rows{1: "Ada Long", 2: "Ada Long"}, after: rows{}, leaves: "Ada Long"},
		{name: "became somebody with the same name", before: rows{1: "Ada Long", 2: "Ada Long"}, after: rows{2: "Ada Long"}, became: map[int]int{1: 2}, stays: "Ada Long"},
		{name: "became somebody with another name", before: rows{1: "Ada Long", 2: "Bea Long", 3: "Ada Long"}, after: rows{2: "Bea Long", 3: "Ada Long"}, became: map[int]int{1: 2}, leaves: "Ada Long", stays: "Bea Long"},
		{name: "forgotten", before: rows{1: "Ada Long", 2: "Ada Long"}, after: rows{1: removedValue(1), 2: "Ada Long"}, leaves: "Ada Long"},
		{name: "new", before: rows{}, after: rows{1: "Ada Long"}, stays: "Ada Long"},
		{name: "untouched", before: rows{1: "Ada Long", 2: "Bea Long"}, after: rows{1: "Ada Long", 2: "Cleo Long"}, leaves: "Bea Long", stays: "Ada Long"},
		{name: "a list the application keeps, and somebody else has it", before: rows{1: "Ada Long"}, after: rows{1: "Ada Long"}, kept: rows{1: "Ada Long"}, later: rows{1: "Bea Long"}, stays: "Ada Long"},
		{name: "a list the application keeps, and nobody has it", kept: rows{1: "Ada Long"}, later: rows{1: "Bea Long"}, leaves: "Ada Long"},
		{name: "a list the application keeps, emptied", before: rows{1: "Ada Long"}, after: rows{1: "Ada Long"}, kept: rows{1: "Ada Long"}, later: rows{1: ""}, leaves: "Ada Long"},
		{name: "two that change places in a list the application keeps", kept: rows{1: "Ada Long", 2: "Bea Long"}, later: rows{1: "Bea Long", 2: "Ada Long"}, stays: "Ada Long"},
		{name: "no assistant", before: rows{1: "Ada Long"}, after: rows{}, assistant: "none", stays: "Ada Long"},
	} {
		a := byHand(Config{Assistant: &Assistant{}, SavedViews: &SavedViews{Resource: "kept"}}, rough("people", "psn", "name"), rough("kept", "kpt", "name"))
		if x.assistant == "none" {
			a.config.Assistant = nil
		}
		secret(a.resource("people").field("psn_name"))
		secret(a.resource("kept").field("kpt_name"))
		list := func(names rows) (out []Row) {
			for id := 1; id < 4; id++ {
				if name, ok := names[id]; ok {
					out = append(out, Row{"id": float64(id), "name": name})
				}
			}
			return out
		}
		a.state = State{Rows: map[string][]Row{"people": list(x.before), "kept": list(x.kept)}}
		a.state.ready()
		s := State{Rows: map[string][]Row{"people": list(x.after), "kept": list(x.later)}, index: a.state.index, touched: map[string]map[int]bool{}}
		s.touched["people"], s.touched["kept"] = map[int]bool{}, map[int]bool{}
		for id := 1; id < 4; id++ {
			s.touched["people"][id], s.touched["kept"][id] = true, true
		}
		for id, to := range x.became {
			s.gone("people", id, to)
		}
		gone := a.namesGone(&s, a.known())
		if x.leaves != "" && gone.count[fold(x.leaves)] == 0 || x.stays != "" && gone.count[fold(x.stays)] != 0 || x.leaves == "" && len(gone.count) != 0 {
			t.Errorf("%s: %v", x.name, gone.count)
		}
	}
}
