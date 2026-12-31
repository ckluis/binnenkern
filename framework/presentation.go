package binnenkern

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Presentation contains references only. Components own layout and interaction.
type Presentation struct {
	Title, State, Value, Due string
	// Named puts the title together from fields in braces, such as
	// "{bin_prd_fk} in {bin_whs_fk}". A link gives the title of its record.
	Named string `json:"Named,omitempty"`
	Views []string
	// Columns orders the fields of a form or a line. Totals closes a document.
	Columns []string `json:"Columns,omitempty"`
	Totals  []string `json:"Totals,omitempty"`
	// List names the columns a list shows until a person picks others.
	List []string `json:"List,omitempty"`
	// First names the columns that come first where a list shows each record as
	// a card, on a narrow screen: the heading, and then what matters most.
	First []string `json:"First,omitempty"`
	// Party links to who a record is about, such as the customer of an invoice.
	// The command menu finds the record by that name too. With several links,
	// separated by commas, any of them counts.
	Party string `json:"Party,omitempty"`
	// Page names another page with the same number, for roles that cannot open
	// the page of the record itself. For a customer it can show what they owe.
	Page string `json:"Page,omitempty"`
	// Actions orders the buttons of a record: the usual next step first and
	// what ends the work last. Any that are missing here come after these.
	Actions []string `json:"Actions,omitempty"`
	// Quick names the few fields that are enough to add a record from a field
	// that asks for one, without leaving the form.
	Quick []string `json:"Quick,omitempty"`
	// Short names the fields a form for a new record starts with. The page puts
	// the others under More.
	Short []string `json:"Short,omitempty"`
	// Day and Until name the first and the last day of a record in a calendar.
	// Without them the calendar goes by Due, or by the first day of List.
	Day   string `json:"Day,omitempty"`
	Until string `json:"Until,omitempty"`
	// Inline names the fields that people change where they see them, in a list
	// or on the page of the record. Asks gives, for a choice of such a field,
	// the action that takes it there because more has to be known first.
	Inline []string                     `json:"Inline,omitempty"`
	Asks   map[string]map[string]string `json:"Asks,omitempty"`
	// Keys gives a field of Inline a letter. In a list, on a board and on the
	// page of a record that letter opens the choices, for all picked rows at
	// once. Usual lists the numbers that are offered for a field, such as the
	// sizes a team estimates in.
	Keys  map[string]string    `json:"Keys,omitempty"`
	Usual map[string][]float64 `json:"Usual,omitempty"`
	// Unasked names the fields that no form asks for, because an action sets
	// them. Later are those that only the form of an existing record has.
	Unasked []string `json:"Unasked,omitempty"`
	Later   []string `json:"Later,omitempty"`
}

var namedField = regexp.MustCompile(`\{([a-z][a-zA-Z0-9_]*)\}`)

// Scope names the existing concept whose members need review.
type Quality struct {
	Resource, Scope, Label, Owner, Severity, Remedy string
}

