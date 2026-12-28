package binnenkern

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// mailAsked is what this server remembers between leaving for a provider and
// coming back.
type mailAsked struct {
	Provider, Company, Client, Back, Verifier string
	Box, User, Days                           int
	Send, Less                                bool // Less: a right to send was given up at the start
}

const (
	mailSignPath   = "/api/mailbox/"
	mailSignAny    = "sign-in"
	mailSignKind   = "mailbox"
	mailSignCookie = "_box"
)

// mailDays are how far back somebody can let the first round go.
var mailDays = []int{1, 3, 7, 14, 30, 90}

// mailSignBack is where a provider sends people back to. All companies of a
// workspace share it, because it is registered at the provider letter by
// letter.
func (a *Engine) mailSignBack(base, provider string) string { return base + mailSignPath + provider }

// mailSignHTTP connects mailboxes. It runs before the engine is held, because
// it asks the provider, and nobody else should wait for that.
func (root *Engine) mailSignHTTP(w http.ResponseWriter, r *http.Request) bool {
	id, ok := strings.CutPrefix(r.URL.Path, mailSignPath)
	if c := root.announced.Load().Mail; !ok || c == nil || c.Boxes == nil || root.door == nil || mailMakerOf(id) == nil && id != mailSignAny {
		return false
	}
	p := mailMakerOf(id)
	if p == nil && r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return true
	}
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	// The address of this page holds a code.
	h.Set("Referrer-Policy", "no-referrer")
	switch r.Method {
	case "GET":
		root.mailReturns(w, r, p)
	case "POST":
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		raw, e := io.ReadAll(r.Body)
		if e == nil {
			r.Body = io.NopCloser(strings.NewReader(string(raw)))
			e = r.ParseForm()
		}
		if e != nil {
			http.Error(w, "Invalid form", 400)
			return true
		}
		if p == nil {
			// A form with a button for each provider.
			if p = mailMakerOf(r.PostForm.Get("start")); p == nil {
				result(w, nil, fmt.Errorf("choose a provider"))
				return true
			}
			r.PostForm.Set("do", "start")
		}
		root.mailSigns(w, r, p)
	default:
		h.Set("Allow", "GET, POST")
		w.WriteHeader(405)
	}
	return true
}

// mailCaller is who asks for something about the mailboxes, and what they may.
type mailCaller struct {
	user    int
	admin   bool // sets up the application
	inside  bool // is in the mailbox
	name    string
	box     int
	address string
	page    string
	settled bool // in the mail settings of the server
	lists   string
}

func (root *Engine) mailCaller(r *http.Request, box int) (*mailCaller, error) {
	release, e := root.acquire(!root.distant())
	if e != nil {
		return nil, fmt.Errorf("Model refresh failed")
	}
	defer release()
	id, _, ok := root.authenticate(r)
	v := visitOf(r)
	if !ok || root.access(r, id) != nil || !root.works(id) || v == nil || v.person == nil || v.person.Program || id.User <= 0 {
		return nil, forbidden
	}
	p := root.post()
	if p == nil {
		return nil, missing
	}
	c := &mailCaller{user: id.User, admin: id.Role == "admin", name: cmp.Or(root.named(id.User), id.Login), box: box}
	c.lists = "/" + p.Resource
	if box == 0 {
		return c, nil
	}
	x := p.full.state.find(p.Resource, box)
	c.inside = root.member(&p.full.state, p.Resource, box, id.User)
	if x == nil || !c.inside && !c.admin {
		return nil, missing
	}
	c.address, c.page = argString(x, p.address), "/"+joinRecord(p.Resource, box)
	c.settled = root.inSettings(c.address)
	return c, nil
}

