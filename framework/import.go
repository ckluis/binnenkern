package binnenkern

import (
	_ "embed"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

//go:embed import.js
var importJS string

// Import lets people add records from a CSV file. A person sees which column
// fills which field and what happens to every row before anything is saved.
// Rows with a problem are left out and listed. The others are saved together.
type Import struct {
	Label  string `json:"Label,omitempty"`
	Fields []string
	// Fixed values are chosen once for the whole file, such as the bank account.
	Fixed []string `json:"Fixed,omitempty"`
	// Key tells whether a row is there already. With Repeat, the same row can
	// occur several times, such as two equal card payments on one day. Then a
	// file adds only as many as are missing.
	Key    []string `json:"Key,omitempty"`
	Repeat bool     `json:"Repeat,omitempty"`
	// Split amounts can also come as two columns, money in and money out.
	Split []string `json:"Split,omitempty"`
	// Names lists further headers that a field is known by. A split amount
	// adds + or - to its name for the two columns.
	Names map[string][]string `json:"Names,omitempty"`
	// By names a field of the linked record that a file can use for it, such as
	// the code of a meter. Its number and title still work.
	By map[string]string `json:"By,omitempty"`
	// Batch is a text field that names the import. It makes undo possible.
	Batch string `json:"Batch,omitempty"`
}

const (
	maxImportBytes = 4 * 1024 * 1024
	maxImportRows  = 5000
	shownPerState  = 100
)

func isImportPreview(path string) bool {
	return strings.HasPrefix(path, "/import/") && strings.HasSuffix(path, "/preview")
}
func (a *Engine) checkImports() error {
	for route, m := range a.config.Imports {
		r := a.resource(route)
		if r == nil || a.isLine(route) || len(m.Fields) == 0 {
			return fmt.Errorf("invalid import of %s", route)
		}
		usable := func(name string) bool {
			f := r.field(name)
			return f != nil && !f.Managed && !f.Derived && f.Key != "id" && f.Key != "version"
		}
		seen := map[string]bool{}
		for _, name := range append(slices.Clone(m.Fields), m.Fixed...) {
			if !usable(name) || seen[name] || name == m.Batch {
				return fmt.Errorf("invalid field %s in the import of %s", name, route)
			}
			seen[name] = true
		}
		for _, name := range m.Key {
			if !seen[name] {
				return fmt.Errorf("the import of %s compares %s, but does not read it", route, name)
			}
		}
		for _, name := range m.Split {
			if !slices.Contains(m.Fields, name) || r.field(name).Type != "number" {
				return fmt.Errorf("invalid split amount %s in the import of %s", name, route)
			}
		}
		for name := range m.Names {
			if !slices.Contains(m.Fields, strings.TrimRight(name, "+-")) {
				return fmt.Errorf("unknown field %s in the import of %s", name, route)
			}
		}
		for name, by := range m.By {
			f := r.field(name)
			if !slices.Contains(m.Fields, name) || f.Ref == "" {
				return fmt.Errorf("invalid link %s in the import of %s", name, route)
			}
			if code := a.resource(f.Ref).fieldOrNil(by); code == nil || code.Type != "string" || code.protected() {
				return fmt.Errorf("invalid field %s to find %s by in the import of %s", by, name, route)
			}
		}
		if f := r.field(m.Batch); m.Batch != "" && (!usable(m.Batch) || f.Type != "string" || !f.Optional || len(f.Enum) > 0) {
			return fmt.Errorf("invalid batch field %s in the import of %s", m.Batch, route)
		}
		if m.Repeat && len(m.Key) == 0 {
			return fmt.Errorf("the import of %s needs a key", route)
		}
	}
	return nil
}

// importOf adds the fields of an administrator to what a file can fill.
func (a *Engine) importOf(route string) (Import, bool) {
	m, ok := a.config.Imports[route]
	if r := a.resource(route); ok && r != nil {
		m.Fields = slices.Clone(m.Fields)
		for _, f := range r.Fields {
			if f.Own != nil && f.Formula == "" && (a.policy == nil || f.Own.changes(a.actor.Role)) {
				m.Fields = append(m.Fields, f.Name)
			}
		}
	}
	return m, ok
}

func every(names []string, ok func(string) bool) bool {
	return !slices.ContainsFunc(names, func(name string) bool { return !ok(name) })
}

// target is one thing a column can fill.
type target struct {
	field *Field
	name  string
	label string
	sign  int
}

func (m Import) targets(r *Resource, p *phrases) []target {
	var out []target
	for _, name := range m.Fields {
		f := r.field(name)
		if f == nil {
			continue
		}
		out = append(out, target{f, name, f.Label, 0})
		if slices.Contains(m.Split, name) {
			out = append(out, target{f, name + "+", p.with("{1}, money in", f.Label), 1}, target{f, name + "-", p.with("{1}, money out", f.Label), -1})
		}
	}
	return out
}

// importable tells a page what a caller may import, and which imports can
// still be taken back. It is nil when the caller may not import anything.
func (v *view) importable(route string) Row {
	a := v.a
	m, ok := a.importOf(route)
	r := a.resource(route)
	if !ok || r == nil || !a.mayWrite(route, false, a.policy == nil) {
		return nil
	}
	var fixed, fields []Field
	if !every(append(slices.Clone(m.Fixed), m.Key...), func(name string) bool { return r.field(name) != nil }) {
		return nil
	}
	for _, name := range m.Fixed {
		f := *r.field(name)
		if value, ok := v.given(f); ok {
			f.Default = value
		} else if f.Ref != "" {
			if a.state.size(f.Ref) == 1 {
				f.Default = a.state.all(f.Ref)[0]["id"]
			}
		}
		fixed = append(fixed, f)
	}
	for _, name := range m.Fields {
		if f := r.field(name); f != nil {
			fields = append(fields, *f)
		}
	}
	out := Row{"route": route, "label": a.say(m.Label), "fixed": fixed, "fields": fields, "limit": maxImportRows}
	if m.Batch != "" {
		type batch struct {
			name        string
			count, used int
			last        int
		}
		var list []*batch
		byName := map[string]*batch{}
		key := r.field(m.Batch).Key
		for _, x := range a.narrowedBy(&a.state, route, []Condition{{Field: m.Batch, Op: "present"}}) {
			name := argString(x, key)
			if name == "" {
				continue
			}
			b := byName[name]
			if b == nil {
				b = &batch{name: name}
				byName[name] = b
				list = append(list, b)
			}
			b.count++
			b.last = num(x["id"])
			if a.used(&a.state, r, x) {
				b.used++
			}
		}
		slices.SortFunc(list, func(x, y *batch) int { return y.last - x.last })
		rows := []Row{}
		for _, b := range list[:min(len(list), 12)] {
			rows = append(rows, Row{"name": b.name, "count": b.count, "used": b.used})
		}
		out["batches"] = rows
	}
	return out
}

// used tells whether work started on an imported record.
func (a *Engine) used(s *State, r *Resource, x Row) bool {
	for name, l := range a.config.Lifecycles {
		if l.Resource == r.Route && r.field(name).Follows != "" {
			if argString(x, r.field(name).Key) != "" {
				return true
			}
			continue
		}
		if l.Resource == r.Route && !slices.Contains(l.Allowed[""], argString(x, r.field(name).Key)) {
			return true
		}
	}
	for _, other := range a.model {
		for _, f := range other.Fields {
			if f.Ref == r.Route && len(s.where(other.Route, f.Key, x["id"])) > 0 {
				return true
			}
			if f.Many == r.Route && slices.ContainsFunc(s.all(other.Route), func(y Row) bool { return slices.Contains(several(y[f.Key]), num(x["id"])) }) {
				return true
			}
		}
	}
	return false
}

// readCSV finds the separator, the header and the rows below it. Many banks
// write a few lines about the account above the header.
func readCSV(text string) (header []string, rows [][]string, lines []int, e error) {
	text = strings.TrimPrefix(text, "\ufeff")
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return nil, nil, nil, errors.New("this is not a text file. Save it as CSV first")
	}
	var best [][]string
	most := 0
	for _, comma := range []rune{',', ';', '\t', '|'} {
		in := csv.NewReader(strings.NewReader(text))
		in.Comma, in.LazyQuotes, in.FieldsPerRecord = comma, true, -1
		in.TrimLeadingSpace = comma != '\t'
		var list [][]string
		var places []int
		row, e := in.Read()
		for ; e == nil; row, e = in.Read() {
			at, _ := in.FieldPos(0)
			list, places = append(list, row), append(places, at)
		}
		if e != io.EOF {
			continue
		}
		wide, count := widest(list)
		if wide > 1 && wide*count > most {
			best, lines, most = list, places, wide*count
		}
	}
	if best == nil {
		return nil, nil, nil, errors.New("no columns found. Use a file with commas, semicolons or tabs between the values")
	}
	wide, _ := widest(best)
	at := -1
	told := func(cell string) bool {
		_, number := readNumber(cell, ".")
		_, day := readDate(cell, "dmy")
		return number || day
	}
	var above [][]string
	for i, row := range best[:min(len(best), 40)] {
		if filled(row) < max(2, wide-1) {
			continue
		}
		if !slices.ContainsFunc(row, told) {
			at = i
		} else if len(row) < wide {
			// Perhaps the number of the account, above the header.
			above = append(above, row)
			continue
		}
		break
	}
	if at >= 0 && len(above) > 0 {
		// Nothing of the table may get lost. So this is only the header when some
		// column below it has numbers or days, and no row above it has them in the
		// same columns as the table.
		in := map[int]bool{}
		for _, row := range best[at+1:] {
			for i, cell := range row {
				in[i] = in[i] || told(cell)
			}
		}
		alike := func(row []string) bool {
			for i, cell := range row {
				if strings.TrimSpace(cell) != "" && told(cell) != in[i] {
					return false
				}
			}
			return true
		}
		if slices.ContainsFunc(above, alike) || !slices.Contains(slices.Collect(maps.Values(in)), true) {
			at = -1
		}
	}
	if at >= 0 {
		for _, cell := range best[at] {
			header = append(header, strings.TrimSpace(cell))
		}
	} else {
		for i := range slices.MaxFunc(best, func(x, y []string) int { return len(x) - len(y) }) {
			header = append(header, fmt.Sprintf("Column %d", i+1))
		}
	}
	return header, best[at+1:], lines[at+1:], nil
}