func (a *Engine) validateSemantics() error {
	if a.config.TimeZone != "" {
		if _, err := time.LoadLocation(a.config.TimeZone); err != nil || a.config.TimeZone == "Local" {
			return fmt.Errorf("use an IANA time zone")
		}
	}
	if a.config.FiscalStart < 0 || a.config.FiscalStart > 12 {
		return fmt.Errorf("invalid fiscal start month")
	}
	for route, p := range a.config.Presentation {
		r := a.resource(route)
		if r == nil {
			return fmt.Errorf("unknown presentation resource %s", route)
		}
		for kind, k := range map[string]string{"title": p.Title, "state": p.State, "value": p.Value, "due": p.Due} {
			if k == "" {
				continue
			}
			f := r.field(k)
			if f == nil || f.historyExcluded() || kind == "state" && len(f.Enum) == 0 || kind == "value" && f.Type != "number" && f.Type != "integer" || kind == "due" && f.Type != "date" || kind == "title" && f.Type != "string" {
				return fmt.Errorf("invalid or protected %s field %s on %s", kind, k, route)
			}
		}
		for _, k := range []string{p.Day, p.Until} {
			if f := r.field(k); k != "" && a.policy == nil && (f == nil || f.kind() != "date" || f.Private || f.historyExcluded()) || p.Until != "" && (p.Day == "" || p.Day == p.Until) {
				return fmt.Errorf("invalid day %s on %s", k, route)
			}
		}
		if err := a.validQuick(r, p.Quick); err != nil {
			return err
		}
		if err := a.validShort(r, p.Short); err != nil {
			return err
		}
		for _, k := range slices.Concat(p.Unasked, p.Later) {
			if a.policy == nil && r.field(k) == nil {
				return fmt.Errorf("no field %s on %s to leave out of its form", k, route)
			}
		}
		if err := a.validKeys(r, p); err != nil {
			return err
		}
		if err := a.validInline(r, p); err != nil {
			return err
		}
		for _, name := range p.Actions {
			if a.config.Actions[name].Resource != route {
				return fmt.Errorf("no action %s for %s", name, route)
			}
		}
		if p.Page != "" && !a.hasPage(p.Page, "[id].html") {
			return fmt.Errorf("no page %s for a record of %s", p.Page, route)
		}
		for _, k := range choices(p.Party) {
			if f := r.field(k); p.Party != "" && (f == nil || f.Ref == "" || f.Ref == route || f.historyExcluded()) {
				return fmt.Errorf("invalid or protected party %s of %s", k, route)
			}
		}
		for _, m := range namedField.FindAllStringSubmatch(p.Named, -1) {
			if f := r.field(m[1]); f == nil || f.historyExcluded() || f.Ref == route {
				return fmt.Errorf("invalid or protected field %s in the title of %s", m[1], route)
			}
		}
		for _, k := range slices.Concat(p.Columns, p.Totals, p.List, p.First) {
			if f := r.field(k); f == nil || f.Private {
				return fmt.Errorf("invalid or protected column %s on %s", k, route)
			}
		}
		for _, k := range p.Totals {
			if !numeric(r.field(k)) {
				return fmt.Errorf("total %s on %s is not an amount", k, route)
			}
		}
		for _, scope := range p.Views {
			if !a.publicScope(route, scope) {
				return fmt.Errorf("invalid or protected presentation view %s.%s", route, scope)
			}
		}
	}
	for name, d := range a.config.Quality {
		_, role := a.config.Policies[d.Owner]
		if !ident.MatchString(name) || !a.publicScope(d.Resource, d.Scope) || d.Label == "" || d.Remedy == "" || (!role && d.Owner != "admin") || !slices.Contains([]string{"warning", "critical"}, d.Severity) {
			return fmt.Errorf("invalid quality definition %s", name)
		}
	}
	return nil
}
func (a *Engine) publicScope(route, scope string) bool {
	r := a.resource(route)
	rules := a.config.Views[route][scope]
	if r == nil || len(rules) == 0 {
		return false
	}
	for _, rule := range rules {
		if f := r.field(rule.Field); f == nil || f.protected() || f.historyExcluded() && rule.Op != "missing" && rule.Op != "present" {
			return false
		}
	}
	return true
}
func (a *Engine) visibleQuality(d Quality) bool {
	return a.publicScope(d.Resource, d.Scope) && (a.policy == nil || a.actor.Role == d.Owner)
}

func (a *Engine) quality(v *view) []Row {
	out := []Row{}
	for _, name := range slices.Sorted(maps.Keys(a.config.Quality)) {
		d := a.config.Quality[name]
		if !a.visibleQuality(d) {
			continue
		}
		rows := v.listOf(d.Resource)
		n, _ := length(v.scopeOf(rows, d.Resource, d.Scope))
		population, _ := length(rows)
		out = append(out, Row{"name": name, "node": "quality:" + name, "resource": d.Resource, "label": d.Label, "severity": d.Severity, "owner": d.Owner, "count": n, "population": population, "remedy": d.Remedy, "link": a.reportLink(d.Resource, url.Values{"scope": {d.Scope}}), "revision": a.state.Revision, "catalog": a.version})
	}
	return out
}
func (a *Engine) qualityReport() []Row { return a.quality(&view{a: a, cache: map[string][]Row{}}) }

// tells whether a view can answer the caller. The rule of a view can use a field
// that a role does not see. Without that field the view would have the wrong
// records, and the right ones would tell what is in the field. So such a view is
// not there for that role.
func (a *Engine) tells(route, scope string) bool {
	if a.policy == nil {
		return true
	}
	r, main := a.resource(route), a.main()
	full := main.resource(route)
	for _, rule := range a.config.Views[route][scope] {
		if full != nil && main.finds(full, rule.Field) && (r == nil || !a.finds(r, rule.Field)) {
			return false
		}
	}
	return true
}

// viewsOf are the views that a list shows as tabs to the caller.
func (a *Engine) viewsOf(route string) []string {
	return slices.DeleteFunc(slices.Clone(a.config.Presentation[route].Views), func(scope string) bool { return !a.tells(route, scope) })
}

// toldViews are the names of all views of a list that the caller can use.
func (a *Engine) toldViews(route string) []string {
	return slices.DeleteFunc(sortedKeys(a.config.Views[route]), func(scope string) bool { return !a.tells(route, scope) })
}

// errUntold is for an old link to a view that the caller has not got.
var errUntold = errors.New("this view uses something that is not shown to you")

