package binnenkern

import (
	"fmt"
	"math/big"
	"slices"
	"strings"
)

// Statement is the running account of one party, such as a customer. It reads
// the documents that raise or lower what the party owes and keeps no copy.
type Statement struct {
	Description string
	Party       string
	Entries     []StatementEntry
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
}

func (a *Engine) checkStatements() error {
	for name, s := range a.config.Statements {
		bad := fmt.Errorf("invalid statement %s", name)
		if !ident.MatchString(name) || a.resource(s.Party) == nil || a.isLine(s.Party) || len(s.Entries) == 0 {
			return bad
		}
		unit := ""
		for i, e := range s.Entries {
			r := a.resource(e.Resource)
			if r == nil || a.isLine(e.Resource) || len(e.Party) == 0 || e.Scope != "" && a.config.Views[e.Resource][e.Scope] == nil {
				return bad
			}
			amount := r.field(e.Amount)
			date, _ := a.path(r, e.Date)
			if !numeric(amount) || amount.protected() || date == nil || date.protected() || date.Type != "date" || i > 0 && amount.Unit != unit {
				return bad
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
		return slices.ContainsFunc(append([]string{e.Date}, e.Party...), func(key string) bool {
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
// without a date count in the opening balance.
func (a *Engine) statement(name string, id int, period string, editor bool) (Row, error) {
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
	}
	var moves []move
	var amount Field
	opening, plus, less := new(big.Rat), new(big.Rat), new(big.Rat)
	for _, e := range s.Entries {
		r := a.resource(e.Resource)
		amount = *r.field(e.Amount)
		for _, x := range a.partyRows(e, id) {
			n := decimal(x[amount.Key])
			if n.Sign() == 0 {
				continue
			}
			own, next, linked := strings.Cut(e.Date, ".")
			f, v := r.field(own), any(nil)
			if v = x[f.Key]; linked {
				to := a.resource(f.Ref)
				v = a.state.find(f.Ref, num(v))[to.field(next).Key]
			}
			date := plain(v)
			if until != "" && date > until {
				continue
			}
			row := Row{"route": e.Resource, "id": x["id"], "number": fmt.Sprintf("%s-%d", strings.ToUpper(r.prefix()), num(x["id"])), "date": date, "title": a.recordTitle(*r, x), "label": e.Label, "plus": 0.0, "less": 0.0}
			if e.Label == "" {
				row["label"] = r.noun()
			}
			side := "plus"
			if e.Less {
				side = "less"
			}
			row[side] = amount.round(n)
			if e.Less {
				n = new(big.Rat).Neg(n)
			}
			if date == "" || from != "" && date < from {
				opening.Add(opening, n)
				continue
			}
			if n.Sign() < 0 {
				less.Sub(less, n)
			} else {
				plus.Add(plus, n)
			}
			moves = append(moves, move{date, n, row})
		}
	}
	slices.SortStableFunc(moves, func(x, y move) int { return strings.Compare(x.date, y.date) })
	balance := new(big.Rat).Set(opening)
	rows := []Row{}
	for _, m := range moves {
		balance.Add(balance, m.amount)
		m.row["balance"] = amount.round(balance)
		rows = append(rows, m.row)
	}
	return Row{"name": name, "party": Row{"route": s.Party, "id": float64(id), "title": a.recordTitle(*a.resource(s.Party), party)}, "period": period, "from": from, "until": until, "asOf": a.day(0), "unit": amount.Unit,
		"opening": amount.round(opening), "plus": amount.round(plus), "less": amount.round(less), "closing": amount.round(balance), "rows": rows}, nil
}
