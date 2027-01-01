package binnenkern

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

//go:embed layouts.js
var layoutsJS string

// Layout is how an administrator arranged the form and the page of a record.
// A field that it does not name, such as one from a later version of the
// application, comes last.
type Layout struct {
	Parts []LayoutPart `json:"parts,omitempty"`
	// Short names the fields that the form for a new record starts with. The
	// others wait under More. Without it the form shows everything.
	Short []string `json:"short,omitempty"`
	// Away lists what a role does not see at all, not in a list or an export
	// either.
	Away map[string][]string `json:"away,omitempty"`
}
type LayoutPart struct {
	Name   string   `json:"name,omitempty"`
	Fields []string `json:"fields"`
}

func (l Layout) empty() bool { return len(l.Parts)+len(l.Short)+len(l.Away) == 0 }

const mostLayoutParts = 30

// asked tells whether the form of a record asks for a field at some point.
func (a *Engine) asked(r *Resource, f Field) bool {
	return f.Key != "id" && f.Key != "version" && !f.Managed && !f.Derived && f.Formula == "" && !f.Private && !slices.Contains(a.config.Presentation[r.Route].Unasked, f.Name)
}

// needed names the fields that nobody can save a new record without.
func (a *Engine) needed(r *Resource) []string {
	var out []string
	for _, f := range r.Fields {
		if a.asked(r, f) && (f.Own == nil && !f.Optional && f.Default == nil && f.From == "" || f.Own != nil && f.Own.Required) {
			out = append(out, f.Name)
		}
	}
	return out
}

// arranged gives the parts of a form or a record in the chosen order. Without a
// layout the fields stand as the application has them, and added ones under
// their own headings.
func (a *Engine) arranged(r *Resource, l Layout) []LayoutPart {
	p := a.config.Presentation[r.Route]
	var parts []LayoutPart
	seen := map[string]bool{}
	may := func(name string) bool {
		f := r.field(name)
		if f == nil || seen[name] || f.Formula == "" && !a.asked(r, *f) || f.Formula != "" && f.Own == nil {
			return false
		}
		seen[name] = true
		return true
	}
	for _, part := range l.Parts {
		part.Fields = slices.DeleteFunc(slices.Clone(part.Fields), func(name string) bool { return !may(name) })
		parts = append(parts, part)
	}
	first, last := len(parts) == 0, len(parts)-1
	if first {
		parts = append(parts, LayoutPart{})
	}
	if first && r.Own != nil {
		// The name comes first in an own list, and what every list has last.
		for _, f := range r.Fields {
			if f.Key == "name" || f.Own != nil && f.Own.Group == "" {
				if may(f.Name) {
					parts[0].Fields = append(parts[0].Fields, f.Name)
				}
			}
		}
	}
	var rest []string
	if len(p.Columns) > 0 {
		// The form asks for these alone.
		rest = p.Columns
	} else {
		rest = slices.Clone(p.Short)
		for _, f := range r.Fields {
			rest = append(rest, f.Name)
		}
	}
	for _, name := range rest {
		if f := r.field(name); f != nil && f.Own == nil && may(name) {
			at := &parts[0]
			if !first {
				at = &parts[len(parts)-1]
			}
			at.Fields = append(at.Fields, name)
		}
	}
	for _, f := range r.Fields {
		if f.Own == nil || !may(f.Name) {
			continue
		}
		i := slices.IndexFunc(parts, func(x LayoutPart) bool { return x.Name == f.Own.Group })
		if i < 0 && f.Own.Group == "" && !first {
			i = last
		}
		if i < 0 || first && i == 0 {
			i = len(parts)
			parts = append(parts, LayoutPart{Name: f.Own.Group})
			if first && f.Own.Group == "" {
				parts[i].Name = "More"
			}
			if j := slices.IndexFunc(parts[:i], func(x LayoutPart) bool { return x.Name == parts[i].Name }); j >= 0 {
				parts, i = parts[:i], j
			}
		}
		parts[i].Fields = append(parts[i].Fields, f.Name)
	}
	return slices.DeleteFunc(parts, func(x LayoutPart) bool { return len(x.Fields) == 0 })
}

