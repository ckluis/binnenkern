package binnenkern

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// CallRecordings lets people who work here record a call. It begins only when
// everybody in the call has said yes, guests included. Whoever comes later says
// yes before they come in, and anybody in the call can end it. Before they
// choose, all of them read who can open the recording and when it is deleted,
// and neither can become more afterwards.
type CallRecordings struct {
	// Resource keeps one record for each recording.
	Resource, About, By, At string
	// Seconds is an optional number, and empty while the call is recorded.
	Seconds string
	// Picture tells that cameras and screens are in it, next to the sound.
	Picture string
	// Wide lets everybody open it who can open the record of the call. Without
	// it, only those who were in the call and work here can.
	Wide string
	// People are the numbers of those who were in the call and work here, and
	// Names is everybody who is in the recording.
	People, Names string
	// Until is when it is deleted.
	Until            string
	Size, Store, Key string
	// Days is how long recordings are kept, 30 unless it says otherwise.
	Days int `json:"Days,omitempty"`
}

const (
	defaultRecordingDays = 30
	mostRecordingDays    = 365
	mostChunk            = 24 << 20
)

var (
	// recordingAsks is how long people have to answer.
	recordingAsks = time.Minute
	// recordingMost is how long one recording can be, and recordingSize how large.
	recordingMost       = 4 * time.Hour
	recordingSize int64 = 3 << 30
	// recordingLast is how long the last piece may take to arrive.
	recordingLast = 20 * time.Second
	// recordingLeft is how long nothing has come in from a server that stopped.
	recordingLeft = 2 * time.Minute
)

func (c *CallRecordings) days() int { return cmp.Or(c.Days, defaultRecordingDays) }

func (a *Engine) checkRecordings() error {
	c := a.config.Calls.Recordings
	if c == nil {
		return nil
	}
	if c.Days < 0 || c.Days > mostRecordingDays {
		return fmt.Errorf("keep recordings for 1 to %d days", mostRecordingDays)
	}
	return a.checkKept("recordings", c.Resource, []wantedField{{c.About, "string", "", true, false, ""}, {c.By, "integer", a.config.IdentityResource, false, false, ""},
		{c.At, "string", "", false, false, ""}, {c.Seconds, "integer", "", false, true, ""}, {c.Picture, "boolean", "", false, false, ""}, {c.Wide, "boolean", "", false, false, ""},
		{c.People, "string", "", false, true, ""}, {c.Names, "string", "", false, true, "personal"}, {c.Until, "string", "", false, false, ""},
		{c.Size, "integer", "", false, true, ""}, {c.Store, "string", "", false, true, ""}, {c.Key, "string", "", false, true, "personal"}})
}

type recordingBook struct {
	*CallRecordings
	full                                                                          *Engine
	r                                                                             *Resource
	about, by, at, seconds, picture, wide, people, names, until, size, store, key string
}

func (a *Engine) recordingBook() *recordingBook {
	if a.config.Calls == nil || a.config.Calls.Recordings == nil {
		return nil
	}
	c, full := a.config.Calls.Recordings, a.writer()
	r := full.resource(c.Resource)
	k := func(name string) string { return r.field(name).Key }
	return &recordingBook{c, full, r, k(c.About), k(c.By), k(c.At), k(c.Seconds), k(c.Picture), k(c.Wide), k(c.People), k(c.Names), k(c.Until), k(c.Size), k(c.Store), k(c.Key)}
}

// taping is a recording that somebody asked for, or that runs. The rules are
// held with the calls, and the file by its own lock, because writing takes time.
type taping struct {
	id, about, seat, name string
	by                    int
	wide, picture, on     bool
	yes                   map[string]bool // seats
	people                []int
	names                 []string
	at                    time.Time
	stop                  *time.Timer

	file sync.Mutex
	out  *sealedWriter
	next int
	row  int
	kept int // how many people and names are written down
	done bool
}

// has notes who is in the recording. The caller holds the calls.
func (t *taping) has(x *callSeat) {
	if x.user > 0 && !slices.Contains(t.people, x.user) {
		t.people = append(t.people, x.user)
	}
	if !slices.Contains(t.names, x.name) {
		t.names = append(t.names, x.name)
	}
}

