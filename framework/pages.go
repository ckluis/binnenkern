package binnenkern

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A change of the definitions, and a check of a whole database, look at many
// records. A long list passes by one page at a time here, so the memory this
// needs does not grow with the list.

// pageRows is how many records of a long list are looked at together.
var pageRows = 1000

// glimpse is one transaction that everything reads from. It sees the records as
// they were when it began, whatever others save meanwhile.
type glimpse struct {
	mu  sync.Mutex
	ctx context.Context
	tx  *sql.Tx
	a   *Engine
}

func (m *glimpse) query(text string, args []any, row func([]byte) error) {
	revision, list := 0, [][]byte{}
	e := func() error {
		m.mu.Lock()
		defer m.mu.Unlock()
		ctx, cancel := context.WithTimeout(m.ctx, 30*time.Minute)
		defer cancel()
		rows, e := m.tx.QueryContext(ctx, text, args...)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var body []byte
			if e = rows.Scan(&revision, &body); e != nil {
				return e
			}
			if body != nil {
				list = append(list, body)
			}
		}
		return rows.Err()
	}()
	if e != nil {
		panic(unreachable{e})
	}
	if revision != m.a.state.index.revision {
		panic(overtaken{})
	}
	for i := range list {
		if e = row(list[i]); e != nil {
			panic(unreachable{e})
		}
		list[i] = nil
	}
}

// hold makes every read of this engine see one moment, until release.
func (a *Engine) hold(ctx context.Context) (release func(), e error) {
	tx, e := a.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if e != nil {
		return nil, e
	}
	var revision int
	if e = tx.QueryRowContext(ctx, "SELECT revision FROM "+a.db.schema+"registry WHERE id=1").Scan(&revision); e == nil && revision != a.state.index.revision {
		e = conflict
	}
	if e != nil {
		tx.Rollback()
		return nil, e
	}
	a.glimpse = &glimpse{ctx: ctx, tx: tx, a: a}
	return func() {
		a.glimpse = nil
		tx.Rollback()
	}, nil
}

// holdNow is hold at the last revision. The caller holds the engine lock.
func (a *Engine) holdNow(ctx context.Context) (func(), error) {
	for try := 0; ; try++ {
		release, e := a.hold(ctx)
		if e != conflict || try == 5 {
			return release, e
		}
		// Somebody saved in the meantime. Take that over first.
		if e = steady(func() error { return a.syncRecords(ctx) }); e != nil && e != conflict {
			return nil, e
		}
	}
}

// checkAll looks at every record of the database, a page at a time.
func (a *Engine) checkAll(ctx context.Context) error {
	release, e := a.holdNow(ctx)
	if e != nil {
		return e
	}
	defer release()
	return steady(func() error { return a.validate(a.state) })
}

// lock is for a report about the whole application. One that runs next to the
// servers sees one moment, because they save meanwhile.
func (a *Engine) lock() (unlock func()) {
	if !a.opt.CheckOnly || !a.state.long() {
		a.mu.RLock()
		return a.mu.RUnlock
	}
	a.mu.Lock()
	release, e := a.holdNow(context.Background())
	if e != nil {
		return a.mu.Unlock
	}
	return func() { release(); a.mu.Unlock() }
}

// long tells whether any list stays in PostgreSQL.
func (s State) long() bool { return s.index != nil && len(s.index.far) > 0 }

// each passes the records of a list one by one. What the caller changes or adds
// on the way does not come by again. A list that is idle has nothing to pass.
func (a *Engine) each(s *State, route string) iter.Seq[Row] {
	return func(yield func(Row) bool) {
		if s.idle[route] {
			return
		}
		r, h := a.resource(route), s.far(route)
		if h == nil || s.scope != nil {
			for part := range slices.Chunk(slices.Clone(s.all(route)), pageRows) {
				a.warm(s, r, part)
				for _, x := range part {
					if !yield(x) {
						return
					}
				}
			}
			return
		}
		h.noticed()
		h.mu.Lock()
		top, after := h.top, 0
		h.mu.Unlock()
		var added []int
		for id, x := range s.over[route] {
			if x.before == nil && x.after != nil {
				added = append(added, id)
			}
		}
		slices.Sort(added)
		for after < top || len(added) > 0 {
			var page []Row
			until := top
			if after < top {
				page = h.read(h.id()+">$1 AND "+h.id()+"<=$2 ORDER BY "+h.id()+" LIMIT "+strconv.Itoa(pageRows), after, top)
				if len(page) == pageRows {
					until = num(page[len(page)-1]["id"])
				}
			}
			out := make([]Row, 0, len(page))
			for _, x := range page {
				if y, ok := s.over[route][num(x["id"])]; ok {
					x = y.after
				}
				if x != nil {
					out = append(out, x)
				}
			}
			n := 0
			for n < len(added) && n < pageRows && (added[n] <= until || until == top) {
				if x := s.over[route][added[n]].after; x != nil {
					out = append(out, x)
				}
				n++
			}
			h.remember(page)
			if n > 0 {
				added = added[n:]
				inOrder(out)
			}
			after = until
			a.warm(s, r, out)
			for _, x := range out {
				if !yield(x) {
					return
				}
			}
		}
	}
}

