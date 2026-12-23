package binnenkern

import (
	"cmp"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

// Statement is the running account of one party, such as a customer. It reads
// the documents that raise or lower what the party owes and keeps no copy.
type Statement struct {
	Description string
	Party       string
	// Currency names the field of the party with the currency of its account.
	// Every amount is then in that currency.
	Currency string `json:"Currency,omitempty"`
	Entries  []StatementEntry
}

// StatementEntry adds or takes off an amount of each matching document. Party
// lists the links that lead to the party. A link such as pay_inv_fk.inv_acc_fk
// goes through another document.
type StatementEntry struct {
	Resource string
	Scope    string `json:"Scope,omitempty"`
	Party    []string
	Date     string
	Amount   string
	Less     bool   `json:"Less,omitempty"`
	Label    string `json:"Label,omitempty"`
	// Note is a text of the document that a page can show, such as a memo.
	Note string `json:"Note,omitempty"`
}

func (a *Engine) checkStatements() error {
	for name, s := range a.config.Statements {
		bad := fmt.Errorf("invalid statement %s", name)
		if !ident.MatchString(name) || a.resource(s.Party) == nil || a.isLine(s.Party) || len(s.Entries) == 0 {
			return bad
		}
		unit, currency := "", a.resource(s.Party).fieldOrNil(s.Currency)
		for i, e := range s.Entries {
			r := a.resource(e.Resource)
			if r == nil || len(e.Party) == 0 || e.Scope != "" && a.config.Views[e.Resource][e.Scope] == nil {
				return bad
			}
			amount := r.field(e.Amount)
			date, _ := a.path(r, e.Date)
			if !numeric(amount) || amount.protected() || date == nil || date.protected() || date.Type != "date" || amount.CurrencyField == "" && (s.Currency != "" || i > 0 && amount.Unit != unit) || amount.CurrencyField != "" && !currency.isCode() {
				return bad
			}
			if e.Note != "" {
				if f := r.field(e.Note); f == nil || f.protected() || f.Type != "string" {
					return bad
				}
			}
			unit = amount.Unit
			for _, key := range e.Party {
				if f, _ := a.path(r, key); f == nil || f.protected() || f.Ref != s.Party {
					return bad
				}
			}
		}
	}
	return nil
}

// canState reports whether a caller may read every document of a statement.
func (a *Engine) canState(name string, editor bool) bool {
	s, ok := a.config.Statements[name]
	if !ok || a.policy == nil && !editor || a.resource(s.Party) == nil {
		return false
	}
	return !slices.ContainsFunc(s.Entries, func(e StatementEntry) bool {
		r := a.resource(e.Resource)
		if r == nil {
			return true
		}
		var notes []string
		if e.Note != "" {
			notes = []string{e.Note}
		}
		return slices.ContainsFunc(slices.Concat([]string{e.Date}, e.Party, notes), func(key string) bool {
			f, _ := a.path(r, key)
			return f == nil
		})
	})
}

// partyRows finds the documents of one party through any of its links.
func (a *Engine) partyRows(e StatementEntry, id int) []Row {
	r := a.resource(e.Resource)
	var out []Row
	seen := map[int]bool{}
	add := func(key string, id any) {
		for _, x := range a.state.where(r.Route, r.field(key).Key, id) {
			if n := num(x["id"]); !seen[n] && a.eligible(Action{Resource: r.Route, Scope: e.Scope}, x) {
				seen[n] = true
				out = append(out, x)
			}
		}
	}
	for _, path := range e.Party {
		own, next, linked := strings.Cut(path, ".")
		if !linked {
			add(own, float64(id))
			continue
		}
		via := a.resource(r.field(own).Ref)
		for _, x := range a.state.where(via.Route, via.field(next).Key, float64(id)) {
			add(own, x["id"])
		}
	}
	return out
}

// statement lists what moved the balance of one party in a period. Documents
// without a date count in the opening balance. With newest, only the last
// documents are listed and the others are counted in "earlier".
func (a *Engine) statement(name string, id int, period string, editor bool, newest int) (Row, error) {
	if !a.canState(name, editor) {
		return nil, forbidden
	}
	s := a.config.Statements[name]
	party := a.state.find(s.Party, id)
	if party == nil {
		return nil, missing
	}
	from, until := "", ""
	switch period {
	case "", "all":
		period = ""
	default:
		if period == "current" {
			period = a.quarter(0)
		}
		var ok bool
		if from, until, ok = a.span(period); !ok {
			return nil, fmt.Errorf("use a period such as 2026-11, 2026-Q4, 2026 or 2026-11-01..2026-11-15")
		}
	}
	type move struct {
		date   string
		amount *big.Rat
		row    Row
		// On one day the documents of a list stay together, by number.
		list, id int
		entry    int
	}
	var amount Field
	opening, plus, less := new(big.Rat), new(big.Rat), new(big.Rat)
	// The totals per day answer for a long account, so that only what a page
	// shows has to be read.
	kept, loaded := a.storedEntries(s), make([][]move, len(s.Entries))
	days, all := map[string]int{}, 0
	signed := func(e StatementEntry, n *big.Rat) *big.Rat {
		if e.Less {
			return new(big.Rat).Neg(n)
		}
		return n
	}
	passed := func(n *big.Rat) {
		if n.Sign() < 0 {
			less.Sub(less, n)
		} else {
			plus.Add(plus, n)
		}
	}
	for i, e := range s.Entries {
		amount = *a.resource(e.Resource).field(e.Amount)
		for _, d := range kept[i] {
			before, in := a.dailyParts(d, id, from, until, "+"+e.Amount, "-"+e.Amount)
			for j := range in {
				opening.Add(opening, signed(e, before[j].sum))
				passed(signed(e, in[j].sum))
				all += in[j].count
			}
			if newest > 0 {
				a.dailyCounts(d, id, from, until, newest, days, "+"+e.Amount, "-"+e.Amount)
			}
		}
		if kept[i] != nil {
			continue
		}
		for _, x := range a.partyRows(e, id) {
			n, date := signed(e, decimal(x[amount.Key])), a.entryDate(e, x)
			if n.Sign() == 0 || until != "" && date > until {
				continue
			}
			if date == "" || from != "" && date < from {
				opening.Add(opening, n)
				continue
			}
			passed(n)
			days[date]++
			all++
			loaded[i] = append(loaded[i], move{date: date, amount: n, row: x})
		}
	}
	// A page can ask for the newest documents. The days they fall on are known
	// before any of them is read.
	first := from
	if newest > 0 && all > newest {
		shown := 0
		for _, day := range slices.Backward(slices.Sorted(maps.Keys(days))) {
			if shown >= newest {
				break
			}
			first = day
			shown += days[day]
		}
	}
	var moves []move
	closing := new(big.Rat).Add(opening, plus)
	closing.Sub(closing, less)
	balance := new(big.Rat).Set(closing)
	for i, e := range s.Entries {
		r := a.resource(e.Resource)
		if kept[i] != nil {
			for _, x := range a.entryRows(kept[i], e, id, first, until, newest) {
				loaded[i] = append(loaded[i], move{date: a.entryDate(e, x), amount: signed(e, decimal(x[r.field(e.Amount).Key])), row: x})
			}
		}
		list := slices.IndexFunc(s.Entries, func(y StatementEntry) bool { return y.Resource == e.Resource })
		for _, m := range loaded[i] {
			if m.date < first {
				continue
			}
			moves = append(moves, move{m.date, m.amount, m.row, list, num(m.row["id"]), i})
		}
	}
	slices.SortFunc(moves, func(x, y move) int {
		return cmp.Or(strings.Compare(x.date, y.date), x.list-y.list, x.id-y.id, x.entry-y.entry)
	})
	if newest > 0 && len(moves) > newest {
		moves = moves[len(moves)-newest:]
	}
	read := map[string][]Row{}
	for _, m := range moves {
		balance.Sub(balance, m.amount)
		route := s.Entries[m.entry].Resource
		read[route] = append(read[route], m.row)
	}
	// Read the names that the page shows at once.
	for route, rows := range read {
		r, l := a.resource(route), a.config.Lines[route]
		a.ahead(r, rows)
		if l.Parent != "" {
			var parents []Row
			for _, x := range rows {
				parents = append(parents, a.state.find(l.Parent, num(x[r.field(l.Link).Key])))
			}
			a.ahead(a.resource(l.Parent), parents)
		}
	}
	if s.Currency != "" {
		amount.CurrencyField = ""
		amount.Unit = a.currencyOf(*a.resource(s.Party), s.Currency, party)
	}
	earlier := Row{"count": float64(all - len(moves)), "balance": amount.round(balance)}
	rows := []Row{}
	for _, m := range moves {
		balance.Add(balance, m.amount)
		e := s.Entries[m.entry]
		doc, x := a.resource(e.Resource), m.row
		row := Row{"date": m.date, "label": e.Label, "plus": 0.0, "less": 0.0, "balance": amount.round(balance)}
		if e.Less {
			row["less"] = amount.round(signed(e, m.amount))
		} else {
			row["plus"] = amount.round(m.amount)
		}
		if e.Note != "" {
			row["note"] = plain(x[doc.field(e.Note).Key])
		}
		// A line stands for its document.
		if l := a.config.Lines[doc.Route]; l.Parent != "" {
			key := doc.field(l.Link).Key
			doc = a.resource(l.Parent)
			x = a.state.find(l.Parent, num(x[key]))
		}
		row["route"], row["id"], row["title"] = doc.Route, x["id"], a.recordTitle(*doc, x)
		row["number"] = fmt.Sprintf("%s-%d", strings.ToUpper(doc.prefix()), num(x["id"]))
		if e.Label == "" {
			row["label"] = doc.noun()
		}
		rows = append(rows, row)
	}
	return Row{"name": name, "party": Row{"route": s.Party, "id": float64(id), "title": a.recordTitle(*a.resource(s.Party), party)}, "period": period, "from": from, "until": until, "asOf": a.day(0), "unit": amount.Unit,
		"opening": amount.round(opening), "plus": amount.round(plus), "less": amount.round(less), "closing": amount.round(closing), "count": float64(all), "earlier": earlier, "rows": rows}, nil
}

// entryDate is the day of a document, or that of the record it links to.
func (a *Engine) entryDate(e StatementEntry, x Row) string {
	r := a.resource(e.Resource)
	own, next, linked := strings.Cut(e.Date, ".")
	f := r.field(own)
	if !linked {
		return plain(x[f.Key])
	}
	to := a.resource(f.Ref)
	return plain(a.state.find(f.Ref, num(x[f.Key]))[to.field(next).Key])
}

// storedEntries gives the totals per day of each entry, one for each way to
// the party. An entry without them is added up from its documents.
func (a *Engine) storedEntries(s Statement) [][]*daily {
	out := make([][]*daily, len(s.Entries))
	for i, e := range s.Entries {
		r := a.resource(e.Resource)
		if a.state.distant(r.Route) == nil || a.ownerSQL(r, "x", func(any) string { return "" }) != "" {
			continue
		}
		var kept []*daily
		for j, path := range e.Party {
			if d := a.stored(r.Route, e.Scope, path, e.Date, e.Party[:j], "+"+e.Amount, "-"+e.Amount); d != nil {
				kept = append(kept, d)
			}
		}
		if len(kept) == len(e.Party) {
			out[i] = kept
		}
	}
	return out
}

// entryRows reads the documents behind some days of the totals.
func (a *Engine) entryRows(kept []*daily, e StatementEntry, id int, from, until string, newest int) []Row {
	h, m := a.state.distant(e.Resource), a.main()
	r := m.resource(e.Resource)
	pk := q(r.prefix() + "_id")
	var out []Row
	for _, d := range kept {
		s := m.adding(d)
		where, args := slices.Concat(s.where, []string{s.group + "=$1", "x." + q(e.Amount) + "<>0"}), []any{id}
		for _, x := range []struct{ sign, day string }{{">=", from}, {"<=", until}} {
			if x.day != "" {
				args = append(args, x.day)
				where = append(where, fmt.Sprintf("%s%s$%d::text::date", s.day, x.sign, len(args)))
			}
		}
		if from == "" {
			where = append(where, s.day+" IS NOT NULL")
		}
		last := ""
		if newest > 0 {
			last = " ORDER BY " + s.day + " DESC,x." + pk + " DESC LIMIT " + strconv.Itoa(newest)
		}
		text := "t." + pk + " IN (SELECT x." + pk + " FROM " + s.table(d.Route) + " x" + s.joined("") + " WHERE " + strings.Join(where, " AND ") + last + ") ORDER BY t." + pk
		for _, x := range h.read(text, args...) {
			if scope := a.state.scope; scope != nil {
				x = scope.project(e.Resource, x)
			}
			if x != nil {
				out = append(out, x)
			}
		}
	}
	return out
}
