package binnenkern

import (
	"bytes"
	"context"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const outsidersPath = "/outsiders"

// invites tells whether the caller lets people outside in.
func (a *Engine) invites(editor bool) bool {
	p := a.config.Portal
	return p != nil && a.main().lobby != nil && (a.policy == nil && editor || a.policy != nil && slices.Contains(p.Stewards, a.actor.Role))
}

// contactFor finds a person outside whom the caller can see, with the address.
// Who may not read the address cannot decide who gets in with it.
func (a *Engine) contactFor(id int) (person Row, address string, party int) {
	p, root := a.config.Portal, a.main()
	r := a.resource(p.People)
	if r == nil || r.field(p.Address) == nil || r.field(p.Party) == nil {
		return nil, "", 0
	}
	x, full := a.state.find(p.People, id), root.state.find(p.People, id)
	if x == nil || full == nil {
		return nil, "", 0
	}
	f := r.field(p.Address)
	if a.policy != nil && f.Privacy != nil && !slices.Contains(a.actor.Purposes, f.Privacy.Purpose) {
		return nil, "", 0
	}
	party = num(full[r.field(p.Party).Key])
	if a.state.find(r.field(p.Party).Ref, party) == nil {
		return nil, "", 0
	}
	return full, tidyLogin(argString(full, f.Key)), party
}

// outsider is what a page about a person says about their way in.
func (a *Engine) outsider(id any) Row {
	if !a.invites(a.policy == nil) {
		return nil
	}
	n := idIn(id)
	person, address, _ := a.contactFor(n)
	if person == nil {
		return nil
	}
	out := Row{"id": n, "address": address, "href": outsidersPath + "?person=" + plain(float64(n)), "state": "none", "label": a.say("No access")}
	if x := a.main().lobby.door.find(func(x *account) bool { return x.User == n }); x != nil {
		out["state"], out["label"] = a.main().outsiderState(x, a)
	}
	return out
}

// outsiderState says in a word of the reader whether somebody outside gets in.
func (a *Engine) outsiderState(x *account, reader *Engine) (kind, label string) {
	switch {
	case x.Stopped:
		return "off", reader.say("Stopped")
	case a.patron(x, "") == nil:
		return "warn", reader.say("Invite again")
	case x.invited():
		return "new", reader.say("Invited")
	case x.locked():
		return "warn", reader.say("Locked")
	}
	return "on", reader.say("Has access")
}

// outsidersHTTP serves the page where people here decide who comes into the
// portal.
func (a *Engine) outsidersHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if r.URL.Path != outsidersPath || a.config.Portal == nil {
		return false
	}
	v := visitOf(r)
	if !a.invites(editor) || v != nil && v.person != nil && v.person.Program {
		result(w, nil, forbidden)
		return true
	}
	if v == nil {
		v = &visit{visitor: caller(r)}
	}
	if v.login == "" {
		v.login = cmpOr(a.actor.Login, "the open workspace")
	}
	r = r.WithContext(context.WithValue(r.Context(), visitKey{}, v))
	switch r.Method {
	case "GET", "HEAD":
	case "POST":
		form, ok := formOf(w, r)
		if !ok {
			return true
		}
		v.form = form
		if e := a.letIn(r, form, v); e != nil {
			v.wrong = complain(e)
		}
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return true
	}
	w.Header().Set("Referrer-Policy", "same-origin")
	if a.hasPage(outsidersPath[1:], "index.html") && a.opens(outsidersPath[1:]) {
		a.page(w, r, []string{outsidersPath[1:]})
		return true
	}
	body, e := a.newView(r).outsidersPage()
	if e != nil {
		http.Error(w, e.Error(), 500)
		return true
	}
	if door := a.main().door; door != nil {
		a.main().doorPage(w, 200, "shell", Row{"Body": body, "Mine": v.session != nil, "People": true})
		return true
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte("<!doctype html><html lang=\"en\"><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\"><title>Customer portal</title><link rel=\"stylesheet\" href=\"/portal/accounts.css\"><main>" + string(body) + "</main></html>"))
	return true
}

