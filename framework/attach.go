package binnenkern

import (
	"fmt"
	"math/big"
	"slices"
	"strings"
)

// Attach lets an action tie records that exist already to its own record, such
// as the journal lines behind one line of a bank statement. Link is the field
// of Each that points here. Only records without a link can be chosen, inside
// Scope and with the values of Match. The amounts have to add up to Equals.
// With Detach the action clears the link of every tied record instead.
type Attach struct {
	Each   string `json:"Each"`
	Link   string `json:"Link"`
	Scope  string `json:"Scope,omitempty"`
	Match  Row    `json:"Match,omitempty"`
	Amount string `json:"Amount,omitempty"`
	Equals string `json:"Equals,omitempty"`
	Detach bool   `json:"Detach,omitempty"`
	// Suggest names the suggestions that stand in when the caller chooses
	// nothing. Only one that leaves no doubt is used.
	Suggest string `json:"Suggest,omitempty"`
	// All ties every record that fits, without a choice. Date is a path to a
	// day on each record, and Until a value it cannot be later than.
	All   bool   `json:"All,omitempty"`
	Date  string `json:"Date,omitempty"`
	Until string `json:"Until,omitempty"`
	// Earlier names a view of the own list. A record in it with an earlier
	// Until goes first, because what is loose in its period belongs to it.
	Earlier string `json:"Earlier,omitempty"`
}

// asks tells whether a caller chooses the records.
func (t *Attach) asks() bool { return t != nil && !t.Detach && !t.All }

const mostAttached = 500

func (t *Attach) about() string {
	text := "Numbers of the " + t.Each + " to tie to this record."
	if t.Equals != "" {
		text += " Their amounts have to add up to it."
	}
	if t.Suggest != "" {
		text += " Leave it out to accept the suggestion, if one leaves no doubt."
	}
	return text
}
func (a *Engine) checkAttach(name string, d Action) error {
	t := d.Attach
	if t == nil {
		return nil
	}
	bad := fmt.Errorf("invalid records attached by action %s", name)
	r, each := a.resource(d.Resource), a.resource(t.Each)
	link := each.fieldOrNil(t.Link)
	if link == nil || link.Ref != d.Resource || !link.Optional || link.Managed || link.From != "" || link.protected() || slices.Contains(d.Inputs, t.Each) || d.Event != "" || d.Extension != nil || d.After != "" {
		return bad
	}
	if t.Detach {
		if t.Scope+t.Amount+t.Equals+t.Suggest+t.Date+t.Until+t.Earlier != "" || t.All || len(t.Match) > 0 {
			return bad
		}
		return nil
	}
	if t.All && t.Amount+t.Suggest != "" || (t.Date == "") != (t.Until == "") {
		return bad
	}
	if t.Earlier != "" && (!t.All || !strings.HasPrefix(t.Until, "$") || r.field(t.Until[1:]) == nil || a.config.Views[r.Route][t.Earlier] == nil) {
		return bad
	}
	if t.Date != "" {
		if f, _ := a.trace(each, t.Date); f == nil || f.Type != "date" || !a.checkValue(f, t.Until, nil, r) {
			return bad
		}
	}
	if t.Scope != "" && a.config.Views[t.Each][t.Scope] == nil || (t.Amount == "") != (t.Equals == "") {
		return bad
	}
	for key, value := range t.Match {
		if f := each.field(key); f == nil || f.protected() || !a.checkValue(f, value, nil, r) {
			return bad
		}
	}
	if t.Amount != "" {
		amount, total := each.field(t.Amount), r.field(t.Equals)
		if !numeric(amount) || !numeric(total) || amount.protected() || total.protected() || !amount.alike(*total) {
			return bad
		}
	}
	if s := a.config.Suggestions[t.Suggest]; t.Suggest != "" && (s.Resource != d.Resource || !slices.ContainsFunc(s.From, func(x Lead) bool { return x.Action == name })) {
		return bad
	}
	return nil
}

// guardAttached keeps a link that only an action sets out of direct edits.
func (a *Engine) guardAttached(s *State, r Resource, id int, input Row) error {
	for name, d := range a.config.Actions {
		if d.Attach == nil || d.Attach.Detach || d.Attach.Each != r.Route {
			continue
		}
		f := r.field(d.Attach.Link)
		if v, given := input[f.Name]; given && v != s.find(r.Route, id)[f.Key] {
			return fmt.Errorf("%s is set by the action %s", f.Label, a.caption(d, name))
		}
	}
	return nil
}

// loose lists the records an action can still tie to x.
func (a *Engine) loose(d Action, x Row) []Row {
	t := d.Attach
	if t == nil || t.Detach {
		return nil
	}
	each := a.resource(t.Each)
	if each == nil {
		return nil
	}
	want := Row{}
	for key, value := range t.Match {
		if want[key] = a.valueOf(&a.state, value, nil, record{a.resource(d.Resource), x}); want[key] == nil {
			return nil
		}
	}
	rows := a.sameValues(&a.state, each, want, a.config.Views[t.Each][t.Scope]...)
	if len(want) == 0 {
		rows = slices.Clone(a.narrowed(&a.state, each.Route, t.Scope))
	}
	key := each.field(t.Link).Key
	last := ""
	if t.Until != "" {
		if last = plain(a.valueOf(&a.state, t.Until, nil, record{a.resource(d.Resource), x})); last == "" {
			return nil
		}
	}
	return slices.DeleteFunc(rows, func(row Row) bool {
		return row[key] != nil || last != "" && plain(a.follow(each, row, t.Date)) > last || !a.eligible(Action{Resource: t.Each, Scope: t.Scope}, row)
	})
}