// draft is a layout that an administrator is trying out. It travels in the
// address of the preview, and nobody else sees it.
func (v *view) draft() (Layout, bool) {
	text := v.args.Get("_layout")
	if text == "" || v.a.policy != nil {
		return Layout{}, false
	}
	var l Layout
	return l, strictJSON([]byte(text), &l) == nil
}

// laid is the layout that a page uses, if there is one.
func (v *view) laid(route string) (Layout, bool) {
	if l, trying := v.draft(); trying {
		return l, true
	}
	l, ok := v.a.config.Layouts[route]
	return l, ok
}

// laidOut tells whether an administrator arranged a kind of record, so its page
// can follow that and not its own order.
func (v *view) laidOut(route string) bool {
	_, ok := v.laid(route)
	return ok
}

// recordParts gives the fields of a record under their headings, for a page that
// shows all of them. Added fields are among them.
func (v *view) recordParts(route string) []Row {
	r := v.a.resource(route)
	if r == nil {
		return nil
	}
	l, _ := v.laid(route)
	var out []Row
	for _, part := range v.a.arranged(r, l) {
		fields := []Field{}
		for _, name := range part.Fields {
			fields = append(fields, *r.field(name))
		}
		out = append(out, Row{"name": part.Name, "fields": fields})
	}
	return out
}

// placedParts gives the parts of one record that an administrator arranged, with
// the fields that have something to show or can change. The title is not among
// them, nor are the names in without, which the page shows in a place of its own.
func (v *view) placedParts(route string, id any, without string) []Row {
	r := v.a.resource(route)
	if r == nil || !v.laidOut(route) {
		return nil
	}
	raw := v.a.state.find(route, idIn(id))
	if raw == nil {
		return nil
	}
	x := v.a.context(*r, raw, 0)
	may, not := strings.Fields(v.edits(route, idIn(id))), strings.Fields(without)
	title := v.a.config.Presentation[route].Title
	var out []Row
	for _, part := range v.recordParts(route) {
		fields := slices.DeleteFunc(part["fields"].([]Field), func(f Field) bool {
			if f.Key == "name" || f.Name == title || slices.Contains(not, f.Name) || f.Ref != "" && v.a.resource(f.Ref) == nil {
				return true
			}
			value := x[f.Name]
			return (value == nil || plain(value) == "") && !slices.Contains(may, f.Name)
		})
		if len(fields) > 0 {
			out = append(out, Row{"name": part["name"], "fields": fields})
		}
	}
	return out
}

// changeLayout is what the page about forms asks for.
func (a *Engine) changeLayout(in Row) (Row, error) {
	a = a.main()
	if a.config.OwnFields == nil {
		return nil, missing
	}
	if a.follower() {
		return nil, fmt.Errorf("every company has the same forms. Change them in %s", *a.first.name.Load())
	}
	route := argString(in, "resource")
	r := a.resource(route)
	if r == nil || !a.takesOwn(route) || a.isLine(route) {
		return nil, fmt.Errorf("choose which form to change")
	}
	own := a.snapshotModel().own()
	message := "Change the form of " + inside(r.plural())
	switch argString(in, "op") {
	case "save":
		text, ok := in["layout"].(string)
		if !ok {
			text = string(encode(in["layout"]))
		}
		var l Layout
		if e := strictJSON([]byte(text), &l); e != nil {
			return nil, fmt.Errorf("a layout has parts, short and away")
		}
		l, e := a.tidyLayout(r, l)
		if e != nil {
			return nil, e
		}
		if own.Layouts[route] = l; l.empty() {
			delete(own.Layouts, route)
		}
	case "reset":
		delete(own.Layouts, route)
		message = "Give " + inside(r.plural()) + " the usual form again"
	default:
		return nil, fmt.Errorf("expected save or reset")
	}
	if bytesEqual(own.Layouts[route], a.config.Layouts[route]) {
		return a.layoutRow(route, ""), nil
	}
	if e := a.redefine(own, message); e != nil {
		return nil, e
	}
	return a.layoutRow(route, ""), nil
}

func bytesEqual(x, y any) bool { return string(encode(x)) == string(encode(y)) }

