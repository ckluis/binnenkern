package binnenkern

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"maps"
	"slices"
	"strings"
	"time"
)

type database struct {
	*sql.DB
	schema string
}

func q(v string) string { return `"` + strings.ReplaceAll(v, `"`, `""`) + `"` }

// openPostgres asks PostgreSQL to plan each query for its values. A plan for
// any value takes a rare state for a common one, and walks through millions of
// records to find the few that are in it. It does not compile queries either:
// the rules on who may see what make them long, and compiling one can take
// seconds where running it takes less than a millisecond.
func openPostgres(url string, first ...string) (*sql.DB, error) {
	return openWatched(url, "", first...)
}
func openWatched(url, tenant string, first ...string) (*sql.DB, error) {
	c, e := pgx.ParseConfig(url)
	if e != nil {
		return nil, e
	}
	if tenant != "" {
		c.Tracer = refusals(tenant)
	}
	return stdlib.OpenDB(*c, stdlib.OptionAfterConnect(func(ctx context.Context, conn *pgx.Conn) error {
		_, e := conn.Exec(ctx, "SELECT set_config('plan_cache_mode','force_custom_plan',false),set_config('jit','off',false)")
		if e == nil {
			// A server that disappears without a word gives back what it holds soon.
			// Not every database knows these, and it works without them.
			_, no := conn.Exec(ctx, "SET tcp_keepalives_idle=30; SET tcp_keepalives_interval=10; SET tcp_keepalives_count=3", pgx.QueryExecModeSimpleProtocol)
			if refusal := (&pgconn.PgError{}); !errors.As(no, &refusal) {
				e = no
			}
		}
		for i := 0; i < len(first) && e == nil; i++ {
			_, e = conn.Exec(ctx, first[i], pgx.QueryExecModeSimpleProtocol)
		}
		return e
	})), nil
}

