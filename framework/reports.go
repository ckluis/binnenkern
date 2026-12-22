package binnenkern

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Report struct {
	Description string
	Collections map[string]Collection
	Metrics     map[string]Metric
}
type Collection struct {
	NetBy                                         []string `json:"NetBy,omitempty"`
	Less                                          string   `json:"Less,omitempty"`
	Resource, Scope, Date, PeriodKey, Sum, Weight string
	Remaining, Undated, Items                     bool
	// Until counts everything up to the end of the period, such as a balance.
	Until  bool `json:"Until,omitempty"`
	Offset int
	Groups []string
	// Ages splits the sum by how long ago a date was, such as days overdue.
	Ages *Ages `json:"Ages,omitempty"`
}
type Metric struct{ Left, Right, Op, Measure, Unit, Description string }

func measure(c *collectionResult, kind string) float64 {
	switch kind {
	case "count":
		return float64(c.Count)
	case "known":
		return float64(c.Known)
	case "weighted":
		return c.Weighted
	}
	return c.Total
}

type bucket struct {
	cents, hundredths     big.Int
	rawTotal, rawWeighted string
	ExactTotal            json.Number `json:"exactTotal,omitempty"`
	ExactWeighted         json.Number `json:"exactWeighted,omitempty"`
	Count                 int         `json:"count"`
	Known                 int         `json:"known"`
	Total                 float64     `json:"total"`
	Weighted              float64     `json:"weighted"`
	Label                 string      `json:"label,omitempty"`
	Value                 string      `json:"value,omitempty"`
	Probability           int         `json:"probability,omitempty"`
	Share                 float64     `json:"share"`
	Link                  string      `json:"link"`
	Ages                  []*bucket   `json:"ages,omitempty"`
}

const lessGroup = "less"

type collectionResult struct {
	net      map[string]float64
	Balances []Balance   `json:"balances,omitempty"`
	Less     json.Number `json:"less,omitempty"`
	Grain    string      `json:"grain"`
	Unit     string      `json:"unit,omitempty"`
	bucket
	Groups map[string][]*bucket `json:"groups,omitempty"`
	Items  []Row                `json:"items"`
}

func (b *bucket) add(v *view, c Collection, x Row) {
	b.Count++
	if n, ok := x[c.Sum].(float64); ok {
		b.Known++
		if unit := v.field(c.Sum).Unit; isMoney(unit) {
			cents, _ := minorUnits(n, unit)
			b.cents.Add(&b.cents, big.NewInt(cents))
			if c.Weight != "" {
				b.hundredths.Add(&b.hundredths, new(big.Int).Mul(big.NewInt(cents), big.NewInt(int64(v.probability(c.Weight, x[c.Weight])))))
			}
			return
		}
		b.Total += n
		if c.Weight != "" {
			b.Weighted += n * float64(v.probability(c.Weight, x[c.Weight])) / 100
		}
	}
}
func (b *bucket) parseNumbers() error {
	if _, err := fmt.Sscan(b.rawTotal, &b.Total); err != nil {
		return err
	}
	if _, err := fmt.Sscan(b.rawWeighted, &b.Weighted); err != nil {
		return err
	}
	b.ExactTotal = ""
	b.ExactWeighted = ""
	return nil
}
func (b *bucket) finalizeMoney(sql bool, unit string) {
	scale := moneyScale(unit)
	exact := func(raw string, n *big.Int, places int) (json.Number, float64) {
		var value big.Rat
		if sql {
			value.SetString(raw)
		} else {
			value.SetFrac(n, big.NewInt(int64(math.Pow10(places))))
		}
		f, _ := value.Float64()
		return json.Number(value.FloatString(places)), f
	}
	b.ExactTotal, b.Total = exact(b.rawTotal, &b.cents, scale)
	b.ExactWeighted, b.Weighted = exact(b.rawWeighted, &b.hundredths, scale+2)
}
func (a *Engine) filters(c Collection, period string) url.Values {
	q := url.Values{}
	if c.Scope != "" {
		q.Set("scope", c.Scope)
	}
	if c.Offset == -1 && period != "" {
		period = a.prior(period)
	}
	if c.Until && period != "" {
		period = a.through(period)
	}
	if c.Undated {
		period = "unknown"
	}
	if c.Date != "" && period != "" {
		q.Set("dateField", c.Date)
		q.Set("period", period)
		if c.Remaining {
			q.Set("fromToday", c.Date)
		}
	}
	if c.PeriodKey != "" {
		q.Set(c.PeriodKey, period)
	}
	return q
}

