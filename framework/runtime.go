package binnenkern

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// An upgrade locks out servers of the earlier release, so only starting the new
// server does it. A check, an evaluation or an inspection must not.
func (a *Engine) mayUpgrade() error {
	o := a.opt
	if o.CheckOnly && !o.InitDatabase && !o.Adopt && !o.Protect && !o.ReplayPrivacy {
		return fmt.Errorf("this database was last used by an earlier release. Start the server to upgrade it, after a backup")
	}
	return nil
}

// Each deployed application schema is bound to one tenant at initialization.
// A migration establishes the earliest observable revision, without inventing prior history.
func (a *Engine) migrateRuntime(ctx context.Context, tx *sql.Tx, s *State) error {
	ns := a.db.schema
	if _, e := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", ns); e != nil {
		return e
	}
	var ready bool
	if e := tx.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", ns+"runtime_version").Scan(&ready); e != nil {
		return e
	}
	if ready {
		var tenant string
		var version int
		if e := tx.QueryRowContext(ctx, "SELECT tenant,version FROM "+ns+"runtime_version WHERE singleton").Scan(&tenant, &version); e != nil {
			return e
		}
		if tenant != a.opt.Tenant || version < 1 || version > 3 {
			return fmt.Errorf("tenant or runtime schema version mismatch")
		}
		if version == 3 {
			return nil
		}
		if e := a.mayUpgrade(); e != nil {
			return e
		}
		if _, e := tx.ExecContext(ctx, strings.ReplaceAll(historyDDL, "@", ns)); e != nil {
			return e
		}
		if e := a.separateHistory(ctx, tx, s); e != nil {
			return e
		}
		_, err := tx.ExecContext(ctx, "UPDATE "+ns+"runtime_version SET version=3")
		return err
	}
	if a.opt.Tenant != "" && !a.opt.InitDatabase {
		return fmt.Errorf("tenant requires a new dedicated database")
	}
	if e := a.mayUpgrade(); e != nil {
		return e
	}
	ddl := strings.ReplaceAll(`
 CREATE TABLE @runtime_version(singleton boolean primary key default true check(singleton),tenant text NOT NULL,version integer NOT NULL);
 CREATE TABLE @commits(revision bigint PRIMARY KEY, recorded timestamptz NOT NULL DEFAULT clock_timestamp(), model bigint NOT NULL, principal text NOT NULL, origin text NOT NULL, events jsonb NOT NULL);
 CREATE TABLE @record_changes(revision bigint REFERENCES @commits,resource text,record_id bigint,body jsonb NOT NULL,PRIMARY KEY(revision,resource,record_id));
 CREATE INDEX record_timeline ON @record_changes(resource,record_id,revision DESC);
 CREATE TABLE @receipts(token text PRIMARY KEY,digest text NOT NULL,revision bigint NOT NULL REFERENCES @commits);
 CREATE TABLE @consumer_offsets(consumer text PRIMARY KEY,revision bigint NOT NULL REFERENCES @commits);
 `+historyDDL, "@", ns)
	if _, e := tx.ExecContext(ctx, ddl); e != nil {
		return e
	}
	if _, e := tx.ExecContext(ctx, "INSERT INTO "+ns+"runtime_version(tenant,version) VALUES($1,3)", a.opt.Tenant); e != nil {
		return e
	}
	if _, e := tx.ExecContext(ctx, "INSERT INTO "+ns+"commits(revision,model,principal,origin,events) VALUES($1,$2,'system','baseline','[]')", s.Revision, a.version); e != nil {
		return e
	}
	for _, r := range a.model {
		for part := range slices.Chunk(s.Rows[r.Route], 1000) {
			list := make([]Row, len(part))
			for i, x := range part {
				list[i] = Row{"id": x["id"], "body": historyRow(r, x)}
			}
			if _, e := tx.ExecContext(ctx, "INSERT INTO "+ns+"record_changes SELECT $1,$2,id,body FROM jsonb_to_recordset($3::jsonb) AS x(id bigint,body jsonb)", s.Revision, r.Route, encode(list)); e != nil {
				return e
			}
		}
	}
	if e := a.saveHistory(directly(ctx, tx), *s, State{}); e != nil {
		return e
	}
	_, e := tx.ExecContext(ctx, "UPDATE "+ns+"registry SET meta=$1 WHERE id=1", s.brief())
	return e
}

