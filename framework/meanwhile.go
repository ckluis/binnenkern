package binnenkern

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Preparing a change of the definitions can take long, and people save
// meanwhile. Their records are taken over afterwards. Only those are worked
// through again, together with what depends on them, first while others go on
// saving and at last in the transaction that stores everything.
//
// Not everything can be taken over with certainty. The whole change then
// starts again.
var errAgain = fmt.Errorf("%w", conflict)

// mostMeanwhile is how many saved records are taken over at once.
const mostMeanwhile = 500000

// partMeanwhile is how many of them are in memory at a time.
var partMeanwhile = 2000

// fewMeanwhile is how many may be left for the last transaction, in which
// nobody else can save.
const fewMeanwhile = 100

// rework is what a change works through when it does not need every record.
type rework struct {
	// only are the records to look at, by list.
	only map[string]map[int]bool
	// keep are the records of short lists as the change made them before.
	// Without a record, the change removed it.
	keep map[string]map[int]Row
	// was are the saved records as they were before people saved them, with
	// what the change had made of them. A new one has no record.
	was map[string]map[int]Row
}

// remember keeps the moment that a part of the change was read at. PostgreSQL
// can then still tell how records were before somebody saved them.
func (p *aside) remember(ctx context.Context, tx *sql.Tx, on *database) error {
	var name string
	if e := tx.QueryRowContext(ctx, "SELECT pg_export_snapshot()").Scan(&name); e != nil {
		return e
	}
	old, e := on.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if e != nil {
		return e
	}
	if _, e = old.ExecContext(ctx, "SET TRANSACTION SNAPSHOT '"+strings.ReplaceAll(name, "'", "")+"'"); e != nil {
		old.Rollback()
		return e
	}
	p.forget()
	p.old = old
	return nil
}
func (p *aside) forget() {
	if p.old != nil {
		p.old.Rollback()
		p.old = nil
	}
}

// catchOn takes over what people saved since the last time, while they go on.
// It tells how many records that were.
func (a *Engine) catchOn(ctx context.Context, b *Engine) (n int, e error) {
	var tx *sql.Tx
	e = a.still(ctx, func() error {
		if tx, e = b.aside.conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}); e != nil {
			return e
		}
		// The first question is the moment that all others see.
		var revision int
		if e = tx.QueryRowContext(ctx, "SELECT revision FROM "+a.db.schema+"registry WHERE id=1").Scan(&revision); e == nil && revision != a.state.Revision {
			e = conflict
		}
		return e
	})
	if tx != nil {
		defer tx.Rollback()
	}
	if e != nil || a.state.Revision == b.state.Revision {
		return 0, e
	}
	asideStep("follow")
	if e = steady(func() (e error) { n, e = a.bringUp(ctx, tx, b); return e }); e != nil {
		return n, e
	}
	if e = b.aside.remember(ctx, tx, a.db); e != nil {
		return n, e
	}
	return n, tx.Commit()
}

// still brings this engine up to date and does something before anybody saves
// again. Most of the work comes first, so people hardly notice.
func (a *Engine) still(ctx context.Context, do func() error) error {
	sync := func() error { return steady(func() error { return a.syncRecords(ctx) }) }
	if e := sync(); e != nil && e != conflict {
		return e
	}
	lock, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer lock.Rollback()
	var revision int
	if e = lock.QueryRowContext(ctx, "SELECT revision FROM "+a.db.schema+"registry WHERE id=1 FOR UPDATE").Scan(&revision); e != nil {
		return e
	}
	if e = sync(); e != nil {
		return e
	}
	return do()
}

