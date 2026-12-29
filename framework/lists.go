package binnenkern

import (
	"cmp"
	_ "embed"
	"encoding/csv"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A list keeps its whole state in the address, so it can be shared, saved and
// exported. where=FIELD:OP:VALUE may repeat. Different fields narrow the list.
// Several values for one field with eq widen it. Conditions that begin
// with the same number, as in 1~FIELD:OP:VALUE, are a group of which one is
// enough. cols=a,b picks the columns.

//go:embed lists.js
var listsJS string

// A list as cards on a narrow screen.
//
//go:embed cards.js
var cardsJS string

//go:embed cards.css
var cardsCSS string

const maxFilters = 120

var errFilter = errors.New("check the filters of this list")

type listFilter struct {
	field *Field
	op    string
	value string
	at    int
	// group is the number of the conditions of which one is enough.
	group string
}

var groupMark = regexp.MustCompile(`^([1-9][0-9]?)~`)

// kind decides which comparisons make sense for a field.
func (f Field) kind() string {
	switch {
	case f.Ref != "":
		return "link"
	case f.Many != "":
		return "several"
	case len(f.Enum) > 0:
		return "choice"
	case f.Type == "boolean":
		return "yesno"
	case f.Type == "date":
		return "date"
	case f.Type == "number" || f.Type == "integer":
		return "number"
	}
	return "text"
}

var comparisons = map[string][][2]string{
	"text":    {{"has", "contains"}, {"eq", "is"}, {"not", "is not"}, {"missing", "is empty"}, {"present", "is filled in"}},
	"link":    {{"has", "contains"}, {"eq", "is"}, {"not", "is not"}, {"missing", "is empty"}, {"present", "is filled in"}},
	"several": {{"eq", "has"}, {"not", "does not have"}, {"has", "contains"}, {"missing", "is empty"}, {"present", "is filled in"}},
	"number":  {{"gte", "at least"}, {"lte", "at most"}, {"eq", "is"}, {"not", "is not"}, {"gt", "above"}, {"lt", "below"}, {"missing", "is empty"}, {"present", "is filled in"}},
	"date":    {{"gte", "from"}, {"lte", "until"}, {"eq", "on"}, {"in", "in"}, {"missing", "is empty"}, {"present", "is filled in"}},
	"choice":  {{"eq", "is"}, {"not", "is not"}, {"missing", "is empty"}, {"present", "is filled in"}},
	"yesno":   {{"eq", "is"}, {"missing", "is empty"}, {"present", "is filled in"}},
}

func wording(kind, op string) string {
	for _, pair := range comparisons[kind] {
		if pair[0] == op {
			return pair[1]
		}
	}
	return ""
}

// spans are periods that move with the calendar, so a saved view stays useful.
var spans = [][2]string{{"thisMonth", "this month"}, {"lastMonth", "last month"}, {"thisQuarter", "this quarter"}, {"lastQuarter", "last quarter"}, {"thisYear", "this year"}, {"lastYear", "last year"}, {"last30Days", "last 30 days"}, {"last90Days", "last 90 days"}, {"last12Months", "last 12 months"}}

func (a *Engine) moving(period string) string {
	now, _ := time.Parse(time.DateOnly, a.day(0))
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	switch period {
	case "thisMonth":
		return first.Format("2006-01")
	case "lastMonth":
		return first.AddDate(0, -1, 0).Format("2006-01")
	case "thisQuarter":
		return a.quarter(0)
	case "lastQuarter":
		return a.quarter(-1)
	case "thisYear":
		return first.Format("2006")
	case "lastYear":
		return first.AddDate(-1, 0, 0).Format("2006")
	case "last30Days":
		return dayText(now.AddDate(0, 0, -29)) + ".." + dayText(now)
	case "last90Days":
		return dayText(now.AddDate(0, 0, -89)) + ".." + dayText(now)
	case "last12Months":
		// Whole months, so that a chart does not begin with half of one.
		return dayText(first.AddDate(0, -11, 0)) + ".." + dayText(first.AddDate(0, 1, -1))
	}
	return period
}

// listed names the fields a person can filter, show and export.
func (r *Resource) listed() []Field {
	var out []Field
	for _, f := range r.Fields {
		if f.Key != "version" && !f.Private {
			out = append(out, f)
		}
	}
	return out
}
func (r *Resource) listedField(name string) *Field {
	if f := r.field(name); f != nil && f.Key != "version" && !f.Private {
		return f
	}
	return nil
}

// throughField is a field of a linked record, such as the city of the customer
// of an order. A report links to a list that is narrowed by one.
func (v *view) throughField(r *Resource, path string) *Field {
	own, next, linked := strings.Cut(path, ".")
	link := r.listedField(own)
	if !linked || link == nil || link.Ref == "" || link.Managed || link.protected() {
		return nil
	}
	f := v.a.resource(link.Ref).fieldOrNil(next)
	if !reportField(f) {
		return nil
	}
	out := *f
	out.Name, out.Label = path, link.Label+" · "+lowerFirst(f.Label)
	return &out
}

// filters reads the conditions in the address. A condition that cannot be
// applied is an error, because leaving it out would show too many records.
func (v *view) filters(r *Resource) ([]listFilter, error) {
	list := v.args["where"]
	if len(list) > maxFilters {
		return nil, errFilter
	}
	var out []listFilter
	for i, text := range list {
		group := ""
		if m := groupMark.FindStringSubmatch(text); m != nil {
			group, text = m[1], text[len(m[0]):]
		}
		parts := strings.SplitN(text, ":", 3)
		if len(parts) < 2 {
			return nil, errFilter
		}
		f := r.listedField(parts[0])
		if strings.Contains(parts[0], ".") {
			if f = v.throughField(r, parts[0]); parts[1] == "has" {
				f = nil
			}
		}
		if f == nil || wording(f.kind(), parts[1]) == "" {
			return nil, errFilter
		}
		c := listFilter{field: f, op: parts[1], at: i, group: group}
		if len(parts) == 3 {
			c.value = strings.TrimSpace(parts[2])
		}
		if c.op == "missing" || c.op == "present" {
			if c.value != "" {
				return nil, errFilter
			}
		} else if !v.comparable(c) {
			return nil, errFilter
		}
		out = append(out, c)
	}
	return out, nil
}
func (v *view) comparable(c listFilter) bool {
	if c.value == "" || len(c.value) > 200 {
		return false
	}
	switch c.field.kind() {
	case "number":
		n, e := strconv.ParseFloat(c.value, 64)
		return e == nil && n == n && n-n == 0
	case "date":
		if c.op == "in" {
			_, _, ok := v.a.span(v.a.moving(c.value))
			return ok
		}
		_, e := time.Parse(time.DateOnly, v.a.resolveDay(c.value))
		return e == nil
	case "link", "several":
		return c.op == "has" || parseID(c.value) > 0
	case "choice":
		return slices.Contains(c.field.Enum, c.value)
	case "yesno":
		return c.value == "true" || c.value == "false"
	}
	return true
}

// narrow applies the conditions of the address.
func (v *view) narrow(r *Resource, rows []Row) ([]Row, error) {
	filters, e := v.filters(r)
	if e != nil {
		return nil, e
	}
	plain, groups := grouped(filters)
	rows = v.narrowed(rows, plain)
	for _, group := range groups {
		// One of a group is enough. The records stay in their order.
		has := map[any]bool{}
		for _, c := range group {
			for _, x := range v.narrowed(rows, []listFilter{c}) {
				has[x[r.prefix()+"_id"]] = true
			}
		}
		rows = slices.DeleteFunc(slices.Clone(rows), func(x Row) bool { return !has[x[r.prefix()+"_id"]] })
	}
	return rows, nil
}

// grouped takes the conditions apart that stand in a group, of which one is
// enough.
func grouped(filters []listFilter) (plain []listFilter, groups [][]listFilter) {
	at := map[string]int{}
	for _, c := range filters {
		if c.group == "" {
			plain = append(plain, c)
			continue
		}
		i, known := at[c.group]
		if !known {
			i, at[c.group], groups = len(groups), len(groups), append(groups, nil)
		}
		groups[i] = append(groups[i], c)
	}
	return plain, groups
}

// narrowed applies conditions that all have to hold.
func (v *view) narrowed(rows []Row, filters []listFilter) []Row {
	either := map[string][]string{}
	for _, c := range filters {
		key := c.field.Name
		switch c.op {
		case "missing":
			rows = filterRows(rows, key, "eq", nil)
		case "present":
			rows = filterRows(rows, key, "not", nil)
		case "in":
			rows = v.a.periodRows(rows, key, v.a.moving(c.value))
		case "has":
			q := strings.ToLower(c.value)
			var found []Row
			for _, x := range rows {
				if x[key] != nil && strings.Contains(strings.ToLower(v.cell(*c.field, x)), q) {
					found = append(found, x)
				}
			}
			rows = found
		case "eq":
			either[key] = append(either[key], c.value)
		default:
			if c.field.Many != "" {
				rows = holdsSeveral(rows, key, c.op, []string{c.value})
				continue
			}
			rows = filterRows(rows, key, c.op, v.operand(c))
		}
	}
	for _, c := range filters {
		if values := either[c.field.Name]; c.op == "eq" && values != nil {
			delete(either, c.field.Name)
			if c.field.Many != "" {
				rows = holdsSeveral(rows, c.field.Name, "eq", values)
				continue
			}
			args := []any{}
			for _, value := range values {
				args = append(args, v.operand(listFilter{field: c.field, value: value}))
			}
			rows = filterRows(rows, c.field.Name, "eq", args...)
		}
	}
	return rows
}
func (v *view) operand(c listFilter) string {
	if c.field.kind() == "date" {
		return v.a.resolveDay(c.value)
	}
	return c.value
}

// cell is the text of a field as a person reads it.
func (v *view) cell(f Field, x Row) string {
	value := x[f.Name]
	if value == nil {
		return ""
	}
	if f.Any {
		if route, id := splitRecord(value); v.a.resource(route) != nil {
			r := v.a.resource(route)
			if row := v.a.state.find(route, id); row != nil {
				return numberOf(r, id) + " · " + v.a.readTitle(*r, row)
			}
			return numberOf(r, id)
		}
		return plain(value)
	}
	switch f.kind() {
	case "link":
		if target := v.a.resource(f.Ref); target != nil {
			if row := v.a.state.find(f.Ref, num(value)); row != nil {
				return v.a.readTitle(*target, row)
			}
		}
		return "#" + plain(value)
	case "several":
		return severalNames(v.severalShown(f, value))
	case "choice":
		return v.a.word(plain(value))
	case "yesno":
		if value == true {
			return v.a.say("Yes")
		}
		return v.a.say("No")
	case "date":
		return v.a.viewerDate(value)
	case "number":
		if n, ok := value.(float64); ok && (f.Unit != "" || f.CurrencyField != "") {
			unit, e := v.a.unitFor(f, []any{x})
			if e == nil {
				return v.a.exact(unit, n)
			}
		}
	}
	if text, ok := value.(string); ok && f.Type == "string" && len(text) >= 20 && text[4] == '-' && text[10] == 'T' {
		if _, e := time.Parse(time.RFC3339Nano, text); e == nil {
			return v.a.moment(text)
		}
	}
	return plain(value)
}

// columns lists what a table shows, from the address or the application.
func (v *view) columns(route string) []Row {
	r := v.a.resource(route)
	if r == nil {
		return nil
	}
	p := v.a.config.Presentation[route]
	names := strings.Split(strings.Join(v.args["cols"], ","), ",")
	chosen := false
	for _, name := range names {
		chosen = chosen || r.listedField(name) != nil
	}
	several := v.unused()
	if !chosen {
		if names = p.List; len(names) == 0 {
			names = append([]string{p.Title}, p.Columns...)
			names = append(names, p.State, p.Due, p.Value)
		}
		if !slices.ContainsFunc(names, func(name string) bool { return r.listedField(name) != nil }) {
			names = nil
			for _, f := range r.listed() {
				if slices.Contains(several, f.Name) {
					continue
				}
				if names = append(names, f.Name); len(names) == 8 {
					break
				}
			}
		}
	}
	if !chosen {
		names = slices.Clone(names)
		for _, f := range r.Fields {
			if f.Own != nil && f.Own.Listed {
				names = append(names, f.Name)
			}
		}
	}
	out, seen := []Row{}, map[string]bool{}
	for _, name := range names {
		f := r.listedField(name)
		if f == nil || seen[name] || f.Key == "id" {
			continue
		}
		seen[name] = true
		out = append(out, Row{"name": name, "label": f.Label, "kind": f.kind(), "field": *f, "sum": numeric(f) && (f.CurrencyField == "" || f.Home != "") && (len(p.Totals) == 0 && name == p.Value || slices.Contains(p.Totals, name))})
	}
	onCards(p, out)
	return out
}

// onCards says how each column stands on a card, which is how a list shows a
// record on a narrow screen. "place" counts from 1. "card" is head for the
// heading, state and amount for the two that stand at the end of a line, plain
// for a value that explains itself, and nothing for one that needs its label.
func onCards(p Presentation, columns []Row) {
	at := map[string]int{}
	for i, c := range columns {
		at[c["name"].(string)] = i
	}
	first := p.First
	if len(first) == 0 {
		title := p.Title
		if _, ok := at[title]; !ok {
			if i := slices.IndexFunc(columns, func(c Row) bool { return c["kind"] == "text" }); i >= 0 {
				title = columns[i]["name"].(string)
			}
		}
		first = append([]string{title}, choices(p.Party)...)
		first = append(first, p.State, p.Value, p.Due)
	}
	place, taken := 0, map[string]bool{}
	put := func(c Row, slot string) {
		place++
		c["place"], c["card"] = place, slot
	}
	for _, name := range first {
		i, ok := at[name]
		if !ok || columns[i]["card"] != nil {
			continue
		}
		slot := ""
		switch kind := columns[i]["kind"]; {
		case place == 0:
			slot = "head"
		case kind == "choice" && !taken["state"]:
			slot = "state"
		case kind == "number" && !taken["amount"]:
			slot = "amount"
		case kind == "link" || kind == "text" || kind == "several":
			slot = "plain"
		}
		taken[slot] = true
		put(columns[i], slot)
	}
	for _, c := range columns {
		if c["card"] != nil {
			continue
		}
		if place == 0 {
			put(c, "head")
		} else {
			put(c, "")
		}
	}
}

// lineColumns lists what a file with lines has: what their table shows.
func (v *view) lineColumns(r *Resource) []Row {
	out := []Row{}
	for _, name := range v.a.presented(r.Route).Columns {
		if f := r.listedField(name); f != nil {
			out = append(out, Row{"name": name, "label": f.Label, "field": *f})
		}
	}
	return out
}

// unused are the fields that say nothing in a workspace with one company.
func (v *view) unused() []string {
	if c := v.a.config.Companies; c != nil && len(c.Several) > 0 && len(v.a.allCompanies()) == 0 {
		return c.Several
	}
	return nil
}

// listFields offers every column and filter of a list, the shown ones first.
func (v *view) listFields(route string) []Row {
	r := v.a.resource(route)
	if r == nil {
		return nil
	}
	out := v.columns(route)
	shown := len(out)
	several := v.unused()
	for _, f := range r.listed() {
		if f.Key != "id" && !f.Quiet && !slices.Contains(several, f.Name) && !slices.ContainsFunc(out[:shown], func(c Row) bool { return c["name"] == f.Name }) {
			out = append(out, Row{"name": f.Name, "label": f.Label, "kind": f.kind(), "field": f})
		}
	}
	for i, c := range out {
		var ops []Row
		f := c["field"].(Field)
		for _, pair := range comparisons[f.kind()] {
			if f.Optional || pair[0] != "missing" && pair[0] != "present" {
				ops = append(ops, Row{"op": pair[0], "label": v.a.say(pair[1])})
			}
		}
		c["shown"], c["ops"] = i < shown, ops
	}
	return out
}

// activeFilters describes the conditions of the address, each with the
// address of the same list without it.
func (v *view) activeFilters(route string) ([]Row, error) {
	r := v.a.resource(route)
	if r == nil {
		return nil, nil
	}
	filters, e := v.filters(r)
	if e != nil {
		return nil, e
	}
	// A link such as ?FIELD=5 from another page is a condition too.
	for _, f := range r.listed() {
		if value := v.args.Get(f.Name); value != "" {
			op := "eq"
			if value == "missing" && f.Optional {
				op, value = "missing", ""
			}
			filters = append(filters, listFilter{field: r.listedField(f.Name), op: op, value: value, at: -1})
		}
	}
	// The conditions of a group stand next to each other.
	first := map[string]int{}
	for i, c := range filters {
		if _, known := first[c.group]; !known {
			first[c.group] = i
		}
	}
	place := func(i int, c listFilter) int {
		if c.group == "" {
			return i
		}
		return first[c.group]
	}
	order := make([]int, len(filters))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int { return cmp.Compare(place(i, filters[i]), place(j, filters[j])) })
	var out []Row
	for n, i := range order {
		c := filters[i]
		or := false
		if n > 0 {
			p := filters[order[n-1]]
			or = p.group == c.group && (c.group != "" || c.at >= 0 && p.op == "eq" && c.op == "eq" && p.field.Name == c.field.Name)
		}
		text := c.value
		if c.value != "" {
			switch c.field.kind() {
			case "date":
				if c.op != "in" {
					text = v.a.viewerDate(v.a.resolveDay(c.value))
				} else {
					text = v.a.periodName(c.value)
					for _, s := range spans {
						if s[0] == c.value {
							text = v.a.say(s[1])
						}
					}
				}
			case "number":
				if n, e := strconv.ParseFloat(c.value, 64); e == nil {
					text = v.cell(*c.field, Row{c.field.Name: n})
				}
			case "yesno":
				text = v.cell(*c.field, Row{c.field.Name: c.value == "true"})
			case "link":
				if c.op != "has" {
					text = v.cell(*c.field, Row{c.field.Name: float64(parseID(c.value))})
				}
			case "several":
				if c.op != "has" {
					text = v.cell(*c.field, Row{c.field.Name: c.value})
				}
			case "choice":
				text = v.a.word(c.value)
			}
		}
		q := maps.Clone(v.args)
		if c.at < 0 {
			q.Del(c.field.Name)
		} else {
			q["where"] = slices.Delete(slices.Clone(q["where"]), c.at, c.at+1)
		}
		q.Del("page")
		out = append(out, Row{"name": c.field.Name, "label": c.field.Label, "op": v.a.say(wording(c.field.kind(), c.op)), "value": text, "without": address(v.path, q), "at": c.at, "group": c.group, "or": or})
	}
	return out, nil
}
func address(path string, q url.Values) string {
	for k, list := range q {
		if list = slices.DeleteFunc(slices.Clone(list), func(s string) bool { return s == "" }); len(list) == 0 {
			delete(q, k)
		} else {
			q[k] = list
		}
	}
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

// keep lists the current address as pairs for the hidden inputs of a form.
func (v *view) keep(except ...string) []Row {
	var out []Row
	for _, k := range slices.Sorted(maps.Keys(v.args)) {
		if k == "page" || slices.Contains(except, k) {
			continue
		}
		for _, value := range v.args[k] {
			if value != "" {
				out = append(out, Row{"name": k, "value": value})
			}
		}
	}
	return out
}

// tidyList turns the plain fields of a filter or column form into the short
// address of the list. It works without a script.
func tidyList(q url.Values) (url.Values, bool) {
	if !q.Has("filter") && len(q["cols"]) < 2 {
		return nil, false
	}
	next := url.Values{}
	for k, list := range q {
		if k != "filter" && k != "op" && k != "value" && k != "page" && k != "either" {
			next[k] = slices.Clone(list)
		}
	}
	if name := q.Get("filter"); name != "" {
		op, mark := q.Get("op"), joinGroup(next, q.Get("either"))
		name = mark + name
		if op == "missing" || op == "present" {
			next.Add("where", name+":"+op)
		} else {
			for _, value := range q["value"] {
				if value = strings.TrimSpace(value); value != "" {
					next.Add("where", name+":"+op+":"+value)
				}
			}
		}
		slices.Sort(next["where"])
		next["where"] = slices.Compact(next["where"])
	}
	if cols := next["cols"]; len(cols) > 1 {
		next["cols"] = []string{strings.Join(cols, ",")}
	}
	return next, true
}

// joinGroup makes room next to a condition for another one of which one is
// enough, and gives what that one begins with. At is the place of the condition
// in the address.
func joinGroup(q url.Values, at string) string {
	i, e := strconv.Atoi(at)
	list := q["where"]
	if e != nil || i < 0 || i >= len(list) {
		return ""
	}
	if mark := groupMark.FindString(list[i]); mark != "" {
		return mark
	}
	n := 1
	for slices.ContainsFunc(list, func(text string) bool { return strings.HasPrefix(text, strconv.Itoa(n)+"~") }) {
		n++
	}
	mark, text := strconv.Itoa(n)+"~", list[i]
	// Several values of one field are one condition to people.
	parts := strings.SplitN(text, ":", 3)
	for j, other := range list {
		if j == i || len(parts) == 3 && parts[1] == "eq" && strings.HasPrefix(other, parts[0]+":eq:") {
			list[j] = mark + other
		}
	}
	return mark
}

// exportHTTP writes the list a person is looking at as a file. It reads the
// same projected rows as the page, so it never holds more than the page could
// show.
func (a *Engine) exportHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	route, ok := strings.CutPrefix(r.URL.Path, "/export/")
	if !ok || r.Method != "GET" || !editor && a.policy == nil {
		return false
	}
	res := a.resource(route)
	// A history that the server keeps of a number is read like any other list.
	_, history := a.config.Trends[route]
	if res == nil || a.isLine(route) || !history && slices.Contains(a.internal(), route) {
		http.NotFound(w, r)
		return true
	}
	v := a.newView(r)
	// With the name of its lines, the file has a row for every line instead of
	// one for every document.
	lines := v.args.Get("_lines")
	delete(v.args, "_lines")
	child := a.resource(lines)
	if lines != "" && (child == nil || a.config.Lines[lines].Parent != route) {
		http.NotFound(w, r)
		return true
	}
	rows, e := v.chosen(res)
	if e != nil {
		result(w, nil, e)
		return true
	}
	columns, name, of := v.columns(route), route, res
	if child != nil {
		columns, name, of = v.lineColumns(child), lines, child
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.csv"`, name, a.day(0)))
	// Spreadsheets need the mark to read accents correctly.
	fmt.Fprint(w, "\ufeff")
	out := csv.NewWriter(w)
	out.UseCRLF = true
	line := []string{"Number"}
	if child != nil {
		line = append(line, sheetText(res.noun()))
	}
	var codes []*Field
	for _, c := range columns {
		line = append(line, sheetText(c["label"].(string)))
		// A plain number does not say which currency it is in.
		if code := of.field(c["field"].(Field).CurrencyField); code != nil && !slices.Contains(codes, code) && !slices.ContainsFunc(columns, func(c Row) bool { return c["field"].(Field).Name == code.Name }) {
			codes = append(codes, code)
		}
	}
	for _, code := range codes {
		line = append(line, sheetText(code.Label))
	}
	out.Write(line)
	write := func(line []string, x Row) {
		for _, c := range columns {
			f := c["field"].(Field)
			switch value := x[f.Name]; f.kind() {
			case "number":
				line = append(line, inputAmount(f, value, x))
			case "date":
				line = append(line, plain(value))
			default:
				line = append(line, sheetText(v.cell(f, x)))
			}
		}
		for _, code := range codes {
			line = append(line, cmp.Or(plain(x[code.Name]), a.config.AccountingCurrency))
		}
		out.Write(line)
	}
	each(rows, func(x Row) {
		id := x[res.prefix()+"_id"]
		number := res.code() + "-" + plain(id)
		if child == nil {
			write([]string{number}, x)
			return
		}
		list, _ := v.lines(lines, id)
		for _, y := range list {
			write([]string{number, sheetText(v.a.readTitle(*res, a.state.find(route, num(id))))}, y)
		}
	})
	out.Flush()
	return true
}

var signed = regexp.MustCompile(`^[=+\-@\t\r]`)

// sheetText keeps a spreadsheet from running text as a formula.
func sheetText(s string) string {
	if signed.MatchString(s) {
		return "'" + s
	}
	return s
}

// batches lists the actions a caller may run on several records of a list.
func (v *view) batches(route string) []Row {
	var out []Row
	for _, name := range v.a.batchable(route) {
		d := v.a.config.Actions[name]
		var fields, own []Field
		choices := map[string][]Row{}
		for _, k := range d.Inputs {
			f := *v.a.input(d, k)
			if v.a.sameForAll(d, k) {
				choices[k] = []Row{}
				list, _ := v.a.chosen(d, k, Row{})
				for _, row := range list {
					choices[k] = append(choices[k], v.a.context(*v.a.resource(f.Ref), row, 0))
				}
			}
			_, suggested := d.Suggest[k]
			if suggested || slices.ContainsFunc(d.lineRules(), func(rule LineRule) bool { return rule.Spread == k }) {
				own = append(own, f)
			} else if k != d.Self || v.a.policy == nil {
				if f.Default != nil {
					f.Default = v.a.defaultFor(f)
				} else if f.Type == "date" {
					f.Default = v.a.day(0)
				}
				fields = append(fields, f)
			}
		}
		out = append(out, Row{"name": name, "label": v.a.caption(d, name), "description": d.Description, "fields": fields, "choices": choices, "own": own, "lines": len(d.lineRules()) > 0})
	}
	return out
}
func (a *Engine) batchable(route string) []string {
	var out []string
	for name, d := range a.config.Actions {
		if d.Batch && d.Resource == route && a.permits(name, true, a.policy == nil) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// runs names the batch actions that fit one record now.
func (v *view) runs(route string, id any) string {
	x := v.a.state.find(route, num(id))
	var out []string
	for _, name := range v.a.batchable(route) {
		if v.a.unavailable(name, x, v.a.policy == nil) == "" && v.a.alone(v.a.config.Actions[name], x) {
			out = append(out, name)
		}
	}
	if len(v.changes(route)) > 0 && len(v.a.inlineOn(route, x)) > 0 {
		out = append(out, changeEach)
	}
	return strings.Join(out, " ")
}

// alone tells whether an action can run on a record without a person choosing
// anything for it.
func (a *Engine) alone(d Action, x Row) bool {
	for _, rule := range d.lineRules() {
		if rule.Spread != "" && slices.Contains(d.Inputs, rule.Spread) && a.spreadable(d, rule, x, nil) == 0.0 {
			return false
		}
	}
	return !d.Attach.asks() || a.sure(d, x) > 0
}

// sameForAll tells whether an action offers the same records for an input,
// whatever record it runs on.
func (a *Engine) sameForAll(d Action, key string) bool {
	c, limited := d.Choices[key]
	return limited && !c.First && len(c.Match) == 0 && a.input(d, key).Differs == ""
}
func (a *Engine) checkBatch(name string, d Action) error {
	if d.Batch && (d.Event != "" || d.Extension != nil || slices.ContainsFunc(slices.Collect(maps.Keys(d.Choices)), func(k string) bool { return !d.Choices[k].First && !a.sameForAll(d, k) }) || d.Attach.asks() && d.Attach.Suggest == "") {
		return fmt.Errorf("action %s cannot run on several records", name)
	}
	return nil
}

const maxBatch = 200

// runEach runs one action on several records. Every record is its own
// decision with its own version check, so one that no longer fits does not
// stop the others. The answer names what was done and what was not.
func (a *Engine) runEach(name string, in Row, editor bool) (Row, error) {
	d, ok := a.config.Actions[name]
	if !ok || !d.Batch || !a.permits(name, true, editor) {
		return nil, forbidden
	}
	rows := in["rows"]
	delete(in, "rows")
	for k := range in {
		if !slices.Contains(d.Inputs, k) {
			return nil, fmt.Errorf("unknown argument %s", k)
		}
	}
	done, failed, e := a.eachOne(d.Resource, rows, func(b *Engine, r *Resource, x Row) (string, error) {
		return b.doOne(name, d, r, x, in, editor), nil
	})
	if e != nil {
		return nil, e
	}
	return Row{"action": name, "label": a.caption(d, name), "done": done, "failed": failed}, nil
}

// doOne runs an action on one record with these inputs, and with the usual
// ones for what is not given. It answers why it could not.
func (b *Engine) doOne(name string, d Action, r *Resource, x, in Row, editor bool) string {
	if reason := b.unavailable(name, x, editor); reason != "" {
		return reason
	}
	args := Row{"id": x["id"], "version": x["version"]}
	for _, k := range d.Inputs {
		if value, given := in[k]; given {
			// A text that must be unique ends with the number of its record.
			if f := b.input(d, k); f.Unique && f.Type == "string" {
				value = fmt.Sprintf("%v-%s-%d", value, r.code(), num(x["id"]))
			}
			args[k] = value
		} else if value = b.suggestWith(d, k, x, in); value != nil {
			args[k] = value
		} else if k == d.Self && b.policy != nil {
			args[k] = float64(b.actor.User)
		}
	}
	if _, e := b.runAction(name, args, editor); e != nil {
		reason := e.Error()
		if e == conflict {
			reason = staleRow
		}
		for _, k := range d.Inputs {
			reason = strings.ReplaceAll(reason, k, b.input(d, k).Label)
		}
		return reason
	}
	return ""
}
