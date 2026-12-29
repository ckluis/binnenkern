package binnenkern

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/language"
	"golang.org/x/text/message"
	"golang.org/x/text/number"
)

// A report that somebody builds is an address, like a list is. on names the
// records, and where, scope and q narrow them as they do on their list. by
// puts them in groups, twice at most, and sum says what to work out for each
// group. So a report can be shared, saved and put on a dashboard, and it always
// counts only what the person who reads it can see.
//
//	on=orders&by=sor_booked:month&by=sor_status&sum=sor_amount:sum
// A sum can also be worked out from others, see calculations.go.
//
//	on=tasks&by=tsk_tem_fk&sum=tsk_begun..tsk_ended:med&dated=tsk_ended&period=lastQuarter

const (
	mostSums = 6
	// mostGroups is how many groups are worked out. A report with more shows the
	// largest, and its totals still count them all.
	mostGroups = 10000
	// mostSeries is how many colors people can tell apart.
	mostSeries = 8
)

var errReport = errors.New("this report uses something that no longer exists or that you cannot see")

// reportBy is one way to put records in groups.
type reportBy struct {
	Path, Step, Label string
	f                 *Field
	// link is the field that leads to the record with f, or nil.
	link *Field
	to   *Resource
}

// reportSum is one number for each group.
type reportSum struct {
	Key, How, Label, Unit string
	f, until              *Field
	// part is its place in what is gathered. A calculation has none, and works
	// with several.
	part int
	calc *reportCalc
}

// adds tells whether the numbers of the groups add up to the total.
func (m reportSum) adds() bool { return m.How == "count" || m.How == "sum" }

// watches lists the records whose changes can change the answer.
func (p *reportAsk) watches() []string {
	out := []string{p.r.Route}
	for _, b := range p.by {
		if b.link != nil {
			out = append(out, b.link.Ref)
		}
		if b.f.Ref != "" {
			out = append(out, b.f.Ref)
		}
	}
	if l := p.a.config.Lines[p.r.Route]; l.Parent != "" {
		out = append(out, l.Parent)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

type reportAsk struct {
	a    *Engine
	r    *Resource
	v    *view
	by   []reportBy
	sums []reportSum
	// parts are the numbers to gather, for the sums and for calculations.
	parts []reportSum
	dated string
	// period is what the address says, such as thisMonth.
	period, compare, chart, sort string
	limit                        int
}

// reportHows are the ways to work out a number, for each kind of field.
var reportHows = map[string][][2]string{
	"number": {{"sum", "Total"}, {"avg", "Average"}, {"med", "Median"}, {"min", "Lowest"}, {"max", "Highest"}},
	"days":   {{"avg", "Average"}, {"med", "Median"}, {"min", "Shortest"}, {"max", "Longest"}, {"sum", "Total"}},
	"yesno":  {{"share", "Share"}},
	"link":   {{"unique", "Different"}},
}
var reportSteps = [][2]string{{"day", "Day"}, {"week", "Week"}, {"month", "Month"}, {"quarter", "Quarter"}, {"year", "Year"}}

func howLabel(kind, how string) string {
	for _, pair := range reportHows[kind] {
		if pair[0] == how {
			return pair[1]
		}
	}
	return ""
}

// reportable gives the records that a caller can report on, or nil. Lines are
// counted by whoever opens their documents.
func (a *Engine) reportable(route string) *Resource {
	r := a.resource(route)
	if r == nil || slices.Contains(a.internal(), route) || slices.Contains(a.config.Singles, route) {
		return nil
	}
	at := route
	if l := a.config.Lines[route]; l.Parent != "" {
		at = l.Parent
	}
	if also := a.config.Presentation[at].Page; !a.opens(at) && (also == "" || !a.opens(also)) {
		return nil
	}
	return r
}

// reportField leaves out what a report may not show to everybody who sees the
// record, and what says nothing in a group.
func reportField(f *Field) bool {
	return f != nil && f.Key != "version" && !f.Private && !f.historyExcluded() && !f.Any && f.Many == ""
}
func dividing(f *Field) bool {
	return reportField(f) && f.Key != "id" && slices.Contains([]string{"link", "choice", "yesno", "date", "text"}, f.kind())
}

// adding up amounts in several currencies needs their worth in one.
func (r *Resource) amount(f *Field) *Field {
	if !reportField(f) || !numeric(f) || f.Key == "id" {
		return nil
	}
	if f.CurrencyField == "" {
		return f
	}
	if home := r.fieldOrNil(f.Home); reportField(home) && numeric(home) {
		return home
	}
	return nil
}

func (a *Engine) readBy(r *Resource, text string) (reportBy, bool) {
	path, step, _ := strings.Cut(text, ":")
	own, next, linked := strings.Cut(path, ".")
	b := reportBy{Path: path, f: r.field(own)}
	if !dividing(b.f) {
		return b, false
	}
	b.Label = b.f.Label
	if linked {
		if b.link, b.to = b.f, a.resource(b.f.Ref); b.link.Ref == "" || b.link.Managed || b.to == nil {
			return b, false
		}
		if b.f = b.to.field(next); !dividing(b.f) {
			return b, false
		}
		b.Label += " · " + strings.ToLower(b.f.Label[:1]) + b.f.Label[1:]
	}
	if b.f.kind() == "date" {
		b.Step = cmp.Or(step, "month")
		return b, slices.ContainsFunc(reportSteps, func(s [2]string) bool { return s[0] == b.Step })
	}
	return b, step == ""
}

func (a *Engine) readSum(r *Resource, text string) (reportSum, bool) {
	if text == "count" {
		return reportSum{Key: text, How: text, Label: r.plural()}, true
	}
	name, how, _ := strings.Cut(text, ":")
	m := reportSum{Key: text, How: how}
	if from, until, days := strings.Cut(name, ".."); days {
		m.f, m.until = r.field(from), r.field(until)
		if !reportField(m.f) || !reportField(m.until) || m.f.kind() != "date" || m.until.kind() != "date" || howLabel("days", how) == "" {
			return m, false
		}
		m.Unit, m.Label = "days", a.sayWith(howLabel("days", how)+" days from {1} to {2}", dayName(m.f), dayName(m.until))
		return m, true
	}
	f := r.field(name)
	if !reportField(f) {
		return m, false
	}
	switch kind := f.kind(); kind {
	case "number":
		if m.f = r.amount(f); m.f == nil || howLabel(kind, how) == "" {
			return m, false
		}
		m.Unit, m.Label = m.f.Unit, a.sayWith(howLabel(kind, how)+" {1}", lowerFirst(f.Label))
		if how == "sum" && strings.HasPrefix(f.Label, a.say("Total")) {
			m.Label = f.Label
		}
	case "yesno":
		if m.f = f; how != "share" {
			return m, false
		}
		m.Unit, m.Label = "%", a.sayWith("Share {1}", lowerFirst(f.Label))
	case "link":
		if m.f = f; how != "unique" {
			return m, false
		}
		m.Label = a.sayWith("Different {1}", lowerFirst(a.behind(f)))
	default:
		return m, false
	}
	return m, true
}

// behind names the records behind a link, such as customers.
func (a *Engine) behind(f *Field) string {
	if to := a.resource(f.Ref); to != nil {
		return to.plural()
	}
	return f.Label
}

// dayName says Started on as started, so two of them read well in a row.
func dayName(f *Field) string { return lowerFirst(strings.TrimSuffix(f.Label, " on")) }

func upperFirst(s string) string {
	first, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return s
	}
	return string(unicode.ToUpper(first)) + s[size:]
}

// lowerFirst leaves a word in capitals, such as ARR, as it is.
func lowerFirst(s string) string {
	word, _, _ := strings.Cut(s, " ")
	if word == strings.ToUpper(word) {
		return s
	}
	first, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToLower(first)) + s[size:]
}