// bringUp brings a prepared change up to the revision that this engine has,
// which is also the one that the transaction reads.
func (a *Engine) bringUp(ctx context.Context, tx *sql.Tx, b *Engine) (n int, e error) {
	p := b.aside
	list, e := a.savedSince(ctx, tx, b.state.Revision)
	n = len(list)
	if e != nil {
		return n, e
	}
	if n > mostMeanwhile || meta(b.state) != p.base || slices.ContainsFunc(list, func(x subject) bool { return b.governs(x.alias) || a.resource(x.alias) == nil }) {
		return n, errAgain
	}
	near, distant := []subject{}, []subject{}
	for _, x := range list {
		if a.state.far(x.alias) == nil {
			near = append(near, x)
		} else {
			distant = append(distant, x)
		}
	}
	if e = a.setBack(ctx, tx, b, distant); e != nil {
		return n, e
	}
	b.db, b.glimpse = p.view, &glimpse{ctx: ctx, tx: tx, a: b}
	defer func() { b.db, b.glimpse = a.db, nil }()
	// Short lists are in memory anyway, and come first in one go.
	look := map[subject]bool{}
	for first := true; first || len(distant) > 0; first = false {
		if !first && meta(b.state) != meta(a.state) {
			return n, errAgain
		}
		m := min(len(distant), partMeanwhile)
		if e = a.takePart(ctx, tx, b, near, distant[:m], look); e != nil {
			return n, e
		}
		near, distant = nil, distant[m:]
	}
	// Only these can have become wrong. Everything else was checked before.
	ids := slices.SortedFunc(maps.Keys(look), func(x, y subject) int {
		return cmp.Or(cmp.Compare(x.alias, y.alias), cmp.Compare(x.id, y.id))
	})
	for part := range slices.Chunk(ids, partMeanwhile) {
		s := b.state
		s.index, s.touched = b.freshIndex(a.state, b.state), map[string]map[int]bool{}
		for _, x := range part {
			marked(s.touched, x.alias, x.id)
		}
		if e = b.validate(s); e != nil {
			return n, e
		}
	}
	if e = b.checkRuns(); e != nil {
		return n, e
	}
	p.base = meta(a.state)
	return n, nil
}

func marked(at map[string]map[int]bool, route string, id int) {
	if at[route] == nil {
		at[route] = map[int]bool{}
	}
	at[route][id] = true
}

// savedSince lists the records that were saved after a revision. What was saved
// together mostly stays together.
func (a *Engine) savedSince(ctx context.Context, tx *sql.Tx, revision int) (list []subject, e error) {
	rows, e := tx.QueryContext(ctx, "SELECT resource,record_id FROM "+a.db.schema+"record_changes WHERE revision>$1 AND revision<=$2 GROUP BY 1,2 ORDER BY max(revision),1,2", revision, a.state.Revision)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var x subject
		if e = rows.Scan(&x.alias, &x.id); e != nil {
			return nil, e
		}
		list = append(list, x)
	}
	return list, rows.Err()
}

