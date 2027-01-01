package binnenkern

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// spoiled is one mistake in a definition that is right without it, and what the
// application says about it before it opens.
type spoiled struct {
	what  string
	spoil func(a *Engine)
	want  string
}

func refusesEach(t *testing.T, app func() *Engine, check func(a *Engine) error, list []spoiled) {
	t.Helper()
	if e := check(app()); e != nil {
		t.Fatal("it is right, and refused: ", e)
	}
	for _, x := range list {
		a := app()
		x.spoil(a)
		e := check(a)
		if x.want == "" && e != nil || x.want != "" && (e == nil || !strings.Contains(e.Error(), x.want)) {
			t.Errorf("%s: %v", x.what, e)
		}
	}
}

// on changes one field of an application made by hand.
func on(route, name string, change func(f *Field)) func(a *Engine) {
	return func(a *Engine) { change(a.resource(route).field(name)) }
}

func secret(f *Field)    { f.Privacy = &DataPolicy{Class: "personal"} }
func written(f *Field)   { f.Privacy = &DataPolicy{Class: "text"} }
func mayLack(f *Field)   { f.Optional = true }
func mustHave(f *Field)  { f.Optional = false }
func reckoned(f *Field)  { f.Formula = "1" }
func measured(f *Field)  { f.Unit = "kg" }
func someWhole(f *Field) { f.Type = "integer" }

func byHand(c Config, list ...Resource) *Engine {
	for i := range list {
		list[i].Table = "t_" + list[i].Alias
	}
	return &Engine{model: list, config: c}
}

func TestDailyRatesAreChecked(t *testing.T) {
	app := func() *Engine {
		a := byHand(Config{IdentityResource: "users", AccountingCurrency: "USD", Singles: []string{"feed"}, Policies: map[string]Policy{"finance": {}}, Locks: map[string]Lock{"books": {}},
			Lines:     map[string]Lines{"sale_lines": {Parent: "sales"}},
			Companies: &Companies{Rates: &Rates{Resource: "rates", Currency: "rte_code", From: "rte_from", Worth: "rte_worth"}},
			DailyRates: &DailyRates{Resource: "rates", Currency: "rte_code", From: "rte_from", Worth: "rte_worth", Given: "rte_given", Note: "rte_note", Roles: []string{"finance"}, Page: "rates", Lock: "books",
				Settings: DailyRateSettings{Resource: "feed", On: "fed_on", Currencies: "fed_codes", New: "fed_new", Day: "fed_day", Checked: "fed_checked", Problem: "fed_problem", Skipped: "fed_skipped", Person: "fed_usr_fk"}}},
			rough("users", "usr", "name"), rough("sales", "sal", "name"), rough("sale_lines", "sli", "code=EUR,GBP"),
			rough("rates", "rte", "code=EUR,GBP", "from:date", "worth:number", "given:date?", "note?", "code2=EUR,GBP", "from2:date", "worth2:number"),
			rough("feed", "fed", "on:boolean", "codes?", "new?", "day:date?", "checked?", "problem?", "skipped?", "usr_fk>users?"))
		r := a.resource("rates")
		r.field("rte_given").Derived = true
		r.field("rte_from").Within = []string{"rte_code"}
		for _, name := range []string{"rte_code2", "rte_from2", "rte_worth2"} {
			r.field(name).Derived = true
		}
		return a
	}
	of := func(change func(d *DailyRates)) func(a *Engine) {
		return func(a *Engine) { change(a.config.DailyRates) }
	}
	books := func(change func(c *Rates)) func(a *Engine) {
		return func(a *Engine) { change(a.config.Companies.Rates) }
	}
	list := []spoiled{
		{"none at all", func(a *Engine) { a.config.DailyRates = nil }, ""},
		{"no people", func(a *Engine) { a.config.IdentityResource = "" }, "needs people"},
		{"no books", func(a *Engine) { a.config.AccountingCurrency = "" }, "needs people"},
		{"no list", of(func(d *DailyRates) { d.Resource = "gone" }), "a list without lines"},
		{"lines as a list", of(func(d *DailyRates) { d.Resource = "sale_lines" }), "a list without lines"},
		{"a list with lines", of(func(d *DailyRates) { d.Resource = "sales" }), "a list without lines"},
		{"no note", of(func(d *DailyRates) { d.Note = "" }), ""},
		{"no day of the bank", of(func(d *DailyRates) { d.Given = "" }), `"" is not a field`},
		{"a field it has not", of(func(d *DailyRates) { d.Worth = "rte_gone" }), `"rte_gone" is not`},
		{"a worth in words", of(func(d *DailyRates) { d.Worth = "rte_note" }), `"rte_note" is not`},
		{"a worth that may lack", on("rates", "rte_worth", mayLack), `"rte_worth" is not`},
		{"a worth of the framework", on("rates", "rte_worth", func(f *Field) { f.Derived = true }), `"rte_worth" is not`},
		{"a day that people fill in", on("rates", "rte_given", func(f *Field) { f.Derived = false }), `"rte_given" is not`},
		{"a worth that is worked out", on("rates", "rte_worth", reckoned), `"rte_worth" is not`},
		{"a worth that is a link", on("rates", "rte_worth", func(f *Field) { f.Ref = "users" }), `"rte_worth" is not`},
		{"a worth with a unit", on("rates", "rte_worth", measured), `"rte_worth" is not`},
		{"a secret note", on("rates", "rte_note", secret), `"rte_note" is not`},
		{"any text as currency", on("rates", "rte_code", func(f *Field) { f.Enum = nil }), "choice of the currencies"},
		{"the currency of the books", on("rates", "rte_code", func(f *Field) { f.Enum = []string{"EUR", "USD"} }), "choice of the currencies"},
		{"two rates on a day", on("rates", "rte_from", func(f *Field) { f.Within = nil }), "a day has one rate"},
		{"no companies", func(a *Engine) { a.config.Companies = nil }, ""},
		{"companies with one currency", func(a *Engine) { a.config.Companies.Rates = nil }, ""},
		{"other rates between companies", books(func(c *Rates) { c.Resource = "sales" }), "same list and fields"},
		{"another currency between companies", books(func(c *Rates) { c.Currency = "rte_code2" }), "same list and fields"},
		{"another day between companies", books(func(c *Rates) { c.From = "rte_from2" }), "same list and fields"},
		{"another worth between companies", books(func(c *Rates) { c.Worth = "rte_worth2" }), "same list and fields"},
		{"a field that nobody fills in", on("rates", "rte_code2", func(f *Field) { f.Derived = false }), "nobody fills in rte_code2"},
		{"an unknown role", of(func(d *DailyRates) { d.Roles = []string{"finance", "gone"} }), "unknown role gone"},
		{"no page", of(func(d *DailyRates) { d.Page = "" }), ""},
		{"a strange page", of(func(d *DailyRates) { d.Page = "the rates" }), "names a page"},
		{"an unknown lock", of(func(d *DailyRates) { d.Lock = "gone" }), "unknown lock gone"},
		{"a lock alone", of(func(d *DailyRates) { d.Settings.Skipped = "" }), "together"},
		{"skipped days alone", of(func(d *DailyRates) { d.Lock = "" }), "together"},
		{"neither of both", of(func(d *DailyRates) { d.Lock, d.Settings.Skipped = "", "" }), ""},
		{"many settings", func(a *Engine) { a.config.Singles = nil }, "under Singles"},
		{"settings without a field", of(func(d *DailyRates) { d.Settings.Day = "fed_gone" }), `"fed_gone"`},
		{"skipped days that are a day", of(func(d *DailyRates) { d.Settings.Skipped = "fed_day" }), `"fed_day"`},
		{"little room for skipped days", on("feed", "fed_skipped", func(f *Field) { f.Limit = 500 }), "no Limit"},
		{"little room for a problem", on("feed", "fed_problem", func(f *Field) { f.Limit = 73 }), "room for 73 characters, and needs 74"},
		{"just enough room for a problem", on("feed", "fed_problem", func(f *Field) { f.Limit = 74 }), ""},
	}
	refusesEach(t, app, (*Engine).checkDailyRates, list)
}

