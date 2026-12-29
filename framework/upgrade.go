package binnenkern

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// An updated application opens the records an earlier version saved. A new
// required field takes its value from the record it copies from, or from its
// default. New formulas are calculated, and records the definitions rely on
// are added. Nothing a person entered is changed.

// upgrade returns the state as the current model needs it. Its touched records
// are the ones that changed. With all set, every formula is calculated again,
// because an earlier version may have used another one.
func (a *Engine) upgrade(old State, all bool) (State, error) { return a.work(old, all, nil) }

// current is upgrade for the contents of a file. Every formula is calculated
// again when the definitions are not the ones that the file was saved with.
func (a *Engine) current(old State) (State, error) {
	old.ready()
	now := a.snapshotModel().digest()
	s, e := a.upgrade(old, old.Worked != now)
	if e != nil {
		return old, e
	}
	s.crowds, s.Worked = nil, now
	if len(s.touched) > 0 {
		s.Revision++
	}
	return s, nil
}

// work is upgrade for all records, or only for those that people saved while
// the change was prepared.
func (a *Engine) work(old State, all bool, some *rework) (State, error) {
	s := old.clone()
	if s.index == nil {
		s.index = &index{rows: old.Rows}
	}
	s.crowds = map[string]*crowd{}
	if some != nil {
		some.restore(&s)
		s.only = some.only
	}
	a.freeWords(&s)
	if e := a.addRecords(&s); e != nil {
		return old, e
	}
	// Documents from before keep the day they were due, so their parts are laid
	// out before any plan is filled in.
	if e := a.settled(&s, true, true, false); e != nil {
		return old, e
	}
	if e := a.infer(&s); e != nil {
		return old, e
	}
	if e := a.fillRequired(&s); e != nil {
		return old, e
	}
	a.adoptBills(&s)
	a.sameStages(&s)
	a.rest(&s)
	all = all || len(s.touched) > 0
	for _, r := range a.model {
		for _, f := range r.Fields {
			// A calculation of an administrator is empty when it does not work out.
			all = all || f.Formula != "" && f.Own == nil && slices.ContainsFunc(s.all(r.Route), func(x Row) bool { return x[f.Key] == nil })
		}
	}
	if all {
		if e := a.recalculate(&s); e != nil {
			return old, e
		}
	}
	if some != nil {
		if e := a.passAlong(&s, some); e != nil {
			return old, e
		}
		if e := a.settle(&s, false, true); e != nil {
			return old, e
		}
	}
	if e := a.settle(&s, true, true); e != nil {
		return old, e
	}
	if a.aside != nil && some == nil && s.laid > 0 {
		a.putAway(&s)
	}
	for route, ids := range s.touched {
		for id := range ids {
			if x := s.before(route, id); x != nil {
				s.edit(route, id)["version"] = float64(num(x["version"]) + 1)
			}
		}
	}
	return s, nil
}

// addRecords adds the records in the definitions that do not exist yet.
func (a *Engine) addRecords(s *State) error {
	for _, r := range a.model {
		for _, given := range a.config.Records[r.Route] {
			id := num(given[r.prefix()+"_id"])
			if _, known := a.listed(s, r, given); known {
				continue
			}
			x := Row{"version": 1.0}
			for name, v := range given {
				x[r.field(name).Key] = v
			}
			if s.find(r.Route, id) != nil {
				// Somebody made a record with this number before the app had one.
				id = max(s.Sequences[r.Route], s.last(r.Route)) + 1
				x["id"] = float64(id)
			}
			for _, f := range r.Fields {
				// The same goes for a value that no two records share.
				if text, ok := x[f.Key].(string); ok && f.Unique && !f.Derived {
					x[f.Key] = spare(text, func(v string) bool { return len(s.where(r.Route, f.Key, v)) > 0 })
				}
			}
			s.put(r.Route, x)
		}
	}
	return nil
}

// spare gives a text a number when it is taken, such as rate_2 or Gift card 2.
func spare(text string, taken func(string) bool) string {
	out, join := text, "_"
	if strings.Contains(text, " ") {
		join = " "
	}
	for n := 2; taken(out); n++ {
		out = fmt.Sprintf("%s%s%d", text, join, n)
	}
	return out
}

