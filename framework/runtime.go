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
	// One question tells whether anything happened, and which records of which
	// lists changed. Every question costs a round trip while others wait.
	var key string
	var rev, n int
	var meta, names []byte
	if err = tx.QueryRowContext(ctx, `SELECT revision,CASE WHEN revision<>$1 THEN meta END,(SELECT fingerprint FROM `+ns+`privacy_settings WHERE singleton),
CASE WHEN revision<>$1 THEN (SELECT count(*) FROM `+ns+`commits c WHERE c.revision>$1 AND c.revision<=g.revision) ELSE 0 END,
CASE WHEN revision<>$1 THEN (SELECT coalesce(jsonb_object_agg(resource,ids),'{}') FROM (SELECT resource,jsonb_agg(DISTINCT record_id) AS ids FROM `+ns+`record_changes d WHERE d.revision>$1 AND d.revision<=g.revision GROUP BY resource) c) END
FROM `+ns+`registry g WHERE id=1`, a.state.Revision).Scan(&rev, &meta, &key, &n, &names); err != nil {
		return err
	}
	if err = a.useKey(key); err != nil {
		return err
	}
	if rev == a.state.Revision {
		return nil
	}
	var next State
	if err = json.Unmarshal(meta, &next); err != nil {
		return err
	}
	changed := map[string][]int{}
	if err = json.Unmarshal(names, &changed); err != nil {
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
	// Journal bodies omit sensitive fields. Fetch current images at the same
	// snapshot. A record that the journal names but the table no longer holds
	// was removed.
	var parts []string
	var args []any
	var lists []Resource
	var more []*followed
	distant := map[string]*followed{}
	next.heard = &revised{}
	for _, r := range a.model {
		ids := changed[r.Route]
		if len(ids) == 0 {
			continue
		}
		if h := next.far(r.Route); h != nil {
			l := h.follows(r, ids)
			if l == nil {
				if err = a.overtake(ctx, tx, h, r, ids); err != nil {
					return err
				}
				next.heard.lists = append(next.heard.lists, r.Route)
				continue
			}
			distant[r.Route] = l
			more = append(more, l)
		}
		slices.Sort(ids)
		args = append(args, joined(ids))
		parts = append(parts, fmt.Sprintf("SELECT %d,to_jsonb(t) FROM %s t WHERE %s=ANY(string_to_array($%d,',')::bigint[])", len(lists), ns+q(r.Table), q(r.prefix()+"_id"), len(args)))
		lists = append(lists, r)
	}
	if len(parts) > 0 {
		there := map[subject]bool{}
		rows, err := tx.QueryContext(ctx, strings.Join(parts, " UNION ALL "), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var i int
			var raw []byte
			if err = rows.Scan(&i, &raw); err != nil {
				return err
			}
			x, err := a.decodeRow(lists[i], raw)
			if err != nil {
				return err
			}
			if l := distant[lists[i].Route]; l != nil {
				l.spots[num(x["id"])] = spot{l.spots[num(x["id"])].before, x}
				continue
			}
			next.put(lists[i].Route, x)
			there[subject{lists[i].Route, num(x["id"])}] = true
		}
		if err = rows.Err(); err != nil {
			return err
		}
		rows.Close()
		for _, l := range more {
			for id, x := range l.spots {
				next.heard.records = append(next.heard.records, renewed{l.r.Route, id, x.before, x.after})
			}
		}
		a.comeAfter(more)
		for _, r := range lists {
			for _, id := range changed[r.Route] {
				if distant[r.Route] != nil {
					break
				}
				if !there[subject{r.Route, id}] && a.removable(r.Route) {
					next.remove(r.Route, id)
				}
			}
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
	finish, _, e := a.takeTurn(parent, nil, nil)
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
