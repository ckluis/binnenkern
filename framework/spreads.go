package binnenkern

import (
	"fmt"
	"maps"
	"math/big"
	"slices"
	"time"
)

// Spread names a resource that lays an amount of a record out over time, such
// as the depreciation of a machine or a year of insurance that is paid at
// once. The framework keeps these parts. A part that is booked stays as it is.
// The others are planned again whenever the record changes, so a new value or
// a longer life only touches what is still to come.
//
// An action on the part books it, and the workflow of that action writes what
// belongs to it, such as a journal entry. A schedule can run the action on the
// day of the part.
type Spread struct {
	// These are fields of the part. From and Date are its first and its last
	// day. Left is the value of the record after it.
	Link, Position, Status, From, Date, Amount string
	Left                                       string `json:"Left,omitempty"`
	// Interest makes it the plan of a loan. This field of the part holds the
	// interest that is paid with it, next to the amount that goes off the loan.
	Interest string `json:"Interest,omitempty"`
	// Undo lets an action set the last booked part to Reversed. It stays in the
	// list, and is planned again.
	Undo bool `json:"Undo,omitempty"`
	// First is a yes/no field that marks the next part to book.
	First    string         `json:"First,omitempty"`
	Document SpreadDocument `json:"Document"`
	// Lock names a lock. What falls into its closed stretch moves to the first
	// part after it.
	Lock string `json:"Lock,omitempty"`
}

// SpreadDocument names fields of the record.
type SpreadDocument struct {
	// Value is what is left of the amount now. The application lowers it when a
	// part is booked, usually with a formula. Rest is the part of it that stays.
	Value string
	Rest  string `json:"Rest,omitempty"`
	// Start is the first day, and Months the time from there to the last one. A
	// formula can add the months that a repair wins.
	Start, Months string
	// Every is a choice, and Steps gives the months of each value: 1, 3, 6 or 12.
	// Parts end with a calendar month, quarter, half or year. Without it they end with each month.
	Every string         `json:"Every,omitempty"`
	Steps map[string]int `json:"Steps,omitempty"`
	// Method is a choice, and Methods says what its values mean: even or
	// declining, or payment, even or end for a loan. Nothing is planned for another value. Without it parts are even.
	Method  string            `json:"Method,omitempty"`
	Methods map[string]string `json:"Methods,omitempty"`
	// Rate is the share in percent that a declining amount loses in a year, or
	// the interest of a loan in a year.
	Rate string `json:"Rate,omitempty"`
	// Opens is the day of the first payment of a loan. Without it, that is one
	// period after the start. Payment and Interest are kept: what is paid the
	// next time, and all interest that is still to come.
	Opens    string `json:"Opens,omitempty"`
	Payment  string `json:"Payment,omitempty"`
	Interest string `json:"Interest,omitempty"`
	// Through is the last day that is booked. The framework moves it on. A
	// record that began elsewhere can start with a day.
	Through string
	// The framework also keeps these: the day and the amount of the next part,
	// and the day of the last one.
	Next   string `json:"Next,omitempty"`
	Amount string `json:"Amount,omitempty"`
	End    string `json:"End,omitempty"`
	// Outside this view nothing is planned.
	Scope string `json:"Scope,omitempty"`
}

// Booking is a step that books a spread through a day at once, even in the
// middle of a part. With All it books everything that is left. The part it
// makes is $new.<spread>, and there is none when nothing is left to book.
type Booking struct {
	Spread, Through string
	// Amount is what is paid back on a loan that day, next to its plan. The
	// interest through that day is booked with it.
	Amount string `json:"Amount,omitempty"`
	All    bool   `json:"All,omitempty"`
	// Behind lets the day come before the last booked one. Nothing is booked
	// then, and what was booked early stays.
	Behind bool `json:"Behind,omitempty"`
	// Reverse takes back everything that was booked, without a day. The parts
	// stay as Reversed, and the whole amount is planned again from the start.
	Reverse bool `json:"Reverse,omitempty"`
}

const (
	partPlanned  = "Planned"
	partBooked   = "Booked"
	partReversed = "Reversed"
	mostMonths   = 1200
)

