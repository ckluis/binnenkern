package binnenkern

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"io"
	"log"
	"maps"
	"math"
	"math/big"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Small lists stay in memory. A list with more than keepRows records stays in
// PostgreSQL, and the methods in store.go read what they need from there. The
// callers do not notice, because both give the same answers.
//
// Reads outside a decision see the committed revision of this process. Another
// process can commit in between, so every query also reads the revision and
// stops when it is not the expected one. The request then runs again while
// nobody else can write.

var keepRows = 20000

// How many records and links of one list stay in memory after they were read.
const keptRows, keptLinks = 20000, 200000

// fewRows is how many records with one value are read without narrowing them.
const fewRows = 200

func (h *far) fewest() int {
	// Without rows in memory every value counts as common.
	if h.a.keeps() == 0 {
		return 0
	}
	return fewRows
}

// far is a list that stays in PostgreSQL.
type far struct {
	a     *Engine
	route string
	mu    sync.Mutex
	// Two generations give a simple cache. What is used moves to the young one.
	young, old map[int]Row
	// links holds the records that share a value, by key and value.
	links map[string]map[any][]int
	wide  map[linked]bool
	held  int
	// size and top are the number of records and the highest identifier. The
	// size is -1 until somebody asks.
	size, top int
	// told holds answers about the list at one revision.
	told   map[string]string
	toldAt int
}
type linked struct {
	key   string
	value any
}

// spot is a record that a transaction changed, before and after. A record that
// does not exist is nil.
type spot struct{ before, after Row }

// overtaken stops a read that no longer sees the revision it started from.
type overtaken struct{}

func (overtaken) Error() string { return "This has to run again." }

// unreachable stops a read that PostgreSQL did not answer.
type unreachable struct{ error }

func (s State) far(route string) *far {
	if s.index == nil {
		return nil
	}
	return s.index.far[route]
}
func (a *Engine) keeps() int {
	if a.opt.KeepRows > 0 {
		return a.opt.KeepRows
	}
	if a.opt.KeepRows < 0 {
		return 0
	}
	return keepRows
}

// read runs one query over the list. The text follows WHERE.
func (h *far) read(text string, args ...any) []Row {
	out := []Row{}
	h.stream(text, args, func(x Row) { out = append(out, x) })
	return out
}
func (h *far) stream(text string, args []any, use func(Row)) {
	r := *h.a.resource(h.route)
	h.ask("SELECT row_to_json(t)::text AS body FROM "+h.a.db.schema+q(r.Table)+" t WHERE "+text, args, func(raw []byte) error {
		x, e := h.a.decodeRow(r, raw)
		if e == nil {
			use(x)
		}
		return e
	})
}

// ask passes on the column body of every row of a query. The query sees one
// moment, and that has to be the revision this process works from.
func (h *far) ask(query string, args []any, row func([]byte) error) { h.a.query(query, args, row) }
func (a *Engine) query(query string, args []any, row func([]byte) error) {
	a = a.main()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	query = "SELECT g.revision,x.body FROM " + a.db.schema + "registry g LEFT JOIN LATERAL (" + query + ") x ON true WHERE g.id=1"
	if b := a.bundle; b != nil && b.tx != nil {
		b.query(query, args, row)
		return
	}
	if m := a.glimpse; m != nil {
		m.query(query, args, row)
		return
	}
	rows, e := a.db.QueryContext(ctx, query, args...)
	if e != nil {
		panic(unreachable{e})
	}
	defer rows.Close()
	for rows.Next() {
		var revision int
		var body sql.RawBytes
		if e = rows.Scan(&revision, &body); e != nil {
			panic(unreachable{e})
		}
		if revision != a.state.index.revision {
			panic(overtaken{})
		}
		if body != nil {
			if e = row(body); e != nil {
				panic(unreachable{e})
			}
		}
	}
	if e = rows.Err(); e != nil {
		panic(unreachable{e})
	}
}

func (h *far) id() string { return "t." + q(h.a.resource(h.route).prefix()+"_id") }

// keep remembers a record. The caller holds the lock.
func (h *far) keep(x Row) {
	if len(h.young) >= keptRows/2 {
		h.old, h.young = h.young, nil
	}
	if h.young == nil {
		h.young = map[int]Row{}
	}
	h.young[num(x["id"])] = x
}
func (h *far) kept(id int) Row {
	if x := h.young[id]; x != nil {
		return x
	}
	x := h.old[id]
	if x != nil {
		h.keep(x)
	}
	return x
}
func (h *far) find(id int) Row {
	h.mu.Lock()
	x, top := h.kept(id), h.top
	h.mu.Unlock()
	if x != nil || id < 1 || id > top {
		return x
	}
	rows := h.read(h.id()+"=$1", id)
	if len(rows) == 0 {
		return nil
	}
	h.mu.Lock()
	h.keep(rows[0])
	h.mu.Unlock()
	return rows[0]
}

