package binnenkern

import (
	"bytes"
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Calendar programs speak iCalendar, RFC 5545, and invite each other the way
// RFC 5546 says. This file writes both and reads the answers.

const (
	calendarHead = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//binnenkern//calendar//EN\r\nCALSCALE:GREGORIAN\r\n"
	// How far ahead the clock changes of a series without an end are written.
	zoneYears     = 12
	mostIcsBytes  = 1 << 20
	mostIcsEvents = 100
)

// icsWriter writes lines of at most 75 bytes. A longer one goes on in the next,
// which then starts with a space. It never cuts a letter in two.
type icsWriter struct{ bytes.Buffer }

func (w *icsWriter) line(text string) {
	limit := 75
	for len(text) > limit {
		at := limit
		for at > 0 && !utf8.RuneStart(text[at]) {
			at--
		}
		w.WriteString(text[:at] + "\r\n ")
		text, limit = text[at:], 74
	}
	w.WriteString(text + "\r\n")
}

// icsText escapes a text. A line of its own could otherwise add a property.
func icsText(v string) string {
	v = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) && r != utf8.RuneError && r != '\u2028' && r != '\u2029' {
			return r
		}
		return -1
	}, strings.ReplaceAll(v, "\r\n", "\n"))
	return strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\n", `\n`).Replace(v)
}

// icsName is a value of a parameter. It has no way to hold a quote.
func icsName(v string) string {
	v = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		if r == '"' {
			return '\''
		}
		return r
	}, v)
	return `"` + v + `"`
}

// mailto writes an address, which has no spaces or control characters.
func mailto(address string) string {
	return "mailto:" + strings.Map(func(r rune) rune {
		if r <= ' ' || r > '~' {
			return -1
		}
		return r
	}, address)
}

// icsGuest is the one person a message is for. No guest reads who else comes
// from the fields of a message, only from its text.
type icsGuest struct{ name, address, state string }

// icsEvents writes a meeting, and one more event for each day that differs.
// A feed passes no guest.
func (m *meeting) icsEvents(w *icsWriter, now time.Time, organizer *icsGuest, guest *icsGuest, hide bool, link string) {
	c, x := m.c, m.row
	stamp := now.UTC().Format(compactMoment)
	event := func(was, start, end time.Time, own bool) {
		w.line("BEGIN:VEVENT")
		w.line("UID:" + argString(x, c.uid))
		w.line("DTSTAMP:" + stamp)
		if !own {
			w.line(m.icsTime("RECURRENCE-ID", was))
		}
		w.line(m.icsTime("DTSTART", start))
		w.line(m.icsTime("DTEND", end))
		if own && m.repeat != nil {
			w.line("RRULE:" + m.icsRule())
			for _, day := range sortedKeys(m.moved) {
				if m.moved[day][c.cskipped] == true {
					at, _ := momentOf(day)
					w.line(m.icsTime("EXDATE", at))
				}
			}
		}
		w.line(fmt.Sprintf("SEQUENCE:%d", num(x[c.sequence])))
		if hide {
			w.line("SUMMARY:Busy")
			w.line("CLASS:PRIVATE")
		} else {
			w.line("SUMMARY:" + icsText(argString(x, c.title)))
			if v := argString(x, c.place); v != "" {
				w.line("LOCATION:" + icsText(v))
			} else if m.call != "" {
				w.line("LOCATION:" + icsText(m.call))
			}
			if m.call != "" {
				w.line("URL:" + m.call)
			}
			text := argString(x, c.text)
			if link != "" {
				text = strings.TrimSpace(text + "\n\n" + link)
			}
			if text != "" {
				w.line("DESCRIPTION:" + icsText(text))
			}
		}
		if m.canceled() {
			w.line("STATUS:CANCELLED")
		} else {
			w.line("STATUS:CONFIRMED")
		}
		if x[c.free] == true {
			w.line("TRANSP:TRANSPARENT")
		} else {
			w.line("TRANSP:OPAQUE")
		}
		if organizer != nil {
			w.line("ORGANIZER;CN=" + icsName(organizer.name) + ":" + mailto(organizer.address))
		}
		if guest != nil {
			w.line("ATTENDEE;CN=" + icsName(cmp.Or(guest.name, guest.address)) + ";ROLE=REQ-PARTICIPANT;PARTSTAT=" + guest.state + ";RSVP=TRUE:" + mailto(guest.address))
		}
		w.line("END:VEVENT")
	}
	event(m.start, m.start, m.end, true)
	if m.repeat == nil || m.canceled() {
		return
	}
	for _, day := range sortedKeys(m.moved) {
		if y := m.moved[day]; y[c.cskipped] != true {
			was, _ := momentOf(day)
			start, _ := momentOf(y[c.cstart])
			end, _ := momentOf(y[c.cend])
			event(was, start, end, false)
		}
	}
}

