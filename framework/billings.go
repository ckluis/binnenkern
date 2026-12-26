package binnenkern

import (
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"
	"time"
)

// Billing names a resource that says what the next bill of an agreement holds:
// one charge for each of its lines, with the days it covers. The framework
// keeps the charges that are on no document yet, and plans them again whenever
// the agreement, a line or what was used changes. An action copies them to a
// document, whose link then settles them. A charge on a document that was
// cancelled goes along with the next one.
type Billing struct {
	// These are fields of the charge. Share is the part of a period that it
	// covers, and Price the price of the line for that part.
	Link, Line, Kind, From, Through, Share, Price string
	// Quantity is what is billed. The application calculates it. Number is the
	// quantity of the line on the first day, which the framework writes.
	Quantity, Number string
	// Was is the quantity of a line before it changed, on a charge for more of
	// it. The quantity on the first day of a period counts for all of it. More
	// is billed for the rest of the period, and less counts from the next one.
	// A change on a day that is not up for billing yet waits with a Share of 0.
	Was string `json:"Was,omitempty"`
	// Document links to the document with the charge, and State follows its
	// status. Again lists the states in which the charge is open once more.
	Document, State string
	Again           []string
	// Left is a yes/no field for a charge that nobody will bill.
	Left string
	// Kinds gives the values of Kind for a period, for what was used, and for
	// more of something in days that are billed already.
	Kinds     BillingKinds
	Agreement BillingAgreement
	Lines     BillingLines
	Usage     *BillingUsage `json:"Usage,omitempty"`
}
type BillingKinds struct {
	Period string
	Usage  string `json:"Usage,omitempty"`
	Extra  string `json:"Extra,omitempty"`
}

// BillingAgreement names fields of the record with the lines. The schedule that
// makes the documents says which date comes next, and how it repeats.
type BillingAgreement struct {
	Schedule string
	// Scope is the view with the agreements that go on.
	Scope string
	// Start is the first day. Since is a later one, after a pause.
	Start string `json:"Start,omitempty"`
	Since string `json:"Since,omitempty"`
	// When is a choice, and Later its value for a period that is billed when it
	// is over. Without it every period is billed when it begins.
	When  string `json:"When,omitempty"`
	Later string `json:"Later,omitempty"`
}

// BillingLines names fields of the lines. Billed is the last day on a document,
// which the framework keeps.
type BillingLines struct {
	Resource, Quantity, Price, Billed string
	Kind                              string `json:"Kind,omitempty"`
	Used                              string `json:"Used,omitempty"`
	From                              string `json:"From,omitempty"`
	Until                             string `json:"Until,omitempty"`
	// Over is a yes/no field. The framework says yes once every day up to Until
	// is on a document, so that totals can leave the line out.
	Over string `json:"Over,omitempty"`
	// Next is the price from a day of the agreement on, and Last the one from
	// before a day of the line. A period has the price of its first day.
	Next *BillingPrice `json:"Next,omitempty"`
	Last *BillingPrice `json:"Last,omitempty"`
}
type BillingPrice struct{ Price, Day string }

// BillingUsage names what was used: a record for each time or day, with its
// line. The framework ties it to the charge that covers its day.
type BillingUsage struct{ Resource, Line, Charge, Date string }

// mostPeriods ends the count over a period that is much too long.
const mostPeriods = 1200

