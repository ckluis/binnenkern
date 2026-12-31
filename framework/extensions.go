package binnenkern

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// An extension adds tables and columns and can relax a constraint. A column
// becomes required after the saved records have a value for it.
// Build identifiers only from checked model fields, never raw DDL in snapshots.
func (a *Engine) applyExtensions(ctx context.Context, tx *sql.Tx, b *Engine) error {
	ns := a.db.schema
	var refs []string
	run := func(stmt string) error { _, err := tx.ExecContext(ctx, stmt); return err }
	for _, r := range b.model {
		table := ns + q(r.Table)
		before := a.resource(r.Route)
		if before != nil {
			whole := a.physical(*before)
			before = &whole
		}
		if before == nil {
			if err := run("CREATE TABLE " + table + " ()"); err != nil {
				return err
			}
		}
		for _, f := range r.Fields {
			typ := map[string]string{"integer": "bigint", "string": "text", "number": "numeric", "boolean": "boolean", "date": "date"}[f.Type]
			if f.Limit > 0 && !(f.protected() && len(a.opt.PrivacyKey) > 0) {
				typ = fmt.Sprintf("varchar(%d)", f.Limit)
			}
			alter := "ALTER TABLE " + table + " ALTER COLUMN " + q(f.Name)
			if before != nil && before.field(f.Name) != nil {
				old := before.field(f.Name)
				if f.Optional && !old.Optional {
					if err := run(alter + " DROP NOT NULL"); err != nil {
						return err
					}
				}
				if f.Limit != old.Limit {
					if err := run(alter + " TYPE " + typ); err != nil {
						return err
					}
				}
				if old.Unique && !f.Unique {
					if err := dropUnique(ctx, tx, table, f.Name); err != nil {
						return err
					}
				}
				continue
			}
			if before == nil && !f.Optional {
				typ += " NOT NULL"
			}
			if f.Key == "id" {
				typ += " PRIMARY KEY"
			} else if f.Unique {
				typ += " UNIQUE"
			}
			if err := run("ALTER TABLE " + table + " ADD COLUMN " + q(f.Name) + " " + typ); err != nil {
				return err
			}
			if f.Ref != "" {
				refs = append(refs, "ALTER TABLE "+table+" ADD FOREIGN KEY ("+q(f.Name)+") REFERENCES "+ns+q(b.resource(f.Ref).Table)+" DEFERRABLE INITIALLY DEFERRED")
			}
		}
	}
	for _, stmt := range refs {
		if err := run(stmt); err != nil {
			return err
		}
	}
	return nil
}
func dropUnique(ctx context.Context, tx *sql.Tx, table, column string) error {
	var name string
	if err := tx.QueryRowContext(ctx, `SELECT c.conname FROM pg_constraint c JOIN pg_attribute t ON t.attrelid=c.conrelid AND t.attnum=c.conkey[1]
WHERE c.conrelid=$1::regclass AND c.contype='u' AND cardinality(c.conkey)=1 AND t.attname=$2`, table, column).Scan(&name); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "ALTER TABLE "+table+" DROP CONSTRAINT "+q(name))
	return err
}

// requireColumns runs after the records are written. PostgreSQL refuses to
// alter a table that still has deferred checks waiting.
func (a *Engine) requireColumns(ctx context.Context, tx *sql.Tx, b *Engine) error {
	if _, err := tx.ExecContext(ctx, "SET CONSTRAINTS ALL IMMEDIATE"); err != nil {
		return err
	}
	for _, r := range b.model {
		before := a.resource(r.Route)
		for _, f := range r.Fields {
			if before == nil || f.Optional || before.field(f.Name) != nil {
				continue
			}
			if _, err := tx.ExecContext(ctx, "ALTER TABLE "+a.db.schema+q(r.Table)+" ALTER COLUMN "+q(f.Name)+" SET NOT NULL"); err != nil {
				return err
			}
		}
	}
	return nil
}

