package binnenkern

import (
	"cmp"
	"context"
	"crypto/rand"
	_ "embed"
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

// MostInCall is how many people can be in one call.
const MostInCall = 100

// MostAllHeard is how large a call can be in which everybody is heard. In a
// larger one these are the MostHeard who spoke last.
const MostAllHeard = 16

// MostHeard is how many voices somebody hears at a time in a larger call.
const MostHeard = 6

// MostPictures is how many other people somebody sees at a time. In a larger
// call these are the ones who spoke last.
const MostPictures = 7

// ErrCallFull says that nobody else fits in.
var ErrCallFull = errors.New("this call is full")

// ErrCallsBusy says that the server has as much to do as it can.
var ErrCallsBusy = errors.New("this server has no room for more people in calls at the moment. Try again later")

// CallKind is what a stream shows.
type CallKind int

const (
	CallSound CallKind = iota
	CallCamera
	CallScreen
)

// CallSeat is a browser in a call. Live says that sound and pictures can flow.
type CallSeat struct {
	ID   string
	Live bool
}

// CallPlace says whose stream a place in the connection of a browser holds.
type CallPlace struct {
	Seat string
	Kind CallKind
}

// CallServer passes sound and pictures on. It knows rooms and seats by their
// names only, and nothing about people or their rights. The package calls has
// one, and another could take its place.
type CallServer interface {
	// Enter connects a browser that sent an offer, and returns the answer.
	// Changed is called whenever something is different in the room.
	Enter(ctx context.Context, room, seat, offer string, changed func()) (answer string, e error)
	Leave(room, seat string)
	// Share shows the screen of one seat to all others. No seat ends it.
	Share(room, seat string)
	Seats(room, seat string) ([]CallSeat, map[string]CallPlace)
	Close() error
}

// CallWay is another way for browsers to a CallServer that has the method Ways,
// for networks that let nothing but websites through. It is what a browser
// wants to know about a TURN server.
type CallWay struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username"`
	Credential string   `json:"credential"`
}

//go:embed call.js
var callPart string

//go:embed call_record.js
var callRecordJS string

var callJS = callPart + "\n" + callRecordJS

// Calls lets people talk with each other and show their screens, in a room or a
// meeting. Whoever can open the record can join its call, and so can the guests
// of a meeting that says so in CalendarMeetings.Online. The framework keeps
// when a call was and who was in it. It keeps no sound and no picture, unless
// Recordings allows it and everybody in the call does.
type Calls struct {
	// Resource keeps one record for each call.
	Resource, About, By, At, Ended string
	// Going is a yes or no, and yes until everybody has left.
	Going string
	// People are the numbers of those in the call, or of the last ones when it
	// is over.
	People string
	// Waiting is optional text with the names of guests who wait until somebody
	// from the company comes.
	Waiting string `json:"Waiting,omitempty"`
	// Recordings lets people record calls.
	Recordings *CallRecordings `json:"Recordings,omitempty"`
	// On names the lists that have calls.
	On []string
	// Page shows a call, "call" unless it says otherwise.
	Page string `json:"Page,omitempty"`
}

const (
	callBack  = 15 * time.Second // to come back after a reload or a lost line
	callBeat  = 20 * time.Second // then the rights are checked again
	mostOffer = 256 << 10
	mostCalls = 200 // on one server
	// callCalm is how long a browser in a large call waits for more news after
	// some, so that it gets a hundred arrivals in a few parts.
	callCalm = 150 * time.Millisecond
)

func (c *Calls) resources() []string {
	if c == nil {
		return nil
	}
	out := []string{c.Resource}
	if c.Recordings != nil {
		out = append(out, c.Recordings.Resource)
	}
	return out
}

func (a *Engine) checkCalls() error {
	c := a.config.Calls
	if c == nil {
		return nil
	}
	if a.config.IdentityResource == "" || len(c.On) == 0 {
		return fmt.Errorf("calls need people and a list that has them")
	}
	if e := a.checkKept("calls", c.Resource, []wantedField{{c.About, "string", "", true, false, ""}, {c.By, "integer", a.config.IdentityResource, false, false, ""},
		{c.At, "string", "", false, false, ""}, {c.Ended, "string", "", false, true, ""}, {c.People, "string", "", false, true, ""}, {c.Going, "boolean", "", false, false, ""}}); e != nil {
		return e
	}
	if c.Waiting != "" {
		if e := a.checkKept("calls", c.Resource, []wantedField{{c.Waiting, "string", "", false, true, ""}}); e != nil {
			return e
		}
	}
	if e := a.checkRecordings(); e != nil {
		return e
	}
	for _, route := range c.On {
		if a.resource(route) == nil || a.isLine(route) || slices.Contains(a.guarded(), route) {
			return fmt.Errorf("invalid list %q for calls", route)
		}
	}
	return nil
}

