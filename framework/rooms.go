package binnenkern

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Rooms makes a list of groups the places where people talk with each other.
// A room is an ordinary record with a discussion, and the circle of its list
// says who is in it. A direct room belongs to exactly its people. The same
// people always find the same one.
type Rooms struct {
	Resource, Name string
	// Direct is the yes or no of a room that belongs to its people, and Key
	// keeps who they are.
	Direct, Key string
	// Archived is a yes or no. Nobody writes in such a room any more.
	Archived string `json:"Archived,omitempty"`
}

// ReactionFields keep a sign that somebody put under a message. The choices of
// Sign are the signs there are.
type ReactionFields struct {
	Resource, Message, Person, Sign string
}

const (
	mostInDirect = 9
	mostCards    = 4
	mostNewest   = 100 // more new messages than this are not counted one by one
	mostAnswered = 10
)

func (a *Engine) checkRooms() error {
	d := a.config.Discussions
	if x := d.Reactions; x != nil {
		r := a.resource(x.Resource)
		if r == nil {
			return fmt.Errorf("discussions name unknown resource %q", x.Resource)
		}
		m, p, s := r.field(x.Message), r.field(x.Person), r.field(x.Sign)
		if m == nil || m.Ref != d.Messages.Resource || m.Optional || p == nil || p.Ref != a.config.IdentityResource || p.Optional || s == nil || len(s.Enum) == 0 || s.Optional {
			return fmt.Errorf("reactions need a message, a person and a sign with choices")
		}
		for role, p := range a.config.Policies {
			if p.sees(x.Resource) {
				return fmt.Errorf("role %s sees discussions through their records only", role)
			}
		}
	}
	x := d.Rooms
	if x == nil {
		return nil
	}
	r, c := a.resource(x.Resource), a.config.Circles[x.Resource]
	if r == nil || c.Private == "" || !c.Creator || c.Active == "" {
		return fmt.Errorf("rooms need a circle with Private, Active and Creator")
	}
	yes := func(name string) bool {
		f := r.field(name)
		return f != nil && f.Type == "boolean" && !f.protected()
	}
	name, key := r.field(x.Name), r.field(x.Key)
	if !yes(x.Direct) || x.Archived != "" && !yes(x.Archived) || name == nil || name.Type != "string" || key == nil || key.Type != "string" || !key.Optional || key.protected() || len(key.Enum) > 0 {
		return fmt.Errorf("invalid fields for rooms")
	}
	return nil
}

// guardRooms keeps who is in a room, and direct rooms as a whole, out of the
// ordinary forms. Otherwise somebody could seat themselves next to others.
func (a *Engine) guardRooms(s *State, r Resource, id int, input Row) error {
	d := a.config.Discussions
	if d == nil || d.Rooms == nil {
		return nil
	}
	w := d.Rooms
	if r.Route == a.config.Circles[w.Resource].Members {
		return fmt.Errorf("join, leave or invite somebody in the room itself")
	}
	if r.Route != w.Resource {
		return nil
	}
	if id > 0 {
		if x := s.find(r.Route, id); x[r.field(w.Direct).Key] == true {
			return fmt.Errorf("a direct message stays as it is")
		}
	}
	if input[w.Direct] == true || argString(input, w.Key) != "" {
		return fmt.Errorf("a direct message starts with its first words to somebody")
	}
	return nil
}

// isRoom tells whether a list holds the rooms.
func (a *Engine) isRoom(route string) bool {
	d := a.config.Discussions
	return d != nil && d.Rooms != nil && d.Rooms.Resource == route
}

// shut tells whether a direct room is closed to somebody. An administrator sees
// every record, and still does not read what others say to each other.
func (a *Engine) shut(route string, id, user int) bool {
	if a.isTalk(route) {
		p := a.post()
		x := p.full.state.find(route, id)
		return x != nil && p.level(x) != shareAll && !a.member(&p.full.state, p.Resource, num(x[p.box]), user)
	}
	if !a.isRoom(route) {
		return false
	}
	main := a.main()
	r := main.resource(route)
	x := main.state.find(route, id)
	return x != nil && x[r.field(a.config.Discussions.Rooms.Direct).Key] == true && !main.member(&main.state, route, id, user)
}