// widest is the most common number of filled cells, and how often it occurs.
func widest(list [][]string) (int, int) {
	counts := map[int]int{}
	for _, row := range list {
		if n := len(row); n > 1 && filled(row) > 1 {
			counts[n]++
		}
	}
	wide, count := 0, 0
	for _, n := range slices.Sorted(maps.Keys(counts)) {
		if counts[n] >= count {
			wide, count = n, counts[n]
		}
	}
	return wide, count
}
func filled(row []string) int {
	n := 0
	for _, cell := range row {
		if strings.TrimSpace(cell) != "" {
			n++
		}
	}
	return n
}

var threeParts = regexp.MustCompile(`^(\d{1,4})[./\- ](\d{1,2})[./\- ](\d{2,4})(?:[T ,].*)?$`)

// readDate accepts the usual ways to write a day. Order settles 03/04/2026.
func readDate(text, order string) (string, bool) {
	text = strings.TrimSpace(text)
	if len(text) < 6 || len(text) > 40 {
		return "", false
	}
	if m := threeParts.FindStringSubmatch(text); m != nil {
		x, _ := strconv.Atoi(m[1])
		y, _ := strconv.Atoi(m[2])
		z, _ := strconv.Atoi(m[3])
		year, month, day := z, x, y
		switch {
		case len(m[1]) == 4:
			year, month, day = x, y, z
		case order == "dmy":
			month, day = y, x
		}
		if len(m[1]) == 4 && len(m[3]) > 2 || len(m[1]) == 3 || len(m[1]) != 4 && len(m[3]) == 3 {
			return "", false
		}
		if year < 100 {
			year += 2000
		}
		d := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
		if d.Day() != day || int(d.Month()) != month || year < 1900 {
			return "", false
		}
		return d.Format(time.DateOnly), true
	}
	for _, layout := range []string{"20060102", "2 Jan 2006", "2 January 2006", "Jan 2, 2006", "January 2, 2006", "Jan 2 2006", "2-Jan-2006", "2-Jan-06", "2 Jan 06", time.RFC3339} {
		if d, e := time.Parse(layout, text); e == nil && d.Year() >= 1900 {
			return d.Format(time.DateOnly), true
		}
	}
	return "", false
}

