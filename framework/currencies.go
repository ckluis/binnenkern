package binnenkern

import (
	"cmp"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"
)

// An amount is in the currency of the company, or in the currency that another
// field of its record names. That field holds a code such as EUR, and it can
// follow a linked record, such as the customer of an invoice. A field with Rate
// says what one unit of that currency is worth in the currency of the company.
// The application never adds up two currencies: checkMoney refuses to start
// with a formula that would.

// money tells whether a field holds an amount in some currency.
func (f Field) money() bool { return f.CurrencyField != "" || isMoney(f.Unit) }

// IsMoney lets a page ask whether a field holds money in any currency.
func (f Field) IsMoney() bool { return f.money() }

// alike tells whether amounts of two fields could be in one unit. Whether two
// records have the same currency is only known when they are read.
func (f Field) alike(g Field) bool {
	return f.Unit == g.Unit && (f.CurrencyField == "") == (g.CurrencyField == "")
}

// isCode tells whether a field holds the code of a currency.
func (f *Field) isCode() bool {
	return f != nil && f.Type == "string" && len(f.Enum) > 0 && !slices.ContainsFunc(f.Enum, func(k string) bool { return !isMoney(k) })
}

// in gives a field as it is on one record, with the currency of its amounts.
func (a *Engine) in(r Resource, f Field, x Row) Field {
	if f.CurrencyField != "" {
		f.Unit, f.CurrencyField = a.currencyOf(r, f.CurrencyField, x), ""
	}
	return f
}

// currencyOf reads the code that a record holds. An empty one stands for the
// currency of the company.
func (a *Engine) currencyOf(r Resource, name string, x Row) string {
	code := r.field(name)
	if code == nil {
		// The role does not see this field. The amount still has a currency.
		main := a.main()
		r = *main.resource(r.Route)
		if code = r.field(name); code != nil {
			x = main.state.find(r.Route, num(x["id"]))
		}
	}
	if code != nil {
		if text, _ := x[code.Key].(string); text != "" {
			return text
		}
	}
	return a.config.AccountingCurrency
}

// unitFor finds the currency of an amount that a template shows. The template
// passes the record along, or the code.
func (a *Engine) unitFor(f Field, of []any) (string, error) {
	if f.CurrencyField == "" {
		return f.Unit, nil
	}
	if len(of) == 1 {
		switch x := of[0].(type) {
		case string:
			if isMoney(x) {
				return x, nil
			}
		case Row:
			if text, _ := x[f.CurrencyField].(string); text != "" {
				return text, nil
			}
			for i := range a.main().model {
				if r := &a.main().model[i]; r.field(f.Name) != nil && x[r.prefix()+"_id"] != nil {
					return a.currencyOf(*r, f.CurrencyField, a.main().state.find(r.Route, num(x[r.prefix()+"_id"]))), nil
				}
			}
		}
	}
	return "", fmt.Errorf("%s is in the currency of its record. Pass the record along", f.Name)
}

// rateField finds what one unit of a currency is worth on this record.
func (r *Resource) rateField(code string) *Field {
	for i := range r.Fields {
		if f := &r.Fields[i]; f.Rate != "" && f.Rate == code {
			return f
		}
	}
	return nil
}

// converted turns an amount of a linked record into the unit of the field that
// copies it. An amount in the currency of the company is divided by the rate of
// the record. Nothing comes from a third currency, so that the next source counts.
func (a *Engine) converted(r Resource, f Field, x Row, from Resource, src Field, row Row, times, by string) any {
	v := row[src.Key]
	n, ok := v.(float64)
	if !ok || f.CurrencyField == "" && src.CurrencyField == "" {
		return v
	}
	have, want := a.in(from, src, row).Unit, a.in(r, f, x)
	amount := scaled(decimal(n), times, by, r.valuesOf(x))
	if have == want.Unit {
		if times+by == "" {
			return v
		}
		return want.round(amount)
	}
	rate := r.rateField(f.CurrencyField)
	if rate == nil || have != a.config.AccountingCurrency {
		return nil
	}
	worth := decimal(x[rate.Key])
	if worth.Sign() <= 0 {
		return nil
	}
	return want.round(new(big.Rat).Quo(amount, worth))
}

// fillRate keeps the rate of a record. It is one in the currency of the
// company. A rate that somebody entered stays until the currency changes.
func (a *Engine) fillRate(s *State, r Resource, f Field, before, x, input Row, create bool) {
	code := a.currencyOf(r, f.Rate, x)
	if code == a.config.AccountingCurrency {
		x[f.Key] = 1.0
		return
	}
	if v := input[f.Name]; v != nil {
		return
	}
	other := create || a.currencyOf(r, f.Rate, before) != code
	if !other && x[f.Key] != nil && x[f.Key] != a.inherited(*s, r, f, before) {
		return
	}
	if v := a.inherited(*s, r, f, x); v != nil {
		x[f.Key] = v
	} else if other {
		delete(x, f.Key)
	}
}

