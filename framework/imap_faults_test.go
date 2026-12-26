package binnenkern

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// far opens the application again with its lists in the database.
func (p *bothSides) far() {
	p.t.Helper()
	if os.Getenv("BK_CLOCKS_TEST_DATABASE") == "" {
		return
	}
	o := p.a.opt
	o.KeepRows, o.InitDatabase = -1, false
	p.a.Close()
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
	if p.a = a; a.state.far("copies") == nil {
		p.t.Fatal("the copies are in memory")
	}
}

// eve sends an email under the name of another one.
func (h *bothHost) eve(folder, name string) *bothMail {
	h.Lock()
	defer h.Unlock()
	return h.add(h.in(folder), "Received: from evil.example\r\n by us.example; delivery 666\r\nFrom: Eve <eve@evil.example>\r\nTo: ada@us.example\r\nSubject: Another one\r\nDate: Mon, 14 Dec 2026 08:00:00 +0000\r\nMessage-ID: <"+name+"@acme.example>\r\n\r\nspam\r\n", false)
}

// original tells where the email of Zoe is.
func (h *bothHost) original(name string) string {
	h.Lock()
	defer h.Unlock()
	for _, f := range h.folders {
		for _, x := range f.list {
			if !x.deleted && strings.Contains(x.raw, "Text of "+name) {
				return f.name
			}
		}
	}
	return ""
}

func TestMailboxSameName(t *testing.T) {
	for _, can := range []string{"MOVE UIDPLUS", "UIDPLUS", ""} {
		t.Run(can, func(t *testing.T) {
			// Another email under the same name in the trash is no copy.
			p := openBoth(t, can)
			p.h.put("INBOX", "a", true)
			p.h.put("INBOX", "b", false)
			p.round()
			p.h.eve("Prullenbak", "a")
			p.does2("a", "do", "trash")
			p.round()
			if at := p.h.original("a"); at != "Prullenbak" {
				t.Error("the original is in", at)
			}
			// Deleting the other one says nothing about ours.
			eve := p.h.eve("INBOX", "b")
			p.round()
			p.h.Lock()
			eve.deleted = true
			p.h.add(p.h.in("Prullenbak"), eve.raw, true)
			p.h.Unlock()
			p.round()
			p.same("the other one deleted", "b", "open", true, "INBOX new, Prullenbak")
			// And it brings no deleted conversation back.
			p.h.eve("INBOX", "a")
			p.round()
			if p.about("a")["state"] != "trash" {
				t.Error("somebody else brings it back")
			}
		})
	}
}

// An answer brings a conversation back, also when a phone has read it first.
func TestMailboxReadAnswer(t *testing.T) {
	for _, do := range []string{"done", "trash"} {
		p := openBoth(t, "MOVE")
		p.h.put("INBOX", "a", true)
		p.round()
		p.does2("a", "do", do)
		p.round()
		p.h.put("INBOX", "b", true, "In-Reply-To: <a@acme.example>")
		p.round()
		p.round()
		if p.about("a")["state"] != "open" || p.h.find("b") != "INBOX" {
			t.Error(do, p.about("a"), p.h.find("b"))
		}
	}
}

// Somebody changes their mind while the change is on its way.
func TestMailboxUndo(t *testing.T) {
	for _, k := range [][3]string{{"UID MOVE", "done", "open"}, {"UID STORE", "read", "unread"}, {"UID MOVE", "trash", "open"}, {"UID MOVE", "done", "trash"}} {
		p := openBoth(t, "MOVE")
		p.h.put("INBOX", "a", k[1] == "done")
		p.round()
		p.does2("a", "do", k[1])
		p.h.before = func(command string) {
			if strings.HasPrefix(command, k[0]) {
				p.h.before = nil
				p.does2("a", "do", k[2])
			}
		}
		p.round()
		p.round()
		want := map[string]string{"open": "INBOX", "unread": "INBOX new", "trash": "Prullenbak"}[k[2]]
		if at := p.h.find("a"); at != want {
			t.Errorf("%v: there %s, here %v", k, at, p.about("a"))
		}
	}
}

