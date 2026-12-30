package binnenkern

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

var (
	quarterPattern = regexp.MustCompile(`^[0-9]{4}-Q[1-4]$`)
	monthPattern   = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])$`)
	yearPattern    = regexp.MustCompile(`^[0-9]{4}$`)
)

// span turns a period into its first and last day. A period is a month such as
// 2026-11, a fiscal quarter such as 2026-Q4, a fiscal year such as 2026, or two
// days such as 2026-11-05..2026-12-04. Either end of a range can be left open.
func (a *Engine) span(period string) (from, until string, ok bool) {
	var start time.Time
	months, year, part := 0, 0, 0
	fiscal := max(1, a.config.FiscalStart)
	switch {
	case quarterPattern.MatchString(period):
		fmt.Sscanf(period, "%d-Q%d", &year, &part)
		start, months = time.Date(year, time.Month(fiscal+(part-1)*3), 1, 0, 0, 0, 0, time.UTC), 3
	case monthPattern.MatchString(period):
		fmt.Sscanf(period, "%d-%d", &year, &part)
		start, months = time.Date(year, time.Month(part), 1, 0, 0, 0, 0, time.UTC), 1
	case yearPattern.MatchString(period):
		fmt.Sscanf(period, "%d", &year)
		start, months = time.Date(year, time.Month(fiscal), 1, 0, 0, 0, 0, time.UTC), 12
	default:
		first, last, found := strings.Cut(period, "..")
		if !found || first+last == "" {
			return "", "", false
		}
		for _, day := range []string{first, last} {
			if _, e := time.Parse(time.DateOnly, day); day != "" && e != nil {
				return "", "", false
			}
		}
		return first, last, first == "" || last == "" || first <= last
	}
	return start.Format(time.DateOnly), start.AddDate(0, months, -1).Format(time.DateOnly), true
}

// prior is the period of the same kind just before this one.
func (a *Engine) prior(period string) string {
	from, until, ok := a.span(period)
	if !ok || from == "" || until == "" {
		return ""
	}
	first, _ := time.Parse(time.DateOnly, from)
	last, _ := time.Parse(time.DateOnly, until)
	switch {
	case quarterPattern.MatchString(period):
		return a.quarterAt(first, -1)
	case monthPattern.MatchString(period):
		return first.AddDate(0, -1, 0).Format("2006-01")
	case yearPattern.MatchString(period):
		return first.AddDate(-1, 0, 0).Format("2006")
	}
	days := int(last.Sub(first).Hours()/24) + 1
	return first.AddDate(0, 0, -days).Format(time.DateOnly) + ".." + first.AddDate(0, 0, -1).Format(time.DateOnly)
}

// following is the period after a month, quarter or year.
func (a *Engine) following(period string) string {
	from, _, ok := a.span(period)
	first, e := time.Parse(time.DateOnly, from)
	switch {
	case !ok || e != nil:
		return ""
	case quarterPattern.MatchString(period):
		return a.quarterAt(first, 1)
	case monthPattern.MatchString(period):
		return first.AddDate(0, 1, 0).Format("2006-01")
	case yearPattern.MatchString(period):
		return first.AddDate(1, 0, 0).Format("2006")
	}
	return ""
}

// periodName writes a period for a heading.
func (a *Engine) periodName(period string) string {
	from, until, ok := a.span(period)
	switch {
	case !ok:
		return ""
	case monthPattern.MatchString(period):
		d, _ := time.Parse(time.DateOnly, from)
		return a.when(d, "January 2006")
	case quarterPattern.MatchString(period):
		return period[5:] + " " + period[:4]
	case yearPattern.MatchString(period):
		return period
	case from == "":
		return a.sayWith("Through {1}", a.readableDay(until))
	case until == "":
		return a.sayWith("From {1}", a.readableDay(from))
	case from == until:
		return a.readableDay(from)
	}
	// A whole month or year has a name of its own.
	first, _ := time.Parse(time.DateOnly, from)
	if first.Day() == 1 && until == first.AddDate(0, 1, -1).Format(time.DateOnly) {
		return a.when(first, "January 2006")
	}
	if a.config.FiscalStart < 2 && first.YearDay() == 1 && until == first.AddDate(1, 0, -1).Format(time.DateOnly) {
		return from[:4]
	}
	return a.sayWith("{1} to {2}", a.readableDay(from), a.readableDay(until))
}

// periods lists the current month, quarter or year and those before it.
func (a *Engine) periods(kind string, count int) ([]string, error) {
	now := a.now().In(a.location())
	period := now.Format("2006-01")
	switch kind {
	case "month":
	case "quarter":
		period = a.quarter(0)
	case "year":
		period = a.quarter(0)[:4]
	default:
		return nil, fmt.Errorf("expected month, quarter or year")
	}
	if count < 0 {
		// Those that still come, the last one first.
		count = min(-count, 60)
		for range count {
			period = a.following(period)
		}
	}
	out := []string{}
	for range min(count, 60) {
		out = append(out, period)
		period = a.prior(period)
	}
	return out, nil
}

// through is everything up to the last day of a period.
func (a *Engine) through(period string) string {
	if _, until, ok := a.span(period); ok && until != "" {
		return ".." + until
	}
	return ""
}

// path resolves a field, or a field of a linked record such as
// jln_jrn_fk.jrn_date. The second result owns the last field.
func (a *Engine) path(r *Resource, key string) (*Field, *Resource) {
	own, next, linked := strings.Cut(key, ".")
	f := r.fieldOrNil(own)
	if !linked || f == nil {
		return f, r
	}
	if f.protected() || f.Ref == "" {
		return nil, nil
	}
	to := a.resource(f.Ref)
	return to.fieldOrNil(next), to
}

// dateField accepts a visible date of the resource or of a linked record.
func (a *Engine) dateField(r *Resource, key string) bool {
	f, _ := a.path(r, key)
	return f != nil && !f.protected()
}

// during tells whether a stored date falls in a period. Many records share a
// day, so each day is worked out once.
func (a *Engine) during(period string) func(any) bool {
	from, until, ok := a.span(period)
	known := map[any]bool{}
	return func(value any) bool {
		if in, done := known[value]; done {
			return in
		}
		day := a.localDate(value)
		in := false
		if _, e := time.Parse(time.DateOnly, day); e != nil {
			in = period == "unknown"
		} else {
			in = ok && day >= from && (until == "" || day <= until)
		}
		known[value] = in
		return in
	}
}

// dateOf reads the date of a stored record, also from a linked one.
func (a *Engine) dateOf(r *Resource, key string) func(Row) any {
	own, next, linked := strings.Cut(key, ".")
	f := r.field(own)
	if !linked {
		return func(x Row) any { return x[f.Key] }
	}
	k := a.resource(f.Ref).field(next).Key
	return func(x Row) any { return a.state.find(f.Ref, num(x[f.Key]))[k] }
}

func (a *Engine) periodRows(rows []Row, key, period string) []Row {
	if period == "" || period == "all" {
		return rows
	}
	if period == "current" {
		period = a.quarter(0)
	}
	in := a.during(period)
	own, next, linked := strings.Cut(key, ".")
	var to *Resource
	if linked {
		if r := a.dated(own); r != nil {
			to = a.resource(r.field(own).Ref)
		}
		if to.fieldOrNil(next) == nil {
			return []Row{}
		}
	}
	out := []Row{}
	for _, x := range rows {
		value := x[own]
		if linked {
			value = a.state.find(to.Route, num(value))[to.field(next).Key]
		}
		if in(value) {
			out = append(out, x)
		}
	}
	return out
}
func (a *Engine) isPeriod(period string) bool {
	_, _, ok := a.span(period)
	return ok
}
