package binnenkern

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// askingApp asks every shop with an accepted offer how it went, at most once
// in a while.
func askingApp(t *testing.T, change ...string) string {
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	asks := `{"route":"asks","table":"ask_ask","fields":[` + strings.Join([]string{field("ask_id", "integer", ""), field("ask_version", "integer", ""), field("ask_name", "string", ""), field("ask_shp_fk", "integer", ""), field("ask_rest", "date", `,"default":"$in90days"`),
		field("ask_mood", "string", `,"optional":true,"enum":["Good","Fair","Bad"]`), field("ask_note", "string", `,"optional":true,"limit":60`), field("ask_status", "string", `,"enum":["Asked","Answered","Declined"],"default":"Asked"`)}, ",") + `]},{"route":"runs"`
	return portalApp(t, append([]string{`{"route":"runs"`, asks,
		`"Views":{`, `"Views":{"asks":{"asked":[{"Field":"ask_status","Op":"not","Values":["Declined"]}],"answered":[{"Field":"ask_status","Op":"eq","Values":["Answered"]}],"resting":[{"Field":"ask_rest","Op":"gte","Values":["today"]}]},`,
		`"open":[{"Field":"ofr_status","Op":"eq","Values":["Sent"]}]`, `"open":[{"Field":"ofr_status","Op":"eq","Values":["Sent"]}],"accepted":[{"Field":"ofr_status","Op":"eq","Values":["Accepted"]}]`,
		`"Forms":{`, `"Answers":{"mood":{"Resource":"asks","Party":"ask_shp_fk","Title":"How was it?","Button":"Send","Scope":"asked","Answered":"answered","Inputs":[{"Name":"ask_mood","Label":"How was it?","Kind":"choice"},{"Name":"ask_note","Label":"What could be better?","Kind":"long","Optional":true,"Limit":60}],"Action":"told","Done":"Thank you."}},"Forms":{`,
		`"Records":{"tickets":{"Party"`, `"Records":{"asks":{"Party":"ask_shp_fk","Subject":"How was {title}?","Body":"Hello {first name},\n\nTell us here: {answer page}\n\n{company}"},"tickets":{"Party"`,
		`"late":{"Label"`, `"survey":{"Label":"Survey","Resource":"offers","Scope":"accepted","Of":"ofr_shp_fk","Without":{"asks":"resting"},"Every":"day","Do":"ask","Off":true},"late":{"Label"`,
		`"Actions":{`, `"Actions":{"ask":{"Description":"Ask.","Resource":"offers","Scope":"accepted","Email":true,"Creates":{"Create":"asks","Values":{"ask_name":"$ofr_name","ask_shp_fk":"$ofr_shp_fk"}}},"told":{"Description":"They said it.","Resource":"asks","Scope":"asked","Set":{"ask_status":"Answered"}},`,
	}, change...)...)
}

func TestAskingBySchedule(t *testing.T) {
	c := newCustomers(t, func(o *Options) { o.Dir, o.Address = askingApp(t), "https://crm.example" })
	accept := func(id int) {
		t.Helper()
		c.d.post("boss", "/api/actions/accept", fmt.Sprintf(`{"id":%d,"version":%v}`, id, c.a.state.find("offers", id)["version"]), 200)
	}
	run := func() {
		t.Helper()
		for n, more := 0, true; more; n++ {
			var e error
			if more, e = c.a.runSchedules(); e != nil || n > 50 {
				t.Fatal(n, e)
			}
		}
	}
	first, second := c.offer(1, "Bread", true), c.offer(1, "Rolls", true)
	other := c.offer(2, "Buns", true)
	accept(first)
	accept(second)
	accept(other)
	// It waits until somebody starts it.
	run()
	if n := c.a.state.size("asks"); n != 0 {
		t.Fatal("it asked", n)
	}
	list := func() Row {
		for _, x := range (&view{a: c.a.as(Identity{User: 1, Role: "admin"})}).a.schedules() {
			if x["name"] == "survey" {
				return x
			}
		}
		return nil
	}
	if x := list(); x["on"] != false || x["new"] != true {
		t.Fatal(x)
	}
	c.d.form("boss", "/api/schedules", 200, "name", "survey", "do", "resume")
	run()
	// Two offers of one shop are one question.
	emails := c.a.state.where("emails", "about", "asks/1")
	if c.a.state.size("asks") != 2 || len(emails) != 1 || len(c.a.state.where("asks", "shp_fk", 1.0)) != 1 {
		t.Fatal(c.a.state.size("asks"), emails)
	}
	x := emails[0]
	if x["subject"] != "How was Bread?" || x["usr_fk"] != nil || !strings.HasPrefix(argString(x, "body"), "Hello,\n\nTell us here: [[answer page]]") || !strings.Contains(argString(x, "to"), "office@acme.example") {
		t.Fatal(x)
	}
	letter, e := c.a.writeLetter(c.a.mailing(), x)
	if e != nil || !strings.Contains(string(letter.raw), "/portal/answer/mood/1-") {
		t.Fatal(e, letter)
	}
	c.later(24 * time.Hour)
	run()
	if n := c.a.state.size("asks"); n != 2 {
		t.Fatal("it asked again", n)
	}
	c.later(91 * 24 * time.Hour)
	run()
	if n := c.a.state.size("asks"); n != 4 {
		t.Fatal("it asks no more", n)
	}

	// A choice takes the values of its field and nothing else.
	_, at, _ := strings.Cut(c.a.answerLink("asks", 1), "crm.example")
	g := c.guest("198.51.100.7")
	holds(t, g.get(at, 200).body, `type="radio" name="ask_mood" value="Fair"`, "<legend>")
	version := fmt.Sprint(num(c.a.state.find("asks", 1)["version"]))
	g.post(at, 422, "version", version, "ask_mood", "Great")
	g.post(at, 422, "version", version, "ask_note", "x")
	g.post(at, 303, "version", version, "ask_mood", "Bad", "ask_note", "Too dry")
	if y := c.a.state.find("asks", 1); y["mood"] != "Bad" || y["note"] != "Too dry" || y["status"] != "Answered" {
		t.Fatal(y)
	}
	holds(t, g.get(at, 200).body, `value="Bad" checked`)

	// Nobody to write to: no question either, and the schedule goes on.
	c.d.post("boss", "/api/shops", `{"shp_name":"Quiet"}`, 200)
	silent := c.offer(3, "Cake", true)
	accept(silent)
	version = fmt.Sprint(num(c.a.state.find("offers", silent)["version"]))
	if code, body := c.d.try("POST", "/api/actions/ask", fmt.Sprintf(`{"id":%d,"version":%s}`, silent, version)); code < 400 || code >= 500 || !strings.Contains(body, "nobody with an email address") {
		t.Fatal(code, body)
	}
	c.later(24 * time.Hour)
	run()
	if n := c.a.state.size("asks"); n != 4 {
		t.Fatal(n)
	}
	if n := list()["failing"]; n != 0 {
		t.Fatal(n, list()["runs"])
	}

	for _, x := range [][3]string{
		{`"Subject":"How was {title}?",`, ``, "needs the standard email"},
		{`"Label":"How was it?","Kind":"choice"`, `"Label":"How was it?","Kind":"long"`, "does not fit"},
		{`"Label":"How was it?","Kind":"choice"`, `"Label":"How was it?","Kind":"choice","Choices":["Great"]`, "does not fit"},
	} {
		if _, e := Open(Options{Dir: askingApp(t, x[0], x[1])}); e == nil || !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}
