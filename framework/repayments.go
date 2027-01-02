package binnenkern

import (
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"time"
)

// A spread with interest pays back a loan. Its parts are payments on a day,
// each with what goes off the loan and the interest since the one before it.
//
// A payment is the same every time, or the part that goes off the loan is, or
// the whole loan is paid back with the last payment.
var repaying = []string{"payment", "even", "end"}

// checkRepaying checks the fields that only a plan with interest has.
func (a *Engine) checkRepaying(p Spread, r, doc *Resource) string {
	d, amount := p.Document, r.field(p.Amount)
	f := r.fieldOrNil(p.Interest)
	if f == nil || f.Type != "number" || f.Formula != "" || f.Unit != amount.Unit || f.CurrencyField != "" {
		return "needs an amount for the interest"
	}
	if d.Rate == "" || d.Method == "" || d.Rest != "" {
		return "needs a rate and a method for the interest, and no rest"
	}
	if g := doc.fieldOrNil(d.Opens); d.Opens != "" && (g == nil || g.Type != "date" || g.Formula != "") {
		return "needs a date for the first payment"
	}
	return ""
}

// payOn is the day of a payment. The first one is zero.
func payOn(opens time.Time, every, n int) time.Time {
	return monthDay(opens.Year(), opens.Month()+time.Month(n*every), opens.Day())
}

// interestShare is the part of a year that interest counts for. A whole period
// counts by its months, and another stretch by its days.
func interestShare(from, to time.Time, every int, whole bool) *big.Rat {
	if whole {
		return big.NewRat(int64(every), 12)
	}
	return big.NewRat(int64(to.Sub(from).Hours()/24+.5), 365)
}

// payOff plans the payments of a loan that are still to come. A cut ends the
// interest on that day, in a part without a payment.
func (a *Engine) payOff(p Spread, r, doc *Resource, x Row, booked []Row, cut time.Time) []stretch {
	d := p.Document
	get := func(name string) any { return x[doc.field(name).Key] }
	how, every := d.Methods[plain(get(d.Method))], 1
	if d.Every != "" {
		every = d.Steps[plain(get(d.Every))]
	}
	start, ok := dated(get(d.Start))
	months := num(get(d.Months))
	left := new(big.Rat).Set(decimal(get(d.Value)))
	if how == "" || every == 0 || !ok || months < 1 || left.Sign() <= 0 {
		return nil
	}
	// A loan of January 31 is paid on the last day of February, and on March 31.
	opens, skip := start, 1
	if d.Opens != "" {
		if t, ok := dated(get(d.Opens)); ok && !t.Before(start) && !t.Equal(payOn(start, every, 1)) {
			opens, skip = t, 0
		}
	}
	day := func(k int) time.Time { return payOn(opens, every, k+skip) }
	since := start
	if t, ok := dated(get(d.Through)); ok && !t.Before(start) {
		since = t
	}
	n, k := (months+every-1)/every, 0
	for (since.After(start) || len(booked) > 0) && !day(k).After(since) {
		k++
	}
	// The time can be over while something is still open. It is due next time.
	n = max(n, k+1)
	amountOf, interestOf := r.field(p.Amount), r.field(p.Interest)
	cents := func(v *big.Rat) *big.Rat { return decimal(amountOf.round(v)) }
	rate := new(big.Rat).Quo(decimal(get(d.Rate)), big.NewRat(100, 1))
	yearly := func(v, share *big.Rat) *big.Rat {
		return decimal(interestOf.round(new(big.Rat).Mul(new(big.Rat).Mul(v, rate), share)))
	}
	period := big.NewRat(int64(every), 12)
	fixed := cents(evenPayment(left, new(big.Rat).Mul(rate, period), n-k))
	if how == "payment" && len(booked) > 0 {
		// What rounding leaves goes to the last payment and changes no other.
		last := booked[len(booked)-1]
		paid := decimal(last[amountOf.Key])
		was := new(big.Rat).Add(paid, yearly(new(big.Rat).Add(left, paid), period))
		if t, ok := dated(last[r.field(p.Date).Key]); ok && k > 0 && t.Equal(day(k-1)) {
			gap := new(big.Rat).Sub(was, fixed)
			gap.Mul(gap.Abs(gap), big.NewRat(int64(n-k), 1))
			if gap.Cmp(new(big.Rat).Mul(oneStep(amountOf.Unit), big.NewRat(int64(n), 1))) <= 0 {
				fixed = was
			}
		}
	}
	var out []stretch
	for ; k < n && left.Sign() > 0; k++ {
		to := day(k)
		if !cut.IsZero() && cut.After(since) && cut.Before(to) {
			out = append(out, stretch{from: since.AddDate(0, 0, 1), to: cut, amount: new(big.Rat), left: new(big.Rat).Set(left), interest: yearly(left, interestShare(since, cut, every, false)), cut: true})
			since = cut
		}
		before := start
		if k > 0 {
			before = day(k - 1)
		}
		whole := since.Equal(before) && (k > 0 || skip == 1)
		interest := yearly(left, interestShare(since, to, every, whole))
		amount := new(big.Rat)
		switch how {
		case "payment":
			amount.Sub(fixed, yearly(left, period))
		case "even":
			amount = cents(new(big.Rat).Quo(left, big.NewRat(int64(n-k), 1)))
		}
		if k == n-1 || amount.Cmp(left) > 0 {
			amount.Set(left)
		}
		if amount.Sign() < 0 {
			amount.SetInt64(0)
		}
		left.Sub(left, amount)
		from := since.AddDate(0, 0, 1)
		if from.After(to) {
			from = to
		}
		out = append(out, stretch{from: from, to: to, amount: amount, left: new(big.Rat).Set(left), interest: interest})
		since = to
	}
	return out
}

