package binnenkern

import (
	"math/big"
	"strings"
)

// A value of a rule that starts with an equals sign is worked out when the rule
// runs, such as "= min(crl_cost, crl_prd_fk.prd_worth)". It reads the fields of
// the source, and of the records those link to, as they are at that moment. A
// rule that repeats over lines sees what the lines before it did.
const workedOut = "="

// laterOf reads $latest(inv_issued), the later of today and that day. What
// undoes a document cannot come before it.
func laterOf(ref string) string {
	if inner, ok := strings.CutPrefix(ref, "$latest("); ok && strings.HasSuffix(inner, ")") && ident.MatchString(inner[:len(inner)-1]) {
		return "$" + inner[:len(inner)-1]
	}
	return ""
}

// laterDay tells whether an action sets a date to that.
func (r *Resource) laterDay(f Field, v any) bool {
	text, _ := v.(string)
	inner := laterOf(text)
	if inner == "" || f.Type != "date" {
		return false
	}
	from := r.fieldOrNil(inner[1:])
	return from != nil && from.Type == "date" && !from.protected()
}
func (a *Engine) later(than any) string {
	today := a.relative(todayText)
	if day, _ := than.(string); day > today {
		return day
	}
	return today
}

func (a *Engine) checkWorked(target *Field, sum string, made []string, from ...*Resource) bool {
	x, e := parseFormula(sum)
	if e != nil || !numeric(target) || target.CurrencyField != "" {
		return false
	}
	good, reads := true, 0
	x.walk(func(n *formula) {
		switch n.op {
		case 'f':
			// A yes counts as one. It takes no amount in a currency that a record
			// chose.
			reads++
			good = good && (a.checkValue(&Field{Type: "number", Signed: true, Unit: target.Unit}, "$"+n.name, made, from...) || a.checkValue(&Field{Type: "boolean"}, "$"+n.name, made, from...))
		case 's', 'h', 'g', 'e', equalChoice:
			good = false
		}
	})
	return good && reads > 0
}

func (a *Engine) valueWorked(s *State, sum string, made map[string]int, from ...record) any {
	x, e := parseFormula(sum)
	if e != nil {
		return nil
	}
	money := false
	var eval func(*formula) *big.Rat
	eval = func(n *formula) *big.Rat {
		switch n.op {
		case 'n':
			return n.value
		case 'f':
			for _, src := range from {
				first, next, _ := strings.Cut(n.name, ".")
				if f := src.resource.field(first); f != nil {
					if next != "" {
						f = a.resource(f.Ref).fieldOrNil(next)
					}
					money = money || f != nil && isMoney(f.Unit)
					break
				}
			}
			return decimal(a.valueOf(s, "$"+n.name, made, from...))
		}
		left := eval(n.left)
		if left == nil {
			return nil
		}
		if n.op == roundUp {
			return ceil(left)
		}
		right := eval(n.right)
		if right == nil {
			return nil
		}
		out, e := combine(n.op, left, right)
		if e != nil {
			return nil
		}
		return out
	}
	v := eval(x)
	if v == nil {
		return nil
	}
	f := Field{Type: "number"}
	if money {
		f.Unit = a.config.AccountingCurrency
	}
	return f.round(v)
}