func (c *Calls) page(about string) string {
	return "/" + cmp.Or(c.Page, "call") + "?about=" + about
}

// callable gives the name and the place of a record on which the caller can
// have a call, or nothing.
func (a *Engine) callable(route string, id int) (name, href string, ok bool) {
	c := a.config.Calls
	if c == nil || a.main().opt.Calls == nil || a.actor.User <= 0 || a.actor.Automation != nil || !slices.Contains(c.On, route) {
		return
	}
	if p := a.planner(); p != nil && route == p.meetings.Route {
		x := a.main().state.find(route, id)
		// A private meeting is there for its people alone.
		if x == nil || !p.may(x) || x[p.canceled] == true {
			return
		}
		return argString(x, p.title), p.path(id, ""), true
	}
	if !a.reads(route, id) || a.shut(route, id, a.actor.User) {
		return
	}
	if a.isRoom(route) {
		x := a.room(route, id)
		if x == nil || x["archived"] == true {
			return
		}
		return argString(x, "name"), a.recordPath(route, id), true
	}
	return a.readTitle(*a.resource(route), a.state.find(route, id)), a.recordPath(route, id), true
}

// concerned are the people whom a call is for: those in the room, or invited to
// the meeting. Others can join, but nothing calls them.
func (a *Engine) concerned(about string) map[int]bool {
	out := map[int]bool{}
	main := a.main()
	route, id := splitRecord(about)
	if p := main.planner(); p != nil && route == p.meetings.Route {
		if m := p.load(&main.state, id); m != nil {
			out[num(m.row[p.organizer])] = true
			for _, x := range m.people {
				out[num(x[p.user])] = true
			}
		}
	} else if t := main.talk(); t != nil {
		if main.isRoom(route) {
			for _, user := range t.inside(&main.state, id) {
				out[user] = true
			}
		} else {
			for _, x := range main.state.where(t.follows.Route, t.followed, about) {
				out[num(x[t.person])] = true
			}
		}
	}
	delete(out, 0)
	return out
}

type callBook struct {
	*Calls
	full                            *Engine
	r                               *Resource
	about, by, at, end, party, open string
	waits                           string
}

func (a *Engine) callBook() *callBook {
	c := a.config.Calls
	if c == nil {
		return nil
	}
	full := a.writer()
	r := full.resource(c.Resource)
	k := func(name string) string { return r.field(name).Key }
	out := &callBook{Calls: c, full: full, r: r, about: k(c.About), by: k(c.By), at: k(c.At), end: k(c.Ended), party: k(c.People), open: k(c.Going)}
	if c.Waiting != "" {
		out.waits = k(c.Waiting)
	}
	return out
}

// going is the call on a record that is not over.
func (c *callBook) going(s *State, about string) Row {
	for _, x := range s.where(c.r.Route, c.about, about) {
		if x[c.open] == true {
			return x
		}
	}
	return nil
}

// fitting writes down as many people as the field has room for.
func fitting(users []int, limit int) string {
	text := joined(users)
	for limit > 0 && len(text) > limit {
		users = users[:len(users)-1]
		text = joined(users)
	}
	return text
}
func peopleIn(text string) (out []int) {
	for part := range strings.SplitSeq(text, ",") {
		if id := parseID(part); id > 0 {
			out = append(out, id)
		}
	}
	return
}

