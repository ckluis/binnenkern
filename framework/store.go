package binnenkern

import (
	"cmp"
	"maps"
	"math/big"
	"slices"
	"strings"
	"sync"
	"unicode"
)

// Records of one resource are kept in order of their identifier. Everything a
// request or a commit does goes through the methods in this file, so its cost
// follows the records it touches and not the size of the workspace.
//
// A transaction works on a clone. The clone shares every record with the
// committed state until edit copies the one that is about to change. The
// indexes always describe the committed state. A clone answers from them and
// then corrects the answer for the records it touched.

type index struct {
	mu   sync.Mutex
	rows map[string][]Row
	// Lists that stay in PostgreSQL, and the revision they are read at.
	far      map[string]*far
	revision int
	keys     map[column]map[any][]int
	// Totals by their kind, which has no id, and then by the record they are for.
	sums   map[total]map[int]*big.Rat
	totals int
	words  *vocabulary
	// Positions in the event list for one record.
	events  map[subject][]int
	indexed int
}
type column struct{ route, key string }
type total struct {
	column
	link string
	id   int
	view string
}
type subject struct {
	alias string
	id    int
}

// ready orders the records and starts empty indexes over them.
func (s *State) ready() {
	for route, rows := range s.Rows {
		byID := func(x, y Row) int { return cmp.Compare(num(x["id"]), num(y["id"])) }
		if !slices.IsSortedFunc(rows, byID) {
			slices.SortStableFunc(rows, byID)
		}
		s.Rows[route] = rows
	}
	s.touched, s.owned, s.over = nil, nil, nil
	var distant map[string]*far
	if s.index != nil {
		distant = s.index.far
	}
	s.index = &index{rows: s.Rows, revision: s.Revision, far: distant}
}

func locate(rows []Row, id int) (int, bool) {
	// New identifiers are a common case. Others mostly follow each other without
	// a gap, so a record is usually as far from the first as its identifier.
	if n := len(rows); n == 0 || num(rows[n-1]["id"]) < id {
		return n, false
	} else if i := id - num(rows[0]["id"]); i >= 0 && i < n && num(rows[i]["id"]) == id {
		return i, true
	}
	return slices.BinarySearchFunc(rows, id, func(x Row, id int) int { return cmp.Compare(num(x["id"]), id) })
}

// find returns a record for reading. Use edit to change it.
func (s State) find(route string, id int) Row {
	if s.scope != nil {
		return s.scope.find(route, id)
	}
	if h := s.far(route); h != nil {
		if x, ok := s.over[route][id]; ok {
			return x.after
		}
		return h.find(id)
	}
	if i, ok := locate(s.Rows[route], id); ok {
		return s.Rows[route][i]
	}
	return nil
}

// before returns the committed record, also while a transaction is stored.
func (s State) before(route string, id int) Row {
	if h := s.far(route); h != nil {
		if x, ok := s.over[route][id]; ok {
			return x.before
		}
		return h.find(id)
	}
	return s.index.find(route, id)
}

// size counts the records of a resource.
func (s State) size(route string) int {
	if s.scope != nil && s.scope.list[route] == nil && s.distant(route) != nil && s.scope.count != nil {
		return s.scope.count(route)
	}
	if h := s.far(route); h != nil && s.scope == nil {
		n := h.count()
		for _, x := range s.over[route] {
			if x.before == nil && x.after != nil {
				n++
			} else if x.before != nil && x.after == nil {
				n--
			}
		}
		return n
	}
	return len(s.all(route))
}

// corrected puts what this transaction changed into records from PostgreSQL.
func (s State) corrected(route string, rows []Row, fits func(Row) bool) []Row {
	if len(s.over[route]) == 0 {
		return rows
	}
	out := make([]Row, 0, len(rows)+len(s.over[route]))
	for _, x := range rows {
		if _, ok := s.over[route][num(x["id"])]; !ok {
			out = append(out, x)
		}
	}
	for _, x := range s.over[route] {
		if x.after != nil && fits(x.after) {
			out = append(out, x.after)
		}
	}
	inOrder(out)
	return out
}

