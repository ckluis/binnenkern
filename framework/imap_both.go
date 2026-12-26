package binnenkern

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// A mailbox elsewhere with "both" says the same as the one here. What somebody
// reads, finishes or deletes on one side is so on the other after a minute.
//
// For each email a copy holds where it is on the other side, and what we still
// have to do there. A wish is written down together with the change that causes
// it, so a lost connection only delays it. Everything else that differs is a
// change on the other side. A wish of ours goes first.
//
// Numbers of an email can come to mean another one. So before anything changes
// on the other side, the email with that number has to have the right name.

// CopyFields names what the framework keeps of an email in a mailbox elsewhere.
type CopyFields struct {
	Resource, Email, Box, Folder, Epoch, Number, Read, Want string
	// Name is the name of a folder that a person made there.
	Name string
}

// The places of an email elsewhere. One with a dash in front was there last and
// is gone. One in a folder of its own is other: with the name.
const (
	atInbox, atSent, atArchive, atTrash, atJunk = "inbox", "sent", "archive", "trash", "junk"

	atOther = "other:"
	wasAt   = "-"

	wishRead, wishUnread = "read", "unread"

	mostWishes   = 200
	mostLookedAt = 1000  // new emails of one folder that are looked at in a round
	mostSought   = 50    // emails that are looked for in all folders in a round
	mostFolders  = 100   // folders that are looked through
	mostInStep   = 20000 // the latest emails of a folder that stay the same on both sides
	mostOfSearch = 16 << 20
	saveAfter    = 2 * time.Minute // a provider that keeps what we send does so by then
)

var placeWishes = []string{atInbox, atSent, atArchive, atTrash}

// boxCopies gives the fields of the copies their keys.
type boxCopies struct {
	*CopyFields
	r                                                   *Resource
	email, box, folder, name, epoch, number, read, want string
}

func (p *post) copies() *boxCopies {
	if p == nil || p.Boxes.Copies == nil {
		return nil
	}
	c := p.Boxes.Copies
	r := p.full.resource(c.Resource)
	k := func(name string) string { return r.field(name).Key }
	return &boxCopies{c, r, k(c.Email), k(c.Box), k(c.Folder), k(c.Name), k(c.Epoch), k(c.Number), k(c.Read), k(c.Want)}
}

func (a *Engine) checkCopies() error {
	m := a.config.Mail
	c := m.Boxes.Copies
	if c == nil {
		return nil
	}
	return a.checkKept("copies of emails", c.Resource, []wantedField{{c.Email, "integer", m.Emails.Resource, false, false, ""}, {c.Box, "integer", m.Boxes.Resource, false, false, ""},
		{c.Folder, "string", "", false, true, ""}, {c.Name, "string", "", false, true, "personal"}, {c.Epoch, "string", "", false, true, ""}, {c.Number, "integer", "", false, false, ""}, {c.Read, "boolean", "", false, false, ""}, {c.Want, "string", "", false, true, ""}})
}

func (p *post) isIn(y Row) bool { return y[p.m.status] == mailReceived || y[p.m.status] == mailRead }

// copyOf is where an email is elsewhere.
func (p *post) copyOf(s *State, email int) Row {
	c := p.copies()
	if c == nil {
		return nil
	}
	for _, x := range s.where(c.r.Route, c.email, float64(email)) {
		return x
	}
	return nil
}
func goneFrom(place string) bool {
	return strings.HasPrefix(place, wasAt) || place == atTrash || place == atJunk
}

// at is where an email is.
func (c *boxCopies) at(x Row) string {
	v := argString(x, c.folder)
	if v+":" == atOther || v+":" == wasAt+atOther {
		v += ":" + argString(x, c.name)
	}
	return v
}
func (c *boxCopies) put(x Row, place string) {
	role, name, _ := strings.Cut(place, ":")
	c.keep(x, c.folder, role)
	c.keep(x, c.name, name)
}

// place is where an email is, or where it goes.
func (c *boxCopies) place(x Row) string {
	for _, v := range strings.Fields(argString(x, c.want)) {
		if slices.Contains(placeWishes, v) {
			return v
		}
	}
	return c.at(x)
}

// lessWish leaves wishes out of a list of them.
func lessWish(want string, words ...string) string {
	return strings.Join(slices.DeleteFunc(strings.Fields(want), func(v string) bool { return slices.Contains(words, v) }), " ")
}
func (c *boxCopies) keep(x Row, key, value string) {
	if x[key] = value; value == "" {
		delete(x, key)
	}
}

// wish writes down what has to change elsewhere: a place, or whether it is read.
func (p *post) wish(s *State, email int, word string) {
	c, x := p.copies(), p.copyOf(s, email)
	if x == nil {
		return
	}
	at, want := c.at(x), argString(x, c.want)
	next := want
	switch {
	case strings.HasPrefix(at, wasAt):
		return // It is gone there, so there is nothing to change.
	case at == "":
		if word == atTrash {
			s.remove(c.r.Route, num(x["id"])) // It was not kept there yet.
		}
		return
	case word == wishRead || word == wishUnread:
		if next = lessWish(want, wishRead, wishUnread); (word == wishRead) != (x[c.read] == true) {
			next = strings.TrimSpace(next + " " + word)
		}
	default:
		if next = lessWish(want, placeWishes...); word != at {
			next = strings.TrimSpace(next + " " + word)
		}
	}
	if next != want {
		y := s.edit(c.r.Route, num(x["id"]))
		c.keep(y, c.want, next)
		y["version"] = float64(num(y["version"]) + 1)
	}
}