// callOn tells a page about the call on a record.
func (a *Engine) callOn(route string, id int) Row {
	name, href, ok := a.callable(route, id)
	if !ok {
		return nil
	}
	c, about := a.callBook(), joinRecord(route, id)
	out := Row{"about": about, "route": route, "title": name, "back": href, "href": c.page(about), "going": false, "people": []Row{}, "in": false, "waiting": []string{}, "most": MostInCall, "places": MostAllHeard - 1, "records": c.Recordings != nil}
	if c.Recordings != nil {
		out["keeps"] = c.Recordings.days()
	}
	if x := c.going(&c.full.state, about); x != nil {
		people := []Row{}
		for _, user := range peopleIn(argString(x, c.party)) {
			people = append(people, Row{"id": user, "name": a.named(user)})
			if user == a.actor.User {
				out["in"] = true
			}
		}
		waiting := []string{}
		if text := argString(x, c.waits); text != "" {
			waiting = strings.Split(text, betweenNames)
		}
		// Without anybody from here it is no call yet.
		out["going"], out["people"], out["waiting"] = len(people) > 0 || len(waiting) == 0, people, waiting
		out["since"], out["by"] = argString(x, c.at), a.named(num(x[c.by]))
	}
	return out
}

// callsNow are the calls that go on and are for the caller.
func (a *Engine) callsNow() []Row {
	out := []Row{}
	c := a.callBook()
	if c == nil {
		return out
	}
	for _, x := range c.full.state.where(c.r.Route, c.open, true) {
		about := argString(x, c.about)
		if a.concerned(about)[a.actor.User] {
			if y := a.callOn(splitRecord(about)); y != nil {
				out = append(out, y)
			}
		}
	}
	return out
}

// calling holds the calls of one company on this server.
type calling struct {
	mu    sync.Mutex
	on    map[string]*liveCall
	wait  map[string]map[int]*waiter // guests outside, by call
	tapes map[string]*taping         // recordings of which the file is open
	shut  bool
	all   sync.WaitGroup
}
type liveCall struct {
	seats  map[string]*callSeat
	screen string // the seat that shows its screen
	saving sync.Mutex
	tape   *taping      // that somebody asked for, or that runs
	alone  *time.Timer  // runs while only guests are there
	barred map[int]bool // guests who were taken out
}

// talker is somebody who works here, or a guest of the meeting by the number
// of their line in it.
type talker struct {
	user, guest int
	name        string
}
type callSeat struct {
	id string
	talker
	mic, camera bool
	since       time.Time
	wake        map[chan struct{}]bool
	away        *time.Timer
}

func (l *liveCall) tell() {
	for _, x := range l.seats {
		for wake := range x.wake {
			select {
			case wake <- struct{}{}:
			default:
			}
		}
	}
}

func (a *Engine) callRoom(about string) string {
	return strings.Join([]string{a.config.Name, a.opt.Tenant, a.opt.Company, about}, "\x00")
}

// callHTTP serves /api/call. Like the live stream, it holds the engine only to
// find out who asks.
func (a *Engine) callHTTP(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/api/call" || a.opt.Calls == nil || a.announced.Load().Calls == nil || a.opt.ReadAPI {
		return false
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
	about, id := r.URL.Query().Get("about"), Identity{}
	// may checks the rights, at the start and again while the call goes on.
	a.callLine(w, r, about, func() (who talker, e error) {
		if x := a.nowWith(func() {
			var ok bool
			if id, _, ok = a.authenticate(r); !ok || !a.works(id) || id.Role == "" || id.Role == "delivery" {
				e = forbidden
				return
			}
			me := a.as(id)
			if _, _, ok = me.callable(splitRecord(about)); !ok {
				e = missing
				return
			}
			who = talker{user: id.User, name: me.named(id.User)}
		}); x != nil {
			e = x
		}
		return
	})
	return true
}

