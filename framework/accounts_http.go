package binnenkern

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/netip"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed accounts.html
var accountsHTML string

//go:embed accounts.css
var accountsCSS string

//go:embed accounts.js
var accountsJS string

// visit is what a request says about who sends it, and what came of a form.
type visit struct {
	visitor
	session *session
	person  *account
	// done and wrong are words for the page. offer is a link that is shown
	// once, and key the key of a program.
	done, wrong, offer, key string
	form                    url.Values
	// at is where the passkeys of this browser belong, if it can use any.
	at site
	// back is where an identity provider sends people back to.
	back string
	// words are the language of whoever is busy here.
	words *phrases
}
type visitKey struct{}

func visitOf(r *http.Request) *visit {
	v, _ := r.Context().Value(visitKey{}).(*visit)
	return v
}

// caller finds the address of the browser. The server only listens to this
// computer, so a request from outside passed a proxy, and that one adds the
// address it saw at the end.
func caller(r *http.Request) visitor {
	address := r.RemoteAddr
	if h, _, e := net.SplitHostPort(address); e == nil {
		address = h
	}
	if ip := net.ParseIP(address); ip != nil && ip.IsLoopback() {
		all := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		if last := net.ParseIP(strings.TrimSpace(all[len(all)-1])); last != nil {
			address = last.String()
		}
	}
	// One connection has very many addresses of version 6. They count as one.
	if ip, e := netip.ParseAddr(address); e == nil {
		if ip = ip.Unmap(); ip.Is6() && !ip.IsLoopback() {
			if near, e := ip.WithZone("").Prefix(64); e == nil {
				address = near.String()
			}
		}
	}
	return visitor{address: address, device: device(r.UserAgent())}
}

// device says in a few words which browser this is.
func device(agent string) string {
	pick := func(pairs ...string) string {
		for i := 0; i < len(pairs); i += 2 {
			if strings.Contains(agent, pairs[i]) {
				return pairs[i+1]
			}
		}
		return ""
	}
	browser := pick("Edg/", "Edge", "OPR/", "Opera", "Firefox/", "Firefox", "FxiOS/", "Firefox", "CriOS/", "Chrome", "Chrome/", "Chrome", "Safari/", "Safari")
	system := pick("iPhone", "iPhone", "iPad", "iPad", "Android", "Android", "Windows", "Windows", "Mac OS X", "Mac", "CrOS", "Chromebook", "Linux", "Linux")
	switch {
	case browser == "":
		return "A program"
	case system == "":
		return browser
	}
	return browser + " on " + system
}

// overHTTPS tells whether the browser uses https. A proxy in front of this
// server knows, and a browser says where a form comes from.
func (a *Engine) overHTTPS(r *http.Request) bool {
	return strings.HasPrefix(a.opt.Address, "https://") || r.Header.Get("X-Forwarded-Proto") == "https" || strings.HasPrefix(r.Header.Get("Origin"), "https://")
}

