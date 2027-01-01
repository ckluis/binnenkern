package binnenkern

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// What a workspace that nobody visits does with others: it reads its mailboxes
// and outside calendars, asks after online payments and the daily rates, and
// tells its companies what they have to hear from each other. A server that
// stays open does the same with a worker for each.

const (
	// outsideTurn is what this gets at least, however late a pass is.
	outsideTurn = 10 * time.Second
	// patientTurn is for a mailbox that was too slow before. It comes only as
	// often as its rest allows, so the others wait for it once an hour at most.
	patientTurn = time.Minute
	// patientPay is for payments that did not get through before. It lasts only
	// while the provider answers, each time within patientAnswer.
	patientPay    = 90 * time.Second
	patientAnswer = payWait + 2*time.Second
	// longestRest is between two tries of something that keeps failing. A
	// payment waits shorter, because somebody may look at the page.
	longestRest = time.Hour
	longestPay  = 10 * time.Minute
	boxesAtOnce = 8
	mailTooSlow = "The mailbox answers too slowly. The next round tries again."
)

// outsideKept is what an engine that stays open remembers about others. It is
// in memory only. Whatever has to survive is in the database.
type outsideKept struct {
	// by is the engine that has it now. Another one of the same company begins
	// without, like another server.
	by        *Engine
	used      time.Time
	next      map[string]time.Time
	faults    map[string]int
	box       boxWork
	folders   map[string]*signedFolderState
	rests     map[string]time.Time
	passes    map[int]mailPass
	calendars map[int]time.Time
	// rates and ratesRead are of the bank, the others of the payments.
	rates, ratesRead        time.Time
	asked, collected, tired time.Time
	behind                  string
	// dealt has the revisions at which two companies had nothing left to do, and
	// pair is where the next pass goes on.
	dealt map[string]string
	pair  string

	mu sync.Mutex
}

var outsidePasses = struct {
	sync.Mutex
	of map[string]*outsideKept
}{of: map[string]*outsideKept{}}

// outsideMemory gives what earlier passes kept about one company. Those that
// nobody asked for in a day are gone, or open all the time.
func (a *Engine) outsideMemory() *outsideKept {
	name := a.opt.DatabaseURL + " " + a.db.schema
	p := &outsidePasses
	p.Lock()
	defer p.Unlock()
	maps.DeleteFunc(p.of, func(_ string, k *outsideKept) bool { return k.by == nil && time.Since(k.used) > 24*time.Hour })
	k := p.of[name]
	if k == nil || k.by != nil && k.by != a {
		other := k != nil
		k = &outsideKept{next: map[string]time.Time{}, faults: map[string]int{}, dealt: map[string]string{}}
		if other {
			return k
		}
		p.of[name] = k
	}
	k.by, k.used = a, time.Now()
	return k
}

// leaveOutside gives the memory back at the end of a pass, or when an engine
// closes.
func (a *Engine) leaveOutside() {
	if a.db == nil {
		return
	}
	p := &outsidePasses
	p.Lock()
	defer p.Unlock()
	if k := p.of[a.opt.DatabaseURL+" "+a.db.schema]; k != nil && k.by == a {
		k.by = nil
	}
}

// due tells whether something has its turn, and how often it failed so far.
func (k *outsideKept) due(name string, now time.Time) (bool, int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	// A clock that was put back keeps nothing waiting.
	at := k.next[name]
	return !now.Before(at) || at.Sub(now) > 2*longestRest, k.faults[name]
}

// done plans the next turn: at the pace of the work, and later each time after
// a fault.
func (k *outsideKept) done(name string, now time.Time, pace, longest time.Duration, bad bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if bad {
		k.faults[name]++
		pace = max(pace, min(longest, time.Minute<<min(k.faults[name], 10)))
	} else {
		delete(k.faults, name)
	}
	k.next[name] = now.Add(pace)
}

// takeFrom moves what the rounds remember from one engine to the next.
func (w *boxWork) takeFrom(o *boxWork) {
	o.mu.Lock()
	defer o.mu.Unlock()
	w.mu.Lock()
	defer w.mu.Unlock()
	w.bad, w.steady, w.paused, w.done, w.copies, w.turn = o.bad, o.steady, o.paused, o.done, o.copies, o.turn
	o.bad, o.steady, o.paused, o.done, o.copies, o.turn = nil, nil, nil, nil, nil, nil
}