// icsTime writes a moment. A series names its zone, because it follows the
// clock there. A single meeting is a moment that is the same everywhere.
func (m *meeting) icsTime(name string, t time.Time) string {
	switch {
	case m.whole():
		return name + ";VALUE=DATE:" + t.UTC().Format(compactDay)
	case m.repeat != nil && m.zone != time.UTC && m.zone.String() != "UTC":
		return name + ";TZID=" + m.zone.String() + ":" + t.In(m.zone).Format(compactLocal)
	}
	return name + ":" + t.UTC().Format(compactMoment)
}

// icsRule is the rule of a series. Its end is a moment for others and a day
// for us.
func (m *meeting) icsRule() string {
	r := *m.repeat
	if t, e := time.Parse(compactDay, r.until); e == nil && !m.whole() {
		hour, minute, second := m.start.In(m.zone).Clock()
		return r.rule(wallTime(m.zone, t.Year(), t.Month(), t.Day(), hour, minute, second).Format(compactMoment))
	}
	return r.String()
}

// icsZones describes the zones of some series: when their clocks change.
func icsZones(w *icsWriter, list []*meeting, now time.Time) {
	from, zones := map[string]time.Time{}, map[string]*time.Location{}
	for _, m := range list {
		if name := m.zone.String(); m.repeat != nil && !m.whole() && name != "UTC" {
			if at, ok := from[name]; !ok || m.start.Before(at) {
				from[name], zones[name] = m.start, m.zone
			}
		}
	}
	for _, name := range sortedKeys(zones) {
		zone := zones[name]
		w.line("BEGIN:VTIMEZONE")
		w.line("TZID:" + name)
		offset := func(seconds int) string {
			sign := "+"
			if seconds < 0 {
				sign, seconds = "-", -seconds
			}
			return fmt.Sprintf("%s%02d%02d", sign, seconds/3600, seconds/60%60)
		}
		start, _ := from[name].In(zone).ZoneBounds()
		if start.IsZero() {
			start = time.Date(earliestYear, 1, 1, 0, 0, 0, 0, zone)
		}
		last := now.AddDate(zoneYears, 0, 0)
		type kind struct {
			summer   bool
			from, to int
			short    string
		}
		var order []kind
		when := map[kind][]string{}
		for t, n := start, 0; n < 4*(zoneYears+230) && !t.After(last); n++ {
			_, before := t.Add(-time.Second).In(zone).Zone()
			short, after := t.In(zone).Zone()
			k := kind{t.In(zone).IsDST(), before, after, short}
			if when[k] == nil {
				order = append(order, k)
			}
			when[k] = append(when[k], t.UTC().Add(time.Duration(before)*time.Second).Format(compactLocal))
			_, next := t.In(zone).ZoneBounds()
			if next.IsZero() {
				break
			}
			t = next
		}
		for _, k := range order {
			what := "STANDARD"
			if k.summer {
				what = "DAYLIGHT"
			}
			w.line("BEGIN:" + what)
			w.line("DTSTART:" + when[k][0])
			w.line("TZOFFSETFROM:" + offset(k.from))
			w.line("TZOFFSETTO:" + offset(k.to))
			w.line("TZNAME:" + icsText(k.short))
			for part := range slices.Chunk(when[k][1:], 30) {
				w.line("RDATE:" + strings.Join(part, ","))
			}
			w.line("END:" + what)
		}
		w.line("END:VTIMEZONE")
	}
}

