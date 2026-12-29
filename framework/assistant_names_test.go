package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// folk is a list of people with a private name and a code that nobody else may
// read, and deals get a level and a lot that an action sets.
func folk() []string {
	const field = `{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`
	f := func(name, label, kind, more string) string { return fmt.Sprintf(field, name, label, kind, more) }
	return []string{
		`{"route":"signs"`, `{"route":"folks","table":"folk_fol","fields":[` + strings.Join([]string{
			f("fol_id", "id", "integer", ""), f("fol_version", "version", "integer", ""),
			f("fol_name", "Name", "string", `,"privacy":{"class":"personal","subject":"customer","purpose":"sales"}`),
			f("fol_code", "Code", "string", `,"optional":true,"private":true,"privacy":{"class":"restricted","subject":"customer","purpose":"sales"}`),
		}, ",") + `]},{"route":"signs"`,
		`{"name":"dea_stage"`, f("dea_level", "Level", "integer", `,"default":10`) + "," + f("dea_lot", "Lot", "integer", `,"default":40`) + `,{"name":"dea_stage"`,
		`"Actions":{"win":{`, `"Actions":{"size":{"Label":"Set the level","Description":"Set when to buy.","Resource":"deals","Inputs":["dea_level","dea_lot"]},"win":{`,
		`{"maker":{"Actions":["win"],`, `{"maker":{"Actions":["size","win"],`,
	}
}

// The card of an action shows what a field was, and leaves out what stays.
func TestAssistantShowsWhatAnActionChanges(t *testing.T) {
	a := newAdvice(t, folk()...)
	a.will(uses("change", `{"name":"act_size","in":{"id":1,"version":1,"dea_level":25,"dea_lot":40}}`))
	x := a.ask("ada", "Set the level of DEA-1 to 25")
	if x.State != "waiting" || !strings.Contains(x.String(), "Set the level DEA-1 [{Level 10 25}]=waiting") {
		t.Fatal(x, a.model.last())
	}
	a.will(replies("Done."))
	a.tell("ada", 200, "chat", fmt.Sprint(x.ID), "turn", fmt.Sprint(x.Items[len(x.Items)-1].ID), "do", "approve")
	// The old value is gone now, and the card still says what was approved.
	if x = a.see("ada", x.ID); !strings.Contains(x.String(), "{Level  25}") || !strings.Contains(x.String(), "=done") {
		t.Fatal(x)
	}
	a.token = "root"
	if got := a.get("/api/deals/1"); !strings.Contains(got, `"dea_level":25`) {
		t.Fatal(got)
	}
}