// askOutside deletes recordings whose time is over, starts the work of one
// company with others and returns what waits
// for the end of it. Everything goes side by side and ends in time, so a server
// that says nothing holds up no other work.
func (a *Engine) askOutside(ctx context.Context, until time.Time) (wait func() error) {
	none := func() error { return nil }
	c := a.config
	if a.opt.ReadAPI {
		return none
	}
	kept, now := a.outsideMemory(), a.now()
	if ok, _ := kept.due("recordings", now); ok && a.recordingBook() != nil {
		steady(func() error { a.tidyRecordings(); return nil })
		kept.done("recordings", now, longestRest, longestRest, false)
	}
	if at := time.Now().Add(outsideTurn); at.After(until) {
		until = at
	}
	ctx = a.inPass(ctx)
	turn, cancel := context.WithDeadline(ctx, until)
	var all sync.WaitGroup
	var mu sync.Mutex
	var failed error
	run := func(work func() error) {
		all.Go(func() {
			if e := steady(work); e != nil && ctx.Err() == nil {
				mu.Lock()
				failed = errors.Join(failed, e)
				mu.Unlock()
			}
		})
	}
	if c.Mail != nil && c.Mail.Boxes != nil {
		a.boxWork.takeFrom(&kept.box)
		m := &a.signedMail
		m.work.Lock()
		m.folders, m.rests, m.passes = kept.folders, kept.rests, kept.passes
		m.work.Unlock()
		run(func() error { return a.readBoxes(ctx, turn, kept, now) })
	}
	if c.Calendar != nil && c.Calendar.Outside != nil {
		a.outsideRead.next, a.outsideRead.tags = maps.Clone(kept.calendars), map[int]string{}
		if a.outsideRead.next == nil {
			a.outsideRead.next = map[int]time.Time{}
		}
		run(func() error { return a.readOutsideCalendars(turn) })
	}
	if c.Paying != nil && !a.opt.HoldSchedules {
		p := &a.paysOnline
		p.asked, p.collected, p.tired, p.behind = kept.asked, kept.collected, kept.tired, kept.behind
		if ok, faults := kept.due("payments", now); ok {
			run(func() error {
				turn, cancel := payTime(ctx, turn, faults)
				defer cancel()
				e := a.payTurn(turn)
				if errors.Is(e, conflict) {
					e = nil // The next pass comes soon enough.
				}
				bad := e != nil || turn.Err() != nil && ctx.Err() == nil
				kept.done("payments", now, 0, longestPay, bad)
				if e != nil && ctx.Err() == nil {
					log.Print("online payments: ", payDetail(e))
				}
				return nil
			})
		}
	}
	return func() error {
		all.Wait()
		cancel()
		kept.box.takeFrom(&a.boxWork)
		m := &a.signedMail
		m.work.Lock()
		kept.folders, kept.rests, kept.passes = m.folders, m.rests, m.passes
		m.work.Unlock()
		if r := &a.outsideRead; r.next != nil {
			kept.calendars = r.next
		}
		if p := &a.paysOnline; c.Paying != nil {
			kept.asked, kept.collected, kept.tired, kept.behind = p.asked, p.collected, p.tired, p.behind
		}
		return failed
	}
}

// stands gives the revision of a company.
func (a *Engine) stands() (int, error) {
	release, e := a.acquire(true)
	if e != nil {
		return 0, e
	}
	defer release()
	return a.state.Revision, nil
}

// payTime is how long payments have in a pass: as long as the rest, and longer
// while the provider answers when that was not enough before.
func payTime(ctx, turn context.Context, faults int) (context.Context, func()) {
	if faults == 0 {
		return turn, func() {}
	}
	return whileAnswers(ctx, patientAnswer, patientPay)
}

// payTurn also looks at what the first round gave reason for, such as a payment
// of which some money just went back.
func (a *Engine) payTurn(ctx context.Context) error {
	outer, short, server := ctx, false, ""
	if provider, _, _ := a.payProvider(); provider != nil {
		var cancel func()
		server = provider.server()
		ctx, cancel, short = hurried(ctx, server)
		defer cancel()
	}
	for range 3 {
		if e := a.payRound(ctx); e != nil || ctx.Err() != nil {
			if (e == nil || errors.Is(e, conflict)) && short && outer.Err() == nil && saysNothing(outer, server) {
				e = &payTrouble{text: "The server cannot be reached. Try again in a moment.", detail: "the provider did not answer", again: true}
			}
			return e
		}
		p := &a.paysOnline
		p.mu.Lock()
		more := len(p.wakes) > 0
		p.mu.Unlock()
		if !more {
			break
		}
	}
	return nil
}