// dateOrder reads a whole column, because one 25/12 settles it for every row.
func dateOrder(cells []string) (order string, sure bool) {
	loose := false
	for _, cell := range cells {
		m := threeParts.FindStringSubmatch(strings.TrimSpace(cell))
		if m == nil || len(m[1]) == 4 {
			continue
		}
		x, _ := strconv.Atoi(m[1])
		y, _ := strconv.Atoi(m[2])
		if x > 12 && y <= 12 {
			return "dmy", true
		}
		if y > 12 && x <= 12 {
			return "mdy", true
		}
		loose = loose || x != y
	}
	return "", !loose
}

var amount = regexp.MustCompile(`^[0-9][0-9.,]*$|^[.,][0-9]+$`)

func bare(text string) (string, bool) {
	text = strings.TrimSpace(strings.NewReplacer("\u2212", "-", "\u00a0", "", "\u202f", "", "'", "", "\u2019", "").Replace(text))
	minus := false
	if strings.HasPrefix(text, "(") && strings.HasSuffix(text, ")") {
		text, minus = text[1:len(text)-1], true
	}
	upper := strings.ToUpper(text)
	for _, tail := range []string{"DR", "CR"} {
		if strings.HasSuffix(upper, tail) {
			text, minus = text[:len(text)-2], minus || tail == "DR"
			break
		}
	}
	text = strings.TrimFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.Is(unicode.Sc, r)
	})
	// A currency code before or after the number.
	if f := strings.Fields(text); len(f) == 2 {
		if isMoney(f[0]) {
			text = f[1]
		} else if isMoney(f[1]) {
			text = f[0]
		}
	}
	if s, ok := strings.CutPrefix(text, "-"); ok {
		text, minus = s, !minus
	} else if s, ok := strings.CutSuffix(text, "-"); ok {
		text, minus = s, !minus
	}
	text = strings.TrimPrefix(text, "+")
	text = strings.ReplaceAll(strings.TrimFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.Is(unicode.Sc, r) }), " ", "")
	return text, minus
}