// tells is what a browser says about a recording before somebody chooses.
func (t *taping) tells(a *Engine) Row {
	return Row{"id": t.id, "by": t.name, "on": t.on, "wide": t.wide, "picture": t.picture, "days": a.announced.Load().Calls.Recordings.days()}
}

// record asks everybody in a call. The caller holds the calls.
func (a *Engine) record(about string, l *liveCall, me *callSeat, wide, picture bool) error {
	if a.announced.Load().Calls.Recordings == nil || me.guest > 0 {
		return forbidden
	}
	if l.tape != nil {
		return fmt.Errorf("%s records this call already", l.tape.name)
	}
	t := &taping{id: me.id + "-" + strconv.FormatInt(time.Now().UnixNano(), 36), about: about, seat: me.id, name: me.name, by: me.user, wide: wide, picture: picture, yes: map[string]bool{me.id: true}}
	l.tape = t
	t.stop = time.AfterFunc(recordingAsks, func() {
		c := &a.calling
		c.mu.Lock()
		defer c.mu.Unlock()
		if l.tape == t && !t.on {
			l.tape = nil
			l.tell()
		}
	})
	a.recordNow(l)
	return nil
}

// recordNow begins when nobody has to answer any more. The caller holds the
// calls.
func (a *Engine) recordNow(l *liveCall) {
	t := l.tape
	if t == nil || t.on {
		return
	}
	for id := range l.seats {
		if !t.yes[id] {
			return
		}
	}
	c := &a.calling
	t.on, t.at = true, time.Now()
	t.has(l.seats[t.seat])
	for _, x := range slices.SortedFunc(maps.Values(l.seats), func(a, b *callSeat) int { return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.id, b.id)) }) {
		t.has(x)
	}
	t.stop.Stop()
	t.stop = time.AfterFunc(recordingMost, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if l.tape == t {
			a.recordStop(l)
			l.tell()
		}
	})
	if c.tapes == nil {
		c.tapes = map[string]*taping{}
	}
	c.tapes[t.id] = t
}

// recordStop ends a recording, or the question. What the browser still has on
// its way may come in. The caller holds the calls.
func (a *Engine) recordStop(l *liveCall) {
	t := l.tape
	if t == nil {
		return
	}
	l.tape = nil
	t.stop.Stop()
	if t.on {
		t.stop = time.AfterFunc(recordingLast, func() { a.recordDone(t) })
	}
}

// recordSeat follows somebody who leaves. The caller holds the calls.
func (a *Engine) recordSeat(l *liveCall, seat string) {
	if l.tape == nil {
		return
	}
	if l.tape.seat == seat || len(l.seats) == 0 {
		a.recordStop(l)
		return
	}
	a.recordNow(l)
}

// agrees tells whether somebody may come in while a call is recorded, or is
// about to be. If not, it gives what they have to know. The caller holds the
// calls.
func (l *liveCall) agrees(a *Engine, seat, allow string) Row {
	if l == nil || l.tape == nil || allow == l.tape.id || l.seats[seat] != nil && l.tape.yes[seat] {
		return nil
	}
	return l.tape.tells(a)
}

// recordState is what one seat sees of a recording. The caller holds the calls.
func (l *liveCall) recordState(a *Engine, me *callSeat) Row {
	if l.tape == nil {
		return nil
	}
	x := l.tape.tells(a)
	x["mine"], x["asks"] = l.tape.seat == me.id, !l.tape.yes[me.id]
	return x
}

