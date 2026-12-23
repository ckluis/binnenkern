package binnenkern

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

// A company can keep its books in another currency than the first one. The
// definitions name the currency of the first company, and a company with other
// books reads its own there: in the unit of a field, in is(code, USD) of a
// formula and in the default of a choice. Amounts of shared lists that are in
// the currency of the books belong to each such company. They arrive converted,
// and so do the exchange rates.

// Rates name the list of exchange rates, so that companies can keep their books
// in different currencies.
type Rates struct {
	// Resource is a shared list. Currency, From and Worth are its fields: what
	// one unit is worth in the currency of the books from a day on.
	Resource, Currency, From, Worth string
	// Source is the field that keeps the number of the rate in the first
	// company from which a rate was worked out.
	Source string
}

// CurrencyTranslation says at which rate the figures of a company with other books are
// added to those of the rest.
type CurrencyTranslation struct {
	// Kind is the field of an account that tells what it is. Accounts of the
	// kinds in Closing count at the rate of the last day, those in Average at
	// the average of each month, and all others at the rate of the day of each
	// entry.
	Kind             string
	Closing, Average []string
}

func (a *Engine) checkBooks() error {
	c := a.config.Companies
	d := c.Rates
	if d == nil {
		if c.Translation != nil {
			return fmt.Errorf("Companies.Translation needs Companies.Rates")
		}
		return nil
	}
	bad := func(why string) error { return fmt.Errorf("Companies.Rates: %s", why) }
	if !isMoney(a.config.AccountingCurrency) {
		return bad("name the AccountingCurrency")
	}
	r := a.resource(d.Resource)
	if r == nil || a.isLine(d.Resource) || len(a.linesOf(d.Resource)) > 0 || a.opt.Company == "" && !a.isShared(d.Resource) {
		return bad("Resource names a shared list without lines")
	}
	kinds := []struct {
		name, kind string
		optional   bool
	}{{d.Currency, "string", false}, {d.From, "date", false}, {d.Worth, "number", false}, {d.Source, "integer", true}}
	for _, k := range kinds {
		f := r.fieldOrNil(k.name)
		if f == nil || f.Type != k.kind || f.Optional != k.optional || f.Formula != "" || f.Ref != "" || f.Unit != "" || f.protected() || k.optional != f.Derived {
			return bad(fmt.Sprintf("%q is not a field of %s that suits", k.name, d.Resource))
		}
	}
	code := r.field(d.Currency)
	if !code.isCode() || slices.Contains(code.Enum, a.config.AccountingCurrency) {
		return bad(d.Currency + " is a choice of the currencies other than that of the books")
	}
	for _, route := range c.Shared {
		for _, f := range a.resource(route).Fields {
			if a.opt.Company == "" && route != d.Resource && f.isCode() && !slices.Contains(f.Enum, a.config.AccountingCurrency) {
				return bad(f.Name + " is shared and has to offer the currency of the books, because it is a foreign one in a company with other books")
			}
			if f.Ref == d.Resource {
				return bad(route + " is shared and links to " + d.Resource + ", which a company with other books has for itself")
			}
		}
	}
	return a.checkTranslation()
}

func (a *Engine) checkTranslation() error {
	t := a.config.Companies.Translation
	if t == nil {
		return nil
	}
	fits := func(r *Resource) bool {
		f := r.fieldOrNil(t.Kind)
		return f != nil && len(f.Enum) > 0 && !f.protected() && a.isShared(r.Route) &&
			!slices.ContainsFunc(slices.Concat(t.Closing, t.Average), func(k string) bool { return !slices.Contains(f.Enum, k) })
	}
	if len(t.Closing) == 0 || slices.ContainsFunc(t.Closing, func(k string) bool { return slices.Contains(t.Average, k) }) ||
		!slices.ContainsFunc(a.model, func(r Resource) bool { return fits(&r) }) {
		return fmt.Errorf("Companies.Translation: Kind is a choice of a shared list, and Closing and Average are different values of it")
	}
	return nil
}

// booksIn lists the currencies in which another company can keep its books.
func (a *Engine) booksIn() []string {
	root := a.main()
	c := root.config.Companies
	if c == nil || c.Rates == nil {
		return nil
	}
	return append([]string{root.config.AccountingCurrency}, root.resource(c.Rates.Resource).field(c.Rates.Currency).Enum...)
}

