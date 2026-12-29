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
	// is billed for the rest of the period. Less counts from the next one, or
	// from its day as far as more was not billed yet.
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
	// Log is a text in which the framework keeps since when it plans the
	// charges, whether one was ever on a document, how the agreement ended, and
	// the days of every pause.
	Log string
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
type BillingUsage struct {
	Resource, Line, Charge, Date string
	// Free is a number of the charge: what is included in a period. Taken is
	// another one, in which the framework writes how much of that is on other
	// charges of the same period.
	Free  string `json:"Free,omitempty"`
	Taken string `json:"Taken,omitempty"`
}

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
		if !plain(of, g.Log, "string", true) {
			return bad("needs a text for its pauses")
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
		if u.Taken != "" && !plain(r, u.Taken, "number", false) {
			return bad("needs a number for what was billed before")
		}
		if (u.Free != "") != (u.Taken != "") || u.Free != "" && !numeric(r.fieldOrNil(u.Free)) {
			return bad("needs a number for what is free, and one for how much of it is taken")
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
			if e := a.planBill(s, b, &r, of, line, id, all); e != nil {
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
	// kept is a charge on a document that was taken back, of which these are
	// days. Its price stays when the agreement ended, or when it rose twice since.
	kept Row
	// within is the period of use that was reported late.
	within *billDays
}

// farDay is later than every day of an agreement.
var farDay = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)

// without gives the days of a stretch that are in none of the others.
func (d billDays) without(others []billDays) (out []billDays) {
	out = []billDays{d}
	for _, o := range others {
		var left []billDays
		for _, x := range out {
			if o.through.Before(x.from) || o.from.After(x.through) || o.through.Before(o.from) {
				left = append(left, x)
				continue
			}
			if before := x; o.from.After(x.from) {
				before.through = o.from.AddDate(0, 0, -1)
				left = append(left, before)
			}
			if after := x; o.through.Before(x.through) {
				after.from = o.through.AddDate(0, 0, 1)
				left = append(left, after)
			}
		}
		out = left
	}
	if d.through.Before(d.from) {
		return nil
	}
	return out
}

func (d billDays) has(t time.Time) bool { return !t.Before(d.from) && !t.After(d.through) }

// mostRests is how many pauses an agreement remembers.
const mostRests = 150

// raisedLine begins the line of a Log with the day of the rise before the last.
const raisedLine = "raised "

// restsOf keeps the pauses of an agreement in its Log and lists them. A
// pause begins on the day itself. It also keeps the day of the rise
// before the last one: a line does not know its price from before that.
func (a *Engine) restsOf(s *State, b Billing, of, line *Resource, id int, going, resting bool) (rests []billDays, raised time.Time, e error) {
	k := of.field(b.Agreement.Log).Key
	x := s.find(of.Route, id)
	was := argString(x, k)
	lines := strings.Split(was, "\n")
	if was == "" {
		lines = []string{a.day(0)}
	}
	if len(lines) < 2 || !strings.HasPrefix(lines[1], raisedLine) {
		lines = slices.Insert(lines, 1, raisedLine)
	}
	if last := b.Lines.Last; last != nil {
		k := line.field(last.Day).Key
		for _, z := range a.lineRows(*s, line.Route, id) {
			if old := a.state.find(line.Route, num(z["id"])); old != nil && old[k] != z[k] {
				lines[1] = max(lines[1], raisedLine+argString(old, k))
			}
		}
	}
	n := len(lines) - 1
	first, open := strings.CutSuffix(lines[n], "..")
	switch {
	case resting && !open:
		from := a.day(0)
		if was == "" {
			// It rested before it was planned here.
			from = "0001-01-01"
		}
		lines = append(lines, from+"..")
	case going && !resting && open:
		since := a.day(0)
		if name := b.Agreement.Since; name != "" && argString(x, of.field(name).Key) != "" {
			since = argString(x, of.field(name).Key)
		}
		if lines = lines[:n]; since > first {
			t, _ := dated(since)
			lines = append(lines, first+".."+dayText(t.AddDate(0, 0, -1)))
		}
	}
	if len(lines) > mostRests {
		lines = slices.Delete(lines, 2, len(lines)-mostRests+2)
	}
	if text := strings.Join(lines, "\n"); text != was {
		before := maps.Clone(x)
		x = s.edit(of.Route, id)
		x[k] = text
		a.touch(*of, x)
		if e := a.carry(s, *of, before, x); e != nil {
			return nil, raised, e
		}
	}
	raised, _ = dated(strings.TrimPrefix(lines[1], raisedLine))
	for _, line := range lines[2:] {
		from, through, _ := strings.Cut(line, "..")
		one := billDays{through: farDay}
		one.from, _ = dated(from)
		if through != "" {
			one.through, _ = dated(through)
		}
		rests = append(rests, one)
	}
	return rests, raised, nil
}

// billedWord follows the first day in a Log once a charge was on a document.
// turnedWord follows with the rhythm from before the last change of it, and the
// date on which the new one began. endedWord follows when the agreement ended, with the date that its next
// document had, and nowWord when it ended before everything was billed.
const (
	billedWord = " billed"
	turnedWord = " was "
	endedWord  = " ended "
	nowWord    = " now"
)

// logOf reads the first line of the Log of an agreement.
func (a *Engine) logOf(b Billing, of *Resource, x Row) (ran bool, turned time.Time, old string, grid time.Time, now bool) {
	line, _, _ := strings.Cut(argString(x, of.field(b.Agreement.Log).Key), "\n")
	line, end, ended := strings.Cut(line, endedWord)
	if ended {
		end, now = strings.CutSuffix(end, nowWord)
		grid, _ = dated(end)
	}
	line, turn, _ := strings.Cut(line, turnedWord)
	old, day, _ := strings.Cut(turn, " ")
	turned, _ = dated(day)
	return strings.HasSuffix(line, billedWord), turned, old, grid, now
}

// logged writes the first line of the Log of an agreement.
func (a *Engine) logged(s *State, b Billing, r, of *Resource, id int, going, running bool) error {
	k := of.field(b.Agreement.Log).Key
	x, was := s.find(of.Route, id), a.state.find(of.Route, id)
	routine := a.config.Schedules.Items[b.Agreement.Schedule]
	line, rest, _ := strings.Cut(argString(x, k), "\n")
	first, _, ended := strings.Cut(line, endedWord)
	first, turn, _ := strings.Cut(first, turnedWord)
	if running && !strings.HasSuffix(first, billedWord) {
		first += billedWord
	}
	if was != nil && going {
		if old, now, day := routine.Repeat.length(of, was), routine.Repeat.length(of, x), argString(was, of.field(routine.Date).Key); old != now && day != "" {
			// A rhythm that is changed twice before it begins counts once.
			if before, at, _ := strings.Cut(turn, " "); at == day {
				old = before
			}
			if turn = old + " " + day; old == now {
				turn = ""
			}
		}
	}
	if turn != "" {
		first += turnedWord + turn
	}
	switch {
	case going:
		line = first
	case ended:
		line = first + line[strings.Index(line, endedWord):]
	default:
		line = first
		if was != nil && argString(was, of.field(routine.Date).Key) != "" && a.eligible(Action{Resource: of.Route, Scope: b.Agreement.Scope}, was) {
			line += endedWord + argString(was, of.field(routine.Date).Key)
			until := ""
			if name := routine.Repeat.Until; name != "" {
				until = argString(x, of.field(name).Key)
			}
			left := slices.ContainsFunc(s.where(r.Route, r.field(b.Link).Key, float64(id)), func(y Row) bool {
				open, _ := b.open(r, y)
				return open && decimal(y[r.field(b.Quantity).Key]).Sign() > 0
			})
			if until >= a.day(0) || left {
				line += nowWord
			}
		}
	}
	text := line + "\n" + rest
	if text == argString(x, k) {
		return nil
	}
	before := maps.Clone(x)
	x = s.edit(of.Route, id)
	x[k] = text
	a.touch(*of, x)
	return a.carry(s, *of, before, x)
}

func (a *Engine) planBill(s *State, b Billing, r, of, line *Resource, id int, all bool) error {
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
	stretch := func(y Row) (d billDays) {
		d.from, _ = day(r, y, b.From)
		d.through, _ = day(r, y, b.Through)
		return
	}
	extraOf := func(y Row) bool { return b.Kinds.Extra != "" && y[key(r, b.Kind)] == b.Kinds.Extra }
	// settled is a change that the next charge had in it from its first day.
	settled := func(y Row) bool {
		return extraOf(y) && y[key(r, b.Left)] == true && y[key(r, b.Document)] == nil && decimal(y[key(r, b.Share)]).Sign() == 0
	}
	// goesOn is the rest of a change that was billed up to a last day, which was
	// taken back later. It has a Number, because the quantity holds already.
	goesOn := func(y Row) bool { return extraOf(y) && y[key(r, b.Number)] != nil }
	partOf := func(y, z Row) bool {
		return goesOn(y) && num(z["id"]) < num(y["id"]) && y[key(r, b.To)] == z[key(r, b.To)] && y[key(r, b.Was)] == z[key(r, b.Was)] && stretch(z).from.Before(stretch(y).from)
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
	rests, older, e := a.restsOf(s, b, of, line, id, going, resting)
	if e != nil {
		return e
	}
	// A line that joins an agreement later counts from the next bill on.
	running, ever := false, false
	for _, list := range charges {
		for _, y := range list {
			// A document that was taken back does not count, also not in the save
			// that takes it back. A charge that is left out is on none.
			if _, fresh := b.open(r, y); !fresh {
				ever = true
			}
			if y[key(r, b.Document)] != nil && !slices.Contains(b.Again, plain(y[key(r, b.State)])) {
				running = true
			}
		}
	}
	if e := a.logged(s, b, r, of, id, going, ever); e != nil {
		return e
	}
	x = s.find(of.Route, id)
	ran, turned, slower, grid, now := a.logOf(b, of, x)
	if dueSet {
		grid = next
	}
	length := routine.Repeat.length(of, x)
	anchor := 0
	if routine.Repeat.Day != "" {
		anchor = num(x[key(of, routine.Repeat.Day)])
	}
	ahead := g.When == "" || x[key(of, g.When)] != g.Later
	end, ends := day(of, x, routine.Repeat.Until)
	start, begun := day(of, x, g.Start)
	was := a.state.find(of.Route, id)
	// opening tells that the application opens, so that nothing is new.
	opening := all && was == nil
	shifted := was != nil && was[key(of, routine.Date)] != x[key(of, routine.Date)]
	drop := func(y Row) error {
		s.remove(r.Route, num(y["id"]))
		return a.carry(s, *r, y, Row{})
	}
	release := func(y Row) (Row, error) {
		e := a.keepCharge(s, r, y, Row{key(r, b.Document): nil})
		return s.find(r.Route, num(y["id"])), e
	}
	// empty keeps the days of a charge and bills none of them for now. The price
	// is then the one of a full period.
	empty := func(y Row, full *big.Rat) error {
		want := Row{key(r, b.Share): 0.0}
		if b.Part != "" {
			want[key(r, b.Part)] = 0.0
			if full != nil {
				want[key(r, b.Price)] = a.in(*r, *r.field(b.Price), y).round(full)
			}
		} else {
			want[key(r, b.Price)] = 0.0
		}
		return a.keepCharge(s, r, y, want)
	}
	// parts is how many periods some days are.
	parts := func(d billDays) *big.Rat { return periodsIn(d.from, d.through, grid, length, anchor) }
	// period is the whole period with a day.
	period := func(t time.Time) (d billDays) {
		grid, length := grid, length
		if t.Before(turned) {
			grid, length = turned, slower
		}
		if grid.IsZero() {
			return
		}
		n := 0
		for ; n < mostPeriods && !stepped(grid, length, anchor, n).After(t); n++ {
		}
		for ; n > -mostPeriods && stepped(grid, length, anchor, n).After(t); n-- {
		}
		return billDays{from: stepped(grid, length, anchor, n), through: stepped(grid, length, anchor, n+1).AddDate(0, 0, -1)}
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
		if raised && l.Next != nil && going && was != nil && was[key(of, l.Next.Day)] != x[key(of, l.Next.Day)] {
			if t, ok := day(of, x, l.Next.Day); ok && !t.After(raisedOn) {
				return fmt.Errorf("%s has a new price from %s already. Choose a later day for the next one", a.recordTitle(*line, z), a.readableDay(dayText(raisedOn)))
			}
		}

		// What is on a document that counts stays as it is. All other days that
		// were delivered are planned from what holds now.
		var planned, pins, extra, changes, mains []Row
		covered, billed := time.Time{}, false
		for _, y := range charges[at] {
			open, fresh := b.open(r, y)
			if extraOf(y) {
				changes = append(changes, y)
			}
			switch {
			case settled(y), open && extraOf(y):
				if open && !fresh && going {
					var e error
					if y, e = release(y); e != nil {
						return e
					}
				}
				extra = append(extra, y)
			case extraOf(y):
			case !open:
				mains = append(mains, y)
				if t := stretch(y).through; !billed || t.After(covered) {
					covered, billed = t, true
				}
			default:
				// A price that rose twice since is not known any more, so a charge
				// from before that keeps its own.
				if !fresh && (!going || stretch(y).from.Before(older)) {
					pins = append(pins, maps.Clone(y))
				} else if !fresh {
					var e error
					if y, e = release(y); e != nil {
						return e
					}
				}
				planned = append(planned, y)
			}
		}
		byDay := func(x, y Row) int {
			if c := strings.Compare(argString(x, key(r, b.From)), argString(y, key(r, b.From))); c != 0 {
				return c
			}
			return num(x["id"]) - num(y["id"])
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
		// limit is the last day that can be billed at all.
		limit := farDay
		if ends {
			limit = end
		}
		if limited && final.Before(limit) {
			limit = final
		}
		if used && old != nil && was != nil {
			before := farDay
			if t, ok := day(of, was, routine.Repeat.Until); ok {
				before = t
			}
			if t, ok := day(line, old, l.Until); ok && t.Before(before) {
				before = t
			}
			if limit.Before(before) {
				for _, y := range a.unbilledUse(s, b, r, at) {
					if d := argString(y, a.resource(b.Usage.Resource).field(b.Usage.Date).Key); d > dayText(limit) {
						return fmt.Errorf("%s has use on %s that is not billed yet. Choose that day or a later one, or remove that use", a.recordTitle(*line, z), a.readableDay(d))
					}
				}
			}
		}
		// unit is the price of a full period on a charge.
		unit := func(y Row) *big.Rat {
			price, share := decimal(y[key(r, b.Price)]), decimal(y[key(r, b.Share)])
			if y[key(r, b.Kind)] == b.Kinds.Usage && b.Usage != nil || share.Sign() == 0 || b.Part != "" && decimal(y[key(r, b.Part)]).Cmp(big.NewRat(1, 1)) != 0 {
				return price
			}
			if raised && z[key(line, l.Last.Price)] != nil {
				before := decimal(z[key(line, l.Last.Price)])
				if decimal(a.in(*r, *r.field(b.Price), y).round(new(big.Rat).Mul(before, share))).Cmp(price) == 0 {
					return before
				}
			}
			return new(big.Rat).Quo(price, share)
		}
		pinned := func(t time.Time) Row {
			for _, y := range pins {
				if stretch(y).has(t) {
					return y
				}
			}
			return nil
		}
		// whole is the price of a full period that begins on a day.
		whole := func(from time.Time) *big.Rat {
			if y := pinned(from); y != nil {
				return unit(y)
			}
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
		priced := func(want Row, full, share *big.Rat, y Row) {
			f := a.in(*r, *r.field(b.Price), y)
			exact := new(big.Rat).Mul(full, share)
			price := f.round(exact)
			if b.Part != "" {
				want[key(r, b.Part)] = 1.0
				// Half a percent is the most that rounding may change.
				off := new(big.Rat).Sub(decimal(price), exact)
				if off.Abs(off).Mul(off, big.NewRat(200, 1)).Cmp(exact) > 0 {
					price = f.round(full)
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
				if goesOn(y) {
					continue
				}
				if d, ok := day(r, y, b.From); ok && d.After(t) && s.find(r.Route, num(y["id"])) != nil {
					return s.find(r.Route, num(y["id"]))[key(r, b.Was)]
				}
			}
			return z[key(line, l.Quantity)]
		}

		// more is what a change on a document adds to the days it covers.
		more := func(y Row) *big.Rat {
			if open, _ := b.open(r, y); open || b.Paid == "" || y[key(r, b.Left)] == true || decimal(y[key(r, b.Share)]).Sign() == 0 {
				return new(big.Rat)
			}
			n := new(big.Rat).Sub(decimal(y[key(r, b.To)]), decimal(y[key(r, b.Paid)]))
			if n.Sign() < 0 {
				n.SetInt64(0)
			}
			return n
		}
		// number is the quantity of a period that begins on a day. What is billed
		// already as a change is not billed again when the period comes back.
		number := func(t time.Time) any {
			sum := new(big.Rat)
			for _, y := range changes {
				if n := more(y); n.Sign() > 0 && stretch(y).has(t) {
					sum.Add(sum, n)
				}
			}
			if sum.Sign() == 0 {
				return after(t)
			}
			if sum.Sub(decimal(after(t)), sum); sum.Sign() < 0 {
				sum.SetInt64(0)
			}
			return r.field(b.Number).round(sum)
		}
		var list []billDays
		own, ownDay := day(line, z, l.From)
		// joins tells that the line goes on from now, while the agreement is
		// billed: it is new, or somebody took away its own first day. One that
		// is billed already keeps the first day of that, also for when its
		// documents are taken back. Opening the application makes no line new.
		joins := !ownDay && l.From != "" && running && !opening && (old == nil && !billed || old != nil && old[key(line, l.From)] != nil)
		if going {
			// The first bill begins on the first day, or one period back without one.
			from := stepped(next, length, anchor, -1)
			if !billed && (!begun || running) && ahead && !used {
				from = next
			}
			if !billed && len(planned) > 0 && (running || ran || !shifted) {
				// Days that were up for billing stay so while other lines go on.
				if t := stretch(planned[0]).from; t.Before(from) {
					from = t
				}
			}
			if billed {
				// Everything since its first charge is on a document or on the next.
				for i, y := range slices.Concat(mains, planned) {
					if t := stretch(y).from; i == 0 || t.Before(from) {
						from = t
					}
				}
				if begun && start.After(from) {
					from = start
				}
			} else if begun && (start.After(from) || (!running || len(rests) > 0 && l.From != "" && !joins) && start.Before(from)) {
				// A line that joined later has its own first day. This one was
				// there from the start, and a pause can be why nothing of it is
				// billed while other lines are.
				from = start
			}
			if ownDay && (own.After(from) || billed || running || begun) {
				if from = own; begun && start.After(from) {
					from = start
				}
			}
			if joins {
				// It joined later, and stays so when nothing is billed any more.
				z = s.edit(line.Route, at)
				z[key(line, l.From)] = dayText(from)
				a.touch(*line, z)
				own, ownDay = from, true
			}
			through := next.AddDate(0, 0, -1)
			if ahead && !used {
				through = stepped(next, length, anchor, 1).AddDate(0, 0, -1)
			}
			if through.After(limit) {
				through = limit
			}
			done := []billDays{}
			for _, y := range mains {
				done = append(done, stretch(y))
			}
			if !used {
				done = append(done, rests...)
			}
			// A period that was planned on its own stays on its own. Another one
			// begins where the price or the quantity is different. Each period of
			// use has its own free part.
			apart := map[string]bool{}
			for _, y := range planned {
				apart[argString(y, key(r, b.From))] = true
				apart[dayText(stretch(y).through.AddDate(0, 0, 1))] = true
			}
			for _, one := range (billDays{from: from, through: through}).without(done) {
				if used {
					for n := 0; n < mostPeriods && !one.from.After(one.through); n++ {
						some := one
						if p := period(one.from); p.through.Before(one.through) && !p.through.Before(one.from) {
							some.through = p.through
						}
						some.kept = pinned(some.from)
						list = append(list, some)
						one.from = some.through.AddDate(0, 0, 1)
					}
					continue
				}
				n := 0
				for ; n > -mostPeriods && stepped(next, length, anchor, n).After(one.from); n-- {
				}
				begin := one.from
				// A change on a document ends within these days, so what follows
				// has another quantity.
				var cuts []time.Time
				for _, y := range changes {
					if t := stretch(y).through.AddDate(0, 0, 1); more(y).Sign() > 0 && t.After(one.from) && !t.After(one.through) {
						cuts = append(cuts, t)
					}
				}
				slices.SortFunc(cuts, time.Time.Compare)
				cut := func(until time.Time) {
					for _, t := range cuts {
						if t.After(begin) && t.Before(until) && number(t) != number(begin) {
							list = append(list, billDays{from: begin, through: t.AddDate(0, 0, -1), kept: pinned(begin)})
							begin = t
						}
					}
				}
				for n++; n < mostPeriods; n++ {
					t := stepped(next, length, anchor, n)
					if t.After(one.through) {
						break
					}
					cut(t)
					if t.After(begin) && (apart[dayText(t)] || whole(t).Cmp(whole(begin)) != 0 || number(t) != number(begin)) {
						list = append(list, billDays{from: begin, through: t.AddDate(0, 0, -1), kept: pinned(begin)})
						begin = t
					}
				}
				cut(farDay)
				list = append(list, billDays{from: begin, through: one.through, kept: pinned(begin)})
			}
		} else {
			done := []billDays{{from: limit.AddDate(0, 0, 1), through: farDay}}
			if limit.Equal(farDay) {
				done = nil
			}
			if !used {
				done = append(done, rests...)
			}
			for _, y := range pins {
				for _, one := range stretch(y).without(done) {
					one.kept = y
					list = append(list, one)
				}
			}
			if used && ends && !now {
				list = append(list, a.lateUse(s, b, r, at, limit, mains, list, period)...)
			}
			slices.SortStableFunc(list, func(x, y billDays) int { return x.from.Compare(y.from) })
		}
		if raised && old != nil && old[key(line, l.Last.Day)] != z[key(line, l.Last.Day)] {
			if d := argString(old, key(line, l.Last.Day)); d > a.day(0) {
				return fmt.Errorf("%s has a new price from %s already. Choose a later day for the next one", a.recordTitle(*line, z), a.readableDay(d))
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
		free := func(fits func(y Row) bool) Row {
			for i, y := range planned {
				if fits(y) {
					planned = slices.Delete(planned, i, i+1)
					return y
				}
			}
			return nil
		}
		same := make([]Row, len(list))
		for i, one := range list {
			same[i] = free(func(y Row) bool {
				return argString(y, key(r, b.From)) == dayText(one.from) && (one.kept == nil) == (y[key(r, b.Document)] == nil)
			})
		}
		var current []Row
		for i, one := range list {
			y := same[i]
			if y == nil && one.kept == nil {
				y = free(func(y Row) bool { return y[key(r, b.Document)] == nil && !stretch(y).from.After(limit) })
			}
			share := big.NewRat(1, 1)
			if going {
				share = periodsIn(one.from, one.through, next, length, anchor)
			} else if one.kept != nil {
				all := stretch(one.kept)
				share = decimal(one.kept[key(r, b.Share)])
				if one.from != all.from || one.through != all.through {
					part := big.NewRat(daysFrom(one.from, one.through), daysFrom(all.from, all.through))
					if full := new(big.Rat); !grid.IsZero() {
						if full = parts(all); full.Sign() > 0 {
							part = new(big.Rat).Quo(parts(one), full)
						}
					}
					share = part.Mul(part, share)
				}
			}
			want := Row{key(r, b.Number): number(one.from), key(r, b.Link): float64(id), key(r, b.Line): float64(at), key(r, b.Kind): kind, key(r, b.From): dayText(one.from), key(r, b.Through): dayText(one.through), key(r, b.Share): r.field(b.Share).round(share)}
			if one.kept != nil {
				want[key(r, b.Kind)] = one.kept[key(r, b.Kind)]
				want[key(r, b.Number)] = one.kept[key(r, b.Number)]
			}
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
				if one.kept != nil {
					y[key(r, b.Document)] = one.kept[key(r, b.Document)]
				}
				a.fill(s, *r, Row{}, y, Row{}, true)
				priced(y, whole(one.from), price, y)
				s.put(r.Route, y)
				if _, e := a.calculate(s, *r, y); e != nil {
					return e
				}
				if e := a.carry(s, *r, Row{}, y); e != nil {
					return e
				}
			}
			priced(want, whole(one.from), price, y)
			if e := a.keepCharge(s, r, y, want); e != nil {
				return e
			}
			current = append(current, s.find(r.Route, num(y["id"])))
		}
		// Days after the last one wait until that day changes. Without them it
		// would not be known where the days of a line begin.
		var gone []Row
		// first tells that nothing else remembers that days were billed from t on.
		first := func(t time.Time) bool {
			return going && billed && !(begun && t.Before(start)) && !(ownDay && t.Before(own)) &&
				!slices.ContainsFunc(mains, func(y Row) bool { return !stretch(y).from.After(t) }) &&
				!slices.ContainsFunc(list, func(d billDays) bool { return !d.from.After(t) })
		}
		for _, y := range planned {
			linked := y[key(r, b.Document)] != nil
			if first(stretch(y).from) {
				// A pause has all its days, or the next bill comes before them.
				// They were billed before, and may be owed again later.
				if e := empty(y, unit(y)); e != nil {
					return e
				}
				continue
			}
			if stretch(y).from.After(limit) && (linked || going && (!billed || stretch(y).from.Before(covered))) {
				if e := empty(y, unit(y)); e != nil {
					return e
				}
				continue
			}
			if linked {
				var e error
				if y, e = release(y); e != nil {
					return e
				}
			}
			gone = append(gone, y)
		}
		if b.Usage != nil {
			var open []Row
			if used {
				open = current
			}
			if e := a.tieUsage(s, b, r, at, open); e != nil {
				return e
			}
			// What is free counts once in a period, whichever charges have it.
			for i, y := range open {
				if b.Usage.Taken == "" {
					break
				}
				p := period(list[i].from)
				if list[i].within != nil {
					p = *list[i].within
				}
				taken := new(big.Rat)
				for _, z := range slices.Concat(mains, open[:i]) {
					z = s.find(r.Route, num(z["id"]))
					if d := stretch(z); z[key(r, b.Kind)] == b.Kinds.Usage && p.has(d.from) && p.has(d.through) {
						taken.Add(taken, a.freeOn(s, b, r, z))
					}
				}
				if e := a.keepCharge(s, r, s.find(r.Route, num(y["id"])), Row{key(r, b.Usage.Taken): r.field(b.Usage.Taken).round(taken)}); e != nil {
					return e
				}
			}
		}
		for _, y := range gone {
			if e := drop(s.find(r.Route, num(y["id"]))); e != nil {
				return e
			}
		}

		// A change within days that are on a document already, or go on the next.
		// Without a first day, the days before the first bill were billed elsewhere.
		elsewhere := !begun && !ownDay
		if !billed && !begun && !running && !ran && ahead && !used {
			covered, billed = next.AddDate(0, 0, -1), true
		}
		slices.SortFunc(extra, byDay)
		asked := extra
		if opening {
			// What is saved was right when somebody asked for it.
			asked = nil
		}
		if e := a.checkChanges(s, b, r, asked, changes, limit, func() (time.Time, bool) {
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
		counting := len(mains)
		if going && b.Paid != "" {
			for _, y := range changes {
				to, first := decimal(y[key(r, b.To)]), time.Time{}
				if more(y).Sign() == 0 {
					continue
				}
				for _, z := range mains {
					// The first day that is billed for less than there was.
					t := stretch(y).through.AddDate(0, 0, 1)
					if d := stretch(z); d.from.After(t) {
						t = d.from
					}
					if !stretch(z).has(t) || t.After(limit) || !first.IsZero() && !t.Before(first) || z[key(r, b.Number)] == nil || decimal(z[key(r, b.Number)]).Cmp(to) >= 0 || decimal(after(t)).Cmp(to) < 0 {
						continue
					}
					if !slices.ContainsFunc(changes, func(z Row) bool {
						open, _ := b.open(r, z)
						return !open && stretch(z).has(t) && decimal(z[key(r, b.To)]).Cmp(to) >= 0 && decimal(z[key(r, b.Share)]).Sign() > 0
					}) {
						first = t
					}
				}
				var part Row
				for _, z := range changes {
					if partOf(z, y) {
						part = z
					}
				}
				if part != nil {
					if open, _ := b.open(r, part); open && !first.IsZero() && !stretch(part).from.Equal(first) {
						if e := a.keepCharge(s, r, part, Row{key(r, b.From): dayText(first)}); e != nil {
							return e
						}
						for _, list := range [][]Row{extra, changes} {
							for i, z := range list {
								if z["id"] == part["id"] {
									list[i] = s.find(r.Route, num(z["id"]))
								}
							}
						}
					}
					continue
				}
				if first.IsZero() {
					continue
				}
				t := first
				z := Row{"id": float64(max(s.Sequences[r.Route], s.last(r.Route)) + 1), "version": 1.0, key(r, b.Left): false, key(r, b.Link): float64(id), key(r, b.Line): float64(at), key(r, b.Kind): b.Kinds.Extra,
					key(r, b.From): dayText(t), key(r, b.Through): dayText(t), key(r, b.Share): 0.0, key(r, b.Price): 0.0, key(r, b.Number): y[key(r, b.To)], key(r, b.Was): y[key(r, b.Was)], key(r, b.To): y[key(r, b.To)]}
				a.fill(s, *r, Row{}, z, Row{}, true)
				z[key(r, b.Was)] = y[key(r, b.Was)]
				s.put(r.Route, z)
				if _, e := a.calculate(s, *r, z); e != nil {
					return e
				}
				if e := a.carry(s, *r, Row{}, z); e != nil {
					return e
				}
				extra = append(extra, s.find(r.Route, num(z["id"])))
				changes = append(changes, z)
			}
			slices.SortFunc(extra, byDay)
			slices.SortFunc(changes, byDay)
		}
		mains = append(mains, current...)
		inside := func(t time.Time) bool {
			return slices.ContainsFunc(list, func(d billDays) bool { return d.has(t) && t.After(d.from) })
		}
		// replaced are changes that another one on the same day takes the place of.
		replaced := map[int]bool{}
		for i, y := range extra {
			if at, _ := day(r, y, b.From); i+1 < len(extra) && going && !goesOn(y) && !goesOn(extra[i+1]) && stretch(extra[i+1]).from.Equal(at) && !(settled(y) && billed && !at.After(covered) && !inside(at)) {
				replaced[num(y["id"])] = true
			}
		}
		for i, y := range extra {
			at, _ := day(r, y, b.From)
			if settled(y) && (!going || billed && !at.After(covered) && !inside(at)) {
				continue
			}
			if !going {
				if _, fresh := b.open(r, y); fresh {
					if e := drop(y); e != nil {
						return e
					}
					continue
				}
				// It ended, so only days after the last one and of a pause can go.
				all := stretch(y)
				share := decimal(y[key(r, b.Share)])
				left := all.without(append([]billDays{{from: limit.AddDate(0, 0, 1), through: farDay}}, rests...))
				if share.Sign() == 0 || len(left) == 1 && left[0].from == all.from && left[0].through == all.through {
					continue
				}
				want, sum, days := Row{}, new(big.Rat), int64(0)
				for _, d := range left {
					if days += daysFrom(d.from, d.through); !grid.IsZero() {
						sum.Add(sum, parts(d))
					}
					want[key(r, b.Through)] = dayText(d.through)
				}
				if grid.IsZero() {
					sum.Mul(share, big.NewRat(days, daysFrom(all.from, all.through)))
				}
				if sum.Cmp(share) < 0 {
					share = sum
				}
				want[key(r, b.Share)] = r.field(b.Share).round(share)
				priced(want, unit(y), share, y)
				if e := a.keepCharge(s, r, y, want); e != nil {
					return e
				}
				continue
			}
			if goesOn(y) {
				whole := slices.ContainsFunc(changes, func(z Row) bool {
					z = s.find(r.Route, num(z["id"]))
					if z == nil || !partOf(y, z) {
						return false
					}
					open, _ := b.open(r, z)
					return !open && y[key(r, b.Left)] != true
				})
				if !whole || at.After(limit) {
					if e := drop(y); e != nil {
						return e
					}
					continue
				}
			}
			if i+1 < len(extra) && !goesOn(y) && !goesOn(extra[i+1]) && argString(extra[i+1], key(r, b.From)) == dayText(at) {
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
				first := false
				for _, one := range list {
					if billed && !one.from.After(covered) {
						continue
					}
					first = !at.After(one.from)
					break
				}
				for _, one := range list {
					if at.After(one.from) && !at.After(one.through) {
						last, waits = one.through, false
					}
				}
				if first {
					// The next charge has the new quantity. Days before it that come
					// back from a document still need to know the one from before.
					e := error(nil)
					if counting > 0 || len(list) > 0 && list[0].from.Before(at) {
						want := Row{key(r, b.Through): dayText(at), key(r, b.Share): 0.0, key(r, b.Price): 0.0, key(r, b.Left): true}
						if b.Paid != "" {
							want[key(r, b.Paid)] = y[key(r, b.To)]
						}
						e = a.keepCharge(s, r, y, want)
					} else {
						e = drop(y)
					}
					if e != nil {
						return e
					}
					continue
				}
			}
			if last.After(limit) {
				last = limit
			}
			for _, z := range changes {
				// A later change to less takes over on its day.
				if d := stretch(z).from; !goesOn(z) && !replaced[num(z["id"])] && d.After(at) && !d.After(last) && decimal(z[key(r, b.To)]).Cmp(decimal(y[key(r, b.To)])) < 0 && s.find(r.Route, num(z["id"])) != nil {
					last = d.AddDate(0, 0, -1)
				}
			}
			// Some of these days may have been billed for another quantity or price
			// than others. What is left to pay is an average over all of them.
			type level struct {
				billDays
				n     *big.Rat
				whole *big.Rat
				// all says that n is everything that is billed for these days, and
				// billed that a change is on a document already.
				all, billed bool
			}
			var levels []level
			earliest := farDay
			for i, z := range mains {
				if d := stretch(z); z[key(r, b.Number)] != nil && z[key(r, b.Kind)] != b.Kinds.Extra {
					n := decimal(z[key(r, b.Number)])
					if i >= counting {
						n = decimal(after(d.from))
					}
					levels = append(levels, level{d, n, whole(d.from), i >= counting, false})
					if d.from.Before(earliest) {
						earliest = d.from
					}
				}
			}
			if elsewhere && at.Before(earliest) {
				levels = append(levels, level{billDays{from: at, through: earliest.AddDate(0, 0, -1)}, decimal(y[key(r, b.Was)]), whole(at), false, false})
			}
			for _, z := range changes {
				z = s.find(r.Route, num(z["id"]))
				if z == nil || b.Paid == "" || z["id"] == y["id"] || byDay(z, y) > 0 && !partOf(z, y) || decimal(z[key(r, b.Share)]).Sign() == 0 {
					continue
				}
				open, _ := b.open(r, z)
				levels = append(levels, level{stretch(z), decimal(z[key(r, b.To)]), nil, false, !open})
			}
			before, to := decimal(y[key(r, b.Was)]), new(big.Rat)
			if b.To != "" {
				to = decimal(y[key(r, b.To)])
			}
			sum, price, due, until := new(big.Rat), new(big.Rat), new(big.Rat), at
			var most *billDays // The days up to the last one with something to pay.
			mostSum, mostPrice := new(big.Rat), new(big.Rat)
			for f := at; !waits && !f.After(last); {
				t, paid, full := last, (*big.Rat)(nil), (*big.Rat)(nil)
				// The number of an open period leaves out what a change on a
				// document added to its first day.
				counts := func(z level) bool {
					return !z.billed || !slices.ContainsFunc(levels, func(y level) bool { return y.all && y.has(f) && z.has(y.from) })
				}
				for _, z := range levels {
					if z.from.After(f) && !z.from.After(t) {
						t = z.from.AddDate(0, 0, -1)
					}
					if z.has(f) {
						if z.through.Before(t) {
							t = z.through
						}
						if z.whole != nil {
							full = z.whole
						}
						if (paid == nil || z.n.Cmp(paid) > 0) && counts(z) {
							paid = z.n
						}
					}
				}
				if paid == nil {
					paid = before
				}
				if full != nil {
					// Days of a pause are on no charge.
					part := periodsIn(f, t, next, length, anchor)
					cost := new(big.Rat).Mul(part, full)
					sum.Add(sum, part)
					price.Add(price, cost)
					if more := new(big.Rat).Sub(to, paid); more.Sign() > 0 {
						due.Add(due, more.Mul(more, cost))
					}
					until = t
					if new(big.Rat).Sub(to, paid).Sign() > 0 {
						most = &billDays{from: at, through: t}
						mostSum.Set(sum)
						mostPrice.Set(price)
					}
				}
				f = t.AddDate(0, 0, 1)
			}
			if most != nil {
				until, sum, price = most.through, mostSum, mostPrice
			}
			if sum.Sign() == 0 {
				want := Row{key(r, b.Through): dayText(at), key(r, b.Share): 0.0, key(r, b.Price): 0.0, key(r, b.Left): false}
				if b.Paid != "" {
					want[key(r, b.Paid)] = y[key(r, b.To)]
				}
				if e := a.keepCharge(s, r, y, want); e != nil {
					return e
				}
				continue
			}
			want := Row{key(r, b.Through): dayText(until), key(r, b.Share): r.field(b.Share).round(sum), key(r, b.Left): false}
			priced(want, new(big.Rat).Quo(price, sum), sum, y)
			if b.Paid != "" {
				paid := new(big.Rat).Set(to)
				if price.Sign() > 0 {
					paid.Sub(paid, due.Quo(due, price))
				}
				want[key(r, b.Paid)] = r.field(b.Paid).round(paid)
			}
			if e := a.keepCharge(s, r, y, want); e != nil {
				return e
			}
		}
	}
	// A line that is on a document stays, so that its days can come back.
	for at, list := range charges {
		if known[at] {
			continue
		}
		for _, y := range list {
			open, _ := b.open(r, y)
			if before := a.state.find(r.Route, num(y["id"])); !open && y[key(r, b.Left)] != true && l.Until != "" && before != nil {
				if z := a.state.find(line.Route, num(before[key(r, b.Line)])); z != nil && s.find(line.Route, num(z["id"])) == nil {
					return fmt.Errorf("%s is on a document. Give it a last day instead of removing it", a.recordTitle(*line, z))
				}
			}
			if open {
				if e := drop(y); e != nil {
					return e
				}
			}
		}
	}
	return nil
}

// lateUse lists the days of use that was reported after the last document of an
// agreement that ended. What was billed in the same period before has taken its
// part of what is free.
func (a *Engine) lateUse(s *State, b Billing, r *Resource, line int, limit time.Time, mains []Row, open []billDays, period func(time.Time) billDays) (out []billDays) {
	used := a.resource(b.Usage.Resource)
	from, through := r.field(b.From).Key, r.field(b.Through).Key
	type late struct{ first, last, from, through string }
	groups := map[string]*late{}
	for _, y := range a.unbilledUse(s, b, r, line) {
		// A charge that came back takes the use of its days.
		d := argString(y, used.field(b.Usage.Date).Key)
		t, _ := dated(d)
		if t.After(limit) || slices.ContainsFunc(open, func(z billDays) bool { return z.has(t) }) {
			continue
		}
		id, whole := 0, late{}
		for _, z := range mains {
			if z[r.field(b.Kind).Key] == b.Kinds.Usage && argString(z, from) <= d && d <= argString(z, through) && (id == 0 || num(z["id"]) < id) {
				id, whole = num(z["id"]), late{"", "", argString(z, from), argString(z, through)}
			}
		}
		if p := period(t); !p.from.IsZero() && (id == 0 || whole.from >= dayText(p.from) && whole.through <= dayText(p.through)) {
			whole.from, whole.through = dayText(p.from), dayText(p.through)
		}
		one := groups[whole.from]
		if one == nil {
			one = &late{d, d, whole.from, whole.through}
			groups[whole.from] = one
		}
		one.first, one.last = min(one.first, d), max(one.last, d)
	}
	for _, one := range groups {
		if one.from == "" {
			one.from, one.through = one.first, one.last
		}
		f, _ := dated(one.first)
		t, _ := dated(one.last)
		whole := billDays{}
		whole.from, _ = dated(one.from)
		whole.through, _ = dated(one.through)
		out = append(out, billDays{from: f, through: t, within: &whole})
	}
	return out
}

// freeOn is how much of what is free in a period one charge of use has.
func (a *Engine) freeOn(s *State, b Billing, r *Resource, y Row) *big.Rat {
	used, sum := a.resource(b.Usage.Resource), new(big.Rat)
	link := used.field(b.Usage.Charge)
	for _, x := range s.where(used.Route, link.Key, y["id"]) {
		for _, name := range link.uses(a, r) {
			sum.Add(sum, decimal(x[used.field(name).Key]))
		}
	}
	if b.Usage.Free != "" {
		left := new(big.Rat).Sub(decimal(y[r.field(b.Usage.Free).Key]), decimal(y[r.field(b.Usage.Taken).Key]))
		if left.Cmp(sum) < 0 {
			sum = left
		}
	}
	if sum.Sign() < 0 {
		sum.SetInt64(0)
	}
	return sum
}

// checkChanges refuses a new change before another one of the same line, and
// one from before the line began or after it ends.
func (a *Engine) checkChanges(s *State, b Billing, r *Resource, extra, changes []Row, limit time.Time, begins func() (time.Time, bool)) error {
	for _, y := range extra {
		if a.state.find(r.Route, num(y["id"])) != nil || y[r.field(b.Number).Key] != nil {
			continue
		}
		day := argString(y, r.field(b.From).Key)
		title := a.recordTitle(*a.resource(r.field(b.Line).Ref), s.find(r.field(b.Line).Ref, num(y[r.field(b.Line).Key])))
		for _, z := range changes {
			if other := argString(z, r.field(b.From).Key); num(z["id"]) < num(y["id"]) && other > day {
				return fmt.Errorf("%s changes on %s already. Choose that day or a later one", title, a.readableDay(other))
			}
		}
		if day > dayText(limit) {
			return fmt.Errorf("%s ends on %s. Choose that day or an earlier one", title, a.readableDay(dayText(limit)))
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
		if e := a.usedLater(s, route, b, r, id, input); e != nil {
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

// usedLater refuses use that nobody will bill, because it is from after the last
// day or its agreement was ended.
func (a *Engine) usedLater(s *State, route string, b Billing, r Resource, id int, input Row) error {
	if b.Usage == nil || b.Usage.Resource != r.Route {
		return nil
	}
	x := Row{}
	if id != 0 {
		x = s.find(r.Route, id)
	}
	value := func(name string) any {
		if v, given := input[name]; given {
			return v
		}
		return x[r.field(name).Key]
	}
	if id != 0 && value(b.Usage.Line) == x[r.field(b.Usage.Line).Key] && value(b.Usage.Date) == x[r.field(b.Usage.Date).Key] {
		return nil
	}
	line, of := a.resource(b.Lines.Resource), a.resource(a.resource(route).field(b.Link).Ref)
	z := s.find(line.Route, num(value(b.Usage.Line)))
	if z == nil {
		return nil
	}
	y := s.find(of.Route, num(z[line.field(a.config.Lines[line.Route].Link).Key]))
	if y == nil {
		return nil
	}
	date := plain(value(b.Usage.Date))
	if value(b.Usage.Date) == nil {
		date = a.day(0)
	}
	routine := a.config.Schedules.Items[b.Agreement.Schedule]
	last := ""
	if name := routine.Repeat.Until; name != "" {
		last = argString(y, of.field(name).Key)
	}
	if name := b.Lines.Until; name != "" {
		if d := argString(z, line.field(name).Key); d != "" && (last == "" || d < last) {
			last = d
		}
	}
	if last != "" && date > last {
		return fmt.Errorf("%s ends on %s. Use from after that is not billed", a.recordTitle(*line, z), a.readableDay(last))
	}
	if _, _, _, _, now := a.logOf(b, of, y); (last == "" || now) && (y[of.field(routine.Date).Key] == nil || !a.eligible(Action{Resource: of.Route, Scope: b.Agreement.Scope}, y)) {
		return fmt.Errorf("%s has ended, so its use is not billed any more", a.recordTitle(*of, y))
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
			// Days that wait stay, and so does a period of
			// use that is not over yet.
			waits := decimal(y[r.field(b.Share).Key]).Sign() == 0
			if _, fresh := b.open(r, y); fresh && !waits && !b.running(r, y, a.day(0)) && decimal(y[r.field(b.Quantity).Key]).Sign() == 0 {
				if e := a.keepCharge(s, r, y, Row{r.field(b.Left).Key: true}); e != nil {
					return e
				}
			}
		}
	}
	return nil
}

// endBill writes down that the schedule itself ended an agreement, so what was
// used and is not on a document yet can still be billed.
func (a *Engine) endBill(s *State, schedule string, id int, date string) error {
	for route, b := range a.config.Billings {
		if b.Agreement.Schedule != schedule {
			continue
		}
		of := a.resource(a.resource(route).field(b.Link).Ref)
		k := of.field(b.Agreement.Log).Key
		line, rest, planned := strings.Cut(argString(s.find(of.Route, id), k), "\n")
		if !planned || strings.Contains(line, endedWord) {
			continue
		}
		before := maps.Clone(s.find(of.Route, id))
		x := s.edit(of.Route, id)
		x[k] = line + endedWord + date + "\n" + rest
		a.touch(*of, x)
		if e := a.carry(s, *of, before, x); e != nil {
			return e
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
		if x.Repeat.Until == "" {
			continue
		}
		log := of.field(b.Agreement.Log).Key
		until := of.field(x.Repeat.Until).Key
		var ids []int
		for y := range a.each(s, of.Route) {
			if y[until] != nil && y[log] == nil && a.eligible(Action{Resource: of.Route, Scope: b.Agreement.Scope}, y) {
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