// readReport reads the address of a report.
func (a *Engine) readReport(ask url.Values, cache map[string][]Row) (*reportAsk, error) {
	r := a.reportable(ask.Get("on"))
	if r == nil || a.namesHidden(ask) {
		return nil, errReport
	}
	if cache == nil {
		cache = map[string][]Row{}
	}
	p := &reportAsk{a: a, r: r, dated: ask.Get("dated"), period: ask.Get("period"), compare: ask.Get("compare"), chart: ask.Get("chart"), sort: ask.Get("sort"), limit: parseID(ask.Get("limit"))}
	args := url.Values{"where": ask["where"], "scope": ask["scope"], "q": ask["q"]}
	if scope := ask.Get("scope"); scope != "" && (a.config.Views[r.Route][scope] == nil || !a.tells(r.Route, scope)) {
		return nil, errReport
	}
	p.v = &view{a: a, path: "/" + r.Route, args: args, cache: cache}
	if _, e := p.v.filters(r); e != nil {
		return nil, errReport
	}
	for _, text := range ask["by"] {
		if text == "" {
			continue
		}
		b, ok := a.readBy(r, text)
		if !ok || len(p.by) == 2 || len(p.by) == 1 && p.by[0].Path == b.Path && p.by[0].Step == b.Step {
			return nil, errReport
		}
		p.by = append(p.by, b)
	}
	for _, text := range ask["sum"] {
		if text == "" || slices.ContainsFunc(p.sums, func(m reportSum) bool { return m.Key == text }) {
			continue
		}
		if len(p.sums) == mostSums {
			return nil, errReport
		}
		if strings.HasPrefix(text, "=") {
			m, e := p.calc(text)
			if e != nil {
				return nil, e
			}
			p.sums = append(p.sums, m)
		} else if i := p.part(text); i >= 0 {
			p.sums = append(p.sums, p.parts[i])
		} else {
			return nil, errReport
		}
	}
	if len(p.sums) == 0 {
		p.sums = []reportSum{p.parts[p.part("count")]}
	}
	if p.dated != "" {
		f, _ := a.path(r, p.dated)
		if !reportField(f) || f.kind() != "date" {
			return nil, errReport
		}
	}
	if p.period != "" {
		if _, _, ok := a.span(a.moving(p.period)); !ok || p.dated == "" {
			return nil, errReport
		}
		args.Set("dateField", p.dated)
		args.Set("period", a.moving(p.period))
	}
	if p.compare != "" && p.compare != "prior" && p.compare != "year" || p.chart != "" && !slices.ContainsFunc(reportCharts, func(c [2]string) bool { return c[0] == p.chart }) || p.limit < 0 {
		return nil, errReport
	}
	if key := strings.TrimPrefix(p.sort, "-"); key != "" && key != "name" && !slices.ContainsFunc(p.sums, func(m reportSum) bool { return m.Key == key }) {
		return nil, errReport
	}
	return p, nil
}

// noGroup is the key of the records without a value.
const noGroup = "\x00"

// spotOf is a place in the table. A total has no group on that side.
type spotOf struct {
	level int
	a, b  string
}

const (
	eachBoth = iota
	eachFirst
	eachSecond
	inAll
)

// gathered is what was worked out about the records of one place.
type gathered struct {
	n  int
	of []gatheredSum
	// rest tells that these are the groups that are left out together, so only
	// what adds up is known.
	rest bool
}
type gatheredSum struct {
	count          int
	sum            *big.Rat
	low, high, mid *big.Rat
	all            []*big.Rat
	seen           map[string]bool
}

type gatheredAll struct {
	at map[spotOf]*gathered
	// first is how many groups there are, also those that are left out.
	first, second int
}