// all lists the records of a resource for reading.
func (s State) all(route string) []Row {
	if s.scope != nil {
		return s.scope.all(route)
	}
	if h := s.far(route); h != nil {
		return s.corrected(route, h.all(), func(Row) bool { return true })
	}
	return s.Rows[route]
}

// edit returns the transaction's own copy of a record.
func (s *State) edit(route string, id int) Row {
	if h := s.far(route); h != nil {
		if x, ok := s.over[route][id]; ok {
			s.crowd(route, id)
			return x.after
		}
		x := h.find(id)
		if x == nil {
			return nil
		}
		y := maps.Clone(x)
		s.lay(route, id, y)
		return y
	}
	i, ok := locate(s.Rows[route], id)
	if !ok {
		return nil
	}
	if s.touched == nil || s.touched[route][id] {
		s.crowd(route, id)
		return s.Rows[route][i]
	}
	s.own(route)
	x := maps.Clone(s.Rows[route][i])
	s.Rows[route][i] = x
	s.touch(route, id)
	return x
}

// lay notes what a transaction makes of a record that stays in PostgreSQL.
func (s *State) lay(route string, id int, after Row) {
	x, ok := s.over[route][id]
	if !ok {
		x.before = s.far(route).find(id)
		s.laid++
	}
	x.after = after
	if s.over == nil {
		s.over = map[string]map[int]spot{}
	}
	if s.over[route] == nil {
		s.over[route] = map[int]spot{}
	}
	s.over[route][id] = x
	s.touch(route, id)
}
func (s *State) own(route string) {
	if s.touched != nil && !s.owned[route] {
		s.Rows[route] = slices.Clone(s.Rows[route])
		s.owned[route] = true
	}
}
func (s *State) touch(route string, id int) {
	if s.touched == nil {
		return
	}
	if s.touched[route] == nil {
		s.touched[route] = map[int]bool{}
	}
	s.touched[route][id] = true
	s.crowd(route, id)
}

// put adds a record or replaces the one with the same identifier.
func (s *State) put(route string, x Row) {
	id := num(x["id"])
	if s.far(route) != nil {
		s.lay(route, id, x)
		return
	}
	s.own(route)
	i, ok := locate(s.Rows[route], id)
	if ok {
		s.Rows[route][i] = x
	} else {
		s.Rows[route] = slices.Insert(s.Rows[route], i, x)
	}
	s.touch(route, id)
}
func (s *State) remove(route string, id int) {
	if s.far(route) != nil {
		if s.find(route, id) != nil {
			s.lay(route, id, nil)
		}
		return
	}
	if i, ok := locate(s.Rows[route], id); ok {
		s.own(route)
		s.Rows[route] = slices.Delete(s.Rows[route], i, i+1)
		s.touch(route, id)
	}
}

// last is the highest identifier in use.
func (s State) last(route string) int {
	if h := s.far(route); h != nil {
		h.mu.Lock()
		top := h.top
		h.mu.Unlock()
		if c := s.crowds[route]; c != nil {
			return max(top, c.top)
		}
		for id, x := range s.over[route] {
			if x.after != nil {
				top = max(top, id)
			}
		}
		return top
	}
	if rows := s.Rows[route]; len(rows) > 0 {
		return num(rows[len(rows)-1]["id"])
	}
	return 0
}

// where lists the records whose stored key holds a value, in order.
func (s State) where(route, key string, value any) []Row {
	if s.scope != nil {
		return s.scope.where(route, key, value)
	}
	var out []Row
	if s.index == nil {
		for _, x := range s.Rows[route] {
			if x[key] == value {
				out = append(out, x)
			}
		}
		return out
	}
	if h := s.far(route); h != nil {
		if s.crowds[route] == nil {
			return s.corrected(route, h.where(key, value), func(x Row) bool { return x[key] == value })
		}
		for _, x := range h.where(key, value) {
			if _, changed := s.over[route][num(x["id"])]; !changed {
				out = append(out, x)
			}
		}
		for id := range s.among(route, key, value) {
			if x := s.over[route][id].after; x != nil && x[key] == value {
				out = append(out, x)
			}
		}
		inOrder(out)
		return out
	}
	changed := s.touched[route]
	for _, id := range s.index.ids(route, key, value) {
		if !changed[id] {
			if x := s.find(route, id); x != nil {
				out = append(out, x)
			}
		}
	}
	added := false
	for id := range s.among(route, key, value) {
		if x := s.find(route, id); x != nil && x[key] == value {
			out = append(out, x)
			added = true
		}
	}
	if added {
		slices.SortFunc(out, func(x, y Row) int { return cmp.Compare(num(x["id"]), num(y["id"])) })
	}
	return out
}