// inBooks changes definitions for a company with books in another currency.
func (s Snapshot) inBooks(code string) (Snapshot, error) {
	home := s.Config.AccountingCurrency
	if code == "" || code == home {
		return s, nil
	}
	c := s.Config.Companies
	if c == nil || c.Rates == nil || !isMoney(code) {
		return s, fmt.Errorf("no company can keep its books in %q", code)
	}
	var tree any
	d := json.NewDecoder(strings.NewReader(string(encode(s))))
	d.UseNumber()
	if e := d.Decode(&tree); e != nil {
		return s, e
	}
	asked := regexp.MustCompile(`(\bis\(\s*\w+\s*,\s*)` + home + `(\s*\))`)
	var walk func(any) any
	walk = func(x any) any {
		switch v := x.(type) {
		case map[string]any:
			for key, one := range v {
				if text, ok := one.(string); ok && key == "formula" {
					v[key] = asked.ReplaceAllString(text, "${1}"+code+"${2}")
				} else {
					v[key] = walk(one)
				}
			}
		case []any:
			ours, theirs := slices.Index(v, any(home)), slices.Index(v, any(code))
			switch {
			case ours >= 0 && theirs >= 0:
				// Its own currency takes the place of the other one, which is
				// usually the first.
				v[ours], v[theirs] = v[theirs], v[ours]
			case theirs >= 0:
				// A list of foreign currencies.
				v[theirs] = home
			default:
				for i := range v {
					v[i] = walk(v[i])
				}
			}
		case string:
			if v == home {
				return code
			}
		}
		return x
	}
	var out Snapshot
	if e := json.Unmarshal(encode(walk(tree)), &out); e != nil {
		return s, e
	}
	c = out.Config.Companies
	c.Shared = slices.DeleteFunc(c.Shared, func(route string) bool { return route == c.Rates.Resource })
	for _, r := range out.Model {
		if !slices.Contains(c.Shared, r.Route) {
			continue
		}
		for _, f := range r.Fields {
			if f.Unit == code && f.Formula == "" && !slices.Contains(c.Own[r.Route], f.Name) {
				if c.Own == nil {
					c.Own = map[string][]string{}
				}
				c.Own[r.Route] = append(c.Own[r.Route], f.Name)
			}
		}
	}
	return out, nil
}

// files reads the definitions of the application folder as this company uses
// them.
func (a *Engine) files() (Snapshot, error) {
	s, e := definitions(a.opt.Dir)
	if e != nil {
		return s, e
	}
	return s.inBooks(a.opt.books)
}

// sameBooks tells whether this company has its books in the currency of the
// first one.
func (a *Engine) sameBooks() bool {
	return !a.follower() || a.config.AccountingCurrency == a.opt.home
}

// aRate is what one unit of a currency is worth from a day on.
type aRate struct {
	from  string
	worth *big.Rat
}

// ratesOf reads the rates of a currency in the books of this company, the
// oldest first.
func (a *Engine) ratesOf(s *State, code string) []aRate {
	d := a.config.Companies.Rates
	r := a.resource(d.Resource)
	cur, from, worth := r.field(d.Currency).Key, r.field(d.From).Key, r.field(d.Worth).Key
	var out []aRate
	for _, x := range s.all(d.Resource) {
		if n := decimal(x[worth]); x[cur] == code && n.Sign() > 0 {
			out = append(out, aRate{argString(x, from), n})
		}
	}
	slices.SortFunc(out, func(x, y aRate) int { return cmp.Compare(x.from, y.from) })
	return out
}

// rateAt is the last rate up to a day. Before the first one that one counts,
// because it is the best guess there is.
func rateAt(list []aRate, day string) *big.Rat {
	if len(list) == 0 {
		return nil
	}
	i, found := slices.BinarySearchFunc(list, day, func(x aRate, day string) int { return cmp.Compare(x.from, day) })
	if !found {
		i--
	}
	return list[max(0, i)].worth
}

// aNewRate is a rate that the first company tells one with other books.
type aNewRate struct {
	source int
	code   string
	from   string
	worth  float64
}

