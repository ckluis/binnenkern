package binnenkern

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"maps"
	"net/mail"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Guests hear of a meeting by email. Before each commit the framework compares
// what every guest knows with what the meeting is now, and writes an email only
// when the two differ. So it does not matter who changed the meeting or how,
// and a change that is undone before the email left tells nobody anything.

var icsVolatile = regexp.MustCompile(`(?m)^(DTSTAMP|SEQUENCE):.*\r?\n|PARTSTAT=[A-Z-]+;`)

// sameInvitation compares two messages without what is different every time.
func sameInvitation(x, y string) bool {
	return icsVolatile.ReplaceAllString(unfolded(x), "") == icsVolatile.ReplaceAllString(unfolded(y), "")
}
func unfolded(v string) string { return strings.ReplaceAll(v, "\r\n ", "") }

// informs writes the emails that a transaction makes necessary.
func (a *Engine) informs(s *State) error {
	c := a.planner()
	if c == nil || c.Email == "" || len(s.touched) == 0 || s.trial || s.draft != "" {
		return nil
	}
	ids := map[int]bool{}
	for id := range s.touched[c.meetings.Route] {
		ids[id] = true
	}
	for route, key := range map[string]string{c.people.Route: c.of, c.c.Route: c.cof} {
		for id := range s.touched[route] {
			for _, x := range []Row{s.before(route, id), s.find(route, id)} {
				if x != nil {
					ids[num(x[key])] = true
				}
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		if m := c.load(s, id); m != nil {
			if e := c.inform(s, m); e != nil {
				return e
			}
		}
	}
	return nil
}

// guestMail is an email about a meeting that a guest got or will get.
type guestMail struct {
	row     Row
	ics     string
	waiting bool
}

// sent lists the last invitation of every guest, and the one that still waits.
func (c *planner) sent(s *State, m *mailing, id int) (known, waiting map[string]guestMail, all []guestMail) {
	known, waiting = map[string]guestMail{}, map[string]guestMail{}
	key := m.r.field(c.Email).Key
	for _, x := range s.where(m.r.Route, m.about, joinRecord(c.meetings.Route, id)) {
		ics, status := argString(x, key), argString(x, m.status)
		if ics == "" || status == mailCanceled || status == mailReceived || status == mailRead {
			continue
		}
		list, _ := addresses(argString(x, m.to))
		if len(list) != 1 {
			continue
		}
		to, y := strings.ToLower(list[0].Address), guestMail{x, ics, status == mailQueued}
		if y.waiting {
			waiting[to] = y
		} else {
			known[to] = y
			all = append(all, y)
		}
	}
	return known, waiting, all
}

func (c *planner) inform(s *State, m *meeting) error {
	box := c.a.mailing()
	if box == nil {
		return nil
	}
	guests := map[string]Row{}
	for _, p := range m.people {
		if p[c.user] == nil && argString(p, c.address) != "" && !m.canceled() {
			guests[strings.ToLower(argString(p, c.address))] = p
		}
	}
	known, waiting, _ := c.sent(s, box, m.id)
	if len(guests)+len(known)+len(waiting) == 0 {
		return nil
	}
	now := c.a.now()
	last := m.end
	if m.repeat != nil {
		if last = now.Add(time.Hour); m.row[c.last] != nil {
			last, _ = momentOf(m.row[c.last])
		}
		for _, y := range m.moved {
			if end, ok := momentOf(y[c.cend]); ok && end.After(last) {
				last = end
			}
		}
	}
	over := !last.After(now)
	everybody := map[string]bool{}
	for _, list := range []map[string]guestMail{known, waiting} {
		for to := range list {
			everybody[to] = true
		}
	}
	for to := range guests {
		everybody[to] = true
	}
	for _, to := range slices.Sorted(maps.Keys(everybody)) {
		p, comes := guests[to]
		before, told := known[to]
		held, holds := waiting[to]
		want := ""
		switch {
		case over:
			// Nobody needs an invitation to what has been.
		case comes:
			want = c.message("REQUEST", m, p, now)
			if told && sameInvitation(before.ics, want) {
				want = ""
			}
		case told && !strings.Contains(before.ics, "\r\nMETHOD:CANCEL\r\n"):
			want = c.message("CANCEL", m, Row{c.address: to}, now)
		}
		if holds && want != "" && sameInvitation(held.ics, want) {
			continue
		}
		if holds {
			y := s.edit(box.r.Route, num(held.row["id"]))
			y[box.status] = mailCanceled
			delete(y, box.next)
			box.full.touch(*box.r, y)
		}
		if want == "" {
			continue
		}
		if limit := box.r.field(c.Email).Limit; limit > 0 && len([]rune(want)) > limit {
			return fmt.Errorf("the invitation is too long. Shorten the text, or start a new series")
		}
		if e := c.write(s, box, m, p, to, want, told, now); e != nil {
			return e
		}
	}
	return nil
}

func (c *planner) write(s *State, box *mailing, m *meeting, p Row, to, ics string, told bool, now time.Time) error {
	what := "Invitation"
	switch {
	case strings.Contains(ics, "\r\nMETHOD:CANCEL\r\n"):
		what = "Canceled"
	case told:
		what = "Changed"
	}
	f := box.Emails
	name := argString(p, c.name)
	organizer := num(m.row[c.organizer])
	words := c.speech(p)
	in := Row{f.About: joinRecord(c.meetings.Route, m.id), f.At: now.Format(time.RFC3339Nano), f.To: recipient{name, to}.String(), f.Author: float64(organizer),
		f.Subject: cut(words.with(what+": {1}, {2}", cleanLine(argString(m.row, c.title)), m.when(m.start, m.end, words)), cmp.Or(box.r.field(f.Subject).Limit, 250)),
		f.Body:    cut(c.letter(what, m, p, words), cmp.Or(box.r.field(f.Body).Limit, 10000)),
		f.Status:  mailQueued, f.Tries: 0.0, f.Next: now.Add(mailHold).Format(time.RFC3339Nano), c.Email: ics}
	_, e := box.full.applyDocument(s, *box.r, 0, in, true, keptAction)
	return e
}

// speech is the language of somebody who gets an invitation: their own when they
// work here, and otherwise the one of the company.
func (c *planner) speech(p Row) *phrases {
	full := c.a.writer()
	locale := full.companyLocale()
	if p != nil && p[c.user] != nil {
		locale = cmpOr(full.personLocale(num(p[c.user])), full.companyLocale())
	}
	return full.phrases(full.config.Regions[cmp.Or(locale, full.config.Defaults.Locale)].Language)
}

// letter is what somebody without a calendar program reads.
func (c *planner) letter(what string, m *meeting, guest Row, p *phrases) string {
	name := argString(guest, c.name)
	who := c.a.named(num(m.row[c.organizer]))
	first, _, _ := strings.Cut(name, " ")
	text := p.say("Hello,") + "\n\n"
	if first != "" {
		text = p.with("Hello {1},", first) + "\n\n"
	}
	title := argString(m.row, c.title)
	switch what {
	case "Canceled":
		text += p.say("This meeting does not take place, or you do not have to come any more.") + "\n\n"
	case "Changed":
		text += p.say("Something about this meeting changed. This is how it is now.") + "\n\n"
	default:
		text += p.with("{1} invites you to a meeting.", who) + "\n\n"
	}
	text += title + "\n" + m.when(m.start, m.end, p) + "\n"
	if m.repeat != nil {
		text += m.repeat.words(p) + "\n"
	}
	if v := argString(m.row, c.place); v != "" {
		text += v + "\n"
	}
	if what != "Canceled" {
		if link := c.callLink(m, guest); link != "" {
			text += "\n" + p.say("Join the call with this link. It is yours alone and opens a quarter of an hour before the start.") + "\n" + link + "\n\n"
		}
		if m.repeat != nil {
			for _, day := range sortedKeys(m.moved) {
				was, _ := momentOf(day)
				if y := m.moved[day]; y[c.cskipped] == true {
					text += p.with("Not on {1}", m.day(was, p)) + "\n"
				} else {
					start, _ := momentOf(y[c.cstart])
					end, _ := momentOf(y[c.cend])
					text += p.with("{1} moves to {2}", m.day(was, p), m.when(start, end, p)) + "\n"
				}
			}
		}
		names := []string{who}
		for _, x := range m.people {
			switch {
			case x[c.user] != nil:
				names = append(names, c.a.named(num(x[c.user])))
			case argString(x, c.name) != "":
				names = append(names, argString(x, c.name))
			}
		}
		text += p.with("With {1}", p.listed(names)) + "\n"
		if v := argString(m.row, c.text); v != "" {
			text += "\n" + v + "\n"
		}
		text += "\n" + p.say("You can answer with the buttons of your mail program, or write back.") + "\n"
	}
	return text + "\n" + p.say("Kind regards,") + "\n" + who + "\n" + c.a.companyName()
}

// day and when say a time the way people read it, in the zone of the meeting.
func (m *meeting) day(t time.Time, p *phrases) string {
	return p.when(t.In(m.zone), "Monday 2 January 2006")
}
func (m *meeting) when(start, end time.Time, p *phrases) string {
	start, end = start.In(m.zone), end.In(m.zone)
	if m.whole() {
		end = end.AddDate(0, 0, -1)
		if !end.After(start) {
			return m.day(start, p)
		}
		return p.with("{1} to {2}", m.day(start, p), m.day(end, p))
	}
	zone := " (" + strings.ReplaceAll(m.zone.String(), "_", " ") + ")"
	if start.Format(time.DateOnly) == end.Format(time.DateOnly) {
		return p.with("{1} to {2}", m.day(start, p)+", "+start.Format("15:04"), end.Format("15:04")) + zone
	}
	return p.with("{1} to {2}", m.day(start, p)+", "+start.Format("15:04"), m.day(end, p)+", "+end.Format("15:04")) + zone
}

// message is the calendar of one invitation.
func (c *planner) message(method string, m *meeting, p Row, now time.Time) string {
	var w icsWriter
	w.WriteString(calendarHead)
	w.line("METHOD:" + method)
	list := []*meeting{m}
	icsZones(&w, list, now)
	from := ""
	if set := c.a.main().opt.Mailer; set != nil {
		if x, e := mail.ParseAddress(cmp.Or(set.ReplyTo, set.From)); e == nil {
			from = x.Address
		}
	}
	organizer := &icsGuest{name: c.a.named(num(m.row[c.organizer])), address: cmp.Or(from, "nobody@localhost")}
	state := map[string]string{answerYes: "ACCEPTED", answerNo: "DECLINED", answerMaybe: "TENTATIVE"}[m.answerOf(p, time.Time{})]
	guest := &icsGuest{name: argString(p, c.name), address: argString(p, c.address), state: cmp.Or(state, "NEEDS-ACTION")}
	if method == "CANCEL" {
		// It is off for this guest, whatever it is for the others.
		x := maps.Clone(m.row)
		x[c.canceled] = true
		n := *m
		n.row, m = x, &n
		m.moved = nil
	}
	link := ""
	if call := c.callLink(m, p); call != "" && method != "CANCEL" {
		n := *m
		n.call, m = call, &n
		link = c.speech(p).with("Join the call: {1}", call)
	}
	m.icsEvents(&w, now, organizer, guest, false, link)
	w.line("END:VCALENDAR")
	return w.String()
}

// withInvitation puts the calendar of an email next to its text, so that a mail
// program offers to answer.
func (a *Engine) withInvitation(b *bytes.Buffer, m *mailing, x Row, random []byte, text func()) bool {
	c := a.config.Calendar
	if c == nil || c.Email == "" {
		return false
	}
	ics := argString(x, m.r.field(c.Email).Key)
	if ics == "" {
		return false
	}
	method := "REQUEST"
	if strings.Contains(ics, "\r\nMETHOD:CANCEL\r\n") {
		method = "CANCEL"
	}
	edge := "bk-" + hex.EncodeToString(random)
	fmt.Fprintf(b, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n--%s\r\n", edge, edge)
	text()
	fmt.Fprintf(b, "\r\n--%s\r\nContent-Type: text/calendar; charset=utf-8; method=%s\r\nContent-Transfer-Encoding: base64\r\n\r\n", edge, method)
	coded := base64.StdEncoding.EncodeToString([]byte(ics))
	for len(coded) > 76 {
		b.WriteString(coded[:76] + "\r\n")
		coded = coded[76:]
	}
	fmt.Fprintf(b, "%s\r\n--%s--\r\n", coded, edge)
	return true
}

// takesAnswer reads the answer of a guest out of an email. It counts only from
// the address that was invited. Anything else stays an ordinary email.
func (a *Engine) takesAnswer(m *mailing, x *received) (Row, bool, error) {
	c := a.planner()
	if c == nil || c.Email == "" {
		return nil, false, nil
	}
	for _, f := range x.files {
		if len(f.raw) > mostIcsBytes || !bytes.Contains(f.raw[:min(len(f.raw), 512)], []byte("BEGIN:VCALENDAR")) {
			continue
		}
		method, events, e := readIcs(f.raw)
		if e != nil || method != "REPLY" || len(events) == 0 {
			continue
		}
		s := a.state.clone()
		out := Row{}
		counted, comment := false, ""
		for _, event := range events {
			said, note, e := c.guestSays(&s, m, x, event, out)
			if e != nil {
				return nil, true, e
			}
			counted, comment = counted || said != "", cmp.Or(comment, note)
		}
		if out["about"] == nil {
			// Not our meeting, or not the person we invited.
			continue
		}
		who := a.actor
		a.actor = Identity{Role: "admin"}
		defer func() { a.actor = who }()
		_, id := splitRecord(out["about"])
		text := strings.TrimSpace(argString(out, "answered") + "\n\n" + comment)
		at := a.now()
		if !x.at.IsZero() && x.at.Before(at) && at.Sub(x.at) < 7*24*time.Hour {
			at = x.at.UTC()
		}
		status := mailRead
		if comment != "" {
			status = mailReceived // somebody wrote something, so somebody reads it
		}
		in := Row{m.Emails.About: out["about"], m.Emails.At: at.Format(time.RFC3339Nano), m.Emails.From: x.from.String(), m.Emails.Key: x.key, m.Emails.Status: status, m.Emails.Tries: 0.0,
			m.Emails.To: cut(cmp.Or(x.to, a.sender(), "-"), cmp.Or(m.r.field(m.Emails.To).Limit, 2000)), m.Emails.Subject: cut(cmp.Or(x.subject, "(no subject)"), cmp.Or(m.r.field(m.Emails.Subject).Limit, 250))}
		if y := s.find(c.meetings.Route, id); y != nil {
			in[m.Emails.Author] = y[c.organizer]
		}
		if _, e := m.full.applyDocument(&s, *m.r, 0, withBody(in, m, text), true, keptAction); e != nil {
			return nil, true, e
		}
		if e := a.commit(s); e != nil {
			return nil, true, e
		}
		out["opened"] = false
		return out, true, nil
	}
	return nil, false, nil
}

// guestSays writes down one event of an answer.
func (c *planner) guestSays(s *State, box *mailing, x *received, event []icsLine, out Row) (said, note string, e error) {
	var uid, comment string
	var day *icsLine
	var who []icsLine
	sequence := -1
	for i, line := range event {
		switch line.name {
		case "UID":
			uid = strings.ToLower(line.value)
		case "ATTENDEE":
			who = append(who, line)
		case "RECURRENCE-ID":
			day = &event[i]
		case "SEQUENCE":
			if n, e := strconv.Atoi(line.value); e == nil {
				sequence = n
			}
		case "COMMENT":
			comment = cut(cleanText(icsPlain(line.value)), 2000)
		}
	}
	if !calendarUid.MatchString(uid) || len(who) != 1 {
		return "", "", nil
	}
	list := s.where(c.meetings.Route, c.uid, uid)
	if len(list) != 1 {
		return "", "", nil
	}
	from := x.from.Address
	address := who[0].value
	if len(address) > 7 && strings.EqualFold(address[:7], "mailto:") {
		address = address[7:]
	}
	if !strings.EqualFold(address, from) {
		return "", "", nil
	}
	m := c.load(s, num(list[0]["id"]))
	var guest Row
	for _, p := range m.people {
		if p[c.user] == nil && strings.EqualFold(argString(p, c.address), from) {
			guest = p
		}
	}
	if guest == nil {
		return "", "", nil
	}
	answer := map[string]string{"ACCEPTED": answerYes, "DECLINED": answerNo, "TENTATIVE": answerMaybe}[strings.ToUpper(who[0].with["PARTSTAT"])]
	if answer == "" {
		return "", "", nil
	}
	out["about"], out["person"] = joinRecord(c.meetings.Route, m.id), num(guest["id"])
	name := cmp.Or(argString(guest, c.name), from)
	// The answer is to what the guest was sent, and that can be old by now.
	known, _, all := c.sent(s, box, m.id)
	was := known[strings.ToLower(from)].ics
	for _, y := range all {
		if list, _ := addresses(argString(y.row, box.to)); len(list) == 1 && strings.EqualFold(list[0].Address, from) && icsValue(y.ics, "SEQUENCE") == strconv.Itoa(sequence) {
			was = y.ics
		}
	}
	at := ""
	if day != nil {
		t, ok := day.moment(m.zone)
		o, there := m.at(t.UTC().Format(momentText))
		if !ok || !there || m.repeat == nil {
			out["answered"] = name + " answered for a day that this series no longer has."
			return "", comment, nil
		}
		at = o.was.Format(momentText)
	}
	if was == "" || icsTimes(was) != icsTimes(c.message("REQUEST", m, guest, c.a.now())) || m.canceled() {
		out["answered"], out["ignored"] = name+" answered "+strings.ToLower(answer)+" to an earlier time.", "the meeting changed since"
		return "", comment, nil
	}
	for _, y := range s.where(box.r.Route, box.about, out["about"]) {
		// Emails can overtake each other. The one written last counts.
		if by, e := mail.ParseAddress(argString(y, box.from)); e == nil && strings.EqualFold(by.Address, from) && !x.at.IsZero() {
			if t, e := time.Parse(time.RFC3339Nano, argString(y, box.at)); e == nil && x.at.UTC().Before(t.Truncate(time.Second)) {
				out["answered"], out["ignored"] = name+" answered "+strings.ToLower(answer)+", before a later answer.", "a later answer is here already"
				return "", comment, nil
			}
		}
	}
	if e := c.says(s, m, guest, answer, at); e != nil {
		return "", "", e
	}
	p := c.speech(nil)
	what := p.with(map[string]string{answerYes: "{1} comes", answerNo: "{1} does not come", answerMaybe: "{1} may come"}[answer], name)
	if at != "" {
		t, _ := momentOf(at)
		what = p.with("{1} on {2}", what, m.day(t, p))
	}
	out["answered"], out["answer"] = what+".", answer
	return answer, comment, nil
}

// icsValue is the first value of a property in a message of our own.
func icsValue(ics, name string) string {
	for line := range strings.SplitSeq(unfolded(ics), "\r\n") {
		if v, ok := strings.CutPrefix(line, name+":"); ok {
			return v
		}
	}
	return ""
}

// icsTimes are the lines that say when the meeting is.
func icsTimes(ics string) string {
	var out []string
	_, events, _ := strings.Cut(unfolded(ics), "BEGIN:VEVENT")
	events, _, _ = strings.Cut(events, "END:VEVENT")
	for line := range strings.SplitSeq(events, "\r\n") {
		if strings.HasPrefix(line, "DTSTART") || strings.HasPrefix(line, "DTEND") || strings.HasPrefix(line, "RRULE") {
			out = append(out, seriesEnd.ReplaceAllString(line, ""))
		}
	}
	return strings.Join(out, " ")
}

// forgetInvitation takes the calendar out of an email that is cleared.
func (a *Engine) forgetInvitation(m *mailing, y Row) {
	if c := a.main().config.Calendar; c != nil && c.Email != "" {
		delete(y, m.r.field(c.Email).Key)
	}
}