// tidyLayout checks a layout. What a new record needs is always at the start of
// its form.
func (a *Engine) tidyLayout(r *Resource, l Layout) (Layout, error) {
	if len(l.Parts) > mostLayoutParts {
		return l, fmt.Errorf("a form has room for %d headings", mostLayoutParts)
	}
	asks := a.arranged(r, Layout{})
	known := func(name string) *Field {
		if slices.ContainsFunc(asks, func(p LayoutPart) bool { return slices.Contains(p.Fields, name) }) {
			return r.field(name)
		}
		return nil
	}
	seen := map[string]bool{}
	for i := range l.Parts {
		p := &l.Parts[i]
		p.Name = strings.Join(strings.Fields(p.Name), " ")
		if utf8.RuneCountInString(p.Name) > 60 || strings.ContainsFunc(p.Name, unicode.IsControl) {
			return l, fmt.Errorf("a heading can have 60 characters at most")
		}
		for _, name := range p.Fields {
			if known(name) == nil || seen[name] {
				return l, fmt.Errorf("the form has no field %s, or has it twice", name)
			}
			seen[name] = true
		}
	}
	l.Parts = slices.DeleteFunc(l.Parts, func(p LayoutPart) bool { return len(p.Fields) == 0 })
	if len(l.Short) > 0 {
		for _, name := range l.Short {
			if f := known(name); f == nil || f.Formula != "" {
				return l, fmt.Errorf("a new record cannot start with %s", name)
			}
		}
		for _, name := range a.needed(r) {
			if !slices.Contains(l.Short, name) {
				l.Short = append(l.Short, name)
			}
		}
	}
	for role, names := range l.Away {
		p, there := a.config.Policies[role]
		if !there || !p.sees(r.Route) {
			return l, fmt.Errorf("the role %s does not see %s", role, inside(r.plural()))
		}
		for _, name := range names {
			f := known(name)
			if f == nil {
				return l, fmt.Errorf("the form has no field %s", name)
			}
			if why := a.keepsSeeing(r, *f, role, p); why != "" {
				return l, fmt.Errorf("%s cannot do without %s, because %s", label(role), f.Label, why)
			}
		}
		if slices.Sort(names); len(names) == 0 {
			delete(l.Away, role)
			continue
		}
		l.Away[role] = slices.Compact(names)
	}
	return l, nil
}

// keepsSeeing tells why a role has to see a field.
func (a *Engine) keepsSeeing(r *Resource, f Field, role string, p Policy) string {
	show := a.config.Presentation[r.Route]
	switch {
	case f.Key == "name" || show.Title == f.Name || strings.Contains(show.Named, "{"+f.Name+"}"):
		return "it is the name of the record"
	case show.State == f.Name:
		return "it is the state of the record"
	case p.Owner[r.Route] == f.Name || p.Near[r.Route].Field == f.Name:
		return "it says which records are theirs"
	case slices.Contains(p.Create, r.Route) && slices.Contains(a.needed(r), f.Name):
		return "they cannot add a record then"
	}
	uses := func(route, view string) bool {
		return route == r.Route && slices.ContainsFunc(a.config.Views[route][view], func(rule Condition) bool { return rule.Field == f.Name })
	}
	if slices.ContainsFunc(strings.Fields(p.Only[r.Route]), func(view string) bool { return uses(r.Route, view) }) {
		return "it says which records they see"
	}
	for _, name := range p.Actions {
		if d := a.config.Actions[name]; d.Resource == r.Route && (uses(r.Route, d.Scope) || slices.Contains(d.Inputs, f.Name) || d.Require[f.Name] != nil) {
			return "they need it to " + inside(a.caption(d, name))
		}
	}
	return ""
}