func TestDiscussionsAreChecked(t *testing.T) {
	app := func() *Engine {
		a := byHand(Config{IdentityResource: "users", Writing: &Writing{}, Policies: map[string]Policy{"sales": {Shared: []string{"firms"}}},
			Discussions: &Discussions{Owners: map[string]string{"firms": "frm_usr_fk"},
				Messages: MessageFields{Resource: "messages", About: "msg_about", Text: "msg_text", Author: "msg_usr_fk", At: "msg_at", Edited: "msg_edited", Removed: "msg_removed", Under: "msg_msg_fk", Rule: "msg_rule", Passage: "msg_passage", Quote: "msg_quote", Settled: "msg_settled", Proposal: "msg_proposal", Before: "msg_before", Taken: "msg_taken", Pinned: "msg_pinned"},
				Mentions: MentionFields{Resource: "mentions", Message: "mtn_msg_fk", Target: "mtn_target"},
				Follows:  FollowFields{Resource: "follows", Person: "fol_usr_fk", About: "fol_about", Seen: "fol_seen", Muted: "fol_muted"}}},
			rough("users", "usr", "name"), rough("firms", "frm", "name", "usr_fk>users"),
			rough("messages", "msg", "about", "text", "usr_fk>users", "at", "edited?", "removed:boolean", "msg_fk>messages?", "rule?", "passage?", "quote?", "settled?", "proposal?", "before?", "taken?", "pinned?"),
			rough("mentions", "mtn", "msg_fk>messages", "target"), rough("follows", "fol", "usr_fk>users", "about", "seen:integer", "muted:boolean"))
		for route, names := range map[string][]string{"messages": {"msg_about", "msg_pinned"}, "mentions": {"mtn_target"}, "follows": {"fol_about"}} {
			for _, name := range names {
				a.resource(route).field(name).Any = true
			}
		}
		for _, name := range []string{"msg_text", "msg_quote", "msg_proposal", "msg_before"} {
			written(a.resource("messages").field(name))
		}
		return a
	}
	of := func(change func(m *MessageFields)) func(a *Engine) {
		return func(a *Engine) { change(&a.config.Discussions.Messages) }
	}
	list := []spoiled{
		{"none at all", func(a *Engine) { a.config.Discussions = nil }, ""},
		{"no people", func(a *Engine) { a.config.IdentityResource = "" }, "need people"},
		{"a list with their name", func(a *Engine) { a.model = append(a.model, rough("discussions", "dis")) }, "need people"},
		{"no list of who follows what", func(a *Engine) { a.config.Discussions.Follows.Resource = "gone" }, `"gone"`},
		{"a message that may have no moment", on("messages", "msg_at", mayLack), `"msg_at"`},
		{"a person that is a firm", on("messages", "msg_usr_fk", func(f *Field) { f.Ref = "firms" }), `"msg_usr_fk"`},
		{"a secret moment", on("messages", "msg_at", secret), `"msg_at"`},
		{"a moment with choices", on("messages", "msg_at", func(f *Field) { f.Enum = []string{"now"} }), `"msg_at"`},
		{"messages in a list", func(a *Engine) { a.config.Policies["sales"] = Policy{Shared: []string{"messages"}} }, "role sales"},
		{"a text without its class", on("messages", "msg_text", func(f *Field) { f.Privacy = nil }), "msg_text needs the privacy class"},
		{"another class for a text", on("messages", "msg_text", func(f *Field) { f.Privacy.Class = "internal" }), "msg_text needs the privacy class"},
		{"no rule", of(func(m *MessageFields) { m.Rule = "" }), ""},
		{"a rule that has to be", on("messages", "msg_rule", mustHave), `"msg_rule"`},
		{"an answer to nothing", of(func(m *MessageFields) { m.Under = "msg_gone" }), `"msg_gone"`},
		{"an answer to a person", of(func(m *MessageFields) { m.Under = "msg_usr_fk" }), `"msg_usr_fk"`},
		{"every message is an answer", on("messages", "msg_msg_fk", mustHave), `"msg_msg_fk"`},
		{"a secret answer", on("messages", "msg_msg_fk", secret), `"msg_msg_fk"`},
		{"a pin on one kind of record", on("messages", "msg_pinned", func(f *Field) { f.Any = false }), `"msg_pinned"`},
		{"passages of nothing", func(a *Engine) { a.config.Writing = nil }, "need texts or a canvas"},
		{"passages of a canvas", func(a *Engine) { a.config.Writing, a.config.Canvas = nil, &Canvas{} }, ""},
		{"passages without answers", of(func(m *MessageFields) { m.Under = "" }), "need texts or a canvas"},
		{"no passages", of(func(m *MessageFields) { m.Passage, m.Proposal = "", "" }), ""},
		{"a quote that is not there", of(func(m *MessageFields) { m.Quote = "msg_gone" }), `"msg_gone"`},
		{"a quote that has to be", on("messages", "msg_quote", mustHave), `"msg_quote"`},
		{"a private quote", on("messages", "msg_quote", func(f *Field) { f.Private = true }), `"msg_quote"`},
		{"suggestions without passages", of(func(m *MessageFields) { m.Passage = "" }), "suggestions need comments"},
		{"a suggestion that is not there", of(func(m *MessageFields) { m.Proposal = "msg_gone" }), `"msg_gone"`},
		{"a suggestion that is a number", on("messages", "msg_proposal", someWhole), `"msg_proposal"`},
		{"a suggestion that has to be", on("messages", "msg_before", mustHave), `"msg_before"`},
		{"a private suggestion", on("messages", "msg_taken", func(f *Field) { f.Private = true }), `"msg_taken"`},
		{"a suggestion without its class", on("messages", "msg_proposal", func(f *Field) { f.Privacy = nil }), "msg_proposal needs the privacy class"},
		{"another class for a suggestion", on("messages", "msg_before", func(f *Field) { f.Privacy.Class = "internal" }), "msg_before needs the privacy class"},
		{"an owner that is no person", func(a *Engine) { a.config.Discussions.Owners["firms"] = "frm_name" }, `owner "frm_name"`},
		{"an owner of nothing", func(a *Engine) { a.config.Discussions.Owners["gone"] = "frm_name" }, "discussions of gone"},
	}
	refusesEach(t, app, (*Engine).checkDiscussions, list)
}