// follows lets the other side do what somebody did with a conversation here.
func (p *post) follows(s *State, id int, before, after string) {
	c := p.copies()
	if c == nil || before == after {
		return
	}
	list := slices.Clone(s.where(p.m.r.Route, p.m.about, joinRecord(p.talks.Route, id)))
	latest := p.latest(list)
	for _, y := range list {
		n := num(y["id"])
		x := p.copyOf(s, n)
		if x == nil {
			continue
		}
		in, at := p.isIn(y), c.place(x)
		switch {
		case after == talkTrash:
			p.wish(s, n, atTrash)
		case after == talkDone && in && at == atInbox:
			p.wish(s, n, atArchive)
		case after == talkOpen && in && n == latest:
			p.wish(s, n, atInbox)
		case before == talkTrash && goneFrom(at) && in:
			p.wish(s, n, atArchive)
		case before == talkTrash && goneFrom(at):
			p.wish(s, n, atSent)
		}
	}
}

// latest is the last email from outside among some.
func (p *post) latest(list []Row) int {
	id, at := 0, ""
	for _, y := range list {
		if v := argString(y, p.m.at); p.isIn(y) && (id == 0 || v >= at) {
			id, at = num(y["id"]), v
		}
	}
	return id
}

// saves asks for a copy of an email that left from here.
func (a *Engine) saves(p *post, s *State, y Row) error {
	if p.copies() == nil {
		return nil
	}
	c, set := p.copies(), a.opt.Mailer
	route, id := splitRecord(y[p.m.about])
	box := p.letterBox(route, id)
	if set == nil || box == nil || p.copyOf(s, num(y["id"])) != nil ||
		!slices.ContainsFunc(set.Boxes, func(b BoxServer) bool { return b.Both && strings.EqualFold(b.Address, argString(box, p.address)) }) {
		return nil
	}
	_, e := p.full.applyOperation(s, *c.r, 0, Row{c.Email: y["id"], c.Box: box["id"], c.Number: 0.0, c.Read: true, c.Want: atSent}, false, keptAction)
	return e
}

// messageID is the name an email has in every mailbox, or nothing when it has
// none that can be trusted.
func (p *post) messageID(y Row) string {
	name := argString(y, p.m.key)
	if name == "" && !p.isIn(y) {
		at, e := time.Parse(time.RFC3339Nano, argString(y, p.m.at))
		box := p.letterBox(splitRecord(y[p.m.about]))
		if e != nil || box == nil {
			return ""
		}
		_, domain, _ := strings.Cut(argString(box, p.address), "@")
		name = fmt.Sprintf("%d.%d@%s", at.UnixNano(), num(y["id"]), domain)
	}
	return safeName(name)
}
func safeName(v string) string {
	if len(v) >= 200 || !strings.Contains(v, "@") || strings.ContainsFunc(v, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return ""
	}
	return v
}

// settles brings a conversation up to date after an email moved elsewhere.
func (p *post) settles(s *State, y Row, from, to string) {
	c := p.copies()
	route, id := splitRecord(y[p.m.about])
	x := s.find(route, id)
	if route != p.talks.Route || x == nil || from == to {
		return
	}
	state := argString(x, p.state)
	next := state
	in, inbox, left, any := false, 0, 0, 0
	list := s.where(p.m.r.Route, p.m.about, y[p.m.about])
	for _, z := range list {
		in = in || p.isIn(z)
	}
	for _, z := range list {
		if in && !p.isIn(z) {
			continue // What we wrote stays in its own folder when a person deletes the rest.
		}
		at := ""
		if v := p.copyOf(s, num(z["id"])); v != nil {
			at = c.place(v)
		}
		any++
		if at == atInbox {
			inbox++
		}
		if at == "" || !goneFrom(at) {
			left++
		}
	}
	switch {
	case to == atInbox:
		next = talkOpen
	case any > 0 && left == 0 && p.trash:
		next = talkTrash
	case from == atInbox && inbox == 0 && state == talkOpen, state == talkTrash && !goneFrom(to):
		next = talkDone
	}
	if next == state {
		return
	}
	x = s.edit(route, id)
	x[p.state], x["version"] = next, float64(num(x["version"])+1)
	delete(x, p.until)
}

