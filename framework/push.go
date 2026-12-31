package binnenkern

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	mathrand "math/rand/v2"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// A page keeps one stream open, GET /api/live, and hears there that something
// changed. The stream holds no value of a record. It names the lists that
// changed, only those the reader has, and the page then asks for what it shows
// in the ordinary way, with the rights of the reader. A page without a stream
// asks every few seconds, so nothing depends on it. The one text on it is an
// answer of the assistant while it is written, for whoever asked: see aloud.go.
//
// Servers that share a database tell each other through PostgreSQL.

//go:embed push.js
var pushJS string

const (
	streamLife   = 2 * time.Minute  // then the browser connects again, and its sign-in is checked again
	streamBeat   = 25 * time.Second // keeps proxies from closing a silent stream
	streamGather = 120 * time.Millisecond
	streamWrite  = 15 * time.Second
	mostStreams  = 5000 // on one server
	mostOwn      = 20   // of one person
	mostWatched  = 6
	stayTime     = 12 * time.Second // somebody who opens another page did not leave
	othersEvery  = 30 * time.Second
	mostTold     = 7000 // PostgreSQL carries up to 8000 bytes in one message
)

type listener struct {
	who   Identity
	watch []string
	wake  chan struct{}

	news    bool
	lists   map[string]bool
	more    bool
	here    bool
	writing []Row
	aloud   map[int]bool
}

// elsewhere are the people on another server.
type elsewhere struct {
	people []int
	until  time.Time
}

type pulse struct {
	mu        sync.Mutex
	listeners map[*listener]bool
	left      map[int]time.Time
	others    map[string]elsewhere
	name      string
	closed    bool
	stop      context.CancelFunc
	done      sync.WaitGroup
	out       chan struct{}
	revision  int
	mail      []Row
	hearing   bool
	// missed is what another server changed in a list that stays in PostgreSQL.
	missed map[string]map[int]bool
	// aloud are the answers that are being written.
	aloud map[int]*aloud
}

// note is what one server tells the others.
type note struct {
	From     string `json:"from"`
	Revision int    `json:"rev,omitempty"`
	About    string `json:"about,omitempty"`
	Person   int    `json:"person,omitempty"`
	Done     bool   `json:"done,omitempty"`
	At       string `json:"at,omitempty"`
	Spot     string `json:"spot,omitempty"`
	Here     []int  `json:"here,omitempty"`
	All      bool   `json:"all,omitempty"`
	Chat     int    `json:"chat,omitempty"`
	Start    int    `json:"start,omitempty"`
	Text     string `json:"text,omitempty"`
}

func (p *pulse) elsewhere(route string, ids []int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.listeners) == 0 {
		return
	}
	if p.missed == nil {
		p.missed = map[string]map[int]bool{}
	}
	if p.missed[route] == nil {
		p.missed[route] = map[int]bool{}
	}
	for _, id := range ids {
		p.missed[route][id] = true
	}
}

func (l *listener) nudge() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// hearsPeople tells whether somebody may know who else is at work.
func (a *Engine) hearsPeople(id Identity) bool {
	if id.Role == "admin" {
		return true
	}
	p, ok := a.config.Policies[id.Role]
	return ok && a.config.IdentityResource != "" && p.sees(a.config.IdentityResource)
}