// readNumber reads an amount with the given decimal sign.
func readNumber(text, point string) (float64, bool) {
	digits, minus := bare(text)
	if !amount.MatchString(digits) {
		return 0, false
	}
	other := ","
	if point == "," {
		other = "."
	}
	whole, part, _ := strings.Cut(digits, point)
	// 1,234 has groups of three. 12,34 with a decimal point is a mistake.
	for i, group := range strings.Split(whole, other) {
		if i > 0 && len(group) != 3 {
			return 0, false
		}
	}
	if strings.ContainsAny(part, ".,") {
		return 0, false
	}
	n, e := strconv.ParseFloat(strings.ReplaceAll(whole, other, "")+"."+part+"0", 64)
	if e != nil {
		return 0, false
	}
	if minus && n != 0 {
		n = -n
	}
	return n, true
}

// decimalSign finds out whether 1.234,50 or 1,234.50 is meant.
func decimalSign(cells []string) (point string, sure bool) {
	loose := false
	for _, cell := range cells {
		digits, _ := bare(cell)
		if !amount.MatchString(digits) {
			continue
		}
		dot, comma := strings.LastIndex(digits, "."), strings.LastIndex(digits, ",")
		switch {
		case dot >= 0 && comma >= 0:
			if dot > comma {
				return ".", true
			}
			return ",", true
		case dot >= 0 && strings.Count(digits, ".") == 1 && len(digits)-dot != 4:
			return ".", true
		case comma >= 0 && strings.Count(digits, ",") == 1 && len(digits)-comma != 4:
			return ",", true
		case strings.Count(digits, ".") > 1:
			return ",", true
		case strings.Count(digits, ",") > 1:
			return ".", true
		}
		loose = loose || dot >= 0 || comma >= 0
	}
	return ".", !loose
}

// guess matches headers with fields by their names.
func (m Import) guess(a *Engine, r *Resource, header []string, rows [][]string) []string {
	out := make([]string, len(header))
	taken := map[string]bool{}
	list := m.targets(r, a.words())
	// A file from elsewhere can have English headers in any language.
	english := map[string]string{}
	if a.words() != nil {
		for _, t := range a.main().config.Imports[r.Route].targets(a.main().resource(r.Route), nil) {
			english[t.name] = t.label
		}
	}
	fits := func(t target, at int) bool {
		seen := 0
		for _, row := range rows[:min(len(rows), 60)] {
			if at >= len(row) || strings.TrimSpace(row[at]) == "" {
				continue
			}
			seen++
			ok := true
			switch {
			case t.field.Type == "date":
				_, dmy := readDate(row[at], "dmy")
				_, mdy := readDate(row[at], "mdy")
				ok = dmy || mdy
			case t.field.Type == "number" || t.field.Type == "integer" && t.field.Ref == "":
				_, dot := readNumber(row[at], ".")
				_, comma := readNumber(row[at], ",")
				ok = dot || comma
			}
			if ok {
				return true
			}
		}
		return seen == 0
	}
	for _, exact := range []bool{true, false} {
		for _, t := range list {
			free := t.name
			if t.sign != 0 {
				free = strings.TrimRight(t.name, "+-")
			}
			if taken[t.name] || taken[free] || t.sign == 0 && (taken[t.name+"+"] || taken[t.name+"-"]) {
				continue
			}
			names := slices.Clone(m.Names[t.name])
			if t.sign == 0 {
				short := strings.TrimPrefix(strings.TrimSuffix(t.name, "_fk"), r.prefix()+"_")
				names = append(names, t.label, t.name, label(short))
			} else {
				names = append(names, t.label)
			}
			if name := english[t.name]; name != "" {
				names = append(names, name)
			}
			for at, title := range header {
				if out[at] != "" || !fits(t, at) {
					continue
				}
				have := " " + strings.Join(words(title), " ") + " "
				hit := slices.ContainsFunc(names, func(name string) bool {
					want := " " + strings.Join(words(name), " ") + " "
					return have == want || !exact && len(want) > 5 && strings.Contains(have, want)
				})
				if hit {
					out[at] = t.name
					taken[t.name] = true
					break
				}
			}
		}
	}
	return out
}