// placed notes where an email is elsewhere. It says no when nobody here knows
// the email.
func (p *post) placed(s *State, box int, name, role, epoch string, number int, read bool) (bool, error) {
	if name == "" {
		return false, nil
	}
	y := p.holds(box, name)
	if y == nil {
		return false, nil
	}
	if in := p.isIn(y); in && role == atSent || !in && role != atSent {
		return true, nil // Somebody wrote to their own address.
	}
	c, n := p.copies(), num(y["id"])
	x := p.copyOf(s, n)
	if x == nil {
		if _, e := p.full.applyOperation(s, *c.r, 0, Row{c.Email: float64(n), c.Box: float64(box), c.Folder: role, c.Epoch: epoch, c.Number: float64(number), c.Read: read}, false, keptAction); e != nil {
			return true, e
		}
		// Both sides had a life of their own. Read on one is read on both, and
		// what is finished on one is finished on both.
		if p.isIn(y) {
			if read && y[p.m.status] == mailReceived {
				p.marked(s, y, true)
			} else if !read && y[p.m.status] == mailRead {
				p.wish(s, n, wishRead)
			}
		}
		_, id := splitRecord(y[p.m.about])
		talk := s.find(p.talks.Route, id)
		switch state := argString(talk, p.state); {
		case state == talkTrash:
			p.wish(s, n, atTrash)
		case state == talkDone && role == atInbox:
			p.wish(s, n, atArchive)
		case state == talkOpen && role == atArchive && talk[p.until] == nil:
			p.settles(s, y, atInbox, role)
		}
		return true, nil
	}
	p.moved(s, x, y, role, epoch, number)
	return true, nil
}

// moved notes a new place of an email that somebody moved elsewhere.
func (p *post) moved(s *State, x, y Row, role, epoch string, number int) {
	c := p.copies()
	was := c.at(x)
	if was == role && argString(x, c.epoch) == epoch && num(x[c.number]) == number {
		return
	}
	free := c.place(x) == was // Nobody here wants it somewhere else.
	z := s.edit(c.r.Route, num(x["id"]))
	c.put(z, role)
	z[c.epoch], z[c.number], z["version"] = epoch, float64(number), float64(num(z["version"])+1)
	if strings.HasPrefix(role, wasAt) {
		delete(z, c.want)
	} else {
		c.keep(z, c.want, lessWish(argString(z, c.want), role))
	}
	if free && was != "" {
		p.settles(s, y, was, role)
	}
}

// marked says here that an email was read, or no longer.
func (p *post) marked(s *State, y Row, read bool) {
	m := p.m
	next := map[bool]string{true: mailRead, false: mailReceived}[read]
	route, id := splitRecord(y[m.about])
	talk := s.find(route, id)
	if !p.isIn(y) || y[m.status] == next || talk == nil {
		return
	}
	z := s.edit(m.r.Route, num(y["id"]))
	z[m.status], z["version"] = next, float64(num(z["version"])+1)
	unread := slices.ContainsFunc(s.where(m.r.Route, m.about, y[m.about]), func(v Row) bool { return v[m.status] == mailReceived })
	if talk[p.unread] != unread {
		x := s.edit(route, id)
		x[p.unread], x["version"] = unread, float64(num(x["version"])+1)
	}
}

// changeBox changes something of a mailbox in one step.
func (a *Engine) changeBox(change func(p *post, s *State) error) error {
	done, e := a.beginDecision()
	if e != nil {
		return e
	}
	defer done()
	a.principal, a.origin = "worker", "mail"
	who := a.actor
	a.actor = Identity{Role: "admin"}
	defer func() { a.actor = who }()
	p, s := a.post(), a.state.clone()
	if e := change(p, &s); e != nil {
		return e
	}
	if len(s.touched) == 0 {
		return nil
	}
	return a.commit(s)
}

// mailCopy is a copy as a round works with it, apart from the state.
type mailCopy struct {
	id, number         int
	name, place, epoch string
	read               bool
	want               string
	at                 string
}

// copiesIn reads copies of a mailbox for a round. A place gives the latest of
// that folder, and none gives those with something to do.
func (a *Engine) copiesIn(box int, place string) ([]mailCopy, error) {
	release, e := a.acquire(!a.distant())
	if e != nil {
		return nil, e
	}
	defer release()
	p := a.post()
	c := p.copies()
	var list []Row
	if h := p.full.state.distant(c.r.Route); h != nil {
		col := func(name string) string { return "t." + quoted(name) }
		if place == "" {
			list = h.read(col(c.Box)+"=$1 AND "+col(c.Want)+" IS NOT NULL ORDER BY "+h.id()+fmt.Sprintf(" LIMIT %d", mostWishes), box)
		} else {
			for _, v := range []string{place, wasAt + place} {
				list = append(list, h.read(col(c.Box)+"=$1 AND "+col(c.Folder)+"=$2 ORDER BY "+col(c.Number)+fmt.Sprintf(" DESC LIMIT %d", mostInStep), box, v)...)
			}
		}
	} else {
		for _, x := range p.full.state.where(c.r.Route, c.box, float64(box)) {
			if at := c.at(x); place == "" && x[c.want] != nil || place != "" && (at == place || at == wasAt+place) {
				list = append(list, x)
			}
		}
		if place == "" {
			list = list[:min(len(list), mostWishes)]
		} else {
			slices.SortFunc(list, func(x, y Row) int { return num(y[c.number]) - num(x[c.number]) })
			list = list[:min(len(list), 2*mostInStep)]
		}
	}
	out := make([]mailCopy, 0, len(list))
	for _, x := range list {
		f := mailCopy{id: num(x["id"]), number: num(x[c.number]), place: c.at(x), epoch: argString(x, c.epoch), read: x[c.read] == true, want: argString(x, c.want)}
		if place == "" {
			f.name, f.at = p.named(num(x[c.email]))
		}
		out = append(out, f)
	}
	return out, nil
}
func (p *post) named(email int) (name, at string) {
	y := p.m.full.state.find(p.m.r.Route, email)
	if y == nil || argString(y, p.m.to) == erasedMail && argString(y, p.m.key) == "" {
		return "", ""
	}
	return p.messageID(y), argString(y, p.m.at)
}

