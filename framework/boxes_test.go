package binnenkern

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// posted is the helpdesk with mailboxes: Ada and Ben each have one, and both
// share one for sales.
func posted(t *testing.T, change ...string) string {
	const own = `,"privacy":{"class":"personal","subject":"contact","purpose":"help"}`
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	shares := `"enum":["nothing","contact","subject","everything"]`
	lists := strings.Join([]string{
		table("boxes", "box_box", "box", field("box_name", "string", ""), field("box_address", "string", ""), field("box_private", "boolean", `,"default":true`), field("box_share", "string", `,"default":"contact",`+shares), field("box_signature", "string", `,"optional":true`), field("box_seen", "string", `,"optional":true`), field("box_problem", "string", `,"optional":true`)),
		table("members", "member_mbr", "mbr", field("mbr_box_fk", "integer", ""), field("mbr_usr_fk", "integer", `,"within":["mbr_box_fk"]`)),
		table("talks", "talk_tlk", "tlk", field("tlk_box_fk", "integer", ""), field("tlk_name", "string", `,"limit":250`+own), field("tlk_with", "string", `,"optional":true,"limit":300`+own), field("tlk_start", "string", `,"optional":true,"limit":200`+own), field("tlk_last", "string", ""),
			field("tlk_state", "string", `,"enum":["open","done"],"default":"open"`), field("tlk_until", "string", `,"optional":true`), field("tlk_unread", "boolean", `,"default":false`), field("tlk_ours", "boolean", `,"default":false`), field("tlk_share", "string", `,"optional":true,`+shares),
			field("tlk_usr_fk", "integer", `,"optional":true`), field("tlk_about", "string", `,"any":true,"optional":true`)),
		table("others", "other_oth", "oth", field("oth_tlk_fk", "integer", ""), field("oth_address", "string", own), field("oth_name", "string", `,"optional":true`+own)),
		table("runs", "run_run", "run"),
	}, ",")
	lists = lists[:strings.LastIndex(lists, `{"route":"runs"`)]
	dir := helpdesk(t, append([]string{
		`{"route":"runs"`, lists + `{"route":"runs"`,
		`"Incoming":{"Opens"`, `"Boxes":{"Resource":"boxes","Address":"box_address","Share":"box_share","Signature":"box_signature","Seen":"box_seen","Problem":"box_problem",
			"Conversations":{"Resource":"talks","Box":"tlk_box_fk","Subject":"tlk_name","With":"tlk_with","Start":"tlk_start","Last":"tlk_last","State":"tlk_state","Until":"tlk_until","Unread":"tlk_unread","Ours":"tlk_ours","Share":"tlk_share","Taker":"tlk_usr_fk","About":"tlk_about"},
			"Others":{"Resource":"others","Conversation":"oth_tlk_fk","Address":"oth_address","Name":"oth_name"}},"Incoming":{"Opens"`,
		`"shops":{"Subject":"About you","Body":"Hello"}}`, `"shops":{"Subject":"About you","Body":"Hello"},"talks":{"Subject":"","Body":""}}`,
		`"Inbox":{`, `"Circles":{"boxes":{"Private":"box_private","Members":"members","Of":"mbr_box_fk","Who":"mbr_usr_fk","Records":{"talks":"tlk_box_fk"}}},"Inbox":{`,
		`"Shared":["users","shops","persons","tickets","times","levels"]`, `"Shared":["users","shops","persons","tickets","times","levels","boxes","members","talks"]`,
		`"Email":["tickets","shops"]`, `"Email":["tickets","shops","talks"]`,
		`"Policies":{"helper"`, `"Policies":{"plain":{"Shared":["users","shops","tickets","boxes","members","talks"],"Email":["talks"],"Pages":["tickets"]},"helper"`,
	}, change...)...)
	path := filepath.Join(dir, "seed.json")
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	var seed map[string]any
	if e := json.Unmarshal(raw, &seed); e != nil {
		t.Fatal(e)
	}
	more := `{"users":[{"id":1,"version":1,"name":"Ada"},{"id":2,"version":1,"name":"Ben"},{"id":3,"version":1,"name":"Cem"}],
		"boxes":[{"id":1,"version":1,"name":"Ada Lin","address":"ada@us.example","private":true,"share":"contact","signature":"Ada"},{"id":2,"version":1,"name":"Ben Oak","address":"ben@us.example","private":true,"share":"nothing"},{"id":3,"version":1,"name":"Sales","address":"sales@us.example","private":true,"share":"everything"}],
		"members":[{"id":1,"version":1,"box_fk":1,"usr_fk":1},{"id":2,"version":1,"box_fk":2,"usr_fk":2},{"id":3,"version":1,"box_fk":3,"usr_fk":1},{"id":4,"version":1,"box_fk":3,"usr_fk":2}]}`
	if e := json.Unmarshal([]byte(more), &seed); e != nil {
		t.Fatal(e)
	}
	raw, _ = json.Marshal(seed)
	if e := os.WriteFile(path, raw, 0o600); e != nil {
		t.Fatal(e)
	}
	return dir
}