// ripple tells the open pages which lists changed. The caller holds the engine.
// Without a list of what changed every page looks again.
func (a *Engine) ripple(touched map[string]map[int]bool, whole bool) {
	a.gatherWords(touched, whole)
	p := &a.pulse
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.missed) > 0 {
		all := map[string]map[int]bool{}
		for _, from := range []map[string]map[int]bool{touched, p.missed} {
			for route, ids := range from {
				if all[route] == nil {
					all[route] = map[int]bool{}
				}
				for id := range ids {
					all[route][id] = true
				}
			}
		}
		touched, p.missed = all, nil
	}
	// The change is saved. Telling about it never makes it fail.
	defer func() {
		if v := recover(); v != nil {
			log.Printf("Open pages are told late: %v", v)
			for l := range p.listeners {
				l.news, l.more = true, true
				l.nudge()
			}
		}
	}()
	if p.closed {
		return
	}
	if a.db != nil && !a.opt.CheckOnly && a.state.Revision > p.revision {
		p.revision = a.state.Revision
		a.speak()
	}
	if len(p.listeners) == 0 {
		return
	}
	var talked map[string]bool
	hearers := map[int]bool{}
	quiet := []string{}
	if t := a.talk(); t != nil {
		quiet = t.resources()
		talked = map[string]bool{}
		for id := range touched[t.messages.Route] {
			if x := a.state.find(t.messages.Route, id); x != nil {
				talked[argString(x, t.about)] = true
			}
		}
		for about := range talked {
			for _, x := range a.state.where(t.follows.Route, t.followed, about) {
				hearers[num(x[t.person])] = true
			}
		}
		if t.reactions != nil {
			for id := range touched[t.reactions.Route] {
				// A sign that was taken back does not say where it was.
				about := "*"
				if x := a.state.find(t.reactions.Route, id); x != nil {
					about = argString(a.state.find(t.messages.Route, num(x[t.reactions.field(t.Reactions.Message).Key])), t.about)
				}
				talked[about] = true
			}
		}
		for id := range touched[t.follows.Route] {
			if x := a.state.find(t.follows.Route, id); x != nil {
				hearers[num(x[t.person])] = true
			}
		}
	}
	texts, written := slices.Concat(a.config.Writing.resources(), a.config.Canvas.resources()), map[string]bool{}
	drawn := map[string]bool{}
	if d := a.scribe(); d != nil {
		for id := range touched[d.blocks.Route] {
			// A paragraph that is gone does not say where it was.
			about := "*"
			if x := a.state.find(d.blocks.Route, id); x != nil {
				about = argString(x, d.about)
			}
			written[about] = true
		}
	}
	if d := a.easel(); d != nil {
		for id := range touched[d.r.Route] {
			about := "*"
			if x := a.state.find(d.r.Route, id); x != nil {
				about = argString(x, d.about)
			}
			drawn[about] = true
		}
	}
	asked, inside := a.config.Assistant.resources(), a.internal()
	askers := map[int]bool{}
	if d := a.clerk(); d != nil {
		for id := range touched[d.chats.Route] {
			if x := a.state.find(d.chats.Route, id); x != nil {
				askers[num(x[d.owner])] = true
			}
		}
	}
	// A call reaches those whom it is for, and those who look at its record.
	ringing, called := []string{}, map[string]map[int]bool{}
	if c := a.callBook(); c != nil {
		ringing = append(ringing, a.config.Calls.resources()...)
		if d := a.recordingBook(); d != nil {
			for id := range touched[d.r.Route] {
				if x := a.state.find(d.r.Route, id); x != nil {
					about := argString(x, d.about)
					called[about] = a.concerned(about)
				}
			}
		}
		for id := range touched[c.r.Route] {
			if x := a.state.find(c.r.Route, id); x != nil {
				about := argString(x, c.about)
				called[about] = a.concerned(about)
			}
		}
	}
	for l := range p.listeners {
		policy, known := a.config.Policies[l.who.Role]
		admin := l.who.Role == "admin"
		tell := whole
		l.more = l.more || whole
		for route := range touched {
			switch {
			case slices.Contains(quiet, route), slices.Contains(texts, route), slices.Contains(asked, route), slices.Contains(ringing, route):
			case !slices.Contains(inside, route) && (admin || known && policy.sees(route)):
				l.lists[route], tell = true, true
			case known && a.isLine(route) && policy.sees(a.config.Lines[route].Parent):
				// The document that holds the line changed as well.
				tell = true
			default:
				// What a role does not see can still count in what it sees.
				l.more, tell = true, true
			}
		}
		if len(quiet) > 0 && (l.who.User > 0 && hearers[l.who.User] || slices.ContainsFunc(l.watch, func(about string) bool { return talked[about] || talked["*"] })) {
			l.lists[quiet[0]], tell = true, true
		}
		if len(written) > 0 && slices.ContainsFunc(l.watch, func(about string) bool { return written[about] || written["*"] }) {
			l.lists[texts[0]], tell = true, true
		}
		if len(drawn) > 0 && slices.ContainsFunc(l.watch, func(about string) bool { return drawn[about] || drawn["*"] }) {
			l.lists[a.config.Canvas.Pieces.Resource], tell = true, true
		}
		for about, people := range called {
			if people[l.who.User] || slices.Contains(l.watch, about) {
				l.lists[ringing[0]], tell = true, true
			}
		}
		if askers[l.who.User] {
			l.lists[asked[0]], tell = true, true
		}
		if tell {
			l.news = true
			l.nudge()
		}
	}
}

