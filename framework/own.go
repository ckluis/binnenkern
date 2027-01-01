package binnenkern

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/text/unicode/norm"
)

// OwnFields lets an administrator add fields to records while the application
// runs, without a developer. Such a field is a field like any other: forms,
// lists, filters, search, import, export, the API and the history know it.
//
// The definitions stay with the data and not in the application folder, so a
// new version of the application leaves them alone. Their names contain _x_,
// which the application cannot use, so the two never meet.
type OwnFields struct {
	// Resources lists the records that can have them, and the lines of documents
	// that can.
	Resources []string
	// Links lists the records that such a field can point at. Without it, that
	// is any of the Resources.
	Links []string `json:"Links,omitempty"`
	// Lists lets an administrator add whole lists as well.
	Lists *OwnLists `json:"Lists,omitempty"`
}

// OwnField is what an administrator chose for a field of their own.
type OwnField struct {
	Kind string `json:"kind"`
	// Group is the heading it stands under.
	Group string `json:"group,omitempty"`
	// Required asks people for a value. Records from before keep an empty one,
	// and so do records that the application makes. With conditions in When it
	// only does so for a record that meets them all, or any of them.
	Required bool             `json:"required,omitempty"`
	When     []automationTest `json:"when,omitempty"`
	Any      bool             `json:"any,omitempty"`
	// Depends names another field, and Allows the choices that go with each
	// value of it. A value that is not there goes with every choice.
	Depends string              `json:"depends,omitempty"`
	Allows  map[string][]string `json:"allows,omitempty"`
	// Lowest and Highest hold for what people fill in from now on.
	Lowest  *float64 `json:"lowest,omitempty"`
	Highest *float64 `json:"highest,omitempty"`
	// Late lets people change it on a document that is fixed otherwise.
	Late bool `json:"late,omitempty"`
	// Listed shows it as a column until somebody picks others, and Printed puts
	// it on paper.
	Listed  bool `json:"listed,omitempty"`
	Printed bool `json:"printed,omitempty"`
	// Personal data stays out of the history, and goes when a person is erased.
	Personal bool `json:"personal,omitempty"`
	// Limited fields are for the roles in Seen alone, and Guarded ones only
	// change for those in Changed. An administrator always may.
	Limited bool     `json:"limited,omitempty"`
	Seen    []string `json:"seen,omitempty"`
	Guarded bool     `json:"guarded,omitempty"`
	Changed []string `json:"changed,omitempty"`
	// Closed choices stay on the records that have them, and nobody can pick
	// them any more.
	Closed []string `json:"closed,omitempty"`
	// Renames tells what a choice was called before.
	Renames []Rename `json:"renames,omitempty"`
	Since   string   `json:"since"`
	By      int      `json:"by,omitempty"`
	// Archived is the day the field was put away with all its values.
	Archived string `json:"archived,omitempty"`
	// Addon says which add-on made it, and what it is called there.
	Addon string `json:"addon,omitempty"`
}
type Rename struct {
	From string `json:"from"`
	To   string `json:"to"`
}

const (
	mostOwnFields  = 60
	mostOwnChoices = 200
	// mostRewritten is the most records that a change of a field may write.
	// Adding, changing or archiving one writes none.
	mostRewritten = 200000
	ownMark       = "x_"
)

type ownKind struct {
	name, label, about string
	typ                string
	limit              int
	pattern            string
}

var ownKinds = []ownKind{
	{"text", "Text", "One line, such as a contract number", "string", 200, ""},
	{"long", "Long text", "Several lines, such as delivery instructions", "string", 4000, ""},
	{"number", "Number", "A count or a measure", "number", 0, ""},
	{"amount", "Amount", "Money, in the currency of your books", "number", 0, ""},
	{"date", "Date", "A day", "date", 0, ""},
	{"yesno", "Yes or no", "A question with two answers", "boolean", 0, ""},
	{"choice", "Choice", "One of the choices that you write down", "string", 120, ""},
	{"link", "Link", "Another record, such as a person or a supplier", "integer", 0, ""},
	{"email", "Email address", "Opens a new email", "string", 200, `[^\s@]+@[^\s@]+\.[^\s@]+`},
	{"phone", "Phone number", "Calls the number on a phone", "string", 60, `[0-9+\(][0-9 \(\)+.\/\-x]{2,59}`},
	{"web", "Web address", "Opens the page", "string", 500, `https?://[^\s<>"]+`},
	{"formula", "Calculation", "Worked out from other fields of the record", "number", 0, ""},
}

func kindOf(name string) *ownKind {
	for i := range ownKinds {
		if ownKinds[i].name == name {
			return &ownKinds[i]
		}
	}
	return nil
}

var ownName = regexp.MustCompile(`^[a-z][a-zA-Z0-9]{2}_([a-z][a-zA-Z0-9]{2}_)?x_`)

func isOwn(name string) bool { return ownName.MatchString(name) }

// sees and changes tell what a role may do with the field.
func (o *OwnField) sees(role string) bool {
	return o == nil || !o.Limited || slices.Contains(o.Seen, role)
}
func (o *OwnField) changes(role string) bool {
	return o.sees(role) && (o == nil || !o.Guarded || slices.Contains(o.Changed, role))
}

// own gives everything that an administrator added, with the archived parts.
func (s Snapshot) own() custom {
	out := map[string][]Field{}
	for _, r := range s.Model {
		for _, f := range r.Fields {
			if f.Own != nil {
				out[r.Route] = append(out[r.Route], f)
			}
		}
	}
	for route, list := range s.Config.Shelved {
		out[route] = append(out[route], list...)
	}
	layouts := map[string]Layout{}
	for route, l := range s.Config.Layouts {
		layouts[route] = l
	}
	designs := maps.Clone(s.Config.Designs)
	if designs == nil {
		designs = map[string]Design{}
	}
	return custom{out, s.lists(), layouts, designs, s.Config.Addons}
}

