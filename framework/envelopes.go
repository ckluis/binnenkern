package binnenkern

import (
	"cmp"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"
)

// Envelope is an amount that may be used, such as a line of a budget. What is
// used is added up from the records themselves, so it is right from the first
// day, also for a budget that somebody writes in March for the whole year.
type Envelope struct {
	Label string
	// Resource holds the envelopes, and Scope those that count. Amount can be
	// used between two days.
	Resource string
	Scope    string `json:"Scope,omitempty"`
	Amount   string
	From     string
	Until    string
	// Stop is a field that says yes when nothing may go over the amount.
	// Otherwise people only see it.
	Stop string `json:"Stop,omitempty"`
	// Holds names the documents that are refused, such as purchases and bills.
	// Everything else, such as wages, still counts. Without it nothing gets past.
	Holds []string `json:"Holds,omitempty"`
	// By names the subjects of an envelope, such as its account. One that is
	// empty counts for all of them.
	By map[string]string
	// Sources add up "amount". Planned ones show what is coming.
	Sources []Source
}

func (a *Engine) checkEnvelopes() error {
	for _, name := range sortedKeys(a.config.Envelopes) {
		d := a.config.Envelopes[name]
		bad := func(why string) error { return fmt.Errorf("envelope %s %s", name, why) }
		r := a.resource(d.Resource)
		if !ident.MatchString(name) || d.Label == "" || r == nil || len(d.By) == 0 || d.Scope != "" && a.config.Views[d.Resource][d.Scope] == nil {
			return bad("needs a label, records and subjects")
		}
		if f := r.fieldOrNil(d.Amount); !countable(f) || f.Ref != "" {
			return bad("needs an amount")
		}
		for _, key := range []string{d.From, d.Until} {
			if f := r.fieldOrNil(key); f == nil || f.Type != "date" || f.protected() {
				return bad("needs a first and a last day")
			}
		}
		if f := r.fieldOrNil(d.Stop); d.Stop != "" && (f == nil || f.Type != "boolean" || f.protected()) {
			return bad("needs a yes or no to stop at")
		}
		for _, route := range d.Holds {
			if a.resource(route) == nil || d.Stop == "" {
				return bad("cannot hold " + route)
			}
		}
		counted := false
		for _, src := range d.Sources {
			if e := a.checkSource(src); e != nil {
				return bad(e.Error())
			}
			f := a.resource(src.Resource).field(strings.TrimPrefix(src.Sums["amount"], "-"))
			if len(src.Sums) != 1 || f == nil || !f.alike(*r.field(d.Amount)) || src.Label == "" || !ident.MatchString(src.Name) {
				return bad("needs a name, a label and an amount for every source")
			}
			counted = counted || !src.Planned
			for key := range src.By {
				if d.By[key] == "" {
					return bad("has no subject " + key)
				}
			}
		}
		if !counted {
			return bad("needs a source that counts")
		}
		for _, key := range sortedKeys(d.By) {
			f := r.fieldOrNil(d.By[key])
			if f == nil || f.protected() || !ident.MatchString(key) {
				return bad("has no field for " + key)
			}
			for _, src := range d.Sources {
				if src.By[key] == "" {
					continue
				}
				// The first path that leads to something counts, which checkSource looked at.
				if _, g, _ := a.way(a.resource(src.Resource), choices(src.By[key])[0]); g.Ref != f.Ref || g.Type != f.Type {
					return bad("means different things by " + key)
				}
			}
		}
	}
	return nil
}

// envelope is one of them with what it covers.
type envelope struct {
	id          int
	row         Row
	from, until string
	only        map[string][]any
	stop        bool
	amount      *big.Rat
}

func (a *Engine) envelopeOf(s *State, d Envelope, x Row) envelope {
	r := a.resource(d.Resource)
	out := envelope{id: num(x["id"]), row: x, from: argString(x, r.field(d.From).Key), until: argString(x, r.field(d.Until).Key), only: map[string][]any{}, amount: decimal(x[r.field(d.Amount).Key])}
	for key, name := range d.By {
		if v := x[r.field(name).Key]; v != nil {
			out.only[key] = a.branch(s, r.field(name).Ref, v)
		}
	}
	out.stop = d.Stop != "" && x[r.field(d.Stop).Key] == true
	return out
}

// standingEnvelopes lists the envelopes that count now.
func (a *Engine) standingEnvelopes(s *State, d Envelope) []envelope {
	r := a.resource(d.Resource)
	counts := a.inView(r, d.Scope)
	var out []envelope
	for _, x := range a.narrowed(s, d.Resource, d.Scope) {
		if counts == nil || counts(x) {
			out = append(out, a.envelopeOf(s, d, x))
		}
	}
	return out
}

// covers tells whether something falls in an envelope.
func (x envelope) covers(day string, about map[string]any) bool {
	if day < x.from || day > x.until {
		return false
	}
	for key, want := range x.only {
		if !slices.Contains(want, about[key]) {
			return false
		}
	}
	return true
}

