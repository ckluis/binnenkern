package binnenkern

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Source is a list of records that counts toward a figure, such as the lines
// of invoices. A figure often has several: what was invoiced, less what was
// credited, and what the shop sold.
type Source struct {
	Name  string `json:"Name,omitempty"`
	Label string `json:"Label,omitempty"`
	// Scope is a view, and Date the day a record counts on, also of a linked
	// record: ivl_inv_fk.inv_issued. A record without a day counts today.
	Resource string
	Scope    string `json:"Scope,omitempty"`
	Date     string `json:"Date,omitempty"`
	// Sums name what is added up. A minus in front takes it away.
	Sums map[string]string
	// By says how the records can be told apart. A path can go through several
	// links: ivl_inv_fk.inv_acc_fk.acc_cgr_fk. With several paths the first one
	// that leads somewhere counts: ivl_dll_fk.dll_prd_fk, ivl_prd_fk.
	By map[string]string `json:"By,omitempty"`
	// Of keeps to records whose subject is in a view of its own list, such as
	// amounts on an account of income.
	Of map[string]string `json:"Of,omitempty"`
	// Planned records show what is coming and do not count yet.
	Planned bool `json:"Planned,omitempty"`
}

// question picks what a source answers: the days, the subjects to tell apart
// and those to keep to.
// A nil among those keeps what has no such subject.
type question struct {
	from, until string
	by          []string
	only        map[string][]any
	daily       bool
}

// fact is one answer: the subjects, the day when asked for, and the sums.
type fact struct {
	keys []any
	day  string
	sums map[string]*big.Rat
}

// way follows a path through any number of links to its last field.
func (a *Engine) way(r *Resource, path string) (links []*Field, last *Field, owner *Resource) {
	parts := strings.Split(path, ".")
	for i, name := range parts {
		if r == nil {
			return nil, nil, nil
		}
		f := r.fieldOrNil(name)
		if f == nil || f.protected() {
			return nil, nil, nil
		}
		if i == len(parts)-1 {
			return links, f, r
		}
		if f.Ref == "" || f.Any {
			return nil, nil, nil
		}
		links = append(links, f)
		r = a.resource(f.Ref)
	}
	return nil, nil, nil
}

// choices splits a subject into the paths that can lead to it.
func choices(path string) []string {
	out := strings.Split(path, ",")
	for i := range out {
		out[i] = strings.TrimSpace(out[i])
	}
	return out
}

// checkSource gives the first thing that is wrong with a source.
func (a *Engine) checkSource(s Source) error {
	r := a.resource(s.Resource)
	if r == nil || s.Scope != "" && a.config.Views[s.Resource][s.Scope] == nil {
		return fmt.Errorf("needs records and one of their views, not %s %s", s.Resource, s.Scope)
	}
	if s.Date != "" {
		if _, f, _ := a.way(r, s.Date); f == nil || f.Type != "date" {
			return fmt.Errorf("needs a day, not %s", s.Date)
		}
	}
	if len(s.Sums) == 0 {
		return fmt.Errorf("adds up nothing of %s", s.Resource)
	}
	for _, name := range sortedKeys(s.Sums) {
		if f := r.field(strings.TrimPrefix(s.Sums[name], "-")); !ident.MatchString(name) || f == nil || f.Type != "number" && f.Type != "integer" || f.protected() || f.Ref != "" || f.CurrencyField != "" {
			return fmt.Errorf("cannot add up %s", s.Sums[name])
		}
	}
	for _, name := range sortedKeys(s.By) {
		var first *Field
		for _, path := range choices(s.By[name]) {
			_, f, _ := a.way(r, path)
			if first == nil {
				first = f
			}
			if !ident.MatchString(name) || f == nil || f.Type != "string" && f.Type != "integer" || f.Any || f.Ref != first.Ref || f.Type != first.Type {
				return fmt.Errorf("cannot tell records apart by %s", s.By[name])
			}
		}
	}
	for _, name := range sortedKeys(s.Of) {
		_, f, _ := a.way(r, choices(s.By[name])[0])
		if f == nil || f.Ref == "" || a.config.Views[f.Ref][s.Of[name]] == nil {
			return fmt.Errorf("keeps to no view of %s", name)
		}
	}
	return nil
}