// callLine answers a browser that takes part in a call.
func (a *Engine) callLine(w http.ResponseWriter, r *http.Request, about string, may func() (talker, error)) {
	who, e := may()
	if e != nil {
		result(w, nil, e)
		return
	}
	if r.Method == "GET" {
		a.callEvents(w, r, about, who, func() bool { _, e := may(); return e == nil })
		return
	}
	var in struct {
		Do, Seat, Offer     string
		Name, Allow         string
		Wide, Picture, Yes  bool
		Mic, Camera, Screen *bool
	}
	r.Body = http.MaxBytesReader(w, r.Body, mostOffer)
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		http.Error(w, "expected one JSON object", 400)
		return
	}
	c := &a.calling
	mine := func() (*liveCall, *callSeat) {
		l := c.on[about]
		if l == nil || l.seats[in.Seat] == nil || !l.seats[in.Seat].is(who) {
			return nil, nil
		}
		return l, l.seats[in.Seat]
	}
	switch in.Do {
	case "enter":
		if who.name == "" {
			if who.name = cut(cleanLine(in.Name), 80); who.name == "" {
				result(w, nil, fmt.Errorf("write your name first"))
				return
			}
		}
		x, e := a.enterCall(r.Context(), about, in.Seat, in.Offer, in.Allow, who, in.Mic != nil && *in.Mic, in.Camera != nil && *in.Camera)
		result(w, x, e)
	case "say":
		c.mu.Lock()
		l, me := mine()
		if me == nil {
			c.mu.Unlock()
			result(w, nil, missing)
			return
		}
		share := false
		if in.Mic != nil {
			me.mic = *in.Mic
		}
		if in.Camera != nil {
			me.camera = *in.Camera
		}
		if in.Screen != nil {
			if *in.Screen && l.screen != "" && l.screen != me.id {
				name := l.seats[l.screen].name
				c.mu.Unlock()
				result(w, nil, fmt.Errorf("%s shows a screen already", name))
				return
			}
			if share = *in.Screen != (l.screen == me.id); share {
				if l.screen = ""; *in.Screen {
					l.screen = me.id
				}
				a.opt.Calls.Share(a.callRoom(about), l.screen)
			}
		}
		l.tell()
		c.mu.Unlock()
		reply(w, Row{"ok": true})
	case "record", "allow", "stop":
		c.mu.Lock()
		defer c.mu.Unlock()
		l, me := mine()
		if me == nil {
			result(w, nil, missing)
			return
		}
		switch {
		case in.Do == "record":
			if e := a.record(about, l, me, in.Wide, in.Picture); e != nil {
				result(w, nil, e)
				return
			}
		case in.Do == "stop" || !in.Yes:
			// One no is enough, and nobody hears whose it was.
			if l.tape != nil && (in.Do == "stop" || in.Allow == l.tape.id) {
				a.recordStop(l)
			}
		case l.tape != nil && in.Allow == l.tape.id:
			l.tape.yes[me.id] = true
			a.recordNow(l)
		}
		l.tell()
		reply(w, Row{"ok": true})
	case "leave":
		c.mu.Lock()
		_, me := mine()
		c.mu.Unlock()
		if me != nil {
			a.leaveCall(about, me.id)
		}
		reply(w, Row{"ok": true})
	case "out":
		if who.guest > 0 {
			result(w, nil, forbidden)
			return
		}
		result(w, Row{"ok": true}, a.takeOut(about, in.Seat))
	case "ways":
		if a.waitsOutside(about, who) {
			a.knocks(about, who, in.Name)
			reply(w, Row{"ways": []CallWay{}, "wait": true})
			return
		}
		c.mu.Lock()
		tape := c.on[about].agrees(a, in.Seat, in.Allow)
		c.mu.Unlock()
		if tape != nil {
			reply(w, Row{"ways": []CallWay{}, "recorded": tape})
			return
		}
		ways := []CallWay{}
		if x, ok := a.opt.Calls.(interface{ Ways() []CallWay }); ok {
			ways = append(ways, x.Ways()...)
		}
		reply(w, Row{"ways": ways})
	default:
		result(w, nil, fmt.Errorf("choose ways, enter, say, out or leave"))
	}
}