// withOwn gives the definitions these added fields, lists and forms in place of
// the ones they have. The definitions have to be expanded.
func (s Snapshot) withOwn(all custom) Snapshot {
	own, were := all.Fields, s.Config.Layouts
	s.Config.Shelved, s.Config.Layouts, s.Config.Designs, s.Config.Addons = nil, nil, nil, nil
	if len(all.Designs) > 0 {
		s.Config.Designs = all.Designs
	}
	if len(all.Addons) > 0 {
		s.Config.Addons = all.Addons
	}
	s.withoutLists()
	s.withLists(all.Lists)
	hidden := map[string][]string{}
	limits := map[string][]Field{}
	for i := range s.Model {
		r := &s.Model[i]
		r.Fields = slices.DeleteFunc(slices.Clone(r.Fields), func(f Field) bool { return f.Own != nil })
		for _, f := range own[r.Route] {
			if f.Own.Archived != "" {
				if s.Config.Shelved == nil {
					s.Config.Shelved = map[string][]Field{}
				}
				s.Config.Shelved[r.Route] = append(s.Config.Shelved[r.Route], f)
				continue
			}
			r.Fields = append(r.Fields, f)
			if f.Own.Limited || f.Formula != "" {
				limits[r.Route] = append(limits[r.Route], f)
			}
		}
	}
	layouts := maps.Clone(all.Layouts)
	policies := maps.Clone(s.Config.Policies)
	for role, p := range policies {
		clear(hidden)
		for route, names := range p.Hidden {
			away := were[route].Away[role]
			if names = leaving(names, func(name string) bool { return isOwn(name) || slices.Contains(away, name) }); len(names) > 0 {
				hidden[route] = names
			}
		}
		for _, route := range slices.Sorted(maps.Keys(layouts)) {
			l := layouts[route]
			if i := slices.IndexFunc(s.Model, func(r Resource) bool { return r.Route == route }); i < 0 || !p.sees(route) {
				continue
			} else {
				// What the application hides itself is not up to a layout.
				names := leaving(l.Away[role], func(name string) bool { return s.Model[i].field(name) == nil || slices.Contains(hidden[route], name) })
				hidden[route] = append(hidden[route], names...)
				l.Away = maps.Clone(l.Away)
				if delete(l.Away, role); len(names) > 0 {
					l.Away[role] = names
				}
				layouts[route] = l
			}
		}
		for route, list := range limits {
			// Who sees a document sees its lines.
			if !p.sees(cmp.Or(s.Config.Lines[route].Parent, route)) {
				continue
			}
			// A calculation tells what goes into it, so a role that does not see
			// all of that does not see the result, nor what is made from it.
			for again := true; again; {
				again = false
				for _, f := range list {
					if !slices.Contains(hidden[route], f.Name) && (!f.Own.sees(role) || slices.ContainsFunc(tokenPattern.FindAllString(f.Formula, -1), func(word string) bool { return slices.Contains(hidden[route], word) })) {
						hidden[route] = append(hidden[route], f.Name)
						again = true
					}
				}
			}
		}
		if p.Hidden = nil; len(hidden) > 0 {
			p.Hidden = maps.Clone(hidden)
		}
		policies[role] = p
	}
	s.Config.Policies = policies
	if len(layouts) > 0 {
		s.Config.Layouts = layouts
	}
	return s
}

// filesWith reads the definitions of the folder with these fields added.
func (a *Engine) filesWith(own custom) (Snapshot, error) {
	s, e := definitions(a.opt.Dir)
	if e != nil {
		return s, e
	}
	s.Config.expand()
	return s.withOwn(own).inBooks(a.opt.books)
}

// ownOnly tells whether definitions differ from the present ones in nothing but
// added fields. Then nothing has to be worked out for the records.
func (a *Engine) ownOnly(s Snapshot) bool {
	now := a.snapshotModel()
	if a.config.OwnFields == nil && s.Config.OwnFields == nil || now.own().same(s.own()) {
		return false
	}
	return now.bare().digest() == s.bare().digest()
}

// physical is a resource with the fields that are put away as well. Their
// values stay with the records.
func (a *Engine) physical(r Resource) Resource {
	if away := a.config.Shelved[r.Route]; len(away) > 0 {
		r.Fields = slices.Concat(r.Fields, away)
	}
	return r
}

// verbatim holds choices that people see exactly as an administrator wrote
// them. The words of the application itself are codes, which label reads.
var verbatim sync.Map

func (a *Engine) checkOwn() error {
	if e := a.checkOwnLists(); e != nil {
		return e
	}
	c := a.config.OwnFields
	if c == nil {
		return nil
	}
	for _, route := range c.Resources {
		if a.resource(route) == nil {
			return fmt.Errorf("OwnFields names %s, which cannot have one", route)
		}
	}
	for _, route := range c.Links {
		if a.resource(route) == nil || a.isLine(route) {
			return fmt.Errorf("OwnFields names %s, which cannot be the subject of one", route)
		}
	}
	codes := map[string]bool{}
	for _, r := range a.model {
		for _, f := range r.Fields {
			if f.Own == nil {
				if isOwn(f.Name) {
					return fmt.Errorf("%s has a name that is kept for fields of an administrator", f.Name)
				}
				for _, v := range f.Enum {
					codes[v] = true
				}
			}
		}
	}
	for _, r := range a.model {
		for _, f := range a.physical(r).Fields {
			if f.Own == nil {
				continue
			}
			k := kindOf(f.Own.Kind)
			if k == nil || !isOwn(f.Name) || f.Type != k.typ || !f.Optional || f.Unique && !slices.Contains(uniqueKinds, f.Own.Kind) || f.Private || f.Privacy != nil || (f.Own.Kind == "formula") != (f.Formula != "") || (f.Own.Kind == "link") != (f.Ref != "") || (f.Own.Kind == "choice") != (len(f.Enum) > 0) {
				return fmt.Errorf("invalid field %s", f.Name)
			}
			for _, v := range f.Enum {
				if !codes[v] {
					verbatim.Store(v, true)
				}
			}
		}
	}
	return nil
}

// lateOwn tells whether a person changes nothing but fields that stay open on a
// fixed document.
func lateOwn(r Resource, input Row) bool {
	n := 0
	for k := range input {
		if k == r.prefix()+"_version" {
			continue
		}
		f := r.field(k)
		if f == nil || f.Own == nil || !f.Own.Late {
			return false
		}
		n++
	}
	return n > 0
}

// lateAction is what such a change is called where a document is guarded.
const lateAction = "@late"

// alongOwn copies added fields to a record that the application makes out of
// another one, such as an order from a quotation, when both have a field with
// that label. A value that only one record can have goes along once.
func alongOwn(s *State, from *Resource, x Row, to *Resource, values Row) {
	for i := range to.Fields {
		f := &to.Fields[i]
		if f.Own == nil || f.Formula != "" || values[f.Name] != nil {
			continue
		}
		for _, g := range from.Fields {
			if g.Own == nil || !strings.EqualFold(g.Label, f.Label) || g.Type != f.Type || g.Ref != f.Ref || g.Unit != f.Unit {
				continue
			}
			// The copy is not for more people than the original.
			if g.Own.Personal && !f.Own.Personal || g.Own.Limited && (!f.Own.Limited || slices.ContainsFunc(f.Own.Seen, func(role string) bool { return !g.Own.sees(role) })) {
				continue
			}
			if v := x[g.Key]; v != nil && f.check(v) && !(f.Unique && len(s.where(to.Route, f.Key, v)) > 0) {
				values[f.Name] = v
			}
		}
	}
}

// redefine takes changed fields into use. The caller holds the engine.
func (a *Engine) redefine(own custom, message string) error {
	s := a.snapshotModel().withOwn(own)
	if a.tries {
		// A trial of an add-on changes nothing but itself. The real change has
		// all the checks.
		a.config, a.model = s.Config, s.Model
		return nil
	}
	if e := a.distinct(s); e != nil {
		return e
	}
	if a.version != 0 {
		author := cmp.Or(a.actor.Login, a.userName(a.actor.User), "administrator")
		_, e := a.publishPlan(s, a.version, author, message, true)
		return e
	}
	if a.db != nil {
		return fmt.Errorf("this database keeps no versions of its definitions yet. Adopt it first")
	}
	return a.redefineFile(s, own, message)
}