// narrowed lists the records with a value that also fit. When a long list has
// many of them, PostgreSQL leaves out the others by the test, which has to say
// the same as fits. Its first argument is $2, and the record is called t.
func (s State) narrowed(route, key string, value any, fits func(Row) bool, test string, args ...any) []Row {
	if s.scope != nil {
		return s.scope.narrowed(route, key, value, fits, test, args...)
	}
	if h := s.far(route); h != nil && s.crowds[route] == nil && !h.few(key, value) {
		f := h.byKey(key)
		same, arg, ok := sameSQL(*f, "t."+q(f.Name), value, "$1")
		if !ok {
			return nil
		}
		rows := h.read(same+" AND "+test+" ORDER BY "+h.id(), append([]any{arg}, args...)...)
		return s.corrected(route, rows, func(x Row) bool { return x[key] == value && fits(x) })
	}
	return slices.DeleteFunc(slices.Clone(s.where(route, key, value)), func(x Row) bool { return !fits(x) })
}

// sum adds one amount over the records that link to id and that count.
func (s State) sum(t total, counts func(Row) bool) *big.Rat {
	out := new(big.Rat)
	if s.index == nil || s.touched == nil || s.scope != nil {
		for _, x := range s.where(t.route, t.link, float64(t.id)) {
			if counts == nil || counts(x) {
				out.Add(out, decimal(x[t.key]))
			}
		}
		return out
	}
	out.Set(s.index.sum(t, counts))
	for touched := range s.among(t.route, t.link, float64(t.id)) {
		if x := s.before(t.route, touched); t.covers(x, counts) {
			out.Sub(out, decimal(x[t.key]))
		}
		if x := s.find(t.route, touched); t.covers(x, counts) {
			out.Add(out, decimal(x[t.key]))
		}
	}
	return out
}
func (t total) covers(x Row, counts func(Row) bool) bool {
	return x != nil && num(x[t.link]) == t.id && (counts == nil || counts(x))
}

func (i *index) find(route string, id int) Row {
	if n, ok := locate(i.rows[route], id); ok {
		return i.rows[route][n]
	}
	return nil
}

// ids builds the index of a key the first time it is asked for.
func (i *index) ids(route, key string, value any) []int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.values(route, key)[value]
}
func (i *index) values(route, key string) map[any][]int {
	c := column{route, key}
	if m, ok := i.keys[c]; ok {
		return m
	}
	m := map[any][]int{}
	for _, x := range i.rows[route] {
		if v := x[key]; v != nil {
			m[v] = append(m[v], num(x["id"]))
		}
	}
	if i.keys == nil {
		i.keys = map[column]map[any][]int{}
	}
	i.keys[c] = m
	return m
}
func (i *index) sum(t total, counts func(Row) bool) *big.Rat {
	i.mu.Lock()
	defer i.mu.Unlock()
	kind := t
	kind.id = 0
	if v := i.sums[kind][t.id]; v != nil {
		return v
	}
	v := new(big.Rat)
	if h := i.far[t.route]; h != nil {
		v = h.sum(t, counts)
	} else {
		for _, id := range i.values(t.route, t.link)[float64(t.id)] {
			if x := i.find(t.route, id); counts == nil || counts(x) {
				v.Add(v, decimal(x[t.key]))
			}
		}
	}
	// Each total can be worked out again, so they need not all be kept.
	if i.sums == nil || len(i.far) > 0 && i.totals >= keptLinks {
		i.sums, i.totals = map[total]map[int]*big.Rat{}, 0
	}
	if i.sums[kind] == nil {
		i.sums[kind] = map[int]*big.Rat{}
	}
	i.sums[kind][t.id] = v
	i.totals++
	return v
}

