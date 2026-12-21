package binnenkern

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Each deployed application schema is bound to one tenant at initialization.
// A migration establishes the earliest observable revision, without inventing prior history.
func (a *Engine) migrateRuntime(ctx context.Context, tx *sql.Tx, s State) error {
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
		if tenant != a.opt.Tenant || version != 1 && version != 2 {
			return fmt.Errorf("tenant or runtime schema version mismatch")
		}
		if version == 1 {
			_, err := tx.ExecContext(ctx, "UPDATE "+ns+"runtime_version SET version=2")
			return err
		}
		return nil
	}
	if a.opt.Tenant != "" && !a.opt.InitDatabase {
		return fmt.Errorf("tenant requires a new dedicated database")
	}
	ddl := strings.ReplaceAll(`
 CREATE TABLE @runtime_version(singleton boolean primary key default true check(singleton),tenant text NOT NULL,version integer NOT NULL);
 CREATE TABLE @commits(revision bigint PRIMARY KEY, recorded timestamptz NOT NULL DEFAULT clock_timestamp(), model bigint NOT NULL, principal text NOT NULL, origin text NOT NULL, events jsonb NOT NULL);
 CREATE TABLE @record_changes(revision bigint REFERENCES @commits,resource text,record_id bigint,body jsonb NOT NULL,PRIMARY KEY(revision,resource,record_id));
 CREATE INDEX record_timeline ON @record_changes(resource,record_id,revision DESC);
 CREATE TABLE @receipts(token text PRIMARY KEY,digest text NOT NULL,revision bigint NOT NULL REFERENCES @commits);
 CREATE TABLE @consumer_offsets(consumer text PRIMARY KEY,revision bigint NOT NULL REFERENCES @commits);
 `, "@", ns)
	if _, e := tx.ExecContext(ctx, ddl); e != nil {
		return e
	}
	if _, e := tx.ExecContext(ctx, "INSERT INTO "+ns+"runtime_version(tenant,version) VALUES($1,2)", a.opt.Tenant); e != nil {
		return e
	}
	if _, e := tx.ExecContext(ctx, "INSERT INTO "+ns+"commits(revision,model,principal,origin,events) VALUES($1,$2,'system','baseline','[]')", s.Revision, a.version); e != nil {
		return e
	}
	for _, r := range a.model {
		for _, x := range s.Rows[r.Route] {
			if _, e := tx.ExecContext(ctx, "INSERT INTO "+ns+"record_changes VALUES($1,$2,$3,$4)", s.Revision, r.Route, num(x["id"]), encode(historyRow(r, x))); e != nil {
				return e
			}
		}
	}
	return nil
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
	if n != rev-a.state.Revision || rev != next.Revision {
		return fmt.Errorf("incomplete commit history")
	}
	// Copy row slices once. Unaffected rows remain immutable during replay.
	next.Rows = make(map[string][]Row, len(a.model))
	indexes := map[string]map[int]int{}
	for _, r := range a.model {
		next.Rows[r.Route] = append([]Row(nil), a.state.Rows[r.Route]...)
		indexes[r.Route] = map[int]int{}
		for i, x := range next.Rows[r.Route] {
			indexes[r.Route][num(x["id"])] = i
		}
	}
	// Journal bodies omit sensitive fields. Fetch current images at the same snapshot.
	for _, r := range a.model {
		route := r.Route
		pk := q(r.prefix() + "_id")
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
			id := num(x["id"])
			if i, ok := indexes[route][id]; ok {
				next.Rows[route][i] = x
			} else {
				next.Rows[route] = append(next.Rows[route], x)
			}
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
	}
	// Only lines are ever removed. Drop those a journal entry names but the
	// table no longer holds.
	for route := range a.config.Lines {
		r := a.resource(route)
		pk := q(r.prefix() + "_id")
		rows, err := tx.QueryContext(ctx, "SELECT DISTINCT record_id FROM "+ns+"record_changes d WHERE revision>$1 AND resource=$2 AND NOT EXISTS(SELECT FROM "+ns+q(r.Table)+" WHERE "+pk+"=d.record_id)", a.state.Revision, route)
		if err != nil {
			return err
		}
		gone := map[int]bool{}
		for rows.Next() {
			var id int
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			gone[id] = true
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
		next.Rows[route] = slices.DeleteFunc(next.Rows[route], func(x Row) bool { return gone[num(x["id"])] })
	}
	// Never mutate shared rows from the preceding snapshot.
	for _, r := range a.model {
		for _, f := range r.Fields {
			if f.Privacy != nil && f.Privacy.Class == "text" {
				for i, x := range next.Rows[r.Route] {
					next.Rows[r.Route][i] = maps.Clone(x)
				}
				break
			}
		}
	}
	a.clean(&next)
	if err = a.validate(next); err != nil {
		return err
	}
	a.positions = nil
	a.state = next
	return nil
}

// Hold a bounded transaction-scoped mutex across read/decide/write. The
// registry CAS and catalog guard remain authoritative if the connection dies.
func (a *Engine) beginDecision() (func(), error) {
	return a.commandDecision(context.Background())
}
func (a *Engine) commandDecision(parent context.Context) (func(), error) {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	if !a.mu.TryLock() {
		tick := time.NewTicker(2 * time.Millisecond)
		defer tick.Stop()
		for !a.mu.TryLock() {
			select {
			case <-ctx.Done():
				cancel()
				return nil, ctx.Err()
			case <-tick.C:
			}
		}
	}
	if ctx.Err() != nil {
		a.mu.Unlock()
		cancel()
		return nil, ctx.Err()
	}
	release := func() {
		a.commandKey = ""
		a.commandHash = ""
		a.origin = ""
		a.principal = ""
		a.mu.Unlock()
		cancel()
	}
	if a.db == nil {
		return release, nil
	}
	gate, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		cancel()
		release()
		return nil, e
	}
	done := func() { gate.Rollback(); cancel(); release() }
	if _, e = gate.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", a.db.schema); e == nil {
		e = a.refreshCatalog(ctx)
	}
	if e == nil {
		e = a.syncRecords(ctx)
	}
	if e != nil {
		done()
		return nil, e
	}
	return done, nil
}

func (a *Engine) recordPage(r Resource, id int, editor bool, after, limit int) (any, error) {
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
			if num(x[r.prefix()+"_id"]) > after {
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
	run := a.db.QueryContext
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
	v, e := a.recordPage(res, id, editor, after, limit)
	if list, ok := v.([]Row); ok && limit > 0 && len(list) == limit {
		w.Header().Set("X-Next-After", fmt.Sprint(list[len(list)-1][res.prefix()+"_id"]))
	}
	result(w, v, e)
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
	run := a.db.QueryContext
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
