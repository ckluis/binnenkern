package binnenkern

import (
	"context"
	"database/sql"
	"iter"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// A new definition can change every record of a long list. Those records do not
// fit in memory, so they are put away in temporary tables of one connection,
// a part at a time. The views of that connection show them in place of the
// stored ones, so everything after that reads them like any other record.
//
// Nothing that others see changes until the end. One transaction then stores
// the new definition together with all of these records. When anything stops
// before that, PostgreSQL drops the temporary tables, and the data is as it was.
type aside struct {
	conn  *sql.Conn
	close func()
	// at gives each long list the number in the names of its two tables.
	at    map[string]int
	views []string
	// count is how many records are put away, and seen how many of them were
	// there when PostgreSQL last looked at how they are spread.
	count, seen map[string]int
	// view is the database with those tables. old is the moment that the
	// records were read at, and base what the state held then beside them.
	view *database
	old  *sql.Tx
	base string
}

// partRows is how many changed records stay in memory before they are put away.
var partRows = 5000

// storeRows is how many of them one statement stores.
var storeRows = 20000

// asideStep is told before every step. A test stops the process there.
var asideStep = func(what string) {}

func (p *aside) used() bool { return p != nil && len(p.count) > 0 }

// rows holds the changed records as the list will have them, and notes says of
// each one whether it goes, and what the history tells about it.
func (p *aside) rows(route string) string  { return "pg_temp.bk_put_" + strconv.Itoa(p.at[route]) }
func (p *aside) notes(route string) string { return "pg_temp.bk_note_" + strconv.Itoa(p.at[route]) }

// setUp writes the tables for one list, and the view that shows them.
func (p *aside) setUp(r, old Resource, stored, extra string) (out []string) {
	name := func(full string) string { return strings.TrimPrefix(full, "pg_temp.") }
	rows, notes, id := p.rows(r.Route), p.notes(r.Route), q(r.prefix()+"_id")
	out = append(out,
		"CREATE TEMP TABLE "+name(rows)+" AS SELECT t.*"+extra+" FROM "+stored+" t WITH NO DATA",
		"ALTER TABLE "+rows+" ADD PRIMARY KEY ("+id+")",
		"CREATE TEMP TABLE "+name(notes)+" (id bigint PRIMARY KEY,gone boolean NOT NULL,body jsonb)")
	for _, f := range r.Fields {
		if was := old.field(f.Name); was != nil && was.Limit != f.Limit {
			out = append(out, "ALTER TABLE "+rows+" ALTER COLUMN "+q(f.Name)+" TYPE text")
		}
		if f.Ref != "" {
			out = append(out, "CREATE INDEX ON "+rows+" ("+q(f.Name)+")")
		}
	}
	return append(out, "CREATE TEMP VIEW "+q(r.Table)+" AS SELECT t.*"+extra+" FROM "+stored+" t WHERE NOT EXISTS (SELECT 1 FROM "+notes+" n WHERE n.id=t."+id+") UNION ALL SELECT * FROM "+rows)
}

// rested lets a loop over many records put away what it changed so far. It does
// so between two turns, when nobody holds a record that is about to change.
func rested[T any](a *Engine, s *State, list iter.Seq[T]) iter.Seq[T] {
	if a.aside == nil {
		return list
	}
	return func(yield func(T) bool) {
		for x := range list {
			if !yield(x) {
				return
			}
			a.rest(s)
		}
	}
}
func (a *Engine) rest(s *State) {
	if a.aside != nil && s.only == nil && (s.laid >= partRows || s.laid > 0 && a.keeps() == 0) {
		a.putAway(s)
	}
}

// putAway moves the changed records of the long lists out of memory.
func (a *Engine) putAway(s *State) {
	p, i := a.aside, s.index
	for _, route := range sortedKeys(s.over) {
		if e := a.putRows(*a.resource(route), s.over[route]); e != nil {
			panic(unreachable{e})
		}
		a.lookAround(s, route)
	}
	// From here on they count as stored, the way adopt does it after a save.
	i.mu.Lock()
	defer i.mu.Unlock()
	for route, spots := range s.over {
		i.recount(a, route, spots)
		r := a.resource(route)
		for _, x := range spots {
			if x.before == nil && x.after != nil {
				i.far[route].expect(x.after)
			}
			if i.words != nil {
				i.words.replace(*r, x.before, x.after)
			}
		}
	}
	for route, spots := range s.over {
		h := i.far[route]
		for id, x := range spots {
			h.moved(id, x)
		}
		h.mu.Lock()
		h.told = nil
		h.mu.Unlock()
		p.count[route] += len(spots)
		delete(s.touched, route)
		delete(s.crowds, route)
	}
	s.over, s.laid = nil, 0
}

// lookAround has the lists checked that a changed one can make wrong. The check
// at the end no longer knows which records were put away.
func (a *Engine) lookAround(s *State, route string) {
	delete(s.idle, route)
	r, moved := a.resource(route), false
	for _, x := range s.over[route] {
		moved = moved || x.before != nil && (x.after == nil || slices.ContainsFunc(r.Fields, func(f Field) bool { return f.Ref != "" && x.before[f.Key] != x.after[f.Key] }))
	}
	if !moved {
		return
	}
	for _, other := range a.model {
		if slices.ContainsFunc(other.Fields, func(f Field) bool { return f.Ref == route }) {
			delete(s.idle, other.Route)
		}
	}
}

func (a *Engine) putRows(r Resource, spots map[int]spot) error {
	p, m := a.aside, a.glimpse
	r = a.physical(r)
	id := q(r.prefix() + "_id")
	for ids := range slices.Chunk(slices.Sorted(maps.Keys(spots)), 1000) {
		rows, notes := []Row{}, make([]Row, 0, len(ids))
		for _, n := range ids {
			x := spots[n].after
			if x == nil {
				if e := a.mayRemove(r); e != nil {
					return e
				}
				notes = append(notes, Row{"id": n, "gone": true, "body": Row{r.prefix() + "_id": n, "removed": true}})
				continue
			}
			data := r.project(x, true)
			if e := a.protectRow(r, data, true); e != nil {
				return e
			}
			rows = append(rows, data)
			notes = append(notes, Row{"id": n, "gone": false, "body": historyRow(r, x)})
		}
		asideStep("put away")
		if e := m.exec("DELETE FROM "+p.rows(r.Route)+" WHERE "+id+"=ANY(string_to_array($1,',')::bigint[])", joined(ids)); e != nil {
			return e
		}
		if e := m.exec("INSERT INTO "+p.rows(r.Route)+" SELECT * FROM jsonb_populate_recordset(NULL::"+p.rows(r.Route)+",$1)", encode(rows)); e != nil {
			return e
		}
		if e := m.exec("INSERT INTO "+p.notes(r.Route)+" SELECT * FROM jsonb_to_recordset($1) AS x(id bigint,gone boolean,body jsonb) ON CONFLICT (id) DO UPDATE SET gone=excluded.gone,body=excluded.body", encode(notes)); e != nil {
			return e
		}
	}
	// PostgreSQL does not look at temporary tables by itself, and would walk
	// through all of them for each question.
	if n := p.count[r.Route] + len(spots); n >= 2*p.seen[r.Route] {
		p.seen[r.Route] = n
		return m.exec("ANALYZE " + p.rows(r.Route) + "," + p.notes(r.Route))
	}
	return nil
}

func (m *glimpse) exec(text string, args ...any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, e := m.tx.ExecContext(m.ctx, text, args...)
	return e
}

// storeParts writes what was put away of one list into the real one. Every
// record that was there before gets its next version.
func (a *Engine) storeParts(w *writes, revision int, r Resource) error {
	p := a.aside
	ns, id, version := a.db.schema, q(r.prefix()+"_id"), r.byKey("version").Name
	table, rows, notes := ns+q(r.Table), p.rows(r.Route), p.notes(r.Route)
	there := "EXISTS (SELECT 1 FROM " + table + " t WHERE t." + id + "="
	var names, values, update []string
	for _, f := range r.Fields {
		names = append(names, q(f.Name))
		if f.Name == version {
			values = append(values, "coalesce((SELECT t."+q(version)+"+1 FROM "+table+" t WHERE t."+id+"=x."+id+"),x."+q(version)+")")
		} else {
			values = append(values, "x."+q(f.Name))
		}
		if f.Key != "id" {
			update = append(update, q(f.Name)+"=excluded."+q(f.Name))
		}
	}
	tx, e := w.now()
	if e != nil {
		return e
	}
	for from := 0; ; {
		var until sql.NullInt64
		if e = tx.QueryRowContext(w.ctx, "SELECT max(id) FROM (SELECT id FROM "+notes+" WHERE id>$1 ORDER BY id LIMIT "+strconv.Itoa(storeRows)+") x", from).Scan(&until); e != nil {
			return e
		}
		if !until.Valid {
			return nil
		}
		for _, x := range []struct {
			text string
			args []any
		}{
			{"INSERT INTO " + ns + "record_changes(revision,resource,record_id,body) SELECT $3,$4,n.id,CASE WHEN n.gone OR NOT " + there + "n.id) THEN n.body ELSE jsonb_set(n.body,ARRAY[$5::text],(SELECT to_jsonb(t." + q(version) + "+1) FROM " + table + " t WHERE t." + id + "=n.id)) END FROM " + notes + " n WHERE n.id>$1 AND n.id<=$2 AND (NOT n.gone OR " + there + "n.id))", []any{revision, r.Route, version}},
			{"DELETE FROM " + table + " t USING " + notes + " n WHERE n.id=t." + id + " AND n.gone AND n.id>$1 AND n.id<=$2", nil},
			{"INSERT INTO " + table + "(" + strings.Join(names, ",") + ") SELECT " + strings.Join(values, ",") + " FROM " + rows + " x WHERE x." + id + ">$1 AND x." + id + "<=$2 ORDER BY x." + id + " ON CONFLICT (" + id + ") DO UPDATE SET " + strings.Join(update, ","), nil},
		} {
			asideStep("store")
			if e = w.add(x.text, append([]any{from, until.Int64}, x.args...)...); e != nil {
				return e
			}
		}
		from = int(until.Int64)
	}
}

// changed counts the records that a plan would write, by list.
func (a *Engine) changed(ctx context.Context) (map[string]int, error) {
	out := map[string]int{}
	for route, ids := range a.upgraded.touched {
		out[route] = len(ids)
	}
	if !a.aside.used() {
		return out, nil
	}
	for route := range a.aside.count {
		n := 0
		if e := a.aside.conn.QueryRowContext(ctx, "SELECT count(*) FROM "+a.aside.notes(route)).Scan(&n); e != nil {
			return nil, e
		}
		out[route] = n
	}
	return out, nil
}

// unveil makes way for the change of the tables. PostgreSQL does not change a
// column that a view shows, or a table that somebody still reads.
func (p *aside) unveil(ctx context.Context, tx *sql.Tx) error {
	p.forget()
	for part := range slices.Chunk(p.views, 100) {
		if _, e := tx.ExecContext(ctx, "DROP VIEW "+strings.Join(part, ",")); e != nil {
			return e
		}
	}
	return nil
}

// clearAside drops what a plan put away.
func (a *Engine) clearAside() {
	if a.aside != nil {
		a.aside.close()
		a.aside = nil
	}
}
