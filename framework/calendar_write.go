package binnenkern

import (
	"cmp"
	"fmt"
	"maps"
	"net/mail"
	"slices"
	"strings"
	"time"
)

// What people do with the calendar goes through here: from the page, from a
// program and from an agent. Each is one transaction, and says how to undo it.

const (
	onlyThis  = "one"
	fromHere  = "following"
	allOfThem = "all"
)

var calendarWork = []string{"plan", "change", "move", "cancel", "restore", "reset", "answer"}

func badRequest(why string, args ...any) error { return fmt.Errorf(why, args...) }

// calendarDo runs one of calendarWork for the caller.
func (a *Engine) calendarDo(in Row) (Row, error) {
	c := a.planner()
	if c == nil || a.actor.User <= 0 {
		return nil, forbidden
	}
	do, id := argString(in, "do"), num(in["id"])
	if !slices.Contains(calendarWork, do) {
		return nil, badRequest("choose one of %s", strings.Join(calendarWork, ", "))
	}
	if !c.joinsIn(do != "plan") {
		return nil, forbidden
	}
	s := a.main().state.clone()
	if do == "plan" {
		id, e := c.plan(&s, in)
		if e != nil {
			return nil, e
		}
		if e = a.main().commit(s); e != nil {
			return nil, e
		}
		return Row{"id": id, "said": c.a.say("Planned"), "undo": Row{"do": "cancel", "id": id, "scope": allOfThem}}, nil
	}
	m := c.load(&s, id)
	if m == nil || !c.may(m.row) {
		return nil, missing
	}
	if v, given := in["version"]; given && v != nil && v != m.row["version"] {
		return nil, conflict
	}
	if do == "answer" {
		return c.reply(&s, m, in)
	}
	if !c.steers(m.row) {
		return nil, refused{forbidden, "Only the organizer changes a meeting"}
	}
	was := argString(in, "was")
	scope := cmp.Or(argString(in, "scope"), allOfThem)
	if m.repeat == nil {
		scope = allOfThem
	}
	if !slices.Contains([]string{onlyThis, fromHere, allOfThem}, scope) {
		return nil, badRequest("choose one, following or all")
	}
	o, there := occurrence{meeting: m, was: m.start, start: m.start, end: m.end}, true
	if m.repeat != nil && was != "" {
		if o, there = m.at(was); o.meeting == nil {
			return nil, badRequest("this series has no meeting then")
		}
	} else if m.repeat != nil && scope != allOfThem {
		return nil, badRequest("say which meeting of the series, with was")
	}
	if scope == fromHere && m.repeat.countBefore(m.start, m.zone, o.was) == 0 {
		scope = allOfThem
	}
	out := Row{"id": id}
	var e error
	switch do {
	case "cancel":
		out["said"] = c.a.say("Canceled")
		switch scope {
		case onlyThis:
			out["undo"] = c.backTo(m, o.was)
			e = c.keepChange(&s, m, o.was, Row{c.Changes.Skipped: true})
		case fromHere:
			out["undo"] = Row{"do": "change", "id": id, "scope": allOfThem, "repeat": m.row[c.repeat]}
			_, e = c.save(&s, id, m.row, Row{c.Meetings.Repeat: c.shortened(m, o.was)}, nil)
		default:
			out["undo"] = Row{"do": "restore", "id": id}
			_, e = c.save(&s, id, m.row, Row{c.Meetings.Canceled: true}, nil)
		}
	case "restore":
		out["said"], out["undo"] = "Taken back", Row{"do": "cancel", "id": id, "scope": allOfThem}
		_, e = c.save(&s, id, m.row, Row{c.Meetings.Canceled: false}, nil)
	case "reset":
		if m.repeat == nil {
			return nil, badRequest("only a meeting of a series can go back to its usual time")
		}
		out["said"], out["undo"] = c.a.say("Back at the usual time"), c.backTo(m, o.was)
		e = c.dropChange(&s, m, o.was)
	case "move", "change":
		if !there {
			return nil, badRequest("this meeting was canceled")
		}
		out["said"] = c.a.say(map[string]string{"move": "Moved", "change": "Saved"}[do])
		var next int
		if next, e = c.alter(&s, m, o, scope, in, do == "move", out); next > 0 {
			out["id"] = next
		}
	}
	if e != nil {
		return nil, e
	}
	if e = a.main().commit(s); e != nil {
		return nil, e
	}
	return out, nil
}

