package binnenkern

import (
	"cmp"
	"context"
	"crypto/hmac"
	"fmt"
	"log"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Mailings send an email to everybody on a list, such as the people of a
// campaign. Several mailings of one campaign follow each other: the second goes
// some days after the first, and only to who did not answer. Each email has a
// link to stop, and whoever used it gets none of them any more.
type Mailings struct {
	Resource, Of, Subject, Body, Author string
	// Status says with Live that a mailing goes out. Halt is the action that stops it
	// after a fault.
	Status, Live, Halt string
	// Days is how long after the one before it goes. Problem says why it stopped.
	Days, Problem string
	// Going is a view of the campaigns that emails go out for.
	Going   string
	Members MailingMembers
	Sent    MailingSent
	// Stops names the field, by kind of person, that says they want no emails.
	Stops map[string]string
	// Daily is how many go out in a day at most.
	Daily int
}
type MailingMembers struct {
	// People are the links to a person, of which one has a value. Scope is a
	// view of the members that still get emails.
	Resource, Of, Scope string
	People              []string
	// Names says, by kind of person, which field has their name.
	Names map[string]string `json:"Names,omitempty"`
	// Reach and Hear are actions on a member, for an email to them and an answer.
	Reach string `json:"Reach,omitempty"`
	Hear  string `json:"Hear,omitempty"`
	// Answered is a view of the members who answered.
	Answered string `json:"Answered,omitempty"`
}
type MailingSent struct {
	// Email is empty for who could not get one, and Problem says why.
	Resource, Mailing, Member, Email, Day, Problem string
}

const (
	mostMailWaits = 40
	mostMailed    = 5000
	// After so many in a row from the start it looks for somebody who can get it,
	// among so many that come next. Without one, the mailing itself is wrong.
	mostUnwritten = 5
	mostTried     = 500
	// mailingRest is how long one rests that cannot be saved.
	mailingRest = 10 * time.Minute
	mailingWord = "\x01mailing"
)

// heldMailing is a mailing with an email that could not be saved, so that only
// this server knows about it.
type heldMailing struct {
	at  time.Time
	why string
}

// heldMail tells whether a mailing still rests, and why.
func (a *Engine) heldMail(id int) (heldMailing, bool) {
	x, ok := a.main().mailingsHeld[id]
	return x, ok && a.main().now().Sub(x.at) < mailingRest
}

func (a *Engine) checkMailings() error {
	c := a.config.Mail.Mailings
	if c == nil {
		return nil
	}
	r, k, n := a.resource(c.Resource), a.resource(c.Members.Resource), a.resource(c.Sent.Resource)
	if r == nil || k == nil || n == nil || c.Daily < 1 || c.Daily > mostMailed || len(c.Members.People) == 0 || len(c.Stops) == 0 {
		return fmt.Errorf("mailings need their lists, the people, how they stop and how many go out in a day")
	}
	of := r.field(c.Of)
	if of == nil || of.Ref == "" || a.config.Views[of.Ref][c.Going] == nil || a.config.Views[k.Route][c.Members.Scope] == nil {
		return fmt.Errorf("mailings need the views of campaigns that go on and of members that get emails")
	}
	for _, x := range []struct {
		r               *Resource
		name, kind, ref string
	}{{r, c.Subject, "string", ""}, {r, c.Body, "string", ""}, {r, c.Status, "string", ""}, {r, c.Author, "integer", a.config.IdentityResource}, {r, c.Days, "integer", ""}, {r, c.Problem, "string", ""},
		{k, c.Members.Of, "integer", of.Ref}, {n, c.Sent.Mailing, "integer", r.Route}, {n, c.Sent.Member, "integer", k.Route}, {n, c.Sent.Email, "integer", a.config.Mail.Emails.Resource}, {n, c.Sent.Day, "date", ""}, {n, c.Sent.Problem, "string", ""}} {
		if f := x.r.field(x.name); f == nil || f.Type != x.kind || f.Ref != x.ref || f.Private {
			return fmt.Errorf("mailings cannot use %q", x.name)
		}
	}
	if list := r.field(c.Status).Enum; !slices.Contains(list, c.Live) {
		return fmt.Errorf("mailings need a status for going out and one for a fault")
	}
	for _, name := range c.Members.People {
		f := k.field(name)
		if f == nil || f.Ref == "" {
			return fmt.Errorf("mailings cannot use %q", name)
		}
		if _, ok := a.config.Mail.Records[f.Ref]; !ok || c.Stops[f.Ref] == "" {
			return fmt.Errorf("mailings cannot write to %s", f.Ref)
		}
	}
	for route, name := range c.Stops {
		if to := a.resource(route); to == nil || to.field(name) == nil || to.field(name).Type != "boolean" || a.personAddress(route) == nil {
			return fmt.Errorf("mailings cannot stop with %q", name)
		}
	}
	if d, ok := a.config.Actions[c.Halt]; !ok || d.Resource != r.Route || len(d.Inputs) > 0 {
		return fmt.Errorf("invalid action %q for a mailing", c.Halt)
	}
	if !n.field(c.Sent.Email).Optional {
		return fmt.Errorf("mailings cannot use %q", c.Sent.Email)
	}
	for route, name := range c.Members.Names {
		if to := a.resource(route); to == nil || to.field(name) == nil || to.field(name).Type != "string" {
			return fmt.Errorf("mailings cannot use the name %q", name)
		}
	}
	for _, name := range []string{c.Members.Reach, c.Members.Hear} {
		if d, ok := a.config.Actions[name]; name != "" && (!ok || d.Resource != k.Route || len(d.Inputs) > 0) {
			return fmt.Errorf("invalid action %q for a mailing", name)
		}
	}
	return nil
}

// personAddress is the field with the email address of a kind of person.
func (a *Engine) personAddress(route string) *Field {
	m := a.config.Mail
	if name := m.Addresses[route]; name != "" {
		return a.resource(route).field(name)
	}
	if m.People != nil && m.People.Resource == route {
		return a.resource(route).field(m.People.Address)
	}
	return nil
}

// person finds who a member of a list is, and their address in small letters.
func (c *Mailings) person(a *Engine, s *State, member Row) (route string, x Row, address string) {
	r := a.resource(c.Members.Resource)
	for _, name := range c.Members.People {
		f := r.field(name)
		if x = s.find(f.Ref, num(member[f.Key])); x != nil {
			return f.Ref, x, onlyAddress(argString(x, a.personAddress(f.Ref).Key))
		}
	}
	return "", nil, ""
}

// onlyAddress is the one address in a field, in small letters. It is empty when
// no email can go there.
func onlyAddress(text string) string {
	if list, e := addresses(text); e == nil && len(list) == 1 {
		return strings.ToLower(list[0].Address)
	}
	return ""
}

// stopped tells whether an address wants no emails of a mailing. It counts for
// everybody who is known here with that address.
func (c *Mailings) stopped(a *Engine, s *State) map[string]bool {
	out := map[string]bool{}
	for route, name := range c.Stops {
		key, at := a.resource(route).field(name).Key, a.personAddress(route).Key
		for _, x := range s.where(route, key, true) {
			out[onlyAddress(argString(x, at))] = true
		}
	}
	return out
}

// going lists the mailings that are on, for campaigns that go on.
func (c *Mailings) going(a *Engine, s *State) []Row {
	r := a.resource(c.Resource)
	of := r.field(c.Of)
	return slices.DeleteFunc(slices.Clone(s.where(r.Route, r.field(c.Status).Key, c.Live)), func(x Row) bool {
		return !a.eligible(Action{Resource: of.Ref, Scope: c.Going}, s.find(of.Ref, num(x[of.Key])))
	})
}

// next lists who gets a mailing now: members that still get emails, had the
// mailings before it long enough ago, and did not have this one.
func (c *Mailings) next(a *Engine, s *State, x Row, most int) []Row {
	r, k, n := a.resource(c.Resource), a.resource(c.Members.Resource), a.resource(c.Sent.Resource)
	of, mailing, member, day := r.field(c.Of), n.field(c.Sent.Mailing).Key, n.field(c.Sent.Member).Key, n.field(c.Sent.Day).Key
	before := 0
	for _, y := range s.where(r.Route, of.Key, x[of.Key]) {
		if id := num(y["id"]); id < num(x["id"]) && id > before && c.written(a, s, y["id"]) > 0 {
			before = id
		}
	}
	had, addresses := map[int]bool{}, map[string]bool{}
	for _, y := range s.where(n.Route, mailing, x["id"]) {
		had[num(y[member])] = true
		// Who was skipped keeps nobody else with that address from getting it.
		if z := s.find(k.Route, num(y[member])); z != nil && y[n.field(c.Sent.Email).Key] != nil {
			_, _, address := c.person(a, s, z)
			addresses[address] = true
		}
	}
	last := map[int]string{}
	for _, y := range s.where(n.Route, mailing, float64(before)) {
		if y[n.field(c.Sent.Email).Key] != nil {
			last[num(y[member])] = argString(y, day)
		}
	}
	until := a.day(-num(x[r.field(c.Days).Key]))
	stopped := c.stopped(a, s)
	var out []Row
	for _, y := range s.where(k.Route, k.field(c.Members.Of).Key, x[of.Key]) {
		id := num(y["id"])
		if len(out) >= most {
			break
		}
		if had[id] || before > 0 && (last[id] == "" || last[id] > until) || !a.eligible(Action{Resource: k.Route, Scope: c.Members.Scope}, y) {
			continue
		}
		// Two members can be one person, as a lead and as a contact.
		if _, z, address := c.person(a, s, y); z == nil || address == "" || address == erasedMail || stopped[address] || addresses[address] {
			continue
		} else {
			addresses[address] = true
		}
		out = append(out, y)
	}
	return out
}

// written counts the emails of a mailing. Who was skipped has none.
func (c *Mailings) written(a *Engine, s *State, mailing any) (out int) {
	n := a.resource(c.Sent.Resource)
	for _, y := range s.where(n.Route, n.field(c.Sent.Mailing).Key, mailing) {
		if y[n.field(c.Sent.Email).Key] != nil {
			out++
		}
	}
	return out
}

// restarts lets a mailing that starts again try those it skipped. What was wrong
// may be repaired by now.
func (a *Engine) restarts(s *State, r Resource, before, x Row) {
	if a.config.Mail == nil || a.config.Mail.Mailings == nil || r.Route != a.config.Mail.Mailings.Resource {
		return
	}
	c, status := a.config.Mail.Mailings, r.field(a.config.Mail.Mailings.Status).Key
	if before == nil || x[status] != c.Live || before[status] == c.Live {
		return
	}
	// Who starts it again does not wait for the rest of one that failed.
	root := a
	for root.asker != nil {
		root = root.asker
	}
	delete(root.main().mailingsHeld, num(x["id"]))
	n := a.resource(c.Sent.Resource)
	for _, y := range slices.Clone(s.where(n.Route, n.field(c.Sent.Mailing).Key, x["id"])) {
		if y[n.field(c.Sent.Email).Key] == nil {
			s.remove(n.Route, num(y["id"]))
		}
	}
}

// without counts who gets no email because nobody knows an address of theirs
// that works.
func (c *Mailings) without(a *Engine, x Row) (n int) {
	k := a.resource(c.Members.Resource)
	for _, y := range a.state.where(k.Route, k.field(c.Members.Of).Key, x[a.resource(c.Resource).field(c.Of).Key]) {
		if !a.eligible(Action{Resource: k.Route, Scope: c.Members.Scope}, y) {
			continue
		}
		if _, z, address := c.person(a, &a.state, y); z != nil && address == "" {
			n++
		}
	}
	return n
}

// mailingFault says why a mailing cannot go out, before anybody gets one.
func (a *Engine) mailingFault(root *Engine, c *Mailings, x Row) error {
	r := a.resource(c.Resource)
	if root.opt.Mailer == nil {
		return fmt.Errorf("no mail server is set up yet")
	} else if root.opt.Address == "" || root.lobby == nil {
		return fmt.Errorf("the server does not know its own address, so nobody could stop these emails")
	}
	if a.state.find(a.config.IdentityResource, num(x[r.field(c.Author).Key])) == nil {
		return fmt.Errorf("whoever sends this is not here any more")
	}
	k := a.resource(c.Members.Resource)
	for _, name := range []string{c.Subject, c.Body} {
		text := argString(x, r.field(name).Key)
		if strings.TrimSpace(text) == "" {
			return fmt.Errorf("the email has no text")
		}
		for _, m := range inBraces.FindAllString(text, -1) {
			for _, link := range c.Members.People {
				if to := a.resource(k.field(link).Ref); !a.sayable(to, m) {
					return fmt.Errorf("the email names %s, which not everybody has", m)
				}
			}
		}
	}
	return nil
}

// runMailings writes the next email of a mailing, and tells whether there can be
// more. Every email is a save of its own, so that one that cannot be written
// takes no others along.
func (a *Engine) runMailings() (bool, error) {
	c := a.config.Mail.Mailings
	release, e := a.acquire(!a.distant())
	if e != nil {
		return false, e
	}
	busy := func(x Row) bool {
		_, held := a.heldMail(num(x["id"]))
		return !held && len(c.next(a, &a.state, x, 1)) > 0
	}
	idle := !slices.ContainsFunc(c.going(a, &a.state), busy)
	release()
	if idle {
		return false, nil
	}
	done, e := a.beginDecision()
	if e != nil {
		return false, e
	}
	defer done()
	a.principal, a.origin = "worker", "mailings"
	// Nobody is there to repair what a rule for saving refuses.
	defer func(was bool) { a.itself = was }(a.itself)
	a.itself = true
	n := a.writer().resource(c.Sent.Resource)
	today := 0
	for _, y := range a.state.where(n.Route, n.field(c.Sent.Day).Key, a.day(0)) {
		if y[n.field(c.Sent.Email).Key] != nil {
			today++
		}
	}
	if today >= c.Daily || c.waiting(a) >= mostMailWaits {
		return false, nil
	}
	list := c.going(a, &a.state)
	// The one that wrote the least goes first, so that a long one holds up no others.
	wrote := func(x Row) int { return c.written(a, &a.state, x["id"]) }
	slices.SortStableFunc(list, func(x, y Row) int { return cmp.Compare(wrote(x), wrote(y)) })
	i := slices.IndexFunc(list, busy)
	if i < 0 {
		return false, nil
	}
	s, e := a.nextMailing(c, list[i])
	if e == nil {
		e = a.commit(s)
	}
	if e != nil {
		// Not even the reason could be noted. It rests, and the others go on.
		log.Printf("mailings: %s %d: %v", c.Resource, num(list[i]["id"]), e)
		if a.mailingsHeld == nil {
			a.mailingsHeld = map[int]heldMailing{}
		}
		a.mailingsHeld[num(list[i]["id"])] = heldMailing{a.now(), e.Error()}
	} else {
		delete(a.mailingsHeld, num(list[i]["id"]))
	}
	return true, nil
}

// nextMailing writes to the next one on the list. Whoever it cannot write to is
// skipped with the reason. When the first few on its list cannot get it, it goes
// to the first one after them who can, and it is halted when there is nobody.
func (a *Engine) nextMailing(c *Mailings, x Row) (State, error) {
	why := a.mailingFault(a.main(), c, x)
	if why == nil {
		member := c.next(a, &a.state, x, 1)[0]
		s := a.state.clone()
		if why = a.mailOne(&s, c, x, member); why == nil {
			return s, nil
		}
		if c.written(a, &a.state, x["id"]) == 0 && len(a.state.where(c.Sent.Resource, a.resource(c.Sent.Resource).field(c.Sent.Mailing).Key, x["id"])) >= mostUnwritten-1 {
			rest := c.next(a, &a.state, x, mostTried)
			for _, member := range rest[1:] {
				if s = a.state.clone(); a.mailOne(&s, c, x, member) == nil {
					return s, nil
				}
			}
			return a.haltMailing(c, x, fmt.Errorf("nobody of the first %d people could get it", mostUnwritten-1+len(rest)))
		}
		s = a.state.clone()
		in := Row{c.Sent.Mailing: x["id"], c.Sent.Member: member["id"], c.Sent.Day: a.day(0), c.Sent.Problem: a.reason(c.Sent.Resource, c.Sent.Problem, why)}
		if _, e := a.writer().applyDocument(&s, *a.writer().resource(c.Sent.Resource), 0, in, true, keptAction); e == nil {
			return s, nil
		}
	}
	return a.haltMailing(c, x, why)
}
func (a *Engine) haltMailing(c *Mailings, x Row, why error) (State, error) {
	s, w := a.state.clone(), a.writer()
	r := w.resource(c.Resource)
	if _, e := w.runOn(&s, r, x, c.Halt, nil); e != nil {
		return s, e
	}
	_, e := w.applyDocument(&s, *r, num(x["id"]), Row{r.prefix() + "_version": s.find(r.Route, num(x["id"]))["version"], c.Problem: a.reason(c.Resource, c.Problem, why)}, true, keptAction)
	return s, e
}

// reason is why something went wrong, as long as its field allows.
func (a *Engine) reason(route, name string, why error) string {
	return cut(a.main().scrub(sentence(a.inWords(why.Error()))), cmp.Or(a.resource(route).field(name).Limit, 500))
}

func (a *Engine) mailOne(s *State, c *Mailings, x, member Row) error {
	m, w, at := a.mailing(), a.writer(), a.now()
	r := w.resource(c.Resource)
	route, who, _ := c.person(a, s, member)
	id, author := num(who["id"]), num(x[r.field(c.Author).Key])
	now := a.amid(s)
	// It goes to exactly this person. Whoever wrote about them last, or a
	// colleague of theirs, may have stopped these emails.
	who = s.find(route, id)
	list, e := addresses(argString(who, a.personAddress(route).Key))
	if e != nil || len(list) != 1 {
		return cmp.Or(e, fmt.Errorf("check the email addresses"))
	}
	name := ""
	if key := a.config.Mail.Mailings.Members.Names[route]; key != "" {
		name = argString(who, w.resource(route).field(key).Key)
	}
	first, _, _ := strings.Cut(strings.TrimSpace(name), " ")
	said := now.towards(route, id)
	cut := func(field, text string) string {
		letters, limit := []rune(strings.TrimSpace(text)), m.r.field(field).Limit
		if limit == 0 {
			limit = 10000
		}
		return string(letters[:min(len(letters), limit)])
	}
	write := func(name string) string {
		return said.saying(said.resource(route), who, author, first, argString(x, r.field(name).Key))
	}
	subject := strings.Join(strings.Fields(write(c.Subject)), " ")
	if subject == "" {
		return fmt.Errorf("the subject is empty for this person")
	}
	in := Row{m.Emails.About: joinRecord(route, id), m.Emails.Author: float64(author), m.Emails.At: at.Format(time.RFC3339Nano), m.Emails.To: joinAddresses(list), m.Emails.Subject: cut(m.Emails.Subject, subject), m.Emails.Body: cut(m.Emails.Body, write(c.Body)),
		m.Emails.Status: mailQueued, m.Emails.Tries: 0.0, m.Emails.Next: at.Add(mailHold).Format(time.RFC3339Nano)}
	y, e := m.full.applyDocument(s, *m.r, 0, in, true, keptAction)
	if e != nil {
		return e
	}
	if _, e = w.applyDocument(s, *w.resource(c.Sent.Resource), 0, Row{c.Sent.Mailing: x["id"], c.Sent.Member: member["id"], c.Sent.Email: y["id"], c.Sent.Day: a.day(0)}, true, keptAction); e != nil {
		return e
	}
	return a.onMember(s, c, c.Members.Reach, member)
}

// onMember runs an action on a member when it fits.
func (a *Engine) onMember(s *State, c *Mailings, name string, member Row) error {
	if name == "" {
		return nil
	}
	now, k := a.amid(s), a.writer().resource(c.Members.Resource)
	if member = s.find(k.Route, num(member["id"])); !now.eligible(Action{Resource: k.Route, Scope: c.Members.Scope}, member) || now.unavailable(name, member, true) != "" {
		return nil
	}
	_, e := a.writer().runOn(s, k, member, name, nil)
	return e
}

// heard notes that somebody answered an email of a mailing.
func (a *Engine) heard(s *State, email int) error {
	c := a.config.Mail.Mailings
	if c == nil || c.Members.Hear == "" {
		return nil
	}
	n := a.resource(c.Sent.Resource)
	for _, x := range slices.Clone(s.where(n.Route, n.field(c.Sent.Email).Key, float64(email))) {
		if member := s.find(c.Members.Resource, num(x[n.field(c.Sent.Member).Key])); member != nil {
			if e := a.onMember(s, c, c.Members.Hear, member); e != nil {
				return e
			}
		}
	}
	return nil
}

// isMailing tells whether an email went to a list.
func (a *Engine) isMailing(email int) bool {
	c := a.config.Mail.Mailings
	if c == nil {
		return false
	}
	n := a.resource(c.Sent.Resource)
	return len(a.state.where(n.Route, n.field(c.Sent.Email).Key, float64(email))) > 0
}

// waiting counts the emails to lists that did not leave yet.
func (c *Mailings) waiting(a *Engine) int {
	m, out := a.mailing(), 0
	for _, x := range a.state.where(m.r.Route, m.status, mailQueued) {
		if a.isMailing(num(x["id"])) {
			out++
		}
	}
	return out
}

func (a *Engine) startMailings() {
	if a.config.Mail == nil || a.config.Mail.Mailings == nil || a.opt.ReadAPI || a.opt.HoldSchedules {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.stopMailings, a.mailingsDone = cancel, make(chan struct{})
	go func() {
		defer close(a.mailingsDone)
		tick := time.NewTicker(10 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			for ctx.Err() == nil {
				var more bool
				if e := steady(func() (e error) { more, e = a.runMailings(); return }); !more || e != nil {
					break
				}
			}
		}
	}()
}

// The link to stop

// mailingEnd is the address where somebody stops the emails that one of them
// came from. It is empty for every other email.
func (a *Engine) mailingEnd(email int) (string, error) {
	c := a.config.Mail.Mailings
	if c == nil {
		return "", nil
	}
	s := &a.writer().state
	n := a.writer().resource(c.Sent.Resource)
	list := s.where(n.Route, n.field(c.Sent.Email).Key, float64(email))
	if len(list) == 0 {
		return "", nil
	}
	if member := s.find(c.Members.Resource, num(list[0][n.field(c.Sent.Member).Key])); member != nil {
		if _, _, address := c.person(a.writer(), s, member); c.stopped(a.writer(), s)[address] {
			return "", mailOmitted{fmt.Errorf("this person wants no emails like this any more")}
		}
	}
	root := a.main()
	mark, e := root.answerMarkFor(mailingWord, num(list[0]["id"]), 0)
	if e != nil {
		return "", e
	}
	return fmt.Sprintf("%s%s/stop/%d-%s", strings.TrimSuffix(root.opt.Address, "/"), root.portalBase(), num(list[0]["id"]), mark), nil
}

// endMailings notes that whoever got an email wants no more of them.
func (a *Engine) endMailings(sent int) error {
	done, e := a.beginDecision()
	if e != nil {
		return e
	}
	defer done()
	a.principal, a.origin = portalWord, "stop"
	// No rule for saving can keep somebody from stopping these emails.
	defer func(was bool) { a.itself = was }(a.itself)
	a.itself = true
	c, s, w := a.config.Mail.Mailings, a.state.clone(), a.writer()
	n := w.resource(c.Sent.Resource)
	x := s.find(n.Route, sent)
	member := s.find(c.Members.Resource, num(x[n.field(c.Sent.Member).Key]))
	if x == nil || member == nil {
		return missing
	}
	mine, who, address := c.person(w, &s, member)
	changed := false
	for route, name := range c.Stops {
		r := w.resource(route)
		for _, y := range slices.Clone(s.all(route)) {
			same := route == mine && who != nil && y["id"] == who["id"]
			if !same && (address == "" || address == erasedMail || onlyAddress(argString(y, w.personAddress(route).Key)) != address) || y[r.field(name).Key] == true {
				continue
			}
			if _, e := w.applyDocument(&s, *r, num(y["id"]), Row{r.prefix() + "_version": y["version"], name: true}, true, keptAction); e != nil {
				return e
			}
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return a.commit(s)
}

// portalStopHTTP asks before it stops anything, because some mail programs open
// every link to look at it. A mail program that offers to stop sends a POST.
func (a *Engine) portalStopHTTP(w http.ResponseWriter, r *http.Request, c *Portal, token, base string) {
	w.Header().Set("Cache-Control", "no-store")
	number, mark, _ := strings.Cut(token, "-")
	id := parseID(number)
	right, e := a.answerMarkFor(mailingWord, id, 0)
	if a.announced.Load().Mail == nil || a.announced.Load().Mail.Mailings == nil || e != nil || strconv.Itoa(id) != number || !hmac.Equal([]byte(right), []byte(mark)) {
		a.portalStop(w, http.StatusNotFound, "This link does not work", "The address is not complete. Copy the whole address from the email.")
		return
	}
	if r.Method != "POST" {
		showPortal(w, 200, "stop", Row{"App": c.Title, "Style": c.Style, "Base": base, "Lang": textsOf(w).code(), "Dir": textsOf(w).side(), "Title": "Stop these emails?", "Action": base + "/stop/" + token})
		return
	}
	if e := a.endMailings(id); e != nil && e != missing {
		log.Print("portal: ", e)
		a.portalStop(w, http.StatusServiceUnavailable, "This page does not answer now", "Try again in a moment.")
		return
	}
	a.portalStop(w, 200, "You get no more of these emails", "We noted it. Emails about something you asked or ordered still come.")
}

// mailingRow is what the page of a campaign shows for one mailing.
func (v *view) mailingRow(id any) Row {
	a := v.a.writer()
	if a.config.Mail == nil || a.config.Mail.Mailings == nil {
		return nil
	}
	c := a.config.Mail.Mailings
	x := a.state.find(c.Resource, idIn(id))
	if x == nil || !v.a.reads(c.Resource, idIn(id)) {
		return nil
	}
	m, n := a.mailing(), a.resource(c.Sent.Resource)
	out := Row{"sent": 0, "waiting": 0, "failed": 0, "answered": 0, "without": c.without(a, x), "next": len(c.next(a, &a.state, x, mostMailed)), "fault": "", "held": nil}
	skipped := []Row{}
	for _, y := range a.state.where(n.Route, n.field(c.Sent.Mailing).Key, x["id"]) {
		if y[n.field(c.Sent.Email).Key] == nil {
			out["failed"] = out["failed"].(int) + 1
			member := a.state.find(c.Members.Resource, num(y[n.field(c.Sent.Member).Key]))
			if route, who, _ := c.person(a, &a.state, member); who != nil && len(skipped) < 10 && v.a.reads(route, num(who["id"])) {
				skipped = append(skipped, Row{"href": v.a.recordPath(route, num(who["id"])), "title": v.a.recordTitle(*a.resource(route), who), "why": v.reason(argString(y, n.field(c.Sent.Problem).Key))})
			}
			continue
		}
		if c.Members.Answered != "" && a.eligible(Action{Resource: c.Members.Resource, Scope: c.Members.Answered}, a.state.find(c.Members.Resource, num(y[n.field(c.Sent.Member).Key]))) {
			out["answered"] = out["answered"].(int) + 1
		}
		switch z := a.state.find(m.r.Route, num(y[n.field(c.Sent.Email).Key])); argString(z, m.status) {
		case mailQueued:
			out["waiting"] = out["waiting"].(int) + 1
		case mailFailed, mailCanceled:
			out["failed"] = out["failed"].(int) + 1
		default:
			out["sent"] = out["sent"].(int) + 1
		}
	}
	out["skipped"], out["problem"] = skipped, v.reason(argString(x, a.resource(c.Resource).field(c.Problem).Key))
	// It goes on by itself. What went wrong is for administrators.
	if held, yes := v.a.heldMail(num(x["id"])); yes {
		why := ""
		if v.a.actor.Role == "admin" {
			why = v.a.main().scrub(held.why)
		}
		out["held"] = Row{"until": held.at.Add(mailingRest).In(v.a.location()).Format("15:04"), "why": why}
	}
	if e := a.mailingFault(v.a.main(), c, x); e != nil {
		out["fault"] = v.reason(v.a.inWords(e.Error()))
	}
	return out
}

// heldMailings lists, for administrators, the mailings with an email that could
// not be saved.
func (a *Engine) heldMailings() []Row {
	if a.config.Mail == nil || a.config.Mail.Mailings == nil || a.actor.Role != "admin" {
		return nil
	}
	c := a.config.Mail.Mailings
	r := a.main().resource(c.Resource)
	var out []Row
	for _, id := range slices.Sorted(maps.Keys(a.main().mailingsHeld)) {
		held, yes := a.heldMail(id)
		x := a.main().state.find(c.Resource, id)
		if !yes || x == nil || x[r.field(c.Status).Key] != c.Live || !a.reads(c.Resource, id) {
			continue
		}
		out = append(out, Row{"key": fmt.Sprintf("held/%d-%d", id, held.at.Unix()), "resource": c.Resource, "id": id, "title": a.recordTitle(*r, x), "number": numberOf(r, id),
			"detail": a.sayWith("An email could not be saved. It goes on at {1}.", held.at.Add(mailingRest).In(a.location()).Format("15:04")), "value": "", "due": "", "href": a.recordPath(c.Resource, id), "actions": []Row{}})
	}
	return out
}

// reason says why something went wrong in the language of the reader, as a
// sentence. The words of an error have no capital and no full stop.
func (v *view) reason(text string) string {
	text = strings.TrimSuffix(text, ".")
	if text == "" {
		return ""
	}
	first, size := utf8.DecodeRuneInString(text)
	if to := v.a.words().message(strings.ToLower(string(first)) + text[size:]); to != strings.ToLower(string(first))+text[size:] {
		return sentence(to)
	}
	return sentence(v.a.words().message(text))
}