// boxTurn is one mailbox whose time has come.
type boxTurn struct {
	key    string
	server string
	at     time.Time
	faults int
	find   func(p *post) Row
	read   func(ctx context.Context) error
}

// readBoxes reads the mailboxes, first those that wait the longest. Turn is the
// time for all of them, and one that was too slow before gets more.
func (a *Engine) readBoxes(ctx, turn context.Context, kept *outsideKept, now time.Time) error {
	var list []boxTurn
	add := func(key, server string, find func(p *post) Row, read func(ctx context.Context) error) {
		if ok, faults := kept.due(key, now); ok {
			kept.mu.Lock()
			at := kept.next[key]
			kept.mu.Unlock()
			list = append(list, boxTurn{key, server, at, faults, find, read})
		}
	}
	if a.opt.Mailer != nil {
		for _, b := range a.opt.Mailer.Boxes {
			add("mailbox "+strings.ToLower(b.Address), b.IMAP, func(p *post) Row { return p.find(b.Address) }, func(ctx context.Context) error { return a.collect(ctx, b) })
		}
	}
	var failed error
	if a.door != nil {
		book, e := a.mailBook()
		if e != nil {
			failed = e
		} else {
			for _, id := range slices.Sorted(maps.Keys(book.Boxes)) {
				server := ""
				if p := mailMakerOf(book.Boxes[id].Provider); p != nil {
					server = "mail " + p.name
				}
				add(fmt.Sprint("sign-in ", id), server, func(p *post) Row { return p.full.state.find(p.Resource, id) }, func(ctx context.Context) error { return a.collectSigned(ctx, id) })
			}
		}
	}
	slices.SortStableFunc(list, func(x, y boxTurn) int { return x.at.Compare(y.at) })
	var all sync.WaitGroup
	room := make(chan struct{}, boxesAtOnce)
	for _, b := range list {
		select {
		case <-turn.Done():
		case room <- struct{}{}:
		}
		if turn.Err() != nil {
			break // The next pass starts with these.
		}
		all.Go(func() {
			defer func() { <-room }()
			own, cancel, short := hurried(turn, b.server)
			if b.faults > 0 && !short {
				own, cancel = context.WithTimeout(ctx, patientTurn)
			}
			defer cancel()
			if bad, ok := a.readBox(ctx, own, b, short); ok {
				kept.done(b.key, now, fetchEvery, longestRest, bad)
			}
		})
	}
	all.Wait()
	return failed
}

// readBox reads one mailbox, and tells whether something is wrong with it. One
// that got nowhere in its time says so on its page. Short tells that its server
// said nothing to others, so that it had little time. Ok is false when the
// whole pass ended.
func (a *Engine) readBox(ctx, own context.Context, b boxTurn, short bool) (bad, ok bool) {
	look := func() (id int, address, seen, problem string) {
		if e := a.looks(func(p *post) {
			if p == nil {
				return
			}
			if box := b.find(p); box != nil {
				id, address, seen, problem = num(box["id"]), argString(box, p.address), p.kept(box, p.Seen), p.kept(box, p.Problem)
			}
		}); e != nil {
			return 0, "", "", ""
		}
		return
	}
	began := time.Now()
	_, _, before, _ := look()
	e := steady(func() error { return b.read(own) })
	if ctx.Err() != nil {
		return false, false
	}
	id, address, seen, problem := look()
	if id == 0 {
		return e != nil, true
	}
	if own.Err() != nil {
		if seen != before {
			return false, true // It came further, and goes on at the next pass.
		}
		if time.Since(began) < outsideTurn/2 && !(short && saysNothing(ctx, b.server)) {
			return false, false // It came last and had no fair turn.
		}
		if lock := a.onlyOne(BoxServer{Address: address}); lock != nil {
			steady(func() error { return a.boxNote(id, seen, mailTooSlow, lock) })
		}
		return true, true
	}
	return e != nil && !errors.Is(e, conflict) || problem != "", true
}

