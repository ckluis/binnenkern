package binnenkern

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Presentation contains references only. Components own layout and interaction.
type Presentation struct {
	Title, State, Value, Due string
	Views                    []string
	// Columns orders the fields of a form or a line. Totals closes a document.
	Columns []string `json:"Columns,omitempty"`
	Totals  []string `json:"Totals,omitempty"`
	// List names the columns a list shows until a person picks others.
	List []string `json:"List,omitempty"`
}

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
			if f == nil || f.historyExcluded() || kind == "value" && f.CurrencyField != "" || kind == "state" && len(f.Enum) == 0 || kind == "value" && f.Type != "number" && f.Type != "integer" || kind == "due" && f.Type != "date" || kind == "title" && f.Type != "string" {
				return fmt.Errorf("invalid or protected %s field %s on %s", kind, k, route)
			}
		}
		for _, k := range slices.Concat(p.Columns, p.Totals, p.List) {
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
		if f := r.field(rule.Field); f == nil || f.protected() || f.historyExcluded() && rule.Op != "missing" {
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
		rows := v.rows(d.Resource)
		n := len(v.scope(rows, d.Resource, d.Scope))
		out = append(out, Row{"name": name, "node": "quality:" + name, "resource": d.Resource, "label": d.Label, "severity": d.Severity, "owner": d.Owner, "count": n, "population": len(rows), "remedy": d.Remedy, "link": a.reportLink(d.Resource, url.Values{"scope": {d.Scope}}), "revision": a.state.Revision, "catalog": a.version})
	}
	return out
}
func (a *Engine) qualityReport() []Row { return a.quality(&view{a: a, cache: map[string][]Row{}}) }

func (r Resource) noun() string {
	if f := r.field(r.prefix() + "_id"); f != nil && strings.HasSuffix(f.Label, " ID") {
		return strings.TrimSuffix(f.Label, " ID")
	}
	return label(strings.TrimSuffix(r.Route, "s"))
}
func (a *Engine) recordTitle(r Resource, x Row) string {
	k := a.config.Presentation[r.Route].Title
	if k == "" {
		k = r.prefix() + "_name"
	}
	if f := r.field(k); f != nil && (!f.historyExcluded() || a.policy != nil && f.personal() && !f.Private) {
		if s := strings.TrimSpace(argString(x, f.Key)); s != "" && s != "[masked]" && s != "[withheld]" && s != "[redacted]" {
			return s
		}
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
			text = label(text)
		case p.Value:
			if n, ok := x[f.Key].(float64); ok && f.Unit != "" {
				text = a.display(f.Unit, n)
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