// cookieName differs per application and port, so two of them on one computer
// do not sign each other out. Over https nobody else can set the cookie.
func (a *Engine) cookieName(r *http.Request, secure bool) string {
	name := "bk_" + tokenHash(a.door.name)[:10]
	if _, port, e := net.SplitHostPort(r.Host); e == nil {
		name += "_" + port
	}
	if secure {
		return "__Host-" + name
	}
	return name
}
func (a *Engine) readCookie(r *http.Request) string { return a.readNamed(r, "") }
func (a *Engine) readNamed(r *http.Request, more string) string {
	if c, e := r.Cookie(a.cookieName(r, true) + more); e == nil {
		return c.Value
	}
	if a.overHTTPS(r) {
		return ""
	}
	if c, e := r.Cookie(a.cookieName(r, false) + more); e == nil {
		return c.Value
	}
	return ""
}
func (a *Engine) writeCookie(w http.ResponseWriter, r *http.Request, token string) {
	a.writeNamed(w, r, "", token)
}
func (a *Engine) writeNamed(w http.ResponseWriter, r *http.Request, more, token string) {
	secure := a.overHTTPS(r)
	c := &http.Cookie{Name: a.cookieName(r, secure) + more, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secure}
	if token == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

// inward keeps an address to go to after signing in inside the application.
func (a *Engine) inward(next string) string {
	base := "/" + a.opt.AppPrefix
	u, e := url.Parse(next)
	if e != nil || u.Scheme != "" || u.Host != "" || u.User != nil || strings.ContainsAny(next, "\\\r\n\t") || !strings.HasPrefix(next, base+"/") || strings.Contains(u.Path, "//") || strings.Contains(u.Path, "..") || u.Path == base+"/login" || u.Path == base+"/join" {
		return base + "/"
	}
	return next
}

// enter finds out who sends a request, and serves the pages for people who are
// not signed in. It runs before the application is locked, because checking a
// password takes time.
func (a *Engine) enter(w http.ResponseWriter, r *http.Request) (*http.Request, bool) {
	b, path := a.door, r.URL.Path
	if r.Method == "GET" {
		// Some of these pages, such as the one about people outside, are there
		// with a login file as well.
		switch path {
		case "/accounts.css":
			w.Header().Set("Content-Type", "text/css; charset=utf-8")
			w.Write([]byte(accountsCSS + mirrorCSS))
			return r, true
		case "/accounts.js":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Write([]byte(sayJS + accountsJS))
			return r, true
		case "/offline-worker.js":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			w.Write([]byte(offlineWorkerJS))
			return r, true
		}
	}
	if b == nil {
		return r, false
	}
	if r.Method == "GET" {
		switch {
		case b.style != "" && path == "/static/"+b.style:
			http.ServeFile(struct{ http.ResponseWriter }{w}, r, filepath.Join(a.opt.Dir, "public", b.style))
			return r, true
		}
	}
	v := &visit{visitor: caller(r), at: a.passkeySite(r), back: a.signOnBack(r)}
	auth := r.Header.Get("Authorization")
	token := ""
	if auth == "" {
		token = a.readCookie(r)
	}
	hash := ""
	if token != "" {
		hash = tokenHash(token)
	}
	s, e := b.look(r.Context(), hash)
	if e != nil {
		log.Print("accounts: ", e)
		http.Error(w, "The sign-in cannot be checked now. Try again in a moment.", http.StatusServiceUnavailable)
		return r, true
	}
	now := b.time()
	if s != nil && now.Sub(s.Seen) < sessionIdle {
		if x := b.find(func(x *account) bool { return x.ID == s.Account }); x != nil && x.live(now) && !x.Program && now.Sub(s.Started) < b.lasts(x) {
			v.session, v.person, v.login, v.account = s, x, x.Login, x.ID
			// A page that looks for news by itself is nobody at work.
			if now.Sub(s.Seen) >= seenEvery && path != "/api/revision" && path != "/api/live" && path != "/observe/capture" && r.Header.Get("X-By-Itself") == "" {
				if e := b.store.change(r.Context(), func(t accountTx) error { return t.touch(s.Hash, now) }); e != nil {
					log.Print("accounts: ", e)
				}
			}
		}
	}
	if key, ok := strings.CutPrefix(auth, "Bearer "); ok && strings.HasPrefix(key, keyPrefix) {
		h := tokenHash(key)
		x := b.find(func(x *account) bool { return x.Program && x.Secret == h })
		if x == nil || !x.live(now) || a.opt.ReadAPI {
			http.Error(w, "This key is not valid, or no longer", http.StatusUnauthorized)
			return r, true
		}
		if x.Seen == nil || now.Sub(*x.Seen) >= seenEvery {
			if e := b.store.change(r.Context(), func(t accountTx) error {
				y, e := t.byID(x.ID)
				if e != nil || y == nil {
					return e
				}
				y.Seen = &now
				return t.save(y)
			}); e != nil {
				log.Print("accounts: ", e)
			}
		}
		v.person, v.login, v.account = x, x.Login, x.ID
	}
	r = r.WithContext(context.WithValue(r.Context(), visitKey{}, v))
	switch path {
	case "/join":
		if a.opt.Federation == nil {
			a.joinHTTP(w, r, v)
			return r, true
		}
	case "/login":
		if a.opt.Federation == nil {
			a.loginHTTP(w, r, v, token)
			return r, true
		}
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return r, true
	case "/login/provider":
		if a.opt.Federation == nil {
			a.signOnHTTP(w, r, v)
			return r, true
		}
	case "/access/provider":
		if v.session != nil && v.person.Role == "admin" && r.Method == "POST" && a.opt.Federation == nil && !a.external {
			return a.changeSignOn(w, r, v)
		}
	case "/access/directory":
		if v.session != nil && v.person.Role == "admin" && r.Method == "POST" && a.opt.Federation == nil && !a.external {
			return a.changeDirectory(w, r, v)
		}
	case "/my_access":
		if v.session != nil && r.Method == "POST" {
			return a.changeMine(w, r, v)
		}
	}
	if v.person != nil || auth != "" || a.opt.Federation != nil || a.open() {
		return r, false
	}
	if token != "" {
		a.writeCookie(w, r, "")
	}
	if navigates(r) {
		to := "/" + a.opt.AppPrefix + "/login"
		if r.Method == "GET" && path != "/" {
			to += "?next=" + url.QueryEscape("/"+a.opt.AppPrefix+r.URL.RequestURI())
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
		return r, true
	}
	// A browser that signs in with the identities file asks its user again.
	// One with a session that ended gets the page to sign in.
	if token == "" && (len(a.opt.Identities) > 0 || a.opt.Password != "") {
		w.Header().Set("WWW-Authenticate", `Basic realm="Binnenkern"`)
	}
	w.Header().Set("X-Sign-In", "/"+a.opt.AppPrefix+"/login")
	http.Error(w, "Sign in required", http.StatusUnauthorized)
	return r, true
}

var accountPages = &ownPage{name: "accounts", text: accountsHTML + signupHTML}

func (a *Engine) doorPage(w http.ResponseWriter, code int, name string, data Row) {
	texts := textsOf(w)
	b := a.door
	data["Tongues"] = tongues(w)
	data["App"], data["Base"], data["Style"] = texts.say(b.name), "/"+a.opt.AppPrefix, b.style
	data["Shortest"], data["Assets"] = shortestPassword, ""
	if on := b.house(); on != nil {
		data["Through"] = on
	}
	if a.external {
		data["Assets"], data["Start"] = data["Base"], "/"+a.opt.AppPrefix+"/"
	}
	var out bytes.Buffer
	if e := accountPages.execute(&out, name, data, texts); e != nil {
		log.Print("accounts: ", e)
		http.Error(w, "The page cannot be shown", 500)
		return
	}
	if a.external {
		// Nobody outside knows who the administrator is.
		text := bytes.ReplaceAll(out.Bytes(), []byte("an administrator of"), []byte("your contact at"))
		out = *bytes.NewBuffer(bytes.ReplaceAll(text, []byte("an administrator"), []byte("your contact")))
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	// The address of an invitation is a secret, so it goes nowhere else. With
	// "no-referrer" a browser would not say where a form comes from either.
	h.Set("Referrer-Policy", "same-origin")
	w.WriteHeader(code)
	w.Write(out.Bytes())
}

// formOf reads a small form. What stands in the address does not count, so a
// password cannot end up there by a form that somebody made.
func formOf(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	return formUpTo(w, r, 64*1024)
}
func formUpTo(w http.ResponseWriter, r *http.Request, most int64) (url.Values, bool) {
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	r.Body = http.MaxBytesReader(w, r.Body, most)
	if kind != "application/x-www-form-urlencoded" || r.ParseForm() != nil {
		http.Error(w, "expected a form", http.StatusBadRequest)
		return nil, false
	}
	return r.PostForm, true
}

func (a *Engine) mailsLinks() bool { return a.opt.Mailer != nil && a.opt.Address != "" }

// stepCookie holds what somebody started with the right password, until the
// passkey follows.
const stepCookie = "_step"

// toScript tells a script on a page what to do next, or what is wrong.
func toScript(w http.ResponseWriter, out Row, e error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if e != nil {
		out = Row{"wrong": complain(e)}
		w.WriteHeader(wrongCode(w, e))
	}
	json.NewEncoder(w).Encode(out)
}
func wrongCode(w http.ResponseWriter, e error) int {
	if wait := (waiting{}); errors.As(e, &wait) {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		return http.StatusTooManyRequests
	}
	return http.StatusUnprocessableEntity
}

// stepPage asks for the passkey that has to follow a password. It says whether
// there is anything to go on with.
func (a *Engine) stepPage(w http.ResponseWriter, r *http.Request, v *visit, next, wrong string) bool {
	token := a.readNamed(r, stepCookie)
	p, x, e := a.door.waits(r.Context(), token)
	if e != nil || p == nil || x == nil || p.Kind != "second" && p.Kind != "first" {
		return false
	}
	code := 200
	if wrong != "" {
		code = http.StatusUnprocessableEntity
	}
	a.doorPage(w, code, "step", Row{"Next": a.inward(next), "Wrong": wrong, "First": p.Kind == "first", "Login": x.Login, "Device": v.device, "Able": v.at.host != "", "Wanted": wantedText(a.wanted(token, x, v.at)), "Role": a.roleLabel(x.Role)})
	return true
}

// goIn lets the browser in with a new session. The one of whoever was signed in
// on it before ends.
func (a *Engine) goIn(w http.ResponseWriter, r *http.Request, v *visit, made, next string) {
	a.settleIn(w, r, v, made)
	http.Redirect(w, r, a.inward(next), http.StatusSeeOther)
}
func (a *Engine) settleIn(w http.ResponseWriter, r *http.Request, v *visit, made string) {
	if s := v.session; s != nil {
		if e := a.door.store.change(r.Context(), func(t accountTx) error { return t.end(s.Account, s.Hash, "") }); e != nil {
			log.Print("accounts: ", e)
		}
	}
	a.writeCookie(w, r, made)
	if a.readNamed(r, stepCookie) != "" {
		a.writeNamed(w, r, stepCookie, "")
	}
}

func (a *Engine) loginHTTP(w http.ResponseWriter, r *http.Request, v *visit, token string) {
	base := "/" + a.opt.AppPrefix
	settings := len(a.opt.Identities) > 0 || a.opt.Password != ""
	q := r.URL.Query()
	data := Row{"Next": a.inward(q.Get("next")), "Forgot": q.Has("forgot"), "Mails": a.mailsLinks(), "Settings": settings, "Passkeys": v.at.host != "" && a.door.find(func(x *account) bool { return len(x.Passkeys) > 0 }) != nil}
	switch r.Method {
	case "GET", "HEAD":
		if settings && q.Get("with") == "key" {
			if r.Header.Get("Authorization") == "" {
				a.writeCookie(w, r, "")
				w.Header().Set("WWW-Authenticate", `Basic realm="Binnenkern"`)
				http.Error(w, "Sign in required", http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, base+"/", http.StatusSeeOther)
			return
		}
		if a.open() && a.publicPage(w, r, base, true) {
			return
		}
		if v.person != nil || a.open() {
			http.Redirect(w, r, a.inward(q.Get("next")), http.StatusSeeOther)
			return
		}
		if q.Has("step") {
			if a.stepPage(w, r, v, q.Get("next"), "") {
				return
			}
			data["Wrong"] = stepOver
		}
		if q.Has("out") {
			data["Done"] = "You are signed out."
		}
		a.doorPage(w, 200, "login", data)
		return
	case "POST":
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	form, ok := formOf(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	data["Next"], data["Login"] = a.inward(form.Get("next")), form.Get("login")
	switch form.Get("do") {
	case "leave":
		if s := v.session; s != nil {
			if e := a.door.store.change(ctx, func(t accountTx) error {
				if e := t.end(s.Account, s.Hash, ""); e != nil {
					return e
				}
				return t.note(accountNote{At: a.door.time(), Account: v.account, Who: v.login, By: v.login, What: "Signed out", Address: v.address, Device: v.device})
			}); e != nil {
				log.Print("accounts: ", e)
				http.Error(w, "You are still signed in. Try again in a moment.", http.StatusServiceUnavailable)
				return
			}
		}
		a.writeCookie(w, r, "")
		http.Redirect(w, r, base+"/login?out", http.StatusSeeOther)
		return
	case "ask":
		if v.at.host == "" {
			toScript(w, nil, errPasskey)
			return
		}
		token, e := a.door.ask(ctx, v.address)
		if e != nil {
			toScript(w, nil, e)
			return
		}
		out := a.wanted(token, nil, v.at)
		out["token"] = token
		toScript(w, out, nil)
		return
	case "passkey", "step", "first":
		// After a password the token is only in the cookie of that browser.
		token := form.Get("token")
		if form.Get("do") != "passkey" {
			token = a.readNamed(r, stepCookie)
		}
		p, e := readProof(form)
		made := ""
		if e == nil && form.Get("do") == "first" {
			made, e = a.door.addPasskey(ctx, token, p, form.Get("name"), v.at, v.visitor, 0)
		} else if e == nil {
			made, e = a.door.enterWith(ctx, token, p, v.at, v.visitor)
		}
		if e == nil {
			a.goIn(w, r, v, made, form.Get("next"))
			return
		}
		data["Wrong"] = complain(e)
		if form.Get("do") != "passkey" && a.stepPage(w, r, v, form.Get("next"), complain(e)) {
			return
		}
		if errors.Is(e, errStranger) {
			data["Unknown"], data["Host"] = p.id, v.at.host
		}
		a.doorPage(w, wrongCode(w, e), "login", data)
		return
	case "forgot":
		data["Forgot"] = true
		if !a.mailsLinks() {
			a.doorPage(w, 200, "login", data)
			return
		}
		if e := a.forgot(ctx, form.Get("login"), v.visitor, textsOf(w)); e != nil {
			data["Wrong"] = complain(e)
			a.doorPage(w, http.StatusTooManyRequests, "login", data)
			return
		}
		data["Forgot"] = false
		data["Done"] = "If this address has a sign-in here, an email with a link is on its way. The link works for one hour."
		a.doorPage(w, 200, "login", data)
		return
	}
	made, step, e := a.door.signIn(ctx, form.Get("login"), form.Get("password"), v.visitor)
	if e != nil {
		data["Wrong"] = complain(e)
		a.doorPage(w, wrongCode(w, e), "login", data)
		return
	}
	if step != "" {
		a.writeNamed(w, r, stepCookie, made)
		http.Redirect(w, r, base+"/login?step&next="+url.QueryEscape(a.inward(form.Get("next"))), http.StatusSeeOther)
		return
	}
	a.goIn(w, r, v, made, form.Get("next"))
}

func (a *Engine) joinHTTP(w http.ResponseWriter, r *http.Request, v *visit) {
	key := r.URL.Query().Get("key")
	var x *account
	var e error
	switch r.Method {
	case "GET", "HEAD":
		// Mail programs open links to look at them. That does not use one up.
		if x, e = a.door.invitation(r.Context(), key); e == nil && x == nil {
			e = refuse(deadLink)
		}
		if e != nil {
			a.doorPage(w, http.StatusGone, "join", Row{"Dead": complain(e)})
			return
		}
		a.doorPage(w, 200, "join", Row{"Key": key, "Login": x.Login, "Name": x.Name, "First": x.Secret == ""})
	case "POST":
		form, ok := formOf(w, r)
		if !ok {
			return
		}
		key = form.Get("key")
		x, e = a.door.join(r.Context(), key, form.Get("password"), v.visitor, func(x *account) []string { return []string{x.Login, x.Name, a.door.name} })
		if e != nil && x == nil {
			a.doorPage(w, http.StatusGone, "join", Row{"Dead": complain(e)})
			return
		}
		if e != nil {
			a.doorPage(w, http.StatusUnprocessableEntity, "join", Row{"Key": key, "Login": x.Login, "Name": x.Name, "First": x.Secret == "", "Wrong": complain(e)})
			return
		}
		// Signing in with the new password shows that it works, and lets the
		// browser save it.
		a.doorPage(w, 200, "login", Row{"Login": x.Login, "Done": "Your password is set. Sign in with it now.", "Next": "/" + a.opt.AppPrefix + "/", "Mails": a.mailsLinks()})
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// forgot sends a link to somebody who asks for one. The answer is the same for
// an address that has no sign-in, and does not wait for the email.
func (a *Engine) forgot(ctx context.Context, login string, v visitor, p *phrases) error {
	b := a.door
	login = tidyLogin(login)
	key, from := tokenHash("forgot:"+login), "forgot "+v.address
	now := b.time()
	if e := b.store.change(ctx, func(t accountTx) error {
		tries, e := t.tries(key, from, now.Add(-time.Hour))
		if e != nil {
			return e
		}
		same := 0
		for _, y := range tries {
			if y.Login == key {
				same++
			}
		}
		if same >= 3 || len(tries) >= 10 {
			return waiting{time.Hour}
		}
		return t.try(try{key, from, false, now})
	}); e != nil {
		return e
	}
	b.mailed.Add(1)
	go func() {
		defer b.mailed.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		x := b.find(func(x *account) bool { return x.Login == login })
		if x == nil || !x.live(b.time()) || x.Program || x.Subject != "" || x.Listed != nil && x.Listed.Moved || !strings.Contains(login, "@") || b.house().closes(x) {
			return
		}
		token, e := b.link(ctx, x.ID, visitor{login: "the sign-in page", address: v.address, device: v.device}, forgotFor, "Asked for a new password by email")
		if e == nil {
			e = a.mailLink(ctx, x, a.joinAddress(a.opt.Address, token), "one hour", false, p)
		}
		if e != nil {
			log.Print("accounts: ", e)
		}
	}()
	return nil
}

// mailLink sends a link by email. It is not one of the emails of the
// application, because those can be read there.
func (a *Engine) mailLink(ctx context.Context, x *account, address, during string, first bool, p *phrases) error {
	app := a.door.name
	subject, text := p.with("A new password for {1}", app), p.with("Somebody asked for a new password for {1} at {2}. Choose it here:", x.Login, app)
	if first {
		subject, text = p.with("Your sign-in for {1}", app), p.with("You can now sign in to {1} as {2}. Choose a password here:", app, x.Login)
	}
	return a.mailShort(ctx, x.Login, subject, text+"\r\n\r\n"+address+"\r\n\r\n"+p.with("The link works once, for {1}. If you did not expect this email, you can ignore it. Nothing changes until the link is used.", p.say(during))+"\r\n")
}

// mailWelcome tells somebody who needs no password where to go.
func (a *Engine) mailWelcome(x *account, on *signOn, p *phrases) {
	a.door.mailed.Add(1)
	go func() {
		defer a.door.mailed.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		app := a.door.name
		if e := a.mailShort(ctx, x.Login, p.with("Your sign-in for {1}", app), p.with("You can now sign in to {1} with {2}, as {3}:", app, on.Name, x.Login)+"\r\n\r\n"+a.opt.Address+"/"+a.opt.AppPrefix+"/login\r\n\r\n"+p.say("You need no password of its own.")+"\r\n"); e != nil {
			log.Print("accounts: ", e)
		}
	}()
}

// mailShort sends a short text right away, without keeping it.
func (a *Engine) mailShort(ctx context.Context, address, subject, text string) error {
	from, e := mail.ParseAddress(a.opt.Mailer.From)
	if e != nil {
		return e
	}
	to, e := mail.ParseAddress(address)
	if e != nil {
		return e
	}
	from.Name = cmpOr(from.Name, a.door.name)
	var b bytes.Buffer
	id, _ := newToken()
	_, domain, _ := strings.Cut(from.Address, "@")
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@%s>\r\nAuto-Submitted: auto-generated\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n", from, to, mime.QEncoding.Encode("utf-8", subject), a.door.time().Format(time.RFC1123Z), id[:24], domain)
	q := quotedprintable.NewWriter(&b)
	q.Write([]byte(text))
	q.Close()
	return a.opt.Mailer.send(ctx, &letter{from: []string{from.Address}, to: []string{to.Address}, raw: b.Bytes()})
}

// changeMine is for the page where people look after their own sign-in.
func (a *Engine) changeMine(w http.ResponseWriter, r *http.Request, v *visit) (*http.Request, bool) {
	form, ok := formOf(w, r)
	if !ok {
		return r, true
	}
	ctx, b := r.Context(), a.door
	done := ""
	var e error
	switch form.Get("do") {
	case "password":
		var token string
		token, e = b.newPassword(ctx, v.session, form.Get("old"), form.Get("password"), v.visitor, []string{v.person.Login, v.person.Name, b.name})
		if e == nil {
			a.writeCookie(w, r, token)
			done = "password"
		}
	case "ready":
		// The answer is for the script that asks the device for a passkey.
		if v.at.host == "" {
			toScript(w, nil, errPasskey)
			return r, true
		}
		var out Row
		_, e := b.ownPassword(ctx, v.account, form.Get("old"), v.visitor)
		if e == nil {
			var token string
			var x *account
			if token, x, e = b.ready(ctx, v.account, v.visitor); e == nil {
				out = a.wanted(token, x, v.at)
				out["token"] = token
			}
		}
		toScript(w, out, e)
		return r, true
	case "add":
		done = "added"
		var p *proof
		if p, e = readProof(form); e == nil {
			_, e = b.addPasskey(ctx, form.Get("token"), p, form.Get("name"), v.at, v.visitor, v.account)
		}
	case "name":
		done = "named"
		e = b.alterMine(ctx, v.account, v.visitor, func(x *account) (string, error) {
			i := x.passkey(form.Get("passkey"))
			if i < 0 {
				return "", refuse(goneKey)
			}
			was := x.Passkeys[i].Name
			x.Passkeys[i].Name = tidyName(form.Get("name"), was)
			return "Passkey " + was + " is now called " + x.Passkeys[i].Name, nil
		})
	case "remove", "single", "both":
		// All of these decide who can come in, so they ask for the password.
		done = form.Get("do")
		if _, e = b.ownPassword(ctx, v.account, form.Get("old"), v.visitor); e != nil {
			break
		}
		e = b.alterMine(ctx, v.account, v.visitor, func(x *account) (string, error) {
			if done != "remove" {
				x.Single = done == "single"
				if x.Single {
					return "The password is enough from now on", nil
				}
				return "The password needs a passkey as well from now on", nil
			}
			i := x.passkey(form.Get("passkey"))
			if i < 0 {
				return "", refuse(goneKey)
			}
			if len(x.Passkeys) == 1 && b.asks(x.Role) {
				return "", refuse("Your role needs a passkey. Add another one before you remove this one.")
			}
			was := x.Passkeys[i].Name
			x.Passkeys = slices.Delete(x.Passkeys, i, i+1)
			if len(x.Passkeys) == 0 {
				x.Single = false
			}
			return "Removed the passkey " + was, nil
		})
	case "out":
		done = "out"
		e = b.store.change(ctx, func(t accountTx) error {
			if e := t.end(v.account, "", v.session.Hash); e != nil {
				return e
			}
			return t.note(accountNote{At: b.time(), Account: v.account, Who: v.login, By: v.login, What: "Signed out everywhere else", Address: v.address, Device: v.device})
		})
	default:
		e = refuse("Choose what to do.")
	}
	if e != nil {
		// The page says what is wrong. It is only read from here on.
		v.wrong = complain(e)
		r = r.Clone(r.Context())
		r.Method, r.Body = "GET", http.NoBody
		return r, false
	}
	http.Redirect(w, r, "/"+a.opt.AppPrefix+"/my_access?done="+done, http.StatusSeeOther)
	return r, true
}

// accessHTTP serves the page with the people who may sign in, and the page
// everybody has about their own sign-in.
func (a *Engine) accessHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	path := r.URL.Path
	if path != "/access" && path != "/my_access" {
		return false
	}
	root := a.main()
	v := visitOf(r)
	if root.door == nil || v == nil {
		http.NotFound(w, r)
		return true
	}
	if path == "/my_access" {
		if v.session == nil {
			http.NotFound(w, r)
			return true
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return true
		}
	} else {
		if !editor || a.policy != nil || v.person != nil && (v.person.Program || v.person.Role != "admin") {
			result(w, nil, forbidden)
			return true
		}
		switch r.Method {
		case "GET", "HEAD":
		case "POST":
			form, ok := formOf(w, r)
			if !ok {
				return true
			}
			if v.login == "" {
				v.login = cmpOr(a.actor.Login, "the open workspace")
			}
			v.form, v.words = form, a.words()
			if e := root.administer(r, form, v); e != nil {
				v.wrong = complain(e)
			}
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
			return true
		}
	}
	name := path[1:]
	w.Header().Set("Referrer-Policy", "same-origin")
	// A role without pages of the application cannot load what those need.
	if (a.policy == nil || len(a.policy.Pages) > 0) && a.hasPage(name, "index.html") {
		a.page(w, r, []string{name})
		return true
	}
	body, e := a.newView(r).accessPage()
	if e != nil {
		http.Error(w, e.Error(), 500)
		return true
	}
	root.doorPage(w, 200, "shell", Row{"Body": body, "Mine": v.session != nil, "People": path == "/access"})
	return true
}

// administer does what an administrator asks for. The caller holds the lock.
func (a *Engine) administer(r *http.Request, form url.Values, v *visit) error {
	b, ctx := a.door, r.Context()
	id := parseID(form.Get("person"))
	who := "They"
	if x := b.find(func(x *account) bool { return x.ID == id }); x != nil {
		who = cmpOr(x.Name, x.Login)
	}
	team := func(role string) (out []int) {
		if len(a.config.Policies[role].Owner) == 0 {
			return nil
		}
		for _, s := range form["team"] {
			if n := parseID(s); n > 0 && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
		return out
	}
	// offices are the companies that were ticked, when there is a choice.
	offices := func(kept []string) (out []string, e error) {
		list := a.places(Identity{Role: "admin"})
		if len(list) == 0 || form.Get("chooses") == "" {
			return kept, nil
		}
		for _, p := range list {
			if slices.Contains(form["company"], p.Word) {
				out = append(out, p.Word)
			}
		}
		if len(out) == 0 && form.Get("role") != "admin" {
			return nil, refuse("Choose at least one company.")
		}
		if slices.Equal(out, []string{"first"}) {
			out = nil
		}
		return out, nil
	}
	p := v.words
	show := func(x *account, token string, first bool, during string) {
		v.offer = a.joinAddress(a.publicBase(r), token)
		if a.mailsLinks() && strings.Contains(x.Login, "@") && form.Get("mail") != "" {
			address := v.offer
			b.mailed.Add(1)
			go func() {
				defer b.mailed.Done()
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
				defer cancel()
				if e := a.mailLink(ctx, x, address, during, first, p); e != nil {
					log.Print("accounts: ", e)
				}
			}()
			v.done += " " + p.with("An email with the link is on its way to {1}.", x.Login)
		}
	}
	switch form.Get("do") {
	case "invite":
		x := &account{Login: tidyLogin(form.Get("login")), Role: form.Get("role"), User: parseID(form.Get("user")), Team: team(form.Get("role"))}
		var e error
		if x.Companies, e = offices(nil); e != nil {
			return e
		}
		if a.open() && x.Role != "admin" {
			return refuse("Start with an administrator. Nobody could let the others in otherwise.")
		}
		if a.opt.Federation != nil {
			if x.Subject = strings.TrimSpace(form.Get("subject")); x.Subject == "" || len(x.Subject) > 200 {
				return refuse("Fill in the name this person has at the identity provider.")
			}
			if slices.ContainsFunc(a.opt.Identities, func(id Identity) bool { return id.Subject == x.Subject }) {
				return refuse("Somebody else has this name at the identity provider.")
			}
		}
		on := b.house()
		if on.closes(x) && !strings.Contains(x.Login, "@") {
			return refuse("Use the email address that this person has at %s.", on.Name)
		}
		name := strings.Join(strings.Fields(form.Get("name")), " ")
		if x.User == 0 && name != "" {
			// Everything else is checked first, so no person without a sign-in
			// stays behind.
			trial := *x
			trial.User = a.config.DefaultUser
			if e := a.checkAccount(&trial); e != nil {
				return e
			}
			if y := b.find(func(y *account) bool { return y.Login == x.Login }); y != nil {
				return refuse("%s is already in use.", x.Login)
			}
			user, e := a.newUser(name)
			if e != nil {
				return e
			}
			x.User = user
		}
		if e := a.checkAccount(x); e != nil {
			return e
		}
		x.Name = a.userName(x.User)
		if e := b.add(ctx, x, v.visitor, "Invited as "+a.roleLabel(x.Role)); e != nil {
			return e
		}
		v.form = nil
		if x.Subject != "" {
			v.done = p.with("{1} can now sign in through the identity provider.", x.Name)
			break
		}
		if on.closes(x) {
			v.done = p.with("{1} can now sign in with {2}.", x.Name, on.Name)
			if a.mailsLinks() && form.Get("mail") != "" {
				a.mailWelcome(x, on, p)
				v.done += " " + p.with("An email is on its way to {1}.", x.Login)
			}
			break
		}
		token, e := b.link(ctx, x.ID, v.visitor, invitationFor, "Got a link to set a password")
		if e != nil {
			return e
		}
		v.done = p.with("{1} is invited as {2}.", x.Name, p.say(a.roleLabel(x.Role)))
		show(x, token, true, "three days")
	case "role":
		role := form.Get("role")
		if _, ok := a.config.Policies[role]; !ok && role != "admin" {
			return refuse("Choose a role.")
		}
		next := team(role)
		e := b.alter(ctx, id, v.visitor, "Role is now "+a.roleLabel(role), func(_ accountTx, x *account) (string, error) {
			if x.Program {
				return "", missing
			}
			more := ""
			if !slices.Equal(next, x.Team) {
				more = ", sees the records of " + strconv.Itoa(len(next)) + " others"
			}
			if x.Role != role {
				more += ", was " + a.roleLabel(x.Role)
			}
			works, e := offices(x.Companies)
			if e != nil {
				return "", e
			}
			if !slices.Equal(works, x.Companies) {
				var names []string
				for _, p := range a.places(Identity{Role: role, Companies: works}) {
					names = append(names, p.Name)
				}
				more += ", works in " + strings.Join(names, " and ")
			}
			x.Role, x.Team, x.Companies = role, next, works
			return more, a.checkAccount(x)
		})
		if e != nil {
			return e
		}
		v.done = p.with("{1} now has the role {2} and has to sign in again.", who, p.say(a.roleLabel(role)))
	case "stop":
		if e := b.alter(ctx, id, v.visitor, "Access stopped", func(_ accountTx, x *account) (string, error) {
			x.Stopped = true
			if x.Listed != nil {
				// Now it is up to an administrator, whatever the directory says.
				l := *x.Listed
				l.Left = false
				x.Listed = &l
			}
			return "", nil
		}); e != nil {
			return e
		}
		v.done = p.with("{1} can no longer come in. Everything they did stays.", who)
	case "back":
		if e := b.alter(ctx, id, v.visitor, "Let back in", func(_ accountTx, x *account) (string, error) {
			if x.Program {
				return "", missing
			}
			x.letIn()
			return "", nil
		}); e != nil {
			return e
		}
		v.done = p.with("{1} can sign in again with the same password.", who)
		if x := b.find(func(x *account) bool { return x.ID == id }); x != nil && x.Secret == "" {
			v.done = p.with("{1} may come in again.", who)
		}
	case "out":
		if e := b.alter(ctx, id, v.visitor, "Signed out everywhere", func(t accountTx, x *account) (string, error) { return "", t.end(x.ID, "", "") }); e != nil {
			return e
		}
		v.done = p.with("{1} is signed out everywhere.", who)
	case "link":
		x := b.find(func(x *account) bool { return x.ID == id })
		if x == nil {
			return missing
		}
		// Otherwise a computer that was left open is enough to take over the
		// sign-in for good.
		if id == v.account {
			return refuse("Change your own password under your sign-in. That asks for the present one.")
		}
		during, words := resetFor, "one day"
		if x.invited() {
			during, words = invitationFor, "three days"
		}
		token, e := b.link(ctx, id, v.visitor, during, "Got a link to set a password")
		if e != nil {
			return e
		}
		v.done = p.with("There is a new link for {1}. An older one no longer works.", who)
		show(x, token, x.invited(), words)
	case "unkey":
		if id == v.account {
			return refuse("Look after your own passkeys under your sign-in. That asks for your password.")
		}
		if e := b.alter(ctx, id, v.visitor, "Passkeys removed", dropPasskeys); e != nil {
			return e
		}
		v.done = p.with("The passkeys of {1} are removed. The password is enough to sign in again.", who)
		if x := b.find(func(x *account) bool { return x.ID == id }); x != nil && b.asks(x.Role) {
			v.done = p.with("The passkeys of {1} are removed. They add a new one when they sign in with their password.", who)
		}
	case "require":
		role, on := form.Get("role"), form.Get("on") == "yes"
		if _, ok := a.config.Policies[role]; !ok && role != "admin" {
			return refuse("Choose a role.")
		}
		if on && v.at.host == "" {
			return refuse("Passkeys do not work at this address. Open the application at localhost, or give it an address with a name.")
		}
		mine := ""
		if v.session != nil {
			mine = v.session.Hash
		}
		if e := b.require(ctx, role, a.roleLabel(role), on, v.visitor, mine); e != nil {
			return e
		}
		v.done = p.with("{1} can sign in with only a password again.", p.say(a.roleLabel(role)))
		if on {
			v.done = p.with("{1} now always needs a passkey. Who has none yet adds one after the next sign-in.", p.say(a.roleLabel(role)))
		}
	case "forget":
		if id == v.account {
			return refuse("Another administrator has to do this for you.")
		}
		if e := b.alter(ctx, id, v.visitor, "Has to show again who they are at the provider", func(t accountTx, x *account) (string, error) {
			if x.Provider == "" {
				return "", missing
			}
			x.Provider = ""
			return "", t.end(x.ID, "", "")
		}); e != nil {
			return e
		}
		v.done = p.with("{1} is taken in again at the next sign-in, by email address.", who)
	case "withdraw":
		if e := b.store.change(ctx, func(t accountTx) error {
			x, e := t.byID(id)
			if e != nil {
				return e
			}
			if x == nil || !x.invited() {
				return missing
			}
			if d, e := t.directory(); e != nil || d != nil && x.Listed != nil {
				if e == nil {
					// It would only be added again, and come in.
					e = refuse("The directory looks after this person. Stop the access instead.")
				}
				return e
			}
			if e = t.drop(id); e != nil {
				return e
			}
			return t.note(accountNote{At: b.time(), Account: id, Who: x.Login, By: v.login, What: "Invitation withdrawn", Address: v.address, Device: v.device})
		}); e != nil {
			return e
		}
		v.done = p.say("The invitation is withdrawn.")
		form.Del("person")
	case "key":
		days := parseID(form.Get("days"))
		if days < 1 || days > 366 {
			return refuse("Choose until when the key works, at most a year.")
		}
		until := b.time().Add(time.Duration(days) * 24 * time.Hour)
		x := &account{Login: tidyLogin(form.Get("login")), Program: true, Role: form.Get("role"), User: parseID(form.Get("user")), Expires: &until}
		var e error
		if x.Companies, e = offices(nil); e != nil {
			return e
		}
		if strings.Contains(x.Login, "@") || !loginName.MatchString(x.Login) {
			return refuse("Give the key a short name, such as webshop or stock-scanner.")
		}
		if x.Role == "admin" {
			return refuse("A key cannot be an administrator. Choose the role that has just enough rights.")
		}
		if a.open() {
			return refuse("Set up the sign-in of an administrator first.")
		}
		if e := a.checkAccount(x); e != nil {
			return e
		}
		token, _ := newToken()
		token = keyPrefix + token
		x.Secret, x.Name = tokenHash(token), x.Login
		if e := b.add(ctx, x, v.visitor, "Key made as "+a.roleLabel(x.Role)+", until "+until.Format("Jan 2, 2006")); e != nil {
			return e
		}
		v.form = nil
		v.done, v.key = p.with("The key {1} is ready.", x.Login), token
	case "end":
		x := b.find(func(x *account) bool { return x.ID == id && x.Program })
		if x == nil {
			return missing
		}
		if e := b.store.change(ctx, func(t accountTx) error {
			if e := t.drop(id); e != nil {
				return e
			}
			return t.note(accountNote{At: b.time(), Account: id, Who: x.Login, By: v.login, What: "Key ended", Address: v.address, Device: v.device})
		}); e != nil {
			return e
		}
		v.done = p.with("The key {1} no longer works.", x.Login)
		form.Del("person")
	default:
		return refuse("Choose what to do.")
	}
	if _, e := b.look(ctx, ""); e != nil {
		return e
	}
	return nil
}
