package binnenkern

import (
	"fmt"
	"strings"
	"testing"
)

const answersConfig = `"Answers":{"costs":{"Resource":"offers","Party":"ofr_shp_fk","Title":"Your costs","Button":"Send","Scope":"asked","Answered":"accepted","Fields":["ofr_price"],"Names":{"ofl_name":"Item"},
	"Lines":{"Resource":"offer_lines","Columns":["ofl_name"],"Inputs":[{"Name":"ofl_cost","Label":"Cost","Kind":"number","Optional":true}]},
	"Inputs":[{"Name":"ofr_reference","Label":"Your number","Optional":true,"Limit":20}],"Totals":["ofr_reference"],"Action":"accept","Done":"We have it.",
	"Decline":{"Action":"decline","Label":"No","Inputs":[{"Name":"ofr_reason","Label":"Why not?","Limit":50}],"Done":"A pity."}}},"Forms":{`

func answersApp(t *testing.T, change ...string) string {
	return portalApp(t, append([]string{`"Forms":{`, answersConfig,
		`"open":[{"Field":"ofr_status","Op":"eq","Values":["Sent"]}]`, `"open":[{"Field":"ofr_status","Op":"eq","Values":["Sent"]}],"asked":[{"Field":"ofr_status","Op":"eq","Values":["Sent","Accepted"]}],"accepted":[{"Field":"ofr_status","Op":"eq","Values":["Accepted"]}]`}, change...)...)
}

func TestSomebodyAnswersBehindALink(t *testing.T) {
	c := newCustomers(t, func(o *Options) {
		o.Dir = answersApp(t, `{"name":"ofl_cost","label":"Cost","type":"number","description":"A field.","optional":true`, `{"name":"ofl_cost","label":"Cost","type":"number","description":"A field.","unit":"USD","optional":true`)
	})
	v := &view{a: c.a}
	first, second, draft := c.offer(1, "Bread", true), c.offer(2, "Rolls", true), c.offer(1, "Later", false)
	if at := v.answerPage("offers", draft); at != "" {
		t.Fatal("a draft has a page", at)
	}
	path := func(id int) string {
		t.Helper()
		_, at, ok := strings.Cut(v.answerPage("offers", id), "/portal/")
		if !ok {
			t.Fatal("no page for", id)
		}
		return "/portal/" + at
	}
	g := c.guest("198.51.100.7")
	page := g.get(path(first), 200).body
	holds(t, page, "Your costs", "Part of Bread", "120", "noindex", "Acme")
	lacks(t, page, "Rolls", "77123", "77,123", "43,219")
	line := func(id int) Row { return c.a.answerLines(c.a.config.Portal.Answers["costs"].Lines, id)[0] }
	field := func(id int) string { return fmt.Sprintf("ofl_cost-%d", num(line(id)["id"])) }
	version := func(id int) string { return fmt.Sprint(num(c.a.state.find("offers", id)["version"])) }

	// The secret of one record opens no other, and a wrong one opens nothing.
	secret := path(first)[strings.LastIndex(path(first), "-"):]
	for _, at := range []string{fmt.Sprintf("/portal/answer/costs/%d%s", second, secret), fmt.Sprintf("/portal/answer/costs/0%d%s", first, secret), path(first)[:len(path(first))-1], fmt.Sprintf("/portal/answer/costs/%d", first), "/portal/answer/other/1" + secret, "/portal/answer/"} {
		g.get(at, 404)
		g.post(at, 404, "version", version(first), field(first), "1")
	}

	// Something is wrong, and what they wrote stays.
	holds(t, g.post(path(first), 422, "version", version(first), "ofr_reference", "K-77", field(first), "").body, "Cost", "K-77")
	holds(t, g.post(path(first), 422, "version", version(first), "ofr_reference", "K-77", field(first), "much").body, "is not a number", "much")
	g.post(path(first), 422, "version", version(first), "ofr_reference", strings.Repeat("9", 21), field(first), "1")
	holds(t, g.post(path(first), 422, "version", version(first), field(first), "-1").body, "too low")
	holds(t, g.post(path(first), 422, "version", version(first), field(first), "1.234").body, "decimals at most")
	g.post(path(first), 409, "version", "77", field(first), "1")
	if c.a.state.find("offers", first)["status"] != "Sent" {
		t.Fatal("it was taken")
	}

	// Nothing else can be written along, also not to a line of another record.
	g.post(path(first), 303, "version", version(first), "ofr_reference", "K-77", field(first), "12,5", field(second), "3", "ofr_price", "1", "ofr_margin", "1", "ofr_shp_fk", "2")
	x := c.a.state.find("offers", first)
	if x["status"] != "Accepted" || x["reference"] != "K-77" || x["price"] != 120.0 || x["shp_fk"] != 1.0 || line(first)["cost"] != 12.5 || line(second)["cost"] != 43219.0 {
		t.Fatal(x, line(first), line(second))
	}
	holds(t, g.get(path(first)+"?done=1", 200).body, "We have it.", "K-77", `value="12.5"`)

	// They can change it as long as it is open, and it keeps its state.
	g.post(path(first), 303, "version", version(first), "ofr_reference", "", field(first), "11")
	if x = c.a.state.find("offers", first); x["status"] != "Accepted" || x["reference"] != nil || line(first)["cost"] != 11.0 {
		t.Fatal(x, line(first))
	}
	if name := (&view{a: c.a}).outsideName(fmt.Sprintf("portal/shops-%d", 1)); name != "Acme" {
		t.Fatal("the history says", name)
	}

	// Saying no needs its reason, and closes the page.
	at := path(second)
	holds(t, g.post(at, 422, "do", "decline", "version", version(second)).body, "Why not?")
	g.post(at, 409, "do", "decline", "version", "77", "ofr_reason", "Too few")
	if x = c.a.state.find("offers", second); x["status"] != "Sent" {
		t.Fatal(x)
	}
	g.post(at, 303, "do", "decline", "version", version(second), "ofr_reason", "Too few")
	if x = c.a.state.find("offers", second); x["status"] != "Declined" || x["reason"] != "Too few" {
		t.Fatal(x)
	}
	holds(t, g.get(at+"?done=1", 200).body, "A pity.")
	holds(t, g.get(at, 200).body, "This is closed")
	lacks(t, g.get(at, 200).body, "<form")
	g.post(at, 422, "version", version(second), field(second), "5")
	g.post(at, 422, "do", "decline", "version", version(second), "ofr_reason", "Still no")
	if x = c.a.state.find("offers", second); x["reason"] != "Too few" {
		t.Fatal(x)
	}
	if line(second)["cost"] != 43219.0 {
		t.Fatal("a closed page takes answers")
	}

	// One record takes only so many answers in an hour.
	last := 0
	for range answerTries {
		if last = g.do("POST", path(first), twos([]string{"version", "77"})).code; last == 429 {
			break
		}
	}
	if last != 429 {
		t.Fatal("no end to it", last)
	}
}

func TestPagesForAnswersAreChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"Party":"ofr_shp_fk","Title":"Your costs"`, `"Party":"ofr_name","Title":"Your costs"`, "who is asked"},
		{`"Scope":"asked"`, `"Scope":"none"`, "when somebody can answer"},
		{`"Fields":["ofr_price"],"Names":{"ofl`, `"Fields":["ofr_usr_fk"],"Names":{"ofl`, "who ofr_usr_fk names"},
		{`"Fields":["ofr_price"],"Names":{"ofl`, `"Fields":["ofr_usr_fk.usr_name"],"Names":{"ofl`, "cannot see"},
		{`"Name":"ofr_reference","Label":"Your number"`, `"Name":"ofr_shp_fk","Label":"Your number"`, "cannot fill in"},
		{`"Name":"ofl_cost","Label":"Cost","Kind":"number"`, `"Name":"ofl_cost","Label":"Cost"`, "does not fit"},
		{`"Label":"Your number","Optional":true,"Limit":20`, `"Label":"Your number","Optional":true,"Limit":21`, "a limit that fits"},
		{`"Totals":["ofr_reference"],"Action":"accept"`, `"Totals":["ofr_reference"],"Action":"take"`, "unknown action"},
		{`"Names":{"ofl_name":"Item"}`, `"Names":{"ofl_cost":"Item"}`, "is not shown"},
	} {
		if _, e := Open(Options{Dir: answersApp(t, x[0], x[1])}); e == nil || !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// Everybody who sees a record reads its emails, so the address is not in there.
// It comes back when the email leaves.
func TestEmailsKeepNoAddressForAnswers(t *testing.T) {
	c := newCustomers(t, func(o *Options) { o.Dir, o.Address = answersApp(t), "https://crm.example" })
	id := c.offer(1, "Bread", true)
	link := c.a.answerLink("offers", id)
	reply := "Thanks.\n> Fill in " + link + " please"
	kept := c.a.answersKept(reply)
	if link == "" || kept != "Thanks.\n> Fill in "+answerKept+" please" {
		t.Fatal(link, kept)
	}
	if got := c.a.answersShown(kept); got != "Thanks.\n> Fill in [private link] please" {
		t.Fatal(got)
	}
	if got := c.a.answersSent(kept, "offers", id); got != reply {
		t.Fatal(got)
	}
	for _, text := range []string{"https://crm.example/portal/answer/costs/1", "https://crm.example/answers"} {
		if got := c.a.answersKept(text); got != text {
			t.Fatal(got)
		}
	}
	// The address of another record is hidden as well, and finds its way back.
	other := c.offer(2, "Rolls", true)
	both := "This one: " + link + "\nThat one: " + c.a.answerLink("offers", other)
	kept = c.a.answersHidden(both+" [[answer page]][[answer page costs/2]]", "offers", id)
	if want := fmt.Sprintf("This one: %s\nThat one: [[answer page costs/%d]] ", answerKept, other); kept != want {
		t.Fatal(kept)
	}
	if got := c.a.answersSent(kept, "offers", id); got != both+" " {
		t.Fatal(got)
	}
	lacks(t, c.a.answersShown(kept), "answer page")
	// A wrong secret opens nothing, so it stays as somebody typed it.
	wrong := link[:len(link)-4] + "0000"
	if got := c.a.answersHidden(wrong, "offers", id); got != wrong {
		t.Fatal(got)
	}
	// Somebody who cannot answer gets no address from a template either.
	b := c.a.as(Identity{Login: "eve", User: 1, Role: "helper"})
	if b.mayAnswer("offers") || strings.Contains(b.mailText("One\n\n{answer page}", "offers", id, ""), "/answer/") || strings.Contains(b.answersSent(kept, "offers", id), "/answer/") {
		t.Fatal("a helper gets the address")
	}
}