// backTo is what brings one day of a series back to how it is now.
func (c *planner) backTo(m *meeting, was time.Time) Row {
	out := Row{"do": "reset", "id": m.id, "was": was.Format(momentText), "scope": onlyThis}
	if y := m.moved[was.Format(momentText)]; y != nil {
		if out["do"] = "cancel"; y[c.cskipped] != true {
			out["do"], out["start"], out["end"] = "move", y[c.cstart], y[c.cend]
		}
	}
	return out
}

// save writes a meeting for its organizer.
func (c *planner) save(s *State, id int, old, in Row, people []Row) (Row, error) {
	if id > 0 {
		in[c.meetings.prefix()+"_version"] = old["version"]
	}
	if people != nil {
		in[c.people.Route] = people
	}
	return c.full.applyDocument(s, *c.meetings, id, in, true, keptAction)
}

// plan saves a new meeting.
func (c *planner) plan(s *State, in Row) (int, error) {
	x, e := c.given(in, nil)
	if e != nil {
		return 0, e
	}
	if x[c.Meetings.Start] == nil || x[c.Meetings.End] == nil {
		return 0, badRequest("a meeting needs a start and an end")
	}
	if argString(x, c.Meetings.Title) == "" {
		x[c.Meetings.Title] = "Meeting"
	}
	x[c.Meetings.Organizer] = float64(c.a.actor.User)
	people, e := c.invited(s, in["people"], nil)
	if e != nil {
		return 0, e
	}
	y, e := c.save(s, 0, nil, x, people)
	return num(y["id"]), e
}

// given reads the fields somebody sent. Without a zone, times are in the zone
// of the caller.
func (c *planner) given(in Row, m *meeting) (Row, error) {
	f, out := c.Meetings, Row{}
	known := []string{"do", "id", "was", "scope", "version", "people", "title", "start", "end", "minutes", "zone", "whole", "place", "text", "about", "private", "free", "repeat"}
	for k := range in {
		if !slices.Contains(known, k) {
			return nil, badRequest("unknown field %s", k)
		}
	}
	for key, name := range map[string]string{"title": f.Title, "place": f.Place, "text": f.Text, "repeat": f.Repeat, "about": f.About} {
		v, ok := in[key]
		if !ok {
			continue
		}
		text, isText := v.(string)
		if v != nil && !isText {
			return nil, badRequest("%s has to be a text", key)
		}
		if text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")); text == "" {
			if key == "title" {
				return nil, badRequest("a meeting needs a title")
			}
			out[name] = nil
			continue
		}
		out[name] = text
	}
	if text, ok := out[f.About].(string); ok {
		route, id := splitRecord(c.a.recordLink(text))
		if (m == nil || m.row[c.about] != text) && (!c.canBeAbout(route) || !c.a.reads(route, id)) {
			return nil, fmt.Errorf("the record it is about: %w", missing)
		}
		out[f.About] = joinRecord(route, id)
	}
	for key, name := range map[string]string{"whole": f.Whole, "private": f.Private, "free": f.Free} {
		if v, ok := in[key]; ok {
			b, isBool := v.(bool)
			if !isBool {
				return nil, badRequest("%s is yes or no", key)
			}
			out[name] = b
		}
	}
	zoneName := cmp.Or(argString(in, "zone"), c.a.execution().ViewerZone)
	if m != nil && in["zone"] == nil {
		zoneName = argString(m.row, c.zone)
	}
	zone, e := calendarZone(zoneName)
	if e != nil {
		return nil, e
	}
	if m == nil || in["zone"] != nil {
		out[f.Zone] = zoneName
	}
	whole := out[f.Whole] == true || out[f.Whole] == nil && m != nil && m.whole()
	start, e := givenTime(in["start"], zone, whole, false)
	if e != nil {
		return nil, e
	}
	end, e := givenTime(in["end"], zone, whole, true)
	if e != nil {
		return nil, e
	}
	if n, ok := in["minutes"].(float64); ok && in["end"] == nil && in["start"] != nil {
		if n != float64(int(n)) || n < 1 || n > 31*24*60 {
			return nil, badRequest("a meeting takes 1 minute to 31 days")
		}
		end = start.Add(time.Duration(n) * time.Minute)
	}
	if !start.IsZero() {
		out[f.Start] = start.UTC().Format(momentText)
	}
	if !end.IsZero() {
		out[f.End] = end.UTC().Format(momentText)
	}
	return out, nil
}