// ratesKnown refuses a record in another currency that has no rate.
func (a *Engine) ratesKnown(r Resource, x Row) error {
	for _, f := range r.Fields {
		if f.Rate == "" || f.Follows != "" {
			continue
		}
		if n, _ := x[f.Key].(float64); n <= 0 {
			code := a.currencyOf(r, f.Rate, x)
			if f.Refusal != "" {
				return fmt.Errorf("%s", strings.ReplaceAll(f.Refusal, "{currency}", code))
			}
			return fmt.Errorf("there is no exchange rate for %s yet. Add one first", code)
		}
	}
	return nil
}

// keepsCurrency refuses another currency for a record that others follow, such
// as a customer with invoices. Their amounts would change their meaning.
func (a *Engine) keepsCurrency(s *State, r Resource, before, x Row) error {
	for _, f := range r.Fields {
		if !f.isCode() || before[f.Key] == x[f.Key] {
			continue
		}
		for i := range a.model {
			child := &a.model[i]
			_, parted := a.config.Instalments[child.Route]
			if parted || a.config.Lines[child.Route].Parent == r.Route {
				continue
			}
			for _, g := range child.Fields {
				for _, from := range append(g.sources(), g.Follows) {
					link, key, _ := strings.Cut(from, ".")
					if key != f.Name || g.linked(child, link) != r.Route || !g.isCode() {
						continue
					}
					if len(s.where(child.Route, child.field(link).Key, x["id"])) > 0 {
						return fmt.Errorf("%s has %s in %s already. Add another %s for %v", a.recordTitle(r, before), strings.ToLower(label(child.Route)), a.currencyOf(r, f.Name, before), strings.ToLower(r.noun()), x[f.Key])
					}
				}
			}
		}
	}
	return nil
}

// currencies counts the currencies an amount is made of. Dollars per euro are
// {"USD": 1, "@euros": -1}, and a number without a unit is empty. A choice such
// as same(a, b) can stand for several, because it is zero unless they are equal.
type currencies map[string]int

func (m currencies) times(o currencies, sign int) currencies {
	out := maps.Clone(m)
	for k, n := range o {
		if out[k] += sign * n; out[k] == 0 {
			delete(out, k)
		}
	}
	return out
}
func (a *Engine) homely() currencies { return currencies{a.config.AccountingCurrency: 1} }

// measureOf is the unit of a field on its own record.
func (a *Engine) measureOf(f *Field) currencies {
	switch {
	case f.CurrencyField != "":
		return currencies{"@" + f.CurrencyField: 1}
	case f.Rate != "":
		return a.homely().times(currencies{"@" + f.Rate: 1}, -1)
	case isMoney(f.Unit):
		return currencies{f.Unit: 1}
	}
	return currencies{}
}

// sameCurrency finds the code of a record that a code of the records under it
// always equals, because it follows it or has to agree with it.
func (a *Engine) sameCurrency(child *Resource, code string, link *Field, parent *Resource) string {
	f := child.field(code)
	for own, theirs := range link.Agrees {
		if own == code && parent.field(theirs).isCode() {
			return theirs
		}
	}
	if link.Infer != nil && link.Derived && link.Infer.Always {
		// A record that is found by its currency has the same one.
		for theirs, own := range link.Infer.Match {
			if own == code && parent.field(theirs).isCode() && !slices.Contains(link.Infer.Wide, theirs) {
				return theirs
			}
		}
	}
	from := f.Follows
	if from == "" && f.Derived && len(f.sources()) == 1 {
		from = f.sources()[0]
	}
	if via, key, _ := strings.Cut(from, "."); via == link.Name && f.While == "" {
		return key
	}
	return ""
}

// prefilled is an input as the action fills it. A new record that can only be
// in the currency of the company takes amounts of the company.
func (a *Engine) prefilled(d Action, key string) *Field {
	f := a.input(d, key)
	if f == nil || f.CurrencyField == "" || d.Creates == nil {
		return f
	}
	code := a.resource(d.Creates.Create).fieldOrNil(f.CurrencyField)
	home := a.config.AccountingCurrency
	value, given := d.Creates.Values[f.CurrencyField]
	if code == nil || !given && code.Default != home || given && value != home || slices.Contains(d.Inputs, f.CurrencyField) {
		return f
	}
	for _, from := range append(code.sources(), code.Follows) {
		link, _, _ := strings.Cut(from, ".")
		if _, set := d.Creates.Values[link]; !given && link != "" && (set || slices.Contains(d.Inputs, link)) {
			return f
		}
	}
	out := *f
	out.Unit, out.CurrencyField = home, ""
	return &out
}

