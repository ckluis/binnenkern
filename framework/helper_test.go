package binnenkern_test

import (
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// help asks for a text, and gives the answer of the server.
func (a advice) help(who string, want int, pairs ...string) string {
	a.t.Helper()
	form := url.Values{}
	for i := 0; i < len(pairs); i += 2 {
		form.Add(pairs[i], pairs[i+1])
	}
	r := httptest.NewRequest("POST", "http://localhost/api/assistant/write", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Authorization", "Bearer "+who)
	r.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != want {
		a.t.Fatalf("%s %v: %d %s", who, pairs, w.Code, w.Body.String())
	}
	return w.Body.String()
}

// The assistant knows what somebody has on the screen, as far as they may see it.
func TestAssistantKnowsTheScreen(t *testing.T) {
	a := newAdvice(t)
	last := func() string {
		said := a.model.got[len(a.model.got)-1].Said
		return fmt.Sprint(said[len(said)-1])
	}
	a.will(replies("A deal."))
	x := a.ask("ada", "What is this?", "at", "/deals/1?tab=edit")
	if got := last(); !strings.Contains(got, "On the screen now: DEA-1, a record in the list deals with the id 1") || strings.Contains(got, "tab") {
		t.Fatal(got)
	}
	// The conversation goes on while the person goes to another page.
	a.will(replies("One."))
	a.ask("ada", "And how many here?", "chat", fmt.Sprint(x.ID), "at", "/deals?view=open&where=dea_name:has:boa&q=x&secret=1")
	if got := last(); !strings.Contains(got, "the list deals, in the view open, with the conditions [\"dea_name:has:boa\"]") || strings.Contains(got, "secret") {
		t.Fatal(got)
	}
	// The conditions of the screen narrow what the model reads.
	for _, y := range [][2]string{{"boa", `"count":1`}, {"oar", `"count":0`}} {
		a.will(uses("records", `{"list":"deals","where":["dea_name:has:`+y[0]+`"]}`), replies("Read."))
		a.ask("ada", "How many?")
		said := a.model.got[len(a.model.got)-1].Said
		if got := said[len(said)-1]; got.Wrong || !strings.Contains(got.Text, y[1]) {
			t.Fatal(got)
		}
	}
	a.will(uses("records", `{"list":"deals","where":["dea_wrong:has:x"]}`), replies("No."))
	a.ask("ada", "How many?")
	if said := a.model.got[len(a.model.got)-1].Said; !said[len(said)-1].Wrong {
		t.Fatal("a wrong condition was left out in silence")
	}
	// What somebody cannot open is not told, and neither is another site.
	for _, at := range []string{"/deals/1", "/deals", "/asks", "/asks/1", "https://bad.example/deals/1", "//bad.example/deals", "/nothing"} {
		a.will(replies("I do not know."))
		a.ask("cy", "What is this?", "at", at)
		if got := last(); strings.Contains(got, "On the screen") {
			t.Fatal(at, got)
		}
	}
}

// A story tells what happened with a record, with the rights of who asks.
func TestAssistantReadsWhatHappened(t *testing.T) {
	a := newAdvice(t)
	a.token = "ada"
	a.do("PATCH", "/api/deals/1", `{"dea_version":1,"dea_name":"Yachts"}`, 200)
	a.will(uses("story", `{"record":"dea-1"}`), replies("The name changed."))
	if x := a.ask("ada", "What happened to DEA-1?"); !strings.Contains(x.String(), "look:Read what happened to DEA-1") {
		t.Fatal(x)
	}
	a.will(uses("story", `{"record":"deals/1"}`), replies("The name changed."))
	x := a.ask("ada", "Catch me up", "at", "/deals/1")
	if got := a.model.last(); got.Wrong || !strings.Contains(got.Text, "Boats → Yachts") || !strings.Contains(got.Text, `"number":"DEA-1"`) {
		t.Fatal(got)
	}
	if !strings.Contains(x.String(), "look:Read what happened to DEA-1") {
		t.Fatal(x)
	}
	for _, record := range []string{"deals/1", "asks/1", "nothing/1", "deals"} {
		a.will(uses("story", `{"record":"`+record+`"}`), replies("Nothing."))
		a.ask("cy", "What happened?")
		if got := a.model.last(); !got.Wrong || strings.Contains(got.Text, "Yachts") {
			t.Fatal(record, got)
		}
	}
}

func TestAssistantHelpsWithWriting(t *testing.T) {
	a := newAdvice(t)
	before := a.page("ada", "/api/deals/1")
	a.will(replies("Dear Bo,\n\nYour boats are ready."))
	if got := a.help("ada", 200, "do", "draft", "about", "deals/1", "wish", "Say it is ready", "text", "Ada"); !strings.Contains(got, "Your boats are ready.") {
		t.Fatal(got)
	}
	q := a.model.got[0]
	if len(q.Tools) != 0 || !strings.Contains(q.Rules, "wish: Say it is ready") || !strings.Contains(q.Said[0].Text, "Boats") || !strings.HasSuffix(q.Said[0].Text, "The text now:\nAda") {
		t.Fatalf("%+v", q)
	}
	if a.page("ada", "/api/deals/1") != before {
		t.Fatal("help with writing changed something")
	}
	// Only a draft needs the record.
	a.will(replies("Ready."))
	a.help("ada", 200, "do", "shorter", "about", "deals/1", "text", "Your things are ready.")
	if got := fmt.Sprint(a.model.got[1].Said); strings.Contains(got, "Boats") {
		t.Fatal(got)
	}
	a.help("cy", 404, "do", "draft", "about", "deals/1")
	a.help("ada", 422, "do", "sing", "text", "x")
	a.help("ada", 422, "do", "shorter")
	a.help("ada", 422, "do", "translate", "text", "x")
	a.help("ada", 422, "do", "shorter", "text", strings.Repeat("x", 10001))
	a.help("nobody", 403, "do", "shorter", "text", "x")
	if len(a.model.got) != 2 {
		t.Fatal("the model was asked", len(a.model.got), "times")
	}
	// Nothing goes out when the budget is used up, or the model fails.
	if got := a.help("ada", 422, "do", "shorter", "text", "x"); strings.Contains(got, "sk-secret") {
		t.Fatal(got)
	}
	// Each text cost 0.25, and counts like a question.
	a.token = "root"
	a.do("PATCH", "/api/limits/1", `{"lim_version":1,"lim_money":0.5}`, 200)
	a.help("ada", 422, "do", "shorter", "text", "x")
	if len(a.model.got) != 3 {
		t.Fatal("the model was asked", len(a.model.got), "times")
	}
	a.do("PATCH", "/api/limits/1", `{"lim_version":2,"lim_money":0.51}`, 200)
	a.will(replies("y"))
	a.help("ada", 200, "do", "shorter", "text", "x")
}

func TestPracticeModelHelps(t *testing.T) {
	a := advice{chatting(t, bk.Options{Model: bk.PracticeModel{}}, advised()...), &scripted{}}
	a.token = "root"
	a.do("POST", "/api/limits", `{"lim_money":10}`, 200)
	x := a.ask("ada", "Catch me up on this", "at", "/deals/1")
	if got := x.Items[len(x.Items)-1].Text; !strings.HasPrefix(got, "DEA-1 Boats. The newest first:") {
		t.Fatal(got)
	}
	if got := a.help("ada", 200, "do", "draft", "wish", "We send it on Monday", "text", "Ada"); !strings.Contains(got, "We send it on Monday.") || !strings.Contains(got, "Ada") {
		t.Fatal(got)
	}
	if got := a.help("ada", 200, "do", "shorter", "text", "It is late. We are sorry."); !strings.Contains(got, `"It is late."`) {
		t.Fatal(got)
	}
}