func (a *Engine) reportLink(route string, args url.Values) string {
	// A role goes to the page of the list when it may open it.
	if a.policy != nil && !a.opens(route) {
		return "/work?resource=" + url.QueryEscape(route) + "&" + args.Encode()
	}
	if page := a.config.ReportPages[route]; page != "" {
		return page + "?" + args.Encode()
	}
	return "/" + route + "?" + args.Encode()
}

func (a *Engine) runReport(name, period string, editor bool) (Row, error) {
	d, ok := a.config.Reports[name]
	if !ok || !a.permits(name, false, editor) {
		return nil, forbidden
	}
	switch period {
	case "current":
		period = a.quarter(0)
	case "all":
		period = ""
	case "":
	default:
		if _, _, ok := a.span(period); !ok {
			return nil, fmt.Errorf("use a period such as 2026-11, 2026-Q4, 2026 or 2026-11-01..2026-11-15")
		}
	}
	var tx *sql.Tx
	if a.db != nil {
		var err error
		tx, err = a.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		var rev int
		if err = tx.QueryRow("SELECT revision FROM " + a.db.schema + "registry WHERE id=1").Scan(&rev); err != nil {
			return nil, err
		}
		if rev != a.state.Revision {
			// Another process committed after admission. All groups must describe the
			// same permission-filtered snapshot, including labels and totals.
			if a.readTx != nil {
				return nil, conflict
			}
			tx.Rollback()
			tx = nil
		}
	}
	v := view{a: a, cache: map[string][]Row{}}
	sets := map[string]*collectionResult{}
	collect := func(c Collection) (*collectionResult, error) {
		r := a.resource(c.Resource)
		args := a.filters(c, period)
		result := &collectionResult{Groups: map[string][]*bucket{}, Items: []Row{}}
		result.Grain = c.Resource
		if c.Sum != "" {
			result.Unit = r.field(c.Sum).Unit
		}
		result.Link = a.reportLink(c.Resource, args)
		groups := map[string]map[string]*bucket{}
		for _, g := range c.Groups {
			groups[g] = map[string]*bucket{}
			result.Groups[g] = []*bucket{}
		}
		if c.PeriodKey != "" && period == "" || c.Offset == -1 && period == "" {
			return result, nil
		}
		// Ages count from the records in memory, which are at the same revision.
		sql := tx != nil && c.Ages == nil
		if sql {
			if err := a.aggregateSQL(tx, c, args, result, groups); err != nil {
				return nil, err
			}
		} else {
			v.args = args
			rows, err := v.counted(r, c)
			if err != nil {
				return nil, err
			}
			for _, x := range rows {
				result.add(&v, c, x)
				result.age(&v, c, x)
				if c.Items {
					deleteLinks := Row{}
					for _, f := range r.Fields {
						if !f.protected() {
							deleteLinks[f.Name] = x[f.Name]
						}
					}
					result.Items = append(result.Items, deleteLinks)
				}
				for g, m := range groups {
					k := groupKey(x[g])
					if m[k] == nil {
						m[k] = &bucket{}
					}
					m[k].add(&v, c, x)
					m[k].age(&v, c, x)
				}
			}
		}
		if isMoney(result.Unit) {
			result.finalizeMoney(sql, result.Unit)
		}
		a.finishAges(&result.bucket, c, result.Unit, args)
		for g, m := range groups {
			f := r.field(g)
			for _, k := range f.Enum {
				if excluded(a.config.Views[r.Route][c.Scope], g, k) {
					continue
				}
				if m[k] == nil {
					m[k] = &bucket{}
				}
			}
			if f.Optional && m["missing"] == nil {
				m["missing"] = &bucket{}
			}
			for k, b := range m {
				if isMoney(result.Unit) {
					b.finalizeMoney(sql && b.rawTotal != "", result.Unit)
				}
				b.Value = k
				if b.Label == "" {
					b.Label = label(k)
					if f.Type == "string" && len(f.Enum) == 0 && k != "" {
						b.Label = k
					}
				}
				if k == "missing" {
					b.Label = "Unclassified"
				}
				if f.Ref != "" && b.Label == label(k) && !sql {
					if item := a.state.find(f.Ref, parseID(k)); item != nil && a.resource(f.Ref).field(a.resource(f.Ref).prefix()+"_name") != nil {
						b.Label = fmt.Sprint(item["name"])
					}
				}
				if b.Total != 0 && result.Total != 0 {
					b.Share = b.Total * 100 / result.Total
				}
				b.Probability = v.probability(g, k)
				link := a.filters(c, period)
				link.Set(g, k)
				b.Link = a.reportLink(c.Resource, link)
				a.finishAges(b, c, result.Unit, link)
				result.Groups[g] = append(result.Groups[g], b)
			}
			sort.Slice(result.Groups[g], func(i, j int) bool {
				x, y := result.Groups[g][i], result.Groups[g][j]
				if x.Total == y.Total {
					return x.Value < y.Value
				}
				return x.Total > y.Total
			})
		}
		return result, nil
	}
	for key, c := range d.Collections {
		result, err := collect(c)
		if err != nil {
			return nil, err
		}
		sets[key] = result
		if c.Less != "" {
			// Debits and credits sit in two columns of the same lines.
			other := c
			other.Sum = c.Less
			less, err := collect(other)
			if err != nil {
				return nil, err
			}
			result.Groups[lessGroup] = less.Groups[c.NetBy[0]]
			result.Balances = result.netBy([]string{c.NetBy[0], lessGroup})
			delete(result.Groups, lessGroup)
			result.Less = less.exact()
		} else if len(c.NetBy) == 2 {
			result.Balances = result.netBy(c.NetBy)
		}
	}
	metrics, details := Row{}, Row{}
	for key, m := range d.Metrics {
		if m.Measure == "" {
			m.Measure = "total"
		}
		left, right := measure(sets[m.Left], m.Measure), measure(sets[m.Right], m.Measure)
		reason := ""
		switch m.Op {
		case "difference":
			metrics[key] = left - right
		case "percent", "ratio":
			metrics[key] = nil
			if right == 0 {
				reason = "zero denominator"
			} else if m.Op == "percent" {
				metrics[key] = left * 100 / right
			} else {
				metrics[key] = left / right
			}
		}
		details[key] = Row{"leftGrain": sets[m.Left].Grain, "rightGrain": sets[m.Right].Grain, "definition": m, "left": left, "right": right, "value": metrics[key], "reason": reason, "leftLink": sets[m.Left].Link, "rightLink": sets[m.Right].Link}
	}
	from, until, _ := a.span(period)
	return Row{"from": from, "until": until, "calendar": Row{"zone": a.location().String(), "fiscalStart": max(1, a.config.FiscalStart)}, "period": period, "asOf": a.day(0), "prior": a.prior(period), "collections": sets, "metrics": metrics, "metricDetails": details, "revision": a.state.Revision}, nil
}
func groupKey(val any) string {
	if val == nil {
		return "missing"
	}
	if n, ok := val.(float64); ok {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	return fmt.Sprint(val)
}

// counted gives the records of a collection. A report that only adds up needs
// a few fields of each, which matters when a ledger has a million lines.
func (v *view) counted(r *Resource, c Collection) ([]Row, error) {
	if c.Items {
		return v.selected(r)
	}
	a := v.a
	type test struct {
		key  string
		rule Condition
	}
	var tests []test
	add := func(name, op string, values ...string) {
		rule := Condition{Field: name, Op: op}
		for _, s := range values {
			rule.Values = append(rule.Values, a.resolveDay(s))
		}
		tests = append(tests, test{r.field(name).Key, rule})
	}
	for _, rule := range a.config.Views[r.Route][c.Scope] {
		add(rule.Field, rule.Op, rule.Values...)
	}
	if c.PeriodKey != "" {
		add(c.PeriodKey, "eq", v.args.Get(c.PeriodKey))
	}
	if v.args.Get("fromToday") != "" {
		add(c.Date, "gte", "today")
	}
	date, in := func(Row) any { return nil }, func(any) bool { return true }
	if period := v.args.Get("period"); c.Date != "" && period != "" && period != "all" {
		date, in = a.dateOf(r, c.Date), a.during(period)
	}
	var fields []*Field
	names := slices.Concat([]string{c.Sum, c.Weight}, c.Groups)
	if c.Ages != nil {
		names = append(names, c.Ages.Date)
	}
	for _, name := range names {
		if f := r.field(name); f != nil {
			fields = append(fields, f)
		}
	}
	var out []Row
next:
	for _, x := range a.state.all(r.Route) {
		for _, t := range tests {
			if !t.rule.holds(x[t.key]) {
				continue next
			}
		}
		if !in(date(x)) {
			continue
		}
		row := make(Row, len(fields))
		for _, f := range fields {
			row[f.Name] = x[f.Key]
		}
		out = append(out, row)
	}
	return out, nil
}
func excluded(rules []Condition, g, k string) bool {
	for _, rule := range rules {
		if rule.Field == g && rule.Op == "not" {
			for _, s := range rule.Values {
				if s == k {
					return true
				}
			}
		}
	}
	return false
}
func (a *Engine) resolveDay(s string) string {
	switch s {
	case "monthStart", "nextMonthStart":
		now := a.now().In(a.location())
		m := now.Month()
		if s == "nextMonthStart" {
			m++
		}
		return time.Date(now.Year(), m, 1, 0, 0, 0, 0, now.Location()).Format(time.DateOnly)
	case "now":
		return a.now().Format(momentText)
	case "today":
		return a.day(0)
	case "weekStart":
		return weekOf(a.day(0))
	case "lastMonthEnd":
		now := a.now().In(a.location())
		return time.Date(now.Year(), now.Month(), 0, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
	}
	if m := daysAhead.FindStringSubmatch(s); m != nil {
		return a.day(parseID(m[1]))
	}
	if m := hoursAhead.FindStringSubmatch(s); m != nil {
		return a.now().Add(time.Duration(parseID(m[1])) * time.Hour).Format(momentText)
	}
	if m := daysBack.FindStringSubmatch(s); m != nil {
		return a.day(-parseID(m[1]))
	}
	return s
}

// Use only validated registry identifiers. Bind values, including period boundaries.
func (a *Engine) aggregateSQL(tx *sql.Tx, c Collection, args url.Values, out *collectionResult, groups map[string]map[string]*bucket) error {
	r := a.resource(c.Resource)
	col := func(key string) string { return "x." + q(key) }
	var params []any
	bind := func(v any) string { params = append(params, v); return fmt.Sprintf("$%d", len(params)) }
	conditions := a.conditionsSQL(c.Resource, c.Scope, col, bind)
	if c.PeriodKey != "" {
		conditions = append(conditions, col(c.PeriodKey)+"="+bind(args.Get(c.PeriodKey)))
	}
	// The date can sit on a linked record, such as the entry of a journal line.
	from, dateCol := " FROM "+a.db.schema+q(r.Table)+" x", col(c.Date)
	if own, next, linked := strings.Cut(c.Date, "."); linked {
		to := a.resource(r.field(own).Ref)
		from += " LEFT JOIN " + a.db.schema + q(to.Table) + " d ON d." + q(to.prefix()+"_id") + "=" + col(own)
		dateCol = "d." + q(next)
	}
	if p := args.Get("period"); p != "" {
		if p == "unknown" {
			conditions = append(conditions, dateCol+" IS NULL")
		} else {
			from, until, ok := a.span(p)
			if !ok {
				return fmt.Errorf("invalid period %s", p)
			}
			f, _ := a.path(r, c.Date)
			key := dateCol
			if f.Type != "date" {
				key = "CASE WHEN length(" + key + ")=10 THEN " + key + " ELSE to_char(" + key + "::timestamptz AT TIME ZONE " + bind(a.location().String()) + ",'YYYY-MM-DD') END"
			}
			if from != "" {
				conditions = append(conditions, key+">="+bind(from))
			}
			if until != "" {
				conditions = append(conditions, key+"<="+bind(until))
			}
			if c.Remaining {
				conditions = append(conditions, key+">="+bind(a.day(0)))
			}
		}
	}
	if clause := a.ownerSQL(r, "x", bind); clause != "" {
		conditions = append(conditions, clause)
	}
	where := " WHERE " + strings.Join(conditions, " AND ")
	sum := "NULL::numeric"
	if c.Sum != "" {
		sum = col(c.Sum) + "::numeric"
	}
	weighted := "0"
	if c.Weight != "" {
		f := r.field(c.Weight)
		weighted = "CASE " + col(c.Weight)
		for i, val := range f.Enum {
			weighted += " WHEN " + bind(val) + " THEN " + fmt.Sprint(f.Probabilities[i])
		}
		weighted += " ELSE 0 END"
	}
	measures := "count(*),count(" + sum + "),coalesce(sum(" + sum + "),0),coalesce(sum(" + sum + "*(" + weighted + ")/100.0),0)"
	if err := tx.QueryRow("SELECT "+measures+from+where, params...).Scan(&out.Count, &out.Known, &out.rawTotal, &out.rawWeighted); err != nil {
		return err
	}
	for key, m := range groups {
		f := r.field(key)
		join := ""
		title := "''::text"
		if f.Ref != "" {
			target := a.resource(f.Ref)
			join = " LEFT JOIN " + a.db.schema + q(target.Table) + " y ON y." + q(target.prefix()+"_id") + "=" + col(key)
			for _, field := range target.Fields {
				if field.Key == "name" && !field.protected() {
					title = "coalesce(max(y." + q(field.Name) + "),'')"
				}
			}
		}
		rows, err := tx.Query("SELECT coalesce("+col(key)+"::text,'missing'),"+title+","+measures+from+join+where+" GROUP BY "+col(key), params...)
		if err != nil {
			return err
		}
		for rows.Next() {
			b := &bucket{}
			var k string
			if err = rows.Scan(&k, &b.Label, &b.Count, &b.Known, &b.rawTotal, &b.rawWeighted); err != nil {
				rows.Close()
				return err
			}
			if !isMoney(out.Unit) {
				if err := b.parseNumbers(); err != nil {
					rows.Close()
					return err
				}
			}
			m[k] = b
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
	}
	if c.Items {
		var raw []byte
		if err := tx.QueryRow("SELECT coalesce(jsonb_agg(to_jsonb(x) ORDER BY "+col(r.prefix()+"_id")+"),'[]'),"+measures+from+where, params...).Scan(&raw, &out.Count, &out.Known, &out.rawTotal, &out.rawWeighted); err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &out.Items); err != nil {
			return err
		}
		for _, row := range out.Items {
			for k := range row {
				if f := r.field(k); f != nil && f.Privacy != nil && f.Privacy.Class == "text" {
					if v, ok := row[k].(string); ok {
						row[k] = a.fieldText(*f, v)
					}
				}
				if f := r.field(k); f == nil || f.protected() {
					delete(row, k)
				}
			}
		}
	}
	if !isMoney(out.Unit) {
		return out.parseNumbers()
	}
	return nil
}

func (a *Engine) conditionsSQL(route, scope string, col func(string) string, bind func(any) string) []string {
	conditions := []string{"true"}
	for _, rule := range a.config.Views[route][scope] {
		if rule.Op == "missing" {
			conditions = append(conditions, col(rule.Field)+" IS NULL")
			continue
		}
		if rule.Op == "present" {
			conditions = append(conditions, col(rule.Field)+" IS NOT NULL")
			continue
		}
		var anyOf []string
		for _, val := range rule.Values {
			op := map[string]string{"eq": "=", "not": "=", "lt": "<", "gt": ">", "gte": ">=", "lte": "<="}[rule.Op]
			kind := a.resource(route).field(rule.Field).Type
			if kind == "number" || kind == "integer" {
				anyOf = append(anyOf, col(rule.Field)+" "+op+" "+bind(val)+"::text::numeric")
			} else {
				anyOf = append(anyOf, col(rule.Field)+"::text "+op+" "+bind(a.resolveDay(val)))
			}
		}
		expr := "(" + strings.Join(anyOf, " OR ") + ")"
		if rule.Op == "not" {
			expr = "NOT COALESCE(" + expr + ",false)"
		}
		conditions = append(conditions, expr)
	}
	return conditions
}

// Match both sides by their underlying group value. Keep decimal strings
// for reconciliation even when presentation rounds or localizes them.
type Balance struct {
	Value, Label        string
	Left, Right, Net    json.Number
	LeftLink, RightLink string
}

// Of gives the balance of one group, such as one warehouse or product. A
// collection without Less gives the sum of the group.
func (c *collectionResult) Of(value any) float64 {
	if c.net == nil {
		c.net = map[string]float64{}
		for _, b := range c.Balances {
			c.net[b.Value], _ = b.Net.Float64()
		}
		if len(c.Balances) == 0 && len(c.Groups) == 1 {
			for _, group := range c.Groups {
				for _, b := range group {
					c.net[b.Value] = b.Total
				}
			}
		}
	}
	return c.net[plain(value)]
}

// exact writes a total as a decimal. A quantity has no currency to round to.
func (b *bucket) exact() json.Number {
	if b.ExactTotal != "" {
		return b.ExactTotal
	}
	return json.Number(plain(tidy(b.Total)))
}

func (c *collectionResult) netBy(keys []string) []Balance {
	pairs := map[string]*Balance{}
	for i, k := range keys {
		for _, b := range c.Groups[k] {
			x := pairs[b.Value]
			if x == nil {
				x = &Balance{Value: b.Value, Label: b.Label, Left: "0", Right: "0"}
				pairs[b.Value] = x
			}
			if i == 0 {
				x.Left = b.exact()
				x.LeftLink = b.Link
			} else {
				x.Right = b.exact()
				x.RightLink = b.Link
			}
		}
	}
	out := []Balance{}
	for _, x := range pairs {
		var l, r big.Rat
		l.SetString(x.Left.String())
		r.SetString(x.Right.String())
		l.Sub(&l, &r)
		if isMoney(c.Unit) {
			x.Net = json.Number(l.FloatString(moneyScale(c.Unit)))
		} else {
			x.Net = json.Number(plain(Field{}.round(&l)))
		}
		out = append(out, *x)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Value < out[j].Value })
	return out
}