// inputIn is an input of an action on one record, in the currency that the
// action will use when that is known before the person fills it in.
func (a *Engine) inputIn(d Action, key string, x Row) Field {
	f := *a.input(d, key)
	if f.CurrencyField == "" {
		return f
	}
	r := a.resource(d.Resource)
	if d.Creates == nil || a.resource(d.Creates.Create).fieldOrNil(key) == nil {
		return a.in(*r, f, x)
	}
	main := a.main()
	to := main.resource(d.Creates.Create)
	code := to.field(f.CurrencyField)
	source := record{main.resource(d.Resource), main.state.find(d.Resource, num(x["id"]))}
	known := func(value any) Field {
		text, _ := value.(string)
		f.Unit, f.CurrencyField = cmp.Or(text, a.config.AccountingCurrency), ""
		return f
	}
	if value, ok := d.Creates.Values[code.Name]; ok {
		return known(main.valueOf(&main.state, value, nil, source))
	}
	for _, from := range append(code.sources(), code.Follows) {
		link, next, _ := strings.Cut(from, ".")
		if slices.Contains(d.Inputs, link) {
			return f
		}
		if value, ok := d.Creates.Values[link]; ok {
			at := to.field(link)
			if row := main.state.find(at.Ref, num(main.valueOf(&main.state, value, nil, source))); row != nil {
				return known(row[main.resource(at.Ref).field(next).Key])
			}
		}
	}
	return known(code.Default)
}

// homeOf names the field that can be added up and sorted for an amount.
func (r *Resource) homeOf(key string) string {
	if f := r.fieldOrNil(key); f != nil && f.Home != "" {
		return f.Home
	}
	return key
}

// home is homeOf for a page, which knows the field and not its resource. It
// reads the definitions, so a role without the field gets the same name.
func (v *view) home(key string) string {
	for i := range v.a.main().model {
		if r := &v.a.main().model[i]; r.fieldOrNil(key) != nil {
			return r.homeOf(key)
		}
	}
	return key
}

// measures works out the units a formula can have. None means that any will do,
// which is so for zero.
func (a *Engine) measures(r *Resource, n *formula) ([]currencies, error) {
	switch n.op {
	case 'n':
		if n.value.Sign() == 0 {
			return nil, nil
		}
		return []currencies{{}}, nil
	case 'g', inTime:
		return []currencies{{}}, nil
	case 'e':
		if f := r.field(n.name); f.isCode() && n.view == a.config.AccountingCurrency {
			per := a.homely().times(currencies{"@" + n.name: 1}, -1)
			return []currencies{{}, per, currencies{}.times(per, -1)}, nil
		}
		return []currencies{{}}, nil
	case equalChoice:
		per := currencies{"@" + n.name: 1}.times(currencies{"@" + n.view: 1}, -1)
		return []currencies{{}, per, currencies{}.times(per, -1)}, nil
	case 'f':
		return []currencies{a.measureOf(r.field(n.name))}, nil
	case 's', 'h':
		child, f, link := a.summed(r.Route, n.name)
		if f.CurrencyField == "" {
			return []currencies{a.measureOf(f)}, nil
		}
		code := a.sameCurrency(child, f.CurrencyField, link, r)
		if code == "" {
			return nil, fmt.Errorf("%s of several currencies cannot be added up. Add up their value in %s", n.name, a.config.AccountingCurrency)
		}
		return []currencies{{"@" + code: 1}}, nil
	}
	left, e := a.measures(r, n.left)
	if e != nil || n.op == roundUp {
		return left, e
	}
	right, e := a.measures(r, n.right)
	if e != nil {
		return nil, e
	}
	if strings.IndexByte("+-<>", n.op) >= 0 {
		if left == nil {
			return right, nil
		}
		if right == nil {
			return left, nil
		}
		both := slices.DeleteFunc(slices.Clone(left), func(m currencies) bool {
			return !slices.ContainsFunc(right, func(o currencies) bool { return maps.Equal(m, o) })
		})
		if len(both) == 0 {
			return nil, fmt.Errorf("it mixes amounts in different currencies")
		}
		return both, nil
	}
	if left == nil || right == nil && n.op == '*' {
		return nil, nil
	}
	sign := 1
	if n.op != '*' {
		sign = -1
	}
	if right == nil {
		right = []currencies{{}}
	}
	var out []currencies
	for _, x := range left {
		for _, y := range right {
			if m := x.times(y, sign); !slices.ContainsFunc(out, func(o currencies) bool { return maps.Equal(m, o) }) {
				out = append(out, m)
			}
		}
	}
	return out, nil
}

