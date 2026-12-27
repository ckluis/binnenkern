package binnenkern

import (
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"
)

// Instalments names a resource that splits the amount of a document over the
// days it falls due. The framework keeps these records: it writes them when
// the document is saved, and lowers what is open on them, earliest first,
// when the document is paid or credited. Nobody edits them.
type Instalments struct {
	// These are fields of the part itself. Of counts the parts, and Position
	// numbers them.
	Link, Position, Amount, Open, Due string
	Of                                string `json:"Of,omitempty"`
	// Value is what the open amount is worth in the currency of the company, for
	// a document in another one. The open parts share the Value of the document.
	Value    string             `json:"Value,omitempty"`
	Document InstalmentDocument `json:"Document"`
	Plan     *InstalmentPlan    `json:"Plan,omitempty"`
}

// InstalmentDocument names fields of the document. Due always holds the day
// the first open part is due, and Next what is open on it.
type InstalmentDocument struct {
	Amount, Open, Date, Due string
	Next                    string `json:"Next,omitempty"`
	Value                   string `json:"Value,omitempty"`
	// Outside this view nothing is open, such as on a draft.
	Scope string `json:"Scope,omitempty"`
}

// InstalmentPlan reads the parts from the steps of a plan the document links
// to, such as payment terms. Without that link the document has one part, due
// on its own date.
type InstalmentPlan struct {
	Link, Steps, Share, Days string
	// MonthEnd moves a day on to the end of its month.
	MonthEnd string `json:"MonthEnd,omitempty"`
}

func (a *Engine) checkInstalments() error {
	for route, p := range a.config.Instalments {
		bad := fmt.Errorf("invalid instalments %s", route)
		r := a.resource(route)
		link := r.fieldOrNil(p.Link)
		if link == nil || a.isLine(route) || link.Ref == "" || link.Optional {
			return bad
		}
		is := func(r *Resource, name, kind string) bool {
			f := r.fieldOrNil(name)
			return f != nil && f.Type == kind && f.Ref == "" && f.Formula == "" && !f.protected()
		}
		d, doc := p.Document, a.resource(link.Ref)
		if !is(r, p.Position, "integer") || !is(r, p.Amount, "number") || !is(r, p.Open, "number") || !is(r, p.Due, "date") || p.Of != "" && !is(r, p.Of, "integer") {
			return bad
		}
		amount, open := doc.field(d.Amount), doc.field(d.Open)
		if !numeric(amount) || !numeric(open) || !amount.alike(*open) || !amount.alike(*r.field(p.Amount)) || !amount.alike(*r.field(p.Open)) || !is(doc, d.Date, "date") || !is(doc, d.Due, "date") {
			return bad
		}
		if p.Value != "" || d.Value != "" {
			if !is(r, p.Value, "number") || !numeric(doc.fieldOrNil(d.Value)) || !r.field(p.Value).alike(*doc.field(d.Value)) || r.field(p.Value).CurrencyField != "" {
				return bad
			}
		}
		if d.Next != "" {
			if !is(doc, d.Next, "number") || !doc.field(d.Next).Optional || !doc.field(d.Next).alike(*amount) {
				return bad
			}
			doc.field(d.Next).Managed = true
		}
		if d.Scope != "" && a.config.Views[doc.Route][d.Scope] == nil {
			return bad
		}
		if plan := p.Plan; plan != nil {
			terms := doc.fieldOrNil(plan.Link)
			steps := a.resource(plan.Steps)
			if terms == nil || terms.Ref == "" || steps == nil || a.config.Lines[plan.Steps].Parent != terms.Ref || !is(steps, plan.Share, "number") || !is(steps, plan.Days, "integer") || plan.MonthEnd != "" && !is(steps, plan.MonthEnd, "boolean") {
				return bad
			}
		}
	}
	return nil
}

type part struct {
	amount *big.Rat
	due    string
}

// parts lays out a document as its plan says. The last part takes the rest, so
// that rounding never loses a cent.
func (a *Engine) parts(s *State, p Instalments, doc *Resource, x Row) []part {
	d := p.Document
	amount := doc.field(d.Amount)
	own, total := a.in(*doc, *amount, x), decimal(x[amount.Key])
	if plan := p.Plan; plan != nil && x[doc.field(plan.Link).Key] != nil {
		if out := a.byPlan(s, plan, &own, num(x[doc.field(plan.Link).Key]), total, plain(x[doc.field(d.Date).Key])); out != nil {
			return out
		}
	}
	return []part{{total, plain(x[doc.field(d.Due).Key])}}
}