// setBack forgets what the change made of the saved records of long lists. It
// notes how they were before people saved them, for what depended on them.
func (a *Engine) setBack(ctx context.Context, tx *sql.Tx, b *Engine, list []subject) error {
	p, was := b.aside, "pg_temp.bk_was"
	if _, e := tx.ExecContext(ctx, "DELETE FROM "+was); e != nil {
		return e
	}
	for route, ids := range byRoute(list) {
		r := b.resource(route)
		id := q(r.prefix() + "_id")
		for part := range slices.Chunk(ids, 1000) {
			// First as they were stored, and then as the change left them.
			rows, e := p.old.QueryContext(ctx, "SELECT "+id+",to_jsonb(t)::text FROM "+a.db.schema+q(r.Table)+" t WHERE "+id+"=ANY(string_to_array($1,',')::bigint[])", joined(part))
			if e != nil {
				return e
			}
			stored := []Row{}
			for rows.Next() {
				var n int
				var raw []byte
				if e = rows.Scan(&n, &raw); e != nil {
					break
				}
				stored = append(stored, Row{"id": n, "body": json.RawMessage(raw)})
			}
			rows.Close()
			if e = cmp.Or(e, rows.Err()); e != nil {
				return e
			}
			if _, e = tx.ExecContext(ctx, "INSERT INTO "+was+" SELECT $1,id,body FROM jsonb_to_recordset($2) AS x(id bigint,body jsonb)", route, encode(stored)); e != nil {
				return e
			}
			at := "=ANY(string_to_array($1,',')::bigint[])"
			var both bool
			if e = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM "+p.rows(route)+" t WHERE "+id+at+" AND NOT EXISTS (SELECT FROM "+was+" w WHERE w.route=$2 AND w.id=t."+id+"))", joined(part), route).Scan(&both); e != nil {
				return e
			}
			if both {
				return errAgain // The change and a person gave the same number to a new record.
			}
			if _, e = tx.ExecContext(ctx, "UPDATE "+was+" w SET body=to_jsonb(t) FROM "+p.rows(route)+" t WHERE w.route=$2 AND w.id=t."+id+" AND t."+id+at, joined(part), route); e != nil {
				return e
			}
			for _, text := range []string{"DELETE FROM " + p.rows(route) + " WHERE " + id, "DELETE FROM " + p.notes(route) + " WHERE id"} {
				if _, e = tx.ExecContext(ctx, text+at, joined(part)); e != nil {
					return e
				}
			}
		}
	}
	return nil
}
func byRoute(list []subject) map[string][]int {
	out := map[string][]int{}
	for _, x := range list {
		out[x.alias] = append(out[x.alias], x.id)
	}
	return out
}

// freshIndex reads the long lists anew. New records get numbers after those
// that the change added.
func (b *Engine) freshIndex(now, last State) *index {
	i := b.rebind(now)
	for route, h := range i.far {
		h.top = max(h.top, last.last(route))
	}
	return i
}

// takePart takes some of the saved records over. It adds what has to be
// checked at the end to look.
func (a *Engine) takePart(ctx context.Context, tx *sql.Tx, b *Engine, near, distant []subject, look map[subject]bool) error {
	last := b.state
	todo := &rework{only: map[string]map[int]bool{}, keep: map[string]map[int]Row{}, was: map[string]map[int]Row{}}
	for _, x := range slices.Concat(near, distant) {
		if todo.was[x.alias] == nil {
			todo.was[x.alias] = map[int]Row{}
		}
		todo.was[x.alias][x.id] = nil
	}
	for _, x := range near {
		if y := last.find(x.alias, x.id); y != nil {
			todo.was[x.alias][x.id] = y
		}
		if last.touched[x.alias][x.id] && last.index.find(x.alias, x.id) == nil {
			return errAgain
		}
	}
	for route, ids := range byRoute(distant) {
		rows, e := records(ctx, tx, *b.resource(route), b, "SELECT body FROM pg_temp.bk_was WHERE route=$2 AND id", ids, route)
		if e != nil {
			return e
		}
		maps.Copy(todo.was[route], rows)
	}
	// Short lists stay in memory, with what the change made of them.
	next := a.state.clone()
	next.touched, next.owned = nil, nil
	for route, ids := range last.touched {
		if a.state.far(route) != nil {
			continue
		}
		todo.keep[route] = map[int]Row{}
		for id := range ids {
			if _, saved := todo.was[route][id]; !saved {
				todo.keep[route][id] = last.find(route, id)
			}
		}
	}
	next.index = b.freshIndex(a.state, last)
	b.state = next
	// A record counts in the ones it links to, now and before.
	for route, rows := range todo.was {
		r := b.resource(route)
		for id, was := range rows {
			marked(todo.only, route, id)
			for _, x := range []Row{was, next.find(route, id)} {
				for _, f := range r.Fields {
					if f.Ref != "" && x[f.Key] != nil {
						marked(todo.only, f.Ref, num(x[f.Key]))
					}
				}
			}
		}
	}
	next, e := b.work(next, true, todo)
	if e != nil {
		return e
	}
	next.only = nil
	b.state = next
	check := next
	check.touched = map[string]map[int]bool{}
	for _, lists := range []map[string]map[int]bool{next.touched, todo.only} {
		for route, ids := range lists {
			for id := range ids {
				marked(check.touched, route, id)
			}
		}
	}
	for route, ids := range b.affected(check) {
		for id := range ids {
			look[subject{route, id}] = true
		}
	}
	if next.laid > 0 {
		b.putAway(&next)
	}
	next.idle, next.crowds = nil, nil
	b.state, b.upgraded = next, nil
	if len(next.touched) > 0 || b.aside.used() {
		b.upgraded = &next
	}
	return nil
}