// some lists records by their identifiers, in order.
func (h *far) some(ids []int) []Row {
	out := make([]Row, 0, len(ids))
	var absent []int
	h.mu.Lock()
	for _, id := range ids {
		if x := h.kept(id); x != nil {
			out = append(out, x)
		} else {
			absent = append(absent, id)
		}
	}
	h.mu.Unlock()
	for part := range slices.Chunk(absent, 5000) {
		rows := h.read(h.id()+"=ANY(string_to_array($1,',')::bigint[])", joined(part))
		h.remember(rows)
		out = append(out, rows...)
	}
	if len(absent) > 0 {
		inOrder(out)
	}
	return out
}
func (h *far) remember(rows []Row) {
	if len(rows) > keptRows/4 {
		return
	}
	h.mu.Lock()
	for _, x := range rows {
		h.keep(x)
	}
	h.mu.Unlock()
}
func joined(ids []int) string {
	var b strings.Builder
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(id))
	}
	return b.String()
}
func inOrder(rows []Row) {
	slices.SortFunc(rows, func(x, y Row) int { return num(x["id"]) - num(y["id"]) })
}

// unborn tells whether a link leads to a record that is not stored yet, such as
// a document that is being made. Nothing in PostgreSQL can refer to it, so
// nobody has to ask. While this process takes over what another saved, the
// index is ahead of the records in memory, and those do not tell.
func (h *far) unborn(f Field, value any) bool {
	id, ok := value.(float64)
	s := h.a.main().state
	return ok && f.Ref != "" && s.index.revision == s.Revision && int(id) > s.last(f.Ref)
}

// where lists the records with a value, in order.
func (h *far) where(key string, value any) []Row {
	if value == nil {
		return nil
	}
	f := h.byKey(key)
	if f == nil || h.unborn(*f, value) {
		return nil
	}
	if h.sealed(*f) {
		return slices.DeleteFunc(h.all(), func(x Row) bool { return x[key] != value })
	}
	at := linked{key, value}
	h.mu.Lock()
	ids, known := h.links[at.key][at.value]
	h.mu.Unlock()
	if known {
		return h.some(ids)
	}
	test, arg, ok := sameSQL(*f, "t."+q(f.Name), value, "$1")
	if !ok {
		return nil
	}
	rows := h.read(test+" ORDER BY "+h.id(), arg)
	h.link(at, rows)
	return rows
}

// few tells whether only some records have a value. It reads and remembers
// those, so where costs nothing after it. More are better narrowed or counted
// by PostgreSQL.
func (h *far) few(key string, value any) bool {
	f, at := h.byKey(key), linked{key, value}
	if value == nil || f == nil || h.sealed(*f) || h.unborn(*f, value) {
		return true
	}
	h.mu.Lock()
	_, known := h.links[at.key][at.value]
	wide := h.wide[at]
	h.mu.Unlock()
	if known || wide {
		return known
	}
	test, arg, ok := sameSQL(*f, "t."+q(f.Name), value, "$1")
	if !ok {
		return true
	}
	rows := h.read(test+" LIMIT "+strconv.Itoa(h.fewest()+1), arg)
	if len(rows) > h.fewest() {
		h.mu.Lock()
		if h.wide == nil || len(h.wide) > keptLinks/10 {
			h.wide = map[linked]bool{}
		}
		h.wide[at] = true
		h.mu.Unlock()
		return false
	}
	inOrder(rows)
	h.link(at, rows)
	return true
}

// link remembers which records have a value.
func (h *far) link(at linked, rows []Row) {
	ids := make([]int, len(rows))
	for i, x := range rows {
		ids[i] = num(x["id"])
	}
	h.remember(rows)
	if len(ids) >= keptLinks/10 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.tie(at, ids)
}

// tie is link for who holds the lock.
func (h *far) tie(at linked, ids []int) {
	if h.held += len(ids) + 1; h.held > keptLinks || h.links == nil {
		h.links, h.held = map[string]map[any][]int{}, len(ids)+1
	}
	if h.links[at.key] == nil {
		h.links[at.key] = map[any][]int{}
	}
	h.links[at.key][at.value] = ids
}

// expect prepares for a record that is stored together with one it links to,
// such as a line of a new document. No others link there, so nobody has to ask
// for them afterwards. It has to come before the list has either of them.
func (h *far) expect(x Row) {
	r := h.a.resource(h.route)
	for i := range r.Fields {
		f := &r.Fields[i]
		if f.Ref == "" || h.sealed(*f) || !h.unborn(*f, x[f.Key]) {
			continue
		}
		h.mu.Lock()
		if _, known := h.links[f.Key][x[f.Key]]; !known {
			h.tie(linked{f.Key, x[f.Key]}, nil)
		}
		h.mu.Unlock()
	}
}
func (h *far) byKey(key string) *Field {
	r := h.a.resource(h.route)
	for i := range r.Fields {
		if r.Fields[i].Key == key {
			return &r.Fields[i]
		}
	}
	return nil
}