// bucket is the first day of the week, month, quarter or year of a day.
func (a *Engine) bucket(day, step string) string {
	d, ok := dated(day)
	if !ok {
		return noGroup
	}
	fiscal := max(1, a.config.FiscalStart)
	switch step {
	case "week":
		return weekOf(day)
	case "month":
		d = d.AddDate(0, 0, 1-d.Day())
	case "quarter":
		d = time.Date(d.Year(), d.Month()-time.Month((int(d.Month())-fiscal+12)%3), 1, 0, 0, 0, 0, time.UTC)
	case "year":
		d = time.Date(d.Year(), d.Month()-time.Month((int(d.Month())-fiscal+12)%12), 1, 0, 0, 0, 0, time.UTC)
	}
	return dayText(d)
}

// bucketSQL is bucket in PostgreSQL.
func (a *Engine) bucketSQL(expr, step string) string {
	fiscal := max(1, a.config.FiscalStart)
	switch step {
	case "week":
		expr = "date_trunc('week'," + expr + ")"
	case "month":
		expr = "date_trunc('month'," + expr + ")"
	case "quarter", "year":
		n := map[string]int{"quarter": 3, "year": 12}[step]
		expr = fmt.Sprintf("(date_trunc('month',%s)-make_interval(months=>(extract(month from %s)::int-%d+12)%%%d))", expr, expr, fiscal, n)
	}
	return "to_char(" + expr + ",'YYYY-MM-DD')"
}

// after is the first day of a later bucket.
func after(day, step string, n int) string {
	d, _ := dated(day)
	switch step {
	case "day":
		return dayText(d.AddDate(0, 0, n))
	case "week":
		return dayText(d.AddDate(0, 0, 7*n))
	case "quarter":
		n *= 3
	case "year":
		n *= 12
	}
	return dayText(d.AddDate(0, n, 0))
}

// bucketsBetween counts the buckets between two first days.
func bucketsBetween(from, day, step string) int {
	x, _ := dated(from)
	y, _ := dated(day)
	months := (y.Year()-x.Year())*12 + int(y.Month()) - int(x.Month())
	switch step {
	case "day":
		return daysBetween(from, day)
	case "week":
		return daysBetween(from, day) / 7
	case "quarter":
		return months / 3
	case "year":
		return months / 12
	}
	return months
}

// gather works out the report. A long list is added up by PostgreSQL, from its
// stored totals when they answer the question, and a short one here.
func (p *reportAsk) gather() (*gatheredAll, error) {
	rows, e := p.v.chosen(p.r)
	if e != nil {
		return nil, errReport
	}
	if l, ok := rows.(*list); ok && !l.read {
		if text, args, ok := p.question(l); ok {
			return p.answered(l, text, args)
		}
	}
	return p.addUp(rowsOf(rows)), nil
}

// reading gives the value of a path for a record in memory.
func (p *reportAsk) reading(b reportBy) func(Row) string {
	own := b.f
	if b.link != nil {
		own = b.link
	}
	return func(x Row) string {
		value := x[own.Name]
		if b.link != nil {
			value = p.a.state.find(b.to.Route, num(value))[b.f.Key]
		}
		if value == nil {
			return noGroup
		}
		if b.Step != "" {
			return p.a.bucket(plain(value), b.Step)
		}
		return plain(value)
	}
}
func (p *reportAsk) addUp(rows []Row) *gatheredAll {
	out := &gatheredAll{at: map[spotOf]*gathered{{level: inAll}: {of: make([]gatheredSum, len(p.parts))}}}
	var keys []func(Row) string
	for _, b := range p.by {
		keys = append(keys, p.reading(b))
	}
	for _, x := range rows {
		spots := []spotOf{{level: inAll}}
		if len(keys) > 0 {
			first := keys[0](x)
			spots = append(spots, spotOf{level: eachFirst, a: first})
			if len(keys) > 1 {
				second := keys[1](x)
				spots = append(spots, spotOf{level: eachSecond, b: second}, spotOf{a: first, b: second})
			}
		}
		values := make([]*big.Rat, len(p.parts))
		for i, m := range p.parts {
			switch {
			case m.f == nil || x[m.f.Name] == nil:
			case m.until != nil:
				if until := x[m.until.Name]; until != nil {
					values[i] = big.NewRat(int64(daysBetween(plain(x[m.f.Name]), plain(until))), 1)
				}
			case m.How == "share":
				values[i] = new(big.Rat)
				if x[m.f.Name] == true {
					values[i].SetInt64(1)
				}
			case m.How != "unique":
				values[i] = decimal(x[m.f.Name])
			}
		}
		for _, at := range spots {
			g := out.at[at]
			if g == nil {
				g = &gathered{of: make([]gatheredSum, len(p.parts))}
				out.at[at] = g
				if at.level == eachFirst {
					out.first++
				} else if at.level == eachSecond {
					out.second++
				}
			}
			g.n++
			for i, m := range p.parts {
				s := &g.of[i]
				if m.How == "unique" {
					if value := x[m.f.Name]; value != nil && !s.seen[plain(value)] {
						if s.seen == nil {
							s.seen = map[string]bool{}
						}
						s.seen[plain(value)] = true
						s.count++
					}
					continue
				}
				n := values[i]
				if n == nil {
					continue
				}
				if s.count++; s.sum == nil {
					s.sum = new(big.Rat)
				}
				s.sum.Add(s.sum, n)
				if s.low == nil || n.Cmp(s.low) < 0 {
					s.low = n
				}
				if s.high == nil || n.Cmp(s.high) > 0 {
					s.high = n
				}
				if m.How == "med" {
					s.all = append(s.all, n)
				}
			}
		}
	}
	for _, g := range out.at {
		for i := range g.of {
			if s := &g.of[i]; len(s.all) > 0 {
				slices.SortFunc(s.all, (*big.Rat).Cmp)
				s.mid = new(big.Rat).Add(s.all[(len(s.all)-1)/2], s.all[len(s.all)/2])
				s.mid.Quo(s.mid, big.NewRat(2, 1))
				s.all = nil
			}
		}
	}
	return out
}

