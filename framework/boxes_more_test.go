package binnenkern

import (
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// Whoever sets up mailboxes does not read them, and whoever has one does not
// choose which emails arrive there.
func TestMailboxesStayClosed(t *testing.T) {
	p := openPost(t)
	p.comes("Zoe Ash <zoe@shop.example>", "ben@us.example", "Walrus", "Between us: narwhal")
	read := func(path string) (int, string) {
		w := httptest.NewRecorder()
		p.a.Handler().ServeHTTP(w, httptest.NewRequest("GET", "http://localhost"+path, nil))
		return w.Code, w.Body.String()
	}
	for _, path := range []string{"/api/talks", "/api/talks/1", "/api/others", "/export/talks", "/export/talks?where=tlk_name:has:Walrus", "/export/others", "/export/emails", "/api/commands?q=walrus", "/api/commands?q=narwhal"} {
		code, text := read(path)
		if strings.Contains(text, "narwhal") || strings.Contains(text, "zoe@") || strings.Contains(text, "Walrus") && !strings.Contains(path, "Walrus") {
			t.Errorf("%s shows an administrator (%d) %.400s", path, code, text)
		}
	}
	a := p.as(1, "admin")
	v := view{a: a, cache: map[string][]Row{}}
	if x := v.rows("talks")[0]; x["tlk_name"] != "[masked]" || x["tlk_start"] != "[masked]" {
		t.Error("a page gets", x)
	}
	if a.mentions(a.resource("talks"), p.talk(1), "walrus", 0, false) {
		t.Error("a search finds what is closed")
	}
	for user, title := range map[int]string{1: "Talk #1", 2: "Talk #1"} {
		if got := p.as(user, "admin").readTitle(*a.resource("talks"), p.talk(1)); got != title {
			t.Error("a title says", got)
		}
	}

	sets := func(role string, id int, in Row) error {
		_, e := p.does(2, role, func(a *Engine) (Row, error) {
			full := a.writer()
			s := full.state.clone()
			if id > 0 {
				in["box_version"] = full.state.find("boxes", id)["version"]
			}
			return full.applyOperation(&s, *full.resource("boxes"), id, in, true, "")
		})
		return e
	}
	for _, in := range []Row{{"box_address": "oak@us.example"}, {"box_private": false}, {"box_seen": "1:1"}, {"box_problem": "x"}} {
		if e := sets("helper", 2, in); e == nil || !strings.Contains(e.Error(), "administrator") {
			t.Error("a role sets", in, e)
		}
		if e := sets("admin", 2, in); e != nil {
			t.Error("an administrator cannot set", in, e)
		}
	}
	if e := sets("helper", 2, Row{"box_signature": "Ben"}); e != nil {
		t.Error(e)
	}
	if e := sets("helper", 0, Row{"box_name": "Trap", "box_address": "trap@us.example", "box_share": "nothing"}); e == nil {
		t.Error("a role opens a mailbox")
	}
}

// An email that cannot leave brings its conversation back.
func TestMailboxFailure(t *testing.T) {
	p := openPost(t)
	if _, e := p.writes(1, "helper", "box", "1", "to", "zoe@shop.example", "subject", "Hello", "body", "Hi", "after", "done"); e != nil {
		t.Fatal(e)
	}
	if x := p.talk(1); x["unread"] == true {
		t.Fatal(x)
	}
	id := num(p.a.state.all("emails")[len(p.a.state.all("emails"))-1]["id"])
	if _, e := p.does(1, "admin", func(a *Engine) (Row, error) {
		return nil, a.main().mailChange(id, func(m *mailing, y Row) { y[m.status] = mailFailed })
	}); e != nil {
		t.Fatal(e)
	}
	if x := p.talk(1); x["unread"] != true || x["state"] != "open" || x["ours"] != false || !p.a.post().stuck(1) {
		t.Error("the conversation stays away", x)
	}
	if list := p.as(1, "helper").talksIn(0, "open", 0, 10); len(list) != 1 {
		t.Error("the inbox has", list)
	}
}

// A mailbox with many conversations gives the same pages from the database as
// a short one gives from memory.
func TestMailboxLong(t *testing.T) {
	if os.Getenv("BK_CLOCKS_TEST_DATABASE") == "" {
		t.Skip("needs PostgreSQL")
	}
	p := openPost(t)
	for i := range 40 {
		p.comes(fmt.Sprintf("Person %d <p%d@shop.example>", i, i), []string{"ada@us.example", "sales@us.example", "ben@us.example"}[i%3], fmt.Sprintf("Topic %d", i), "Text")
		id := fmt.Sprint(len(p.a.state.all("talks")))
		var e error
		switch i % 5 {
		case 1:
			_, e = p.step([]int{1, 1, 2}[i%3], "do", "done", "id", id)
		case 2:
			_, e = p.step([]int{1, 1, 2}[i%3], "do", "later", "id", id, "until", p.at.Add(time.Duration(3+i%7)*time.Hour).Format("2006-01-02T15:04"))
		case 3:
			_, e = p.step([]int{1, 1, 2}[i%3], "do", "take", "id", id)
		}
		if e != nil {
			t.Fatal(i, e)
		}
	}
	p.at = p.at.Add(5 * time.Hour)
	pages := func() string {
		out := ""
		for user := 1; user < 4; user++ {
			a := p.as(user, "helper")
			for _, view := range talkViews {
				for _, box := range []int{0, 1, 3} {
					for from := 0; from < 20; from += 6 {
						out += fmt.Sprintln(user, view, box, from)
						for _, x := range a.talksIn(box, view, from, 6) {
							out += fmt.Sprintln(x["id"], a.around(box, view, num(x["id"])))
						}
					}
				}
			}
			for _, x := range a.mailboxes() {
				out += fmt.Sprintln(x)
			}
			out += fmt.Sprintln(len(a.inMails("topic", 50)))
		}
		return out
	}
	near := pages()
	o := p.a.opt
	p.a.Close()
	o.KeepRows = -1
	b, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	p.a = b
	if b.state.distant("talks") == nil {
		t.Fatal("the list is not long")
	}
	if away := pages(); away != near {
		x, y := strings.Split(near, "\n"), strings.Split(away, "\n")
		for i := range x {
			if i >= len(y) || x[i] != y[i] {
				t.Fatalf("line %d: %q, and from the database %q", i, x[i], y[min(i, len(y)-1)])
			}
		}
	}
}