// byPlan lays an amount out over the steps of a plan, from a day on.
func (a *Engine) byPlan(s *State, plan *InstalmentPlan, f *Field, id int, total *big.Rat, from string) []part {
	steps := a.resource(plan.Steps)
	rows := a.lineRows(*s, plan.Steps, id)
	start, e := time.Parse(time.DateOnly, from)
	if len(rows) == 0 || e != nil {
		return nil
	}
	out := make([]part, len(rows))
	left := new(big.Rat).Set(total)
	for i, step := range rows {
		day := start.AddDate(0, 0, num(step[steps.field(plan.Days).Key]))
		if plan.MonthEnd != "" && step[steps.field(plan.MonthEnd).Key] == true {
			day = time.Date(day.Year(), day.Month()+1, 0, 0, 0, 0, 0, time.UTC)
		}
		share := new(big.Rat).Mul(total, decimal(step[steps.field(plan.Share).Key]))
		amount := decimal(f.round(share.Quo(share, big.NewRat(100, 1))))
		if i == len(rows)-1 || amount.Cmp(left) > 0 {
			amount = new(big.Rat).Set(left)
		}
		left.Sub(left, amount)
		out[i] = part{amount, day.Format(time.DateOnly)}
	}
	slices.SortStableFunc(out, func(x, y part) int { return strings.Compare(x.due, y.due) })
	return out
}

// settle brings the parts of every changed document up to date. A plan that
// changes later leaves the documents alone that were made with it.
func (a *Engine) settle(s *State, all, saved bool) error { return a.settled(s, all, saved, true) }