// presented is how a page shows records. The lines of a document have the fields
// of an administrator as well, before the amount that closes a line.
func (a *Engine) presented(route string) Presentation {
	p := a.config.Presentation[route]
	p.Views = a.viewsOf(route)
	r := a.resource(route)
	if r == nil || !a.isLine(route) || len(p.Columns) == 0 {
		return p
	}
	var own []string
	for _, f := range r.Fields {
		if f.Own != nil {
			own = append(own, f.Name)
		}
	}
	if at := len(p.Columns); len(own) > 0 {
		if last := r.field(p.Columns[at-1]); last != nil && (last.Formula != "" || last.Derived) {
			at--
		}
		p.Columns = slices.Insert(slices.Clone(p.Columns), at, own...)
	}
	return p
}

func (r Resource) noun() string {
	if f := r.field(r.prefix() + "_id"); f != nil && strings.HasSuffix(f.Label, " ID") {
		return strings.TrimSuffix(f.Label, " ID")
	}
	if r.Own != nil {
		return r.Own.One
	}
	return label(strings.TrimSuffix(r.Route, "s"))
}
func (a *Engine) recordTitle(r Resource, x Row) string { return a.titleFor(r, x, a.policy != nil) }

// refusing says which record a refusal is about. A record that is called by a
// secret code stays unnamed, because the code itself is worth something.
func (a *Engine) refusing(r Resource, x Row, e error) error {
	for _, f := range r.Fields {
		if isCode(f, f.Default) {
			return e
		}
	}
	return fmt.Errorf("%s: %w", a.recordTitle(r, x), e)
}

// readTitle is the title on a page. Whoever reads the page as an administrator
// sees the same names there as in the record itself. What is kept, sent or
// logged uses recordTitle, which leaves personal names out.
func (a *Engine) readTitle(r Resource, x Row) string { return a.titleFor(r, x, true) }

func (a *Engine) titleFor(r Resource, x Row, reader bool) string {
	if a.actor.Support != nil {
		// Whoever asks, support reads a title from its own masked copy.
		if x = a.state.find(r.Route, num(x["id"])); x == nil {
			return "[masked]"
		}
	}
	if peers := a.peersOf(r.Route, x); peers != nil && a.actor.User > 0 {
		return a.directName(peers)
	}
	if pattern := a.config.Presentation[r.Route].Named; pattern != "" {
		// With nothing between them, the first field that is filled in names it.
		known, either, first := true, namedField.ReplaceAllString(pattern, "") == "", ""
		text := namedField.ReplaceAllStringFunc(pattern, func(m string) string {
			f := r.field(m[1 : len(m)-1])
			if f == nil {
				known = false
				return ""
			}
			v := x[f.Key]
			if to := a.resource(f.Ref); f.Ref != "" && to != nil && v != nil {
				if y := a.state.find(f.Ref, num(v)); y != nil {
					v = a.titleFor(*to, y, reader)
				} else {
					v = nil
				}
			}
			known = known && v != nil
			if v != nil && first == "" {
				first = plain(v)
			}
			return plain(v)
		})
		if either && first != "" {
			return first
		}
		if known {
			return text
		}
	}
	k := a.config.Presentation[r.Route].Title
	if k == "" {
		k = r.prefix() + "_name"
	}
	if f := r.field(k); f != nil && !a.closed(*f) && (!f.historyExcluded() || reader && f.personal() && !f.Private) {
		if s := strings.TrimSpace(argString(x, f.Key)); s != "" && s != "[masked]" && s != "[withheld]" && s != "[redacted]" {
			return s
		}
	}
	if a.actor.Support != nil {
		return numberOf(&r, num(x["id"]))
	}
	return fmt.Sprintf("%s #%d", r.noun(), num(x["id"]))
}
func (a *Engine) highlights(r Resource, x Row) []Row {
	p := a.config.Presentation[r.Route]
	out := []Row{}
	for _, key := range []string{p.State, p.Value, p.Due} {
		if key == "" {
			continue
		}
		f := r.field(key)
		if f == nil || f.historyExcluded() || x[f.Key] == nil {
			continue
		}
		text := fmt.Sprint(x[f.Key])
		switch key {
		case p.State:
			text = a.word(text)
		case p.Value:
			if n, ok := x[f.Key].(float64); ok && f.money() {
				text = a.display(a.in(r, *f, x).Unit, n)
			}
		}
		kind := "due"
		if key == p.State {
			kind = "state"
		} else if key == p.Value {
			kind = "value"
		}
		out = append(out, Row{"label": f.Label, "value": text, "kind": kind})
	}
	return out
}
func humanName(s string) string { return label(strings.ReplaceAll(s, "_", " ")) }

// actionsOf lists the actions of a resource in the order people use them.
func (a *Engine) actionsOf(route string) []string {
	order := a.config.Presentation[route].Actions
	var out, rest []string
	for _, name := range slices.Sorted(maps.Keys(a.config.Actions)) {
		if a.config.Actions[name].Resource != route {
			continue
		}
		if slices.Contains(order, name) {
			out = append(out, name)
		} else {
			rest = append(rest, name)
		}
	}
	slices.SortFunc(out, func(x, y string) int { return slices.Index(order, x) - slices.Index(order, y) })
	return append(out, rest...)
}