// boxRound brings one mailbox and the one elsewhere together.
type boxRound struct {
	a    *Engine
	b    BoxServer
	c    *imapLink
	box  int
	take func(fetched) error
	// names are the folders by their role. Without own, the archive holds
	// everything, so what is new there is not looked at.
	names map[string]string
	own   bool
	other []string
	since time.Time
}

// keepBoth runs a round for a mailbox that is the same on both sides.
func (a *Engine) keepBoth(c *imapLink, b BoxServer, box int, seen string, since time.Time, take func(fetched) error) (string, error) {
	if p := a.post(); p.Boxes.Copies == nil {
		return seen, fmt.Errorf("This application cannot keep both mailboxes the same.")
	}
	r := &boxRound{a: a, b: b, c: c, box: box, take: take, since: since}
	return r.both(seen)
}

// both runs one round. Seen is how far each folder was read.
func (r *boxRound) both(seen string) (string, error) {
	places := strings.Fields(strings.TrimPrefix(seen, bothMark))
	if !strings.HasPrefix(seen, bothMark) || len(places) != 3 {
		places = []string{"-", "-", "-"} // The first time, both sides get to know each other.
	}
	told := func() string { return bothMark + strings.Join(places, " ") }
	if e := r.c.canDo(); e != nil {
		return told(), e
	}
	if e := r.folders(); e != nil {
		return told(), e
	}
	if e := r.wishes(); e != nil {
		return told(), e
	}
	for i, role := range []string{atInbox, atSent, atArchive} {
		if r.names[role] == "" || role == atArchive && !r.own {
			continue
		}
		place, all, e := r.news(role, places[i])
		if places[i] = place; e != nil {
			return told(), e
		}
		if !all && role == atInbox {
			// What is still to come in the inbox decides what an archived
			// email means.
			return told(), nil
		}
	}
	for _, role := range []string{atInbox, atSent, atArchive, atTrash, atJunk} {
		if r.names[role] == "" {
			continue
		}
		if e := r.changes(role); e != nil {
			return told(), e
		}
	}
	if r.names[atArchive] == "" || r.names[atTrash] == "" {
		return told(), fmt.Errorf("The mailbox does not say which folders hold finished and deleted emails. Name them in the mail settings of the server.")
	}
	return told(), nil
}

const bothMark = "+"

// folders finds out which folder is which.
func (r *boxRound) folders() error {
	list, e := r.c.list()
	if e != nil {
		return e
	}
	r.names, r.own, r.other = map[string]string{atInbox: "INBOX"}, true, nil
	all := ""
	for role, name := range map[string]string{atSent: r.b.Sent, atArchive: r.b.Archive, atTrash: r.b.Trash} {
		if name != "" {
			r.names[role] = folderName(name)
		}
	}
	for _, x := range list {
		for flag, role := range map[string]string{`\sent`: atSent, `\archive`: atArchive, `\trash`: atTrash, `\junk`: atJunk} {
			if x.is(flag) && r.names[role] == "" {
				r.names[role] = x.name
			}
		}
		if x.is(`\all`) {
			all = x.name
		}
	}
	if r.names[atArchive] == "" {
		r.names[atArchive] = all
	}
	if all != "" && r.names[atArchive] == all {
		r.own = false
	}
	for _, x := range list {
		if known := slices.Contains(slices.Collect(maps.Values(r.names)), x.name) || strings.EqualFold(x.name, "INBOX"); !known && len(r.other) < mostFolders &&
			!slices.ContainsFunc([]string{`\noselect`, `\nonexistent`, `\all`, `\flagged`, `\important`, `\drafts`}, x.is) {
			r.other = append(r.other, x.name)
		}
	}
	return nil
}
func (r *boxRound) name(place string) string {
	if v, ok := strings.CutPrefix(place, atOther); ok {
		return v
	}
	return r.names[place]
}

