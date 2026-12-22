package binnenkern

import (
	"cmp"
	_ "embed"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Discussions gives every record a conversation. Messages, what they mention
// and who follows are ordinary records, so they are stored, moved and backed
// up with the rest. Only this file reads and writes them for a role.
//
// The right to read a conversation is the right to read its record. A mention
// tells a person about a message. It never lets them open anything.
type Discussions struct {
	Messages MessageFields
	Mentions MentionFields
	Follows  FollowFields
	// Owners names the field with the person who is responsible for a record.
	// They hear about messages without being mentioned.
	Owners map[string]string `json:"Owners,omitempty"`
}

//go:embed talk.js
var talkJS string

type MessageFields struct {
	Resource, About, Text, Author, At, Edited, Removed string
}
type MentionFields struct {
	Resource, Message, Target string
}

// FollowFields keeps, for one person and one record, the last message they
// have seen, and whether they want to hear only when they are mentioned.
type FollowFields struct {
	Resource, Person, About, Seen, Muted string
}

const (
	messagePage   = 50
	maxMessage    = 4000
	maxBacklinks  = 20
	discussionTag = "discussions/"
)

func (d *Discussions) resources() []string {
	if d == nil {
		return nil
	}
	return []string{d.Messages.Resource, d.Mentions.Resource, d.Follows.Resource}
}

func (a *Engine) checkDiscussions() error {
	d := a.config.Discussions
	if d == nil {
		return nil
	}
	people := a.config.IdentityResource
	if people == "" || a.resource("discussions") != nil {
		return fmt.Errorf("discussions need people, and the name discussions for themselves")
	}
	type want struct {
		name, kind, ref string
		any, optional   bool
	}
	m, n, w := d.Messages, d.Mentions, d.Follows
	for route, fields := range map[string][]want{
		m.Resource: {{m.About, "string", "", true, false}, {m.Text, "string", "", false, false}, {m.Author, "integer", people, false, false}, {m.At, "string", "", false, false}, {m.Edited, "string", "", false, true}, {m.Removed, "boolean", "", false, false}},
		n.Resource: {{n.Message, "integer", m.Resource, false, false}, {n.Target, "string", "", true, false}},
		w.Resource: {{w.Person, "integer", people, false, false}, {w.About, "string", "", true, false}, {w.Seen, "integer", "", false, false}, {w.Muted, "boolean", "", false, false}},
	} {
		r := a.resource(route)
		if r == nil {
			return fmt.Errorf("discussions name unknown resource %q", route)
		}
		for _, x := range fields {
			f := r.field(x.name)
			if f == nil || f.Type != x.kind || f.Ref != x.ref || f.Any != x.any || f.Optional != x.optional || f.Managed || f.protected() || len(f.Enum) > 0 {
				return fmt.Errorf("invalid field %q for discussions", x.name)
			}
		}
		for role, p := range a.config.Policies {
			if slices.Contains(p.Shared, route) || p.Owner[route] != "" {
				return fmt.Errorf("role %s sees discussions through their records only", role)
			}
		}
	}
	if f := a.resource(m.Resource).field(m.Text); f.Privacy == nil || f.Privacy.Class != "text" {
		return fmt.Errorf("%s needs the privacy class text", m.Text)
	}
	for route, name := range d.Owners {
		r := a.resource(route)
		if r == nil || r.field(name) == nil || r.field(name).Ref != people || r.field(name).protected() {
			return fmt.Errorf("invalid owner %q for discussions of %s", name, route)
		}
	}
	return nil
}

// A link to any record is written as orders/9.
var anyRecord = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9_]*)/([1-9][0-9]{0,8})$`)

func splitRecord(v any) (string, int) {
	s, _ := v.(string)
	if m := anyRecord.FindStringSubmatch(s); m != nil {
		return m[1], parseID(m[2])
	}
	return "", 0
}
func joinRecord(route string, id int) string { return route + "/" + strconv.Itoa(id) }

// recordLink reads a link to any record. The number people see, such as SOR-9,
// works as well as orders/9.
func (a *Engine) recordLink(v any) any {
	s, ok := v.(string)
	if !ok {
		return v
	}
	s = strings.TrimSpace(s)
	if m := recordNumber.FindStringSubmatch(strings.ToLower(s)); m != nil && m[1] != "" {
		for i := range a.model {
			if a.model[i].prefix() == m[1] {
				return joinRecord(a.model[i].Route, parseID(m[2]))
			}
		}
	}
	return s
}

// numberOf is the number people see for a record.
func numberOf(r *Resource, id int) string {
	return strings.ToUpper(r.prefix()) + "-" + strconv.Itoa(id)
}

// talks tells whether the caller can read a record, and so its discussion.
func (a *Engine) talks(route string, id int) bool {
	d := a.config.Discussions
	return d != nil && a.reads(route, id)
}

// internal lists the resources that keep what the framework itself needs.
func (a *Engine) internal() []string {
	out := a.guarded()
	if a.config.SavedViews != nil {
		out = append(out, a.config.SavedViews.Resource)
	}
	if a.config.Inbox != nil && a.config.Inbox.Marks != nil {
		out = append(out, a.config.Inbox.Marks.Resource)
	}
	return out
}

// canRead tells whether a person could open a record under any of their
// sign-ins. Sign-ins of an identity provider are not known in advance.
func (a *Engine) canRead(user int, route string, id int) bool {
	root := a
	if a.root != nil {
		root = a.root
	}
	if len(root.opt.Identities) == 0 {
		return true
	}
	known := false
	for _, who := range root.opt.Identities {
		if who.User != user || who.Automation != nil || who.Role == "delivery" || who.Expires != nil && !time.Now().Before(*who.Expires) {
			continue
		}
		known = true
		if who.Role == "admin" || root.as(who).state.find(route, id) != nil {
			return true
		}
	}
	return !known && root.opt.Federation != nil
}

type person struct {
	id   int
	name string
}

// people lists whom the caller can mention, the longest name first, so that
// "Ann Lee" is not read as "Ann".
func (a *Engine) people() []person {
	var out []person
	if r := a.resource(a.config.IdentityResource); r != nil {
		for _, x := range a.state.all(r.Route) {
			if name := a.recordTitle(*r, x); name != "" {
				out = append(out, person{num(x["id"]), name})
			}
		}
	}
	slices.SortStableFunc(out, func(x, y person) int { return cmp.Compare(len(y.name), len(x.name)) })
	return out
}

// named is the name of a person, also for a role that has no list of people.
// Whoever reads a message has to know who wrote it.
func (a *Engine) named(id int) string {
	full := a.writer()
	if r := full.resource(a.config.IdentityResource); r != nil {
		if x := full.state.find(r.Route, id); x != nil {
			return full.recordTitle(*r, x)
		}
	}
	return "Someone"
}

// piece is a part of a message: plain text, a web address, a person or a
// record.
type piece struct {
	text, kind, target string
}

var worthLinking = regexp.MustCompile(`https?://[^\s<>"]+|@|\b[a-zA-Z]{3}-[1-9][0-9]{0,8}\b`)

