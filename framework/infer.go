package binnenkern

import (
	"fmt"
	"slices"
	"strings"
)

// Infer gives a new required link a value in the records an earlier version
// saved. Match pairs fields of the linked record with fields of this one, such
// as the tax code with the rate that a line already has. When no record
// matches, one is added. Its texts in Add can name a matched field in braces.
//
// With Always the link is also kept in every later write. It follows the
// fields it matches, such as the stock record of a product in a warehouse. If
// names a yes/no field, and the link is empty while that is no.
type Infer struct {
	Match  map[string]string `json:"match"`
	Add    Row               `json:"add,omitempty"`
	Always bool              `json:"always,omitempty"`
	If     string            `json:"if,omitempty"`
}

func (a *Engine) checkInfer() error {
	for i := range a.model {
		r := &a.model[i]
		for _, f := range r.Fields {
			for _, k := range f.Within {
				if g := r.field(k); g == nil || g.protected() || f.protected() || f.Unique {
					return fmt.Errorf("%s cannot be unique within %s", f.Name, k)
				}
			}
			if f.Derived && (f.Managed || f.Formula != "" || f.Key == "id" || f.Key == "version") {
				return fmt.Errorf("%s cannot be derived", f.Name)
			}
			if e := a.checkLinks(r, f); e != nil {
				return e
			}
			if f.Infer == nil {
				continue
			}
			to := a.resource(f.Ref)
			if to == nil || f.Optional && !f.Infer.Always || len(f.Infer.Match) == 0 {
				return fmt.Errorf("invalid inference for %s", f.Name)
			}
			if f.Infer.Always {
				if !f.Derived || f.From != "" || f.Default != nil || a.isLine(to.Route) || slices.ContainsFunc(to.Fields, func(f Field) bool { return f.Infer != nil && f.Infer.Always }) {
					return fmt.Errorf("invalid inference for %s", f.Name)
				}
				for _, own := range f.Infer.Match {
					if g := r.field(own); g != nil && g.Formula != "" {
						return fmt.Errorf("%s cannot follow a calculated value", f.Name)
					}
				}
			}
			if k := f.Infer.If; k != "" {
				if g := r.field(k); !f.Infer.Always || !f.Optional || g == nil || g.Type != "boolean" || g.protected() {
					return fmt.Errorf("invalid inference for %s", f.Name)
				}
			}
			for theirs, own := range f.Infer.Match {
				x, y := to.field(theirs), r.field(own)
				if x == nil || y == nil || x.Type != y.Type || x.Ref != y.Ref || x.protected() || y.protected() {
					return fmt.Errorf("invalid inference for %s", f.Name)
				}
			}
			for k, v := range f.Infer.Add {
				if x := to.field(k); x == nil || !x.check(v) || f.Infer.Match[k] != "" {
					return fmt.Errorf("invalid inference for %s", f.Name)
				}
			}
		}
	}
	return nil
}

// checkLinks verifies the rules a link can carry.
func (a *Engine) checkLinks(r *Resource, f Field) error {
	if f.Fits != "" && (f.Ref == "" || a.config.Views[f.Ref][f.Fits] == nil) {
		return fmt.Errorf("%s names unknown view %s", f.Name, f.Fits)
	}
	if f.Differs != "" {
		if g := r.field(f.Differs); f.Ref == "" || g == nil || g.Ref != f.Ref || g.Name == f.Name {
			return fmt.Errorf("%s cannot differ from %s", f.Name, f.Differs)
		}
	}
	if f.Cleared && (!f.Optional || !a.isLine(f.Ref)) {
		return fmt.Errorf("%s cannot be cleared", f.Name)
	}
	return nil
}

// fitting refuses a link to a record that its field is not meant for. Values
// from before a rule existed stay.
func (a *Engine) fitting(s *State, r Resource, before, x Row) error {
	for _, f := range r.Fields {
		if f.Differs != "" && x[f.Key] != nil {
			if g := r.field(f.Differs); x[f.Key] == x[g.Key] {
				return fmt.Errorf("%s and %s have to be different", g.Label, strings.ToLower(f.Label))
			}
		}
		if f.Fits == "" || x[f.Key] == nil || x[f.Key] == before[f.Key] {
			continue
		}
		if to := s.find(f.Ref, num(x[f.Key])); to != nil && !a.eligible(Action{Resource: f.Ref, Scope: f.Fits}, to) {
			return fmt.Errorf("%s cannot be used as %s", a.recordTitle(*a.resource(f.Ref), to), strings.ToLower(f.Label))
		}
	}
	return nil
}