func (root *Engine) mailSigns(w http.ResponseWriter, r *http.Request, p *mailMaker) {
	form := r.PostForm
	c, e := root.mailCaller(r, parseID(form.Get("box")))
	if e != nil {
		result(w, nil, e)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	plain := r.Header.Get("Accept") != "application/json"
	done := func(page, word string) {
		to := page
		if word != "" {
			to += "?mail=" + word
		}
		if plain {
			http.Redirect(w, r, "/"+root.opt.AppPrefix+to, 303)
			return
		}
		reply(w, Row{"href": to})
	}
	switch do := form.Get("do"); do {
	case "app", "forget":
		if !c.admin {
			e = forbidden
		} else if do == "app" {
			e = root.keepMailApp(p, form, c.name)
		} else {
			e = root.forgetMailApp(ctx, p)
		}
		if e != nil {
			result(w, nil, e)
			return
		}
		root.mailNote(r, c.user, p.name+": the application for mailboxes "+map[string]string{"app": "was set up", "forget": "was removed"}[do])
		done(c.lists, "")
	case "disconnect":
		if c.box == 0 {
			result(w, nil, missing)
			return
		}
		// Whoever sets up the mailbox may end this as well. That opens nothing.
		if x, e := root.signedIn(c.box); e != nil || x == nil || x.Provider != p.id {
			result(w, nil, cmp.Or(e, missing))
			return
		}
		_, sure, e := root.leaveMail(ctx, c.box)
		if e == nil {
			e = root.clearSigned(c.box)
		}
		if e != nil {
			result(w, nil, e)
			return
		}
		root.mailNote(r, c.user, fmt.Sprintf("Mailbox %d was disconnected from %s", c.box, p.name))
		word := "left-" + p.id
		if sure {
			word = "withdrawn"
		}
		done(c.page, word)
	case "start":
		to, token, e := root.mailLeaves(r, p, c, form)
		if e != nil {
			result(w, nil, e)
			return
		}
		root.writeNamed(w, r, mailSignCookie, token)
		if !plain {
			reply(w, Row{"away": to})
			return
		}
		// A form may not lead to another site, so without a script somebody
		// follows a link.
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><html><head><title>%s</title></head><body><p><a href="%s">%s</a></p></body></html>`, p.name, html.EscapeString(to), html.EscapeString("Continue to "+p.name))
	default:
		result(w, nil, fmt.Errorf("choose start, disconnect, app or forget"))
	}
}

// mailNote keeps in the list of sign-ins who connected what.
func (root *Engine) mailNote(r *http.Request, user int, what string) {
	v, b := visitOf(r), root.door
	x := v.person
	if e := b.store.change(r.Context(), func(t accountTx) error {
		return t.note(accountNote{At: b.time(), Account: x.ID, Who: x.Login, What: cut(what, 300), Address: v.address, Device: v.device})
	}); e != nil {
		log.Print("accounts: ", e)
	}
}

// keepMailApp saves how the provider knows this application.
func (root *Engine) keepMailApp(p *mailMaker, form url.Values, by string) error {
	client, secret, tenant := strings.TrimSpace(form.Get("client")), strings.TrimSpace(form.Get("secret")), strings.TrimSpace(form.Get("tenant"))
	if !mailCodes.MatchString(client) {
		return refuse("This does not look like a client ID of %s.", p.name)
	}
	if tenant != "" && (p.id != "microsoft" || !mailTenants.MatchString(tenant)) {
		return refuse("This does not look like the ID of a directory.")
	}
	b, e := root.mailBook()
	if e != nil {
		return e
	}
	old := b.Apps[p.id]
	if !mailCodes.MatchString(secret) {
		return refuse("This does not look like a client secret of %s.", p.name)
	}
	x := &mailApp{Client: client, Tenant: tenant, Local: len(root.opt.PrivacyKey) == 0, At: time.Now().UTC().Truncate(time.Microsecond), By: by}
	if old != nil && old.Client != x.Client && slices.ContainsFunc(mailValues(b.Boxes), func(y *mailAccess) bool { return y.Provider == p.id }) {
		return refuse("Mailboxes are connected with the other client ID. Remove that one first.")
	}
	return root.changeMailBook(func(b *mailBook, key *Engine) (e error) {
		if x.Secret, e = key.appSecret(p.id, x, secret, true); e != nil {
			log.Print("The codes for mailboxes could not be encrypted")
			return refuse("The codes cannot be kept safely on this server.")
		}
		b.Apps[p.id] = x
		return nil
	})
}
func mailValues(m map[int]*mailAccess) (out []*mailAccess) {
	for _, x := range m {
		out = append(out, x)
	}
	return
}

// forgetMailApp ends every mailbox that was connected with it as well.
func (root *Engine) forgetMailApp(ctx context.Context, p *mailMaker) error {
	b, e := root.mailBook()
	if e != nil {
		return e
	}
	for id, x := range b.Boxes {
		if x.Provider != p.id {
			continue
		}
		if _, _, e := root.leaveMail(ctx, id); e != nil && !errors.Is(e, missing) {
			return e
		}
		if e := root.clearSigned(id); e != nil {
			return e
		}
	}
	return root.changeMailBook(func(b *mailBook, _ *Engine) error {
		delete(b.Apps, p.id)
		return nil
	})
}

// clearSigned takes away how far a mailbox was read and what was wrong with it.
func (root *Engine) clearSigned(box int) error {
	return root.boxNote(box, "", "", &boxLock{})
}

// mailLeaves remembers who leaves, and returns where to.
func (root *Engine) mailLeaves(r *http.Request, p *mailMaker, c *mailCaller, form url.Values) (to, token string, e error) {
	days, _ := strconv.Atoi(form.Get("days"))
	send := form.Get("send") == "true"
	switch {
	case c.box == 0:
		return "", "", missing
	case !c.inside:
		return "", "", refuse("Only somebody in this mailbox can connect it.")
	case c.settled:
		return "", "", refuse("The server already reads this mailbox, by its own settings.")
	case !slices.Contains(mailDays, days):
		return "", "", refuse("Choose how many days back the emails are read.")
	}
	b, e := root.mailBook()
	if e != nil {
		return "", "", e
	}
	app := b.Apps[p.id]
	if app == nil {
		return "", "", refuse("An administrator has to set up %s first.", p.name)
	}
	less := false
	if x := b.Boxes[c.box]; x != nil && x.Provider != p.id {
		return "", "", refuse("This mailbox is connected with %s. Disconnect it first.", mailMakerName(x.Provider))
	} else if x != nil && x.Send && !send {
		// From now on nothing leaves, also when somebody turns back halfway.
		if e := root.changeMailBook(func(b *mailBook, _ *Engine) error {
			if y := b.Boxes[c.box]; y != nil {
				y.Send, less = false, true
			}
			return nil
		}); e != nil {
			return "", "", e
		}
	}
	token, hash := newToken()
	verifier, _ := newToken()
	back := root.mailSignBack(root.publicBase(r), p.id)
	asked := mailAsked{Provider: p.id, Company: root.opt.Company, Client: app.Client, Back: back, Verifier: verifier, Box: c.box, User: c.user, Days: days, Send: send, Less: less}
	d, v := root.door, visitOf(r)
	if e = d.store.change(r.Context(), func(t accountTx) error {
		if e := t.prune(d.time()); e != nil {
			return e
		}
		n, e := t.pendings(v.address)
		if e != nil {
			return e
		}
		if n >= mostPending {
			return waiting{pendingFor}
		}
		return t.pend(pending{Hash: hash, Kind: mailSignKind, Account: v.person.ID, Address: v.address, Expires: d.time().Add(pendingFor), Body: string(encode(asked))})
	}); e != nil {
		return "", "", e
	}
	sum := sha256.Sum256([]byte(verifier))
	u, e := url.Parse(p.at(root, "asks", app.Tenant))
	if e != nil {
		return "", "", fmt.Errorf("%s cannot be reached.", p.name)
	}
	q := u.Query()
	for name, value := range p.more {
		q[name] = value
	}
	// The word of the company goes first, because all of them share one address.
	for name, value := range map[string]string{"response_type": "code", "client_id": app.Client, "redirect_uri": back, "scope": strings.Join(p.scopes(send), " "), "state": root.opt.Company + "." + challenge(token), "code_challenge": raw64.EncodeToString(sum[:]), "code_challenge_method": "S256", "login_hint": c.address} {
		q.Set(name, value)
	}
	u.RawQuery = q.Encode()
	return u.String(), token, nil
}

func mailMakerName(id string) string {
	if p := mailMakerOf(id); p != nil {
		return p.name
	}
	return id
}

// mailReturns takes somebody in who comes back from a provider. What went wrong
// is told with one word in the address, and the page knows its sentence.
func (root *Engine) mailReturns(w http.ResponseWriter, r *http.Request, p *mailMaker) {
	q := r.URL.Query()
	company, state, ok := strings.Cut(q.Get("state"), ".")
	if ok && company != root.opt.Company {
		if g := cmp.Or(root.group, root.opt.group); root.opt.Company == "" && segment.MatchString(company) && g.leads("/"+company) {
			http.Redirect(w, r, "/"+company+r.URL.RequestURI(), http.StatusSeeOther)
			return
		}
		ok = false
	}
	home := "/" + root.opt.AppPrefix
	go_ := func(page, word string) {
		http.Redirect(w, r, home+page+"?mail="+word, http.StatusSeeOther)
	}
	c, e := root.mailCaller(r, 0)
	if e != nil {
		http.Redirect(w, r, home+"/", http.StatusSeeOther)
		return
	}
	token := root.readNamed(r, mailSignCookie)
	asked := &mailAsked{}
	d := root.door
	found := false
	if ok && token != "" && subtle.ConstantTimeCompare([]byte(state), []byte(challenge(token))) == 1 {
		if e = d.store.change(r.Context(), func(t accountTx) error {
			hash := tokenHash(token)
			x, e := t.pending(hash, d.time())
			if e != nil || x == nil || x.Kind != mailSignKind {
				return e
			}
			if e = json.Unmarshal([]byte(x.Body), asked); e != nil {
				return e
			}
			found = x.Account == visitOf(r).person.ID
			return t.settle(hash)
		}); e != nil {
			found = false
		}
	}
	if !found || asked.Provider != p.id || asked.User != c.user || asked.Company != root.opt.Company {
		go_(c.lists, "late")
		return
	}
	root.writeNamed(w, r, mailSignCookie, "")
	if c, e = root.mailCaller(r, asked.Box); e != nil || !c.inside || c.settled {
		http.Redirect(w, r, home+"/", http.StatusSeeOther)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	word, e := root.mailArrives(ctx, p, c, asked, q)
	if e != nil {
		log.Printf("Mailbox %d could not be connected with %s: %s", asked.Box, p.name, plainFault(e))
	}
	if word == "connected" {
		root.mailNote(r, c.user, fmt.Sprintf("Mailbox %d was connected with %s, %s", asked.Box, p.name, map[bool]string{true: "to read and send", false: "only to read"}[asked.Send]))
	}
	if asked.Less && word != "connected" && word != "less" {
		word += "&less=1"
	}
	go_(c.page, word)
}

// mailArrives trades the code for a sign-in, looks whose it is, and keeps it.
func (root *Engine) mailArrives(ctx context.Context, p *mailMaker, c *mailCaller, asked *mailAsked, q url.Values) (string, error) {
	if q.Get("error") != "" {
		if q.Get("error") == "access_denied" || q.Get("error") == "consent_required" {
			if asked.Less {
				return "less", nil
			}
			return "declined", nil
		}
		return "failed", nil
	}
	app, secret, e := root.appCodes(p, asked.Client)
	if errors.Is(e, errSignedOut) {
		return "late", nil
	} else if e != nil {
		return "codes", nil
	}
	got, e := root.askToken(ctx, p, app, secret, url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "redirect_uri": {asked.Back}, "code_verifier": {asked.Verifier}})
	switch no := (&mailRefusal{}); {
	case errors.Is(e, errSignedOut):
		return "late", nil
	case errors.As(e, &no):
		return "failed", e
	case e != nil:
		return "codes", e
	}
	whose := ""
	// Whatever is not kept is taken back, unless another mailbox lives by it.
	drop := func(word string, e error) (string, error) {
		if !root.alsoUsed(p, whose) {
			root.withdraw(context.WithoutCancel(ctx), p, cmp.Or(got.Refresh, got.Access))
		}
		return word, e
	}
	list, e := p.address(ctx, p, root, got.Access)
	if e == nil {
		whose = list[0]
	}
	if !got.allowed(p, asked.Send) {
		return drop("partly", nil)
	}
	if got.Refresh == "" {
		return drop("failed", nil)
	}
	if e != nil {
		if no := (&mailRefusal{}); errors.As(e, &no) && no.word == "off" {
			return drop("off", nil)
		}
		return drop("failed", e)
	}
	if !strings.EqualFold(whose, c.address) {
		return drop("other", nil)
	}
	seen := ""
	if e = root.looks(func(o *post) {
		if y := o.full.state.find(o.Resource, c.box); y != nil {
			seen = o.kept(y, o.Seen)
		}
	}); e != nil {
		return drop("failed", e)
	}
	kept := false
	if e = root.changeMailBook(func(b *mailBook, key *Engine) (e error) {
		if y := b.Apps[p.id]; y == nil || y.Client != app.Client {
			return nil // An administrator took it away meanwhile.
		}
		x := &mailAccess{Provider: p.id, Client: app.Client, Address: whose, Send: asked.Send, Able: got.has(p, p.sends), Days: asked.Days, From: root.now().UTC().AddDate(0, 0, -asked.Days).Truncate(time.Second), User: c.user, Local: len(root.opt.PrivacyKey) == 0, At: time.Now().UTC().Truncate(time.Microsecond)}
		x.follows(b.Boxes[c.box], seen)
		if x.Token, e = key.accessToken(c.box, x, got.Refresh, true); e == nil {
			kept, b.Boxes[c.box] = true, x
		}
		return
	}); e != nil || !kept {
		return drop("failed", e)
	}
	if e = root.clearSigned(c.box); e != nil {
		return "connected", e
	}
	root.wakeSigned()
	return "connected", nil
}

// mailWords are the sentences for what happened.
var mailWords = map[string]string{
	"connected":      "Connected. The first emails come in within a minute. When there are many, it takes longer.",
	"withdrawn":      "Disconnected. The access was withdrawn at the provider, and what was read before stays here.",
	"left-google":    "Disconnected. What was read before stays here. Google did not confirm that the access was withdrawn, so remove this application in your Google account as well.",
	"left-microsoft": "Disconnected. What was read before stays here. Remove this application in your Microsoft account as well, because Microsoft has no way to do that from here.",
	"late":           "This took too long, or was started in another browser. Try it once more.",
	"declined":       "Nothing changed, because the access was not given.",
	"less":           "The access was not given. This mailbox is only read from now on, so nothing leaves from it.",
	"only":           "This mailbox is only read from now on, so nothing leaves from it.",
	"partly":         "Nothing was connected, because a part of the access was left out. Try again and allow everything that is asked.",
	"other":          "Nothing was connected. You signed in with another account than the address of this mailbox.",
	"off":            "Nothing was connected. The mail service is not turned on for this application at the provider. Whoever registered it can do that.",
	"codes":          "Nothing was connected. The provider does not accept the codes of this application. An administrator can give them again.",
	"failed":         "Nothing was connected, because the provider did not answer as expected. Try again in a moment.",
}

// mailSignIn is what the page of a mailbox shows about it. It never has a code
// or a pass.
func (v *view) mailSignIn(box int) Row {
	a := v.a
	p := a.post()
	if p == nil || a.main().door == nil {
		return nil
	}
	x := p.full.state.find(p.Resource, box)
	inside := a.member(&p.full.state, p.Resource, box, a.actor.User)
	if x == nil || !inside && a.actor.Role != "admin" {
		return nil
	}
	out := Row{"inside": inside, "settled": a.inSettings(argString(x, p.address)), "days": mailDays, "providers": []Row{}, "now": nil, "said": "", "good": false, "problem": a.words().message(p.kept(x, p.Problem))}
	word := v.args.Get("mail")
	out["said"], out["good"] = a.say(mailWords[word]), slices.Contains([]string{"connected", "withdrawn"}, word)
	if v.args.Get("less") != "" && mailWords[word] != "" && out["good"] == false {
		out["said"] = fmt.Sprint(out["said"], " ", a.say(mailWords["only"]))
	}
	b, e := a.mailBook()
	if e != nil {
		return out
	}
	list := []Row{}
	for _, m := range mailMakers {
		if b.Apps[m.id] != nil {
			list = append(list, Row{"id": m.id, "name": m.name})
		}
	}
	out["providers"] = list
	if y := b.Boxes[box]; y != nil {
		out["now"] = Row{"provider": y.Provider, "name": mailMakerName(y.Provider), "send": y.Send, "strict": !y.Send && !y.Able, "from": time.Unix(y.starts()[0], 0).UTC().Format(time.RFC3339), "follows": strings.EqualFold(y.Address, argString(x, p.address)), "days": y.Days, "user": y.User, "at": y.At.Format(time.RFC3339), "ended": a.mayStill(p, x, y) != "", "leave": mailMakerOf(y.Provider).leave}
	}
	return out
}

// mailApps is what an administrator sees of the applications at the providers.
func (v *view) mailApps() []Row {
	a := v.a
	if a.config.Mail == nil || a.config.Mail.Boxes == nil || a.main().door == nil || a.policy != nil || a.actor.Role != "admin" {
		return nil
	}
	b, e := a.mailBook()
	if e != nil {
		return nil
	}
	out := []Row{}
	for _, m := range mailMakers {
		x := Row{"id": m.id, "name": m.name, "console": m.console, "back": a.mailSignBack(v.base, m.id), "read": m.read, "send": m.sends, "client": "", "tenant": "", "by": "", "used": 0}
		if y := b.Apps[m.id]; y != nil {
			n := 0
			for _, z := range b.Boxes {
				if z.Provider == m.id {
					n++
				}
			}
			x["client"], x["tenant"], x["by"], x["used"] = y.Client, y.Tenant, y.By, n
		}
		out = append(out, x)
	}
	return out
}
