package binnenkern

import (
	"fmt"
	"iter"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A meeting repeats by the wall clock of its own time zone. A meeting at nine
// stays at nine when the clocks change, for whoever looks from wherever.
//
// The rule is one text, a small part of the recurrence rules of RFC 5545, such
// as FREQ=WEEKLY;BYDAY=MO,WE;UNTIL=20270630. UNTIL is the last day on which it
// can take place, in the zone of the meeting.
type recurrence struct {
	every    string // DAILY, WEEKLY, MONTHLY or YEARLY
	interval int
	days     []time.Weekday
	// A month has a day of the month, or a weekday such as the second Tuesday.
	// -1 counts from the end.
	day, nth int
	until    string
	count    int
}

const (
	mostTimes        = 1000 // meetings of one series with a count
	mostInterval     = 99
	latestYear       = 2200
	earliestYear     = 1970
	mostOccurrences  = 5000 // in one answer
	longestMeeting   = 31 * 24 * time.Hour
	compactMoment    = "20060102T150405Z"
	compactLocal     = "20060102T150405"
	compactDay       = "20060102"
	mostCalendarSpan = 400 * 24 * time.Hour
)

var (
	dayCodes  = []string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}
	nthDay    = regexp.MustCompile(`^(-1|[1-5])(SU|MO|TU|WE|TH|FR|SA)$`)
	wordOrder = map[int]string{1: "first", 2: "second", 3: "third", 4: "fourth", 5: "fifth", -1: "last"}
)

// mondayFirst counts the days of a week from Monday.
func mondayFirst(d time.Weekday) int { return (int(d) + 6) % 7 }

func readRepeat(text string) (*recurrence, error) {
	bad := func() (*recurrence, error) { return nil, fmt.Errorf("%q is not a way to repeat", cut(text, 60)) }
	if len(text) > 200 {
		return bad()
	}
	r := &recurrence{interval: 1}
	seen := map[string]bool{}
	var byDay string
	for part := range strings.SplitSeq(text, ";") {
		name, value, ok := strings.Cut(part, "=")
		if !ok || seen[name] || value == "" {
			return bad()
		}
		seen[name] = true
		n, e := strconv.Atoi(value)
		number := e == nil && strconv.Itoa(n) == value
		switch name {
		case "FREQ":
			if !slices.Contains([]string{"DAILY", "WEEKLY", "MONTHLY", "YEARLY"}, value) {
				return bad()
			}
			r.every = value
		case "INTERVAL":
			if !number || n < 1 || n > mostInterval {
				return nil, fmt.Errorf("repeat every 1 to %d days, weeks, months or years", mostInterval)
			}
			r.interval = n
		case "COUNT":
			if !number || n < 1 || n > mostTimes {
				return nil, fmt.Errorf("a meeting repeats 1 to %d times", mostTimes)
			}
			r.count = n
		case "UNTIL":
			t, e := time.Parse(compactDay, value)
			if e != nil || t.Year() < earliestYear || t.Year() > latestYear {
				return nil, fmt.Errorf("choose a last day between %d and %d", earliestYear, latestYear)
			}
			r.until = value
		case "BYDAY":
			byDay = value
		case "BYMONTHDAY":
			if !number || n < -1 || n == 0 || n > 31 {
				return bad()
			}
			r.day = n
		default:
			return bad()
		}
	}
	if r.every == "" || r.count > 0 && r.until != "" || r.day != 0 && r.every != "MONTHLY" || r.day != 0 && byDay != "" {
		return bad()
	}
	switch {
	case byDay == "":
	case r.every == "WEEKLY":
		for code := range strings.SplitSeq(byDay, ",") {
			i := slices.Index(dayCodes, code)
			if i < 0 || slices.Contains(r.days, time.Weekday(i)) {
				return bad()
			}
			r.days = append(r.days, time.Weekday(i))
		}
		slices.SortFunc(r.days, func(x, y time.Weekday) int { return mondayFirst(x) - mondayFirst(y) })
	case r.every == "MONTHLY":
		m := nthDay.FindStringSubmatch(byDay)
		if m == nil {
			return bad()
		}
		r.nth, _ = strconv.Atoi(m[1])
		r.days = []time.Weekday{time.Weekday(slices.Index(dayCodes, m[2]))}
	default:
		return bad()
	}
	return r, nil
}

