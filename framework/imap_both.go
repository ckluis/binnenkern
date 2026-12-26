package binnenkern

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"maps"
	"net/mail"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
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
// on the other side, the email with that number has to be the right one. A
// Message-ID alone does not say so, because the sender chooses it. The lines
// about how the email came here say it too, and those a sender does not know.

// CopyFields names what the framework keeps of an email in a mailbox elsewhere.
type CopyFields struct {
	Resource, Email, Box, Folder, Epoch, Number, Read, Want string
	// Name is the name of a folder that a person made there. Mark tells two
	// emails with the same Message-ID apart.
	Name, Mark string
}

// The places of an email elsewhere. One with a dash in front was there last and
// is gone. One in a folder of its own is other: with the name.
const (
	atInbox, atSent, atArchive, atTrash, atJunk = "inbox", "sent", "archive", "trash", "junk"

	atOther = "other:"
	wasAt   = "-"

	wishRead, wishUnread = "read", "unread"
	// These stand beside a wish as soon as the other side is asked for it. If the
	// answer never comes, nobody knows how it is there, and whatever people want
	// next has to be asked for again.
	// That of a place names it: "~archive".
	unsureRead, unsurePlace = "~read", "~"

	mostWishes    = 200   // changes that are made there in a round
	mostWaiting   = 5000  // changes that are read for it
	mostLookedAt  = 1000  // new emails of one folder that are looked at in a round
	mostSought    = 50    // emails that are looked for in all folders in a round
	mostFolders   = 500   // folders that are looked through
	mostTurns     = 20    // folders a person made that are compared in a round
	mostAlike     = 100   // emails under one name that are looked at
	mostTries     = 20    // before a folder that cannot be read counts as empty
	mostInStep    = 20000 // the latest emails of a folder that stay the same on both sides
	mostOfSearch  = 16 << 20
	ownNameHeader = "X-Own-Message-Id"

	slowest      = 50_000           // bytes a second, for which a large email gets more time
	mostRefused  = 20               // new emails of one folder that a server refuses in a round
	mostPerEmail = 90 * time.Second // for one email on a slow line
	saveAfter    = 2 * time.Minute  // a provider that keeps what we send does so by then
)

var (
	placeWishes  = []string{atInbox, atSent, atArchive, atTrash}
	unsurePlaces = []string{unsurePlace + atInbox, unsurePlace + atSent, unsurePlace + atArchive, unsurePlace + atTrash}
)

// boxCopies gives the fields of the copies their keys.
type boxCopies struct {
	*CopyFields
	r                                                         *Resource
	email, box, folder, name, mark, epoch, number, read, want string
}

func (p *post) copies() *boxCopies {
	if p == nil || p.Boxes.Copies == nil {
		return nil
	}
	c := p.Boxes.Copies
	r := p.full.resource(c.Resource)
	k := func(name string) string { return r.field(name).Key }
	return &boxCopies{c, r, k(c.Email), k(c.Box), k(c.Folder), k(c.Name), k(c.Mark), k(c.Epoch), k(c.Number), k(c.Read), k(c.Want)}
}

