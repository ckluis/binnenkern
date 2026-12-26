package binnenkern_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// undoing is a small app with goods, notes that brought goods back, and
// filings that collect loose notes of a period.
func undoing(t *testing.T, change ...string) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(strings.TrimSuffix(name, "_fk"), "_", " "), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		fields = append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...)
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(fields, ","))
	}
	const zero, usd, optional = `,"default":0,"minimum":0`, `,"default":0,"minimum":0,"unit":"USD"`, `,"optional":true`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("goods", "good_goo", "goo", field("goo_name", "string", ""),
			field("goo_onhand", "number", `,"minimum":0,"formula":"sum(mov_in) - sum(mov_out)"`),
			field("goo_worth", "number", `,"minimum":0,"unit":"USD","formula":"sum(mov_added) - sum(mov_used)"`),
			field("goo_held", "number", `,"minimum":0,"formula":"sum(not_held, held)"`),
			field("goo_spare", "number", `,"minimum":0,"formula":"goo_onhand - goo_held","finally":true,"refusal":"These goods are held."`)),
		table("filings", "filing_fil", "fil", field("fil_name", "string", ""), field("fil_state", "string", `,"enum":["Draft","Filed"],"default":"Draft"`), field("fil_until", "date", ""), field("fil_again", "date", optional), field("fil_sum", "number", `,"formula":"sum(not_cost)"`)),
		table("notes", "note_not", "not", field("not_name", "string", ""), field("not_state", "string", `,"enum":["Out","Back"],"default":"Out"`), field("not_goo_fk", "integer", ""), field("not_units", "number", zero), field("not_cost", "number", usd), field("not_held", "number", zero), field("not_date", "date", ""), field("not_back", "date", optional), field("not_fil_fk", "integer", optional)),
		table("moves", "move_mov", "mov", field("mov_goo_fk", "integer", ""), field("mov_date", "date", `,"default":"$today"`), field("mov_in", "number", zero), field("mov_out", "number", zero), field("mov_added", "number", usd), field("mov_used", "number", usd)),
	}, ",") + "]"
	app := `{"name":"Undoing","home":"/goods","IdentityResource":"users","DefaultUser":1,"AccountingCurrency":"USD",
	"Views":{"notes":{"held":[{"Field":"not_state","Op":"eq","Values":["Back"]}],"out":[{"Field":"not_state","Op":"eq","Values":["Out"]}]},
		"filings":{"again":[{"Field":"fil_state","Op":"eq","Values":["Draft"]},{"Field":"fil_again","Op":"present"}]}},
	"Actions":{
		"back":{"Description":"The goods are back, and held.","Resource":"notes","Scope":"out","Set":{"not_state":"Back","not_back":"$latest(not_date)"}},
		"leave":{"Description":"The goods leave at their cost.","Resource":"notes","Refusals":{"not_state":"It never went out."},"Scope":"out"},
		"file":{"Description":"File it.","Resource":"filings","Require":{"fil_state":"Draft"},"Set":{"fil_state":"Filed","fil_again":null},"Attach":{"Each":"notes","Link":"not_fil_fk","All":true,"Date":"not_date","Until":"$fil_until","Earlier":"again"}},
		"open":{"Description":"Open it again.","Resource":"filings","Require":{"fil_state":"Filed"},"Set":{"fil_state":"Draft","fil_again":"$today"},"Attach":{"Each":"notes","Link":"not_fil_fk","Detach":true}}},
	"Workflows":{
		"backs":{"Resource":"notes","On":"back","Steps":[{"Create":{"Create":"moves","If":"$not_units","Values":{"mov_goo_fk":"$not_goo_fk","mov_in":"$not_units","mov_added":"$not_cost","mov_date":"$latest(not_date)"}}}]},
		"leaves":{"Resource":"notes","On":"leave","Steps":[{"Create":{"Create":"moves","Values":{"mov_goo_fk":"$not_goo_fk","mov_out":"$not_units","mov_used":"= min(not_cost, ratio(not_goo_fk.goo_worth * not_units, not_goo_fk.goo_onhand))"}}}]}},
	"Policies":{"clerk":{"Shared":["users","goods","notes","moves","filings"],"Actions":["back","leave","file","open"]}}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	dir := t.TempDir()
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": `{"users":[{"id":1,"version":1,"name":"Ada"}],"goods":[{"id":1,"version":1,"name":"Lamp"}],"moves":[{"id":1,"version":1,"goo_fk":1,"date":"2026-01-01","in":3,"added":10}]}`} {
		if e := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

func TestUndoingIsChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"mov_date":"$latest(not_date)"`, `"mov_date":"$latest(not_name)"`, "backs"},
		{`"mov_date":"$latest(not_date)"`, `"mov_date":"$latest(not_date"`, "backs"},
		{`"not_back":"$latest(not_date)"`, `"not_back":"$latest(not_units)"`, "invalid action value not_back"},
		{`= min(not_cost, `, `= min(not_name, `, "leaves"},
		{`= min(not_cost, `, `= min(5 +, `, "leaves"},
		{`= min(not_cost, `, `= min(sum(not_cost), `, "leaves"},
		{`"mov_goo_fk":"$not_goo_fk","mov_out"`, `"mov_goo_fk":"= not_goo_fk","mov_out"`, "leaves"},
		{`"Earlier":"again"`, `"Earlier":"gone"`, "invalid records attached by action file"},
		{`"Detach":true`, `"Detach":true,"Earlier":"again"`, "invalid records attached by action open"},
		{`"mov_used","label":"mov used","type":"number","description":"A field."`, `"mov_used","label":"mov used","type":"number","description":"A field.","finally":true`, "no calculated limit"},
	} {
		a, e := bk.Open(bk.Options{Dir: undoing(t, x[0], x[1]), CheckOnly: true})
		if e == nil {
			a.Close()
		}
		if e == nil || !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// Set BK_DUES_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestUndoing(t *testing.T) {
	o := bk.Options{Dir: undoing(t), DatabaseURL: os.Getenv("BK_DUES_TEST_DATABASE")}
	if o.DatabaseURL != "" {
		o.InitDatabase = true
		x, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
		o.InitDatabase = false
	}
	o.Identities = []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}
	a := open(t, o)
	a.token = "admin"
	day := func(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format(time.DateOnly) }
	n := 0
	note := func(units, cost, held float64, on string) int {
		t.Helper()
		n++
		a.do("POST", "/api/notes", fmt.Sprintf(`{"not_name":"Note","not_goo_fk":1,"not_units":%v,"not_cost":%v,"not_held":%v,"not_date":%q}`, units, cost, held, on), 200)
		return n
	}
	act := func(name string, id, version, status int) string {
		t.Helper()
		return a.do("POST", "/api/actions/"+name, fmt.Sprintf(`{"id":%d,"version":%d}`, id, version), status)
	}

	// Three units are here. Five come back and are held: on the way there more
	// is held than there is, and at the end there is not.
	act("back", note(5, 6, 5, day(-3)), 1, 200)
	has(t, a.get("/api/goods/1"), `"goo_onhand":8`, `"goo_held":5`, `"goo_spare":3`)
	has(t, a.get("/api/notes/1"), `"not_back":"`+day(0)+`"`)
	has(t, act("back", note(1, 0, 9, day(-3)), 1, 422), "These goods are held.")
	has(t, a.get("/api/goods/1"), `"goo_onhand":8`, `"goo_held":5`)

	// What comes back before it left does so on the day it left.
	act("back", note(1, 2, 0, day(9)), 1, 200)
	has(t, a.get("/api/notes/3"), `"not_back":"`+day(9)+`"`)
	has(t, a.get("/api/moves/3"), `"mov_date":"`+day(9)+`"`)

	// Nine units are worth 18.00. The value is worked out as each one leaves.
	act("leave", note(2, 3, 0, day(0)), 1, 200)
	has(t, a.get("/api/moves/4"), `"mov_used":3`)
	act("leave", note(1, 100, 0, day(0)), 1, 200)
	has(t, a.get("/api/moves/5"), `"mov_used":2.14`)
	has(t, a.get("/api/goods/1"), `"goo_onhand":6`, `"goo_worth":12.86`)

	// A filing that was opened again takes its own notes before a later one.
	for i, until := range []int{-2, 0, -4} {
		a.do("POST", "/api/filings", fmt.Sprintf(`{"fil_name":"Filing %d","fil_until":%q}`, i+1, day(until)), 200)
	}
	act("file", 1, 1, 200)
	act("file", 2, 1, 200)
	has(t, a.get("/api/filings/1"), `"fil_sum":6`)
	act("open", 2, 2, 200)
	act("file", 2, 3, 200)
	act("open", 1, 2, 200)
	act("open", 2, 4, 200)
	has(t, act("file", 2, 5, 409), "FIL-1 comes first")
	act("file", 3, 1, 200)
	act("file", 1, 3, 200)
	act("file", 2, 5, 200)
	has(t, a.get("/api/filings/1"), `"fil_sum":6`)
	has(t, a.get("/api/filings/2"), `"fil_sum":103`)
}
