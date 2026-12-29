package binnenkern

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Door puts a clock on a device that several people use, such as a tablet next
// to the entrance. The device has no sign-in: it holds a key that is good for
// this page only. It knows the names of who may use the clock, and tells
// somebody about their own clock after their own code, and nothing else.
type Door struct {
	Title string
	// People are the records with a user, and Scope the view of those who use
	// the clock.
	People, User, Scope string
	// In is an action on such a record, and Out one on a stretch. Runs is the
	// view of stretches without an end.
	In, Out, Runs string
	// Keepers are the roles that set up devices and hand out codes. An
	// administrator always can.
	Keepers []string `json:"Keepers,omitempty"`
	Style   string   `json:"Style,omitempty"`
	// Note says where people correct a time, because that is not possible here.
	Note string `json:"Note,omitempty"`
}

const (
	doorWord    = "door"
	doorSetUp   = time.Hour
	doorKeeps   = 400 * 24 * time.Hour
	codeDigits  = 6
	codeTries   = 5
	deviceTries = 30
	mostDoors   = 50
	// After this many wrong codes in a row a code no longer works at all.
	codeEnds = 30
	// The pages of the application with the forms: one for the devices, and one
	// where people choose their own code.
	doorsPage, codePage = "doors", "clock"
)

func (a *Engine) checkDoor(route string, r *Resource, d *Door) error {
	people := a.resource(d.People)
	if d.Title == "" || people == nil {
		return fmt.Errorf("the clock at the door for %s needs a title and people", route)
	}
	if f := people.field(d.User); f == nil || f.Ref != a.config.IdentityResource {
		return fmt.Errorf("the clock at the door for %s needs a link from %s to a user", route, d.People)
	}
	if a.config.Views[d.People][d.Scope] == nil || a.config.Views[route][d.Runs] == nil {
		return fmt.Errorf("the clock at the door for %s needs views of people and of what runs", route)
	}
	if a.config.Actions[d.In].Resource != d.People || a.config.Actions[d.Out].Resource != route {
		return fmt.Errorf("the clock at the door for %s needs an action to start and one to stop", route)
	}
	if d.Style != "" && !regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*\.css$`).MatchString(d.Style) {
		return fmt.Errorf("the clock at the door for %s needs the name of a stylesheet", route)
	}
	for _, role := range d.Keepers {
		if _, ok := a.config.Policies[role]; !ok {
			return fmt.Errorf("the clock at the door for %s names an unknown role %s", route, role)
		}
	}
	return nil
}

// doorOf finds the list with a clock at the door. There is one at most.
func (a *Engine) doorOf() (string, *Door) { return a.config.doorOf() }
func (c *Config) doorOf() (string, *Door) {
	for route, g := range c.Stretches {
		if g.Door != nil {
			return route, g.Door
		}
	}
	return "", nil
}

// openHall opens the book with the devices and the codes. It lies apart from
// the sign-ins: nothing in it opens the application.
func (a *Engine) openHall() error {
	_, d := a.doorOf()
	if d == nil || a.opt.ReadAPI {
		return nil
	}
	var store accountStore
	if a.db != nil {
		s := &accountTables{db: a.db, word: doorWord}
		if e := s.prepare(context.Background()); e != nil {
			return e
		}
		store = s
	} else {
		name := doorWord + ".json"
		if a.opt.Company != "" {
			name = doorWord + "-" + a.opt.Company + ".json"
		}
		store = &accountFile{path: a.besideFile(name)}
	}
	prefix := doorWord
	if a.opt.Company != "" {
		prefix = a.opt.Company + "/" + doorWord
	}
	b := &book{store: store, version: -1, now: a.opt.Now, name: a.config.Name + " " + prefix, style: d.Style}
	if _, e := b.look(context.Background(), ""); e != nil {
		return e
	}
	a.hall = &Engine{external: true, door: b, opt: Options{AppPrefix: prefix, Dir: a.opt.Dir, Address: a.opt.Address, Now: a.opt.Now, TimeZone: a.opt.TimeZone}}
	return nil
}

func codeLogin(user int) string { return "code-" + strconv.Itoa(user) }
func isDevice(x *account) bool  { return x.Program }
func (b *book) code(u int) *account {
	return b.find(func(x *account) bool { return x.Login == codeLogin(u) })
}

// weakCode says why a code is refused, or nothing.
func weakCode(code string) error {
	if len(code) != codeDigits || strings.Trim(code, "0123456789") != "" {
		return refuse("Use %d digits.", codeDigits)
	}
	same, up, down := true, true, true
	for i := 1; i < len(code); i++ {
		step := int(code[i]) - int(code[i-1])
		same, up, down = same && step == 0, up && step == 1, down && step == -1
	}
	if same || up || down || code[:3] == code[3:] || code[:2] == code[2:4] && code[:2] == code[4:] {
		return refuse("This code is easy to guess. Choose another one.")
	}
	return nil
}
func newCode() string {
	for {
		n, e := rand.Int(rand.Reader, big.NewInt(1000000))
		if e != nil {
			panic(e)
		}
		if code := fmt.Sprintf("%06d", n); weakCode(code) == nil {
			return code
		}
	}
}

// setCode gives a person a code. The old one stops working.
func (b *book) setCode(ctx context.Context, user int, code string, by visitor, what string) error {
	if e := weakCode(code); e != nil {
		return e
	}
	hash, e := hashPassword(ctx, code)
	if e != nil {
		return e
	}
	return b.store.change(ctx, func(t accountTx) error {
		x, e := t.byLogin(codeLogin(user))
		if e != nil {
			return e
		}
		if x == nil {
			x = &account{Login: codeLogin(user), User: user, Created: b.time()}
		}
		x.Secret, x.Failed = hash, 0
		if e = t.save(x); e != nil {
			return e
		}
		if e = t.forget(tokenHash("code:"+x.Login), ""); e != nil {
			return e
		}
		return t.note(accountNote{At: b.time(), Account: x.ID, Who: x.Login, By: by.login, What: what, Address: by.address, Device: by.device})
	})
}

// codeFits checks a code at a device. The attempt counts before the code is
// checked, so that many at the same time cannot slip through together.
func (b *book) codeFits(ctx context.Context, device *account, user int, code string) error {
	now, login := b.time(), codeLogin(user)
	key, here := tokenHash("code:"+login), "door "+strconv.Itoa(device.ID)
	var x *account
	if e := b.store.change(ctx, func(t accountTx) error {
		e := t.prune(now)
		if e != nil {
			return e
		}
		if x, e = t.byLogin(login); e != nil {
			return e
		}
		tries, e := t.tries(key, here, now.Add(-tryWindow))
		if e != nil {
			return e
		}
		mine, all := 0, 0
		for _, y := range tries {
			if y.Login == key {
				mine++
			}
			if y.Address == here {
				all++
			}
		}
		if mine >= codeTries || all >= deviceTries {
			return waiting{tryWindow}
		}
		return t.try(try{key, here, false, now})
	}); e != nil {
		return e
	}
	hash := ""
	if x != nil && x.Failed < codeEnds {
		hash = x.Secret
	}
	ok, e := passwordFits(ctx, code, hash)
	if e != nil {
		return e
	}
	var said error
	e = b.store.change(ctx, func(t accountTx) error {
		if x == nil {
			said = refuse("This code is not right. Try again.")
			return nil
		}
		y, e := t.byID(x.ID)
		if e != nil {
			return e
		}
		if y != nil && ok && y.Secret == hash {
			if y.Failed > 0 {
				y.Failed = 0
				if e = t.save(y); e != nil {
					return e
				}
			}
			return t.forget(key, here)
		}
		said = refuse("This code is not right. Try again.")
		if y == nil {
			return nil
		}
		what := "Wrong code at the door"
		if y.Failed++; y.Failed >= codeEnds {
			what, said = "Code stopped after many wrong attempts", refuse("This code no longer works. Ask personnel for a new one.")
		}
		if e = t.save(y); e != nil {
			return e
		}
		return t.note(accountNote{At: now, Account: y.ID, Who: y.Login, What: what, Device: device.Name})
	})
	if e == nil {
		e = said
	}
	return e
}

// once tells whether a page is sent for the first time.
func (b *book) once(ctx context.Context, nonce string) (first bool, e error) {
	if len(nonce) < 20 || len(nonce) > 60 {
		return false, nil
	}
	hash := tokenHash("door:" + nonce)
	e = b.store.change(ctx, func(t accountTx) error {
		p, e := t.pending(hash, b.time())
		if e != nil || p != nil {
			return e
		}
		first = true
		return t.pend(pending{Hash: hash, Kind: "form", Address: "door", Expires: b.time().Add(24 * time.Hour)})
	})
	return first, e
}

func (a *Engine) doorCookie(w http.ResponseWriter, r *http.Request, token string) {
	secure := a.overHTTPS(r)
	http.SetCookie(w, &http.Cookie{Name: a.cookieName(r, secure), Value: token, Path: "/", MaxAge: int(doorKeeps / time.Second), HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secure})
}

type doorPerson struct {
	ID         int
	Name, Mark string
	row        Row
	user       int
}

// atDoor lists who can use the clock now. The caller holds the lock.
func (a *Engine) atDoor(d *Door) (out []doorPerson) {
	r := a.resource(d.People)
	in, user := a.inView(r, d.Scope), r.field(d.User).Key
	for _, x := range a.state.all(d.People) {
		if u := num(x[user]); u > 0 && in(x) {
			name := a.recordTitle(*r, x)
			mark := ""
			for i, word := range strings.Fields(name) {
				if i < 2 {
					mark += string([]rune(word)[:1])
				}
			}
			out = append(out, doorPerson{num(x["id"]), name, strings.ToUpper(mark), x, u})
		}
	}
	slices.SortFunc(out, func(x, y doorPerson) int {
		return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	return out
}

// doorHTTP answers every address of the clock at the door. It never hands a
// request on, so the device reaches nothing else with its key.
func (a *Engine) doorHTTP(w http.ResponseWriter, r *http.Request, alone bool) bool {
	base := "/" + doorWord
	if a.opt.Company != "" {
		base = "/" + a.opt.Company + base
	}
	path, ok := strings.CutPrefix(r.URL.Path, base)
	if !ok || path != "" && path[0] != '/' {
		return false
	}
	if !rightPlace(w, r) {
		return true
	}
	conf := a.announced.Load()
	_, d := conf.doorOf()
	if d == nil || a.hall == nil {
		http.NotFound(w, r)
		return true
	}
	h, b := a.hall, a.hall.door
	// With "no-referrer" a browser would not say where a form comes from.
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("X-Robots-Tag", "noindex")
	get := r.Method == "GET" || r.Method == "HEAD"
	if !get && r.Method != "POST" {
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return true
	}
	if get {
		file := map[string][2]string{"/door.css": {"text/css", accountsCSS + doorCSS + mirrorCSS}, "/door.js": {"text/javascript", doorJS}}[path]
		if file[0] != "" {
			w.Header().Set("Content-Type", file[0]+"; charset=utf-8")
			w.Write([]byte(file[1]))
			return true
		}
	}
	if get && path == "/style.css" && d.Style != "" {
		http.ServeFile(struct{ http.ResponseWriter }{w}, r, filepath.Join(a.opt.Dir, "public", d.Style))
		return true
	}
	page := func(code int, name string, data Row) {
		data["Base"], data["Style"], data["App"] = base, d.Style, conf.Name
		if data["Title"] == nil {
			data["Title"] = d.Title
		}
		if name == "names" {
			// The language stays with the device.
			data["Tongues"] = tongues(w)
		}
		var out bytes.Buffer
		if e := doorPages.execute(&out, name, data, textsOf(w)); e != nil {
			log.Print("door: ", e)
			http.Error(w, "The page cannot be shown", 500)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(code)
		w.Write(out.Bytes())
	}
	if path == "" {
		http.Redirect(w, r, base+"/", http.StatusSeeOther)
		return true
	}
	if path != "/" && path != "/set" {
		page(http.StatusNotFound, "stop", Row{"Title": "This page does not exist", "Text": "Go back to the clock."})
		return true
	}
	var form url.Values
	if !get {
		if form, ok = formOf(w, r); !ok {
			return true
		}
	}
	token := h.readCookie(r)
	if _, e := b.look(r.Context(), ""); e != nil {
		log.Print("door: ", e)
		page(http.StatusServiceUnavailable, "stop", Row{"Title": "The clock does not answer", "Text": "Nothing is saved. Try again in a moment."})
		return true
	}
	if path == "/set" {
		a.setDoor(w, r, form, page, base)
		return true
	}
	var device *account
	if token != "" {
		hash := tokenHash(token)
		device = b.find(func(x *account) bool { return isDevice(x) && x.Secret == hash })
	}
	if device == nil {
		page(http.StatusForbidden, "stop", Row{"Title": "This device is not a clock", "Text": "Ask personnel to set it up. They get a link that you open here once."})
		return true
	}
	if now := b.time(); device.Seen == nil || now.Sub(*device.Seen) >= time.Hour {
		if e := b.store.change(r.Context(), func(t accountTx) error {
			y, e := t.byID(device.ID)
			if e != nil || y == nil {
				return e
			}
			y.Seen = &now
			return t.save(y)
		}); e != nil {
			log.Print("door: ", e)
		}
	}
	if get {
		if token != "" {
			// The key stays for as long as the device is in use.
			h.doorCookie(w, r, token)
		}
		release, e := a.acquire(!alone)
		if e != nil {
			page(http.StatusServiceUnavailable, "stop", Row{"Title": "The clock does not answer", "Text": "Nothing is saved. Try again in a moment."})
			return true
		}
		list, zone := a.atDoor(d), a.location().String()
		release()
		if who := r.URL.Query().Get("who"); who != "" {
			i := slices.IndexFunc(list, func(p doorPerson) bool { return strconv.Itoa(p.ID) == who })
			if i < 0 {
				http.Redirect(w, r, base+"/", http.StatusSeeOther)
				return true
			}
			page(200, "code", Row{"Person": list[i], "Form": newNonce(), "Digits": codeDigits, "Pad": doorPad})
			return true
		}
		page(200, "names", Row{"People": list, "Name": device.Name, "Zone": zone})
		return true
	}
	a.atClockDoor(w, r, d, device, form, page, base)
	return true
}

var doorPad = strings.Fields("1 2 3 4 5 6 7 8 9 Clear 0 ⌫")

type doorPage func(code int, name string, data Row)

// atClockDoor starts or stops the clock of one person.
func (a *Engine) atClockDoor(w http.ResponseWriter, r *http.Request, d *Door, device *account, form url.Values, page doorPage, base string) {
	b, id := a.hall.door, parseID(form.Get("who"))
	do := form.Get("do")
	if do != "in" && do != "out" {
		http.Error(w, "Choose to start or to stop", http.StatusBadRequest)
		return
	}
	release, e := a.acquire(true)
	if e != nil {
		page(http.StatusServiceUnavailable, "stop", Row{"Title": "The clock does not answer", "Text": "Nothing is saved. Try again in a moment."})
		return
	}
	list := a.atDoor(d)
	release()
	i := slices.IndexFunc(list, func(p doorPerson) bool { return p.ID == id })
	if i < 0 {
		http.Redirect(w, r, base+"/", http.StatusSeeOther)
		return
	}
	who := list[i]
	wrong := func(code int, e error) {
		page(code, "code", Row{"Person": who, "Form": newNonce(), "Digits": codeDigits, "Pad": doorPad, "Wrong": toldAtDoor(e)})
	}
	if e = b.codeFits(r.Context(), device, who.user, form.Get("code")); e != nil {
		wrong(http.StatusUnprocessableEntity, e)
		return
	}
	// The page somebody left behind cannot be sent again by the next person.
	first, e := b.once(r.Context(), form.Get("form"))
	if e != nil || !first {
		if e != nil {
			log.Print("door: ", e)
		}
		http.Redirect(w, r, base+"/", http.StatusSeeOther)
		return
	}
	said, e := a.clockAtDoor(r.Context(), d, who, do == "in")
	if e != nil {
		data := Row{"Title": "Not saved", "Person": who, "Text": toldAtDoor(e), "Note": d.Note, "Bad": true}
		page(http.StatusConflict, "done", data)
		return
	}
	page(200, "done", said)
}

func toldAtDoor(e error) string {
	var wait waiting
	var no refused
	switch {
	case errors.As(e, &wait), errors.As(e, &no):
		return e.Error()
	}
	if s := complain(e); s != "" {
		return s
	}
	return "This did not work. Try again."
}

// clockAtDoor does what the person asks, with the same rules as on their own
// screen. The history says that it was at a door, and not at which one.
func (a *Engine) clockAtDoor(ctx context.Context, d *Door, who doorPerson, in bool) (Row, error) {
	done, e := a.commandDecision(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	route, _ := a.doorOf()
	r := a.resource(route)
	k, ok := a.stretchOf(r)
	x := a.state.find(d.People, who.ID)
	if !ok || x == nil || num(x[a.resource(d.People).field(d.User).Key]) != who.user || !a.inView(a.resource(d.People), d.Scope)(x) {
		return nil, refuse("You do not use the clock any more. Ask personnel.")
	}
	running := func() Row {
		on := a.inView(r, d.Runs)
		for _, y := range a.state.where(route, k.person, float64(who.user)) {
			if on(y) {
				return y
			}
		}
		return nil
	}
	now := running()
	if in == (now != nil) {
		if in {
			if day := argString(now, k.day); day != dayText(a.now().In(a.location())) {
				return nil, refuse("You are already clocked in, since %s on %s.", argString(now, k.from), readableDay(day))
			}
			return nil, refuse("You are already clocked in, since %s.", argString(now, k.from))
		}
		return nil, refuse("You are not clocked in.")
	}
	a.principal, a.origin, a.acting = doorWord, "clock", who.user
	old := a.actor
	a.actor = Identity{Role: "admin", User: who.user, Login: doorWord}
	defer func() { a.actor = old }()
	name, of := d.In, x
	if !in {
		name, of = d.Out, now
	}
	id := of["id"]
	if _, e = a.act(name, Row{"id": id, "version": of["version"]}, true, nil); e != nil {
		if g := a.config.Stretches[route]; g.Refusal != "" && strings.Contains(e.Error(), g.Refusal) {
			return nil, refuse("%s", g.Refusal)
		}
		return nil, e
	}
	if in {
		y := running()
		if y == nil {
			return nil, errors.New("the clock did not start")
		}
		return Row{"Title": "Clocked in", "At": argString(y, k.from), "Person": who}, nil
	}
	return Row{"Title": "Clocked out", "At": argString(a.state.find(route, num(id)), k.to), "Person": who}, nil
}

// setDoor turns the device that opens a link into a clock, once.
func (a *Engine) setDoor(w http.ResponseWriter, r *http.Request, form url.Values, page doorPage, base string) {
	h := a.hall
	b := h.door
	key := r.URL.Query().Get("key")
	if form != nil {
		key = form.Get("key")
	}
	// Whoever is signed in here would leave that open for everybody.
	open := a.door != nil && a.readCookie(r) != ""
	if form == nil {
		var x *account
		e := b.store.change(r.Context(), func(t accountTx) (e error) {
			x, e = t.linked(tokenHash(key), b.time())
			return e
		})
		if e != nil || x == nil {
			page(http.StatusGone, "stop", Row{"Title": "This link no longer works", "Text": "It was used already, or it is more than an hour old. Ask personnel for a new one."})
			return
		}
		page(200, "set", Row{"Name": x.Name, "Key": key, "Open": open})
		return
	}
	token, hash := newToken()
	by := caller(r)
	e := b.store.change(r.Context(), func(t accountTx) error {
		x, e := t.linked(tokenHash(key), b.time())
		if e != nil {
			return e
		}
		if x == nil || !isDevice(x) {
			return missing
		}
		if e = t.unlink(x.ID); e != nil {
			return e
		}
		now := b.time()
		x.Secret, x.Seen = hash, &now
		if e = t.save(x); e != nil {
			return e
		}
		return t.note(accountNote{At: now, Account: x.ID, Who: x.Name, What: "Device set up", Address: by.address, Device: by.device})
	})
	if e != nil {
		page(http.StatusGone, "stop", Row{"Title": "This link no longer works", "Text": "It was used already, or it is more than an hour old. Ask personnel for a new one."})
		return
	}
	if open {
		s, e := a.door.look(r.Context(), tokenHash(a.readCookie(r)))
		if e == nil && s != nil {
			e = a.door.store.change(r.Context(), func(t accountTx) error { return t.end(s.Account, s.Hash, "") })
		}
		if e != nil {
			log.Print("door: ", e)
		}
		a.writeCookie(w, r, "")
	}
	h.doorCookie(w, r, token)
	http.Redirect(w, r, base+"/", http.StatusSeeOther)
}

// doorSaid is what a form on the pages for personnel led to.
type doorSaid struct{ Done, Wrong, Link, Code, Person string }
type doorKey struct{}

func (a *Engine) keepsDoor(d *Door) bool {
	return a.actor.Role == "admin" || a.policy == nil && a.actor.Role == "" || slices.Contains(d.Keepers, a.actor.Role)
}

// doors is what the pages show: the devices, and who has a code. Codes
// themselves are not kept.
func (v *view) doors() (Row, error) {
	a := v.a
	root := a.main()
	_, d := a.doorOf()
	if d == nil || root.hall == nil {
		return Row{"on": false}, nil
	}
	b := root.hall.door
	if _, e := b.look(context.Background(), ""); e != nil {
		return nil, e
	}
	user := a.actor.User
	mine := b.code(user)
	out := Row{"on": true, "keeps": a.keepsDoor(d), "code": mine != nil && mine.Failed < codeEnds, "stopped": mine != nil && mine.Failed >= codeEnds, "devices": []Row{}, "people": []Row{}, "done": "", "wrong": "", "link": "", "new": "", "person": ""}
	if s := v.door; s != nil {
		out["done"], out["wrong"], out["link"], out["new"], out["person"] = s.Done, s.Wrong, s.Link, s.Code, s.Person
	}
	used := false
	for _, x := range b.list() {
		used = used || isDevice(x) && x.Secret != ""
	}
	out["used"] = used
	if !a.keepsDoor(d) {
		return out, nil
	}
	var devices, people []Row
	for _, x := range b.list() {
		if isDevice(x) {
			seen := ""
			if x.Seen != nil {
				seen = dayText(x.Seen.In(a.location()))
			}
			devices = append(devices, Row{"id": x.ID, "name": x.Name, "ready": x.Secret != "", "seen": seen})
		}
	}
	for _, p := range a.writer().atDoor(d) {
		x := b.code(p.user)
		people = append(people, Row{"id": p.ID, "name": p.Name, "code": x != nil && x.Failed < codeEnds, "stopped": x != nil && x.Failed >= codeEnds})
	}
	out["devices"], out["people"] = devices, people
	return out, nil
}

// doorsHTTP takes the forms on the pages /doors and /clock. Programs cannot
// send them. The caller holds the lock.
func (a *Engine) doorsHTTP(w http.ResponseWriter, r *http.Request) bool {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if r.Method != "POST" || name != doorsPage && name != codePage {
		return false
	}
	root := a.main()
	_, d := a.doorOf()
	v := visitOf(r)
	if d == nil || root.hall == nil || !a.hasPage(name, "index.html") {
		http.NotFound(w, r)
		return true
	}
	if v != nil && v.person != nil && v.person.Program || name == doorsPage && !a.keepsDoor(d) {
		result(w, nil, forbidden)
		return true
	}
	form, ok := formOf(w, r)
	if !ok {
		return true
	}
	by := caller(r)
	by.login = a.actor.Login
	said := &doorSaid{}
	var e error
	if name == codePage {
		e = root.ownCode(r, d, a.actor.User, form, by, said, a.words())
	} else {
		e = root.keepDoors(r, d, form, by, said, a.words())
	}
	if e != nil {
		said.Wrong = a.words().said(toldAtDoor(e))
	}
	// The answer holds a link or a code that is shown once, so it is the page
	// itself and not another address.
	q := r.WithContext(context.WithValue(r.Context(), doorKey{}, said))
	q.Method = "GET"
	a.page(w, q, []string{name})
	return true
}

// ownCode lets somebody choose their own code.
func (a *Engine) ownCode(r *http.Request, d *Door, user int, form url.Values, by visitor, said *doorSaid, p *phrases) error {
	if !slices.ContainsFunc(a.atDoor(d), func(p doorPerson) bool { return p.user == user }) {
		return refuse("You do not use the clock. Ask personnel.")
	}
	if form.Get("code") != form.Get("again") {
		return refuse("The two codes are not the same.")
	}
	if e := a.hall.door.setCode(r.Context(), user, form.Get("code"), by, "Chose a code"); e != nil {
		return e
	}
	said.Done = p.say("Your code is saved. Use it at the clock at the door.")
	return nil
}

// keepDoors sets up devices and hands out codes.
func (a *Engine) keepDoors(r *http.Request, d *Door, form url.Values, by visitor, said *doorSaid, p *phrases) error {
	b, ctx := a.hall.door, r.Context()
	id := parseID(form.Get("id"))
	device := func(work func(t accountTx, x *account) (string, error)) (name string, e error) {
		e = b.store.change(ctx, func(t accountTx) error {
			x, e := t.byID(id)
			if e != nil {
				return e
			}
			if x == nil || !isDevice(x) {
				return refuse("This device is no longer here.")
			}
			name = x.Name
			what, e := work(t, x)
			if e != nil {
				return e
			}
			return t.note(accountNote{At: b.time(), Account: x.ID, Who: x.Name, By: by.login, What: what, Address: by.address, Device: by.device})
		})
		return name, e
	}
	// link makes a link that works once. A device in use goes on until then.
	link := func() (string, error) {
		token, hash := newToken()
		name, e := device(func(t accountTx, x *account) (string, error) {
			if e := t.unlink(x.ID); e != nil {
				return "", e
			}
			return "Got a link", t.link(invitation{hash, x.ID, b.time().Add(doorSetUp)})
		})
		if e != nil {
			return "", e
		}
		said.Link = strings.TrimSuffix(a.publicBase(r), "/") + "/" + a.hall.opt.AppPrefix + "/set?key=" + token
		return name, nil
	}
	switch form.Get("do") {
	case "add":
		name := strings.Join(strings.Fields(form.Get("name")), " ")
		if name == "" || len(name) > 60 {
			return refuse("Give the device a short name, such as Front door.")
		}
		x := &account{Login: "door-" + strings.ToLower(newNonce()), Name: name, Program: true, Created: b.time()}
		if e := b.store.change(ctx, func(t accountTx) error {
			all, e := t.accounts()
			if e != nil {
				return e
			}
			n := 0
			for _, y := range all {
				if isDevice(y) {
					if n++; strings.EqualFold(y.Name, name) {
						return refuse("There is a device with this name already.")
					}
				}
			}
			if n >= mostDoors {
				return refuse("There are %d devices already. Remove one first.", mostDoors)
			}
			return t.save(x)
		}); e != nil {
			return e
		}
		id = x.ID
		_, e := link()
		said.Done = p.with("{1} is ready to be set up.", name)
		return e
	case "link":
		name, e := link()
		said.Done = p.with("{1} has a new link.", name)
		return e
	case "remove":
		name, e := device(func(t accountTx, x *account) (string, error) { return "Removed", t.drop(x.ID) })
		said.Done = p.with("{1} is no longer a clock.", name)
		return e
	case "code":
		list := a.atDoor(d)
		i := slices.IndexFunc(list, func(p doorPerson) bool { return p.ID == id })
		if i < 0 {
			return refuse("This person does not use the clock.")
		}
		code := newCode()
		if e := b.setCode(ctx, list[i].user, code, by, "Got a new code"); e != nil {
			return e
		}
		said.Code, said.Person = code, list[i].Name
		return nil
	}
	return refuse("Choose what to do.")
}

var doorPages = &ownPage{name: "door", text: doorHTML}

const doorHTML = `{{define "top"}}<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex">
<title>{{.Title}} · {{.App}}</title><link rel="stylesheet" href="{{.Base}}/door.css">{{if .Style}}<link rel="stylesheet" href="{{.Base}}/style.css">{{end}}{{end}}
{{define "body"}}<script defer src="{{.Base}}/door.js"></script></head>{{end}}
{{define "stop"}}{{template "top" .}}{{template "body" .}}<body class="ac-door"><main><h1>{{.Title}}</h1><p>{{.Text}}</p><p><a href="{{.Base}}/">Open the clock</a></p></main></body></html>{{end}}
{{define "set"}}{{template "top" .}}{{template "body" .}}<body class="ac-door"><main><h1>Use this device as a clock</h1><p>It becomes “{{.Name}}”. Everybody who uses the clock can start and stop it here, with a code of their own.</p>
<p>The device shows the names of those people. It never shows their times.{{if .Open}} You are signed in to {{.App}} on this device. That ends now, so that nobody can use it in your name.{{end}}</p>
<form method="post" action="{{.Base}}/set"><input type="hidden" name="key" value="{{.Key}}"><button class="ac-go">Use this device</button></form></main></body></html>{{end}}
{{define "names"}}{{template "top" .}}{{template "body" .}}<body class="dr" data-fresh="{{.Base}}/"><header><div><h1>{{.Title}}</h1><p>{{.Name}}</p></div><time data-zone="{{.Zone}}"></time></header>
<main>{{if .People}}<label class="dr-find" hidden><span>Find your name</span><input type="search" autocomplete="off" spellcheck="false"></label><ul class="dr-names">{{range .People}}<li><a href="{{$.Base}}/?who={{.ID}}"><i aria-hidden="true">{{.Mark}}</i><span>{{.Name}}</span></a></li>{{end}}</ul><p class="dr-none" hidden>Nobody has this name.</p>{{else}}<p class="dr-none">Nobody uses the clock yet. Personnel can turn it on for a person.</p>{{end}}</main></body></html>{{end}}
{{define "code"}}{{template "top" .}}<noscript><meta http-equiv="refresh" content="60;url={{.Base}}/"></noscript>{{template "body" .}}<body class="dr dr-one" data-back="{{.Base}}/" data-after="45"><main><p class="dr-back"><a href="{{.Base}}/">Not you? Choose another name</a></p><h1>{{.Person.Name}}</h1>
{{with .Wrong}}<p class="ac-say" data-bad role="alert">{{.}}</p>{{end}}<form method="post" action="{{.Base}}/" autocomplete="off"><input type="hidden" name="who" value="{{.Person.ID}}"><input type="hidden" name="form" value="{{.Form}}">
<label><span>Your code</span><input class="dr-code" type="password" name="code" inputmode="numeric" pattern="[0-9]+" minlength="{{.Digits}}" maxlength="{{.Digits}}" title="{{.Digits}} digits" autocomplete="off" required autofocus></label>
<div class="dr-pad" hidden>{{range $n := .Pad}}<button type="button" data-key="{{$n}}">{{if eq $n "Clear"}}Clear{{else}}{{$n}}{{end}}</button>{{end}}</div>
<p class="ac-say" data-bad data-offline role="alert" hidden>There is no connection, so nothing was saved. Try again, or tell your manager when you started or stopped.</p>
<div class="dr-do"><button class="dr-in" name="do" value="in">Clock in</button><button class="dr-out" name="do" value="out">Clock out</button></div></form></main></body></html>{{end}}
{{define "done"}}{{template "top" .}}<meta http-equiv="refresh" content="{{if .Bad}}15{{else}}6{{end}};url={{.Base}}/">{{template "body" .}}<body class="dr dr-one" data-back="{{.Base}}/" data-after="{{if .Bad}}12{{else}}4{{end}}"><main class="dr-said"{{if .Bad}} data-bad{{end}} role="status"><p>{{.Person.Name}}</p><h1>{{.Title}}</h1>{{with .At}}<strong>{{.}}</strong>{{end}}{{with .Text}}<p>{{.}}</p>{{end}}{{with .Note}}<p>{{.}}</p>{{end}}<a class="dr-ready" href="{{.Base}}/">Done</a></main></body></html>{{end}}`

const doorCSS = `
:root{color-scheme:light dark}
.dr{margin:0;min-height:100dvh;background:var(--ac-page);color:var(--ac-text);font:18px/1.4 -apple-system,BlinkMacSystemFont,"Inter","Segoe UI",Arial,sans-serif;-webkit-font-smoothing:antialiased;touch-action:manipulation}
.dr,.dr *{box-sizing:border-box}.dr [hidden]{display:none!important}.dr h1,.dr p,.dr ul{margin:0;padding:0}
.dr>header{display:flex;align-items:center;justify-content:space-between;gap:20px;padding:20px clamp(16px,4vw,44px);background:var(--bk-page);border-bottom:1px solid var(--ac-rule)}
.dr>header h1{font-size:24px;letter-spacing:-.03em;font-weight:650}.dr>header p{color:var(--ac-dim);font-size:15px}.dr time{font-size:34px;font-weight:600;letter-spacing:-.03em;font-variant-numeric:tabular-nums}
.dr>main{padding:24px clamp(16px,4vw,44px)}
.dr-find{display:grid;gap:6px;max-width:420px;margin-bottom:20px;font-size:15px;color:var(--ac-dim)}
.dr input:not([type=hidden]){width:100%;height:52px;padding:0 16px;border:1px solid var(--bk-edge);border-radius:12px;background:var(--bk-page);color:var(--ac-text);font:inherit}
.dr-names{list-style:none;display:grid;grid-template-columns:repeat(auto-fill,minmax(min(250px,100%),1fr));gap:12px}
.dr-names a{display:flex;align-items:center;gap:14px;min-height:72px;padding:12px 16px;border:1px solid var(--ac-rule);border-radius:14px;background:var(--bk-page);color:inherit;text-decoration:none;font-weight:550}
.dr-names a span{min-width:0;overflow-wrap:anywhere}.dr-names i{flex:none;display:grid;place-items:center;width:44px;height:44px;border-radius:50%;background:var(--bk-tint);color:var(--ac-deep);font-size:15px;font-weight:600;font-style:normal}
.dr-names a:active{background:var(--bk-fill)}.dr :is(a,button,input):focus-visible{outline:3px solid var(--bk-violet-dot);outline-offset:2px}
.dr-none{color:var(--ac-dim)}
.dr-one{display:grid;place-items:center;padding:20px 16px}.dr-one>main{width:min(400px,100%);padding:26px;border:1px solid var(--ac-rule);border-radius:20px;background:var(--bk-page)}
.dr-one h1{font-size:28px;line-height:1.2;letter-spacing:-.03em;overflow-wrap:anywhere}.dr-back{font-size:15px;margin-bottom:10px!important}.dr-back a{display:inline-block;padding:6px 0;color:var(--ac-deep)}
.dr-one form{display:grid;gap:16px;margin-top:16px}.dr-one label{display:grid;gap:6px;font-size:15px;color:var(--ac-dim)}.dr .dr-code{text-align:center;font-size:30px;letter-spacing:.4em;height:60px}
.dr-one .ac-say{margin:12px 0 0!important;font-size:16px}.dr-pad{display:grid;grid-template-columns:repeat(3,1fr);gap:8px}
.dr button{min-height:58px;border:1px solid var(--bk-edge);border-radius:12px;background:var(--ac-soft);color:inherit;font-family:inherit;font-size:24px;font-weight:600;cursor:pointer}.dr button:active{background:var(--bk-fill)}
.dr .dr-pad button[data-key=Clear]{font-size:16px}
.dr-do{display:grid;grid-template-columns:1fr 1fr;gap:10px}.dr .dr-do button{font-size:18px}.dr .dr-in{background:var(--ac-go);border-color:var(--ac-go);color:white}
.dr-said{display:grid;gap:10px;justify-items:center;text-align:center;padding:40px 26px!important}.dr-said strong{font-size:64px;line-height:1.1;letter-spacing:-.04em;color:var(--bk-ok);font-variant-numeric:tabular-nums}.dr-said p{color:var(--ac-dim)}.dr-said[data-bad] h1{color:var(--ac-bad)}
.dr-ready{margin-top:12px;padding:14px 40px;border:1px solid var(--bk-edge);border-radius:12px;color:inherit;text-decoration:none;font-weight:600}
@media(max-height:700px){.dr button{min-height:48px}.dr-one>main{padding:16px 22px}}`

const doorJS = `// The clock at the door. Everything works without it.
(()=>{
const one=q=>document.querySelector(q),all=q=>[...document.querySelectorAll(q)],body=document.body
const time=one('time[data-zone]')
if(time){const tell=()=>{time.textContent=new Date().toLocaleTimeString('en-GB',{hour:'2-digit',minute:'2-digit',timeZone:time.dataset.zone||'UTC'})};tell();setInterval(tell,1000)}
// A page with a name on it does not stay, and the way back does not lead to it.
const back=body.dataset.back
if(back){
 let timer
 const wait=()=>{clearTimeout(timer);timer=setTimeout(()=>location.replace(back),1000*body.dataset.after)}
 wait()
 if(one('form'))for(const e of ['pointerdown','keydown'])addEventListener(e,wait)
 for(const a of all('a'))a.addEventListener('click',e=>{e.preventDefault();location.replace(back)})
}
addEventListener('pageshow',e=>{if(e.persisted)location.reload()})
const find=one('.dr-find')
if(find&&all('.dr-names li').length>12){
 find.hidden=false
 const plain=s=>s.normalize('NFD').replace(/\p{M}/gu,'').toLowerCase()
 find.querySelector('input').addEventListener('input',e=>{let n=0;for(const x of all('.dr-names li')){x.hidden=!plain(x.textContent).includes(plain(e.target.value.trim()));n+=!x.hidden}one('.dr-none').hidden=n>0})
}
for(const a of all('.dr-names a'))a.addEventListener('click',e=>{e.preventDefault();location.replace(a.href)})
// New names come by themselves, but only when the server answers.
if(body.dataset.fresh)setInterval(()=>{if(!one('input:focus'))fetch(body.dataset.fresh).then(x=>x.ok&&location.reload()).catch(()=>{})},5*60*1000)
const pad=one('.dr-pad'),code=one('.dr-code')
if(pad){
 pad.hidden=false
 if(matchMedia('(pointer:coarse)').matches){code.inputMode='none'}
 pad.addEventListener('click',e=>{const k=e.target.dataset.key;if(!k)return;code.value=k==='Clear'?'':k==='⌫'?code.value.slice(0,-1):(code.value+k).slice(0,code.maxLength)})
 let sent=false
 one('form').addEventListener('submit',e=>{const off=!navigator.onLine;one('[data-offline]').hidden=!off;if(off||sent)e.preventDefault();else sent=true})
}
})()
`