// sorted is the number that puts the groups in order.
func (p *reportAsk) sorted() int {
	key := strings.TrimPrefix(p.sort, "-")
	return max(0, slices.IndexFunc(p.sums, func(m reportSum) bool { return m.Key == key }))
}

// question writes the report in SQL, or tells that PostgreSQL cannot answer
// it. The stored totals of a list are smaller than the list itself.
func (p *reportAsk) question(l *list) (string, []any, bool) {
	l = l.with()
	from, keys, values, more, ok := p.fromStored(l)
	if !ok {
		if from, keys, values, ok = p.fromRecords(l); !ok {
			return "", nil, false
		}
	}
	head, sets, level := "", "()", "3"
	switch len(keys) {
	case 1:
		sets, level = "(ka),()", "CASE grouping(ka) WHEN 0 THEN 1 ELSE 3 END"
	case 2:
		sets, level = "(ka,kb),(ka),(kb),()", "grouping(ka,kb)"
	}
	count := "count(*)"
	if more {
		count = "coalesce(sum(n),0)"
	}
	order, cols, picked := count, "", ""
	ranks := make([]string, len(p.parts))
	for i, m := range p.parts {
		c, one, sorted := "", "m"+strconv.Itoa(i), ""
		switch m.How {
		case "count":
			c, sorted = "NULL,NULL", count
		case "unique":
			c = "count(DISTINCT " + one + ")::text,NULL"
			sorted = "count(DISTINCT " + one + ")"
		case "min", "max":
			c, sorted = "NULL,"+m.How+"("+one+")::text", m.How+"("+one+")"
		case "med":
			// The middle one, or half of the two in the middle.
			sorted = "(percentile_disc(0.5) WITHIN GROUP (ORDER BY " + one + ")+percentile_disc(0.5) WITHIN GROUP (ORDER BY " + one + " DESC))/2.0"
			c = "NULL,(" + sorted + ")::text"
		default:
			many := "count(" + one + ")"
			if more {
				many = "coalesce(sum(c" + strconv.Itoa(i) + "),0)"
			}
			c, sorted = many+"::text,sum("+one+")::text", "sum("+one+")"
			if m.How != "sum" {
				sorted += "/nullif(" + many + ",0)"
			}
		}
		cols += fmt.Sprintf(",json_build_array(%s) AS o%d", c, i)
		picked += fmt.Sprintf(",z.o%d", i)
		if ranks[i] = sorted; m.How == "sum" {
			ranks[i] = "coalesce(" + sorted + ",0)"
		}
	}
	if m := p.sums[p.sorted()]; m.calc == nil {
		order = ranks[m.part]
	} else if !m.calc.wholes() {
		order = m.calc.rankSQL(m.calc.x, ranks)
	}
	for i := range 2 {
		name := string(rune('a' + i))
		if i < len(keys) {
			head += ",k" + name
		} else {
			head += ",NULL::text AS k" + name
		}
	}
	inner := "SELECT " + strings.Join(slices.Concat(keys, values), ",") + from
	if len(keys)+len(values) == 0 {
		inner = "SELECT 1 AS one" + from
	}
	text := " FROM (SELECT json_build_array(z.g,z.ka,z.kb,z.n::text,z.many" + picked + ") AS body FROM (SELECT y.*,row_number() OVER (PARTITION BY g ORDER BY rank DESC NULLS LAST,ka,kb) AS place,count(*) OVER (PARTITION BY g) AS many FROM (SELECT " + level + " AS g" + head + "," + count + " AS n" + cols + "," + order + " AS rank FROM (" + inner + ") x GROUP BY GROUPING SETS (" + sets + ")"
	if more {
		text += " HAVING coalesce(sum(n),0)<>0"
	}
	return text + ") y) z WHERE z.place<=" + strconv.Itoa(mostGroups) + ") w", l.args, true
}

// fromRecords reads the list itself.
func (p *reportAsk) fromRecords(l *list) (from string, keys, values []string, ok bool) {
	joins := ""
	for i, b := range p.by {
		expr := "t." + q(b.f.Name)
		if b.link != nil {
			if !l.plain(*b.link) {
				return "", nil, nil, false
			}
			o := "g" + strconv.Itoa(i)
			joins += " LEFT JOIN " + l.h.a.db.schema + q(b.to.Table) + " " + o + " ON " + o + "." + q(b.to.prefix()+"_id") + "=t." + q(b.link.Name)
			if p.a.policy != nil {
				if owner := p.a.ownerSQL(b.to, o, l.bind); owner != "" {
					joins += " AND (" + owner + ")"
				}
			}
			expr = o + "." + q(b.f.Name)
		}
		if !l.plain(*b.f) {
			return "", nil, nil, false
		}
		if b.Step != "" {
			expr = p.a.bucketSQL(expr, b.Step)
		}
		keys = append(keys, "("+expr+")::text AS k"+string(rune('a'+i)))
	}
	for i, m := range p.parts {
		if m.f == nil {
			continue
		}
		if !l.plain(*m.f) || m.until != nil && !l.plain(*m.until) {
			return "", nil, nil, false
		}
		expr := "t." + q(m.f.Name)
		switch {
		case m.until != nil:
			expr = "(t." + q(m.until.Name) + "-" + expr + ")"
		case m.How == "share":
			expr = "(" + expr + ")::int"
		}
		values = append(values, expr+" AS m"+strconv.Itoa(i))
	}
	return " FROM " + l.h.a.db.schema + q(l.r.Table) + " t" + joins + " WHERE " + l.where(), keys, values, true
}

