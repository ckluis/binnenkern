package binnenkern

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// A record that is about another one, such as a document on a deal, tells what
// is in it. Tied keeps the first from everybody who cannot read the second,
// whatever their role shows them otherwise. Administrators see everything.

func (a *Engine) checkTied() error {
	for route, name := range a.config.Tied {
		r := a.resource(route)
		if r == nil || a.isLine(route) || a.isRoom(route) {
			return fmt.Errorf("invalid tied list %s", route)
		}
		if f := r.field(name); f == nil || !f.Any || f.protected() {
			return fmt.Errorf("%s needs a field for any record to be tied by", route)
		}
	}
	return nil
}

// tiedTo gives the field with the record that a list follows.
func (a *Engine) tiedTo(route string) *Field {
	name := a.config.Tied[route]
	if name == "" {
		return nil
	}
	return a.main().resource(route).field(name)
}

// follows refuses a record that would follow one that follows another itself.
func (a *Engine) follows(r Resource, x Row) error {
	f := a.tiedTo(r.Route)
	if f == nil || x[f.Key] == nil {
		return nil
	}
	if to, _ := splitRecord(x[f.Key]); a.config.Tied[to] != "" || slices.Contains(a.guarded(), to) || a.isLine(to) {
		return fmt.Errorf("%s: choose another kind of record", f.Label)
	}
	return nil
}

// tiedSQL is the same rule for PostgreSQL. It names every list that the role
// sees, each with the rules of the role.
func (a *Engine) tiedSQL(route, alias, rules string, bind func(any) string) string {
	f := a.tiedTo(route)
	if f == nil {
		return rules
	}
	at := alias + "." + q(f.Name)
	guarded := a.guarded()
	b := "(" + at + " IS NULL OR " + a.aboutSQL(at, func(route string) bool {
		return !a.isLine(route) && a.config.Tied[route] == "" && !slices.Contains(guarded, route)
	}, bind) + ")"
	if rules != "" {
		return "((" + rules + ") AND " + b + ")"
	}
	return b
}

// aboutSQL tells whether the role reads the record that a field for any record
// names. It goes through the lists that may be named and that the role sees.
func (a *Engine) aboutSQL(at string, may func(route string) bool, bind func(any) string) string {
	var b strings.Builder
	b.WriteString("CASE split_part(" + at + ",'/',1)")
	for i := range a.model {
		r := &a.model[i]
		if !may(r.Route) {
			continue
		}
		o := "tied" + strconv.Itoa(i)
		visible := a.ownerSQL(r, o, bind)
		if visible != "" {
			visible = " AND (" + visible + ")"
		}
		b.WriteString(" WHEN " + bind(r.Route) + " THEN EXISTS(SELECT FROM " + a.db.schema + q(r.Table) + " " + o + " WHERE " + o + "." + q(r.prefix()+"_id") + "=split_part(" + at + ",'/',2)::int" + visible + ")")
	}
	b.WriteString(" ELSE false END")
	return b.String()
}