// news reads what is new in a folder. It says whether that was all.
func (r *boxRound) news(role, place string) (string, bool, error) {
	f, e := r.c.enter(r.names[role], false)
	if e != nil {
		return place, false, e
	}
	before, text, _ := strings.Cut(place, ":")
	last := 0
	search := "UID SEARCH UNDELETED SINCE " + r.since.UTC().Format("2-Jan-2006")
	if before == f.epoch {
		last = parseID(text)
		search = fmt.Sprintf("UID SEARCH UNDELETED UID %d:*", last+1)
	}
	ids, e := r.c.numbers(search)
	if e != nil {
		return place, false, e
	}
	ids = slices.DeleteFunc(ids, func(n int) bool { return n <= last })
	place = f.epoch + ":" + strconv.Itoa(last)
	loaded := 0
	for i, id := range ids {
		if i == mostLookedAt || loaded == mostFetched {
			return place, false, nil
		}
		next := f.epoch + ":" + strconv.Itoa(id)
		x, e := r.c.look(id)
		if e != nil {
			return place, false, e
		}
		if x == nil || x.deleted {
			place = next
			continue
		}
		known := false
		note := func() error {
			return r.a.changeBox(func(p *post, s *State) (e error) {
				known, e = p.placed(s, r.box, x.name, role, f.epoch, id, x.read)
				return e
			})
		}
		if e := note(); e != nil {
			return place, false, e
		}
		if known {
			place = next
			continue
		}
		loaded++
		if x.size <= maxIncoming {
			line, raw, e := r.c.message(id, "FLAGS BODY.PEEK[]")
			if e != nil {
				return place, false, e
			}
			if len(raw) > 0 {
				if e := r.take(fetched{raw: raw, sent: role == atSent, read: strings.Contains(strings.ToLower(line), `\seen`), place: r.names[role] + " " + next}); e != nil {
					return place, false, e
				}
				if e := note(); e != nil {
					return place, false, e
				}
			}
		}
		place = next
	}
	return place, true, nil
}

// changes finds what somebody read, moved or deleted in a folder.
func (r *boxRound) changes(role string) error {
	f, e := r.c.enter(r.names[role], false)
	if e != nil {
		return e
	}
	key, state := r.b.Address+" "+role, f.state()
	if r.a.steadyBoxes[key] == state && state != "" {
		return nil
	}
	list, e := r.a.copiesIn(r.box, role)
	if e != nil {
		return e
	}
	list = slices.DeleteFunc(list, func(x mailCopy) bool { return x.epoch != f.epoch })
	if len(list) == 0 {
		r.remember(key, state)
		return nil
	}
	there, e := r.c.numbers("UID SEARCH UNDELETED")
	if e != nil {
		return e
	}
	fresh, e := r.c.numbers("UID SEARCH UNSEEN")
	if e != nil {
		return e
	}
	has := func(list []int, n int) bool { _, ok := slices.BinarySearch(list, n); return ok }
	var lost []mailCopy
	var told []mailCopy
	for _, x := range list {
		back := strings.HasPrefix(x.place, wasAt)
		switch in, read := has(there, x.number), !has(fresh, x.number); {
		case !in && !back:
			lost = append(lost, x)
		case in && (back || read != x.read):
			x.read = read
			told = append(told, x)
		}
	}
	for part := range slices.Chunk(told, 200) {
		if e := r.a.changeBox(func(p *post, s *State) error {
			c := p.copies()
			for _, t := range part {
				x := s.find(c.r.Route, t.id)
				if x == nil {
					continue
				}
				y := s.find(p.m.r.Route, num(x[c.email]))
				if argString(x, c.epoch) != t.epoch || num(x[c.number]) != t.number || y == nil {
					continue
				}
				if strings.HasPrefix(c.at(x), wasAt) {
					p.moved(s, x, y, role, t.epoch, t.number)
				}
				if x = s.find(c.r.Route, t.id); x[c.read] == t.read {
					continue
				}
				z := s.edit(c.r.Route, t.id)
				z[c.read], z["version"] = t.read, float64(num(z["version"])+1)
				if want := argString(z, c.want); lessWish(want, wishRead, wishUnread) != want {
					// Somebody here says something about it as well, and that counts.
					p.wish(s, num(x[c.email]), map[bool]string{true: wishRead, false: wishUnread}[strings.Contains(" "+want+" ", " "+wishRead+" ")])
					continue
				}
				p.marked(s, y, t.read)
			}
			return nil
		}); e != nil {
			return e
		}
	}
	for i, x := range lost {
		if i == mostSought {
			return nil // The next round goes on.
		}
		if e := r.sought(x); e != nil {
			return e
		}
	}
	r.remember(key, state)
	return nil
}
func (r *boxRound) remember(key, state string) {
	if r.a.steadyBoxes == nil {
		r.a.steadyBoxes = map[string]string{}
	}
	r.a.steadyBoxes[key] = state
}

// sought looks for an email that is no longer where it was.
func (r *boxRound) sought(x mailCopy) error {
	release, e := r.a.acquire(!r.a.distant())
	if e != nil {
		return e
	}
	p := r.a.post()
	if y := p.full.state.find(p.copies().r.Route, x.id); y != nil {
		x.name, _ = p.named(num(y[p.copies().email]))
	}
	release()
	place, epoch, number, e := r.find(x.name)
	if e != nil {
		return e
	}
	if place == "" {
		place, epoch, number = wasAt+x.place, x.epoch, x.number
	}
	return r.a.changeBox(func(p *post, s *State) error {
		c := p.copies()
		y := s.find(c.r.Route, x.id)
		if y == nil || num(y[c.number]) != x.number || argString(y, c.epoch) != x.epoch || c.at(y) != x.place {
			return nil // It moved in the meantime.
		}
		if z := s.find(p.m.r.Route, num(y[c.email])); z != nil {
			p.moved(s, y, z, place, epoch, number)
		}
		return nil
	})
}