// keptTo adds to a question what a source keeps to by itself.
func (a *Engine) keptTo(s *State, src Source, q question) question {
	if len(src.Of) == 0 {
		return q
	}
	only := maps.Clone(q.only)
	if only == nil {
		only = map[string][]any{}
	}
	for name, view := range src.Of {
		_, f, _ := a.way(a.resource(src.Resource), choices(src.By[name])[0])
		in := a.inView(a.resource(f.Ref), view)
		list := []any{}
		for _, x := range a.narrowed(s, f.Ref, view) {
			if asked, ok := q.only[name]; in(x) && (!ok || slices.Contains(asked, any(float64(num(x["id"]))))) {
				list = append(list, float64(num(x["id"])))
			}
		}
		only[name] = list
	}
	q.only = only
	return q
}

// reader reads one path of a stored record.
func (a *Engine) reader(r *Resource, path string, find func(route string, id int) Row) func(Row) any {
	links, last, _ := a.way(r, path)
	return func(x Row) any {
		for _, f := range links {
			if x[f.Key] == nil {
				return nil
			}
			if x = find(f.Ref, num(x[f.Key])); x == nil {
				return nil
			}
		}
		return x[last.Key]
	}
}

// counting works out what one record of a source adds, or nothing.
type counting struct {
	src  Source
	q    question
	test func(Row) bool
	date func(Row) any
	by   []func(Row) any
	only map[string]func(Row) any
	keys map[string]string
	now  string
}

func (a *Engine) counting(src Source, q question, find func(route string, id int) Row) *counting {
	r := a.resource(src.Resource)
	c := &counting{src: src, q: q, only: map[string]func(Row) any{}, keys: map[string]string{}, now: a.day(0)}
	var rules []Condition
	for _, rule := range a.config.Views[src.Resource][src.Scope] {
		values := make([]string, len(rule.Values))
		for i, v := range rule.Values {
			values[i] = a.resolveDay(v)
		}
		rules = append(rules, Condition{r.field(rule.Field).Key, rule.Op, values})
	}
	c.test = func(x Row) bool {
		return !slices.ContainsFunc(rules, func(rule Condition) bool { return !rule.holds(x[rule.Field]) })
	}
	if src.Date != "" {
		c.date = a.reader(r, src.Date, find)
	}
	for _, name := range q.by {
		c.by = append(c.by, a.telling(r, src.By[name], find))
	}
	for name := range q.only {
		c.only[name] = a.telling(r, src.By[name], find)
	}
	for name, key := range src.Sums {
		c.keys[name] = r.field(strings.TrimPrefix(key, "-")).Key
	}
	return c
}

// telling reads a subject. A source that does not know it has none.
func (a *Engine) telling(r *Resource, path string, find func(route string, id int) Row) func(Row) any {
	if path == "" {
		return func(Row) any { return nil }
	}
	var reads []func(Row) any
	for _, path := range choices(path) {
		reads = append(reads, a.reader(r, path, find))
	}
	return func(x Row) any {
		for _, read := range reads {
			if v := read(x); v != nil {
				return v
			}
		}
		return nil
	}
}

func (c *counting) day(x Row) string {
	if c.date != nil {
		if day, _ := c.date(x).(string); day != "" {
			return day
		}
	}
	return c.now
}

// of gives what a record adds, or nil when it does not count.
func (c *counting) of(x Row) *fact {
	if x == nil || !c.test(x) {
		return nil
	}
	day := c.day(x)
	if c.q.from != "" && day < c.q.from || c.q.until != "" && day > c.q.until {
		return nil
	}
	for name, read := range c.only {
		if !slices.Contains(c.q.only[name], read(x)) {
			return nil
		}
	}
	out := &fact{keys: make([]any, len(c.by)), sums: map[string]*big.Rat{}}
	for i, read := range c.by {
		out.keys[i] = read(x)
	}
	if c.q.daily {
		out.day = day
	}
	for name, key := range c.keys {
		n := decimal(x[key])
		if c.src.Sums[name][0] == '-' {
			n = new(big.Rat).Neg(n)
		}
		out.sums[name] = n
	}
	return out
}