// recount brings the totals over a list up to date. The caller holds the lock.
func (i *index) recount(a *Engine, route string, spots map[int]spot) {
	for kind, sums := range i.sums {
		if kind.route != route {
			continue
		}
		counts := a.inView(a.resource(route), kind.view)
		for _, x := range spots {
			if counts == nil && x.before[kind.link] == x.after[kind.link] && x.before[kind.key] == x.after[kind.key] {
				continue
			}
			kind.id = num(x.before[kind.link])
			if v := sums[kind.id]; v != nil && kind.covers(x.before, counts) {
				v.Sub(v, decimal(x.before[kind.key]))
			}
			kind.id = num(x.after[kind.link])
			if v := sums[kind.id]; v != nil && kind.covers(x.after, counts) {
				v.Add(v, decimal(x.after[kind.key]))
			}
		}
	}
}

// adopt makes a stored transaction the committed state. The caller holds the
// engine lock, and nothing after this point can fail.
func (a *Engine) adopt(s State) {
	i := s.index
	touched := s.touched
	defer func() {
		if b := a.bundle; b != nil {
			b.note(touched, i == nil || touched == nil)
			return
		}
		a.ripple(touched, i == nil || touched == nil)
	}()
	if i == nil || s.touched == nil {
		s.ready()
		a.state = s
		return
	}
	i.mu.Lock()
	for route, ids := range s.touched {
		r := a.resource(route)
		for id := range ids {
			before, after := s.before(route, id), s.find(route, id)
			for c, m := range i.keys {
				if c.route != route || before[c.key] == after[c.key] {
					continue
				}
				if v := before[c.key]; v != nil {
					if m[v] = slices.DeleteFunc(m[v], func(n int) bool { return n == id }); len(m[v]) == 0 {
						delete(m, v)
					}
				}
				if v := after[c.key]; v != nil {
					n, _ := slices.BinarySearch(m[v], id)
					m[v] = slices.Insert(m[v], n, id)
				}
			}
			if i.words != nil && r != nil {
				i.words.replace(*r, before, after)
			}
		}
	}
	for route, ids := range s.touched {
		spots := make(map[int]spot, len(ids))
		for id := range ids {
			spots[id] = spot{s.before(route, id), s.find(route, id)}
		}
		i.recount(a, route, spots)
	}
	for route, spots := range s.over {
		for _, x := range spots {
			if x.before == nil && x.after != nil {
				i.far[route].expect(x.after)
			}
		}
	}
	for route, spots := range s.over {
		for id, x := range spots {
			i.far[route].moved(id, x)
		}
	}
	i.rows, i.revision = s.Rows, s.Revision
	i.mu.Unlock()
	s.touched, s.owned, s.over = nil, nil, nil
	if s.past > 0 {
		s.past, s.Events = s.past+len(s.Events), nil
	}
	a.state = s
}

// retext replaces the text of an event. The committed state keeps its own.
func (s *State) retext(i int, text string) {
	x := maps.Clone(s.Events[i])
	x["text"] = text
	if text == removedText || text == expiredText {
		delete(x, "changes")
		delete(x, "merge")
	}
	s.Events[i] = x
	if s.retold == nil {
		s.retold = map[int]bool{}
	}
	s.retold[i] = true
}

// rechange replaces the changes an event tells about.
func (s *State) rechange(i int, list []any) {
	s.retext(i, argString(s.Events[i], "text"))
	s.Events[i]["changes"] = list
}

