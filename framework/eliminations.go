package binnenkern

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strings"
)

// Eliminations say how to leave out what companies sold to each other when
// their figures are added up. They only read the entries that carry the word
// of the other company, so the figures always balance.
type Eliminations struct {
	// Report is a balance of every account, with the collection Now at the end
	// of a period and Before at the end of the one before it.
	Report, Now, Before string
	// Company is the field of a line that names the other company.
	Company string
	// Kind is the field of an account that tells what it is, and Income and
	// Expense two of its values.
	Kind, Income, Expense string
	// These are accounts: what customers owe, what suppliers get, goods in
	// stock, the cost of goods sold, tax on sales, and tax to reclaim.
	Due, Owed, Stock, Cost, Tax, Reclaim int
}

// betweenCompanies is what to leave out, as debits less credits per account.
type betweenCompanies struct {
	now, before map[string]float64
	// Partial tells that the viewer does not see every company.
	Partial bool
	Pairs   []betweenPair
}

// betweenPair is what two companies owe each other, as each has it in its
// books. A positive amount is owed to First.
type betweenPair struct {
	First, Second branch
	Here, There   float64
	// Unbooked are invoices that only the seller has booked, and Other is
	// what is left of the difference, such as a payment.
	Difference, Unbooked, Other float64
}

func (a *Engine) checkEliminations() error {
	d := a.config.Companies.Eliminations
	if d == nil {
		return nil
	}
	bad := func(why string) error { return fmt.Errorf("Companies.Eliminations: %s", why) }
	report, ok := a.config.Reports[d.Report]
	if !ok {
		return bad("Report names a report")
	}
	now, before := report.Collections[d.Now], report.Collections[d.Before]
	if now.Resource == "" || now.Resource != before.Resource || !now.Until || !before.Until || now.Offset != 0 || before.Offset != -1 || now.Less == "" || now.Sum != before.Sum || now.Less != before.Less || now.Date == "" || now.Date != before.Date || now.Scope != before.Scope || len(now.NetBy) != 1 {
		return bad("Now and Before are two collections with Until, Date, Sum, Less and NetBy, and Before has Offset -1")
	}
	r := a.resource(now.Resource)
	if f := r.fieldOrNil(d.Company); f == nil || f.Type != "string" || f.protected() {
		return bad("Company is a text field of " + r.Route)
	}
	accounts := a.resource(r.field(now.NetBy[0]).Ref)
	if accounts == nil {
		return bad("the report adds up by account")
	}
	if a.isShared(now.Resource) || !a.isShared(accounts.Route) {
		return bad("companies share " + accounts.Route + " and keep " + now.Resource + " for themselves")
	}
	kind := accounts.fieldOrNil(d.Kind)
	if kind == nil || !slices.Contains(kind.Enum, d.Income) || !slices.Contains(kind.Enum, d.Expense) {
		return bad("Kind is a field of " + accounts.Route + " that has Income and Expense")
	}
	seen := map[int]bool{}
	for _, id := range []int{d.Due, d.Owed, d.Stock, d.Cost, d.Tax, d.Reclaim} {
		if id <= 0 || seen[id] {
			return bad("Due, Owed, Stock, Cost, Tax and Reclaim are six different accounts")
		}
		seen[id] = true
	}
	return nil
}

// crossed is the group of the totals that eliminations read.
func (d *Eliminations) crossed(c Collection) string { return d.Company + "," + c.NetBy[0] }