func (a *Engine) enterCall(ctx context.Context, about, seat, offer, allow string, who talker, mic, camera bool) (Row, error) {
	c := &a.calling
	c.mu.Lock()
	if c.shut {
		c.mu.Unlock()
		return nil, missing
	}
	if c.on == nil {
		c.on = map[string]*liveCall{}
	}
	l := c.on[about]
	if who.guest > 0 {
		if e := l.lets(who, seat); e != nil {
			c.mu.Unlock()
			return nil, e
		}
		if !l.hosted() {
			c.mu.Unlock()
			return Row{"wait": true}, nil
		}
	}
	if l == nil {
		if len(c.on) >= mostCalls {
			c.mu.Unlock()
			return nil, fmt.Errorf("too many calls go on here at the moment")
		}
		l = &liveCall{seats: map[string]*callSeat{}}
		c.on[about] = l
	}
	me := l.seats[seat]
	if me != nil && !me.is(who) {
		c.mu.Unlock()
		return nil, forbidden
	}
	if tape := l.agrees(a, seat, allow); tape != nil {
		c.mu.Unlock()
		return Row{"recorded": tape}, nil
	}
	c.comesIn(about, who)
	fresh := me == nil
	if fresh {
		if len(l.seats) >= MostInCall {
			c.mu.Unlock()
			return nil, ErrCallFull
		}
		me = &callSeat{id: rand.Text(), since: time.Now(), wake: map[chan struct{}]bool{}}
		l.seats[me.id] = me
	}
	me.talker, me.mic, me.camera = who, mic, camera
	if l.tape != nil {
		l.tape.yes[me.id] = true
	}
	l.minds(a, about)
	a.awaitSeat(about, me)
	c.mu.Unlock()
	answer, e := a.opt.Calls.Enter(ctx, a.callRoom(about), me.id, offer, func() { a.callMoved(about) })
	if e != nil {
		if fresh {
			a.leaveCall(about, me.id)
		}
		return nil, e
	}
	c.mu.Lock()
	// Only whoever got in is in the recording, and can open it.
	if l.tape != nil && l.tape.on && l.seats[me.id] == me {
		l.tape.has(me)
	}
	if l.screen != "" {
		// Whoever just came sees the screen as well. After a reload nobody
		// shows one any more.
		if l.screen == me.id {
			l.screen = ""
		}
		a.opt.Calls.Share(a.callRoom(about), l.screen)
	}
	l.tell()
	c.mu.Unlock()
	if e := a.keepCall(about, l, who.user); e != nil {
		log.Printf("A call could not be kept: %v", e)
		a.leaveCall(about, me.id)
		return nil, fmt.Errorf("the call cannot start right now. Try again in a moment")
	}
	return Row{"seat": me.id, "answer": answer}, nil
}

// awaitSeat takes somebody out who does not listen any more. The caller holds
// the calls.
func (a *Engine) awaitSeat(about string, x *callSeat) {
	if x.away != nil {
		x.away.Stop()
	}
	x.away = time.AfterFunc(callBack, func() { a.leaveCall(about, x.id) })
}

func (a *Engine) leaveCall(about, seat string) {
	c := &a.calling
	c.mu.Lock()
	l := c.on[about]
	if l == nil || l.seats[seat] == nil {
		c.mu.Unlock()
		return
	}
	x := l.seats[seat]
	x.away.Stop()
	delete(l.seats, seat)
	for wake := range x.wake {
		close(wake)
	}
	if l.screen == seat {
		l.screen = ""
	}
	a.recordSeat(l, seat)
	if l.minds(a, about); len(l.seats) == 0 && !c.shut {
		delete(c.on, about)
	}
	l.tell()
	c.mu.Unlock()
	a.opt.Calls.Leave(a.callRoom(about), seat)
	// Whoever looked in between saw the server as it was before.
	a.callMoved(about)
	a.keepLater(about, l)
}

// callMoved tells everybody that the connections changed.
func (a *Engine) callMoved(about string) {
	c := &a.calling
	c.mu.Lock()
	defer c.mu.Unlock()
	if l := c.on[about]; l != nil {
		l.tell()
	}
}

func (a *Engine) keepLater(about string, l *liveCall) {
	c := &a.calling
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.shut {
		return
	}
	c.all.Add(1)
	go func() {
		defer c.all.Done()
		if e := a.keepCall(about, l, 0); e != nil {
			log.Printf("A call could not be kept: %v", e)
		}
	}()
}