// A name that somebody types works, and brings nothing along that they did not
// type. Set BK_TALK_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestAssistantTypedNames(t *testing.T) {
	a := newAdvice(t, folk()...)
	a.token = "root"
	a.do("POST", "/api/folks", `{"fol_name":"Zoe Quill","fol_code":"K7-AMBER"}`, 200)
	a.do("POST", "/api/folks", `{"fol_name":"Mia Torres"}`, 200)
	a.do("POST", "/api/folks", `{"fol_name":"Rosalind"}`, 200)

	a.will(uses("search", `{"words":"Zoe Quill"}`, "records", `{"list":"folks"}`), uses("change", `{"name":"update_deals","in":{"dea_id":1,"dea_version":1,"dea_name":"Call Zoe Quill"}}`))
	x := a.ask("ada", "Rename DEA-1 to Call Zoe Quill, code K7-AMBER, mail zoe.quill@shop.example")
	said := fmt.Sprint(a.model.got[len(a.model.got)-1].Said)
	first := a.model.got[len(a.model.got)-1].Said[0].Text
	if !strings.HasPrefix(first, "Rename DEA-1 to Call Zoe Quill, code [redacted], mail [redacted]") {
		t.Fatal("the model got", first)
	}
	if strings.Contains(said, "AMBER") || strings.Contains(said, "Torres") || strings.Contains(said, "Rosalind") || strings.Contains(said, "shop.example") {
		t.Fatal("the model got something private:", said)
	}
	for _, y := range a.model.got[len(a.model.got)-1].Said[2:] {
		if y.Who == "tool" && strings.Contains(y.Text, "Quill") {
			t.Fatal("what it reads confirms the name:", y.Text)
		}
	}
	if !strings.Contains(x.String(), "{dea name Boats Call Zoe Quill}") && !strings.Contains(x.String(), "Boats Call Zoe Quill}") {
		t.Fatal(x)
	}
	a.will(replies("Zoe Quill is in the name now. Mia Torres is not."))
	a.tell("ada", 200, "chat", fmt.Sprint(x.ID), "turn", fmt.Sprint(x.Items[len(x.Items)-1].ID), "do", "approve")
	if x = a.see("ada", x.ID); !strings.Contains(x.String(), "answer:Zoe Quill is in the name now. [redacted] is not.") {
		t.Fatal(x)
	}
	a.token = "root"
	if got := a.get("/api/deals/1"); !strings.Contains(got, `"dea_name":"Call Zoe Quill"`) {
		t.Fatal(got)
	}

	// Another conversation does not know the name, and a new person changes
	// nothing about what was typed.
	a.will(replies("Is it Zoe Quill?"))
	if y := a.ask("ada", "Who was that again?"); !strings.Contains(y.String(), "answer:Is it [redacted]?") {
		t.Fatal(y)
	}
	a.will(replies("Fine."))
	y := a.ask("ada", "Is Rosalind nicer than Pia Marsh?")
	a.token = "root"
	a.do("POST", "/api/folks", `{"fol_name":"Pia Marsh"}`, 200)
	if y = a.see("ada", y.ID); !strings.Contains(y.String(), "Is Rosalind nicer than Pia Marsh?") {
		t.Fatal(y)
	}

	// Whoever is removed leaves the conversations, also with a name of one word.
	a.token = "root"
	for id := range 3 {
		if id == 1 {
			continue
		}
		var plan bk.Row
		in := fmt.Sprintf(`{"operation":"pseudonymize","resource":"folks","id":%d`, id+1)
		json.Unmarshal([]byte(a.do("POST", "/api/privacy/cleanup", in+`}`, 200)), &plan)
		a.do("POST", "/api/privacy/cleanup", in+fmt.Sprintf(`,"revision":%v,"confirm":%q}`, plan["revision"], plan["confirmation"]), 200)
	}
	left := a.page("ada", fmt.Sprintf("/api/assistant?chat=%d", x.ID)) + a.page("ada", fmt.Sprintf("/api/assistant?chat=%d", y.ID))
	a.token = "root"
	left += a.get("/api/snapshot")
	left = strings.NewReplacer(`"Call Zoe Quill"`, "", "Deal · Call Zoe Quill", "").Replace(left) // the name of the deal
	if strings.Contains(left, "Quill") || strings.Contains(left, "Rosalind") || !strings.Contains(left, "Pia Marsh") {
		t.Fatal(left)
	}
}

// A company that did not choose a time zone works in that of its server.
func TestZoneOfTheServer(t *testing.T) {
	for _, x := range []struct{ app, server, want string }{{"", "America/Chicago", "2026-12-28"}, {"", "", "2026-12-29"}, {"Europe/Berlin", "America/Chicago", "2026-12-29"}, {"", "Nowhere/Land", "2026-12-29"}} {
		var change []string
		if x.app != "" {
			change = []string{`"DefaultUser":1`, `"DefaultUser":1,"TimeZone":"` + x.app + `"`}
		}
		model := &scripted{}
		a := advice{chatting(t, bk.Options{Model: model, TimeZone: x.server, Now: late}, advised(change...)...), model}
		a.token = "root"
		a.do("POST", "/api/limits", `{"lim_money":10}`, 200)
		a.will(replies("Fine."))
		a.ask("ada", "Which day is it?")
		if got := model.got[0].Rules; !strings.Contains(got, "Today is "+x.want+".") {
			t.Errorf("%+v: %s", x, got)
		}
		if os.Getenv("BK_TALK_TEST_DATABASE") != "" {
			return // One database holds one application.
		}
	}
}

func late() time.Time { return time.Date(2026, 12, 29, 2, 30, 0, 0, time.UTC) }