func TestLinesAreChecked(t *testing.T) {
	app := func() *Engine {
		a := byHand(Config{Lines: map[string]Lines{"sale_lines": {Parent: "sales", Link: "sli_sal_fk", Position: "sli_position", Maximum: mostLines, Minimum: 1, Balance: []string{"sli_debit", "sli_credit"}}}},
			rough("sales", "sal", "name"), rough("sale_lines", "sli", "sal_fk>sales", "sal2_fk>sales?", "position:integer", "debit:number", "credit:number", "note"), rough("parts", "prt", "sli_fk>sale_lines"))
		for _, name := range []string{"sli_debit", "sli_credit"} {
			a.resource("sale_lines").field(name).Unit = "USD"
		}
		return a
	}
	of := func(change func(l *Lines)) func(a *Engine) {
		return func(a *Engine) {
			l := a.config.Lines["sale_lines"]
			change(&l)
			a.config.Lines["sale_lines"] = l
		}
	}
	refusesEach(t, app, (*Engine).checkLines, []spoiled{
		{"lines that are not there", func(a *Engine) { a.config.Lines["gone"] = Lines{Parent: "sales"} }, "invalid lines gone"},
		{"lines of nothing", of(func(l *Lines) { l.Parent = "gone" }), "invalid lines sale_lines"},
		{"lines of lines", func(a *Engine) { a.config.Lines["parts"] = Lines{Parent: "sale_lines", Link: "prt_sli_fk"} }, "invalid lines parts"},
		{"less than nothing", of(func(l *Lines) { l.Minimum = -1 }), "invalid lines"},
		{"at most less than nothing", of(func(l *Lines) { l.Minimum, l.Maximum = 0, -1 }), "invalid lines"},
		{"too many", of(func(l *Lines) { l.Maximum = mostLines + 1 }), "invalid lines"},
		{"at least more than at most", of(func(l *Lines) { l.Minimum, l.Maximum = 3, 2 }), "invalid lines"},
		{"at least as many as at most", of(func(l *Lines) { l.Minimum, l.Maximum = 2, 2 }), ""},
		{"no link", of(func(l *Lines) { l.Link = "sli_gone" }), "require a reference"},
		{"a link to something else", on("sale_lines", "sli_sal_fk", func(f *Field) { f.Ref = "parts" }), "require a reference"},
		{"a link that may lack", of(func(l *Lines) { l.Link = "sli_sal2_fk" }), "require a reference"},
		{"a link of the framework", on("sale_lines", "sli_sal_fk", func(f *Field) { f.Managed = true }), "require a reference"},
		{"no position", of(func(l *Lines) { l.Position = "" }), ""},
		{"a position in words", of(func(l *Lines) { l.Position = "sli_note" }), "invalid line position"},
		{"a position that is a link", of(func(l *Lines) { l.Position = "sli_sal_fk" }), "invalid line position"},
		{"a field with the name of the lines", func(a *Engine) {
			r := a.resource("sales")
			r.Fields = append(r.Fields, Field{Name: "sale_lines"})
		}, "is also a field"},
		{"one amount", of(func(l *Lines) { l.Balance = l.Balance[:1] }), "requires two amounts"},
		{"the same amount twice", of(func(l *Lines) { l.Balance = []string{"sli_debit", "sli_debit"} }), "requires two amounts"},
		{"an amount in words", of(func(l *Lines) { l.Balance = []string{"sli_debit", "sli_note"} }), "in one currency"},
		{"words as the first amount", of(func(l *Lines) { l.Balance = []string{"sli_note", "sli_debit"} }), "in one currency"},
		{"two currencies", on("sale_lines", "sli_debit", func(f *Field) { f.Unit = "EUR" }), "in one currency"},
		{"amounts in kilos", func(a *Engine) {
			measured(a.resource("sale_lines").field("sli_debit"))
			measured(a.resource("sale_lines").field("sli_credit"))
		}, "in one currency"},
	})
}

