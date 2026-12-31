package binnenkern

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed kern.sql
var kernDDL string

type Snapshot struct {
	Config Config     `json:"config"`
	Model  []Resource `json:"entities"`
}
type definition struct {
	Kind, Owner, Name string
	Value             any
}
type object = map[string]any

func encode(x any) []byte {
	b, e := json.Marshal(x)
	if e != nil {
		panic(e)
	}
	return b
}
func strictJSON(data []byte, x any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(x); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return fmt.Errorf("unexpected trailing content")
	}
	return nil
}
func (a *Engine) snapshotModel() Snapshot { return Snapshot{a.config, a.model} }
func (s Snapshot) digest() string         { return fmt.Sprintf("%x", sha256.Sum256(encode(s))) }

// Split named definitions from nested members. Only a member's expression
// or settings are JSON. Empty parents preserve arrays, maps and nil values.
func splitConfig(c Config) []definition {
	var top object
	json.Unmarshal(encode(c), &top)
	var out []definition
	add := func(kind, owner, name string, x any) { out = append(out, definition{kind, owner, name, x}) }
	for k, v := range top {
		switch items := v.(type) {
		case object:
			if k == "Workflow" || k == "Rollup" {
				continue
			}
			for name, item := range items {
				if k == "Translations" || k == "Views" || k == "DefaultSort" {
					if members, ok := item.(object); ok {
						for sub, x := range members {
							add(k, name, sub, x)
						}
						items[name] = object{}
					}
					continue
				}
				if parent, ok := item.(object); ok {
					if k == "Evaluations" {
						if members, ok := parent["Criteria"].(object); ok {
							for sub, x := range members {
								add("Criteria", name, sub, x)
							}
							parent["Criteria"] = object{}
						}
					}
					if k == "Reports" {
						for _, kind := range []string{"Metrics", "Collections"} {
							if members, ok := parent[kind].(object); ok {
								for sub, x := range members {
									add(kind, name, sub, x)
								}
								parent[kind] = object{}
							}
						}
					}
					if k == "Workflows" {
						if list, ok := parent["Steps"].([]any); ok {
							for i, x := range list {
								add("Steps", name, strconv.Itoa(i), x)
							}
							parent["Steps"] = make([]any, len(list))
						}
					}
				}
				add(k, "", name, item)
				delete(items, name)
			}
		case []any:
			for i, x := range items {
				add(k, "", strconv.Itoa(i), x)
				items[i] = nil
			}
		}
	}
	add("Settings", "", "", top)
	return out
}
func mergeConfig(defs []definition) (Config, error) {
	var top object
	var c Config
	invalid := errors.New("invalid catalog member")
	for _, d := range defs {
		if d.Kind == "Settings" {
			top, _ = d.Value.(object)
		}
	}
	put := func(parent any, key string, value any) error {
		switch p := parent.(type) {
		case object:
			if p != nil {
				p[key] = value
				return nil
			}
		case []any:
			i, e := strconv.Atoi(key)
			if e == nil && i >= 0 && i < len(p) {
				p[i] = value
				return nil
			}
		}
		return invalid
	}
	for _, d := range defs {
		if d.Kind != "Settings" && d.Owner == "" {
			if err := put(top[d.Kind], d.Name, d.Value); err != nil {
				return c, err
			}
		}
	}
	for _, d := range defs {
		if d.Owner == "" {
			continue
		}
		section := d.Kind
		switch d.Kind {
		case "Criteria":
			section = "Evaluations"
		case "Metrics", "Collections":
			section = "Reports"
		case "Steps":
			section = "Workflows"
		}
		m, _ := top[section].(object)
		parent := m[d.Owner]
		if section != d.Kind {
			p, _ := parent.(object)
			parent = p[d.Kind]
		}
		if err := put(parent, d.Name, d.Value); err != nil {
			return c, err
		}
	}
	return c, strictJSON(encode(top), &c)
}
func storeVersion(ctx context.Context, tx *sql.Tx, key string, base int64, s Snapshot, author, message string, g Graph) (int64, error) {
	var id int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO kern.version_ver(ver_app_fk,ver_parent_fk,ver_author,ver_message,ver_digest)
 VALUES($1,nullif($2,0),$3,$4,$5) RETURNING ver_id`, key, base, author, message, s.digest()).Scan(&id); err != nil {
		return 0, err
	}
	exec := func(query string, values ...any) error { _, err := tx.ExecContext(ctx, query, values...); return err }
	var entities, fields, relationships, definitions, dependencies [][]any
	for i, r := range s.Model {
		entities = append(entities, []any{id, r.Route, r.Table, r.Alias, i})
		for j, f := range r.Fields {
			var rules object
			json.Unmarshal(encode(f), &rules)
			for _, k := range []string{"name", "key", "type", "label", "description", "unit", "optional", "private", "ref"} {
				delete(rules, k)
			}
			fields = append(fields, []any{id, r.Route, f.Name, f.Key, f.Type, f.Label, f.Description, f.Unit, f.Private, f.Optional, j, encode(rules)})
		}
	}
	for _, rel := range g.Relationships {
		relationships = append(relationships, []any{id, rel.Field, rel.Target, rel.Role, rel.Inverse, rel.Many})
	}
	for _, d := range splitConfig(s.Config) {
		definitions = append(definitions, []any{id, d.Kind, d.Owner, d.Name, encode(d.Value)})
	}
	for _, e := range g.Edges {
		dependencies = append(dependencies, []any{id, e.Source, e.Target, e.Reason})
	}
	for _, x := range []struct {
		table string
		rows  [][]any
	}{{"entity_ent", entities}, {"field_fld", fields}, {"relationship_rel", relationships}, {"definition_def", definitions}, {"dependency_dep", dependencies}} {
		if err := insertAll(exec, "kern."+x.table, x.rows); err != nil {
			return 0, err
		}
	}
	check, e := readVersion(ctx, tx, key, id)
	if e != nil {
		return 0, e
	}
	if check.digest() != s.digest() {
		return 0, errors.New("catalog round trip mismatch")
	}
	res, e := tx.ExecContext(ctx, "UPDATE kern.application_app SET app_active=$2,app_generation=app_generation+1 WHERE app_key=$1 AND coalesce(app_active,0)=$3", key, id, base)
	if e != nil {
		return 0, e
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return 0, conflict
	}
	return id, exec("SELECT pg_notify('kern_publish',$1)", key)
}

// insertAll adds many rows with few questions to the database.
func insertAll(exec func(string, ...any) error, table string, rows [][]any) error {
	for part := range slices.Chunk(rows, 500) {
		var query strings.Builder
		query.WriteString("INSERT INTO " + table + " VALUES")
		values := make([]any, 0, len(part)*len(part[0]))
		for i, row := range part {
			for j, v := range row {
				if j == 0 {
					query.WriteByte('(')
				} else {
					query.WriteByte(',')
				}
				values = append(values, v)
				fmt.Fprintf(&query, "$%d", len(values))
			}
			query.WriteByte(')')
			if i < len(part)-1 {
				query.WriteByte(',')
			}
		}
		if e := exec(query.String(), values...); e != nil {
			return e
		}
	}
	return nil
}

func readVersion(ctx context.Context, tx *sql.Tx, key string, id int64) (Snapshot, error) {
	var s Snapshot
	var digest string
	if err := tx.QueryRowContext(ctx, "SELECT ver_digest FROM kern.version_ver WHERE ver_id=$1 AND ver_app_fk=$2", id, key).Scan(&digest); err != nil {
		return s, err
	}
	// The number comes first, because the rest can hold words of a later version.
	var settings []byte
	if err := tx.QueryRowContext(ctx, "SELECT def_value FROM kern.definition_def WHERE def_ver_fk=$1 AND def_kind='Settings'", id).Scan(&settings); err != nil && err != sql.ErrNoRows {
		return s, err
	}
	if err := checkFormat(settings, &s.Config); err != nil {
		return s, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT ent_route,ent_table,ent_alias,fld_name,fld_key,fld_type,fld_label,fld_description,fld_unit,fld_private,fld_optional,coalesce(rel_target,''),fld_rules
 FROM kern.entity_ent JOIN kern.field_fld ON ent_route=fld_entity AND ent_ver_fk=fld_ver_fk
 LEFT JOIN kern.relationship_rel ON rel_field=fld_name AND rel_ver_fk=fld_ver_fk
 WHERE ent_ver_fk=$1 ORDER BY ent_position,fld_position`, id)
	if err != nil {
		return s, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Resource
		var f Field
		var raw []byte
		if err = rows.Scan(&r.Route, &r.Table, &r.Alias, &f.Name, &f.Key, &f.Type, &f.Label, &f.Description, &f.Unit, &f.Private, &f.Optional, &f.Ref, &raw); err != nil {
			return s, err
		}
		if err = strictJSON(raw, &f); err != nil {
			return s, err
		}
		if len(s.Model) == 0 || s.Model[len(s.Model)-1].Route != r.Route {
			s.Model = append(s.Model, r)
		}
		last := &s.Model[len(s.Model)-1]
		last.Fields = append(last.Fields, f)
	}
	if err = rows.Err(); err != nil {
		return s, err
	}
	rows, err = tx.QueryContext(ctx, "SELECT def_kind,def_owner,def_name,def_value FROM kern.definition_def WHERE def_ver_fk=$1", id)
	if err != nil {
		return s, err
	}
	defer rows.Close()
	var defs []definition
	for rows.Next() {
		var d definition
		var data []byte
		if err = rows.Scan(&d.Kind, &d.Owner, &d.Name, &data); err != nil {
			return s, err
		}
		if err = json.Unmarshal(data, &d.Value); err != nil {
			return s, err
		}
		defs = append(defs, d)
	}
	if err = rows.Err(); err != nil {
		return s, err
	}
	s.Config, err = mergeConfig(defs)
	if err != nil {
		return s, err
	}
	for i, r := range s.Model {
		if o, own := s.Config.Listed[r.Route]; own {
			s.Model[i].Own = &o
		}
	}
	if digest != s.digest() {
		return s, fmt.Errorf("catalog version %d integrity mismatch", id)
	}
	return s, nil
}

