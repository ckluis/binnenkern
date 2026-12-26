package binnenkern

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"html/template"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// userName is the name on the record of a person.
func (a *Engine) userName(user int) string {
	r := a.resource(a.config.IdentityResource)
	if r == nil {
		return ""
	}
	if x := a.state.find(r.Route, user); x != nil {
		return a.recordTitle(*r, x)
	}
	return ""
}

// nameField is the only thing a new person needs, or nothing when the
// application wants to know more. Then the record has to be made first.
func (a *Engine) nameField() string {
	r := a.resource(a.config.IdentityResource)
	if r == nil || slices.Contains(a.guarded(), r.Route) {
		return ""
	}
	name := ""
	for _, f := range r.Fields {
		if f.Key == "id" || f.Key == "version" || f.Optional || f.Default != nil || f.Formula != "" || f.From != "" || f.Derived || f.Managed {
			continue
		}
		if name != "" || f.Type != "string" || len(f.Enum) > 0 {
			return ""
		}
		name = f.Name
	}
	return name
}
func (a *Engine) newUser(name string) (int, error) {
	field := a.nameField()
	if field == "" {
		return 0, refuse("Choose a person who has a record here.")
	}
	x, e := a.write(*a.resource(a.config.IdentityResource), 0, Row{field: name}, "")
	if e != nil {
		return 0, refuse("The name cannot be used: %s", e)
	}
	r := a.resource(a.config.IdentityResource)
	return num(cmp.Or(x["id"], x[r.prefix()+"_id"])), nil
}

type accessPerson struct {
	ID                                 int
	Login, Name, Role, RoleKey, Avatar string
	State, Kind, Seen, Until, User     string
	Self, Program, Stopped             bool
	Team                               map[int]bool
	Passkeys                           int
	// Listed tells that the directory looks after this person, and Grouped that
	// it decides the role as well.
	Listed, Grouped bool
}
type accessOption struct {
	Value, Label, Note string
	Chosen, Team       bool
}
type accessRole struct {
	Key, Label, Note              string
	People                        int
	Opens, Creates, Changes, Runs []string
	Sees                          int
	// Second tells that the role always needs a passkey, and Ready how many of
	// its people have one.
	Second bool
	Ready  int
}

// ago says when something was in the words of a person.
func (v *view) ago(at *time.Time) string {
	if at == nil {
		return v.a.say("Never")
	}
	d := v.a.now().Sub(*at)
	switch {
	case d < 5*time.Minute:
		return v.a.say("just now")
	case d < time.Hour:
		return v.a.sayWith("{1} minutes ago", strconv.Itoa(int(d/time.Minute)))
	case d < 2*time.Hour:
		return v.a.say("1 hour ago")
	case d < 24*time.Hour:
		return v.a.sayWith("{1} hours ago", strconv.Itoa(int(d/time.Hour)))
	}
	return v.a.stamp(at.Format(time.RFC3339Nano))
}
func timeLeft(p *phrases, d time.Duration) string {
	// A link of 72 hours works for 3 days, also a minute after it was made.
	d = d.Round(time.Hour)
	switch h := int(d / time.Hour); {
	case h < 1:
		return p.say("less than an hour")
	case h == 1:
		return p.say("1 hour")
	case h < 48:
		return p.with("{1} hours", strconv.Itoa(h))
	default:
		return p.with("{1} days", strconv.Itoa((h+12)/24))
	}
}
func (v *view) person(x *account, links map[int]time.Time) accessPerson {
	a := v.a.main()
	now := a.door.time()
	p := accessPerson{ID: x.ID, Login: x.Login, Name: cmpOr(a.userName(x.User), x.Name), RoleKey: x.Role, Role: v.a.roleLabel(x.Role), Seen: v.ago(x.Seen), Program: x.Program, Team: map[int]bool{}, Passkeys: len(x.Passkeys)}
	if x.Program {
		p.User, p.Name = p.Name, x.Login
	}
	p.Self = v.visit != nil && v.visit.account == x.ID
	for _, part := range strings.Fields(p.Name) {
		if r := []rune(part); len([]rune(p.Avatar)) < 2 {
			p.Avatar += strings.ToUpper(string(r[0]))
		}
	}
	for _, id := range x.Team {
		p.Team[id] = true
	}
	if l := x.Listed; l != nil && !l.Gone && a.door.listed() != nil {
		p.Listed, p.Grouped = true, l.Grouped
	}
	until, linked := links[x.ID]
	_, role := a.config.Policies[x.Role]
	switch {
	case x.Stopped:
		p.State, p.Kind, p.Stopped = v.a.say("Stopped"), "off", true
	case !role && x.Role != "admin":
		p.State, p.Kind = v.a.say("Role no longer exists"), "warn"
	case a.state.find(a.config.IdentityResource, x.User) == nil:
		p.State, p.Kind = v.a.say("Person no longer exists"), "warn"
	case x.Expires != nil && !now.Before(*x.Expires):
		p.State, p.Kind = v.a.say("Ended"), "off"
	case x.invited() && linked && now.Before(until):
		p.State, p.Kind = v.a.sayWith("Invited, link works for {1}", timeLeft(v.a.words(), until.Sub(now))), "new"
	case x.invited() && x.Listed != nil:
		p.State, p.Kind = v.a.say("Not signed in yet"), "new"
	case x.invited():
		p.State, p.Kind = v.a.say("Invited, link is too old"), "warn"
	case x.locked():
		p.State, p.Kind = v.a.say("Locked, needs a new link"), "warn"
	default:
		p.State, p.Kind = v.a.say("Active"), "on"
	}
	if x.Expires != nil {
		p.Until = v.a.fullDate(x.Expires.Format(time.DateOnly))
	}
	return p
}