func (a *Engine) usedOf(s *State, src Source, x envelope) *big.Rat {
	out := new(big.Rat)
	for _, f := range a.facts(s, src, question{from: x.from, until: x.until, only: x.only}) {
		if n := f.sums["amount"]; n != nil {
			out.Add(out, n)
		}
	}
	return out
}

// portionUsed is what one record adds to the envelopes that cover it.
type portionUsed struct {
	day    string
	about  map[string]any
	amount *big.Rat
}

func (a *Engine) portionOf(s *State, d Envelope, src Source, x Row, find func(string, int) Row) *portionUsed {
	by := sortedKeys(d.By)
	f := a.counting(src, a.keptTo(s, src, question{by: by, daily: true}), find).of(x)
	if f == nil || f.sums["amount"].Sign() == 0 {
		return nil
	}
	out := &portionUsed{f.day, map[string]any{}, f.sums["amount"]}
	for i, key := range by {
		out.about[key] = f.keys[i]
	}
	return out
}

// parentOf names the document whose lines a source counts by a field of the
// document, such as its department.
func (a *Engine) parentOf(src Source) string {
	l := a.config.Lines[src.Resource]
	for _, path := range choices(strings.Join(append(slices.Collect(maps.Values(src.By)), src.Date), ",")) {
		if l.Parent != "" && strings.HasPrefix(path, l.Link+".") {
			return l.Parent
		}
	}
	return ""
}

// moved gives the records of a source that this transaction can move from
// one envelope to another.
func (a *Engine) moved(s *State, src Source) map[int]bool {
	out := maps.Clone(s.touched[src.Resource])
	if out == nil {
		out = map[int]bool{}
	}
	if parent := a.parentOf(src); parent != "" {
		for id := range s.touched[parent] {
			for _, x := range a.lineRows(*s, src.Resource, id) {
				out[num(x["id"])] = true
			}
		}
	}
	return out
}

// weighed tells whether a change of a record can move an envelope.
func (a *Engine) weighed(route string) bool {
	for _, d := range a.config.Envelopes {
		if d.Stop != "" && slices.ContainsFunc(d.Sources, func(src Source) bool {
			return !src.Planned && (src.Resource == route || a.parentOf(src) == route)
		}) {
			return true
		}
	}
	return false
}

// within refuses a transaction that uses more than an envelope holds. One that
// is over already refuses only what makes it worse, so an order that was
// approved can still be received and paid.
func (a *Engine) within(s *State) error {
	for _, name := range sortedKeys(a.config.Envelopes) {
		d := a.config.Envelopes[name]
		if d.Stop == "" || len(d.Holds) > 0 && !slices.ContainsFunc(d.Holds, func(route string) bool { return len(s.touched[route]) > 0 }) {
			continue
		}
		var added []*portionUsed
		for _, src := range d.Sources {
			if src.Planned {
				continue
			}
			for id := range a.moved(s, src) {
				if x := a.portionOf(s, d, src, s.before(src.Resource, id), s.before); x != nil {
					x.amount = new(big.Rat).Neg(x.amount)
					added = append(added, x)
				}
				if x := a.portionOf(s, d, src, s.find(src.Resource, id), s.find); x != nil {
					added = append(added, x)
				}
			}
		}
		if len(added) == 0 {
			continue
		}
		for _, x := range a.standingEnvelopes(s, d) {
			if !x.stop {
				continue
			}
			more := new(big.Rat)
			for _, p := range added {
				if x.covers(p.day, p.about) {
					more.Add(more, p.amount)
				}
			}
			if more.Sign() <= 0 {
				continue
			}
			used := new(big.Rat)
			for _, src := range d.Sources {
				if !src.Planned {
					used.Add(used, a.usedOf(s, src, x))
				}
			}
			if used.Cmp(x.amount) <= 0 {
				continue
			}
			unit := a.resource(d.Resource).field(d.Amount).Unit
			show := func(n *big.Rat) string { return a.exact(unit, asAmount(n)) }
			over := new(big.Rat).Sub(used, x.amount)
			return fmt.Errorf("This goes %s over the %s for %s, which is %s", show(over), strings.ToLower(d.Label), a.envelopeName(s, d, x), show(x.amount))
		}
	}
	return nil
}

// envelopeName tells which envelope it is by its subjects.
func (a *Engine) envelopeName(s *State, d Envelope, x envelope) string {
	r := a.resource(d.Resource)
	var out []string
	for _, key := range sortedKeys(d.By) {
		f := r.field(d.By[key])
		v := x.row[f.Key]
		if v == nil {
			continue
		}
		if to := a.resource(f.Ref); to != nil {
			if y := s.find(f.Ref, num(v)); y != nil {
				out = append(out, a.recordTitle(*to, y))
				continue
			}
		}
		out = append(out, plain(v))
	}
	return strings.Join(out, ", ")
}

// mayEnvelope tells whether the caller reads the envelopes.
func (a *Engine) mayEnvelope(name string) bool {
	d, ok := a.main().config.Envelopes[name]
	return ok && a.resource(d.Resource) != nil
}