// sealed tells whether PostgreSQL holds a field in a form it cannot compare.
func (h *far) sealed(f Field) bool { return f.protected() && len(h.a.opt.PrivacyKey) > 0 }

// sameSQL compares a column with one stored value. A value of another type
// equals nothing.
func sameSQL(f Field, col string, value any, place string) (string, any, bool) {
	switch v := value.(type) {
	case float64:
		if f.Type == "integer" {
			return col + "=" + place, int64(v), v == float64(int64(v))
		}
		return col + "=" + place + "::text::numeric", strconv.FormatFloat(v, 'f', -1, 64), f.Type == "number"
	case bool:
		return col + "=" + place, v, f.Type == "boolean"
	case string:
		if f.Type == "date" {
			_, e := time.Parse(time.DateOnly, v)
			return col + "=" + place + "::text::date", v, e == nil
		}
		return col + "=" + place, v, f.Type == "string" && !strings.ContainsRune(v, 0)
	}
	return "", nil, false
}

// all reads the whole list. Whatever asks for it on a large list is slow, so
// tests can count who does.
func (h *far) all() []Row {
	h.noticed()
	return h.read("true ORDER BY " + h.id())
}
func (h *far) noticed() {
	watch := h.a.opt.WholeReads
	if watch == nil {
		watch = watchScans
	}
	if watch != nil {
		var pc [12]uintptr
		frames := runtime.CallersFrames(pc[:runtime.Callers(2, pc[:])])
		var names []string
		for {
			f, more := frames.Next()
			_, name, _ := strings.Cut(f.Function, "framework.")
			names = append(names, name)
			if !more || len(names) == 9 {
				break
			}
		}
		watch(h.route, strings.Join(names, " < "))
	}
}

var watchScans func(route, who string)

// sum adds a column over the records that link to one record and are in a view.
func (h *far) sum(t total, counts func(Row) bool) *big.Rat {
	r := h.a.resource(h.route)
	link, f := h.byKey(t.link), h.byKey(t.key)
	if link != nil && h.unborn(*link, float64(t.id)) {
		return new(big.Rat)
	}
	c := clauses{h: h, r: r}
	if link == nil || f == nil || f.Type != "number" && f.Type != "integer" || h.sealed(*f) || !c.view(h.a.config.Views[r.Route][t.view], func(v string) string { return v }) {
		out := new(big.Rat)
		for _, x := range h.where(t.link, float64(t.id)) {
			if counts == nil || counts(x) {
				out.Add(out, decimal(x[t.key]))
			}
		}
		return out
	}
	h.mu.Lock()
	_, known := h.links[t.link][float64(t.id)]
	h.mu.Unlock()
	if known && (counts != nil || t.view == "") {
		out := new(big.Rat)
		for _, x := range h.where(t.link, float64(t.id)) {
			if counts == nil || counts(x) {
				out.Add(out, decimal(x[t.key]))
			}
		}
		return out
	}
	c.add("t." + q(link.Name) + "=" + c.bind(int64(t.id)))
	out := new(big.Rat)
	h.ask("SELECT coalesce(sum(t."+q(f.Name)+"),0)::text AS body FROM "+h.a.db.schema+q(r.Table)+" t WHERE "+c.where(), c.args, func(raw []byte) error {
		if _, ok := out.SetString(string(raw)); !ok {
			return fmt.Errorf("invalid sum")
		}
		return nil
	})
	return out
}

// moved brings the list up to date with a transaction that was stored.
func (h *far) moved(id int, x spot) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.young, id)
	delete(h.old, id)
	if x.after != nil {
		h.keep(x.after)
		h.top = max(h.top, id)
	}
	if h.size < 0 {
	} else if x.before == nil && x.after != nil {
		h.size++
	} else if x.before != nil && x.after == nil {
		h.size--
	}
	for key, values := range h.links {
		was, is := x.before[key], x.after[key]
		if was != is {
			if ids, known := values[was]; known {
				if n, found := slices.BinarySearch(ids, id); found {
					values[was] = slices.Delete(slices.Clone(ids), n, n+1)
				}
			}
		}
		if ids, known := values[is]; known {
			if n, found := slices.BinarySearch(ids, id); !found {
				values[is] = slices.Insert(slices.Clone(ids), n, id)
				h.held++
			}
		}
	}
}

// forget drops what another process changed.
func (h *far) forget(ids []int, top int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range ids {
		delete(h.young, id)
		delete(h.old, id)
	}
	h.links, h.wide, h.held = nil, nil, 0
	h.size, h.top = -1, top
}

