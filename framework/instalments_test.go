package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// notes is an application with documents that are paid in parts.
func notes(t testing.TB, change func(model, app string) (string, string)) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(strings.TrimSuffix(name[4:], "_fk"), "_", " "), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		fields = append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...)
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(fields, ","))
	}
	usd := `,"unit":"USD","minimum":0`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("plans", "plan_pln", "pln", field("pln_name", "string", ""), field("pln_share", "number", `,"formula":"sum(stp_share)","minimum":100,"maximum":100`)),
		table("plan_steps", "plan_step_stp", "stp", field("stp_pln_fk", "integer", ""), field("stp_position", "integer", ""), field("stp_share", "number", ""), field("stp_days", "integer", `,"default":0`), field("stp_end", "boolean", `,"default":false`)),
		table("rates", "rate_rat", "rat", field("rat_name", "string", ""), field("rat_percent", "number", `,"default":0`)),
		table("parties", "party_par", "par", field("par_name", "string", ""), field("par_pln_usual_fk", "integer", `,"optional":true`), field("par_rat_own_fk", "integer", `,"optional":true`)),
		table("boxes", "box_box", "box", field("box_name", "string", "")),
		table("notes", "note_not", "not", field("not_name", "string", ""), field("not_par_fk", "integer", ""), field("not_code", "string", `,"optional":true,"within":["not_par_fk"]`),
			field("not_status", "string", `,"enum":["Draft","Open","Paid"],"default":"Draft"`), field("not_date", "date", ""), field("not_due", "date", `,"default":"$today"`),
			field("not_pln_fk", "integer", `,"optional":true,"from":"not_par_fk.par_pln_usual_fk"`),
			field("not_rat_fk", "integer", `,"from":"not_par_fk.par_rat_own_fk","default":1,"infer":{"match":{"rat_percent":"not_percent"},"add":{"rat_name":"Rate {rat_percent}"}}`),
			field("not_percent", "number", `,"derived":true,"default":0,"from":"not_rat_fk.rat_percent"`),
			field("not_amount", "number", usd), field("not_paid", "number", usd+`,"formula":"sum(pay_amount)"`), field("not_balance", "number", usd+`,"formula":"not_amount - not_paid"`),
			field("not_next", "number", usd+`,"optional":true`)),
		table("note_parts", "note_part_npt", "npt", field("npt_not_fk", "integer", ""), field("npt_position", "integer", ""), field("npt_of", "integer", ""), field("npt_amount", "number", usd), field("npt_open", "number", usd), field("npt_due", "date", "")),
		table("pays", "pay_pay", "pay", field("pay_not_fk", "integer", ""), field("pay_amount", "number", usd), field("pay_date", "date", ""), field("pay_box_fk", "integer", `,"optional":true`), field("pay_ret_filed_fk", "integer", `,"optional":true`)),
		table("returns", "return_ret", "ret", field("ret_name", "string", ""), field("ret_until", "date", ""), field("ret_status", "string", `,"enum":["Draft","Filed"],"default":"Draft"`)),
	}, ",") + "]"
	app := `{"name":"Notes","home":"/notes","IdentityResource":"users","DefaultUser":1,
	"Views":{"notes":{"open":[{"Field":"not_status","Op":"eq","Values":["Open"]}]},"pays":{"loose":[{"Field":"pay_ret_filed_fk","Op":"missing"}]}},
	"Lines":{"plan_steps":{"Parent":"plans","Link":"stp_pln_fk","Position":"stp_position","Minimum":1}},
	"Instalments":{"note_parts":{"Link":"npt_not_fk","Position":"npt_position","Of":"npt_of","Amount":"npt_amount","Open":"npt_open","Due":"npt_due",
		"Document":{"Amount":"not_amount","Open":"not_balance","Date":"not_date","Due":"not_due","Next":"not_next","Scope":"open"},
		"Plan":{"Link":"not_pln_fk","Steps":"plan_steps","Share":"stp_share","Days":"stp_days","MonthEnd":"stp_end"}}},
	"Lifecycles":{"not_status":{"Resource":"notes","Allowed":{"":["Draft"],"Draft":["Open"]},"Via":{"Open":"send"},"ActionOnly":true,"Editable":["Draft","Open"]},
		"ret_status":{"Resource":"returns","Allowed":{"":["Draft"],"Draft":["Filed"]},"Via":{"Filed":"file"},"ActionOnly":true}},
	"Actions":{
		"send":{"Description":"Send a note.","Resource":"notes","Require":{"not_status":"Draft"},"Set":{"not_status":"Open"}},
		"receive":{"Description":"Record a payment.","Resource":"notes","Scope":"open","Inputs":["pay_amount","pay_date","pay_box_fk"],"Optional":["pay_box_fk"],"Choices":{"pay_box_fk":{"First":true}},"Suggest":{"pay_amount":"$not_next"},"Creates":{"Create":"pays","Values":{"pay_not_fk":"$not_id"}}},
		"file":{"Description":"Take in every payment up to a day.","Resource":"returns","Require":{"ret_status":"Draft"},"Set":{"ret_status":"Filed"},"Attach":{"Each":"pays","Link":"pay_ret_filed_fk","Scope":"loose","All":true,"Date":"pay_date","Until":"$ret_until"}}}}`
	seed := `{"users":[{"id":1,"version":1,"name":"Ada"}],"rates":[{"id":1,"version":1,"name":"None","percent":0}],
	"plans":[{"id":1,"version":1,"name":"Thirds"}],"plan_steps":[{"id":1,"version":1,"pln_fk":1,"position":1,"share":33.33,"days":0,"end":false},{"id":2,"version":1,"pln_fk":1,"position":2,"share":33.33,"days":30,"end":true},{"id":3,"version":1,"pln_fk":1,"position":3,"share":33.34,"days":60,"end":false}],
	"parties":[{"id":1,"version":1,"name":"Harbor","pln_usual_fk":1},{"id":2,"version":1,"name":"Orbit"}],"boxes":[{"id":1,"version":1,"name":"Till"},{"id":2,"version":1,"name":"Safe"}],
	"notes":[{"id":1,"version":1,"name":"Old","par_fk":2,"status":"Open","date":"2026-01-10","due":"2026-02-09","amount":80,"percent":7}],"returns":[{"id":1,"version":1,"name":"March","until":"2026-03-31","status":"Draft"}]}`
	if change != nil {
		model, app = change(model, app)
	}
	dir := t.TempDir()
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": seed} {
		if e := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