// withSnapshot prepares an engine with other definitions and the same records.
func (a *Engine) withSnapshot(s Snapshot) (*Engine, error) {
	b := &Engine{config: s.Config, model: s.Model, opt: a.opt, state: a.state, db: a.db, actor: a.actor, version: a.version}
	if e := b.checkModel(); e != nil {
		return nil, e
	}
	return b, b.checkDefinitions()
}
func (a *Engine) redefineFile(s Snapshot, own custom, message string) error {
	b, e := a.withSnapshot(s)
	if e != nil {
		return e
	}
	changes := a.rewrites(b)
	if e = a.fewEnough(changes); e != nil {
		return e
	}
	old := &Engine{config: a.config, model: a.model}
	a.swap(b, 0)
	a.compiled = nil
	st := a.state.clone()
	st.remember(st.custom(), own, a.ownNow(), cmp.Or(a.userName(a.actor.User), a.actor.Login), message)
	st.keepCustom(own)
	if a.opt.File != "" {
		st.Worked = a.snapshotModel().digest()
	}
	for _, r := range old.model {
		if b.resource(r.Route) == nil {
			delete(st.Rows, r.Route)
		}
	}
	for _, c := range changes {
		for _, x := range slices.Clone(st.all(c.route)) {
			v, moved := c.of(a, &st, x)
			if !moved {
				continue
			}
			y := st.edit(c.route, num(x["id"]))
			if v == nil {
				delete(y, c.field.Key)
			} else {
				y[c.field.Key] = v
			}
		}
	}
	st.unruled = true
	if e = a.commit(st); e != nil {
		a.config, a.model, a.compiled = old.config, old.model, nil
		a.state.ready()
	}
	return e
}

// rewrite is a change of a field that writes records.
type rewrite struct {
	route   string
	field   Field
	renames []Rename
	formula bool
	removed bool
}

// rewrites compares the added fields of two definitions.
func (a *Engine) rewrites(b *Engine) []rewrite {
	var out []rewrite
	was := map[string]Field{}
	for _, list := range a.snapshotModel().own().Fields {
		for _, f := range list {
			was[f.Name] = f
		}
	}
	now := b.snapshotModel().own().Fields
	for _, route := range slices.Sorted(maps.Keys(now)) {
		moved := map[string]bool{}
		for _, f := range now[route] {
			if old, there := was[f.Name]; !there || old.Formula != f.Formula || old.Own.Archived != f.Own.Archived || len(f.Own.Renames) > len(old.Own.Renames) {
				moved[f.Name] = true
			}
		}
		// A calculation that reads one that changed gets another value as well.
		for more := true; more; {
			more = false
			for _, f := range now[route] {
				if !moved[f.Name] && slices.ContainsFunc(tokenPattern.FindAllString(f.Formula, -1), func(name string) bool { return moved[name] }) {
					moved[f.Name], more = true, true
				}
			}
		}
		for _, f := range now[route] {
			old, there := was[f.Name]
			delete(was, f.Name)
			if f.Formula != "" && f.Own.Archived == "" && moved[f.Name] {
				out = append(out, rewrite{route: route, field: f, formula: true})
			}
			if there && len(f.Own.Renames) > len(old.Own.Renames) {
				out = append(out, rewrite{route: route, field: f, renames: f.Own.Renames[len(old.Own.Renames):]})
			}
		}
	}
	for route, list := range a.snapshotModel().own().Fields {
		if b.resource(route) == nil {
			continue
		}
		for _, f := range list {
			if _, gone := was[f.Name]; gone {
				out = append(out, rewrite{route: route, field: f, removed: true})
			}
		}
	}
	// A calculation can ask for a choice, so the new names come first.
	slices.SortStableFunc(out, func(x, y rewrite) int { return cmp.Compare(len(y.renames), len(x.renames)) })
	return out
}

// of gives the value of a record after the change.
func (c rewrite) of(b *Engine, s *State, x Row) (any, bool) {
	now := x[c.field.Key]
	switch {
	case c.removed:
		return nil, now != nil
	case c.formula:
		y := maps.Clone(x)
		// Whatever does not work out leaves the field empty.
		if _, e := b.calculate(s, *b.resource(c.route), y); e != nil {
			delete(y, c.field.Key)
		}
		return y[c.field.Key], y[c.field.Key] != now
	}
	v := now
	for _, r := range c.renames {
		if v == r.From {
			v = r.To
		}
	}
	return v, v != now
}

// fewEnough refuses a change that writes more records than one request can.
func (a *Engine) fewEnough(changes []rewrite) error {
	for _, c := range changes {
		if c.formula && a.state.size(c.route) > mostRewritten {
			return fmt.Errorf("a calculation is worked out for every record, and that takes too long for more than %d", mostRewritten)
		}
	}
	return nil
}