func TestOwnReportsAreChecked(t *testing.T) {
	app := func() *Engine {
		return byHand(Config{IdentityResource: "users", Policies: map[string]Policy{"sales": {Shared: []string{"deals"}}},
			OwnReports: &OwnReports{Resource: "reports", Name: "rpt_name", Query: "rpt_query", Owner: "rpt_usr_fk", Shared: "rpt_shared", Removed: "rpt_removed", Page: "report",
				Ready: map[string]ReadyReport{"by_state": {Name: "By state", Query: "on=deals&by=opp_state", Roles: []string{"sales", "admin"}}},
				Boards: &OwnBoards{Resource: "boards", Name: "brd_name", Tiles: "brd_tiles", Owner: "brd_usr_fk", Shared: "brd_shared", Removed: "brd_removed", Page: "board",
					Ready: map[string]ReadyBoard{"start": {Name: "Start", Tiles: []BoardTile{{Report: "by_state", Wide: 1}, {Query: "on=deals&dated=opp_due&period=thisMonth", Name: "Due", Wide: 4, Chart: "line"}}}}}}},
			rough("users", "usr", "name"), rough("deals", "opp", "name", "state=Open,Won", "due:date", "worth:number"),
			rough("reports", "rpt", "name", "query", "usr_fk>users", "shared", "removed:boolean"), rough("boards", "brd", "name", "tiles", "usr_fk>users", "shared", "removed:boolean"))
	}
	report := func(change func(x *ReadyReport)) func(a *Engine) {
		return func(a *Engine) {
			x := a.config.OwnReports.Ready["by_state"]
			change(&x)
			a.config.OwnReports.Ready["by_state"] = x
		}
	}
	tile := func(change func(x *BoardTile)) func(a *Engine) {
		return func(a *Engine) { change(&a.config.OwnReports.Boards.Ready["start"].Tiles[1]) }
	}
	refusesEach(t, app, (*Engine).checkOwnReports, []spoiled{
		{"none at all", func(a *Engine) { a.config.OwnReports = nil }, ""},
		{"no people", func(a *Engine) { a.config.IdentityResource = "" }, "need people"},
		{"schedules without mail", func(a *Engine) { a.config.OwnReports.Sends = &ReportSends{} }, "needs Mail"},
		{"dashboards without a field", func(a *Engine) { a.config.OwnReports.Boards.Tiles = "brd_gone" }, `"brd_gone"`},
		{"an owner that is no person", on("reports", "rpt_usr_fk", func(f *Field) { f.Ref = "deals" }), `"rpt_usr_fk"`},
		{"a secret name", on("reports", "rpt_name", secret), `"rpt_name"`},
		{"reports in a list", func(a *Engine) { a.config.Policies["sales"] = Policy{Shared: []string{"reports"}} }, "role sales"},
		{"no page", func(a *Engine) { a.config.OwnReports.Page = "" }, "need a page"},
		{"a report with a number as its name", func(a *Engine) { a.config.OwnReports.Ready["7"] = a.config.OwnReports.Ready["by_state"] }, `"7"`},
		{"a report without a name", report(func(x *ReadyReport) { x.Name = " " }), "invalid ready report"},
		{"a report for nobody known", report(func(x *ReadyReport) { x.Roles = []string{"gone"} }), "invalid ready report"},
		{"a report with a broken address", report(func(x *ReadyReport) { x.Query = "on=deals&%zz" }), "invalid ready report"},
		{"a report about nothing", report(func(x *ReadyReport) { x.Query = "on=gone" }), "is about nothing"},
		{"a report by an unknown field", report(func(x *ReadyReport) { x.Query = "on=deals&by=opp_gone" }), "cannot group by"},
		{"a report with an unknown sum", report(func(x *ReadyReport) { x.Query = "on=deals&sum=opp_gone" }), "cannot work out"},
		{"a report with an unknown view", report(func(x *ReadyReport) { x.Query = "on=deals&scope=gone" }), "no view"},
		{"a report on a day in words", report(func(x *ReadyReport) { x.Query = "on=deals&dated=opp_name" }), "no day"},
		{"a report on an unknown day", report(func(x *ReadyReport) { x.Query = "on=deals&dated=opp_gone" }), "no day"},
		{"a report with an unknown part", report(func(x *ReadyReport) { x.Query = "on=deals&color=red" }), "unknown part"},
		{"no dashboards", func(a *Engine) { a.config.OwnReports.Boards = nil }, ""},
		{"dashboards on the page of reports", func(a *Engine) { a.config.OwnReports.Boards.Page = "report" }, "a page of their own"},
		{"an empty dashboard", func(a *Engine) { a.config.OwnReports.Boards.Ready["start"] = ReadyBoard{Name: "Start"} }, "invalid ready dashboard"},
		{"a tile with two reports", tile(func(x *BoardTile) { x.Report = "by_state" }), "invalid tile"},
		{"a tile with none", tile(func(x *BoardTile) { x.Query = "" }), "invalid tile"},
		{"a tile with a card", tile(func(x *BoardTile) { x.Card = &PageCard{} }), "invalid tile"},
		{"a tile without a width", tile(func(x *BoardTile) { x.Wide = 0 }), "invalid tile"},
		{"a tile that is too wide", tile(func(x *BoardTile) { x.Wide = 5 }), "invalid tile"},
		{"a tile with a broken address", tile(func(x *BoardTile) { x.Query += "&%zz" }), "a tile about nothing"},
		{"a tile about nothing", tile(func(x *BoardTile) { x.Query = "on=gone" }), "a tile about nothing"},
		{"a tile by an unknown field", tile(func(x *BoardTile) { x.Query += "&by=opp_gone" }), "cannot group by"},
		{"a tile with an unknown period", tile(func(x *BoardTile) { x.Period = "some_day" }), "unknown period or chart"},
		{"a tile with a period and no day", tile(func(x *BoardTile) { x.Query = "on=deals&period=thisMonth" }), "unknown period or chart"},
		{"a tile with an unknown chart", tile(func(x *BoardTile) { x.Chart = "cake" }), "unknown period or chart"},
		{"a tile without a period", tile(func(x *BoardTile) { x.Query, x.Chart = "on=deals", "" }), ""},
	})
}

