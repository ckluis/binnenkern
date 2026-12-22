package binnenkern

import (
	"fmt"
	"maps"
	"math"
	"math/big"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/currency"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
	"golang.org/x/text/number"
)

type Preferences struct{ Locale, Zone, Measures string }
type Region struct{ Language, DateFormat, Direction string }
type Translation struct {
	Label, Description, Answer, ScopedAnswer string
	Terms                                    []string
}
type BusinessCalendar struct {
	Zone        string
	Open, Close int
	Holidays    []string
	Days        []int
}
type ExchangeRate struct{ From, To, Date, Factor, Source string }
type ExecutionContext struct {
	Application, Tenant, Plane, Language, Locale, Direction, ViewerZone, BusinessZone, Measures, AccountingCurrency string
	Catalog                                                                                                         int64
}

func validZone(z string) bool {
	if z == "" || z == "Local" {
		return false
	}
	_, err := time.LoadLocation(z)
	return err == nil
}
func (a *Engine) validateRegion() error {
	c := a.config
	for _, r := range a.model {
		for _, f := range r.Fields {
			if f.CurrencyField == "" {
				continue
			}
			code := r.field(f.CurrencyField)
			if f.Type != "number" || f.Unit != "" || f.historyExcluded() || code == nil || code.Type != "string" || code.Optional || code.historyExcluded() || len(code.Enum) == 0 || slices.ContainsFunc(code.Enum, func(k string) bool { return !isMoney(k) }) {
				return fmt.Errorf("invalid currency binding on %s", f.Name)
			}
		}
	}
	if c.AccountingCurrency != "" && !isMoney(c.AccountingCurrency) {
		return fmt.Errorf("invalid accounting currency")
	}
	for name, r := range c.Regions {
		tag, e := language.Parse(name)
		base, _ := tag.Base()
		if e != nil || name != tag.String() || r.Language != base.String() || r.Direction != "ltr" && r.Direction != "rtl" || !slices.Contains([]string{"2006-01-02", "02-01-2006", "02.01.2006", "02/01/2006", "Jan 2"}, r.DateFormat) {
			return fmt.Errorf("invalid region %s", name)
		}
	}
	for lang := range c.Translations {
		if !slices.ContainsFunc(slices.Collect(maps.Values(c.Regions)), func(r Region) bool { return r.Language == lang }) {
			return fmt.Errorf("translation without region %s", lang)
		}
	}
	for _, id := range append(slices.Clone(a.opt.Identities), Identity{Preferences: c.Defaults}) {
		p := id.Preferences
		if p.Zone != "" && !validZone(p.Zone) || p.Locale != "" && c.Regions[p.Locale].Language == "" || p.Measures != "" && p.Measures != "metric" && p.Measures != "US" {
			return fmt.Errorf("invalid regional preferences")
		}
	}
	for name, b := range c.Calendars {
		if !ident.MatchString(name) || !validZone(b.Zone) || b.Open < 0 || b.Close > 24 || b.Open >= b.Close || len(b.Days) == 0 {
			return fmt.Errorf("invalid working hours %s", name)
		}
		for _, day := range b.Days {
			if day < 0 || day > 6 {
				return fmt.Errorf("invalid weekday")
			}
		}
		for _, h := range b.Holidays {
			if _, e := time.Parse(time.DateOnly, h); e != nil {
				return fmt.Errorf("invalid holiday")
			}
		}
	}
	seen := map[string]bool{}
	for name, r := range c.ExchangeRates {
		k := r.From + r.To + r.Date
		n, e := decimalValue(r.Factor)
		_, dateErr := time.Parse(time.DateOnly, r.Date)
		if !ident.MatchString(name) || !isMoney(r.From) || !isMoney(r.To) || r.From == r.To || seen[k] || r.Source == "" || dateErr != nil || e != nil || n.Sign() <= 0 {
			return fmt.Errorf("invalid exchange rate %s", name)
		}
		seen[k] = true
	}
	return nil
}
func (a *Engine) preferences(id Identity, accept string) Preferences {
	p := id.Preferences
	if p.Locale == "" && accept != "" {
		tags, _, _ := language.ParseAcceptLanguage(accept)
		keys := slices.Sorted(maps.Keys(a.config.Regions))
		for _, tag := range tags {
			if _, ok := a.config.Regions[tag.String()]; ok {
				p.Locale = tag.String()
				break
			}
			base, _ := tag.Base()
			for _, k := range keys {
				if a.config.Regions[k].Language == base.String() {
					p.Locale = k
					break
				}
			}
			if p.Locale != "" {
				break
			}
		}
	}
	if p.Locale == "" {
		p.Locale = a.config.Defaults.Locale
	}
	if p.Zone == "" {
		p.Zone = a.config.Defaults.Zone
	}
	if p.Measures == "" {
		p.Measures = a.config.Defaults.Measures
	}
	return p
}
func (a *Engine) execution() ExecutionContext {
	p := a.preferences(a.actor, "")
	reg := a.config.Regions[p.Locale]
	if reg.Language == "" {
		reg = Region{"en", "Jan 2", "ltr"}
		p.Locale = "en-US"
	}
	if p.Zone == "" {
		p.Zone = a.location().String()
	}
	return ExecutionContext{a.config.Name, a.opt.Tenant, "tenant", reg.Language, p.Locale, reg.Direction, p.Zone, a.location().String(), p.Measures, a.config.AccountingCurrency, a.version}
}
func (a *Engine) translation(key string) Translation {
	return a.config.Translations[a.execution().Language][key]
}
func (a *Engine) tr(key, fallback string) string {
	if s := a.translation(key).Label; s != "" {
		return s
	}
	return fallback
}
func (a *Engine) localized(f Field) Field {
	t := a.translation(f.Name)
	if t.Label != "" {
		f.Label = t.Label
	}
	if t.Description != "" {
		f.Description = t.Description
	}
	if len(t.Terms) > 0 {
		f.Synonyms = append(slices.Clone(f.Synonyms), t.Terms...)
	}
	return f
}
func (a *Engine) viewerDate(s any) string {
	text := fmt.Sprint(s)
	d, e := time.Parse(time.DateOnly, text)
	if e != nil {
		d, e = time.Parse(time.RFC3339Nano, text)
		if e != nil {
			return "—"
		}
		z, _ := time.LoadLocation(a.execution().ViewerZone)
		d = d.In(z)
	}
	layout := a.config.Regions[a.execution().Locale].DateFormat
	if layout == "" {
		layout = "Jan 2"
	}
	return d.Format(layout)
}