// publishOwn stores a version of the definitions that differs in added fields
// alone. New columns are empty, so PostgreSQL adds them at once to a table of
// any size, and people keep working.
func (a *Engine) publishOwn(s Snapshot, base int64, author, message string) (id int64, e error) {
	b, e := a.withSnapshot(s)
	if e != nil {
		return 0, e
	}
	changes := a.rewrites(b)
	if e = a.fewEnough(changes); e != nil {
		return 0, e
	}
	// An index that is being built for the field before this one holds the table,
	// and waits for everybody who began earlier. It starts again afterwards.
	var indexes []ownIndex
	left := a.pauseIndexes()
	defer func() {
		a.indexLater(append(left, indexes...))
		var said *pgconn.PgError
		if errors.As(e, &said) && (said.Code == "55P03" || said.Code == "40P01") {
			e = errors.New("this list is in use by a long task. Try again in a minute")
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return 0, e
	}
	defer tx.Rollback()
	// A long read of somebody else must not make everybody wait for this.
	if _, e = tx.ExecContext(ctx, "SET LOCAL lock_timeout='5s'"); e != nil {
		return 0, e
	}
	var current int64
	var revision int
	if e = tx.QueryRowContext(ctx, "SELECT app_active FROM kern.application_app WHERE app_key=$1 FOR UPDATE", a.storeName()).Scan(&current); e != nil {
		return 0, e
	}
	if e = tx.QueryRowContext(ctx, "SELECT revision FROM "+a.db.schema+"registry WHERE id=1 FOR UPDATE").Scan(&revision); e != nil {
		return 0, e
	}
	if current != base || revision != a.state.Revision {
		return 0, conflict
	}
	if e = a.ownColumns(ctx, tx, b); e != nil {
		return 0, e
	}
	for _, c := range changes {
		if c.removed {
			continue
		}
		if e = b.rewriteColumn(ctx, tx, c); e != nil {
			return 0, e
		}
	}
	id, e = storeVersion(ctx, tx, a.storeName(), base, b.snapshotModel(), author, message, b.graph(true))
	if e != nil {
		return 0, e
	}
	if e = b.verifyColumns(ctx, tx); e != nil {
		return 0, e
	}
	trigrams, e := trigramsIn(ctx, tx)
	if e != nil {
		return 0, e
	}
	var added []ownIndex
	for _, r := range b.model {
		h := a.state.far(r.Route)
		if h == nil {
			continue
		}
		for _, f := range r.Fields {
			was := a.physical(*a.resource(r.Route))
			if had := was.field(f.Name); f.Own == nil || had != nil && had.Unique == f.Unique {
				continue
			}
			b.unicode = a.unicode
			for _, x := range b.indexesOf(h, r, f, nil, trigrams) {
				added = append(added, ownIndex{fitName(x[0]), a.db.schema + q(r.Table) + x[1]})
			}
		}
	}
	if e = tx.Commit(); e != nil {
		return 0, e
	}
	indexes = added
	return id, a.takeOwn(ctx, b, id, changes)
}

// ownIndex is an index that a new field of a long list gets.
type ownIndex struct{ name, on string }

// indexLater adds the indexes for new fields of long lists, while everybody
// works on. One that does not get finished is built when the server starts.
func (a *Engine) indexLater(list []ownIndex) {
	if len(list) == 0 {
		return
	}
	b := &background{}
	b.ctx, b.stop = context.WithCancel(context.Background())
	a.indexing = b
	db := a.db
	b.work.Go(func() {
		for i, x := range list {
			e := db.addIndex(b.ctx, x)
			if b.ctx.Err() != nil {
				b.left = list[i:]
				return
			}
			if e != nil {
				log.Printf("Index for a new field: %v", e)
			}
		}
	})
}

// pauseIndexes stops the work on indexes and tells what is left of it.
func (a *Engine) pauseIndexes() []ownIndex {
	b := a.indexing
	if b == nil {
		return nil
	}
	b.stop()
	b.work.Wait()
	a.indexing = nil
	return b.left
}

// addIndex builds an index next to the work of others. One that was stopped
// halfway is there without being of use, so it goes first.
func (db *database) addIndex(ctx context.Context, x ownIndex) error {
	name := db.schema + q(x.name)
	var broken bool
	if e := db.QueryRowContext(ctx, "SELECT coalesce((SELECT NOT indisvalid FROM pg_index WHERE indexrelid=to_regclass($1)),false)", name).Scan(&broken); e != nil {
		return e
	}
	if broken {
		if _, e := db.ExecContext(ctx, "DROP INDEX CONCURRENTLY IF EXISTS "+name); e != nil {
			return e
		}
	}
	_, e := db.ExecContext(ctx, "CREATE INDEX CONCURRENTLY IF NOT EXISTS "+q(x.name)+" ON "+x.on)
	return e
}

// background is work that goes on next to the requests.
type background struct {
	ctx  context.Context
	stop context.CancelFunc
	work sync.WaitGroup
	left []ownIndex
}

// ownColumns adds the columns of new fields and drops those of deleted ones.
func (a *Engine) ownColumns(ctx context.Context, tx *sql.Tx, b *Engine) error {
	for _, r := range b.model {
		if a.resource(r.Route) == nil {
			// The other columns come below, once every table is there.
			if _, e := tx.ExecContext(ctx, "CREATE TABLE "+a.db.schema+q(r.Table)+" ("+q(r.prefix()+"_id")+" bigint PRIMARY KEY)"); e != nil {
				return e
			}
		}
	}
	for _, r := range b.model {
		was, is := Resource{Fields: []Field{*r.byKey("id")}}, b.physical(r)
		old := a.resource(r.Route)
		if old != nil {
			was = a.physical(*old)
		}
		table := a.db.schema + q(r.Table)
		for _, f := range is.Fields {
			if had := was.field(f.Name); had != nil {
				if had.Type != f.Type || had.Ref != f.Ref || had.Key != f.Key || had.Limit != f.Limit {
					return fmt.Errorf("%s keeps the kind it has", f.Label)
				}
				if e := a.uniqueColumn(ctx, tx, table, *had, f); e != nil {
					return e
				}
				continue
			}
			typ := map[string]string{"integer": "bigint", "string": "text", "number": "numeric", "boolean": "boolean", "date": "date"}[f.Type]
			if f.Limit > 0 {
				typ = fmt.Sprintf("varchar(%d)", f.Limit)
			}
			if old == nil && !f.Optional {
				typ += " NOT NULL"
			}
			if f.Ref != "" {
				typ += " REFERENCES " + a.db.schema + q(b.resource(f.Ref).Table) + " DEFERRABLE INITIALLY DEFERRED"
			}
			if f.Unique {
				typ += " UNIQUE"
			}
			if _, e := tx.ExecContext(ctx, "ALTER TABLE "+table+" ADD COLUMN "+q(f.Name)+" "+typ); e != nil {
				return e
			}
		}
		for _, f := range was.Fields {
			if is.field(f.Name) != nil {
				continue
			}
			if f.Own == nil || f.Own.Archived == "" {
				return fmt.Errorf("archive %s before you delete it", f.Label)
			}
			if _, e := tx.ExecContext(ctx, "ALTER TABLE "+table+" DROP COLUMN "+q(f.Name)); e != nil {
				return e
			}
			// The history does not remember what was deleted on purpose.
			if _, e := tx.ExecContext(ctx, "UPDATE "+a.db.schema+"record_changes SET body=body-$1::text WHERE resource=$2 AND body ? $1::text", f.Name, r.Route); e != nil {
				return e
			}
		}
	}
	for _, r := range a.model {
		if b.resource(r.Route) != nil {
			continue
		}
		var used bool
		table := a.db.schema + q(r.Table)
		if e := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM "+table+")").Scan(&used); e != nil {
			return e
		}
		if r.Own == nil || r.Own.Archived == "" || used {
			return fmt.Errorf("%s has records, so it stays in the archive", r.plural())
		}
		if _, e := tx.ExecContext(ctx, "DROP TABLE "+table); e != nil {
			return e
		}
	}
	return nil
}
func (b *Engine) rewriteColumn(ctx context.Context, tx *sql.Tx, c rewrite) error {
	r := b.physical(*b.resource(c.route))
	table, pk, col := b.db.schema+q(r.Table), q(r.prefix()+"_id"), q(c.field.Name)
	for _, x := range c.renames {
		done, e := tx.ExecContext(ctx, "UPDATE "+table+" SET "+col+"=$2 WHERE "+col+"=$1", x.From, x.To)
		if e != nil {
			return e
		}
		if n, _ := done.RowsAffected(); n > mostRewritten {
			return fmt.Errorf("more than %d records have the choice %s. Add a new choice instead, and close this one", mostRewritten, x.From)
		}
	}
	if !c.formula {
		return nil
	}
	for after := 0; ; {
		rows, e := tx.QueryContext(ctx, "SELECT row_to_json(t) FROM "+table+" t WHERE "+pk+">$1 ORDER BY "+pk+" LIMIT 5000", after)
		if e != nil {
			return e
		}
		var ids, values []string
		n := 0
		for rows.Next() {
			x, e := b.scanRecord(rows, r)
			if e != nil {
				rows.Close()
				return e
			}
			n++
			after = num(x["id"])
			if v, moved := c.of(b, &b.state, x); moved && v != nil {
				ids, values = append(ids, fmt.Sprint(after)), append(values, plain(v))
			} else if moved {
				ids, values = append(ids, fmt.Sprint(after)), append(values, "")
			}
		}
		rows.Close()
		if e = rows.Err(); e != nil {
			return e
		}
		if len(ids) > 0 {
			if _, e = tx.ExecContext(ctx, "UPDATE "+table+" t SET "+col+"=nullif(v.n,'')::numeric FROM (SELECT unnest(string_to_array($1,','))::bigint id,unnest(string_to_array($2,',')) n) v WHERE t."+pk+"=v.id", strings.Join(ids, ","), strings.Join(values, ",")); e != nil {
				return e
			}
		}
		if n < 5000 {
			return nil
		}
	}
}

