package binnenkern

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"sync"
	"time"
)

type Rollup struct {
	Parent, Child, Foreign, Done, Due, Title, Link, Text, Date string
	Phase                                                      *Phase `json:"Phase,omitempty"`
}
type Phase struct {
	ParentField, Value, Marker string
	Stop                       []string `json:"Stop,omitempty"`
	Pending                    string   `json:"Pending,omitempty"`
}

func (p *Phase) active(parent, child Row) bool {
	return p == nil || !slices.Contains(p.Stop, argString(parent, p.ParentField)) && (parent[p.ParentField] == p.Value) == (child[p.Marker] != nil)
}

// Eligibility is evaluated against the parent even if it isn't visible to the child owner.
func (a *Engine) held(route string, x Row) bool {
	root := a
	if a.root != nil {
		root = a.root
	}
	c := a.config.Rollup
	if c == nil || c.Phase == nil || route != c.Child || x == nil {
		return false
	}
	return c.held(&root.state, x)
}
func (c *Rollup) held(s *State, x Row) bool {
	return x != nil && !c.Phase.active(s.find(c.Parent, num(x[c.Foreign])), x)
}

type Transition struct {
	Assign                               string `json:"Assign,omitempty"`
	Resource, Key, Value, Stamp, Require string
	Final                                bool
	// Clears empties more fields when the record leaves the value again, such
	// as the reason of a loss.
	Clears []string `json:"Clears,omitempty"`
}
type Topic struct {
	Choices                                 map[string]string `json:"Choices,omitempty"`
	Clarify                                 bool              `json:"Clarify,omitempty"`
	Title, Answer, Link, Tool, ScopedAnswer string
	Metric                                  string
	Collection, Group                       string
	Terms, Fields                           []string
	Resource, Scope                         string
	ResultFields, Coverage                  []string
}