type postOffice struct {
	t   *testing.T
	a   *Engine
	at  time.Time
	out string
}

// postKeeps is how many records of a list stay in memory.
var postKeeps int

func openPost(t *testing.T, change ...string) *postOffice {
	t.Helper()
	p := &postOffice{t: t, at: time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC), out: t.TempDir()}
	o := Options{Dir: posted(t, change...), DatabaseURL: os.Getenv("BK_CLOCKS_TEST_DATABASE"), HoldSchedules: true, KeepRows: postKeeps, Mailer: &Mailer{Folder: p.out, From: "Help <help@us.example>", Incoming: helpSecret}, Now: func() time.Time { return p.at }}
	if o.DatabaseURL != "" {
		first := o
		first.InitDatabase = true
		x, e := Open(first)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
	}
	a, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { a.Close() })
	a.stopMail()
	<-a.mailDone
	p.a = a
	return p
}

// comes delivers an email from outside.
func (p *postOffice) comes(from, to, subject, text string, headers ...string) Row {
	p.t.Helper()
	p.at = p.at.Add(time.Minute)
	raw := "From: " + from + "\r\nTo: " + to + "\r\nSubject: " + subject + "\r\nDate: " + p.at.Format(time.RFC1123Z) + "\r\n" + strings.Join(append(headers, ""), "\r\n") + "\r\n" + text + "\r\n"
	r := httptest.NewRequest("POST", receivePath, strings.NewReader(raw))
	r.Host = "localhost"
	stamp, sign := Sign(helpSecret, []byte(raw), time.Now())
	r.Header.Set("X-BK-Time", stamp)
	r.Header.Set("X-BK-Signature", sign)
	w := httptest.NewRecorder()
	p.a.Handler().ServeHTTP(w, r)
	var out Row
	if json.Unmarshal(w.Body.Bytes(), &out); w.Code != 200 {
		p.t.Fatalf("receiving %s: %d %s", subject, w.Code, w.Body)
	}
	return out
}
func (p *postOffice) as(user int, role string) *Engine {
	return p.a.as(Identity{User: user, Role: role, Purposes: map[string][]string{"helper": {"help"}}[role]})
}

// does runs a change for a person the way a request does.
func (p *postOffice) does(user int, role string, what func(a *Engine) (Row, error)) (Row, error) {
	done, e := p.a.beginDecision()
	if e != nil {
		p.t.Fatal(e)
	}
	defer done()
	return what(p.as(user, role))
}
func (p *postOffice) step(user int, pairs ...string) (Row, error) {
	form := url.Values{}
	for i := 0; i < len(pairs); i += 2 {
		form.Add(pairs[i], pairs[i+1])
	}
	return p.does(user, "helper", func(a *Engine) (Row, error) { return a.boxChange(form) })
}
func (p *postOffice) writes(user int, role string, pairs ...string) (Row, error) {
	form := url.Values{"do": {"send"}}
	for i := 0; i < len(pairs); i += 2 {
		form.Add(pairs[i], pairs[i+1])
	}
	return p.does(user, role, func(a *Engine) (Row, error) { return a.email(form) })
}