// settle fills in what the first day decides.
func (r *recurrence) settle(first time.Time) {
	if r.every == "WEEKLY" && len(r.days) == 0 {
		r.days = []time.Weekday{first.Weekday()}
	}
	if r.every == "MONTHLY" && r.nth == 0 && r.day == 0 {
		r.day = first.Day()
	}
}

// String is the one way to write a rule, so two that mean the same are equal.
func (r recurrence) String() string { return r.rule(r.until) }
func (r recurrence) rule(until string) string {
	out := "FREQ=" + r.every
	if r.interval > 1 {
		out += ";INTERVAL=" + strconv.Itoa(r.interval)
	}
	switch {
	case r.nth != 0:
		out += ";BYDAY=" + strconv.Itoa(r.nth) + dayCodes[r.days[0]]
	case len(r.days) > 0:
		codes := make([]string, len(r.days))
		for i, d := range r.days {
			codes[i] = dayCodes[d]
		}
		out += ";BYDAY=" + strings.Join(codes, ",")
	case r.day != 0:
		out += ";BYMONTHDAY=" + strconv.Itoa(r.day)
	}
	if r.count > 0 {
		out += ";COUNT=" + strconv.Itoa(r.count)
	}
	if until != "" {
		out += ";UNTIL=" + until
	}
	return out
}

// words says the rule the way people do.
func (r recurrence) words(p *phrases) string {
	unit := map[string]string{"DAILY": "day", "WEEKLY": "week", "MONTHLY": "month", "YEARLY": "year"}[r.every]
	out := p.say("Every " + unit)
	if r.interval == 2 {
		out = p.say("Every second " + unit)
	} else if r.interval > 2 {
		out = p.with("Every {1} "+unit+"s", strconv.Itoa(r.interval))
	}
	working := []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday}
	switch {
	case r.nth != 0:
		out = p.with("{1} on the {2} {3}", out, p.say(wordOrder[r.nth]), p.say(r.days[0].String()))
	case slices.Equal(r.days, working):
		if out = p.with("{1} from Monday to Friday", out); r.interval == 1 {
			out = p.say("Every working day")
		}
	case len(r.days) > 0:
		names := make([]string, len(r.days))
		for i, d := range r.days {
			names[i] = p.say(d.String())
		}
		out = p.with("{1} on {2}", out, p.listed(names))
	case r.day == -1:
		out = p.with("{1} on the last day", out)
	case r.day != 0:
		out = p.with("{1} on day {2}", out, strconv.Itoa(r.day))
	}
	if r.count > 0 {
		out += ", " + p.counted(r.count, "time")
	}
	if t, e := time.Parse(compactDay, r.until); e == nil {
		out = p.with("{1} until {2}", out, p.when(t, "2 January 2006"))
	}
	return out
}

// listed joins names with commas, and "and" before the last one.
func (p *phrases) listed(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return p.with("{1} and {2}", strings.Join(names[:len(names)-1], ", "), names[len(names)-1])
}

// wallTime is the moment a clock on the wall shows a time. When the clocks go
// back, a time comes twice and the first one counts. When they go forward, a
// time is left out, and the meeting starts as much later.
func wallTime(zone *time.Location, y int, m time.Month, d, hour, minute, second int) time.Time {
	wall := time.Date(y, m, d, hour, minute, second, 0, time.UTC)
	at := func(near time.Time) time.Time {
		_, offset := near.In(zone).Zone()
		return wall.Add(-time.Duration(offset) * time.Second)
	}
	shows := func(t time.Time) bool { return t.In(zone).Format(compactLocal) == wall.Format(compactLocal) }
	before, after := at(wall.Add(-36*time.Hour)), at(wall.Add(36*time.Hour))
	if !shows(before) && shows(after) {
		return after.UTC()
	}
	return before.UTC()
}