func (h *far) count() int {
	h.mu.Lock()
	n := h.size
	h.mu.Unlock()
	if n < 0 {
		h.ask("SELECT count(*)::text AS body FROM "+h.a.db.schema+q(h.a.resource(h.route).Table), nil, func(raw []byte) (e error) {
			n, e = strconv.Atoi(string(raw))
			return
		})
		h.mu.Lock()
		h.size = n
		h.mu.Unlock()
	}
	return n
}

// many tells whether a list is too long to keep in memory.
func (a *Engine) many(ctx context.Context, tx *sql.Tx, r Resource) (many bool, e error) {
	// One record, such as the company, is asked for with every word of a page.
	if slices.Contains(a.config.Singles, r.Route) {
		return false, nil
	}
	// These change records in PostgreSQL themselves, next to the ones in memory.
	if a.opt.CheckOnly && (a.opt.Protect || a.opt.ReplayPrivacy || a.opt.Adopt || a.opt.InitDatabase) || a.staysNear(r.Route) {
		return false, nil
	}
	e = tx.QueryRowContext(ctx, "SELECT count(*)>=$1 FROM (SELECT FROM "+a.db.schema+q(r.Table)+" LIMIT $1) t", a.keeps()+1).Scan(&many)
	return
}

// staysNear marks the translations of an administrator. Every page needs them.
func (a *Engine) staysNear(route string) bool {
	return slices.Contains(a.ownTexts().resources(), route)
}
func (a *Engine) highest(ctx context.Context, tx *sql.Tx, r Resource) (top int, e error) {
	e = tx.QueryRowContext(ctx, "SELECT coalesce(max("+q(r.prefix()+"_id")+"),0) FROM "+a.db.schema+q(r.Table)).Scan(&top)
	return
}

// setFar leaves a list in PostgreSQL. Links, days and the fields of views get
// an index, because those are what records are looked up by.
func (a *Engine) setFar(ctx context.Context, tx *sql.Tx, r Resource) (*far, error) {
	h := &far{a: a, route: r.Route, size: -1}
	var e error
	if h.top, e = a.highest(ctx, tx, r); e != nil {
		return nil, e
	}
	if e = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM pg_collation WHERE collname='und-x-icu')").Scan(&a.unicode); e != nil {
		return nil, e
	}
	if a.opt.CheckOnly {
		return h, nil // The server makes the indexes.
	}
	trigrams, e := trigramsIn(ctx, tx)
	if e != nil {
		return nil, e
	}
	names := a.searched(&r, 1)
	for _, f := range r.Fields {
		if len(f.Enum) > 0 {
			if _, e = tx.ExecContext(ctx, "DROP INDEX IF EXISTS "+a.db.schema+q(fitName("far_"+r.Table+"_"+f.Name))); e != nil {
				return nil, e
			}
		}
		for _, x := range a.indexesOf(h, r, f, names, trigrams) {
			if e = a.index(ctx, tx, r.Table, x[0], x[1]); e != nil {
				return nil, e
			}
		}
	}
	if e = a.viewIndexes(ctx, tx, r); e != nil {
		return nil, e
	}
	for _, x := range a.calendarIndexes(r) {
		if e = a.index(ctx, tx, r.Table, x[0], x[1]); e != nil {
			return nil, e
		}
	}
	if slices.Contains(a.fresh, r.Table) {
		a.fresh = nil
		if _, e = tx.ExecContext(ctx, "ANALYZE "+a.db.schema+q(r.Table)); e != nil {
			return nil, e
		}
	}
	return h, nil
}

// indexesOf gives the name and the content of the indexes for one field.
func (a *Engine) indexesOf(h *far, r Resource, f Field, names []Field, trigrams string) (out [][2]string) {
	if h.sealed(f) || f.Key == "id" {
		return nil
	}
	if c := a.config.Calls; c != nil && r.Route == c.Resource && f.Name == c.Going {
		// The few calls that go on are asked for with every page.
		out = append(out, [2]string{"going_" + r.Table, "(" + q(f.Name) + ")"})
	}
	if !f.Unique && f.lookedUp(a.config.Views[r.Route]) {
		on, name := "("+q(f.Name)+")", "far_"+r.Table+"_"+f.Name
		if f.Type == "date" || len(f.Enum) > 0 {
			// Lists sort by day, and by number within a day. The first ones in a
			// rare state are found without a walk through all the others.
			on = "(" + q(f.Name) + "," + q(r.prefix()+"_id") + ")"
		}
		if len(f.Enum) > 0 {
			name = "state_" + r.Table + "_" + f.Name
		}
		out = append(out, [2]string{name, on})
	}
	if f.Type != "string" || !a.unicode {
		return out
	}
	if slices.ContainsFunc(a.config.Codes, func(c Code) bool { return c.Resource == r.Route && c.Field == f.Name }) {
		out = append(out, [2]string{"same_" + r.Table + "_" + f.Name, "((" + lowered(q(f.Name)) + "))"})
	}
	text := f.Privacy != nil && f.Privacy.Class == "text"
	if !text && slices.Contains(slices.Concat(a.config.Writing.resources(), a.config.Canvas.resources(), a.config.Assistant.resources(), a.config.Discussions.resources()), r.Route) {
		return out // Nobody searches those by anything but their words.
	}
	if trigrams != "" && (text || len(f.Enum) == 0 && f.Ref == "" && !f.Managed || slices.ContainsFunc(names, func(g Field) bool { return g.Name == f.Name })) {
		out = append(out, [2]string{"part_" + r.Table + "_" + f.Name, partsOf(lowered(q(f.Name)), trigrams)})
	}
	return out
}

