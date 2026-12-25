package binnenkern

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"maps"
	"math"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Servers of one application take turns to save. One that waits for its turn
// already works out what the saves of its people change. When the turn comes, a
// save uses that only when nothing it looked at has changed since. Otherwise it
// is decided again, as if nobody had prepared it.
//
// Only what a save or an action does to the records is prepared, see decideWith.
// Who may do it, the numbers of new records, the checks before a commit and the
// commit itself belong to the turn. A server that is alone never waits for another, so
// it prepares nothing.
//
// To be sure that nothing is missed, everything that a decision reads from the
// records goes through store.go and far.go, which note it here. A question to
// PostgreSQL that nobody described counts as a look at everything. So does a
// look at anything that is not a record, unless it is still the same.

// reads tells what a decision looked at.
type reads struct {
	// within is above zero while a method that noted what it reads does its work.
	within  atomic.Int32
	records map[subject]bool
	// values holds the values that were looked up, by list and key.
	values map[column]map[any]bool
	// lists were read or counted as a whole, and ends are the ones whose last
	// number mattered for something else than the next one.
	lists, ends map[string]bool
	whole       atomic.Bool
	// routes numbers the lists that got new records, and most counts those.
	routes []string
	most   map[string]int
}

// Records that are new in a prepared save have a number that no real one has.
// It is replaced in the turn. After the mark come three digits for the list and
// four that count its new records. It has as many digits as fit in a field, and
// no country gives out barcodes that begin like this.
const (
	bornMark  = "184067"
	bornFirst = 184067_000_0000
	bornLast  = bornFirst + 999_9999
	bornStep  = 10000
)

var bornText = regexp.MustCompile(`\d+`)

func isBorn(id int) bool { return id >= bornFirst && id <= bornLast }

func (s State) reads() *reads {
	if s.index == nil {
		return nil
	}
	return s.index.seen
}

// looks notes something, and gives what ends the look. Whatever is read
// meanwhile belongs to it.
func (p *reads) looks(note func()) func() {
	if p == nil {
		return func() {}
	}
	if p.within.Load() == 0 {
		note()
	}
	p.within.Add(1)
	return func() { p.within.Add(-1) }
}
func (p *reads) record(route string, id int) {
	if p != nil && p.within.Load() == 0 {
		p.records[subject{route, id}] = true
	}
}
func (p *reads) value(route, key string, value any) {
	c := column{route, key}
	if p.values[c] == nil {
		p.values[c] = map[any]bool{}
	}
	p.values[c][value] = true
}

// everything is for a look that nothing describes better.
func (p *reads) everything() {
	if p != nil && p.within.Load() == 0 {
		p.whole.Store(true)
	}
}

// next gives the identifier of a new record.
func (s State) next(route string) int {
	p := s.reads()
	defer p.looks(func() {})()
	id := max(s.Sequences[route], s.last(route)) + 1
	if p == nil {
		return id
	}
	if !isBorn(id) {
		i := slices.Index(p.routes, route)
		if i < 0 {
			i = len(p.routes)
			p.routes = append(p.routes, route)
		}
		id = bornFirst + i*bornStep + 1
	}
	p.most[route] = max(p.most[route], (id-bornFirst)%bornStep)
	return id
}

// stands tells whether a number stands for a new record of this decision, and
// not for something that only looks like it. The one before the first stands
// for the last record that was there, as in "read up to here".
func (p *reads) stands(id int) bool {
	if !isBorn(id) {
		return false
	}
	i, n := (id-bornFirst)/bornStep, (id-bornFirst)%bornStep
	return i < len(p.routes) && n <= p.most[p.routes[i]]
}

// revised tells what one or more revisions changed.
type revised struct {
	first, last int
	records     []renewed
	// lists changed in a way that is not known by record.
	lists []string
	// other tells that something else than records and events changed.
	other bool
}

// renewed is a record that changed. One that does not exist is nil.
type renewed struct {
	route         string
	id            int
	before, after Row
}