func (a *Engine) connect(s *State) error {
	db, e := openWatched(a.opt.DatabaseURL, a.opt.Tenant)
	if e != nil {
		return e
	}
	a.db = &database{db, q("bk_"+a.storeName()) + "."}
	db.SetMaxOpenConns(4)
	// Installing or loading a large workspace takes longer than a request may.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	conn, e := db.Conn(ctx)
	if e != nil {
		db.Close()
		return e
	}
	defer conn.Close()
	ns := a.db.schema
	if !a.opt.InitDatabase && !a.opt.CheckOnly {
		// Every save passes this gate first. Whoever holds it can build the
		// indexes and totals of long lists from records that stay as they are.
		if _, e = conn.ExecContext(ctx, "SELECT pg_advisory_lock(hashtext($1))", ns); e != nil {
			db.Close()
			return e
		}
		defer conn.ExecContext(context.Background(), "SELECT pg_advisory_unlock(hashtext($1))", ns)
	}
	tx, e := conn.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if e != nil {
		db.Close()
		return e
	}
	defer tx.Rollback()
	if a.opt.InitDatabase {
		s.ready()
		a.refreshLinks(s, true)
		if e = a.validate(*s); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, "CREATE SCHEMA "+strings.TrimSuffix(ns, ".")); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, "CREATE TABLE "+ns+"registry (id int primary key, revision bigint not null, meta jsonb not null, definition jsonb not null)"); e != nil {
			return e
		}
		if e = a.preparePrivacy(ctx, tx); e != nil {
			return e
		}
		a.clean(s)
		for _, r := range a.model {
			r = a.physical(r)
			fields := []string{}
			for _, f := range r.Fields {
				t := map[string]string{"string": "text", "integer": "bigint", "number": "numeric", "date": "date", "boolean": "boolean"}[f.Type]
				if f.Limit > 0 && !(f.protected() && len(a.opt.PrivacyKey) > 0) {
					t = fmt.Sprintf("varchar(%d)", f.Limit)
				}
				if !f.Optional {
					t += " NOT NULL"
				}
				if f.Unique {
					t += " UNIQUE"
				}
				if f.Key == "id" {
					t += " PRIMARY KEY"
				}
				fields = append(fields, q(f.Name)+" "+t)
			}
			if _, e = tx.ExecContext(ctx, "CREATE TABLE "+ns+q(r.Table)+" ("+strings.Join(fields, ",")+")"); e != nil {
				return e
			}
		}
		for _, r := range a.model {
			for _, f := range a.physical(r).Fields {
				if f.Ref != "" {
					t := a.resource(f.Ref)
					if _, e = tx.ExecContext(ctx, "ALTER TABLE "+ns+q(r.Table)+" ADD FOREIGN KEY ("+q(f.Name)+") REFERENCES "+ns+q(t.Table)+" DEFERRABLE INITIALLY DEFERRED"); e != nil {
						return e
					}
				}
			}
		}
		if e = a.persistSQL(directly(ctx, tx), *s, true); e != nil {
			return e
		}
	} else {
		var meta, definition []byte
		var revision int
		if e = tx.QueryRowContext(ctx, "SELECT revision,meta,definition FROM "+ns+"registry WHERE id=1").Scan(&revision, &meta, &definition); e != nil {
			return e
		}
		if a.version == 0 {
			if e = json.Unmarshal(definition, &a.model); e != nil {
				return e
			}
		}
		if e = a.checkModel(); e != nil {
			return e
		}
		if e = a.preparePrivacy(ctx, tx); e != nil {
			return e
		}
		*s = State{}
		if e = json.Unmarshal(meta, s); e != nil {
			return e
		}
		var separate bool
		if e = tx.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", ns+"history").Scan(&separate); e != nil {
			return e
		}
		if separate {
			s.Revision = revision
			if e = a.remote(ctx, tx, s); e != nil {
				return e
			}
			if e = a.loadHistory(ctx, tx, s, 0); e != nil {
				return e
			}
		}
		s.Rows = map[string][]Row{}
		// Stream one row per scan. Avoid retaining both a JSON table and a second decoded copy.
		count := 0
		distant := map[string]*far{}
		for _, r := range a.model {
			if many, err := a.many(ctx, tx, r); err != nil {
				return err
			} else if many {
				if distant[r.Route], err = a.setFar(ctx, tx, r); err != nil {
					return err
				}
				continue
			}
			rows, err := tx.QueryContext(ctx, "SELECT row_to_json(t) FROM "+ns+q(r.Table)+" t ORDER BY "+q(r.prefix()+"_id"))
			if err != nil {
				return err
			}
			for rows.Next() {
				count++
				if limit := a.opt.MaxResidentRows; limit != 0 && count > limit && !a.opt.CheckOnly {
					rows.Close()
					return fmt.Errorf("resident row budget %d exceeded", limit)
				}
				x, err := a.scanRecord(rows, r)
				if err != nil {
					rows.Close()
					return err
				}
				s.Rows[r.Route] = append(s.Rows[r.Route], x)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
		}
		if e = a.keepDaily(ctx, tx, distant); e != nil {
			return e
		}
		if len(distant) > 0 || s.past > 0 {
			s.index = &index{far: distant}
			a.offsite.Store(true)
			db.SetMaxOpenConns(12)
			// Opening a connection takes longer than most questions, so busy ones
			// stay open for the next.
			db.SetMaxIdleConns(12)
			db.SetConnMaxIdleTime(time.Minute)
		}
	}
	if e = a.verifyColumns(ctx, tx); e != nil {
		return e
	}
	s.ready()
	if a.opt.InitDatabase || a.opt.Adopt && a.version == 0 {
		if e = a.validate(*s); e != nil {
			return e
		}
		if e = a.installCatalog(ctx, tx, *s); e != nil {
			return e
		}
	}
	if e = a.guardVersion(ctx, tx); e != nil {
		return e
	}
	// Two engines can open at the same moment, such as a maintenance pass and
	// the first visitor. The second waits here, before it touches these tables.
	if _, e = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", a.db.schema); e != nil {
		return e
	}
	if e = a.observeDDL(ctx, tx); e != nil {
		return e
	}
	if e = a.evaluationDDL(ctx, tx); e != nil {
		return e
	}
	if e = a.operatorDDL(ctx, tx); e != nil {
		return e
	}
	if e = a.productDDL(ctx, tx); e != nil {
		return e
	}
	if e = a.migrateRuntime(ctx, tx, s); e != nil {
		return e
	}
	return tx.Commit()
}
func (a *Engine) persistSQL(w *writes, s State, init bool) error {
	ns := a.db.schema
	b := s.brief()
	if init {
		cfg, _ := json.Marshal(a.model)
		if e := w.add("INSERT INTO "+ns+"registry VALUES(1,$1,$2,$3)", s.Revision, b, cfg); e != nil {
			return e
		}
	} else {
		if e := w.only("UPDATE "+ns+"registry SET revision=$1,meta=$2 WHERE id=1 AND revision=$3", s.Revision, b, s.Revision-1); e != nil {
			return e
		}
		events := s.Events[min(len(a.state.Events), len(s.Events)):]
		if e := w.add("INSERT INTO "+ns+"commits(revision,model,principal,origin,events) VALUES($1,$2,$3,$4,$5)", s.Revision, a.version, a.principal, a.origin, encode(plainEvents(events))); e != nil {
			return e
		}
		if a.commandKey != "" {
			if err := w.add("INSERT INTO "+ns+"receipts VALUES($1,$2,$3)", a.commandKey, a.commandHash, s.Revision); err != nil {
				return conflict
			}
		}
	}
	if !init {
		if e := a.saveHistory(w, s, a.state); e != nil {
			return e
		}
	}
	if s.delta != nil {
		return a.persistDelta(w, s)
	}
	for _, r := range a.model {
		r = a.physical(r)
		name := ns + q(r.Table)
		if a.aside.used() && a.aside.count[r.Route] > 0 {
			if e := a.storeParts(w, s.Revision, r); e != nil {
				return e
			}
			continue
		}
		rows := s.Rows[r.Route]
		if s.touched != nil {
			rows = nil
			for _, id := range slices.Sorted(maps.Keys(s.touched[r.Route])) {
				if x := s.find(r.Route, id); x != nil {
					rows = append(rows, x)
				} else if s.before(r.Route, id) != nil {
					if e := a.removeLine(w, s, r, id); e != nil {
						return e
					}
				}
			}
		}
		if init {
			for part := range slices.Chunk(rows, 1000) {
				list := make([]Row, len(part))
				for i, x := range part {
					list[i] = r.project(x, true)
					if e := a.protectRow(r, list[i], true); e != nil {
						return e
					}
				}
				if e := w.add("INSERT INTO "+name+" SELECT * FROM jsonb_populate_recordset(NULL::"+name+",$1)", encode(list)); e != nil {
					return e
				}
			}
			continue
		}
		earlier := func(x Row) Row {
			if s.index != nil {
				return s.before(r.Route, num(x["id"]))
			}
			return a.state.find(r.Route, num(x["id"]))
		}
		for _, x := range letsGo(r, rows, earlier) {
			old := earlier(x)
			if old != nil && old["version"] == x["version"] {
				continue
			}
			data := r.project(x, true)
			if e := a.protectRow(r, data, true); e != nil {
				return e
			}
			raw := encode(data)
			if e := w.add("INSERT INTO "+ns+"record_changes VALUES($1,$2,$3,$4)", s.Revision, r.Route, num(x["id"]), encode(historyRow(r, x))); e != nil {
				return e
			}
			var update []string
			for _, f := range r.Fields {
				if f.Key != "id" {
					update = append(update, q(f.Name)+"=excluded."+q(f.Name))
				}
			}
			query := "INSERT INTO " + name + " SELECT * FROM jsonb_populate_record(NULL::" + name + ",$1) ON CONFLICT (" + q(r.prefix()+"_id") + ") DO UPDATE SET " + strings.Join(update, ",")
			if e := w.add(query, raw); e != nil {
				return e
			}
		}
	}
	return nil
}