// inside adds up the lines about each other company, by its word and by
// account, up to and with a day. Without a day it takes them all.
func (a *Engine) inside(c Collection, until string) (map[string]map[string]float64, error) {
	d := a.config.Companies.Eliminations
	r := a.resource(c.Resource)
	sums := map[string]*big.Rat{}
	if a.db != nil && a.state.distant(r.Route) != nil {
		text, args := "", []any{}
		if until != "" {
			args = append(args, until)
		}
		if kept := a.stored(c.Resource, c.Scope, d.crossed(c), c.Date, nil, c.Sum, c.Less); kept != nil {
			text = fmt.Sprintf("SELECT k,sum(s%d)-sum(s%d) FROM %s WHERE k IS NOT NULL AND n<>0", kept.at(c.Sum), kept.at(c.Less), a.db.schema+q(kept.name))
			if until != "" {
				text += " AND d<=$1::text::date"
			}
		} else {
			s := a.adding(&daily{Route: c.Resource, Rules: a.config.Views[c.Resource][c.Scope], Group: d.crossed(c), Date: c.Date, Sums: []string{c.Sum, c.Less}})
			more := []string{"x." + q(d.Company) + " IS NOT NULL"}
			if until != "" {
				more = append(more, s.day+"<=$1::text::date")
			}
			text = "SELECT k,sum(s0)-sum(s1) FROM (" + s.rows(s.table(s.d.Route)+" x"+s.joined(""), "", more...) + ") t(" + s.list + ") WHERE true"
		}
		rows, e := a.db.Query("SELECT k,v::text FROM ("+text+" GROUP BY k) t(k,v)", args...)
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		for rows.Next() {
			var key, amount string
			if e = rows.Scan(&key, &amount); e != nil {
				return nil, e
			}
			sums[key], _ = new(big.Rat).SetString(amount)
		}
		if e = rows.Err(); e != nil {
			return nil, e
		}
	} else {
		word, account := r.field(d.Company).Key, r.field(c.NetBy[0]).Key
		plus, less := r.field(c.Sum), r.field(c.Less)
		day, in := a.dateOf(r, c.Date), a.during(".."+until)
		seen := a.inView(r, c.Scope)
		for _, x := range a.state.all(r.Route) {
			if other, _ := x[word].(string); other != "" && (c.Scope == "" || seen(x)) && (until == "" || in(day(x))) {
				key := other + ":" + plain(x[account])
				if sums[key] == nil {
					sums[key] = new(big.Rat)
				}
				for sign, f := range map[int64]*Field{1: plus, -1: less} {
					n, _ := x[f.Key].(float64)
					units, _ := minorUnits(n, f.Unit)
					sums[key].Add(sums[key], big.NewRat(sign*units, int64(math.Pow10(moneyScale(f.Unit)))))
				}
			}
		}
	}
	out := map[string]map[string]float64{}
	for key, sum := range sums {
		i := strings.LastIndexByte(key, ':')
		if out[key[:i]] == nil {
			out[key[:i]] = map[string]float64{}
		}
		out[key[:i]][key[i+1:]], _ = sum.Float64()
	}
	return out, nil
}