// clash tells whether something that a decision looked at has changed.
func (p *reads) clash(list []revised) bool {
	for _, c := range list {
		if c.other || p.whole.Load() {
			return true
		}
		for _, route := range c.lists {
			if p.touches(route) {
				return true
			}
		}
		for _, x := range c.records {
			switch {
			case p.records[subject{x.route, x.id}]:
				return true
			case p.lists[x.route]:
				return true
			case p.ends[x.route] && (x.before == nil) != (x.after == nil):
				return true
			}
		}
		for on, values := range p.values {
			for _, x := range c.records {
				if x.route == on.route && (values[x.before[on.key]] || values[x.after[on.key]]) {
					return true
				}
			}
		}
	}
	return false
}
func (p *reads) touches(route string) bool {
	if p.lists[route] || p.ends[route] {
		return true
	}
	for x := range p.records {
		if x.alias == route {
			return true
		}
	}
	for x := range p.values {
		if x.route == route {
			return true
		}
	}
	return false
}

// keptChanges is how many revisions a server remembers the changes of.
const keptChanges = 2000

// noteChanges keeps what a commit or another server changed, once this server
// prepares saves. The caller holds the engine and is about to adopt it.
func (a *Engine) noteChanges(next *State) {
	if !a.prepares {
		return
	}
	if next.index == nil || next.touched == nil {
		a.past = nil // Everything may be different.
		return
	}
	records, same := a.state.besides(next)
	c := revised{first: a.state.Revision + 1, last: next.Revision, records: records, other: !same}
	if h := next.heard; h != nil {
		c.records, c.lists = append(c.records, h.records...), h.lists
	}
	for route, ids := range next.touched {
		for id := range ids {
			c.records = append(c.records, renewed{route, id, next.before(route, id), next.find(route, id)})
		}
	}
	a.past = append(a.past, c)
	if n := len(a.past) - keptChanges; n > 0 {
		a.past = slices.Delete(a.past, 0, n)
	}
}

// besides compares everything but the records, the events and the last numbers
// in use. A sequence belongs to a record, so one that began or went on counts
// as a look at that record or a change of it.
func (s *State) besides(next *State) (records []renewed, same bool) {
	x, y := *s, *next
	x.Sequences, y.Sequences = nil, nil
	if !bytes.Equal(x.brief(), y.brief()) || len(y.Runs) < len(x.Runs) || len(y.Jobs) < len(x.Jobs) || len(y.Fired) < len(x.Fired) {
		return nil, false
	}
	for _, h := range y.historySince(x) {
		switch h.Kind {
		case "run":
			i, _ := strconv.Atoi(h.Key)
			records = append(records, renewed{route: y.Runs[i].Resource, id: y.Runs[i].Record})
		case "fired":
			part := strings.SplitN(h.Key, "/", 3)
			if len(part) < 3 || parseID(part[1]) < 1 {
				return nil, false
			}
			records = append(records, renewed{route: part[0], id: parseID(part[1])})
		}
	}
	return records, true
}

// since lists what changed after a revision. It is false when that is unknown.
func (a *Engine) changedSince(revision int) ([]revised, bool) {
	at := a.state.Revision
	i := len(a.past)
	for ; i > 0 && at > revision; i-- {
		if a.past[i-1].last != at {
			return nil, false
		}
		at = a.past[i-1].first - 1
	}
	return a.past[i:], at == revision
}

// prepared is a decision from before the turn.
type prepared struct {
	reads
	actor   Identity
	version int64
	route   string
	given   string
	at      time.Time
	base    State
	made    State
	record  int
	ready   bool
}

// rehearsed ends a request that ran to prepare its save.
type rehearsed struct{}

// oldest is how long a preparation is good for. A new quarter of an hour can
// be a new day somewhere.
const oldest = 20 * time.Second

func (p *prepared) fresh(now time.Time) bool {
	return now.Sub(p.at) < oldest && !now.Before(p.at) && now.Truncate(15*time.Minute).Equal(p.at.Truncate(15*time.Minute))
}