func appKey(name string) string { return strings.ToLower(strings.ReplaceAll(name, " ", "_")) }
func (a *Engine) bootstrap() (bool, error) {
	if a.opt.DatabaseURL == "" || a.opt.InitDatabase {
		return false, nil
	}
	key := a.opt.CatalogKey
	if key == "" {
		b, err := os.ReadFile(filepath.Join(a.opt.Dir, "catalog.key"))
		if err == nil {
			key = strings.TrimSpace(string(b))
		} else {
			var c Config
			if e := load(filepath.Join(a.opt.Dir, "app.json"), &c); e != nil {
				return false, e
			}
			key = appKey(c.Name)
		}
	}
	key = storeName(key, a.opt.Company)
	db, err := sql.Open("pgx", a.opt.DatabaseURL)
	if err != nil {
		return false, err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var exists bool
	if err = tx.QueryRowContext(ctx, "SELECT to_regclass('kern.application_app') IS NOT NULL").Scan(&exists); err != nil {
		return false, err
	}
	if !exists {
		return false, nil
	}
	err = tx.QueryRowContext(ctx, "SELECT app_active FROM kern.application_app WHERE app_key=$1", key).Scan(&a.version)
	if err == sql.ErrNoRows {
		var c Config
		if e := load(filepath.Join(a.opt.Dir, "app.json"), &c); e != nil {
			return false, e
		}
		if storeName(c.Name, a.opt.Company) != key {
			return false, errors.New("unknown catalog key")
		}
		return false, nil
	}
	if err != nil {
		return false, err
	}
	s, err := readVersion(ctx, tx, key, a.version)
	if err != nil {
		return false, err
	}
	if storeName(s.Config.Name, a.opt.Company) != key {
		return false, errors.New("catalog identity mismatch")
	}
	a.config, a.model = s.Config, s.Model
	return true, nil
}
func (a *Engine) installCatalog(ctx context.Context, tx *sql.Tx, s State) error {
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(22200481)"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, kernDDL); err != nil {
		return err
	}
	key := a.storeName()
	if _, err := tx.ExecContext(ctx, "INSERT INTO kern.application_app(app_key) VALUES($1)", key); err != nil {
		return err
	}
	s.ready()
	a.state = s
	a.actor = Identity{Role: "admin", User: a.config.DefaultUser}
	if err := a.checkDefinitions(); err != nil {
		return err
	}
	tmp := &Engine{config: a.config, model: a.model, state: s, actor: a.actor, opt: a.opt}
	// The checks are about the records of the first company.
	for _, test := range tmp.checks() {
		if a.opt.Company != "" {
			break
		}
		if !test.Pass {
			return fmt.Errorf("bootstrap check failed: %s", test.Name)
		}
	}
	id, err := storeVersion(ctx, tx, key, 0, a.snapshotModel(), "bootstrap", "Initial import", a.graph(true))
	if err == nil {
		a.version = id
	}
	return err
}
func (a *Engine) guardVersion(ctx context.Context, tx *sql.Tx) error {
	if a.version == 0 {
		return nil
	}
	var active int64
	if err := tx.QueryRowContext(ctx, "SELECT app_active FROM kern.application_app WHERE app_key=$1 FOR SHARE", a.storeName()).Scan(&active); err != nil {
		return err
	}
	if active != a.version {
		return conflict
	}
	return nil
}