// givenTime reads a moment such as 2026-12-24T09:00, or one with its own zone,
// or a day. The last of whole days is given as people say it, and kept as the
// midnight after it.
func givenTime(v any, zone *time.Location, whole, last bool) (time.Time, error) {
	if v == nil || v == "" {
		return time.Time{}, nil
	}
	text, _ := v.(string)
	if whole {
		if t, e := time.Parse(time.DateOnly, text); e == nil {
			if last {
				t = t.AddDate(0, 0, 1)
			}
			return t, nil
		}
		if t, e := time.Parse(momentText, text); e == nil && t.Equal(t.Truncate(24*time.Hour)) {
			return t, nil
		}
		return time.Time{}, badRequest("%q is not a day", cut(text, 40))
	}
	if t, e := time.Parse(time.RFC3339, text); e == nil {
		return t.UTC(), nil
	}
	for _, form := range []string{"2006-01-02T15:04", "2006-01-02T15:04:05"} {
		if t, e := time.Parse(form, text); e == nil {
			return wallTime(zone, t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second()), nil
		}
	}
	return time.Time{}, badRequest("%q is not a time. Write it as 2026-12-24T09:00", cut(text, 40))
}

// invited reads who comes: colleagues by number, contacts, or addresses.
func (c *planner) invited(s *State, v any, m *meeting) ([]Row, error) {
	if v == nil {
		return nil, nil
	}
	list, ok := v.([]any)
	if !ok || len(list) > mostGuests {
		return nil, badRequest("people is a list of up to %d", mostGuests)
	}
	f, pk, out := c.People, c.people.prefix()+"_id", []Row{}
	taken := map[string]bool{}
	organizer := c.a.actor.User
	for _, v := range list {
		var user, contact int
		var address, name string
		switch p := v.(type) {
		case float64:
			user = num(p)
		case string:
			address = p
		case map[string]any:
			user, contact, address, name = num(p["user"]), num(p["contact"]), argString(p, "address"), argString(p, "name")
		default:
			return nil, badRequest("give a user, a contact or an address")
		}
		if address != "" {
			parsed, e := addresses(address)
			if e != nil {
				return nil, e
			}
			if len(parsed) != 1 {
				return nil, badRequest("give one address for each guest")
			}
			address, name = parsed[0].Address, cmp.Or(name, parsed[0].Name)
			if u := c.userAt(s, address); u > 0 && contact == 0 {
				user, address = u, ""
			}
		}
		// Whoever is in it already stays, also when the caller could not choose
		// them now.
		var old Row
		if m != nil {
			for _, x := range m.people {
				if user > 0 && num(x[c.user]) == user || user == 0 && contact > 0 && num(x[c.contact]) == contact || user == 0 && contact == 0 && strings.EqualFold(argString(x, c.address), address) {
					old = x
				}
			}
		}
		key := fmt.Sprint(user, " ", contact, " ", strings.ToLower(address))
		if user == organizer && user > 0 || taken[key] {
			continue
		}
		taken[key] = true
		if old != nil {
			out = append(out, Row{pk: old["id"]})
			continue
		}
		row := Row{}
		switch {
		case user > 0:
			if s.find(c.full.config.IdentityResource, user) == nil {
				return nil, fmt.Errorf("this colleague: %w", missing)
			}
			row[f.User] = float64(user)
		case contact > 0:
			if c.a.state.find(c.full.config.Mail.People.Resource, contact) == nil {
				return nil, fmt.Errorf("this contact: %w", missing)
			}
			row[f.Contact] = float64(contact)
		default:
			row[f.Address] = (&mail.Address{Address: address}).Address
			if name = cut(cleanLine(name), cmp.Or(c.people.field(f.Name).Limit, 120)); name != "" {
				row[f.Name] = name
			}
		}
		out = append(out, row)
	}
	return out, nil
}