// rehearse runs a request until it has decided what it changes. The caller has
// the engine for itself.
func (a *Engine) rehearse(run func()) (out *prepared) {
	p := &prepared{reads: reads{records: map[subject]bool{}, values: map[column]map[any]bool{}, lists: map[string]bool{}, ends: map[string]bool{}, most: map[string]int{}}}
	untold, owing, chain := a.untold, a.owing, a.chain
	a.rehearsal = p
	defer func() {
		a.rehearsal = nil
		if a.state.index != nil {
			a.state.index.seen = nil
		}
		if a.db != nil {
			a.db.seen.Store(nil)
		}
		if len(a.untold) != len(untold) {
			p.ready = false
		}
		a.untold, a.owing, a.chain = untold, owing, chain
		a.forgetCaller()
		// Whatever went wrong shows again when the request has its turn.
		recover()
		if p.ready {
			out = p
		}
	}()
	run()
	return nil
}

// mayPrepare tells whether everything a decision reads is noted. What another
// company of the same server holds is not.
func (a *Engine) mayPrepare() bool {
	return !a.opt.SaveApart && a.state.index != nil && a.machine == nil && a.opt.Company == "" && len(a.state.Companies) == 0
}

// Prepared counts the saves that this server prepared while another one had the
// turn: those it could use, and those it had to decide again.
func (a *Engine) Prepared() (used, again int64) {
	return a.helped.Load(), a.wasted.Load()
}

// decideDocument tells what a document and its lines become.
func (a *Engine) decideDocument(root *Engine, r Resource, id int, in Row) (State, Row, error) {
	return a.decideWith(root, a.state, r.Route, []any{id, in}, func(s *State) (Row, error) {
		return a.applyDocument(s, r, id, in, true, "")
	})
}

// decideWith gives what do makes of the state, and the record of the list that
// it is about. It uses what was prepared when that still stands. Given is all
// that do knows besides the state. Root holds the state, and a decides.
func (a *Engine) decideWith(root *Engine, from State, route string, given []any, do func(*State) (Row, error)) (State, Row, error) {
	if p := root.rehearsal; p != nil {
		p.actor, p.version, p.route, p.given, p.at = a.actor, root.version, route, string(encode(given)), a.now()
		p.base = root.state
		root.state.index.seen = &p.reads
		if root.db != nil {
			root.db.seen.Store(&p.reads)
		}
		s := from.clone()
		if x, e := do(&s); e == nil {
			p.made, p.record, p.ready = s, num(x["id"]), true
		}
		panic(rehearsed{})
	}
	if p := root.preparation; p != nil {
		root.preparation = nil
		root.wasted.Add(1)
		if p.actor.same(a.actor) && p.version == root.version && p.route == route && p.fresh(a.now()) && p.given == string(encode(given)) {
			if s, x := from.transplant(root, p); x != nil {
				root.wasted.Add(-1)
				root.helped.Add(1)
				if root.opt.CheckPrepared {
					again := from.clone()
					if _, e := do(&again); e != nil {
						return State{}, nil, fmt.Errorf("prepared differently: %w", e)
					}
					if e := sameOutcome(again, s); e != nil {
						return State{}, nil, e
					}
				}
				return s, x, nil
			}
		}
	}
	var other State
	var twin Row
	if root.opt.CheckPrepared && root.mayPrepare() {
		var e error
		if other, twin, e = a.rehearseTwice(root, from, route, given, do); e != nil {
			return State{}, nil, e
		}
	}
	s := from.clone()
	x, e := do(&s)
	if e == nil && twin != nil {
		e = sameOutcome(s, other)
	}
	return s, x, e
}
func (id Identity) same(other Identity) bool { return reflect.DeepEqual(id, other) }

