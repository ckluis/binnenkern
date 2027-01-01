package binnenkern

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"html/template"
	"maps"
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
	// Reactions are the signs that people put under a message.
	Reactions *ReactionFields `json:"Reactions,omitempty"`
	// Rooms are the channels and direct messages.
	Rooms *Rooms `json:"Rooms,omitempty"`
}

//go:embed talk.js
var talkJS string

//go:embed early.js
var earlyJS string

var earlyTag = fmt.Sprintf(`<script src="/early.js?v=%x"></script>`, sha256.Sum256([]byte(earlyJS)))

// usedEarly finds a field in which Enter sends, and forms that
// the server draws again after a choice.
func usedEarly(page []byte) bool {
	return tagHas(page, "<textarea", "data-enter") || tagHas(page, "", "data-rule-part=") || tagHas(page, "<form", "data-layout")
}

// tagHas tells whether a tag on a page has an attribute. It looks for the
// attribute first, which most pages don't have, and then for its tag.
func tagHas(page []byte, tag, attribute string) bool {
	word := func(b []byte) bool {
		return len(b) > 0 && (b[0] == '_' || b[0] >= '0' && b[0] <= '9' || b[0]|0x20 >= 'a' && b[0]|0x20 <= 'z')
	}
	// inside tells whether the tag is still open at read, so that a long text
	// with the attribute many times is read once.
	inside, read := false, 0
	for at := 0; ; {
		i := bytes.Index(page[at:], []byte(attribute))
		if i < 0 {
			return false
		}
		i += at
		at = i + 1
		if i == 0 || !strings.ContainsRune(pageSpace, rune(page[i-1])) {
			continue
		}
		if tag == "" {
			return true
		}
		before := page[read:i]
		read = i
		if j := bytes.LastIndexByte(before, '>'); j >= 0 {
			inside, before = false, before[j+1:]
		}
		for !inside {
			j := bytes.Index(before, []byte(tag))
			if j < 0 {
				break
			}
			before = before[j+len(tag):]
			inside = !word(before)
		}
		if inside && !word(page[i+len(attribute):]) {
			return true
		}
	}
}

// withEarly puts a small script in front of a page with such a field, for
// whoever types or chooses before the other scripts are there. A browser keeps it, so it
// is fetched once.
func withEarly(page []byte) []byte {
	if !usedEarly(page) {
		return page
	}
	at := bytes.Index(page, []byte("</head>"))
	if at < 0 {
		at = bytes.Index(page, []byte("<main"))
	}
	if at < 0 {
		return page
	}
	return slices.Concat(page[:at], []byte(earlyTag), page[at:])
}

type MessageFields struct {
	Resource, About, Text, Author, At, Edited, Removed string
	// Under links an answer to the message it stands under.
	Under string `json:"Under,omitempty"`
	// Rule holds the name of the automation that wrote a message. It then also
	// reaches the person who made that automation.
	Rule string `json:"Rule,omitempty"`
	// Passage and Quote keep the paragraph of a text that a message is about and
	// the words in it. Settled is when somebody was done with it.
	Passage string `json:"Passage,omitempty"`
	Quote   string `json:"Quote,omitempty"`
	Settled string `json:"Settled,omitempty"`
	// Proposal keeps other words that somebody suggests for the paragraph, Before
	// what it said then, and Taken when they went into the text.
	Proposal string `json:"Proposal,omitempty"`
	Before   string `json:"Before,omitempty"`
	Taken    string `json:"Taken,omitempty"`
	// Pinned holds the record or room a message is about once somebody pinned it
	// there, and nothing otherwise.
	Pinned string `json:"Pinned,omitempty"`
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
	mostPinned    = 50 // about one record
	mostWith      = 10 // files with one message
	maxMessage    = 4000
	maxBacklinks  = 20
	discussionTag = "discussions/"
)