// fromStored reads the totals per day that the framework keeps for reports and
// statements. They count all records of a view, so they only serve a caller
// who sees them all, and a report that narrows by nothing but the day.
func (p *reportAsk) fromStored(l *list) (from string, keys, values []string, more, ok bool) {
	none := func() (string, []string, []string, bool, bool) { return "", nil, nil, false, false }
	if len(p.v.args["where"]) > 0 && !slices.Equal(p.v.args["where"], []string{""}) || strings.TrimSpace(p.v.args.Get("q")) != "" {
		return none()
	}
	whole := func(r *Resource) bool {
		return p.a.policy == nil || p.a.ownerSQL(r, "x", func(any) string { return "" }) == ""
	}
	if !whole(p.r) {
		return none()
	}
	group, date := "", p.dated
	if p.period == "" {
		date = ""
	}
	for _, b := range p.by {
		if b.to != nil && !whole(b.to) {
			return none()
		}
		if b.Step != "" {
			if date != "" && date != b.Path {
				return none()
			}
			date = b.Path
		} else {
			if group != "" || b.f.Type != "string" && b.f.Type != "integer" {
				return none()
			}
			group = b.Path
		}
	}
	var sums []string
	for _, m := range p.parts {
		switch m.How {
		case "count":
		case "sum", "avg":
			if m.until != nil {
				return none()
			}
			if p.a.partly(*m.f) {
				return none()
			}
			sums = append(sums, m.f.Name)
		default:
			return none()
		}
	}
	main := p.a.main()
	rules := string(encode(main.config.Views[p.r.Route][p.v.args.Get("scope")]))
	var kept *daily
	for _, d := range main.adds {
		if d.Route != p.r.Route || string(encode(d.Rules)) != rules || len(d.Apart) > 0 || date != "" && d.Date != date {
			continue
		}
		if d.Group != group && (group != "" || strings.Contains(d.Group, ",")) || slices.ContainsFunc(sums, func(s string) bool { return d.at(s) < 0 }) {
			continue
		}
		if kept = d; d.Group == group {
			break
		}
	}
	if kept == nil {
		return none()
	}
	where := " WHERE x.n<>0"
	if p.period != "" {
		first, last, _ := p.a.span(p.a.moving(p.v.args.Get("period")))
		for _, side := range [][2]string{{">=", first}, {"<=", last}} {
			if side[1] != "" {
				where += " AND x.d" + side[0] + l.bind(side[1]) + "::text::date"
			}
		}
	}
	for i, b := range p.by {
		expr := "x.k::text"
		if b.Step != "" {
			expr = p.a.bucketSQL("x.d", b.Step)
		}
		keys = append(keys, expr+" AS k"+string(rune('a'+i)))
	}
	values = []string{"x.n"}
	for i, m := range p.parts {
		if m.f != nil {
			at := strconv.Itoa(kept.at(m.f.Name))
			values = append(values, fmt.Sprintf("x.s%s AS m%d,x.c%s AS c%d", at, i, at, i))
		}
	}
	return " FROM " + main.db.schema + q(kept.name) + " x" + where, keys, values, true, true
}

func (p *reportAsk) answered(l *list, text string, args []any) (*gatheredAll, error) {
	c := l.with()
	c.args = args
	body := c.answer("json_agg(w.body)", text)
	out := &gatheredAll{at: map[spotOf]*gathered{}}
	if body != "" {
		var got [][]any
		if e := json.Unmarshal([]byte(body), &got); e != nil {
			return nil, e
		}
		for _, x := range got {
			at := spotOf{level: num(x[0])}
			key := func(v any) string {
				if text, ok := v.(string); ok {
					return text
				}
				return noGroup
			}
			switch at.level {
			case eachBoth:
				at.a, at.b = key(x[1]), key(x[2])
			case eachFirst:
				at.a, out.first = key(x[1]), num(x[4])
			case eachSecond:
				at.b, out.second = key(x[2]), num(x[4])
			}
			n, _ := x[3].(string)
			g := &gathered{n: parseID(n), of: make([]gatheredSum, len(p.parts))}
			for i, m := range p.parts {
				pair, _ := x[5+i].([]any)
				if len(pair) != 2 {
					continue
				}
				count, _ := pair[0].(string)
				g.of[i].count = parseID(count)
				value, ok := pair[1].(string)
				if !ok {
					continue
				}
				n, ok := new(big.Rat).SetString(value)
				if !ok {
					return nil, fmt.Errorf("invalid total %q", value)
				}
				switch m.How {
				case "min":
					g.of[i].low = n
				case "max":
					g.of[i].high = n
				case "med":
					g.of[i].mid = n
				default:
					g.of[i].sum = n
				}
			}
			out.at[at] = g
		}
	}
	if all := (spotOf{level: inAll}); out.at[all] == nil {
		out.at[all] = &gathered{of: make([]gatheredSum, len(p.parts))}
	}
	return out, nil
}

// reportValue is a number and the way people read it.
type reportValue struct {
	Number any    `json:"number"`
	Text   string `json:"text"`
}

// reportGroup is a row of a report, or one of its series.
type reportGroup struct {
	Key   any    `json:"key"`
	Label string `json:"label"`
	// Short is the label below a chart.
	Short string `json:"-"`
	// Href is the list of the records in this group, when the reader opens it.
	Href   string        `json:"href,omitempty"`
	Values []reportValue `json:"values"`
	// Cells has the first number for each series.
	Cells  []reportValue `json:"cells,omitempty"`
	Before []reportValue `json:"before,omitempty"`
	Change []reportValue `json:"change,omitempty"`
	// Rest gathers the groups that are left out.
	Rest bool `json:"rest,omitempty"`
	key  string
}
type reportHead struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Unit  string `json:"unit,omitempty"`
	Adds  bool   `json:"-"`
}