// rehearseTwice prepares a save during its own turn, to compare. See
// Options.CheckPrepared. It also compares what comes of it when others took
// numbers and began a sequence in between.
func (a *Engine) rehearseTwice(root *Engine, from State, route string, given []any, do func(*State) (Row, error)) (State, Row, error) {
	key, hash, origin, principal, acting := root.commandKey, root.commandHash, root.origin, root.principal, root.acting
	p := root.rehearse(func() { a.decideWith(root, from, route, given, do) })
	root.commandKey, root.commandHash, root.origin, root.principal, root.acting = key, hash, origin, principal, acting
	if p == nil {
		return State{}, nil, nil
	}
	if p.given != string(encode(given)) {
		return State{}, nil, fmt.Errorf("a decision changed what it was given")
	}
	later := from
	later.Sequences = maps.Clone(from.Sequences)
	if later.Sequences == nil {
		later.Sequences = map[string]int{}
	}
	for i, route := range p.routes {
		later.Sequences[route] = max(from.Sequences[route], from.last(route)) + 11 + i
	}
	later.Revision += 3
	later.Runs = append(slices.Clip(from.Runs), Run{ID: len(from.Runs) + 1, Status: "done"})
	if s, x := later.transplant(root, p); x != nil {
		other := later.clone()
		if _, e := do(&other); e != nil {
			return State{}, nil, fmt.Errorf("prepared differently: %w", e)
		}
		if e := sameOutcome(other, s); e != nil {
			return State{}, nil, fmt.Errorf("later %w", e)
		}
	}
	s, x := from.transplant(root, p)
	return s, x, nil
}