// icsLine is one property that was read.
type icsLine struct {
	name, value string
	with        map[string]string
}

var icsProperty = regexp.MustCompile(`^[A-Za-z0-9-]{1,60}$`)

// readIcs reads the events of a calendar somebody sent, and what it is for.
func readIcs(raw []byte) (method string, events [][]icsLine, e error) {
	head, events, e := readCalendar(raw, mostIcsBytes, mostIcsEvents)
	return strings.ToUpper(head["METHOD"]), events, e
}

// readCalendar reads what a calendar says about itself, and its events.
func readCalendar(raw []byte, mostBytes, mostEvents int) (about map[string]string, events [][]icsLine, e error) {
	if len(raw) > mostBytes || !utf8.Valid(raw) {
		return nil, nil, fmt.Errorf("this calendar cannot be read")
	}
	text := strings.NewReplacer("\r\n ", "", "\r\n\t", "", "\n ", "", "\n\t", "").Replace(string(raw))
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if head, _, _ := strings.Cut(strings.TrimLeft(text, "\ufeff\n "), "\n"); !strings.EqualFold(strings.TrimSpace(head), "BEGIN:VCALENDAR") {
		return nil, nil, fmt.Errorf("this is not a calendar")
	}
	about = map[string]string{}
	var open []string
	for line := range strings.SplitSeq(text, "\n") {
		x, ok := readIcsLine(line)
		if !ok {
			continue
		}
		switch x.name {
		case "BEGIN":
			if len(open) >= 6 {
				return nil, nil, fmt.Errorf("this calendar cannot be read")
			}
			if open = append(open, strings.ToUpper(x.value)); len(open) == 2 && open[1] == "VEVENT" {
				if len(events) >= mostEvents {
					return nil, nil, fmt.Errorf("this calendar holds too many events")
				}
				events = append(events, nil)
			}
		case "END":
			if len(open) == 0 || open[len(open)-1] != strings.ToUpper(x.value) {
				return nil, nil, fmt.Errorf("this calendar cannot be read")
			}
			open = open[:len(open)-1]
		default:
			if len(open) == 1 {
				about[x.name] = x.value
			}
			if len(open) == 2 && open[1] == "VEVENT" {
				events[len(events)-1] = append(events[len(events)-1], x)
			}
		}
	}
	return about, events, nil
}

// readIcsLine takes a line apart. A colon or semicolon in quotes belongs to the
// value of a parameter.
func readIcsLine(line string) (icsLine, bool) {
	out := icsLine{with: map[string]string{}}
	var parts []string
	quoted, from, colon := false, 0, -1
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '"':
			quoted = !quoted
		case ';':
			if !quoted {
				parts = append(parts, line[from:i])
				from = i + 1
			}
		case ':':
			if !quoted {
				parts, colon = append(parts, line[from:i]), i
			}
		}
		if colon >= 0 {
			break
		}
	}
	if colon < 0 || !icsProperty.MatchString(parts[0]) || len(parts) > 40 {
		return out, false
	}
	out.name, out.value = strings.ToUpper(parts[0]), strings.TrimSpace(line[colon+1:])
	for _, p := range parts[1:] {
		if name, value, ok := strings.Cut(p, "="); ok {
			out.with[strings.ToUpper(name)] = strings.Trim(value, `"`)
		}
	}
	return out, true
}

// icsPlain takes the escapes out of a text.
func icsPlain(v string) string {
	return strings.NewReplacer(`\\`, `\`, `\;`, ";", `\,`, ",", `\n`, "\n", `\N`, "\n").Replace(v)
}

// moment reads the time of a property, in its zone if it names one we know.
func (x icsLine) moment(usual *time.Location) (time.Time, bool) {
	if t, e := time.Parse(compactMoment, x.value); e == nil {
		return t, true
	}
	if t, e := time.Parse(compactDay, x.value); e == nil {
		return t, true
	}
	zone := usual
	if name := x.with["TZID"]; name != "" {
		if z := icsZone(name); z != nil {
			zone = z
		}
	}
	t, e := time.Parse(compactLocal, x.value)
	return wallTime(zone, t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second()), e == nil
}