// index adds an index that is not there yet. One that was left half built is
// built again.
func (a *Engine) index(ctx context.Context, tx *sql.Tx, table, name, on string) error {
	name = fitName(name)
	var there, whole bool
	if e := tx.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL,coalesce((SELECT indisvalid FROM pg_index WHERE indexrelid=to_regclass($1)),false)", a.db.schema+q(name)).Scan(&there, &whole); e != nil || whole {
		return e
	}
	if there {
		if _, e := tx.ExecContext(ctx, "DROP INDEX "+a.db.schema+q(name)); e != nil {
			return e
		}
	}
	if _, e := tx.ExecContext(ctx, "CREATE INDEX "+q(name)+" ON "+a.db.schema+q(table)+on); e != nil {
		return e
	}
	// PostgreSQL knows how common a value is only after it looked.
	a.fresh = append(a.fresh, table)
	return nil
}

// viewIndexes keep the few records of a view apart, such as open invoices
// among millions of paid ones. Only views that every page or a report counts
// get one. What depends on the day of today is left to the query.
func (a *Engine) viewIndexes(ctx context.Context, tx *sql.Tx, r Resource) error {
	used := map[string]bool{}
	if a.config.Inbox != nil {
		for _, s := range a.config.Inbox.Sources {
			used[s.Scope] = used[s.Scope] || s.Resource == r.Route
		}
	}
	for _, report := range a.config.Reports {
		for _, c := range report.Collections {
			used[c.Scope] = used[c.Scope] || c.Resource == r.Route
		}
	}
	want := map[string]string{}
	keep := func(columns string, rules []string) {
		on := "(" + columns + ")"
		if len(rules) > 0 {
			on += " WHERE " + strings.Join(rules, " AND ")
		}
		want[fitName(fmt.Sprintf("view_%s_%.8x", r.Table, sha256.Sum256([]byte(on))))] = on
	}
	// steady gives the rules of a view that do not depend on the day of today,
	// and whether they need more than the index on one field.
	steady := func(scope string) (rules []string, apart bool) {
		for _, rule := range a.config.Views[r.Route][scope] {
			f := r.field(rule.Field)
			if f == nil || a.sealedField(*f) || slices.ContainsFunc(rule.Values, func(v string) bool { return a.resolveDay(v) != v }) {
				continue
			}
			// The index on the field itself finds these.
			apart = apart || !(rule.Op == "eq" && len(rule.Values) == 1)
			values := make([]any, len(rule.Values))
			for i, v := range rule.Values {
				values[i] = v
			}
			if text, ok := testSQL(*f, q(f.Name), rule.Op, values, func(v any) string { return literal(v) }); ok && !strings.Contains(text, "to_char") {
				rules = append(rules, text)
			}
		}
		return rules, apart
	}
	// The records that hold one of several, such as the tasks with a label.
	for _, f := range r.Fields {
		if f.Many != "" && !a.sealedField(f) {
			on := " USING gin(" + severalList(q(f.Name)) + ")"
			want[fitName(fmt.Sprintf("view_%s_%.8x", r.Table, sha256.Sum256([]byte(on))))] = on
		}
	}
	pk := q(r.prefix() + "_id")
	for _, scope := range sortedKeys(used) {
		if rules, apart := steady(scope); used[scope] && apart && len(rules) > 0 {
			keep(pk, rules)
		}
	}
	// A suggestion looks among the free records of one owner, such as the
	// lines of one bank account that no statement confirmed yet.
	for _, name := range sortedKeys(a.config.Suggestions) {
		for _, c := range a.config.Suggestions[name].From {
			if c.Resource != r.Route || len(c.Match) == 0 {
				continue
			}
			var columns []string
			for _, key := range sortedKeys(c.Match) {
				if f := r.field(key); f != nil && !a.sealedField(*f) {
					columns = append(columns, q(f.Name))
				}
			}
			if rules, _ := steady(c.Scope); len(columns) > 0 {
				keep(strings.Join(append(columns, pk), ","), rules)
			}
		}
	}
	a.boxIndexes(r, keep)
	rows, e := tx.QueryContext(ctx, "SELECT indexname FROM pg_indexes WHERE '\"'||schemaname||'\".'=$1 AND tablename=$2 AND indexname LIKE 'view\\_%'", a.db.schema, r.Table)
	if e != nil {
		return e
	}
	var old []string
	for rows.Next() {
		var name string
		if e = rows.Scan(&name); e != nil {
			rows.Close()
			return e
		}
		if want[name] == "" {
			old = append(old, name)
		}
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return e
	}
	for _, name := range old {
		if _, e = tx.ExecContext(ctx, "DROP INDEX "+a.db.schema+q(name)); e != nil {
			return e
		}
	}
	for _, name := range sortedKeys(want) {
		if e = a.index(ctx, tx, r.Table, name, want[name]); e != nil {
			return e
		}
	}
	return nil
}