// signin tells a page whether its viewer has a session here, and may look after
// the sign-ins of others.
func (v *view) signin() Row {
	a := v.a.main()
	outsiders := v.a.invites(v.a.policy == nil)
	if a.door == nil || v.visit == nil {
		return Row{"mine": false, "people": false, "outsiders": outsiders}
	}
	return Row{"outsiders": outsiders, "mine": v.visit.session != nil, "people": v.a.policy == nil && (v.visit.person == nil || v.visit.person.Role == "admin")}
}

// explain says in words what a role may do. It asks the same rules that a
// request of the role meets.
func (a *Engine) explainRole(role string) accessRole {
	out := accessRole{Key: role, Label: a.roleLabel(role)}
	if c := a.config.Accounts; c != nil {
		out.Note = c.Roles[role].Note
	}
	if role == "admin" {
		out.Note = cmpOr(out.Note, a.say("Sees and changes everything, and decides who may sign in."))
		return out
	}
	b := a.as(Identity{Login: "rights", User: -1, Role: role})
	word := func(route string) string {
		if r := a.resource(route); r != nil {
			return r.noun()
		}
		return a.labelOf(route)
	}
	for _, page := range b.policy.Pages {
		if b.opens(page) {
			out.Opens = append(out.Opens, word(page))
		}
	}
	for _, r := range a.model {
		if b.resource(r.Route) == nil || a.isLine(r.Route) {
			continue
		}
		out.Sees++
		if b.mayWrite(r.Route, false, false) {
			out.Creates = append(out.Creates, word(r.Route))
		}
		if b.mayWrite(r.Route, true, false) {
			out.Changes = append(out.Changes, word(r.Route))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(a.config.Actions)) {
		if b.permits(name, true, false) {
			out.Runs = append(out.Runs, cmpOr(a.config.Actions[name].Label, a.word(name)))
		}
	}
	for _, list := range []*[]string{&out.Opens, &out.Creates, &out.Changes, &out.Runs} {
		slices.Sort(*list)
		*list = slices.Compact(*list)
	}
	return out
}

func (v *view) accessPage() (template.HTML, error) {
	a := v.a.main()
	b := a.door
	if b == nil || v.visit == nil || v.path != "/access" && v.path != "/my_access" || v.path == "/access" && v.a.policy != nil {
		return "", nil
	}
	name, data := "people", Row{"Done": v.visit.done, "Wrong": v.visit.wrong, "Shortest": shortestPassword, "App": b.name}
	mine := v.path == "/my_access"
	id := parseID(v.args.Get("person"))
	if n := parseID(v.visit.form.Get("person")); n > 0 {
		id = n
	}
	if mine {
		name, id = "mine", v.visit.account
		switch v.args.Get("done") {
		case "password":
			data["Done"] = "Your password is changed. Every other browser has to sign in again."
		case "out":
			data["Done"] = "Every other browser is signed out."
		case "added":
			data["Done"] = "Your passkey is ready. You can sign in with it from now on."
		case "named":
			data["Done"] = "The passkey has its new name."
		case "remove":
			data["Done"] = "The passkey is removed. It no longer opens this application."
		case "single":
			data["Done"] = "Your password is enough to sign in from now on."
		case "both":
			data["Done"] = "Your password needs a passkey as well from now on."
		}
	}
	tab := v.args.Get("tab")
	if !slices.Contains([]string{"keys", "roles", "log", "provider", "directory"}, tab) || id > 0 {
		tab = "people"
	}
	var all []*account
	links := map[int]time.Time{}
	var sessions []session
	var notes []accountNote
	const most = 50
	if e := b.store.change(context.Background(), func(t accountTx) (e error) {
		if all, e = t.accounts(); e != nil {
			return e
		}
		if links, e = t.links(); e != nil {
			return e
		}
		if id > 0 {
			if sessions, e = t.sessions(id); e != nil {
				return e
			}
		}
		if id > 0 || tab == "log" {
			notes, e = t.notes(id, parseID(v.args.Get("before")), most+1)
		}
		return e
	}); e != nil {
		return "", e
	}
	if len(notes) > most {
		notes = notes[:most]
		data["Older"] = notes[most-1].ID
	}
	names := map[string]string{}
	var people, programs []accessPerson
	taken := map[int]bool{}
	count := map[string]int{}
	total, ready := map[string]int{}, map[string]int{}
	var shown *accessPerson
	var chosen *account
	for _, x := range all {
		p := v.person(x, links)
		names[x.Login] = p.Name
		if x.Program {
			programs = append(programs, p)
		} else {
			people = append(people, p)
			taken[x.User] = true
			count[p.Kind]++
			if !x.Stopped {
				total[x.Role]++
				if len(x.Passkeys) > 0 {
					ready[x.Role]++
				}
			}
		}
		if x.ID == id {
			shown, chosen = &p, x
		}
	}
	order := map[string]int{"warn": 0, "new": 1, "on": 2, "off": 3}
	slices.SortStableFunc(people, func(x, y accessPerson) int {
		return cmp.Or(cmp.Compare(order[x.Kind], order[y.Kind]), cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)))
	})
	type line struct{ At, Who, What, By, From string }
	var history []line
	for _, n := range notes {
		x := line{At: v.a.stamp(n.At.Format(time.RFC3339Nano)), Who: cmpOr(names[n.Who], n.Who), What: v.a.words().message(n.What), By: cmpOr(names[n.By], n.By)}
		if n.By == n.Who {
			x.By = ""
		}
		x.From = strings.TrimPrefix(strings.TrimPrefix(n.Device+", "+n.Address, ", "), "A program, ")
		x.From = strings.TrimSuffix(x.From, ", ")
		history = append(history, x)
	}
	type open struct {
		Device, Address, Seen, Started string
		Here                           bool
	}
	var browsers []open
	for _, s := range sessions {
		if b.time().Sub(s.Seen) < sessionIdle && b.time().Sub(s.Started) < b.lasts(chosen) {
			browsers = append(browsers, open{s.Device, s.Address, v.ago(&s.Seen), v.a.stamp(s.Started.Format(time.RFC3339Nano)), v.visit.session != nil && v.visit.session.Hash == s.Hash})
		}
	}
	form := v.visit.form
	data["People"], data["Keys"], data["Log"], data["Browsers"], data["Person"] = people, programs, history, browsers, shown
	data["Tab"], data["Active"], data["Invited"], data["Stopped"], data["Attention"] = tab, count["on"], count["new"], count["off"], count["warn"]
	data["Open"], data["Mails"], data["Provider"] = a.open(), a.mailsLinks(), a.opt.Federation != nil
	data["Link"], data["Key"] = v.visit.offer, v.visit.key
	data["Inviting"], data["Form"] = form.Get("do") == "invite" || form.Get("do") == "key", Row{"Login": form.Get("login"), "Name": form.Get("name"), "Subject": form.Get("subject")}
	on := b.house()
	data["House"] = on
	if mine {
		if chosen == nil {
			return "", nil
		}
		data["Words"] = chosen.Secret != "" && !on.closes(chosen)
		type key struct {
			ID, Name, Added, Used string
			Synced, Elsewhere     bool
		}
		var keys []key
		for _, k := range chosen.Passkeys {
			keys = append(keys, key{k.ID, k.Name, v.a.stamp(k.Added.Format(time.RFC3339Nano)), v.ago(k.Used), k.Synced, k.Place != v.visit.at.host})
		}
		data["Passkeys"], data["Single"], data["Asked"], data["Able"], data["Device"] = keys, chosen.Single, b.asks(chosen.Role), v.visit.at.host != "", v.visit.device
		data["Wanted"] = wantedText(a.wanted("", chosen, v.visit.at))
		return v.a.accessPart(name, data)
	}
	data["Again"] = "/" + a.opt.AppPrefix + "/access?tab=provider"
	data["SAML"] = strings.TrimSuffix(v.visit.back, "provider") + "saml"
	data["Houses"], data["Return"], data["Can"], data["Closed"] = a.opt.Federation == nil && !a.external, v.visit.back, v.visit.session != nil, on != nil && on.Only
	if tab == "provider" {
		if on == nil {
			on = &signOn{}
		}
		if form.Get("do") == "connect" {
			on = &signOn{Name: form.Get("name"), Issuer: form.Get("issuer"), Client: form.Get("client"), Trust: form.Get("trust") == "yes", Kind: form.Get("kind"), From: form.Get("from")}
			data["Pasted"] = form.Get("metadata")
		}
		data["Asked"], data["Saml"] = on, on.saml()
		if until := b.house().certified(); !until.IsZero() {
			data["Until"], data["Late"] = v.a.fullDate(until.Format(time.DateOnly)), until.Before(b.time())
		}
		switch v.args.Get("done") {
		case "connect":
			data["Done"] = "The provider answered and is set up. Now try it yourself."
		case "only":
			data["Done"] = "Passwords are closed. Administrators keep theirs."
		case "both":
			data["Done"] = "People can use a password again."
		case "remove":
			data["Done"] = "The provider is removed. Who never had a password needs a link for one, from their page under People."
		}
		through := 0
		for _, x := range all {
			if b.house() != nil && strings.HasPrefix(x.Provider, b.house().names()) {
				through++
			}
		}
		data["Came"] = through
	}
	if d := b.listed(); tab == "directory" {
		v.directoryPart(data, d, all)
	}
	if id > 0 && shown == nil {
		data["Wrong"] = cmp.Or(v.visit.wrong, "This sign-in does not exist any more.")
	} else if shown != nil {
		name = "person"
		data["Whole"] = chosen.live(b.time())
		data["Invitation"] = chosen.invited()
		data["Federated"] = chosen.Subject != "" || on.closes(chosen)
		data["Comes"] = on != nil && strings.HasPrefix(chosen.Provider, on.names())
	}
	role := form.Get("role")
	if shown != nil {
		role = shown.RoleKey
	}
	if d := b.listed(); tab == "directory" && role == "" && d != nil {
		role = d.Role
	}
	var roles []accessOption
	teams := false
	for _, key := range a.roleNames() {
		note := v.a.config.Accounts.Roles[key].Note
		team := len(a.config.Policies[key].Owner) > 0
		if a.open() && key != "admin" || tab == "directory" && key == "admin" {
			continue
		}
		teams = teams || team
		roles = append(roles, accessOption{Value: key, Label: v.a.roleLabel(key), Note: note, Chosen: key == role, Team: team})
	}
	data["Roles"], data["Teams"] = roles, teams
	r := a.resource(a.config.IdentityResource)
	var users, others []accessOption
	for _, x := range a.state.all(r.Route) {
		n := num(x["id"])
		o := accessOption{Value: fmt.Sprint(n), Label: a.recordTitle(*r, x), Chosen: parseID(form.Get("user")) == n}
		others = append(others, o)
		if !taken[n] {
			users = append(users, o)
		}
	}
	byLabel := func(x, y accessOption) int { return cmp.Compare(strings.ToLower(x.Label), strings.ToLower(y.Label)) }
	slices.SortStableFunc(users, byLabel)
	slices.SortStableFunc(others, byLabel)
	if shown != nil {
		others = slices.DeleteFunc(others, func(o accessOption) bool { return parseID(o.Value) == chosen.User })
		for i := range others {
			others[i].Chosen = shown.Team[parseID(others[i].Value)]
		}
	} else {
		for i := range others {
			others[i].Chosen = false
		}
	}
	var offices []accessOption
	for _, p := range a.places(Identity{Role: "admin"}) {
		o := accessOption{Value: p.Word, Label: p.Name, Chosen: p.Here}
		switch {
		case chosen != nil:
			o.Chosen = Identity{Role: "one", Companies: chosen.Companies}.worksIn(strings.TrimPrefix(p.Word, "first"))
		case tab == "directory" && len(form["company"]) == 0 && b.listed() != nil:
			o.Chosen = Identity{Role: "one", Companies: b.listed().Companies}.worksIn(strings.TrimPrefix(p.Word, "first"))
		case len(form["company"]) > 0:
			o.Chosen = slices.Contains(form["company"], p.Word)
		}
		offices = append(offices, o)
	}
	data["Companies"] = offices
	data["Users"], data["Others"], data["NewName"] = users, others, a.nameField() != ""
	if tab == "roles" {
		var list []accessRole
		for _, key := range a.roleNames() {
			x := v.a.full().explainRole(key)
			x.People, x.Ready, x.Second = total[key], ready[key], b.asks(key)
			list = append(list, x)
		}
		data["Explained"] = list
	}
	return v.a.accessPart(name, data)
}
func (a *Engine) accessPart(name string, data Row) (template.HTML, error) {
	var b bytes.Buffer
	e := accountPages.execute(&b, name, data, a.words())
	return template.HTML(b.String()), e
}