// present are the people with a page open here, and those who just closed one.
// The caller holds the pulse.
func (p *pulse) present(now time.Time) []int {
	seen := map[int]bool{}
	for l := range p.listeners {
		seen[l.who.User] = true
	}
	for id, at := range p.left {
		if now.Before(at) {
			seen[id] = true
		} else {
			delete(p.left, id)
		}
	}
	delete(seen, 0)
	out := make([]int, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// everyone adds the people on other servers. The caller holds the pulse.
func (p *pulse) everyone(now time.Time) []int {
	out := p.present(now)
	for name, x := range p.others {
		if now.After(x.until) {
			delete(p.others, name)
			continue
		}
		out = append(out, x.people...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (p *pulse) tellHere() {
	for l := range p.listeners {
		l.here = true
		l.nudge()
	}
}

// tellWriting says that somebody is writing about a record, or is done, to those
// who look at it. A spot is where on a canvas somebody points, and only the last
// one of each person counts. The caller holds the pulse.
func (p *pulse) tellWriting(about, at, spot string, person int, done bool) {
	for l := range p.listeners {
		if l.who.User == person || !slices.Contains(l.watch, about) {
			continue
		}
		if spot != "" {
			l.writing = pointing(l.writing, Row{"about": about, "spot": spot, "person": person})
		} else if len(l.writing) < 10 {
			l.writing = append(l.writing, Row{"about": about, "at": at, "person": person, "done": done})
		}
		l.nudge()
	}
}

// spots are where somebody points on a canvas, or that they left it.
var spots = regexp.MustCompile(`^(-?[0-9]{1,6},-?[0-9]{1,6}|gone)$`)

// pointing puts the last spot of a person in the place of an earlier one.
func pointing(list []Row, x Row) []Row {
	i := slices.IndexFunc(list, func(y Row) bool {
		return y["spot"] != nil && y["person"] == x["person"] && y["about"] == x["about"]
	})
	if i >= 0 {
		list[i] = x
	} else if len(list) < 60 {
		list = append(list, x)
	}
	return list
}

// nowWith does some work with the engine as it is now.
func (a *Engine) nowWith(work func()) error {
	release, e := a.acquire(true)
	if e != nil {
		return e
	}
	defer release()
	work()
	return nil
}

// liveHTTP serves the stream. It holds the engine only to find out who asks.
func (a *Engine) liveHTTP(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/api/live" {
		return false
	}
	if a.opt.ReadAPI {
		http.NotFound(w, r)
		return true
	}
	if r.Method != "GET" && r.Method != "POST" {
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return true
	}
	r, served := a.enter(w, r)
	if served {
		return true
	}
	if v := visitOf(r); v == nil || v.person == nil {
		var e error
		if r, e = a.federate(r); e != nil {
			http.Error(w, "Invalid access token", http.StatusUnauthorized)
			return true
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if e := r.ParseForm(); e != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return true
	}
	var id Identity
	var watch []string
	var people, ok bool
	var revision int
	var version int64
	e := a.nowWith(func() {
		if id, _, ok = a.authenticate(r); !ok || !a.works(id) || id.Automation != nil || id.Role == "" || id.Role == "delivery" {
			ok = false
			return
		}
		if asked := r.Form["about"]; len(asked) > 0 {
			me := a.as(id)
			for _, about := range asked[:min(len(asked), mostWatched)] {
				if route, record := splitRecord(about); me.hasCall(route, record) || me.talks(route, record) || me.hasText(route, record) || me.hasCanvas(route, record) {
					watch = append(watch, about)
				}
			}
		}
		people, revision, version = a.hearsPeople(id), a.state.Revision, a.version
	})
	if e != nil {
		http.Error(w, "Model refresh failed", http.StatusServiceUnavailable)
		return true
	}
	if !ok {
		http.Error(w, "Sign in required", http.StatusUnauthorized)
		return true
	}
	names := map[int]string{}
	name := func(person int) string {
		if names[person] == "" {
			a.nowWith(func() { names[person] = a.named(person) })
		}
		return names[person]
	}
	if r.Method == "POST" {
		if len(watch) == 0 || id.User <= 0 {
			http.NotFound(w, r)
			return true
		}
		a.pulse.mu.Lock()
		at := r.Form.Get("at")
		if at != "" && !blockKey.MatchString(at) {
			at = ""
		}
		if spot := r.Form.Get("spot"); spots.MatchString(spot) {
			a.pulse.tellWriting(watch[0], "", spot, id.User, false)
			a.pulse.mail = pointing(a.pulse.mail, Row{"about": watch[0], "spot": spot, "person": id.User})
		} else {
			a.pulse.tellWriting(watch[0], at, "", id.User, r.Form.Get("done") != "")
			a.pulse.mail = append(a.pulse.mail, Row{"about": watch[0], "at": at, "person": id.User, "done": r.Form.Get("done") != ""})
		}
		a.speak()
		a.pulse.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	l := &listener{who: id, watch: watch, wake: make(chan struct{}, 1), lists: map[string]bool{}, here: people}
	if !a.stays(l) {
		// The browser does not try again, and asks every few seconds instead.
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	defer a.goes(l)
	c := http.NewResponseController(w)
	c.SetReadDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	send := func(text string) bool {
		c.SetWriteDeadline(time.Now().Add(streamWrite))
		_, e := fmt.Fprint(w, text)
		return e == nil && c.Flush() == nil
	}
	event := func(name string, v any) string {
		b, _ := json.Marshal(v)
		if name != "" {
			name = "event: " + name + "\n"
		}
		return name + "data: " + string(b) + "\n\n"
	}
	if !send(fmt.Sprintf("retry: %d\n\n", 1000+mathrand.IntN(2000)) + event("", Row{"rev": revision, "model": version, "start": true})) {
		return true
	}
	l.nudge()
	life := time.NewTimer(streamLife + time.Duration(mathrand.Int64N(int64(streamLife/4))))
	defer life.Stop()
	beat := time.NewTicker(streamBeat)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return true
		case <-life.C:
			return true
		case <-beat.C:
			if !send(":\n\n") {
				return true
			}
			continue
		case <-l.wake:
		}
		// Changes that come together are one piece of news.
		select {
		case <-r.Context().Done():
			return true
		case <-time.After(streamGather):
		}
		a.pulse.mu.Lock()
		if a.pulse.closed {
			a.pulse.mu.Unlock()
			return true
		}
		news, more, here, writing, aloud := l.news, l.more, l.here && people, l.writing, l.aloud
		lists := make([]string, 0, len(l.lists))
		for route := range l.lists {
			lists = append(lists, route)
		}
		l.news, l.more, l.here, l.writing, l.aloud, l.lists = false, false, false, nil, nil, map[string]bool{}
		var there []int
		if here {
			there = a.pulse.everyone(time.Now())
		}
		a.pulse.mu.Unlock()
		out := ""
		if news {
			if a.nowWith(func() { revision, version = a.state.Revision, a.version }) != nil {
				return true
			}
			slices.Sort(lists)
			out += event("", Row{"rev": revision, "model": version, "lists": strings.Join(lists, ","), "more": more})
		}
		if here {
			out += event("people", there)
		}
		for _, x := range writing {
			news := Row{"about": x["about"], "person": x["person"], "name": name(x["person"].(int))}
			if x["spot"] != nil {
				news["spot"] = x["spot"]
			} else {
				news["at"], news["done"] = x["at"], x["done"]
			}
			out += event("writing", news)
		}
		if len(aloud) > 0 {
			if a.nowWith(func() {
				me := a.as(id)
				for chat := range aloud {
					if text := me.soFar(chat, id.User); text != "" {
						out += event("answer", Row{"chat": chat, "html": me.answerHTML(me.textValue(text), me.people())})
					}
				}
			}) != nil {
				return true
			}
		}
		if out != "" && !send(out) {
			return true
		}
	}
}

func (a *Engine) stays(l *listener) bool {
	p := &a.pulse
	p.mu.Lock()
	defer p.mu.Unlock()
	own := 0
	for x := range p.listeners {
		if x.who.User == l.who.User && x.who.Login == l.who.Login {
			own++
		}
	}
	if p.closed || len(p.listeners) >= mostStreams || own >= mostOwn {
		return false
	}
	before := p.present(time.Now())
	if p.listeners == nil {
		p.listeners, p.left, p.others = map[*listener]bool{}, map[int]time.Time{}, map[string]elsewhere{}
	}
	p.listeners[l] = true
	if !slices.Contains(before, l.who.User) {
		p.tellHere()
	}
	a.hearOthers()
	return true
}

func (a *Engine) goes(l *listener) {
	p := &a.pulse
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.listeners, l)
	if l.who.User <= 0 || p.closed {
		return
	}
	for x := range p.listeners {
		if x.who.User == l.who.User {
			return
		}
	}
	p.left[l.who.User] = time.Now().Add(stayTime)
	time.AfterFunc(stayTime+time.Second, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if !p.closed && !slices.Contains(p.present(time.Now()), l.who.User) {
			p.tellHere()
			a.speak()
		}
	})
}

// speak makes the sender to other servers look. The caller holds the pulse.
func (a *Engine) speak() {
	p := &a.pulse
	if a.db == nil || p.closed {
		p.mail = nil
		return
	}
	if p.out == nil {
		p.begin()
		p.out = make(chan struct{}, 1)
		ctx, stop := context.WithCancel(context.Background())
		before := p.stop
		p.stop = func() {
			stop()
			if before != nil {
				before()
			}
		}
		p.done.Add(1)
		go a.tellOthers(ctx)
	}
	select {
	case p.out <- struct{}{}:
	default:
	}
}
func (p *pulse) begin() {
	if p.name == "" {
		b := make([]byte, 6)
		rand.Read(b)
		p.name = hex.EncodeToString(b)
	}
}

// channel is the name under which the servers of one workspace hear each other.
func (a *Engine) channel() string {
	sum := sha256.Sum256([]byte(a.db.schema))
	return "bk_live_" + hex.EncodeToString(sum[:12])
}

// tellOthers passes on news after it was saved. A save never waits for it.
func (a *Engine) tellOthers(ctx context.Context) {
	p := &a.pulse
	defer p.done.Done()
	told := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.out:
		}
		p.mu.Lock()
		notes := p.aloudNotes()
		// That an answer is whole goes before the news that it is saved.
		for _, x := range p.mail {
			if chat, ok := x["chat"].(int); ok {
				notes = append(notes, note{From: p.name, Chat: chat, Person: x["person"].(int), Done: true})
			}
		}
		if p.revision > told {
			told = p.revision
			notes = append(notes, note{From: p.name, Revision: told})
		}
		for _, x := range p.mail {
			if x["chat"] != nil {
				continue
			}
			notes = append(notes, note{From: p.name, About: argString(x, "about"), At: argString(x, "at"), Spot: argString(x, "spot"), Person: x["person"].(int), Done: x["done"] == true})
		}
		p.mail = nil
		if p.hearing {
			here := p.present(time.Now())
			for i, part := 0, 1000; i == 0 || i < len(here); i += part {
				notes = append(notes, note{From: p.name, Here: here[i:min(len(here), i+part)], All: i == 0})
			}
		}
		p.mu.Unlock()
		for _, n := range notes {
			b, _ := json.Marshal(n)
			if len(b) > mostTold {
				continue
			}
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			_, e := a.db.ExecContext(c, "SELECT pg_notify($1,$2)", a.channel(), string(b))
			cancel()
			if e != nil && ctx.Err() == nil {
				log.Printf("Other servers were not told: %v", e)
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// hearOthers starts to listen when the first page opens its stream. The caller
// holds the pulse.
func (a *Engine) hearOthers() {
	p := &a.pulse
	if a.db == nil || p.closed {
		return
	}
	if p.hearing {
		a.speak()
		return
	}
	p.hearing = true
	p.begin()
	ctx, stop := context.WithCancel(context.Background())
	before := p.stop
	p.stop = func() {
		stop()
		if before != nil {
			before()
		}
	}
	p.done.Add(2)
	go func() {
		defer p.done.Done()
		for wait := time.Second; ctx.Err() == nil; wait = min(2*wait, 30*time.Second) {
			started := time.Now()
			if e := a.listen(ctx); e != nil && ctx.Err() == nil {
				log.Printf("News of other servers is late: %v", e)
			}
			if time.Since(started) > time.Minute {
				wait = time.Second
			}
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
		}
	}()
	go func() {
		defer p.done.Done()
		tick := time.NewTicker(othersEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				p.mu.Lock()
				a.speak()
				p.mu.Unlock()
			}
		}
	}()
	a.speak()
}

func (a *Engine) listen(ctx context.Context) error {
	conn, e := pgx.Connect(ctx, a.opt.DatabaseURL)
	if e != nil {
		return e
	}
	defer conn.Close(context.Background())
	if _, e = conn.Exec(ctx, "LISTEN "+q(a.channel())); e != nil {
		return e
	}
	// Something may have been saved before this server listened.
	look := true
	for {
		if look {
			if e := a.nowWith(func() {}); e != nil {
				return e
			}
			look = false
		}
		m, e := conn.WaitForNotification(ctx)
		if e != nil {
			return e
		}
		var n note
		if json.Unmarshal([]byte(m.Payload), &n) != nil {
			continue
		}
		look = a.told(n)
	}
}

// told takes in what another server says, and tells whether it saved something.
func (a *Engine) told(n note) bool {
	p := &a.pulse
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case n.From == p.name || p.closed:
	case n.Revision > 0:
		return n.Revision > p.revision
	case n.Chat > 0:
		p.hearsAloud(n)
	case n.About != "":
		p.tellWriting(n.About, n.At, n.Spot, n.Person, n.Done)
	default:
		now := time.Now()
		before := p.everyone(now)
		x := p.others[n.From]
		if n.All {
			x.people = nil
		}
		x.people, x.until = append(x.people, n.Here...), now.Add(2*othersEvery+othersEvery/2)
		p.others[n.From] = x
		if !slices.Equal(before, p.everyone(now)) {
			p.tellHere()
		}
	}
	return false
}

// Quiet ends the open streams, so that a server can stop. Their pages find
// another server, or this one when it is back.
func (a *Engine) Quiet() {
	p := &a.pulse
	p.mu.Lock()
	p.closed = true
	for l := range p.listeners {
		l.nudge()
	}
	stop := p.stop
	p.mu.Unlock()
	if stop != nil {
		stop()
	}
	p.done.Wait()
}