// keepCall writes down who is in a call, so that others see it and can join.
func (a *Engine) keepCall(about string, l *liveCall, by int) error {
	if l != nil {
		l.saving.Lock()
		defer l.saving.Unlock()
	}
	var e error
	for range 3 {
		// Another server may have saved something at the same moment.
		if e = a.writeCall(about, l, by); !errors.Is(e, conflict) {
			break
		}
	}
	return e
}
func (a *Engine) writeCall(about string, l *liveCall, by int) error {
	return steady(func() error {
		release, e := a.beginDecision()
		if e != nil {
			return e
		}
		defer release()
		d := a.callBook()
		if d == nil {
			return nil
		}
		a.calling.mu.Lock()
		now := a.calling.on[about]
		waiting := ""
		if d.waits != "" {
			waiting = a.calling.outside(about)
		}
		over := now == nil && waiting == ""
		users := []int{}
		if l != nil {
			for _, x := range l.seats {
				if x.user > 0 {
					users = append(users, x.user)
				}
			}
		}
		a.calling.mu.Unlock()
		if now != nil && now != l {
			return nil // The next call goes on with the same record.
		}
		slices.Sort(users)
		users = slices.Compact(users)
		x := d.going(&d.full.state, about)
		if x == nil && waiting != "" && by == 0 {
			by = a.hostOf(about)
		}
		if x == nil && (over || len(users) == 0 && waiting == "" || by == 0) {
			return nil
		}
		s := d.full.state.clone()
		at := d.full.now().UTC().Format(time.RFC3339)
		if x == nil {
			row := Row{d.About: about, d.By: float64(by), d.At: at, d.People: fitting(users, d.r.field(d.People).Limit), d.Going: true}
			if waiting != "" {
				row[d.Waiting] = waiting
			}
			_, e := a.as(Identity{User: by, Role: "admin"}).callBook().full.applyOperation(&s, *d.r, 0, row, false, keptAction)
			if e != nil {
				return e
			}
			return a.commit(s)
		}
		text := fitting(users, d.r.field(d.People).Limit)
		if !over && text == argString(x, d.party) && waiting == argString(x, d.waits) {
			return nil
		}
		y := s.edit(d.r.Route, num(x["id"]))
		if over {
			y[d.end], y[d.open] = at, false
		} else if text != "" || waiting != "" {
			y[d.party] = text
		}
		if d.waits != "" {
			y[d.waits] = waiting
		}
		y["version"] = float64(num(y["version"]) + 1)
		return a.commit(s)
	})
}

// endCalls closes what a server left open when it stopped.
func (a *Engine) endCalls() {
	d := a.callBook()
	if d == nil || a.opt.Calls == nil || a.opt.CheckOnly {
		return
	}
	e := steady(func() error {
		release, e := a.beginDecision()
		if e != nil {
			return e
		}
		defer release()
		s := a.state.clone()
		open := s.where(d.r.Route, d.open, true)
		if len(open) == 0 {
			return nil
		}
		for _, x := range slices.Clone(open) {
			y := s.edit(d.r.Route, num(x["id"]))
			y[d.end], y[d.open] = a.now().UTC().Format(time.RFC3339), false
			if d.waits != "" {
				y[d.waits] = ""
			}
			y["version"] = float64(num(y["version"]) + 1)
		}
		return a.commit(s)
	})
	if e != nil {
		log.Printf("Old calls could not be closed: %v", e)
	}
}

// close ends the calls of this company. Browsers come back by themselves when
// the server is there again.
func (c *calling) close(server CallServer, room func(string) string) {
	c.mu.Lock()
	c.shut = true
	type one struct{ room, seat string }
	var all []one
	for _, list := range c.wait {
		for _, x := range list {
			x.gone.Stop()
		}
	}
	var tapes []*taping
	for _, t := range c.tapes {
		t.stop.Stop()
		tapes = append(tapes, t)
	}
	for about, l := range c.on {
		if l.tape != nil {
			l.tape.stop.Stop()
		}
		if l.alone != nil {
			l.alone.Stop()
		}
		for id, x := range l.seats {
			x.away.Stop()
			for wake := range x.wake {
				close(wake)
			}
			all = append(all, one{room(about), id})
		}
		clear(l.seats)
	}
	c.mu.Unlock()
	for _, x := range all {
		server.Leave(x.room, x.seat)
	}
	for _, t := range tapes {
		t.file.Lock()
		if !t.done && t.out != nil {
			if e := t.out.Close(); e != nil {
				log.Printf("A recording could not be closed: %v", e)
			}
		}
		t.done = true
		t.file.Unlock()
	}
	c.all.Wait()
}