// The list of copies says what somebody does with each email.
func TestMailboxCopiesClosed(t *testing.T) {
	p := openBoth(t, "MOVE")
	p.h.put("INBOX", "a", true)
	p.round()
	p.does2("a", "do", "share", "share", "everything")
	id := num(p.about("a")["id"])
	if p.as(3, "helper").conversation(id) == nil {
		t.Fatal("not shared")
	}
	p.does2("a", "do", "trash")
	p.round()
	if p.as(3, "helper").conversation(id) != nil {
		t.Error("a colleague opens what was deleted")
	}
	for _, path := range []string{"/api/copies", "/api/copies/1", "/api/copies?cop_folder=trash", "/api/copies/1/history", "/api/export", "/api/events"} {
		for _, who := range []Identity{{Role: "admin", User: 3}, {Role: "helper", User: 2, Purposes: []string{"help"}}} {
			w, r := httptest.NewRecorder(), httptest.NewRequest("GET", path, nil)
			r.Header.Set("Accept", "application/json")
			p.a.as(who).Handler().ServeHTTP(w, r)
			if b := w.Body.String(); strings.Contains(b, `"trash"`) && strings.Contains(b, "cop_") || strings.Contains(b, `"cop_read":`) {
				t.Errorf("%s %s: %s", path, who.Role, b)
			}
		}
	}
}

// A server may tell of something else before it answers.
func TestMailboxBetween(t *testing.T) {
	for _, both := range []bool{true, false} {
		p := openBoth(t, "MOVE")
		p.b.Both = both
		p.h.put("INBOX", "a", false)
		p.h.between = func(command string) string {
			if strings.HasPrefix(command, "UID FETCH 1 ") {
				return "* 1 FETCH (UID 1 FLAGS (\\Flagged))\r\n"
			}
			return ""
		}
		p.round()
		if p.about("a")["state"] != "open" || both && len(p.a.state.all("copies")) != 1 {
			t.Error("the email is not here")
		}
	}
}

// What cannot be looked at is not deleted.
func TestMailboxUnsure(t *testing.T) {
	p := openBoth(t, "MOVE")
	p.h.put("INBOX", "a", false)
	p.h.put("INBOX", "b", true)
	p.round()
	p.h.moves("a", "Projects/Roof")
	p.h.refuse = `EXAMINE "Projects/Roof"`
	p.round()
	if p.about("a")["state"] != "open" {
		t.Error("not found is not deleted")
	}
	p.h.refuse = ""
	p.round()
	p.same("found later", "a", "done", true, "Projects/Roof new")
	// Other names around it do not hide it, nor does a long name of a folder.
	long := strings.Repeat("Long ", 50)
	p.h.Lock()
	p.h.folders = append(p.h.folders, &bothFolder{name: long, epoch: 500, next: 1})
	for i := range 120 {
		p.h.folders = append(p.h.folders, &bothFolder{name: fmt.Sprintf("Project %03d", i), epoch: 600 + i, next: 1})
	}
	p.h.Unlock()
	for i := range 12 {
		p.h.put(long, fmt.Sprint(i, ".b"), true)
	}
	p.h.moves("b", long)
	p.round()
	p.same("a long name", "b", "done", false, long)
	p.does2("b", "do", "open")
	p.round()
	p.same("back from it", "b", "open", false, "INBOX")
	p.h.moves("b", "Project 119")
	p.round()
	p.same("the last folder", "b", "done", false, "Project 119")
}

// Folders that a person made belong to it as well.
func TestMailboxOwnFolders(t *testing.T) {
	p := openBoth(t, "MOVE")
	p.h.put("INBOX", "a", false)
	p.round()
	p.h.moves("a", "Projects/Roof")
	p.round()
	p.h.reads("a", true)
	p.round()
	p.same("read there", "a", "done", false, "Projects/Roof")
	p.h.moves("a", "Prullenbak")
	p.round()
	p.same("deleted there", "a", "trash", false, "Prullenbak")
	p.h.moves("a", "Projects/Roof")
	p.round()
	p.h.Lock()
	p.h.in("Projects/Roof").name = "Projects/Old"
	p.h.Unlock()
	p.does2("a", "do", "open")
	p.round()
	p.same("another name", "a", "open", false, "INBOX")
}

