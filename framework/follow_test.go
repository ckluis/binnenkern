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

// Set BK_FOLLOW_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestFollowRules(t *testing.T) {
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A."%s}`, name, name, kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("banks", "bank_bnk", "bnk", field("bnk_name", "string", "")),
		table("books", "book_bok", "bok", field("bok_name", "string", "")),
		table("notes", "note_bkl", "bkl", field("bkl_bnk_fk", "integer", ""), field("bkl_status", "string", `,"enum":["Open","Done"],"default":"Open"`), field("bkl_date", "date", ""), field("bkl_amount", "number", `,"unit":"USD","signed":true`),
			field("bkl_text", "string", `,"limit":90`), field("bkl_bok_fk", "integer", `,"optional":true`), field("bkl_day", "date", `,"optional":true`)),
		table("sales", "sale_sal", "sal", field("sal_name", "string", ""), field("sal_date", "date", ""), field("sal_amount", "number", `,"unit":"USD","signed":true`)),
		table("rules", "rule_rul", "rul", field("rul_name", "string", ""), field("rul_text", "string", ""), field("rul_bnk_fk", "integer", `,"optional":true`), field("rul_way", "string", `,"optional":true,"enum":["Out","In"]`),
			field("rul_least", "number", `,"unit":"USD","optional":true`), field("rul_most", "number", `,"unit":"USD","optional":true`), field("rul_bok_fk", "integer", ""), field("rul_alone", "boolean", `,"default":false`), field("rul_active", "boolean", `,"default":true`)),
	}, ",") + "]"
	app := `{"name":"Bank","home":"/banks","IdentityResource":"users","DefaultUser":1,
	"Views":{"notes":{"open":[{"Field":"bkl_status","Op":"eq","Values":["Open"]}],"done":[{"Field":"bkl_status","Op":"eq","Values":["Done"]}]},"rules":{"active":[{"Field":"rul_active","Op":"eq","Values":["true"]}]}},
	"Presentation":{"notes":{"Title":"bkl_text","State":"bkl_status"}},
	"Lifecycles":{"bkl_status":{"Resource":"notes","Allowed":{"":["Open"],"Open":["Done"],"Done":["Open"]},"Via":{"Done":"book","Open":"undo"},"ActionOnly":true}},
	"Actions":{"book":{"Description":"Book it.","Resource":"notes","Require":{"bkl_status":"Open"},"Inputs":["bkl_bok_fk","bkl_day"],"Suggest":{"bkl_day":"$bkl_date"},"Set":{"bkl_status":"Done"}},
		"undo":{"Description":"Open it again.","Resource":"notes","Require":{"bkl_status":"Done"},"Set":{"bkl_status":"Open"}}},
	"Suggestions":{"bank":{"Resource":"notes","Scope":"open","Amount":"bkl_amount","Date":"bkl_date","Text":["bkl_text"],"Days":7,
		"From":[{"Resource":"sales","Amount":"sal_amount","Date":"sal_date","Names":["sal_name"],"Label":"Sale"}],
		"Rules":{"Resource":"rules","Scope":"active","Contains":"rul_text","Match":{"rul_bnk_fk":"$bkl_bnk_fk"},"Least":"rul_least","Most":"rul_most","Way":"rul_way","Less":"Out","Label":"Rule","Action":"book","Inputs":{"bkl_bok_fk":"$rul_bok_fk"},"Alone":"rul_alone"},
		"Before":{"Scope":"done","Label":"As before","Action":"book","Inputs":{"bkl_bok_fk":"$bkl_bok_fk"}}}},
	"Imports":{"notes":{"Fixed":["bkl_bnk_fk"],"Fields":["bkl_date","bkl_amount","bkl_text"],"Key":["bkl_bnk_fk","bkl_date","bkl_amount","bkl_text"],"Names":{"bkl_text":["Text"],"bkl_amount":["Amount"],"bkl_date":["Date"]}}},
	"Policies":{"clerk":{"Shared":["users","banks","books","notes","sales","rules"],"Create":["notes","rules"],"Edit":["rules"],"Pages":["banks"],"Actions":["book","undo"],"Reports":[]},
		"desk":{"Shared":["users","banks","books","notes","rules"],"Create":["notes"],"Actions":[],"Reports":[]}}}`
	seed := `{"users":[{"id":1,"version":1,"name":"Ada"}],"banks":[{"id":1,"version":1,"name":"Main"},{"id":2,"version":1,"name":"Savings"}],
	"books":[{"id":1,"version":1,"name":"Fees"},{"id":2,"version":1,"name":"Phones"},{"id":3,"version":1,"name":"Interest"}],
	"sales":[{"id":1,"version":1,"name":"Orbit","date":"2026-11-26","amount":-30}],
	"rules":[{"id":1,"version":1,"name":"Fees","text":"service fee, card costs","way":"Out","most":50,"bok_fk":1,"alone":true,"active":true},
	{"id":2,"version":1,"name":"Phones","text":"telco","bok_fk":2,"alone":false,"active":true},
	{"id":3,"version":1,"name":"Telco fee","text":"telco service fee","bnk_fk":2,"bok_fk":2,"alone":true,"active":true},
	{"id":4,"version":1,"name":"Old","text":"interest","bok_fk":3,"alone":true,"active":false}]}`
	page := `<main source="banks">{{range $x := followed "bank" (rows "notes")}}[{{$x.bkl_id}}]{{end}}({{steady "Telco 88123, fee NOV-26"}})</main>`
	write := func(app string) string {
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "pages", "banks"), 0o700)
		for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": seed, "pages/banks/index.html": page} {
			if e := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); e != nil {
				t.Fatal(e)
			}
		}
		return dir
	}
	o := bk.Options{Dir: write(app), DatabaseURL: os.Getenv("BK_FOLLOW_TEST_DATABASE")}
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
	} else {
		o.InitDatabase = true
		x, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
		o.InitDatabase = false
	}
	o.Identities = []bk.Identity{{Login: "clerk", User: 1, Role: "clerk", Secret: "clerk"}, {Login: "desk", User: 1, Role: "desk", Secret: "desk"}, {Login: "admin", User: 1, Role: "admin", Secret: "admin"}}
	a := open(t, o)
	load := func(bank int, rows ...string) string {
		text, _ := json.Marshal("Date,Amount,Text\n" + strings.Join(rows, "\n") + "\n")
		return a.do("POST", "/import/notes", fmt.Sprintf(`{"name":"x.csv","text":%s,"fixed":{"bkl_bnk_fk":%d}}`, text, bank), 200)
	}
	top := func(id int) string {
		var x struct{ Suggestions []json.RawMessage }
		json.Unmarshal([]byte(a.get(fmt.Sprint("/api/suggestions/bank/", id))), &x)
		if len(x.Suggestions) == 0 {
			return ""
		}
		return string(x.Suggestions[0])
	}
	a.token = "clerk"

	// A rule that works alone takes its records with the import. A sale with the
	// same amount, another sign or a higher amount leaves the choice to people.
	has(t, load(1, "2026-11-20,-12.5,Monthly SERVICE FEE 11/2026", "2026-11-21,-70,Service fee yearly", "2026-11-21,12.5,Service fee back", "2026-11-26,-30,Card costs november",
		"2026-11-22,-45,TELCO 88123", "2026-11-23,3,Interest", "2026-11-24,-9,Service feedback"), `"new":7`, `"followed":1`)
	has(t, a.get("/api/notes/1"), `"bkl_status":"Done"`, `"bkl_bok_fk":1`, `"bkl_day":"2026-11-20"`)
	has(t, top(4), `"resource":"sales"`)
	has(t, a.get("/api/suggestions/bank/4"), `"resource":"rules"`, "card costs is in the text")
	has(t, top(5), `"resource":"rules"`, `"sure":true`, `"alone":false`, `"inputs":{"bkl_bok_fk":2}`, "telco is in the text")
	for _, id := range []int{3, 6, 7} {
		without(t, top(id), "rules")
	}
	has(t, a.get("/banks"), "[5](Telco fee)")
	without(t, a.get("/banks"), "[4]", "[2]")

	// Without a rule the last one like it is the example. Numbers do not count.
	without(t, top(2), "As before")
	a.do("POST", "/api/actions/book", `{"id":6,"version":1,"bkl_bok_fk":3,"bkl_day":"2026-11-23"}`, 200)
	load(1, "2026-12-23,4,INTEREST 12", "2026-12-23,-4,Interest")
	has(t, top(8), `"label":"As before"`, "Done like this for Interest", `"inputs":{"bkl_bok_fk":3}`, `"sure":false`)
	without(t, top(9), "As before")

	// The longest text decides, and each record is a decision of its own.
	has(t, load(2, "2026-12-01,-8,Telco service fee"), `"followed":1`)
	has(t, a.get("/api/notes/10"), `"bkl_bok_fk":2`)
	out := a.do("POST", "/api/suggestions/bank/follow", `{"rows":[{"id":5,"version":1},{"id":2,"version":1},{"id":1,"version":2}]}`, 200)
	has(t, out, `"done":[{"id":5`, `"failed":[{"id":2`, "No rule decides")
	has(t, a.get("/api/notes/5"), `"bkl_bok_fk":2`)
	a.do("POST", "/api/suggestions/bank/follow", `{"rows":[]}`, 422)
	a.do("POST", "/api/suggestions/none/follow", `{"rows":[{"id":2,"version":1}]}`, 403)
	a.do("POST", "/api/rules", `{"rul_name":"Yearly","rul_text":"fee yearly","rul_least":60,"rul_bok_fk":1}`, 200)
	has(t, top(2), "fee yearly is in the text")

	// Whoever cannot book has no rule that does it for them.
	a.token = "desk"
	has(t, load(1, "2026-12-20,-12.5,Service fee december"), `"new":1`, `"followed":0`)
	a.do("POST", "/api/suggestions/bank/follow", `{"rows":[{"id":11,"version":1}]}`, 403)
	a.token = "admin"
	has(t, a.get("/api/notes/11"), `"bkl_status":"Open"`)
	has(t, load(1, "2026-12-21,-13,Service fee extra"), `"followed":1`)

	for _, c := range [][2]string{{`"Contains":"rul_text"`, `"Contains":"rul_most"`}, {`"Less":"Out"`, `"Less":"Away"`}, {`"Alone":"rul_alone"`, `"Alone":"rul_name"`}, {`{"bkl_bok_fk":"$rul_bok_fk"}`, `{"bkl_text":"$rul_name"}`},
		{`"Label":"As before","Action":"book"`, `"Label":"As before","Action":"none"`}, {`{"rul_bnk_fk":`, `{"rul_none_fk":`}} {
		x, e := bk.Open(bk.Options{Dir: write(strings.Replace(app, c[0], c[1], 1)), File: filepath.Join(t.TempDir(), "state.json")})
		if e == nil {
			x.Close()
			t.Error("accepted", c[1])
		} else if !strings.Contains(e.Error(), "invalid rules") {
			t.Error(c[1], e)
		}
	}
}