// keep sets a link that follows other fields of the record.
func (a *Engine) keep(s *State, r Resource, f Field, before, x Row, create bool) {
	moved := create || x[f.Key] == nil
	keys := []string{}
	if f.Infer.If != "" {
		keys = append(keys, r.field(f.Infer.If).Key)
	}
	for _, own := range f.Infer.Match {
		keys = append(keys, r.field(own).Key)
	}
	for _, k := range keys {
		moved = moved || before[k] != x[k]
	}
	if !moved {
		return
	}
	x[f.Key] = nil
	if to := a.kept(s, r, f, x); to != nil {
		x[f.Key] = to["id"]
	}
}

// kept finds the record an inferred link belongs to, and adds it when there is
// none.
func (a *Engine) kept(s *State, r Resource, f Field, x Row) Row {
	known := func(name string) any {
		g := *r.field(name)
		v := x[g.Key]
		if v == nil {
			v = a.inherited(*s, r, g, x)
		}
		if v == nil {
			v = a.defaultFor(g)
		}
		return v
	}
	if f.Infer.If != "" && known(f.Infer.If) != true {
		return nil
	}
	to, want := a.resource(f.Ref), Row{}
	for theirs, own := range f.Infer.Match {
		if want[theirs] = known(own); want[theirs] == nil {
			return nil
		}
	}
	if found := a.sameValues(s, to, want); len(found) > 0 {
		return found[0]
	}
	if len(f.Infer.Add) == 0 && !f.Infer.Always {
		return nil
	}
	made := Row{"id": float64(max(s.Sequences[to.Route], s.last(to.Route)) + 1), "version": 1.0}
	for k, v := range want {
		made[to.field(k).Key] = v
	}
	for k, v := range f.Infer.Add {
		if text, ok := v.(string); ok {
			for theirs, value := range want {
				text = strings.ReplaceAll(text, "{"+theirs+"}", plain(value))
			}
			v = text
		}
		made[to.field(k).Key] = v
	}
	if f.Infer.Always {
		a.fill(s, *to, Row{}, made, Row{}, true)
		// A new record has nothing to add up, so its totals are zero.
		_, _ = a.calculate(s, *to, made)
	}
	s.put(to.Route, made)
	return made
}

func (a *Engine) infer(s *State) error {
	for i := range a.model {
		r := &a.model[i]
		for _, f := range r.Fields {
			if f.Infer == nil {
				continue
			}
			var ids []int
			for _, x := range s.Rows[r.Route] {
				if x[f.Key] == nil {
					ids = append(ids, num(x["id"]))
				}
			}
			for _, id := range ids {
				if to := a.kept(s, *r, f, s.find(r.Route, id)); to != nil {
					s.edit(r.Route, id)[f.Key] = to["id"]
				}
			}
		}
	}
	return nil
}

// sources lists where a copied value can come from, in order.
func (f Field) sources() []string {
	if f.From == "" {
		return nil
	}
	out := strings.Split(f.From, ",")
	for i := range out {
		out[i] = strings.TrimSpace(out[i])
	}
	return out
}

// copied reads one source of a copied value, such as "sol_prd_fk.prd_price".
func (a *Engine) copied(s State, r Resource, from string, x Row) any {
	link, key, _ := strings.Cut(from, ".")
	via := r.field(link)
	row := s.find(via.Ref, num(x[via.Key]))
	if row == nil {
		return nil
	}
	return row[a.resource(via.Ref).field(key).Key]
}

// givenByRules refuses a value that only the rules of the application set.
func givenByRules(r Resource, in Row) error {
	for k := range in {
		if f := r.field(k); f != nil && f.Derived {
			return fmt.Errorf("%s is set by the application", f.Label)
		}
	}
	return nil
}

// passOn hands a value of a document to the lines that copy it, unless a
// line was given its own.
func (a *Engine) passOn(s *State, r Resource, before, x Row) (bool, error) {
	moved := false
	for _, route := range a.linesOf(r.Route) {
		child := *a.resource(route)
		link := a.config.Lines[route].Link
		for _, f := range child.Fields {
			key := ""
			for _, from := range f.sources() {
				if via, k, _ := strings.Cut(from, "."); via == link {
					key = r.field(k).Key
				}
			}
			if key == "" || before[key] == x[key] {
				continue
			}
			for _, line := range slices.Clone(a.lineRows(*s, route, num(x["id"]))) {
				value := func(parent Row) any {
					for _, from := range f.sources() {
						if via, _, _ := strings.Cut(from, "."); via == link {
							if parent[key] != nil {
								return parent[key]
							}
						} else if v := a.copied(*s, child, from, line); v != nil {
							return v
						}
					}
					return f.Default
				}
				old, next := value(before), value(x)
				if line[f.Key] != nil && line[f.Key] != old || next == nil || line[f.Key] == next {
					continue
				}
				if _, e := a.applyOperation(s, child, num(line["id"]), Row{f.Name: next, child.prefix() + "_version": line["version"]}, false, "@lines"); e != nil {
					return moved, e
				}
				moved = true
			}
		}
	}
	return moved, nil
}
