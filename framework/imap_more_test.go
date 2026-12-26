package binnenkern

import (
	"bytes"
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// What can go wrong between two mailboxes that are kept the same, part two.

// An answer written on the phone is not taken for one that left from here.
func TestMailboxPhoneAnswer(t *testing.T) {
	p := openBoth(t, "MOVE UIDPLUS")
	p.h.put("INBOX", "a", true)
	p.round()
	id := fmt.Sprint("talks/", p.about("a")["id"])
	if _, e := p.writes(1, "helper", "about", id, "to", "zoe@acme.example", "subject", "Re: About a", "body", "FIRST from here"); e != nil {
		t.Fatal(e)
	}
	raw := p.leaves()
	at := p.at.Add(3 * time.Minute).UTC().Format(time.RFC1123Z)
	p.h.Lock()
	p.h.add(p.h.in("Verzonden"), "From: ada@us.example\r\nTo: Zoe <zoe@acme.example>\r\nSubject: Re: About a\r\nDate: "+at+"\r\nMessage-ID: <phone1@us.example>\r\nIn-Reply-To: <a@acme.example>\r\n\r\nSECOND from the phone, the price is 900 not 90\r\n", true)
	p.h.Unlock()
	p.round()
	p.at = p.at.Add(10 * time.Minute)
	p.round()
	p.round()
	texts := fmt.Sprint(p.a.state.all("emails"))
	if len(p.a.state.all("emails")) != 3 || !strings.Contains(texts, "FIRST") || !strings.Contains(texts, "SECOND") {
		t.Error("here:", texts)
	}
	p.h.Lock()
	defer p.h.Unlock()
	if n := len(p.h.in("Verzonden").list); n != 2 {
		t.Error("there:", n)
	}
	_ = raw
}

// Administrators do not see in the history what somebody does with an email.
func TestMailboxHistory(t *testing.T) {
	if os.Getenv("BK_CLOCKS_TEST_DATABASE") == "" {
		t.Skip()
	}
	p := openBoth(t, "MOVE")
	p.h.put("INBOX", "a", true)
	p.round()
	p.h.moves("a", "Projects/Roof")
	p.round()
	for _, path := range []string{"/api/history?resource=copies&id=1", "/history?resource=copies&id=1", "/history", "/api/changes?consumer=x", "/api/changes?after=0"} {
		r := httptest.NewRequest("GET", path, nil)
		r.Host = "localhost"
		w := httptest.NewRecorder()
		p.a.as(Identity{Role: "admin", User: 3}).Handler().ServeHTTP(w, r)
		b := w.Body.String()
		if strings.Contains(b, "cop_") || strings.Contains(b, "copies") || strings.Contains(b, "Roof") {
			at := max(strings.Index(b, "cop_"), strings.Index(b, `"copies"`), strings.Index(b, "Roof"))
			t.Errorf("%s shows %.300s", path, b[max(0, at-200):])
		}
		if strings.Contains(path, "changes") && (w.Code != 200 || !strings.Contains(b, `"emails"`)) {
			t.Errorf("%s: %d %.300s", path, w.Code, b)
		}
	}
}

// With encrypted personal fields, folders of a person are kept the same too.
func TestMailboxSealed(t *testing.T) {
	if os.Getenv("BK_CLOCKS_TEST_DATABASE") == "" {
		t.Skip()
	}
	p := openBoth(t, "MOVE")
	p.h.put("INBOX", "a", false)
	p.h.put("INBOX", "z", false)
	p.round()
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
	p.h.moves("a", "Projects/Roof")
	p.round()
	p.h.reads("a", true)
	p.round()
	p.round()
	if a.state.far("copies") == nil || p.about("a")["unread"] == true {
		t.Error("read there, but not here")
	}
	p.h.moves("a", "Prullenbak")
	p.round()
	p.round()
	if p.about("a")["state"] != "trash" {
		t.Error("deleted there, here", p.about("a")["state"])
	}
}

// Changes that wait for a folder keep no others waiting.
func TestMailboxManyWaiting(t *testing.T) {
	p := openBoth(t, "MOVE UIDPLUS")
	for i := range 90 {
		p.h.put("INBOX", fmt.Sprint("m", i), true)
	}
	p.round()
	for i := range 90 {
		p.h.put("INBOX", fmt.Sprint("k", i), true)
	}
	p.round()
	for i := range 25 {
		p.h.put("INBOX", fmt.Sprint("l", i), true)
	}
	p.round()
	p.b.Archive = "Nope"
	for i := range 90 {
		p.does2(fmt.Sprint("m", i), "do", "done")
		p.does2(fmt.Sprint("k", i), "do", "done")
	}
	for i := range 21 {
		p.does2(fmt.Sprint("l", i), "do", "done")
	}
	p.does2("l24", "do", "trash")
	for range 6 {
		p.a.collect(context.Background(), p.b)
		p.at = p.at.Add(time.Hour)
	}
	if at := p.h.find("l24"); at != "Prullenbak" {
		t.Error("deleted here, there in", at)
	}
}

// What was sent waits for the right folder.
func TestMailboxSentFolder(t *testing.T) {
	p := openBoth(t, "MOVE UIDPLUS")
	p.h.put("INBOX", "a", true)
	p.round()
	p.b.Sent = "Nope"
	if _, e := p.writes(1, "helper", "about", "talks/1", "to", "zoe@acme.example", "subject", "Re: About a", "body", "x"); e != nil {
		t.Fatal(e)
	}
	p.leaves()
	p.at = p.at.Add(5 * time.Minute)
	p.a.collect(context.Background(), p.b)
	p.b.Sent = ""
	for range 3 {
		p.at = p.at.Add(5 * time.Minute)
		p.round()
	}
	if n := len(p.h.in("Verzonden").list); n != 1 {
		t.Error("in the sent folder:", n)
	}
}

// An email that breaks the connection holds up neither others nor changes.
func TestMailboxUnreadable(t *testing.T) {
	p := openBoth(t, "MOVE UIDPLUS")
	p.h.put("INBOX", "a", true)
	p.round()
	p.h.put("INBOX", "bad", true)
	p.does2("a", "do", "done")
	for i := range 12 {
		p.h.Lock()
		p.h.cutFirst = "UID FETCH 2 (UID FLAGS BODY.PEEK[])"
		p.h.Unlock()
		p.h.put("INBOX", fmt.Sprint("n", i), false)
		p.a.collect(context.Background(), p.b)
		p.at = p.at.Add(time.Hour)
	}
	if n := len(p.a.state.all("emails")); n != 13 || p.h.find("a") != "Archief" {
		t.Error(n, "emails of 13, the finished one in", p.h.find("a"))
	}
}

// A folder that got another name is still followed.
func TestMailboxRenamedFolder(t *testing.T) {
	p := openBoth(t, "MOVE UIDPLUS")
	p.h.put("INBOX", "a", false)
	p.round()
	p.h.moves("a", "Projects/Roof")
	p.round()
	p.h.Lock()
	p.h.in("Projects/Roof").name = "Projects/Old"
	p.h.Unlock()
	p.round()
	p.h.reads("a", true)
	p.h.moves("a", "Prullenbak")
	for range 4 {
		p.round()
	}
	if p.about("a")["state"] != "trash" || p.about("a")["unread"] == true {
		t.Error("here", p.about("a"))
	}
}

// Thousands of folders do not keep a mailbox from being read.
func TestMailboxManyFolders(t *testing.T) {
	for _, both := range []bool{true, false} {
		p := openBoth(t, "MOVE")
		p.b.Both = both
		p.h.Lock()
		for i := range 13000 {
			p.h.folders = append(p.h.folders, &bothFolder{name: fmt.Sprintf("Public folders/Some department/Customer number %06d/Correspondence", i), epoch: 1, next: 1})
		}
		p.h.Unlock()
		p.h.put("INBOX", "a", true)
		p.h.put("Verzonden", "s", true)
		if e := p.a.collect(context.Background(), p.b); e != nil || len(p.a.state.all("emails")) != 2 {
			t.Error("both", both, e, "emails", len(p.a.state.all("emails")))
		}
	}
}

// Trouble at the provider loses no email, however long it takes.
func TestMailboxOutage(t *testing.T) {
	for _, both := range []bool{true, false} {
		for _, how := range []string{"NO", "cut"} {
			p := openBoth(t, "MOVE UIDPLUS")
			p.b.Both = both
			p.h.put("INBOX", "a", true)
			p.round()
			for i := range 5 {
				p.h.put("INBOX", fmt.Sprint("n", i), false)
			}
			for range 30 {
				p.h.Lock()
				if how == "NO" {
					p.h.refuse = "UID FETCH"
				} else {
					p.h.cutFirst = "UID FETCH"
				}
				p.h.Unlock()
				p.a.collect(context.Background(), p.b)
				p.at = p.at.Add(time.Minute)
			}
			p.h.Lock()
			p.h.refuse, p.h.cutFirst = "", ""
			p.h.Unlock()
			for range 5 {
				p.a.collect(context.Background(), p.b)
				p.at = p.at.Add(time.Hour)
			}
			miss := ""
			for i := range 5 {
				if !strings.Contains(fmt.Sprint(p.a.state.all("emails")), fmt.Sprint("About n", i)) {
					miss += fmt.Sprint(" n", i)
				}
			}
			if problem := p.a.state.find("boxes", 1)["problem"]; miss != "" || problem != nil {
				t.Errorf("both=%v %s: missing%s, problem %v", both, how, miss, problem)
			}
		}
	}
}

// An email that left a folder and came back is looked at again.
func TestMailboxBackAgain(t *testing.T) {
	for _, steady := range []bool{true, false} {
		p := openBoth(t, "MOVE")
		p.h.steady = steady
		p.h.put("INBOX", "a", false)
		p.round()
		p.h.moves("a", "Projects/Roof")
		p.round()
		p.round()
		p.h.moves("a", "Archief")
		p.h.reads("a", true)
		p.h.moves("a", "Projects/Roof")
		for range 5 {
			p.round()
		}
		if p.about("a")["unread"] == true {
			t.Error("moved away and back, steady", steady)
		}
		// new numbers
		p = openBoth(t, "MOVE")
		p.h.steady = steady
		p.h.put("INBOX", "a", false)
		p.round()
		p.h.moves("a", "Projects/Roof")
		p.round()
		p.round()
		p.h.Lock()
		f := p.h.in("Projects/Roof")
		f.epoch += 50
		f.list[0].id += 7
		f.next += 7
		f.list[0].read = true
		p.h.change++
		p.h.Unlock()
		for range 5 {
			p.round()
		}
		if p.about("a")["unread"] == true {
			t.Error("new numbers, steady", steady)
		}
	}
}

// A folder that a list leaves out once is not gone. One that stays away is.
func TestMailboxFolderAway(t *testing.T) {
	p := openBoth(t, "MOVE")
	p.h.put("INBOX", "a", true)
	p.round()
	p.h.moves("a", "Projects/Roof")
	p.round()
	p.h.Lock()
	p.h.in("Projects/Roof").name = "hidden\x01"
	p.h.Unlock()
	p.round()
	p.round()
	if p.about("a")["state"] != "done" {
		t.Error("two rounds without the folder:", p.about("a")["state"])
	}
	p.h.Lock()
	p.h.in("hidden\x01").name = "Projects/Roof"
	p.h.Unlock()
	p.round()
	p.round()
	if p.about("a")["state"] != "done" {
		t.Error("the folder is back:", p.about("a")["state"])
	}
	p.h.Lock()
	p.h.folders = slices.DeleteFunc(p.h.folders, func(f *bothFolder) bool { return f.name == "Projects/Roof" })
	p.h.Unlock()
	for range 8 {
		p.round()
	}
	if p.about("a")["state"] != "trash" {
		t.Error("somebody deleted the folder:", p.about("a")["state"])
	}
}

// Changes that break the connection keep others waiting for a few rounds at most.
func TestMailboxManyBad(t *testing.T) {
	p := openBoth(t, "MOVE UIDPLUS")
	for i := range 20 {
		p.h.put("INBOX", fmt.Sprint("m", i), true)
	}
	p.h.put("INBOX", "good", true)
	p.h.put("INBOX", "seen", false)
	p.round()
	for i := range 20 {
		p.does2(fmt.Sprint("m", i), "do", "done")
	}
	p.does2("good", "do", "done")
	p.h.reads("seen", true)
	p.h.before = func(c string) {
		if strings.HasPrefix(c, "UID MOVE") && !strings.HasPrefix(c, "UID MOVE 21 ") {
			p.h.Lock()
			p.h.cutFirst = "UID MOVE"
			p.h.Unlock()
		}
	}
	good, seen := 0, 0
	for i := 1; i <= 60; i++ {
		p.a.collect(context.Background(), p.b)
		p.at = p.at.Add(time.Minute)
		if good == 0 && p.h.find("good") == "Archief" {
			good = i
		}
		if seen == 0 && p.about("seen")["unread"] != true {
			seen = i
		}
	}
	if good == 0 || good > 8 || seen == 0 || seen > 2 {
		t.Error("the good change in round", good, "and what was read in round", seen)
	}
}

// A server that cannot move gets one copy, however often it refuses the rest.
func TestMailboxOneCopy(t *testing.T) {
	for _, grow := range []bool{true, false} {
		p := openBoth(t, "UIDPLUS")
		p.h.put("INBOX", "a", true)
		p.round()
		p.does2("a", "do", "done")
		p.h.refuse = "UID STORE"
		p.h.before = func(c string) {
			if grow && strings.HasPrefix(c, "UID STORE") {
				p.h.Lock()
				for _, x := range p.h.in("Archief").list {
					if !strings.HasSuffix(x.raw, "+\r\n") {
						x.raw += "+\r\n"
					}
				}
				p.h.Unlock()
			}
		}
		for range 10 {
			p.a.collect(context.Background(), p.b)
			p.at = p.at.Add(time.Hour)
		}
		if n := len(p.h.in("Archief").list); n != 1 {
			t.Error("sizes differ", grow, "copies:", n)
		}
	}
}

// What was sent waits when the provider does not say where it goes.
func TestMailboxNoSentFolder(t *testing.T) {
	p := openBoth(t, "MOVE UIDPLUS")
	p.h.put("INBOX", "a", true)
	p.round()
	p.writes(1, "helper", "about", "talks/1", "to", "zoe@acme.example", "subject", "Re: About a", "body", "x")
	p.leaves()
	p.at = p.at.Add(5 * time.Minute)
	f := p.h.in("Verzonden")
	p.h.Lock()
	f.flags = ""
	p.h.Unlock()
	e := p.a.collect(context.Background(), p.b)
	p.h.Lock()
	f.flags = `\Sent`
	p.h.Unlock()
	for range 4 {
		p.at = p.at.Add(5 * time.Minute)
		p.round()
	}
	if e == nil || len(f.list) != 1 {
		t.Error("without a folder:", e, "afterwards:", len(f.list))
	}
}

// A lost lock is no fault of a change, and changes nothing about the problem.
func TestMailboxLockGone(t *testing.T) {
	if os.Getenv("BK_CLOCKS_TEST_DATABASE") == "" {
		t.Skip()
	}
	p := openBoth(t, "MOVE UIDPLUS")
	p.h.put("INBOX", "a", true)
	p.round()
	p.h.refuse = "UID MOVE"
	p.does2("a", "do", "done")
	for range 5 {
		p.a.collect(context.Background(), p.b)
	}
	problem := func() string { return argString(p.a.state.find("boxes", 1), "problem") }
	if !strings.Contains(problem(), "not now") {
		t.Fatal("problem:", problem())
	}
	p.h.refuse = ""
	p.at = p.at.Add(time.Hour)
	for range 5 {
		p.h.before = func(c string) {
			if !strings.HasPrefix(c, "LIST") {
				return
			}
			p.h.before = nil
			var pid int
			if e := p.a.boxLocks.conn.QueryRowContext(context.Background(), "SELECT pg_backend_pid()").Scan(&pid); e != nil {
				t.Error(e)
			}
			p.a.db.Exec("SELECT pg_terminate_backend($1)", pid)
			time.Sleep(100 * time.Millisecond)
		}
		p.round()
		if p.h.find("a") != "INBOX" || !strings.Contains(problem(), "not now") {
			t.Fatal("without the lock:", p.h.find("a"), problem())
		}
	}
	p.round()
	if p.h.find("a") != "Archief" || problem() != "" {
		t.Error("with it:", p.h.find("a"), problem())
	}
}

// An email that cannot be read is named, also after a restart, and comes in as
// soon as the server hands it over.
func TestMailboxLeftOut(t *testing.T) {
	p := openBoth(t, "MOVE UIDPLUS")
	p.h.put("INBOX", "a", true)
	p.round()
	p.h.put("INBOX", "bad", true)
	p.h.put("INBOX", "b", true)
	stop := true
	p.h.before = func(c string) {
		if stop && c == "UID FETCH 2 (UID FLAGS BODY.PEEK[])" {
			p.h.Lock()
			p.h.cutFirst = c
			p.h.Unlock()
		}
	}
	for range 6 {
		p.a.collect(context.Background(), p.b)
		p.at = p.at.Add(time.Minute)
	}
	box := p.a.state.find("boxes", 1)
	if len(p.a.state.all("emails")) != 2 || !strings.Contains(argString(box, "problem"), "(1)") || !strings.HasSuffix(argString(box, "seen"), " 0=2") {
		t.Error("left out:", len(p.a.state.all("emails")), box)
	}
	p.does2("b", "do", "done")
	p.a.collect(context.Background(), p.b)
	if at := p.h.find("b"); at != "Archief" {
		t.Error("the other one:", at)
	}
	p.a.boxWork.mu.Lock()
	p.a.boxWork.bad, p.a.boxWork.paused, p.a.boxWork.steady = nil, nil, nil // The server starts again.
	p.a.boxWork.mu.Unlock()
	stop = false
	p.round()
	box = p.a.state.find("boxes", 1)
	if len(p.a.state.all("emails")) != 3 || box["problem"] != nil || strings.Contains(argString(box, "seen"), "=") {
		t.Error("handed over:", len(p.a.state.all("emails")), box)
	}
}