func TestInstalments(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.json")
	o := bk.Options{Dir: notes(t, nil), File: file}
	a := open(t, o)
	parts := func(note int) string {
		t.Helper()
		var rows []map[string]any
		if e := json.Unmarshal([]byte(a.get("/api/note_parts")), &rows); e != nil {
			t.Fatal(e)
		}
		out := []string{}
		for _, x := range rows {
			if x["npt_not_fk"] == float64(note) {
				out = append(out, fmt.Sprint(x["npt_position"], "/", x["npt_of"], " ", x["npt_due"], " ", x["npt_amount"], " ", x["npt_open"]))
			}
		}
		return strings.Join(out, "; ")
	}
	same := func(got, want string) {
		t.Helper()
		if got != want {
			t.Fatalf("got  %s\nwant %s", got, want)
		}
	}
	// Without a plan there is one part, due on the day the document says.
	same(parts(1), "1/1 2026-02-09 80 80")

	// The plan comes with the party. Nothing is open on a draft.
	has(t, a.do("POST", "/api/notes", `{"not_name":"Roof","not_par_fk":1,"not_date":"2026-01-31","not_amount":100}`, 200), `"not_pln_fk":1`, `"not_due":"2026-01-31"`, `"not_next":0`)
	same(parts(2), "1/3 2026-01-31 33.33 0; 2/3 2026-03-31 33.33 0; 3/3 2026-04-01 33.34 0")
	has(t, a.do("POST", "/api/actions/send", `{"id":2,"version":1}`, 200), `"not_next":33.33`)
	has(t, a.do("POST", "/api/actions/receive/preview", `{"id":2,"version":2,"pay_amount":33.33}`, 200), `"not_balance":{"input":"66.67"`)
	has(t, a.do("POST", "/api/actions/receive", `{"id":2,"version":2,"pay_amount":40,"pay_date":"2026-02-01"}`, 200), `"not_due":"2026-03-31"`, `"not_next":26.66`)
	same(parts(2), "1/3 2026-01-31 33.33 0; 2/3 2026-03-31 33.33 26.66; 3/3 2026-04-01 33.34 33.34")

	// A changed amount spreads again, and what was paid still covers the first.
	a.do("PATCH", "/api/notes/2", `{"not_version":3,"not_amount":10}`, 422)
	a.do("PATCH", "/api/notes/2", `{"not_version":3,"not_amount":200}`, 200)
	same(parts(2), "1/3 2026-01-31 66.66 26.66; 2/3 2026-03-31 66.66 66.66; 3/3 2026-04-01 66.68 66.68")
	a.do("PATCH", "/api/notes/2", `{"not_version":4,"not_pln_fk":null,"not_due":"2026-05-01"}`, 200)
	same(parts(2), "1/1 2026-05-01 200 160")

	// Another plan leaves the documents that were made with it alone.
	a.do("PATCH", "/api/notes/1", `{"not_version":1,"not_pln_fk":1}`, 200)
	before := parts(1)
	a.do("PATCH", "/api/plans/1", `{"pln_version":1,"plan_steps":[{"stp_id":1,"stp_share":60},{"stp_id":2,"stp_share":30}]}`, 422)
	a.do("PATCH", "/api/plans/1", `{"pln_version":1,"plan_steps":[{"stp_id":1,"stp_share":70},{"stp_id":2,"stp_share":30}]}`, 200)
	same(parts(1), before)
	a.do("POST", "/api/plans", `{"pln_name":"Short","plan_steps":[{"stp_share":90}]}`, 422)

	// Nobody writes a part.
	a.do("PATCH", "/api/note_parts/1", `{"npt_version":1,"npt_open":0}`, 422)
	a.do("POST", "/api/note_parts", `{"npt_not_fk":1,"npt_position":9,"npt_of":9,"npt_amount":1,"npt_open":1,"npt_due":"2026-01-01"}`, 422)
	a = open(t, o)
	same(parts(1), before)
	same(parts(2), "1/1 2026-05-01 200 160")
}