// Lifecycle keys use canonical field names. The empty source is creation.
type Lifecycle struct {
	Creator  string   `json:"Creator,omitempty"`
	Editable []string `json:"Editable,omitempty"`
	// Partly names the states in which people still edit every field that is not
	// frozen. The frozen ones only change through actions.
	Partly       []string         `json:"Partly,omitempty"`
	WorkflowOnly bool             `json:"WorkflowOnly,omitempty"`
	Frozen       []string         `json:"Frozen,omitempty"`
	ActionOnly   bool             `json:"ActionOnly,omitempty"`
	Fixed        map[string]Row   `json:"Fixed,omitempty"`
	Via          map[string]Names `json:"Via,omitempty"`
	Resource     string
	Allowed      map[string][]string
	Required     map[string][]string
}

// Names lists the actions that may move a record to a state. One action is
// written as a plain string.
type Names []string

func (n Names) MarshalJSON() ([]byte, error) {
	if len(n) == 1 {
		return json.Marshal(n[0])
	}
	return json.Marshal([]string(n))
}
func (n *Names) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*n = Names{one}
		return nil
	}
	var list []string
	if e := json.Unmarshal(b, &list); e != nil || len(list) == 0 {
		return fmt.Errorf("name one or more actions")
	}
	*n = list
	return nil
}

