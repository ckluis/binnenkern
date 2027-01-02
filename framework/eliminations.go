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
	// Exchange is the account for gains and losses on exchange rates. They
	// stay in the figures.
	Exchange int `json:",omitempty"`
	// Open are the invoices of the seller that the buyer has not booked. With
	// books in two currencies the entries alone cannot tell them from a change
	// of the rate.
	Open *OpenInvoices `json:",omitempty"`
	// Between are more accounts that hold what two companies have of each
	// other, such as a loan, or shares and the capital they paid for. The first
	// of a pair belongs to the one that lends or owns, the second to the other.
	Between [][2]int `json:",omitempty"`
}

// OpenInvoices are the records of a scope that name the other company, with
// their Date and their amount, Sum, in the currency of the books. Booked is
// when the buyer booked one, so that earlier figures still count it.
type OpenInvoices struct{ Resource, Scope, Company, Date, Booked, Sum string }

// betweenCompanies is what to leave out, as debits less credits per account.
type betweenCompanies struct {
	now, before map[string]float64
	// Partial tells that the viewer does not see every company.
	Partial bool
	Pairs   []betweenPair
	Held    []heldPair
}

// heldPair is what two companies have of each other on a pair of accounts.
// First lends or owns. Left is what the two do not agree on, as debits less
// credits, and stays in the figures.
type heldPair struct {
	First, Second     branch
	Account, Opposite int
	Here, There, Left float64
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
	if d.Exchange < 0 || seen[d.Exchange] {
		return bad("Exchange is an account of its own")
	}
	seen[d.Exchange] = true
	for _, pair := range d.Between {
		for _, id := range pair {
			if id <= 0 || seen[id] {
				return bad("Between has pairs of accounts that nothing else here uses")
			}
			seen[id] = true
		}
	}
	if a.config.Companies.Rates == nil {
		return nil
	}
	if d.Open == nil {
		return bad("Open names the invoices that the buyer has not booked, because companies can have books in different currencies")
	}
	invoices := a.resource(d.Open.Resource)
	if invoices == nil || a.isShared(d.Open.Resource) || a.config.Views[d.Open.Resource][d.Open.Scope] == nil {
		return bad("Open names a list and one of its scopes")
	}
	word, sum := invoices.fieldOrNil(d.Open.Company), invoices.fieldOrNil(d.Open.Sum)
	if word == nil || word.Type != "string" || word.protected() || sum == nil || sum.Type != "number" || sum.Unit != a.config.AccountingCurrency || sum.protected() {
		return bad("Open needs the field with the other company and an amount in the currency of the books")
	}
	for _, name := range []string{d.Open.Date, d.Open.Booked} {
		if f := invoices.fieldOrNil(name); f == nil || f.Type != "date" || f.protected() || name == d.Open.Booked && !f.Optional {
			return bad("Open needs a Date, and an optional date for Booked")
		}
	}
	return nil
}

// crossed is the group of the totals that eliminations read.
func (d *Eliminations) crossed(c Collection) string { return d.Company + "," + c.NetBy[0] }

// inside adds up the lines about each other company, by its word and by
// account, up to and with a day. Without a day it takes them all.
func (a *Engine) inside(c Collection, until string, t *translator) (map[string]map[string]float64, error) {
	sums, e := a.entriesOf(c, a.config.Companies.Eliminations.crossed(c), "", until, t, false)
	if e != nil {
		return nil, e
	}
	out := map[string]map[string]float64{}
	for key, parts := range sums {
		i := strings.LastIndexByte(key, ':')
		if out[key[:i]] == nil {
			out[key[:i]] = map[string]float64{}
		}
		sum := parts[""]
		if t != nil {
			sum = decimal(t.unit.round(t.add(parts, until)))
		}
		out[key[:i]][key[i+1:]], _ = sum.Float64()
	}
	return out, nil
}