// recordingHTTP takes the pieces of a recording that runs, sends one that is
// done, and deletes. Like calls, it holds the engine only for a moment.
func (a *Engine) recordingHTTP(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/api/recording" || a.announced.Load().Calls == nil || a.announced.Load().Calls.Recordings == nil || a.opt.ReadAPI {
		return false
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
	var id Identity
	ok := false
	if e := a.nowWith(func() {
		id, _, ok = a.authenticate(r)
		ok = ok && a.works(id) && id.Role != "" && id.Role != "delivery"
	}); e != nil || !ok {
		result(w, nil, cmp.Or(e, forbidden))
		return true
	}
	q := r.URL.Query()
	switch r.Method {
	case "PUT":
		n, bad := strconv.Atoi(q.Get("n"))
		if bad != nil {
			result(w, nil, fmt.Errorf("expected the number of the piece"))
			return true
		}
		body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, mostChunk))
		if e != nil {
			result(w, nil, fmt.Errorf("a piece of a recording is too large"))
			return true
		}
		next, e := a.recordPiece(id.User, q.Get("of"), n, body, q.Has("last"))
		result(w, Row{"next": next}, e)
	case "GET", "HEAD":
		a.sendRecording(w, r, id, parseID(q.Get("id")))
	case "DELETE":
		result(w, Row{"ok": true}, a.deleteRecording(id, parseID(q.Get("id"))))
	default:
		w.Header().Set("Allow", "GET, HEAD, PUT, DELETE")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
	return true
}

// recordPiece writes what the browser of whoever records sends. It gives the
// number of the piece that it waits for.
func (a *Engine) recordPiece(user int, of string, n int, body []byte, last bool) (int, error) {
	c := &a.calling
	c.mu.Lock()
	t := c.tapes[of]
	c.mu.Unlock()
	if t == nil || t.by != user {
		return 0, missing
	}
	t.file.Lock()
	if t.done {
		t.file.Unlock()
		return 0, missing
	}
	if n == t.next && len(body) > 0 {
		if t.out == nil {
			if e := a.recordFile(t); e != nil {
				t.file.Unlock()
				return 0, e
			}
		}
		if _, e := t.out.Write(body); e != nil {
			t.file.Unlock()
			log.Printf("A recording could not be written: %v", e)
			return 0, fmt.Errorf("the recording could not be stored")
		}
		t.next++
		if t.out.size > recordingSize {
			c.mu.Lock()
			if l := c.on[t.about]; l != nil && l.tape == t {
				a.recordStop(l)
				l.tell()
			}
			c.mu.Unlock()
		}
	}
	c.mu.Lock()
	more := t.row > 0 && t.kept != len(t.people)+len(t.names)
	c.mu.Unlock()
	if more {
		// Somebody came in, and can open it later.
		if e := a.recordingChange(func(d *recordingBook, s *State) error { a.recordNames(d, s, t); return nil }); e != nil {
			log.Printf("Who is in a recording could not be kept: %v", e)
		}
	}
	next := t.next
	t.file.Unlock()
	if last && next > n {
		a.recordDone(t)
	}
	return next, nil
}

// recordFile starts the file and writes down that there is one, so that a
// server that stops finds it again.
func (a *Engine) recordFile(t *taping) error {
	out, name, key, e := a.createSealed()
	if e != nil {
		return e
	}
	e = a.recordingChange(func(d *recordingBook, s *State) error {
		at := t.at.UTC()
		y, e := a.as(Identity{User: t.by, Role: "admin"}).recordingBook().full.applyOperation(s, *d.r, 0, Row{d.About: t.about, d.By: float64(t.by), d.At: at.Format(time.RFC3339), d.Picture: t.picture, d.Wide: t.wide,
			d.Until: at.AddDate(0, 0, d.days()).Format(time.RFC3339), d.Store: name, d.Key: key}, false, keptAction)
		if e == nil {
			t.row = num(y["id"])
			a.recordNames(d, s, t)
		}
		return e
	})
	if e != nil {
		out.Close()
		a.dropBlobs([]string{name})
		return e
	}
	t.out = out
	return nil
}
func (a *Engine) recordNames(d *recordingBook, s *State, t *taping) {
	a.calling.mu.Lock()
	people, names := fitting(slices.Sorted(slices.Values(t.people)), d.r.field(d.People).Limit), cut(strings.Join(t.names, ", "), cmp.Or(d.r.field(d.Names).Limit, 1000))
	t.kept = len(t.people) + len(t.names)
	a.calling.mu.Unlock()
	if y := s.edit(d.r.Route, t.row); y != nil {
		y[d.people], y[d.names] = people, names
	}
}