// find looks for an email by its name, in every folder.
func (r *boxRound) find(name string) (place, epoch string, number int, e error) {
	if name == "" {
		return "", "", 0, nil
	}
	places := []string{atTrash, atJunk, atInbox, atArchive, atSent}
	for _, v := range r.other {
		if len(v) < 180 {
			places = append(places, atOther+v)
		}
	}
	for _, place := range places {
		if r.name(place) == "" {
			continue
		}
		f, e := r.c.enter(r.name(place), false)
		if refusal := (&imapRefusal{}); errors.As(e, &refusal) {
			continue
		}
		if e != nil {
			return "", "", 0, e
		}
		if n, e := r.c.byName(name); e != nil || n > 0 {
			return place, f.epoch, n, e
		}
	}
	return "", "", 0, nil
}

// wishes does elsewhere what people did here.
func (r *boxRound) wishes() error {
	list, e := r.a.copiesIn(r.box, "")
	if e != nil {
		return e
	}
	for _, x := range list {
		key := fmt.Sprintf("%s wish %d", r.b.Address, x.id)
		e := r.grant(x)
		if refusal := (&imapRefusal{}); errors.As(e, &refusal) {
			if r.a.troubled == nil {
				r.a.troubled = map[string]int{}
			}
			if r.a.troubled[key]++; r.a.troubled[key] < 4 {
				continue // The others go on, and this one gets another try.
			}
			log.Printf("The mailbox %s refuses a change and keeps its own state: %v", r.b.Address, e)
			e = r.granted(x, x, x.want)
		}
		if e != nil {
			return e
		}
		delete(r.a.troubled, key)
	}
	return nil
}

// granted notes what became of a wish. A newer one stays.
func (r *boxRound) granted(was, now mailCopy, words string) error {
	return r.a.changeBox(func(p *post, s *State) error {
		c := p.copies()
		x := s.find(c.r.Route, was.id)
		if x == nil {
			return nil
		}
		z := s.edit(c.r.Route, was.id)
		c.put(z, now.place)
		c.keep(z, c.epoch, now.epoch)
		z[c.number], z[c.read], z["version"] = float64(now.number), now.read, float64(num(z["version"])+1)
		want := lessWish(argString(x, c.want), strings.Fields(words)...)
		if strings.HasPrefix(now.place, wasAt) {
			want = ""
		}
		c.keep(z, c.want, want)
		return nil
	})
}

// grant does what is wished for one email.
func (r *boxRound) grant(x mailCopy) error {
	now := x
	if x.place == "" {
		return r.leave(x)
	}
	if x.name == "" {
		return r.granted(x, x, x.want)
	}
	name := r.name(x.place)
	found := false
	if name != "" {
		f, e := r.c.enter(name, true)
		if e != nil {
			return e
		}
		if f.epoch == x.epoch {
			y, e := r.c.look(x.number)
			if e != nil {
				return e
			}
			found = y != nil && !y.deleted && y.name == x.name
		}
	}
	if !found {
		// Somebody moved it there in the meantime. What is wished here counts.
		place, epoch, number, e := r.find(x.name)
		if e != nil {
			return e
		}
		if place == "" {
			now.place = wasAt + x.place
			return r.granted(x, now, x.want)
		}
		now.place, now.epoch, now.number = place, epoch, number
		if name = r.name(place); name != "" {
			if f, e := r.c.enter(name, true); e != nil {
				return e
			} else if f.epoch != epoch {
				return nil // The next round looks again.
			}
		}
	}
	for _, word := range strings.Fields(x.want) {
		switch word {
		case wishRead, wishUnread:
			sign := map[string]string{wishRead: "+", wishUnread: "-"}[word]
			if _, e := r.c.do(fmt.Sprintf(`UID STORE %d %sFLAGS.SILENT (\Seen)`, now.number, sign)); e != nil {
				return e
			}
			now.read = word == wishRead
		}
	}
	for _, word := range strings.Fields(x.want) {
		target := r.names[word]
		if !slices.Contains(placeWishes, word) || target == "" || target == name {
			continue
		}
		f, number, e := r.c.move(now.number, name, target, x.name)
		if e != nil {
			return e
		}
		now.place, now.epoch, now.number = word, f, number
	}
	return r.granted(x, now, x.want)
}