// near passes identifiers of a list, after it read those records and what they
// link to together. The lists below it are read along with them.
func (a *Engine) near(s *State, route string, ids []int, below ...column) iter.Seq[int] {
	return func(yield func(int) bool) {
		r, h := a.resource(route), s.far(route)
		for part := range slices.Chunk(ids, pageRows) {
			if len(part) > 1 && s.scope == nil && s.index != nil && len(s.index.far) > 0 {
				if h != nil {
					h.some(slices.DeleteFunc(slices.Clone(part), func(id int) bool { _, ok := s.over[route][id]; return ok }))
				}
				rows := make([]Row, 0, len(part))
				for _, id := range part {
					if x := s.find(route, id); x != nil {
						rows = append(rows, x)
					}
				}
				a.warm(s, r, rows)
				for _, c := range below {
					if to := s.far(c.route); to != nil {
						to.under(c.key, part)
					}
				}
			}
			for _, id := range part {
				if !yield(id) {
					return
				}
			}
		}
	}
}

// warm reads the records together that a page links to.
func (a *Engine) warm(s *State, r *Resource, page []Row) {
	if len(page) < 2 || s.scope != nil || s.index == nil || len(s.index.far) == 0 {
		return
	}
	want := map[string]map[int]bool{}
	ask := func(route string, id int) {
		if s.far(route) == nil || id < 1 {
			return
		}
		if _, changed := s.over[route][id]; changed {
			return
		}
		if want[route] == nil {
			want[route] = map[int]bool{}
		}
		want[route][id] = true
	}
	for _, f := range r.Fields {
		for _, x := range page {
			v := x[f.Key]
			switch {
			case v == nil:
			case f.Ref != "":
				ask(f.Ref, num(v))
			case f.Any:
				ask(splitRecord(v))
			case f.Many != "":
				for _, id := range several(v) {
					ask(f.Many, id)
				}
			}
		}
	}
	for route, ids := range want {
		s.far(route).some(slices.Sorted(maps.Keys(ids)))
	}
}