func TestDefaultsAndGathering(t *testing.T) {
	a := open(t, bk.Options{Dir: notes(t, nil)})
	// A saved percentage found no rate, so it got one of its own.
	has(t, a.get("/api/rates"), `"rat_name":"Rate 7","rat_percent":7`)
	has(t, a.get("/api/notes/1"), `"not_rat_fk":2`, `"not_percent":7`)

	// Rules set a derived value. A caller cannot.
	a.do("POST", "/api/notes", `{"not_name":"A","not_par_fk":2,"not_date":"2026-01-01","not_amount":1,"not_percent":3}`, 422)
	has(t, a.do("POST", "/api/notes", `{"not_name":"A","not_par_fk":2,"not_date":"2026-01-01","not_amount":1,"not_rat_fk":2,"not_code":"X-1"}`, 200), `"not_percent":7`)
	has(t, a.do("PATCH", "/api/notes/2", `{"not_version":1,"not_rat_fk":1}`, 200), `"not_percent":0`)

	// A code is unique for one party, not for all of them.
	has(t, a.do("POST", "/api/notes", `{"not_name":"B","not_par_fk":2,"not_date":"2026-01-01","not_amount":1,"not_code":"X-1"}`, 422), "X-1 is already used by another")
	a.do("POST", "/api/notes", `{"not_name":"B","not_par_fk":1,"not_date":"2026-01-01","not_amount":1,"not_code":"X-1"}`, 200)

	// The input is optional and can still name a record.
	has(t, a.do("POST", "/api/actions/receive", `{"id":1,"version":1,"pay_amount":10,"pay_date":"2026-03-31","pay_box_fk":2}`, 200), `"not_balance":70`)
	a.do("POST", "/api/actions/receive", `{"id":1,"version":2,"pay_amount":10,"pay_date":"2026-04-01"}`, 200)

	// Filing takes every payment up to the day, and leaves later ones.
	a.do("POST", "/api/actions/file", `{"id":1,"version":1,"pays":[2]}`, 422)
	a.do("POST", "/api/actions/file", `{"id":1,"version":1}`, 200)
	has(t, a.get("/api/pays/1"), `"pay_box_fk":2`, `"pay_ret_filed_fk":1`)
	has(t, a.get("/api/pays/2"), `"pay_ret_filed_fk":null`)
}

func TestInstalmentDefinitions(t *testing.T) {
	for name, swap := range map[string][2]string{
		"an unknown amount":        {`"Amount":"npt_amount","Open"`, `"Amount":"npt_none","Open"`},
		"a calculated due date":    {`"Due":"npt_due"`, `"Due":"npt_open"`},
		"an unknown view":          {`"Next":"not_next","Scope":"open"`, `"Next":"not_next","Scope":"none"`},
		"steps of another plan":    {`"Steps":"plan_steps"`, `"Steps":"pays"`},
		"a day without a limit":    {`"Date":"pay_date","Until":"$ret_until"`, `"Date":"pay_date"`},
		"an optional stray input":  {`"Optional":["pay_box_fk"]`, `"Optional":["pay_not_fk"]`},
		"an inference without use": {`"match":{"rat_percent":"not_percent"}`, `"match":{"rat_percent":"not_name"}`},
		"a derived formula":        {`"formula":"sum(pay_amount)"`, `"derived":true,"formula":"sum(pay_amount)"`},
	} {
		dir := notes(t, func(model, app string) (string, string) {
			if !strings.Contains(model+app, swap[0]) {
				t.Fatal("nothing to change for", name)
			}
			return strings.Replace(model, swap[0], swap[1], 1), strings.Replace(app, swap[0], swap[1], 1)
		})
		if x, e := bk.Open(bk.Options{Dir: dir}); e == nil {
			x.Close()
			t.Errorf("%s was accepted", name)
		}
	}
}