// freeWords gives a rule another short name when the application now uses its
// name for something else, such as a new total. The rules that use it, and the
// ones kept on documents, take the new name along.
func (a *Engine) freeWords(s *State) {
	for _, name := range slices.Sorted(maps.Keys(a.config.Rulebooks)) {
		b := a.config.Rulebooks[name]
		rules, lines := a.resource(b.Rules.Resource), a.resource(b.Lines.Resource)
		code, rule := rules.field(b.Rules.Code).Key, rules.field(b.Rules.Rule).Key
		for _, x := range slices.Clone(s.all(rules.Route)) {
			word := argString(x, code)
			if word == "" || b.Names[word] == "" && b.Totals[word] == "" {
				continue
			}
			free := spare(word, func(v string) bool {
				return b.Names[v] != "" || b.Totals[v] != "" || len(s.where(rules.Route, code, v)) > 0
			})
			used := regexp.MustCompile(`\b` + regexp.QuoteMeta(word) + `\b`)
			swap := func(route, key string, is func(string) bool) {
				for _, y := range slices.Clone(s.all(route)) {
					if text := argString(y, key); is(text) {
						s.edit(route, num(y["id"]))[key] = used.ReplaceAllLiteralString(text, free)
					}
				}
			}
			s.edit(rules.Route, num(x["id"]))[code] = free
			swap(rules.Route, rule, used.MatchString)
			if b.Lines.Shown != "" {
				swap(lines.Route, lines.field(b.Lines.Shown).Key, used.MatchString)
			}
			if own := b.Lines.Keeps[b.Rules.Code]; own != "" {
				swap(lines.Route, lines.field(own).Key, func(v string) bool { return v == word })
			}
		}
	}
}

// listed finds the saved record that a record in the definitions stands for. A
// derived field with a unique value tells which one it is, since nobody else can
// write that. Without such a field it is the number.
func (a *Engine) listed(s *State, r Resource, given Row) (Row, bool) {
	for _, f := range r.Fields {
		if v := given[f.Name]; v != nil && f.Derived && f.Unique {
			if rows := s.where(r.Route, f.Key, v); len(rows) > 0 {
				return rows[0], true
			}
			return nil, false
		}
	}
	x := s.find(r.Route, num(given[r.prefix()+"_id"]))
	return x, x != nil
}
func (a *Engine) checkRecords() error {
	for route, rows := range a.config.Records {
		r := a.resource(route)
		if r == nil {
			return fmt.Errorf("Records names unknown resource %s", route)
		}
		seen := map[int]bool{}
		for _, x := range rows {
			id := num(x[r.prefix()+"_id"])
			if id < 1 || seen[id] {
				return fmt.Errorf("each record in Records.%s needs its own %s_id", route, r.prefix())
			}
			seen[id] = true
			for name, v := range x {
				f := r.field(name)
				if f == nil || f.Name != name || f.Key == "version" || f.Formula != "" || f.protected() || !f.check(v) {
					return fmt.Errorf("invalid %s in Records.%s", name, route)
				}
			}
		}
	}
	return nil
}

// fillRequired repeats because a value can come from a record that is itself
// missing it, such as a line that copies a new field of its product.
func (a *Engine) fillRequired(s *State) error {
	for round := 0; ; round++ {
		if round == 100 {
			return cmp.Or(a.repeated(s), errors.New("saved records do not settle"))
		}
		filled, short := false, map[string]int{}
		for _, r := range a.model {
			for _, f := range r.Fields {
				if f.Optional || f.Formula != "" {
					continue
				}
				for id := range rested(a, s, a.near(s, r.Route, a.lacking(s, r, f))) {
					v := a.inherited(*s, r, f, s.find(r.Route, id))
					if v == nil {
						// A listed record knows its own value better than the default does.
						for _, given := range a.config.Records[r.Route] {
							if x, known := a.listed(s, r, given); known && num(x["id"]) == id {
								v = given[f.Name]
							}
						}
					}
					if v == nil && f.Was != "" {
						v = a.earlier(r, f, s.find(r.Route, id))
					}
					if v == nil && f.Rate != "" && a.currencyOf(r, f.Rate, s.find(r.Route, id)) == a.config.AccountingCurrency {
						v = 1.0
					}
					if v == nil && f.Default != nil && f.From == "" {
						v = a.defaultFor(f)
					}
					if v == nil {
						short[f.Name]++
						continue
					}
					s.edit(r.Route, id)[f.Key] = v
					filled = true
				}
			}
		}
		if len(short) == 0 {
			a.catchUp(s)
			a.wind(s)
			return nil
		}
		if filled {
			continue
		}
		// What is left copies from nothing. Use the default then.
		for _, r := range a.model {
			for _, f := range r.Fields {
				if short[f.Name] == 0 {
					continue
				}
				if a.defaultFor(f) == nil {
					return fmt.Errorf("%d saved %s have no %s. Give the field a default, or make it optional", short[f.Name], r.Route, f.Name)
				}
				for id := range rested(a, s, a.near(s, r.Route, a.lacking(s, r, f))) {
					s.edit(r.Route, id)[f.Key] = a.defaultFor(f)
				}
			}
		}
	}
}