// facts adds up a source. Records that stay in PostgreSQL are added up there,
// and what this transaction changed is put right after it.
func (a *Engine) facts(s *State, src Source, q question) []*fact {
	a = a.main()
	q = a.keptTo(s, src, q)
	at := map[string]*fact{}
	var order []string
	add := func(f *fact, sign int64) {
		if f == nil {
			return
		}
		key := string(encode([]any{f.keys, f.day}))
		sum := at[key]
		if sum == nil {
			sum = &fact{f.keys, f.day, map[string]*big.Rat{}}
			at[key] = sum
			order = append(order, key)
		}
		for name, n := range f.sums {
			if sum.sums[name] == nil {
				sum.sums[name] = new(big.Rat)
			}
			sum.sums[name].Add(sum.sums[name], new(big.Rat).Mul(n, big.NewRat(sign, 1)))
		}
	}
	h := s.far(src.Resource)
	if h == nil || !a.factsSQL(src, q, func(f *fact) { add(f, 1) }) {
		c := a.counting(src, q, s.find)
		for _, x := range a.narrowed(s, src.Resource, src.Scope) {
			add(c.of(x), 1)
		}
	} else if s.over != nil || s.touched != nil {
		// A line can move with its document, without a change of its own.
		was, is := a.counting(src, q, s.before), a.counting(src, q, s.find)
		for id := range a.moved(s, src) {
			add(was.of(s.before(src.Resource, id)), -1)
			add(is.of(s.find(src.Resource, id)), 1)
		}
	}
	out := make([]*fact, len(order))
	for i, key := range order {
		out[i] = at[key]
	}
	return out
}