func (a *Engine) recordingChange(work func(d *recordingBook, s *State) error) error {
	var e error
	for range 3 {
		if e = steady(func() error {
			release, e := a.beginDecision()
			if e != nil {
				return e
			}
			defer release()
			d := a.recordingBook()
			if d == nil {
				return missing
			}
			s := a.state.clone()
			if e = work(d, &s); e != nil {
				return e
			}
			return a.commit(s)
		}); !errors.Is(e, conflict) {
			break
		}
	}
	return e
}

// recordDone closes the file of a recording and makes it ready to be opened.
func (a *Engine) recordDone(t *taping) {
	c := &a.calling
	t.file.Lock()
	if t.done {
		t.file.Unlock()
		return
	}
	t.done = true
	out := t.out
	t.file.Unlock()
	c.mu.Lock()
	t.stop.Stop()
	if l := c.on[t.about]; l != nil && l.tape == t {
		// The browser stopped by itself, such as without room for more.
		l.tape = nil
		l.tell()
	}
	shut := c.shut
	if !shut {
		c.all.Add(1)
	}
	c.mu.Unlock()
	if out != nil {
		if e := out.Close(); e != nil {
			log.Printf("A recording could not be closed: %v", e)
		}
	}
	if shut {
		return // The next start does the rest.
	}
	go func() {
		defer c.all.Done()
		defer func() { c.mu.Lock(); delete(c.tapes, t.id); c.mu.Unlock() }()
		if out == nil {
			return
		}
		if e := a.recordReady(t.row, t); e != nil {
			log.Printf("A recording is not ready: %v", e)
		}
	}()
}

// recordReady writes a recording anew so that a player can jump in it. One in
// which nothing can be read goes.
func (a *Engine) recordReady(id int, t *taping) error {
	var name, key string
	if e := a.nowWith(func() {
		if d := a.recordingBook(); d != nil {
			x := d.full.state.find(d.r.Route, id)
			if x != nil && x[d.seconds] == nil {
				name, key = argString(x, d.store), argString(x, d.key)
			}
		}
	}); e != nil || name == "" {
		return e
	}
	in, e := a.openSealed(name, key)
	if e != nil {
		return e
	}
	defer in.Close()
	drop := func() error {
		e := a.recordingChange(func(d *recordingBook, s *State) error { s.remove(d.r.Route, id); return nil })
		if e == nil {
			a.dropBlobs([]string{name})
		}
		return e
	}
	w, e := readWebm(in, in.size)
	if errors.Is(e, errWebm) {
		return errors.Join(e, drop())
	}
	if e != nil {
		return e
	}
	out, better, secret, e := a.createSealed()
	if e != nil {
		return e
	}
	if e = errors.Join(w.writeTo(out), out.Close()); e == nil {
		e = a.recordingChange(func(d *recordingBook, s *State) error {
			y := s.edit(d.r.Route, id)
			if y == nil {
				return missing // Somebody deleted it in the meantime.
			}
			y[d.seconds], y[d.size], y[d.store], y[d.key] = float64(max(1, int(w.seconds()+.5))), float64(out.size), better, secret
			y["version"] = float64(num(y["version"]) + 1)
			if t != nil {
				a.recordNames(d, s, t)
			}
			return nil
		})
	}
	if e != nil {
		a.dropBlobs([]string{better})
		return e
	}
	a.dropBlobs([]string{name})
	return nil
}

// opensRecording tells whether the caller may open a recording. Nobody gets in
// by being an administrator.
func (a *Engine) opensRecording(d *recordingBook, x Row) bool {
	me := a.actor.User
	if x == nil || me <= 0 || a.actor.Automation != nil || x[d.seconds] == nil || !a.recordingLives(d, x) {
		return false
	}
	if slices.Contains(peopleIn(argString(x, d.people)), me) {
		return true
	}
	if x[d.wide] != true {
		return false
	}
	route, id := splitRecord(argString(x, d.about))
	if p := a.planner(); p != nil && route == p.meetings.Route {
		y := a.main().state.find(route, id)
		return y != nil && p.may(y)
	}
	return a.reads(route, id) && !a.shut(route, id, me)
}
func (a *Engine) recordingLives(d *recordingBook, x Row) bool {
	until, e := time.Parse(time.RFC3339, argString(x, d.until))
	return e == nil && a.now().Before(until)
}