// fitName shortens a name. PostgreSQL would do so too, and two could then be the same.
func fitName(name string) string {
	if len(name) > 63 {
		name = fmt.Sprintf("%.50s_%x", name, sha256.Sum256([]byte(name)))[:63]
	}
	return name
}

// partIndex finds a part of a text, when PostgreSQL has what that needs.
func (a *Engine) partIndex(ctx context.Context, tx *sql.Tx, table, name, expr, only string) error {
	at, e := trigramsIn(ctx, tx)
	if e != nil || at == "" {
		return e
	}
	return a.index(ctx, tx, table, name, partsOf(expr, at)+only)
}
func partsOf(expr, at string) string { return " USING gin((" + expr + ") " + at + ".gin_trgm_ops)" }

// trigramsIn tells where the extension is that finds parts of a text.
func trigramsIn(ctx context.Context, tx *sql.Tx) (at string, e error) {
	e = tx.QueryRowContext(ctx, "SELECT coalesce((SELECT quote_ident(nspname) FROM pg_extension e JOIN pg_namespace n ON n.oid=extnamespace WHERE extname='pg_trgm'),'')").Scan(&at)
	return
}

// partOf finds a text in small letters inside another.
func partOf(expr, word string, bind func(any) string) string {
	return expr + " LIKE " + bind("%"+strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(word)+"%") + "::text"
}
func (f Field) lookedUp(views map[string][]Condition) bool {
	if f.Ref != "" || f.Any || f.Type == "date" || f.Own != nil && len(f.Enum) > 0 {
		return true
	}
	for _, rules := range views {
		if slices.ContainsFunc(rules, func(c Condition) bool { return c.Field == f.Name }) {
			return true
		}
	}
	return false
}

// scatter leaves the lists in PostgreSQL that grew long, and gives the long
// ones what a change of the definitions needs.
func (a *Engine) scatter(ctx context.Context) error {
	if a.db == nil || a.opt.CheckOnly {
		return nil
	}
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	distant, news := map[string]*far{}, a.unplaced
	for _, r := range a.model {
		h := a.state.far(r.Route)
		if h != nil && !a.unplaced {
			distant[r.Route] = h
		} else if h != nil || len(a.state.Rows[r.Route]) > a.keeps() && !a.staysNear(r.Route) {
			if distant[r.Route], e = a.setFar(ctx, tx, r); e != nil {
				return e
			}
			news = true
		}
	}
	if !news && (a.state.past > 0 || len(a.state.Events) <= a.keeps()) {
		return nil
	}
	past := State{past: a.state.past}
	if past.past == 0 && len(a.state.Events) > a.keeps() {
		if e = a.remote(ctx, tx, &past); e != nil {
			return e
		}
	}
	if e = a.keepDaily(ctx, tx, distant); e != nil {
		return e
	}
	if e = tx.Commit(); e != nil {
		return e
	}
	a.unplaced = false
	for route := range distant {
		delete(a.state.Rows, route)
	}
	if past.past != a.state.past {
		a.state.past, a.state.Events = past.past, nil
	}
	a.state.index = &index{far: distant}
	a.state.ready()
	a.offsite.Store(len(distant) > 0 || a.state.past > 0)
	return nil
}

// distant tells whether any list stays in PostgreSQL.
func (a *Engine) distant() bool { return a.offsite.Load() }

// clauses collects conditions with their values.
type clauses struct {
	h    *far
	r    *Resource
	list []string
	args []any
}

func (c *clauses) bind(v any) string {
	c.args = append(c.args, v)
	return "$" + strconv.Itoa(len(c.args))
}
func (c *clauses) add(text string) { c.list = append(c.list, text) }

// where is the text that follows WHERE.
func (c *clauses) where() string {
	if len(c.list) == 0 {
		return "true"
	}
	return strings.Join(c.list, " AND ")
}

// view adds the conditions of a view, or tells that PostgreSQL cannot apply
// them as they are meant.
func (c *clauses) view(rules []Condition, day func(string) string) bool {
	for _, rule := range rules {
		f := c.r.field(rule.Field)
		if f == nil || c.h.sealed(*f) {
			return false
		}
		values := make([]any, len(rule.Values))
		for i, v := range rule.Values {
			values[i] = day(v)
		}
		text, ok := testSQL(*f, "t."+q(f.Name), rule.Op, values, c.bind)
		if !ok {
			return false
		}
		c.add(text)
	}
	return true
}