func (a *Engine) checkLifecycles() error {
	for name, l := range a.config.Lifecycles {
		r := a.resource(l.Resource)
		if r == nil {
			return missing
		}
		f := r.field(name)
		// A state that follows another record only decides what stays fixed.
		follows := f != nil && f.Follows != ""
		if f == nil || f.Type != "string" || len(f.Enum) == 0 || !follows && (f.Optional || len(l.Allowed[""]) == 0) || follows && (len(l.Allowed)+len(l.Via)+len(l.Fixed)+len(l.Required) != 0 || l.Creator != "" || l.ActionOnly || l.WorkflowOnly) {
			return fmt.Errorf("invalid lifecycle for %s", name)
		}
		if l.Creator != "" {
			c := r.field(l.Creator)
			if c == nil || !c.Managed || c.Ref == "" || c.Ref != a.config.IdentityResource || c.Optional || c.protected() {
				return fmt.Errorf("creator must be a managed required identity reference on %s", r.Route)
			}
		}
		for _, state := range l.Editable {
			if !slices.Contains(f.Enum, state) {
				return fmt.Errorf("unknown editable state %s", state)
			}
		}
		for _, state := range l.Partly {
			if !slices.Contains(f.Enum, state) || slices.Contains(l.Editable, state) || len(l.Frozen) == 0 {
				return fmt.Errorf("invalid partly editable state %s on %s", state, r.Route)
			}
		}
		for _, key := range l.Frozen {
			if r.field(key) == nil || key == name {
				return fmt.Errorf("invalid frozen field %s on %s", key, r.Route)
			}
		}
		for stage, values := range l.Fixed {
			if !slices.Contains(f.Enum, stage) {
				return fmt.Errorf("unknown state %s", stage)
			}
			for key, value := range values {
				field := r.field(key)
				if field == nil || field.protected() || field.Ref != "" || field == f || field.Managed || !field.check(value) {
					return fmt.Errorf("invalid constraint on %s for %s", key, stage)
				}
			}
		}
		for target, actions := range l.Via {
			for _, action := range actions {
				d, ok := a.config.Actions[action]
				if !ok || (d.Resource != l.Resource || d.Set[name] != target) && !a.flowSets(action, l.Resource, name, target) || !slices.Contains(f.Enum, target) {
					return fmt.Errorf("invalid action %s for %s", action, name)
				}
			}
		}
		for from, states := range l.Allowed {
			if from != "" && !slices.Contains(f.Enum, from) {
				return fmt.Errorf("unknown source state %s", from)
			}
			for _, v := range states {
				if !slices.Contains(f.Enum, v) {
					return fmt.Errorf("unknown target state %s", v)
				}
			}
		}
		for state, fields := range l.Required {
			if !slices.Contains(f.Enum, state) {
				return fmt.Errorf("unknown required state %s", state)
			}
			for _, key := range fields {
				if r.field(key) == nil {
					return fmt.Errorf("unknown required field %s", key)
				}
			}
		}
	}
	return nil
}
func (a *Engine) enforceState(r Resource, old, x Row, transition bool, action string) error {
	for name, l := range a.config.Lifecycles {
		if l.Resource != r.Route {
			continue
		}
		f := r.field(name)
		from, to := argString(old, f.Key), argString(x, f.Key)
		if transition {
			if from == "" && l.WorkflowOnly && action != "@workflow" {
				return fmt.Errorf("%s is created by a workflow", r.Route)
			}
			draft, partly := slices.Contains(l.Editable, from), slices.Contains(l.Partly, from)
			if from != "" && l.ActionOnly && action == "" {
				if !draft && !partly || from != to {
					return fmt.Errorf("use a named action to change %s", r.Route)
				}
				if l.Creator != "" && num(old[r.field(l.Creator).Key]) != a.actor.User {
					return fmt.Errorf("only the person who created this record can edit it")
				}
			}
			if from != "" && !draft && !(partly && action != "") {
				for _, key := range l.Frozen {
					// An action that asks for the field is a way to change it.
					if slices.Contains(a.config.Actions[action].Inputs, key) {
						continue
					}
					field := r.field(key)
					if old[field.Key] != x[field.Key] {
						if f.Follows != "" {
							return fmt.Errorf("%s is fixed. This is %s", field.Label, strings.ToLower(f.Label+" "+from))
						}
						return fmt.Errorf("%s is fixed after creation", key)
					}
				}
			}
		}
		if f.Follows != "" {
			continue
		}
		if transition && from != to && !slices.Contains(l.Allowed[from], to) {
			return fmt.Errorf("%s cannot move from %s to %s", name, from, to)
		}
		// The one state a record can start in needs no action. A rule of the
		// application can start a record in any state it is allowed to.
		start := from == "" && (len(l.Allowed[""]) == 1 || action == "@workflow")
		if expected := l.Via[to]; transition && from != to && !start && action != passAction && len(expected) != 0 && !slices.Contains(expected, action) {
			return fmt.Errorf("%s cannot move to %s directly, use action %s", name, to, strings.Join(expected, " or "))
		}
		for key, want := range l.Fixed[to] {
			if x[r.field(key).Key] != want {
				return fmt.Errorf("%s must be %v when %s is %s", key, want, name, to)
			}
		}
		for _, key := range l.Required[to] {
			v := x[r.field(key).Key]
			if v == nil || strings.TrimSpace(fmt.Sprint(v)) == "" {
				return fmt.Errorf("%s requires %s", to, key)
			}
		}
	}
	return nil
}

// Package overlays are declarative and additive. Equal definitions are
// reusable, a conflicting tenant customization requires manual reconciliation.
type Package struct {
	// Format is the version of the format this package is written in.
	Format            int `json:",omitempty"`
	Application, Name string
	Entities          []Resource
	Lifecycles        map[string]Lifecycle
	Workflows         map[string]Flow
}