// linked finds the record a cell names: by number, by ID or by its title.
func (a *Engine) linked(cache map[string]map[string]int, route, text string) (int, bool) {
	r := a.resource(route)
	if r == nil {
		return 0, false
	}
	list := cache[route]
	if list == nil {
		list = map[string]int{}
		for _, x := range a.state.all(route) {
			id := num(x["id"])
			title := strings.Join(words(a.recordTitle(*r, x)), " ")
			// Two records with one title leave a doubt that only a number settles.
			if _, double := list[title]; double {
				list[title] = 0
			} else {
				list[title] = id
			}
		}
		for _, x := range a.state.all(route) {
			id := num(x["id"])
			list[fmt.Sprint(id)] = id
			list[fmt.Sprintf("%s %d", fold(r.prefix()), id)] = id
		}
		cache[route] = list
	}
	id := list[strings.Join(words(text), " ")]
	return id, id > 0
}

// codedBy finds the one record with a text in a field, such as the meter that
// an import names. It is 0 when there is none, or more than one.
func (a *Engine) codedBy(cache map[string]map[string]int, route, by, text string) int {
	r := a.resource(route)
	if r == nil || r.field(by) == nil {
		return 0
	}
	at := route + "." + by
	list := cache[at]
	if list == nil {
		list = map[string]int{}
		key := r.field(by).Key
		for _, x := range a.state.all(route) {
			code := fold(strings.TrimSpace(argString(x, key)))
			if _, double := list[code]; double {
				list[code] = 0
			} else if code != "" {
				list[code] = num(x["id"])
			}
		}
		cache[at] = list
	}
	return list[fold(text)]
}

type importInput struct {
	Name    string   `json:"name"`
	Text    string   `json:"text"`
	Columns []string `json:"columns"`
	Fixed   Row      `json:"fixed"`
	Order   string   `json:"order"`
	Decimal string   `json:"decimal"`
}