// starts gives the beginnings of a series in order. Without a count it can
// leave out those that lie well before a moment. Whoever asks has to stop: a
// series can go on for ever.
func (r recurrence) starts(first time.Time, zone *time.Location, from time.Time) iter.Seq[time.Time] {
	return func(yield func(time.Time) bool) {
		wall := first.In(zone)
		r.settle(wall)
		base := time.Date(wall.Year(), wall.Month(), wall.Day(), 0, 0, 0, 0, time.UTC)
		hour, minute, second := wall.Clock()
		n := 0
		// use tells whether to go on.
		use := func(day time.Time) bool {
			if day.Before(base) {
				return true
			}
			if day.Year() > latestYear || r.until != "" && day.Format(compactDay) > r.until || r.count > 0 && n >= r.count {
				return false
			}
			n++
			return yield(wallTime(zone, day.Year(), day.Month(), day.Day(), hour, minute, second))
		}
		skip := 0
		if r.count == 0 && from.After(first) {
			days := int(from.Sub(first).Hours() / 24)
			skip = map[string]int{"DAILY": days, "WEEKLY": days / 7, "MONTHLY": days / 31, "YEARLY": days / 366}[r.every]
			skip = max(0, skip/r.interval-2)
		}
		for k := skip; ; k++ {
			step := k * r.interval
			switch r.every {
			case "DAILY":
				if !use(base.AddDate(0, 0, step)) {
					return
				}
			case "WEEKLY":
				monday := base.AddDate(0, 0, 7*step-mondayFirst(base.Weekday()))
				for _, d := range r.days {
					if !use(monday.AddDate(0, 0, mondayFirst(d))) {
						return
					}
				}
			case "MONTHLY", "YEARLY":
				if r.every == "YEARLY" {
					step *= 12
				}
				month := time.Date(base.Year(), base.Month()+time.Month(step), 1, 0, 0, 0, 0, time.UTC)
				if month.Year() > latestYear {
					return
				}
				day, ok := r.dayIn(month, base.Day())
				if ok && !use(day) {
					return
				}
			}
		}
	}
}

// dayIn finds the day of a month. Some months do not have it.
func (r recurrence) dayIn(month time.Time, usual int) (time.Time, bool) {
	last := month.AddDate(0, 1, -1)
	switch {
	case r.nth == -1:
		return last.AddDate(0, 0, -((int(last.Weekday()) - int(r.days[0]) + 7) % 7)), true
	case r.nth > 0:
		day := month.AddDate(0, 0, (int(r.days[0])-int(month.Weekday())+7)%7+7*(r.nth-1))
		return day, day.Month() == month.Month()
	case r.day == -1:
		return last, true
	case r.day > 0:
		usual = r.day
	}
	day := month.AddDate(0, 0, usual-1)
	return day, day.Month() == month.Month()
}

// countBefore counts the meetings of a series before a moment.
func (r recurrence) countBefore(first time.Time, zone *time.Location, at time.Time) int {
	n := 0
	for t := range r.starts(first, zone, first) {
		if !t.Before(at) || n > mostTimes {
			break
		}
		n++
	}
	return n
}

// falls tells whether a series has a meeting that starts at a moment.
func (r recurrence) falls(first time.Time, zone *time.Location, at time.Time) bool {
	for t := range r.starts(first, zone, at) {
		if !t.Before(at) {
			return t.Equal(at)
		}
	}
	return false
}

// ends is when the last meeting is over, or nothing for a series without end.
func (r recurrence) ends(first time.Time, zone *time.Location, long time.Duration) (time.Time, bool) {
	if r.count == 0 && r.until == "" {
		return time.Time{}, false
	}
	near := first
	if t, e := time.Parse(compactDay, r.until); e == nil {
		near = t.AddDate(0, 0, -800*r.interval)
		if r.every == "YEARLY" {
			near = first
		}
	}
	last := first
	for t := range r.starts(first, zone, near) {
		last = t
	}
	return last.Add(long), true
}