// recordings lists the recordings that the caller can open, the newest first.
// Without a record it lists all of them.
func (a *Engine) recordings(about string) []Row {
	out := []Row{}
	d := a.recordingBook()
	if d == nil {
		return out
	}
	list := d.full.state.all(d.r.Route)
	if about != "" {
		list = d.full.state.where(d.r.Route, d.about, about)
	}
	for _, x := range slices.Backward(slices.Clone(list)) {
		if y := a.recordingRow(d, x); y != nil {
			out = append(out, y)
		}
	}
	return out
}
func (a *Engine) recordingsOf(about []any) []Row {
	if len(about) == 0 {
		return a.recordings("")
	}
	return a.recordings(fmt.Sprint(a.recordLink(about[0])))
}

// recordingOf is one recording, or nothing when the caller cannot open it.
func (a *Engine) recordingOf(id any) Row {
	if d := a.recordingBook(); d != nil {
		if x := d.full.state.find(d.r.Route, parseID(fmt.Sprint(id))); x != nil {
			return a.recordingRow(d, x)
		}
	}
	return nil
}
func (a *Engine) recordingRow(d *recordingBook, x Row) Row {
	if !a.opensRecording(d, x) {
		return nil
	}
	about, id := argString(x, d.about), num(x["id"])
	route, at := splitRecord(about)
	title, href := "", ""
	if p := a.planner(); p != nil && route == p.meetings.Route {
		if y := a.main().state.find(route, at); y != nil && p.may(y) {
			title, href = argString(y, p.title), p.path(at, "")
		}
	} else if a.reads(route, at) && !a.shut(route, at, a.actor.User) {
		if href = a.recordPath(route, at); a.isRoom(route) {
			title = argString(a.room(route, at), "name")
		} else {
			title = a.readTitle(*a.resource(route), a.state.find(route, at))
		}
	}
	by, seconds := num(x[d.by]), num(x[d.seconds])
	return Row{"id": id, "about": about, "route": route, "title": title, "back": href, "at": argString(x, d.at), "until": argString(x, d.until), "by": a.named(by), "seconds": seconds, "long": clockText(seconds), "size": num(x[d.size]),
		"picture": x[d.picture] == true, "wide": x[d.wide] == true, "names": argString(x, d.names), "src": a.apiPath("/api/recording?id=") + strconv.Itoa(id), "delete": a.endsRecording(d, x)}
}

// endsRecording tells who may delete a recording early: whoever made it, and an
// administrator who was in it or may open it.
func (a *Engine) endsRecording(d *recordingBook, x Row) bool {
	return a.actor.User > 0 && a.actor.User == num(x[d.by]) || a.policy == nil && a.opensRecording(d, x)
}

// apiPath is the address of a service, which each company answers for itself.
func (a *Engine) apiPath(path string) string {
	if a.main().opt.Company != "" {
		return "/" + a.main().opt.AppPrefix + path
	}
	return path
}

func clockText(seconds int) string {
	if seconds >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
	}
	return fmt.Sprintf("%d:%02d", seconds/60, seconds%60)
}

func (a *Engine) sendRecording(w http.ResponseWriter, r *http.Request, who Identity, id int) {
	var name, key, title string
	var at time.Time
	if e := a.nowWith(func() {
		me := a.as(who)
		if d := me.recordingBook(); d != nil {
			if x := d.full.state.find(d.r.Route, id); me.opensRecording(d, x) {
				name, key = argString(x, d.store), argString(x, d.key)
				at, _ = time.Parse(time.RFC3339, argString(x, d.at))
				title = cmp.Or(argString(me.recordingRow(d, x), "title"), "Recording")
			}
		}
	}); e != nil {
		result(w, nil, e)
		return
	}
	if name == "" {
		http.NotFound(w, r)
		return
	}
	in, e := a.openSealed(name, key)
	if e != nil {
		http.Error(w, e.Error(), http.StatusGone)
		return
	}
	defer in.Close()
	way := "inline"
	if r.URL.Query().Has("download") {
		way = "attachment"
	}
	h := w.Header()
	h.Set("Content-Type", "video/webm")
	h.Set("Content-Disposition", disposition(way, fileName(title+" "+at.Format(time.DateOnly)+".webm")))
	h.Set("Content-Security-Policy", "default-src 'none'; media-src 'self'; frame-ancestors 'none'; form-action 'none'; base-uri 'none'")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "private, no-store")
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Hour))
	http.ServeContent(w, r, "", time.Time{}, &endingReader{io.NewSectionReader(in, 0, in.size), r.Context()})
}

