package binnenkern

import (
	"strings"
	"testing"
)

// The parts of a trace that an application can add are checked as well as those
// it always has.
func TestPartsOfTracesAreChecked(t *testing.T) {
	const pass = `"Passes":{"From":"blocked","Set":{"lot_state":"Blocked"}}`
	const names = `"Names":[{"Resource":"sale_lines","Item":"sli_goo_fk","Quantity":"sli_quantity","Numbers":"sli_numbers","Among":["sli_sal_fk.sal_name"]}]`
	with := func(part string) []string { return recalling(pass, pass+","+part) }
	for _, x := range []struct {
		change []string
		want   string
	}{
		{with(`"Stay":{"View":"blocked","Links":["mov_sal_fk"]}`), ""},
		{with(`"Stay":{"View":"gone","Links":["mov_sal_fk"]}`), "numbers that stay"},
		{with(`"Stay":{"View":"blocked","Links":[]}`), "numbers that stay"},
		{with(`"Stay":{"View":"blocked","Links":["mov_gone"]}`), "needs a link mov_gone"},
		{with(`"Stay":{"View":"blocked","Links":["mov_in"]}`), "needs a link mov_in"},
		{with(`"Outside":"mov_mix_fk.mix_name"`), "somebody outside"},
		{with(`"Outside":"mov_sal_fk"`), "somebody outside"},
		{with(`"Outside":"mov_gone"`), "somebody outside"},
		{with(`"Undone":{"mov_gbk_fk":"mov_sal_fk"}`), "back to a document"},
		{with(`"Undone":{"mov_mix_fk":"mov_gone"}`), "back to a document"},
		{recalling(`"Set":{"lot_state":"Blocked"}},"Counts"`, `"Set":{}},"Counts"`), "to pass a hold on"},
		{recalling(`"Set":{"lot_state":"Blocked"}},"Counts"`, `"Set":{"lot_gone":"Blocked"}},"Counts"`), "cannot set"},
		{recalling(`"Held":"blocked"`, `"Held":""`), "to pass a hold on"},
		{recalling(`"Links":["mov_sal_fk","mov_gbk_fk"]}`, `"Links":[]}`), "moves to parties"},
		{recalling(`"Parties":{"Field":"ent_sal_fk"`, `"Parties":{"Field":"ent_gone"`), "moves to parties"},
		{with(`"Undone":{"mov_gbk_fk":"mov_mix_fk"}`), "back to a document"},
		{recalling(`"Set":{"lot_state":"Blocked"}},"Counts"`, `"Set":{"lot_state":"Odd"}},"Counts"`), "cannot set"},
		{recalling(pass+",", `"Outside":"mov_sal_fk.sal_shl_fk",`), "somebody outside"},
		{recalling(`"Prefix":"goo_prefix"`, `"Prefix":"goo_gone"`), "a text as prefix"},
		{recalling(`"Prefix":"goo_prefix"`, `"Prefix":"goo_keeps"`), "a text as prefix"},
		{with(names), ""},
		{with(strings.Replace(names, `"Among":["sli_sal_fk.sal_name"]`, `"Place":"sli_gone"`, 1)), "the same places"},
		{with(strings.Replace(names, `"sale_lines"`, `"gone"`, 1)), "to name numbers"},
		{with(strings.Replace(names, `,"Among":["sli_sal_fk.sal_name"]`, "", 1)), "to name numbers"},
		{with(strings.Replace(names, `"Among"`, `"Place":"sli_sal_fk","Among"`, 1)), "to name numbers"},
		{with(strings.Replace(names, `"Among"`, `"Scope":"gone","Among"`, 1)), "to name numbers"},
		{with(strings.Replace(names, `"sli_goo_fk"`, `"sli_sal_fk"`, 1)), "cannot name numbers"},
		{with(strings.Replace(names, `"sli_goo_fk"`, `"sli_gone"`, 1)), "cannot name numbers"},
		{with(strings.Replace(names, `"sli_quantity"`, `"sli_numbers"`, 1)), "cannot name numbers"},
		{with(strings.Replace(names, `"Numbers":"sli_numbers"`, `"Numbers":"sli_quantity"`, 1)), "cannot name numbers"},
		{with(strings.Replace(names, `"Numbers":"sli_numbers"`, `"Numbers":"sli_gone"`, 1)), "cannot name numbers"},
		{with(strings.Replace(names, `"Among":["sli_sal_fk.sal_name"]`, `"Place":"sli_sal_fk"`, 1)), "the same places"},
		{with(strings.Replace(names, `sal_name`, `sal_shl_fk`, 1)), "no text with numbers"},
		{with(strings.Replace(names, `sal_name`, `sal_gone`, 1)), "no text with numbers"},
	} {
		a, e := Open(Options{Dir: pantry(t, x.change...), CheckOnly: true})
		if e == nil {
			a.Close()
		}
		if (e == nil) != (x.want == "") || e != nil && !strings.Contains(e.Error(), x.want) {
			t.Errorf("%s: %v", x.change[len(x.change)-1], e)
		}
	}
}