// askBank reads the daily rates. Only the first company does. The caller has no
// other company open, because a rate asks each of them whether its books are
// closed.
func (a *Engine) askBank(ctx context.Context) error {
	if a.config.DailyRates == nil || a.follower() || a.opt.ReadAPI || a.opt.HoldSchedules {
		return nil
	}
	kept := a.outsideMemory()
	r := &a.ratesRead
	r.next, r.read = kept.rates, kept.ratesRead
	defer func() { kept.rates, kept.ratesRead = r.next, r.read }()
	return steady(func() error { return a.readDailyRates(a.inPass(ctx), false) })
}

// carryParked lets companies hear from each other, two at a time, so that not
// all of them have to be open at once. Two that had nothing left to do rest
// until one of them, or the first company, saves something.
func (g *group) carryParked(ctx context.Context, until time.Time) error {
	a := g.main
	if a.config.Companies.Dealings == nil || a.opt.ReadAPI || len(a.state.Companies) == 0 {
		return nil
	}
	pairs, stands, failed := g.pairs(ctx)
	if ctx.Err() != nil || len(pairs) == 0 {
		return failed
	}
	kept, now := a.outsideMemory(), a.now()
	if at := time.Now().Add(outsideTurn); at.After(until) {
		until = at
	}
	from := max(0, slices.IndexFunc(pairs, func(x [2]string) bool { return x[0]+" "+x[1] == kept.pair }))
	kept.pair = ""
	defer func() { g.only, g.until = nil, time.Time{} }()
	for _, x := range slices.Concat(pairs[from:], pairs[:from]) {
		name := x[0] + " " + x[1]
		stand := stands[x[0]] + " " + stands[x[1]] + " " + stands["first"]
		if ok, _ := kept.due("deals "+name, now); !ok || kept.dealt[name] == stand {
			continue
		}
		if ctx.Err() != nil || time.Now().After(until) {
			kept.pair = name
			return failed
		}
		g.only, g.until, g.started = x[:], until, false
		g.waiting.Store(true)
		e := steady(g.carryOver)
		g.empty()
		kept.done("deals "+name, now, 0, longestPay, e != nil && !errors.Is(e, conflict))
		if e != nil {
			failed = errors.Join(failed, e)
		} else if !g.waiting.Load() {
			kept.dealt[name] = stand
		}
	}
	return failed
}

// pairs lists which two companies have something on its way, and the revision
// of every company. It opens none of them.
func (g *group) pairs(ctx context.Context) (out [][2]string, stands map[string]string, e error) {
	a := g.main
	list, e := g.listed()
	if e != nil {
		return nil, nil, e
	}
	var failed error
	d := a.config.Companies.Dealings
	table := a.resource(d.Resource).Table
	words, stands := []string{"first"}, map[string]string{}
	for _, c := range list {
		words = append(words, c.Word)
	}
	for _, word := range words {
		name := a.storeName()
		if word != "first" {
			name = storeName(a.config.Name, word)
		}
		ns, there := q("bk_"+name)+".", false
		if e = a.db.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", ns+q(table)).Scan(&there); e != nil {
			failed = errors.Join(failed, e)
			continue // The others need not wait for one that is broken.
		} else if !there {
			continue // It did not open yet, so nothing is on its way.
		}
		var stand int64
		var others []byte
		if e = a.db.QueryRowContext(ctx, "SELECT (SELECT revision FROM "+ns+"registry WHERE id=1),(SELECT coalesce(jsonb_agg(DISTINCT "+q(d.Company)+"),'[]') FROM "+ns+q(table)+" WHERE "+q(d.Status)+"=$1 OR "+q(d.Status)+" IN ($2,$3) AND "+q(d.Way)+"=$4)", dealTaken, dealSending, dealWaiting, dealSent).Scan(&stand, &others); e != nil {
			failed = errors.Join(failed, e)
			continue
		}
		stands[word] = fmt.Sprint(stand)
		var with []string
		if e = json.Unmarshal(others, &with); e != nil {
			failed = errors.Join(failed, e)
			continue
		}
		for _, other := range with {
			x := [2]string{min(word, other), max(word, other)}
			if slices.Contains(words, other) && !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
	}
	slices.SortFunc(out, func(x, y [2]string) int { return slices.Compare(x[:], y[:]) })
	return out, stands, failed
}

// newGroup is for a pass, which opens companies only while it needs them.
func newGroup(a *Engine) *group {
	return &group{main: a, members: map[string]*Engine{}, doors: map[string]http.Handler{}, retry: map[string]time.Time{}}
}