func (a *Engine) checkBillings() error {
	for route, b := range a.config.Billings {
		bad := func(why string) error { return fmt.Errorf("billing %s %s", route, why) }
		r := a.resource(route)
		plain := func(r *Resource, name, kind string, optional bool) bool {
			f := r.fieldOrNil(name)
			return f != nil && f.Type == kind && f.Ref == "" && f.Formula == "" && !f.Managed && !f.protected() && (!optional || f.Optional)
		}
		link := func(r *Resource, name, to string) bool {
			f := r.fieldOrNil(name)
			return f != nil && f.Ref != "" && (to == "" || f.Ref == to) && !f.Managed && !f.protected()
		}
		g, l, u := b.Agreement, b.Lines, b.Usage
		if !link(r, b.Link, "") || a.isLine(route) {
			return bad("needs a link to its agreement")
		}
		of, line := a.resource(r.field(b.Link).Ref), a.resource(l.Resource)
		if line == nil || a.config.Lines[l.Resource].Parent != of.Route || !link(r, b.Line, l.Resource) || !r.field(b.Line).Optional {
			return bad("needs a link to a line of its agreement that can be empty")
		}
		if !plain(r, b.From, "date", false) || !plain(r, b.Through, "date", false) || !plain(r, b.Share, "number", false) || !plain(r, b.Price, "number", false) || !plain(r, b.Number, "number", true) || !plain(r, b.Left, "boolean", false) || !numeric(r.fieldOrNil(b.Quantity)) {
			return bad("has charges without the right fields")
		}
		if !plain(r, b.Kind, "string", false) || !slices.Contains(r.field(b.Kind).Enum, b.Kinds.Period) || (b.Kinds.Usage != "") != (u != nil) {
			return bad("needs a kind for a period, and one for what was used")
		}
		for _, kind := range []string{b.Kinds.Usage, b.Kinds.Extra} {
			if kind != "" && !slices.Contains(r.field(b.Kind).Enum, kind) {
				return bad("has no kind " + kind)
			}
		}
		if (b.Kinds.Extra != "") != (b.Was != "") || b.Was != "" && !numeric(r.fieldOrNil(b.Was)) {
			return bad("needs a kind and a quantity from before for a change")
		}
		if !link(r, b.Document, "") || !r.field(b.Document).Optional || r.fieldOrNil(b.State) == nil || !strings.HasPrefix(r.field(b.State).Follows, b.Document+".") {
			return bad("needs a link to a document, and its state")
		}
		x, ok := Routine{}, false
		if a.config.Schedules != nil {
			x, ok = a.config.Schedules.Items[g.Schedule]
		}
		if !ok || x.Resource != of.Route || x.Repeat == nil {
			return bad("needs the schedule that makes its documents")
		}
		if a.config.Views[of.Route][g.Scope] == nil {
			return bad("needs a view with the agreements that go on")
		}
		for _, name := range []string{g.Start, g.Since} {
			if name != "" && !plain(of, name, "date", true) {
				return bad("cannot begin on " + name)
			}
		}
		if g.When != "" && (!plain(of, g.When, "string", false) || !slices.Contains(of.field(g.When).Enum, g.Later)) {
			return bad("needs a choice of when a period is billed")
		}
		if !numeric(line.fieldOrNil(l.Quantity)) || !numeric(line.fieldOrNil(l.Price)) || !plain(line, l.Billed, "date", true) {
			return bad("needs a quantity, a price and a last day on its lines")
		}
		for _, name := range []string{l.From, l.Until} {
			if name != "" && !plain(line, name, "date", true) {
				return bad("cannot limit a line with " + name)
			}
		}
		if l.Over != "" && (l.Until == "" || !plain(line, l.Over, "boolean", false)) {
			return bad("needs a last day for lines that are over")
		}
		if l.Next != nil && (!numeric(line.fieldOrNil(l.Next.Price)) || !plain(of, l.Next.Day, "date", true)) || l.Last != nil && (!numeric(line.fieldOrNil(l.Last.Price)) || !plain(line, l.Last.Day, "date", true)) {
			return bad("needs a price and a day for a change of price")
		}
		if u == nil {
			continue
		}
		used := a.resource(u.Resource)
		if !plain(line, l.Kind, "string", false) || !slices.Contains(line.field(l.Kind).Enum, l.Used) {
			return bad("needs a kind of line that counts what was used")
		}
		if !link(used, u.Line, l.Resource) || !link(used, u.Charge, route) || !used.field(u.Charge).Optional || !plain(used, u.Date, "date", false) {
			return bad("needs a line, a charge and a day on what was used")
		}
	}
	return nil
}