var orders = map[string]string{"eq": "=", "not": "=", "gt": ">", "lt": "<", "gte": ">=", "lte": "<="}

// testSQL is a condition with the outcome of Condition.holds and filterRows.
// It binds nothing when it cannot be told in SQL.
func testSQL(f Field, col, op string, values []any, bind func(any) string) (string, bool) {
	switch op {
	case "missing":
		return col + " IS NULL", true
	case "present":
		return col + " IS NOT NULL", true
	}
	sign := orders[op]
	if sign == "" {
		return "", false
	}
	for _, value := range values {
		text := fmt.Sprint(value)
		if n, e := strconv.ParseFloat(text, 64); strings.ContainsRune(text, 0) || !utf8.ValidString(text) || numeric(&f) && e == nil && n-n != 0 {
			return "", false
		}
	}
	var either []string
	for _, value := range values {
		if value == nil {
			if sign == "=" {
				either = append(either, col+" IS NULL")
			}
			continue
		}
		text := fmt.Sprint(value)
		switch f.Type {
		case "number", "integer":
			if n, e := strconv.ParseFloat(text, 64); e == nil {
				// An index on whole numbers serves only whole numbers.
				kind := "::text::numeric"
				if f.Type == "integer" && n == math.Trunc(n) && math.Abs(n) < 1<<53 {
					kind = "::text::bigint"
				}
				either = append(either, col+sign+bind(strconv.FormatFloat(n, 'f', -1, 64))+kind)
			}
		case "date":
			if _, e := time.Parse(time.DateOnly, text); e == nil {
				either = append(either, col+sign+bind(text)+"::text::date")
			} else {
				either = append(either, "to_char("+col+",'YYYY-MM-DD')"+` COLLATE "C"`+sign+bind(text))
			}
		case "boolean":
			either = append(either, "("+col+`::text COLLATE "C")`+sign+bind(text))
		default:
			if sign == "=" {
				either = append(either, col+sign+bind(text))
			} else {
				either = append(either, "("+col+` COLLATE "C")`+sign+bind(text))
			}
		}
	}
	text := "false"
	if len(either) > 0 {
		text = "(" + strings.Join(either, " OR ") + ")"
	}
	if op == "not" {
		text = "NOT coalesce(" + text + ",false)"
	}
	return text, true
}

// narrowed lists the records that can pass the rules of a view, in order. What
// PostgreSQL cannot decide stays in, so the caller still tests each record.
func (a *Engine) narrowed(s *State, route, scope string) []Row {
	return a.narrowedBy(s, route, a.config.Views[route][scope])
}
func (a *Engine) narrowedBy(s *State, route string, rules []Condition, same ...linked) []Row {
	root := *s
	if s.scope != nil {
		if rows, ok := s.scope.list[route]; ok {
			return rows
		}
		root = s.scope.root
	}
	h, r := root.far(route), a.resource(route)
	if h == nil || r == nil || len(rules)+len(same) == 0 && a.policy == nil {
		return s.all(route)
	}
	c := clauses{h: h, r: r}
	for _, x := range same {
		f := h.byKey(x.key)
		if f == nil || h.sealed(*f) {
			continue
		}
		test, arg, ok := sameSQL(*f, "t."+q(f.Name), x.value, "$"+strconv.Itoa(len(c.args)+1))
		if !ok {
			return nil
		}
		c.args = append(c.args, arg)
		c.add(test)
	}
	for _, rule := range rules {
		// What a role cannot read as it is must not decide in its place.
		if f := r.field(rule.Field); f != nil && !a.closed(*f) && !a.partly(*f) && (a.policy == nil || !f.protected()) {
			c.view([]Condition{rule}, a.resolveDay)
		}
	}
	if a.policy != nil {
		if owner := a.ownerSQL(r, "t", c.bind); owner != "" {
			c.add(owner)
		}
	}
	if len(c.list) == 0 {
		return s.all(route)
	}
	rows := root.corrected(route, h.read(c.where()+" ORDER BY "+h.id(), c.args...), func(Row) bool { return true })
	if s.scope == nil {
		return rows
	}
	out := make([]Row, 0, len(rows))
	for _, x := range rows {
		if y := s.scope.project(route, x); y != nil {
			out = append(out, y)
		}
	}
	return out
}

// queued lists the records that wait to be claimed.
func (a *Engine) queued(r Resource, queue ClaimQueue) []Row {
	return a.narrowedBy(&a.state, r.Route, []Condition{{Field: queue.Field, Op: "eq", Values: []string{fmt.Sprint(queue.Value)}}})
}