// runImport reads a file. A preview works on a copy and saves nothing.
func (a *Engine) runImport(route string, in importInput, preview bool) (Row, error) {
	m, _ := a.importOf(route)
	r := a.resource(route)
	// Fields this role cannot see are not part of its import.
	seen := func(name string) bool { return r.field(name) != nil }
	if !every(m.Fixed, seen) || !every(m.Key, seen) {
		return nil, errors.New("this import needs a field you have no access to")
	}
	m.Fields = slices.DeleteFunc(slices.Clone(m.Fields), func(name string) bool { return !seen(name) })
	header, rows, lines, e := readCSV(in.Text)
	if e != nil {
		return nil, e
	}
	if len(rows) > maxImportRows {
		return nil, fmt.Errorf("this file has %d rows. Split it into files of at most %d", len(rows), maxImportRows)
	}
	targets := m.targets(r, a.words())
	if in.Columns == nil {
		in.Columns = m.guess(a, r, header, rows)
	}
	at := map[string]int{}
	for i, name := range in.Columns {
		if name == "" {
			continue
		}
		if i >= len(header) || !slices.ContainsFunc(targets, func(t target) bool { return t.name == name }) {
			return nil, fmt.Errorf("unknown column %s", name)
		}
		if _, double := at[name]; double {
			return nil, fmt.Errorf("two columns fill %s", name)
		}
		at[name] = i
	}
	cell := func(row []string, name string) string {
		if i, ok := at[name]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}
	var days, amounts []string
	for _, t := range targets {
		for _, row := range rows {
			if t.field.Type == "date" {
				days = append(days, cell(row, t.name))
			} else if t.field.Type == "number" {
				amounts = append(amounts, cell(row, t.name))
			}
		}
	}
	order, orderSure := dateOrder(days)
	if in.Order != "" && !(orderSure && order != "") {
		order = in.Order
	}
	if order != "dmy" && order != "mdy" {
		order = "dmy"
		if a.config.AccountingCurrency == "USD" || a.execution().Locale == "en-US" {
			order = "mdy"
		}
	}
	point, pointSure := decimalSign(amounts)
	if !pointSure && (in.Decimal == "." || in.Decimal == ",") {
		point = in.Decimal
	}
	fixed := Row{}
	var missing []string
	for _, name := range m.Fixed {
		f := r.field(name)
		v := in.Fixed[name]
		if v == nil || v == "" {
			if !f.Optional {
				missing = append(missing, f.Label)
			}
			continue
		}
		if !f.check(v) || f.Ref != "" && a.state.find(f.Ref, num(v)) == nil {
			return nil, fmt.Errorf("invalid %s", name)
		}
		fixed[name] = v
	}
	for name := range in.Fixed {
		if !slices.Contains(m.Fixed, name) {
			return nil, fmt.Errorf("unknown value %s", name)
		}
	}
	for _, name := range m.Fields {
		f := r.field(name)
		_, whole := at[name]
		_, plus := at[name+"+"]
		_, less := at[name+"-"]
		if whole && (plus || less) {
			return nil, fmt.Errorf("%s comes from one column, or from money in and money out", f.Label)
		}
		if !whole && !plus && !less && !f.Optional && f.Default == nil && f.From == "" {
			missing = append(missing, f.Label)
		}
	}
	var columns []Row
	for i, title := range header {
		c := Row{"header": title, "field": "", "samples": []string{}}
		if i < len(in.Columns) {
			c["field"] = in.Columns[i]
		}
		samples := []string{}
		for _, row := range rows {
			if i < len(row) && strings.TrimSpace(row[i]) != "" {
				if samples = append(samples, strings.TrimSpace(row[i])); len(samples) == 3 {
					break
				}
			}
		}
		c["samples"] = samples
		columns = append(columns, c)
	}
	var fields []Row
	for _, t := range targets {
		fields = append(fields, Row{"name": t.name, "label": t.label, "required": t.sign == 0 && !t.field.Optional && t.field.Default == nil, "kind": t.field.kind()})
	}
	out := Row{"columns": columns, "fields": fields, "missing": missing, "order": order, "orderSure": orderSure, "decimal": point, "decimalSure": pointSure}
	if missing == nil {
		out["missing"] = []string{}
	}
	full := a.writer()
	target := *full.resource(route)
	key := func(x func(string) any) string {
		var parts []string
		for _, name := range m.Key {
			v := x(name)
			if s, ok := v.(string); ok {
				v = strings.Join(words(s), " ")
			}
			parts = append(parts, plain(v))
		}
		return strings.Join(parts, "\x00")
	}
	had, met := map[string]int{}, map[string]int{}
	if len(m.Key) > 0 {
		for _, x := range full.state.all(route) {
			had[key(func(name string) any { return x[target.field(name).Key] })]++
		}
	}
	taken := map[string]bool{}
	s := full.state.clone()
	s.held = []change{}
	batch := ""
	if m.Batch != "" {
		batch = a.batchName(&s, target, m.Batch, in.Name)
	}
	links := map[string]map[string]int{}
	counts := map[string]int{"new": 0, "duplicate": 0, "wrong": 0}
	shown := []Row{}
	made := []int{}
	for i, row := range rows {
		if filled(row) == 0 {
			continue
		}
		values := maps.Clone(fixed)
		problem := ""
		fail := func(text string, args ...any) {
			if problem == "" {
				problem = fmt.Sprintf(text, args...)
			}
		}
		for _, name := range m.Fields {
			f := r.field(name)
			text := cell(row, name)
			_, plus := at[name+"+"]
			_, less := at[name+"-"]
			if plus || less {
				in, out := cell(row, name+"+"), cell(row, name+"-")
				x, okay := readNumber(in, point)
				y, fine := readNumber(out, point)
				if in != "" && !okay || out != "" && !fine {
					fail("%s is not an amount", f.Label)
				} else if in == "" && out == "" {
					fail("%s is empty", f.Label)
				} else {
					values[name] = f.round(decimal(x).Sub(decimal(x), decimal(max(y, -y))))
				}
				continue
			}
			if text == "" {
				if _, mapped := at[name]; mapped && !f.Optional && f.Default == nil && f.From == "" {
					fail("%s is empty", f.Label)
				}
				continue
			}
			if by := m.By[name]; by != "" {
				if id := a.codedBy(links, f.Ref, by, text); id > 0 {
					values[name] = float64(id)
					continue
				}
			}
			value, e := a.readCell(links, *f, text, order, point)
			if e != nil {
				fail("%s: %v", f.Label, e)
				continue
			}
			values[name] = value
		}
		state := "new"
		k := ""
		if problem == "" && len(missing) == 0 && len(m.Key) > 0 {
			k = key(func(name string) any { return values[name] })
			met[k]++
			if m.Repeat && met[k] <= had[k] {
				state = "duplicate"
			} else if !m.Repeat && had[k] > 0 {
				state = "duplicate"
			} else if !m.Repeat && met[k] > 1 {
				fail("the same row occurs twice in this file")
			}
		}
		if problem == "" && state == "new" && len(missing) == 0 {
			if a.policy != nil {
				if e := a.checkRoleInput(*r, 0, values); e != nil {
					fail("%v", e)
				}
			}
			for name, v := range values {
				if f := target.field(name); f.Unique && v != nil {
					id := name + "\x00" + plain(v)
					if taken[id] || len(full.state.where(route, f.Key, v)) > 0 {
						fail("%v", f.taken(v, strings.ToLower(target.noun())))
					}
					taken[id] = true
				}
			}
			if problem == "" {
				entry := maps.Clone(values)
				if m.Batch != "" {
					entry[m.Batch] = batch
				}
				id := max(s.Sequences[route], s.last(route)) + 1
				x, e := full.applyDocument(&s, target, 0, entry, true, "")
				for i := 0; e == nil && i < len(target.Fields); i++ {
					if f := target.Fields[i]; !f.check(x[f.Key]) {
						e = fmt.Errorf("%s is missing", f.Label)
					}
				}
				if e != nil {
					s.remove(route, id)
					fail("%v", e)
				} else {
					made = append(made, id)
				}
			}
		}
		if problem != "" {
			state = "wrong"
		}
		counts[state]++
		if counts[state] <= shownPerState {
			cells := []string{}
			for i := range header {
				text := ""
				if i < len(row) {
					text = strings.TrimSpace(row[i])
				}
				cells = append(cells, text)
			}
			read := Row{}
			for name, v := range values {
				if f := r.field(name); slices.Contains(m.Fields, name) && v != nil {
					if n, ok := v.(float64); ok && f.Unit != "" {
						read[name] = a.exact(f.Unit, n)
					} else {
						read[name] = plain(v)
					}
				}
			}
			shown = append(shown, Row{"line": lines[i], "cells": cells, "values": read, "state": state, "problem": problem})
		}
	}
	for _, name := range target.Fields {
		for i, line := range shown {
			if text, _ := line["problem"].(string); strings.Contains(text, name.Name) {
				shown[i]["problem"] = strings.ReplaceAll(text, name.Name, name.Label)
			}
		}
	}
	out["rows"], out["counts"] = shown, counts
	if preview || len(missing) > 0 {
		if !preview {
			return nil, fmt.Errorf("choose a column for %s", strings.Join(missing, ", "))
		}
		return out, nil
	}
	if len(made) == 0 {
		return nil, errors.New("there is nothing new to import in this file")
	}
	// Totals above the records settle once per parent, not once per row.
	held := s.held
	s.held = nil
	last := map[string]change{}
	for _, c := range held {
		parents := c.resource.Route
		for _, f := range c.resource.Fields {
			if f.Ref != "" {
				parents += "|" + plain(c.before[f.Key]) + ">" + plain(c.after[f.Key])
			}
		}
		last[parents] = c
	}
	for _, name := range slices.Sorted(maps.Keys(last)) {
		if e := full.carry(&s, last[name].resource, last[name].before, last[name].after); e != nil {
			return nil, e
		}
	}
	if a.policy != nil {
		for _, id := range made {
			if a.state.scope.show(route, s.find(route, id)) == nil {
				return nil, forbidden
			}
		}
	}
	root := a
	if a.root != nil {
		root = a.root
	}
	if e := root.commit(s); e != nil {
		return nil, e
	}
	return Row{"route": route, "counts": counts, "rows": slices.DeleteFunc(shown, func(x Row) bool { return x["state"] != "wrong" }), "batch": batch, "first": made[0], "last": made[len(made)-1], "followed": a.afterImport(route, made)}, nil
}