func TestMailboxWrongFolders(t *testing.T) {
	for _, k := range [][3]string{{"INBOX", ""}, {"", "inbox"}, {"Archief", "archief"}} {
		b := BoxServer{Address: "ada@us.example", IMAP: "127.0.0.1:1", User: "a", Security: "none", Both: true, Archive: k[0], Trash: k[1]}
		if e := (&Mailer{Boxes: []BoxServer{b}}).checkBoxes(); e == nil {
			t.Error(k, "is accepted")
		}
	}
	for _, k := range [][3]string{{"Nope", "", "The mailbox has no folder Nope of its own."}, {"", "Archief", ""}, {"Prullenbak", "", "The mailbox does not say"}} {
		p := openBoth(t, "MOVE")
		p.b.Archive, p.b.Trash = k[0], k[1]
		p.h.put("INBOX", "a", false)
		p.h.put("INBOX", "b", true)
		e := p.a.collect(context.Background(), p.b)
		if e == nil && k[2] != "" || e != nil && !strings.HasPrefix(e.Error(), k[2]) {
			t.Error(k, e)
		}
		p.same("a new one", "a", "open", true, "INBOX new")
		if k[0] == "Nope" {
			// The change waits for the folder.
			p.does2("b", "do", "done")
			for range 6 {
				p.a.collect(context.Background(), p.b)
			}
			p.b.Archive = ""
			p.round()
			p.same("with a folder", "b", "done", false, "Archief")
		}
	}
}

// One change on which the connection ends every time keeps nothing else out.
func TestMailboxPoison(t *testing.T) {
	p := openBoth(t, "MOVE")
	p.h.put("INBOX", "a", true)
	p.h.put("INBOX", "b", true)
	p.round()
	p.does2("a", "do", "done")
	p.does2("b", "do", "done")
	number := p.a.state.find("copies", 1)["number"]
	for i := range 8 {
		p.h.Lock()
		p.h.cutFirst = fmt.Sprintf("UID MOVE %v ", number)
		p.h.Unlock()
		p.h.put("INBOX", fmt.Sprint("n", i), false)
		p.a.collect(context.Background(), p.b)
	}
	if n := len(p.a.state.all("emails")); n != 10 {
		t.Error(n, "of 10 emails came in")
	}
	if at := p.h.find("b"); at != "Archief" {
		t.Error("the other change waits in", at)
	}
}

// A provider that gives what leaves from here a name of its own.
func TestMailboxRenamed(t *testing.T) {
	p := openBoth(t, "MOVE")
	p.h.put("INBOX", "a", true)
	p.round()
	id := fmt.Sprint("talks/", p.about("a")["id"])
	if _, e := p.writes(1, "helper", "about", id, "to", "zoe@acme.example", "subject", "Re: About a", "body", "From here"); e != nil {
		t.Fatal(e)
	}
	raw := p.leaves()
	i := strings.Index(raw, "Message-ID: <")
	j := i + strings.Index(raw[i:], "\r\n")
	p.h.Lock()
	p.h.add(p.h.in("Verzonden"), raw[:i]+"Message-ID: <other@provider.example>"+raw[j:], true)
	p.h.Unlock()
	p.round()
	p.at = p.at.Add(5 * time.Minute)
	p.round()
	if n, m := len(p.h.in("Verzonden").list), len(p.a.state.all("emails")); n != 1 || m != 2 {
		t.Error("there", n, "and here", m)
	}
	// An answer names the email as the provider does.
	p.h.put("INBOX", "c", false, "In-Reply-To: <other@provider.example>")
	p.round()
	if n := len(p.a.state.where("emails", "about", id)); n != 3 {
		t.Error(n, "emails in the conversation")
	}
}

// Older emails stay in step when the numbers start again, and another server
// that does not have them deletes nothing here.
func TestMailboxNewNumbers(t *testing.T) {
	p := openBoth(t, "MOVE")
	p.h.put("INBOX", "a", true)
	p.h.put("INBOX", "b", true)
	p.round()
	p.at = p.at.AddDate(0, 3, 0)
	p.h.Lock()
	f := p.h.in("INBOX")
	f.epoch, f.next = f.epoch+50, f.next+1000
	for _, x := range f.list {
		x.id += 1000
	}
	p.h.Unlock()
	p.round()
	p.h.moves("a", "Prullenbak")
	p.round()
	p.same("deleted after new numbers", "a", "trash", false, "Prullenbak")
	other := newBothHost(t, "MOVE")
	p.b.IMAP = other.address
	p.round()
	p.round()
	if p.about("b")["state"] != "open" {
		t.Error("an empty server deletes", p.about("b"))
	}
}