// reportAnswer is a report worked out for one reader.
type reportAnswer struct {
	On     string        `json:"on"`
	Label  string        `json:"label"`
	Title  string        `json:"title"`
	By     []reportHead  `json:"by"`
	Sums   []reportHead  `json:"sums"`
	Rows   []reportGroup `json:"rows"`
	Series []reportGroup `json:"series,omitempty"`
	Total  reportGroup   `json:"total"`
	// Count is the number of records, and Groups that of all groups.
	Count  int    `json:"count"`
	Groups int    `json:"groups"`
	Chart  string `json:"chart"`
	// Period and Against say what is counted and what it is compared with.
	Period  string `json:"period,omitempty"`
	Against string `json:"against,omitempty"`
	// Part tells that the period still runs, so both sides count as many days.
	Part bool   `json:"part,omitempty"`
	Href string `json:"href,omitempty"`
	// Over tells that a series is left out because there are too many.
	Over  int  `json:"over,omitempty"`
	Timed bool `json:"-"`
	ask   *reportAsk
}

// reportText writes a number for people. Exact keeps the cents.
func (a *Engine) reportText(unit string, value any, exact bool) string {
	n, ok := value.(float64)
	if !ok {
		return "—"
	}
	switch {
	case isMoney(unit) && exact:
		return a.exact(unit, n)
	case isMoney(unit):
		return a.display(unit, n)
	}
	most := 2
	if unit == "%" || unit == "days" {
		most = 1
	}
	text := message.NewPrinter(language.Make(a.execution().Locale)).Sprintf("%v", number.Decimal(n, number.MaxFractionDigits(most)))
	switch unit {
	case "", "days":
		return text
	case "%":
		return text + "%"
	}
	return text + " " + unit
}

// groupName names a group, in full and for below a chart.
func (p *reportAsk) groupName(b reportBy, key string) (string, string) {
	if key == noGroup {
		return p.a.sayWith("Without {1}", lowerFirst(b.Label)), p.a.say("None")
	}
	d, _ := dated(key)
	switch b.Step {
	case "":
	case "day":
		return p.a.readableDay(key), p.a.when(d, "Jan 2")
	case "week":
		return p.a.sayWith("Week of {1}", p.a.readableDay(key)), p.a.when(d, "Jan 2")
	case "month":
		short := p.a.when(d, "Jan")
		if d.Month() == 1 {
			short = p.a.when(d, "Jan 2006")
		}
		return p.a.when(d, "January 2006"), short
	case "quarter":
		text := p.a.periodName(p.a.quarterAt(d, 0))
		return text, text
	case "year":
		return p.a.quarterAt(d, 0)[:4], p.a.quarterAt(d, 0)[:4]
	}
	text := ""
	switch b.f.kind() {
	case "link":
		text = p.v.cell(*b.f, Row{b.f.Name: float64(parseID(key))})
	case "yesno":
		text = p.v.cell(*b.f, Row{b.f.Name: key == "true"})
	case "choice":
		text = p.a.word(key)
	default:
		text = key
	}
	if strings.TrimSpace(text) == "" {
		text = p.a.sayWith("Without {1}", lowerFirst(b.Label))
	}
	return text, text
}

// condition narrows a list to one group.
func (p *reportAsk) condition(b reportBy, key string) string {
	switch {
	case key == noGroup:
		return b.Path + ":missing"
	case b.Step == "":
		return b.Path + ":eq:" + key
	}
	d, _ := dated(key)
	switch b.Step {
	case "month":
		return b.Path + ":in:" + d.Format("2006-01")
	case "quarter":
		return b.Path + ":in:" + p.a.quarterAt(d, 0)
	case "year":
		return b.Path + ":in:" + p.a.quarterAt(d, 0)[:4]
	}
	return b.Path + ":in:" + key + ".." + shift(after(key, b.Step, 1), -1)
}

// records is the list of the records behind a part of the report. It is empty
// when the reader has no page with that list.
func (p *reportAsk) records(conditions ...string) string {
	if !p.a.opens(p.r.Route) || p.a.isLine(p.r.Route) || !p.a.hasPage(p.r.Route, "index.html") && !isOwnList(p.r.Route) {
		return ""
	}
	args := url.Values{"scope": p.v.args["scope"], "q": p.v.args["q"]}
	for _, text := range p.v.args["where"] {
		// Two values of one field widen a list, so the group takes its place.
		field, op, _ := strings.Cut(text, ":")
		if !strings.HasPrefix(op, "eq:") || !slices.ContainsFunc(conditions, func(c string) bool { return strings.HasPrefix(c, field+":") }) {
			args.Add("where", text)
		}
	}
	if p.period != "" {
		args.Add("where", p.dated+":in:"+p.period)
	}
	for _, c := range conditions {
		if len(c) > 200 {
			return ""
		}
		args.Add("where", c)
	}
	return address("/"+p.r.Route, args)
}

// earlier is the same report about the period to compare with.
func (p *reportAsk) earlier() (*reportAsk, string, bool) {
	if p.compare == "" || p.period == "" {
		return nil, "", false
	}
	from, until, part, ok := p.a.beside(p.a.moving(p.period), p.compare)
	if !ok {
		return nil, "", false
	}
	old := *p
	args := url.Values{}
	for k, list := range p.v.args {
		args[k] = list
	}
	args.Set("period", from+".."+until)
	old.v = &view{a: p.a, path: p.v.path, args: args, cache: p.v.cache, outward: p.v.outward}
	return &old, from, part
}

