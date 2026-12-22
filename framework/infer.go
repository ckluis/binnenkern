package binnenkern

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Infer gives a new required link a value in the records an earlier version
// saved. Match pairs fields of the linked record with fields of this one, such
// as the tax code with the rate that a line already has. When no record
// matches, one is added. Its texts in Add can name a matched field in braces.
type Infer struct {
	Match map[string]string `json:"match"`
	Add   Row               `json:"add,omitempty"`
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
			if f.Infer == nil {
				continue
			}
			to := a.resource(f.Ref)
			if to == nil || f.Optional || len(f.Infer.Match) == 0 {
				return fmt.Errorf("invalid inference for %s", f.Name)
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

func (a *Engine) infer(s *State) error {
	for i := range a.model {
		r := &a.model[i]
		for _, f := range r.Fields {
			if f.Infer == nil {
				continue
			}
			to := a.resource(f.Ref)
			var ids []int
			for _, x := range s.Rows[r.Route] {
				if x[f.Key] == nil {
					ids = append(ids, num(x["id"]))
				}
			}
			for _, id := range ids {
				x := s.find(r.Route, id)
				want := Row{}
				for theirs, own := range f.Infer.Match {
					v := x[r.field(own).Key]
					if v == nil {
						v = a.defaultFor(*r.field(own))
					}
					want[theirs] = v
				}
				if slices.Contains(slices.Collect(maps.Values(want)), nil) {
					continue
				}
				found := a.sameValues(s, to, want)
				if len(found) == 0 {
					if len(f.Infer.Add) == 0 {
						continue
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
					s.put(to.Route, made)
					found = []Row{made}
				}
				s.edit(r.Route, id)[f.Key] = found[0]["id"]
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