// entriesOf adds up a collection by group, as Sum less Less, from one day to
// another. With a translator it keeps months or days apart where they count at
// a rate of their own, and leaves out the other accounts when asked to. The
// account is the last part of the group.
func (a *Engine) entriesOf(c Collection, group, from, until string, t *translator, apart bool) (map[string]map[string]*big.Rat, error) {
	r := a.resource(c.Resource)
	out := map[string]map[string]*big.Rat{}
	put := func(key, when string, n *big.Rat) {
		if out[key] == nil {
			out[key] = map[string]*big.Rat{}
		}
		if out[key][when] == nil {
			out[key][when] = new(big.Rat)
		}
		out[key][when].Add(out[key][when], n)
	}
	if a.db != nil && a.state.distant(r.Route) != nil {
		var args []any
		var where []string
		day := "d"
		during := func() {
			for _, x := range [][2]string{{from, ">="}, {until, "<="}} {
				if x[0] != "" {
					args = append(args, x[0])
					where = append(where, fmt.Sprintf("%s%s$%d::text::date", day, x[1], len(args)))
				}
			}
		}
		source, amount := "", "s0-s1"
		if kept := a.stored(c.Resource, c.Scope, group, c.Date, nil, c.Sum, c.Less); kept != nil {
			during()
			amount = fmt.Sprintf("s%d-s%d", kept.at(c.Sum), kept.at(c.Less))
			source = a.db.schema + q(kept.name) + " WHERE k IS NOT NULL AND n<>0"
			if len(where) > 0 {
				source += " AND " + strings.Join(where, " AND ")
			}
		} else {
			s := a.adding(&daily{Route: c.Resource, Rules: a.config.Views[c.Resource][c.Scope], Group: group, Date: c.Date, Sums: []string{c.Sum, c.Less}})
			day = s.day
			during()
			if one, _, both := strings.Cut(group, ","); both {
				where = append(where, "x."+q(one)+" IS NOT NULL")
			}
			source = "(" + s.rows(s.table(s.d.Route)+" x"+s.joined(""), "", where...) + ") t(" + s.list + ") WHERE k IS NOT NULL"
		}
		when := "''"
		if t != nil {
			var months, days []string
			for _, id := range slices.Sorted(maps.Keys(t.kinds)) {
				switch t.grain(id) {
				case 'm':
					months = append(months, id)
				case 'd':
					days = append(days, id)
				}
			}
			args = append(args, months, days)
			account := "substring(k::text from '[^:]*$')"
			when = fmt.Sprintf("CASE WHEN %s=ANY($%d::text[]) THEN to_char(d,'YYYY-MM') WHEN %s=ANY($%d::text[]) THEN to_char(d,'YYYY-MM-DD') ELSE '' END", account, len(args)-1, account, len(args))
			if apart {
				source += fmt.Sprintf(" AND (%s=ANY($%d::text[]) OR %s=ANY($%d::text[]))", account, len(args)-1, account, len(args))
			}
		}
		rows, e := a.db.Query("SELECT k::text,coalesce(w,''),sum(v)::text FROM (SELECT k,"+when+",("+amount+")::numeric FROM "+source+") t(k,w,v) GROUP BY 1,2", args...)
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		for rows.Next() {
			var key, day, amount string
			if e = rows.Scan(&key, &day, &amount); e != nil {
				return nil, e
			}
			if n, ok := new(big.Rat).SetString(amount); ok {
				put(key, day, n)
			}
		}
		return out, rows.Err()
	}
	one, two, both := strings.Cut(group, ",")
	account := r.field(cmp.Or(two, one)).Key
	plus, less := r.field(c.Sum), r.field(c.Less)
	day, in := a.dateOf(r, c.Date), a.during(from+".."+until)
	seen := a.inView(r, c.Scope)
	for _, x := range a.state.all(r.Route) {
		if x[account] == nil || c.Scope != "" && !seen(x) || from+until != "" && !in(day(x)) {
			continue
		}
		id := plain(x[account])
		key, when := id, ""
		if both {
			other := x[r.field(one).Key]
			if other == nil || other == "" {
				continue
			}
			key = plain(other) + ":" + id
		}
		if t != nil {
			date, _ := day(x).(string)
			switch t.grain(id) {
			case 'm':
				when = date[:min(7, len(date))]
			case 'd':
				when = date
			default:
				if apart {
					continue
				}
			}
		}
		for sign, f := range map[int64]*Field{1: plus, -1: less} {
			n, _ := x[f.Key].(float64)
			units, _ := minorUnits(n, f.Unit)
			put(key, when, big.NewRat(sign*units, int64(math.Pow10(moneyScale(f.Unit)))))
		}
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
		income[plain(x["id"])] = x[kind] == d.Income && num(x["id"]) != d.Exchange
		spend[plain(x["id"])] = x[kind] == d.Expense && num(x["id"]) != d.Cost && num(x["id"]) != d.Exchange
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
			if books[i], e = v.memberOf(x.Word).inside(c, until, x.in[name]); e != nil {
				return nil, e
			}
			sets, _ := x.Report["collections"].(map[string]*collectionResult)
			held[i] = sets[name].Of(d.Stock)
			for _, b := range sets[name].Groups[c.NetBy[0]] {
				if b.Value == stock {
					came[i] = b.Total
					if t := x.in[name]; t != nil {
						n, _ := t.worth("", until).Float64()
						came[i] *= n
					}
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
				// moved is what the rate changed in the profit on goods in stock
				// since they were sold. It is no cost of sales, but a part of the
				// translation difference.
				moved, abroad := 0.0, all[i].Books != all[j].Books
				// sold leaves out what one of them sold to the other. It
				// returns the invoices that the buyer has not booked.
				sold := func(s, b map[string]float64, seller, buyer int) float64 {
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
					then := 1.0
					if abroad {
						open = round(v.unbooked(all[seller], all[buyer].Word, name, until))
						if got := goods + b[reclaim] + spent; got > 0 {
							then = min(2, max(.5, (gross-open)/got))
						}
					}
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
					moved += round(profit) - round(profit*then)
					less[reclaim] += taxed
					return open
				}
				open, back := sold(ours, theirs, i, j), sold(theirs, ours, j, i)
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
				for _, pair := range d.Between {
					a, b := plain(pair[0]), plain(pair[1])
					left := round(ours[a] + theirs[a] + ours[b] + theirs[b])
					less[a] += max(left, 0) - ours[a] - theirs[a]
					less[b] += min(left, 0) - ours[b] - theirs[b]
					if name != d.Now {
						continue
					}
					// Both can lend to each other, so each way is a line.
					one := heldPair{First: all[i].branch, Second: all[j].branch, Account: pair[0], Opposite: pair[1], Here: round(ours[a]), There: round(-theirs[b])}
					two := heldPair{First: all[j].branch, Second: all[i].branch, Account: pair[0], Opposite: pair[1], Here: round(theirs[a]), There: round(-ours[b])}
					for _, x := range []heldPair{one, two} {
						if x.Here != 0 || x.There != 0 {
							x.Left = round(x.Here - x.There)
							out.Held = append(out.Held, x)
						}
					}
				}
				sum := 0.0
				for _, n := range less {
					sum += n
				}
				less[cost] -= sum + moved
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

// unbooked adds up the invoices of a seller that the buyer has not booked, in
// the currency of the viewer.
func (v *view) unbooked(seller reportOf, buyer, name, until string) float64 {
	m := v.memberOf(seller.Word)
	d := m.config.Companies.Eliminations.Open
	r := m.resource(d.Resource)
	word, sum := r.field(d.Company).Key, r.field(d.Sum)
	in, date, booked := m.inView(r, d.Scope), r.field(d.Date).Key, r.field(d.Booked).Key
	total := new(big.Rat)
	for _, x := range m.state.where(d.Resource, word, buyer) {
		day, _ := x[date].(string)
		if until != "" && day > until {
			continue
		}
		if later, _ := x[booked].(string); in(x) || until != "" && later > until {
			total.Add(total, decimal(x[sum.Key]))
		}
	}
	if t := seller.in[name]; t != nil {
		total.Mul(total, t.worth("", until))
	}
	n, _ := total.Float64()
	return n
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