func (d *Discussions) resources() []string {
	if d == nil {
		return nil
	}
	out := []string{d.Messages.Resource, d.Mentions.Resource, d.Follows.Resource}
	if d.Reactions != nil {
		out = append(out, d.Reactions.Resource)
	}
	return out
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
			if p.sees(route) {
				return fmt.Errorf("role %s sees discussions through their records only", role)
			}
		}
	}
	if f := a.resource(m.Resource).field(m.Text); f.Privacy == nil || f.Privacy.Class != "text" {
		return fmt.Errorf("%s needs the privacy class text", m.Text)
	}
	if m.Rule != "" {
		if f := a.resource(m.Resource).field(m.Rule); f == nil || f.Type != "string" || !f.Optional || f.Managed || f.protected() || len(f.Enum) > 0 {
			return fmt.Errorf("invalid field %q for discussions", m.Rule)
		}
	}
	if m.Under != "" {
		if f := a.resource(m.Resource).field(m.Under); f == nil || f.Ref != m.Resource || !f.Optional || f.protected() {
			return fmt.Errorf("invalid field %q for discussions", m.Under)
		}
	}
	if m.Pinned != "" {
		if f := a.resource(m.Resource).field(m.Pinned); f == nil || f.Type != "string" || !f.Any || !f.Optional || f.protected() {
			return fmt.Errorf("invalid field %q for discussions", m.Pinned)
		}
	}
	if m.Passage != "" {
		if a.config.Writing == nil && a.config.Canvas == nil || m.Under == "" {
			return fmt.Errorf("comments on a passage need texts or a canvas, and answers")
		}
		for _, name := range []string{m.Passage, m.Quote, m.Settled} {
			if f := a.resource(m.Resource).field(name); f == nil || f.Type != "string" || !f.Optional || f.Private {
				return fmt.Errorf("invalid field %q for discussions", name)
			}
		}
	}
	if m.Proposal != "" {
		if m.Passage == "" {
			return fmt.Errorf("suggestions need comments on a passage")
		}
		for _, name := range []string{m.Proposal, m.Before, m.Taken} {
			f := a.resource(m.Resource).field(name)
			if f == nil || f.Type != "string" || !f.Optional || f.Private {
				return fmt.Errorf("invalid field %q for discussions", name)
			}
			if name != m.Taken && (f.Privacy == nil || f.Privacy.Class != "text") {
				return fmt.Errorf("%s needs the privacy class text", name)
			}
		}
	}
	if e := a.checkRooms(); e != nil {
		return e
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
			if a.model[i].answersTo(m[1]) {
				id := parseID(m[2])
				if to := a.main().state.into(a.model[i].Route, id); to > 0 {
					id = to
				}
				return joinRecord(a.model[i].Route, id)
			}
		}
	}
	return s
}

// numberOf is the number people see for a record.
func numberOf(r *Resource, id int) string {
	return r.code() + "-" + strconv.Itoa(id)
}

// talks tells whether the caller can read a record, and so its discussion.
func (a *Engine) talks(route string, id int) bool {
	d := a.config.Discussions
	return d != nil && a.reads(route, id) && !a.shut(route, id, a.actor.User) && (!a.drafts(route) || a.writes(route, id))
}

