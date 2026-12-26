package binnenkern

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"
)

// Trials of what a mail server can do wrong, many of them at random.

func (p *bothSides) try()                 { p.a.collect(context.Background(), p.b) }
func (p *bothSides) has(name string) bool { return p.counts()["About "+name] == 1 }

// counts tells how often each email is here.
func (p *bothSides) counts() map[string]int {
	out := map[string]int{}
	for _, x := range p.a.state.all("emails") {
		out[argString(x, "subject")]++
	}
	return out
}

// box is what is kept about the mailbox.
func (p *bothSides) box() string {
	x := p.a.state.find("boxes", 1)
	return fmt.Sprintf("seen %v, problem %v", x["seen"], x["problem"])
}

// restart forgets what a server forgets when it starts again.
func (p *bothSides) restart() {
	w := &p.a.boxWork
	w.mu.Lock()
	w.bad, w.paused, w.steady, w.copies, w.turn, w.done = nil, nil, nil, nil, nil, nil
	w.mu.Unlock()
}

// treats says how the server answers a command: as it should, NO, cut or empty.
func (p *bothSides) treats(how func(c string) string) {
	var away []*bothMail
	var from *bothFolder
	h := p.h
	h.Lock()
	defer h.Unlock()
	h.before = func(c string) {
		h.Lock()
		defer h.Unlock()
		if from != nil {
			from.list = append(away, from.list...)
			from, away = nil, nil
		}
		h.refuse, h.cutFirst = "", ""
		switch how(c) {
		case "NO":
			h.refuse = c
		case "cut":
			h.cutFirst = c
		case "empty":
			n := parseID(strings.Fields(c)[2])
			for _, f := range h.folders {
				if f.name != "INBOX" {
					continue
				}
				for i, x := range f.list {
					if x.id == n {
						// everything up to it goes, so the order stays
						away, from = append([]*bothMail{}, f.list[:i+1]...), f
						f.list = f.list[i+1:]
						return
					}
				}
			}
		}
	}
}

// Whatever goes wrong, in the end every email is here once.
func TestMailboxRandom(t *testing.T) {
	for seed := range int64(randomRounds()) {
		r := rand.New(rand.NewSource(seed))
		p := openBoth(t, "MOVE UIDPLUS")
		p.h.steady = r.Intn(2) == 0
		n := 0
		add := func(k int) {
			for range k {
				f := []string{"INBOX", "INBOX", "INBOX", "Verzonden", "Archief"}[r.Intn(5)]
				if r.Intn(6) == 0 {
					p.h.Lock()
					p.h.add(p.h.in(f), fmt.Sprintf("From: Zoe <zoe@acme.example>\r\nTo: ada@us.example\r\nSubject: About e%d\r\nDate: Mon, 14 Dec 2026 08:00:00 +0000\r\n\r\nx%d\r\n", n, n), true)
					p.h.Unlock()
				} else {
					p.h.put(f, fmt.Sprint("e", n), r.Intn(2) == 0)
				}
				n++
			}
		}
		add(r.Intn(6))
		poison := map[string]string{}
		for range 2 + r.Intn(30) {
			if r.Intn(2) == 0 {
				add(1 + r.Intn(3))
			}
			for range r.Intn(2) {
				poison[fmt.Sprintf("UID FETCH %d ", 1+r.Intn(12))] = []string{"NO", "cut"}[r.Intn(2)]
			}
			if r.Intn(12) == 0 {
				p.h.Lock()
				f := p.h.in([]string{"INBOX", "Verzonden", "Archief"}[r.Intn(3)])
				f.epoch += 1000
				for i, x := range f.list {
					x.id = i + 1
				}
				f.next = len(f.list) + 1
				p.h.Unlock()
			}
			ctx, cancel := context.WithCancel(context.Background())
			mode, left := r.Intn(6), r.Intn(25)
			dice, worse := rand.New(rand.NewSource(r.Int63())), maps.Clone(poison)
			p.treats(func(c string) string {
				left--
				if mode == 0 && left == 0 {
					cancel()
				}
				if mode == 1 && strings.HasPrefix(c, "UID FETCH") {
					return []string{"NO", "cut"}[dice.Intn(2)]
				}
				if mode == 2 && dice.Intn(5) == 0 && c != "" {
					return []string{"NO", "cut"}[dice.Intn(2)]
				}
				for k, v := range worse {
					if strings.HasPrefix(c, k) {
						return v
					}
				}
				return ""
			})
			p.a.collect(ctx, p.b)
			cancel()
			if r.Intn(5) == 0 {
				p.restart()
			}
			p.at = p.at.Add(time.Duration(1+r.Intn(20)) * time.Minute)
		}
		p.treats(func(string) string { return "" })
		for range 8 {
			p.at = p.at.Add(65 * time.Minute)
			p.try()
		}
		got, miss := p.counts(), ""
		for i := range n {
			if k := got[fmt.Sprint("About e", i)]; k != 1 {
				miss += fmt.Sprintf(" e%d:%d", i, k)
			}
		}
		if miss != "" || strings.Contains(p.box(), "=") {
			t.Error("seed", seed, "of", n, miss, p.box())
		}
	}
}