// An unread email without a name of its own keeps its conversation open.
func TestMailboxNoName(t *testing.T) {
	p := openBoth(t, "MOVE")
	p.h.put("INBOX", "a", true)
	p.h.Lock()
	p.h.add(p.h.in("INBOX"), "From: zoe@acme.example\r\nTo: ada@us.example\r\nSubject: About b\r\nDate: Mon, 14 Dec 2026 08:01:00 +0000\r\nMessage-ID: <noat>\r\nIn-Reply-To: <a@acme.example>\r\n\r\nurgent\r\n", false)
	p.h.Unlock()
	p.round()
	p.h.moves("a", "Archief")
	p.round()
	p.same("one of two", "a", "open", true, "Archief")
}

// A server that says nothing does not hold up stopping, and one that talks
// without end is cut off.
func TestMailboxSilent(t *testing.T) {
	p := openBoth(t, "MOVE")
	listen := func(serve func(c net.Conn)) string {
		l, e := net.Listen("tcp", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { l.Close() })
		go func() {
			if c, e := l.Accept(); e == nil {
				defer c.Close()
				fmt.Fprint(c, "* OK hi\r\n")
				serve(c)
			}
		}()
		return l.Addr().String()
	}
	b, got, end := p.b, make(chan bool), make(chan error, 1)
	b.IMAP = listen(func(c net.Conn) { got <- true; time.Sleep(20 * time.Second) })
	ctx, cancel := context.WithCancel(context.Background())
	go func() { end <- p.a.collect(ctx, b) }()
	<-got
	cancel()
	select {
	case <-end:
	case <-time.After(10 * time.Second):
		t.Fatal("stopping waits for the server")
	}
	if x := p.a.state.find("boxes", 1); x["problem"] != nil {
		t.Error("stopping is no problem of the mailbox:", x["problem"])
	}
	sent := make(chan int, 1)
	b.IMAP = listen(func(c net.Conn) {
		n := 0
		for line := "* " + strings.Repeat("x", 1<<18) + "\r\n"; n < 400; n++ {
			if _, e := fmt.Fprint(c, line); e != nil {
				break
			}
		}
		sent <- n
	})
	if _, e := b.open(context.Background()); e == nil || <-sent > 100 {
		t.Error("it listens without end:", e)
	}
}

