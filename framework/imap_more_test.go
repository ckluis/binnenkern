package binnenkern

import (
	"bytes"
	"context"
	"fmt"
	"net/http/httptest"
	"os"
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
	for _, path := range []string{"/api/history?resource=copies&id=1", "/api/changes?consumer=x", "/api/changes?after=0"} {
		r := httptest.NewRequest("GET", path, nil)
		r.Host = "localhost"
		w := httptest.NewRecorder()
		p.a.as(Identity{Role: "admin", User: 3}).Handler().ServeHTTP(w, r)
		b := w.Body.String()
		if strings.Contains(b, "cop_") || strings.Contains(b, `"copies"`) || strings.Contains(b, "Roof") {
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