// oneStep is the smallest amount of a currency, such as a cent or a whole yen.
func oneStep(unit string) *big.Rat {
	n := big.NewRat(1, 1)
	for range moneyScale(unit) {
		n.Quo(n, big.NewRat(10, 1))
	}
	return n
}

// evenPayment is what pays back an amount with its interest in n equal parts.
func evenPayment(left, rate *big.Rat, n int) *big.Rat {
	if i, _ := rate.Float64(); i > 0 && n > 0 {
		v, _ := left.Float64()
		if pay := v * i / (1 - math.Pow(1+i, -float64(n))); pay > 0 && !math.IsInf(pay, 0) {
			return new(big.Rat).SetFloat64(pay)
		}
	}
	return new(big.Rat).Quo(left, big.NewRat(int64(max(1, n)), 1))
}

// bookExtra books what is paid back next to the plan: the interest through a
// day, with an amount that goes off the loan on that day.
func (a *Engine) bookExtra(s *State, b *Booking, p Spread, r, doc *Resource, x Row, booked []Row, day time.Time, extra any) (*stretch, error) {
	left := decimal(x[doc.field(p.Document.Value).Key])
	if left.Sign() <= 0 {
		return nil, nil
	}
	pay := decimal(extra)
	if b.All {
		pay = left
	}
	if pay.Sign() <= 0 {
		return nil, fmt.Errorf("enter an amount")
	}
	if pay.Cmp(left) > 0 {
		return nil, fmt.Errorf("that is more than is still open")
	}
	if start, ok := dated(x[doc.field(p.Document.Start).Key]); ok && day.Before(start) {
		return nil, fmt.Errorf("use a day from %s on", readableDay(dayText(start)))
	}
	one := &stretch{from: day, to: day, amount: new(big.Rat), interest: new(big.Rat)}
	for _, item := range a.payOff(p, r, doc, x, booked, day) {
		if item.to.After(day) {
			break
		}
		if !item.cut {
			// A closed month can have moved it to a later day.
			next := item.to
			if list := a.layOut(s, p, r, doc, x, booked, time.Time{}); len(list) > 0 {
				next = list[0].to
			}
			return nil, fmt.Errorf("book the one of %s first", readableDay(dayText(next)))
		}
		one = &item
	}
	one.amount = pay
	one.left = new(big.Rat).Sub(left, pay)
	return one, nil
}

// bookedBack lets an action take back the last part that was booked.
func (a *Engine) bookedBack(s *State, r Resource, p Spread, x Row) error {
	date, link, doc := r.field(p.Date).Key, r.field(p.Link).Key, a.resource(r.field(p.Link).Ref)
	place, last := r.field(p.Position).Key, 0
	var before Row
	for _, y := range s.where(r.Route, link, x[link]) {
		if y[r.field(p.Status).Key] != partBooked {
			continue
		}
		last = max(last, num(y[place]))
		if num(y[place]) < num(x[place]) && (before == nil || num(y[place]) > num(before[place])) {
			before = y
		}
	}
	if num(x[place]) != last {
		return fmt.Errorf("take back the last one first")
	}
	y := s.edit(doc.Route, num(x[link]))
	if y == nil {
		return missing
	}
	// It is booked through the one before it, or not at all.
	var through any
	if before != nil {
		through = before[date]
	}
	y[doc.field(p.Document.Through).Key] = through
	a.touch(*doc, y)
	return nil
}

// givenPart tells whether an action may book a part with these values.
func (p Spread) givenPart(r Resource, input Row) bool {
	allowed := []string{p.Status, r.prefix() + "_version"}
	if p.Interest != "" {
		// The bank may have taken another amount than was planned.
		allowed = append(allowed, p.Amount, p.Interest)
	}
	return !slices.ContainsFunc(slices.Collect(maps.Keys(input)), func(k string) bool { return !slices.Contains(allowed, k) })
}