// leaves sends what waits and gives the last letter.
func (p *postOffice) leaves() string {
	p.t.Helper()
	p.at = p.at.Add(time.Minute)
	for {
		sent, e := p.a.mailNext(p.t.Context(), p.at)
		if e != nil {
			p.t.Fatal(e)
		}
		if !sent {
			break
		}
	}
	list, _ := filepath.Glob(filepath.Join(p.out, "*.eml"))
	if len(list) == 0 {
		return ""
	}
	last := list[0]
	for _, x := range list {
		if parseID(strings.Split(filepath.Base(x), "-")[0]) > parseID(strings.Split(filepath.Base(last), "-")[0]) {
			last = x
		}
	}
	raw, _ := os.ReadFile(last)
	return string(raw)
}
func (p *postOffice) talk(id int) Row { return p.a.state.find("talks", id) }

func TestMailboxes(t *testing.T) {
	p := openPost(t)
	x := p.comes("Zoe Ash <zoe@acme.example>", "Ada <Ada@us.example>, sales@us.example", "Re: New shelves", "Could we have ten?", "Message-ID: <one@acme.example>")
	if len(p.a.state.all("talks")) != 2 || len(p.a.state.all("tickets")) != 0 || x["opened"] != true {
		t.Fatalf("an email to two mailboxes: %v %v", x, p.a.state.all("talks"))
	}
	if y := p.talk(1); y["name"] != "New shelves" || y["with"] != "Zoe Ash" || y["start"] != "Could we have ten?" || y["unread"] != true || y["ours"] != false || y["box_fk"] != 1.0 {
		t.Fatalf("the conversation: %v", y)
	}
	if x := p.comes("Zoe Ash <zoe@acme.example>", "ada@us.example, sales@us.example", "New shelves", "Could we have ten?", "Message-ID: <one@acme.example>"); x["repeated"] != true || len(p.a.state.all("emails")) != 2 {
		t.Fatalf("the same email twice: %v", x)
	}
	// Only members see a mailbox.
	ada, ben, cem := p.as(1, "helper"), p.as(2, "helper"), p.as(3, "helper")
	if !ada.reads("talks", 1) || ben.reads("talks", 1) || !ben.reads("talks", 2) || cem.reads("talks", 2) {
		t.Fatal("the wrong people read a conversation")
	}
	if ben.emails("talks", 1) != nil || ben.conversation(1) != nil {
		t.Fatal("Ben reads the emails of Ada")
	}
	if y := cem.conversation(2); y == nil || y["inside"] != false {
		t.Fatalf("a shared conversation: %v", y)
	}
	if p.as(3, "plain").conversation(2) != nil {
		t.Fatal("somebody without the purpose reads a shared conversation")
	}
	if n := ada.mailboxes(); len(n) != 2 || n[0]["unread"] != 1.0 || n[0]["team"] != false || n[1]["team"] != true {
		t.Fatalf("mailboxes of Ada: %v", n)
	}
	// An answer leaves from the mailbox and stays in the conversation.
	c := ada.compose("talks", 1, 0)
	if c["to"] != `"Zoe Ash" <zoe@acme.example>` || c["subject"] != "Re: New shelves" || c["from"] != `"Ada Lin" <ada@us.example>` || c["body"] != "\n\nAda" || c["copy"] != `<sales@us.example>` && c["copy"] != "sales@us.example" {
		t.Fatalf("an answer: %q", c)
	}
	if _, e := p.writes(2, "helper", "about", "talks/1", "to", "zoe@acme.example", "subject", "Hi", "body", "Hi"); e == nil {
		t.Fatal("Ben answers for Ada")
	}
	if _, e := p.writes(3, "helper", "about", "talks/2", "to", "zoe@acme.example", "subject", "Hi", "body", "Hi"); e == nil {
		t.Fatal("somebody who only reads a shared conversation answers in it")
	}
	if _, e := p.writes(1, "helper", "about", "talks/1", "to", "zoe@acme.example", "subject", "Re: New shelves", "body", "Of course.", "after", "done"); e != nil {
		t.Fatal(e)
	}
	if y := p.talk(1); y["state"] != "done" || y["unread"] != false || y["ours"] != true || y["start"] != "Of course." {
		t.Fatalf("after the answer: %v", y)
	}
	raw := p.leaves()
	if !strings.Contains(raw, `From: "Ada Lin" <ada@us.example>`) || !strings.Contains(raw, "In-Reply-To: <one@acme.example>") || strings.Contains(raw, "Reply-To: help") {
		t.Fatal(raw)
	}
	name := messageName.FindStringSubmatch(raw[strings.Index(raw, "Message-ID"):])[1]
	// The customer goes on, and it opens again.
	if x := p.comes("zoe@acme.example", "ada@us.example", "AW: New shelves", "Thank you", "In-Reply-To: <"+name+">", "Message-ID: <two@acme.example>"); x["about"] != "talks/1" || x["opened"] != false {
		t.Fatalf("the next email: %v", x)
	}
	if y := p.talk(1); y["state"] != "open" || y["unread"] != true || y["ours"] != false || y["with"] != "Zoe Ash" {
		t.Fatalf("a conversation goes on: %v", y)
	}
	// The general address still opens tickets.
	if x := p.comes("zoe@acme.example", "help@us.example", "Broken", "It broke", "Message-ID: <three@acme.example>"); x["about"] != "tickets/1" {
		t.Fatalf("the general address: %v", x)
	}
	if x := p.comes("zoe@acme.example", "help@us.example, ben@us.example", "Both", "Both", "Message-ID: <four@acme.example>"); x["about"] != "tickets/2" || len(p.a.state.where("talks", "box_fk", 2.0)) != 1 {
		t.Fatalf("both addresses: %v", x)
	}
	// A new email starts a conversation, only from a mailbox of one's own.
	if _, e := p.writes(1, "helper", "box", "2", "to", "zoe@acme.example", "subject", "Hi", "body", "Hi"); e == nil {
		t.Fatal("Ada writes as Ben")
	}
	w, e := p.writes(3, "plain", "box", "1", "to", "zoe@acme.example", "subject", "Hi", "body", "Hi")
	if e == nil {
		t.Fatal("Cem writes as Ada", w)
	}
	w, e = p.writes(2, "plain", "box", "2", "to", "New One <new@else.example>", "subject", "Hello", "body", "Are you there?")
	if e != nil {
		t.Fatal(e)
	}
	_, id := splitRecord(w["about"])
	if y := p.talk(id); y["name"] != "Hello" || y["with"] != "New One" || y["ours"] != true || y["unread"] != false {
		t.Fatalf("a new conversation: %v", y)
	}
	// Nobody changes a conversation around the mailbox.
	for _, who := range []string{"helper", "admin"} {
		if _, e := p.does(1, who, func(a *Engine) (Row, error) {
			s := a.main().state.clone()
			return a.applyOperation(&s, *a.main().resource("talks"), 1, Row{"tlk_version": p.talk(1)["version"], "tlk_name": "Other"}, true, "")
		}); e == nil {
			t.Fatal("a conversation was edited as", who)
		}
	}
}

