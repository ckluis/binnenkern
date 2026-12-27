package binnenkern

import (
	"context"
	"fmt"
	"math/rand"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Two servers on one database that work for the same mailbox.

// another opens one more server on the same database.
func (p *bothSides) another() *Engine {
	p.t.Helper()
	o := p.a.opt
	o.InitDatabase = false
	a, e := Open(o)
	if e != nil {
		p.t.Fatal(e)
	}
	p.t.Cleanup(func() { a.Close() })
	a.stopMail()
	<-a.mailDone
	a.stopBoxes()
	<-a.boxesDone
	a.stopBoxes = nil
	return a
}

// off breaks the connection that holds the lock, as when a server is cut off.
func (p *bothSides) off(a *Engine) {
	a.boxLocks.mu.Lock()
	conn := a.boxLocks.conn
	var pid int
	if conn != nil {
		if e := conn.QueryRowContext(context.Background(), "SELECT pg_backend_pid()").Scan(&pid); e != nil {
			p.t.Error(e)
		}
	}
	a.boxLocks.mu.Unlock()
	if conn == nil {
		return
	}
	a.db.Exec("SELECT pg_terminate_backend($1)", pid)
	for range 100 {
		n := 0
		if a.db.QueryRow("SELECT count(*) FROM pg_stat_activity WHERE pid=$1", pid).Scan(&n); n == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	p.t.Error("the connection is still there")
}
func twoServers(t *testing.T, can string) (*bothSides, [2]*Engine) {
	t.Helper()
	if os.Getenv("BK_CLOCKS_TEST_DATABASE") == "" {
		t.Skip()
	}
	p := openBoth(t, can)
	return p, [2]*Engine{p.a, p.another()}
}

// fresh takes over what the other server saved.
func (p *bothSides) fresh() {
	p.t.Helper()
	release, e := p.a.acquire(false)
	if e != nil {
		p.t.Fatal(e)
	}
	release()
}

// Whatever happens to two servers, each email is here once, leaves once, is once
// in the folder with what was sent, and nobody's change is undone.
func TestMailboxServersRandom(t *testing.T) {
	rounds := 25
	if v := parseID(os.Getenv("BK_ROUNDS")); v > 0 {
		rounds = v
	}
	stops := 0
	for seed := range int64(rounds) {
		r := rand.New(rand.NewSource(seed))
		can := []string{"MOVE UIDPLUS", "UIDPLUS", "MOVE"}[r.Intn(3)]
		p, both := twoServers(t, can)
		p.h.steady = r.Intn(2) == 0
		n, letters := 0, 0
		var free []string
		want, wrote := map[string]string{}, map[string]string{}
		pick := func() string {
			for i, name := range free {
				for _, x := range p.a.state.all("talks") {
					if x["name"] == "About "+name {
						free = append(free[:i:i], free[i+1:]...)
						return name
					}
				}
			}
			return ""
		}
		// People and phones change something. A person can change their mind.
		var mind []string
		change := func() {
			p.a = both[r.Intn(2)]
			p.fresh()
			if len(mind) > 0 && r.Intn(2) == 0 {
				i, do := r.Intn(len(mind)), []string{"done", "trash", "open"}[r.Intn(3)]
				p.does2(mind[i], "do", do)
				want[mind[i]] = do
				return
			}
			name := pick()
			if name == "" {
				return
			}
			switch r.Intn(6) {
			case 0:
				p.does2(name, "do", "done")
				want[name], mind = "done", append(mind, name)
			case 1:
				p.does2(name, "do", "trash")
				want[name], mind = "trash", append(mind, name)
			case 2:
				p.h.reads(name, true)
				want[name] = "read"
			case 3:
				p.h.moves(name, "Archief")
				want[name] = "done"
			case 4:
				p.h.moves(name, "Prullenbak")
				want[name] = "trash"
			case 5:
				if _, e := p.writes(1, "helper", "about", fmt.Sprint("talks/", p.about(name)["id"]), "to", "zoe@acme.example", "subject", "Re: About "+name, "body", "To "+name); e != nil {
					t.Fatal(e)
				}
				letters++
				wrote[name] = "sent"
			}
		}
		// Both send at the same time.
		send := func() {
			var all sync.WaitGroup
			for _, a := range both {
				all.Go(func() {
					for {
						if sent, e := a.mailNext(context.Background(), p.at); e != nil || !sent {
							return
						}
					}
				})
			}
			all.Wait()
		}
		for range 6 + r.Intn(14) {
			for range r.Intn(4) {
				name := fmt.Sprint("e", n)
				p.h.put("INBOX", name, false)
				free = append(free, name)
				n++
			}
			for range r.Intn(3) {
				change()
			}
			send()
			first := r.Intn(2)
			switch r.Intn(5) {
			case 0:
				// One stops, and starts again later.
				both[first].Close()
				p.a = both[1-first]
				both[first] = p.another()
			case 1:
				// Both at once.
				var all sync.WaitGroup
				for _, a := range both {
					all.Go(func() { a.collect(context.Background(), p.b) })
				}
				all.Wait()
			case 2:
				// One stops right after a change there, and nobody hears of it.
				p.h.Lock()
				p.h.cut = []string{"UID STORE", "UID MOVE", "UID COPY", "UID EXPUNGE", "APPEND"}[r.Intn(5)]
				cut := p.h.cut
				ctx, cancel := context.WithCancel(context.Background())
				p.h.before = func(c string) {
					if strings.HasPrefix(c, cut) {
						cancel()
					}
				}
				p.h.Unlock()
				both[first].collect(ctx, p.b)
				cancel()
				p.h.Lock()
				p.h.before, p.h.cut = nil, ""
				p.h.Unlock()
				both[first].Close()
				p.a = both[1-first]
				both[first] = p.another()
				change()
			case 3:
				// One stands still in the middle, and the other takes over. Then
				// the first one goes on, or it never does.
				left, busy, gone := r.Intn(40), false, r.Intn(2) == 0
				ctx, cancel := context.WithCancel(context.Background())
				p.h.Lock()
				p.h.before = func(c string) {
					p.h.Lock()
					if busy || strings.HasPrefix(c, "UID STORE") || strings.HasPrefix(c, "UID MOVE") || strings.HasPrefix(c, "UID COPY") || strings.HasPrefix(c, "UID EXPUNGE") || strings.HasPrefix(c, "APPEND") {
						p.h.Unlock()
						return
					}
					if left--; left >= 0 {
						p.h.Unlock()
						return
					}
					busy = true
					p.h.Unlock()
					stops++
					p.off(both[first])
					for range 1 + r.Intn(3) {
						both[1-first].collect(context.Background(), p.b)
						if r.Intn(2) == 0 {
							change()
						}
					}
					if gone {
						cancel()
						p.h.Lock()
						p.h.cutFirst = c
						p.h.Unlock()
					}
				}
				p.h.Unlock()
				both[first].collect(ctx, p.b)
				cancel()
				p.h.Lock()
				p.h.before, p.h.cutFirst = nil, ""
				p.h.Unlock()
				if gone {
					both[first].Close()
					p.a = both[1-first]
					both[first] = p.another()
				}
			default:
				both[first].collect(context.Background(), p.b)
			}
			p.at = p.at.Add(time.Duration(1+r.Intn(4)) * time.Minute)
		}
		send()
		for i := range 8 {
			p.at = p.at.Add(65 * time.Minute)
			both[i%2].collect(context.Background(), p.b)
		}
		p.a = both[seed%2]
		p.fresh()
		wrong := func(format string, v ...any) {
			t.Errorf("seed %d (%s): %s, %s", seed, can, fmt.Sprintf(format, v...), p.box())
		}
		got := p.counts()
		for i := range n {
			name := fmt.Sprint("e", i)
			if got["About "+name] != 1 {
				wrong("%s is here %d times", name, got["About "+name])
				continue
			}
			x, there := p.about(name), p.h.find(name)
			state, folder := "open", "INBOX new"
			unread := true
			switch want[name] {
			case "done":
				state, folder, unread = "done", "Archief", x["unread"] == true
			case "trash":
				state, folder, unread = "trash", "Prullenbak", x["unread"] == true
			case "read":
				folder, unread = "INBOX", false
			case "open":
				folder, unread = "INBOX", x["unread"] == true
			}
			if wrote[name] != "" {
				if got["Re: About "+name] != 1 {
					wrong("the answer to %s is here %d times", name, got["Re: About "+name])
				}
				unread, folder = x["unread"] == true, strings.TrimSuffix(folder, " new")
				there = strings.TrimSuffix(there, " new")
			}
			if x["state"] != state || x["unread"] != unread || there != folder && there != folder+" new" || want[name] == "read" && there != "INBOX" {
				wrong("%s after %q: here %v, unread %v, there %q", name, want[name], x["state"], x["unread"], there)
			}
		}
		if out, _ := filepath.Glob(filepath.Join(p.out, "*.eml")); len(out) != letters {
			wrong("%d letters left, not %d", len(out), letters)
		}
		p.h.Lock()
		if k := len(p.h.in("Verzonden").list); k != letters {
			wrong("%d in the folder with what was sent, not %d", k, letters)
		}
		p.h.Unlock()
		both[0].Close()
		both[1].Close()
	}
	if stops == 0 {
		t.Error("nobody stood still")
	}
}

// A server that stood still saw something before the other one took over. What
// it writes down then undoes nothing.
func TestMailboxOldNews(t *testing.T) {
	p, both := twoServers(t, "MOVE UIDPLUS")
	p.h.steady = true
	p.h.put("INBOX", "a", true)
	p.round()
	p.round()
	p.h.reads("a", false)
	seen := false
	p.h.before = func(c string) {
		if c == "UID SEARCH UNSEEN" {
			seen = true
		} else if seen && c == "UID SEARCH UNDELETED" {
			p.h.Lock()
			p.h.before = nil
			p.h.Unlock()
			p.off(both[0])
			p.a = both[1]
			p.round()
			if p.about("a")["unread"] != true {
				t.Error("not unread")
			}
			p.does2("a", "do", "read")
			p.round()
			p.round()
			p.same("the other one", "a", "open", false, "INBOX")
		}
	}
	both[0].collect(context.Background(), p.b)
	if p.a != both[1] {
		t.Fatal("nobody stood still")
	}
	for range 4 {
		both[1].collect(context.Background(), p.b)
		both[0].collect(context.Background(), p.b)
	}
	p.fresh()
	p.same("in the end", "a", "open", false, "INBOX")
	// How far it was read does not go back either.
	was := p.box()
	lock := both[0].onlyOne(p.b)
	if lock != nil || both[0].boxNote(1, "+old", "x", &boxLock{&both[0].boxLocks, nil, 1}) != nil {
		t.Error("both have the mailbox")
	}
	if p.fresh(); p.box() != was {
		t.Error("written over:", p.box())
	}
}

// What a server remembers is worth nothing after another one worked on the
// mailbox.
func TestMailboxOldMemory(t *testing.T) {
	p, both := twoServers(t, "MOVE")
	p.h.steady = true
	p.h.put("INBOX", "a", true)
	p.round()
	p.h.moves("a", "Projects/Roof")
	for range 3 {
		p.round()
	}
	p.same("moved", "a", "done", false, "Projects/Roof")
	// The first one stands still while the folder is away for long.
	p.off(both[0])
	name := func(from, to string) {
		p.h.Lock()
		p.h.in(from).name = to
		p.h.Unlock()
	}
	name("Projects/Roof", "hidden\x01")
	p.a = both[1]
	for range 9 {
		p.round()
	}
	if p.about("a")["state"] != "trash" {
		t.Fatal("away:", p.about("a")["state"])
	}
	name("hidden\x01", "Projects/Roof")
	both[1].Close()
	p.a = both[0]
	for range 3 {
		p.round()
	}
	if p.about("a")["state"] != "done" {
		t.Error("the folder is back:", p.about("a")["state"])
	}
}

// A server that cannot reach the mailbox leaves it to one that can.
func TestMailboxServersReach(t *testing.T) {
	p, both := twoServers(t, "MOVE")
	p.round()
	if both[1].collect(context.Background(), p.b); both[1].boxLocks.conn != nil {
		t.Error("both have the mailbox")
	}
	p.h.put("INBOX", "a", true)
	away := p.b
	away.IMAP = "127.0.0.1:1"
	if both[0].collect(context.Background(), away) == nil {
		t.Error("it reached it")
	}
	p.a = both[1]
	if p.round(); !p.has("a") {
		t.Error("nobody reads the mailbox")
	}
	// And when that one stops, the first one has it.
	p.h.put("INBOX", "b", true)
	both[1].Close()
	p.a = both[0]
	// PostgreSQL needs a moment to see that a connection is gone.
	for n := 0; n < 50 && !p.has("b"); n++ {
		time.Sleep(20 * time.Millisecond)
		p.round()
	}
	if !p.has("b") {
		t.Error("nobody took over")
	}
}

// An email whose sender stopped halfway is never sent again by itself, and a
// provider that gives it another name still has it once.
func TestMailboxServersSend(t *testing.T) {
	p, both := twoServers(t, "MOVE UIDPLUS")
	p.h.put("INBOX", "a", true)
	p.round()
	write := func() {
		if _, e := p.writes(1, "helper", "about", fmt.Sprint("talks/", p.about("a")["id"]), "to", "zoe@acme.example", "subject", "Re: About a", "body", "x"); e != nil {
			t.Fatal(e)
		}
	}
	left := func() int { out, _ := filepath.Glob(filepath.Join(p.out, "*.eml")); return len(out) }
	write()
	p.at = p.at.Add(time.Minute)
	l, e := both[0].claimMail(p.at)
	if e != nil || l == nil {
		t.Fatal(l, e)
	}
	if sent, e := both[1].mailNext(context.Background(), p.at); sent || e != nil {
		t.Error("the other one sends it too", e)
	}
	p.at = p.at.Add(11 * time.Minute)
	both[1].mailNext(context.Background(), p.at)
	if both[1].mailNext(context.Background(), p.at.Add(time.Hour)); left() != 0 {
		t.Error("sent again")
	}
	// The next one arrives in the folder, and the server stops before it knows.
	write()
	p.at = p.at.Add(time.Minute)
	both[1].mailNext(context.Background(), p.at)
	p.at = p.at.Add(5 * time.Minute)
	p.h.Lock()
	p.h.cut = "APPEND"
	p.h.Unlock()
	both[0].collect(context.Background(), p.b)
	p.off(both[0])
	p.h.Lock()
	list := p.h.in("Verzonden").list
	if len(list) == 1 {
		i := strings.Index(list[0].raw, "Message-ID: <")
		j := strings.Index(list[0].raw[i:], ">")
		list[0].raw = list[0].raw[:i] + "Message-ID: <renamed@provider.example" + list[0].raw[i+j:]
	}
	p.h.Unlock()
	for range 3 {
		both[1].collect(context.Background(), p.b)
		p.at = p.at.Add(5 * time.Minute)
	}
	p.h.Lock()
	defer p.h.Unlock()
	if n := len(p.h.in("Verzonden").list); n != 1 || left() != 1 {
		t.Error(n, "in the folder,", left(), "left")
	}
}

// A server that stands still while it sends finds later that others went on.
func TestMailLateSender(t *testing.T) {
	for _, k := range []struct {
		do      string
		arrived bool
		letters int
		status  string
	}{{"", false, 0, mailFailed}, {"", true, 0, mailSent}, {"retry", false, 1, mailSent}, {"retry", true, 1, mailSent}, {"cancel", false, 0, mailCanceled}, {"cancel", true, 0, mailSent}} {
		p, both := twoServers(t, "MOVE UIDPLUS")
		p.h.put("INBOX", "a", true)
		p.round()
		if _, e := p.writes(1, "helper", "about", "talks/1", "to", "zoe@acme.example", "subject", "Re: About a", "body", "x"); e != nil {
			t.Fatal(e)
		}
		p.at = p.at.Add(time.Minute)
		l, e := both[0].claimMail(p.at)
		if l == nil || e != nil {
			t.Fatal(l, e)
		}
		p.a = both[1]
		p.at = p.at.Add(11 * time.Minute)
		both[1].mailNext(context.Background(), p.at)
		if k.do != "" {
			if _, e := p.does(1, "helper", func(a *Engine) (Row, error) {
				return a.email(url.Values{"do": {k.do}, "id": {fmt.Sprint(l.id)}})
			}); e != nil {
				t.Fatal(e)
			}
			p.at = p.at.Add(time.Minute)
			both[1].mailNext(context.Background(), p.at)
		}
		var sent error
		if !k.arrived {
			sent = &mailFault{"The connection to the mail server broke off.", true}
		}
		if e := both[0].settleMail(l, sent, p.at); e != nil {
			t.Error(e)
		}
		for range 5 {
			p.at = p.at.Add(10 * time.Minute)
			both[1].mailNext(context.Background(), p.at)
		}
		p.fresh()
		out, _ := filepath.Glob(filepath.Join(p.out, "*.eml"))
		if x := p.a.state.find("emails", l.id); x["status"] != k.status || len(out) != k.letters {
			t.Errorf("%+v: %v, %d letters", k, x["status"], len(out))
		}
		both[0].Close()
		both[1].Close()
	}
}

// Something was done there, the server stopped before it knew, and a person
// wants it otherwise by now.
func TestMailboxChangedMind(t *testing.T) {
	for _, can := range []string{"MOVE UIDPLUS", "UIDPLUS", "UIDPLUS copy"} {
		for _, k := range []struct {
			command, first, then string
			read                 bool
			state, there         string
		}{{"UID STORE", "read", "unread", false, "open", "INBOX new"}, {"MOVE", "done", "open", true, "open", "INBOX"}, {"MOVE", "trash", "open", true, "open", "INBOX"}, {"MOVE", "done", "trash", true, "trash", "Prullenbak"}, {"MOVE", "done", "done", true, "done", "Archief"}} {
			for _, servers := range []bool{true, false} {
				p, both := twoServers(t, strings.TrimSuffix(can, " copy"))
				p.h.steady = servers
				p.h.put("INBOX", "a", k.read)
				p.round()
				p.does2("a", "do", k.first)
				command := k.command
				if command == "MOVE" {
					command = map[bool]string{true: "UID MOVE", false: "UID EXPUNGE"}[strings.HasPrefix(can, "MOVE")]
					if strings.HasSuffix(can, "copy") {
						command = "UID COPY" // The copy is there, and the email is still where it was.
					}
				}
				ctx, cancel := context.WithCancel(context.Background())
				p.h.Lock()
				p.h.cut = command
				p.h.before = func(c string) {
					if strings.HasPrefix(c, command) {
						p.h.Lock()
						p.h.before = nil
						p.h.Unlock()
						if servers {
							p.off(both[0])
						}
						cancel()
					}
				}
				p.h.Unlock()
				both[0].collect(ctx, p.b)
				cancel()
				if servers {
					p.a = both[1]
				}
				p.fresh()
				if there := p.h.find("a"); there == map[bool]string{true: "INBOX", false: "INBOX new"}[k.read] {
					t.Error("nothing was done there")
				}
				if k.then != k.first {
					p.does2("a", "do", k.then)
				}
				for range 4 {
					p.at = p.at.Add(time.Minute)
					p.a.collect(context.Background(), p.b)
				}
				p.fresh()
				p.same(fmt.Sprint(can, " ", k.first, " then ", k.then, " ", servers), "a", k.state, !k.read, k.there)
				if x := p.a.state.find("copies", 1); x["want"] != nil {
					t.Error("still to do:", x["want"])
				}
				both[0].Close()
				both[1].Close()
			}
		}
	}
}

// Of two things to do there, only the first one works.
func TestMailboxHalfDone(t *testing.T) {
	p := openBoth(t, "MOVE UIDPLUS")
	p.h.put("INBOX", "a", false)
	p.round()
	p.does2("a", "do", "read")
	p.does2("a", "do", "done")
	p.h.refuse = "UID MOVE"
	p.try()
	if p.h.find("a") != "INBOX" {
		t.Fatal("there:", p.h.find("a"))
	}
	p.does2("a", "do", "unread")
	p.h.refuse = ""
	for range 4 {
		p.at = p.at.Add(time.Hour)
		p.try()
	}
	if p.about("a")["unread"] != true || !strings.HasSuffix(p.h.find("a"), " new") {
		t.Error("unread again:", p.about("a"), p.h.find("a"))
	}
}

// The first server stands still between the command and the text of an email.
func TestMailboxLateText(t *testing.T) {
	p, both := twoServers(t, "MOVE UIDPLUS")
	p.h.put("INBOX", "a", true)
	p.round()
	if _, e := p.writes(1, "helper", "about", "talks/1", "to", "zoe@acme.example", "subject", "Re: About a", "body", "x"); e != nil {
		t.Fatal(e)
	}
	p.leaves()
	p.at = p.at.Add(5 * time.Minute)
	p.h.before = func(c string) {
		if strings.HasPrefix(c, "APPEND") {
			p.h.Lock()
			p.h.before = nil
			p.h.Unlock()
			p.off(both[0])
			both[1].collect(context.Background(), p.b)
		}
	}
	both[0].collect(context.Background(), p.b)
	for range 3 {
		both[1].collect(context.Background(), p.b)
	}
	if n := len(p.h.in("Verzonden").list); n != 1 || p.h.before != nil {
		t.Error("in the sent folder:", n)
	}
}

// Whoever stood still after the question changes nothing there any more.
func TestMailboxLateCommand(t *testing.T) {
	defer func(v time.Duration) { lineTime = v }(lineTime)
	lineTime = 50 * time.Millisecond
	p := openBoth(t, "MOVE")
	p.h.put("INBOX", "a", false)
	for _, wait := range []time.Duration{0, 80 * time.Millisecond} {
		c, e := p.b.openUntil(context.Background(), time.Now().Add(time.Minute), time.Now().Add(time.Minute))
		if e != nil {
			t.Fatal(e)
		}
		c.may = func() error { time.Sleep(wait); return nil }
		if _, e := c.enter("INBOX", true); e != nil {
			t.Fatal(e)
		}
		_, e = c.alter(`UID STORE 1 +FLAGS.SILENT (\Seen)`)
		if want := map[bool]string{true: "INBOX", false: "INBOX new"}[wait == 0]; (e == nil) != (wait == 0) || p.h.find("a") != want {
			t.Error(wait, e, p.h.find("a"))
		}
		p.h.reads("a", false)
		time.Sleep(80 * time.Millisecond)
		if _, e := c.do("NOOP"); (e == nil) != (wait == 0) && wait == 0 {
			t.Error("the line stays closed", e)
		}
		c.conn.Close()
	}
}

// Many bad emails at the end hold up nothing else, on either kind of mailbox.
func TestMailboxBadEnd(t *testing.T) {
	for _, both := range []bool{true, false} {
		for _, how := range []string{"cut", "NO"} {
			for _, k := range []int{1, 4, 9, 22} {
				p := openBoth(t, "MOVE UIDPLUS")
				p.b.Both = both
				p.h.put("INBOX", "a", true)
				p.h.put("INBOX", "keep", false)
				p.round()
				for i := range k {
					p.h.put("INBOX", fmt.Sprint("bad", i), true)
				}
				heal := false
				p.treats(func(c string) string {
					for i := range k {
						if !heal && strings.HasPrefix(c, fmt.Sprintf("UID FETCH %d (UID FLAGS BODY.PEEK[])", 3+i)) {
							return how
						}
					}
					return ""
				})
				p.h.put("Verzonden", "phone", true)
				p.h.reads("keep", true)
				more := func(n int) {
					for range n {
						p.try()
						p.at = p.at.Add(time.Minute)
					}
				}
				more(12)
				if !p.has("phone") || both && p.about("keep")["unread"] == true || !strings.Contains(p.box(), fmt.Sprintf("(%d)", k)) {
					t.Error(both, how, k, "at the end: sent", p.has("phone"), "unread", p.about("keep")["unread"], p.box())
				}
				p.h.put("INBOX", "good", true)
				if more(1); !p.has("good") {
					t.Error(both, how, k, "a good one waits")
				}
				heal = true
				for range 12 {
					p.at = p.at.Add(65 * time.Minute)
					p.try()
				}
				if len(p.a.state.all("emails")) != 4+k || strings.Contains(p.box(), "could not") {
					t.Error(both, how, k, "healed:", len(p.a.state.all("emails")), p.box())
				}
				p.a.Close()
			}
		}
	}
}

// A copy may have been left in the archive, and a phone moves the email there
// itself while that is looked at. It is never removed.
func TestMailboxOnlyCopy(t *testing.T) {
	for _, at := range []string{"UID FETCH", `EXAMINE "Archief"`, `SELECT "Archief"`, "UID STORE"} {
		for nth := range 4 {
			for _, left := range []bool{true, false} {
				p := openBoth(t, "UIDPLUS")
				p.h.put("INBOX", "a", true)
				p.round()
				p.does2("a", "do", "done")
				p.h.Lock()
				p.h.cut = "UID COPY"
				p.h.Unlock()
				p.try()
				if !left { // The connection ended before the copy was made.
					p.h.Lock()
					p.h.in("Archief").list = nil
					p.h.change++
					p.h.Unlock()
				}
				p.does2("a", "do", "open")
				n := 0
				p.h.Lock()
				p.h.cut = ""
				p.h.before = func(c string) {
					if !strings.HasPrefix(c, at) {
						return
					}
					if n++; n == nth+1 {
						p.h.moves("a", "Archief")
					}
				}
				p.h.Unlock()
				for range 5 {
					p.at = p.at.Add(time.Hour)
					p.try()
				}
				if there := p.h.find("a"); there == "" {
					t.Errorf("%s %d, copy left %v: the email is gone", at, nth, left)
				}
				p.a.Close()
			}
		}
	}
}

// Somebody reads an email here and deletes it on a phone within the same minute.
func TestMailboxReadAndMoved(t *testing.T) {
	for _, can := range []string{"MOVE UIDPLUS", "UIDPLUS"} {
		for to, state := range map[string]string{"Prullenbak": "trash", "Archief": "done", "Projecten": "done", "": "trash"} {
			p := openBoth(t, can)
			p.h.Lock()
			p.h.folders = append(p.h.folders, &bothFolder{name: "Projecten", epoch: 500, next: 1})
			p.h.Unlock()
			p.h.put("INBOX", "a", false)
			p.round()
			p.does2("a", "do", "read")
			p.h.moves("a", to)
			for range 4 {
				p.at = p.at.Add(time.Minute)
				p.try()
			}
			p.same(can+" to "+to, "a", state, false, to)
			p.a.Close()
		}
	}
}

// The copy was made before somebody changed whether the email is read.
func TestMailboxCopyReadLater(t *testing.T) {
	for _, read := range []bool{true, false} {
		p := openBoth(t, "UIDPLUS")
		p.h.put("INBOX", "a", read)
		p.round()
		p.does2("a", "do", "done")
		p.h.Lock()
		p.h.cut = "UID COPY"
		p.h.Unlock()
		p.try()
		p.h.Lock()
		p.h.cut = ""
		p.h.Unlock()
		p.does2("a", "do", map[bool]string{true: "unread", false: "read"}[read])
		for range 4 {
			p.at = p.at.Add(time.Hour)
			p.try()
		}
		p.same(fmt.Sprint("read first: ", read), "a", "done", read, "Archief"+map[bool]string{true: " new"}[read])
	}
}