// takeOwn uses definitions that are stored already, and reads the values that
// came with them.
func (a *Engine) takeOwn(ctx context.Context, b *Engine, id int64, changes []rewrite) error {
	for _, r := range a.model {
		if b.resource(r.Route) == nil {
			delete(a.state.Rows, r.Route)
		}
	}
	a.swap(b, id)
	for _, c := range changes {
		if h := a.state.far(c.route); h != nil {
			h.refresh()
			continue
		}
		r := a.resource(c.route)
		values := map[int]any{}
		if !c.removed {
			rows, e := a.db.QueryContext(ctx, "SELECT "+q(r.prefix()+"_id")+",to_jsonb("+q(c.field.Name)+")::text FROM "+a.db.schema+q(r.Table)+" WHERE "+q(c.field.Name)+" IS NOT NULL")
			if e != nil {
				return e
			}
			for rows.Next() {
				var id int
				var raw []byte
				var v any
				if e = rows.Scan(&id, &raw); e == nil {
					e = json.Unmarshal(raw, &v)
				}
				if e != nil {
					rows.Close()
					return e
				}
				values[id] = v
			}
			rows.Close()
			if e = rows.Err(); e != nil {
				return e
			}
		}
		list := slices.Clone(a.state.Rows[c.route])
		for i, x := range list {
			if v := values[num(x["id"])]; v != x[c.field.Key] {
				x = maps.Clone(x)
				if v == nil {
					delete(x, c.field.Key)
				} else {
					x[c.field.Key] = v
				}
				list[i] = x
			}
		}
		a.state.Rows[c.route] = list
	}
	a.state.ready()
	return nil
}

// refresh drops what is kept of a list, because its records changed.
func (h *far) refresh() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.young, h.old = nil, nil
	h.links, h.wide, h.held = nil, nil, 0
	h.told = nil
}

// changeOwn is what the page with these fields asks for.
func (a *Engine) changeOwn(in Row) (Row, error) {
	a = a.main()
	c := a.config.OwnFields
	if c == nil {
		return nil, missing
	}
	if a.follower() {
		return nil, fmt.Errorf("every company has the same fields. Change them in %s", *a.first.name.Load())
	}
	all := a.snapshotModel().own()
	own := all.Fields
	op, route, name := argString(in, "op"), argString(in, "resource"), argString(in, "field")
	at := -1
	if name != "" {
		for r, list := range own {
			if i := slices.IndexFunc(list, func(f Field) bool { return f.Name == name }); i >= 0 {
				route, at = r, i
			}
		}
		if at < 0 {
			return nil, missing
		}
	}
	r := a.resource(route)
	if r == nil || at < 0 && !a.takesOwn(route) {
		return nil, fmt.Errorf("choose which records the field is for")
	}
	list := slices.Clone(own[route])
	own[route] = list
	where := r.plural()
	message := ""
	switch op {
	case "add":
		f := Field{Optional: true, Own: &OwnField{Since: a.now().UTC().Format(time.RFC3339), By: a.actor.User}}
		if len(list) >= mostOwnFields {
			return nil, fmt.Errorf("%s have room for %d fields of your own, with the archived ones", where, mostOwnFields)
		}
		if e := a.describeOwn(r, &f, in, true); e != nil {
			return nil, e
		}
		own[route] = append(list, f)
		name, message = f.Name, "Add "+f.Label+" to "+where
		// The same field on other records as well, so that a value goes along
		// from one document to the next.
		for _, other := range wordsIn(in["also"]) {
			to := a.resource(other)
			if to == nil || other == route || !a.takesOwn(other) || f.Own.Kind == "formula" {
				return nil, fmt.Errorf("choose where else the field goes")
			}
			if len(own[other]) >= mostOwnFields {
				return nil, fmt.Errorf("%s have room for %d fields of your own, with the archived ones", to.plural(), mostOwnFields)
			}
			// Conditions are about fields that the other records may not have.
			alike := maps.Clone(in)
			for _, key := range []string{"when", "any", "depends", "allows"} {
				delete(alike, key)
			}
			if alike["needed"] == "when" {
				delete(alike, "needed")
			}
			g := Field{Optional: true, Own: &OwnField{Since: f.Own.Since, By: f.Own.By}}
			if e := a.describeOwn(to, &g, alike, true); e != nil {
				return nil, fmt.Errorf("%s: %w", to.plural(), e)
			}
			own[other] = append(slices.Clone(own[other]), g)
			if e := a.ownParts(own[other]); e != nil {
				return nil, e
			}
			message += ", " + inside(to.plural())
		}
	case "change":
		f := list[at]
		held, renamed := *f.Own, len(f.Own.Renames)
		f.Own = &held
		if f.Own.Archived != "" {
			return nil, fmt.Errorf("take %s back into use first", f.Label)
		}
		if e := a.describeOwn(r, &f, in, false); e != nil {
			return nil, e
		}
		list[at] = f
		message = "Change " + f.Label + " of " + where
		if f.Own.Kind == "choice" {
			followChoices(list, f, f.Own.Renames[renamed:])
		}
	case "archive", "restore", "delete":
		f := list[at]
		held := *f.Own
		f.Own = &held
		if uses := a.ownFormulas(route, f.Name); op == "archive" && len(uses) > 0 {
			return nil, fmt.Errorf("%s is part of the calculation of %s. Change that one first", f.Label, strings.Join(uses, " and "))
		}
		if uses := ruledBy(list, f.Name); op == "archive" && len(uses) > 0 {
			return nil, fmt.Errorf("%s decides about %s. Change the rules of that one first", f.Label, strings.Join(uses, " and "))
		}
		switch {
		case op == "archive" && held.Archived == "":
			f.Own.Archived = a.day(0)
			message = "Archive " + f.Label + " of " + where
		case op == "restore" && held.Archived != "":
			f.Own.Archived = ""
			if e := a.freeLabel(r, f.Label, f.Name); e != nil {
				return nil, e
			}
			if to := a.resource(f.Ref); to != nil && to.Own != nil && to.Own.Archived != "" {
				return nil, fmt.Errorf("%s links to %s. Take that list back into use first", f.Label, to.Own.Name)
			}
			message = "Take " + f.Label + " of " + where + " back into use"
		case op == "delete" && held.Archived != "":
			if argString(in, "sure") != f.Label {
				return nil, fmt.Errorf("write %s to delete it with everything people filled in", f.Label)
			}
			message = "Delete " + f.Label + " of " + where
		case op == "delete":
			return nil, fmt.Errorf("archive %s before you delete it", f.Label)
		default:
			return a.ownRow(route, f), nil
		}
		if list[at] = f; op == "delete" {
			own[route] = slices.Delete(list, at, at+1)
		}
	case "order":
		names := wordsIn(in["fields"])
		place := func(f Field) int {
			if i := slices.Index(names, f.Name); i >= 0 {
				return i
			}
			return len(names)
		}
		slices.SortStableFunc(list, func(x, y Field) int { return place(x) - place(y) })
		message = "Order the fields of " + where
	default:
		return nil, fmt.Errorf("expected add, change, order, archive, restore or delete")
	}
	if e := a.ownParts(own[route]); e != nil {
		return nil, e
	}
	if e := a.redefine(all, message); e != nil {
		return nil, e
	}
	for _, f := range a.snapshotModel().own().Fields[route] {
		if f.Name == name {
			return a.ownRow(route, f), nil
		}
	}
	return Row{"resource": route}, nil
}