// cleanLine keeps a text on one line.
func cleanLine(v string) string { return strings.Join(strings.Fields(cleanText(v)), " ") }

// userAt finds the colleague with an address at work.
func (c *planner) userAt(s *State, address string) int {
	if c.Address == "" {
		return 0
	}
	p := c.full.config.People
	r := c.full.resource(p.Resource)
	for _, x := range s.where(r.Route, r.field(c.Address).Key, address) {
		if user := num(x[r.field(p.User).Key]); user > 0 {
			return user
		}
	}
	return 0
}

// alter changes one day of a series, all from a day on, or everything.
func (c *planner) alter(s *State, m *meeting, o occurrence, scope string, in Row, move bool, out Row) (int, error) {
	x, e := c.given(in, m)
	if e != nil {
		return 0, e
	}
	f := c.Meetings
	people, e := c.invited(s, in["people"], m)
	if e != nil {
		return 0, e
	}
	timed := x[f.Start] != nil || x[f.End] != nil
	if move && !timed {
		return 0, badRequest("say when it starts")
	}
	start, end := o.start, o.end
	if t, ok := momentOf(x[f.Start]); ok {
		start, end = t, t.Add(o.end.Sub(o.start))
	}
	if t, ok := momentOf(x[f.End]); ok {
		end = t
	}
	if scope == onlyThis {
		for _, name := range []string{f.Title, f.Place, f.Text, f.About, f.Private, f.Free, f.Repeat, f.Whole} {
			if v, given := x[name]; given && v != m.row[c.meetings.field(name).Key] {
				return 0, badRequest("one day of a series can have another time. Change the rest for all days")
			}
		}
		if people != nil && !c.sameFolk(m, people) {
			return 0, badRequest("one day of a series can have another time. Change the people for all days")
		}
		if e := c.fits(start, end, m.whole()); e != nil {
			return 0, e
		}
		out["undo"] = c.backTo(m, o.was)
		if start.Equal(o.was) && end.Equal(o.was.Add(m.end.Sub(m.start))) {
			return 0, c.dropChange(s, m, o.was)
		}
		return 0, c.keepChange(s, m, o.was, Row{c.Changes.Start: start.Format(momentText), c.Changes.End: end.Format(momentText)})
	}
	if timed && m.repeat != nil {
		// The days move by as much as the one that was dragged did, by the clock on
		// the wall.
		zone := m.zone
		if name := argString(x, f.Zone); name != "" && !m.whole() {
			zone, _ = calendarZone(name)
		}
		from, to := o.was.In(m.zone), start.In(zone)
		days := int(dayOf(to).Sub(dayOf(from)).Hours() / 24)
		first := m.start.In(m.zone).AddDate(0, 0, days)
		if scope == fromHere {
			first = to
		}
		begin := wallTime(zone, first.Year(), first.Month(), first.Day(), to.Hour(), to.Minute(), 0)
		x[f.Start], x[f.End] = begin.Format(momentText), begin.Add(end.Sub(start)).Format(momentText)
		if days != 0 && x[f.Repeat] == nil {
			x[f.Repeat] = m.repeat.turned(from, to, days).String()
		}
	} else if timed {
		x[f.Start], x[f.End] = start.Format(momentText), end.Format(momentText)
	}
	if scope == allOfThem {
		undo := Row{"do": map[bool]string{true: "move", false: "change"}[move], "id": m.id, "scope": allOfThem}
		if move {
			undo["start"], undo["end"] = m.row[c.start], m.row[c.end]
			if m.repeat != nil {
				undo["do"], undo["repeat"], undo["zone"] = "change", m.row[c.repeat], m.row[c.zone]
			}
			out["undo"] = undo
		}
		_, e = c.save(s, m.id, m.row, x, people)
		return 0, e
	}
	return c.divide(s, m, o, x, people)
}