// billedOn tells whether a change of a resource can change what the next bill
// of an agreement holds.
func (a *Engine) billedOn(route string) bool {
	for name, b := range a.config.Billings {
		if name == route || b.Lines.Resource == route || a.resource(name).field(b.Link).Ref == route || b.Usage != nil && b.Usage.Resource == route {
			return true
		}
	}
	return false
}

// stepped moves a day by n periods, back or ahead. The anchor is the day of the
// month it aims for.
func stepped(day time.Time, length string, anchor, n int) time.Time {
	m := stepLength.FindStringSubmatch(length)
	size := parseID(m[1])
	if m[2] == "d" {
		return day.AddDate(0, 0, n*size)
	}
	if anchor <= day.Day() || day.AddDate(0, 0, 1).Day() != 1 {
		anchor = day.Day()
	}
	return monthDay(day.Year(), day.Month()+time.Month(n*size), anchor)
}

// daysFrom counts the days of a stretch, with both ends.
func daysFrom(from, through time.Time) int64 { return int64(through.Sub(from).Hours()/24+0.5) + 1 }

// periodsIn says how many periods lie between two days. One that is covered in
// part counts by its days. The periods meet on the next date.
func periodsIn(from, through, next time.Time, length string, anchor int) *big.Rat {
	sum := new(big.Rat)
	if through.Before(from) {
		return sum
	}
	n := 0
	for ; n < mostPeriods && !stepped(next, length, anchor, n).After(through); n++ {
	}
	for ; n > -mostPeriods; n-- {
		first, last := stepped(next, length, anchor, n-1), stepped(next, length, anchor, n).AddDate(0, 0, -1)
		if last.Before(from) {
			break
		}
		begin, end := first, last
		if from.After(begin) {
			begin = from
		}
		if through.Before(end) {
			end = through
		}
		if !end.Before(begin) {
			sum.Add(sum, big.NewRat(daysFrom(begin, end), daysFrom(first, last)))
		}
	}
	return sum
}

// planBills brings the open charges of every changed agreement up to date.
func (a *Engine) planBills(s *State, all bool) error {
	for _, r := range a.model {
		b, ok := a.config.Billings[r.Route]
		if !ok {
			continue
		}
		of, line := a.resource(r.field(b.Link).Ref), a.resource(b.Lines.Resource)
		link, parent := r.field(b.Link).Key, line.field(a.config.Lines[line.Route].Link).Key
		var ids []int
		if all || s.touched == nil {
			for x := range a.each(s, of.Route) {
				ids = append(ids, num(x["id"]))
			}
		} else {
			note := func(route string, key string) {
				for id := range s.touched[route] {
					for _, x := range []Row{s.find(route, id), a.state.find(route, id)} {
						if x != nil {
							ids = append(ids, num(x[key]))
						}
					}
				}
			}
			note(of.Route, "id")
			note(line.Route, parent)
			note(r.Route, link)
			if u := b.Usage; u != nil {
				used := a.resource(u.Resource)
				for id := range s.touched[used.Route] {
					for _, x := range []Row{s.find(used.Route, id), a.state.find(used.Route, id)} {
						if y := s.find(line.Route, num(x[used.field(u.Line).Key])); y != nil {
							ids = append(ids, num(y[parent]))
						}
					}
				}
			}
			slices.Sort(ids)
			ids = slices.Compact(ids)
		}
		for id := range a.near(s, of.Route, ids, column{r.Route, link}, column{line.Route, parent}) {
			if e := a.planBill(s, b, &r, of, line, id); e != nil {
				return e
			}
		}
	}
	return nil
}

// open tells whether a charge still waits for a document. Fresh says that it
// never was on one.
func (b Billing) open(r *Resource, y Row) (open, fresh bool) {
	if y[r.field(b.Left).Key] == true {
		return false, false
	}
	if y[r.field(b.Document).Key] == nil {
		return true, true
	}
	return slices.Contains(b.Again, plain(y[r.field(b.State).Key])), false
}