// governs tells whether records of this list are rules for many others.
func (a *Engine) governs(route string) bool {
	if c := a.config.Clocks; c != nil && c.Hours != nil && slices.Contains([]string{c.Hours.Resource, c.Hours.Days.Resource, c.Hours.Closed.Resource}, route) {
		return true
	}
	for _, b := range a.config.Rulebooks {
		if b.Rules.Resource == route {
			return true
		}
	}
	for _, l := range a.config.Locks {
		if l.Resource == route {
			return true
		}
	}
	return false
}

// records reads some records by their identifiers, which end the question.
func records(ctx context.Context, tx *sql.Tx, r Resource, a *Engine, text string, ids []int, args ...any) (map[int]Row, error) {
	rows, e := tx.QueryContext(ctx, text+"=ANY(string_to_array($1,',')::bigint[])", append([]any{joined(ids)}, args...)...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := map[int]Row{}
	for rows.Next() {
		var raw []byte
		if e = rows.Scan(&raw); e != nil {
			return nil, e
		}
		x, e := a.decodeRow(r, raw)
		if e != nil {
			return nil, e
		}
		out[num(x["id"])] = x
	}
	return out, rows.Err()
}

// meta is what a change of the definitions leaves alone in all but a few cases,
// such as when it takes the next number of a sequence.
func meta(s State) string {
	return fmt.Sprint(string(s.brief()), len(s.Events), len(s.Runs), len(s.Jobs), len(s.Fired))
}

// restore puts back what the change made of short lists.
func (t *rework) restore(s *State) {
	for route, rows := range t.keep {
		for id, x := range rows {
			if x == nil {
				s.remove(route, id)
			} else {
				s.put(route, maps.Clone(x))
			}
		}
	}
}

// passAlong has the records follow that depend on a saved one, the way a save
// does it under the new definitions.
func (a *Engine) passAlong(s *State, t *rework) error {
	type pair struct {
		route string
		id    int
	}
	var list []pair
	seen := map[pair]bool{}
	for _, lists := range []map[string]map[int]bool{t.only, s.touched} {
		for _, route := range sortedKeys(lists) {
			for _, id := range sortedInts(lists[route]) {
				if x := (pair{route, id}); !seen[x] {
					seen[x] = true
					list = append(list, x)
				}
			}
		}
	}
	for _, at := range list {
		was, saved := t.was[at.route][at.id]
		if !saved && !s.touched[at.route][at.id] {
			continue
		}
		// An earlier part can have changed a saved record on the way, so others
		// may follow a value from then.
		sides := []Row{s.before(at.route, at.id)}
		if saved {
			sides = append(sides, was)
		}
		r := *a.resource(at.route)
		for _, before := range sides {
			after := s.find(at.route, at.id)
			if before == nil && after == nil {
				continue
			}
			if e := a.carry(s, r, before, maps.Clone(after)); e != nil {
				return e
			}
			if after == nil {
				continue
			}
			if e := a.keepUp(s, r, before, maps.Clone(after)); e != nil {
				return e
			}
		}
	}
	return nil
}

func (a *Engine) checkRuns() error {
	for _, run := range a.state.Runs {
		if (run.Status == "scheduled" || run.Status == "waiting" || run.Status == "approval") && a.digest(a.flow(run.Name)) != run.Definition {
			return fmt.Errorf("in-flight workflow %s #%d requires migration", run.Name, run.ID)
		}
	}
	return nil
}