// settled leaves the bills of agreements out while records are not complete,
// such as those of an earlier version that lack a new required value.
func (a *Engine) settled(s *State, all, saved, complete bool) error {
	for _, r := range a.model {
		p, ok := a.config.Instalments[r.Route]
		if !ok {
			continue
		}
		doc := a.resource(r.field(p.Link).Ref)
		var ids []int
		if all || s.touched == nil {
			for x := range a.each(s, doc.Route) {
				ids = append(ids, num(x["id"]))
			}
		} else {
			for id := range s.touched[doc.Route] {
				ids = append(ids, id)
			}
			slices.Sort(ids)
		}
		link := r.field(p.Link).Key
		held := func(id int) []Row { return slices.Clone(s.where(r.Route, link, float64(id))) }
		if len(ids) > 50 && s.far(r.Route) == nil {
			// Many documents share one pass over the parts.
			of := map[int][]Row{}
			for _, x := range s.all(r.Route) {
				of[num(x[link])] = append(of[num(x[link])], x)
			}
			held = func(id int) []Row { return of[id] }
		}
		for id := range rested(a, s, a.near(s, doc.Route, ids, column{r.Route, link})) {
			if e := a.settleOne(s, &r, p, doc, id, held(id), saved); e != nil {
				return e
			}
		}
	}
	if e := a.spread(s, all); e != nil {
		return e
	}
	if complete {
		if e := a.planBills(s, all); e != nil {
			return e
		}
		if e := a.noteTrends(s, all); e != nil {
			return e
		}
	}
	if e := a.carryRights(s, all); e != nil {
		return e
	}
	if e := a.workOut(s, all); e != nil {
		return e
	}
	// Lines can divide an amount that a rulebook just worked out.
	if e := a.shareOut(s, all); e != nil || all || saved {
		return e
	}
	return a.within(s)
}
func (a *Engine) settleOne(s *State, r *Resource, p Instalments, doc *Resource, id int, current []Row, saved bool) error {
	x, d := s.find(doc.Route, id), p.Document
	link := r.field(p.Link).Key
	if x == nil {
		for _, old := range current {
			s.remove(r.Route, num(old["id"]))
		}
		return nil
	}
	amount, open, due := r.field(p.Amount).Key, r.field(p.Open).Key, r.field(p.Due).Key
	place := r.field(p.Position).Key
	slices.SortStableFunc(current, func(x, y Row) int { return num(x[place]) - num(y[place]) })

	// The plan is read again only when the document itself changed.
	var before Row
	if !saved && s.touched != nil && s.index != nil {
		before = s.before(doc.Route, id)
	}
	keys := []string{doc.field(d.Amount).Key, doc.field(d.Date).Key}
	if p.Plan == nil || x[doc.field(p.Plan.Link).Key] == nil {
		keys = append(keys, doc.field(d.Due).Key)
	}
	if p.Plan != nil {
		keys = append(keys, doc.field(p.Plan.Link).Key)
	}
	own := a.in(*doc, *doc.field(d.Amount), x)
	replan := len(current) == 0 || before != nil && slices.ContainsFunc(keys, func(k string) bool { return before[k] != x[k] })
	sum := new(big.Rat)
	for _, row := range current {
		sum.Add(sum, decimal(row[amount]))
	}
	replan = replan || sum.Cmp(decimal(x[doc.field(d.Amount).Key])) != 0
	var list []part
	if replan {
		list = a.parts(s, p, doc, x)
	} else {
		for _, row := range current {
			list = append(list, part{decimal(row[amount]), plain(row[due])})
		}
	}

	counts := a.eligible(Action{Resource: doc.Route, Scope: d.Scope}, x)
	covered := new(big.Rat).Sub(decimal(x[doc.field(d.Amount).Key]), decimal(x[doc.field(d.Open).Key]))
	first, next, lefts := list[0].due, new(big.Rat), make([]*big.Rat, len(list))
	if counts {
		first = list[len(list)-1].due
	}
	for i, item := range list {
		left := new(big.Rat)
		if counts {
			paid := covered
			if paid.Cmp(item.amount) > 0 {
				paid = item.amount
			}
			left.Sub(item.amount, paid)
			covered = new(big.Rat).Sub(covered, paid)
		}
		if left.Sign() > 0 && next.Sign() == 0 {
			first, next = item.due, left
		}
		lefts[i] = left
	}
	worth := a.worths(p, doc, x, lefts)
	for i, item := range list {
		left := lefts[i]
		want := Row{link: float64(id), place: float64(i + 1), amount: own.round(item.amount), open: own.round(left), due: item.due}
		if p.Of != "" {
			want[r.field(p.Of).Key] = float64(len(list))
		}
		if worth != nil {
			want[r.field(p.Value).Key] = worth[i]
		}
		if e := a.keepPart(s, r, current, i, want); e != nil {
			return e
		}
	}
	for _, old := range current[min(len(list), len(current)):] {
		s.remove(r.Route, num(old["id"]))
	}
	values := Row{doc.field(d.Due).Key: first}
	if d.Next != "" {
		values[doc.field(d.Next).Key] = own.round(next)
	}
	for k, v := range values {
		if x[k] == v {
			continue
		}
		x = s.edit(doc.Route, id)
		x[k] = v
		a.touch(*doc, x)
	}
	return nil
}

// worths shares the value of a document over what is open on its parts. The
// last open part takes the rest, so that they add up to the document.
func (a *Engine) worths(p Instalments, doc *Resource, x Row, lefts []*big.Rat) []any {
	if p.Value == "" {
		return nil
	}
	f := doc.field(p.Document.Value)
	open, rest, out := new(big.Rat), decimal(x[f.Key]), make([]any, len(lefts))
	for _, left := range lefts {
		open.Add(open, left)
	}
	for i, left := range lefts {
		out[i] = 0.0
		if left.Sign() == 0 {
			continue
		}
		share := new(big.Rat).Mul(rest, left)
		out[i] = f.round(share.Quo(share, open))
		rest = new(big.Rat).Sub(rest, decimal(out[i]))
		open.Sub(open, left)
	}
	return out
}

// keepPart writes one part when it is new or different.
func (a *Engine) keepPart(s *State, r *Resource, current []Row, i int, want Row) error {
	var x Row
	if i < len(current) {
		x = current[i]
		same := true
		for k, v := range want {
			same = same && x[k] == v
		}
		if same {
			return nil
		}
		x = s.edit(r.Route, num(x["id"]))
		for k, v := range want {
			x[k] = v
		}
		a.touch(*r, x)
	} else {
		x = Row{"id": float64(max(s.Sequences[r.Route], s.last(r.Route)) + 1), "version": 1.0}
		for k, v := range want {
			x[k] = v
		}
		a.fill(s, *r, Row{}, x, Row{}, true)
		s.put(r.Route, x)
	}
	_, e := a.calculate(s, *r, x)
	return e
}