func (a *Engine) syncRecords(ctx context.Context) error {
	ns := a.db.schema
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = a.resolveKey(ctx, tx); err != nil {
		return err
	}
	var rev int
	var meta []byte
	if err = tx.QueryRowContext(ctx, "SELECT revision,CASE WHEN revision<>$1 THEN meta END FROM "+ns+"registry WHERE id=1", a.state.Revision).Scan(&rev, &meta); err != nil {
		return err
	}
	if rev == a.state.Revision {
		return nil
	}
	var next State
	if err = json.Unmarshal(meta, &next); err != nil {
		return err
	}
	var n int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM "+ns+"commits WHERE revision>$1", a.state.Revision).Scan(&n); err != nil {
		return err
	}
	if n != rev-a.state.Revision {
		return fmt.Errorf("incomplete commit history")
	}
	// Start from the current records and replace the ones that changed.
	fresh := next
	next = a.state.clone()
	next.Rollouts, next.Sequences, next.Subscription = fresh.Rollouts, fresh.Sequences, fresh.Subscription
	next.Checks, next.Feedback, next.Revision = fresh.Checks, fresh.Feedback, rev
	next.Companies, next.Taken, next.Follows, next.Behind = fresh.Companies, fresh.Taken, fresh.Follows, fresh.Behind
	next.Merged, next.Apart = fresh.Merged, fresh.Apart
	if err = a.loadHistory(ctx, tx, &next, a.state.Revision); err != nil {
		return err
	}
	// Journal bodies omit sensitive fields. Fetch current images at the same snapshot.
	for _, r := range a.model {
		route := r.Route
		pk := q(r.prefix() + "_id")
		if h := next.far(route); h != nil {
			if err = a.overtake(ctx, tx, h, r); err != nil {
				return err
			}
			continue
		}
		rows, err := tx.QueryContext(ctx, "SELECT to_jsonb(t) FROM "+ns+q(r.Table)+" t WHERE "+pk+" IN (SELECT record_id FROM "+ns+"record_changes WHERE revision>$1 AND resource=$2) ORDER BY "+pk, a.state.Revision, route)
		if err != nil {
			return err
		}
		for rows.Next() {
			x, e := a.scanRecord(rows, r)
			if e != nil {
				rows.Close()
				return e
			}
			next.put(route, x)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
	}
	// Drop the records that a journal entry names but the table no longer holds.
	for _, r := range a.model {
		route := r.Route
		if !a.removable(route) || next.far(route) != nil {
			continue
		}
		pk := q(r.prefix() + "_id")
		rows, err := tx.QueryContext(ctx, "SELECT DISTINCT record_id FROM "+ns+"record_changes d WHERE revision>$1 AND resource=$2 AND NOT EXISTS(SELECT FROM "+ns+q(r.Table)+" WHERE "+pk+"=d.record_id)", a.state.Revision, route)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			next.remove(route, id)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
	}
	if next.index != nil {
		next.index.revision = rev
	}
	a.clean(&next)
	if err = a.validate(next); err != nil {
		return err
	}
	a.adopt(next)
	return nil
}

// beginDecision waits for the turn to read, decide and write, and gives what
// ends it.
func (a *Engine) beginDecision() (func(), error) {
	return a.commandDecision(context.Background())
}
func (a *Engine) commandDecision(parent context.Context) (func(), error) {
	finish, _, e := a.takeTurn(parent, nil)
	if e != nil {
		return nil, e
	}
	return func() { finish() }, nil
}

