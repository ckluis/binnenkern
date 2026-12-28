package binnenkern

import (
	"cmp"
	"fmt"
	"maps"
	"net/mail"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Boxes are the mailboxes of people and of teams. What people write with
// somebody outside is a conversation, and emails are about it the way they are
// about a quotation. So templates, files, notes of colleagues and taking an
// email back work the same everywhere.
//
// A mailbox is a private group, see Circles: only its members see its
// conversations. What others see on the page of a customer is up to the
// mailbox, and to each conversation.
type Boxes struct {
	Resource, Address string
	// Share says what colleagues see of the conversations: nothing, that there
	// was contact, the subject as well, or everything.
	Share string
	// Signature ends each email.
	Signature string `json:"Signature,omitempty"`
	// Seen keeps how far a mailbox elsewhere was read, and Problem why that
	// does not work.
	Seen          string `json:"Seen,omitempty"`
	Problem       string `json:"Problem,omitempty"`
	Conversations ConversationFields
	// Others are the people outside, a row for each address in a conversation.
	Others OtherFields
	// Copies keeps where an email is in a mailbox elsewhere, for one that says
	// the same on both sides.
	Copies *CopyFields `json:"Copies,omitempty"`
}

// ConversationFields names what the framework keeps of a conversation. Start
// holds the first words of the latest email, With the names of the people, and
// Last its time. Ours tells that the last word was ours. Until hides it for a
// while, Taker says who answers, and About links it to any record.
type ConversationFields struct {
	Resource, Box, Subject, With, Start, Last, State, Until, Unread, Ours, Share string
	Taker                                                                        string `json:",omitempty"`
	About                                                                        string `json:",omitempty"`
}
type OtherFields struct{ Resource, Conversation, Address, Name string }

const (
	talkOpen, talkDone, talkTrash = "open", "done", "trash"

	shareNothing, shareContact, shareSubject, shareAll = "nothing", "contact", "subject", "everything"

	mostAtOnce = 200 // conversations that change in one step
	mostOnPage = 20  // conversations on the page of a customer
)

var shares = []string{shareNothing, shareContact, shareSubject, shareAll}

func (a *Engine) checkBoxes() error {
	if a.config.Mail.Boxes == nil {
		return nil
	}
	b, m := a.config.Mail.Boxes, a.config.Mail
	c, o := b.Conversations, b.Others
	home := a.config.Circles[b.Resource]
	if m.Incoming == nil || home.Private == "" || home.Records[c.Resource] != c.Box {
		return fmt.Errorf("mailboxes need incoming email, and a private circle with their conversations")
	}
	if _, ok := m.Records[c.Resource]; !ok || m.Records[c.Resource].Party != "" {
		return fmt.Errorf("people write emails in conversations, so Mail.Records needs %s without a party", c.Resource)
	}
	type wanted struct {
		route, name, kind, ref string
		optional               bool
		class                  string
		values                 []string
	}
	list := []wanted{
		{b.Resource, b.Address, "string", "", false, "", nil}, {b.Resource, b.Share, "string", "", false, "", shares},
		{c.Resource, c.Box, "integer", b.Resource, false, "", nil}, {c.Resource, c.Subject, "string", "", false, "personal", nil}, {c.Resource, c.With, "string", "", true, "personal", nil},
		{c.Resource, c.Start, "string", "", true, "personal", nil}, {c.Resource, c.Last, "string", "", false, "", nil}, {c.Resource, c.State, "string", "", false, "", talkStates(a.resource(c.Resource).fieldOrNil(c.State))},
		{c.Resource, c.Until, "string", "", true, "", nil}, {c.Resource, c.Unread, "boolean", "", false, "", nil}, {c.Resource, c.Ours, "boolean", "", false, "", nil},
		{c.Resource, c.Share, "string", "", true, "", shares},
	}
	for _, x := range []wanted{{b.Resource, b.Signature, "string", "", true, "", nil}, {b.Resource, b.Seen, "string", "", true, "", nil}, {b.Resource, b.Problem, "string", "", true, "", nil},
		{c.Resource, c.Taker, "integer", a.config.IdentityResource, true, "", nil}, {c.Resource, c.About, "string", "", true, "", nil}} {
		if x.name != "" {
			list = append(list, x)
		}
	}
	for _, x := range list {
		r := a.resource(x.route)
		f := r.fieldOrNil(x.name)
		if f == nil || f.Type != x.kind || f.Ref != x.ref || f.Optional != x.optional || f.Managed || f.Private || f.personal() != (x.class != "") || f.Any != (x.name == c.About && x.name != "") || x.values != nil && !slices.Equal(f.Enum, x.values) {
			return fmt.Errorf("invalid field %q for mailboxes", x.name)
		}
	}
	for role, p := range a.config.Policies {
		if slices.Contains(p.Create, c.Resource) || slices.Contains(p.Edit, c.Resource) {
			return fmt.Errorf("role %s changes conversations by writing emails only", role)
		}
	}
	if e := a.checkCopies(); e != nil {
		return e
	}
	return a.checkKept("mailboxes", o.Resource, []wantedField{{o.Conversation, "integer", c.Resource, false, false, ""}, {o.Address, "string", "", false, false, "personal"}, {o.Name, "string", "", false, true, "personal"}})
}

// talkStates are the states of a conversation. The trash is optional.
func talkStates(f *Field) []string {
	if f != nil && len(f.Enum) == 3 {
		return []string{talkOpen, talkDone, talkTrash}
	}
	return []string{talkOpen, talkDone}
}

// post gives the parts of the mailboxes their keys in stored records.
type post struct {
	*Boxes
	m                                                                                 *mailing
	full                                                                              *Engine
	boxes, talks, others                                                              *Resource
	address, share, signature                                                         string
	box, subject, with, start, last, state, until, unread, ours, shared, taker, about string
	of, outside, name                                                                 string
	trash                                                                             bool // deleted conversations stay in a bin
}

func (a *Engine) post() *post {
	m := a.mailing()
	if m == nil || m.Boxes == nil {
		return nil
	}
	b, c, o := m.Boxes, m.Boxes.Conversations, m.Boxes.Others
	p := &post{Boxes: b, m: m, full: m.full, boxes: m.full.resource(b.Resource), talks: m.full.resource(c.Resource), others: m.full.resource(o.Resource)}
	k := func(r *Resource, name string) string {
		if f := r.fieldOrNil(name); f != nil {
			return f.Key
		}
		return ""
	}
	p.address, p.share, p.signature = k(p.boxes, b.Address), k(p.boxes, b.Share), k(p.boxes, b.Signature)
	p.box, p.subject, p.with, p.start, p.last, p.state = k(p.talks, c.Box), k(p.talks, c.Subject), k(p.talks, c.With), k(p.talks, c.Start), k(p.talks, c.Last), k(p.talks, c.State)
	p.until, p.unread, p.ours, p.shared, p.taker, p.about = k(p.talks, c.Until), k(p.talks, c.Unread), k(p.talks, c.Ours), k(p.talks, c.Share), k(p.talks, c.Taker), k(p.talks, c.About)
	p.trash = len(p.talks.field(c.State).Enum) == 3
	p.of, p.outside, p.name = k(p.others, o.Conversation), k(p.others, o.Address), k(p.others, o.Name)
	return p
}

// isTalk tells whether a list holds the conversations of mailboxes.
func (a *Engine) isTalk(route string) bool {
	m := a.config.Mail
	return m != nil && m.Boxes != nil && m.Boxes.Conversations.Resource == route
}

// inBox tells whether the caller is a member of the mailbox of a conversation.
// An administrator who is not has no business in it either.
func (p *post) inBox(a *Engine, x Row) bool {
	return x != nil && a.member(&p.full.state, p.Resource, num(x[p.box]), a.actor.User)
}

// level says what others see of a conversation.
func (p *post) level(x Row) string {
	if x != nil && x[p.state] == talkTrash {
		return shareNothing // What somebody deleted is for the mailbox itself.
	}
	if own := argString(x, p.shared); own != "" {
		return own
	}
	return argString(p.full.state.find(p.Resource, num(x[p.box])), p.share)
}

// knows tells whether the caller works with the addresses of people outside.
func (m *mailing) knows(a *Engine) bool {
	return a.policy == nil || slices.Contains(a.actor.Purposes, m.r.field(m.Emails.To).Privacy.Purpose)
}

// readsMail tells whether the caller reads the emails about a record. A
// conversation is read by the members of its mailbox, and by colleagues it is
// shared with.
func (a *Engine) readsMail(route string, id int) bool {
	if !a.isTalk(route) {
		return a.reads(route, id)
	}
	p := a.post()
	x := p.full.state.find(route, id)
	return x != nil && (p.inBox(a, x) || p.level(x) == shareAll && p.m.knows(a))
}

// sealedMail tells whether a record belongs to a conversation that stays closed
// for the caller. That goes for administrators too: they set up a mailbox, and
// read it only once somebody made them a member, which everybody in it sees.
func (a *Engine) sealedMail(r Resource, x Row, short bool) bool {
	m := a.config.Mail
	if m != nil && m.Boxes != nil && m.Boxes.Copies != nil && r.Route == m.Boxes.Copies.Resource {
		return true // Where somebody keeps their emails is nobody else's business.
	}
	if m == nil || m.Boxes == nil || r.Route != m.Boxes.Conversations.Resource && r.Route != m.Boxes.Others.Resource {
		return false
	}
	id := num(x[r.prefix()+"_id"])
	if r.Route == m.Boxes.Others.Resource {
		id = num(x[m.Boxes.Others.Conversation])
	}
	if short {
		if id = num(x["id"]); r.Route == m.Boxes.Others.Resource {
			id = num(x[r.field(m.Boxes.Others.Conversation).Key])
		}
	}
	p := a.post()
	y := p.full.state.find(p.talks.Route, id)
	return y == nil || !p.inBox(a, y) && p.level(y) != shareAll
}

// copiesRoute is the list that says where emails are elsewhere, if there is one.
func (a *Engine) copiesRoute() string {
	if m := a.config.Mail; m != nil && m.Boxes != nil && m.Boxes.Copies != nil {
		return m.Boxes.Copies.Resource
	}
	return ""
}

// isCopies tells whether a field says where an email is elsewhere. Everything it
// says is about what somebody does with their emails.
func (a *Engine) isCopies(f Field) bool {
	name := a.copiesRoute()
	if name == "" {
		return false
	}
	r := a.main().resource(name)
	return r != nil && r.fieldOrNil(f.Name) != nil && f.Name != r.prefix()+"_id" && f.Name != r.prefix()+"_version"
}

// closed tells whether a field holds what people wrote in a mailbox. Lists,
// searches and files leave it out for an administrator as well. The pages of a
// mailbox read it by themselves, for the people in it.
func (a *Engine) closed(f Field) bool {
	m := a.config.Mail
	if a.policy != nil || m == nil || m.Boxes == nil {
		return false
	}
	if a.isCopies(f) {
		return true
	}
	if !f.personal() {
		return false
	}
	list := []string{m.Boxes.Conversations.Resource, m.Boxes.Others.Resource}
	for _, route := range list {
		if strings.HasPrefix(f.Name, a.resource(route).prefix()+"_") {
			return true
		}
	}
	return false
}

// setsBox keeps the address of a mailbox to administrators. Whoever could
// change it would get the emails of somebody else. Only somebody in the mailbox
// lets colleagues see more of it, so not even an administrator from outside.
func (a *Engine) setsBox(s *State, r Resource, id int, in Row) error {
	m := a.config.Mail
	if m == nil || m.Boxes == nil || r.Route != m.Boxes.Resource {
		return nil
	}
	if share, ok := in[m.Boxes.Share].(string); ok && id > 0 {
		was := argString(s.find(r.Route, id), r.field(m.Boxes.Share).Key)
		if slices.Index(shares, share) > slices.Index(shares, was) && !a.member(s, r.Route, id, a.actor.User) {
			return refused{forbidden, "Only somebody in this mailbox can let colleagues see more of it"}
		}
	}
	// What a role writes runs on the full workspace, so only its name is left.
	if _, limited := a.config.Policies[a.actor.Role]; limited {
		for _, name := range []string{m.Boxes.Address, m.Boxes.Seen, m.Boxes.Problem, a.config.Circles[r.Route].Private} {
			if in[name] != nil || id == 0 {
				return fmt.Errorf("an administrator sets up mailboxes and their addresses")
			}
		}
	}
	// A second mailbox with the address of somebody would get a copy of all they
	// receive.
	if address := strings.TrimSpace(argString(in, m.Boxes.Address)); address != "" {
		key := r.field(m.Boxes.Address).Key
		for _, x := range s.all(r.Route) {
			if num(x["id"]) != id && strings.EqualFold(strings.TrimSpace(argString(x, key)), address) {
				return fmt.Errorf("another mailbox has this address")
			}
		}
	}
	return nil
}

// boxChanged is what the message to the people of a mailbox is signed with, so
// that whoever caused it cannot take it back.
const boxChanged = "Mailbox"

var shareWords = map[string]string{shareNothing: "nothing", shareContact: "that there was contact", shareSubject: "the subjects as well", shareAll: "everything"}

// tellsBox lets the people in a mailbox know when somebody else opens it to
// more eyes: a new member, what colleagues see, another address, or another person who
// looks after it.
func (a *Engine) tellsBox(s *State, r Resource, before, x Row, create bool) error {
	m, t := a.config.Mail, a.talk()
	if m == nil || m.Boxes == nil || t == nil || s.draft != "" {
		return nil
	}
	c := a.config.Circles[m.Boxes.Resource]
	who := cmp.Or(a.named(a.actor.User), a.actor.Login, "The system")
	box, text := num(x["id"]), ""
	switch r.Route {
	case c.Members:
		of, person := r.field(c.Of).Key, r.field(c.Who).Key
		in, was := c.belongs(&r, x), !create && c.belongs(&r, before)
		if in && was && before[of] == x[of] && before[person] == x[person] || !in && !was {
			return nil
		}
		added := num(x[person])
		box = num(x[of])
		if !in {
			text = who + " took " + a.named(added) + " out of this mailbox."
			break
		}
		text = who + " let " + a.named(added) + " in, who now reads everything in this mailbox."
		if added == a.actor.User {
			text = who + " joined, and now reads everything in this mailbox."
		}
	case m.Boxes.Resource:
		share, address := r.field(m.Boxes.Share).Key, r.field(m.Boxes.Address).Key
		if create {
			return nil
		}
		if before[share] != x[share] {
			text = who + " changed what colleagues see of this mailbox: " + shareWords[argString(x, share)] + ". Before, it was " + shareWords[argString(before, share)] + "."
		}
		if before[address] != x[address] {
			text = strings.TrimSpace(text + " " + who + " changed the address of this mailbox.")
		}
		if keeper := r.field(a.config.Keepers[r.Route].Person); keeper != nil && before[keeper.Key] != x[keeper.Key] {
			// Whoever looks after it decides about its settings from now on.
			next := "an administrator"
			if user := num(x[keeper.Key]); user > 0 {
				next = a.named(user)
			}
			text = strings.TrimSpace(text + " " + who + " changed who looks after this mailbox: " + next + ".")
		}
	}
	if text == "" {
		return nil
	}
	members := a.main().resource(c.Members)
	var told []int
	for _, y := range s.where(c.Members, members.field(c.Of).Key, float64(box)) {
		if user := num(y[members.field(c.Who).Key]); c.belongs(members, y) && user != a.actor.User {
			told = append(told, user)
		}
	}
	// It is written down even when nobody is left in the mailbox to hear it.
	about := joinRecord(m.Boxes.Resource, box)
	id, e := t.write(a, s, a.actor.User, about, text, boxChanged, 0)
	for _, user := range told {
		if e == nil {
			e = t.hear(s, user, about, id-1, false)
		}
	}
	return e
}

// letterBox is the mailbox an email about a record leaves from, if any.
func (p *post) letterBox(route string, id int) Row {
	if p == nil || route != p.talks.Route {
		return nil
	}
	x := p.full.state.find(route, id)
	return p.full.state.find(p.Resource, num(x[p.box]))
}
func (p *post) sender(box Row) recipient {
	name := p.boxes.prefix() + "_name"
	if f := p.boxes.fieldOrNil(name); f != nil {
		name = argString(box, f.Key)
	} else {
		name = ""
	}
	return recipient{name, argString(box, p.address)}
}

// boxesOf are the mailboxes an email from outside arrived in.
func (p *post) boxesOf(x *received) []Row {
	if p == nil {
		return nil
	}
	reached := map[string]bool{}
	list, _ := addresses(x.to + "," + x.copy)
	for _, y := range list {
		reached[strings.ToLower(y.Address)] = true
	}
	for _, y := range x.reached {
		reached[strings.ToLower(y)] = true
	}
	var out []Row
	for _, box := range p.full.state.all(p.Resource) {
		if address := strings.ToLower(argString(box, p.address)); address != "" && reached[address] {
			out = append(out, box)
		}
	}
	return out
}

// goesOn finds the conversation in a mailbox that an email continues.
func (p *post) goesOn(box int, x *received) int {
	m := p.m
	within := func(y Row) int {
		if y == nil {
			return 0
		}
		route, id := splitRecord(y[m.about])
		if route != p.talks.Route {
			return 0
		}
		if z := p.full.state.find(route, id); z == nil || num(z[p.box]) != box {
			return 0
		}
		return id
	}
	for _, ref := range x.refs {
		for _, y := range append([]Row{m.ownEmail(ref)}, m.full.state.where(m.r.Route, m.key, ref)...) {
			if id := within(y); id > 0 {
				return id
			}
		}
	}
	return 0
}

// holds finds an email that a mailbox has already.
func (p *post) holds(box int, key string) Row {
	m := p.m
	for _, y := range append([]Row{m.ownEmail(key)}, m.full.state.where(m.r.Route, m.key, key)...) {
		if y == nil {
			continue
		}
		if route, id := splitRecord(y[m.about]); route == p.talks.Route && num(p.full.state.find(route, id)[p.box]) == box {
			return y
		}
	}
	return nil
}

// opens starts a conversation in a mailbox.
func (p *post) opens(s *State, box int, subject string, at time.Time) (int, error) {
	c := p.Conversations
	in := Row{c.Box: float64(box), c.Subject: cut(cmp.Or(bareSubject(subject), "(no subject)"), p.talks.field(c.Subject).Limit), c.Last: at.UTC().Format(momentText), c.State: talkOpen, c.Unread: false, c.Ours: false}
	x, e := p.full.applyDocument(s, *p.talks, 0, in, true, keptAction)
	return num(x["id"]), e
}

// bareSubject leaves out what mail programs put in front of an answer.
func bareSubject(v string) string {
	v = strings.TrimSpace(v)
	for {
		front, rest, ok := strings.Cut(v, ":")
		if !ok || !slices.Contains([]string{"re", "aw", "fw", "fwd", "wg", "sv", "vs", "antw", "tr", "rv"}, strings.ToLower(strings.TrimSpace(front))) {
			return v
		}
		v = strings.TrimSpace(rest)
	}
}

// said brings a conversation up to date with an email that joined it.
func (p *post) said(s *State, id int, ours bool, people []*mail.Address, text string, at time.Time) error {
	x := s.edit(p.talks.Route, id)
	own := strings.ToLower(argString(s.find(p.Resource, num(x[p.box])), p.address))
	known := map[string]Row{}
	for _, y := range s.where(p.others.Route, p.of, float64(id)) {
		known[argString(y, p.outside)] = y
	}
	for _, y := range people {
		address := strings.ToLower(y.Address)
		if address == own || len(known) >= 100 {
			continue
		}
		if z := known[address]; z != nil {
			if z[p.name] == nil && y.Name != "" {
				z = s.edit(p.others.Route, num(z["id"]))
				z[p.name], z["version"] = cut(y.Name, p.others.field(p.Others.Name).Limit), float64(num(z["version"])+1)
			}
			continue
		}
		in := Row{p.Others.Conversation: float64(id), p.Others.Address: address}
		if y.Name != "" {
			in[p.Others.Name] = cut(y.Name, p.others.field(p.Others.Name).Limit)
		}
		z, e := p.full.applyOperation(s, *p.others, 0, in, false, keptAction)
		if e != nil {
			return e
		}
		known[address] = z
	}
	// Colleagues are named only when nobody from outside takes part.
	inside := map[string]bool{}
	for _, y := range s.all(p.Resource) {
		inside[strings.ToLower(argString(y, p.address))] = true
	}
	names, colleagues := []string{}, []string{}
	for _, y := range s.where(p.others.Route, p.of, float64(id)) {
		if name := cmp.Or(argString(y, p.name), argString(y, p.outside)); inside[argString(y, p.outside)] {
			colleagues = append(colleagues, name)
		} else {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		names = colleagues
	}
	x = s.edit(p.talks.Route, id)
	if len(names) > 0 {
		x[p.with] = cut(strings.Join(names, ", "), cmp.Or(p.talks.field(p.Conversations.With).Limit, 300))
	}
	if stamp := at.UTC().Format(momentText); stamp >= argString(x, p.last) || x[p.start] == nil {
		// An older email that is fetched late does not become the latest.
		x[p.last], x[p.ours] = stamp, ours
		if ours && argString(x, p.until) <= p.full.now().UTC().Format(momentText) {
			delete(x, p.until) // It came back, and now it has an answer.
		}
		if start := cut(strings.Join(strings.Fields(text), " "), cmp.Or(p.talks.field(p.Conversations.Start).Limit, 200)); start != "" {
			x[p.start] = start
		}
	}
	x["version"] = float64(num(x["version"]) + 1)
	return nil
}

// boxed lets a mailbox take an email. Sent tells that it left from there, by
// another program.
func (a *Engine) boxed(box Row, x *received, sent bool, then func(p *post, s *State, y Row) error) (Row, error) {
	p := a.post()
	id := num(box["id"])
	if y := p.holds(id, x.key); y != nil {
		return Row{"about": y[p.m.about], "opened": false, "repeated": true}, nil
	}
	at := p.goesOn(id, x)
	of := wrote{box: id, sent: sent || p.fromBox(box, x.from), fetched: true, then: then}
	if at > 0 {
		of.route, of.id = p.talks.Route, at
	}
	return a.take(p.m, x, of)
}

// fresh marks what came in as unread and opens the conversation again.
func (p *post) fresh(s *State, id int) {
	x := s.edit(p.talks.Route, id)
	x[p.unread], x[p.state] = true, talkOpen
	delete(x, p.until)
}

// seen marks all emails of a conversation as read.
func (p *post) seen(s *State, id int) {
	m := p.m
	for _, y := range slices.Clone(s.where(m.r.Route, m.about, joinRecord(p.talks.Route, id))) {
		if y[m.status] == mailReceived {
			z := s.edit(m.r.Route, num(y["id"]))
			z[m.status], z["version"] = mailRead, float64(num(z["version"])+1)
			p.wish(s, num(y["id"]), wishRead)
		}
	}
	s.edit(p.talks.Route, id)[p.unread] = false
}

// reopens marks the last email from outside as unread, so that it is so in
// every program.
func (p *post) reopens(s *State, id int) {
	list := s.where(p.m.r.Route, p.m.about, joinRecord(p.talks.Route, id))
	if n := p.latest(list); n > 0 && p.copyOf(s, n) != nil {
		y := s.edit(p.m.r.Route, n)
		y[p.m.status], y["version"] = mailReceived, float64(num(y["version"])+1)
		p.wish(s, n, wishUnread)
	}
}

// boxChange changes conversations the caller has in their mailboxes.
func (a *Engine) boxChange(form url.Values) (Row, error) {
	p := a.post()
	if p == nil || a.actor.User <= 0 {
		return nil, forbidden
	}
	var ids []int
	for _, v := range slices.Concat(form["id"], form["rows"]) {
		for part := range strings.SplitSeq(v, ",") {
			if n := parseID(part); n > 0 && !slices.Contains(ids, n) {
				ids = append(ids, n)
			}
		}
	}
	if len(ids) == 0 || len(ids) > mostAtOnce {
		return nil, fmt.Errorf("choose 1 to %d conversations", mostAtOnce)
	}
	do := form.Get("do")
	until, taker, share, about := "", 0, form.Get("share"), form.Get("about")
	switch do {
	case "done", "open", "read", "unread", "leave":
	case "trash":
		if !p.trash {
			return nil, forbidden
		}
	case "later":
		at, e := a.wakes(form.Get("until"))
		if e != nil {
			return nil, e
		}
		until = at
	case "take":
		if p.taker == "" {
			return nil, forbidden
		}
		if taker = a.actor.User; form.Get("person") != "" {
			taker = parseID(form.Get("person"))
		}
	case "share":
		if share != "" && !slices.Contains(shares, share) {
			return nil, fmt.Errorf("choose what colleagues see")
		}
	case "link":
		if p.about == "" {
			return nil, forbidden
		}
		if about != "" {
			if about = argString(Row{"to": a.recordLink(about)}, "to"); about == "" {
				return nil, missing
			}
			if to, n := splitRecord(about); !a.reads(to, n) || a.isTalk(to) {
				return nil, missing
			}
		}
	default:
		return nil, fmt.Errorf("unknown step %q", do)
	}
	s := p.full.state.clone()
	for _, id := range ids {
		x := s.find(p.talks.Route, id)
		if !p.inBox(a, x) {
			return nil, missing
		}
		if taker > 0 && !a.member(&s, p.Resource, num(x[p.box]), taker) {
			return nil, fmt.Errorf("choose somebody who is in this mailbox")
		}
		x = s.edit(p.talks.Route, id)
		state := argString(x, p.state)
		switch do {
		case "trash":
			x[p.state] = talkTrash
			delete(x, p.until)
			p.seen(&s, id)
		case "done":
			x[p.state] = talkDone
			delete(x, p.until)
			p.seen(&s, id)
		case "open":
			x[p.state] = talkOpen
			delete(x, p.until)
		case "later":
			x[p.state], x[p.until] = talkOpen, until
			p.seen(&s, id)
		case "read":
			if x[p.unread] != true {
				continue
			}
			p.seen(&s, id)
		case "unread":
			x[p.unread] = true
			p.reopens(&s, id)
		case "take":
			x[p.taker] = float64(taker)
		case "leave":
			delete(x, p.taker)
		case "share":
			if x[p.shared] = share; share == "" {
				delete(x, p.shared)
			}
		case "link":
			if x[p.about] = about; about == "" {
				delete(x, p.about)
			}
		}
		x = s.edit(p.talks.Route, id)
		x["version"] = float64(num(x["version"]) + 1)
		p.follows(&s, id, state, argString(x, p.state))
	}
	if e := a.main().commit(s); e != nil {
		return nil, e
	}
	return Row{"count": len(ids), "until": until}, nil
}

// wakes reads until when a conversation is put off: a few names, a day, or a
// day and a time where the company is.
func (a *Engine) wakes(v string) (string, error) {
	now := a.now().In(a.location())
	morning := func(days int) time.Time {
		return time.Date(now.Year(), now.Month(), now.Day()+days, 8, 0, 0, 0, now.Location())
	}
	var at time.Time
	switch v {
	case "today":
		at = now.Add(3 * time.Hour).Truncate(time.Hour)
	case "tomorrow":
		at = morning(1)
	case "week":
		at = morning(cmp.Or((8-int(now.Weekday()))%7, 7))
	default:
		var e error
		if at, e = time.ParseInLocation("2006-01-02T15:04", v, now.Location()); e != nil {
			if at, e = time.ParseInLocation(time.DateOnly, v, now.Location()); e != nil {
				return "", fmt.Errorf("choose a day")
			}
			at = at.Add(8 * time.Hour)
		}
	}
	if !at.After(now) || at.After(now.AddDate(2, 0, 0)) {
		return "", fmt.Errorf("choose a time in the next two years")
	}
	return at.UTC().Format(momentText), nil
}

// mailboxes lists the mailboxes of the caller, with what waits in each.
func (a *Engine) mailboxes() []Row {
	p := a.post()
	out := []Row{}
	if p == nil || a.actor.User <= 0 {
		return out
	}
	c := a.config.Circles[p.Resource]
	people := p.full.resource(c.Members)
	of, who := people.field(c.Of).Key, people.field(c.Who).Key
	mine := map[int]bool{}
	for _, x := range p.full.state.where(c.Members, who, float64(a.actor.User)) {
		if c.belongs(people, x) {
			mine[num(x[of])] = true
		}
	}
	unread := map[int]int{}
	now := a.now().UTC().Format(momentText)
	if h := p.full.state.distant(p.talks.Route); h != nil && len(mine) > 0 {
		var args []any
		bind := func(v any) string { args = append(args, v); return "$" + fmt.Sprint(len(args)) }
		box := "t." + quoted(p.Conversations.Box)
		where := p.among(slices.Sorted(maps.Keys(mine)), "open", now, 0, bind) + " AND t." + quoted(p.Conversations.Unread)
		h.ask("SELECT concat("+box+",' ',count(*)) AS body FROM "+h.a.db.schema+quoted(p.talks.Table)+" t WHERE "+where+" GROUP BY "+box, args, func(raw []byte) error {
			id, n, _ := strings.Cut(string(raw), " ")
			unread[parseID(id)] = parseID(n)
			return nil
		})
	} else {
		for _, x := range p.full.state.where(p.talks.Route, p.unread, true) {
			if box := num(x[p.box]); mine[box] && p.shows(x, "open", now, 0) {
				unread[box]++
			}
		}
	}
	for _, box := range p.full.state.all(p.Resource) {
		id := num(box["id"])
		if !mine[id] {
			continue
		}
		members := []Row{}
		for _, x := range p.full.state.where(c.Members, of, float64(id)) {
			if c.belongs(people, x) {
				members = append(members, Row{"id": x[who], "name": a.named(num(x[who]))})
			}
		}
		from := p.sender(box)
		out = append(out, Row{"id": id, "name": from.name, "address": from.address, "unread": float64(unread[id]), "members": members, "team": len(members) > 1, "share": box[p.share], "problem": p.kept(box, p.Problem)})
	}
	return out
}

// contacted is what a page shows of the conversations with a customer or a
// person, or of those linked to another record. It counts no conversation that
// a mailbox keeps to itself.
func (a *Engine) contacted(route string, id int) Row {
	p := a.post()
	if p == nil || a.isTalk(route) || !a.reads(route, id) {
		return nil
	}
	found := map[int]Row{}
	take := func(x Row) {
		if x != nil && x[p.state] != talkTrash && (p.inBox(a, x) || p.level(x) != shareNothing) {
			found[num(x["id"])] = x
		}
	}
	if p.about != "" {
		for _, x := range p.full.state.where(p.talks.Route, p.about, joinRecord(route, id)) {
			take(x)
		}
	}
	for _, address := range p.m.addressesOf(route, id) {
		for _, y := range p.full.state.where(p.others.Route, p.outside, strings.ToLower(address)) {
			take(p.full.state.find(p.talks.Route, num(y[p.of])))
		}
	}
	list := make([]Row, 0, len(found))
	for _, x := range found {
		list = append(list, x)
	}
	slices.SortFunc(list, func(x, y Row) int {
		return cmp.Or(cmp.Compare(argString(y, p.last), argString(x, p.last)), num(y["id"])-num(x["id"]))
	})
	knows := p.m.knows(a)
	items := []Row{}
	for _, x := range list[:min(len(list), mostOnPage)] {
		n := num(x["id"])
		inside, level := p.inBox(a, x), p.level(x)
		item := Row{"id": n, "inside": inside, "level": level, "at": argString(x, p.last), "box": p.sender(p.letterBox(p.talks.Route, n)).name, "ours": x[p.ours], "with": "", "subject": "", "start": "", "open": false}
		if inside || knows {
			item["with"] = argString(x, p.with)
		}
		if inside || knows && (level == shareSubject || level == shareAll) {
			item["subject"] = argString(x, p.subject)
		}
		if inside || knows && level == shareAll {
			item["start"], item["open"] = argString(x, p.start), true
		}
		items = append(items, item)
	}
	return Row{"count": len(list), "items": items, "may": a.mayMail(p.talks.Route)}
}

// addressesOf are the addresses of a customer or supplier and of the people
// there, or of one person.
func (m *mailing) addressesOf(route string, id int) []string {
	var out []string
	x, r := m.full.state.find(route, id), m.full.resource(route)
	if f := r.fieldOrNil(m.Addresses[route]); f != nil && argString(x, f.Key) != "" {
		out = append(out, argString(x, f.Key))
	}
	if p := m.People; p != nil {
		people := m.full.resource(p.Resource)
		key := people.field(p.Address).Key
		if route == p.Resource {
			out = append(out, argString(x, key))
		} else if link := p.Parties[route]; link != "" {
			for _, y := range m.full.state.where(p.Resource, people.field(link).Key, float64(id)) {
				out = append(out, argString(y, key))
			}
		}
	}
	return slices.DeleteFunc(out, func(v string) bool { return v == "" })
}

// draft is a new email from a mailbox, or an answer in a conversation.
func (a *Engine) draft(box int, to string) Row {
	p := a.post()
	if p == nil || !a.mayMail(p.talks.Route) {
		return nil
	}
	var chosen Row
	list := a.mailboxes()
	for _, x := range list {
		if chosen == nil || x["id"] == box || box == 0 && chosen["team"] == true && x["team"] == false {
			chosen = x
		}
	}
	if chosen == nil {
		return nil
	}
	for _, x := range list {
		y, _, _ := a.leavesBy(p.full.state.find(p.Resource, num(x["id"])))
		x["only"] = y != nil && !y.Send
	}
	if found, e := addresses(to); e != nil || len(found) > maxRecipients {
		to = ""
	} else {
		to = joinAddresses(found)
	}
	at := p.full.state.find(p.Resource, chosen["id"].(int))
	signed, leaves, e := a.leavesBy(at)
	return Row{"box": chosen["id"], "boxes": list, "to": to, "from": p.sender(at).String(), "signature": argString(at, p.signature), "ready": leaves && e == nil, "only": signed != nil && !signed.Send, "hold": int(mailHold / time.Second)}
}

// replies fills in an answer to a conversation.
func (a *Engine) replies(out Row, id int) {
	p := a.post()
	x := p.full.state.find(p.talks.Route, id)
	box := p.letterBox(p.talks.Route, id)
	own := strings.ToLower(argString(box, p.address))
	out["from"], out["subject"], out["number"] = p.sender(box).String(), "Re: "+argString(x, p.subject), ""
	if out["body"] == "" && argString(box, p.signature) != "" {
		out["body"] = "\n\n" + argString(box, p.signature)
	}
	m := p.m
	list := m.full.state.where(m.r.Route, m.about, joinRecord(p.talks.Route, id))
	for _, y := range slices.Backward(list) {
		status := argString(y, m.status)
		if status == mailCanceled {
			continue
		}
		var to, all []*mail.Address
		keep := func(list []*mail.Address, text string) []*mail.Address {
			found, _ := addresses(text)
			for _, z := range found {
				if !strings.EqualFold(z.Address, own) && !slices.ContainsFunc(slices.Concat(to, all), func(w *mail.Address) bool { return strings.EqualFold(w.Address, z.Address) }) {
					list = append(list, z)
				}
			}
			return list
		}
		if status == mailReceived || status == mailRead {
			to = keep(to, argString(y, m.from))
			all = keep(all, argString(y, m.to)+","+argString(y, m.copy))
		} else {
			to = keep(to, argString(y, m.to))
			all = keep(all, argString(y, m.copy))
		}
		if len(to) == 0 {
			continue
		}
		out["to"], out["copy"] = joinAddresses(to), joinAddresses(all)
		return
	}
}

// conversation is one conversation as a page shows it, to the members of its
// mailbox and to colleagues it is shared with.
func (a *Engine) conversation(id int) Row {
	p := a.post()
	if p == nil || !a.readsMail(p.talks.Route, id) {
		return nil
	}
	x := p.full.state.find(p.talks.Route, id)
	box := p.letterBox(p.talks.Route, id)
	people := []Row{}
	for _, y := range p.full.state.where(p.others.Route, p.of, float64(id)) {
		address := argString(y, p.outside)
		item := Row{"name": cmp.Or(argString(y, p.name), address), "address": address, "person": nil, "party": nil}
		person, party := p.m.knownSender(address)
		if person != nil && a.reads(p.m.People.Resource, num(person["id"])) {
			item["person"] = a.pointTo(p.m.People.Resource, num(person["id"]))
		}
		if party.resource != nil && a.reads(party.resource.Route, num(party.row["id"])) {
			item["party"] = a.pointTo(party.resource.Route, num(party.row["id"]))
		}
		people = append(people, item)
	}
	out := Row{"id": id, "inside": p.inBox(a, x), "subject": argString(x, p.subject), "with": argString(x, p.with), "state": x[p.state], "until": "", "unread": x[p.unread], "ours": x[p.ours],
		"box": Row{"id": box["id"], "name": p.sender(box).name, "address": argString(box, p.address)}, "own": argString(x, p.shared), "level": p.level(x), "standard": argString(box, p.share), "taker": nil, "about": nil, "people": people}
	if until := argString(x, p.until); until > a.now().UTC().Format(momentText) {
		out["until"] = until
	}
	if n := num(x[p.taker]); p.taker != "" && n > 0 {
		out["taker"] = Row{"id": n, "name": a.named(n)}
	}
	if to, n := splitRecord(x[p.about]); p.about != "" && a.reads(to, n) {
		out["about"] = a.pointTo(to, n)
	}
	return out
}
func (a *Engine) pointTo(route string, id int) Row {
	r := a.resource(route)
	return Row{"route": route, "id": id, "title": a.readTitle(*r, a.state.find(route, id)), "number": numberOf(r, id), "noun": r.noun(), "href": a.recordPath(route, id)}
}

// forget clears the conversations about a record and those with an address.
func (p *post) forget(s *State, about, address string) {
	gone := map[int]bool{}
	if p.about != "" {
		for _, x := range s.where(p.talks.Route, p.about, about) {
			gone[num(x["id"])] = true
		}
	}
	if address != "" {
		for _, x := range slices.Clone(s.where(p.others.Route, p.outside, address)) {
			gone[num(x[p.of])] = true
			y := s.edit(p.others.Route, num(x["id"]))
			y[p.outside], y["version"] = erasedMail, float64(num(y["version"])+1)
			delete(y, p.name)
		}
	}
	for id := range gone {
		x := s.edit(p.talks.Route, id)
		x[p.subject], x["version"] = erasedMail, float64(num(x["version"])+1)
		delete(x, p.with)
		delete(x, p.start)
	}
}

// talkViews are the parts of a mailbox: what waits for us, what comes back
// later, what waits for others, what one has taken, what is done, all, and what
// somebody deleted.
var talkViews = []string{"open", "later", "waiting", "mine", "done", "all", "trash"}

func (p *post) shows(x Row, view, now string, user int) bool {
	open, until, ours := x[p.state] == talkOpen, argString(x, p.until), x[p.ours] == true
	switch view {
	case "open":
		return open && (until == "" && !ours || until != "" && until <= now)
	case "later":
		return open && until > now
	case "waiting":
		return open && until == "" && ours
	case "mine":
		return open && num(x[p.taker]) == user
	case "done":
		return x[p.state] == talkDone
	case "trash":
		return x[p.state] == talkTrash
	}
	return x[p.state] != talkTrash
}

// among is the condition of a view for the database.
func (p *post) among(boxes []int, view, now string, user int, bind func(any) string) string {
	c := p.Conversations
	col := func(name string) string { return "t." + quoted(name) }
	list := make([]string, len(boxes))
	for i, id := range boxes {
		list[i] = fmt.Sprint(id)
	}
	where := col(c.Box) + " IN (" + strings.Join(list, ",") + ")"
	open, until, ours := col(c.State)+"='"+talkOpen+"'", "COALESCE("+col(c.Until)+",'')", col(c.Ours)
	switch view {
	case "open":
		where += " AND " + open + " AND (" + until + "='' AND NOT " + ours + " OR " + until + "<>'' AND " + until + "<=" + bind(now) + ")"
	case "later":
		where += " AND " + open + " AND " + until + ">" + bind(now)
	case "waiting":
		where += " AND " + open + " AND " + until + "='' AND " + ours
	case "mine":
		where += " AND " + open + " AND " + col(c.Taker) + "=" + bind(user)
	case "done":
		where += " AND " + col(c.State) + "='" + talkDone + "'"
	case "trash":
		where += " AND " + col(c.State) + "='" + talkTrash + "'"
	default:
		where += " AND " + col(c.State) + "<>'" + talkTrash + "'"
	}
	return where
}

// chooses reads which mailboxes and which part a page asks for. Without a
// mailbox it is all of the caller.
func (a *Engine) chooses(box int, view string) ([]int, string) {
	p := a.post()
	if !slices.Contains(talkViews, view) || view == "mine" && p.taker == "" {
		view = talkViews[0]
	}
	var boxes []int
	for _, x := range a.mailboxes() {
		if id := x["id"].(int); box == 0 || id == box {
			boxes = append(boxes, id)
		}
	}
	return boxes, view
}

// later is the order of a list: the newest first. What was put off goes by the
// time it comes back.
func (p *post) newer(view string) func(x, y Row) int {
	if view == "later" {
		return func(x, y Row) int {
			return cmp.Or(cmp.Compare(argString(x, p.until), argString(y, p.until)), num(y["id"])-num(x["id"]))
		}
	}
	return func(x, y Row) int {
		return cmp.Or(cmp.Compare(argString(y, p.last), argString(x, p.last)), num(y["id"])-num(x["id"]))
	}
}

// talksIn lists the conversations in the caller's mailboxes from a place on.
func (a *Engine) talksIn(box int, view string, from, size int) []Row {
	p := a.post()
	if p == nil {
		return nil
	}
	boxes, view := a.chooses(box, view)
	if len(boxes) == 0 {
		return nil
	}
	now := a.now().UTC().Format(momentText)
	if h := p.full.state.distant(p.talks.Route); h != nil {
		var args []any
		bind := func(v any) string { args = append(args, v); return "$" + fmt.Sprint(len(args)) }
		key, dir := "t."+quoted(p.Conversations.Last), " DESC"
		if view == "later" {
			key, dir = "t."+quoted(p.Conversations.Until), ""
		}
		// Each mailbox gives its first ones by its index, however many it has.
		first := make([]string, len(boxes))
		for i, n := range boxes {
			first[i] = "(SELECT " + key + " AS at," + h.id() + " AS id FROM " + h.a.db.schema + quoted(p.talks.Table) + " t WHERE " + p.among([]int{n}, view, now, a.actor.User, bind) + fmt.Sprintf(" ORDER BY %s%s,%s DESC LIMIT %d)", key, dir, h.id(), from+size)
		}
		return h.read(h.id()+" IN (SELECT id FROM ("+strings.Join(first, " UNION ALL ")+fmt.Sprintf(") f ORDER BY at%s,id DESC LIMIT %d OFFSET %d) ORDER BY %s%s,%s DESC", dir, size, from, key, dir, h.id()), args...)
	}
	var out []Row
	for _, id := range boxes {
		for _, x := range p.full.state.where(p.talks.Route, p.box, float64(id)) {
			if p.shows(x, view, now, a.actor.User) {
				out = append(out, x)
			}
		}
	}
	slices.SortFunc(out, p.newer(view))
	return out[min(from, len(out)):min(from+size, len(out))]
}

// inBoxes is one page of a mailbox.
func (v *view) inBoxes(box int, scope string) Row {
	a := v.a
	p := a.post()
	if p == nil {
		return nil
	}
	const size = 50
	at := max(1, parseID(v.args.Get("page")))
	list := a.talksIn(box, scope, (at-1)*size, size+1)
	out := Row{"prev": "", "next": ""}
	if at > 1 {
		out["prev"] = v.url("page", fmt.Sprint(at-1))
	}
	if len(list) > size {
		out["next"] = v.url("page", fmt.Sprint(at+1))
		list = list[:size]
	}
	now := a.now().UTC().Format(momentText)
	items, failed := []Row{}, p.failed(list)
	for _, x := range list {
		id := num(x["id"])
		item := Row{"id": id, "subject": argString(x, p.subject), "with": argString(x, p.with), "start": argString(x, p.start), "at": argString(x, p.last), "unread": x[p.unread], "ours": x[p.ours], "done": x[p.state] == talkDone, "trash": x[p.state] == talkTrash, "until": argString(x, p.until), "back": argString(x, p.until) != "" && argString(x, p.until) <= now,
			"box": p.sender(p.letterBox(p.talks.Route, id)).name, "taker": nil, "about": nil, "failed": failed[id]}
		if n := num(x[p.taker]); p.taker != "" && n > 0 {
			item["taker"] = Row{"id": n, "name": a.named(n)}
		}
		if to, n := splitRecord(x[p.about]); p.about != "" && a.reads(to, n) {
			item["about"] = a.pointTo(to, n)
		}
		items = append(items, item)
	}
	out["items"] = items
	return out
}

// failed finds the conversations among some with an email that could not leave.
func (p *post) failed(list []Row) map[int]bool {
	out := map[int]bool{}
	h := p.m.full.state.distant(p.m.r.Route)
	if h == nil || len(list) == 0 {
		for _, x := range list {
			out[num(x["id"])] = p.stuck(num(x["id"]))
		}
		return out
	}
	about := make([]string, len(list))
	for i, x := range list {
		about[i] = joinRecord(p.talks.Route, num(x["id"]))
	}
	for _, x := range h.read("t."+quoted(p.m.Emails.About)+"=ANY(string_to_array($1,',')) AND t."+quoted(p.m.Emails.Status)+"=$2", strings.Join(about, ","), mailFailed) {
		_, id := splitRecord(x[p.m.about])
		out[id] = true
	}
	return out
}

// boxIndexes are what mailboxes need of a long list: their newest and unread
// conversations, the people in them, and an email by its name or its state.
func (a *Engine) boxIndexes(r Resource, keep func(columns string, rules []string)) {
	m := a.config.Mail
	if m == nil {
		return
	}
	pk := quoted(r.prefix() + "_id")
	col := func(name string) string { return quoted(name) }
	if r.Route == m.Emails.Resource {
		keep(col(m.Emails.Status)+","+pk, nil)
		if f := r.fieldOrNil(m.Emails.Key); f != nil && !a.sealedField(*f) {
			keep(col(f.Name), nil)
		}
	}
	if b := m.Boxes; b != nil && r.Route == b.Conversations.Resource {
		c := b.Conversations
		keep(col(c.Box)+","+col(c.State)+","+col(c.Last)+","+pk, nil)
		keep(col(c.Box)+","+col(c.Last)+","+pk, nil)
		keep(col(c.Box), []string{col(c.Unread)})
	} else if b != nil && b.Copies != nil && r.Route == b.Copies.Resource {
		keep(col(b.Copies.Box)+","+col(b.Copies.Folder)+","+col(b.Copies.Number), nil)
		keep(col(b.Copies.Box), []string{col(b.Copies.Want) + " IS NOT NULL"})
	} else if b != nil && r.Route == b.Others.Resource {
		if f := r.field(b.Others.Address); !a.sealedField(*f) {
			keep(col(f.Name), nil)
		}
	}
}

// stuck tells that an email of a conversation could not leave.
func (p *post) stuck(id int) bool {
	list := p.m.full.state.where(p.m.r.Route, p.m.about, joinRecord(p.talks.Route, id))
	return slices.ContainsFunc(list, func(x Row) bool { return x[p.m.status] == mailFailed })
}

// around finds the conversations before and after one in the same list, so
// that a person goes through a mailbox without coming back to it. One that has
// just left the list still has its place there.
func (a *Engine) around(box int, view string, id int) Row {
	p := a.post()
	out := Row{"prev": 0, "next": 0}
	if p == nil {
		return out
	}
	boxes, view := a.chooses(box, view)
	x := p.full.state.find(p.talks.Route, id)
	if x == nil || len(boxes) == 0 {
		return out
	}
	now, order := a.now().UTC().Format(momentText), p.newer(view)
	if h := p.full.state.distant(p.talks.Route); h != nil {
		key, value := p.Conversations.Last, argString(x, p.last)
		if view == "later" {
			key, value = p.Conversations.Until, argString(x, p.until)
		}
		for name, up := range map[string]bool{"prev": true, "next": false} {
			var args []any
			bind := func(v any) string { args = append(args, v); return "$" + fmt.Sprint(len(args)) }
			// Newest first, so what comes before is larger. What was put off
			// goes the other way round, and equal ones by their number.
			sign, dir, sub, subdir := "<", " DESC", "<", " DESC"
			if up {
				sign, dir, sub, subdir = ">", "", ">", ""
			}
			if view == "later" {
				sign, dir = map[bool]string{true: "<", false: ">"}[up], map[bool]string{true: " DESC", false: ""}[up]
			}
			col, v := "t."+quoted(key), bind(value)
			n := bind(id)
			// The nearest of each mailbox, found by its index, and of those the
			// nearest of all.
			near := make([]string, len(boxes))
			for i, m := range boxes {
				near[i] = "(SELECT " + col + " AS at," + h.id() + " AS id FROM " + h.a.db.schema + quoted(p.talks.Table) + " t WHERE " + p.among([]int{m}, view, now, a.actor.User, bind) +
					" AND " + col + sign + "=" + v + " AND (" + col + sign + v + " OR " + h.id() + sub + n + ") ORDER BY " + col + dir + "," + h.id() + subdir + " LIMIT 1)"
			}
			for _, y := range h.read(h.id()+" IN (SELECT id FROM ("+strings.Join(near, " UNION ALL ")+") f ORDER BY at"+dir+",id"+subdir+" LIMIT 1)", args...) {
				out[name] = num(y["id"])
			}
		}
		return out
	}
	var before, after Row
	for _, n := range boxes {
		for _, y := range p.full.state.where(p.talks.Route, p.box, float64(n)) {
			if num(y["id"]) == id || !p.shows(y, view, now, a.actor.User) {
				continue
			}
			if order(y, x) < 0 {
				if before == nil || order(y, before) > 0 {
					before = y
				}
			} else if after == nil || order(y, after) < 0 {
				after = y
			}
		}
	}
	out["prev"], out["next"] = num(before["id"]), num(after["id"])
	return out
}

// glance is a conversation in a list. Everybody else sees that there is one
// and nothing of it.
func (a *Engine) glance(id int) Row {
	p := a.post()
	if p == nil {
		return nil
	}
	x := p.full.state.find(p.talks.Route, id)
	if !a.readsMail(p.talks.Route, id) {
		return Row{"id": id, "closed": true, "subject": "", "with": "", "start": ""}
	}
	return Row{"id": id, "closed": false, "subject": argString(x, p.subject), "with": argString(x, p.with), "start": argString(x, p.start)}
}

// inMails finds emails of the caller's mailboxes with the words of a search,
// the newest first, and one for each conversation.
func (a *Engine) inMails(query string, limit int) []Row {
	out := []Row{}
	p, q := a.post(), strings.ToLower(strings.TrimSpace(query))
	if p == nil || a.actor.User <= 0 || len([]rune(q)) < 2 || len(q) > 80 || strings.ContainsRune(q, 0) {
		return out
	}
	m := p.m
	may := map[int]bool{}
	for _, x := range p.holding(a, q) {
		route, id := splitRecord(x[m.about])
		if _, known := may[id]; known || route != p.talks.Route {
			continue
		}
		y := p.full.state.find(route, id)
		if may[id] = p.inBox(a, y) && y[p.state] != talkTrash; !may[id] {
			continue
		}
		who := argString(x, m.from)
		if from, e := mail.ParseAddress(who); e == nil {
			who = cmp.Or(from.Name, from.Address)
		} else if who = a.named(num(x[m.author])); num(x[m.author]) == 0 {
			who = p.sender(p.letterBox(route, id)).name
		}
		text := a.answersShown(argString(x, m.body))
		if !strings.Contains(strings.ToLower(text), q) {
			text = argString(y, p.start)
		}
		out = append(out, Row{"id": id, "title": argString(y, p.subject), "name": who, "with": argString(y, p.with), "at": argString(x, m.at), "text": around(text, q, 160), "href": a.recordPath(route, id)})
		if len(out) == limit {
			break
		}
	}
	return out
}

// holding lists the emails with a text in what was written, in the subject or
// in the addresses.
func (p *post) holding(a *Engine, q string) []Row {
	m := p.m
	e := m.Emails
	if h := m.full.state.distant(m.r.Route); h != nil && h.a.unicode && !h.sealed(*m.r.field(e.Body)) {
		var args []any
		bind := func(v any) string { args = append(args, v); return "$" + fmt.Sprint(len(args)) }
		var parts []string
		for _, name := range []string{e.Body, e.Subject, e.From, e.To} {
			parts = append(parts, partOf(lowered("t."+quoted(name)), q, bind))
		}
		c := a.config.Circles[p.Resource]
		people := p.full.resource(c.Members)
		mine := "SELECT " + bind(p.talks.Route+"/") + "||k." + quoted(p.talks.prefix()+"_id") + " FROM " + a.db.schema + quoted(p.talks.Table) + " k JOIN " + a.db.schema + quoted(people.Table) + " g ON g." + quoted(c.Of) + "=k." + quoted(p.Conversations.Box) + " WHERE g." + quoted(c.Who) + "=" + bind(a.actor.User)
		return h.read("("+strings.Join(parts, " OR ")+") AND t."+quoted(e.About)+" IN ("+mine+") ORDER BY "+h.id()+" DESC LIMIT "+fmt.Sprint(mostTextHits), args...)
	}
	var out []Row
	for _, x := range m.full.state.all(m.r.Route) {
		if strings.Contains(strings.ToLower(argString(x, m.body)+"\n"+argString(x, m.subject)+"\n"+argString(x, m.from)+"\n"+argString(x, m.to)), q) {
			out = append(out, x)
		}
	}
	slices.SortFunc(out, func(x, y Row) int { return num(y["id"]) - num(x["id"]) })
	return out
}