// about lists the positions of the events of one record.
func (s State) about(alias string, id int) []int {
	var out []int
	i := s.index
	if i == nil {
		for n, e := range s.Events {
			if e["kind"] == alias && num(e["id"]) == id {
				out = append(out, n)
			}
		}
		return out
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.events == nil || i.indexed > len(s.Events) {
		i.events, i.indexed = map[subject][]int{}, 0
	}
	for ; i.indexed < len(s.Events); i.indexed++ {
		e := s.Events[i.indexed]
		k := subject{argString(e, "kind"), num(e["id"])}
		i.events[k] = append(i.events[k], i.indexed)
	}
	return slices.Clone(i.events[subject{alias, id}])
}

// scoped is one person's view of the committed state. Records are projected
// when they are asked for. Hidden records do not exist in it.
type scoped struct {
	root State
	show func(route string, x Row) Row
	seen map[string]map[int]Row
	list map[string][]Row
	// count tells how many records of a long list the person sees.
	count func(route string) int
}

func (v *scoped) project(route string, x Row) Row {
	id := num(x["id"])
	y, ok := v.seen[route][id]
	if !ok {
		y = v.show(route, x)
		if v.seen[route] == nil {
			v.seen[route] = map[int]Row{}
		}
		v.seen[route][id] = y
	}
	return y
}
func (v *scoped) find(route string, id int) Row {
	if x := v.root.find(route, id); x != nil {
		return v.project(route, x)
	}
	return nil
}
func (v *scoped) all(route string) []Row {
	if rows, ok := v.list[route]; ok {
		return rows
	}
	var out []Row
	for _, x := range v.root.all(route) {
		if y := v.project(route, x); y != nil {
			out = append(out, y)
		}
	}
	v.list[route] = out
	return out
}
func (v *scoped) everything() map[string][]Row {
	out := map[string][]Row{}
	for route := range v.root.Rows {
		out[route] = v.all(route)
	}
	for route := range v.root.index.far {
		out[route] = v.all(route)
	}
	return out
}
func (v *scoped) where(route, key string, value any) []Row {
	var out []Row
	for _, x := range v.root.where(route, key, value) {
		// A masked or private key must not reveal which records match.
		if y := v.project(route, x); y != nil && y[key] == value {
			out = append(out, y)
		}
	}
	return out
}

func (v *scoped) narrowed(route, key string, value any, fits func(Row) bool, test string, args ...any) []Row {
	var out []Row
	for _, x := range v.root.narrowed(route, key, value, fits, test, args...) {
		if y := v.project(route, x); y != nil && y[key] == value && fits(y) {
			out = append(out, y)
		}
	}
	return out
}

// vocabulary holds the private values that free text must not repeat. It
// counts them, so a value stays known until no record holds it.
type vocabulary struct {
	count map[string]int
	// shut counts the values that are more private than the name of somebody.
	// They leave a text also when a person typed them.
	shut map[string]int
	// The lengths of the known values that begin with a prefix.
	starts map[string]map[int]int
}

const wordStart = 4

func privateWord(f Field) bool { return f.Private || f.personal() && f.Key == "name" }

// fold gives every spelling of a letter that differs only in case one form.
func fold(v string) string {
	return strings.Map(func(r rune) rune {
		if r < unicode.MaxASCII {
			if r >= 'a' && r <= 'z' {
				return r - 'a' + 'A'
			}
			return r
		}
		low := r
		for n := unicode.SimpleFold(r); n != r; n = unicode.SimpleFold(n) {
			low = min(low, n)
		}
		return low
	}, v)
}

// learn counts a value of a field.
func (w *vocabulary) learn(f Field, value string, n int) {
	w.add(value, n)
	if f.Private && len(value) >= wordStart {
		if w.shut == nil {
			w.shut = map[string]int{}
		}
		if v := fold(value); w.shut[v]+n > 0 {
			w.shut[v] += n
		} else {
			delete(w.shut, v)
		}
	}
}
func (w *vocabulary) add(value string, n int) {
	if len(value) < 4 {
		return
	}
	v := fold(value)
	if v == "" {
		return
	}
	if w.count == nil {
		w.count, w.starts = map[string]int{}, map[string]map[int]int{}
	}
	before := w.count[v]
	after := before + n
	start := v[:min(wordStart, len(v))]
	switch {
	case before <= 0 && after > 0:
		if w.starts[start] == nil {
			w.starts[start] = map[int]int{}
		}
		w.starts[start][len(v)]++
	case before > 0 && after <= 0:
		if w.starts[start][len(v)]--; w.starts[start][len(v)] == 0 {
			delete(w.starts[start], len(v))
		}
		if len(w.starts[start]) == 0 {
			delete(w.starts, start)
		}
	}
	if after <= 0 {
		delete(w.count, v)
	} else {
		w.count[v] = after
	}
}
func (w *vocabulary) replace(r Resource, before, after Row) {
	for i := range r.Fields {
		if f := &r.Fields[i]; privateWord(*f) && before[f.Key] != after[f.Key] {
			w.learn(*f, argString(before, f.Key), -1)
			w.learn(*f, argString(after, f.Key), 1)
		}
	}
}

// match gives the length of the longest known value at the start of a folded
// text, apart from those that may stay.
func (w *vocabulary) match(text string, at int, stays keeping) int {
	v := text[at:]
	best := 0
	for n := 1; n <= min(wordStart, len(v)); n++ {
		for size := range w.starts[v[:n]] {
			// A key shorter than the prefix is a whole value.
			if size > best && size <= len(v) && (n == wordStart || size == n) && w.count[v[:size]] > 0 && (stays == nil || !stays(text, at, at+size)) {
				best = size
			}
		}
	}
	return best
}
func (w *vocabulary) redact(v string) string { return w.redactBut(v, nil) }

// keeping tells whether the value between two places of a folded text may stay.
type keeping func(text string, from, to int) bool

// redactBut leaves the values that may stay.
func (w *vocabulary) redactBut(v string, stays keeping) string {
	if w == nil || len(w.count) == 0 || v == "" {
		return v
	}
	folded := fold(v)
	// Folding can change the width of a letter. Keep both offsets in step.
	var out strings.Builder
	at, kept := 0, 0
	source := []rune(v)
	target := []rune(folded)
	if len(source) != len(target) {
		return "[redacted]"
	}
	width := func(rs []rune) (n int) {
		for _, r := range rs {
			n += len(string(r))
		}
		return
	}
	for i := 0; i < len(target); {
		n := w.match(folded, at, stays)
		if n == 0 {
			at += len(string(target[i]))
			i++
			continue
		}
		out.WriteString(string(source[kept:i]))
		out.WriteString("[redacted]")
		for end := at + n; at < end; i++ {
			at += width(target[i : i+1])
		}
		kept = i
	}
	if kept == 0 {
		return v
	}
	out.WriteString(string(source[kept:]))
	return out.String()
}

// secrets collects the private values of every record.
func (a *Engine) secrets(s *State) *vocabulary {
	w := &vocabulary{}
	for _, r := range a.model {
		for _, f := range r.Fields {
			if privateWord(f) {
				if h := s.distant(r.Route); h != nil {
					h.values(f, func(v string) { w.learn(f, v, 1) })
					continue
				}
				for _, x := range s.all(r.Route) {
					w.learn(f, argString(x, f.Key), 1)
				}
			}
		}
	}
	return w
}

// known returns the private values of the committed state.
func (a *Engine) known() *vocabulary {
	i := a.state.index
	if i == nil {
		return a.secrets(&a.state)
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.words == nil {
		i.words = a.secrets(&a.state)
	}
	return i.words
}

// introduced lists the private values a transaction adds.
func (a *Engine) introduced(s *State, known *vocabulary) *vocabulary {
	if s.touched == nil {
		return a.secrets(s)
	}
	w := &vocabulary{}
	for i := range a.model {
		r := &a.model[i]
		for id := range s.touched[r.Route] {
			x := s.find(r.Route, id)
			for j := range r.Fields {
				if f := &r.Fields[j]; privateWord(*f) {
					if v := argString(x, f.Key); len(v) >= 4 && known.count[fold(v)] == 0 {
						w.learn(*f, v, 1)
					}
				}
			}
		}
	}
	return w
}

// follow loads a linked record the first time a template or a sort needs it.
type follow struct {
	load func() Row
	row  Row
}

func (f *follow) MarshalJSON() ([]byte, error) { return encode(f.get()), nil }
func (f *follow) get() Row {
	if f.load != nil {
		f.row, f.load = f.load(), nil
	}
	return f.row
}

// Links returns the records this one points at. Templates write .links, which
// the renderer directs here.
func (x Row) Links() Row {
	switch v := x["links"].(type) {
	case *follow:
		return v.get()
	case Row:
		return v
	}
	return nil
}