// ask works a report out for the caller.
func (p *reportAsk) work() (*reportAnswer, error) {
	got, e := p.gather()
	if e != nil {
		return nil, e
	}
	out := &reportAnswer{On: p.r.Route, Label: p.r.plural(), Title: p.title(), Rows: []reportGroup{}, By: []reportHead{}, Href: p.records(), ask: p}
	for _, b := range p.by {
		out.By = append(out.By, reportHead{Key: strings.TrimSuffix(b.Path+":"+b.Step, ":"), Label: b.Label})
	}
	for _, m := range p.sums {
		out.Sums = append(out.Sums, reportHead{Key: m.Key, Label: m.Label, Unit: m.Unit, Adds: m.adds()})
	}
	if p.period != "" {
		out.Period = p.a.spanName(p.period)
	}
	old, oldFrom, part := p.earlier()
	var before *gatheredAll
	if old != nil {
		if before, e = old.gather(); e != nil {
			return nil, e
		}
		out.Against, out.Part = p.a.periodName(old.v.args.Get("period")), part
	}
	all := got.at[spotOf{level: inAll}]
	out.Count, out.Groups = all.n, got.first
	out.Total = p.group(all, all, spotOf{level: inAll}, p.a.say("Total"))
	var then *gathered
	if before != nil {
		then = before.at[spotOf{level: inAll}]
		p.against(&out.Total, then, then, true)
	}
	if len(p.by) == 0 {
		out.Groups = 0
		out.Chart = p.shape(out)
		return out, nil
	}
	first := p.by[0]
	out.Timed = first.Step != ""
	keys := p.keys(first, got, eachFirst)
	if len(p.by) == 2 {
		p.series(out, got)
		for _, x := range out.Series {
			out.Total.Cells = append(out.Total.Cells, x.Values[0])
		}
	}
	start := ""
	if from, _, ok := p.a.span(p.a.moving(p.period)); ok && from != "" {
		start = p.a.bucket(from, cmp.Or(first.Step, "day"))
	}
	for _, key := range keys {
		at := spotOf{level: eachFirst, a: key}
		row := p.group(got.at[at], all, at, "")
		if len(p.by) == 2 {
			row.Cells = p.cells(out, got, key)
		}
		if before != nil {
			was, ok := at, first.Step == ""
			if first.Step != "" && first.Path == p.dated && key != noGroup && start != "" {
				// The third week is compared with the third week.
				was.a, ok = after(p.a.bucket(oldFrom, first.Step), first.Step, bucketsBetween(start, key, first.Step)), true
			}
			p.against(&row, before.at[was], then, ok)
		}
		out.Rows = append(out.Rows, row)
	}
	p.name(out, got)
	out.Chart = p.shape(out)
	return out, nil
}

// keys gives the groups in the order of the report. Days that nothing happened
// on have a place too.
func (p *reportAsk) keys(b reportBy, got *gatheredAll, level int) []string {
	var keys []string
	of := func(key string) *gathered {
		if level == eachFirst {
			return got.at[spotOf{level: level, a: key}]
		}
		return got.at[spotOf{level: level, b: key}]
	}
	for at := range got.at {
		if at.level == level {
			keys = append(keys, at.a+at.b)
		}
	}
	slices.Sort(keys)
	if b.Step != "" {
		empty := slices.Contains(keys, noGroup)
		keys = slices.DeleteFunc(keys, func(key string) bool { return key == noGroup })
		if len(keys) > 1 && bucketsBetween(keys[0], keys[len(keys)-1], b.Step) < 1000 {
			first, last := keys[0], keys[len(keys)-1]
			keys = nil
			for day := first; day <= last; day = after(day, b.Step, 1) {
				keys = append(keys, day)
			}
		}
		if empty {
			keys = append(keys, noGroup)
		}
	}
	order, down := strings.CutPrefix(p.sort, "-")
	if level == eachSecond || order == "" && (b.Step != "" || b.f.kind() == "choice") {
		order, down = "name", false
	}
	if order == "name" && (b.Step != "" || b.f.kind() == "choice") {
		if b.Step == "" {
			slices.SortStableFunc(keys, func(x, y string) int { return b.f.rank(x) - b.f.rank(y) })
		}
		if down {
			slices.Reverse(keys)
		}
		return keys
	}
	if order == "name" {
		names := map[string]string{}
		p.ahead(b, keys)
		for _, key := range keys {
			name, _ := p.groupName(b, key)
			names[key] = strings.ToLower(name)
		}
		slices.SortStableFunc(keys, func(x, y string) int {
			if down {
				x, y = y, x
			}
			return cmp.Compare(names[x], names[y])
		})
	} else {
		sum, all := p.sums[p.sorted()], got.at[spotOf{level: inAll}]
		up := order != "" && !down
		slices.SortStableFunc(keys, func(x, y string) int {
			m, a := p.figure(of(x), all, sum).(float64)
			n, b := p.figure(of(y), all, sum).(float64)
			switch {
			case a != b:
				// A group without a value comes last either way.
				if a {
					return -1
				}
				return 1
			case up:
				return cmp.Compare(m, n)
			}
			return cmp.Compare(n, m)
		})
	}
	return keys
}

// ahead reads the records that give the groups their names at once.
func (p *reportAsk) ahead(b reportBy, keys []string) {
	if b.f.Ref == "" {
		return
	}
	var rows []Row
	for _, key := range keys {
		if key != noGroup {
			rows = append(rows, Row{b.f.Key: float64(parseID(key))})
		}
	}
	p.a.ahead(&Resource{Fields: []Field{*b.f}}, rows)
}

// name gives the rows that are shown their names and links.
func (p *reportAsk) name(out *reportAnswer, got *gatheredAll) {
	b := p.by[0]
	limit := len(out.Rows)
	if p.limit > 0 && p.limit < limit {
		limit = p.limit
		rest := out.Rows[limit:]
		out.Rows = append(out.Rows[:limit:limit], p.rest(out, got, rest))
	}
	var keys []string
	for _, x := range out.Rows[:limit] {
		keys = append(keys, x.key)
	}
	p.ahead(b, keys)
	for i := range out.Rows[:limit] {
		x := &out.Rows[i]
		x.Label, x.Short = p.groupName(b, x.key)
		x.Href = p.records(p.condition(b, x.key))
	}
}