// With a database each part takes longer.
func randomRounds() int {
	if os.Getenv("BK_CLOCKS_TEST_DATABASE") != "" {
		return 6
	}
	return 80
}

// A server that says yes and gives nothing is asked again.
func TestMailboxEmptyAnswer(t *testing.T) {
	for _, what := range []string{"HEADER", "BODY.PEEK[])"} {
		p := openBoth(t, "MOVE")
		p.h.put("INBOX", "a", true)
		p.round()
		p.h.put("INBOX", "b", true)
		p.h.put("INBOX", "c", true)
		p.treats(func(c string) string {
			if strings.HasPrefix(c, "UID FETCH 2 ") && strings.Contains(c, what) {
				return "empty"
			}
			return ""
		})
		p.try()
		p.treats(func(string) string { return "" })
		for range 5 {
			p.at = p.at.Add(time.Hour)
			p.try()
		}
		if !p.has("b") || !p.has("c") || strings.Contains(p.box(), "could not") {
			t.Error(what, p.counts(), p.box())
		}
	}
}

// Many bad emails in a row keep neither later emails nor other folders waiting.
func TestMailboxBadRow(t *testing.T) {
	for _, how := range []string{"NO", "cut"} {
		for _, k := range []int{1, 5, 8} {
			p := openBoth(t, "MOVE UIDPLUS")
			p.h.put("INBOX", "a", true)
			p.h.put("INBOX", "keep", false)
			p.round()
			for i := range k {
				p.h.put("INBOX", fmt.Sprint("bad", i), true)
			}
			heal := false
			p.treats(func(c string) string {
				if !heal {
					for i := range k {
						if strings.HasPrefix(c, fmt.Sprintf("UID FETCH %d (UID FLAGS BODY.PEEK[])", 3+i)) {
							return how
						}
					}
				}
				return ""
			})
			for i := range 60 {
				p.h.put("INBOX", fmt.Sprint("n", i), true)
				p.try()
				p.at = p.at.Add(time.Minute)
			}
			p.h.put("Verzonden", "phone", true)
			p.h.reads("keep", true)
			for range 3 {
				p.try()
				p.at = p.at.Add(time.Minute)
			}
			n := 0
			for i := range 60 {
				if p.has(fmt.Sprint("n", i)) {
					n++
				}
			}
			if n != 60 || !p.has("phone") || p.about("keep")["unread"] == true || !strings.Contains(p.box(), fmt.Sprintf("(%d)", k)) {
				t.Error(how, k, "bad: others", n, "sent", p.has("phone"), "unread", p.about("keep")["unread"], p.box())
			}
			heal = true
			for range 10 {
				p.at = p.at.Add(65 * time.Minute)
				p.try()
			}
			if len(p.a.state.all("emails")) != 63+k || strings.Contains(p.box(), "could not") {
				t.Error(how, k, "healed:", len(p.a.state.all("emails")), p.box())
			}
		}
	}
}

// One bad email at the end does not stop the comparing.
func TestMailboxBadLast(t *testing.T) {
	for _, moved := range []bool{false, true} {
		p := openBoth(t, "MOVE UIDPLUS")
		p.h.put("INBOX", "keep", false)
		p.h.put("INBOX", "a", true)
		p.round()
		if moved {
			p.h.moves("a", "Archief")
			p.round()
		}
		p.h.put("INBOX", "bad", true)
		p.treats(func(c string) string {
			if strings.HasPrefix(c, "UID FETCH 3 ") {
				return "NO"
			}
			return ""
		})
		p.h.reads("keep", true)
		p.h.put("Verzonden", "phone", true)
		for range 10 {
			p.try()
			p.at = p.at.Add(time.Minute)
		}
		if !p.has("phone") || p.about("keep")["unread"] == true {
			t.Error("moved", moved, p.counts(), p.box())
		}
	}
}