var clockText = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?Z`)

// sameOutcome compares what two decisions changed.
func sameOutcome(x, y State) error {
	list := func(s State) Row {
		out := Row{}
		for route, ids := range s.touched {
			for id := range ids {
				out[fmt.Sprint(route, " ", id)] = s.find(route, id)
			}
		}
		events := []Row{}
		for _, e := range s.Events[len(s.Events)-min(len(s.Events), 1000):] {
			e = maps.Clone(e)
			delete(e, "at")
			events = append(events, e)
		}
		out["events"], out["sequences"] = events, s.Sequences
		out["runs"], out["jobs"], out["fired"] = s.Runs[len(s.Runs)-min(len(s.Runs), 100):], s.Jobs[len(s.Jobs)-min(len(s.Jobs), 100):], s.Fired
		return out
	}
	one, two := list(x), list(y)
	for k := range one {
		// They were decided a moment after each other.
		if !bytes.Equal(clockText.ReplaceAll(encode(one[k]), nil), clockText.ReplaceAll(encode(two[k]), nil)) {
			return fmt.Errorf("prepared differently: %s is %s and was %s", k, encode(one[k]), encode(two[k]))
		}
	}
	if len(one) != len(two) {
		return fmt.Errorf("prepared differently: %d records and %d", len(one), len(two))
	}
	return nil
}

// transplant puts what was prepared into the current state. It gives no record
// when something it looked at has changed, or when it did more than change
// records and tell about it.
func (from State) transplant(root *Engine, p *prepared) (State, Row) {
	list, known := root.changedSince(p.base.Revision)
	if !known || p.clash(list) {
		return State{}, nil
	}
	made := &p.made
	if made.held != nil || made.made != nil || made.pendingCleanup != nil || len(made.dropped) > 0 || len(made.retold) > 0 || len(made.recast) > 0 || !p.base.onlyAdds(made) {
		return State{}, nil
	}
	next := from.clone()
	next.receipt = made.receipt
	first := map[string]int{}
	for _, route := range p.routes {
		first[route] = max(next.Sequences[route], next.last(route))
	}
	ids := func(id int) int {
		if !p.stands(id) {
			return id
		}
		id -= bornFirst
		return first[p.routes[id/bornStep]] + id%bornStep
	}
	for route, n := range made.Sequences {
		if n != p.base.Sequences[route] {
			if next.Sequences == nil {
				next.Sequences = map[string]int{}
			}
			next.Sequences[route] = max(next.Sequences[route], ids(n))
		}
	}
	whole := true
	place := func(v any) any { return p.placed(v, ids, &whole) }
	for route, touched := range made.touched {
		for _, id := range slices.Sorted(maps.Keys(touched)) {
			x := made.find(route, id)
			if x == nil {
				if !isBorn(id) {
					next.remove(route, id)
				}
				continue
			}
			y := place(x).(Row)
			next.put(route, y)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, x := range made.Events[len(p.base.Events):] {
		y := place(x).(Row)
		y["at"] = now
		if y["save"] != nil {
			y["save"] = float64(next.Revision)
		}
		if n, ok := y["run"].(float64); ok && int(n) > len(p.base.Runs) {
			y["run"] = n + float64(len(next.Runs)-len(p.base.Runs))
		}
		next.Events = append(next.Events, y)
	}
	// Sequences are numbered by their place in the list.
	runs, more := len(p.base.Runs), len(next.Runs)-len(p.base.Runs)
	for _, x := range made.Runs[runs:] {
		x.ID, x.Record, x.Made = x.ID+more, ids(x.Record), maps.Clone(x.Made)
		x.History = slices.Clone(x.History)
		for k, id := range x.Made {
			x.Made[k] = ids(id)
		}
		for i, text := range x.History {
			x.History[i] = place(text).(string)
		}
		next.Runs = append(next.Runs, x)
	}
	for _, x := range made.Jobs[len(p.base.Jobs):] {
		if x.ID = ids(x.ID); x.Run > runs {
			x.Run += more
		}
		next.Jobs = append(next.Jobs, x)
	}
	for key := range made.Fired {
		if !p.base.Fired[key] {
			next.Fired[place(key).(string)] = true
		}
	}
	if !whole {
		return State{}, nil
	}
	return next, next.find(p.route, ids(p.record))
}

// onlyAdds tells whether a decision changed nothing besides records, except that
// it began sequences.
func (s *State) onlyAdds(made *State) bool {
	if _, same := s.besides(made); !same || made.Fired == nil {
		return false
	}
	return !slices.ContainsFunc(made.historySince(*s), func(h historyEntry) bool {
		i, _ := strconv.Atoi(h.Key)
		return h.Kind == "run" && i < len(s.Runs) || h.Kind == "job" && i < len(s.Jobs)
	})
}

// placed copies a value with the real numbers of new records in it.
func (p *prepared) placed(v any, ids func(int) int, whole *bool) any {
	switch v := v.(type) {
	case Row:
		out := make(Row, len(v))
		for k, x := range v {
			out[k] = p.placed(x, ids, whole)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, x := range v {
			out[k] = p.placed(x, ids, whole)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = p.placed(x, ids, whole)
		}
		return out
	case float64:
		if v >= bornFirst && v <= bornLast && v == math.Trunc(v) {
			if !p.stands(int(v)) {
				*whole = false // Something was calculated with it.
			}
			return float64(ids(int(v)))
		}
		return v
	case int:
		return ids(v)
	case string:
		if len(p.routes) == 0 {
			return v
		}
		v = bornText.ReplaceAllStringFunc(v, func(n string) string {
			if id, e := strconv.Atoi(n); e == nil && p.stands(id) {
				return strconv.Itoa(ids(id))
			}
			return n
		})
		// A number that was cut off or written in groups cannot be replaced.
		if strings.Contains(digitsOf(v), bornMark) {
			*whole = false
		}
		return v
	case nil, bool:
		return v
	}
	if strings.Contains(digitsOf(fmt.Sprint(v)), bornMark) {
		*whole = false
	}
	return v
}
func digitsOf(v string) string {
	return strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, v)
}

// The methods of the database that read note that a decision asked something.
// See reads.
func (d *database) asked() {
	if p := d.seen.Load(); p != nil {
		p.everything()
	}
}
func (d *database) QueryContext(ctx context.Context, text string, args ...any) (*sql.Rows, error) {
	d.asked()
	return d.DB.QueryContext(ctx, text, args...)
}
func (d *database) QueryRowContext(ctx context.Context, text string, args ...any) *sql.Row {
	d.asked()
	return d.DB.QueryRowContext(ctx, text, args...)
}

// nowhere takes the answer of a rehearsal.
type nowhere struct{ header http.Header }

func (w nowhere) Header() http.Header         { return w.header }
func (w nowhere) Write(b []byte) (int, error) { return len(b), nil }
func (w nowhere) WriteHeader(int)             {}