// between works out what to leave out at the end of a period and at the end of
// the one before it. It estimates how much of the goods in stock came from
// another company by what came in altogether, and the profit or loss on them by
// what the seller earned on all of its sales to that company.
func (v *view) between(period string) (*betweenCompanies, error) {
	root := v.a.main()
	d := root.config.Companies.Eliminations
	if d == nil {
		return nil, fmt.Errorf("Companies.Eliminations is missing")
	}
	all, e := v.across(d.Report, period)
	if e != nil {
		return nil, e
	}
	out := &betweenCompanies{now: map[string]float64{}, before: map[string]float64{}}
	if every := root.allCompanies(); len(all) < 2 || len(all) < len(every) {
		out.Partial = len(all) < len(every)
		return out, nil
	}
	report := root.config.Reports[d.Report]
	r := root.resource(report.Collections[d.Now].Resource)
	account := r.field(report.Collections[d.Now].NetBy[0])
	kind := root.resource(account.Ref).field(d.Kind).Key
	income, spend := map[string]bool{}, map[string]bool{}
	for _, x := range root.state.all(account.Ref) {
		income[plain(x["id"])] = x[kind] == d.Income
		spend[plain(x["id"])] = x[kind] == d.Expense && num(x["id"]) != d.Cost
	}
	scale := math.Pow10(moneyScale(r.field(report.Collections[d.Now].Sum).Unit))
	// Adding zero turns a negative zero into a plain one.
	round := func(n float64) float64 { return math.Round(n*scale)/scale + 0 }
	due, owed, stock, cost, tax, reclaim := plain(d.Due), plain(d.Owed), plain(d.Stock), plain(d.Cost), plain(d.Tax), plain(d.Reclaim)
	for name, into := range map[string]map[string]float64{d.Now: out.now, d.Before: out.before} {
		c := report.Collections[name]
		normal, _ := all[0].Report["period"].(string)
		args := root.filters(c, normal)
		if c.Offset == -1 && args.Get("period") == "" {
			continue
		}
		_, until, _ := root.span(args.Get("period"))
		// books are the amounts of each company about each other one.
		books := make([]map[string]map[string]float64, len(all))
		// held are the goods in stock, and came everything that came in.
		held, came := make([]float64, len(all)), make([]float64, len(all))
		for i, x := range all {
			if books[i], e = v.memberOf(x.Word).inside(c, until); e != nil {
				return nil, e
			}
			sets, _ := x.Report["collections"].(map[string]*collectionResult)
			held[i] = sets[name].Of(d.Stock)
			for _, b := range sets[name].Groups[c.NetBy[0]] {
				if b.Value == stock {
					came[i] = b.Total
				}
			}
		}
		for i := range all {
			for j := i + 1; j < len(all); j++ {
				ours, theirs := books[i][all[j].Word], books[j][all[i].Word]
				if len(ours)+len(theirs) == 0 {
					continue
				}
				less := map[string]float64{}
				// sold leaves out what one of them sold to the other. It
				// returns the invoices that the buyer has not booked.
				sold := func(s, b map[string]float64, buyer int) float64 {
					sales, spent, own := 0.0, 0.0, 0.0
					for id, n := range s {
						if income[id] {
							sales -= n
							less[id] -= n
						}
					}
					for id, n := range b {
						if spend[id] {
							spent += n
						}
					}
					own = s[cost]
					gross := sales - s[tax]
					goods := b[stock] + b[cost]
					open := round(gross - goods - b[reclaim] - spent)
					part := 1.0
					if gross != 0 {
						part = sales / gross
					}
					taxed := round(open * (1 - part))
					share := part
					if b[reclaim] != 0 {
						share = 1
					}
					// Without tax to reclaim, the tax is part of what the buyer paid.
					for id, n := range b {
						if spend[id] {
							less[id] -= round(n * share)
						}
					}
					// worth is what the seller paid for goods sold for one.
					worth := 1.0
					if ofGoods := sales - spent*share; ofGoods > .005 {
						worth = max(0, own/ofGoods)
					}
					profit := 0.0
					if came[buyer] > 0 {
						profit = max(0, held[buyer]) * min(1, max(0, goods/came[buyer])) * share * (1 - worth)
					}
					less[cost] -= own
					less[stock] += round((open-taxed)*worth) - round(profit)
					less[reclaim] += taxed
					return open
				}
				open, back := sold(ours, theirs, j), sold(theirs, ours, i)
				one := betweenPair{First: all[i].branch, Second: all[j].branch, Here: round(ours[due] + ours[owed]), There: round(-theirs[due] - theirs[owed])}
				one.Difference = round(one.Here - one.There)
				// An invoice that only one has booked makes the seller expect more.
				one.Unbooked = round(open + back)
				one.Other = round(one.Difference - one.Unbooked)
				for _, id := range []string{due, owed} {
					less[id] -= ours[id] + theirs[id]
				}
				// What else differs stays, until the other company books it too.
				if one.Other > 0 {
					less[due] += one.Other
				} else {
					less[owed] += one.Other
				}
				sum := 0.0
				for _, n := range less {
					sum += n
				}
				less[cost] -= sum
				for id, n := range less {
					into[id] = round(into[id] + n)
				}
				if name == d.Now {
					out.Pairs = append(out.Pairs, one)
				}
			}
		}
	}
	return out, nil
}

// memberOf is the company with a word, as the viewer sees it.
func (v *view) memberOf(word string) *Engine {
	root := v.a.main()
	g := cmp.Or(root.opt.group, root.group)
	if word == "first" {
		return g.main
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.members[word]
}

// Less is what to leave out of some accounts, as debits less credits: in the
// period itself, or in all until its end.
func (b *betweenCompanies) Less(during bool, groups ...any) float64 {
	sum := 0.0
	for id := range wanted(groups) {
		sum += b.now[id]
		if during {
			sum -= b.before[id]
		}
	}
	return tidy(sum)
}

// Any tells whether there is something to leave out.
func (b *betweenCompanies) Any() bool {
	nonzero := func(n float64) bool { return n != 0 }
	return slices.ContainsFunc(slices.Collect(maps.Values(b.now)), nonzero) || slices.ContainsFunc(slices.Collect(maps.Values(b.before)), nonzero)
}