func (a *Engine) recordPage(r Resource, id int, editor bool, after, limit int, where ...string) (any, error) {
	var only []int
	if len(where) > 0 {
		var e error
		if only, e = a.idsWhere(r, editor, after, limit, where); e != nil || len(only) == 0 {
			return []Row{}, e
		}
	}
	if a.db == nil {
		v, e := a.read(r, id, editor)
		if e != nil || id != 0 {
			return v, e
		}
		out := []Row{}
		rows := v.([]Row)
		key := r.prefix() + "_id"
		slices.SortFunc(rows, func(a, b Row) int { return num(a[key]) - num(b[key]) })
		for _, x := range rows {
			if num(x[key]) > after && (only == nil || slices.Contains(only, num(x[key]))) {
				out = append(out, x)
				if len(out) == limit {
					break
				}
			}
		}
		return out, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	args := []any{}
	bind := func(x any) string { args = append(args, x); return fmt.Sprintf("$%d", len(args)) }
	var cols []string
	for _, f := range r.Fields {
		if editor || !f.Private {
			cols = append(cols, "t."+q(f.Name))
		}
	}
	pk := "t." + q(r.prefix()+"_id")
	cond := pk + ">" + bind(after)
	if id != 0 {
		cond += " AND " + pk + "=" + bind(id)
	}
	if only != nil {
		cond += " AND " + pk + "=ANY(string_to_array(" + bind(plain(joinSeveral(only))) + ",',')::bigint[])"
	}
	if scope := a.ownerSQL(&r, "t", bind); scope != "" {
		cond += " AND (" + scope + ")"
	}
	if !editor && a.policy == nil && a.opt.ReaderOwner > 0 {
		for _, f := range r.Fields {
			if f.Key == "owner" {
				col := "t." + q(f.Name)
				cond += " AND (" + col + " IS NULL OR " + col + "=" + bind(a.opt.ReaderOwner) + ")"
			}
		}
	}
	query := "SELECT row_to_json(p) FROM (SELECT " + strings.Join(cols, ",") + " FROM " + a.db.schema + q(r.Table) + " t WHERE " + cond + " ORDER BY " + pk
	if limit > 0 {
		query += " LIMIT " + bind(limit)
	}
	from, ctx := a.latest(ctx)
	run := from.QueryContext
	if a.readTx != nil {
		run = a.readTx.QueryContext
	}
	rows, e := run(ctx, query+") p", args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Row{}
	for rows.Next() {
		var b []byte
		var x Row
		if e = rows.Scan(&b); e != nil {
			return nil, e
		}
		if e = json.Unmarshal(b, &x); e != nil {
			return nil, e
		}
		if e = a.protectRow(r, x, false); e != nil {
			return nil, e
		}
		out = append(out, a.projection(r, x, editor, false))
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	if id != 0 {
		if len(out) == 0 {
			return nil, missing
		}
		for _, route := range a.linesOf(r.Route) {
			if out[0][route], e = a.linePage(ctx, *a.resource(route), id, editor); e != nil {
				return nil, e
			}
		}
		return out[0], nil
	}
	return out, nil
}
func (a *Engine) collectionHTTP(w http.ResponseWriter, req *http.Request, res Resource, id int, editor bool) {
	query := req.URL.Query()
	after, limit := 0, 0
	if a.readTx != nil && id == 0 {
		limit = 100
	}
	var err error
	if query.Has("after") {
		after, err = strconv.Atoi(query.Get("after"))
		if err != nil || after < 0 {
			http.Error(w, "invalid cursor", 400)
			return
		}
		limit = 100
	}
	if query.Has("limit") {
		limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil || limit < 1 || limit > 500 {
			http.Error(w, "limit must be 1–500", 400)
			return
		}
	}
	if id != 0 && limit != 0 {
		http.Error(w, "pagination requires a collection", 400)
		return
	}
	if id != 0 && query.Has("where") {
		http.Error(w, "where narrows a list, not one record", 400)
		return
	}
	v, e := a.recordPage(res, id, editor, after, limit, query["where"]...)
	if list, ok := v.([]Row); ok && limit > 0 && len(list) == limit {
		w.Header().Set("X-Next-After", fmt.Sprint(list[len(list)-1][res.prefix()+"_id"]))
	}
	result(w, v, e)
}

// idsWhere finds the records of a page of /api/LIST?where=..., with the same
// conditions as the list on the screen.
func (a *Engine) idsWhere(r Resource, editor bool, after, limit int, where []string) ([]int, error) {
	// A service that only reads has no records at hand to compare with.
	if a.readTx != nil || !editor && a.policy == nil {
		return nil, fmt.Errorf("%w: this service cannot narrow a list", errFilter)
	}
	own := a.resource(r.Route)
	if own == nil {
		return nil, missing
	}
	v := &view{a: a, path: "/" + r.Route, args: map[string][]string{"where": where}, cache: map[string][]Row{}}
	filters, e := v.filters(own)
	if e != nil {
		return nil, e
	}
	key, ids := own.prefix()+"_id", []int{}
	if l := v.lazily(own.Route); l != nil {
		if l = l.filter(key, "gt", float64(after)); l != nil {
			l = v.pick(l, own, filters)
		}
		if l != nil {
			l = l.with()
			l.order = nil
			for _, x := range l.some(limit, 0) {
				ids = append(ids, num(x[key]))
			}
			return ids, nil
		}
	}
	rows, e := v.selected(own)
	if e != nil {
		return nil, e
	}
	for _, x := range rows {
		if num(x[key]) > after {
			ids = append(ids, num(x[key]))
		}
	}
	slices.Sort(ids)
	if limit > 0 {
		ids = ids[:min(limit, len(ids))]
	}
	return ids, nil
}

// linePage reads the lines of one document in the same scope as the document.
func (a *Engine) linePage(ctx context.Context, r Resource, parent int, editor bool) ([]Row, error) {
	l := a.config.Lines[r.Route]
	args := []any{parent}
	bind := func(x any) string { args = append(args, x); return fmt.Sprintf("$%d", len(args)) }
	cols := []string{}
	for _, f := range r.Fields {
		if editor || !f.Private {
			cols = append(cols, "t."+q(f.Name))
		}
	}
	cond := "t." + q(l.Link) + "=$1"
	if scope := a.ownerSQL(&r, "t", bind); scope != "" {
		cond += " AND (" + scope + ")"
	}
	order := "t." + q(r.prefix()+"_id")
	if l.Position != "" {
		order = "t." + q(l.Position) + "," + order
	}
	from, ctx := a.latest(ctx)
	run := from.QueryContext
	if a.readTx != nil {
		run = a.readTx.QueryContext
	}
	rows, e := run(ctx, "SELECT row_to_json(p) FROM (SELECT "+strings.Join(cols, ",")+" FROM "+a.db.schema+q(r.Table)+" t WHERE "+cond+" ORDER BY "+order+") p", args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Row{}
	for rows.Next() {
		var b []byte
		var x Row
		if e = rows.Scan(&b); e != nil {
			return nil, e
		}
		if e = json.Unmarshal(b, &x); e != nil {
			return nil, e
		}
		if e = a.protectRow(r, x, false); e != nil {
			return nil, e
		}
		out = append(out, a.projection(r, x, editor, false))
	}
	return out, rows.Err()
}