// letIn invites somebody outside, or keeps them out. The caller holds the lock.
func (a *Engine) letIn(r *http.Request, form url.Values, v *visit) error {
	root, ctx := a.main(), r.Context()
	b := root.lobby.door
	id := parseID(form.Get("person"))
	person, address, party := a.contactFor(id)
	if person == nil {
		return refuse("Choose somebody whose email address you can see.")
	}
	name := cmpOr(root.personName(person), address)
	if _, e := b.look(ctx, ""); e != nil {
		return e
	}
	x := b.find(func(x *account) bool { return x.User == id })
	do := form.Get("do")
	if do == "" && form.Get("mail") != "" {
		do = "invite"
	}
	switch do {
	case "invite":
		if !loginName.MatchString(address) || !strings.Contains(address, "@") {
			return refuse("%s needs an email address first.", name)
		}
		// The invitation is for the address and the customer of today. An older
		// one for something else ends, with everybody who came in with it.
		if x != nil && (x.Login != address || x.Party != party) {
			if e := b.store.change(ctx, func(t accountTx) error {
				if e := t.drop(x.ID); e != nil {
					return e
				}
				return t.note(accountNote{At: b.time(), Account: x.ID, Who: x.Login, By: v.login, What: "Replaced, because the details changed", Address: v.address, Device: v.device})
			}); e != nil {
				return e
			}
			x = nil
		}
		first := x == nil || x.invited()
		if x == nil {
			x = &account{Login: address, Name: name, Role: portalWord, User: id, Party: party}
			if e := b.add(ctx, x, v.visitor, "Invited to the portal"); e != nil {
				return e
			}
		} else if x.Stopped {
			return refuse("Let %s back in first.", name)
		}
		during, words := resetFor, "one day"
		if first {
			during, words = invitationFor, "three days"
		}
		token, e := b.link(ctx, x.ID, v.visitor, during, "Got a link to set a password")
		if e != nil {
			return e
		}
		base := a.main().opt.Address
		if base == "" {
			base = "http://" + r.Host
			if root.overHTTPS(r) {
				base = "https://" + r.Host
			}
		}
		link := root.lobby.joinAddress(base, token)
		if form.Get("mail") != "" && root.lobby.mailsLinks() {
			// The link goes only to the address, so nobody here has it.
			b.mailed.Add(1)
			to, speech := *x, a.partyWords(a.config.Portal.People, id).customers()
			go func() {
				defer b.mailed.Done()
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
				defer cancel()
				if e := root.lobby.mailLink(ctx, &to, link, words, first, speech); e != nil {
					log.Print("portal: ", e)
				}
			}()
			v.done = v.words.with("An email with a link is on its way to {1}. It works once, for {2}.", address, v.words.say(words))
		} else {
			v.offer = link
			v.done = v.words.with("{1} can choose a password with this link. It works once, for {2}.", name, v.words.say(words))
		}
	case "stop", "back":
		if x == nil {
			return missing
		}
		stop := do == "stop"
		what := "Let back in"
		v.done = v.words.with("{1} can sign in again.", name)
		if stop {
			what, v.done = "Access stopped", v.words.with("{1} can no longer come in. What they wrote stays.", name)
		}
		if e := b.alter(ctx, x.ID, v.visitor, what, func(_ accountTx, x *account) (string, error) { x.Stopped = stop; return "", nil }); e != nil {
			return e
		}
	default:
		return refuse("Choose what to do.")
	}
	_, e := b.look(ctx, "")
	return e
}

// shutOut removes the sign-in of a person whose personal data is removed.
func (a *Engine) shutOut(route string, id int) error {
	if a.lobby == nil || a.config.Portal == nil || route != a.config.Portal.People {
		return nil
	}
	b, ctx := a.lobby.door, context.Background()
	if e := b.store.change(ctx, func(t accountTx) error {
		all, e := t.accounts()
		for _, x := range all {
			if e == nil && x.User == id {
				if e = t.drop(x.ID); e == nil {
					e = t.note(accountNote{At: b.time(), Account: x.ID, What: "Personal data removed"})
				}
			}
		}
		return e
	}); e != nil {
		return e
	}
	_, e := b.look(ctx, "")
	return e
}

type outsiderRow struct {
	ID                                                  int
	Name, Initial, Address, Customer, Kind, State, Seen string
	Account, Stopped, Mails                             bool
}

// outsidersPage is the content of the page about people outside.
func (v *view) outsidersPage() (template.HTML, error) {
	a := v.a
	root := a.main()
	if v.visit == nil || !a.invites(a.policy == nil) {
		return "", forbidden
	}
	p, b := a.config.Portal, root.lobby.door
	customers := a.resource(a.resource(p.People).field(p.Party).Ref)
	row := func(id int) *outsiderRow {
		person, address, party := a.contactFor(id)
		if person == nil {
			return nil
		}
		out := &outsiderRow{ID: id, Name: cmpOr(root.personName(person), address), Address: address, Customer: root.recordTitle(*customers, root.state.find(customers.Route, party)), Kind: "off", State: a.say("No access"), Mails: root.lobby.mailsLinks()}
		out.Initial = strings.ToUpper(string([]rune(out.Name + "?")[:1]))
		if x := b.find(func(x *account) bool { return x.User == id }); x != nil {
			out.Kind, out.State = root.outsiderState(x, a)
			out.Account, out.Stopped, out.Seen = true, x.Stopped, v.ago(x.Seen)
		}
		return out
	}
	data := Row{"Title": p.Title, "Done": v.visit.done, "Wrong": v.visit.wrong, "Link": v.visit.offer, "Mails": root.lobby.mailsLinks(), "Home": "/" + root.lobby.opt.AppPrefix + "/"}
	id := parseID(cmpOr(v.args.Get("person"), v.visit.form.Get("person")))
	if id > 0 {
		if one := row(id); one != nil {
			data["One"] = one
		} else if data["Wrong"] == "" {
			data["Wrong"] = "Choose somebody whose email address you can see."
		}
	}
	var list []*outsiderRow
	for _, x := range b.list() {
		if y := row(x.User); y != nil {
			list = append(list, y)
		}
	}
	slices.SortStableFunc(list, func(x, y *outsiderRow) int {
		return strings.Compare(strings.ToLower(x.Customer+" "+x.Name), strings.ToLower(y.Customer+" "+y.Name))
	})
	data["People"] = list
	if q := strings.ToLower(strings.TrimSpace(v.args.Get("find"))); q != "" {
		var found []*outsiderRow
		for _, x := range a.state.all(p.People) {
			if y := row(num(x["id"])); y != nil && strings.Contains(strings.ToLower(y.Name+" "+y.Address+" "+y.Customer), q) {
				if found = append(found, y); len(found) == 20 {
					break
				}
			}
		}
		data["Find"], data["Found"] = v.args.Get("find"), found
	}
	var forms []Row
	for _, name := range sortedKeys(p.Forms) {
		forms = append(forms, Row{"Title": p.Forms[name].Title, "Href": "/" + root.lobby.opt.AppPrefix + "/form/" + name})
	}
	data["Forms"] = forms
	var out bytes.Buffer
	e := portalTemplates.execute(&out, "outsiders", data, a.words())
	return template.HTML(out.String()), e
}