// keptFacts finds totals per day that already hold the answer. They know one
// subject, so a question about two needs the records.
func (a *Engine) keptFacts(src Source, q question) *daily {
	names := slices.Clone(q.by)
	for name := range q.only {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	var sums []string
	for _, key := range src.Sums {
		sums = append(sums, strings.TrimPrefix(key, "-"))
	}
	if src.Date == "" || len(names) > 1 {
		return nil
	}
	if len(names) == 1 {
		if src.By[names[0]] == "" {
			return nil
		}
		return a.stored(src.Resource, src.Scope, src.By[names[0]], src.Date, nil, sums...)
	}
	for _, name := range sortedKeys(src.By) {
		if d := a.stored(src.Resource, src.Scope, src.By[name], src.Date, nil, sums...); d != nil {
			return d
		}
	}
	return nil
}

// factsSQL lets PostgreSQL add up a source, or tells that it cannot.
func (a *Engine) factsSQL(src Source, ask question, add func(*fact)) bool {
	r := a.resource(src.Resource)
	var args []any
	bind := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	var from, day string
	loose := false
	var where, fields []string
	paths := map[string]string{}
	names := sortedKeys(src.Sums)
	if d := a.keptFacts(src, ask); d != nil {
		// What has no day has none here either.
		from, day, loose = a.db.schema+q(d.name)+" x", "x.d", true
		where = append(where, "x.n<>0")
		for _, name := range slices.Concat(ask.by, sortedKeys(ask.only)) {
			paths[name] = "x.k"
		}
		for _, name := range names {
			fields = append(fields, fmt.Sprintf("coalesce(sum(x.s%d),0)::text", d.at(strings.TrimPrefix(src.Sums[name], "-"))))
		}
	} else {
		from = a.db.schema + q(r.Table) + " x"
		joins := map[string]string{}
		sealed := false
		col := func(path string) string {
			links, last, _ := a.way(r, path)
			at, way := "x", ""
			for _, f := range links {
				sealed = sealed || a.sealedField(*f)
				way += "." + f.Name
				if joins[way] == "" {
					to := a.resource(f.Ref)
					joins[way] = "j" + strconv.Itoa(len(joins))
					from += " LEFT JOIN " + a.db.schema + q(to.Table) + " " + joins[way] + " ON " + joins[way] + "." + q(to.prefix()+"_id") + "=" + at + "." + q(f.Name)
				}
				at = joins[way]
			}
			sealed = sealed || a.sealedField(*last)
			return at + "." + q(last.Name)
		}
		for _, name := range slices.Concat(ask.by, sortedKeys(ask.only)) {
			if paths[name] = "NULL"; src.By[name] != "" {
				var from []string
				for _, path := range choices(src.By[name]) {
					from = append(from, col(path))
				}
				if paths[name] = from[0]; len(from) > 1 {
					paths[name] = "coalesce(" + strings.Join(from, ",") + ")"
				}
			}
		}
		if src.Date != "" {
			day = col(src.Date)
			links, last, _ := a.way(r, src.Date)
			loose = last.Optional || slices.ContainsFunc(links, func(f *Field) bool { return f.Optional })
		}
		for _, name := range names {
			fields = append(fields, "coalesce(sum("+col(strings.TrimPrefix(src.Sums[name], "-"))+"::numeric),0)::text")
		}
		for _, rule := range a.config.Views[src.Resource][src.Scope] {
			values := make([]any, len(rule.Values))
			for i, v := range rule.Values {
				values[i] = a.resolveDay(v)
			}
			text, ok := testSQL(*r.field(rule.Field), col(rule.Field), rule.Op, values, bind)
			if !ok {
				return false
			}
			where = append(where, text)
		}
		if sealed {
			return false
		}
	}
	// PostgreSQL refuses a value that no part of the question uses.
	today := sync.OnceValue(func() string { return bind(a.day(0)) + "::text::date" })
	if day == "" {
		day = today()
	}
	// An index on the day serves this, and what has none counts today.
	reach := []string{}
	for _, x := range []struct{ sign, day string }{{">=", ask.from}, {"<=", ask.until}} {
		if x.day != "" {
			reach = append(reach, day+x.sign+bind(x.day)+"::text::date")
		}
	}
	if len(reach) > 0 {
		text := strings.Join(reach, " AND ")
		if now := a.day(0); loose && (ask.from == "" || ask.from <= now) && (ask.until == "" || now <= ask.until) {
			text = "(" + text + " OR " + day + " IS NULL)"
		}
		where = append(where, text)
	}
	for _, name := range sortedKeys(ask.only) {
		either := []string{"false"}
		for _, v := range ask.only[name] {
			if n, ok := v.(float64); v == nil {
				either = append(either, paths[name]+" IS NULL")
			} else if paths[name] == "NULL" {
				continue
			} else if ok {
				either = append(either, paths[name]+"="+bind(strconv.FormatFloat(n, 'f', 0, 64))+"::text::bigint")
			} else {
				either = append(either, paths[name]+"="+bind(fmt.Sprint(v)))
			}
		}
		where = append(where, "("+strings.Join(either, " OR ")+")")
	}
	var group, keys []string
	for _, name := range ask.by {
		keys = append(keys, "to_json("+paths[name]+")")
		if paths[name] != "NULL" {
			group = append(group, paths[name])
		} else {
			keys[len(keys)-1] = "NULL::json"
		}
	}
	when := "NULL::text"
	if ask.daily {
		when = "coalesce(" + day + "," + today() + ")::text"
		group = append(group, "coalesce("+day+","+today()+")")
	}
	query := "SELECT json_build_array(json_build_array(" + strings.Join(keys, ",") + ")," + when + ",json_build_array(" + strings.Join(fields, ",") + "))::text AS body FROM " + from
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	if len(group) > 0 {
		query += " GROUP BY " + strings.Join(group, ",")
	}
	a.query(query, args, func(raw []byte) error {
		var got struct {
			keys []any
			day  *string
			sums []string
		}
		if e := json.Unmarshal(raw, &[]any{&got.keys, &got.day, &got.sums}); e != nil {
			return e
		}
		f := &fact{keys: got.keys, sums: map[string]*big.Rat{}}
		if got.day != nil {
			f.day = *got.day
		}
		for i, name := range names {
			n, ok := new(big.Rat).SetString(got.sums[i])
			if !ok {
				return fmt.Errorf("invalid sum")
			}
			if src.Sums[name][0] == '-' {
				n.Neg(n)
			}
			f.sums[name] = n
		}
		add(f)
		return nil
	})
	return true
}

func daysBetween(from, until string) int {
	x, ok := dated(from)
	y, too := dated(until)
	if !ok || !too {
		return 0
	}
	return int(y.Sub(x) / (24 * time.Hour))
}

// Share is a field that takes its part of an amount. The parts add up to the
// amount to the last cent, whatever the shares are.
type Share struct {
	// Of is what is shared: a field of the document, or one of the line itself
	// that is equal on all lines that share it.
	Of string `json:"of"`
	// By is what a line weighs. With Choose, a field of the document picks one
	// from a list: {"Value": "lcl_value", "Weight": "lcl_weight"}.
	By     string            `json:"by,omitempty"`
	Choose string            `json:"choose,omitempty"`
	From   map[string]string `json:"from,omitempty"`
	// Within makes the lines with equal values share, such as the lines with
	// one product. Most is a field with the highest part a line can take.
	Within []string `json:"within,omitempty"`
	Most   string   `json:"most,omitempty"`
}

func (a *Engine) checkShares() error {
	for i := range a.model {
		r := &a.model[i]
		for _, f := range r.Fields {
			h := f.Share
			if h == nil {
				continue
			}
			bad := func(why string) error { return fmt.Errorf("%s shares %s", f.Name, why) }
			l := a.config.Lines[r.Route]
			if l.Parent == "" || f.Type != "number" || !f.Derived || f.Formula != "" || f.From != "" || f.Follows != "" || f.Default != 0.0 {
				return bad("only as a kept number of a line that starts at zero")
			}
			doc := a.resource(l.Parent)
			amount := func(r *Resource, name string) bool {
				g := r.fieldOrNil(name)
				return countable(g) && g.Ref == "" && !g.protected() && g.Share == nil
			}
			if !amount(doc, h.Of) && !amount(r, h.Of) {
				return bad("needs an amount to share")
			}
			if h.Choose == "" && !amount(r, h.By) || h.Choose != "" && h.By != "" {
				return bad("needs a number to share by")
			}
			if h.Choose != "" {
				g := doc.fieldOrNil(h.Choose)
				if g == nil || len(g.Enum) == 0 || g.protected() || slices.ContainsFunc(g.Enum, func(v string) bool { return !amount(r, h.From[v]) }) {
					return bad("needs a number for each choice")
				}
			}
			if h.Most != "" && !amount(r, h.Most) || slices.ContainsFunc(h.Within, func(name string) bool { return r.fieldOrNil(name) == nil }) {
				return bad("needs fields of its own line")
			}
		}
	}
	return nil
}

// portion divides an amount by weight in whole units of 1/scale. What rounding
// leaves goes to the lines that lost most by it, the first ones first.
func portion(amount *big.Rat, weights, most []*big.Rat, places int) []*big.Rat {
	// An amount that is taken off divides like one that is added.
	if amount.Sign() < 0 {
		out := portion(new(big.Rat).Neg(amount), weights, most, places)
		for i := range out {
			out[i].Neg(out[i])
		}
		return out
	}
	unit := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(places)), nil))
	out, open := make([]*big.Rat, len(weights)), make([]bool, len(weights))
	for i, w := range weights {
		out[i], open[i] = new(big.Rat), w.Sign() > 0
	}
	left, sum := new(big.Rat), new(big.Rat)
	part := func(i int) *big.Rat { return new(big.Rat).Mul(left, new(big.Rat).Quo(weights[i], sum)) }
	// A line that is full leaves the rest to the others.
	for full := true; full; {
		full = false
		left.Mul(amount, unit)
		sum.SetInt64(0)
		for i, w := range weights {
			left.Sub(left, out[i])
			if open[i] {
				sum.Add(sum, w)
			}
		}
		if sum.Sign() == 0 || left.Sign() <= 0 {
			break
		}
		for i := range weights {
			if most == nil || !open[i] {
				continue
			}
			if top := new(big.Rat).Mul(most[i], unit); part(i).Cmp(top) > 0 {
				out[i], open[i], full = top, false, true
			}
		}
	}
	if sum.Sign() > 0 && left.Sign() > 0 {
		var lines []int
		lost, over := make([]*big.Rat, len(weights)), new(big.Rat).Set(left)
		for i := range weights {
			if open[i] {
				n := part(i)
				out[i] = new(big.Rat).SetInt(new(big.Int).Quo(n.Num(), n.Denom()))
				lost[i] = n.Sub(n, out[i])
				over.Sub(over, out[i])
				lines = append(lines, i)
			}
		}
		slices.SortStableFunc(lines, func(x, y int) int { return lost[y].Cmp(lost[x]) })
		for _, i := range lines {
			if one := big.NewRat(1, 1); over.Cmp(one) >= 0 {
				out[i].Add(out[i], one)
				over.Sub(over, one)
			}
		}
	}
	for i := range out {
		out[i].Quo(out[i], unit)
	}
	return out
}