func (a *Engine) transitions(s *State, r Resource, old, x Row) error {
	for _, t := range a.config.Transitions {
		if t.Resource != r.Route {
			continue
		}
		if t.Final && old[t.Key] == t.Value && (x[t.Key] != t.Value || x[t.Require] != old[t.Require]) {
			return fmt.Errorf("this decision is already final")
		}
		if x[t.Key] == old[t.Key] {
			continue
		}
		if x[t.Key] == t.Value {
			if t.Require != "" && x[t.Require] == nil {
				return fmt.Errorf("enter %s first", r.byKey(t.Require).Label)
			}
			if t.Assign != "" {
				x[t.Assign] = x[t.Require]
			}
			x[t.Stamp] = time.Now().UTC().Format(time.RFC3339Nano)
		} else {
			delete(x, t.Stamp)
			if old[t.Key] == t.Value {
				for _, key := range t.Clears {
					delete(x, key)
				}
			}
		}
	}
	for _, w := range a.creationRules(r.Route) {
		if old[w.Marker] == nil || old[w.ChildParent] == x[w.ChildParent] {
			continue
		}
		return fmt.Errorf("cannot reassign the parent of a linked record")
	}
	// An edit to an active projection writes through to its exact child, not a name match.
	if c := a.config.Rollup; c != nil && r.Route == c.Parent && old[c.Link] != nil {
		if s.find(c.Child, num(old[c.Link])) != nil && (x[c.Text] != old[c.Text] || x[c.Date] != old[c.Date]) {
			if x[c.Text] == nil || x[c.Date] == nil {
				return fmt.Errorf("complete the linked record to clear this value")
			}
			child := s.edit(c.Child, num(old[c.Link]))
			child[c.Title] = x[c.Text]
			child[c.Due] = x[c.Date]
			child["version"] = float64(num(child["version"]) + 1)
			s.event(*a.resource(c.Child), num(child["id"]), "Updated from linked record", "change")
		}
	}
	return nil
}
func (a *Engine) refreshLinks(s *State, initial bool) {
	c := a.config.Rollup
	if c == nil {
		return
	}
	// Only a parent that changed, or one whose child did, can point elsewhere.
	ids := map[int]bool{}
	if s.touched == nil || s.index == nil {
		for _, p := range s.Rows[c.Parent] {
			ids[num(p["id"])] = true
		}
	} else {
		maps.Copy(ids, s.touched[c.Parent])
		for id := range s.touched[c.Child] {
			for _, x := range []Row{s.index.find(c.Child, id), s.find(c.Child, id)} {
				if x[c.Foreign] != nil {
					ids[num(x[c.Foreign])] = true
				}
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		p := s.find(c.Parent, id)
		if p == nil {
			continue
		}
		var chosen Row
		for _, x := range s.where(c.Child, c.Foreign, float64(id)) {
			if x[c.Done] == true || !c.Phase.active(p, x) {
				continue
			}
			if chosen == nil || fmt.Sprint(x[c.Due]) < fmt.Sprint(chosen[c.Due]) || x[c.Due] == chosen[c.Due] && num(x["id"]) < num(chosen["id"]) {
				chosen = x
			}
		}
		if chosen == nil && p[c.Link] == nil {
			continue
		}
		// Preserve independent pre-existing instructions until explicitly linked.
		if p[c.Link] == nil && p[c.Text] != nil && chosen != nil && (p[c.Text] != chosen[c.Title] || p[c.Date] != nil && p[c.Date] != chosen[c.Due]) {
			continue
		}
		if p[c.Link] == chosen["id"] && p[c.Text] == chosen[c.Title] && p[c.Date] == chosen[c.Due] {
			continue
		}
		p = s.edit(c.Parent, id)
		p[c.Link], p[c.Text], p[c.Date] = chosen["id"], chosen[c.Title], chosen[c.Due]
		if !initial {
			if old := a.state.find(c.Parent, id); old != nil && old["version"] == p["version"] {
				p["version"] = float64(num(p["version"]) + 1)
			}
		}
	}
}

// Only editors may read free-text notes. Unlike public fields they can contain private details.
func (a *Engine) timeline(route string, id int) ([]Row, error) {
	r := a.resource(route)
	if r == nil || a.state.find(route, id) == nil {
		return nil, missing
	}
	out := []Row{}
	for _, e := range (&view{a: a}).activity(route, float64(id)) {
		x := maps.Clone(e)
		for _, src := range a.model {
			if src.Alias == e["kind"] {
				x["source"] = fmt.Sprintf("/%s/%d", src.Route, num(e["id"]))
			}
		}
		out = append(out, x)
	}
	return out, nil
}

var catalogZones sync.Map

func (a *Engine) location() *time.Location {
	if a.config.TimeZone == "" {
		return time.UTC
	}
	if v, ok := catalogZones.Load(a.config.TimeZone); ok {
		return v.(*time.Location)
	}
	loc, err := time.LoadLocation(a.config.TimeZone)
	if err != nil {
		return time.UTC
	}
	catalogZones.Store(a.config.TimeZone, loc)
	return loc
}
func (a *Engine) day(delta int) string {
	return time.Now().In(a.location()).AddDate(0, 0, delta).Format(time.DateOnly)
}

// Fiscal years are named for the year in which they begin.
func (a *Engine) quarterAt(d time.Time, offset int) string {
	m := time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1-max(1, a.config.FiscalStart)+3*offset, 0)
	return fmt.Sprintf("%04d-Q%d", m.Year(), int(m.Month()-1)/3+1)
}
func (a *Engine) quarter(offset int) string { return a.quarterAt(time.Now().In(a.location()), offset) }
func (a *Engine) localDate(value any) string {
	s := fmt.Sprint(value)
	if len(s) < 10 {
		return ""
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.In(a.location()).Format(time.DateOnly)
	}
	return s[:10]
}
func (a *Engine) periodOf(value any) string {
	d, e := time.Parse(time.DateOnly, a.localDate(value))
	if e != nil {
		return "unknown"
	}
	return a.quarterAt(d, 0)
}
func groupTotals(rows []Row, key, value string) []Row {
	totals := map[int]float64{}
	for _, x := range rows {
		n, _ := x[value].(float64)
		totals[num(x[key])] += n
	}
	var result []Row
	for k, n := range totals {
		result = append(result, Row{"id": k, "amount": n})
	}
	sort.Slice(result, func(i, j int) bool { return result[i]["amount"].(float64) > result[j]["amount"].(float64) })
	return result
}

// subtotals adds up a field for each different value of another, in the order
// the values first appear. A tax summary per rate is one.
func subtotals(rows []Row, key string, values ...string) []Row {
	var out []Row
	at := map[any]int{}
	for _, x := range rows {
		i, known := at[x[key]]
		if !known {
			i = len(out)
			at[x[key]] = i
			out = append(out, Row{key: x[key]})
		}
		for _, k := range values {
			sum, _ := out[i][k].(float64)
			n, _ := x[k].(float64)
			out[i][k] = sum + n
		}
	}
	return out
}