func (a *Engine) planBill(s *State, b Billing, r, of, line *Resource, id int) error {
	x := s.find(of.Route, id)
	if x == nil {
		return nil
	}
	g, l := b.Agreement, b.Lines
	key := func(r *Resource, name string) string { return r.field(name).Key }
	day := func(r *Resource, y Row, name string) (time.Time, bool) {
		if name == "" {
			return time.Time{}, false
		}
		return dated(y[key(r, name)])
	}
	charges := map[int][]Row{}
	for _, y := range s.where(r.Route, key(r, b.Link), float64(id)) {
		at := num(y[key(r, b.Line)])
		charges[at] = append(charges[at], y)
	}
	routine := a.config.Schedules.Items[g.Schedule]
	next, dueSet := dated(x[key(of, routine.Date)])
	going := dueSet && a.eligible(Action{Resource: of.Route, Scope: g.Scope}, x)
	length := routine.Repeat.length(of, x)
	anchor := 0
	if routine.Repeat.Day != "" {
		anchor = num(x[key(of, routine.Repeat.Day)])
	}
	ahead := g.When == "" || x[key(of, g.When)] != g.Later
	end, ends := day(of, x, routine.Repeat.Until)
	start, begun := day(of, x, g.Start)
	since, resumed := day(of, x, g.Since)
	drop := func(y Row) {
		s.remove(r.Route, num(y["id"]))
	}
	lines := a.lineRows(*s, line.Route, id)
	// A line that joins an agreement later counts from the next bill on.
	running := false
	for _, list := range charges {
		for _, y := range list {
			if _, fresh := b.open(r, y); !fresh {
				running = true
			}
		}
	}
	known := map[int]bool{}
	for _, z := range lines {
		at := num(z["id"])
		known[at] = true
		used := b.Usage != nil && z[key(line, l.Kind)] == l.Used
		var planned, extra []Row
		covered, billed := time.Time{}, false
		for _, y := range charges[at] {
			_, fresh := b.open(r, y)
			kind := y[key(r, b.Kind)]
			switch {
			case !fresh && kind != b.Kinds.Extra:
				if t, ok := day(r, y, b.Through); ok && (!billed || t.After(covered)) {
					covered, billed = t, true
				}
			case fresh && kind == b.Kinds.Extra && b.Kinds.Extra != "":
				extra = append(extra, y)
			case fresh:
				planned = append(planned, y)
			}
		}
		var last any
		if billed {
			last = dayText(covered)
		}
		final, limited := day(line, z, l.Until)
		over := limited && billed && !covered.Before(final)
		if z[key(line, l.Billed)] != last || l.Over != "" && z[key(line, l.Over)] != over {
			before := maps.Clone(z)
			z = s.edit(line.Route, at)
			if z[key(line, l.Billed)] = last; last == nil {
				delete(z, key(line, l.Billed))
			}
			if l.Over != "" {
				z[key(line, l.Over)] = over
			}
			a.touch(*line, z)
			if _, e := a.calculate(s, *line, z); e != nil {
				return e
			}
			if e := a.carry(s, *line, before, z); e != nil {
				return e
			}
			x = s.find(of.Route, id)
		}
		priced := func(from time.Time, share *big.Rat, y Row) float64 {
			price := decimal(z[key(line, l.Price)])
			if l.Next != nil {
				if t, ok := day(of, x, l.Next.Day); ok && !from.Before(t) {
					price = decimal(z[key(line, l.Next.Price)])
				}
			}
			if l.Last != nil && z[key(line, l.Last.Price)] != nil {
				if t, ok := day(line, z, l.Last.Day); ok && from.Before(t) {
					price = decimal(z[key(line, l.Last.Price)])
				}
			}
			return a.in(*r, *r.field(b.Price), y).round(new(big.Rat).Mul(price, share))
		}

		// The first bill begins on the first day, or one period back without one.
		from := stepped(next, length, anchor, -1)
		if going && !billed && (!begun || running) && ahead && !used {
			from = next
		}
		if billed {
			from = covered.AddDate(0, 0, 1)
		} else if begun && (start.After(from) || !running && start.Before(from)) {
			from = start
		}
		if t, ok := day(line, z, l.From); ok && t.After(from) {
			from = t
		}
		if resumed && !used && since.After(from) {
			from = since
		}
		through := next.AddDate(0, 0, -1)
		if ahead && !used {
			through = stepped(next, length, anchor, 1).AddDate(0, 0, -1)
		}
		if ends && through.After(end) {
			through = end
		}
		if limited && through.After(final) {
			through = final
		}
		open := going && !through.Before(from)
		slices.SortFunc(extra, func(x, y Row) int {
			if c := strings.Compare(argString(x, key(r, b.From)), argString(y, key(r, b.From))); c != 0 {
				return c
			}
			return num(x["id"]) - num(y["id"])
		})
		for i, y := range extra {
			if i > 0 && num(y["id"]) < num(extra[i-1]["id"]) {
				t, _ := day(r, y, b.From)
				return fmt.Errorf("%s changes on %s already. Choose that day or a later one", a.recordTitle(*line, z), a.readableDay(dayText(t)))
			}
		}
		number := z[key(line, l.Quantity)]
		var y Row
		if open {
			share := periodsIn(from, through, next, length, anchor)
			kind := b.Kinds.Period
			if used {
				kind = b.Kinds.Usage
			}
			for _, y := range slices.Backward(extra) {
				if t, ok := day(r, y, b.From); ok && t.After(from) {
					number = y[key(r, b.Was)]
				}
			}
			want := Row{key(r, b.Number): number, key(r, b.Link): float64(id), key(r, b.Line): float64(at), key(r, b.Kind): kind, key(r, b.From): dayText(from), key(r, b.Through): dayText(through), key(r, b.Share): r.field(b.Share).round(share)}
			whole := share
			if used {
				// What was used has its price, however long it took.
				whole = big.NewRat(1, 1)
			}
			if len(planned) > 0 {
				y = planned[0]
				planned = planned[1:]
			} else {
				y = Row{"id": float64(max(s.Sequences[r.Route], s.last(r.Route)) + 1), "version": 1.0, key(r, b.Left): false}
				for k, v := range want {
					y[k] = v
				}
				a.fill(s, *r, Row{}, y, Row{}, true)
				y[key(r, b.Price)] = priced(from, whole, y)
				s.put(r.Route, y)
				if _, e := a.calculate(s, *r, y); e != nil {
					return e
				}
				if e := a.carry(s, *r, Row{}, y); e != nil {
					return e
				}
			}
			want[key(r, b.Price)] = priced(from, whole, y)
			if e := a.keepCharge(s, r, y, want); e != nil {
				return e
			}
		}
		// A change within days that are on a document already, or go on the next.
		// Without a first day, the days before the first bill were billed elsewhere.
		if !billed && !begun && !running && ahead && !used {
			covered, billed = next.AddDate(0, 0, -1), true
		}
		for _, y := range extra {
			at, _ := day(r, y, b.From)
			last := covered
			switch {
			case !going:
				drop(y)
				continue
			case billed && !at.After(covered):
			case open && !at.After(from):
				drop(y)
				continue
			case open && !at.After(through):
				last = through
			default:
				if e := a.keepCharge(s, r, y, Row{key(r, b.Through): dayText(at), key(r, b.Share): 0.0, key(r, b.Price): 0.0}); e != nil {
					return e
				}
				continue
			}
			share := periodsIn(at, last, next, length, anchor)
			if e := a.keepCharge(s, r, y, Row{key(r, b.Through): dayText(last), key(r, b.Share): r.field(b.Share).round(share), key(r, b.Price): priced(at, share, y)}); e != nil {
				return e
			}
		}
		if b.Usage != nil {
			var to any
			if y != nil && used {
				to = y["id"]
			}
			if e := a.tieUsage(s, b, r, at, to, dayText(through)); e != nil {
				return e
			}
		}
		for _, old := range planned {
			drop(old)
		}
	}
	for at, list := range charges {
		for _, y := range list {
			if _, fresh := b.open(r, y); fresh && !known[at] {
				drop(y)
			}
		}
	}
	return nil
}