func (a *Engine) checkSpreads() error {
	for route, p := range a.config.Spreads {
		bad := func(why string) error { return fmt.Errorf("spread %s %s", route, why) }
		r := a.resource(route)
		link := r.fieldOrNil(p.Link)
		if link == nil || a.isLine(route) || link.Ref == "" || link.Optional {
			return bad("needs a link to its record")
		}
		is := func(r *Resource, name, kind string) bool {
			f := r.fieldOrNil(name)
			return f != nil && f.Type == kind && f.Ref == "" && f.Formula == "" && f.Key != "id" && f.Key != "version"
		}
		d, doc := p.Document, a.resource(link.Ref)
		if !is(r, p.Position, "integer") || !is(r, p.Amount, "number") || !is(r, p.From, "date") || !is(r, p.Date, "date") || p.Left != "" && !is(r, p.Left, "number") || p.First != "" && !is(r, p.First, "boolean") {
			return bad("has parts without the right fields")
		}
		if !is(r, p.Status, "string") || !slices.Equal(r.field(p.Status).Enum, []string{partPlanned, partBooked}) && !slices.Equal(r.field(p.Status).Enum, []string{partPlanned, partBooked, partReversed}) {
			return bad("needs the states Planned and Booked, and Reversed if they can be taken back")
		}
		value := doc.fieldOrNil(d.Value)
		if value == nil || !numeric(value) || value.CurrencyField != "" || r.field(p.Amount).CurrencyField != "" || value.Unit != r.field(p.Amount).Unit || !is(doc, d.Start, "date") || !numeric(doc.fieldOrNil(d.Months)) || !is(doc, d.Through, "date") || !doc.field(d.Through).Optional {
			return bad("needs a value, a start, months and the day it is booked through")
		}
		if most := doc.field(d.Months).Maximum; most == nil || *most > mostMonths {
			return bad(fmt.Sprintf("needs a maximum of %d months or less", mostMonths))
		}
		if d.Rest != "" && !numeric(doc.fieldOrNil(d.Rest)) || d.Rate != "" && !numeric(doc.fieldOrNil(d.Rate)) {
			return bad("needs numbers for the rest and the rate")
		}
		if d.Every != "" {
			if !is(doc, d.Every, "string") || len(d.Steps) == 0 {
				return bad("needs a choice of steps")
			}
			for _, name := range doc.field(d.Every).Enum {
				if !slices.Contains([]int{1, 3, 6, 12}, d.Steps[name]) {
					return bad("needs 1, 3, 6 or 12 months for " + name)
				}
			}
		}
		if d.Method != "" {
			if !is(doc, d.Method, "string") {
				return bad("needs a choice of methods")
			}
			for name, how := range d.Methods {
				if !slices.Contains(doc.field(d.Method).Enum, name) || p.Interest == "" && how != "even" && (how != "declining" || d.Rate == "") || p.Interest != "" && !slices.Contains(repaying, how) {
					return bad("cannot use the method " + name)
				}
			}
		}
		if p.Undo && !slices.Contains(r.field(p.Status).Enum, partReversed) {
			return bad("needs the state Reversed to take one back")
		}
		if p.Interest != "" {
			if why := a.checkRepaying(p, r, doc); why != "" {
				return bad(why)
			}
		} else if d.Opens+d.Payment+d.Interest != "" {
			return bad("needs a field for the interest")
		}
		for name, kind := range map[string]string{d.Payment: "number", d.Interest: "number", d.Next: "date", d.Amount: "number", d.End: "date"} {
			if name == "" {
				continue
			}
			if !is(doc, name, kind) || !doc.field(name).Optional {
				return bad("cannot keep " + name)
			}
			doc.field(name).Managed = true
		}
		if d.Scope != "" && a.config.Views[doc.Route][d.Scope] == nil {
			return bad("has an unknown view")
		}
		if _, ok := a.config.Locks[p.Lock]; p.Lock != "" && !ok {
			return bad("has an unknown lock")
		}
	}
	return nil
}

// spreadOn finds the spreads whose record is of this resource.
func (a *Engine) spreadOn(route string) bool {
	for name, p := range a.config.Spreads {
		if name == route || a.resource(name).field(p.Link).Ref == route {
			return true
		}
	}
	return false
}

type stretch struct {
	from, to time.Time
	amount   *big.Rat
	left     *big.Rat
	interest *big.Rat
	cut      bool
}