func mergeNamed[T any](dst *map[string]T, src map[string]T) error {
	if len(src) == 0 {
		return nil
	}
	if *dst == nil {
		*dst = map[string]T{}
	}
	for name, v := range src {
		if old, ok := (*dst)[name]; ok && !reflect.DeepEqual(old, v) {
			return fmt.Errorf("package conflicts with %s", name)
		}
		(*dst)[name] = v
	}
	return nil
}
func (a *Engine) packagePlan(path string, base int64, install bool) (any, error) {
	var pkg Package
	if err := load(path, &pkg); err != nil {
		return nil, err
	}
	return a.packageCandidate(pkg, base, install)
}
func (a *Engine) packageCandidate(pkg Package, base int64, install bool) (any, error) {
	if !ident.MatchString(pkg.Name) || pkg.Application != appKey(a.config.Name) {
		return nil, fmt.Errorf("invalid package identity")
	}
	var snap Snapshot
	if err := strictJSON(encode(a.snapshotModel()), &snap); err != nil {
		return nil, err
	}
	for _, item := range pkg.Entities {
		if item.Route == "" || item.Table == "" {
			return nil, fmt.Errorf("package needs explicit route and table")
		}
		idx := slices.IndexFunc(snap.Model, func(r Resource) bool { return r.Route == item.Route })
		if idx < 0 {
			snap.Model = append(snap.Model, item)
			continue
		}
		r := &snap.Model[idx]
		if r.Table != item.Table || item.Alias != "" && r.Alias != item.Alias {
			return nil, fmt.Errorf("table conflict %s", item.Route)
		}
		for _, f := range item.Fields {
			if f.Key == "" {
				f.Key = strings.TrimPrefix(f.Name, r.prefix()+"_")
			}
			if old := r.field(f.Name); old != nil {
				if !reflect.DeepEqual(*old, f) {
					return nil, fmt.Errorf("package conflicts with %s", f.Name)
				}
				continue
			}
			r.Fields = append(r.Fields, f)
		}
	}
	if err := mergeNamed(&snap.Config.Lifecycles, pkg.Lifecycles); err != nil {
		return nil, err
	}
	if err := mergeNamed(&snap.Config.Workflows, pkg.Workflows); err != nil {
		return nil, err
	}
	b, err := a.plan(snap, true)
	if err != nil {
		return nil, err
	}
	b.clearAside()
	diff := changes(a.snapshotModel(), b.snapshotModel())
	if !install {
		return Row{"package": pkg.Name, "version": a.version, "changes": diff}, nil
	}
	if base != a.version || base == 0 {
		return nil, conflict
	}
	if len(diff) == 0 {
		return base, nil
	}
	return a.publishPlan(b.snapshotModel(), base, "cli", "Install "+pkg.Name, true)
}

// resourcePackage emits exactly the format accepted by package and install.
// It never updates application files or the active version.
func (a *Engine) resourcePackage(table string) (any, error) {
	i := strings.LastIndexByte(table, '_')
	if !ident.MatchString(table) || i < 1 || len(table)-i != 4 || len(table) > 48 {
		return nil, fmt.Errorf("expected a table name with a three-letter prefix such as project_prj")
	}
	name, prefix := table[:i], table[i+1:]
	if !ident.MatchString(prefix) {
		return nil, fmt.Errorf("invalid prefix")
	}
	label := strings.ReplaceAll(name, "_", " ")
	label = strings.ToUpper(label[:1]) + label[1:]
	r := Resource{Table: table, Route: name + "s", Alias: prefix, Fields: []Field{
		{Name: prefix + "_id", Key: "id", Type: "integer", Label: label + " ID", Description: "Stable identifier for this record."},
		{Name: prefix + "_version", Key: "version", Type: "integer", Label: "Version", Description: "Current revision required when updating this record."},
		{Name: prefix + "_name", Key: "name", Type: "string", Label: label + " name", Description: "Display name for this " + strings.ToLower(label) + ".", Limit: 120},
	}}
	for _, v := range a.model {
		if v.Table == table || v.Route == r.Route || v.prefix() == prefix {
			return nil, fmt.Errorf("table, route or prefix is already registered")
		}
	}
	pkg := Package{Application: appKey(a.config.Name), Name: table, Entities: []Resource{r}}
	if _, e := a.packageCandidate(pkg, 0, false); e != nil {
		return nil, e
	}
	return pkg, nil
}