// directoryPart fills the tab about the directory of the company.
func (v *view) directoryPart(data Row, d *directory, all []*account) {
	switch v.args.Get("done") {
	case "start":
		data["Done"] = "The directory can start. Copy the key into it now."
	case "renew":
		data["Done"] = "There is a new key. The older one no longer works."
	case "end":
		data["Done"] = "The directory is disconnected. Everybody stays as they are, and you look after them here again."
	case "save":
		data["Done"] = "This is saved, and everybody has the role that follows from it."
	}
	if v.visit.wrong != "" {
		data["Done"] = ""
	}
	data["At"] = strings.TrimSuffix(v.visit.back, "/login/provider") + directoryPath
	data["Fits"] = v.a.main().nameField() != ""
	if d == nil {
		return
	}
	type team struct {
		ID, Name, Role string
		People, Order  int
	}
	var teams []team
	for i, g := range d.Groups {
		teams = append(teams, team{g.ID, g.Name, g.Role, len(g.Members), i + 1})
	}
	kept := 0
	for _, x := range all {
		if x.Listed != nil && !x.Listed.Gone {
			kept++
		}
	}
	seen := v.a.main().door.time()
	data["Directory"] = Row{"End": d.End, "Since": v.a.stamp(d.Since.Format(time.RFC3339Nano)), "Seen": v.ago(d.Seen), "Quiet": d.Seen == nil, "People": kept, "Groups": teams, "Several": len(teams) > 1, "Stale": d.Seen != nil && seen.Sub(*d.Seen) > 7*24*time.Hour}
}