// monthsIn counts the months between two days, and parts of a month by its days.
func monthsIn(from, to time.Time) *big.Rat {
	n := new(big.Rat)
	for !from.After(to) {
		end := time.Date(from.Year(), from.Month()+1, 0, 0, 0, 0, 0, time.UTC)
		last := end
		if last.After(to) {
			last = to
		}
		n.Add(n, big.NewRat(int64(last.Day()-from.Day()+1), int64(end.Day())))
		from = end.AddDate(0, 0, 1)
	}
	return n
}

// lastOf gives the end of the calendar stretch a day falls in.
func lastOf(day time.Time, months int) time.Time {
	m := (int(day.Month())-1)/months*months + months
	return time.Date(day.Year(), time.Month(m+1), 0, 0, 0, 0, 0, time.UTC)
}

// layOut plans what is still to be booked for a record. A cut ends a part on
// that day as well.
func (a *Engine) layOut(s *State, p Spread, r, doc *Resource, x Row, booked []Row, cut time.Time) []stretch {
	if p.Interest != "" {
		return a.afterClosed(s, p, doc, x, a.payOff(p, r, doc, x, booked, cut))
	}
	d := p.Document
	get := func(name string) any {
		if name == "" {
			return nil
		}
		return x[doc.field(name).Key]
	}
	how, every := "even", 1
	if d.Method != "" {
		how = d.Methods[plain(get(d.Method))]
	}
	if d.Every != "" {
		every = d.Steps[plain(get(d.Every))]
	}
	start, ok := dated(get(d.Start))
	months := num(get(d.Months))
	if how == "" || every == 0 || !ok || months < 1 {
		return nil
	}
	value := new(big.Rat).Set(decimal(get(d.Value)))
	left := new(big.Rat).Sub(value, decimal(get(d.Rest)))
	if left.Sign() <= 0 {
		return nil
	}
	end := monthDay(start.Year(), start.Month()+time.Month(months), start.Day()).AddDate(0, 0, -1)
	from := start
	if t, ok := dated(get(d.Through)); ok && !t.Before(from) {
		from = t.AddDate(0, 0, 1)
	}
	over := from.After(end)
	if over {
		// The time is over, but something was added since.
		end = lastOf(from, every)
	}
	amountOf := r.field(p.Amount)
	// What a declining amount loses follows its value at the start of the year.
	base := new(big.Rat).Set(value)
	for _, y := range booked {
		if t, ok := dated(y[r.field(p.Date).Key]); ok && t.Year() == from.Year() {
			base.Add(base, decimal(y[amountOf.Key]))
		}
	}
	rate := new(big.Rat).Quo(decimal(get(d.Rate)), big.NewRat(1200, 1))
	// Three months from the middle of one are half, one, one and half a month.
	remaining, year := new(big.Rat).Sub(big.NewRat(int64(months), 1), monthsIn(start, from.AddDate(0, 0, -1))), from.Year()
	if over || remaining.Sign() <= 0 {
		remaining = monthsIn(from, end)
	}
	var out []stretch
	for !from.After(end) && left.Sign() > 0 {
		to := lastOf(from, every)
		if to.After(end) {
			to = end
		}
		if !cut.IsZero() && !cut.Before(from) && cut.Before(to) {
			to = cut
		}
		if from.Year() != year {
			year = from.Year()
			base.Set(value)
		}
		part := monthsIn(from, to)
		amount := new(big.Rat).Mul(left, part)
		amount.Quo(amount, remaining)
		if how == "declining" {
			// Once even parts are larger, they finish the amount in time.
			if n := new(big.Rat).Mul(new(big.Rat).Mul(base, rate), part); n.Cmp(amount) > 0 {
				amount = n
			}
		}
		amount = decimal(amountOf.round(amount))
		if to.Equal(end) || amount.Cmp(left) > 0 {
			amount = new(big.Rat).Set(left)
		}
		remaining.Sub(remaining, part)
		left.Sub(left, amount)
		value.Sub(value, amount)
		out = append(out, stretch{from: from, to: to, amount: amount, left: new(big.Rat).Set(value)})
		from = to.AddDate(0, 0, 1)
	}
	return a.afterClosed(s, p, doc, x, out)
}