// shownEnvelope is one envelope for a page: what is used by each source, what is left
// and how far its days are, in the language of the reader.
func (a *Engine) shownEnvelope(d Envelope, x envelope, reader *Engine) Row {
	used, planned := new(big.Rat), new(big.Rat)
	parts := []Row{}
	for _, src := range d.Sources {
		n := a.usedOf(&a.state, src, x)
		if src.Planned {
			planned.Add(planned, n)
		} else {
			used.Add(used, n)
		}
		parts = append(parts, Row{"Name": src.Name, "Label": reader.say(src.Label), "Amount": asAmount(n), "Planned": src.Planned, "Percent": percentOf(n, x.amount)})
	}
	left := new(big.Rat).Sub(x.amount, used)
	length, passed := daysBetween(x.from, x.until)+1, daysBetween(x.from, a.day(0))+1
	return Row{"ID": x.id, "Name": a.envelopeName(&a.state, d, x), "Amount": asAmount(x.amount), "From": x.from, "Until": x.until, "Stop": x.stop, "Parts": parts, "Used": asAmount(used), "Planned": asAmount(planned), "Left": asAmount(left), "Over": asAmount(new(big.Rat).Neg(left)), "Percent": percentOf(used, x.amount), "Passed": float64(min(max(passed*100/max(length, 1), 0), 100))}
}
func percentOf(n, of *big.Rat) float64 {
	if of.Sign() <= 0 {
		return float64(100 * btoi(n.Sign() > 0))
	}
	return asAmount(new(big.Rat).Quo(new(big.Rat).Mul(n, big.NewRat(100, 1)), of))
}

// envelopesOf gives the envelopes of a document, or those that count now. It
// adds up all records, also those the caller cannot open.
func (a *Engine) envelopesOf(name string, ids ...any) ([]Row, error) {
	if !a.mayEnvelope(name) {
		return nil, forbidden
	}
	main := a.main()
	d := main.config.Envelopes[name]
	out := []Row{}
	var list []envelope
	if len(ids) == 0 {
		list = main.standingEnvelopes(&main.state, d)
	} else {
		l := main.config.Lines[d.Resource]
		for _, id := range ids {
			if l.Parent == "" {
				if x := main.state.find(d.Resource, num(id)); x != nil {
					list = append(list, main.envelopeOf(&main.state, d, x))
				}
				continue
			}
			for _, x := range main.lineRows(main.state, d.Resource, num(id)) {
				list = append(list, main.envelopeOf(&main.state, d, x))
			}
		}
	}
	for _, x := range list {
		if a.state.find(d.Resource, x.id) != nil {
			out = append(out, main.shownEnvelope(d, x, a))
		}
	}
	return out, nil
}

// affects says what one document does to the envelopes: how much of it falls
// in each, and what is left with it. A planned document is added to what is
// used already.
func (a *Engine) affects(name, route string, id any) ([]Row, error) {
	if !a.mayEnvelope(name) || a.resource(route) == nil {
		return nil, forbidden
	}
	if a.state.find(route, num(id)) == nil {
		return nil, missing
	}
	main := a.main()
	d := main.config.Envelopes[name]
	s := &main.state
	type found struct {
		portionUsed
		planned bool
	}
	var pieces []found
	for _, src := range d.Sources {
		var rows []Row
		if src.Resource == route {
			rows = []Row{s.find(route, num(id))}
		} else if main.config.Lines[src.Resource].Parent == route {
			rows = main.lineRows(*s, src.Resource, num(id))
		}
		for _, x := range rows {
			if p := main.portionOf(s, d, src, x, s.find); p != nil {
				pieces = append(pieces, found{*p, src.Planned})
			}
		}
	}
	out := []Row{}
	if len(pieces) == 0 {
		return out, nil
	}
	for _, x := range main.standingEnvelopes(s, d) {
		counted, planned := new(big.Rat), new(big.Rat)
		for _, p := range pieces {
			if !x.covers(p.day, p.about) {
				continue
			}
			if p.planned {
				planned.Add(planned, p.amount)
			} else {
				counted.Add(counted, p.amount)
			}
		}
		this := new(big.Rat).Add(counted, planned)
		if this.Sign() == 0 {
			continue
		}
		row := main.shownEnvelope(d, x, a)
		used := decimal(row["Used"])
		others := new(big.Rat).Sub(used, counted)
		left := new(big.Rat).Sub(x.amount, new(big.Rat).Add(others, this))
		row["This"], row["Others"], row["Left"], row["Over"] = asAmount(this), asAmount(others), asAmount(left), asAmount(new(big.Rat).Neg(left))
		row["ThisPercent"], row["OthersPercent"] = percentOf(this, x.amount), percentOf(others, x.amount)
		row["Waits"] = planned.Sign() != 0
		out = append(out, row)
	}
	slices.SortStableFunc(out, func(x, y Row) int { return cmp.Compare(asFloat(x["Left"]), asFloat(y["Left"])) })
	return out, nil
}