// keepCharge writes what is different, and everything that follows from it.
func (a *Engine) keepCharge(s *State, r *Resource, y, want Row) error {
	before := maps.Clone(y)
	id := num(y["id"])
	next := maps.Clone(y)
	for k, v := range want {
		next[k] = v
	}
	a.fill(s, *r, before, next, Row{}, false)
	if _, e := a.calculate(s, *r, next); e != nil {
		return e
	}
	if maps.Equal(before, next) {
		return nil
	}
	x := s.edit(r.Route, id)
	clear(x)
	for k, v := range next {
		x[k] = v
	}
	a.touch(*r, x)
	return a.carry(s, *r, before, x)
}

// tieUsage gives everything that was used and is on no document to the open
// charge of its line, up to the last day of that charge.
func (a *Engine) tieUsage(s *State, b Billing, r *Resource, line int, charge any, through string) error {
	u := b.Usage
	used := a.resource(u.Resource)
	at, date := used.field(u.Charge).Key, used.field(u.Date).Key
	for _, x := range slices.Clone(s.where(used.Route, used.field(u.Line).Key, float64(line))) {
		if y := s.find(r.Route, num(x[at])); y != nil {
			// A charge that came back from a document keeps what was used in its
			// days, unless somebody put that on another line or a later day.
			open, fresh := b.open(r, y)
			moved := num(y[r.field(b.Line).Key]) != line || argString(x, date) > argString(y, r.field(b.Through).Key)
			if !fresh && !(open && moved) {
				continue
			}
		}
		var want any
		if argString(x, date) <= through {
			want = charge
		}
		if x[at] == want {
			continue
		}
		before := maps.Clone(x)
		x = s.edit(used.Route, num(x["id"]))
		x[at] = want
		a.fill(s, *used, before, x, Row{}, false)
		a.touch(*used, x)
		if e := a.carry(s, *used, before, x); e != nil {
			return e
		}
	}
	return nil
}