func TestOwnPagesAreChecked(t *testing.T) {
	app := func() (*Engine, *OwnPages) {
		c := &OwnPages{Resource: "laid", Page: "lay_page", Owner: "lay_usr_fk", Role: "lay_role", Body: "lay_body"}
		return &Engine{model: []Resource{rough("users", "usr", "name"), rough("firms", "frm", "name"), rough("laid", "lay", "page", "usr_fk>users?", "role?", "body?", "frm_fk>firms?", "count:integer", "name")},
			config: Config{IdentityResource: "users", OwnPages: c, Policies: map[string]Policy{"agent": {Shared: []string{"firms"}}}}}, c
	}
	if a, _ := app(); a.checkOwnPages() != nil {
		t.Fatal(a.checkOwnPages())
	}
	if a, _ := app(); true {
		if a.config.OwnPages = nil; a.checkOwnPages() != nil {
			t.Fatal(a.checkOwnPages())
		}
	}
	for name, x := range map[string]struct {
		spoil func(a *Engine, c *OwnPages)
		want  string
	}{
		"no list":                  {func(_ *Engine, c *OwnPages) { c.Resource = "gone" }, "need a resource"},
		"no people":                {func(a *Engine, _ *OwnPages) { a.config.IdentityResource = "" }, "need a resource"},
		"a field it has not":       {func(_ *Engine, c *OwnPages) { c.Page = "lay_gone" }, `"lay_gone"`},
		"a text that is a number":  {func(_ *Engine, c *OwnPages) { c.Body = "lay_count" }, `"lay_count"`},
		"an owner of another list": {func(_ *Engine, c *OwnPages) { c.Owner = "lay_frm_fk" }, `"lay_frm_fk"`},
		"a text that has to be":    {func(_ *Engine, c *OwnPages) { c.Body = "lay_name" }, `"lay_name"`},
		"a personal text": {func(a *Engine, _ *OwnPages) {
			a.resource("laid").field("lay_body").Private = true
			a.resource("laid").field("lay_body").Privacy = &DataPolicy{Class: "personal"}
		}, `"lay_body"`},
		"a role that reads them": {func(a *Engine, _ *OwnPages) { a.config.Policies["agent"] = Policy{Shared: []string{"laid"}} }, "role agent sees"},
	} {
		a, c := app()
		x.spoil(a, c)
		if e := a.checkOwnPages(); e == nil || !strings.Contains(e.Error(), x.want) {
			t.Errorf("%s: %v", name, e)
		}
	}
	// Of two arrangements made at the same moment, the oldest counts.
	a, _ := app()
	a.state = State{Rows: map[string][]Row{"laid": {{"id": 1.0, "page": "/b", "role": "agent", "body": "{}"}, {"id": 2.0, "page": "/a", "role": "agent", "body": "x"}, {"id": 3.0, "page": "/a", "role": "agent", "body": "{}"}}}}
	if x := a.placedBy("/a", "lay_role", "agent"); x == nil || x["id"] != 2.0 || a.readPlaced(x) != nil {
		t.Fatal(x)
	}
	if x := a.placedBy("/b", "lay_role", "agent"); x == nil || x["id"] != 1.0 || a.readPlaced(x) == nil {
		t.Fatal(x)
	}
	if a.placedBy("/c", "lay_role", "agent") != nil || a.readPlaced(nil) != nil || a.readPlaced(Row{"id": 9.0}) != nil {
		t.Fatal("found what nobody made")
	}
}

// Each thing that is wrong has its own sentence, with one or with more of it.
func TestEveryHealthSentence(t *testing.T) {
	if (*Health)(nil).issues() != nil || (&Health{RunsWaiting: 3, Bytes: 9, Room: fullRoom - 1}).issues() != nil {
		t.Fatal("something is wrong with nothing")
	}
	seen := map[string]bool{}
	for _, h := range []Health{{EmailsFailed: 1}, {EmailsFailed: 2}, {RunsFailed: 1}, {RunsFailed: 2}, {RunsLate: 1}, {RunsLate: 2}, {SchedulesFailed: 1}, {SchedulesFailed: 2}, {MailboxesFailing: 1}, {MailboxesFailing: 2}, {CalendarsFailing: 1}, {CalendarsFailing: 2}, {PaymentsSilent: 1}, {PaymentsSilent: 2}, {RatesFailing: true}, {DealsLate: 1}, {DealsLate: 2}, {Room: fullRoom}} {
		list := h.issues()
		if len(list) != 1 || seen[list[0]] || strings.Contains(list[0], "%") && h.Room == 0 {
			t.Errorf("%+v: %q", h, list)
			continue
		}
		seen[list[0]] = true
	}
	if got := (&Health{EmailsFailed: 1, RunsFailed: 3, CalendarsFailing: 2, PaymentsSilent: 4, RatesFailing: true}).issues(); len(got) != 5 || !strings.HasPrefix(got[1], "3 auto") || !strings.HasPrefix(got[2], "2 outside") || !strings.Contains(got[3], "4 companies") {
		t.Fatal(got)
	}
}