// An email that cannot be saved here waits until it can.
func TestMailboxNotSaved(t *testing.T) {
	dsn := os.Getenv("BK_CLOCKS_TEST_DATABASE")
	if dsn == "" {
		t.Skip()
	}
	db, _ := sql.Open("pgx", dsn)
	defer db.Close()
	for _, both := range []bool{true, false} {
		p := openBoth(t, "MOVE")
		p.b.Both = both
		p.h.put("INBOX", "a", true)
		p.round()
		var schema, table string
		if e := db.QueryRow(`SELECT table_schema,table_name FROM information_schema.columns WHERE column_name LIKE '%subject' AND table_name LIKE '%eml%' AND table_schema NOT LIKE 'pg%' LIMIT 1`).Scan(&schema, &table); e != nil {
			t.Fatal(e)
		}
		if _, e := db.Exec(fmt.Sprintf(`CREATE FUNCTION %q.zz() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'disk full'; END$$; CREATE TRIGGER zz BEFORE INSERT ON %q.%q FOR EACH ROW EXECUTE FUNCTION %q.zz()`, schema, schema, table, schema)); e != nil {
			t.Fatal(e)
		}
		p.h.put("INBOX", "b", true)
		p.h.put("INBOX", "c", true)
		for range 8 {
			p.try()
			p.at = p.at.Add(time.Minute)
		}
		db.Exec(fmt.Sprintf(`DROP TRIGGER zz ON %q.%q; DROP FUNCTION %q.zz()`, schema, table, schema))
		for range 5 {
			p.try()
			p.at = p.at.Add(time.Hour)
		}
		if !p.has("b") || !p.has("c") || strings.Contains(p.box(), "could not") {
			t.Error("both", both, p.counts(), p.box())
		}
	}
}

// What is older than the days stays there, also after the first round.
func TestMailboxQuiet(t *testing.T) {
	for _, both := range []bool{true, false} {
		p := openBoth(t, "MOVE")
		p.b.Both, p.b.Days = both, 1
		for i := range 20 {
			p.h.put("INBOX", fmt.Sprint("old", i), false)
			p.h.put("Verzonden", fmt.Sprint("sent", i), true)
		}
		p.round()
		p.round()
		p.h.put("INBOX", "new", false)
		p.round()
		if n := len(p.a.state.all("emails")); n != 1 || !p.has("new") {
			t.Error("both", both, n, p.box())
		}
	}
}

// A folder that is away now and then is not gone.
func TestMailboxFolderFlaps(t *testing.T) {
	p := openBoth(t, "MOVE")
	p.h.steady = true
	p.h.put("INBOX", "a", true)
	p.round()
	p.h.moves("a", "Projects/Roof")
	p.round()
	p.round()
	for i := range 8 {
		p.h.Lock()
		p.h.in("Projects/Roof").name = "hidden\x01"
		p.h.Unlock()
		p.round()
		s := p.about("a")["state"]
		p.h.Lock()
		p.h.in("hidden\x01").name = "Projects/Roof"
		p.h.Unlock()
		for range 5 {
			p.round()
		}
		if s != "done" || p.about("a")["state"] != "done" {
			t.Error("away for one round, time", i+1, ":", s, "afterwards", p.about("a")["state"])
		}
	}
	// Away for long, and back as it was.
	p.h.Lock()
	p.h.in("Projects/Roof").name = "hidden\x01"
	p.h.Unlock()
	for range 9 {
		p.round()
	}
	p.h.Lock()
	p.h.in("hidden\x01").name = "Projects/Roof"
	p.h.Unlock()
	was := p.about("a")["state"]
	p.round()
	p.round()
	if was != "trash" || p.about("a")["state"] != "done" {
		t.Error("away for long:", was, "and back:", p.about("a")["state"])
	}
}

// An email that somebody reads and moves from one own folder to another.
func TestMailboxSealedMove(t *testing.T) {
	if os.Getenv("BK_CLOCKS_TEST_DATABASE") == "" {
		t.Skip()
	}
	for _, seal := range []bool{true, false} {
		p := openBoth(t, "MOVE")
		p.h.steady = true
		p.h.Lock()
		p.h.folders = append(p.h.folders, &bothFolder{name: "Zed", epoch: 900, next: 5})
		p.h.Unlock()
		p.h.put("INBOX", "a", false)
		p.round()
		if seal {
			o := p.a.opt
			p.a.Close()
			o.InitDatabase, o.PrivacyKey = false, bytes.Repeat([]byte{7}, 32)
			first := o
			first.Protect = true
			x, e := Open(first)
			if e != nil {
				t.Fatal(e)
			}
			x.Close()
			o.KeepRows = -1
			a, e := Open(o)
			if e != nil {
				t.Fatal(e)
			}
			t.Cleanup(func() { a.Close() })
			a.stopMail()
			<-a.mailDone
			a.stopBoxes()
			<-a.boxesDone
			a.stopBoxes = nil
			p.a = a
		}
		p.h.moves("a", "Projects/Roof")
		p.round()
		p.round()
		p.round()
		p.h.reads("a", true)
		p.h.moves("a", "Zed")
		for range 6 {
			p.round()
		}
		if p.about("a")["unread"] == true {
			t.Error("read and moved there, encrypted:", seal)
		}
	}
}