// pieces finds the people and records in a message. Something the caller
// cannot see stays the text that was typed.
func (a *Engine) pieces(text string, people []person) []piece {
	var out []piece
	plain := 0
	add := func(from, to int, kind, target string) {
		if from > plain {
			out = append(out, piece{text: text[plain:from]})
		}
		out = append(out, piece{text[from:to], kind, target})
		plain = to
	}
	for at := 0; at < len(text); {
		m := worthLinking.FindStringIndex(text[at:])
		if m == nil {
			break
		}
		from, to := at+m[0], at+m[1]
		at = to
		word := text[from:to]
		switch {
		case word == "@":
			if before, _ := utf8.DecodeLastRuneInString(text[:from]); from > 0 && (unicode.IsLetter(before) || unicode.IsDigit(before)) {
				continue
			}
			for _, p := range people {
				end := to + len(p.name)
				if end > len(text) || !strings.EqualFold(text[to:end], p.name) {
					continue
				}
				if next, _ := utf8.DecodeRuneInString(text[end:]); end < len(text) && (unicode.IsLetter(next) || unicode.IsDigit(next)) {
					continue
				}
				add(from, end, "person", joinRecord(a.config.IdentityResource, p.id))
				at = end
				break
			}
		case strings.Contains(word, "://"):
			to = from + len(strings.TrimRight(word, ".,;:!?)'"))
			if u, e := url.Parse(text[from:to]); e == nil && u.Host != "" {
				add(from, to, "web", text[from:to])
			}
			at = max(to, from+1)
		default:
			// The word boundary ignores a hyphen: AB-SOR-9 is not a number of ours.
			if from > 0 && text[from-1] == '-' || to < len(text) && text[to] == '-' {
				continue
			}
			if route, id := splitRecord(a.recordLink(word)); route != "" && a.talks(route, id) {
				add(from, to, "record", joinRecord(route, id))
			}
		}
	}
	if plain < len(text) {
		out = append(out, piece{text: text[plain:]})
	}
	return out
}
func (a *Engine) messageHTML(text string, people []person) template.HTML {
	var b strings.Builder
	for _, p := range a.pieces(text, people) {
		words := template.HTMLEscapeString(p.text)
		switch p.kind {
		case "web":
			fmt.Fprintf(&b, `<a href="%s" target="_blank" rel="noopener noreferrer nofollow">%s</a>`, template.HTMLEscapeString(p.target), words)
		case "person":
			_, id := splitRecord(p.target)
			mine := ""
			if id == a.actor.User {
				mine = " data-me"
			}
			fmt.Fprintf(&b, `<span class="bk-person"%s>%s</span>`, mine, words)
		case "record":
			route, id := splitRecord(p.target)
			r := a.resource(route)
			title := template.HTMLEscapeString(r.noun() + " · " + a.recordTitle(*r, a.state.find(route, id)))
			if path := a.recordPath(route, id); path != "" {
				fmt.Fprintf(&b, `<a class="bk-record" data-open href="%s" title="%s">%s</a>`, path, title, words)
			} else {
				fmt.Fprintf(&b, `<span class="bk-record" title="%s">%s</span>`, title, words)
			}
		default:
			b.WriteString(words)
		}
	}
	return template.HTML(b.String())
}