func dayOf(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func (c *planner) fits(start, end time.Time, whole bool) error {
	x := Row{c.start: start.Format(momentText), c.end: end.Format(momentText), c.zone: "UTC", c.whole: whole}
	return c.settle(x)
}

func (c *planner) sameFolk(m *meeting, people []Row) bool {
	n := 0
	for _, x := range people {
		if x[c.people.prefix()+"_id"] == nil {
			return false
		}
		n++
	}
	return n == len(m.people)
}

// turned moves the days of a rule along when its meetings move by some days.
func (r recurrence) turned(from, to time.Time, days int) recurrence {
	out := r
	switch r.every {
	case "WEEKLY":
		out.days = nil
		for _, d := range r.days {
			if d = time.Weekday(((int(d)+days)%7 + 7) % 7); !slices.Contains(out.days, d) {
				out.days = append(out.days, d)
			}
		}
		slices.SortFunc(out.days, func(x, y time.Weekday) int { return mondayFirst(x) - mondayFirst(y) })
	case "MONTHLY":
		if r.nth != 0 {
			out.days = []time.Weekday{to.Weekday()}
			if out.nth = (to.Day()-1)/7 + 1; r.nth == -1 && to.AddDate(0, 0, 7).Month() != to.Month() {
				out.nth = -1
			}
		} else if out.day = to.Day(); r.day == -1 && to.AddDate(0, 0, 1).Month() != to.Month() {
			out.day = -1
		}
	}
	if t, e := time.Parse(compactDay, r.until); e == nil && days > 0 {
		out.until = t.AddDate(0, 0, days).Format(compactDay)
	}
	return out
}

// shortened ends the rule of a series before one of its days.
func (c *planner) shortened(m *meeting, was time.Time) string {
	r := *m.repeat
	r.settle(m.start.In(m.zone))
	r.until, r.count = was.In(m.zone).AddDate(0, 0, -1).Format(compactDay), 0
	return r.String()
}

// divide ends a series and goes on with a new one from a day on.
func (c *planner) divide(s *State, m *meeting, o occurrence, x Row, people []Row) (int, error) {
	f := c.Meetings
	next := Row{}
	for _, name := range []string{f.Title, f.Zone, f.Whole, f.Place, f.Text, f.About, f.Private, f.Free, f.Organizer} {
		if v := m.row[c.meetings.field(name).Key]; v != nil {
			next[name] = v
		}
	}
	rest := *m.repeat
	if rest.count > 0 {
		rest.count -= rest.countBefore(m.start, m.zone, o.was)
	}
	next[f.Start], next[f.End], next[f.Repeat] = o.was.Format(momentText), o.was.Add(m.end.Sub(m.start)).Format(momentText), rest.String()
	before := Row{c.start: next[f.Start], c.end: next[f.End], c.repeat: next[f.Repeat], c.zone: m.row[c.zone], c.whole: m.row[c.whole]}
	if text, ok := x[f.Repeat].(string); ok && rest.count > 0 {
		if r, e := readRepeat(text); e == nil && r.count == m.repeat.count {
			r.count = rest.count
			x[f.Repeat] = r.String()
		}
	}
	maps.Copy(next, x)
	folk := []Row{}
	if people == nil {
		people = []Row{}
		for _, p := range m.people {
			people = append(people, Row{c.people.prefix() + "_id": p["id"]})
		}
	}
	same := map[int]Row{}
	for _, p := range people {
		if id := num(p[c.people.prefix()+"_id"]); id > 0 {
			old := s.find(c.people.Route, id)
			y := Row{}
			for _, name := range []string{c.People.User, c.People.Contact, c.People.Address, c.People.Name} {
				if v := old[c.people.field(name).Key]; v != nil {
					y[name] = v
				}
			}
			same[len(folk)] = old
			p = y
		}
		folk = append(folk, p)
	}
	if _, e := c.save(s, m.id, m.row, Row{f.Repeat: c.shortened(m, o.was)}, nil); e != nil {
		return 0, e
	}
	y, e := c.save(s, 0, nil, next, folk)
	if e != nil {
		return 0, e
	}
	id := num(y["id"])
	if y[c.start] == before[c.start] && y[c.end] == before[c.end] {
		// Nobody has to answer again for the same time.
		for i, line := range c.full.lineRows(*s, c.people.Route, id) {
			if old := same[i]; old != nil && argString(old, c.answered) == timeOf(c, m.row) {
				z := s.edit(c.people.Route, num(line["id"]))
				z[c.answer], z[c.answered] = old[c.answer], timeOf(c, y)
			}
		}
	}
	// What was arranged for later days goes along.
	for was, z := range m.moved {
		if was >= o.was.Format(momentText) {
			w := maps.Clone(z)
			w["id"], w["version"], w[c.cof] = float64(max(s.Sequences[c.c.Route], s.last(c.c.Route))+1), 1.0, float64(id)
			s.put(c.c.Route, w)
		}
	}
	return id, c.rebase(s, before, y)
}

// rebase keeps the days that differ with a series that has another time or
// rule now. A day it no longer has is forgotten.
func (c *planner) rebase(s *State, before, x Row) error {
	old, now := c.meeting(before, nil, nil), c.meeting(x, nil, nil)
	shift := dayOf(now.start.In(now.zone)).Sub(dayOf(old.start.In(old.zone)))
	hour, minute, second := now.start.In(now.zone).Clock()
	same := timeOf(c, before) == timeOf(c, x)
	taken := map[string]bool{}
	for _, y := range slices.Clone(s.where(c.c.Route, c.cof, x["id"])) {
		id := num(y["id"])
		was, _ := momentOf(y[c.cwas])
		day := dayOf(was.In(old.zone)).Add(shift)
		at := was
		if !same {
			at = wallTime(now.zone, day.Year(), day.Month(), day.Day(), hour, minute, second)
		}
		key := fmt.Sprint(at.Format(momentText), " ", y[c.cperson])
		if now.repeat == nil || y[c.cperson] != nil && !same || taken[key] || !now.repeat.falls(now.start, now.zone, at) {
			c.gone(s, id)
			continue
		}
		taken[key] = true
		if text := at.Format(momentText); text != y[c.cwas] {
			z := s.edit(c.c.Route, id)
			z[c.cwas] = text
			c.full.touch(*c.c, z)
		}
	}
	return nil
}

// gone removes a change of one day.
func (c *planner) gone(s *State, id int) {
	if s.Sequences == nil {
		s.Sequences = map[string]int{}
	}
	s.Sequences[c.c.Route] = max(s.Sequences[c.c.Route], id)
	s.remove(c.c.Route, id)
}

// changeAt finds what is kept for one day of a series.
func (c *planner) changeAt(s *State, meeting int, was time.Time, person int) Row {
	for _, y := range s.where(c.c.Route, c.cof, float64(meeting)) {
		if y[c.cwas] == was.Format(momentText) && num(y[c.cperson]) == person {
			return y
		}
	}
	return nil
}

func (c *planner) keepChange(s *State, m *meeting, was time.Time, in Row) error {
	if len(m.moved) >= mostTimes {
		return badRequest("a series can differ on %d days. Start a new one", mostTimes)
	}
	f, id := c.Changes, 0
	if y := c.changeAt(s, m.id, was, 0); y != nil {
		id = num(y["id"])
		in[c.c.prefix()+"_version"] = y["version"]
	}
	in[f.Meeting], in[f.Was] = float64(m.id), was.Format(momentText)
	if in[f.Skipped] == nil {
		in[f.Skipped] = false
	} else {
		in[f.Start], in[f.End] = nil, nil
	}
	if _, e := c.full.applyOperation(s, *c.c, id, in, false, keptAction); e != nil {
		return e
	}
	// The answers to that day were for another time.
	for _, y := range slices.Clone(s.where(c.c.Route, c.cof, float64(m.id))) {
		if y[c.cwas] == was.Format(momentText) && y[c.cperson] != nil {
			c.gone(s, num(y["id"]))
		}
	}
	return c.differs(s, m)
}
func (c *planner) dropChange(s *State, m *meeting, was time.Time) error {
	y := c.changeAt(s, m.id, was, 0)
	if y == nil {
		return nil
	}
	c.gone(s, num(y["id"]))
	return c.differs(s, m)
}

// differs counts a change of one day as a change of the series, so that every
// calendar program takes it over.
func (c *planner) differs(s *State, m *meeting) error {
	x := s.edit(c.meetings.Route, m.id)
	x[c.sequence] = float64(num(x[c.sequence]) + 1)
	c.full.touch(*c.meetings, x)
	return nil
}

// reply keeps the answer of the caller, to a meeting, a series or one day.
func (c *planner) reply(s *State, m *meeting, in Row) (Row, error) {
	answer, was := argString(in, "answer"), argString(in, "was")
	if !slices.Contains(calendarAnswers, answer) {
		return nil, badRequest("answer with %s", strings.Join(calendarAnswers[1:], ", "))
	}
	if num(m.row[c.organizer]) == c.a.actor.User {
		return nil, badRequest("it is your own meeting. Cancel it when it does not take place")
	}
	if m.canceled() {
		return nil, badRequest("this meeting was canceled")
	}
	for _, p := range m.people {
		if num(p[c.user]) != c.a.actor.User {
			continue
		}
		undo := Row{"do": "answer", "id": m.id, "answer": answerOpen}
		if m.repeat == nil || argString(in, "scope") != onlyThis {
			was = ""
		}
		if was != "" {
			o, ok := m.at(was)
			if !ok {
				return nil, badRequest("this series has no meeting then")
			}
			undo["answer"], undo["was"], undo["scope"] = m.answerOf(p, o.was), was, onlyThis
		} else {
			undo["answer"] = m.answerOf(p, time.Time{})
		}
		if e := c.says(s, m, p, answer, was); e != nil {
			return nil, e
		}
		if e := c.a.main().commit(*s); e != nil {
			return nil, e
		}
		return Row{"id": m.id, "said": c.a.say(map[string]string{answerYes: "You come", answerNo: "You do not come", answerMaybe: "You may come", answerOpen: "Your answer is open again"}[answer]), "undo": undo}, nil
	}
	return nil, refused{forbidden, "You are not in this meeting"}
}

// says writes down an answer, for all days or for one.
func (c *planner) says(s *State, m *meeting, p Row, answer, was string) error {
	person := num(p["id"])
	if was != "" {
		at, _ := momentOf(was)
		f, in, id := c.Changes, Row{}, 0
		if y := c.changeAt(s, m.id, at, person); y != nil {
			id = num(y["id"])
			in[c.c.prefix()+"_version"] = y["version"]
		}
		if id == 0 && len(m.said) >= mostTimes {
			return badRequest("answer for the whole series")
		}
		in[f.Meeting], in[f.Was], in[f.Skipped], in[f.Person], in[f.Answer] = float64(m.id), at.UTC().Format(momentText), false, float64(person), answer
		_, e := c.full.applyOperation(s, *c.c, id, in, false, keptAction)
		return e
	}
	y := s.edit(c.people.Route, person)
	if y == nil {
		return missing
	}
	y[c.answer], y[c.answered] = answer, timeOf(c, m.row)
	c.full.touch(*c.people, y)
	// An answer to everything takes the place of those to single days.
	for _, z := range slices.Clone(s.where(c.c.Route, c.cof, float64(m.id))) {
		if num(z[c.cperson]) == person {
			c.gone(s, num(z["id"]))
		}
	}
	return nil
}