// places is how many decimals a field keeps.
func (f Field) places() int {
	if isMoney(f.Unit) {
		return moneyScale(f.Unit)
	}
	return 6
}

// shareOut divides the amounts of the documents that changed over their lines.
func (a *Engine) shareOut(s *State, all bool) error {
	for i := range a.model {
		for j := range a.model[i].Fields {
			if a.model[i].Fields[j].Share == nil {
				continue
			}
			r, f := a.model[i], a.model[i].Fields[j]
			l := a.config.Lines[r.Route]
			doc, link := a.resource(l.Parent), r.field(l.Link).Key
			ids := map[int]bool{}
			if all || s.touched == nil {
				for x := range a.each(s, doc.Route) {
					ids[num(x["id"])] = true
				}
			} else {
				for id := range s.touched[doc.Route] {
					ids[id] = true
				}
				for id := range s.touched[r.Route] {
					if x := s.find(r.Route, id); x != nil {
						ids[num(x[link])] = true
					}
				}
			}
			for id := range rested(a, s, a.near(s, doc.Route, sortedInts(ids), column{r.Route, link})) {
				if x := s.find(doc.Route, id); x != nil {
					if e := a.shareOne(s, r, f, doc, x); e != nil {
						return e
					}
				}
			}
		}
	}
	return nil
}