// layoutRow describes a form to the page that changes it. The text is a layout
// that is tried out.
func (a *Engine) layoutRow(route, text string) Row {
	if a.policy != nil || a.main().config.OwnFields == nil {
		return nil
	}
	a = a.full().asMade()
	resources := []Row{}
	for _, name := range leaving(a.config.OwnFields.Resources, a.isLine) {
		_, changed := a.config.Layouts[name]
		resources = append(resources, Row{"route": name, "changed": changed})
	}
	for _, r := range a.model {
		if r.Own != nil && r.Own.Archived == "" {
			_, changed := a.config.Layouts[r.Route]
			resources = append(resources, Row{"route": r.Route, "changed": changed})
		}
	}
	first := ""
	if a.follower() {
		first = *a.first.name.Load()
	}
	out := Row{"resources": resources, "first": first, "changed": false, "parts": []Row{}, "roles": []string{}, "resource": route}
	r := a.resource(route)
	if r == nil || !a.takesOwn(route) || a.isLine(route) {
		return out
	}
	l, changed := a.config.Layouts[route]
	if text != "" {
		var next Layout
		if strictJSON([]byte(text), &next) == nil {
			l = next
		}
	}
	short := l.Short
	if !changed && text == "" {
		short = a.config.Presentation[route].Short
		if len(short) > 0 {
			for _, f := range r.Fields {
				if f.Own != nil && f.Formula == "" {
					short = append(slices.Clip(short), f.Name)
				}
			}
		}
	}
	roles := []string{}
	for _, role := range slices.Sorted(maps.Keys(a.config.Policies)) {
		if p := a.config.Policies[role]; p.sees(route) {
			roles = append(roles, role)
		}
	}
	needed := a.needed(r)
	parts := []Row{}
	for _, part := range a.arranged(r, l) {
		fields := []Row{}
		for _, name := range part.Fields {
			f := r.field(name)
			away, never, keeps := []string{}, []string{}, []string{}
			for _, role := range roles {
				p := a.config.Policies[role]
				switch {
				case slices.Contains(l.Away[role], name):
					away = append(away, role)
				case slices.Contains(p.Hidden[route], name) && !slices.Contains(a.config.Layouts[route].Away[role], name):
					never = append(never, role)
				case a.keepsSeeing(r, *f, role, p) != "":
					keeps = append(keeps, role)
				}
			}
			fields = append(fields, Row{"field": name, "label": f.Label, "own": f.Own != nil, "needed": slices.Contains(needed, name), "calculated": f.Formula != "", "later": slices.Contains(a.config.Presentation[route].Later, name),
				"short": len(short) == 0 || slices.Contains(short, name) || slices.Contains(needed, name), "away": away, "never": never, "keeps": keeps})
		}
		parts = append(parts, Row{"name": part.Name, "fields": fields})
	}
	out["changed"], out["parts"], out["roles"], out["lines"] = changed, parts, roles, len(a.linesOf(route)) > 0
	return out
}

// OwnVersion is what an administrator had made at some moment, for a store in a
// file. PostgreSQL keeps every version of the definitions already.
type OwnVersion struct {
	ID      int    `json:"id"`
	At      string `json:"at,omitempty"`
	By      string `json:"by,omitempty"`
	Message string `json:"message"`
	Custom  custom `json:"custom"`
}

// mostOwnVersions is how many of them a file keeps, and a page shows.
const mostOwnVersions = 30

// remember adds a version to the store in a file.
func (s *State) remember(before, after custom, at, by, message string) {
	past := slices.Clone(s.Past)
	if len(past) == 0 {
		past = append(past, OwnVersion{ID: 1, Message: "Before the first change", Custom: before})
	}
	past = append(past, OwnVersion{ID: past[len(past)-1].ID + 1, At: at, By: by, Message: message, Custom: after})
	// Files that wait in the catalogue are kept once. Going back needs only
	// those in use.
	for i := range past {
		past[i].Custom.Addons = withoutOffers(past[i].Custom.Addons)
	}
	s.Past = past[max(0, len(past)-mostOwnVersions):]
}

// ownVersions lists what an administrator can go back to, newest first.
func (a *Engine) ownVersions() []Row {
	out := []Row{}
	if a.policy != nil || a.main().config.OwnFields == nil {
		return out
	}
	a = a.full()
	if a.db == nil {
		for i, x := range slices.Backward(a.state.Past) {
			out = append(out, Row{"id": x.ID, "at": x.At, "by": x.By, "message": x.Message, "now": i == len(a.state.Past)-1})
		}
		return out
	}
	list, e := a.history()
	if e != nil {
		return out
	}
	for _, x := range list[:min(len(list), mostOwnVersions)] {
		by := fmt.Sprint(x["author"])
		if by == "cli" || by == "bootstrap" || by == "companies" {
			by = ""
		}
		out = append(out, Row{"id": x["id"], "at": x["created"], "by": by, "message": x["message"], "now": x["id"] == a.version})
	}
	return out
}