// afterClosed moves what falls into a closed stretch to the first part after it.
func (a *Engine) afterClosed(s *State, p Spread, doc *Resource, x Row, out []stretch) []stretch {
	if p.Lock == "" {
		return out
	}
	every := 1
	if d := p.Document; d.Every != "" {
		every = d.Steps[plain(x[doc.field(d.Every).Key])]
	}
	closed, ok := dated(a.closedThrough(s, a.config.Locks[p.Lock], 0))
	if !ok {
		return out
	}
	late := 0
	for late < len(out) && !out[late].to.After(closed) {
		late++
	}
	if late == 0 {
		return out
	}
	if late == len(out) {
		out[late-1].to = lastOf(closed.AddDate(0, 0, 1), every)
		late--
	}
	for _, y := range out[:late] {
		out[late].amount.Add(out[late].amount, y.amount)
		if y.interest != nil {
			out[late].interest.Add(out[late].interest, y.interest)
		}
	}
	out[late].from = out[0].from
	return out[late:]
}

// spread brings the planned parts of every changed record up to date.
func (a *Engine) spread(s *State, all bool) error {
	for _, r := range a.model {
		p, ok := a.config.Spreads[r.Route]
		if !ok {
			continue
		}
		doc, link := a.resource(r.field(p.Link).Ref), r.field(p.Link).Key
		every := all || s.touched == nil || p.Lock != "" && len(s.touched[a.config.Locks[p.Lock].Resource]) > 0
		var ids []int
		if every {
			for x := range a.each(s, doc.Route) {
				ids = append(ids, num(x["id"]))
			}
		} else {
			for id := range s.touched[doc.Route] {
				ids = append(ids, id)
			}
			for id := range s.touched[r.Route] {
				if x := s.find(r.Route, id); x != nil {
					ids = append(ids, num(x[link]))
				}
			}
			slices.Sort(ids)
			ids = slices.Compact(ids)
		}
		of := func(id int) []Row { return slices.Clone(s.where(r.Route, link, float64(id))) }
		if len(ids) > 50 && s.far(r.Route) == nil {
			held := map[int][]Row{}
			for _, x := range s.all(r.Route) {
				held[num(x[link])] = append(held[num(x[link])], x)
			}
			of = func(id int) []Row { return held[id] }
		}
		for id := range rested(a, s, a.near(s, doc.Route, ids, column{r.Route, link})) {
			if e := a.spreadOne(s, p, &r, doc, id, of(id)); e != nil {
				return e
			}
		}
	}
	return nil
}

func (a *Engine) spreadOne(s *State, p Spread, r, doc *Resource, id int, current []Row) error {
	x, d := s.find(doc.Route, id), p.Document
	if x == nil {
		for _, old := range current {
			s.remove(r.Route, num(old["id"]))
		}
		return nil
	}
	date, status := r.field(p.Date).Key, r.field(p.Status).Key
	place := r.field(p.Position).Key
	slices.SortStableFunc(current, func(x, y Row) int { return num(x[place]) - num(y[place]) })
	var booked, planned []Row
	through := argString(x, doc.field(d.Through).Key)
	for _, y := range current {
		switch y[status] {
		case partBooked:
			booked = append(booked, y)
			through = max(through, argString(y, date))
		case partPlanned:
			planned = append(planned, y)
		}
	}
	values := Row{}
	if through != "" {
		values[d.Through] = through
		if x[doc.field(d.Through).Key] != through {
			x = s.edit(doc.Route, id)
			x[doc.field(d.Through).Key] = through
			a.touch(*doc, x)
		}
	}
	var list []stretch
	if d.Scope == "" || a.eligible(Action{Resource: doc.Route, Scope: d.Scope}, x) {
		list = a.layOut(s, p, r, doc, x, booked, time.Time{})
	}
	if n := len(booked); n > 0 && p.Interest != "" && p.Left != "" {
		// Somebody can book another amount than was planned.
		key, left := r.field(p.Left).Key, r.field(p.Left).round(decimal(x[doc.field(d.Value).Key]))
		if booked[n-1][key] != left {
			y := s.edit(r.Route, num(booked[n-1]["id"]))
			y[key] = left
			a.touch(*r, y)
		}
	}
	for i, y := range booked {
		if p.First != "" && y[r.field(p.First).Key] == true || num(y[place]) != i+1 {
			y = s.edit(r.Route, num(y["id"]))
			y[place] = float64(i + 1)
			if p.First != "" {
				y[r.field(p.First).Key] = false
			}
			a.touch(*r, y)
		}
	}
	for i, item := range list {
		want := a.partRow(p, r, id, len(booked)+i+1, item)
		want[status] = partPlanned
		if p.First != "" {
			want[r.field(p.First).Key] = i == 0
		}
		if e := a.keepPart(s, r, planned, i, want); e != nil {
			return e
		}
	}
	for _, old := range planned[min(len(list), len(planned)):] {
		s.remove(r.Route, num(old["id"]))
	}
	delete(values, d.Through)
	var next, amount, end, payment, ahead any
	if len(list) > 0 {
		if p.Interest != "" {
			payment = r.field(p.Amount).round(new(big.Rat).Add(list[0].amount, list[0].interest))
			all := new(big.Rat)
			for _, y := range list {
				all.Add(all, y.interest)
			}
			ahead = r.field(p.Interest).round(all)
		}
		next, amount = dayText(list[0].to), r.field(p.Amount).round(list[0].amount)
		end = dayText(list[len(list)-1].to)
	}
	for name, v := range map[string]any{d.Next: next, d.Amount: amount, d.End: end, d.Payment: payment, d.Interest: ahead} {
		if name != "" {
			values[doc.field(name).Key] = v
		}
	}
	changed := false
	for k, v := range values {
		if x[k] != v {
			if !changed {
				x, changed = s.edit(doc.Route, id), true
			}
			x[k] = v
		}
	}
	if changed {
		a.touch(*doc, x)
	}
	return nil
}