// shares tells whether saving a record divides an amount again.
func (a *Engine) shares(route string) bool {
	for _, r := range a.model {
		if (r.Route == route || a.config.Lines[r.Route].Parent == route) && slices.ContainsFunc(r.Fields, func(f Field) bool { return f.Share != nil }) {
			return true
		}
	}
	return false
}

func sortedInts(set map[int]bool) []int {
	out := make([]int, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}
func (a *Engine) shareOne(s *State, r Resource, f Field, doc *Resource, x Row) error {
	h := f.Share
	by := h.By
	if h.Choose != "" {
		by = h.From[fmt.Sprint(x[doc.field(h.Choose).Key])]
	}
	groups, order := map[string][]Row{}, []string{}
	for _, line := range a.lineRows(*s, r.Route, num(x["id"])) {
		var same []any
		for _, name := range h.Within {
			same = append(same, line[r.field(name).Key])
		}
		key := string(encode(same))
		if groups[key] == nil {
			order = append(order, key)
		}
		groups[key] = append(groups[key], line)
	}
	for _, key := range order {
		lines := groups[key]
		amount := decimal(nil)
		if g := doc.fieldOrNil(h.Of); g != nil {
			amount = decimal(x[g.Key])
		} else {
			amount = decimal(lines[0][r.field(h.Of).Key])
		}
		weights, most := make([]*big.Rat, len(lines)), []*big.Rat(nil)
		for i, line := range lines {
			weights[i] = decimal(line[r.field(by).Key])
			if h.Most != "" {
				most = append(most, decimal(line[r.field(h.Most).Key]))
			}
		}
		// An amount in the currency of the document rounds like that currency.
		in := a.in(r, f, lines[0])
		for i, part := range portion(amount, weights, most, in.places()) {
			n := in.round(part)
			if lines[i][f.Key] == n {
				continue
			}
			before := maps.Clone(lines[i])
			line := s.edit(r.Route, num(before["id"]))
			line[f.Key] = n
			if _, e := a.calculate(s, r, line); e != nil {
				return e
			}
			a.touch(r, line)
			if e := a.carry(s, r, before, line); e != nil {
				return e
			}
		}
	}
	return nil
}