// fullDate always names the year, as a document on paper has to.
func (a *Engine) fullDate(s any) string {
	layout := a.config.Regions[a.execution().Locale].DateFormat
	d, e := time.Parse(time.DateOnly, fmt.Sprint(s))
	switch {
	case e != nil:
		return a.viewerDate(s)
	case layout == "" || layout == "Jan 2":
		layout = "Jan 2, 2006"
	case !strings.Contains(layout, "06"):
		layout += " 2006"
	}
	return d.Format(layout)
}
func (a *Engine) display(unit string, n float64) string {
	ctx := a.execution()
	if unit == "USD" && ctx.Locale == "en-US" {
		return formatUSD(n)
	}
	p := message.NewPrinter(language.Make(ctx.Locale))
	if isMoney(unit) {
		u, _ := currency.ParseISO(unit)
		scale, _ := currency.Standard.Rounding(u)
		return p.Sprintf("%v", number.Decimal(n, number.Scale(scale))) + " " + unit
	}
	if ctx.Measures == "US" {
		if to := map[string]string{"kg": "lb", "km": "mi", "m": "ft", "L": "galUS", "C": "F"}[unit]; to != "" {
			value, err := a.measure(strconv.FormatFloat(n, 'f', -1, 64), unit, to, "")
			if err == nil {
				n, _ = strconv.ParseFloat(value["value"].(string), 64)
				unit = to
			}
		}
	}
	return strings.TrimSpace(p.Sprintf("%v", number.Decimal(n, number.MaxFractionDigits(4))) + " " + unit)
}
func (a *Engine) usd(n float64) string { return a.display("USD", n) }