func (a *Engine) partRow(p Spread, r *Resource, id, position int, item stretch) Row {
	out := Row{r.field(p.Link).Key: float64(id), r.field(p.Position).Key: float64(position), r.field(p.From).Key: dayText(item.from),
		r.field(p.Date).Key: dayText(item.to), r.field(p.Amount).Key: r.field(p.Amount).round(item.amount)}
	if p.Left != "" {
		out[r.field(p.Left).Key] = r.field(p.Left).round(item.left)
	}
	if p.Interest != "" {
		out[r.field(p.Interest).Key] = r.field(p.Interest).round(item.interest)
	}
	return out
}

// booksPart lets an action book the next part, and nothing else. A workflow may
// note something of its own on a part, such as where it was booked. So may an
// action with an input for it.
func (a *Engine) booksPart(s *State, r Resource, p Spread, id int, input Row, action string) error {
	if action == keptAction {
		return nil
	}
	x := s.find(r.Route, id)
	plan := []string{p.Link, p.Position, p.Status, p.From, p.Date, p.Amount, p.Left, p.First, p.Interest}
	if id > 0 && action != "" && !slices.ContainsFunc(slices.Collect(maps.Keys(input)), func(k string) bool { return slices.Contains(plan, k) }) {
		return nil
	}
	if p.Undo && id > 0 && action != "" && x != nil && input[p.Status] == partReversed && x[r.field(p.Status).Key] == partBooked && len(input) <= 2 {
		return a.bookedBack(s, r, p, x)
	}
	fair := id > 0 && action != "" && x != nil && input[p.Status] == partBooked && p.givenPart(r, input)
	if !fair {
		return fmt.Errorf("%s follow from their record", r.Route)
	}
	if x[r.field(p.Status).Key] == partBooked {
		return fmt.Errorf("this is already booked")
	}
	for _, y := range s.where(r.Route, r.field(p.Link).Key, x[r.field(p.Link).Key]) {
		if y[r.field(p.Status).Key] == partPlanned && num(y[r.field(p.Position).Key]) < num(x[r.field(p.Position).Key]) {
			return fmt.Errorf("book the one of %s first", readableDay(argString(y, r.field(p.Date).Key)))
		}
	}
	return nil
}

func (a *Engine) checkBooking(b *Booking, r *Resource, made []string) bool {
	p, ok := a.config.Spreads[b.Spread]
	if !ok || a.resource(b.Spread).field(p.Link).Ref != r.Route {
		return false
	}
	if b.Reverse {
		return b.Through == "" && !b.All && !b.Behind && slices.Contains(a.resource(b.Spread).field(p.Status).Enum, partReversed)
	}
	if b.Amount != "" && (p.Interest == "" || b.All || !a.checkValue(a.resource(b.Spread).field(p.Amount), b.Amount, made, r)) || p.Interest != "" && !b.All && b.Amount == "" {
		return false
	}
	return a.checkValue(a.resource(r.Route).field(p.Document.Through), b.Through, made, r)
}