// leave keeps an email that left from here in the folder with what was sent. A
// provider that does so by itself has it there already.
func (r *boxRound) leave(x mailCopy) error {
	at, e := time.Parse(time.RFC3339Nano, x.at)
	name := r.names[atSent]
	if e != nil || x.name == "" || name == "" {
		return r.granted(x, x, x.want)
	}
	if r.a.now().Sub(at) < saveAfter {
		return nil
	}
	f, e := r.c.enter(name, false)
	if e != nil {
		return e
	}
	now := x
	now.place, now.epoch, now.read = atSent, f.epoch, true
	if now.number, e = r.c.byName(x.name); e != nil {
		return e
	}
	if now.number > 0 {
		return r.granted(x, now, atSent)
	}
	var raw []byte
	if e := r.a.changeBox(func(p *post, s *State) error {
		c := p.copies()
		y := s.find(p.m.r.Route, num(s.find(c.r.Route, x.id)[c.email]))
		if y == nil || y[p.m.status] != mailSent || argString(y, p.m.to) == erasedMail {
			return nil
		}
		l, e := r.a.writeLetter(p.m, y)
		if e == nil {
			raw = l.raw
		}
		return nil // Without its files, it stays here only.
	}); e != nil {
		return e
	}
	if raw == nil {
		return r.granted(x, x, x.want)
	}
	if e := r.c.append(name, raw, at); e != nil {
		return e
	}
	if f, e = r.c.enter(name, false); e != nil {
		return e
	}
	if now.number, e = r.c.byName(x.name); e != nil {
		return e
	}
	if now.epoch = f.epoch; now.number == 0 {
		return r.granted(x, x, x.want) // The server gave it another name, so it is never added twice.
	}
	return r.granted(x, now, atSent)
}

// imapPlace is one folder of the server.
type imapPlace struct {
	name  string
	flags []string
}

func (x imapPlace) is(flag string) bool {
	return slices.ContainsFunc(x.flags, func(v string) bool { return strings.EqualFold(v, flag) })
}

// list asks for all folders.
func (c *imapLink) list() ([]imapPlace, error) {
	list, e := c.do(`LIST "" "*"`)
	if e != nil {
		return nil, e
	}
	var out []imapPlace
	for _, x := range list {
		m := imapFolder.FindStringSubmatch(x.line)
		if m == nil {
			continue
		}
		name := m[2]
		if len(x.texts) > 0 {
			name = string(x.texts[0])
		} else if len(name) > 1 && name[0] == '"' {
			name = strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(name[1 : len(name)-1])
		}
		if !strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || r == 0x7f }) {
			out = append(out, imapPlace{name, strings.Fields(m[1])})
		}
	}
	return out, nil
}

// canDo asks what the server knows.
func (c *imapLink) canDo() error {
	list, e := c.do("CAPABILITY")
	if e != nil {
		return e
	}
	c.can = map[string]bool{}
	for _, x := range list {
		if rest, ok := strings.CutPrefix(strings.ToUpper(x.line), "* CAPABILITY "); ok {
			for _, v := range strings.Fields(rest) {
				c.can[v] = true
			}
		}
	}
	return nil
}

// imapState is a folder as it is now.
type imapState struct{ epoch, exists, next, change string }

// state differs when anything in the folder changed. Not every server says so.
func (f imapState) state() string {
	if f.change == "" || f.change == "0" {
		return ""
	}
	return strings.Join([]string{f.epoch, f.exists, f.next, f.change}, " ")
}

var imapWords = map[string]*regexp.Regexp{
	"epoch": imapValidity, "exists": regexp.MustCompile(`(?i)^\* (\d+) EXISTS$`), "next": regexp.MustCompile(`(?i)\[UIDNEXT (\d+)\]`), "change": regexp.MustCompile(`(?i)\[HIGHESTMODSEQ (\d+)\]`),
}

// enter opens a folder, to look or to change something.
func (c *imapLink) enter(name string, change bool) (imapState, error) {
	word := "EXAMINE "
	if change {
		word = "SELECT "
	}
	list, e := c.do(word + imapText(name))
	if e != nil {
		return imapState{}, e
	}
	found := map[string]string{}
	for _, x := range list {
		for key, rule := range imapWords {
			if m := rule.FindStringSubmatch(x.line); m != nil {
				found[key] = m[1]
			}
		}
	}
	if found["epoch"] == "" {
		return imapState{}, fmt.Errorf("The mailbox does not answer as expected.")
	}
	return imapState{found["epoch"], found["exists"], found["next"], found["change"]}, nil
}