// callEvents tells a browser who is in the call and whose stream is where, as
// long as it is in it.
func (a *Engine) callEvents(w http.ResponseWriter, r *http.Request, about string, who talker, may func() bool) {
	seat, wake := r.URL.Query().Get("seat"), make(chan struct{}, 1)
	c := &a.calling
	c.mu.Lock()
	l := c.on[about]
	if l == nil || l.seats[seat] == nil || !l.seats[seat].is(who) {
		c.mu.Unlock()
		// The browser asks to come in again.
		w.WriteHeader(http.StatusNoContent)
		return
	}
	me := l.seats[seat]
	me.away.Stop()
	me.wake[wake] = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if delete(me.wake, wake); len(me.wake) == 0 && l.seats[seat] == me && !c.shut {
			a.awaitSeat(about, me)
		}
	}()
	h := http.NewResponseController(w)
	h.SetReadDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	send := func(text string) bool {
		h.SetWriteDeadline(time.Now().Add(streamWrite))
		_, e := fmt.Fprint(w, text)
		return e == nil && h.Flush() == nil
	}
	beat := time.NewTicker(callBeat)
	defer beat.Stop()
	// After a restart the browser comes in again by itself.
	over := func() {
		c.mu.Lock()
		shut := c.shut
		c.mu.Unlock()
		if !shut {
			send("event: over\ndata: {}\n\n")
		}
	}
	send("retry: 1000\n\n")
	// A page that asks for parts gets everybody once, and then only the people
	// of whom something changed and those who left.
	parts := r.URL.Query().Has("parts")
	var known map[string]string
	for {
		x := a.callState(about, seat)
		if x == nil {
			// The seat went while the last state was on its way.
			over()
			return
		}
		crowd := len(x["people"].([]Row)) > MostAllHeard
		if parts {
			known = onlyNews(x, known)
		}
		if !send("data: " + string(encode(x)) + "\n\n") {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case _, ok := <-wake:
			if !ok {
				over()
				return
			}
			if crowd {
				select {
				case <-time.After(callCalm):
				case <-r.Context().Done():
					return
				}
			}
		case <-beat.C:
			if !may() {
				a.leaveCall(about, seat)
				send("event: over\ndata: {}\n\n")
				return
			}
		}
	}
}

// onlyNews leaves in a state of a call what the browser does not know yet, and
// returns what it knows then. The first state is whole.
func onlyNews(x Row, known map[string]string) map[string]string {
	now, people, gone := map[string]string{}, []Row{}, []string{}
	for _, p := range x["people"].([]Row) {
		seat, text := p["seat"].(string), string(encode(p))
		if now[seat] = text; known[seat] != text {
			people = append(people, p)
		}
	}
	if known != nil {
		for seat := range known {
			if now[seat] == "" {
				gone = append(gone, seat)
			}
		}
		slices.Sort(gone)
		x["people"], x["gone"] = people, gone
	}
	return now
}

func (a *Engine) callState(about, seat string) Row {
	seats, places := a.opt.Calls.Seats(a.callRoom(about), seat)
	live := map[string]bool{}
	for _, x := range seats {
		live[x.ID] = x.Live
	}
	c := &a.calling
	c.mu.Lock()
	defer c.mu.Unlock()
	l := c.on[about]
	if l == nil || l.seats[seat] == nil {
		return nil
	}
	// Whoever came first stands first, also when two come within a millisecond.
	inside := slices.SortedFunc(maps.Values(l.seats), func(x, y *callSeat) int {
		return cmp.Or(x.since.Compare(y.since), cmp.Compare(x.id, y.id))
	})
	people, me := []Row{}, l.seats[seat]
	for _, x := range inside {
		id := x.user
		if me.guest > 0 {
			id = 0 // Numbers are for people who work here.
		}
		people = append(people, Row{"seat": x.id, "id": id, "guest": x.guest > 0, "name": x.name, "mic": x.mic, "camera": x.camera, "screen": l.screen == x.id, "live": live[x.id], "me": x.id == seat, "since": x.since.UnixMilli()})
	}
	at := Row{}
	for mid, p := range places {
		if l.seats[p.Seat] == nil {
			continue // They left, and the server is about to let them go.
		}
		at[mid] = Row{"seat": p.Seat, "kind": []string{"sound", "camera", "screen"}[p.Kind]}
	}
	// Guests alone hear that the call ends soon.
	return Row{"people": people, "places": at, "alone": me.guest > 0 && !l.hosted(), "tape": l.recordState(a, me)}
}

// hasCall tells whether a page may hear about the calls on a record.
func (a *Engine) hasCall(route string, id int) bool {
	_, _, ok := a.callable(route, id)
	return ok
}