// unbook marks what was booked as reversed. The plan then starts over.
func (a *Engine) unbook(s *State, route string, doc *Resource, x Row) error {
	p := a.config.Spreads[route]
	r, id := a.resource(route), num(x["id"])
	for _, y := range slices.Clone(s.where(route, r.field(p.Link).Key, float64(id))) {
		if y[r.field(p.Status).Key] != partBooked {
			continue
		}
		before := maps.Clone(y)
		y = s.edit(route, num(y["id"]))
		y[r.field(p.Status).Key] = partReversed
		if _, e := a.calculate(s, *r, y); e != nil {
			return e
		}
		if e := a.carry(s, *r, before, y); e != nil {
			return e
		}
		a.touch(*r, y)
	}
	if key := doc.field(p.Document.Through).Key; x[key] != nil {
		x = s.edit(doc.Route, id)
		x[key] = nil
		a.touch(*doc, x)
	}
	return nil
}

// book writes one part from the last booked day through another one.
func (a *Engine) book(s *State, b *Booking, doc *Resource, x Row, through, extra any) (int, error) {
	p := a.config.Spreads[b.Spread]
	if b.Reverse {
		return 0, a.unbook(s, b.Spread, doc, x)
	}
	r, d := a.resource(b.Spread), p.Document
	day, ok := dated(through)
	if !ok {
		return 0, fmt.Errorf("enter a day")
	}
	if d.Scope != "" && !a.eligible(Action{Resource: doc.Route, Scope: d.Scope}, x) {
		return 0, nil
	}
	id, key := num(x["id"]), doc.field(d.Through).Key
	if last, ok := dated(x[key]); ok && day.Before(last) && (!b.All || p.Interest != "") {
		if b.Behind {
			return 0, nil
		}
		return 0, fmt.Errorf("this is already booked through %s. Use that day or a later one", readableDay(dayText(last)))
	}
	var booked []Row
	for _, y := range s.where(r.Route, r.field(p.Link).Key, float64(id)) {
		if y[r.field(p.Status).Key] == partBooked {
			booked = append(booked, y)
		}
	}
	whole := p
	whole.Lock = ""
	var one *stretch
	if p.Interest != "" {
		var e error
		if one, e = a.bookExtra(s, b, p, r, doc, x, booked, day, extra); one == nil || e != nil {
			return 0, e
		}
		return a.bookOne(s, p, r, doc, x, len(booked)+1, *one)
	}
	for _, item := range a.layOut(s, whole, r, doc, x, booked, day) {
		if item.to.After(day) && !b.All {
			break
		}
		if one == nil {
			one = &stretch{from: item.from, amount: new(big.Rat)}
		}
		one.to, one.left = item.to, item.left
		one.amount.Add(one.amount, item.amount)
	}
	if one == nil || one.amount.Sign() == 0 {
		return 0, nil
	}
	if b.All {
		one.to = day
		if one.from.After(day) {
			one.from = day
		}
	}
	return a.bookOne(s, p, r, doc, x, len(booked)+1, *one)
}

// bookOne writes a booked part, and moves the day through which it is booked.
func (a *Engine) bookOne(s *State, p Spread, r, doc *Resource, x Row, position int, one stretch) (int, error) {
	id, key := num(x["id"]), doc.field(p.Document.Through).Key
	row := Row{"id": float64(max(s.Sequences[r.Route], s.last(r.Route)) + 1), "version": 1.0, r.field(p.Status).Key: partBooked}
	for k, v := range a.partRow(p, r, id, position, one) {
		row[k] = v
	}
	if p.First != "" {
		row[r.field(p.First).Key] = false
	}
	a.fill(s, *r, Row{}, row, Row{}, true)
	s.put(r.Route, row)
	if _, e := a.calculate(s, *r, row); e != nil {
		return 0, e
	}
	if e := a.carry(s, *r, Row{}, row); e != nil {
		return 0, e
	}
	x = s.find(doc.Route, id)
	if last := max(argString(x, key), dayText(one.to)); x[key] != last {
		x = s.edit(doc.Route, id)
		x[key] = last
		a.touch(*doc, x)
	}
	return num(row["id"]), nil
}