// earlier gives a saved record the value it had in another field, before the
// application told the two apart. An amount moves within one currency only.
func (a *Engine) earlier(r Resource, f Field, x Row) any {
	src := *r.field(f.Was)
	if a.in(r, src, x).Unit != a.in(r, f, x).Unit {
		return nil
	}
	return x[src.Key]
}

// repeated finds two records with the same number, such as in seed.json.
func (a *Engine) repeated(s *State) error {
	for _, r := range a.model {
		seen := map[int]bool{}
		for _, x := range s.all(r.Route) {
			id := num(x["id"])
			if seen[id] {
				return fmt.Errorf("two %s have the id %d", r.Route, id)
			}
			seen[id] = true
		}
	}
	return nil
}

// catchUp gives records the values they follow. One can follow another.
func (a *Engine) catchUp(s *State) {
	for moved := true; moved; {
		moved = false
		for _, r := range a.model {
			for _, f := range r.Fields {
				if f.Ends != nil {
					for x := range rested(a, s, a.each(s, r.Route)) {
						if from, ok := dated(x[r.field(f.Ends.From).Key]); ok && x[f.Key] == nil && x[r.field(f.Ends.length()).Key] != nil {
							s.edit(r.Route, num(x["id"]))[f.Key] = f.Ends.of(from, num(x[r.field(f.Ends.length()).Key]))
						}
					}
				}
				if f.Follows == "" {
					continue
				}
				for x := range rested(a, s, a.each(s, r.Route)) {
					if v := a.trailing(s, r, f, x); v != x[f.Key] {
						s.edit(r.Route, num(x["id"]))[f.Key] = v
						moved = true
					}
				}
			}
		}
	}
}
func (a *Engine) inherited(s State, r Resource, f Field, x Row) any {
	return a.bettered(r, f, x, a.handed(s, r, f, x))
}
func (a *Engine) handed(s State, r Resource, f Field, x Row) any {
	var parts []string
	for _, from := range f.sources() {
		v := a.taken(s, r, f, from, x)
		if v == nil {
			continue
		}
		if f.Join == "" {
			return v
		}
		if text := strings.TrimSpace(plain(v)); text != "" {
			parts = append(parts, text)
		}
	}
	if len(parts) == 0 {
		return nil
	}
	text := []rune(strings.Join(parts, f.Join))
	if f.Limit > 0 && len(text) > f.Limit {
		text = text[:f.Limit]
	}
	return string(text)
}

// recalculate is calculateAll for saved records. It copies the ones it changes.
func (a *Engine) recalculate(s *State) error {
	return a.inOrder(s, func(r *Resource, x Row) (bool, error) {
		next := maps.Clone(x)
		trailed := a.trail(s, r, next)
		moved, e := a.calculate(s, *r, next)
		moved = moved || trailed
		if moved {
			become(s.edit(r.Route, num(x["id"])), next)
		}
		return moved, e
	})
}

// definitions reads the model and configuration of an application folder.
func definitions(dir string) (Snapshot, error) {
	var s Snapshot
	if e := load(filepath.Join(dir, "app.json"), &s.Config); e != nil {
		return s, e
	}
	e := load(filepath.Join(dir, "registry.json"), &s.Model)
	// Fields of an administrator and other currencies find a list by its route.
	for i := range s.Model {
		s.Model[i].named()
	}
	return s, e
}
func (c *Config) expand() {
	c.everyone()
	c.setApart()
	if w := c.Workflow; w != nil {
		if c.Workflows == nil {
			c.Workflows = map[string]Flow{}
		}
		c.Workflows["legacy"] = Flow{Resource: w.Resource, Field: w.Field, Equals: w.Equals, Once: true, Steps: []Step{{Create: w}}}
	}
}

// shipped is the record that the app itself brings under a number, or nothing.
// People who number records themselves can have used that number before.
func (v *view) shipped(route string, id any) (Row, error) {
	r := v.a.resource(route)
	if r == nil {
		return nil, nil
	}
	for _, given := range v.a.main().config.Records[route] {
		if x, known := v.a.listed(&v.a.main().state, *r, given); !known || num(x["id"]) != idIn(id) {
			continue
		}
		out := Row{}
		for _, f := range r.Fields {
			if v, ok := given[f.Name]; ok && !f.protected() {
				out[f.Name] = v
			}
		}
		return out, nil
	}
	return nil, nil
}