// ratesFor works out what the rates of the first company mean in books in
// another currency. It looks at the rates that changed, or at all.
func (a *Engine) ratesFor(s *State, books string, changed []int, all bool) []aNewRate {
	d := a.config.Companies.Rates
	r := a.resource(d.Resource)
	cur, from, worth := r.field(d.Currency).Key, r.field(d.From).Key, r.field(d.Worth)
	list := a.ratesOf(s, books)
	// A rate of their currency changes what every other one is worth until the
	// next rate of it.
	var spans [][2]string
	for _, id := range changed {
		if x := s.find(d.Resource, id); x != nil && x[cur] == books {
			start, end := argString(x, from), "9999-12-31"
			for _, one := range list {
				if one.from > start {
					end = one.from
					break
				}
			}
			spans = append(spans, [2]string{start, end})
		}
	}
	var out []aNewRate
	for _, x := range s.all(d.Resource) {
		id, code, day, n := num(x["id"]), argString(x, cur), argString(x, from), decimal(x[worth.Key])
		wanted := all || slices.Contains(changed, id) || slices.ContainsFunc(spans, func(span [2]string) bool { return day >= span[0] && day < span[1] })
		if !wanted || n.Sign() <= 0 {
			continue
		}
		one := aNewRate{source: id, code: code, from: day}
		if code == books {
			one.code, n = a.config.AccountingCurrency, new(big.Rat).Inv(n)
		} else if theirs := rateAt(list, day); theirs != nil && list[0].from <= day {
			n = new(big.Rat).Quo(n, theirs)
		} else {
			continue
		}
		one.worth = shortRate(n)
		out = append(out, one)
	}
	slices.SortFunc(out, func(x, y aNewRate) int { return cmp.Or(cmp.Compare(x.from, y.from), cmp.Compare(x.source, y.source)) })
	return out
}

// shortRate keeps eight decimals, and more of a very small rate.
func shortRate(n *big.Rat) float64 {
	places := 8
	for small := big.NewRat(1, 100); n.Cmp(small) < 0 && places < 14; places++ {
		small.Quo(small, big.NewRat(10, 1))
	}
	out, _ := new(big.Rat).SetString(n.FloatString(places))
	f, _ := out.Float64()
	return f
}

// takeRates writes the rates that came from the first company. A rate that
// somebody entered here for the same day counts instead.
func (a *Engine) takeRates(s *State, told []aNewRate) (bool, error) {
	d := a.config.Companies.Rates
	r := a.resource(d.Resource)
	cur, from, worth, source := r.field(d.Currency), r.field(d.From), r.field(d.Worth), r.field(d.Source)
	of, by := map[string]int{}, map[int]int{}
	for _, x := range s.all(d.Resource) {
		of[argString(x, cur.Key)+argString(x, from.Key)] = num(x["id"])
		if n := num(x[source.Key]); n > 0 {
			by[n] = num(x["id"])
		}
	}
	moved := false
	for _, one := range told {
		if !cur.check(one.code) || !worth.check(one.worth) {
			continue
		}
		id, same := by[one.source], of[one.code+one.from]
		if same > 0 && same != id {
			continue
		}
		values := Row{cur.Name: one.code, from.Name: one.from, worth.Name: one.worth, source.Name: float64(one.source)}
		if id > 0 {
			x := s.find(d.Resource, id)
			if x[cur.Key] == one.code && x[from.Key] == one.from && x[worth.Key] == one.worth {
				continue
			}
			values[r.prefix()+"_version"] = x["version"]
		}
		x, e := a.writer().applyOperation(s, *r, id, values, id == 0, "@workflow")
		if e != nil {
			return moved, e
		}
		moved = true
		of[one.code+one.from], by[one.source] = num(x["id"]), num(x["id"])
	}
	return moved, nil
}

// inOwnBooks changes what the first company told about a record. Amounts in the
// currency of the books belong to this company, and a new record starts with
// the same value in its own.
func (a *Engine) inOwnBooks(s *State, x sharedRecord) (sharedRecord, error) {
	if x.values == nil {
		return x, nil
	}
	r := a.resource(x.route)
	values, first := maps.Clone(x.values), maps.Clone(x.first)
	for _, name := range a.config.Companies.Own[x.route] {
		f := r.field(name)
		if v, shared := values[f.Key]; shared {
			delete(values, f.Key)
			if first != nil {
				first[f.Key] = v
			}
		}
	}
	x.values, x.first = values, first
	if s.find(x.route, x.id) != nil || first == nil {
		return x, nil
	}
	var worth *big.Rat
	for _, name := range a.config.Companies.Own[x.route] {
		f := r.field(name)
		n, amount := first[f.Key].(float64)
		if !amount || f.Unit != a.config.AccountingCurrency || n == 0 {
			continue
		}
		if worth == nil {
			if worth = rateAt(a.ratesOf(s, a.opt.home), dayText(a.now())); worth == nil {
				return x, a.noRate(a.opt.home)
			}
		}
		first[f.Key] = f.round(new(big.Rat).Mul(decimal(n), worth))
	}
	return x, nil
}