// attachable gives a template those records. An action that takes all of them
// leaves nothing to choose.
func (a *Engine) attachable(d Action, x Row) []Row {
	out := []Row{}
	if d.Attach != nil && d.Attach.All {
		return out
	}
	for _, row := range a.loose(d, x) {
		out = append(out, a.context(*a.resource(d.Attach.Each), row, 0))
	}
	return out
}

// pickAttached separates the chosen records from the other inputs.
func (a *Engine) pickAttached(d Action, x, in Row) (Row, []int, error) {
	t := d.Attach
	if t == nil || t.Detach {
		return in, nil, nil
	}
	var ids []int
	if t.All {
		if a.root != nil {
			a = a.root
		}
		if t.Earlier != "" {
			r := a.resource(d.Resource)
			key := r.field(t.Until[1:]).Key
			in := a.inView(r, t.Earlier)
			for _, first := range a.narrowed(&a.state, r.Route, t.Earlier) {
				if in(first) && first["id"] != x["id"] && first[key] != nil && plain(first[key]) < plain(x[key]) {
					return nil, nil, refused{conflict, fmt.Errorf("%s comes first. It was opened again, and what belongs to it would end up here", numberOf(r, num(first["id"]))).Error()}
				}
			}
		}
		for _, row := range a.loose(d, x) {
			ids = append(ids, num(row["id"]))
		}
		return in, ids, nil
	}
	raw, given := in[t.Each]
	if given {
		clean := Row{}
		for k, v := range in {
			if k != t.Each {
				clean[k] = v
			}
		}
		in = clean
		list, ok := raw.([]any)
		if !ok || len(list) > mostAttached {
			return nil, nil, fmt.Errorf("invalid %s", t.Each)
		}
		for _, v := range list {
			id := num(v)
			if id < 1 || v != float64(id) || slices.Contains(ids, id) {
				return nil, nil, fmt.Errorf("invalid %s", t.Each)
			}
			ids = append(ids, id)
		}
	} else if t.Suggest != "" {
		if id := a.sure(d, x); id > 0 {
			ids = []int{id}
		} else {
			return nil, nil, fmt.Errorf("no suggestion leaves no doubt, so choose the %s yourself", strings.ToLower(label(t.Each)))
		}
	}
	if len(ids) == 0 {
		return nil, nil, fmt.Errorf("choose at least one of the %s", strings.ToLower(label(t.Each)))
	}
	rows, sum := a.loose(d, x), new(big.Rat)
	each := a.resource(t.Each)
	for _, id := range ids {
		i := slices.IndexFunc(rows, func(row Row) bool { return num(row["id"]) == id })
		if i < 0 {
			return nil, nil, fmt.Errorf("%s %d is taken or does not fit this record", strings.ToLower(each.noun()), id)
		}
		if t.Amount != "" {
			r, own := a.resource(d.Resource), a.in(*each, *each.field(t.Amount), rows[i])
			if want := a.in(*r, *r.field(t.Equals), x).Unit; own.Unit != want {
				return nil, nil, fmt.Errorf("%s %d is in %s, and this record is in %s", strings.ToLower(each.noun()), id, own.Unit, want)
			}
			sum.Add(sum, decimal(rows[i][each.field(t.Amount).Key]))
		}
	}
	if t.Equals != "" {
		f := a.resource(d.Resource).field(t.Equals)
		if want := decimal(x[f.Key]); sum.Cmp(want) != 0 {
			n, _ := sum.Float64()
			own := a.in(*a.resource(d.Resource), *f, x)
			return nil, nil, fmt.Errorf("%s is %s, but the chosen records add up to %s", f.Label, inputAmount(own, x[f.Key]), inputAmount(own, n))
		}
	}
	return in, ids, nil
}

// attach sets or clears the links inside the transaction of the action.
func (a *Engine) attach(s *State, d Action, name string, id int, ids []int) error {
	t := d.Attach
	if t == nil {
		return nil
	}
	each := *a.resource(t.Each)
	link := each.field(t.Link)
	var value any = float64(id)
	if t.Detach {
		value = nil
		for _, row := range s.where(t.Each, link.Key, float64(id)) {
			ids = append(ids, num(row["id"]))
		}
	}
	if a.isLine(t.Each) {
		name = "@lines"
	}
	for _, one := range ids {
		row := s.find(t.Each, one)
		if row == nil || !t.Detach && row[link.Key] != nil {
			return conflict
		}
		if _, e := a.applyOperation(s, each, one, Row{t.Link: value, each.prefix() + "_version": row["version"]}, false, name); e != nil {
			return e
		}
	}
	return nil
}