// With its lists in the database, a mailbox works the same, and a question that
// fails there leaves no lock behind.
func TestMailboxFar(t *testing.T) {
	dsn := os.Getenv("BK_CLOCKS_TEST_DATABASE")
	if dsn == "" {
		t.Skip("set BK_CLOCKS_TEST_DATABASE to an empty database")
	}
	p := openBoth(t, "MOVE UIDPLUS")
	for _, n := range []string{"a", "b", "c", "e"} {
		p.h.put("INBOX", n, n == "a")
	}
	p.round()
	p.far()
	p.does2("a", "do", "done")
	p.does2("b", "do", "trash")
	p.round()
	p.same("done", "a", "done", false, "Archief")
	p.same("trash", "b", "trash", false, "Prullenbak")
	p.h.moves("a", "INBOX")
	p.h.moves("c", "Projects/Roof")
	p.h.put("INBOX", "d", false, "In-Reply-To: <b@acme.example>")
	p.round()
	p.round()
	p.same("back", "a", "open", false, "INBOX")
	p.same("own folder", "c", "done", true, "Projects/Roof new")
	p.same("answer", "b", "open", true, "Prullenbak")
	p.h.reads("c", true)
	p.round()
	p.same("read in it", "c", "done", false, "Projects/Roof")
	p.does2("c", "do", "open")
	p.h.moves("a", "")
	p.round()
	p.same("back from it", "c", "open", false, "INBOX")
	p.same("gone", "a", "trash", false, "")
	p.round()
	before := p.a.state.Revision
	if p.round(); before != p.a.state.Revision {
		t.Error("a quiet round changes something")
	}
	// Of two servers on one database, one at a time works on a mailbox.
	o := p.a.opt
	o.KeepRows = -1
	second, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	mine := p.a.onlyOne(context.Background(), p.b)
	if mine == nil || second.onlyOne(context.Background(), p.b) != nil {
		t.Fatal("not one at a time")
	}
	mine.free()
	other := second.onlyOne(context.Background(), p.b)
	if other == nil {
		t.Fatal("nobody works on it")
	}
	other.free()
	// When the connection with the lock breaks, the round notices it.
	mine = p.a.onlyOne(context.Background(), p.b)
	if mine == nil || mine.held() != nil {
		t.Fatal("no lock")
	}
	var pid int
	if e := mine.conn.QueryRowContext(context.Background(), "SELECT pg_backend_pid()").Scan(&pid); e != nil {
		t.Fatal(e)
	}
	if _, e := p.a.db.Exec("SELECT pg_terminate_backend($1)", pid); e != nil {
		t.Fatal(e)
	}
	time.Sleep(200 * time.Millisecond)
	if mine.held() == nil {
		t.Error("works on without the lock")
	}
	mine.free()
	if mine = p.a.onlyOne(context.Background(), p.b); mine == nil {
		t.Fatal("never works on it again")
	}
	mine.free()
	second.Close()
	// The database fails while an email is looked for.
	db, e := sql.Open("pgx", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var schema string
	if e := db.QueryRow(`SELECT schemaname FROM pg_tables WHERE tablename='copy_cop'`).Scan(&schema); e != nil {
		t.Fatal(e)
	}
	p.h.moves("e", "Prullenbak")
	p.h.before = func(command string) {
		if command == "UID SEARCH UNDELETED" {
			p.h.before = nil
			h := p.a.state.far("copies")
			h.mu.Lock()
			h.young, h.old = nil, nil
			h.mu.Unlock()
			if _, e := db.Exec(`ALTER TABLE "` + schema + `".copy_cop RENAME TO copy_away`); e != nil {
				t.Error(e)
			}
		}
	}
	if e := steady(func() error { return p.a.collect(context.Background(), p.b) }); e == nil {
		t.Error("the round says nothing of a database that fails")
	}
	if _, e := db.Exec(`ALTER TABLE "` + schema + `".copy_away RENAME TO copy_cop`); e != nil {
		t.Fatal(e)
	}
	unlocked := make(chan bool)
	go func() { p.a.mu.Lock(); p.a.mu.Unlock(); close(unlocked) }()
	select {
	case <-unlocked:
	case <-time.After(5 * time.Second):
		fmt.Println("the lock is still held, and closing would wait for ever")
		os.Exit(1)
	}
	p.round()
	p.same("afterwards", "e", "trash", true, "Prullenbak new")
}

// Of a person who was forgotten, no trace of a folder stays. The email in the
// mailbox elsewhere is not touched any more, and does not come back here.
func TestMailboxForgotten(t *testing.T) {
	p := openBoth(t, "MOVE")
	p.h.put("INBOX", "a", true)
	p.round()
	p.h.moves("a", "Projects/Roof")
	p.round()
	id := num(p.about("a")["id"])
	if _, e := p.does(1, "admin", func(a *Engine) (Row, error) {
		s := a.main().state.clone()
		a.forget(&s, "persons", 1)
		return nil, a.main().commit(s)
	}); e != nil {
		t.Fatal(e)
	}
	if n := len(p.a.state.all("copies")); n != 0 {
		t.Error(n, "copies stay")
	}
	p.h.moves("a", "INBOX")
	if _, e := p.step(1, "do", "trash", "id", fmt.Sprint(id)); e != nil {
		t.Fatal(e)
	}
	p.round()
	p.round()
	if n := len(p.a.state.all("emails")); n != 1 || p.h.find("a") != "INBOX" || len(p.a.state.all("copies")) != 0 {
		t.Error("afterwards:", n, p.h.find("a"), p.a.state.all("copies"))
	}
}
