package binnenkern

import (
	"context"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// parked opens the application as a pass does, has it work and closes it.
func (p *bothSides) parked(ctx context.Context, change ...func(*Options)) error {
	o := p.a.opt
	o.InitDatabase, o.CheckOnly, o.Trusted = false, true, true
	for _, do := range change {
		do(&o)
	}
	a, e := Open(o)
	if e != nil {
		return e
	}
	defer a.Close()
	return a.serve(ctx, time.Now().Add(catchUpFor))
}

// alone has both servers let go of the mailbox. What a pass of an earlier test
// remembered about a database with the same name is gone.
func alone(both [2]*Engine) {
	both[1].boxLocks.close()
	both[0].boxLocks.close()
	outsidePasses.Lock()
	clear(outsidePasses.of)
	outsidePasses.Unlock()
	hushed.Lock()
	clear(hushed.of)
	hushed.Unlock()
}

// quietServer is a mail server that takes a connection and says nothing.
func quietServer(t *testing.T) (address string, asked func() int) {
	t.Helper()
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { l.Close() })
	var mu sync.Mutex
	n := 0
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			mu.Lock()
			n++
			mu.Unlock()
			t.Cleanup(func() { c.Close() })
		}
	}()
	return l.Addr().String(), func() int { mu.Lock(); defer mu.Unlock(); return n }
}

// A workspace that nobody visits reads its mailboxes at each pass, and each
// email once, also when several servers come at the same time.
func TestParkedMailbox(t *testing.T) {
	p, both := twoServers(t, "MOVE UIDPLUS")
	alone(both)
	pass := func() {
		t.Helper()
		if e := p.parked(t.Context()); e != nil {
			t.Fatal(e)
		}
		p.fresh()
	}
	count := func(name string) (n int) {
		p.fresh()
		for _, x := range p.all("talks") {
			if x["name"] == "About "+name {
				n++
			}
		}
		return n
	}
	p.h.put("INBOX", "one", false)
	pass()
	if n := count("one"); n != 1 {
		t.Fatalf("the email is there %d times", n)
	}
	was := p.a.state.Revision
	p.at = p.at.Add(2 * time.Minute)
	pass()
	if n := p.a.state.Revision - was; n != 0 {
		t.Fatalf("a pass without news saves %d times", n)
	}
	for _, name := range []string{"two", "three", "four"} {
		p.h.put("INBOX", name, false)
	}
	p.at = p.at.Add(2 * time.Minute)
	var all sync.WaitGroup
	for range 3 {
		all.Go(func() {
			if e := p.parked(t.Context()); e != nil {
				t.Error(e)
			}
		})
	}
	all.Go(func() { both[1].collect(t.Context(), p.b) })
	all.Wait()
	both[1].boxLocks.close()
	p.at = p.at.Add(2 * time.Minute)
	pass()
	for _, name := range []string{"one", "two", "three", "four"} {
		if n := count(name); n != 1 {
			t.Fatalf("%s is there %d times", name, n)
		}
	}
}

// A mail server that says nothing costs one pass a short while, and then it
// rests. Another mailbox gets its emails meanwhile, and the desk hears of it.
func TestParkedSlowMailbox(t *testing.T) {
	p, both := twoServers(t, "MOVE UIDPLUS")
	alone(both)
	at, asked := quietServer(t)
	slow := p.b
	slow.Address, slow.IMAP = "slow@us.example", at
	done, e := p.a.beginDecision()
	if e != nil {
		t.Fatal(e)
	}
	s := p.a.state.clone()
	if _, e = p.a.applyOperation(&s, *p.a.resource("boxes"), 0, Row{"box_name": "Slow", "box_address": slow.Address}, true, keptAction); e == nil {
		e = p.a.commit(s)
	}
	done()
	if e != nil {
		t.Fatal(e)
	}
	two := func(o *Options) {
		m := *o.Mailer
		m.Boxes = []BoxServer{slow, p.b}
		o.Mailer = &m
	}
	pass := func() time.Duration {
		t.Helper()
		start := time.Now()
		if e := p.parked(t.Context(), two); e != nil {
			t.Fatal(e)
		}
		p.fresh()
		return time.Since(start)
	}
	p.h.put("INBOX", "one", false)
	if took := pass(); took > catchUpFor+10*time.Second {
		t.Fatal("the pass took", took)
	}
	if p.about("one") == nil || asked() != 1 {
		t.Fatal("the other mailbox waited", asked())
	}
	h, e := p.a.health(t.Context(), true)
	if e != nil || h.MailboxesFailing != 1 || !strings.Contains(strings.Join(h.issues(), " "), "1 mailbox cannot be read") {
		t.Fatal(h, e)
	}
	// It rests for two minutes, and the other one does not.
	p.at = p.at.Add(90 * time.Second)
	p.h.put("INBOX", "two", false)
	if took := pass(); took > 10*time.Second || asked() != 1 || p.about("two") == nil {
		t.Fatal(took, asked())
	}
}