// checkMoney follows the currencies through a formula. Formulas that only know
// the currency of the company are left alone.
func (a *Engine) checkMoney(r *Resource, f *Field, x *formula) error {
	foreign := f.CurrencyField != ""
	x.walk(func(n *formula) {
		src := r.field(n.name)
		if n.over() {
			_, src, _ = a.summed(r.Route, n.name)
		}
		foreign = foreign || (n.op == 'f' || n.over()) && (src.CurrencyField != "" || src.Rate != "")
	})
	if !foreign {
		return nil
	}
	out, e := a.measures(r, x)
	if e != nil {
		return fmt.Errorf("%s: %w", f.Name, e)
	}
	want := a.measureOf(f)
	if out != nil && !slices.ContainsFunc(out, func(m currencies) bool { return maps.Equal(m, want) }) {
		return fmt.Errorf("%s: the result is not in the currency of the field", f.Name)
	}
	return nil
}

// checkCurrency verifies how one field is bound to a currency.
func (a *Engine) checkCurrency(r *Resource, at int) error {
	f := &r.Fields[at]
	if f.Was != "" {
		if g := r.fieldOrNil(f.Was); g == nil || g.Name == f.Name || g.Type != f.Type || g.Ref != f.Ref || g.protected() || f.Formula != "" || f.Optional || f.money() != g.money() {
			return fmt.Errorf("%s cannot start with %s", f.Name, f.Was)
		}
	}
	if f.Home != "" {
		if g := r.fieldOrNil(f.Home); g == nil || f.CurrencyField == "" || g.Unit != a.config.AccountingCurrency || !isMoney(g.Unit) || g.protected() && !f.protected() {
			return fmt.Errorf("%s needs a field in the currency of the company as its home", f.Name)
		}
	}
	name := f.CurrencyField + f.Rate
	if name == "" {
		return nil
	}
	code := r.field(name)
	if f.Type != "number" || f.Unit != "" || f.historyExcluded() || !code.isCode() || code.historyExcluded() || f.CurrencyField != "" && f.Rate != "" {
		return fmt.Errorf("invalid currency binding on %s", f.Name)
	}
	if home := a.config.AccountingCurrency; (code.Optional || f.Rate != "") && !isMoney(home) {
		return fmt.Errorf("%s needs an accounting currency", f.Name)
	}
	first := slices.IndexFunc(r.Fields, func(g Field) bool { return g.Name == name })
	if f.Rate != "" {
		if f.Formula != "" || f.Signed || f.Default != nil || first > at || r.rateField(name) != f {
			return fmt.Errorf("invalid rate %s. It comes once, after its currency", f.Name)
		}
		return nil
	}
	if rate := r.rateField(name); f.From != "" && (first > at || rate != nil && slices.IndexFunc(r.Fields, func(g Field) bool { return g.Name == rate.Name }) > at) {
		return fmt.Errorf("%s copies an amount and has to come after its currency and rate", f.Name)
	}
	return nil
}

// copies tells whether an amount may be copied from one field to another. The
// currency of a record can take one of the company when the record has a rate.
// The company can take one of a list when another source follows it.
func (r *Resource) copies(f, src *Field, home string, last bool) bool {
	return src.alike(*f) || f.CurrencyField != "" && src.CurrencyField == "" && src.Unit == home && r.rateField(f.CurrencyField) != nil || !last && src.CurrencyField != "" && f.CurrencyField == "" && f.Unit == home
}

// mixes tells whether a value would put an amount in the currency of a record
// where one in the currency of the company belongs, or the other way around.
func (f *Field) mixes(src *Field) bool {
	return src.CurrencyField != "" && isMoney(f.Unit) || f.CurrencyField != "" && isMoney(src.Unit)
}