// letsGo puts a record that gives up a unique value before the one that gets
// it, such as the website of a customer after a merge was taken back.
func letsGo(r Resource, rows []Row, earlier func(Row) Row) []Row {
	var keys []string
	for _, f := range r.Fields {
		if f.Unique && f.Key != "id" {
			keys = append(keys, f.Key)
		}
	}
	if len(keys) == 0 || len(rows) < 2 {
		return rows
	}
	first, rest := make([]Row, 0, len(rows)), []Row{}
	for _, x := range rows {
		old := earlier(x)
		if old != nil && slices.ContainsFunc(keys, func(k string) bool { return present(old[k]) && !present(x[k]) }) {
			first = append(first, x)
		} else {
			rest = append(rest, x)
		}
	}
	return append(first, rest...)
}

// removable tells whether records of a list can disappear. All others stay for
// good.
func (a *Engine) removable(route string) bool {
	d := a.config.Discussions
	mention := d != nil && (d.Mentions.Resource == route || d.Reactions != nil && d.Reactions.Resource == route)
	mention = mention || slices.Contains(a.config.Writing.resources(), route) || slices.Contains(a.config.Canvas.resources(), route)
	mention = mention || a.config.Assistant != nil && (a.config.Assistant.Chats.Resource == route || a.config.Assistant.Turns.Resource == route)
	// A day of a series that is back at its usual time needs no record.
	mention = mention || a.config.Calendar != nil && (a.config.Calendar.Changes.Resource == route || slices.Contains(a.config.Calendar.Outside.resources(), route))
	// Who was skipped by a mailing gets another turn when it starts again.
	mention = mention || a.config.Mail != nil && a.config.Mail.Mailings != nil && a.config.Mail.Mailings.Sent.Resource == route
	_, due := a.config.Instalments[route]
	_, planned := a.config.Spreads[route]
	_, charged := a.config.Billings[route]
	planned = planned || charged
	c := a.config.Automations
	rule := c != nil && (c.Rules.Resource == route || c.Runs.Resource == route || c.Services != nil && (c.Services.Resource == route || c.Calls.Resource == route))
	rule = rule || a.config.SaveRules != nil && a.config.SaveRules.Resource == route
	_, merges := a.config.Merges[route]
	// Somebody who followed both records follows one afterwards.
	merges = merges || d != nil && d.Follows.Resource == route && len(a.config.Merges) > 0
	for _, m := range a.config.Merges {
		merges = merges || m.Along[route] != nil
	}
	if c := a.config.Calls; c != nil && c.Recordings != nil && c.Recordings.Resource == route {
		return true // A recording goes when its time is over, or when somebody deletes it.
	}
	// Where an email is elsewhere no longer matters once nobody looks there.
	return route == a.copiesRoute() || a.extraHours(route) || merges || due || planned || mention || rule || a.isLine(route) || a.config.Imports[route].Batch != "" || a.config.Weeks[route].Day != "" || slices.Contains(a.relationLists(), route)
}