// wordsIn reads a list from JSON, or one with commas from a form.
func wordsIn(v any) []string {
	var out []string
	switch x := v.(type) {
	case string:
		out = strings.Split(x, ",")
	case []any:
		for _, one := range x {
			out = append(out, fmt.Sprint(one))
		}
	case []string:
		out = slices.Clone(x)
	}
	for i := range out {
		out[i] = strings.TrimSpace(out[i])
	}
	return slices.DeleteFunc(out, func(s string) bool { return s == "" })
}

func (a *Engine) freeLabel(r *Resource, text, name string) error {
	for _, f := range r.Fields {
		if f.Name != name && strings.EqualFold(f.Label, text) {
			return fmt.Errorf("there is a field called %s already", f.Label)
		}
	}
	return nil
}

// describeOwn reads what somebody filled in about a field. What the input does
// not name stays as it is.
func (a *Engine) describeOwn(r *Resource, f *Field, in Row, fresh bool) error {
	o := f.Own
	text := func(key string, limit int, to *string) error {
		v, given := in[key]
		if !given {
			return nil
		}
		t, ok := v.(string)
		if t = strings.TrimSpace(t); !ok && v != nil || utf8.RuneCountInString(t) > limit || strings.ContainsFunc(t, unicode.IsControl) {
			return fmt.Errorf("the %s can have %d characters at most, on one line", key, limit)
		}
		*to = t
		return nil
	}
	flag := func(key string, to *bool) {
		if v, given := in[key]; given {
			*to = v == true || v == "true" || v == "on"
		}
	}
	for _, e := range []error{text("label", 60, &f.Label), text("description", 200, &f.Description), text("group", 60, &o.Group)} {
		if e != nil {
			return e
		}
	}
	if !strings.ContainsFunc(f.Label, func(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) }) || strings.ContainsAny(f.Label, "[]{}") {
		return fmt.Errorf("give the field a name, without brackets")
	}
	if e := a.freeLabel(r, f.Label, f.Name); e != nil {
		return e
	}
	flag("required", &o.Required)
	flag("unique", &f.Unique)
	flag("late", &o.Late)
	flag("listed", &o.Listed)
	flag("printed", &o.Printed)
	flag("limited", &o.Limited)
	flag("guarded", &o.Guarded)
	if fresh {
		flag("personal", &o.Personal)
		o.Kind = argString(in, "kind")
		k := kindOf(o.Kind)
		if k == nil {
			return fmt.Errorf("choose what kind of field it is")
		}
		f.Type, f.Limit, f.Pattern = k.typ, k.limit, k.pattern
		target := ""
		if o.Kind == "link" {
			f.Ref = argString(in, "to")
			if !slices.Contains(a.ownTargets(), f.Ref) {
				return fmt.Errorf("choose what the field links to")
			}
			if a.isShared(r.Route) && !a.isShared(f.Ref) {
				return fmt.Errorf("all companies share %s, and each has %s of its own. Link to something they share", inside(r.plural()), inside(a.labelOf(f.Ref)))
			}
			target = a.resource(f.Ref).prefix() + "_"
		}
		f.Key = a.ownKey(*r, target, f.Label)
		f.Name = r.prefix() + "_" + f.Key
	}
	if f.Description == "" {
		f.Description = f.Label
	}
	for key, to := range map[string]*[]string{"seen": &o.Seen, "changed": &o.Changed} {
		if v, given := in[key]; given {
			*to = wordsIn(v)
			for _, role := range *to {
				if _, known := a.config.Policies[role]; !known {
					return fmt.Errorf("there is no role %s", role)
				}
			}
		}
	}
	if !o.Limited {
		o.Seen = nil
	}
	if !o.Guarded {
		o.Changed = nil
	}
	if o.Kind == "amount" || o.Kind == "formula" && fresh {
		if unit := in["result"]; o.Kind == "amount" || unit != "number" {
			f.Unit = a.usualMoney()
		}
		if o.Kind == "amount" && f.Unit == "" {
			return fmt.Errorf("this application has no currency, so choose Number")
		}
	}
	f.Signed = f.money()
	if o.Kind == "choice" {
		if e := a.ownChoices(r, f, in); e != nil {
			return e
		}
	}
	if o.Kind == "formula" {
		o.Required, o.Late, o.Guarded, o.Changed = false, false, false, nil
		if v, given := in["formula"]; given {
			src, e := a.readFormula(r, f, fmt.Sprint(v))
			if e != nil {
				return e
			}
			f.Formula = src
			if e = a.ownMeasure(r, f); e != nil {
				return e
			}
		}
		if f.Formula == "" {
			return fmt.Errorf("write what to calculate, such as [Amount] * 2")
		}
		f.Managed = true
	}
	if a.isLine(r.Route) {
		// A line is open as long as its document is, and shows every field.
		if o.Late, o.Listed = false, false; f.Unique {
			return fmt.Errorf("a line cannot have a value that no other line has")
		}
	}
	return a.describeRules(r, f, in)
}

// plainName writes a label with small letters, digits and lines alone.
func plainName(text string, limit int) string {
	var b strings.Builder
	for _, c := range norm.NFD.String(strings.ToLower(text)) {
		switch {
		case c >= 'a' && c <= 'z' || c >= '0' && c <= '9':
			b.WriteRune(c)
		case !unicode.Is(unicode.Mn, c) && b.Len() > 0 && !strings.HasSuffix(b.String(), "_"):
			b.WriteByte('_')
		}
		if b.Len() >= limit {
			break
		}
	}
	return strings.Trim(b.String(), "_")
}

// ownKey makes a name for the API out of the label.
func (a *Engine) ownKey(r Resource, target, text string) string {
	base := cmp.Or(plainName(text, 28), "field")
	for n := 1; ; n++ {
		key := target + ownMark + base
		if n > 1 {
			key += fmt.Sprintf("_%d", n)
		}
		if target != "" {
			key += "_fk"
		}
		if !a.physical(r).hasKey(key) {
			return key
		}
	}
}

// usualMoney is the currency of amounts here.
func (a *Engine) usualMoney() string {
	if code := a.config.AccountingCurrency; code != "" {
		return code
	}
	for _, r := range a.model {
		for _, f := range r.Fields {
			if f.money() {
				return f.Unit
			}
		}
	}
	return ""
}

func (a *Engine) ownTargets() []string {
	c := a.config.OwnFields
	out := leaving(c.Resources, a.isLine)
	if len(c.Links) > 0 {
		out = c.Links
	}
	for _, r := range a.model {
		if r.Own != nil && r.Own.Archived == "" {
			out = append(slices.Clip(out), r.Route)
		}
	}
	return out
}

