package binnenkern

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

// Rights lists what every role may do and what holds actions, states and closed
// dates back, one fact per line and in a fixed order. Saved next to the
// application, the list shows a reviewer every right that a change gives away.
//
// The facts of a role come from the rules a request of that role meets, and not
// from the text of its policy.
func (a *Engine) Rights() []string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := []string{}
	say := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	short := func(x any) string { b, _ := json.Marshal(x); return string(b) }
	for _, role := range slices.Sorted(maps.Keys(a.config.Policies)) {
		b := a.as(Identity{Login: "rights", User: -1, Role: role})
		p := *b.policy
		if p.Home != "" {
			say("role %s starts at %s", role, p.Home)
		}
		for _, page := range slices.Sorted(slices.Values(p.Pages)) {
			say("role %s opens %s", role, page)
		}
		for _, r := range a.model {
			seen := b.resource(r.Route)
			if seen == nil {
				continue
			}
			var how []string
			switch near := p.Near[r.Route]; {
			case a.isLine(r.Route):
				how = append(how, "with "+a.config.Lines[r.Route].Parent)
			case p.Only[r.Route] != "":
				var views []string
				for _, view := range strings.Fields(p.Only[r.Route]) {
					views = append(views, "in "+view+" "+short(a.config.Views[r.Route][view]))
				}
				how = append(how, strings.Join(views, " or "))
			case !slices.Contains(p.Shared, r.Route):
				if p.Owner[r.Route] != "" {
					how = append(how, "owned by "+p.Owner[r.Route])
				}
				if q, ok := p.Queue[r.Route]; ok {
					how = append(how, "queued "+short(q))
				}
				if near.Field != "" {
					how = append(how, strings.TrimSpace("near by "+near.Field+" to "+near.Reach))
					if near.Scope != "" {
						how = append(how, "in "+near.Scope+" "+short(a.config.Views[r.Route][near.Scope]))
					}
					if near.Others != "" {
						how = append(how, "of others in "+near.Others+" "+short(a.config.Views[r.Route][near.Others]))
					}
				}
			}
			if slices.Contains(p.Inside, r.Route) {
				how = append(how, "as a member of its group")
				if home, _ := a.circleOf(r.Route); a.config.Circles[home].Shown[r.Route] != "" {
					view := a.config.Circles[home].Shown[r.Route]
					how[len(how)-1] += " in " + view + " " + short(a.config.Views[r.Route][view])
				}
			}
			if home, _ := a.circleOf(r.Route); home != "" && a.config.Circles[home].Private != "" {
				how = append(how, "not in private groups of others")
			}
			if name := a.config.Tied[r.Route]; name != "" {
				how = append(how, "only with the record in "+name)
			}
			if b, ok := a.config.Blind[r.Route]; ok {
				how = append(how, "without "+strings.Join(b.Fields, " ")+" of others about the same "+b.About+" while its own is "+b.While)
				if b.Drafts {
					how = append(how, "without "+strings.Join(b.Fields, " ")+" of others in "+b.While)
				}
			}
			if c := a.config.Calendar; c != nil && r.Route == c.Meetings.Resource {
				how = append(how, "or in it through "+c.People.Resource)
				if about := c.Meetings.About; about != "" {
					how = append(how, "or with the record in "+about+" unless "+c.Meetings.Private)
				}
			}
			say("%s", strings.TrimSpace("role "+role+" reads "+r.Route+" "+strings.Join(how, ", ")))
			for _, f := range r.Fields {
				if seen.field(f.Name) == nil {
					say("role %s never sees %s", role, f.Name)
				}
			}
			if b.mayWrite(r.Route, false, false) {
				say("role %s creates %s", role, r.Route)
			}
			if b.mayWrite(r.Route, true, false) {
				say("role %s changes %s", role, r.Route)
			}
			if b.mayMerge(r.Route, false) {
				say("role %s merges %s", role, r.Route)
			}
			if b.mayMove(r.Route, false) {
				say("role %s moves %s with the work around them", role, r.Route)
			}
			if slices.Contains(p.Notes, r.Route) {
				say("role %s writes notes on %s", role, r.Route)
			}
			if slices.Contains(p.Email, r.Route) {
				say("role %s emails about %s", role, r.Route)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(a.config.Actions)) {
			if b.permits(name, true, false) {
				say("role %s runs %s", role, name)
			}
			if gate, ok := p.Gates[name]; ok {
				if gate.Scope != "" {
					say("role %s runs %s only in %s", role, name, gate.Scope)
				}
				if gate.Inside {
					say("role %s runs %s only as a member", role, name)
				}
				if gate.Person != "" {
					say("role %s runs %s only as its %s", role, name, gate.Person)
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(a.config.Reports)) {
			if b.permits(name, false, false) {
				say("role %s reads the report %s", role, name)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(p.Figures)) {
			if own := p.Figures[name]; own != "" {
				say("role %s reads its own %s", role, name)
			} else {
				say("role %s reads the figures of %s", role, name)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(a.config.Actions)) {
		d := a.config.Actions[name]
		for _, key := range slices.Sorted(maps.Keys(d.Require)) {
			say("action %s needs %s to be %s", name, key, short(d.Require[key]))
		}
		if d.Scope != "" {
			for _, c := range a.config.Views[d.Resource][d.Scope] {
				say("action %s needs %s %s %s", name, c.Field, c.Op, strings.Join(c.Values, " "))
			}
		}
		if d.DifferentFrom != "" {
			say("action %s needs another person than %s", name, d.DifferentFrom)
		}
		if d.Forgets != nil {
			say("action %s forgets %s", name, short(d.Forgets))
		}
		if d.Above != nil {
			say("action %s needs the manager %s", name, short(d.Above))
		}
		if d.Limit != nil {
			say("action %s needs a limit in %s for %s", name, d.Limit.Resource, d.Limit.Amount)
		}
		for _, input := range d.Optional {
			say("action %s can go without %s", name, input)
		}
		for _, input := range slices.Sorted(maps.Keys(d.Choices)) {
			say("action %s chooses %s from %s", name, input, short(d.Choices[input]))
		}
	}
	for _, field := range slices.Sorted(maps.Keys(a.config.Lifecycles)) {
		l := a.config.Lifecycles[field]
		if l.Creator != "" {
			say("state %s sets %s to the person who starts it", field, l.Creator)
		}
		for _, from := range slices.Sorted(maps.Keys(l.Allowed)) {
			for _, to := range l.Allowed[from] {
				say("state %s goes from %s to %s", field, from, to)
			}
		}
		for _, state := range slices.Sorted(maps.Keys(l.Required)) {
			say("state %s in %s needs %s", field, state, strings.Join(l.Required[state], " "))
		}
		for _, state := range l.Editable {
			say("state %s can be edited in %s", field, state)
		}
		for _, state := range l.Partly {
			say("state %s can partly be edited in %s", field, state)
		}
		for _, name := range l.Frozen {
			say("state %s freezes %s", field, name)
		}
		for _, state := range slices.Sorted(maps.Keys(l.Fixed)) {
			say("state %s in %s fixes %s", field, state, short(l.Fixed[state]))
		}
		for _, state := range slices.Sorted(maps.Keys(l.Via)) {
			say("state %s reaches %s through %s", field, state, short(l.Via[state]))
		}
		if l.ActionOnly {
			say("state %s changes only through actions", field)
		}
		if l.WorkflowOnly {
			say("state %s starts only through a workflow", field)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(a.config.Locks)) {
		l := a.config.Locks[name]
		for _, field := range l.Dates {
			say("lock %s closes %s through %s of %s %s", name, field, l.Date, l.Resource, l.Scope)
		}
		for _, field := range slices.Sorted(slices.Values(l.Later)) {
			say("lock %s lets %s change later", name, field)
		}
	}
	if p := a.config.Portal; p != nil {
		for _, role := range slices.Sorted(slices.Values(p.Stewards)) {
			say("portal lets %s invite people", role)
		}
		for _, name := range slices.Sorted(slices.Values(p.Open)) {
			say("portal names %s", name)
		}
		for _, c := range p.Records {
			say("portal shows %s by %s in %s %s", c.Resource, c.Party, c.Scope, short(a.config.Views[c.Resource][c.Scope]))
			for _, field := range slices.Compact(slices.Sorted(slices.Values(slices.Concat(c.Columns, c.Fields, c.Totals)))) {
				say("portal shows %s", field)
			}
			if c.Lines != nil {
				for _, field := range slices.Sorted(slices.Values(c.Lines.Columns)) {
					say("portal shows %s", field)
				}
			}
			if c.Print {
				say("portal prints %s", c.Resource)
			}
			if c.Talk {
				say("portal takes messages about %s", c.Resource)
			}
			if c.New != nil {
				say("portal makes %s with %s", c.Resource, short(c.New.Values))
			}
			if s := c.Shop; s != nil {
				of := a.resource(c.Lines.Resource).field(s.Item).Ref
				say("portal shows %s in %s %s", c.Resource, s.Placed, short(a.config.Views[c.Resource][s.Placed]))
				say("portal orders %s in %s %s with %s", of, s.Scope, short(a.config.Views[of][s.Scope]), short(s.Values))
				for _, field := range slices.Sorted(slices.Values(slices.Concat(s.Fields, s.Columns, []string{s.Price}))) {
					say("portal shows %s", field)
				}
			}
			for _, x := range c.Actions {
				var inputs []string
				for _, in := range x.Inputs {
					inputs = append(inputs, in.Name)
				}
				say("portal runs %s with %s and %s", x.Action, short(x.Values), short(inputs))
			}
		}
		if h := p.Help; h != nil {
			say("portal shows the published texts of %s in %s %s", h.Resource, h.Scope, short(a.config.Views[h.Resource][h.Scope]))
		}
		if p.Statement != nil {
			say("portal shows the statement %s", p.Statement.Statement)
		}
		for _, name := range slices.Sorted(maps.Keys(p.Forms)) {
			say("everybody makes %s with the form %s and %s", p.Forms[name].Opens, name, short(p.Forms[name].Values))
			if c := p.Forms[name].About; c != nil {
				say("everybody sees %s in %s %s with %s", c.Resource, c.Scope, short(a.config.Views[c.Resource][c.Scope]), short(append(slices.Clone(c.Columns), c.Text)))
			}
		}
	}
	if p := a.config.Portal; p != nil && p.Own != nil {
		say("everybody makes %s with the forms in %s that are switched on, with the answers in %s, %s and %s", p.Own.Opens, p.Own.Resource, p.Own.Rest, short(p.Own.Questions.Fields), short(p.Own.Copy))
	}
	if p := a.config.Portal; p != nil {
		for _, name := range sortedKeys(p.Answers) {
			c := p.Answers[name]
			asked := func(list []PortalInput) (names []string) {
				for _, in := range list {
					names = append(names, in.Name)
				}
				return
			}
			say("whoever has the address answers %s in %s %s, sees %s and fills in %s", c.Resource, c.Scope, short(a.config.Views[c.Resource][c.Scope]), short(slices.Concat(c.Fields, c.Totals)), short(asked(c.Inputs)))
			if l := c.Lines; l != nil {
				say("whoever has the address of %s sees %s with %s and fills in %s", c.Resource, l.Resource, short(l.Columns), short(asked(l.Inputs)))
			}
			say("whoever has the address of %s runs %s", c.Resource, c.Action)
			if d := c.Decline; d != nil {
				say("whoever has the address of %s runs %s with %s", c.Resource, d.Action, short(asked(d.Inputs)))
			}
		}
	}
	for i := range out {
		out[i] = strings.TrimSpace(strings.ReplaceAll(out[i], "\n", " "))
	}
	return out
}

// CompareRights returns the lines that a saved list lacks, after a plus, and the
// lines that no longer hold, after a minus.
func (a *Engine) CompareRights(saved io.Reader) ([]string, error) {
	old, now := map[string]bool{}, map[string]bool{}
	var before []string
	lines := bufio.NewScanner(saved)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		if text := strings.TrimSpace(lines.Text()); text != "" && !strings.HasPrefix(text, "#") {
			old[text] = true
			before = append(before, text)
		}
	}
	if e := lines.Err(); e != nil {
		return nil, e
	}
	out := []string{}
	for _, text := range a.Rights() {
		now[text] = true
		if !old[text] {
			out = append(out, "+ "+text)
		}
	}
	for _, text := range before {
		if !now[text] {
			out = append(out, "- "+text)
		}
	}
	return out, nil
}