// valueCurrency is the currency of an amount that a rule reads, and whether a
// record chose it. It is empty when the rule names something else.
func (a *Engine) valueCurrency(s *State, value any, made map[string]int, from ...record) (string, bool) {
	ref, _ := value.(string)
	ref, found := strings.CutPrefix(strings.TrimPrefix(ref, "-"), "$")
	if !found {
		return "", false
	}
	of := func(r *Resource, name string, x Row) (string, bool) {
		if f := r.fieldOrNil(name); f != nil && f.CurrencyField != "" && x != nil {
			return a.currencyOf(*r, f.CurrencyField, x), true
		} else if f != nil && isMoney(f.Unit) {
			return f.Unit, false
		}
		return "", false
	}
	first, next, related := strings.Cut(ref, ".")
	if first == "new" {
		route, key, _ := strings.Cut(next, ".")
		return of(a.resource(route), key, s.find(route, made[route]))
	}
	for _, src := range from {
		if f := src.resource.field(first); f != nil && related {
			return of(a.resource(f.Ref), next, s.find(f.Ref, num(src.row[f.Key])))
		} else if f != nil {
			return of(src.resource, first, src.row)
		}
	}
	for _, src := range from {
		if related && a.counterpart(first, src.resource) != nil {
			return of(a.resource(first), next, a.matching(s, first, src))
		}
	}
	return "", false
}

// expectation says in which currency an amount was when a rule copied it.
type expectation struct{ route, field, currency string }

// homeAmount is an amount in the currency of the company for a record in
// another one. It changes when that record knows its rate.
type homeAmount float64

// expects notes the currencies of the amounts that a rule copies.
func (a *Engine) expects(s *State, out []expectation, route string, values Row, made map[string]int, from ...record) []expectation {
	r := a.resource(route)
	for name, v := range values {
		if f := r.field(name); f == nil || f.CurrencyField == "" {
			continue
		}
		if code, own := a.valueCurrency(s, v, made, from...); code != "" {
			e := expectation{route, name, code}
			if !own {
				e.currency = ""
			}
			if !slices.Contains(out, e) {
				out = append(out, e)
			}
		}
	}
	return out
}

// atHome marks the amounts of a new record that came in the currency of the
// company. What the caller entered is in the currency of the record.
func atHome(wanted []expectation, route string, values Row, entered ...string) {
	for _, w := range wanted {
		if n, ok := values[w.field].(float64); ok && w.route == route && w.currency == "" && !slices.Contains(entered, w.field) {
			values[w.field] = homeAmount(n)
		}
	}
}

// exchanged takes those amounts out of an input.
func exchanged(input Row) (Row, Row) {
	var out Row
	for k, v := range input {
		if n, ok := v.(homeAmount); ok {
			if out == nil {
				out, input = Row{}, maps.Clone(input)
			}
			out[k] = float64(n)
			delete(input, k)
		}
	}
	return input, out
}

// exchange writes them in the currency of the record.
func (a *Engine) exchange(r Resource, x, amounts Row) error {
	for k, v := range amounts {
		f := r.field(k)
		own, rate := a.in(r, *f, x), r.rateField(f.CurrencyField)
		n := decimal(v)
		if worth := decimal(x[rate.Key]); worth.Sign() > 0 {
			n = new(big.Rat).Quo(n, worth)
		}
		if x[f.Key] = own.round(n); !own.check(x[f.Key]) {
			return fmt.Errorf("invalid %s%s", k, own.because(x[f.Key]))
		}
	}
	return nil
}

// fillsIn tells whether a value suits a field of a new record, where an amount
// in the currency of the company may change to that of the record.
func (a *Engine) fillsIn(r *Resource, name string, value any, made []string, from ...*Resource) bool {
	f := r.field(name)
	if a.checkValue(f, value, made, from...) {
		return true
	}
	if f == nil || f.CurrencyField == "" || r.rateField(f.CurrencyField) == nil {
		return false
	}
	own := *f
	own.Unit, own.CurrencyField = a.config.AccountingCurrency, ""
	return a.checkValue(&own, value, made, from...)
}

// inCurrency refuses a new document whose amounts came from another currency,
// such as a payment in euros with the amount of a line in dollars.
func (a *Engine) inCurrency(s *State, wanted []expectation, document *Resource, x Row) error {
	for _, w := range wanted {
		if w.currency == "" {
			continue
		}
		r, rows := a.resource(w.route), []Row{x}
		if w.route != document.Route {
			rows = a.lineRows(*s, w.route, num(x["id"]))
		}
		f := r.field(w.field)
		for _, row := range rows {
			if code := a.currencyOf(*r, f.CurrencyField, row); code != w.currency && decimal(row[f.Key]).Sign() != 0 && !a.explicit(wanted, w, code) {
				return fmt.Errorf("%s is in %s here, and the amount is in %s", f.Label, code, w.currency)
			}
		}
	}
	return nil
}

// explicit tells whether another line of the same rule brings this currency.
func (a *Engine) explicit(wanted []expectation, w expectation, code string) bool {
	return slices.Contains(wanted, expectation{w.route, w.field, code})
}