func TestMailboxSteps(t *testing.T) {
	p := openPost(t)
	p.comes("zoe@acme.example", "ada@us.example", "One", "One", "Message-ID: <1@acme.example>")
	p.comes("zoe@acme.example", "sales@us.example", "Two", "Two", "Message-ID: <2@acme.example>")
	fails := func(user int, pairs ...string) {
		t.Helper()
		if x, e := p.step(user, pairs...); e == nil {
			t.Errorf("%v worked for %d: %v", pairs, user, x)
		}
	}
	works := func(user int, pairs ...string) {
		t.Helper()
		if _, e := p.step(user, pairs...); e != nil {
			t.Errorf("%v: %v", pairs, e)
		}
	}
	fails(2, "do", "done", "id", "1")
	fails(3, "do", "done", "id", "2")
	fails(1, "do", "done")
	fails(1, "do", "nothing", "id", "1")
	fails(2, "do", "done", "id", "2,1")
	if p.talk(2)["state"] != "open" {
		t.Error("half of a step was saved")
	}
	works(1, "do", "done", "id", "1,2")
	if x, y := p.talk(1), p.talk(2); x["state"] != "done" || y["state"] != "done" || x["unread"] != false || p.a.state.find("emails", 1)["status"] != "read" {
		t.Error("done:", x, y)
	}
	works(1, "do", "open", "rows", "1", "rows", "2")
	works(1, "do", "unread", "id", "1")
	if p.talk(1)["unread"] != true {
		t.Error("unread")
	}
	// Monday 21 December, a bit after ten in Berlin.
	for v, want := range map[string]string{"tomorrow": "2026-12-22T07:00:00Z", "week": "2026-12-28T07:00:00Z", "today": "2026-12-21T12:00:00Z", "2026-12-30": "2026-12-30T07:00:00Z", "2026-07-01T09:30": "", "2027-07-01T09:30": "2027-07-01T07:30:00Z", "2031-01-01": "", "soon": "", "": ""} {
		x, e := p.step(1, "do", "later", "id", "1", "until", v)
		if (e != nil) != (want == "") || e == nil && (x["until"] != want || p.talk(1)["until"] != want) {
			t.Errorf("until %q: %v %v", v, x, e)
		}
	}
	works(1, "do", "later", "id", "1", "until", "tomorrow")
	works(1, "do", "unread", "id", "1")
	if n := p.as(1, "helper").mailboxes()[0]["unread"]; n != 0.0 {
		t.Error("something put off counts:", n)
	}
	p.at = p.at.Add(26 * time.Hour)
	if n := p.as(1, "helper").mailboxes()[0]["unread"]; n != 1.0 {
		t.Error("it does not come back:", n)
	}
	works(2, "do", "take", "id", "2")
	fails(2, "do", "take", "id", "2", "person", "3")
	works(2, "do", "take", "id", "2", "person", "1")
	if p.talk(2)["usr_fk"] != 1.0 {
		t.Error("taken by", p.talk(2)["usr_fk"])
	}
	p.comes("zoe@acme.example", "sales@us.example", "Two", "More", "Message-ID: <3@acme.example>", "References: <2@acme.example>")
	if x := p.as(1, "helper").answers(); len(x) != 1 {
		t.Error("whoever took it does not hear of the answer:", x)
	}
	if x := p.as(2, "helper").answers(); len(x) != 0 {
		t.Error("Ben hears of it as well:", x)
	}
	works(1, "do", "leave", "id", "2")
	fails(1, "do", "share", "id", "1", "share", "all")
	fails(1, "do", "link", "id", "1", "about", "tickets/99")
	fails(1, "do", "link", "id", "1", "about", "talks/2")
	// It says what is wrong, and not only that something is.
	if _, e := p.step(1, "do", "share", "id", "1", "share", "all"); e == nil || !strings.Contains(e.Error(), "choose what colleagues see") || p.talk(1)["shared"] != nil {
		t.Error("share:", e, p.talk(1))
	}

	// What others see on the page of the customer.
	see := func(user int, role string) string {
		out := ""
		if x := p.as(user, role).contacted("shops", 1); x != nil {
			for _, y := range x["items"].([]Row) {
				out += fmt.Sprintf("[%v|%v|%v|%v]", y["with"], y["subject"], y["start"], y["open"])
			}
		}
		return out
	}
	want := func(user int, role, text string) {
		t.Helper()
		if x := see(user, role); x != text {
			t.Errorf("%d as %s sees %s instead of %s", user, role, x, text)
		}
	}
	want(1, "helper", "[zoe@acme.example|Two|More|true][zoe@acme.example|One|One|true]")
	want(3, "helper", "[zoe@acme.example|Two|More|true][zoe@acme.example|||false]")
	want(3, "plain", "[|||false][|||false]")
	works(1, "do", "share", "id", "1", "share", "subject")
	want(3, "helper", "[zoe@acme.example|Two|More|true][zoe@acme.example|One||false]")
	works(1, "do", "share", "id", "1", "share", "nothing")
	want(3, "helper", "[zoe@acme.example|Two|More|true]")
	if x := p.as(3, "helper").contacted("persons", 1); x["count"] != 1 {
		t.Error("the page of a person:", x)
	}
	works(1, "do", "share", "id", "1", "share", "")

	// The parts of a mailbox, and what stands beside a conversation in them.
	lists := func(user, box int, view string) string {
		out := ""
		for _, x := range p.as(user, "helper").talksIn(box, view, 0, 50) {
			out += fmt.Sprint(x["id"])
		}
		return out
	}
	for _, n := range []string{"Three", "Four"} {
		p.comes("yan@else.example", "ada@us.example", n, n, "Message-ID: <"+n+"@else.example>")
	}
	works(1, "do", "take", "id", "2")
	if _, e := p.writes(1, "helper", "about", "talks/4", "to", "yan@else.example", "subject", "Re: Four", "body", "Yes"); e != nil {
		t.Fatal(e)
	}
	for _, x := range []struct {
		user, box  int
		view, want string
	}{{1, 0, "open", "321"}, {1, 1, "open", "31"}, {1, 1, "", "31"}, {1, 0, "waiting", "4"}, {1, 0, "mine", "2"}, {1, 0, "all", "4321"}, {2, 0, "all", "2"}, {2, 1, "all", ""}, {3, 0, "all", ""}, {1, 0, "done", ""}, {1, 0, "later", ""}} {
		if got := lists(x.user, x.box, x.view); got != x.want {
			t.Errorf("%d sees %s in %s of %d instead of %s", x.user, got, x.view, x.box, x.want)
		}
	}
	works(1, "do", "later", "id", "3", "until", "2027-01-05")
	works(1, "do", "later", "id", "2", "until", "2027-01-04")
	if lists(1, 0, "later") != "23" || lists(1, 0, "open") != "1" {
		t.Error("put off:", lists(1, 0, "later"), lists(1, 0, "open"))
	}
	for _, x := range []struct {
		view             string
		id, before, next int
	}{{"all", 3, 4, 2}, {"all", 4, 0, 3}, {"all", 1, 2, 0}, {"later", 2, 0, 3}, {"later", 3, 2, 0}, {"open", 3, 0, 1}} {
		if got := p.as(1, "helper").around(0, x.view, x.id); got["prev"] != x.before || got["next"] != x.next {
			t.Errorf("beside %d in %s: %v", x.id, x.view, got)
		}
	}
	p.at = p.at.AddDate(0, 0, 20)
	if lists(1, 0, "open") != "231" && lists(1, 0, "open") != "321" {
		t.Error("back again:", lists(1, 0, "open"))
	}
	works(1, "do", "leave", "id", "2")

	// A search finds emails only in the mailboxes of whoever searches.
	for _, x := range []struct {
		user, found int
		words       string
	}{{1, 1, "one"}, {1, 1, "more"}, {1, 2, "ZOE@"}, {1, 2, "yan@"}, {2, 0, "one"}, {2, 1, "more"}, {3, 0, "more"}, {1, 0, "m"}, {1, 0, "100%"}} {
		if got := p.as(x.user, "helper").inMails(x.words, 9); len(got) != x.found {
			t.Errorf("%d finds %v for %q", x.user, got, x.words)
		}
	}
	if x := p.as(3, "helper").glance(1); x["closed"] != true || x["subject"] != "" {
		t.Error("somebody else sees", x)
	}

	// Erasing a person clears what they wrote.
	if _, e := p.does(1, "admin", func(a *Engine) (Row, error) {
		s := a.main().state.clone()
		a.forget(&s, "persons", 1)
		return nil, a.main().commit(s)
	}); e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal([]any{p.a.state.all("talks"), p.a.state.all("others"), p.a.state.all("emails")})
	if strings.Contains(string(raw), "zoe@") || strings.Contains(string(raw), "More") {
		t.Error("something stays after erasing:", string(raw))
	}
}