// billedUsage keeps what was used as it is once it is on a document.
func (a *Engine) billedUsage(s *State, r Resource, id int, input Row) error {
	for route, b := range a.config.Billings {
		if b.Usage == nil || b.Usage.Resource != r.Route || id == 0 {
			continue
		}
		x := s.find(r.Route, id)
		if x == nil {
			continue
		}
		charges := a.resource(route)
		y := s.find(route, num(x[r.field(b.Usage.Charge).Key]))
		if y == nil {
			continue
		}
		if open, _ := b.open(charges, y); open {
			continue
		}
		for _, name := range append(r.field(b.Usage.Charge).uses(a, charges), b.Usage.Line, b.Usage.Date) {
			f := r.fieldOrNil(name)
			if f == nil {
				continue
			}
			if v, given := input[f.Name]; given && v != x[f.Key] {
				return fmt.Errorf("%s is billed already. Add another one with the difference", a.recordTitle(r, x))
			}
		}
	}
	return nil
}

// uses lists the fields of a record that the formulas of its parent add up.
func (f Field) uses(a *Engine, parent *Resource) (out []string) {
	for _, g := range parent.Fields {
		if n, e := parseFormula(g.Formula); g.Formula != "" && e == nil {
			n.walk(func(n *formula) {
				if child, _, link := a.summed(parent.Route, n.name); n.over() && child != nil && link.Name == f.Name {
					out = append(out, n.name)
				}
			})
		}
	}
	return out
}

// closeBill settles the charges without anything to bill, once the date of the
// agreement moves on, so that the next period starts afresh.
func (a *Engine) closeBill(s *State, schedule string, id int) error {
	for route, b := range a.config.Billings {
		if b.Agreement.Schedule != schedule {
			continue
		}
		r := a.resource(route)
		for _, y := range slices.Clone(s.where(route, r.field(b.Link).Key, float64(id))) {
			if _, fresh := b.open(r, y); fresh && decimal(y[r.field(b.Quantity).Key]).Sign() == 0 {
				if e := a.keepCharge(s, r, y, Row{r.field(b.Left).Key: true}); e != nil {
					return e
				}
			}
		}
	}
	return nil
}