// ownChoices takes over the choices. Each can say what it was before. One that
// is left out is dropped when no record has it, and closed otherwise.
func (a *Engine) ownChoices(r *Resource, f *Field, in Row) error {
	v, given := in["choices"]
	if !given && len(f.Enum) > 0 {
		return nil
	}
	type choice struct{ now, was string }
	var list []choice
	switch x := v.(type) {
	case []any:
		for _, one := range x {
			if row, ok := one.(map[string]any); ok {
				list = append(list, choice{argString(row, "name"), argString(row, "was")})
			} else {
				list = append(list, choice{fmt.Sprint(one), ""})
			}
		}
	case string:
		for line := range strings.SplitSeq(x, "\n") {
			list = append(list, choice{line, ""})
		}
	}
	old, closed := f.Enum, f.Own.Closed
	var next []string
	f.Own.Closed, f.Own.Renames = nil, slices.Clone(f.Own.Renames)
	var renames []Rename
	for _, c := range list {
		if c.now = strings.Join(strings.Fields(c.now), " "); c.now == "" {
			continue
		}
		if utf8.RuneCountInString(c.now) > f.Limit || strings.ContainsFunc(c.now, unicode.IsControl) {
			return fmt.Errorf("a choice can have %d characters at most", f.Limit)
		}
		if slices.ContainsFunc(next, func(x string) bool { return strings.EqualFold(x, c.now) }) {
			return fmt.Errorf("the choice %s is there twice", c.now)
		}
		next = append(next, c.now)
		if c.was != "" && c.was != c.now {
			if !slices.Contains(old, c.was) {
				return fmt.Errorf("there is no choice %s", c.was)
			}
			renames = append(renames, Rename{c.was, c.now})
		}
	}
	if len(next) == 0 {
		return fmt.Errorf("write down at least one choice")
	}
	was := func(v string) bool { return slices.ContainsFunc(renames, func(x Rename) bool { return x.From == v }) }
	for _, x := range renames {
		// Two that change places would end up as one.
		if slices.Contains(old, x.To) && !was(x.To) && !slices.Contains(closed, x.To) || was(x.To) {
			return fmt.Errorf("the choice %s is there already. Rename that one first and save", x.To)
		}
	}
	for _, v := range old {
		if slices.Contains(next, v) || was(v) {
			continue
		}
		if len(a.state.where(r.Route, f.Key, v)) > 0 {
			next, f.Own.Closed = append(next, v), append(f.Own.Closed, v)
		}
	}
	if len(next) > mostOwnChoices {
		return fmt.Errorf("a field has room for %d choices. Longer lists are better as records of their own", mostOwnChoices)
	}
	f.Enum, f.Own.Renames = next, append(f.Own.Renames, renames...)
	return nil
}

var formulaLabel = regexp.MustCompile(`\[([^\[\]]*)\]`)

// ownInputs lists the numbers of a record that a calculation can use.
func (a *Engine) ownInputs(r *Resource) []Field {
	var out []Field
	for _, f := range r.Fields {
		if (numeric(&f) && f.Key != "id" && f.Key != "version" || f.Type == "boolean") && !f.protected() {
			out = append(out, f)
		}
	}
	return out
}

// readFormula turns [Amount] * 2 into the way the framework writes it.
func (a *Engine) readFormula(r *Resource, f *Field, text string) (string, error) {
	if utf8.RuneCountInString(text) > 500 {
		return "", fmt.Errorf("the calculation is too long")
	}
	var wrong error
	src := formulaLabel.ReplaceAllStringFunc(text, func(m string) string {
		word := strings.TrimSpace(m[1 : len(m)-1])
		for _, g := range a.ownInputs(r) {
			if g.Name != f.Name && (strings.EqualFold(g.Label, word) || g.Name == word) {
				return g.Name
			}
		}
		wrong = fmt.Errorf("there is no number called %s here", word)
		return "0"
	})
	if wrong != nil {
		return "", wrong
	}
	src = strings.NewReplacer("×", "*", "÷", "/", "–", "-", "−", "-").Replace(strings.Join(strings.Fields(src), " "))
	x, e := parseFormula(src)
	if e != nil {
		return "", fmt.Errorf("this calculation does not work: %w", errors.Unwrap(e))
	}
	allowed := map[string]bool{}
	for _, g := range a.ownInputs(r) {
		allowed[g.Name] = g.Name != f.Name
	}
	var unknown string
	fields := 0
	x.walk(func(n *formula) {
		if n.op == 'f' && allowed[n.name] {
			fields++
		} else if n.name != "" {
			unknown = n.name
		}
	})
	if unknown != "" {
		return "", fmt.Errorf("put the names of fields in brackets, such as [Amount]. %s is not one", unknown)
	}
	if fields == 0 {
		return "", fmt.Errorf("use at least one field, such as [Amount]")
	}
	return src, nil
}

// ownMeasure finds the currency of a calculation. Half of an invoice in euros
// is in euros as well.
func (a *Engine) ownMeasure(r *Resource, f *Field) error {
	x, e := parseFormula(f.Formula)
	if e != nil {
		return e
	}
	money := f.money()
	if money {
		f.Unit, f.CurrencyField = a.usualMoney(), ""
	}
	if a.checkMoney(r, f, x) == nil {
		return nil
	}
	units, e := a.measures(r, x)
	if e != nil {
		return fmt.Errorf("this calculation does not work: %w", e)
	}
	if !money {
		return fmt.Errorf("this calculation gives an amount of money, and the field holds a number")
	}
	for _, m := range units {
		for key := range m {
			if code, own := strings.CutPrefix(key, "@"); own && len(m) == 1 && m[key] == 1 {
				f.Unit, f.CurrencyField = "", code
				return nil
			}
		}
	}
	return fmt.Errorf("this calculation does not give an amount in one currency")
}

// ownParts refuses to use a calculation while a field that it needs is away.
func (a *Engine) ownParts(list []Field) error {
	for _, f := range list {
		for _, name := range append(tokenPattern.FindAllString(f.Formula, -1), f.Own.looksAt()...) {
			if i := slices.IndexFunc(list, func(g Field) bool { return g.Name == name }); f.Own.Archived == "" && i >= 0 && list[i].Own.Archived != "" {
				return fmt.Errorf("%s needs %s. Take that one back into use first", f.Label, list[i].Label)
			}
		}
	}
	return nil
}

// formulaText writes a calculation the way people read it.
func (a *Engine) formulaText(r *Resource, src string) string {
	return tokenPattern.ReplaceAllStringFunc(src, func(word string) string {
		if f := r.field(word); f != nil {
			return "[" + f.Label + "]"
		}
		return word
	})
}

// ownFormulas names the added fields that are worked out from this one.
func (a *Engine) ownFormulas(route, name string) []string {
	var out []string
	for _, f := range a.snapshotModel().own().Fields[route] {
		if f.Name != name && f.Own.Archived == "" && slices.Contains(tokenPattern.FindAllString(f.Formula, -1), name) {
			out = append(out, f.Label)
		}
	}
	return out
}