func (b BusinessCalendar) due(start time.Time, seconds int) (time.Time, error) {
	loc, err := time.LoadLocation(b.Zone)
	if err != nil {
		return time.Time{}, err
	}
	remaining := time.Duration(seconds) * time.Second
	t := start.In(loc)
	for i := 0; i < 3660; i++ {
		y, m, d := t.Date()
		if slices.Contains(b.Days, int(t.Weekday())) && !slices.Contains(b.Holidays, t.Format(time.DateOnly)) {
			open := time.Date(y, m, d, b.Open, 0, 0, 0, loc)
			close := time.Date(y, m, d, b.Close, 0, 0, 0, loc)
			if t.Before(open) {
				t = open
			}
			if t.Before(close) {
				if remaining <= close.Sub(t) {
					return t.Add(remaining).UTC(), nil
				}
				remaining -= close.Sub(t)
			}
		}
		t = time.Date(y, m, d+1, 0, 0, 0, 0, loc)
	}
	return time.Time{}, fmt.Errorf("deadline outside calendar horizon")
}

type measureUnit struct{ Dimension, Scale, Offset string }

var units = map[string]measureUnit{
	"kg": {"mass", "1", "0"}, "g": {"mass", "0.001", "0"}, "lb": {"mass", "0.45359237", "0"}, "oz": {"mass", "0.028349523125", "0"},
	"m": {"length", "1", "0"}, "km": {"length", "1000", "0"}, "mi": {"length", "1609.344", "0"}, "ft": {"length", "0.3048", "0"},
	"C": {"temperature", "1", "0"}, "F": {"temperature", "5/9", "32"}, "K": {"temperature", "1", "273.15"},
	"L": {"volume", "1", "0"}, "galUS": {"volume", "3.785411784", "0"}, "galUK": {"volume", "4.54609", "0"},
	"hours": {"time", "3600", "0"}, "min": {"time", "60", "0"}, "s": {"time", "1", "0"},
}
var decimalPattern = regexp.MustCompile("^-?[0-9]{1,24}([.][0-9]{1,18})?$")

func decimalValue(s string) (*big.Rat, error) {
	if !decimalPattern.MatchString(s) {
		return nil, fmt.Errorf("use a plain decimal string")
	}
	n, _ := new(big.Rat).SetString(s)
	return n, nil
}
func isMoney(s string) bool {
	if len(s) != 3 || s != strings.ToUpper(s) || s == "XXX" {
		return false
	}
	_, e := currency.ParseISO(s)
	return e == nil
}
func (a *Engine) measure(value, from, to, date string) (Row, error) {
	n, e := decimalValue(value)
	if e != nil {
		return nil, e
	}
	out := Row{"from": from, "unit": to, "catalog": a.version}
	if isMoney(from) && isMoney(to) {
		src, _ := currency.ParseISO(from)
		prec, _ := currency.Standard.Rounding(src)
		if v, _, ok := strings.Cut(value, "."); ok && len(value)-len(v)-1 > prec {
			return nil, fmt.Errorf("invalid %s precision", from)
		}
		if from != to {
			found := false
			for key, r := range a.config.ExchangeRates {
				if r.Date == date && r.From == from && r.To == to {
					factor, _ := decimalValue(r.Factor)
					n.Mul(n, factor)
					out["rate"], out["source"], out["date"], out["factor"] = key, r.Source, r.Date, r.Factor
					found = true
					break
				}
			}
			if !found {
				return nil, fmt.Errorf("an approved rate for the exact date and currency pair is required")
			}
		}
		dst, _ := currency.ParseISO(to)
		scale, _ := currency.Standard.Rounding(dst)
		out["value"] = n.FloatString(scale)
		out["dimension"] = "money"
		return out, nil
	}
	x, y := units[from], units[to]
	if x.Dimension == "" || x.Dimension != y.Dimension {
		return nil, fmt.Errorf("incompatible dimensions or unknown units")
	}
	rat := func(s string) *big.Rat { r, _ := new(big.Rat).SetString(s); return r }
	n.Sub(n, rat(x.Offset))
	n.Mul(n, rat(x.Scale))
	n.Quo(n, rat(y.Scale))
	n.Add(n, rat(y.Offset))
	out["dimension"] = x.Dimension
	out["value"] = strings.TrimRight(strings.TrimRight(n.FloatString(9), "0"), ".")
	return out, nil
}
func (a *Engine) regionalHTTP(w http.ResponseWriter, r *http.Request) bool {
	switch r.URL.Path {
	case "/api/context":
		if r.Method != "GET" {
			w.WriteHeader(405)
			return true
		}
		reply(w, a.execution())
	case "/api/measure":
		if r.Method != "POST" {
			w.WriteHeader(405)
			return true
		}
		v, e := parse(r)
		if e != nil {
			result(w, nil, e)
			return true
		}
		if err := validateArguments(measureSchema(), v); err != nil {
			result(w, nil, err)
			return true
		}
		out, e := a.measure(argString(v, "value"), argString(v, "from"), argString(v, "to"), argString(v, "date"))
		result(w, out, e)
	default:
		return false
	}
	return true
}
func measureSchema() Row {
	s := Row{"type": "string"}
	return schema(Row{"value": s, "from": s, "to": s, "date": s}, "value", "from", "to")
}

