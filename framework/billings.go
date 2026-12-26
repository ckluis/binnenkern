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
	// To is the quantity after a change, and Paid the most that those days were
	// billed for already. Less and then more again is not billed twice.
	To   string `json:"To,omitempty"`
	Paid string `json:"Paid,omitempty"`
	// Part multiplies the quantity. It is 1, unless the price of a part of a
	// period would lose too much when it is rounded. Then the price stays whole.
	Part string `json:"Part,omitempty"`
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
	// Fixed lists what cannot change once something was used or is on a
	// document, such as the customer.
	Fixed []string `json:"Fixed,omitempty"`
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
		if (b.To != "") != (b.Paid != "") || b.Paid != "" && (b.Was == "" || !numeric(r.fieldOrNil(b.To)) || !plain(r, b.Paid, "number", false)) {
			return bad("needs a quantity after a change, and what was paid of it")
		}
		if b.Part != "" && !plain(r, b.Part, "number", false) {
			return bad("needs a number for a part of a period")
		}
		for _, name := range g.Fixed {
			if of.fieldOrNil(name) == nil {
				return bad("cannot fix " + name)
			}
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
		for id := range rested(a, s, a.near(s, of.Route, ids, column{r.Route, link}, column{line.Route, parent})) {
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

// billDays is a number of days with one price and one quantity.
type billDays struct {
	from, through time.Time
	// kept is a charge from before a pause, whose days stay as they are.
	kept Row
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
	extraOf := func(y Row) bool { return b.Kinds.Extra != "" && y[key(r, b.Kind)] == b.Kinds.Extra }
	// settled is a change that the next charge had in it from its first day.
	settled := func(y Row) bool {
		return extraOf(y) && y[key(r, b.Left)] == true && y[key(r, b.Document)] == nil && decimal(y[key(r, b.Share)]).Sign() == 0
	}
	charges := map[int][]Row{}
	for _, y := range s.where(r.Route, key(r, b.Link), float64(id)) {
		at := num(y[key(r, b.Line)])
		charges[at] = append(charges[at], y)
	}
	routine := a.config.Schedules.Items[g.Schedule]
	next, dueSet := dated(x[key(of, routine.Date)])
	going := dueSet && a.eligible(Action{Resource: of.Route, Scope: g.Scope}, x)
	// An agreement that rests keeps what it had until then, and nothing is added.
	resting := going && !a.eligible(Action{Resource: of.Route, Scope: routine.Scope}, x)
	length := routine.Repeat.length(of, x)
	anchor := 0
	if routine.Repeat.Day != "" {
		anchor = num(x[key(of, routine.Repeat.Day)])
	}
	ahead := g.When == "" || x[key(of, g.When)] != g.Later
	end, ends := day(of, x, routine.Repeat.Until)
	start, begun := day(of, x, g.Start)
	since, resumed := day(of, x, g.Since)
	today, _ := dated(a.day(0))
	was := a.state.find(of.Route, id)
	shifted := was != nil && was[key(of, routine.Date)] != x[key(of, routine.Date)]
	drop := func(y Row) error {
		s.remove(r.Route, num(y["id"]))
		return a.carry(s, *r, y, Row{})
	}
	// A line that joins an agreement later counts from the next bill on.
	running := false
	for _, list := range charges {
		for _, y := range list {
			if _, fresh := b.open(r, y); !fresh {
				running = true
			}
		}
	}
	// shorter ends a charge earlier, for its part of the days.
	shorter := func(y Row, last time.Time) error {
		from, _ := day(r, y, b.From)
		through, _ := day(r, y, b.Through)
		if last.Before(from) {
			return a.keepCharge(s, r, y, Row{key(r, b.Left): true})
		}
		part := big.NewRat(daysFrom(from, last), daysFrom(from, through))
		want := Row{key(r, b.Through): dayText(last), key(r, b.Share): r.field(b.Share).round(part.Mul(part, decimal(y[key(r, b.Share)])))}
		if y[key(r, b.Kind)] != b.Kinds.Usage {
			part = big.NewRat(daysFrom(from, last), daysFrom(from, through))
			if b.Part != "" && decimal(y[key(r, b.Part)]).Cmp(big.NewRat(1, 1)) != 0 {
				want[key(r, b.Part)] = want[key(r, b.Share)]
			} else {
				want[key(r, b.Price)] = a.in(*r, *r.field(b.Price), y).round(part.Mul(part, decimal(y[key(r, b.Price)])))
			}
		}
		return a.keepCharge(s, r, y, want)
	}
	known := map[int]bool{}
	for _, z := range a.lineRows(*s, line.Route, id) {
		at := num(z["id"])
		known[at] = true
		used := b.Usage != nil && z[key(line, l.Kind)] == l.Used
		old := a.state.find(line.Route, at)
		if b.Usage != nil && !used && old != nil && old[key(line, l.Kind)] == l.Used && len(a.unbilledUse(s, b, r, at)) > 0 {
			return fmt.Errorf("%s has use that is not billed yet. Add another line instead", a.recordTitle(*line, z))
		}
		raisedOn, raised := time.Time{}, false
		if l.Last != nil {
			raisedOn, raised = day(line, z, l.Last.Day)
		}

		// What is on a document that counts stays as it is. What came back is
		// planned again, unless later days are billed or its price is not known.
		var planned, extra, changes, mains, back, moved []Row
		covered, billed := time.Time{}, false
		cover := func(y Row) {
			mains = append(mains, y)
			if t, ok := day(r, y, b.Through); ok && (!billed || t.After(covered)) {
				covered, billed = t, true
			}
		}
		for _, y := range charges[at] {
			open, fresh := b.open(r, y)
			if extraOf(y) {
				changes = append(changes, y)
			}
			switch {
			case fresh && extraOf(y), settled(y):
				extra = append(extra, y)
			case fresh:
				planned = append(planned, y)
			case open && extraOf(y):
				moved = append(moved, y)
			case open:
				back = append(back, y)
			case !extraOf(y):
				cover(y)
			}
		}
		byDay := func(x, y Row) int {
			if c := strings.Compare(argString(x, key(r, b.From)), argString(y, key(r, b.From))); c != 0 {
				return c
			}
			return num(x["id"]) - num(y["id"])
		}
		slices.SortFunc(back, byDay)
		for _, y := range back {
			from, _ := day(r, y, b.From)
			through, _ := day(r, y, b.Through)
			if going && (!billed || from.After(covered)) && !(raised && raisedOn.After(from)) {
				if e := a.keepCharge(s, r, y, Row{key(r, b.Document): nil}); e != nil {
					return e
				}
				planned = append(planned, s.find(r.Route, num(y["id"])))
				continue
			}
			if ends && through.After(end) {
				if e := shorter(y, end); e != nil {
					return e
				}
			}
			cover(s.find(r.Route, num(y["id"])))
		}
		for _, y := range moved {
			if through, _ := day(r, y, b.Through); going && (!billed || !through.Before(covered)) {
				if e := a.keepCharge(s, r, y, Row{key(r, b.Document): nil}); e != nil {
					return e
				}
				extra = append(extra, s.find(r.Route, num(y["id"])))
			} else if ends && through.After(end) {
				if e := shorter(y, end); e != nil {
					return e
				}
			}
		}
		slices.SortFunc(planned, byDay)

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
		// whole is the price of a full period that begins on a day.
		whole := func(from time.Time) *big.Rat {
			price := decimal(z[key(line, l.Price)])
			if l.Next != nil {
				if t, ok := day(of, x, l.Next.Day); ok && !from.Before(t) {
					price = decimal(z[key(line, l.Next.Price)])
				}
			}
			if raised && z[key(line, l.Last.Price)] != nil && from.Before(raisedOn) {
				price = decimal(z[key(line, l.Last.Price)])
			}
			return price
		}
		priced := func(want Row, from time.Time, share *big.Rat, y Row) {
			f := a.in(*r, *r.field(b.Price), y)
			exact := new(big.Rat).Mul(whole(from), share)
			price := f.round(exact)
			if b.Part != "" {
				want[key(r, b.Part)] = 1.0
				// Half a percent is the most that rounding may change.
				off := new(big.Rat).Sub(decimal(price), exact)
				if off.Abs(off).Mul(off, big.NewRat(200, 1)).Cmp(exact) > 0 {
					price = f.round(whole(from))
					want[key(r, b.Part)] = r.field(b.Share).round(share)
				}
			}
			want[key(r, b.Price)] = price
		}
		// after is the quantity on a day: the one from before the first change
		// that comes later, or else the one of the line.
		slices.SortFunc(changes, byDay)
		after := func(t time.Time) any {
			for _, y := range changes {
				if d, ok := day(r, y, b.From); ok && d.After(t) && s.find(r.Route, num(y["id"])) != nil {
					return s.find(r.Route, num(y["id"]))[key(r, b.Was)]
				}
			}
			return z[key(line, l.Quantity)]
		}

		// The first bill begins on the first day, or one period back without one.
		from := stepped(next, length, anchor, -1)
		if going && !billed && (!begun || running) && ahead && !used {
			from = next
		}
		own, ownDay := day(line, z, l.From)
		if !billed && len(planned) > 0 && (running || !shifted) {
			// Days that were up for billing stay so while other lines go on.
			if t, ok := day(r, planned[0], b.From); ok && t.Before(from) {
				from = t
			}
		}
		if billed {
			from = covered.AddDate(0, 0, 1)
		} else if begun && (start.After(from) || !running && start.Before(from)) {
			from = start
		}
		if ownDay && (own.After(from) || !billed && (running || begun)) {
			if from = own; begun && start.After(from) {
				from = start
			}
		}
		var list []billDays
		if !used {
			// What was delivered before a pause is billed after it.
			for _, y := range planned {
				t, _ := day(r, y, b.From)
				through, _ := day(r, y, b.Through)
				limit := through
				switch {
				case !going:
					continue
				case resting:
					if !t.Before(today) {
						continue
					}
					if today.Before(limit) {
						limit = today
					}
				case resumed && t.Before(since):
					if !since.After(limit) {
						limit = since.AddDate(0, 0, -1)
					}
				default:
					continue
				}
				if ends && limit.After(end) {
					limit = end
				}
				if limited && limit.After(final) {
					limit = final
				}
				if limit.Before(t) {
					continue
				}
				if limit.Before(through) {
					if e := shorter(y, limit); e != nil {
						return e
					}
				}
				list = append(list, billDays{t, limit, s.find(r.Route, num(y["id"]))})
				if !limit.Before(from) {
					from = limit.AddDate(0, 0, 1)
				}
			}
			if resumed && since.After(from) {
				from = since
			}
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
		if going && (used || !resting) && !through.Before(from) {
			// A period that was planned on its own stays on its own. Another one
			// begins where the price or the quantity is different.
			apart := map[string]bool{}
			for _, y := range planned {
				apart[argString(y, key(r, b.From))] = true
				if t, ok := day(r, y, b.Through); ok {
					apart[dayText(t.AddDate(0, 0, 1))] = true
				}
			}
			n := 0
			for ; n > -mostPeriods && stepped(next, length, anchor, n).After(from); n-- {
			}
			begin := from
			for n++; n < mostPeriods; n++ {
				t := stepped(next, length, anchor, n)
				if t.After(through) {
					break
				}
				if t.After(begin) && (apart[dayText(t)] || !used && (whole(t).Cmp(whole(begin)) != 0 || after(t) != after(begin))) {
					list = append(list, billDays{from: begin, through: t.AddDate(0, 0, -1)})
					begin = t
				}
			}
			list = append(list, billDays{from: begin, through: through})
		}
		if !going && used && ends {
			// What was used up to the last day, and reported after the last bill.
			first, last := "", ""
			for _, y := range a.unbilledUse(s, b, r, at) {
				if d := argString(y, a.resource(b.Usage.Resource).field(b.Usage.Date).Key); d <= dayText(end) {
					if first == "" || d < first {
						first = d
					}
					last = max(last, d)
				}
			}
			if first != "" {
				f, _ := dated(first)
				t, _ := dated(last)
				list = append(list, billDays{from: f, through: t})
			}
		}
		if raised && old != nil && len(list) > 0 {
			if was, ok := dated(old[key(line, l.Last.Day)]); ok && (old[key(line, l.Last.Day)] != z[key(line, l.Last.Day)] || old[key(line, l.Last.Price)] != z[key(line, l.Last.Price)]) && list[0].from.Before(was) && (!used || len(a.unbilledUse(s, b, r, at)) > 0) {
				return fmt.Errorf("%s has days before %s that are not billed yet. Bill those before its price rises again", a.recordTitle(*line, z), a.readableDay(dayText(was)))
			}
		}

		// Each stretch keeps its charge, or gets another one.
		kind := b.Kinds.Period
		if used {
			kind = b.Kinds.Usage
		}
		free := func(first string) Row {
			for i, y := range planned {
				if first == "" || argString(y, key(r, b.From)) == first {
					planned = slices.Delete(planned, i, i+1)
					return y
				}
			}
			return nil
		}
		same := make([]Row, len(list))
		for i, one := range list {
			same[i] = free(dayText(one.from))
		}
		var current []Row
		for i, one := range list {
			y := same[i]
			if y == nil {
				y = free("")
			}
			share := big.NewRat(1, 1)
			if one.kept != nil {
				share = decimal(one.kept[key(r, b.Share)])
			} else if going {
				share = periodsIn(one.from, one.through, next, length, anchor)
			}
			want := Row{key(r, b.Number): after(one.from), key(r, b.Link): float64(id), key(r, b.Line): float64(at), key(r, b.Kind): kind, key(r, b.From): dayText(one.from), key(r, b.Through): dayText(one.through), key(r, b.Share): r.field(b.Share).round(share)}
			price := share
			if used {
				// What was used has its price, however long it took.
				price = big.NewRat(1, 1)
			}
			if y == nil {
				y = Row{"id": float64(max(s.Sequences[r.Route], s.last(r.Route)) + 1), "version": 1.0, key(r, b.Left): false}
				for k, v := range want {
					y[k] = v
				}
				a.fill(s, *r, Row{}, y, Row{}, true)
				priced(y, one.from, price, y)
				s.put(r.Route, y)
				if _, e := a.calculate(s, *r, y); e != nil {
					return e
				}
				if e := a.carry(s, *r, Row{}, y); e != nil {
					return e
				}
			}
			priced(want, one.from, price, y)
			if e := a.keepCharge(s, r, y, want); e != nil {
				return e
			}
			current = append(current, s.find(r.Route, num(y["id"])))
		}
		if b.Usage != nil {
			var open []Row
			if used {
				open = current
			}
			if e := a.tieUsage(s, b, r, at, open); e != nil {
				return e
			}
		}
		for _, y := range planned {
			if e := drop(y); e != nil {
				return e
			}
		}

		// A change within days that are on a document already, or go on the next.
		// Without a first day, the days before the first bill were billed elsewhere.
		if !billed && !begun && !running && ahead && !used {
			covered, billed = next.AddDate(0, 0, -1), true
		}
		slices.SortFunc(extra, byDay)
		if e := a.checkChanges(s, b, r, extra, changes, func() (time.Time, bool) {
			first, ok := start, begun
			if ownDay && (!ok || own.After(first)) {
				first, ok = own, true
			}
			if !ok {
				first = next
				for _, y := range mains {
					if t, _ := day(r, y, b.From); t.Before(first) {
						first = t
					}
				}
				first = stepped(first, length, anchor, -1)
			}
			return first, going
		}); e != nil {
			return e
		}
		mains = append(mains, current...)
		for i, y := range extra {
			if at, _ := day(r, y, b.From); settled(y) && (!going || billed && !at.After(covered)) {
				continue
			}
			if !going {
				if e := drop(y); e != nil {
					return e
				}
				continue
			}
			at, _ := day(r, y, b.From)
			if i+1 < len(extra) && argString(extra[i+1], key(r, b.From)) == dayText(at) {
				// Another change on the same day takes its place.
				if e := a.keepCharge(s, r, extra[i+1], Row{key(r, b.Was): y[key(r, b.Was)]}); e != nil {
					return e
				}
				extra[i+1] = s.find(r.Route, num(extra[i+1]["id"]))
				if e := drop(y); e != nil {
					return e
				}
				continue
			}
			last, waits := covered, false
			if !billed || at.After(covered) {
				waits = true
				first := len(list) > 0 && !at.After(list[0].from)
				for _, one := range list {
					if at.After(one.from) && !at.After(one.through) {
						last, waits = one.through, false
					}
				}
				if first {
					// The next charge has the new quantity. Days before it that come
					// back from a document still need to know the one from before.
					e := error(nil)
					if len(mains) > len(current) {
						e = a.keepCharge(s, r, y, Row{key(r, b.Through): dayText(at), key(r, b.Share): 0.0, key(r, b.Price): 0.0, key(r, b.Left): true})
					} else {
						e = drop(y)
					}
					if e != nil {
						return e
					}
					continue
				}
			}
			for _, limit := range []struct {
				day time.Time
				ok  bool
			}{{end, ends}, {final, limited}} {
				if limit.ok && last.After(limit.day) {
					last = limit.day
				}
			}
			waits = waits || last.Before(at)
			if waits {
				if e := a.keepCharge(s, r, y, Row{key(r, b.Through): dayText(at), key(r, b.Share): 0.0, key(r, b.Price): 0.0, key(r, b.Left): false}); e != nil {
					return e
				}
				continue
			}
			share := periodsIn(at, last, next, length, anchor)
			want := Row{key(r, b.Through): dayText(last), key(r, b.Share): r.field(b.Share).round(share), key(r, b.Left): false}
			priced(want, at, share, y)
			if b.Paid != "" {
				// Some of these days may have been billed for another quantity than
				// others. What is left to pay is an average over all of them.
				type level struct {
					from, through time.Time
					n             *big.Rat
				}
				var levels []level
				for _, z := range mains {
					f, _ := day(r, z, b.From)
					t, _ := day(r, z, b.Through)
					if z[key(r, b.Number)] != nil {
						levels = append(levels, level{f, t, decimal(z[key(r, b.Number)])})
					}
				}
				for _, z := range changes {
					z = s.find(r.Route, num(z["id"]))
					if z == nil || z["id"] == y["id"] || byDay(z, y) > 0 || decimal(z[key(r, b.Share)]).Sign() == 0 {
						continue
					}
					f, _ := day(r, z, b.From)
					t, _ := day(r, z, b.Through)
					levels = append(levels, level{f, t, decimal(z[key(r, b.To)])})
				}
				to, before := decimal(y[key(r, b.To)]), decimal(y[key(r, b.Was)])
				due, sum := new(big.Rat), new(big.Rat)
				for f := at; !f.After(last); {
					t, paid := last, before
					for _, z := range levels {
						if z.from.After(f) && !z.from.After(t) {
							t = z.from.AddDate(0, 0, -1)
						}
						if !z.from.After(f) && !z.through.Before(f) {
							if z.through.Before(t) {
								t = z.through
							}
							if z.n.Cmp(paid) > 0 {
								paid = z.n
							}
						}
					}
					part := periodsIn(f, t, next, length, anchor)
					sum.Add(sum, part)
					if more := new(big.Rat).Sub(to, paid); more.Sign() > 0 {
						due.Add(due, more.Mul(more, part))
					}
					f = t.AddDate(0, 0, 1)
				}
				paid := new(big.Rat).Set(to)
				if sum.Sign() > 0 {
					paid.Sub(paid, due.Quo(due, sum))
				}
				want[key(r, b.Paid)] = r.field(b.Paid).round(paid)
			}
			if e := a.keepCharge(s, r, y, want); e != nil {
				return e
			}
		}
	}
	for at, list := range charges {
		for _, y := range list {
			if _, fresh := b.open(r, y); fresh && !known[at] {
				if e := drop(y); e != nil {
					return e
				}
			}
		}
	}
	return nil
}

// checkChanges refuses a new change before another one of the same line, and
// one from before the line began.
func (a *Engine) checkChanges(s *State, b Billing, r *Resource, extra, changes []Row, begins func() (time.Time, bool)) error {
	for _, y := range extra {
		if a.state.find(r.Route, num(y["id"])) != nil {
			continue
		}
		day := argString(y, r.field(b.From).Key)
		title := a.recordTitle(*a.resource(r.field(b.Line).Ref), s.find(r.field(b.Line).Ref, num(y[r.field(b.Line).Key])))
		for _, z := range changes {
			if other := argString(z, r.field(b.From).Key); num(z["id"]) < num(y["id"]) && other > day {
				return fmt.Errorf("%s changes on %s already. Choose that day or a later one", title, a.readableDay(other))
			}
		}
		if first, ok := begins(); ok && day < dayText(first) {
			return fmt.Errorf("%s begins on %s. Choose that day or a later one", title, a.readableDay(dayText(first)))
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

// tieUsage gives everything that was used and is on no document to the first
// open charge of its line that ends on that day or later.
func (a *Engine) tieUsage(s *State, b Billing, r *Resource, line int, charges []Row) error {
	u := b.Usage
	used := a.resource(u.Resource)
	at, date := used.field(u.Charge).Key, used.field(u.Date).Key
	for _, x := range a.unbilledUse(s, b, r, line) {
		var want any
		for _, y := range charges {
			if argString(x, date) <= argString(y, r.field(b.Through).Key) {
				want = y["id"]
				break
			}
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

// unbilledUse lists what was used on a line and is on no document.
func (a *Engine) unbilledUse(s *State, b Billing, r *Resource, line int) (out []Row) {
	u := b.Usage
	used := a.resource(u.Resource)
	at, date := used.field(u.Charge).Key, used.field(u.Date).Key
	for _, x := range s.where(used.Route, used.field(u.Line).Key, float64(line)) {
		if y := s.find(r.Route, num(x[at])); y != nil {
			// A charge that came back from a document keeps what was used in its
			// days, unless somebody put that on another line or a later day.
			open, fresh := b.open(r, y)
			moved := num(y[r.field(b.Line).Key]) != line || argString(x, date) > argString(y, r.field(b.Through).Key)
			if !fresh && !(open && moved) {
				continue
			}
		}
		out = append(out, x)
	}
	return out
}

// heldBack tells whether a charge has to wait although a document is made now:
// a period of use that is not over yet.
func (a *Engine) heldBack(s *State, source record, rule LineRule, y Row) bool {
	b, ok := a.config.Billings[rule.Each]
	if !ok || b.Usage == nil || rule.Marks != b.Document || source.resource == nil {
		return false
	}
	r := a.resource(rule.Each)
	return b.running(r, y, a.day(0)) && a.eligible(Action{Resource: source.resource.Route, Scope: b.Agreement.Scope}, source.row)
}

func (b Billing) running(r *Resource, y Row, today string) bool {
	return b.Usage != nil && y[r.field(b.Kind).Key] == b.Kinds.Usage && y[r.field(b.Document).Key] == nil && argString(y, r.field(b.Through).Key) >= today
}

// billedUsage keeps what was used as it is once it is on a document, and an
// agreement with the party it began with.
func (a *Engine) billedUsage(s *State, r Resource, id int, input Row) error {
	for route, b := range a.config.Billings {
		if e := a.fixedOf(s, route, b, r, id, input); e != nil {
			return e
		}
		if e := a.takenOff(s, route, b, r, id, input); e != nil {
			return e
		}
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

// fixedOf refuses a change of what an agreement keeps once it is under way.
func (a *Engine) fixedOf(s *State, route string, b Billing, r Resource, id int, input Row) error {
	charges := a.resource(route)
	if charges.field(b.Link).Ref != r.Route || id == 0 || len(b.Agreement.Fixed) == 0 {
		return nil
	}
	x := s.find(r.Route, id)
	for _, name := range b.Agreement.Fixed {
		f := r.fieldOrNil(name)
		if v, given := input[name]; x == nil || f == nil || !given || v == x[f.Key] {
			continue
		}
		begun := slices.ContainsFunc(s.where(route, charges.field(b.Link).Key, float64(id)), func(y Row) bool { return y[charges.field(b.Document).Key] != nil })
		if b.Usage != nil && !begun {
			used, line := a.resource(b.Usage.Resource), a.resource(b.Lines.Resource)
			for _, z := range a.lineRows(*s, line.Route, id) {
				begun = begun || len(s.where(used.Route, used.field(b.Usage.Line).Key, z["id"])) > 0
			}
		}
		if begun {
			return fmt.Errorf("%s is under way, so its %s stays. End it and make a new one", a.recordTitle(r, x), strings.ToLower(f.Label))
		}
	}
	return nil
}

// takenOff refuses less use on a day that is billed. The next document would
// not give it back when that use was free.
func (a *Engine) takenOff(s *State, route string, b Billing, r Resource, id int, input Row) error {
	if b.Usage == nil || b.Usage.Resource != r.Route {
		return nil
	}
	charges := a.resource(route)
	x := Row{}
	if id != 0 {
		x = maps.Clone(s.find(r.Route, id))
	}
	for name, v := range input {
		if f := r.fieldOrNil(name); f != nil && x != nil {
			x[f.Key] = v
		}
	}
	date := argString(x, r.field(b.Usage.Date).Key)
	if date == "" {
		date = a.day(0)
	}
	if !slices.ContainsFunc(r.field(b.Usage.Charge).uses(a, charges), func(name string) bool { return decimal(x[r.field(name).Key]).Sign() < 0 }) {
		return nil
	}
	for _, y := range s.where(route, charges.field(b.Line).Key, x[r.field(b.Usage.Line).Key]) {
		if open, _ := b.open(charges, y); !open && y[charges.field(b.Kind).Key] == b.Kinds.Usage && argString(y, charges.field(b.From).Key) <= date && date <= argString(y, charges.field(b.Through).Key) {
			return fmt.Errorf("%s is billed already. Credit that document for what was less", a.readableDay(date))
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
			// A change that still waits for its day stays, and so does a period of
			// use that is not over yet.
			waits := y[r.field(b.Kind).Key] == b.Kinds.Extra && b.Kinds.Extra != "" && decimal(y[r.field(b.Share).Key]).Sign() == 0
			if _, fresh := b.open(r, y); fresh && !waits && !b.running(r, y, a.day(0)) && decimal(y[r.field(b.Quantity).Key]).Sign() == 0 {
				if e := a.keepCharge(s, r, y, Row{r.field(b.Left).Key: true}); e != nil {
					return e
				}
			}
		}
	}
	return nil
}

// adoptBills keeps the last day of agreements that were there before their
// billings. It was the last day on which a document was made, and becomes the
// last day of the period of that document.
func (a *Engine) adoptBills(s *State) {
	for route, b := range a.config.Billings {
		r := a.resource(route)
		of := a.resource(r.field(b.Link).Ref)
		x := a.config.Schedules.Items[b.Agreement.Schedule]
		if x.Repeat.Until == "" || len(s.all(route)) > 0 {
			continue
		}
		until := of.field(x.Repeat.Until).Key
		var ids []int
		for y := range a.each(s, of.Route) {
			if y[until] != nil && a.eligible(Action{Resource: of.Route, Scope: b.Agreement.Scope}, y) {
				ids = append(ids, num(y["id"]))
			}
		}
		for _, id := range ids {
			y := s.find(of.Route, id)
			at, ok := dated(y[of.field(x.Date).Key])
			if !ok || dayText(at) > argString(y, until) {
				continue
			}
			anchor := 0
			if x.Repeat.Day != "" {
				anchor = num(y[of.field(x.Repeat.Day).Key])
			}
			length := x.Repeat.length(of, y)
			for n := 0; dayText(at) <= argString(y, until) && n < mostPeriods; n++ {
				at, anchor = following(at, length, anchor)
			}
			s.edit(of.Route, id)[until] = dayText(at.AddDate(0, 0, -1))
		}
	}
}