// talk gives the parts of the configuration their keys in stored records.
type talk struct {
	*Discussions
	full                                             *Engine
	messages, mentions, follows                      *Resource
	about, text, author, at, edited, removed         string
	message, target, person, followed, seen, silence string
}

func (a *Engine) talk() *talk {
	d := a.config.Discussions
	if d == nil {
		return nil
	}
	full := a.writer()
	t := &talk{Discussions: d, full: full, messages: full.resource(d.Messages.Resource), mentions: full.resource(d.Mentions.Resource), follows: full.resource(d.Follows.Resource)}
	m, n, w := t.messages, t.mentions, t.follows
	t.about, t.text, t.author = m.field(d.Messages.About).Key, m.field(d.Messages.Text).Key, m.field(d.Messages.Author).Key
	t.at, t.edited, t.removed = m.field(d.Messages.At).Key, m.field(d.Messages.Edited).Key, m.field(d.Messages.Removed).Key
	t.message, t.target = n.field(d.Mentions.Message).Key, n.field(d.Mentions.Target).Key
	t.person, t.followed = w.field(d.Follows.Person).Key, w.field(d.Follows.About).Key
	t.seen, t.silence = w.field(d.Follows.Seen).Key, w.field(d.Follows.Muted).Key
	return t
}
func (t *talk) said(s *State, about string) []Row {
	return s.where(t.messages.Route, t.about, about)
}
func (t *talk) follow(s *State, user int, about string) Row {
	for _, x := range s.where(t.follows.Route, t.followed, about) {
		if num(x[t.person]) == user {
			return x
		}
	}
	return nil
}
func (t *talk) save(s *State, r *Resource, id int, in Row) (Row, error) {
	if id > 0 {
		in[r.prefix()+"_version"] = s.find(r.Route, id)["version"]
	}
	return t.full.applyDocument(s, *r, id, in, true, keptAction)
}

// hear makes a person follow a record. They have seen everything up to seen.
func (t *talk) hear(s *State, user int, about string, seen int, again bool) error {
	x := t.follow(s, user, about)
	if x == nil {
		_, e := t.save(s, t.follows, 0, Row{t.Follows.Person: float64(user), t.Follows.About: about, t.Follows.Seen: float64(seen), t.Follows.Muted: false})
		return e
	}
	if !again || num(x[t.seen]) >= seen {
		return nil
	}
	_, e := t.save(s, t.follows, num(x["id"]), Row{t.Follows.Seen: float64(seen)})
	return e
}