// internal lists the resources that keep what the framework itself needs.
func (a *Engine) internal() []string {
	out := append(a.guarded(), a.shelved()...)
	if a.config.SavedViews != nil {
		out = append(out, a.config.SavedViews.Resource)
	}
	if a.config.OwnPages != nil {
		out = append(out, a.config.OwnPages.Resource)
	}
	if c := a.config.OwnReports; c != nil {
		if out = append(out, c.Resource); c.Boards != nil {
			out = append(out, c.Boards.Resource)
		}
		if c.Sends != nil {
			out = append(out, c.Sends.Resource)
		}
	}
	if a.config.Inbox != nil && a.config.Inbox.Marks != nil {
		out = append(out, a.config.Inbox.Marks.Resource)
	}
	for _, name := range sortedKeys(a.config.Offline) {
		// The devices that sell without a connection say so themselves.
		if d := a.config.Offline[name].Devices; d != nil {
			out = append(out, d.Resource)
		}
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
	if a.shut(route, id, user) || a.drafts(route) && !a.canWrite(user, route, id) {
		return false
	}
	if root.open() {
		return true
	}
	known := false
	for _, who := range root.signins() {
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

// canWrite tells whether a person may change a record.
func (a *Engine) canWrite(user int, route string, id int) bool {
	root := a.main()
	return root.open() || slices.ContainsFunc(root.signins(), func(who Identity) bool {
		if who.User != user || who.Automation != nil || who.Expires != nil && !time.Now().Before(*who.Expires) {
			return false
		}
		return who.Role == "admin" || (&view{a: root.as(who)}).editable(route, id)
	})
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
	return a.say("Someone")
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
	messages, mentions, follows, reactions           *Resource
	about, text, author, at, edited, removed, under  string
	rule, pinned                                     string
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
	if d.Messages.Rule != "" {
		t.rule = m.field(d.Messages.Rule).Key
	}
	if d.Messages.Pinned != "" {
		t.pinned = m.field(d.Messages.Pinned).Key
	}
	if d.Messages.Under != "" {
		t.under = m.field(d.Messages.Under).Key
	}
	if d.Reactions != nil {
		t.reactions = full.resource(d.Reactions.Resource)
	}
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
		if to, user := splitRecord(target); to == a.config.IdentityResource && user != a.actor.User {
			if !a.canRead(user, route, record) {
				a.tellLater(user, about, id-1)
				continue
			}
			if e := t.hear(s, user, about, id-1, false); e != nil {
				return e
			}
		}
	}
	return nil
}

// discuss writes, changes and removes messages of the caller, and keeps what
// they have seen.
func (a *Engine) discuss(form url.Values) (Row, error) { return a.discussWith(form, nil) }

// discussWith does the same with files that go along with a new message.
func (a *Engine) discussWith(form url.Values, sent []receivedFile) (Row, error) {
	t := a.talk()
	if t == nil || a.actor.User <= 0 {
		return nil, forbidden
	}
	s := t.full.state.clone()
	id, do, text := parseID(form.Get("id")), form.Get("do"), strings.TrimSpace(strings.ReplaceAll(form.Get("text"), "\r\n", "\n"))
	about := argString(Row{"about": a.recordLink(form.Get("about"))}, "about")
	var message Row
	opened := false
	if do == "edit" || do == "remove" || do == "react" || do == "settle" || do == "reopen" || do == "take" || do == "pin" || do == "unpin" {
		if message = s.find(t.messages.Route, id); message == nil {
			return nil, missing
		}
		about = argString(message, t.about)
	}
	// A direct message names its people, and a shared record comes with the text.
	if to := form["to"]; about == "" && t.Rooms != nil && (do == "" || do == "post" || do == "direct") {
		if route, _ := splitRecord(form.Get("to")); len(to) == 1 && a.isRoom(route) {
			about = form.Get("to")
		} else {
			peers, e := a.peers(to)
			if e != nil {
				return nil, e
			}
			if len(peers) == 1 && do != "direct" {
				return nil, fmt.Errorf("choose who gets it")
			}
			room, e := t.direct(a, &s, peers)
			if e != nil {
				return nil, e
			}
			about, opened = joinRecord(t.Rooms.Resource, room), true
		}
	}
	if shared := argString(Row{"record": a.recordLink(form.Get("record"))}, "record"); shared != "" && (do == "" || do == "post") {
		at, id := splitRecord(shared)
		if !a.talks(at, id) {
			return nil, missing
		}
		text = strings.TrimSpace(text + "\n" + numberOf(a.resource(at), id))
	}
	route, record := splitRecord(about)
	if !opened && !a.talks(route, record) {
		return nil, missing
	}
	if message != nil && (message[t.removed] == true || (do == "edit" || do == "remove") && num(message[t.author]) != a.actor.User && (do == "edit" || a.policy != nil)) {
		return nil, forbidden
	}
	if (do == "edit" || do == "remove") && t.rule != "" && argString(message, t.rule) == boxChanged {
		return nil, refused{forbidden, "What changed about a mailbox stays written down"}
	}
	k := a.filing()
	if len(sent) > 0 {
		if k == nil || k.Message == "" || do != "" && do != "post" {
			return nil, fmt.Errorf("files go with a new message")
		}
		if len(sent) > mostWith {
			return nil, fmt.Errorf("send up to %d files with a message", mostWith)
		}
		// Without words, the names say what it is, in the inbox and in a search.
		if text == "" {
			names := []string{}
			for _, x := range sent {
				names = append(names, fileName(x.name))
			}
			text = cut(strings.Join(names, ", "), cmp.Or(t.messages.field(t.Messages.Text).Limit, maxMessage))
		}
	}
	proposes := form.Has("proposal") && (do == "" || do == "post")
	if proposes && text == "" {
		text = suggested
	}
	if do == "" || do == "post" || do == "edit" {
		if limit := cmp.Or(t.messages.field(t.Messages.Text).Limit, maxMessage); text == "" || utf8.RuneCountInString(text) > limit {
			return nil, fmt.Errorf("write a message of up to %d characters", limit)
		}
	}
	now := a.now().Format(time.RFC3339Nano)
	last := 0
	if said := t.newest(about, 0, 1, true); len(said) > 0 {
		last = num(said[0]["id"])
	}
	var e error
	switch do {
	case "", "post":
		if t.ended(about) {
			return nil, fmt.Errorf("this is archived, so nobody writes here any more")
		}
		under := parseID(form.Get("under"))
		if under > 0 {
			up := s.find(t.messages.Route, under)
			if t.under == "" || up == nil || argString(up, t.about) != about {
				return nil, missing
			}
			// An answer to an answer stands next to it.
			under = cmp.Or(num(up[t.under]), under)
		}
		passage := form.Get("passage")
		quote := form.Get("quote")
		if passage != "" && !a.hasText(route, record) {
			var there bool
			if quote, there = a.quotesPiece(about, passage); !there || proposes {
				return nil, missing
			}
		}
		if passage != "" && (under > 0 || t.Messages.Passage == "" || !blockKey.MatchString(passage)) {
			return nil, missing
		}
		more := Row{t.Messages.Passage: passage, t.Messages.Quote: excerpt(plainText(quote), 200)}
		if proposes {
			if passage == "" {
				return nil, missing
			}
			words, e := a.suggestWords(t, &s, about, passage, form.Get("was"), form.Get("proposal"))
			if e != nil {
				return nil, e
			}
			maps.Copy(more, words)
		}
		if id, e = t.post(a, &s, about, text, under); e != nil {
			return nil, e
		}
		if passage != "" {
			if _, e = t.save(&s, t.messages, id, more); e != nil {
				return nil, e
			}
		}
		if len(sent) > 0 {
			k.with = id
			for _, x := range sent {
				if _, e = k.add(a, &s, about, x.name, x.raw); e != nil {
					return nil, e
				}
			}
		}
	case "pin", "unpin":
		if t.pinned == "" || message[t.removed] == true || t.ended(about) {
			return nil, missing
		}
		if a.isRoom(route) && !slices.Contains(t.inside(&s, record), a.actor.User) {
			return nil, refused{forbidden, "Join first. Whoever is in it pins what matters to everybody."}
		}
		var at any
		if do == "pin" {
			if at = about; message[t.pinned] == nil && len(s.where(t.messages.Route, t.pinned, about)) >= mostPinned {
				return nil, fmt.Errorf("%d messages are pinned here already. Take one down first", mostPinned)
			}
		}
		if _, e = t.save(&s, t.messages, id, Row{t.Messages.Pinned: at}); e != nil {
			return nil, e
		}
	case "settle", "reopen":
		if t.Messages.Passage == "" || message[t.messages.field(t.Messages.Passage).Key] == nil {
			return nil, missing
		}
		if t.proposes(message) {
			// Whoever only reads does not decide about what a colleague suggests.
			if num(message[t.author]) != a.actor.User && !a.writes(route, record) {
				return nil, forbidden
			}
			if message[t.messages.field(t.Messages.Taken).Key] != nil {
				return nil, fmt.Errorf("these words are in the text already")
			}
		}
		var at any
		if do == "settle" {
			at = now
		}
		if _, e = t.save(&s, t.messages, id, Row{t.Messages.Settled: at}); e != nil {
			return nil, e
		}
	case "take":
		if e = a.takeWords(t, &s, about, message); e != nil {
			return nil, e
		}
		if _, e = t.save(&s, t.messages, id, Row{t.Messages.Settled: now, t.Messages.Taken: now}); e != nil {
			return nil, e
		}
	case "react":
		if e = t.react(a, &s, id, form.Get("sign")); e != nil {
			return nil, e
		}
	case "direct":
	case "join", "leave", "invite":
		if !a.isRoom(route) {
			return nil, missing
		}
		if e = a.attend(t, &s, form, record, last); e != nil {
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
		gone := Row{t.Messages.Text: "[removed]", t.Messages.Removed: true}
		if t.pinned != "" {
			gone[t.Messages.Pinned] = nil
		}
		if t.Messages.Proposal != "" {
			gone[t.Messages.Proposal], gone[t.Messages.Before] = nil, nil
		}
		if _, e = t.save(&s, t.messages, id, gone); e == nil {
			e = t.tell(a, &s, id, about, "")
		}
		if k != nil && k.Message != "" {
			for _, x := range s.where(k.r.Route, k.r.field(k.Message).Key, float64(id)) {
				k.take(&s, num(x["id"]), "")
			}
		}
	case "seen":
		if x := t.follow(&s, a.actor.User, about); x == nil || num(x[t.seen]) >= min(id, last) {
			return Row{"about": about}, nil
		}
		e = t.hear(&s, a.actor.User, about, min(id, last), true)
	case "follow", "mute":
		x := t.follow(&s, a.actor.User, about)
		if x == nil {
			// Members of a room hear it without having followed it.
			if do == "mute" && !a.isRoom(route) {
				return Row{"about": about}, nil
			}
			if e = t.hear(&s, a.actor.User, about, last, false); e == nil && do == "mute" {
				_, e = t.save(&s, t.follows, num(t.follow(&s, a.actor.User, about)["id"]), Row{t.Follows.Muted: true})
			}
		} else {
			_, e = t.save(&s, t.follows, num(x["id"]), Row{t.Follows.Muted: do == "mute"})
		}
	default:
		return nil, fmt.Errorf("choose post, edit, remove, react, pin, unpin, direct, join, leave, invite, seen, follow or mute")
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
	return Row{"id": id, "about": about, "href": a.recordPath(route, record)}, nil
}

// discussion is the conversation of one record, the last messages of it, for a
// page. It is empty when the caller cannot read the record.
func (a *Engine) discussion(route string, id, size int) Row {
	if !a.talks(route, id) {
		return nil
	}
	t, about := a.talk(), joinRecord(route, id)
	total := t.amount(about)
	shown := t.newest(about, 0, cmp.Or(max(size, 0), messagePage), false)
	out := Row{"about": about, "count": total, "older": total - len(shown), "next": len(shown) + messagePage, "may": a.actor.User > 0 && !t.ended(about), "following": false, "new": 0, "last": 0, "items": []Row{}, "answers": t.under != "", "signs": []string{}, "pins": t.pinned != "", "files": int64(0)}
	if k := a.filing(); k != nil && k.Message != "" {
		out["files"] = k.limit()
	}
	seen := -1
	if a.actor.User > 0 {
		if x := t.follow(&t.full.state, a.actor.User, about); x != nil {
			seen, out["following"] = num(x[t.seen]), x[t.silence] != true
		}
	}
	if len(shown) > 0 {
		out["last"] = num(shown[len(shown)-1]["id"])
	}
	if all := t.newest(about, 0, 1, true); len(all) == 1 {
		out["last"] = num(all[0]["id"])
	}
	items, fresh := a.shown(t, shown, seen, about), 0
	for _, item := range items {
		if item["new"] == true {
			fresh++
		}
	}
	answered := a.answeredSince(t, about, seen)
	for _, x := range answered {
		fresh += x["new"].(int)
	}
	out["items"], out["new"], out["answered"] = items, fresh, answered
	if t.Reactions != nil {
		out["signs"] = t.reactions.field(t.Reactions.Sign).Enum
	}
	return out
}

// pinned lists the messages that somebody pinned about a record, the newest
// first.
func (a *Engine) pinned(route string, id int) []Row {
	t := a.talk()
	if t == nil || t.pinned == "" || !a.talks(route, id) {
		return []Row{}
	}
	about := joinRecord(route, id)
	list := slices.Clone(t.full.state.where(t.messages.Route, t.pinned, about))
	slices.SortFunc(list, func(x, y Row) int { return num(y["id"]) - num(x["id"]) })
	out := a.shown(t, list, -1, about)
	for i, x := range list {
		// Where it stands is looked up once somebody goes there.
		out[i]["href"] = ""
		if href := a.recordPath(route, id); href != "" {
			own := strconv.Itoa(num(x["id"]))
			out[i]["href"] = href + "?message=" + own + "#message-" + own
			if up := num(x[t.under]); t.under != "" && up > 0 && a.isRoom(route) {
				out[i]["href"] = href + "?message=" + strconv.Itoa(up) + "&under=" + strconv.Itoa(up) + "#message-" + own + "-in"
			}
		}
	}
	return out
}

// reach is how many messages a page shows to have one of them on it.
func (a *Engine) reach(route string, id, message int) int {
	t := a.talk()
	if t == nil || message < 1 || !a.talks(route, id) {
		return 0
	}
	x := t.full.state.find(t.messages.Route, message)
	if about := joinRecord(route, id); x == nil || argString(x, t.about) != about {
		return 0
	}
	return len(t.newest(joinRecord(route, id), message-1, mostTextHits, false))
}

// holdsForm tells whether a request is a form that can carry files.
func holdsForm(r *http.Request) bool {
	return strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data")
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
		out = append(out, Row{"title": a.recordTitle(*r, a.state.find(at, record)), "number": numberOf(r, record), "route": at, "noun": r.noun(), "href": a.talkPath(at, record), "name": a.named(num(x[t.author])), "at": argString(x, t.at), "html": a.messageHTML(excerpt(a.messageText(t, x), 160), people)})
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
	var out []Row
	for _, x := range s.where(t.follows.Route, t.person, float64(a.actor.User)) {
		about := argString(x, t.followed)
		route, id := splitRecord(about)
		if !a.talks(route, id) {
			continue
		}
		room := a.isRoom(route)
		direct := !room
		if room {
			// Only a member hears of a room. What nobody in particular is asked
			// waits in the room itself.
			if !t.full.member(s, route, id, a.actor.User) {
				continue
			}
			direct = len(a.peersOf(route, s.find(route, id))) > 0
		}
		_, n, last, named := a.waitingIn(t, x, direct)
		if last == nil {
			continue
		}
		r := a.resource(route)
		who, text := t.writer(a, last), excerpt(a.messageText(t, last), 140)
		detail := who + ": " + text
		if named {
			detail = who + " mentioned you: " + text
		}
		number := numberOf(r, id)
		if room {
			number = ""
		}
		out = append(out, Row{"key": discussionTag + about, "resource": route, "id": id, "title": a.recordTitle(*r, a.state.find(route, id)), "number": number, "detail": detail, "value": "", "due": "", "href": a.talkPath(route, id), "actions": []Row{}, "mentioned": named, "messages": n, "at": argString(last, t.at)})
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
		var sent []receivedFile
		if k := a.filing(); k != nil && holdsForm(r) {
			e := r.ParseMultipartForm(k.limit() + formRoom)
			if e == nil {
				sent, e = k.sent(r)
			}
			if e != nil {
				http.Error(w, "The upload is not complete", 400)
				return true
			}
		} else if r.ParseForm() != nil {
			http.Error(w, "Invalid form", 400)
			return true
		}
		x, e := a.discussWith(r.PostForm, sent)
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
// It gives back the messages that quoted a text.
func (a *Engine) forget(s *State, route string, id int) (quoted []int) {
	about := joinRecord(route, id)
	if k := a.filing(); k != nil {
		of := []string{about}
		for _, line := range a.linesOf(route) {
			for _, x := range a.lineRows(*s, line, id) {
				of = append(of, joinRecord(line, num(x["id"])))
			}
		}
		for _, about := range of {
			for _, x := range k.ofRecord(s, about) {
				k.take(s, num(x["id"]), "[removed]")
			}
		}
	}
	if m := a.mailing(); m != nil {
		m.forget(a, s, route, id)
	}
	a.forgetCalls(s, about)
	t := a.talk()
	if t == nil {
		return nil
	}
	for _, x := range t.said(s, about) {
		n := num(x["id"])
		for _, m := range s.where(t.mentions.Route, t.message, float64(n)) {
			s.remove(t.mentions.Route, num(m["id"]))
		}
		if t.Messages.Passage != "" && x[t.messages.field(t.Messages.Passage).Key] != nil {
			quoted = append(quoted, n)
		}
		y := s.edit(t.messages.Route, n)
		y[t.text], y[t.removed], y["version"] = "[removed]", true, float64(num(y["version"])+1)
		if t.pinned != "" {
			delete(y, t.pinned)
		}
		for _, name := range []string{t.Messages.Quote, t.Messages.Proposal, t.Messages.Before} {
			if name != "" {
				delete(y, t.messages.field(name).Key)
			}
		}
	}
	// An older history can have the words that were quoted.
	a.hush(s, t.messages.Route, quoted...)
	return quoted
}