// under reads the records together that link to one of these.
func (h *far) under(key string, ids []int) {
	f := h.byKey(key)
	if f == nil || h.sealed(*f) {
		return
	}
	h.mu.Lock()
	ids = slices.DeleteFunc(slices.Clone(ids), func(id int) bool { _, known := h.links[key][float64(id)]; return known })
	h.mu.Unlock()
	if len(ids) < 2 {
		return
	}
	// More than this is not kept, so it would be read for nothing.
	rows := h.read("t."+q(f.Name)+"=ANY(string_to_array($1,',')::bigint[]) ORDER BY "+h.id()+" LIMIT "+strconv.Itoa(keptRows/2+1), joined(ids))
	if len(rows) > keptRows/2 {
		half := len(ids) / 2
		h.under(key, ids[:half])
		h.under(key, ids[half:])
		return
	}
	of := map[int][]int{}
	for _, x := range rows {
		of[num(x[key])] = append(of[num(x[key])], num(x["id"]))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, x := range rows {
		h.keep(x)
	}
	for _, id := range ids {
		h.tie(linked{key, float64(id)}, of[id])
	}
}

// lacking lists the records without a value for a field.
func (a *Engine) lacking(s *State, r Resource, f Field) (ids []int) {
	if s.idle[r.Route] {
		return nil
	}
	h := s.far(r.Route)
	if h == nil || s.scope != nil || h.byKey(f.Key) == nil || h.sealed(f) {
		for x := range a.each(s, r.Route) {
			if x[f.Key] == nil {
				ids = append(ids, num(x["id"]))
			}
		}
		return ids
	}
	h.ask("SELECT "+h.id()+"::text AS body FROM "+h.a.db.schema+q(r.Table)+" t WHERE t."+q(f.Name)+" IS NULL ORDER BY "+h.id(), nil, func(raw []byte) error {
		id, e := strconv.Atoi(string(raw))
		if _, changed := s.over[r.Route][id]; !changed {
			ids = append(ids, id)
		}
		return e
	})
	for id, x := range s.over[r.Route] {
		if x.after != nil && x.after[f.Key] == nil {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// doubles gives the values that more than one stored record has where only one
// may, by the kind of the rule. PostgreSQL itself refuses a second record with
// a unique value.
func (a *Engine) doubles(h *far, r *Resource, rules []*Rule) map[string]bool {
	out := map[string]bool{}
	ask := func(kind string, f *Field, by []string, where string) {
		columns := "t." + q(f.Name)
		for _, name := range by {
			columns += ",t." + q(name)
		}
		h.ask("SELECT to_json(t."+q(f.Name)+")::text AS body FROM "+h.a.db.schema+q(r.Table)+" t WHERE t."+q(f.Name)+" IS NOT NULL"+where+" GROUP BY "+columns+" HAVING count(*)>1", nil, func(raw []byte) error {
			var v any
			e := json.Unmarshal(raw, &v)
			out[kind+":"+fmt.Sprint(v)] = true
			return e
		})
	}
	for _, w := range rules {
		marker, link := r.byKey(w.Marker), r.byKey(w.ChildParent)
		if marker != nil && link != nil {
			ask("marker:"+w.Marker, link, nil, " AND t."+q(marker.Name)+" IS NOT NULL")
		}
	}
	for i := range r.Fields {
		if f := &r.Fields[i]; len(f.Within) > 0 {
			ask(f.Name, f, f.Within, "")
		}
	}
	return out
}

// comparable tells whether PostgreSQL can compare everything these rules need.
func (h *far) comparable(r *Resource, rules []*Rule) bool {
	for _, w := range rules {
		for _, key := range []string{w.Marker, w.ChildParent} {
			if f := r.byKey(key); f == nil || h.sealed(*f) {
				return false
			}
		}
	}
	return !slices.ContainsFunc(r.Fields, func(f Field) bool {
		return (len(f.Within) > 0 || f.Unique) && (h.sealed(f) || slices.ContainsFunc(f.Within, func(name string) bool { return h.sealed(*r.field(name)) }))
	})
}

// rebind gives the long lists of a state to another engine. It remembers
// nothing of what the one before it read.
func (a *Engine) rebind(s State) *index {
	i := &index{rows: s.index.rows, revision: s.index.revision, far: map[string]*far{}}
	for route := range s.index.far {
		i.far[route] = &far{a: a, route: route, size: -1, top: s.last(route)}
	}
	return i
}

// projected is an engine that reads the stored records with a new definition.
// PostgreSQL does not have the columns and tables of that yet. Every
// connection gets views that show them empty. They are temporary, so nobody
// else sees them, and nobody has to wait for a table that changes.
func (a *Engine) projected(ctx context.Context, b *Engine, extend bool) (view *Engine, done func(), e error) {
	view = &Engine{config: b.config, model: b.model, opt: a.opt, state: a.state, db: a.db, actor: a.actor, version: a.version, unicode: a.unicode}
	view.state.index = view.rebind(a.state)
	quit := func() {}
	if text := ""; extend {
		if text, e = a.overlay(ctx, b); e != nil {
			return nil, nil, e
		}
		if text != "" {
			db, e := openPostgres(a.opt.DatabaseURL, text)
			if e != nil {
				return nil, nil, e
			}
			db.SetMaxOpenConns(4)
			db.SetMaxIdleConns(4)
			view.db = &database{db, q("pg_temp") + "."}
			quit = func() {
				// A column that a view shows cannot change. PostgreSQL drops the
				// views of a closed connection a moment later, so ask for it.
				var open []*sql.Conn
				for range db.Stats().OpenConnections {
					if c, e := db.Conn(context.Background()); e == nil {
						open = append(open, c)
					}
				}
				for _, c := range open {
					c.ExecContext(context.Background(), "DISCARD TEMP")
					c.Close()
				}
				db.Close()
			}
		}
	}
	release, e := view.hold(ctx)
	if e != nil {
		quit()
		return nil, nil, e
	}
	return view, func() { release(); view.db = a.db; quit() }, nil
}

// overlay writes the views that show the tables as a new definition has them.
// It is empty when the tables stay as they are.
func (a *Engine) overlay(ctx context.Context, b *Engine) (string, error) {
	extra := map[string]string{}
	var made []string
	for _, r := range b.model {
		old := a.resource(r.Route)
		if old == nil {
			var columns []string
			for _, f := range b.physical(r).Fields {
				columns = append(columns, "NULL::"+columnType(f)+" AS "+q(f.Name))
			}
			made = append(made, "CREATE TEMP VIEW "+q(r.Table)+" AS SELECT "+strings.Join(columns, ",")+" WHERE false")
			continue
		}
		was := a.physical(*old)
		for _, f := range b.physical(r).Fields {
			if was.field(f.Name) == nil {
				extra[r.Table] += ",NULL::" + columnType(f) + " AS " + q(f.Name)
			}
		}
	}
	if len(extra) == 0 && len(made) == 0 {
		return "", nil
	}
	rows, e := a.db.QueryContext(ctx, `SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE quote_ident(n.nspname)=quote_ident($1) AND c.relkind IN ('r','p','v') ORDER BY 1`, "bk_"+a.storeName())
	if e != nil {
		return "", e
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if e = rows.Scan(&name); e != nil {
			return "", e
		}
		made = append(made, "CREATE TEMP VIEW "+q(name)+" AS SELECT t.*"+extra[name]+" FROM "+a.db.schema+q(name)+" t")
	}
	return strings.Join(made, ";"), rows.Err()
}
func columnType(f Field) string {
	return map[string]string{"integer": "bigint", "string": "text", "number": "numeric", "boolean": "boolean", "date": "date"}[f.Type]
}