// tell stores what a message mentions and lets the people in it follow the
// record, when they can open it.
func (t *talk) tell(a *Engine, s *State, id int, about, text string) error {
	want := map[string]bool{}
	for _, p := range a.pieces(text, a.people()) {
		if (p.kind == "person" || p.kind == "record") && p.target != about {
			want[p.target] = true
		}
	}
	for _, x := range s.where(t.mentions.Route, t.message, float64(id)) {
		target := argString(x, t.target)
		if want[target] {
			delete(want, target)
			continue
		}
		s.remove(t.mentions.Route, num(x["id"]))
	}
	route, record := splitRecord(about)
	targets := make([]string, 0, len(want))
	for target := range want {
		targets = append(targets, target)
	}
	slices.Sort(targets)
	for _, target := range targets {
		if _, e := t.save(s, t.mentions, 0, Row{t.Mentions.Message: float64(id), t.Mentions.Target: target}); e != nil {
			return e
		}
		if to, user := splitRecord(target); to == a.config.IdentityResource && user != a.actor.User && a.canRead(user, route, record) {
			if e := t.hear(s, user, about, id-1, false); e != nil {
				return e
			}
		}
	}
	return nil
}

// discuss writes, changes and removes messages of the caller, and keeps what
// they have seen.
func (a *Engine) discuss(form url.Values) (Row, error) {
	t := a.talk()
	if t == nil || a.actor.User <= 0 {
		return nil, forbidden
	}
	s := t.full.state.clone()
	id, do, text := parseID(form.Get("id")), form.Get("do"), strings.TrimSpace(strings.ReplaceAll(form.Get("text"), "\r\n", "\n"))
	about := argString(Row{"about": a.recordLink(form.Get("about"))}, "about")
	var message Row
	if do == "edit" || do == "remove" {
		if message = s.find(t.messages.Route, id); message == nil {
			return nil, missing
		}
		about = argString(message, t.about)
	}
	route, record := splitRecord(about)
	if !a.talks(route, record) {
		return nil, missing
	}
	if message != nil && (message[t.removed] == true || num(message[t.author]) != a.actor.User && (do == "edit" || a.policy != nil)) {
		return nil, forbidden
	}
	if do == "" || do == "post" || do == "edit" {
		if limit := cmp.Or(t.messages.field(t.Messages.Text).Limit, maxMessage); text == "" || utf8.RuneCountInString(text) > limit {
			return nil, fmt.Errorf("write a message of up to %d characters", limit)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	last := 0
	if said := t.said(&s, about); len(said) > 0 {
		last = num(said[len(said)-1]["id"])
	}
	var e error
	switch do {
	case "", "post":
		x, e := t.save(&s, t.messages, 0, Row{t.Messages.About: about, t.Messages.Text: text, t.Messages.Author: float64(a.actor.User), t.Messages.At: now, t.Messages.Removed: false})
		if e != nil {
			return nil, e
		}
		id = num(x["id"])
		if name := t.Owners[route]; name != "" {
			owner := num(t.full.state.find(route, record)[t.full.resource(route).field(name).Key])
			if owner > 0 && owner != a.actor.User && a.canRead(owner, route, record) {
				if e = t.hear(&s, owner, about, id-1, false); e != nil {
					return nil, e
				}
			}
		}
		if e = t.tell(a, &s, id, about, text); e != nil {
			return nil, e
		}
		// Whoever answers has read what came before.
		if e = t.hear(&s, a.actor.User, about, id, true); e != nil {
			return nil, e
		}
	case "edit":
		if text == argString(message, t.text) {
			return Row{"id": id, "about": about}, nil
		}
		if _, e = t.save(&s, t.messages, id, Row{t.Messages.Text: text, t.Messages.Edited: now}); e == nil {
			e = t.tell(a, &s, id, about, text)
		}
	case "remove":
		if _, e = t.save(&s, t.messages, id, Row{t.Messages.Text: "[removed]", t.Messages.Removed: true}); e == nil {
			e = t.tell(a, &s, id, about, "")
		}
	case "seen":
		if x := t.follow(&s, a.actor.User, about); x == nil || num(x[t.seen]) >= min(id, last) {
			return Row{"about": about}, nil
		}
		e = t.hear(&s, a.actor.User, about, min(id, last), true)
	case "follow", "mute":
		x := t.follow(&s, a.actor.User, about)
		if x == nil {
			if do == "mute" {
				return Row{"about": about}, nil
			}
			e = t.hear(&s, a.actor.User, about, last, false)
		} else {
			_, e = t.save(&s, t.follows, num(x["id"]), Row{t.Follows.Muted: do == "mute"})
		}
	default:
		return nil, fmt.Errorf("choose post, edit, remove, seen, follow or mute")
	}
	if e != nil {
		return nil, e
	}
	root := a
	if a.root != nil {
		root = a.root
	}
	if e = root.commit(s); e != nil {
		return nil, e
	}
	return Row{"id": id, "about": about}, nil
}

// discussion is the conversation of one record, the last messages of it, for a
// page. It is empty when the caller cannot read the record.
func (a *Engine) discussion(route string, id, size int) Row {
	if !a.talks(route, id) {
		return nil
	}
	t, about := a.talk(), joinRecord(route, id)
	all := t.said(&t.full.state, about)
	shown := all[max(0, len(all)-cmp.Or(max(size, 0), messagePage)):]
	out := Row{"about": about, "count": len(all), "older": len(all) - len(shown), "next": len(shown) + messagePage, "may": a.actor.User > 0, "following": false, "new": 0, "last": 0, "items": []Row{}}
	seen := -1
	if a.actor.User > 0 {
		if x := t.follow(&t.full.state, a.actor.User, about); x != nil {
			seen, out["following"] = num(x[t.seen]), x[t.silence] != true
		}
	}
	people, items, fresh := a.people(), []Row{}, 0
	before := Row{}
	for _, x := range shown {
		author, gone := num(x[t.author]), x[t.removed] == true
		item := Row{"id": x["id"], "author": author, "name": a.named(author), "at": argString(x, t.at), "text": "", "html": template.HTML(""), "mine": author == a.actor.User && !gone, "edited": x[t.edited] != nil && !gone, "removed": gone, "new": seen >= 0 && num(x["id"]) > seen && author != a.actor.User && !gone, "remove": !gone && (author == a.actor.User || a.policy == nil)}
		if !gone {
			text := a.textValue(argString(x, t.text))
			item["text"], item["html"] = text, a.messageHTML(text, people)
		}
		if item["new"] == true {
			fresh++
		}
		// Messages of one person within some minutes read as one.
		item["joined"] = before["author"] == item["author"] && item["new"] == before["new"] && near(argString(before, "at"), argString(item, "at"))
		before = item
		items = append(items, item)
	}
	if len(all) > 0 {
		out["last"] = num(all[len(all)-1]["id"])
	}
	out["items"], out["new"] = items, fresh
	return out
}
func near(x, y string) bool {
	from, e := time.Parse(time.RFC3339Nano, x)
	to, f := time.Parse(time.RFC3339Nano, y)
	return e == nil && f == nil && to.Sub(from) < 10*time.Minute
}

// mentionedIn lists the messages elsewhere that name a record. A message on a
// record the caller cannot read stays unknown to them.
func (a *Engine) mentionedIn(route string, id int) []Row {
	out := []Row{}
	if !a.talks(route, id) {
		return out
	}
	t, people := a.talk(), a.people()
	found := t.full.state.where(t.mentions.Route, t.target, joinRecord(route, id))
	for i := len(found) - 1; i >= 0 && len(out) < maxBacklinks; i-- {
		x := t.full.state.find(t.messages.Route, num(found[i][t.message]))
		if x == nil || x[t.removed] == true {
			continue
		}
		at, record := splitRecord(x[t.about])
		if !a.talks(at, record) {
			continue
		}
		r := a.resource(at)
		out = append(out, Row{"title": a.recordTitle(*r, a.state.find(at, record)), "number": numberOf(r, record), "noun": r.noun(), "href": a.talkPath(at, record), "name": a.named(num(x[t.author])), "at": argString(x, t.at), "html": a.messageHTML(excerpt(a.textValue(argString(x, t.text)), 160), people)})
	}
	return out
}

// talkPath opens the discussion of a record.
func (a *Engine) talkPath(route string, id int) string {
	path := a.recordPath(route, id)
	if path != "" {
		path += "#discussion"
	}
	return path
}

// excerpt is the start of a text on one line.
func excerpt(text string, size int) string {
	text = strings.Join(strings.Fields(text), " ")
	if letters := []rune(text); len(letters) > size {
		return strings.TrimSpace(string(letters[:size])) + "…"
	}
	return text
}

// unheard lists the conversations with something new for the caller, the
// latest first. A muted one counts only when it names them.
func (a *Engine) unheard() []Row {
	t := a.talk()
	if t == nil || a.actor.User <= 0 {
		return nil
	}
	s := &t.full.state
	me := joinRecord(a.config.IdentityResource, a.actor.User)
	var out []Row
	for _, x := range s.where(t.follows.Route, t.person, float64(a.actor.User)) {
		about := argString(x, t.followed)
		route, id := splitRecord(about)
		if !a.talks(route, id) {
			continue
		}
		said := t.said(s, about)
		var last Row
		n, named := 0, false
		for i := len(said) - 1; i >= 0 && num(said[i]["id"]) > num(x[t.seen]); i-- {
			if num(said[i][t.author]) == a.actor.User || said[i][t.removed] == true {
				continue
			}
			mentions := s.where(t.mentions.Route, t.message, said[i]["id"])
			to := slices.ContainsFunc(mentions, func(m Row) bool { return m[t.target] == me })
			if x[t.silence] == true && !to {
				continue
			}
			// Show the message that names the caller before any other.
			if last == nil || to && !named {
				last = said[i]
			}
			named = named || to
			n++
		}
		if last == nil {
			continue
		}
		r := a.resource(route)
		who, text := a.named(num(last[t.author])), excerpt(a.textValue(argString(last, t.text)), 140)
		detail := who + ": " + text
		if named {
			detail = who + " mentioned you: " + text
		}
		out = append(out, Row{"key": discussionTag + about, "resource": route, "id": id, "title": a.recordTitle(*r, a.state.find(route, id)), "number": numberOf(r, id), "detail": detail, "value": "", "due": "", "href": a.talkPath(route, id), "actions": []Row{}, "mentioned": named, "messages": n, "at": argString(last, t.at)})
	}
	slices.SortStableFunc(out, func(x, y Row) int { return strings.Compare(y["at"].(string), x["at"].(string)) })
	return out
}

// colleagues finds whom to mention by the first letters of a name, and says
// who could not open the record.
func (a *Engine) colleagues(q, about string) []Row {
	out := []Row{}
	route, id := splitRecord(a.recordLink(about))
	if !a.talks(route, id) {
		return out
	}
	q = strings.ToLower(strings.TrimSpace(q))
	list := a.people()
	slices.SortStableFunc(list, func(x, y person) int {
		return strings.Compare(strings.ToLower(x.name), strings.ToLower(y.name))
	})
	for _, p := range list {
		name := strings.ToLower(p.name)
		if p.id != a.actor.User && (strings.HasPrefix(name, q) || strings.Contains(name, " "+q)) && len(out) < 8 {
			out = append(out, Row{"id": p.id, "name": p.name, "reads": a.canRead(p.id, route, id)})
		}
	}
	return out
}

func (a *Engine) discussionsHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if r.URL.Path != "/api/discussions" || a.config.Discussions == nil || !editor && a.policy == nil {
		return false
	}
	switch r.Method {
	case "GET":
		q := r.URL.Query()
		if q.Has("people") {
			reply(w, a.colleagues(q.Get("people"), q.Get("about")))
			return true
		}
		x, e := a.readDiscussion(splitRecord(a.recordLink(q.Get("about"))))
		result(w, x, e)
	case "POST":
		if r.ParseForm() != nil {
			http.Error(w, "Invalid form", 400)
			return true
		}
		x, e := a.discuss(r.PostForm)
		if e == nil && r.Header.Get("Accept") != "application/json" {
			http.Redirect(w, r, a.formReturn(r), 303)
			return true
		}
		result(w, x, e)
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(405)
	}
	return true
}

// readDiscussion is the conversation and its backlinks for programs.
func (a *Engine) readDiscussion(route string, id int) (Row, error) {
	x := a.discussion(route, id, 4*messagePage)
	if x == nil {
		return nil, missing
	}
	for _, item := range x["items"].([]Row) {
		delete(item, "html")
		delete(item, "joined")
	}
	links := a.mentionedIn(route, id)
	for _, item := range links {
		delete(item, "html")
	}
	x["mentionedIn"] = links
	return x, nil
}

// forget clears what was said about a record whose private values are erased,
// its files and its emails. The journal of changes never holds the text of a
// message, the name of a file or the content of an email.
func (a *Engine) forget(s *State, route string, id int) {
	about := joinRecord(route, id)
	if k := a.filing(); k != nil {
		for _, x := range k.ofRecord(s, about) {
			k.take(s, num(x["id"]), "[removed]")
		}
	}
	if m := a.mailing(); m != nil {
		m.forget(a, s, route, id)
	}
	t := a.talk()
	if t == nil {
		return
	}
	for _, x := range t.said(s, about) {
		n := num(x["id"])
		for _, m := range s.where(t.mentions.Route, t.message, float64(n)) {
			s.remove(t.mentions.Route, num(m["id"]))
		}
		y := s.edit(t.messages.Route, n)
		y[t.text], y[t.removed], y["version"] = "[removed]", true, float64(num(y["version"])+1)
	}
}