// restoreOwn brings back the fields, lists and forms of an earlier version. What
// was added since then goes into the archive, so nothing that people filled in
// is lost. What was deleted since then stays deleted.
func (a *Engine) restoreOwn(in Row) (Row, error) {
	a = a.main()
	if a.config.OwnFields == nil {
		return nil, missing
	}
	if a.follower() {
		return nil, fmt.Errorf("every company has the same lists and forms. Change them in %s", *a.first.name.Load())
	}
	id := idIn(in["version"])
	var then custom
	when := ""
	if a.db != nil {
		s, e := a.versionSnapshot(int64(id))
		if e != nil {
			return nil, missing
		}
		then = s.own()
	} else {
		i := slices.IndexFunc(a.state.Past, func(x OwnVersion) bool { return x.ID == id })
		if i < 0 {
			return nil, missing
		}
		then = a.state.Past[i].Custom
	}
	for _, x := range a.ownVersions() {
		if fmt.Sprint(x["id"]) == fmt.Sprint(id) {
			when = fmt.Sprint(x["message"])
		}
	}
	now := a.snapshotModel().own()
	next := a.mixed(now, then)
	if next.same(now) {
		return Row{"version": id, "changed": false}, nil
	}
	if e := a.redefine(next, "Go back to: "+when); e != nil {
		return nil, e
	}
	return Row{"version": id, "changed": true}, nil
}

// mixed is an earlier version with what came later put away.
func (a *Engine) mixed(now, then custom) custom {
	// The copies share nothing with what is stored.
	var old custom
	json.Unmarshal(encode(then), &old)
	next := custom{Fields: map[string][]Field{}, Layouts: old.Layouts, Designs: old.Designs, Addons: map[string]Addon{}}
	today := a.day(0)
	for key, x := range now.Addons {
		if y := old.Addons[key]; y.Used != nil || x.Used == nil {
			// The file that was added since is in the catalogue again.
			if y.Offer = cmp.Or(x.Offer, y.Offer); y.Offer == nil && x.Used != nil && y.Used.Version < x.Used.Version {
				y.Offer = x.Used
			}
			x = y
		} else if x.active() {
			// Its lists and fields go away below, and can come back.
			x.Removed = today
		}
		next.Addons[key] = x
	}
	for _, r := range now.Lists {
		o := *r.Own
		if i := slices.IndexFunc(old.Lists, func(x Resource) bool { return x.Route == r.Route }); i >= 0 {
			shared := o.Shared
			o = *old.Lists[i].Own
			o.Shared = shared
			r.Fields = old.Lists[i].Fields
		} else if o.Archived == "" {
			o.Archived = today
		}
		r.Own = &o
		next.Lists = append(next.Lists, r)
	}
	at := func(r Resource) int {
		if i := slices.IndexFunc(old.Lists, func(x Resource) bool { return x.Route == r.Route }); i >= 0 {
			return i
		}
		return len(old.Lists)
	}
	slices.SortStableFunc(next.Lists, func(x, y Resource) int { return at(x) - at(y) })
	for route, list := range now.Fields {
		var fields []Field
		for _, f := range list {
			o := *f.Own
			f.Own = &o
			if i := slices.IndexFunc(old.Fields[route], func(x Field) bool { return x.Name == f.Name }); i >= 0 {
				g := old.Fields[route][i]
				own := *g.Own
				g.Own = &own
				// Records have the choices of now.
				g.Enum, g.Own.Closed, g.Own.Renames, g.Unit, g.CurrencyField = f.Enum, o.Closed, o.Renames, f.Unit, f.CurrencyField
				f = g
			} else if o.Archived == "" {
				f.Own.Archived = today
			}
			fields = append(fields, f)
		}
		order := func(f Field) int {
			if i := slices.IndexFunc(old.Fields[route], func(x Field) bool { return x.Name == f.Name }); i >= 0 {
				return i
			}
			return len(old.Fields[route])
		}
		slices.SortStableFunc(fields, func(x, y Field) int { return order(x) - order(y) })
		next.Fields[route] = fields
	}
	return next
}

// ownNow is when a change of an administrator was made.
func (a *Engine) ownNow() string { return a.now().UTC().Format(time.RFC3339) }

func withoutOffers(all map[string]Addon) map[string]Addon {
	if len(all) == 0 {
		return nil
	}
	out := map[string]Addon{}
	for key, x := range all {
		x.Offer = nil
		out[key] = x
	}
	return out
}
