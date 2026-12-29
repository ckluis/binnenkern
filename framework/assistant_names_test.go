package binnenkern_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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

// What somebody typed about a person does not outlive the name of that person.
func TestAssistantForgetsTypedNames(t *testing.T) {
	a := newAdvice(t, folk()...)
	a.token = "root"
	for _, name := range []string{"Zoe Quill", "John", "Marianne", "Tom & Jo Hart", "Wanda Birch", strings.Repeat("Q", 10) + " Longfellow", "Rosalind", "محمود", "山田太郎", "Mia Torres", "Анна"} {
		a.do("POST", "/api/folks", fmt.Sprintf(`{"fol_name":%q}`, name), 200)
	}
	remove := func(id int) {
		t.Helper()
		a.token = "root"
		var plan bk.Row
		in := fmt.Sprintf(`{"operation":"pseudonymize","resource":"folks","id":%d`, id)
		json.Unmarshal([]byte(a.do("POST", "/api/privacy/cleanup", in+`}`, 200)), &plan)
		a.do("POST", "/api/privacy/cleanup", in+fmt.Sprintf(`,"revision":%v,"confirm":%q}`, plan["revision"], plan["confirmation"]), 200)
	}
	all := func(id int) string { return a.page("ada", fmt.Sprintf("/api/assistant?chat=%d", id)) }

	// A part of a longer word that was typed is not a name that was typed.
	a.will(replies("Johnson is one, John is not. Marianne neither."))
	if x := a.ask("ada", "Is Johnson & Johnson a customer? And Marianneke?"); !strings.Contains(x.String(), "Is Johnson & Johnson a customer? And Marianneke?|answer:Johnson is one, [redacted] is not. [redacted] neither.") {
		t.Fatal(x)
	}

	// An answer that is on its way when the name goes does not arrive any more.
	begun, free := make(chan bool), make(chan bool)
	a.will(func(context.Context, bk.ModelQuestion) (bk.ModelAnswer, error) {
		begun <- true
		<-free
		return bk.ModelAnswer{Text: "Zoe Quill is a customer."}, nil
	})
	id := a.tell("ada", 200, "text", "Is Zoe Quill a customer?").ID
	<-begun
	remove(1)
	free <- true
	if x := a.see("ada", id); x.State != "idle" {
		t.Fatal(x)
	}
	time.Sleep(100 * time.Millisecond)
	if left := all(id); strings.Contains(left, "Quill") || !strings.Contains(left, "Is [redacted] a customer?") || !strings.Contains(left, "Stopped, because a name in this conversation changed. Ask again.") {
		t.Fatal(left)
	}

	// Letters that JSON writes in another way hide nothing, and another name of
	// the same person takes the old one along.
	a.will(uses("change", `{"name":"create_deals","in":{"dea_name":"Call Tom & Jo Hart","dea_usr_fk":1}}`))
	hart := a.ask("ada", "Make a deal to call Tom & Jo Hart").ID
	if !strings.Contains(a.see("ada", hart).String(), "Call Tom & Jo Hart") {
		t.Fatal(all(hart))
	}
	a.will(uses("change", `{"name":"create_deals","in":{"dea_name":"Call Tom & Jo Hart","dea_usr_fk":1}}`))
	if x := a.ask("ada", "Make a deal for those two"); strings.Contains(x.String(), "Hart") {
		t.Fatal("a name that was not typed is on the card:", x)
	}
	remove(4)
	if x := a.see("ada", hart); strings.Contains(x.String(), "Hart") || !strings.Contains(x.String(), "Call [redacted]") {
		t.Fatal(x)
	}
	a.will(replies("Wanda Birch is a customer."))
	wanda := a.ask("ada", "Is Wanda Birch a customer?").ID
	a.token = "root"
	a.do("PATCH", "/api/folks/5", `{"fol_version":1,"fol_name":"Wanda Marsh"}`, 200)
	if left := all(wanda); strings.Contains(left, "Birch") {
		t.Fatal(left)
	}

	// Scripts that write words together, and an ending, hide no name either.
	for n, question := range []string{"Is dit Rosalinds auto?", "هل لمحمود طلب؟", "山田太郎は顧客ですか"} {
		name := []string{"Rosalind", "محمود", "山田太郎"}[n]
		a.will(replies(name + "."))
		chat := a.ask("ada", question).ID
		if left := all(chat); strings.Count(left, name) < 3 {
			t.Fatal("a typed name does not stay:", left)
		}
		remove(7 + n)
		if left := all(chat); strings.Contains(left, name) {
			t.Fatal(left)
		}
	}

	// Text that looks like data is text: secrets and names in it go.
	a.will(replies(`{"Mia Torres":"a customer","phone":6175551234,"password":"hunter3"}`))
	data := a.ask("ada", `{"password":"hunter2","card":4111111111111111}`).ID
	if left := all(data); strings.Contains(left, "Torres") || strings.Contains(left, "hunter") {
		t.Fatal(left)
	}

	// What the model proposes stays readable when a value in it goes.
	a.will(uses("change", `{"name":"create_deals","in":{"dea_name":"Reset the token:","dea_usr_fk":1}}`))
	if x := a.ask("ada", "Make a deal to reset it"); x.State != "waiting" || !strings.Contains(x.String(), "change:New deal") {
		t.Fatal("no card:", x)
	}

	// The model does not hear whether it guessed a name that it may not see.
	for _, name := range []string{"Mia Torres", "Mia Tores"} {
		a.will(uses("change", fmt.Sprintf(`{"name":"update_folks","in":{"fol_id":10,"fol_version":1,"fol_name":%q}}`, name)), replies("Done."))
		if x := a.ask("root", "Check FOL-10"); x.State != "waiting" {
			t.Fatal(name, x)
		}
		a.will()
	}

	// Words of a script with spaces hold no other names.
	a.will(replies("Анна"))
	if x := a.ask("ada", "Где Жанна?"); !strings.HasSuffix(x.String(), "answer:[redacted]") {
		t.Fatal(x)
	}

	// A title does not end inside a name.
	a.will(replies("No."))
	long := a.ask("ada", strings.Repeat("word ", 13)+strings.Repeat("Q", 10)+" Longfellow is it?").ID
	remove(6)
	if left := all(long); strings.Contains(left, "QQQ") || strings.Contains(left, "Long") {
		t.Fatal(left)
	}
}

// What looks like data in a question is cleaned before it is stored.
func TestAssistantStoresNoSecrets(t *testing.T) {
	if os.Getenv("BK_TALK_TEST_DATABASE") != "" {
		t.Skip("reads the file")
	}
	model, file := &scripted{}, filepath.Join(t.TempDir(), "state.json")
	a := advice{chatting(t, bk.Options{Model: model, File: file}, advised(folk()...)...), model}
	a.token = "root"
	a.do("POST", "/api/limits", `{"lim_money":10}`, 200)
	a.will(replies(`{"phone":6175551234,"password":"hunter3"}`))
	a.ask("ada", `Look at this`)
	a.will(replies("Yes."))
	a.ask("ada", `{"password":"hunter2","card":4111111111111111}`)
	raw, e := os.ReadFile(file)
	if e != nil || !strings.Contains(string(raw), "Look at this") {
		t.Fatal("the test reads another file:", e)
	}
	for _, secret := range []string{"hunter2", "hunter3", "411111", "6175551234"} {
		if strings.Contains(string(raw), secret) {
			t.Error("stored:", secret)
		}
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