// endingReader stops a long download when its request ends, such as when
// somebody stops the workspace.
type endingReader struct {
	io.ReadSeeker
	ctx context.Context
}

func (r *endingReader) Read(b []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.ReadSeeker.Read(b)
}

func (a *Engine) deleteRecording(who Identity, id int) error {
	name := ""
	e := a.recordingChange(func(d *recordingBook, s *State) error {
		x := s.find(d.r.Route, id)
		if x == nil || x[d.seconds] == nil {
			return missing
		}
		me := a.as(who)
		if !me.endsRecording(d, x) {
			if !me.opensRecording(d, x) {
				return missing
			}
			return refused{forbidden, "Only whoever recorded this can delete it"}
		}
		name = argString(x, d.store)
		s.remove(d.r.Route, id)
		return nil
	})
	if e == nil {
		a.dropBlobs([]string{name})
	}
	return e
}

// forgetRecordings takes away what was recorded in a meeting that has to be
// forgotten. The files go once the caller has committed.
func (a *Engine) forgetRecordings(s *State, about string) {
	d := a.recordingBook()
	if d == nil {
		return
	}
	for _, x := range slices.Clone(s.where(d.r.Route, d.about, about)) {
		if name := argString(x, d.store); name != "" {
			s.dropped = append(s.dropped, name)
		}
		s.remove(d.r.Route, num(x["id"]))
	}
}

// tidyRecordings deletes what is due, and finishes what a server left that
// stopped in the middle.
func (a *Engine) tidyRecordings() {
	var due, left []int
	var names []string
	c := &a.calling
	if e := a.nowWith(func() {
		d := a.recordingBook()
		if d == nil {
			return
		}
		c.mu.Lock()
		runs := map[int]bool{}
		for _, t := range c.tapes {
			runs[t.row] = true
		}
		c.mu.Unlock()
		for _, x := range d.full.state.all(d.r.Route) {
			id, name := num(x["id"]), argString(x, d.store)
			if !a.recordingLives(d, x) {
				due, names = append(due, id), append(names, name)
			} else if x[d.seconds] == nil && !runs[id] && !a.opt.CheckOnly {
				// A pass knows of no call that is going on.
				path, e := a.blobPath(name)
				if e != nil {
					continue
				}
				if info, e := os.Stat(path); e != nil {
					if errors.Is(e, os.ErrNotExist) {
						due, names = append(due, id), append(names, name)
					}
				} else if time.Since(info.ModTime()) > recordingLeft {
					left = append(left, id)
				}
			}
		}
	}); e != nil {
		return
	}
	if len(due) > 0 {
		if e := a.recordingChange(func(d *recordingBook, s *State) error {
			for _, id := range due {
				s.remove(d.r.Route, id)
			}
			return nil
		}); e != nil {
			log.Printf("Old recordings could not be deleted: %v", e)
		} else {
			a.dropBlobs(names)
		}
	}
	for _, id := range left {
		if e := a.recordReady(id, nil); e != nil {
			log.Printf("A recording is not ready: %v", e)
		}
	}
}

func (a *Engine) startRecordings() {
	if a.recordingBook() == nil || a.opt.ReadAPI {
		return
	}
	stop, done := make(chan struct{}), make(chan struct{})
	a.stopRecordings = func() { close(stop); <-done }
	go func() {
		defer close(done)
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			_ = steady(func() error { a.tidyRecordings(); return nil })
			select {
			case <-stop:
				return
			case <-tick.C:
			}
		}
	}()
}