func (a *Engine) candidate(s Snapshot) (*Engine, error) { return a.plan(s, false) }

// plan checks a new definition against the current records. An extension may
// add tables and columns, and brings the saved records up to date with them.
func (a *Engine) plan(s Snapshot, extend bool) (*Engine, error) {
	if !a.state.long() {
		return a.compare(s, extend, extend)
	}
	// The long lists stay in PostgreSQL, where others save meanwhile.
	for try := 0; ; try++ {
		var b *Engine
		e := steady(func() (e error) {
			b, e = a.compare(s, extend, extend)
			return e
		})
		if e != conflict || try == 5 {
			return b, e
		}
		if e = steady(func() error { return a.syncRecords(context.Background()) }); e != nil && e != conflict {
			return nil, e
		}
	}
}
func (a *Engine) compare(s Snapshot, extend, fill bool) (out *Engine, e error) {
	b := &Engine{config: s.Config, model: s.Model, opt: a.opt, state: a.state, db: a.db, actor: a.actor, version: a.version, unicode: a.unicode}
	if err := b.checkModel(); err != nil {
		return nil, err
	}
	if err := a.compatibility(b); err != nil {
		return nil, err
	}
	if b.config.Name != a.config.Name || b.config.DefaultUser != a.config.DefaultUser || b.config.IdentityResource != a.config.IdentityResource || !extend && len(b.model) != len(a.model) {
		return nil, fmt.Errorf("identity and physical changes require a migration")
	}
	for _, old := range a.model {
		r := b.resource(old.Route)
		if r == nil || old.Alias != r.Alias || old.Table != r.Table || !extend && len(old.Fields) != len(r.Fields) {
			return nil, fmt.Errorf("physical changes require a migration: %s", old.Route)
		}
		for _, o := range old.Fields {
			f := r.field(o.Name)
			if f == nil || f.Name != o.Name {
				return nil, fmt.Errorf("physical changes require a migration: %s was removed", o.Name)
			}
			// An extension may relax a rule. The stored values still satisfy it.
			relaxed := extend && (f.Optional || !o.Optional) && (o.Unique || !f.Unique) && (f.Limit == 0 || o.Limit != 0 && f.Limit >= o.Limit)
			// A stored value may become a calculated one, in the same column.
			managed := o.Managed == f.Managed || extend && f.Formula != ""
			// A restricted value may open up to the people who work with it. It
			// is stored the same way, and still belongs to the same person.
			private := o.Private == f.Private && string(encode(o.Privacy)) == string(encode(f.Privacy)) ||
				extend && o.Privacy != nil && f.Privacy != nil && o.Privacy.Class == "restricted" && f.Privacy.Class == "personal" && !f.Private && o.Privacy.Subject == f.Privacy.Subject && o.Privacy.Purpose == f.Privacy.Purpose
			if o.Key != f.Key || o.Type != f.Type || o.Ref != f.Ref || !managed || !private || !relaxed && (o.Unique != f.Unique || o.Limit != f.Limit || o.Optional != f.Optional) {
				return nil, fmt.Errorf("physical changes require a migration: %s", f.Name)
			}
		}
	}
	long, planned := a.state.long(), false
	if long && (fill || !extend) {
		b.state.idle = a.unmoved(b)
		view, done, err := a.projected(context.Background(), b, extend, fill)
		if err != nil {
			return nil, err
		}
		b.db, b.glimpse, b.unicode, b.state.index, b.aside = view.db, view.glimpse, view.unicode, view.state.index, view.aside
		defer func() {
			b.db, b.glimpse = a.db, nil
			if failed := done(planned); failed != nil && e == nil {
				out, e = nil, failed
			}
			b.aside = view.aside
		}()
	}
	stored := b.state
	stored.idle = nil
	if fill {
		next, err := b.upgrade(b.state, true)
		if err != nil {
			return nil, err
		}
		crowds := next.crowds
		next.crowds = nil
		if len(next.touched) > 0 || b.aside.used() {
			b.state = next
			if !long {
				b.state.ready()
			}
			next.idle = nil
			// The checks below ask for the changed records by value as well.
			b.state.crowds = crowds
			b.upgraded = &next
		}
	}
	// The process that published a version looked at the long lists.
	if fill || !extend || !long {
		if err := b.validate(b.state); err != nil {
			return nil, err
		}
	}
	b.state.idle = nil
	if err := b.checkDefinitions(); err != nil {
		return nil, err
	}
	if err := b.checkRuns(); err != nil {
		return nil, err
	}
	// Additive candidates can reference relations and columns which only
	// exist after publication. Check the projected snapshot before DDL.
	var checks []CheckResult
	switch db := b.db; {
	case long && extend && !fill:
		// The process that published it ran them, and people wait for this one.
	case long && b.upgraded != nil:
		// PostgreSQL answers from the records as they are stored. Only a check
		// that fails on those has to read the lists with what will change.
		next := b.state
		b.state = stored
		checks = b.checks()
		b.state = next
		if !slices.ContainsFunc(checks, func(x CheckResult) bool { return !x.Pass }) {
			break
		}
		fallthrough
	case extend && !long:
		b.db = nil
		checks = b.checks()
		b.db = db
	default:
		checks = b.checks()
	}
	for _, test := range checks {
		if !test.Pass {
			return nil, fmt.Errorf("failed check %s: %s", test.Name, test.Actual)
		}
	}
	b.state.crowds = nil
	g := b.graph(true)
	b.compiled = &g
	planned = true
	return b, nil
}
func (a *Engine) versionSnapshot(id int64) (Snapshot, error) {
	if a.db == nil || id <= 0 {
		return Snapshot{}, fmt.Errorf("a database version is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tx, e := a.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if e != nil {
		return Snapshot{}, e
	}
	defer tx.Rollback()
	return readVersion(ctx, tx, a.storeName(), id)
}

// announce keeps the configuration for requests that wait for the engine.
func (a *Engine) announce() {
	c, routes := a.config, map[string]bool{}
	for _, r := range a.model {
		routes[r.Route] = true
	}
	a.routes.Store(&routes)
	a.announced.Store(&c)
}

func (a *Engine) swap(b *Engine, id int64) {
	a.config, a.model = b.config, b.model
	a.announce()
	a.version = id
	a.state.ready()
	g := b.graph(true)
	g.Version = id
	a.compiled = &g
	a.ripple(nil, true)
}

// Called with the engine lock. Use a small pointer read so missed notifications
// cannot leave a process serving a revoked policy.
func (a *Engine) refreshCatalog(ctx context.Context) error {
	if a.version == 0 {
		return nil
	}
	var active int64
	if err := a.db.QueryRow("SELECT app_active FROM kern.application_app WHERE app_key=$1", a.storeName()).Scan(&active); err != nil {
		return err
	}
	if active == a.version {
		return nil
	}
	s, err := a.versionSnapshot(active)
	if err != nil {
		return err
	}
	if a.ownOnly(s) {
		b, err := a.withSnapshot(s)
		if err != nil {
			return err
		}
		return a.takeOwn(ctx, b, active, a.rewrites(b))
	}
	// A remote extension and its first writes may arrive together. Decode
	// the journal with the new model before validating either change.
	staged := &Engine{config: s.Config, model: s.Model, state: a.state, db: a.db, opt: a.opt, actor: a.actor, version: active}
	// The committed state keeps its indexes until the new model is accepted.
	staged.state.ready()
	long := staged.state.long()
	if long {
		staged.unicode = a.unicode
		staged.state.index = staged.rebind(staged.state)
	}
	if err = staged.syncRecords(ctx); err != nil {
		return err
	}
	previous := &Engine{config: a.config, model: a.model, state: staged.state, db: a.db, opt: a.opt, actor: a.actor, version: active}
	// The process that published it has already written the records.
	b, err := previous.compare(s, true, false)
	if err != nil {
		return err
	}
	a.state = staged.state
	if long {
		a.state.index = a.rebind(a.state)
		a.unplaced = true
		defer a.scatter(ctx)
	}
	a.swap(b, active)
	return nil
}
func (a *Engine) publish(s Snapshot, base int64, author, message string) (int64, error) {
	return a.publishPlan(s, base, author, message, false)
}
func (a *Engine) publishPlan(s Snapshot, base int64, author, message string, extend bool) (int64, error) {
	if a.main().follower() && !a.main().first.taking {
		return 0, fmt.Errorf("every company has the definitions of the first one, so change them there")
	}
	if a.version == 0 || base != a.version {
		return 0, conflict
	}
	if extend && a.ownOnly(s) {
		return a.publishOwn(s, base, author, message)
	}
	defer a.scatter(context.Background())
	for try := 1; ; try++ {
		b, err := a.plan(s, extend)
		if err != nil {
			return 0, err
		}
		id, again, err := a.storePlan(b, base, author, message, extend)
		b.clearAside()
		if !again || try == 3 {
			if err == errAgain {
				err = conflict
			}
			return id, err
		}
		asideStep("again")
	}
}

// storePlan stores a change that was prepared. It tells whether preparing it
// again can help, because of what people saved in the meantime.
func (a *Engine) storePlan(b *Engine, base int64, author, message string, extend bool) (id int64, again bool, err error) {
	limit := 20 * time.Second
	long := a.state.long()
	if b.upgraded != nil {
		limit = 10 * time.Minute
	}
	begin, p := a.db.BeginTx, b.aside
	if p != nil {
		// The records that were put away are only there on this connection.
		limit, begin = 6*time.Hour, p.conn.BeginTx
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	// Each round takes less time than the one before, so fewer people save in it.
	for last := 0; p != nil; {
		n, err := a.catchOn(ctx, b)
		if err != nil {
			return 0, true, err
		}
		// With more saves than it can take over, waiting longer does not help.
		if n <= fewMeanwhile || last > 0 && n > last*9/10 {
			break
		}
		last = n
	}
	asideStep("begin")
	tx, err := begin(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	key := a.storeName()
	var current int64
	if err = tx.QueryRowContext(ctx, "SELECT app_active FROM kern.application_app WHERE app_key=$1 FOR UPDATE", key).Scan(&current); err != nil {
		return 0, false, err
	}
	if current != base {
		return 0, false, conflict
	}
	var rev int
	if err = tx.QueryRowContext(ctx, "SELECT revision FROM "+a.db.schema+"registry WHERE id=1 FOR UPDATE").Scan(&rev); err != nil {
		return 0, false, err
	}
	if rev != a.state.Revision && p == nil {
		return 0, false, conflict
	}
	if p != nil {
		// Nobody can save from here on, so these are the last ones.
		if err = a.syncRecords(ctx); err != nil {
			return 0, true, err
		}
		if a.state.Revision != rev {
			return 0, true, errAgain
		}
		if b.state.Revision != rev {
			asideStep("follow")
			if err = steady(func() error { _, e := a.bringUp(ctx, tx, b); return e }); err != nil {
				return 0, true, err
			}
		}
		if err = p.unveil(ctx, tx); err != nil {
			return 0, false, err
		}
	}
	if err = b.trimDaily(ctx, tx); err != nil {
		return 0, false, err
	}
	if extend {
		if err = a.applyExtensions(ctx, tx, b); err != nil {
			return 0, false, err
		}
	}
	id, err = storeVersion(ctx, tx, key, base, b.snapshotModel(), author, message, b.graph(true))
	if err != nil {
		return 0, false, err
	}
	if s := b.upgraded; s != nil {
		s.Revision = rev + 1
		w := &Engine{config: b.config, model: b.model, state: a.state, db: a.db, opt: a.opt, actor: a.actor, version: id, principal: author, origin: "upgrade", aside: b.aside}
		if err = w.persistSQL(directly(ctx, tx), *s, false); err != nil {
			return 0, false, err
		}
	}
	if extend {
		if err = a.requireColumns(ctx, tx, b); err != nil {
			return 0, false, err
		}
	}
	if err = b.verifyColumns(ctx, tx); err != nil {
		return 0, false, err
	}
	asideStep("commit")
	if err = tx.Commit(); err != nil {
		return 0, false, err
	}
	asideStep("done")
	if b.upgraded != nil {
		a.state = *b.upgraded
	}
	if long {
		a.state.index = a.rebind(a.state)
		a.unplaced = true
	}
	a.swap(b, id)
	return id, false, nil
}
func (a *Engine) history() ([]Row, error) {
	var out = []Row{}
	if a.version == 0 {
		return out, nil
	}
	rows, e := a.db.Query("SELECT ver_id,ver_author,ver_message,ver_created,ver_digest FROM kern.version_ver WHERE ver_app_fk=$1 ORDER BY ver_id DESC", a.storeName())
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var who, msg, hash string
		var ts time.Time
		if e = rows.Scan(&id, &who, &msg, &ts, &hash); e != nil {
			return nil, e
		}
		out = append(out, Row{"id": id, "author": who, "message": msg, "created": ts.UTC().Format(time.RFC3339), "digest": hash})
	}
	return out, rows.Err()
}
func changes(x, y Snapshot) []string {
	flatten := func(s Snapshot) map[string]any {
		m := map[string]any{}
		for _, r := range s.Model {
			for _, f := range r.Fields {
				m["field:"+f.Name] = f
			}
		}
		for _, d := range splitConfig(s.Config) {
			m[d.Kind+":"+d.Owner+":"+d.Name] = d.Value
		}
		return m
	}
	l, r := flatten(x), flatten(y)
	all := maps.Clone(l)
	maps.Copy(all, r)
	out := []string{}
	for _, key := range slices.Sorted(maps.Keys(all)) {
		if !reflect.DeepEqual(l[key], r[key]) {
			out = append(out, key)
		}
	}
	return out
}
func (a *Engine) Catalog(op, path string, base, target int64) (any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	defer a.scatter(context.Background())
	switch op {
	case "augment":
		var defaults Config
		if err := load(filepath.Join(a.opt.Dir, "app.json"), &defaults); err != nil {
			return nil, err
		}
		s := a.snapshotModel()
		s.Config.Rollouts = maps.Clone(s.Config.Rollouts)
		if e := mergeNamed(&s.Config.Rollouts, defaults.Rollouts); e != nil {
			return nil, e
		}
		s.Config.Regions = maps.Clone(s.Config.Regions)
		if err := mergeNamed(&s.Config.Regions, defaults.Regions); err != nil {
			return nil, err
		}
		s.Config.Translations = maps.Clone(s.Config.Translations)
		if err := mergeNamed(&s.Config.Translations, defaults.Translations); err != nil {
			return nil, err
		}
		if s.Config.AccountingCurrency == "" {
			s.Config.AccountingCurrency = defaults.AccountingCurrency
		}
		s.Config.Views = maps.Clone(s.Config.Views)
		for name, rule := range defaults.Evaluations {
			if rule.Scope == "" {
				continue
			}
			route := defaults.Actions[name].Resource
			views := maps.Clone(s.Config.Views[route])
			if e := mergeNamed(&views, map[string][]Condition{rule.Scope: defaults.Views[route][rule.Scope]}); e != nil {
				return nil, e
			}
			if s.Config.Views == nil {
				s.Config.Views = map[string]map[string][]Condition{}
			}
			s.Config.Views[route] = views
		}
		s.Config.Evaluations = maps.Clone(s.Config.Evaluations)
		if e := mergeNamed(&s.Config.Evaluations, defaults.Evaluations); e != nil {
			return nil, e
		}
		s.Config.Budgets = maps.Clone(s.Config.Budgets)
		if e := mergeNamed(&s.Config.Budgets, defaults.Budgets); e != nil {
			return nil, e
		}
		s.Config.Offers = maps.Clone(s.Config.Offers)
		s.Config.Stewards = maps.Clone(s.Config.Stewards)
		s.Config.Deliveries = maps.Clone(s.Config.Deliveries)
		s.Config.Actions = maps.Clone(s.Config.Actions)
		if e := mergeNamed(&s.Config.Offers, defaults.Offers); e != nil {
			return nil, e
		}
		if e := mergeNamed(&s.Config.Stewards, defaults.Stewards); e != nil {
			return nil, e
		}
		if e := mergeNamed(&s.Config.Deliveries, defaults.Deliveries); e != nil {
			return nil, e
		}
		for k, d := range defaults.Actions {
			if d.Extension != nil {
				if e := mergeNamed(&s.Config.Actions, map[string]Action{k: d}); e != nil {
					return nil, e
				}
			}
		}
		if _, e := a.candidate(s); e != nil {
			return nil, e
		}
		if base == 0 || s.digest() == a.snapshotModel().digest() {
			return Row{"version": a.version, "changes": changes(a.snapshotModel(), s)}, nil
		}
		return a.publish(s, base, "cli", "Install application product definitions")
	case "resource":
		return a.resourcePackage(path)
	case "package", "install":
		return a.packagePlan(path, base, op == "install")
	case "history":
		return a.history()
	case "export":
		if target > 0 {
			return a.versionSnapshot(target)
		}
		return a.snapshotModel(), nil
	case "rollback":
		s, e := a.versionSnapshot(target)
		if e != nil {
			return nil, e
		}
		// What an administrator added since then stays, with its values.
		return a.publish(s.withOwn(a.snapshotModel().own()), base, "cli", fmt.Sprintf("Restore version %d", target))
	case "publish", "diff", "validate", "extend", "plan":
		var s Snapshot
		if path == "" && (op == "plan" || op == "extend") {
			// Without an export, use the definitions in the application folder.
			var e error
			if s, e = a.files(); e != nil {
				return nil, e
			}
			s.Config.expand()
			// The fields of an administrator are not in the folder, and stay.
			s = s.withOwn(a.snapshotModel().own())
			path = "application files"
		} else if path == "" {
			return nil, fmt.Errorf("specify -snapshot")
		} else if e := load(path, &s); e != nil {
			return nil, e
		} else {
			s = s.withOwn(a.snapshotModel().own())
		}
		if op == "extend" {
			return a.publishPlan(s, base, "cli", "Extend "+filepath.Base(path), true)
		}
		if op == "publish" {
			return a.publish(s, base, "cli", "Publish "+filepath.Base(path))
		}
		b, e := a.plan(s, op == "plan")
		if e != nil {
			return nil, e
		}
		defer b.clearAside()
		out := Row{"version": a.version, "changes": changes(a.snapshotModel(), b.snapshotModel())}
		if b.upgraded != nil {
			if out["records"], e = b.changed(context.Background()); e != nil {
				return nil, e
			}
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unknown catalog operation")
	}
}

// acquire locks the engine to read, or to write. Who holds another company
// already uses look, which does not let a waiting save go first.
func (a *Engine) acquire(read bool) (func(), error) {
	if read {
		a.letSaveGoFirst()
	}
	return a.look(read)
}
func (a *Engine) look(read bool) (func(), error) {
	if read {
		a.mu.RLock()
		if a.db == nil {
			fresh, err := a.news(context.Background())
			if err == nil && !fresh {
				return a.mu.RUnlock, nil
			}
			a.mu.RUnlock()
			if err != nil {
				return nil, err
			}
			return a.beginDecision()
		}
		var id int64
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		var rev int
		var key string
		err := a.db.QueryRowContext(ctx, "SELECT revision,fingerprint FROM "+a.db.schema+"registry CROSS JOIN "+a.db.schema+"privacy_settings WHERE id=1").Scan(&rev, &key)
		if err == nil && a.version != 0 {
			err = a.db.QueryRowContext(ctx, "SELECT app_active FROM kern.application_app WHERE app_key=$1", a.storeName()).Scan(&id)
		}
		if err == nil && key == a.keyID() && id == a.version && rev == a.state.Revision {
			var fresh bool
			if fresh, err = a.news(ctx); err == nil && !fresh {
				return a.mu.RUnlock, nil
			}
		}
		a.mu.RUnlock()
		if err != nil {
			return nil, err
		}
	}
	return a.beginDecision()
}