// rest adds up the groups that are left out. An average of averages is wrong,
// so only what adds up has a number.
func (p *reportAsk) rest(out *reportAnswer, got *gatheredAll, rows []reportGroup) reportGroup {
	all := got.at[spotOf{level: inAll}]
	var shown []*gathered
	for _, x := range out.Rows[:len(out.Rows)-len(rows)] {
		shown = append(shown, got.at[spotOf{level: eachFirst, a: x.key}])
	}
	x := p.group(p.left(all, shown), all, spotOf{level: inAll}, p.a.say("Other"))
	x.Short, x.Rest, x.key = p.a.say("Other"), true, noGroup+"rest"
	if n := out.Groups - len(out.Rows) + len(rows); n > 0 {
		x.Label = p.a.sayWith("Other ({1})", p.a.whole(float64(n)))
	}
	for i, y := range out.Series {
		if y.Rest {
			n := 0.0
			for _, row := range rows {
				n += asFloat(row.Cells[i].Number)
			}
			x.Cells = append(x.Cells, p.value(p.sums[0], tidy(n)))
			continue
		}
		var shown []*gathered
		for _, row := range out.Rows[:len(out.Rows)-len(rows)] {
			shown = append(shown, got.at[spotOf{a: row.key, b: y.key}])
		}
		x.Cells = append(x.Cells, p.value(p.sums[0], p.figure(p.left(got.at[spotOf{level: eachSecond, b: y.key}], shown), all, p.sums[0])))
	}
	return x
}
func (p *reportAsk) value(m reportSum, n any) reportValue {
	exact := m.How != "avg" && m.How != "med"
	if m.calc != nil && !m.calc.plain {
		// What a small part costs can be less than a cent.
		v, _ := n.(float64)
		exact = math.Abs(v) >= 1
	}
	return reportValue{Number: n, Text: p.a.reportText(m.Unit, n, exact)}
}
func (p *reportAsk) group(g, all *gathered, at spotOf, label string) reportGroup {
	x := reportGroup{Label: label, key: at.a + at.b}
	if at.level != inAll && x.key != noGroup {
		x.Key = x.key
	}
	for _, m := range p.sums {
		x.Values = append(x.Values, p.value(m, p.figure(g, all, m)))
	}
	return x
}

// against adds what the group had before, and how much it grew.
func (p *reportAsk) against(x *reportGroup, g, all *gathered, known bool) {
	for i, m := range p.sums {
		var was, grew any
		if known {
			was = p.figure(g, all, m)
			if now := x.Values[i].Number; now != nil && was != nil {
				if grew = grown(now, was); m.Unit == "%" {
					// From 20% to 25% is five points.
					grew = tidy(asFloat(now) - asFloat(was))
				}
			}
		}
		x.Before = append(x.Before, p.value(m, was))
		change := reportValue{Number: grew, Text: "—"}
		if n, ok := grew.(float64); ok {
			if change.Text = p.a.reportText("%", n, false); m.Unit == "%" {
				change.Text = p.a.reportText("", math.Round(n*10)/10, false) + " pt"
			}
			if n > 0 {
				change.Text = "+" + change.Text
			}
		}
		x.Change = append(x.Change, change)
	}
}

// series picks the groups that get a color of their own.
func (p *reportAsk) series(out *reportAnswer, got *gatheredAll) {
	b, m := p.by[1], p.sums[0]
	keys, all := p.keys(b, got, eachSecond), got.at[spotOf{level: inAll}]
	if len(keys) > mostSeries {
		size := func(key string) float64 {
			return asFloat(p.figure(got.at[spotOf{level: eachSecond, b: key}], all, m))
		}
		largest := slices.Clone(keys)
		slices.SortStableFunc(largest, func(x, y string) int { return cmp.Compare(size(y), size(x)) })
		out.Over = got.second - mostSeries
		largest = largest[:mostSeries]
		if m.adds() {
			// The last color stands for everything else.
			out.Over, largest = 0, largest[:mostSeries-1]
		}
		// The colors keep to the order of the names and not to the size.
		keys = slices.DeleteFunc(keys, func(key string) bool { return !slices.Contains(largest, key) })
	}
	p.ahead(b, keys)
	for _, key := range keys {
		x := p.group(got.at[spotOf{level: eachSecond, b: key}], all, spotOf{level: eachSecond, b: key}, "")
		x.Label, x.Short = p.groupName(b, key)
		x.Href = p.records(p.condition(b, key))
		out.Series = append(out.Series, x)
	}
	if m.adds() && got.second > len(keys) {
		left := asFloat(out.Total.Values[0].Number)
		for _, x := range out.Series {
			left -= asFloat(x.Values[0].Number)
		}
		out.Series = append(out.Series, reportGroup{Label: p.a.sayWith("Other ({1})", p.a.whole(float64(got.second-len(keys)))), Short: p.a.say("Other"), Rest: true, Values: []reportValue{p.value(m, tidy(left))}, key: noGroup + "rest"})
	}
}
func (p *reportAsk) cells(out *reportAnswer, got *gatheredAll, key string) []reportValue {
	m, all := p.sums[0], got.at[spotOf{level: inAll}]
	left := asFloat(p.figure(got.at[spotOf{level: eachFirst, a: key}], all, m))
	var cells []reportValue
	for _, x := range out.Series {
		if x.Rest {
			cells = append(cells, p.value(m, tidy(left)))
			break
		}
		n := p.figure(got.at[spotOf{a: key, b: x.key}], all, m)
		left -= asFloat(n)
		cells = append(cells, p.value(m, n))
	}
	return cells
}

// title is what a report is called before somebody gives it a name.
func (p *reportAsk) title() string {
	text := p.sums[0].Label
	for i, b := range p.by {
		part := lowerFirst(b.Label)
		if b.Step != "" && b.Step != "day" {
			part = p.a.say(b.Step)
		}
		text = p.a.sayWith([]string{"{1} by {2}", "{1} and {2}"}[i], text, part)
	}
	return text
}

// spanName names a period, also one that moves with the calendar.
func (a *Engine) spanName(period string) string {
	for _, s := range spans {
		if s[0] == period {
			return upperFirst(a.say(s[1]))
		}
	}
	return a.periodName(period)
}