// peersOf are the people of a direct room.
func (a *Engine) peersOf(route string, x Row) []int {
	if !a.isRoom(route) {
		return nil
	}
	w, r := a.config.Discussions.Rooms, a.main().resource(route)
	if x[r.field(w.Direct).Key] != true {
		return nil
	}
	var out []int
	for part := range strings.SplitSeq(argString(x, r.field(w.Key).Key), ",") {
		if id := parseID(part); id > 0 {
			out = append(out, id)
		}
	}
	return out
}

// directName calls a direct room by the others in it.
func (a *Engine) directName(peers []int) string {
	var names []string
	for _, id := range peers {
		if id != a.actor.User {
			names = append(names, a.named(id))
		}
	}
	if len(names) == 0 {
		return a.say("Notes to yourself")
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}

// seats are the lines that say who is in a room, those who left included.
func (t *talk) seats(s *State, room int) []Row {
	c := t.full.config.Circles[t.Rooms.Resource]
	m := t.full.resource(c.Members)
	return s.where(m.Route, m.field(c.Of).Key, float64(room))
}
func (t *talk) inside(s *State, room int) []int {
	c := t.full.config.Circles[t.Rooms.Resource]
	m := t.full.resource(c.Members)
	var out []int
	for _, x := range t.seats(s, room) {
		if c.belongs(m, x) {
			out = append(out, num(x[m.field(c.Who).Key]))
		}
	}
	return out
}

// seat lets somebody in, or out.
func (t *talk) seat(s *State, room, user int, in bool) error {
	c := t.full.config.Circles[t.Rooms.Resource]
	m := t.full.resource(c.Members)
	for _, x := range t.seats(s, room) {
		if num(x[m.field(c.Who).Key]) != user {
			continue
		}
		if c.belongs(m, x) == in {
			return nil
		}
		_, e := t.save(s, m, num(x["id"]), Row{c.Active: in})
		return e
	}
	if !in {
		return nil
	}
	_, e := t.save(s, m, 0, Row{c.Of: float64(room), c.Who: float64(user), c.Active: true})
	return e
}

// peers reads the people that somebody wants to talk with.
func (a *Engine) peers(asked []string) ([]int, error) {
	out := []int{a.actor.User}
	for _, v := range asked {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		id := parseID(v)
		if route, n := splitRecord(v); route == a.config.IdentityResource {
			id = n
		}
		if id < 1 || !slices.ContainsFunc(a.people(), func(p person) bool { return p.id == id }) {
			return nil, fmt.Errorf("choose a colleague")
		}
		out = append(out, id)
	}
	slices.Sort(out)
	if out = slices.Compact(out); len(out) > mostInDirect {
		return nil, fmt.Errorf("a direct message goes to up to %d people. Make a channel for more", mostInDirect-1)
	}
	return out, nil
}

// direct finds the room of exactly these people, or makes it.
func (t *talk) direct(a *Engine, s *State, peers []int) (int, error) {
	w := t.Rooms
	r := t.full.resource(w.Resource)
	text := make([]string, len(peers))
	for i, id := range peers {
		text[i] = strconv.Itoa(id)
		// Whoever cannot open the room would never see the message.
		if id != a.actor.User && !a.opensRooms(id) {
			return 0, fmt.Errorf("%s cannot open messages", a.named(id))
		}
	}
	key := strings.Join(text, ",")
	for _, x := range s.where(w.Resource, r.field(w.Key).Key, key) {
		if x[r.field(w.Direct).Key] == true {
			return num(x["id"]), nil
		}
	}
	names := make([]string, len(peers))
	for i, id := range peers {
		names[i] = a.named(id)
	}
	name := strings.Join(names, ", ")
	if limit := cmp.Or(r.field(w.Name).Limit, 200); len([]rune(name)) > limit {
		name = string([]rune(name)[:limit-1]) + "…"
	}
	in := Row{w.Name: name, w.Direct: true, w.Key: key, t.full.config.Circles[w.Resource].Private: true}
	if w.Archived != "" {
		in[w.Archived] = false
	}
	x, e := t.full.applyDocument(s, *r, 0, in, true, keptAction)
	if e != nil {
		return 0, e
	}
	id := num(x["id"])
	for _, user := range peers {
		if e = t.seat(s, id, user, true); e == nil {
			e = t.hear(s, user, joinRecord(w.Resource, id), 0, false)
		}
		if e != nil {
			return 0, e
		}
	}
	return id, nil
}

// opensRooms tells whether a person has a sign-in with the list of rooms.
func (a *Engine) opensRooms(user int) bool {
	root := a.main()
	if root.open() {
		return true
	}
	known := false
	for _, who := range root.signins() {
		if who.User != user || who.Automation != nil || who.Role == "delivery" {
			continue
		}
		known = true
		if p, ok := a.config.Policies[who.Role]; who.Role == "admin" || ok && p.sees(a.config.Discussions.Rooms.Resource) {
			return true
		}
	}
	return !known && root.opt.Federation != nil
}

// attend changes who is in a room.
func (a *Engine) attend(t *talk, s *State, form url.Values, id, last int) error {
	w := t.Rooms
	r := t.full.resource(w.Resource)
	x := s.find(w.Resource, id)
	about, me := joinRecord(w.Resource, id), a.actor.User
	c := t.full.config.Circles[w.Resource]
	private := x[r.field(c.Private).Key] == true
	there := t.inside(s, id)
	member := slices.Contains(there, me)
	if x[r.field(w.Direct).Key] == true {
		return fmt.Errorf("a direct message always belongs to the same people")
	}
	switch form.Get("do") {
	case "join":
		if private && !member && a.policy != nil {
			return missing
		}
		if e := t.seat(s, id, me, true); e != nil {
			return e
		}
		return t.hear(s, me, about, last, true)
	case "leave":
		if !member {
			return nil
		}
		if private && len(there) == 1 {
			return fmt.Errorf("you are the last one here. Archive it instead")
		}
		return t.seat(s, id, me, false)
	}
	if !member && a.policy != nil {
		return forbidden
	}
	peers, e := a.peers(form["person"])
	if e != nil {
		return e
	}
	added := ""
	for _, user := range peers {
		if user == me || slices.Contains(there, user) {
			continue
		}
		if !a.opensRooms(user) {
			return fmt.Errorf("%s cannot open messages", a.named(user))
		}
		if e = t.seat(s, id, user, true); e != nil {
			return e
		}
		if e = t.hear(s, user, about, last, true); e != nil {
			return e
		}
		added += cmp.Or(map[bool]string{true: ", "}[added != ""], "") + "@" + a.named(user)
	}
	if added == "" {
		return fmt.Errorf("choose somebody who is not here yet")
	}
	// The line tells the others, and names those who are new.
	_, e = t.post(a, s, about, "Added "+added, 0)
	return e
}

// post saves one message and tells whoever has to hear of it.
func (t *talk) post(a *Engine, s *State, about, text string, under int) (int, error) {
	return t.write(a, s, a.actor.User, about, text, "", under)
}

// own tells whether somebody wrote a message themselves. What an automation
// writes in their name is news to them.
func (t *talk) own(x Row, user int) bool {
	return num(x[t.author]) == user && (t.rule == "" || argString(x, t.rule) == "")
}

// writer names who wrote a message, or the automation that did.
func (t *talk) writer(a *Engine, x Row) string {
	if t.rule != "" && argString(x, t.rule) != "" {
		return argString(x, t.rule)
	}
	return a.named(num(x[t.author]))
}

// write stores a message. The caller hears nothing of what they write, and an
// automation is nobody, so then everybody concerned hears it.
func (t *talk) write(a *Engine, s *State, author int, about, text, rule string, under int) (int, error) {
	route, record := splitRecord(about)
	in := Row{t.Messages.About: about, t.Messages.Text: text, t.Messages.Author: float64(author), t.Messages.At: a.now().Format(time.RFC3339Nano), t.Messages.Removed: false}
	if under > 0 {
		in[t.Messages.Under] = float64(under)
	}
	if rule != "" && t.rule != "" {
		in[t.Messages.Rule] = rule
	}
	x, e := t.save(s, t.messages, 0, in)
	if e != nil {
		return 0, e
	}
	id := num(x["id"])
	if name := t.Owners[route]; name != "" {
		owner := num(s.find(route, record)[t.full.resource(route).field(name).Key])
		if owner > 0 && owner != a.actor.User {
			if !a.canRead(owner, route, record) {
				a.tellLater(owner, about, id-1)
			} else if e = t.hear(s, owner, about, id-1, false); e != nil {
				return 0, e
			}
		}
	}
	if a.isRoom(route) && a.actor.User > 0 {
		// Whoever is in a room hears what is said there, and whoever speaks in an
		// open one joins it.
		if e = t.seat(s, record, a.actor.User, true); e != nil {
			return 0, e
		}
		for _, user := range t.inside(s, record) {
			if e = t.hear(s, user, about, id-1, false); e != nil {
				return 0, e
			}
		}
	}
	if e = t.tell(a, s, id, about, text); e != nil {
		return 0, e
	}
	if a.actor.User <= 0 {
		return id, nil
	}
	// Whoever writes has read what came before.
	return id, t.hear(s, a.actor.User, about, id, true)
}

// react puts a sign under a message, or takes it back.
func (t *talk) react(a *Engine, s *State, message int, sign string) error {
	k := t.Reactions
	if k == nil || !slices.Contains(t.reactions.field(k.Sign).Enum, sign) {
		return fmt.Errorf("choose one of the signs")
	}
	for _, x := range s.where(k.Resource, t.reactions.field(k.Message).Key, float64(message)) {
		if num(x[t.reactions.field(k.Person).Key]) == a.actor.User && x[t.reactions.field(k.Sign).Key] == sign {
			s.remove(k.Resource, num(x["id"]))
			return nil
		}
	}
	_, e := t.save(s, t.reactions, 0, Row{k.Message: float64(message), k.Person: float64(a.actor.User), k.Sign: sign})
	return e
}

// newest reads the last messages about a record, up to most of them and only
// those after a message. Without answers it leaves out what is under another.
// A long conversation stays in PostgreSQL.
func (t *talk) newest(about string, after, most int, answers bool) []Row {
	s := &t.full.state
	keep := func(x Row) bool { return num(x["id"]) > after && (answers || t.under == "" || x[t.under] == nil) }
	f := t.messages.field(t.Messages.About)
	if h := s.distant(t.messages.Route); h != nil && !h.few(f.Key, about) {
		if test, arg, ok := sameSQL(*f, "t."+q(f.Name), about, "$1"); ok {
			test += " AND " + h.id() + ">" + strconv.Itoa(after)
			if !answers && t.under != "" {
				test += " AND t." + q(t.Messages.Under) + " IS NULL"
			}
			rows := h.read(test+" ORDER BY "+h.id()+" DESC LIMIT "+strconv.Itoa(most), arg)
			inOrder(rows)
			return rows
		}
	}
	all := t.said(s, about)
	var out []Row
	for i := len(all) - 1; i >= 0 && len(out) < most && num(all[i]["id"]) > after; i-- {
		if keep(all[i]) {
			out = append(out, all[i])
		}
	}
	slices.Reverse(out)
	return out
}

// amount counts the messages about a record that are not answers.
func (t *talk) amount(about string) (n int) {
	s := &t.full.state
	f := t.messages.field(t.Messages.About)
	if h := s.distant(t.messages.Route); h != nil && !h.few(f.Key, about) {
		if test, arg, ok := sameSQL(*f, "t."+q(f.Name), about, "$1"); ok {
			if t.under != "" {
				test += " AND t." + q(t.Messages.Under) + " IS NULL"
			}
			h.ask("SELECT count(*)::text AS body FROM "+h.a.db.schema+q(t.messages.Table)+" t WHERE "+test, []any{arg}, func(b []byte) error {
				n = parseID(string(b))
				return nil
			})
			return n
		}
	}
	for _, x := range t.said(s, about) {
		if t.under == "" || x[t.under] == nil {
			n++
		}
	}
	return n
}

// beside reads the records that link to some messages in one question.
func (t *talk) beside(r *Resource, link string, ids []int) map[int][]Row {
	out := map[int][]Row{}
	if len(ids) == 0 {
		return out
	}
	s, key := &t.full.state, r.field(link).Key
	if h := s.distant(r.Route); h != nil {
		rows := h.read("t."+q(link)+"=ANY(string_to_array($1,',')::bigint[]) ORDER BY "+h.id(), joined(ids))
		for _, x := range rows {
			out[num(x[key])] = append(out[num(x[key])], x)
		}
		return out
	}
	for _, id := range ids {
		if rows := s.where(r.Route, key, float64(id)); len(rows) > 0 {
			out[id] = rows
		}
	}
	return out
}

// shown prepares messages for a page: who wrote them, the signs and answers
// under them and the records they name.
func (a *Engine) shown(t *talk, list []Row, seen int, about string) []Row {
	ids := make([]int, len(list))
	for i, x := range list {
		ids[i] = num(x["id"])
	}
	var signs, answers map[int][]Row
	if t.Reactions != nil {
		signs = t.beside(t.reactions, t.Reactions.Message, ids)
	}
	if t.under != "" {
		answers = t.beside(t.messages, t.Messages.Under, ids)
	}
	people, items := a.people(), []Row{}
	before, files := Row{}, a.besideMessages(t, ids)
	for _, x := range list {
		author, gone, id := num(x[t.author]), x[t.removed] == true, num(x["id"])
		item := Row{"id": x["id"], "author": author, "name": a.named(author), "at": argString(x, t.at), "text": "", "html": a.messageHTML("", nil), "mine": author == a.actor.User && !gone, "rule": "", "edited": x[t.edited] != nil && !gone, "removed": gone, "new": seen >= 0 && id > seen && !t.own(x, a.actor.User) && !gone, "remove": !gone && (author == a.actor.User || a.policy == nil) && (t.rule == "" || argString(x, t.rule) != boxChanged), "reactions": []Row{}, "answers": 0, "answered": "", "answerers": []string{}, "newAnswers": 0, "cards": []Row{}, "closed": []string{}, "passage": "", "quote": "", "settled": "", "files": []Row{}, "pinned": t.pinned != "" && x[t.pinned] != nil}
		if name := t.Messages.Passage; name != "" {
			item["passage"], item["quote"], item["settled"] = argString(x, t.messages.field(name).Key), a.textValue(argString(x, t.messages.field(t.Messages.Quote).Key)), argString(x, t.messages.field(t.Messages.Settled).Key)
		}
		if !gone {
			text := a.textValue(argString(x, t.text))
			if list := files[id]; len(list) > 0 {
				item["files"] = list
				names := make([]string, len(list))
				for i, file := range list {
					names[i] = file["name"].(string)
				}
				if text == strings.Join(names, ", ") {
					text = "" // the files stand there themselves
				}
			}
			item["text"], item["html"] = text, a.messageHTML(text, people)
			item["cards"], item["closed"] = a.cardsOf(t, id, text, about)
			item["reactions"] = a.signsOf(t, signs[id])
		}
		if t.rule != "" {
			item["rule"] = argString(x, t.rule)
		}
		var who []string
		n, fresh := 0, 0
		for _, y := range answers[id] {
			if y[t.removed] == true {
				continue
			}
			n++
			if name := a.named(num(y[t.author])); !slices.Contains(who, name) {
				who = append(who, name)
			}
			if seen >= 0 && num(y["id"]) > seen && !t.own(y, a.actor.User) {
				fresh++
			}
			item["answered"] = argString(y, t.at)
		}
		item["answers"], item["answerers"], item["newAnswers"] = n, who, fresh
		// Messages of one person within some minutes read as one.
		item["joined"] = before["author"] == item["author"] && before["rule"] == item["rule"] && item["new"] == before["new"] && near(argString(before, "at"), argString(item, "at"))
		before = item
		items = append(items, item)
	}
	return items
}

// signsOf counts the signs under a message in the order of their choices.
func (a *Engine) signsOf(t *talk, rows []Row) []Row {
	out := []Row{}
	if len(rows) == 0 {
		return out
	}
	k := t.Reactions
	for _, sign := range t.reactions.field(k.Sign).Enum {
		var who []string
		mine := false
		for _, x := range rows {
			if x[t.reactions.field(k.Sign).Key] != sign {
				continue
			}
			person := num(x[t.reactions.field(k.Person).Key])
			mine = mine || person == a.actor.User
			who = append(who, a.named(person))
		}
		if len(who) > 0 {
			out = append(out, Row{"sign": sign, "count": len(who), "mine": mine, "names": strings.Join(who, ", ")})
		}
	}
	return out
}

// cardsOf names the records in a message, each once: those the reader can open,
// and the numbers of those they cannot. What a card shows is read with the
// rights of the reader, so sharing a record never opens it.
func (a *Engine) cardsOf(t *talk, message int, text, about string) ([]Row, []string) {
	cards, closed := []Row{}, []string{}
	if !worthLinking.MatchString(text) {
		return cards, closed
	}
	open := map[string]bool{about: true}
	for _, p := range a.pieces(text, nil) {
		if p.kind != "record" || open[p.target] {
			continue
		}
		open[p.target] = true
		if route, id := splitRecord(p.target); len(cards) < mostCards && !a.isRoom(route) {
			r := a.resource(route)
			cards = append(cards, Row{"route": route, "id": id, "number": numberOf(r, id), "noun": r.noun(), "title": a.readTitle(*r, a.state.find(route, id)), "href": a.recordPath(route, id)})
		}
	}
	for _, x := range t.full.state.where(t.mentions.Route, t.message, float64(message)) {
		target := argString(x, t.target)
		route, id := splitRecord(target)
		if r := t.full.resource(route); r != nil && !open[target] && route != a.config.IdentityResource && !a.isRoom(route) && len(closed) < mostCards {
			closed = append(closed, numberOf(r, id))
		}
	}
	return cards, closed
}

// answersTo is one message with everything under it.
func (a *Engine) answersTo(message int) Row {
	t := a.talk()
	if t == nil || t.under == "" || message < 1 {
		return nil
	}
	x := t.full.state.find(t.messages.Route, message)
	if x == nil {
		return nil
	}
	if up := num(x[t.under]); up > 0 {
		if x = t.full.state.find(t.messages.Route, up); x == nil {
			return nil
		}
	}
	about := argString(x, t.about)
	if route, id := splitRecord(about); !a.talks(route, id) {
		return nil
	}
	id := num(x["id"])
	seen := t.seenBy(a.actor.User, about)
	under := t.beside(t.messages, t.Messages.Under, []int{id})[id]
	items := a.shown(t, under, seen, about)
	last := id
	if len(under) > 0 {
		last = num(under[len(under)-1]["id"])
	}
	return Row{"about": about, "root": a.shown(t, []Row{x}, seen, about)[0], "items": items, "count": len(items), "last": last, "may": a.actor.User > 0 && !t.ended(about)}
}

// seenBy is the last message a person has seen, or less than nothing for who
// does not follow the record.
func (t *talk) seenBy(user int, about string) int {
	if user > 0 {
		if x := t.follow(&t.full.state, user, about); x != nil {
			return num(x[t.seen])
		}
	}
	return -1
}

// ended tells whether a room is archived.
func (t *talk) ended(about string) bool {
	route, id := splitRecord(about)
	if !t.full.isRoom(route) || t.Rooms.Archived == "" {
		return false
	}
	return t.full.state.find(route, id)[t.full.resource(route).field(t.Rooms.Archived).Key] == true
}

// reaches tells whether a message is for somebody more than for others: it
// names them, or answers something they are part of.
func (t *talk) reaches(x Row, user int, me string) (named, answer bool) {
	s := &t.full.state
	named = slices.ContainsFunc(s.where(t.mentions.Route, t.message, x["id"]), func(m Row) bool { return m[t.target] == me })
	if up := 0; t.under != "" && x[t.under] != nil {
		up = num(x[t.under])
		root := s.find(t.messages.Route, up)
		answer = num(root[t.author]) == user || slices.ContainsFunc(s.where(t.messages.Route, t.under, float64(up)), func(y Row) bool { return num(y[t.author]) == user })
	}
	return named, answer
}

// waitingIn counts what somebody has not seen about a record: all of it, and
// what reaches them. last is the message to show for it.
func (a *Engine) waitingIn(t *talk, x Row, direct bool) (all, forMe int, last Row, named bool) {
	about, me := argString(x, t.followed), joinRecord(a.config.IdentityResource, a.actor.User)
	fresh := t.newest(about, num(x[t.seen]), mostNewest, true)
	for i := len(fresh) - 1; i >= 0; i-- {
		y := fresh[i]
		if t.own(y, a.actor.User) || y[t.removed] == true {
			continue
		}
		all++
		to, answer := t.reaches(y, a.actor.User, me)
		if !to && (x[t.silence] == true || !direct && !answer) {
			continue
		}
		forMe++
		// Show the message that names the caller before any other.
		if last == nil || to && !named {
			last = y
		}
		named = named || to
	}
	return all, forMe, last, named
}

// rooms lists the rooms the caller is in, with what is new in each: channels by
// name, then people by who spoke last.
func (a *Engine) rooms() []Row {
	t := a.talk()
	if t == nil || t.Rooms == nil || a.actor.User <= 0 {
		return nil
	}
	s, w := &t.full.state, t.Rooms
	c := a.config.Circles[w.Resource]
	m, r := t.full.resource(c.Members), t.full.resource(w.Resource)
	// Where a room opens is the same page for all of them.
	out, base := []Row{}, strings.TrimSuffix(a.recordPath(w.Resource, 0), "/0")
	for _, seat := range s.where(m.Route, m.field(c.Who).Key, float64(a.actor.User)) {
		id := num(seat[m.field(c.Of).Key])
		x := s.find(w.Resource, id)
		if x == nil || !c.belongs(m, seat) || !a.reads(w.Resource, id) {
			continue
		}
		href := ""
		if base != "" {
			href = joinRecord(base, id)
		}
		about := joinRecord(w.Resource, id)
		direct := x[r.field(w.Direct).Key] == true
		row := Row{"id": id, "about": about, "name": argString(x, r.field(w.Name).Key), "direct": direct, "private": x[r.field(c.Private).Key] == true, "archived": w.Archived != "" && x[r.field(w.Archived).Key] == true, "muted": false, "new": 0, "forMe": 0, "last": 0, "at": "", "text": "", "by": "", "href": href, "people": []Row{}}
		if direct {
			peers := a.peersOf(w.Resource, x)
			row["name"] = a.directName(peers)
			row["people"] = a.persons(peers)
		}
		last := 0
		if y := t.newest(about, 0, 1, true); len(y) == 1 {
			last = num(y[0]["id"])
			row["last"] = last
			row["at"], row["by"] = argString(y[0], t.at), a.named(num(y[0][t.author]))
			if y[0][t.removed] != true {
				row["text"] = excerpt(a.textValue(argString(y[0], t.text)), 90)
			}
		}
		if f := t.follow(s, a.actor.User, about); f != nil {
			all, forMe := 0, 0
			if last > num(f[t.seen]) {
				all, forMe, _, _ = a.waitingIn(t, f, direct)
			}
			row["muted"], row["new"], row["forMe"] = f[t.silence] == true, all, forMe
		}
		// A direct message without a word is only somebody who looked.
		if direct && row["at"] == "" {
			row["empty"] = true
		}
		out = append(out, row)
	}
	slices.SortStableFunc(out, func(x, y Row) int {
		switch direct := x["direct"] == true; {
		case direct != (y["direct"] == true):
			return map[bool]int{true: 1, false: -1}[direct]
		case direct:
			// Two messages can carry the same time, but never the same number.
			return y["last"].(int) - x["last"].(int)
		}
		return strings.Compare(strings.ToLower(x["name"].(string)), strings.ToLower(y["name"].(string)))
	})
	return out
}

// persons gives names to the others of a room.
func (a *Engine) persons(ids []int) []Row {
	out := []Row{}
	for _, id := range ids {
		if id != a.actor.User {
			out = append(out, Row{"id": id, "name": a.named(id)})
		}
	}
	return out
}

// room is what a page says above the messages of a room.
func (a *Engine) room(route string, id int) Row {
	if !a.isRoom(route) || !a.talks(route, id) {
		return nil
	}
	t := a.talk()
	s, w := &t.full.state, t.Rooms
	r, x := t.full.resource(route), t.full.state.find(route, id)
	there := t.inside(s, id)
	direct := x[r.field(w.Direct).Key] == true
	name := argString(x, r.field(w.Name).Key)
	if direct {
		name = a.directName(a.peersOf(route, x))
	}
	people := []Row{}
	for _, user := range there {
		people = append(people, Row{"id": user, "name": a.named(user), "me": user == a.actor.User})
	}
	slices.SortStableFunc(people, func(x, y Row) int {
		return strings.Compare(strings.ToLower(x["name"].(string)), strings.ToLower(y["name"].(string)))
	})
	muted := false
	if f := t.follow(s, a.actor.User, joinRecord(route, id)); f != nil {
		muted = f[t.silence] == true
	}
	return Row{"id": id, "about": joinRecord(route, id), "name": name, "direct": direct, "private": x[r.field(a.config.Circles[route].Private).Key] == true, "archived": t.ended(joinRecord(route, id)), "member": slices.Contains(there, a.actor.User), "muted": muted, "people": people}
}

// unread counts for the menu: the rooms with something new, and what reaches
// the caller.
func unread(list []Row) Row {
	rooms, forMe := 0, 0
	for _, x := range list {
		if x["muted"] != true && x["archived"] != true && x["new"].(int) > 0 {
			rooms++
		}
		forMe += x["forMe"].(int)
	}
	return Row{"rooms": rooms, "forMe": forMe}
}

// answeredSince lists the messages with new answers, which may be far above
// what a page shows.
func (a *Engine) answeredSince(t *talk, about string, seen int) []Row {
	out := []Row{}
	if t.under == "" || seen < 0 {
		return out
	}
	at := map[int]Row{}
	for _, x := range t.newest(about, seen, mostNewest, true) {
		up := num(x[t.under])
		if up == 0 || t.own(x, a.actor.User) || x[t.removed] == true {
			continue
		}
		if row := at[up]; row != nil {
			row["new"] = row["new"].(int) + 1
			continue
		}
		root := t.full.state.find(t.messages.Route, up)
		if len(out) == mostAnswered || root == nil {
			continue
		}
		at[up] = Row{"id": up, "new": 1, "name": a.named(num(root[t.author])), "text": excerpt(a.textValue(argString(root, t.text)), 70)}
		out = append(out, at[up])
	}
	return out
}

// inMessages finds messages with the words of a search, the newest first. Only
// what the caller can read counts, and each leads to its place.
func (a *Engine) inMessages(query string, limit int) []Row {
	out := []Row{}
	t, q := a.talk(), strings.ToLower(strings.TrimSpace(query))
	if t == nil || len([]rune(q)) < 2 || len(q) > 80 || strings.ContainsRune(q, 0) {
		return out
	}
	may := map[string]bool{}
	for _, x := range t.holding(q) {
		about := argString(x, t.about)
		route, id := splitRecord(about)
		if _, known := may[about]; !known {
			may[about] = a.talks(route, id)
		}
		if !may[about] || x[t.removed] == true || !strings.Contains(strings.ToLower(a.textValue(argString(x, t.text))), q) {
			continue
		}
		href, own := a.messagePath(t, route, id, x), num(x["id"])
		r := a.resource(route)
		title := a.readTitle(*r, a.state.find(route, id))
		if room := a.room(route, id); room != nil {
			title = argString(room, "name")
		}
		out = append(out, Row{"id": own, "title": title, "resource": route, "noun": r.noun(), "href": href, "person": num(x[t.author]), "name": a.named(num(x[t.author])), "at": argString(x, t.at), "text": around(plainText(a.textValue(argString(x, t.text))), q, 160)})
		if len(out) == limit {
			break
		}
	}
	return out
}

// messagePath opens a record at one message, also when it is far back.
func (a *Engine) messagePath(t *talk, route string, id int, x Row) string {
	href, own := a.recordPath(route, id), num(x["id"])
	if href == "" {
		return ""
	}
	root := own
	if t.under != "" && x[t.under] != nil {
		root = num(x[t.under])
	}
	mark := "#message-" + strconv.Itoa(own)
	if root != own && a.isRoom(route) {
		href, mark = href+"?under="+strconv.Itoa(root), mark+"-in"
	} else if n := len(t.newest(argString(x, t.about), root-1, mostTextHits, false)); n > messagePage {
		href += "?messages=" + strconv.Itoa(n)
	}
	return href + mark
}

// holding lists the messages with a text, the newest first.
func (t *talk) holding(q string) []Row {
	f := t.messages.field(t.Messages.Text)
	if h := t.full.state.distant(t.messages.Route); h != nil && h.a.unicode {
		var args []any
		bind := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
		return h.read(partOf(lowered("t."+quoted(f.Name)), q, bind)+" ORDER BY "+h.id()+" DESC LIMIT "+strconv.Itoa(mostTextHits), args...)
	}
	var out []Row
	for _, x := range t.full.state.all(t.messages.Route) {
		if strings.Contains(strings.ToLower(argString(x, t.text)), q) {
			out = append(out, x)
		}
	}
	slices.SortFunc(out, func(x, y Row) int { return num(y["id"]) - num(x["id"]) })
	return out
}