func TestPlansThatAreWrong(t *testing.T) {
	app := func() *Engine {
		return byHand(Config{Lines: map[string]Lines{"parts": {Parent: "jobs"}}, Plans: map[string]Plan{"jobs": {Start: "job_start", End: "job_end", After: "job_job_fk", Done: "done", Group: "job_prj_fk", Due: "prj_due", Counted: "going", Marks: &PlanMarks{Resource: "marks", Link: "mrk_job_fk", Date: "mrk_day", Done: "done"}}},
			Views: map[string]map[string][]Condition{"jobs": {"done": {}}, "projects": {"going": {}}, "marks": {"done": {}}}},
			rough("projects", "prj", "name", "due:date"), rough("jobs", "job", "start:date", "end:date", "job_fk>jobs?", "prj_fk>projects", "name"), rough("parts", "prt", "start:date", "end:date"), rough("marks", "mrk", "job_fk>jobs", "day:date"))
	}
	of := func(change func(p *Plan)) func(a *Engine) {
		return func(a *Engine) {
			p := a.config.Plans["jobs"]
			change(&p)
			a.config.Plans["jobs"] = p
		}
	}
	refusesEach(t, app, (*Engine).checkPlans, []spoiled{
		{"a plan of nothing", func(a *Engine) { a.config.Plans["gone"] = Plan{} }, "invalid plan gone"},
		{"a plan of lines", func(a *Engine) { a.config.Plans["parts"] = Plan{Start: "prt_start", End: "prt_end"} }, "invalid plan parts"},
		{"a start in words", of(func(p *Plan) { p.Start = "job_name" }), "a start and an end"},
		{"no end", of(func(p *Plan) { p.End = "" }), "a start and an end"},
		{"an end that is the start", of(func(p *Plan) { p.End = p.Start }), "a start and an end"},
		{"a start that is worked out", on("jobs", "job_start", reckoned), "a start and an end"},
		{"a secret start", on("jobs", "job_start", secret), "a start and an end"},
		{"after a project", of(func(p *Plan) { p.After = "job_prj_fk" }), "to come after"},
		{"always after another", on("jobs", "job_job_fk", mustHave), "to come after"},
		{"an unknown view", of(func(p *Plan) { p.Done = "gone" }), "a view of what is done"},
		{"grouped by itself", of(func(p *Plan) { p.Group = "job_job_fk" }), "a link to group by"},
		{"a day for groups without groups", of(func(p *Plan) { p.Group, p.Counted = "", "" }), "no groups"},
		{"a day in words", of(func(p *Plan) { p.Due = "prj_name" }), "a day of its groups"},
		{"groups that count without groups", of(func(p *Plan) { p.Group, p.Due = "", "" }), "groups that count"},
		{"an unknown view of groups", of(func(p *Plan) { p.Counted = "gone" }), "groups that count"},
		{"no groups at all", of(func(p *Plan) { p.Group, p.Due, p.Counted = "", "", "" }), ""},
		{"marks of nothing", of(func(p *Plan) { p.Marks.Resource = "gone" }), "invalid marks"},
		{"marks on another list", on("marks", "mrk_job_fk", func(f *Field) { f.Ref = "projects" }), "invalid marks"},
		{"marks without a day", of(func(p *Plan) { p.Marks.Date = "mrk_job_fk" }), "invalid marks"},
		{"marks with an unknown view", of(func(p *Plan) { p.Marks.Done = "gone" }), "invalid marks"},
	})
}