// ownRow describes a field to the page that manages it.
func (a *Engine) ownRow(route string, f Field) Row {
	o := f.Own
	r := a.resource(route)
	choices := []Row{}
	for _, v := range f.Enum {
		choices = append(choices, Row{"name": v, "closed": slices.Contains(o.Closed, v)})
	}
	out := Row{"field": f.Name, "resource": route, "label": f.Label, "description": f.Description, "kind": o.Kind, "kindLabel": kindOf(o.Kind).label,
		"group": o.Group, "required": o.Required, "late": o.Late, "listed": o.Listed, "printed": o.Printed, "personal": o.Personal,
		"limited": o.Limited, "seen": append([]string{}, o.Seen...), "guarded": o.Guarded, "changed": append([]string{}, o.Changed...),
		"choices": choices, "to": f.Ref, "unit": f.Unit, "archived": o.Archived, "since": o.Since, "by": a.userName(o.By), "addon": a.addonOf(o.Addon), "uses": append([]string{}, a.ownFormulas(route, f.Name)...),
		"unique": f.Unique, "when": append([]automationTest{}, o.When...), "any": o.Any, "depends": o.Depends, "allows": o.Allows, "lowest": o.Lowest, "highest": o.Highest, "rules": a.rulesInWords(r, f)}
	if f.Description == f.Label {
		out["description"] = ""
	}
	// Roles that miss a calculation because they miss a part of it.
	unseen := []string{}
	for _, role := range slices.Sorted(maps.Keys(a.config.Policies)) {
		if o.Archived == "" && o.sees(role) && slices.Contains(a.config.Policies[role].Hidden[route], f.Name) {
			unseen = append(unseen, role)
		}
	}
	out["unseen"] = unseen
	if f.Formula != "" {
		out["formula"] = a.formulaText(r, f.Formula)
	}
	views := 0
	if c := a.config.SavedViews; c != nil && a.resource(c.Resource) != nil {
		s := a.resource(c.Resource)
		for _, x := range a.state.all(c.Resource) {
			if x[s.field(c.Removed).Key] != true && strings.Contains(argString(x, s.field(c.Query).Key), f.Name) {
				views++
			}
		}
	}
	out["views"] = views
	// Counting in a list of millions takes longer than a page should.
	if a.state.far(route) == nil {
		n := 0
		for _, x := range a.state.all(route) {
			if x[f.Key] != nil {
				n++
			}
		}
		out["filled"] = n
	}
	return out
}

// ownList describes everything the page with these fields shows.
func (a *Engine) ownList(route string) Row {
	if a.policy != nil {
		return nil
	}
	a = a.full().asMade()
	c := a.config.OwnFields
	if c == nil {
		return nil
	}
	kinds, resources, inputs := []Row{}, []Row{}, []Row{}
	for _, k := range ownKinds {
		kinds = append(kinds, Row{"kind": k.name, "label": a.word(k.label), "about": a.say(k.about)})
	}
	own := a.snapshotModel().own().Fields
	names := slices.Clone(c.Resources)
	for _, r := range a.model {
		if r.Own != nil && r.Own.Archived == "" {
			names = append(names, r.Route)
		}
	}
	for _, name := range names {
		n := 0
		for _, f := range own[name] {
			if f.Own.Archived == "" {
				n++
			}
		}
		resources = append(resources, Row{"route": name, "fields": n, "of": a.config.Lines[name].Parent})
	}
	fields, away := []Row{}, []Row{}
	if r := a.resource(route); r != nil && a.takesOwn(route) {
		for _, f := range own[route] {
			if f.Own.Archived == "" {
				fields = append(fields, a.ownRow(route, f))
			} else {
				away = append(away, a.ownRow(route, f))
			}
		}
		for _, f := range a.ownInputs(r) {
			inputs = append(inputs, Row{"field": f.Name, "label": f.Label})
		}
	}
	// The order that puts a field one place higher.
	for i := 1; i < len(fields); i++ {
		names := []string{}
		for _, f := range fields {
			names = append(names, f["field"].(string))
		}
		names[i-1], names[i] = names[i], names[i-1]
		fields[i]["up"] = strings.Join(names, ",")
	}
	roles := []string{}
	for _, role := range slices.Sorted(maps.Keys(a.config.Policies)) {
		if p := a.config.Policies[role]; route != "" && p.sees(route) {
			roles = append(roles, role)
		}
	}
	first := ""
	if a.follower() {
		first = *a.first.name.Load()
	}
	// The lines of other documents, which can have the same field.
	alike := []string{}
	if a.isLine(route) {
		alike = leaving(a.config.OwnFields.Resources, func(name string) bool { return name == route || !a.isLine(name) || len(own[name]) >= mostOwnFields })
	}
	return Row{"kinds": kinds, "resources": resources, "fields": fields, "archived": away, "inputs": inputs, "targets": a.ownTargets(), "roles": roles, "first": first, "room": mostOwnFields - len(own[route]), "of": a.config.Lines[route].Parent, "alike": alike}
}

// ownHTTP lists the fields of an administrator and changes them.
func (a *Engine) ownHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if r.URL.Path != "/api/own-fields" || a.main().config.OwnFields == nil {
		return false
	}
	a.answerOwn(w, r, editor, func() any { return a.ownList(r.URL.Query().Get("resource")) }, a.changeOwn)
	return true
}

// ownForm reads the form of the page. A box that is not ticked sends nothing,
// so the form names the boxes it shows.
func ownForm(form url.Values) Row {
	in := Row{}
	for _, key := range form["_box"] {
		in[key] = form.Get(key) != ""
	}
	for _, key := range form["_list"] {
		in[key] = form[key]
	}
	if form.Has("choice") {
		list := []any{}
		for i, name := range form["choice"] {
			row := map[string]any{"name": name}
			if i < len(form["was"]) {
				row["was"] = form["was"][i]
			}
			list = append(list, row)
		}
		in["choices"] = list
	}
	if form.Has("_rules") {
		// The page keeps the rules of a field together as text.
		var rules Row
		if strictJSON([]byte(form.Get("_rules")), &rules) == nil {
			maps.Copy(in, rules)
		}
	}
	for _, key := range form["_map"] {
		// A choice for each of several things, such as what every role may do.
		values := map[string]any{}
		for name := range form {
			if of, found := strings.CutPrefix(name, key+"."); found {
				values[of] = form.Get(name)
				delete(form, name)
			}
		}
		in[key] = values
	}
	for key := range form {
		if _, done := in[key]; !done && key[0] != '_' && key != "choice" && key != "was" {
			in[key] = form.Get(key)
		}
	}
	return in
}

// ownOf lists the added fields of a record that the viewer sees, by heading.
func (v *view) ownOf(route string) []Row {
	r := v.a.resource(route)
	if r == nil {
		return nil
	}
	var out []Row
	for _, f := range r.Fields {
		if f.Own == nil {
			continue
		}
		i := slices.IndexFunc(out, func(g Row) bool { return g["name"] == f.Own.Group })
		if i < 0 {
			i = len(out)
			out = append(out, Row{"name": f.Own.Group, "fields": []Field{}})
		}
		out[i]["fields"] = append(out[i]["fields"].([]Field), f)
	}
	return out
}

// takes tells whether the viewer can fill in an added field, of a new record or
// of this one.
func (v *view) takes(route string, id any, f Field) bool {
	if f.Own == nil || f.Formula != "" || v.a.policy != nil && !f.Own.changes(v.a.actor.Role) {
		return false
	}
	if v.a.isLine(route) {
		// Whoever changes a document changes its lines.
		return true
	}
	if num(id) == 0 && parseID(plain(id)) == 0 {
		return v.a.mayWrite(route, false, v.a.policy == nil)
	}
	if v.editable(route, id) {
		return true
	}
	return f.Own.Late && v.a.mayWrite(route, true, v.a.policy == nil)
}

// openChoices lists what a person can pick, with the present value.
func openChoices(f Field, now any) []string {
	if f.Own == nil || len(f.Own.Closed) == 0 {
		return f.Enum
	}
	return slices.DeleteFunc(slices.Clone(f.Enum), func(v string) bool { return slices.Contains(f.Own.Closed, v) && v != now })
}