// readCell turns the text of a cell into the value of a field.
func (a *Engine) readCell(links map[string]map[string]int, f Field, text, order, point string) (any, error) {
	// Our own export marks a text that a spreadsheet would run as a formula.
	if len(text) > 1 && text[0] == '\'' && signed.MatchString(text[1:]) {
		text = text[1:]
	}
	switch f.kind() {
	case "link":
		id, ok := a.linked(links, f.Ref, text)
		if !ok {
			return nil, fmt.Errorf("there is no single record called %s", text)
		}
		return float64(id), nil
	case "several":
		var ids []int
		for _, name := range strings.FieldsFunc(text, func(c rune) bool { return c == ',' || c == ';' }) {
			id, ok := a.linked(links, f.Many, strings.TrimSpace(name))
			if !ok {
				return nil, fmt.Errorf("there is no single record called %s", strings.TrimSpace(name))
			}
			ids = append(ids, id)
		}
		return joinSeveral(ids), nil
	case "choice":
		for _, v := range f.Enum {
			if strings.EqualFold(v, text) || strings.EqualFold(label(v), text) {
				return v, nil
			}
		}
		return nil, fmt.Errorf("%s is not one of the choices", text)
	case "yesno":
		switch strings.ToLower(text) {
		case "yes", "true", "1", "y", "x":
			return true, nil
		case "no", "false", "0", "n":
			return false, nil
		}
		return nil, errors.New("use Yes or No")
	case "date":
		v, ok := readDate(text, order)
		if !ok {
			return nil, fmt.Errorf("%s is not a date", text)
		}
		return v, nil
	case "number":
		n, ok := readNumber(text, point)
		if !ok {
			return nil, fmt.Errorf("%s is not a number", text)
		}
		if !f.check(n) {
			return nil, fmt.Errorf("%s is not possible here", text)
		}
		return n, nil
	}
	if !f.check(text) {
		if f.Limit > 0 && utf8.RuneCountInString(text) > f.Limit {
			return nil, fmt.Errorf("longer than %d characters", f.Limit)
		}
		return nil, errors.New("has signs that are not allowed")
	}
	return text, nil
}