// Convert the canonical wire decimal once. The existing record API uses
// float64, so require minor units within its exact integer range.
func minorUnits(n float64, unit string) (int64, bool) {
	s := moneyScale(unit)
	if s < 0 {
		return 0, false
	}
	text := strconv.FormatFloat(n, 'f', -1, 64)
	left, right, _ := strings.Cut(text, ".")
	if len(right) > s {
		return 0, false
	}
	minor, e := strconv.ParseInt(left+right+strings.Repeat("0", s-len(right)), 10, 64)
	return minor, e == nil && minor > -1<<52 && minor < 1<<52
}
func moneyScale(code string) int {
	if !isMoney(code) {
		return -1
	}
	u, _ := currency.ParseISO(code)
	n, _ := currency.Standard.Rounding(u)
	return n
}
func (a *Engine) fieldMeasure(key string, n float64) (string, error) {
	model := a.model
	if a.policy != nil {
		// A unit is a definition. A role may total an empty list of hidden records.
		model = a.root.model
	}
	for _, r := range model {
		if f := r.field(key); f != nil && f.Unit != "" {
			return a.display(f.Unit, n), nil
		}
	}
	return "", fmt.Errorf("no declared unit for %s", key)
}
func validMinor(n float64, unit string) bool { _, ok := minorUnits(n, unit); return ok && n >= 0 }
func (f Field) currencyValid(r Resource, x Row) bool {
	if f.CurrencyField == "" || x[f.Key] == nil {
		return true
	}
	code := r.field(f.CurrencyField)
	if code == nil {
		return false
	}
	n, ok := x[f.Key].(float64)
	return ok && validMinor(n, fmt.Sprint(x[code.Key]))
}

// exact always writes the minor units, so a column of amounts lines up.
func (a *Engine) exact(unit string, n float64) string {
	text := a.display(unit, n)
	if unit == "USD" && a.execution().Locale == "en-US" && !strings.Contains(text, ".") {
		return text + ".00"
	}
	return text
}
func (a *Engine) whole(n float64) string {
	return message.NewPrinter(language.Make(a.execution().Locale)).Sprintf("%v", number.Decimal(math.Round(n), number.Scale(0)))
}
func (v *view) exact(key string, n float64) string { return v.a.exact(v.field(key).Unit, n) }

// inputAmount fills a number input. Money keeps its minor units.
func inputAmount(f Field, v any) string {
	if n, ok := v.(float64); ok && isMoney(f.Unit) {
		return strconv.FormatFloat(n, 'f', moneyScale(f.Unit), 64)
	}
	return plain(v)
}

// moment is a point in time as short as it can be: the time for today, the day
// and the time for anything else.
func (a *Engine) moment(s any) string { return a.clock(s, false) }

// stamp is a point in time in full, for paper that is read on another day.
func (a *Engine) stamp(s any) string { return a.clock(s, true) }
func (a *Engine) clock(s any, full bool) string {
	t, e := time.Parse(time.RFC3339Nano, fmt.Sprint(s))
	if e != nil {
		if full {
			return a.fullDate(s)
		}
		return a.viewerDate(s)
	}
	z, e := time.LoadLocation(a.execution().ViewerZone)
	if e != nil {
		z = time.UTC
	}
	t = t.In(z)
	switch {
	case full:
		return a.fullDate(t.Format(time.DateOnly)) + " " + t.Format("15:04")
	case t.Format(time.DateOnly) == a.now().In(z).Format(time.DateOnly):
		return t.Format("15:04")
	}
	return a.viewerDate(s) + " " + t.Format("15:04")
}