// numbers gives the numbers of a search, in order.
func (c *imapLink) numbers(search string) ([]int, error) {
	list, e := c.ask(search, mostOfSearch)
	if e != nil {
		return nil, e
	}
	var out []int
	for _, x := range list {
		if rest, ok := strings.CutPrefix(strings.ToUpper(x.line), "* SEARCH"); ok {
			for _, v := range strings.Fields(rest) {
				if n := parseID(v); n > 0 {
					out = append(out, n)
				}
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// looked is what a server says of an email without its contents.
type looked struct {
	name          string
	read, deleted bool
	size          int
}

func (c *imapLink) look(id int) (*looked, error) {
	line, raw, e := c.message(id, "FLAGS RFC822.SIZE BODY.PEEK[HEADER.FIELDS (MESSAGE-ID)]")
	if e != nil || line == "" {
		return nil, e
	}
	out := &looked{size: parseID(imapWord(line, "RFC822.SIZE"))}
	flags := strings.ToLower(line)
	out.read, out.deleted = strings.Contains(flags, `\seen`), strings.Contains(flags, `\deleted`)
	if x := messageName.FindSubmatch(raw); x != nil {
		out.name = safeName(string(x[1]))
	}
	return out, nil
}

// byName finds an email in the open folder.
func (c *imapLink) byName(name string) (int, error) {
	ids, e := c.numbers("UID SEARCH UNDELETED HEADER Message-ID " + imapText(name))
	if e != nil {
		return 0, e
	}
	for i, id := range slices.Backward(ids) {
		// A search also finds longer names that hold this one.
		if x, e := c.look(id); e != nil {
			return 0, e
		} else if x != nil && x.name == name && !x.deleted {
			return id, nil
		}
		if len(ids)-i == 10 {
			break
		}
	}
	return 0, nil
}

// move takes an email of the open folder to another one. A server that cannot
// move makes a copy and marks the first one as deleted. When the connection
// ends in between, the copy is found the next time, so there is never a third.
func (c *imapLink) move(id int, from, to, name string) (string, int, error) {
	if c.can["MOVE"] {
		if _, e := c.do(fmt.Sprintf("UID MOVE %d %s", id, imapText(to))); e != nil {
			return "", 0, e
		}
	} else {
		if _, e := c.enter(to, false); e != nil {
			return "", 0, e
		}
		there, e := c.byName(name)
		if e != nil {
			return "", 0, e
		}
		if _, e := c.enter(from, true); e != nil {
			return "", 0, e
		}
		if there == 0 {
			if _, e := c.do(fmt.Sprintf("UID COPY %d %s", id, imapText(to))); e != nil {
				return "", 0, e
			}
		}
		if _, e := c.do(fmt.Sprintf(`UID STORE %d +FLAGS.SILENT (\Deleted)`, id)); e != nil {
			return "", 0, e
		}
		if c.can["UIDPLUS"] {
			// Without it, all emails that anybody marked would go.
			if _, e := c.do(fmt.Sprintf("UID EXPUNGE %d", id)); e != nil {
				return "", 0, e
			}
		}
	}
	f, e := c.enter(to, false)
	if e != nil {
		return "", 0, e
	}
	n, e := c.byName(name)
	if e == nil && n == 0 {
		e = &imapRefusal{"the email did not arrive in " + to}
	}
	return f.epoch, n, e
}

// append adds an email to a folder.
func (c *imapLink) append(name string, raw []byte, at time.Time) error {
	c.n++
	tag := fmt.Sprintf("b%d", c.n)
	broke := fmt.Errorf("The connection to the mailbox broke off.")
	if _, e := fmt.Fprintf(c.conn, "%s APPEND %s (\\Seen) \"%s\" {%d}\r\n", tag, imapText(name), at.UTC().Format("02-Jan-2006 15:04:05 -0700"), len(raw)); e != nil {
		return broke
	}
	for sent, lines := false, 0; lines < 1000; lines++ {
		x, e := c.answer(mostAnswer)
		if e != nil {
			return e
		}
		if strings.HasPrefix(x.line, "+") && !sent {
			sent = true
			if _, e := c.conn.Write(raw); e != nil {
				return broke
			}
			if _, e := io.WriteString(c.conn, "\r\n"); e != nil {
				return broke
			}
			continue
		}
		if rest, ok := strings.CutPrefix(x.line, tag+" "); ok {
			if word, text, _ := strings.Cut(rest, " "); !strings.EqualFold(word, "OK") {
				return &imapRefusal{text}
			}
			return nil
		}
	}
	return fmt.Errorf("The mailbox sent more than it should.")
}

// folderName writes a name the way mail servers do, with a form of UTF-7.
func folderName(v string) string {
	var b strings.Builder
	var wide []rune
	flush := func() {
		if len(wide) == 0 {
			return
		}
		const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+,"
		b.WriteByte('&')
		bits, n := uint32(0), 0
		for _, u := range utf16.Encode(wide) {
			bits, n = bits<<16|uint32(u), n+16
			for n >= 6 {
				b.WriteByte(letters[bits>>(n-6)&63])
				n -= 6
			}
			bits &= 1<<n - 1
		}
		if n > 0 {
			b.WriteByte(letters[bits<<(6-n)&63])
		}
		b.WriteByte('-')
		wide = nil
	}
	for _, r := range v {
		if r < ' ' || r > '~' {
			wide = append(wide, r)
			continue
		}
		if flush(); r == '&' {
			b.WriteString("&-")
		} else {
			b.WriteRune(r)
		}
	}
	flush()
	return b.String()
}

// onlyOne lets only one server work on a mailbox at a time.
func (a *Engine) onlyOne(ctx context.Context, b BoxServer) (func(), bool) {
	if a.db == nil {
		return func() {}, true
	}
	conn, e := a.db.Conn(ctx)
	if e != nil {
		return nil, false
	}
	h := fnv.New64a()
	io.WriteString(h, a.db.schema+" mailbox "+strings.ToLower(b.Address))
	key, mine := int64(h.Sum64()), false
	if e := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", key).Scan(&mine); e != nil || !mine {
		conn.Close()
		return nil, false
	}
	return func() {
		conn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", key)
		conn.Close()
	}, true
}