// batchName makes a name for an import that no earlier import has.
func (a *Engine) batchName(s *State, r Resource, field, file string) string {
	f := r.field(field)
	file = strings.Join(strings.Fields(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return ' '
		}
		return c
	}, filepath.Base(strings.ReplaceAll(file, `\`, "/")))), " ")
	if file == "" || file == "." || file == "/" {
		file = "CSV file"
	}
	stamp := " · " + a.now().In(a.location()).Format("2006-01-02 15:04")
	most := 120
	if f.Limit > 0 {
		most = min(most, f.Limit)
	}
	for n := 1; ; n++ {
		tail := stamp
		if n > 1 {
			tail += fmt.Sprintf(" (%d)", n)
		}
		head := []rune(file)
		name := string(head[:min(len(head), max(1, most-utf8.RuneCountInString(tail)))]) + tail
		if len(s.where(r.Route, f.Key, name)) == 0 {
			return name
		}
	}
}

// undoImport removes every record of one import, as long as no work started on
// any of them.
func (a *Engine) undoImport(route, batch string) (Row, error) {
	m := a.config.Imports[route]
	if m.Batch == "" || batch == "" {
		return nil, missing
	}
	full := a.writer()
	r := *full.resource(route)
	s := full.state.clone()
	rows := slices.Clone(s.where(route, r.field(m.Batch).Key, batch))
	if len(rows) == 0 {
		return nil, missing
	}
	used := 0
	for _, x := range rows {
		if a.state.find(route, num(x["id"])) == nil {
			return nil, forbidden
		}
		if full.used(&s, &r, x) {
			used++
		}
	}
	if used > 0 {
		return nil, fmt.Errorf("%d of the %d rows are in use already. Undo that first", used, len(rows))
	}
	if s.Sequences == nil {
		s.Sequences = map[string]int{}
	}
	for _, x := range rows {
		s.Sequences[route] = max(s.Sequences[route], num(x["id"]))
		s.remove(route, num(x["id"]))
	}
	done := map[string]bool{}
	for _, x := range rows {
		parents := ""
		for _, f := range r.Fields {
			if f.Ref != "" {
				parents += "|" + plain(x[f.Key])
			}
		}
		if !done[parents] {
			done[parents] = true
			if e := full.carry(&s, r, x, nil); e != nil {
				return nil, e
			}
		}
	}
	root := a
	if a.root != nil {
		root = a.root
	}
	if e := root.commit(s); e != nil {
		return nil, e
	}
	return Row{"route": route, "removed": len(rows)}, nil
}
func (a *Engine) importHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	rest, ok := strings.CutPrefix(r.URL.Path, "/import/")
	if !ok || r.Method != "POST" {
		return false
	}
	route, step, _ := strings.Cut(rest, "/")
	if _, ok := a.config.Imports[route]; !ok || a.resource(route) == nil {
		result(w, nil, missing)
		return true
	}
	if !a.mayWrite(route, false, editor) {
		result(w, nil, forbidden)
		return true
	}
	if step == "undo" {
		batch := ""
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			in, _ := parse(r)
			batch = argString(in, "batch")
		} else if r.ParseForm() == nil {
			batch = r.PostForm.Get("batch")
		}
		v, e := a.undoImport(route, batch)
		result(w, v, e)
		return true
	}
	if step != "" && step != "preview" {
		result(w, nil, missing)
		return true
	}
	raw, e := parse(r)
	var in importInput
	if e == nil {
		e = strictJSON(encode(raw), &in)
	}
	if e != nil {
		http.Error(w, "expected the text of a file and its columns", 422)
		return true
	}
	v, e := a.runImport(route, in, step == "preview")
	result(w, v, e)
	return true
}
