package binnenkern

import (
	"cmp"
	"fmt"
	"math/big"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Outlook says what is expected to come in and go out, and the balance after
// each week or month. Nothing is saved. It is worked out from the documents
// that are open now.
type Outlook struct {
	Label       string
	Description string `json:"Description,omitempty"`
	// Opening is the balance today, told apart by Account. Accounts are the
	// links that name the ones that count, such as banks.bnk_lac_fk.
	Opening  Source
	Account  string
	Accounts []string
	Sources  []Expected
}

// Expected is a list of amounts that will be paid or received.
type Expected struct {
	Name, Label string
	Resource    string
	Scope       string `json:"Scope,omitempty"`
	Amount      string
	// Date is the day to expect it. What has none, or is late, is expected now.
	Date string `json:"Date,omitempty"`
	// Out goes out. Late is paid by others, who may take longer than agreed.
	Out  bool `json:"Out,omitempty"`
	Late bool `json:"Late,omitempty"`
	// Direction is a field with a list of values, and those in Outward go out.
	Direction string   `json:"Direction,omitempty"`
	Outward   []string `json:"Outward,omitempty"`
	// Terms links to a payment plan, and Plan names the instalments that say
	// how to read it. Days are added to the date.
	Terms string `json:"Terms,omitempty"`
	Plan  string `json:"Plan,omitempty"`
	Days  int    `json:"Days,omitempty"`
	// Repeat makes the amount come back, such as the rent.
	Repeat *Repeat `json:"Repeat,omitempty"`
	// Party is a path to who pays or is paid.
	Party string `json:"Party,omitempty"`
}

const mostBuckets = 53

func (a *Engine) checkOutlooks() error {
	for _, name := range sortedKeys(a.config.Outlooks) {
		d := a.config.Outlooks[name]
		bad := func(why string) error { return fmt.Errorf("outlook %s %s", name, why) }
		if !ident.MatchString(name) || d.Label == "" || len(d.Sources) == 0 || len(d.Accounts) == 0 {
			return bad("needs a label, accounts and sources")
		}
		if e := a.checkSource(d.Opening); e != nil {
			return bad(e.Error())
		}
		if len(d.Opening.Sums) != 1 || d.Opening.Sums["amount"] == "" || d.Opening.By[d.Account] == "" {
			return bad("needs an opening amount per account")
		}
		_, account, _ := a.way(a.resource(d.Opening.Resource), d.Opening.By[d.Account])
		for _, path := range d.Accounts {
			route, key, _ := strings.Cut(path, ".")
			if r := a.resource(route); r == nil || account.Ref == "" || r.fieldOrNil(key) == nil || r.field(key).Ref != account.Ref || r.field(key).protected() {
				return bad("finds no accounts through " + path)
			}
		}
		unit := a.resource(d.Opening.Resource).field(strings.TrimPrefix(d.Opening.Sums["amount"], "-")).Unit
		seen := map[string]bool{}
		for _, x := range d.Sources {
			if !ident.MatchString(x.Name) || x.Label == "" || seen[x.Name] {
				return bad("needs a name and a label for every source")
			}
			seen[x.Name] = true
			src := Source{Resource: x.Resource, Scope: x.Scope, Date: x.Date, Sums: map[string]string{"amount": x.Amount}}
			if e := a.checkSource(src); e != nil {
				return bad(e.Error())
			}
			r := a.resource(x.Resource)
			if x.Amount[0] == '-' || r.field(x.Amount).Unit != unit || r.field(x.Amount).CurrencyField != "" {
				return bad("needs an amount in the unit of the balance, not " + x.Amount)
			}
			if x.Direction != "" {
				f := r.fieldOrNil(x.Direction)
				if f == nil || len(f.Enum) == 0 || f.protected() || x.Out || len(x.Outward) == 0 || slices.ContainsFunc(x.Outward, func(v string) bool { return !slices.Contains(f.Enum, v) }) {
					return bad("needs values that go out")
				}
			}
			if x.Terms != "" {
				_, f, _ := a.way(r, x.Terms)
				p := a.config.Instalments[x.Plan].Plan
				if p == nil || f == nil || f.Ref != a.config.Lines[p.Steps].Parent {
					return bad("needs a payment plan for " + x.Terms)
				}
			}
			if p := x.Repeat; p != nil {
				f := r.fieldOrNil(p.Every)
				if f == nil || len(f.Enum) == 0 || x.Date == "" || strings.Contains(x.Date, ".") || slices.ContainsFunc(f.Enum, func(v string) bool { return p.Steps[v] != "" && !stepLength.MatchString(p.Steps[v]) }) {
					return bad("needs a date and lengths to repeat by")
				}
				for _, key := range []string{p.Day, p.Until} {
					if key != "" && r.fieldOrNil(key) == nil {
						return bad("has no field " + key)
					}
				}
			}
			if x.Party != "" {
				if _, f, _ := a.way(r, x.Party); f == nil {
					return bad("finds nobody through " + x.Party)
				}
			}
		}
	}
	return nil
}

// moneyDue is one amount on the day it is expected.
type moneyDue struct {
	day    string
	amount *big.Rat
	out    bool
	id     int
	late   bool
}

// dues lists what a source expects through a day.
func (a *Engine) dues(x Expected, through string, late int) []moneyDue {
	s, r := &a.state, a.resource(x.Resource)
	today := a.day(0)
	src := Source{Resource: x.Resource, Scope: x.Scope, Date: x.Date, Sums: map[string]string{"amount": x.Amount}}
	c := a.counting(src, a.keptTo(s, src, question{}), s.find)
	var terms func(Row) any
	if x.Terms != "" {
		terms = a.reader(r, x.Terms, s.find)
	}
	amount := r.field(x.Amount)
	var out []moneyDue
	add := func(id int, day string, n *big.Rat, away bool) {
		if x.Days > 0 {
			day = shift(day, x.Days)
		}
		if x.Late && !away {
			day = shift(day, late)
		}
		behind := day < today
		if behind {
			day = today
		}
		if n.Sign() != 0 {
			out = append(out, moneyDue{day, n, away, id, behind})
		}
	}
	for _, row := range a.narrowed(s, x.Resource, x.Scope) {
		f := c.of(row)
		if f == nil || f.sums["amount"].Sign() == 0 {
			continue
		}
		days := []string{c.day(row)}
		if p := x.Repeat; p != nil {
			at, ok := dated(row[r.field(x.Date).Key])
			if !ok {
				continue
			}
			until, anchor := through, 0
			if p.Until != "" {
				if last := argString(row, r.field(p.Until).Key); last != "" && last < until {
					until = last
				}
			}
			if p.Day != "" {
				anchor = num(row[r.field(p.Day).Key])
			}
			length := p.Steps[argString(row, r.field(p.Every).Key)]
			days = days[:0]
			for len(days) < 400 && dayText(at) <= until {
				days = append(days, dayText(at))
				if length == "" {
					break
				}
				at, anchor = following(at, length, anchor)
			}
		}
		away := x.Out
		if x.Direction != "" {
			away = slices.Contains(x.Outward, plain(row[r.field(x.Direction).Key]))
		}
		for _, day := range days {
			var parts []part
			if terms != nil {
				if id := num(terms(row)); id > 0 {
					// Nothing is delivered before today, so its terms begin then.
					parts = a.byPlan(s, a.config.Instalments[x.Plan].Plan, amount, id, f.sums["amount"], max(day, today))
				}
			}
			if parts == nil {
				parts = []part{{f.sums["amount"], day}}
			}
			for _, p := range parts {
				add(num(row["id"]), p.due, p.amount, away)
			}
		}
	}
	slices.SortStableFunc(out, func(x, y moneyDue) int { return cmp.Compare(x.day, y.day) })
	return out
}

// outlook works out the balance after each week or month.
func (a *Engine) outlook(name string, ask url.Values, editor bool) (Row, error) {
	d, ok := a.config.Outlooks[name]
	if !ok || !a.mayFigure(name, editor) {
		return nil, forbidden
	}
	main := a.main()
	d = a.config.Outlooks[name]
	by := cmp.Or(ask.Get("by"), "week")
	count := parseID(ask.Get("count"))
	if by != "week" && by != "month" {
		return nil, fmt.Errorf("look ahead by week or month")
	}
	if count <= 0 {
		count = map[string]int{"week": 13, "month": 12}[by]
	}
	count = min(count, mostBuckets)
	late := min(max(parseID(ask.Get("late")), 0), 365)
	today := main.day(0)
	type bucket struct {
		from, until string
		in, out     *big.Rat
	}
	buckets := make([]bucket, count)
	at := today
	for i := range buckets {
		end := shift(weekOf(at), 6)
		if by == "month" {
			t, _ := dated(at)
			end = dayText(time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, time.UTC))
		}
		buckets[i] = bucket{at, end, new(big.Rat), new(big.Rat)}
		at = shift(end, 1)
	}
	through := buckets[count-1].until

	// The balance today, for the accounts that hold money.
	accounts := map[any]bool{}
	_, account, _ := main.way(main.resource(d.Opening.Resource), d.Opening.By[d.Account])
	for _, path := range d.Accounts {
		route, key, _ := strings.Cut(path, ".")
		f := main.resource(route).field(key)
		for _, x := range main.state.all(route) {
			if x[f.Key] != nil {
				accounts[x[f.Key]] = true
			}
		}
	}
	list := make([]any, 0, len(accounts))
	for id := range accounts {
		list = append(list, id)
	}
	slices.SortFunc(list, func(x, y any) int { return num(x) - num(y) })
	opening, held := new(big.Rat), []Row{}
	sums := map[any]*big.Rat{}
	if len(list) > 0 {
		for _, f := range main.facts(&main.state, d.Opening, question{until: today, by: []string{d.Account}, only: map[string][]any{d.Account: list}}) {
			sums[f.keys[0]] = f.sums["amount"]
		}
	}
	for _, id := range list {
		if n := sums[id]; n != nil {
			opening.Add(opening, n)
		}
		held = append(held, Row{"Key": id, "Title": a.subjectTitle(Subject{Label: a.say("Bank account")}, account, id), "Amount": asAmount(sums[id])})
	}

	pick := -1
	if text := ask.Get("at"); text != "" {
		pick = slices.IndexFunc(buckets, func(b bucket) bool { return b.from == text })
	}
	sources, items := []Row{}, []Row{}
	overIn, overOut, laterIn, laterOut := new(big.Rat), new(big.Rat), new(big.Rat), new(big.Rat)
	for _, x := range d.Sources {
		r := main.resource(x.Resource)
		in, out := make([]*big.Rat, count), make([]*big.Rat, count)
		for i := range in {
			in[i], out[i] = new(big.Rat), new(big.Rat)
		}
		n, some := 0, [2]bool{}
		for _, due := range main.dues(x, through, late) {
			i := slices.IndexFunc(buckets, func(b bucket) bool { return due.day <= b.until })
			if i < 0 {
				if due.out {
					laterOut.Add(laterOut, due.amount)
				} else {
					laterIn.Add(laterIn, due.amount)
				}
				continue
			}
			n++
			some[btoi(due.out)] = true
			if due.out {
				out[i].Add(out[i], due.amount)
				buckets[i].out.Add(buckets[i].out, due.amount)
				if due.late {
					overOut.Add(overOut, due.amount)
				}
			} else {
				in[i].Add(in[i], due.amount)
				buckets[i].in.Add(buckets[i].in, due.amount)
				if due.late {
					overIn.Add(overIn, due.amount)
				}
			}
			if i != pick {
				continue
			}
			row := main.state.find(x.Resource, due.id)
			party := ""
			if x.Party != "" {
				_, f, _ := main.way(r, x.Party)
				if key := main.reader(r, x.Party, main.state.find)(row); key != nil {
					party = a.subjectTitle(Subject{Label: x.Label}, f, key)
				}
			}
			open := ""
			// A line or a part opens its document.
			route, id := x.Resource, due.id
			if p, ok := main.config.Instalments[route]; ok {
				f := r.field(p.Link)
				route, id = f.Ref, num(row[f.Key])
			}
			doc := main.resource(route)
			title := main.recordTitle(*doc, main.state.find(route, id))
			if a.resource(route) != nil && a.state.find(route, id) != nil && a.opens(route) {
				if open = "/" + route; a.hasPage(route, "[id].html") {
					open += fmt.Sprintf("/%d", id)
				}
			}
			items = append(items, Row{"Source": x.Label, "Day": due.day, "Amount": asAmount(due.amount), "Out": due.out, "Late": due.late, "Title": title, "Party": party, "Open": open})
		}
		for side, amounts := range [][]*big.Rat{in, out} {
			// A source that has nothing at all still shows, on its own side.
			if !some[side] && (some[1-side] || x.Out != (side == 1)) {
				continue
			}
			total, cells := new(big.Rat), []Row{}
			for i, n := range amounts {
				total.Add(total, n)
				cells = append(cells, Row{"From": buckets[i].from, "Amount": asAmount(n)})
			}
			sources = append(sources, Row{"Name": x.Name, "Label": x.Label, "Out": side == 1, "Late": x.Late, "Cells": cells, "Total": asAmount(total)})
		}
	}
	slices.SortStableFunc(sources, func(x, y Row) int { return btoi(x["Out"].(bool)) - btoi(y["Out"].(bool)) })
	balance := new(big.Rat).Set(opening)
	totalIn, totalOut := new(big.Rat), new(big.Rat)
	rows := []Row{}
	var lowest, below Row
	for i, b := range buckets {
		balance.Add(balance, b.in)
		balance.Sub(balance, b.out)
		totalIn.Add(totalIn, b.in)
		totalOut.Add(totalOut, b.out)
		row := Row{"From": b.from, "Until": b.until, "In": asAmount(b.in), "Out": asAmount(b.out), "Net": asAmount(new(big.Rat).Sub(b.in, b.out)), "Balance": asAmount(balance), "Chosen": i == pick}
		if lowest == nil || asFloat(row["Balance"]) < asFloat(lowest["Balance"]) {
			lowest = row
		}
		if below == nil && balance.Sign() < 0 {
			below = row
		}
		rows = append(rows, row)
	}
	unit := main.resource(d.Opening.Resource).field(strings.TrimPrefix(d.Opening.Sums["amount"], "-")).Unit
	return Row{"Name": name, "Label": d.Label, "Description": d.Description, "Unit": unit, "By": by, "Today": today, "Through": through, "Late": late, "Opening": asAmount(opening), "Accounts": held, "Buckets": rows, "Sources": sources, "Items": items, "Picked": pick >= 0, "In": asAmount(totalIn), "Out": asAmount(totalOut), "Closing": asAmount(balance), "Lowest": lowest, "Below": below, "OverdueIn": asAmount(overIn), "OverdueOut": asAmount(overOut), "LaterIn": asAmount(laterIn), "LaterOut": asAmount(laterOut)}, nil
}