// inFirstBooks changes the amounts of a new record of this company for the
// first one.
func (a *Engine) inFirstBooks(s *State, x sharedRecord) (sharedRecord, error) {
	if x.first == nil {
		return x, nil
	}
	main := a.opt.group.main
	r := main.resource(x.route)
	x.first = maps.Clone(x.first)
	var worth *big.Rat
	for key, v := range x.first {
		n, amount := v.(float64)
		f := r.fieldOrNil(r.nameOf(key))
		if !amount || n == 0 || f == nil || f.Unit != a.opt.home {
			continue
		}
		if worth == nil {
			if worth = rateAt(a.ratesOf(s, a.opt.home), dayText(a.now())); worth == nil {
				return x, a.noRate(a.opt.home)
			}
		}
		x.first[key] = f.round(new(big.Rat).Quo(decimal(n), worth))
	}
	return x, nil
}

// nameOf finds the name of a field by its key.
func (r *Resource) nameOf(key string) string {
	for _, f := range r.Fields {
		if f.Key == key {
			return f.Name
		}
	}
	return ""
}

func (a *Engine) noRate(code string) error {
	return fmt.Errorf("there is no exchange rate for %s yet. Add one first", code)
}

func rateNumber(n *big.Rat) (float64, bool) {
	if n == nil {
		return 0, false
	}
	return n.Float64()
}

// newBooks prepares the books of a new company: the rate that somebody entered
// is saved in the first one, and all of them are changed for the new one.
func (a *Engine) newBooks(s *State, books string, worth float64) ([]Row, error) {
	d := a.config.Companies.Rates
	if d == nil || !slices.Contains(a.booksIn(), books) {
		return nil, fmt.Errorf("choose a currency from the list")
	}
	r, today := a.resource(d.Resource), dayText(a.now())
	list := a.ratesOf(s, books)
	known := len(list) > 0 && list[0].from <= today
	if have, _ := rateNumber(rateAt(list, today)); worth != 0 && (!known || have != worth) {
		f := r.field(d.Worth)
		if !f.check(worth) {
			return nil, fmt.Errorf("invalid rate%s", f.because(worth))
		}
		values, id := Row{d.Currency: books, d.From: today, d.Worth: worth}, 0
		for _, x := range s.all(d.Resource) {
			if x[r.field(d.Currency).Key] == books && x[r.field(d.From).Key] == today {
				id = num(x["id"])
				values = Row{d.Worth: worth, r.prefix() + "_version": x["version"]}
			}
		}
		if _, e := a.writer().applyOperation(s, *r, id, values, id == 0, "@workflow"); e != nil {
			return nil, e
		}
	} else if !known {
		return nil, fmt.Errorf("enter what one %s is worth in %s", books, a.config.AccountingCurrency)
	}
	rows := []Row{}
	seen := map[string]bool{}
	for _, one := range a.ratesFor(s, books, nil, true) {
		if key := one.code + one.from; !seen[key] {
			seen[key] = true
			rows = append(rows, Row{"id": float64(len(rows) + 1), "version": 1.0, r.field(d.Currency).Key: one.code, r.field(d.From).Key: one.from, r.field(d.Worth).Key: one.worth, r.field(d.Source).Key: float64(one.source)})
		}
	}
	return rows, nil
}

// translator turns the figures of a company with other books into the currency
// of the viewer's company.
type translator struct {
	rates   []aRate
	today   string
	unit    Field
	account string
	kinds   map[string]string
	t       *CurrencyTranslation
	months  map[string]*big.Rat
}

// translates gives what turns the figures of a company into the currency of
// this one, or nothing when it has the same.
func (a *Engine) translates(m *Engine, c Collection) (*translator, error) {
	a, m = a.main(), m.main()
	code := m.config.AccountingCurrency
	if code == a.config.AccountingCurrency {
		return nil, nil
	}
	t := a.config.Companies.Translation
	sum := a.resource(c.Resource).fieldOrNil(c.Sum)
	if t == nil || len(c.NetBy) != 1 || c.Date == "" || sum == nil || sum.Unit != a.config.AccountingCurrency {
		return nil, fmt.Errorf("the figures of a company in %s cannot be added up here. See Companies.Translation", code)
	}
	accounts := a.resource(a.resource(c.Resource).field(c.NetBy[0]).Ref)
	kind := accounts.fieldOrNil(t.Kind)
	if kind == nil {
		return nil, fmt.Errorf("%s has no %s for Companies.Translation", accounts.Route, t.Kind)
	}
	out := &translator{rates: a.ratesOf(&a.state, code), today: dayText(a.now()), unit: *sum, account: c.NetBy[0], kinds: map[string]string{}, t: t, months: map[string]*big.Rat{}}
	if len(out.rates) == 0 {
		return nil, a.noRate(code)
	}
	for _, x := range a.state.all(accounts.Route) {
		out.kinds[plain(x["id"])], _ = x[kind.Key].(string)
	}
	return out, nil
}