// removeLine deletes a line the document dropped, a record of an import that
// is taken back, an emptied cell of a week, a planned part, extra hours of a week that came back, a changed day of a series, a recording of a call, the text of a forgotten person, an automation, a rule for saving, a record that became another one, or a mention that a message no
// longer has. Its last image is already in the journal, so the entry written here only marks the removal.
func (a *Engine) mayRemove(r Resource) error {
	if !a.removable(r.Route) {
		return fmt.Errorf("%s records cannot be removed", r.Route)
	}
	return nil
}
func (a *Engine) removeLine(w *writes, s State, r Resource, id int) error {
	if e := a.mayRemove(r); e != nil {
		return e
	}
	ns, pk := a.db.schema, r.prefix()+"_id"
	if e := w.add("DELETE FROM "+ns+q(r.Table)+" WHERE "+q(pk)+"=$1", id); e != nil {
		return e
	}
	return w.add("INSERT INTO "+ns+"record_changes VALUES($1,$2,$3,$4)", s.Revision, r.Route, id, encode(Row{pk: id, "removed": true}))
}
func (a *Engine) storeSQL(s State) error {
	if m := a.activeObservation; m != nil {
		m.mark("rules")
		defer m.mark("postgres")
	}
	a.lastMode = "workspace"
	if s.delta != nil {
		a.lastMode = "row"
	}
	if b := a.bundle; b != nil {
		return b.store(s)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = a.guardVersion(ctx, tx); e != nil {
		return e
	}
	if e = a.verifyKey(ctx, tx); e != nil {
		return e
	}
	if e = a.storeIn(directly(ctx, tx), s); e != nil {
		return e
	}
	return tx.Commit()
}

// storeIn writes everything that belongs to one save.
func (a *Engine) storeIn(w *writes, s State) error {
	if s.pendingCleanup != nil {
		tx, e := w.now()
		if e == nil {
			e = a.recordCleanup(w.ctx, tx, s)
		}
		if e == nil && s.pendingCleanup.schedule == nil {
			e = a.cleanupSQL(w.ctx, tx, s.pendingCleanup)
		}
		if e != nil {
			return e
		}
	}
	if a.machine != nil && s.receipt == nil {
		return forbidden
	}
	if s.receipt != nil {
		if e := a.recordOutcome(w, s); e != nil {
			return e
		}
	}
	if e := a.productEffects(w, s); e != nil {
		return e
	}
	return a.persistSQL(w, s, false)
}

// Verify that the persisted semantic model still covers the physical columns.
func (a *Engine) verifyColumns(ctx context.Context, tx *sql.Tx) error {
	schema := "bk_" + a.storeName()
	refs, err := tx.QueryContext(ctx, `SELECT src.relname, col.attname, tn.nspname, dst.relname, target.attname
FROM pg_constraint c JOIN pg_class src ON src.oid=c.conrelid
JOIN pg_namespace sn ON sn.oid=src.relnamespace
JOIN pg_class dst ON dst.oid=c.confrelid JOIN pg_namespace tn ON tn.oid=dst.relnamespace
JOIN pg_attribute col ON col.attrelid=src.oid AND col.attnum=c.conkey[1]
JOIN pg_attribute target ON target.attrelid=dst.oid AND target.attnum=c.confkey[1]
WHERE sn.nspname=$1 AND c.contype='f' AND cardinality(c.conkey)=1 AND c.convalidated`, schema)
	if err != nil {
		return err
	}
	type link struct{ table, column, namespace, target, id string }
	links := map[link]bool{}
	for refs.Next() {
		var l link
		if err = refs.Scan(&l.table, &l.column, &l.namespace, &l.target, &l.id); err != nil {
			refs.Close()
			return err
		}
		links[l] = true
	}
	refs.Close()
	if err = refs.Err(); err != nil {
		return err
	}
	for _, r := range a.model {
		r = a.physical(r)
		for _, f := range r.Fields {
			if f.Ref != "" {
				t := a.resource(f.Ref)
				if !links[link{r.Table, f.Name, schema, t.Table, t.prefix() + "_id"}] {
					return fmt.Errorf("missing foreign key for %s.%s to %s", r.Table, f.Name, t.Table)
				}
			}
		}
		rows, e := tx.QueryContext(ctx, `SELECT column_name, data_type, is_nullable, coalesce(character_maximum_length,0)
 FROM information_schema.columns WHERE table_schema=$1 AND table_name=$2`, schema, r.Table)
		if e != nil {
			return e
		}
		count := 0
		for rows.Next() {
			var name, typ, nullable string
			var limit int
			if e = rows.Scan(&name, &typ, &nullable, &limit); e != nil {
				rows.Close()
				return e
			}
			f := r.field(name)
			actual := map[string]string{"bigint": "integer", "date": "date", "numeric": "number", "text": "string", "character varying": "string", "boolean": "boolean"}[typ]
			if f == nil || f.Type != actual || f.Limit != limit && !(f.protected() && len(a.opt.PrivacyKey) > 0 && typ == "text") || f.Optional != (nullable == "YES") {
				rows.Close()
				return fmt.Errorf("registry mismatch for %s.%s", r.Table, name)
			}
			count++
		}
		rows.Close()
		if e = rows.Err(); e != nil {
			return e
		}
		if count != len(r.Fields) {
			return fmt.Errorf("registry coverage mismatch for %s: %d physical and %d declared", r.Table, count, len(r.Fields))
		}
	}
	return nil
}

func (a *Engine) scanRecord(rows *sql.Rows, r Resource) (Row, error) {
	var raw []byte
	if err := rows.Scan(&raw); err != nil {
		return nil, err
	}
	return a.decodeRow(r, raw)
}

// decodeRow turns the columns of a table into a record.
func (a *Engine) decodeRow(r Resource, raw []byte) (Row, error) {
	var values Row
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, err
	}
	r = a.physical(r)
	if err := a.protectRow(r, values, false); err != nil {
		return nil, err
	}
	x := make(Row, len(r.Fields))
	for _, f := range r.Fields {
		if v := values[f.Name]; v != nil {
			x[f.Key] = v
		}
	}
	return x, nil
}