func TestDrawnListsAreChecked(t *testing.T) {
	dir := t.TempDir()
	app := func() *Engine {
		a := byHand(Config{Drawn: []string{"firms", "deals"}, Singles: []string{"settings"}, Lines: map[string]Lines{"deal_lines": {Parent: "deals"}},
			SaveRules: &SaveRules{Resource: "save_rules"}}, rough("firms", "frm", "name"), rough("deals", "opp", "name"), rough("deal_lines", "oli", "name"), rough("settings", "set", "name"), rough("save_rules", "svr", "say"), rough("help", "hlp", "name"))
		a.opt.Dir = dir
		return a
	}
	draws := func(route string) func(a *Engine) {
		return func(a *Engine) { a.config.Drawn = append(a.config.Drawn, route) }
	}
	list := []spoiled{
		{"a list that is not there", draws("gone"), "pages for gone"},
		{"a list that people made", func(a *Engine) { a.resource("firms").Own = &OwnList{} }, "pages for firms"},
		{"lines", draws("deal_lines"), "pages for deal_lines"},
		{"a list with the name of a page", draws("help"), "pages for help"},
		{"a list of the framework", draws("save_rules"), "pages for save_rules"},
		{"a list with one record", draws("settings"), "pages for settings"},
		{"a list twice", draws("firms"), "pages for firms"},
	}
	refusesEach(t, app, (*Engine).checkDrawn, list)
	for _, file := range []string{"deals.html", "deals/index.html", "deals/[id].html"} {
		at := filepath.Join(dir, "pages", file)
		if e := os.MkdirAll(filepath.Dir(at), 0o700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(at, nil, 0o600); e != nil {
			t.Fatal(e)
		}
		if e := app().checkDrawn(); e == nil || !strings.Contains(e.Error(), "pages/"+file) {
			t.Error(file, e)
		}
		os.Remove(at)
	}
}

func TestForecastsAreChecked(t *testing.T) {
	app := func() *Engine {
		c := Config{IdentityResource: "users", Circles: map[string]Circle{"teams": {}}, Views: map[string]map[string][]Condition{"deals": {"open": {}, "won": {}}}, Forecasts: map[string]Forecast{"sales": {
			Label: "Sales", Resource: "deals", Value: "opp_worth", Open: "open", Won: "won", Due: "opp_due", On: "opp_won", Weight: "opp_state", Judgment: "opp_call", Sure: []string{"Sure"}, Likely: []string{"Likely"}, Apart: []string{"Out"},
			Subjects: []Aimed{{Subject: Subject{Name: "person", Label: "Person"}, Path: "opp_usr_fk", Goal: "gol_usr_fk"}, {Subject: Subject{Name: "team", Label: "Team"}, Path: "opp_usr_fk", Circle: "teams", Goal: "gol_tea_fk"}},
			Goals:    &Goals{Resource: "goals", Period: "gol_period", Amount: "gol_amount", Call: "gol_call"}}}}
		a := byHand(c, rough("users", "usr", "name"), rough("teams", "tea", "name"),
			rough("deals", "opp", "name", "worth:number", "due:date", "won?", "state=New,Ready", "call=Sure,Likely,Out", "usr_fk>users", "done:boolean"),
			rough("goals", "gol", "period", "amount:number", "call:number?", "usr_fk>users?", "tea_fk>teams?", "note?"))
		a.resource("deals").field("opp_state").Probabilities = []int{10, 90}
		return a
	}
	of := func(change func(d *Forecast)) func(a *Engine) {
		return func(a *Engine) {
			d := a.config.Forecasts["sales"]
			change(&d)
			a.config.Forecasts["sales"] = d
		}
	}
	refusesEach(t, app, (*Engine).checkForecasts, []spoiled{
		{"no label", of(func(d *Forecast) { d.Label = "" }), "a name of its own"},
		{"no records", of(func(d *Forecast) { d.Resource = "gone" }), "a name of its own"},
		{"no subjects", of(func(d *Forecast) { d.Subjects = nil }), "a name of its own"},
		{"the name of an analysis", func(a *Engine) { a.config.Analyses = map[string]Analysis{"sales": {}} }, "a name of its own"},
		{"the name of an outlook", func(a *Engine) { a.config.Outlooks = map[string]Outlook{"sales": {}} }, "a name of its own"},
		{"no view of what is open", of(func(d *Forecast) { d.Open = "gone" }), "needs a view"},
		{"no view of what is won", of(func(d *Forecast) { d.Won = "gone" }), "needs a view"},
		{"a value in words", of(func(d *Forecast) { d.Value = "opp_name" }), "not opp_name"},
		{"a secret value", on("deals", "opp_worth", secret), "not opp_worth"},
		{"values in many currencies", on("deals", "opp_worth", func(f *Field) { f.CurrencyField = "opp_name" }), "not opp_worth"},
		{"a day in words", of(func(d *Forecast) { d.Due = "opp_name" }), "not opp_name"},
		{"won on a yes or no", of(func(d *Forecast) { d.On = "opp_done" }), "not opp_done"},
		{"no probabilities", of(func(d *Forecast) { d.Weight = "opp_call" }), "probabilities in opp_call"},
		{"a judgment without choices", of(func(d *Forecast) { d.Judgment = "opp_name" }), "not opp_name"},
		{"an unknown judgment", of(func(d *Forecast) { d.Sure = []string{"Certain"} }), "as Certain"},
		{"a judgment that says two things", of(func(d *Forecast) { d.Likely = []string{"Sure"} }), "as Sure"},
		{"words without a judgment", of(func(d *Forecast) { d.Judgment = "" }), "as Sure"},
		{"no judgment", of(func(d *Forecast) { d.Judgment, d.Sure, d.Likely, d.Apart = "", nil, nil, nil }), ""},
		{"no list of goals", of(func(d *Forecast) { d.Goals.Resource = "gone" }), "goals with an amount"},
		{"goals in words", of(func(d *Forecast) { d.Goals.Amount = "gol_note" }), "goals with an amount"},
		{"an expectation in words", of(func(d *Forecast) { d.Goals.Call = "gol_note" }), "goals with an amount"},
		{"no expectation", of(func(d *Forecast) { d.Goals.Call = "" }), ""},
		{"goals without a period", of(func(d *Forecast) { d.Goals.Period = "gol_gone" }), "not gol_gone"},
		{"a period that is a number", of(func(d *Forecast) { d.Goals.Period = "gol_amount" }), "not gol_amount"},
		{"a secret period", on("goals", "gol_period", secret), "not gol_period"},
		{"a subject without a label", of(func(d *Forecast) { d.Subjects[0].Label = "" }), "every subject"},
		{"a subject twice", of(func(d *Forecast) { d.Subjects[1].Name = "person" }), "every subject"},
		{"a subject by an amount", of(func(d *Forecast) { d.Subjects[0].Path = "opp_worth" }), "by opp_worth"},
		{"an unknown circle", of(func(d *Forecast) { d.Subjects[1].Circle = "gone" }), "the team of in team"},
		{"no goals for a subject", of(func(d *Forecast) { d.Goals = nil }), "no goals for person"},
		{"the goal of somebody else", of(func(d *Forecast) { d.Subjects[0].Goal = "gol_tea_fk" }), "in gol_tea_fk"},
		{"a goal that is always for one", on("goals", "gol_usr_fk", mustHave), "in gol_usr_fk"},
	})
}

func TestSaveRulesAreChecked(t *testing.T) {
	app := func() *Engine {
		return byHand(Config{IdentityResource: "users", Lines: map[string]Lines{"deal_lines": {Parent: "deals"}}, DailyRates: &DailyRates{Resource: "rates", Settings: DailyRateSettings{Resource: "feed"}},
			SaveRules: &SaveRules{Resource: "save_rules", Say: "svr_say", On: "svr_on", Rule: "svr_rule", Person: "svr_usr_fk", Resources: []string{"deals"}}},
			rough("users", "usr", "name"), rough("deals", "opp", "name"), rough("deal_lines", "oli", "name"), rough("rates", "rte", "name"), rough("feed", "fed", "on:boolean"), rough("save_rules", "svr", "say", "on:boolean", "rule", "usr_fk>users?"))
	}
	about := func(route string) func(a *Engine) {
		return func(a *Engine) { a.config.SaveRules.Resources = []string{"deals", route} }
	}
	refusesEach(t, app, (*Engine).checkSaveRules, []spoiled{
		{"none at all", func(a *Engine) { a.config.SaveRules = nil }, ""},
		{"no people", func(a *Engine) { a.config.IdentityResource = "" }, "need people"},
		{"a sentence that is not there", func(a *Engine) { a.config.SaveRules.Say = "svr_gone" }, `"svr_gone"`},
		{"rules in a list", func(a *Engine) { a.config.Policies = map[string]Policy{"sales": {Shared: []string{"save_rules"}}} }, "sales"},
		{"records that are not there", about("gone"), "cannot be about gone"},
		{"lines", about("deal_lines"), "cannot be about deal_lines"},
		{"records of the framework", about("feed"), "cannot be about feed"},
	})
}

func TestSupportIsChecked(t *testing.T) {
	app := func() *Engine {
		return byHand(Config{Policies: map[string]Policy{"admin": {Pages: []string{"/"}, Shared: []string{"deals"}}, "sales": {Pages: []string{"/deals"}, Shared: []string{"deals"}}, "robot": {Shared: []string{"deals"}}, "guest": {Pages: []string{"/"}}},
			Support: &Support{Page: "visits", Roles: []string{"sales"}, Without: []string{"firms"}, Shown: []string{"deals.name", "*.unit"}, Masked: []string{"firms.born"}}},
			rough("deals", "opp", "name", "unit"), rough("firms", "frm", "name", "born:date"))
	}
	of := func(change func(c *Support)) func(a *Engine) {
		return func(a *Engine) { change(a.config.Support) }
	}
	refusesEach(t, app, (*Engine).checkSupport, []spoiled{
		{"none at all", func(a *Engine) { a.config.Support = nil }, ""},
		{"no page", of(func(c *Support) { c.Page = "" }), "a page of its own"},
		{"a page that is taken", of(func(c *Support) { c.Page = "help" }), "a page of its own"},
		{"nobody else", func(a *Engine) { a.config.Policies = nil }, "a page of its own"},
		{"an unknown role", of(func(c *Support) { c.Roles = []string{"gone"} }), "pages of gone"},
		{"an administrator", of(func(c *Support) { c.Roles = []string{"admin"} }), "pages of admin"},
		{"a role without pages", of(func(c *Support) { c.Roles = []string{"robot"} }), "pages of robot"},
		{"a role without records", of(func(c *Support) { c.Roles = []string{"guest"} }), "pages of guest"},
		{"without an unknown list", of(func(c *Support) { c.Without = []string{"gone"} }), "without gone"},
		{"a text of another list", of(func(c *Support) { c.Shown = []string{"firms.unit"} }), "names firms.unit"},
		{"a text of no list", of(func(c *Support) { c.Shown = []string{"unit"} }), "names unit"},
		{"a text that no list has", of(func(c *Support) { c.Shown = []string{"*.gone"} }), "names *.gone"},
		{"something else to hide", of(func(c *Support) { c.Masked = []string{"deals.born"} }), "names deals.born"},
	})
}

func TestWordsToFillInAreChecked(t *testing.T) {
	a := byHand(Config{Tied: map[string]string{"contracts": "ctr_about"}}, rough("firms", "frm", "name", "born:date?", "usr_fk>users?"), rough("users", "usr", "name", "code?"), rough("contracts", "ctr", "name"), rough("notes", "nte", "name"))
	a.resource("users").field("usr_code").Private = true
	for _, x := range []struct {
		route, copy, word, path, want string
	}{
		{"contracts", "ctr_from", "Customer", "firms.frm_name", ""},
		{"contracts", "ctr_from", "Customer", "firms", ""},
		{"contracts", "ctr_from", "Seller", "firms.frm_usr_fk.usr_name", ""},
		{"contracts", "ctr_from", "About", "@about", ""},
		{"notes", "nte_from", "Today", "@today", ""},
		{"notes", "nte_from", "Writer", "@me", ""},
		{"contracts", "", "Customer", "firms.frm_name", "which needs Copy"},
		{"contracts", "ctr_from", "7 days", "@today", `invalid word "7 days"`},
		{"contracts", "ctr_from", "", "@today", `invalid word ""`},
		{"contracts", "ctr_from", "Customer", "gone.frm_name", "from gone.frm_name"},
		{"contracts", "ctr_from", "Customer", "firms.frm_gone", "from firms.frm_gone"},
		{"contracts", "ctr_from", "Code", "firms.frm_usr_fk.usr_code", "from firms.frm_usr_fk.usr_code"},
		{"notes", "nte_from", "Customer", "firms.frm_name", "from firms.frm_name"},
		{"notes", "nte_from", "About", "@about", "from @about"},
	} {
		e := a.checkFill(x.route, WrittenFields{Copy: x.copy, Fill: map[string][]string{x.word: {x.path}}})
		if x.want == "" && e != nil || x.want != "" && (e == nil || !strings.Contains(e.Error(), x.want)) {
			t.Errorf("%+v: %v", x, e)
		}
	}
	if e := a.checkFill("notes", WrittenFields{}); e != nil {
		t.Error("a text without words: ", e)
	}
}

func TestTrailsAreChecked(t *testing.T) {
	app := func() *Engine {
		c := Traces{}
		c.Numbers.Resource, c.Moves.Resource = "lots", "moves"
		return byHand(Config{Traces: map[string]Traces{"lots": c}, Lines: map[string]Lines{"letters": {Parent: "recalls"}}}, rough("lots", "lot", "name", "lot_fk>lots?"), rough("sales", "sal", "name", "lot_fk>lots?", "firm_fk>firms?"), rough("moves", "mov", "sal_fk>sales?", "lot_fk>lots?"), rough("recalls", "rcl", "name", "deep:boolean"), rough("letters", "let", "name"))
	}
	for _, x := range []struct {
		what, from, link string
		rule             LineRule
		spoil            func(a *Engine)
		want             bool
	}{
		{"from a number", "lots", "lot_lot_fk", LineRule{Into: "letters", Trail: &Trail{Of: "lots"}}, nil, true},
		{"from the number itself", "lots", "lot_id", LineRule{Each: "lots", Into: "letters", Trail: &Trail{Of: "lots"}}, nil, true},
		{"from the number of something else", "lots", "lot_id", LineRule{Each: "sales", Into: "letters", Trail: &Trail{Of: "lots"}}, nil, false},
		{"from a sale", "sales", "sal_lot_fk", LineRule{Into: "letters", Trail: &Trail{Of: "lots", By: "mov_sal_fk"}}, nil, true},
		{"from a sale without a move", "sales", "sal_lot_fk", LineRule{Into: "letters", Trail: &Trail{Of: "lots"}}, nil, false},
		{"by a move of something else", "sales", "sal_lot_fk", LineRule{Into: "letters", Trail: &Trail{Of: "lots", By: "mov_lot_fk"}}, nil, false},
		{"by a move that is not there", "sales", "sal_lot_fk", LineRule{Into: "letters", Trail: &Trail{Of: "lots", By: "mov_gone"}}, nil, false},
		{"by a secret move", "sales", "sal_lot_fk", LineRule{Into: "letters", Trail: &Trail{Of: "lots", By: "mov_sal_fk"}}, on("moves", "mov_sal_fk", secret), false},
		{"of nothing", "lots", "lot_lot_fk", LineRule{Into: "letters", Trail: &Trail{Of: "gone"}}, nil, false},
		{"with a match as well", "lots", "lot_lot_fk", LineRule{Into: "letters", Match: Row{"a": "b"}, Trail: &Trail{Of: "lots"}}, nil, false},
		{"without a link", "lots", "lot_gone", LineRule{Into: "letters", Trail: &Trail{Of: "lots"}}, nil, false},
		{"with a link to a firm", "sales", "sal_firm_fk", LineRule{Into: "letters", Trail: &Trail{Of: "lots", By: "mov_sal_fk"}}, nil, false},
		{"with a secret link", "lots", "lot_lot_fk", LineRule{Into: "letters", Trail: &Trail{Of: "lots"}}, on("lots", "lot_lot_fk", secret), false},
		{"as deep as a choice says", "lots", "lot_lot_fk", LineRule{Into: "letters", Trail: &Trail{Of: "lots", Deep: "rcl_deep"}}, nil, true},
		{"as deep as a text says", "lots", "lot_lot_fk", LineRule{Into: "letters", Trail: &Trail{Of: "lots", Deep: "rcl_name"}}, nil, false},
		{"as deep as nothing says", "lots", "lot_lot_fk", LineRule{Into: "letters", Trail: &Trail{Of: "lots", Deep: "rcl_gone"}}, nil, false},
		{"as deep as a secret says", "lots", "lot_lot_fk", LineRule{Into: "letters", Trail: &Trail{Of: "lots", Deep: "rcl_deep"}}, on("recalls", "rcl_deep", secret), false},
	} {
		a := app()
		if x.spoil != nil {
			x.spoil(a)
		}
		r := a.resource(x.from)
		if a.checkTrail(r, x.rule, r.field(x.link)) != x.want {
			t.Errorf("a trail %s: %v is wrong", x.what, !x.want)
		}
	}
}

// Every part of a definition is looked at before the application opens, so that
// a mistake in it is found at the start and not by the person who needs it.
func TestEveryPartIsCheckedAtTheStart(t *testing.T) {
	const model = `[{"route":"users","table":"user_usr","fields":[{"name":"usr_id","label":"ID","type":"integer","description":"A field."},{"name":"usr_version","label":"Version","type":"integer","description":"A field."},{"name":"usr_name","label":"Name","type":"string","description":"A field."MORE}]}]`
	opens := func(config, more string) error {
		dir := t.TempDir()
		for name, text := range map[string]string{"app.json": config, "registry.json": strings.Replace(model, "MORE", more, 1), "seed.json": "{}"} {
			if e := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); e != nil {
				t.Fatal(e)
			}
		}
		a, e := Open(Options{Dir: dir, CheckOnly: true})
		if e == nil {
			a.Close()
		}
		return e
	}
	if e := opens(`{"Name":"Small","IdentityResource":"users"}`, ""); e != nil {
		t.Fatal(e)
	}
	for _, x := range [][3]string{
		{`{"Calls":{}}`, "", "calls"},
		{`{"Records":{"gone":[]}}`, "", "Records names unknown resource gone"},
		{`{"Zone":{"Resource":"gone"}}`, "", "the time zone needs a list"},
		{`{"Tied":{"gone":"gon_about"}}`, "", "gone"},
		{`{"SaveRules":{"Resource":"gone"}}`, "", "rules for saving"},
		{`{"Automations":{"Rules":{"Resource":"gone"}}}`, "", "automations"},
		{`{"Discussions":{"Messages":{"Resource":"gone"}}}`, "", "discussions"},
		{`{"Canvas":{}}`, "", "canvas"},
		{`{"DailyRates":{}}`, "", "DailyRates"},
		{`{"OwnPages":{"Resource":"gone"}}`, "", "pages"},
		{`{"OwnReports":{"Resource":"gone"}}`, "", "own reports"},
		{`{"Drawn":["gone"]}`, "", "draw pages for gone"},
		{`{"SavedViews":{"Resource":"gone"}}`, "", "view"},
		{`{"SignUp":{}}`, "", "sign"},
		{`{"Support":{}}`, "", "support needs"},
		{`{"Lines":{"gone":{"Parent":"users"}}}`, "", "invalid lines gone"},
		{`{"Plans":{"gone":{}}}`, "", "invalid plan gone"},
		{`{"Forecasts":{"sales":{}}}`, "", "forecast sales"},
		{`{"Offline":{"gone":{}}}`, "", "gone"},
		{`{"TimeZone":"Nowhere/Land"}`, "", "time zone"},
		{`{}`, `,"pattern":"(a"`, "missing closing )"},
		{`{}`, `,"privacy":{"class":"strange"}`, "privacy policy for usr_name"},
		{`{}`, `,"many":"gone"`, "several records usr_name"},
	} {
		config := strings.Replace(x[0], "{", `{"Name":"Small","IdentityResource":"users",`, 1)
		config = strings.Replace(config, ",}", "}", 1)
		if e := opens(config, x[1]); e == nil || strings.Contains(e.Error(), "unknown field") || !strings.Contains(strings.ToLower(e.Error()), strings.ToLower(x[2])) {
			t.Errorf("%s %s: %v", x[0], x[1], e)
		}
	}
}