func (a *Engine) checkCopies() error {
	m := a.config.Mail
	c := m.Boxes.Copies
	if c == nil {
		return nil
	}
	return a.checkKept("copies of emails", c.Resource, []wantedField{{c.Email, "integer", m.Emails.Resource, false, false, ""}, {c.Box, "integer", m.Boxes.Resource, false, false, ""},
		{c.Folder, "string", "", false, true, ""}, {c.Name, "string", "", false, true, "personal"}, {c.Mark, "string", "", false, true, ""}, {c.Epoch, "string", "", false, true, ""}, {c.Number, "integer", "", false, false, ""}, {c.Read, "boolean", "", false, false, ""}, {c.Want, "string", "", false, true, ""}})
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

// within tells whether an email is in a folder, or was there last.
func (c *boxCopies) within(x Row, place string) bool {
	at := strings.TrimPrefix(c.at(x), wasAt)
	return at == place
}

// place is where an email is, or where it goes.
func (c *boxCopies) place(x Row) string {
	return cmp.Or(placeWish(argString(x, c.want)), c.at(x))
}

// lessWish leaves wishes out of a list of them.
func lessWish(want string, words ...string) string {
	return strings.Join(slices.DeleteFunc(strings.Fields(want), func(v string) bool { return slices.Contains(words, v) }), " ")
}

// placeWish is the place in a list of wishes, if there is one.
func placeWish(want string) string {
	for _, v := range strings.Fields(want) {
		if slices.Contains(placeWishes, v) {
			return v
		}
	}
	return ""
}
func readWish(want string) string {
	for _, v := range strings.Fields(want) {
		if v == wishRead || v == wishUnread {
			return v
		}
	}
	return ""
}

// askedPlace is the place that the other side was asked for without an answer.
func askedPlace(want string) string {
	for _, v := range placeWishes {
		if hasWish(want, unsurePlace+v) {
			return v
		}
	}
	return ""
}
func hasWish(want, word string) bool { return slices.Contains(strings.Fields(want), word) }

// tidyWish leaves out what stands beside a wish that is gone.
func tidyWish(want string) string {
	if readWish(want) == "" {
		want = lessWish(want, unsureRead)
	}
	if placeWish(want) == "" {
		want = lessWish(want, unsurePlaces...)
	}
	return want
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
		if next = lessWish(want, wishRead, wishUnread); hasWish(want, unsureRead) || (word == wishRead) != (x[c.read] == true) {
			next = strings.TrimSpace(next + " " + word)
		}
	default:
		if next = lessWish(want, placeWishes...); askedPlace(want) != "" || word != at {
			next = strings.TrimSpace(next + " " + word)
		}
	}
	if next = tidyWish(next); next != want {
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
		if at == atInbox || at == "" && z[p.m.status] == mailReceived {
			// An unread email that is not kept the same is not finished either.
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

// mailSpot is where a server keeps an email: a place, and a number in it.
type mailSpot struct {
	place, epoch string
	number       int
}

// placed notes where an email is elsewhere. It says no when nobody here knows
// the email. When the email was somewhere else before, it gives that back and
// changes nothing, because it can be in both places. New is the email when it just
// came in here.
func (p *post) placed(s *State, box int, l *looked, at mailSpot, new Row) (known bool, was *mailCopy, e error) {
	if l.name == "" {
		return false, nil, nil
	}
	y, fresh := new, new != nil
	if !fresh {
		y = p.holds(box, l.name)
	}
	if y == nil && at.place == atSent {
		y = p.renamed(s, box, l)
	}
	if y == nil {
		return false, nil, nil
	}
	if in := p.isIn(y); in && at.place == atSent || !in && at.place != atSent {
		return true, nil, nil // Somebody wrote to their own address.
	}
	c, n := p.copies(), num(y["id"])
	if x := p.copyOf(s, n); x != nil {
		now := copied(c, x)
		switch {
		case now.mark != "" && now.mark != l.mark:
			return true, nil, nil // Another email that carries the same name.
		case now.mailSpot == at:
			return true, nil, nil
		case now.place == "" || strings.HasPrefix(now.place, wasAt) || now.place == at.place && now.epoch != at.epoch:
			p.moved(s, x, y, at, l.mark)
			return true, nil, nil
		}
		return true, &now, nil
	}
	if from, e := addresses(argString(y, p.m.from)); !fresh && p.isIn(y) && (e != nil || len(from) == 0 || !strings.EqualFold(from[0].Address, l.from)) {
		return true, nil, nil
	}
	if _, e := p.full.applyOperation(s, *c.r, 0, Row{c.Email: float64(n), c.Box: float64(box), c.Folder: at.place, c.Mark: l.mark, c.Epoch: at.epoch, c.Number: float64(at.number), c.Read: l.read}, false, keptAction); e != nil {
		return true, nil, e
	}
	_, id := splitRecord(y[p.m.about])
	talk := s.find(p.talks.Route, id)
	state := argString(talk, p.state)
	if fresh {
		// An answer brings a conversation back, also when somebody has read it
		// on a phone before we saw it.
		switch {
		case at.place == atInbox && (state != talkOpen || talk[p.until] != nil):
			z := s.edit(p.talks.Route, id)
			z[p.state], z["version"] = talkOpen, float64(num(z["version"])+1)
			delete(z, p.until)
		case at.place == atArchive && state == talkOpen && talk[p.until] == nil:
			p.settles(s, y, atInbox, at.place)
		case at.place == atArchive && state == talkTrash:
			p.settles(s, y, "", at.place)
		}
		return true, nil, nil
	}
	// Both sides had a life of their own. Read on one is read on both, and what
	// is finished on one is finished on both.
	if p.isIn(y) {
		if l.read && y[p.m.status] == mailReceived {
			p.marked(s, y, true)
		} else if !l.read && y[p.m.status] == mailRead {
			p.wish(s, n, wishRead)
		}
	}
	switch {
	case state == talkTrash:
		p.wish(s, n, atTrash)
	case state == talkDone && at.place == atInbox:
		p.wish(s, n, atArchive)
	case state == talkOpen && at.place == atArchive && talk[p.until] == nil:
		p.settles(s, y, atInbox, at.place)
	}
	return true, nil, nil
}

// renamed finds an email that left from here and that the provider keeps under
// a name of its own. The email itself says so. From then on it has that name
// here too, because answers refer to it.
func (p *post) renamed(s *State, box int, l *looked) Row {
	if l.own == "" || l.own == l.name {
		return nil
	}
	y := p.holds(box, l.own)
	if y == nil || p.isIn(y) {
		return nil
	}
	if x := p.copyOf(s, num(y["id"])); x == nil || p.copies().at(x) != "" {
		return nil
	}
	z := s.edit(p.m.r.Route, num(y["id"]))
	z[p.m.key], z["version"] = l.name, float64(num(z["version"])+1)
	return z
}

// moved notes a new place of an email that somebody moved elsewhere.
func (p *post) moved(s *State, x, y Row, to mailSpot, mark string) {
	c := p.copies()
	was := copied(c, x)
	if was.mailSpot == to {
		return
	}
	free := placeWish(argString(x, c.want)) == "" // Nobody here wants it somewhere.
	z := s.edit(c.r.Route, num(x["id"]))
	c.put(z, to.place)
	if mark != "" {
		z[c.mark] = mark
	}
	z[c.epoch], z[c.number], z["version"] = to.epoch, float64(to.number), float64(num(z["version"])+1)
	if strings.HasPrefix(to.place, wasAt) {
		delete(z, c.want)
	} else {
		c.keep(z, c.want, tidyWish(lessWish(lessWish(argString(z, c.want), to.place), unsurePlaces...)))
	}
	if free && was.place != "" {
		p.settles(s, y, was.place, to.place)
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

// change is changeBox for a round. A server that no longer has the mailbox says
// no, so what it saw before undoes nothing of the one that took over.
func (r *boxRound) change(change func(p *post, s *State) error) error {
	return r.a.changeBox(func(p *post, s *State) error {
		if e := r.lock.held(); e != nil {
			return e
		}
		return change(p, s)
	})
}

// mailCopy is a copy as a round works with it, apart from the state.
type mailCopy struct {
	mailSpot
	id         int
	name, mark string
	read       bool
	want       string // without what is unsure
	unsure     string
	at         string
}

func copied(c *boxCopies, x Row) mailCopy {
	want := lessWish(lessWish(argString(x, c.want), unsureRead), unsurePlaces...)
	return mailCopy{mailSpot: mailSpot{c.at(x), argString(x, c.epoch), num(x[c.number])}, id: num(x["id"]), mark: argString(x, c.mark), read: x[c.read] == true, want: want, unsure: lessWish(argString(x, c.want), strings.Fields(want)...)}
}

// is tells whether an email there is the one this copy stands for.
func (x mailCopy) is(l *looked) bool {
	return l != nil && !l.deleted && l.name == x.name && (x.mark == "" || l.mark == x.mark)
}

// copiesIn reads copies of a mailbox for a round. A place gives the latest of
// that folder, and none gives those with something to do.
func (a *Engine) copiesIn(box int, place string, without ...string) ([]mailCopy, error) {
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
			none := ""
			args := []any{box}
			for _, v := range without {
				args = append(args, v)
				none += fmt.Sprintf(" AND "+col(c.Want)+"<>$%d", len(args))
			}
			list = h.read(col(c.Box)+"=$1 AND "+col(c.Want)+" IS NOT NULL"+none+" ORDER BY "+h.id()+fmt.Sprintf(" LIMIT %d", mostWaiting), args...)
		} else {
			role, name, one := strings.Cut(place, ":")
			where := col(c.Box) + "=$1 AND " + col(c.Folder) + "=$2"
			args := []any{box, role}
			if one {
				where, args = where+" AND "+col(c.Name)+"=$3", append(args, name)
			}
			for _, v := range []string{role, wasAt + role} {
				args[1] = v
				list = append(list, h.read(where+" ORDER BY "+col(c.Number)+fmt.Sprintf(" DESC LIMIT %d", mostInStep), args...)...)
			}
		}
	} else {
		for _, x := range p.full.state.where(c.r.Route, c.box, float64(box)) {
			if place == "" && x[c.want] != nil && !slices.Contains(without, argString(x, c.want)) || place != "" && c.within(x, place) {
				list = append(list, x)
			}
		}
		if place == "" {
			list = list[:min(len(list), mostWaiting)]
		} else {
			slices.SortFunc(list, func(x, y Row) int { return num(y[c.number]) - num(x[c.number]) })
			list = list[:min(len(list), 2*mostInStep)]
		}
	}
	out := make([]mailCopy, 0, len(list))
	for _, x := range list {
		f := copied(c, x)
		if place == "" {
			f.name, f.at = p.named(num(x[c.email]))
		}
		out = append(out, f)
	}
	return out, nil
}

// inOwn gives the copies in the folders that a person made, once a round.
// Their names can be encrypted, so they are compared after reading.
func (r *boxRound) inOwn() (map[string][]mailCopy, error) {
	if r.mine != nil {
		return r.mine, nil
	}
	release, e := r.a.acquire(!r.a.distant())
	if e != nil {
		return nil, e
	}
	defer release()
	p := r.a.post()
	c := p.copies()
	out := map[string][]mailCopy{}
	add := func(x Row) {
		y := copied(c, x)
		if at := strings.TrimPrefix(y.place, wasAt); strings.HasPrefix(at, atOther) {
			out[at] = append(out[at], y)
		}
	}
	if h := p.full.state.distant(c.r.Route); h != nil {
		col := func(name string) string { return "t." + quoted(name) }
		role := strings.TrimSuffix(atOther, ":")
		for last := 0; ; {
			list := h.read(col(c.Box)+"=$1 AND "+col(c.Folder)+" IN ($2,$3) AND "+h.id()+">$4 ORDER BY "+h.id()+fmt.Sprintf(" LIMIT %d", mostWaiting), r.box, role, wasAt+role, last)
			for _, x := range list {
				add(x)
				last = max(last, num(x["id"]))
			}
			if len(list) < mostWaiting {
				break
			}
		}
	} else {
		for _, x := range p.full.state.where(c.r.Route, c.box, float64(r.box)) {
			add(x)
		}
	}
	for at, list := range out {
		slices.SortFunc(list, func(x, y mailCopy) int { return y.number - x.number })
		out[at] = list[:min(len(list), 2*mostInStep)]
	}
	r.mine = out
	return out, nil
}

// sealed tells whether the names of folders are encrypted.
func (r *boxRound) sealed() (sealed bool, e error) {
	e = r.a.looks(func(p *post) { c := p.copies(); sealed = p.full.sealedField(*c.r.field(c.Name)) })
	return sealed, e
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
	more  bool // there are folders that are not looked at
	since time.Time
	// there is what a folder held when it was looked at in this round.
	there    map[string][]int
	sentRead bool // everything in the folder with what was sent is known
	again    func() (*imapLink, error)
	broke    int         // how often a new email ended the connection
	opened   int         // connections after the first one
	lock     *boxLock    // says that no other server works on this mailbox
	stopped  func() bool // the application stops
	trouble  error       // what did not work, while the rest went on
	// skipped are new emails that the server cannot hand over, with the role of
	// their folder. They are tried again later.
	skipped []mailSpot
	missing int                   // others that could not be taken in
	room    int                   // for what is kept about how far it was read
	moved   bool                  // an email got a new place in this round
	mine    map[string][]mailCopy // what is in the folders of a person
}

const mostNotHanded = 5 // more than that is no fault of an email

// keepBoth runs a round for a mailbox that is the same on both sides.
func (a *Engine) keepBoth(r *boxRound, seen string) (string, error) {
	if a.copiesRoute() == "" {
		return seen, fmt.Errorf("This application cannot keep both mailboxes the same.")
	}
	h := fnv.New32a()
	io.WriteString(h, strings.ToLower(r.b.IMAP)+" "+r.b.User)
	r.a, r.there = a, map[string][]int{}
	r.c.host = fmt.Sprintf("%08x.", h.Sum32())
	r.c.may, r.c.made = r.lock.held, &a.boxWork
	if e := r.c.canDo(); e != nil {
		return seen, e
	}
	first := r.c
	defer func() {
		if r.c != first {
			r.c.conn.Close()
		}
	}()
	return r.both(seen)
}

// goesOn opens a new connection after something went wrong on the old one, so
// that one bad email or change does not keep everything else waiting.
func (r *boxRound) goesOn(why error) error {
	if r.trouble == nil {
		r.trouble = why
	}
	if r.opened++; r.opened > 9 || r.stopped() || errors.Is(why, errAway) {
		return why
	}
	r.c.conn.Close()
	c, e := r.again()
	if e != nil {
		return e
	}
	c.host, c.can, c.may, c.made, c.until, r.c = r.c.host, r.c.can, r.c.may, r.c.made, r.c.until, c
	c.conn.SetDeadline(c.until)
	return nil
}

// both runs one round. Seen is how far each folder was read.
func (r *boxRound) both(seen string) (string, error) {
	roles := []string{atInbox, atSent, atArchive}
	places := strings.Fields(strings.TrimPrefix(seen, bothMark))
	if !strings.HasPrefix(seen, bothMark) || len(places) < 3 {
		places = []string{"-", "-", "-"} // The first time, both sides get to know each other.
	}
	for _, v := range places[3:] {
		i, number, _ := strings.Cut(v, "=")
		n := parseID(number)
		if role := slices.Index([]string{"0", "1", "2"}, i); role >= 0 && n > 0 {
			epoch, _, _ := strings.Cut(places[role], ":")
			r.skipped = append(r.skipped, mailSpot{roles[role], epoch, n})
		}
	}
	places = places[:3]
	told := func() string {
		out := bothMark + strings.Join(places, " ")
		for _, x := range r.skipped {
			i := slices.Index(roles, x.place)
			if epoch, _, _ := strings.Cut(places[i], ":"); epoch == x.epoch { // Otherwise the whole folder is read again.
				out += fmt.Sprintf(" %d=%d", i, x.number)
			}
		}
		return out
	}
	if e := r.folders(); e != nil {
		return told(), e
	}
	done := true
	for i, role := range roles {
		if r.names[role] == "" || role == atArchive && !r.own {
			continue
		}
		place, all, e := r.news(role, places[i])
		if places[i] = place; e != nil {
			// What people did here still goes there.
			if e := r.goesOn(e); e != nil {
				return told(), e
			}
			done = false
			break
		}
		if !all && role == atInbox {
			// What is still to come in the inbox decides what an archived
			// email means.
			done = false
			break
		}
	}
	if e := r.wishes(); e != nil {
		return told(), e
	}
	if done {
		if e := r.compares(); e != nil {
			return told(), e
		}
	}
	if n := len(r.skipped) + r.missing; n > 0 {
		r.trouble = fmt.Errorf("Some new emails (%d) could not be taken in. The next tries follow.", n)
	}
	if r.trouble == nil && r.names[atSent] == "" {
		r.trouble = fmt.Errorf("The mailbox does not say which folder holds sent emails. Name it in the mail settings of the server.")
	}
	if r.trouble == nil && (r.names[atArchive] == "" || r.names[atTrash] == "") {
		r.trouble = fmt.Errorf("The mailbox does not say which folders hold finished and deleted emails. Name them in the mail settings of the server.")
	}
	return told(), r.trouble
}

const bothMark = "+"

// folders finds out which folder is which.
func (r *boxRound) folders() error {
	list, e := r.c.list()
	if e != nil {
		return e
	}
	r.names, r.own, r.other = map[string]string{atInbox: "INBOX"}, true, nil
	has := func(name string) bool {
		return slices.ContainsFunc(list, func(x imapPlace) bool { return x.name == name })
	}
	taken := func(name string) bool {
		return strings.EqualFold(name, "INBOX") || slices.Contains(slices.Collect(maps.Values(r.names)), name)
	}
	set := map[string]bool{}
	for _, v := range [][2]string{{atSent, r.b.Sent}, {atArchive, r.b.Archive}, {atTrash, r.b.Trash}} {
		role, name := v[0], v[1]
		if name == "" {
			continue
		}
		if !has(name) {
			name = folderName(name) // Somebody may also write it the way the server does.
		}
		if set[role] = true; has(name) && !taken(name) {
			r.names[role] = name
		} else if r.trouble == nil {
			r.trouble = fmt.Errorf("The mailbox has no folder %s of its own.", v[1])
		}
	}
	all := ""
	for _, v := range [][2]string{{`\trash`, atTrash}, {`\junk`, atJunk}, {`\sent`, atSent}, {`\archive`, atArchive}} {
		for _, x := range list {
			if x.is(v[0]) && r.names[v[1]] == "" && !set[v[1]] && !taken(x.name) {
				r.names[v[1]] = x.name
			}
		}
	}
	for _, x := range list {
		if x.is(`\all`) {
			all = x.name
		}
	}
	if r.names[atArchive] == "" && !set[atArchive] && all != "" && !taken(all) {
		r.names[atArchive] = all
	}
	if all != "" && r.names[atArchive] == all {
		r.own = false
	}
	for _, x := range list {
		if taken(x.name) || slices.ContainsFunc([]string{`\noselect`, `\nonexistent`, `\all`, `\flagged`, `\important`, `\drafts`}, x.is) {
			continue
		}
		if len(r.other) == mostFolders {
			r.more = true
			break
		}
		r.other = append(r.other, x.name)
	}
	return nil
}

// otherPlace is the place of a folder that a person made. A name can be longer
// than what is kept of it.
func otherPlace(name string) string {
	if len(name) >= 180 {
		h := fnv.New64a()
		io.WriteString(h, name)
		name = strings.ToValidUTF8(name[:150], "") + fmt.Sprintf("~%x", h.Sum64())
	}
	return atOther + name
}
func (r *boxRound) name(place string) string {
	if strings.HasPrefix(place, atOther) {
		if i := slices.IndexFunc(r.other, func(v string) bool { return otherPlace(v) == place }); i >= 0 {
			return r.other[i]
		}
		return ""
	}
	return r.names[place]
}

// still tells whether an email is also where it was before.
func (r *boxRound) still(x mailCopy) (bool, error) {
	key := x.epoch + " " + x.place
	list, ok := r.there[key]
	if !ok {
		name := r.name(x.place)
		if name == "" {
			return false, nil
		}
		f, e := r.c.enter(name, false)
		if refusal := (&imapRefusal{}); errors.As(e, &refusal) {
			return true, nil // Nobody can say, so nothing changes yet.
		}
		if e != nil {
			return false, e
		}
		if f.epoch == x.epoch {
			if list, e = r.c.numbers("UID SEARCH UNDELETED"); e != nil {
				return false, e
			}
		}
		r.there[key] = list
	}
	_, found := slices.BinarySearch(list, x.number)
	return found, nil
}

// news reads what is new in a folder. It says whether that was all.
func (r *boxRound) news(role, place string) (string, bool, error) {
	name := r.names[role]
	f, e := r.c.enter(name, false)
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
	if before != f.epoch {
		if last, e = r.c.begins(ids, f.next); e != nil {
			return place, false, e
		}
	}
	at := func(n int) mailSpot { return mailSpot{role, f.epoch, n} }
	upTo := func(n int) string { return f.epoch + ":" + strconv.Itoa(n) }
	// An email that the server cannot hand over holds the place, while the later
	// ones come in. Those that failed before go last, so they never keep the
	// others waiting.
	w, folder := &r.a.boxWork, r.b.Address+" "+name+" "+f.epoch
	badKey := func(n int) string { return r.b.Address + " " + name + " " + upTo(n) }
	var todo, again, failed []int
	for _, id := range ids {
		switch {
		case w.isHandled(folder, id):
		case w.fails(badKey(id)) > 0:
			again = append(again, id)
		default:
			todo = append(todo, id)
		}
	}
	// Whoever failed least goes first, so each gets its turn.
	slices.SortStableFunc(again, func(x, y int) int { return w.fails(badKey(x)) - w.fails(badKey(y)) })
	// reached is up to where everything is done.
	reached := func() string {
		at := last
		for _, id := range ids {
			if !w.isHandled(folder, id) {
				break
			}
			at = id
		}
		w.isPast(folder, at)
		return upTo(at)
	}
	loaded, all := 0, true
	for i, id := range slices.Concat(todo, again) {
		if i == mostLookedAt || loaded == mostFetched || r.broke > 4 || i >= len(todo) && r.broke > 2 || len(failed) == mostRefused {
			// When only those are left that failed before, the rest goes on.
			all = i >= len(todo)
			break
		}
		came, e := r.bring(name, at(id))
		if hollow := (&notHanded{}); errors.As(e, &hollow) {
			failed = append(failed, id)
			w.failed(badKey(id))
			if refusal := (&imapRefusal{}); !hollow.ours && !errors.As(hollow.why, &refusal) {
				r.broke++
			}
			if e := r.resumes(hollow, name, f.epoch); e != nil {
				return reached(), false, e
			}
			continue
		}
		if e != nil {
			return reached(), false, e
		}
		if came {
			loaded++
		}
		w.isDone(folder, id)
		w.fine(badKey(id))
		w.fine(badKey(id) + " alone")
	}
	// When others came in meanwhile, it is not the server that is in trouble.
	// After a few tries such an email is kept apart, so the place moves on.
	for _, id := range failed {
		if loaded > 0 {
			w.failed(badKey(id) + " alone")
		}
		if w.fails(badKey(id)+" alone") == 0 || w.fails(badKey(id)) < mostFails || len(r.skipped) >= mostNotHanded || r.room < 200 {
			continue
		}
		log.Printf("An email in %s cannot be read and is left out for now: %s", r.b.Address, upTo(id))
		r.skipped = append(r.skipped, at(id))
		w.fine(badKey(id))
		w.fine(badKey(id) + " alone")
		w.isDone(folder, id)
	}
	place = reached()
	for _, id := range ids {
		if !w.isHandled(folder, id) && id > parseID(strings.TrimPrefix(place, f.epoch+":")) && w.fails(badKey(id)) > 0 {
			r.missing++
		}
	}
	if !all {
		return place, false, nil
	}
	// What was left out gets another chance.
	for _, x := range slices.Clone(r.skipped) {
		key := r.b.Address + " " + name + " skipped " + upTo(x.number)
		if wait, _ := r.a.waits(key); x.place != role || wait {
			continue
		}
		gone := func() {
			r.skipped = slices.DeleteFunc(r.skipped, func(y mailSpot) bool { return y == x })
			r.a.worked(key)
		}
		if x.epoch != f.epoch {
			gone()
			continue
		}
		_, e := r.bring(name, x)
		if hollow := (&notHanded{}); errors.As(e, &hollow) {
			for range 4 { // It waits at once, and longer each time.
				r.a.putOff(key, hollow.why)
			}
			if e := r.resumes(hollow, name, f.epoch); e != nil {
				return place, false, e
			}
			continue
		}
		if e != nil {
			return place, false, e
		}
		gone()
	}
	if role == atSent {
		// One of ours under another name could be among those that never came in.
		// Nobody waits for that forever.
		r.sentRead = !slices.ContainsFunc(ids, func(id int) bool {
			return !w.isHandled(folder, id) && id > parseID(strings.TrimPrefix(place, f.epoch+":")) && w.fails(badKey(id)) < mostFails
		})
	}
	return place, true, nil
}

// notHanded says that the server did not give an email, or that it could not be
// saved here, which is ours.
type notHanded struct {
	why  error
	ours bool
}

func (e *notHanded) Error() string { return e.why.Error() }

// resumes goes on in a folder after the server did not give an email.
func (r *boxRound) resumes(fault *notHanded, name, epoch string) error {
	why := fault.why
	if refusal := (&imapRefusal{}); fault.ours || errors.As(why, &refusal) {
		if r.trouble == nil {
			r.trouble = why
		}
		return nil
	}
	if e := r.goesOn(why); e != nil {
		return e
	}
	if f, e := r.c.enter(name, false); e != nil {
		return e
	} else if f.epoch != epoch {
		return &imapRefusal{"the folder " + name + " has new numbers"}
	}
	return nil
}

// bring takes in one new email, unless it is here already. It tells whether the
// server handed it over.
func (r *boxRound) bring(name string, at mailSpot) (bool, error) {
	// One large email on a slow line does not use up the whole round.
	defer r.c.waitFor(0)()
	x, e := r.c.look(at.number)
	if e != nil {
		return false, &notHanded{why: e}
	}
	if x == nil {
		return false, r.c.absent(at.number)
	}
	if x.deleted {
		return false, nil
	}
	known, was := false, (*mailCopy)(nil)
	if e := r.change(func(p *post, s *State) (e error) {
		known, was, e = p.placed(s, r.box, x, at, nil)
		return e
	}); e != nil {
		return false, e
	}
	if was != nil {
		still, e := r.still(*was)
		if e != nil {
			return false, e
		}
		if !still {
			if e := r.shift(*was, at); e != nil {
				return false, e
			}
		}
		if r.c.open != name {
			if g, e := r.c.enter(name, false); e != nil {
				return false, e
			} else if g.epoch != at.epoch {
				return false, &imapRefusal{"the folder " + name + " has new numbers"}
			}
		}
	}
	if known || x.size > maxIncoming {
		return false, nil
	}
	done := r.c.waitFor(x.size)
	raw, read, there, e := r.c.contents(at.number)
	done()
	if e == nil && there && len(raw) == 0 {
		e = errHollow
	}
	if e != nil {
		return false, &notHanded{why: e}
	}
	if !there {
		return false, r.c.absent(at.number)
	}
	// The email and its place are saved together.
	x.read = read
	if e := r.take(fetched{raw: raw, sent: at.place == atSent, read: read, place: name + " " + at.epoch + ":" + strconv.Itoa(at.number), then: func(p *post, s *State, y Row) error {
		_, _, e := p.placed(s, r.box, x, at, y)
		return e
	}}); errors.Is(e, errAway) {
		return false, e
	} else if e != nil {
		return false, &notHanded{why: e, ours: true}
	}
	return true, nil
}

// absent says that an email is really gone, and not only left out of an answer.
func (c *imapLink) absent(id int) error {
	list, e := c.numbers(fmt.Sprintf("UID SEARCH UNDELETED UID %d", id))
	if e == nil && slices.Contains(list, id) {
		e = errHollow
	}
	if e != nil {
		return &notHanded{why: e}
	}
	return nil
}

// begins is the number before the first email that is looked at, when a folder
// is read for the first time. Older ones stay where they are.
func (c *imapLink) begins(ids []int, next string) (int, error) {
	if len(ids) > 0 {
		return ids[0] - 1, nil
	}
	if n := parseID(next); n > 0 {
		return n - 1, nil
	}
	list, e := c.numbers("UID SEARCH UID *")
	if e != nil || len(list) == 0 {
		return 0, e
	}
	return list[len(list)-1], nil
}

// shift notes that an email went to another place, unless it moved again.
func (r *boxRound) shift(x mailCopy, to mailSpot) error {
	return r.change(func(p *post, s *State) error {
		c := p.copies()
		y := s.find(c.r.Route, x.id)
		if y == nil || copied(c, y).mailSpot != x.mailSpot {
			return nil
		}
		if z := s.find(p.m.r.Route, num(y[c.email])); z != nil {
			p.moved(s, y, z, to, "")
			r.moved, r.mine = true, nil
			// Whether it is read has to be looked at in the new folder.
			w := &r.a.boxWork
			w.mu.Lock()
			delete(w.steady, r.b.Address+" "+strings.TrimPrefix(to.place, wasAt))
			w.mu.Unlock()
		}
		return nil
	})
}

// drops stops keeping an email the same. Here it stays as it is.
func (r *boxRound) drops(x mailCopy) error {
	return r.change(func(p *post, s *State) error {
		c := p.copies()
		if y := s.find(c.r.Route, x.id); y != nil && copied(c, y).mailSpot == x.mailSpot {
			s.remove(c.r.Route, x.id)
		}
		return nil
	})
}

// compares finds what changed there in emails that are known here.
func (r *boxRound) compares() error {
	for _, role := range []string{atInbox, atSent, atArchive, atTrash, atJunk} {
		if r.names[role] != "" {
			if e := r.changes(role); e != nil {
				return e
			}
		}
	}
	// A person can have many folders, so they take turns.
	w := &r.a.boxWork
	w.mu.Lock()
	from := w.turn[r.box]
	if w.turn == nil {
		w.turn = map[int]int{}
	}
	w.turn[r.box] = from + mostTurns
	w.mu.Unlock()
	for i := range min(len(r.other), mostTurns) {
		if e := r.changes(otherPlace(r.other[(from+i)%len(r.other)])); e != nil {
			return e
		}
	}
	// What was in a folder that has another name now is somewhere else.
	h := fnv.New64a()
	io.WriteString(h, strings.Join(r.other, "\n"))
	key, state := r.b.Address+" folders", fmt.Sprintf("%x", h.Sum64())
	w.mu.Lock()
	same := w.steady[key] == state
	w.mu.Unlock()
	for _, name := range r.other {
		w.fine(r.b.Address + " without " + otherPlace(name))
	}
	if same || r.more {
		return nil
	}
	mine, e := r.inOwn()
	if e != nil {
		return e
	}
	all := true
	for _, place := range slices.Sorted(maps.Keys(mine)) {
		count := r.b.Address + " without " + place
		if r.name(place) != "" {
			continue
		}
		list := slices.DeleteFunc(slices.Clone(mine[place]), func(x mailCopy) bool { return strings.HasPrefix(x.place, wasAt) })
		if len(list) == 0 {
			continue
		}
		// A list can leave out a folder that is still there.
		name := strings.TrimPrefix(place, atOther)
		if _, e := r.c.enter(name, false); e == nil && otherPlace(name) == place {
			r.other = append(r.other, name)
			w.fine(count)
			if e := r.changes(place); e != nil {
				return e
			}
			all = false
			continue
		} else if refusal := (&imapRefusal{}); e != nil && !errors.As(e, &refusal) {
			return e
		}
		if w.failed(count) > mostFails {
			done, e := r.seeks(list, "")
			if e != nil {
				return e
			}
			if all = all && done; done {
				w.fine(count)
			}
			continue
		}
		// Until that is sure, only what is found elsewhere moves here.
		all = false
		for _, x := range list[:min(len(list), mostSought)] {
			if e := r.called(&x); e != nil {
				return e
			}
			to, _, e := r.find(x)
			if e != nil {
				return e
			}
			if to != nil {
				if e := r.shift(x, *to); e != nil {
					return e
				}
			}
		}
	}
	if all {
		w.remember(key, state)
	}
	return nil
}

// changes finds what somebody read, moved or deleted in a folder.
func (r *boxRound) changes(place string) error {
	f, e := r.c.enter(r.name(place), false)
	if refusal := (&imapRefusal{}); errors.As(e, &refusal) {
		if !strings.HasPrefix(place, atOther) && r.trouble == nil {
			r.trouble = e
		}
		return nil
	}
	if e != nil {
		return e
	}
	key, state, w := r.b.Address+" "+place, f.state(), &r.a.boxWork
	w.mu.Lock()
	same := w.steady[key] == state && state != ""
	w.mu.Unlock()
	if same {
		return nil
	}
	var list []mailCopy
	sealed := false
	if strings.HasPrefix(place, atOther) {
		if sealed, e = r.sealed(); e != nil {
			return e
		}
	}
	if sealed {
		var mine map[string][]mailCopy
		mine, e = r.inOwn()
		list = mine[place]
	} else {
		list, e = r.a.copiesIn(r.box, place)
	}
	if e != nil {
		return e
	}
	if len(list) == 0 {
		w.remember(key, state)
		return nil
	}
	// First what is unread, then what is there. An email that leaves in between
	// is gone, and not read.
	unread, e := r.c.numbers("UID SEARCH UNSEEN")
	if e != nil {
		return e
	}
	there, e := r.c.numbers("UID SEARCH UNDELETED")
	if e != nil {
		return e
	}
	has := func(list []int, n int) bool { _, ok := slices.BinarySearch(list, n); return ok }
	var lost, told []mailCopy
	for _, x := range list {
		back := strings.HasPrefix(x.place, wasAt)
		in := x.epoch == f.epoch && has(there, x.number)
		switch read := !has(unread, x.number); {
		case !in && !back:
			lost = append(lost, x)
		case in && (back || read != x.read):
			x.read = read
			told = append(told, x)
		}
	}
	for part := range slices.Chunk(told, 200) {
		if e := r.change(func(p *post, s *State) error {
			c := p.copies()
			for _, t := range part {
				x := s.find(c.r.Route, t.id)
				if x == nil || copied(c, x).mailSpot != t.mailSpot {
					continue
				}
				y := s.find(p.m.r.Route, num(x[c.email]))
				if y == nil {
					continue
				}
				if strings.HasPrefix(t.place, wasAt) {
					p.moved(s, x, y, mailSpot{place, t.epoch, t.number}, "")
				}
				if x = s.find(c.r.Route, t.id); x[c.read] == t.read {
					continue
				}
				z := s.edit(c.r.Route, t.id)
				z[c.read], z["version"] = t.read, float64(num(z["version"])+1)
				c.keep(z, c.want, lessWish(argString(z, c.want), unsureRead))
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
	r.moved = false
	all, e := r.seeks(lost, f.epoch)
	if e == nil && all && !r.moved {
		w.remember(key, state)
	}
	return e
}

// seeks looks for emails that are no longer where they were, and tells whether
// it is done. Without the numbering of their folder, that folder is gone.
func (r *boxRound) seeks(lost []mailCopy, epoch string) (bool, error) {
	left, n := false, 0
	for _, x := range lost {
		key := fmt.Sprintf("%s seeks %d %d", r.b.Address, x.id, x.number)
		if wait, _ := r.a.waits(key); wait {
			left = true
			continue
		}
		if n == mostSought {
			left = true // The next round goes on.
			break
		}
		n++
		sure, e := r.sought(x, epoch != "" && x.epoch != epoch)
		if e != nil {
			return false, e
		}
		if sure || r.a.putOff(key, nil) > mostTries {
			if !sure {
				if e := r.shift(x, mailSpot{wasAt + x.place, x.epoch, x.number}); e != nil {
					return false, e
				}
			}
			r.a.worked(key)
			continue
		}
		left = true
	}
	return !left, nil
}

// called adds the name of an email.
func (r *boxRound) called(x *mailCopy) error {
	return r.a.looks(func(p *post) {
		if y := p.full.state.find(p.copies().r.Route, x.id); y != nil {
			x.name, _ = p.named(num(y[p.copies().email]))
		}
	})
}

// sought looks for an email that is no longer where it was. It says no when it
// could not look everywhere. Another server, or a folder that was made again,
// says nothing about emails it does not have.
func (r *boxRound) sought(x mailCopy, renewed bool) (bool, error) {
	if e := r.called(&x); e != nil {
		return false, e
	}
	to, sure, e := r.find(x)
	switch {
	case e != nil || to == nil && !sure:
		return false, e
	case to != nil:
		return true, r.shift(x, *to)
	case renewed:
		return true, r.drops(x)
	}
	return true, r.shift(x, mailSpot{wasAt + x.place, x.epoch, x.number})
}

// find looks for an email in every folder. Without one, it says whether it could
// look everywhere.
func (r *boxRound) find(x mailCopy) (*mailSpot, bool, error) {
	if x.name == "" {
		return nil, true, nil
	}
	sure := !r.more
	places := []string{x.place, atInbox, atArchive, atTrash, atJunk, atSent}
	for _, v := range r.other {
		places = append(places, otherPlace(v))
	}
	seen := map[string]bool{}
	for _, place := range places {
		name := r.name(place)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		f, e := r.c.enter(name, false)
		if refusal := (&imapRefusal{}); errors.As(e, &refusal) {
			sure = false
			continue
		}
		if e != nil {
			return nil, false, e
		}
		l, all, e := r.c.named(x)
		if e != nil {
			return nil, false, e
		}
		if l != nil {
			return &mailSpot{place, f.epoch, l.id}, true, nil
		}
		sure = sure && all
	}
	return nil, sure, nil
}

// wishes does elsewhere what people did here. A change that does not work waits,
// and the others go on.
func (r *boxRound) wishes() error {
	// What waits for a folder that is not there keeps nothing else waiting.
	var without []string
	for _, v := range placeWishes {
		if r.names[v] == "" {
			without = append(without, v)
		}
	}
	list, e := r.a.copiesIn(r.box, "", without...)
	if e != nil {
		return e
	}
	keyOf := func(x mailCopy) string { return fmt.Sprintf("%s wish %d %s", r.b.Address, x.id, x.want) }
	// What never failed goes first.
	fails := map[int]int{}
	r.a.boxWork.mu.Lock()
	for _, x := range list {
		fails[x.id] = r.a.boxWork.paused[keyOf(x)].times
	}
	r.a.boxWork.mu.Unlock()
	slices.SortStableFunc(list, func(x, y mailCopy) int { return fails[x.id] - fails[y.id] })
	n, broke := 0, 0
	for _, x := range list {
		key := keyOf(x)
		if wait, why := r.a.waits(key); wait {
			if r.trouble == nil {
				r.trouble = why // People see it until it works.
			}
			continue
		}
		if !r.can(x) {
			continue // It waits for a folder, and keeps nothing else waiting.
		}
		if n++; n > mostWishes {
			break
		}
		e := r.grant(x)
		if e == nil {
			r.a.worked(key)
			continue
		}
		if errors.Is(e, errAway) {
			return e
		}
		times := r.a.putOff(key, e)
		if refusal := (&imapRefusal{}); !errors.As(e, &refusal) {
			r.a.putOff(key, e) // It costs the others a connection, so it waits sooner.
			if e := r.goesOn(e); e != nil {
				return e
			}
			if broke++; broke == 3 {
				break // The rest of the round still has work to do.
			}
			continue
		}
		if times > 3 && r.trouble == nil {
			r.trouble = e
		}
	}
	return nil
}

// can tells whether there is a folder for something that is wished.
func (r *boxRound) can(x mailCopy) bool {
	if x.place == "" {
		return r.names[atSent] != ""
	}
	return slices.ContainsFunc(strings.Fields(x.want), func(v string) bool { return !slices.Contains(placeWishes, v) || r.names[v] != "" })
}

// granted notes what became of a wish. When somebody changed their mind in the
// meantime, what they want now is compared with what is there now.
func (r *boxRound) granted(was, now mailCopy, words string) error {
	return r.change(func(p *post, s *State) error {
		c := p.copies()
		x := s.find(c.r.Route, was.id)
		if x == nil {
			return nil
		}
		is, place := copied(c, x), c.place(x)
		done, unsure := strings.Fields(words), is.unsure
		if words == was.want || readWish(words) != "" {
			unsure = lessWish(unsure, unsureRead)
		}
		if words == was.want || placeWish(words) != "" {
			unsure = lessWish(unsure, unsurePlaces...)
		}
		next := lessWish(is.want, done...)
		if is.want != was.want {
			var list []string
			if strings.HasPrefix(place, atOther) && place != now.place {
				place = atArchive
			}
			if slices.Contains(placeWishes, place) && (place != now.place || askedPlace(unsure) != "") {
				list = append(list, place)
			}
			read := is.read
			if v := readWish(is.want); v != "" {
				read = v == wishRead
			}
			if read != now.read || hasWish(unsure, unsureRead) {
				list = append(list, map[bool]string{true: wishRead, false: wishUnread}[read])
			}
			next = strings.Join(list, " ")
		}
		next = tidyWish(strings.TrimSpace(next + " " + unsure))
		if strings.HasPrefix(now.place, wasAt) {
			next = ""
		}
		z := s.edit(c.r.Route, was.id)
		c.put(z, now.place)
		c.keep(z, c.epoch, now.epoch)
		c.keep(z, c.mark, now.mark)
		c.keep(z, c.want, next)
		if y := s.find(p.m.r.Route, num(x[c.email])); y != nil && was.place != "" && was.place != now.place && placeWish(was.want) == "" && placeWish(is.want) == "" {
			// It was found somewhere else, and nobody here wants it anywhere.
			p.settles(s, y, was.place, now.place)
		}
		z[c.number], z[c.read], z["version"] = float64(now.number), now.read, float64(num(z["version"])+1)
		return nil
	})
}

// clears takes away a copy that was left in a folder, when the server cannot
// move emails and nobody heard whether the copy was made. By now people want
// the email somewhere else, and it is still where it was.
func (r *boxRound) clears(x mailCopy, last, next, name string) error {
	folder := r.names[last]
	if r.c.can["MOVE"] || last == "" || last == next || folder == "" || folder == name || last == atArchive && !r.own {
		return nil // In an archive with everything it is the same email.
	}
	f, e := r.c.enter(folder, false)
	if e != nil {
		return e
	}
	l, _, e := r.c.named(x)
	if e != nil {
		return e
	}
	// The email is looked at after the copy. While it is still in its place, the
	// copy cannot be the email itself that a phone moved there just now.
	back := func() error {
		f, e := r.c.enter(name, true)
		if e == nil && f.epoch != x.epoch {
			e = &imapRefusal{"the folder " + name + " has new numbers"}
		}
		return e
	}
	if e := back(); e != nil || l == nil {
		return e
	}
	first, e := r.c.look(x.number)
	if e != nil || !x.is(first) || first.size != l.size {
		return e
	}
	if g, e := r.c.enter(folder, true); e != nil {
		return e
	} else if g.epoch == f.epoch {
		if e := r.c.remove(l.id); e != nil {
			return e
		}
	}
	return back()
}

// remove takes an email out of the open folder.
func (c *imapLink) remove(id int) error {
	if _, e := c.alter(fmt.Sprintf(`UID STORE %d +FLAGS.SILENT (\Deleted)`, id)); e != nil {
		return e
	}
	if c.can["UIDPLUS"] {
		// Without it, all emails that anybody marked would go.
		if _, e := c.alter(fmt.Sprintf("UID EXPUNGE %d", id)); e != nil {
			return e
		}
	}
	return nil
}

// begins writes down that the other side is asked for something, before it is.
// It says no when somebody wants something else by now.
func (r *boxRound) begins(x mailCopy, unsure string) (same bool, e error) {
	e = r.change(func(p *post, s *State) error {
		c := p.copies()
		y := s.find(c.r.Route, x.id)
		if y == nil || copied(c, y).want != x.want {
			return nil
		}
		same = true
		want := argString(y, c.want)
		if !strings.Contains(unsure, unsureRead) && hasWish(want, unsureRead) {
			unsure += " " + unsureRead
		}
		next := x.want + " " + unsure
		if next == want {
			return nil
		}
		z := s.edit(c.r.Route, x.id)
		z[c.want], z["version"] = next, float64(num(z["version"])+1)
		return nil
	})
	return same, e
}

// grant does what is wished for one email.
func (r *boxRound) grant(x mailCopy) error {
	if x.place == "" {
		return r.leave(x)
	}
	if x.name == "" {
		return r.granted(x, x, x.want)
	}
	now, name, found, renewed := x, r.name(x.place), false, true
	if name != "" {
		f, e := r.c.enter(name, true)
		if refusal := (&imapRefusal{}); errors.As(e, &refusal) {
			name = ""
		} else if e != nil {
			return e
		} else if f.epoch == x.epoch {
			renewed = false
			l, e := r.c.look(x.number)
			if e != nil {
				return e
			}
			found = x.is(l)
		}
	}
	if !found {
		// Somebody moved it there in the meantime. What is wished here counts.
		to, sure, e := r.find(x)
		if e != nil {
			return e
		}
		if to == nil {
			if !sure {
				return &imapRefusal{"not every folder can be read"}
			}
			if renewed && name != "" {
				return r.drops(x)
			}
			now.place = wasAt + x.place
			return r.granted(x, now, x.want)
		}
		now.mailSpot, name = *to, r.name(to.place)
		if f, e := r.c.enter(name, true); e != nil {
			return e
		} else if f.epoch != to.epoch {
			return nil // The next round looks again.
		}
	}
	unsure := ""
	if readWish(x.want) != "" {
		unsure = unsureRead
	}
	if word := placeWish(x.want); r.names[word] != "" {
		// Also when it only has to stay where it is.
		if e := r.clears(now, askedPlace(x.unsure), word, name); e != nil {
			return e
		}
		if r.names[word] != name {
			unsure = strings.TrimSpace(unsure + " " + unsurePlace + word)
		}
	}
	if unsure != "" {
		if same, e := r.begins(x, unsure); e != nil || !same {
			return e // The next round does what they want now.
		}
	}
	var did []string
	for _, word := range strings.Fields(x.want) {
		if word == wishRead || word == wishUnread {
			sign := map[string]string{wishRead: "+", wishUnread: "-"}[word]
			if _, e := r.c.alter(fmt.Sprintf(`UID STORE %d %sFLAGS.SILENT (\Seen)`, now.number, sign)); e != nil {
				return e
			}
			now.read = word == wishRead
			did = append(did, word)
		}
	}
	for _, word := range strings.Fields(x.want) {
		target := r.names[word]
		if !slices.Contains(placeWishes, word) || target == "" {
			continue // Without a folder for it, the wish waits for one.
		}
		if target != name {
			to, e := r.c.move(name, target, now)
			if e != nil {
				if len(did) > 0 && !errors.Is(e, errAway) {
					// What did work is not forgotten.
					if e := r.granted(x, now, strings.Join(did, " ")); e != nil {
						return e
					}
				}
				return e
			}
			now.mailSpot = mailSpot{word, to.epoch, to.number}
		}
		did = append(did, word)
	}
	if len(did) == 0 && now.mailSpot == x.mailSpot {
		return nil
	}
	return r.granted(x, now, strings.Join(did, " "))
}

// leave keeps an email that left from here in the folder with what was sent. A
// provider that does so by itself has it there already.
func (r *boxRound) leave(x mailCopy) error {
	at, e := time.Parse(time.RFC3339Nano, x.at)
	name := r.names[atSent]
	if e != nil || x.name == "" {
		return r.granted(x, x, x.want)
	}
	if r.a.now().Sub(at) < saveAfter || !r.sentRead {
		return nil
	}
	now := x
	there := func() (bool, error) {
		f, e := r.c.enter(name, false)
		if e != nil {
			return false, e
		}
		l, _, e := r.c.named(x)
		if e != nil || l == nil {
			return false, e
		}
		now.mailSpot, now.mark, now.read = mailSpot{atSent, f.epoch, l.id}, l.mark, true
		return true, nil
	}
	if ok, e := there(); e != nil {
		return e
	} else if ok {
		return r.granted(x, now, atSent)
	}
	var raw []byte
	if e := r.change(func(p *post, s *State) error {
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
	if ok, e := there(); e != nil {
		return e
	} else if !ok {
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
	list, e := c.ask(`LIST "" "*"`, mostOfSearch)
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
	c.open = ""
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
	c.open = name
	return imapState{c.host + found["epoch"], found["exists"], found["next"], found["change"]}, nil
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
	id               int
	name, mark, from string
	own              string // the name we gave it, when the provider gave it another
	read, deleted    bool
	size             int
}

// look asks for what tells one email from another. The mark holds how the email
// came to the server as well, which another email under the same name cannot
// have.
func (c *imapLink) look(id int) (*looked, error) {
	line, raw, e := c.message(id, "FLAGS RFC822.SIZE BODY.PEEK[HEADER.FIELDS (MESSAGE-ID DATE FROM TO SUBJECT RECEIVED X-OWN-MESSAGE-ID)]")
	if e != nil || line == "" {
		return nil, e
	}
	out := &looked{id: id, size: parseID(imapWord(line, "RFC822.SIZE"))}
	flags := strings.ToLower(line)
	out.read, out.deleted = strings.Contains(flags, `\seen`), strings.Contains(flags, `\deleted`)
	m, e := mail.ReadMessage(io.MultiReader(bytes.NewReader(raw), strings.NewReader("\r\n\r\n")))
	if e != nil {
		return out, nil
	}
	if x := messageName.FindStringSubmatch(m.Header.Get("Message-Id")); x != nil {
		out.name = safeName(x[1])
	}
	sum := sha256.New()
	for _, name := range []string{"Message-Id", "Date", "From", "To", "Subject", "Received"} {
		for _, v := range m.Header[name] {
			fmt.Fprintf(sum, "%s: %s\n", name, strings.Join(strings.Fields(v), " "))
		}
	}
	out.mark = hex.EncodeToString(sum.Sum(nil))[:16]
	if x := messageName.FindStringSubmatch(m.Header.Get(ownNameHeader)); x != nil {
		out.own = safeName(x[1])
	}
	parser := mail.AddressParser{WordDecoder: &headerWords}
	if list, e := parser.ParseList(cmp.Or(m.Header.Get("From"), m.Header.Get("Sender"))); e == nil && len(list) > 0 {
		out.from = list[0].Address
	}
	return out, nil
}

// named finds an email in the open folder. When too many carry the name, it
// says that it is not sure.
func (c *imapLink) named(x mailCopy) (found *looked, sure bool, e error) {
	ids, e := c.numbers("UID SEARCH UNDELETED HEADER Message-ID " + imapText("<"+x.name+">"))
	if e != nil {
		return nil, false, e
	}
	for i, id := range slices.Backward(ids) {
		if len(ids)-i > mostAlike {
			return nil, false, nil
		}
		if l, e := c.look(id); e != nil {
			return nil, false, e
		} else if x.is(l) {
			return l, true, nil
		}
	}
	return nil, true, nil
}

// move takes an email of the open folder to another one. A server that cannot
// move makes a copy and marks the first one as deleted. When the connection
// ends in between, the copy is found the next time, so there is never a third.
func (c *imapLink) move(from, to string, x mailCopy) (mailSpot, error) {
	arrived := func() (mailSpot, error) {
		f, e := c.enter(to, false)
		if e != nil {
			return mailSpot{}, e
		}
		l, _, e := c.named(x)
		if e == nil && l == nil {
			e = &imapRefusal{"the email did not arrive in " + to}
		}
		if e != nil {
			return mailSpot{}, e
		}
		return mailSpot{"", f.epoch, l.id}, nil
	}
	if c.can["MOVE"] {
		if _, e := c.alter(fmt.Sprintf("UID MOVE %d %s", x.number, imapText(to))); e != nil {
			return mailSpot{}, e
		}
		return arrived()
	}
	if _, e := c.enter(to, false); e != nil {
		return mailSpot{}, e
	}
	there, _, e := c.named(x)
	if e != nil {
		return mailSpot{}, e
	}
	// A copy that we made before counts, also when the server wrote more in it.
	key := fmt.Sprintf("%s %d %s", x.epoch, x.number, to)
	if n := c.made.copyAt(key); n > 0 {
		if l, e := c.look(n); e != nil {
			return mailSpot{}, e
		} else if x.is(l) {
			there = l
		} else {
			c.made.copiedTo(key, 0)
		}
	}
	if f, e := c.enter(from, true); e != nil {
		return mailSpot{}, e
	} else if f.epoch != x.epoch {
		return mailSpot{}, &imapRefusal{"the folder " + from + " has new numbers"}
	}
	if l, e := c.look(x.number); e != nil {
		return mailSpot{}, e
	} else if !x.is(l) {
		return mailSpot{}, &imapRefusal{"the email moved in the meantime"}
	} else if there != nil && there.size != l.size && there.id != c.made.copyAt(key) {
		there = nil // It only looks the same, and a second one is better than none.
	} else if there != nil && there.read != l.read {
		// Somebody read it, or no longer, after the copy was made.
		if _, e := c.enter(to, true); e != nil {
			return mailSpot{}, e
		}
		if _, e := c.alter(fmt.Sprintf(`UID STORE %d %sFLAGS.SILENT (\Seen)`, there.id, map[bool]string{true: "+", false: "-"}[l.read])); e != nil {
			return mailSpot{}, e
		}
		if f, e := c.enter(from, true); e != nil {
			return mailSpot{}, e
		} else if f.epoch != x.epoch {
			return mailSpot{}, &imapRefusal{"the folder " + from + " has new numbers"}
		}
	}
	if there == nil {
		if _, e := c.alter(fmt.Sprintf("UID COPY %d %s", x.number, imapText(to))); e != nil {
			return mailSpot{}, e
		}
		// Nothing goes away before the copy is there.
		at, e := arrived()
		if e != nil {
			return mailSpot{}, e
		}
		c.made.copiedTo(key, at.number)
		if f, e := c.enter(from, true); e != nil {
			return mailSpot{}, e
		} else if f.epoch != x.epoch {
			return mailSpot{}, &imapRefusal{"the folder " + from + " has new numbers"}
		}
	}
	if e := c.remove(x.number); e != nil {
		return mailSpot{}, e
	}
	c.made.copiedTo(key, 0)
	return arrived()
}

// alter changes something there, as long as no other server works on it.
func (c *imapLink) alter(command string) ([]*imapAnswer, error) {
	if e := c.allowed(); e != nil {
		return nil, e
	}
	return c.do(command)
}

// allowed asks whether this server still has the mailbox. Whoever stood still
// after the answer writes nothing any more, because it is old by then.
func (c *imapLink) allowed() error {
	if c.may == nil {
		return nil
	}
	asked := time.Now()
	c.conn.SetWriteDeadline(asked.Add(lineTime))
	if e := c.may(); e != nil {
		return e
	}
	// The deadline alone can come late when the whole server stood still.
	if time.Since(asked) >= lineTime {
		return errAway
	}
	return nil
}

var lineTime = 10 * time.Second

// append adds an email to a folder.
func (c *imapLink) append(name string, raw []byte, at time.Time) error {
	if e := c.allowed(); e != nil {
		return e
	}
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
			// Without its text, nothing is added.
			if e := c.allowed(); e != nil {
				c.conn.Close()
				return e
			}
			c.conn.SetWriteDeadline(c.until)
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

// boxLocks holds the locks of all mailboxes this server works on, over one
// connection to the database.
type boxLocks struct {
	mu   sync.Mutex
	conn *sql.Conn
	keys map[int64]bool
}

// boxLock says that only this server works on a mailbox.
type boxLock struct {
	l    *boxLocks
	conn *sql.Conn
	key  int64
}

// errAway ends a round when another server may have taken over.
var errAway = errors.New("")

const lockTime = 5 * time.Second // a database that says nothing holds nobody up

// toss gives up the connection, and with it all locks.
func (l *boxLocks) toss() {
	if l.conn != nil {
		l.conn.Raw(func(any) error { return driver.ErrBadConn })
		l.conn.Close()
	}
	l.conn, l.keys = nil, nil
}

// alive tells whether the connection still answers.
func (l *boxLocks) alive() bool {
	if l.conn == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), lockTime)
	defer cancel()
	if _, e := l.conn.ExecContext(ctx, "SELECT 1"); e != nil {
		l.toss()
		return false
	}
	return true
}

// close lets another server take over at once.
func (l *boxLocks) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.toss()
}

// onlyOne lets only one server work on a mailbox. It keeps the mailbox until it
// stops or cannot reach it, because what the rounds remember is only right when
// nobody else worked on it. It gives nothing when another server has it.
func (a *Engine) onlyOne(b BoxServer) *boxLock {
	if a.db == nil {
		return &boxLock{}
	}
	h := fnv.New64a()
	io.WriteString(h, a.db.schema+" mailbox "+strings.ToLower(b.Address))
	key, l := int64(h.Sum64()), &a.boxLocks
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.alive() && l.keys[key] {
		return &boxLock{l, l.conn, key}
	}
	// A question that is broken off takes the connection along, and with it the
	// locks of the other mailboxes, so the end of a round does not do that.
	ctx, cancel := context.WithTimeout(context.Background(), lockTime)
	defer cancel()
	if l.conn == nil {
		conn, e := a.db.Conn(ctx)
		if e != nil {
			return nil
		}
		l.conn, l.keys = conn, map[int64]bool{}
	}
	mine := false
	if e := l.conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", key).Scan(&mine); e != nil {
		l.toss()
		return nil
	}
	if !mine {
		l.rest()
		return nil
	}
	l.keys[key] = true
	a.boxWork.forget(b.Address)
	return &boxLock{l, l.conn, key}
}

// rest gives up the connection when nobody needs it.
func (l *boxLocks) rest() {
	if len(l.keys) == 0 {
		l.toss()
	}
}

// held makes sure that the lock is still there. It goes with its connection.
func (k *boxLock) held() error {
	if k.l == nil {
		return nil
	}
	k.l.mu.Lock()
	defer k.l.mu.Unlock()
	if k.l.conn != k.conn || !k.l.keys[k.key] || !k.l.alive() {
		return errAway
	}
	return nil
}

// free lets another server try, because this one cannot reach the mailbox.
func (k *boxLock) free() {
	if k.l == nil {
		return
	}
	k.l.mu.Lock()
	defer k.l.mu.Unlock()
	if k.l.conn != k.conn {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), lockTime)
	defer cancel()
	if _, e := k.conn.ExecContext(ctx, "SELECT pg_advisory_unlock($1)", k.key); e != nil {
		k.l.toss()
		return
	}
	delete(k.l.keys, k.key)
	k.l.rest()
}

// boxPause is a change or a search that did not work, and when to try again.
type boxPause struct {
	times int
	why   error
	until time.Time
}

// boxWork is what the rounds remember. After a restart they find out again.
type boxWork struct {
	mu     sync.Mutex
	bad    map[string]int          // emails that could not be read or saved
	steady map[string]string       // folders as they were when nothing differed
	paused map[string]boxPause     // what did not work
	done   map[string]map[int]bool // new emails that were handled, after one that waits
	copies map[string]int          // copies of emails that have to go elsewhere
	turn   map[int]int             // which folder of a person comes next
}

// forget leaves out what is no longer sure when another server worked on a
// mailbox. How often something failed still counts.
func (w *boxWork) forget(address string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	maps.DeleteFunc(w.steady, func(k, _ string) bool { return strings.HasPrefix(k, address+" ") })
	maps.DeleteFunc(w.done, func(k string, _ map[int]bool) bool { return strings.HasPrefix(k, address+" ") })
	maps.DeleteFunc(w.bad, func(k string, _ int) bool { return strings.HasPrefix(k, address+" without ") })
}

func (w *boxWork) isHandled(folder string, id int) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.done[folder][id]
}
func (w *boxWork) isDone(folder string, id int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.done == nil {
		w.done = map[string]map[int]bool{}
	}
	if w.done[folder] == nil {
		w.done[folder] = map[int]bool{}
	}
	w.done[folder][id] = true
}

// isPast forgets what is behind the place up to where everything was handled.
func (w *boxWork) isPast(folder string, at int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	maps.DeleteFunc(w.done[folder], func(id int, _ bool) bool { return id <= at })
	if len(w.done[folder]) == 0 {
		delete(w.done, folder)
	}
}

// copyAt is the number of a copy that was made before.
func (w *boxWork) copyAt(key string) int {
	if w == nil {
		return 0
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.copies[key]
}
func (w *boxWork) copiedTo(key string, n int) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.copies == nil {
		w.copies = map[string]int{}
	}
	if w.copies[key] = n; n == 0 {
		delete(w.copies, key)
	}
}

const mostFails = 4 // tries before one email keeps the later ones out no longer

func (w *boxWork) fails(key string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.bad[key]
}
func (w *boxWork) failed(key string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.bad == nil {
		w.bad = map[string]int{}
	}
	w.bad[key]++
	return w.bad[key]
}
func (w *boxWork) fine(key string) {
	w.mu.Lock()
	delete(w.bad, key)
	w.mu.Unlock()
}
func (w *boxWork) remember(key, state string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.steady == nil {
		w.steady = map[string]string{}
	}
	w.steady[key] = state
}

// waits tells whether something that did not work has to wait longer, and why.
func (a *Engine) waits(key string) (bool, error) {
	w := &a.boxWork
	w.mu.Lock()
	defer w.mu.Unlock()
	return a.now().Before(w.paused[key].until), w.paused[key].why
}

// putOff tries something again later: the next round at first, and at most an
// hour later in the end. It tells how often it failed.
func (a *Engine) putOff(key string, why error) int {
	w, now := &a.boxWork, a.now()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.paused == nil {
		w.paused = map[string]boxPause{}
	}
	maps.DeleteFunc(w.paused, func(_ string, v boxPause) bool { return now.Sub(v.until) > 24*time.Hour })
	x := w.paused[key]
	x.times++
	x.why = why
	x.until = now
	if x.times > 3 {
		x.until = now.Add(time.Minute << min(x.times-3, 6))
	}
	w.paused[key] = x
	return x.times
}
func (a *Engine) worked(key string) {
	a.boxWork.mu.Lock()
	delete(a.boxWork.paused, key)
	a.boxWork.mu.Unlock()
}