// grain tells how finely the entries of an account have to be known.
func (t *translator) grain(account string) byte {
	switch kind := t.kinds[account]; {
	case t == nil || slices.Contains(t.t.Closing, kind):
		return 'a'
	case slices.Contains(t.t.Average, kind):
		return 'm'
	}
	return 'd'
}

// worth is the rate for an amount: of a day, the average of a month, or
// without either that of the last day.
func (t *translator) worth(when, until string) *big.Rat {
	switch {
	case when == "":
		return rateAt(t.rates, cmp.Or(until, t.today))
	case len(when) == 10:
		return rateAt(t.rates, when)
	}
	if out := t.months[when]; out != nil {
		return out
	}
	day, e := time.Parse("2006-01-02", when+"-01")
	if e != nil {
		return rateAt(t.rates, t.today)
	}
	sum, days := new(big.Rat), int64(0)
	for month := day.Month(); day.Month() == month && (days == 0 || dayText(day) <= t.today); day = day.AddDate(0, 0, 1) {
		sum.Add(sum, rateAt(t.rates, dayText(day)))
		days++
	}
	t.months[when] = sum.Quo(sum, big.NewRat(days, 1))
	return t.months[when]
}

// add adds up translated amounts, and rounds the end.
func (t *translator) add(parts map[string]*big.Rat, until string) *big.Rat {
	sum := new(big.Rat)
	for when, n := range parts {
		sum.Add(sum, new(big.Rat).Mul(n, t.worth(when, until)))
	}
	return sum
}

// translate changes the balances of a collection.
func (m *Engine) translate(t *translator, c Collection, x *collectionResult, period string) (*collectionResult, error) {
	args := m.filters(c, period)
	from, until := "", ""
	if args.Get("period") != "" {
		from, until, _ = m.span(args.Get("period"))
	} else if c.Offset == -1 && period == "" {
		return x, nil
	}
	parts, e := m.main().entriesOf(c, c.NetBy[0], from, until, t, true)
	if e != nil {
		return nil, e
	}
	out := *x
	out.net, out.Unit = nil, t.unit.Unit
	out.Balances = slices.Clone(x.Balances)
	for i, b := range out.Balances {
		n := new(big.Rat)
		if t.grain(b.Value) == 'a' {
			if _, ok := n.SetString(b.Net.String()); !ok {
				n = new(big.Rat)
			}
			n.Mul(n, t.worth("", until))
		} else {
			n = t.add(parts[b.Value], until)
		}
		places := moneyScale(t.unit.Unit)
		out.Balances[i].Net = json.Number(n.FloatString(places))
		out.Balances[i].Left, out.Balances[i].Right = "", ""
	}
	// A total mixes accounts at different rates, so there is none.
	out.bucket = bucket{Count: x.Count, Known: x.Known}
	out.Less = ""
	return &out, nil
}

// learnBooks reads the currency of a company that maintenance opens by itself
// from the file of the first one.
func (a *Engine) learnBooks() error {
	if _, e := os.Stat(a.opt.firstFile); e != nil {
		return nil
	}
	var s State
	if e := a.loadState(a.opt.firstFile, &s); e != nil {
		return e
	}
	for _, c := range s.Companies {
		if c.Word == a.opt.Company {
			a.opt.books = c.Books
		}
	}
	return nil
}

// inOneCurrency translates a report of this company into the currency of the
// one that asks for it.
func (m *Engine) inOneCurrency(root *Engine, name, period string, x *reportOf) error {
	if m.config.AccountingCurrency == root.config.AccountingCurrency {
		return nil
	}
	sets, _ := x.Report["collections"].(map[string]*collectionResult)
	if used, _ := x.Report["period"].(string); used != "" || period == "" {
		period = used
	}
	x.in = map[string]*translator{}
	next := make(map[string]*collectionResult, len(sets))
	for key, c := range root.config.Reports[name].Collections {
		if c.Less == "" || sets[key] == nil {
			next[key] = sets[key]
			continue
		}
		t, e := root.translates(m, c)
		if e != nil {
			return e
		}
		if next[key], e = m.translate(t, c, sets[key], period); e != nil {
			return e
		}
		x.in[key] = t
		if c.Offset == 0 {
			_, until, _ := m.span(m.filters(c, period).Get("period"))
			x.Rate = shortRate(t.worth("", until))
		}
	}
	x.Report = maps.Clone(x.Report)
	x.Report["collections"] = next
	return nil
}