// steady keeps a background job alive when a read stops. The next turn tries
// again.
func steady(work func() error) (e error) {
	defer func() {
		switch v := recover().(type) {
		case nil:
		case overtaken:
			e = conflict
		case unreachable:
			e = v.error
		default:
			panic(v)
		}
	}()
	return work()
}

// sent tells whether a response has started.
type sent struct {
	http.ResponseWriter
	begun bool
}

func (w *sent) WriteHeader(code int) { w.begun = true; w.ResponseWriter.WriteHeader(code) }
func (w *sent) Write(b []byte) (int, error) {
	w.begun = true
	return w.ResponseWriter.Write(b)
}
func (w *sent) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// attempt answers a request. One that another process overtook is tried once
// more, and then the others wait.
func (a *Engine) attempt(w http.ResponseWriter, r *http.Request, serve func(w http.ResponseWriter, r *http.Request, alone bool)) {
	// A question sent with POST is read again for the second try.
	var question bytes.Buffer
	body := r.Body
	again := func(alone bool) (again bool) {
		out := &sent{ResponseWriter: w}
		defer func() {
			switch v := recover().(type) {
			case nil:
			case overtaken:
				if out.begun || alone {
					panic(http.ErrAbortHandler)
				}
				again = true
			case unreachable:
				log.Print("read from PostgreSQL: ", v)
				if out.begun {
					panic(http.ErrAbortHandler)
				}
				http.Error(w, "The database did not answer", http.StatusServiceUnavailable)
			default:
				panic(v)
			}
		}()
		serve(out, r.Clone(r.Context()), alone)
		return false
	}
	header := w.Header().Clone()
	r.Body = io.NopCloser(io.TeeReader(body, &question))
	if again(false) {
		clear(w.Header())
		maps.Copy(w.Header(), header)
		r.Body = io.NopCloser(io.MultiReader(&question, body))
		again(true)
	}
}

// mostFollowed is how many records of a long list one process takes over from
// another. After more, it asks PostgreSQL again for whatever it needs.
var mostFollowed = 2000

// followed is what another process made of some records of a list that stays in
// PostgreSQL.
type followed struct {
	h     *far
	r     Resource
	spots map[int]spot
}

// follows gives the records as they were, when all of them are known here. New
// ones are known not to have been there.
func (h *far) follows(r Resource, ids []int) *followed {
	if len(ids) > mostFollowed {
		return nil
	}
	out := &followed{h, r, make(map[int]spot, len(ids))}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range ids {
		x := h.kept(id)
		if x == nil && id <= h.top {
			return nil
		}
		out.spots[id] = spot{before: x}
	}
	return out
}

// comeAfter adopts what another process changed in long lists. What this one
// remembers about their other records stays right.
func (a *Engine) comeAfter(lists []*followed) {
	i := a.state.index
	i.mu.Lock()
	defer i.mu.Unlock()
	for _, l := range lists {
		for _, x := range l.spots {
			if x.before == nil && x.after != nil {
				l.h.expect(x.after)
			}
		}
	}
	for _, l := range lists {
		var ids []int
		for id, x := range l.spots {
			ids = append(ids, id)
			if i.words != nil {
				i.words.replace(l.r, x.before, x.after)
			}
			l.h.moved(id, x)
		}
		i.recount(a, l.r.Route, l.spots)
		a.pulse.elsewhere(l.r.Route, ids)
	}
}

// overtake drops what another process changed in a list that stays in
// PostgreSQL, together with the totals over it.
func (a *Engine) overtake(ctx context.Context, tx *sql.Tx, h *far, r Resource, ids []int) error {
	top, e := a.highest(ctx, tx, r)
	if e != nil {
		return e
	}
	h.forget(ids, top)
	a.pulse.elsewhere(r.Route, ids)
	i := a.state.index
	i.mu.Lock()
	defer i.mu.Unlock()
	for kind, sums := range i.sums {
		if kind.route == r.Route {
			i.totals -= len(sums)
			delete(i.sums, kind)
		}
	}
	if i.words != nil && slices.ContainsFunc(r.Fields, privateWord) {
		// The old values stay known. Finding out which of them nobody has any
		// more would read the whole list.
		for part := range slices.Chunk(ids, 5000) {
			rows, e := tx.QueryContext(ctx, "SELECT row_to_json(t)::text FROM "+a.db.schema+q(r.Table)+" t WHERE "+h.id()+"=ANY(string_to_array($1,',')::bigint[])", joined(part))
			if e != nil {
				return e
			}
			for rows.Next() {
				var raw []byte
				if e = rows.Scan(&raw); e == nil {
					var x Row
					if x, e = a.decodeRow(r, raw); e == nil {
						i.words.replace(r, nil, x)
					}
				}
				if e != nil {
					rows.Close()
					return e
				}
			}
			if e = rows.Err(); e != nil {
				return e
			}
		}
	}
	return nil
}
