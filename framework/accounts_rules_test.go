package binnenkern

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime/quotedprintable"
	"net/http/httptest"
	"net/mail"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/argon2"
)

// crossed is a store where something else happens just before the nth change.
type crossed struct {
	accountStore
	left int
	do   func(accountTx) error
}

func (c *crossed) change(ctx context.Context, work func(accountTx) error) error {
	if c.left--; c.left == 0 {
		if e := c.accountStore.change(ctx, c.do); e != nil {
			return e
		}
	}
	return c.accountStore.change(ctx, work)
}

// broken is a store that cannot be reached.
type broken struct{ accountStore }

func (broken) status(context.Context, string) (int64, bool, *session, error) {
	return 0, false, nil, errors.New("the secret address of the database")
}

func (p *porch) tx(work func(accountTx) error) {
	p.t.Helper()
	if e := p.a.door.store.change(context.Background(), work); e != nil {
		p.t.Fatal(e)
	}
}
func (p *porch) account(login string) (x *account) {
	p.t.Helper()
	p.tx(func(t accountTx) (e error) { x, e = t.byLogin(login); return e })
	return x
}
func (p *porch) sessionsOf(login string) (out []session) {
	p.t.Helper()
	id := p.account(login).ID
	p.tx(func(t accountTx) (e error) { out, e = t.sessions(id); return e })
	return out
}
func (p *porch) said(login string) string {
	p.t.Helper()
	id, out := 0, ""
	if login != "" {
		id = p.account(login).ID
	}
	p.tx(func(t accountTx) error {
		notes, e := t.notes(id, 0, 200)
		for _, n := range notes {
			out += n.What + "\n"
		}
		return e
	})
	return out
}

// Something changes between checking a password and using the answer.
func TestAccountCrossings(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	p.person(boss, "maya@example.com", "2", "rep")
	ctx := context.Background()
	b, v := p.a.door, visitor{address: "10.0.0.2", device: "Firefox"}
	store := b.store
	during := func(n int, change func(*account)) {
		b.store = &crossed{store, n, func(t accountTx) error {
			x, e := t.byLogin("maya@example.com")
			if e != nil {
				return e
			}
			change(x)
			return t.save(x)
		}}
	}
	was := p.account("maya@example.com").Secret
	during(2, func(x *account) { x.Secret = "another" })
	if _, _, e := b.signIn(ctx, "maya@example.com", testWords, v); e == nil || !strings.Contains(e.Error(), "do not match") {
		t.Fatal("signed in with a password that was just replaced: ", e)
	}
	b.store = store
	set := func(change func(*account)) {
		t.Helper()
		b.store = store
		p.tx(func(t accountTx) error {
			x, e := t.byLogin("maya@example.com")
			if e != nil {
				return e
			}
			change(x)
			return t.save(x)
		})
	}
	set(func(x *account) { x.Secret = was })
	during(2, func(x *account) { x.Stopped = true })
	if _, _, e := b.signIn(ctx, "maya@example.com", testWords, v); e == nil || !strings.Contains(e.Error(), "stopped") {
		t.Fatal("signed in after being stopped: ", e)
	}
	set(func(x *account) { x.Stopped = false })
	for name, change := range map[string]func(*account){
		"stopped": func(x *account) { x.Stopped = true }, "another password": func(x *account) { x.Secret = "another" },
	} {
		token, _, e := b.signIn(ctx, "maya@example.com", testWords, v)
		if e != nil {
			t.Fatal(e)
		}
		s := &session{Hash: tokenHash(token), Account: p.account("maya@example.com").ID, Started: b.time()}
		// The first change of newPassword counts the try, the last one saves.
		saw := 0
		for n := 1; n < 6; n++ {
			set(func(x *account) { x.Secret, x.Stopped = was, false })
			if _, e = b.look(ctx, ""); e != nil {
				t.Fatal(e)
			}
			during(n, change)
			_, e = b.newPassword(ctx, s, testWords, "eleven slow purple trams", v, nil)
			if c := b.store.(*crossed); c.left <= 0 {
				saw++
				if e == nil {
					t.Fatal("a new password in spite of ", name)
				}
			}
		}
		if saw != 3 {
			t.Fatal("crossed ", saw)
		}
		set(func(x *account) { x.Secret, x.Stopped = was, false })
	}
	if _, e := b.look(ctx, ""); e != nil {
		t.Fatal(e)
	}
	s := &session{Hash: "x", Account: p.account("maya@example.com").ID, Started: b.time()}
	if _, e := b.newPassword(ctx, s, testWords, "short", v, nil); e == nil || !strings.Contains(e.Error(), "at least") {
		t.Fatal(e)
	}
	// Two people open the same link.
	x := boss.post("/app/access", 200, "do", "link", "person", p.id("maya@example.com"))
	key := keyOf(boss.link(x))
	id := p.account("maya@example.com").ID
	b.store = &crossed{store, 2, func(t accountTx) error { return t.unlink(id) }}
	if _, e := b.join(ctx, key, "eleven slow purple trams", v, func(*account) []string { return nil }); e == nil {
		t.Fatal("one link worked twice")
	}
	b.store = store
	if p.account("maya@example.com").Secret != was {
		t.Fatal("the password changed")
	}
}

// What a password costs to check grows with the years. Signing in renews it.
func TestAccountHashes(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	p.person(boss, "maya@example.com", "2", "rep")
	salt := []byte("0123456789abcdef")
	old := "$argon2id$v=19$m=32,t=1,p=1$MDEyMzQ1Njc4OWFiY2RlZg$" + base64.RawStdEncoding.EncodeToString(argon2.IDKey([]byte(testWords), salt, 1, 32, 1, 32))
	p.tx(func(t accountTx) error {
		x, e := t.byLogin("maya@example.com")
		if e != nil {
			return e
		}
		x.Secret = old
		return t.save(x)
	})
	p.guest("10.0.0.2").post("/app/login", 422, "login", "maya@example.com", "password", testWords+"!")
	if p.account("maya@example.com").Secret != old {
		t.Fatal("a wrong password renews the hash")
	}
	p.signed("10.0.0.2", "maya@example.com", testWords)
	now := p.account("maya@example.com").Secret
	if now == old {
		t.Fatal("the hash stays weak")
	}
	p.signed("10.0.0.2", "maya@example.com", testWords)
	if p.account("maya@example.com").Secret != now {
		t.Fatal("a good hash is renewed each time")
	}
	p.guest("10.0.0.3").post("/app/login", 422, "login", "nobody@example.com", "password", testWords)
	if s := p.said(""); !strings.Contains(s, "Attempt with an unknown login") {
		t.Fatal(s)
	}
	x := boss.post("/app/access", 200, "do", "invite", "user", "3", "login", "sam", "role", "rep")
	boss.link(x)
	if got := p.account("sam").Created; !got.Equal(p.now) {
		t.Fatal("made at ", got)
	}
}

// Sessions and links end with the change that makes them wrong.
func TestAccountEndings(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	ctx := context.Background()
	b, by := p.a.door, visitor{login: "boss@example.com", account: p.account("boss@example.com").ID}
	p.person(boss, "maya@example.com", "2", "rep")
	id := p.account("maya@example.com").ID
	alter := func(change func(*account)) error {
		return b.alter(ctx, id, by, "Changed", func(_ accountTx, x *account) (string, error) { change(x); return "", nil })
	}
	for name, change := range map[string]func(*account){
		"role": func(x *account) { x.Role = "admin" }, "team": func(x *account) { x.Team = []int{3} },
		"stop": func(x *account) { x.Stopped = true }, "back": func(x *account) { x.Stopped = false },
	} {
		p.tx(func(t accountTx) error {
			x, e := t.byID(id)
			if e != nil {
				return e
			}
			x.Role, x.Team, x.Stopped = "rep", nil, name == "back"
			if e = t.save(x); e != nil {
				return e
			}
			return t.start(session{tokenHash(name), id, p.now, p.now, "10.0.0.2", "Firefox"})
		})
		if e := alter(func(x *account) { x.Name = "Maya C." }); e != nil || len(p.sessionsOf("maya@example.com")) != 1 {
			t.Fatal("another name ends the session: ", name, e)
		}
		if e := alter(change); e != nil || len(p.sessionsOf("maya@example.com")) != 0 {
			t.Fatal("the session goes on: ", name, e)
		}
	}
	// A link from before somebody was stopped does not work when they are back.
	if e := alter(func(x *account) { x.Role, x.Stopped = "rep", false }); e != nil {
		t.Fatal(e)
	}
	key := keyOf(boss.link(boss.post("/app/access", 200, "do", "link", "person", p.id("maya@example.com"))))
	boss.post("/app/access", 200, "do", "stop", "person", p.id("maya@example.com"))
	boss.post("/app/access", 200, "do", "back", "person", p.id("maya@example.com"))
	p.guest("10.0.0.2").get("/app/join?key="+key, 410)
	if e := b.alter(ctx, 9999, by, "x", func(accountTx, *account) (string, error) { return "", nil }); !errors.Is(e, missing) {
		t.Fatal(e)
	}
}

// One administrator who can come in always stays.
func TestAccountLastAdministrator(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	ctx := context.Background()
	b, by := p.a.door, visitor{login: "the server"}
	p.person(boss, "maya@example.com", "2", "admin")
	one, two := p.account("boss@example.com").ID, p.account("maya@example.com").ID
	put := func(id int, change func(*account)) {
		t.Helper()
		p.tx(func(t accountTx) error {
			x, e := t.byID(id)
			if e != nil {
				return e
			}
			change(x)
			return t.save(x)
		})
	}
	demote := func(id int) error {
		return b.alter(ctx, id, by, "Demoted", func(_ accountTx, x *account) (string, error) { x.Role = "rep"; return "", nil })
	}
	past := p.now.Add(-time.Hour)
	good := *p.account("maya@example.com")
	for name, change := range map[string]func(*account){
		"stopped": func(x *account) { x.Stopped = true }, "invited": func(x *account) { x.Secret = "" },
		"locked": func(x *account) { x.Near = mostFailures }, "over": func(x *account) { x.Expires = &past }, "no administrator": func(x *account) { x.Role = "rep" },
	} {
		put(two, change)
		if e := demote(one); e == nil || !strings.Contains(e.Error(), "last administrator") {
			t.Fatal(name, e)
		}
		put(two, func(x *account) { id := x.ID; *x = good; x.ID = id })
	}
	// Somebody who could not come in anyway is no last administrator.
	put(two, func(x *account) { x.Stopped = true })
	put(one, func(x *account) { x.Expires = &past })
	if e := demote(one); e != nil {
		t.Fatal(e)
	}
	put(one, func(x *account) { x.Role, x.Expires = "admin", nil })
	// A stopped administrator can become something else, by anybody.
	if e := demote(two); e != nil {
		t.Fatal(e)
	}
	put(two, func(x *account) { x.Role = "admin" })
	by.account = two
	if e := demote(two); e != nil {
		t.Fatal("changing a stopped sign-in makes nothing weaker: ", e)
	}
	put(two, func(x *account) { x.Role, x.Stopped = "admin", false })
	if e := demote(two); e == nil || !strings.Contains(e.Error(), "Another administrator") {
		t.Fatal(e)
	}
	by.account = one
	if e := demote(two); e != nil {
		t.Fatal(e)
	}
	// What is no change for the role is none for the rule either.
	if e := b.alter(ctx, two, visitor{account: two}, "Named", func(_ accountTx, x *account) (string, error) { x.Name = "M"; return "", nil }); e != nil {
		t.Fatal(e)
	}
}

// Asking a role for a passkey ends the sessions of that role only, and once.
func TestAccountRequire(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	ctx := context.Background()
	b, by := p.a.door, visitor{login: "boss@example.com", account: p.account("boss@example.com").ID}
	p.person(boss, "maya@example.com", "2", "rep")
	p.signed("10.0.0.2", "maya@example.com", testWords)
	if e := b.require(ctx, "viewer", "Viewer", true, by, ""); e != nil {
		t.Fatal(e)
	}
	if len(p.sessionsOf("maya@example.com")) != 1 || len(p.sessionsOf("boss@example.com")) != 1 {
		t.Fatal("another role has to sign in again")
	}
	for range 3 {
		if e := b.require(ctx, "rep", "Rep", true, by, ""); e != nil {
			t.Fatal(e)
		}
	}
	if len(p.sessionsOf("maya@example.com")) != 0 {
		t.Fatal("the session goes on")
	}
	if n := strings.Count(p.said(""), "Rep now always needs a passkey"); n != 1 {
		t.Fatal(n)
	}
	if e := b.require(ctx, "admin", "Administrator", true, by, ""); e == nil {
		t.Fatal("an administrator without a passkey asks for one")
	}
}

func TestAccountInvite(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	boss.post("/app/access?tab=keys", 200, "do", "key", "login", "robot", "role", "rep", "user", "2", "days", "30")
	ctx := context.Background()
	b := p.a.door
	// A program has no password, so there is no link for one.
	if _, e := b.link(ctx, p.account("robot").ID, visitor{}, time.Hour, "x"); !errors.Is(e, missing) {
		t.Fatal(e)
	}
	if _, e := p.a.Invite("robot", "rep", 2); e == nil {
		t.Fatal("a link for a program")
	}
	p.tx(func(t accountTx) error {
		return t.save(&account{Login: "far", Name: "Far", Role: "rep", User: 3, Subject: "s-far"})
	})
	if _, e := b.link(ctx, p.account("far").ID, visitor{}, time.Hour, "x"); !errors.Is(e, missing) {
		t.Fatal(e)
	}
	if _, e := b.link(ctx, 9999, visitor{}, time.Hour, "x"); !errors.Is(e, missing) {
		t.Fatal(e)
	}
	p.person(boss, "maya@example.com", "2", "rep")
	boss.post("/app/access", 200, "do", "stop", "person", p.id("maya@example.com"))
	link, e := p.a.Invite("Maya@example.com", "rep", 0)
	if e != nil || p.account("maya@example.com").Stopped {
		t.Fatal("the server cannot let somebody back in: ", e)
	}
	p.guest("10.0.0.4").get(link[strings.Index(link, "/app/"):], 200)
	for _, x := range []account{{Login: "demo", Role: "rep", User: 1}, {Login: "ann", Role: "rep"}, {Login: "ann", Role: "rep", User: -1}, {Login: "ann", Role: "rep", User: 9999}, {Login: "ann", Role: "boss", User: 1}, {Login: "ann", Role: "rep", User: 1, Team: []int{9999}}} {
		if p.a.checkAccount(&x) == nil {
			t.Fatal(x)
		}
	}
	names := p.a.roleNames()
	if names[0] != "admin" || !slices.IsSortedFunc(names[1:], func(x, y string) int { return strings.Compare(p.a.roleLabel(x), p.a.roleLabel(y)) }) {
		t.Fatal(names)
	}
}

// Whose address counts, and where somebody may go after signing in.
func TestAccountRequests(t *testing.T) {
	p := newPorch(t, nil)
	for from, want := range map[[2]string]string{
		{"203.0.113.7:80", "10.1.1.1"}: "203.0.113.7", {"127.0.0.1:80", "10.1.1.1"}: "10.1.1.1", {"127.0.0.1:80", "8.8.8.8, 10.1.1.1"}: "10.1.1.1",
		{"127.0.0.1:80", ""}: "127.0.0.1", {"[::1]:80", ""}: "::1", {"[::1]:80", "::1"}: "::1", {"[::1]:80", "2001:db8:1:2:3::4"}: "2001:db8:1:2::/64",
		{"127.0.0.1:80", "::ffff:10.1.1.1"}: "10.1.1.1", {"127.0.0.1:80", "nonsense"}: "127.0.0.1",
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = from[0]
		if from[1] != "" {
			r.Header.Set("X-Forwarded-For", from[1])
		}
		if got := caller(r).address; got != want {
			t.Error(from, got, want)
		}
	}
	for next, stays := range map[string]bool{
		"/app/deals?x=1": true, "/app/": true, "": false, "/other": false, "/app/login": false, "/app/login?next=x": false, "/app/join": false, "/app/join?key=x": false,
		"//evil.example/app/": false, "https://evil.example/app/": false, "/app/\\evil": false, "/app/a\tb": false, "/app//evil": false, "/app/../x": false, "/app/%2e%2e/x": false,
	} {
		if got := p.a.inward(next); (got == next) != stays || !stays && got != "/app/" {
			t.Error(next, got)
		}
	}
	for header, value := range map[string]string{"X-Forwarded-Proto": "https", "Origin": "https://crm.example.com"} {
		r := httptest.NewRequest("GET", "/", nil)
		if p.a.overHTTPS(r) {
			t.Fatal("https by itself")
		}
		r.Header.Set(header, value)
		if !p.a.overHTTPS(r) {
			t.Error(header)
		}
	}
	g := p.guest("10.0.0.5")
	for path, kind := range map[string]string{"/accounts.css": "text/css", "/accounts.js": "text/javascript"} {
		x := g.get(path, 200)
		if !strings.HasPrefix(x.h.Get("Content-Type"), kind) || len(x.body) < 500 {
			t.Error(path, x.h, len(x.body))
		}
	}
	store := p.a.door.store
	p.a.door.store = broken{store}
	x := g.get("/app/", 503)
	p.a.door.store = store
	lacks(t, x.body, "secret address")
	if !strings.Contains(x.body, "Try again") {
		t.Fatal(x.body)
	}
}

// A session ends on time, and only work keeps it going.
func TestAccountSessionTimes(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	p.person(boss, "maya@example.com", "2", "rep")
	maya := p.signed("10.0.0.2", "maya@example.com", testWords)
	maya.header["Accept"], maya.header["Sec-Fetch-Mode"] = "application/json", "cors"
	seen := func() time.Time { return p.sessionsOf("maya@example.com")[0].Seen }
	first := seen()
	p.later(seenEvery - time.Second)
	maya.get("/api/opportunities", 200)
	if !seen().Equal(first) {
		t.Fatal("every request writes")
	}
	p.later(time.Second)
	maya.do("POST", "/observe/capture", nil)
	maya.get("/api/revision", 200)
	maya.header["X-By-Itself"] = "1"
	maya.get("/api/opportunities", 200)
	delete(maya.header, "X-By-Itself")
	if !seen().Equal(first) {
		t.Fatal("a page that is open is nobody at work")
	}
	maya.get("/api/opportunities", 200)
	if !seen().Equal(p.clock()) {
		t.Fatal("work does not count")
	}
	p.later(sessionIdle - time.Second)
	maya.get("/api/opportunities", 200)
	p.later(sessionIdle)
	maya.get("/api/opportunities", 401)
	maya = p.signed("10.0.0.2", "maya@example.com", testWords)
	maya.header["Accept"], maya.header["Sec-Fetch-Mode"] = "application/json", "cors"
	hash := ""
	for _, s := range p.sessionsOf("maya@example.com") {
		if s.Started.Equal(p.clock()) {
			hash = s.Hash
		}
	}
	p.later(sessionLife - time.Second)
	p.tx(func(t accountTx) error { return t.touch(hash, p.clock()) })
	maya.get("/api/opportunities", 200)
	p.later(time.Second)
	maya.get("/api/opportunities", 401)
	// A session of a program or of somebody who is gone opens nothing.
	boss = p.signed("10.0.0.1", "boss@example.com", testWords)
	boss.post("/app/access?tab=keys", 200, "do", "key", "login", "robot", "role", "rep", "user", "2", "days", "30")
	for _, login := range []string{"robot", "maya@example.com"} {
		x := p.account(login)
		p.tx(func(t accountTx) error {
			x.Stopped = login != "robot"
			if e := t.save(x); e != nil {
				return e
			}
			return t.start(session{tokenHash("made-" + login), x.ID, p.clock(), p.clock(), "10.0.0.2", "x"})
		})
		for name := range maya.cookies {
			delete(maya.cookies, name)
		}
		for name := range boss.cookies {
			maya.cookies[name] = "made-" + login
		}
		maya.get("/api/opportunities", 401)
	}
}

// The pages for signing in answer every odd request in a way that helps.
func TestAccountPages(t *testing.T) {
	p := newPorch(t, nil)
	g := p.guest("10.0.0.1")
	holds(t, g.get("/app/login?next=/app/deals", 200).body, "Open demo")
	boss := p.boss()
	if x := boss.get("/app/login?next=/app/deals", 303); x.to != "/app/deals" {
		t.Fatal(x.to)
	}
	for _, path := range []string{"/app/login", "/app/join"} {
		if x := g.want(g.do("PUT", path, nil), path, 405); x.h.Get("Allow") != "GET, POST" {
			t.Error(path, x.h)
		}
	}
	for _, path := range []string{"/app/access", "/app/my_access"} {
		boss.want(boss.do("DELETE", path, nil), path, 405)
	}
	for _, path := range []string{"/app/login", "/app/join", "/app/access", "/app/my_access"} {
		boss.header["Content-Type"] = "text/plain"
		boss.post(path, 400, "x", "y")
		delete(boss.header, "Content-Type")
		boss.post(path, 400, "x", strings.Repeat("y", 64*1024))
	}
	boss.get("/app/access", 200)
	if x := g.get("/app/login?out", 200); !strings.Contains(x.body, "You are signed out") || !strings.HasPrefix(x.h.Get("Content-Type"), "text/html") {
		t.Fatal(x.h, x.body)
	}
	holds(t, g.get("/app/login?step", 200).body, html.EscapeString(stepOver))
	if x := g.get("/app/login?with=key", 200); strings.Contains(x.body, "workspace key") {
		t.Fatal("a key that does not exist")
	}
	x := g.post("/app/login", 200, "do", "forgot", "login", "boss@example.com")
	lacks(t, x.body, "on its way")
	holds(t, x.body, "administrator")
	if x = g.post("/app/login", 200, "do", "ask"); !strings.HasPrefix(x.h.Get("Content-Type"), "application/json") {
		t.Fatal(x.h)
	}
	g.header["Sec-Fetch-Mode"], g.header["Accept"] = "cors", "application/json"
	if x = g.get("/api/opportunities", 401); x.h.Get("X-Sign-In") != "/app/login" || x.h.Get("WWW-Authenticate") != "" || !strings.Contains(x.body, "Sign in required") {
		t.Fatal(x.h, x.body)
	}
	// Where a page was asked for, the page to sign in comes, with the way back.
	for _, x := range []struct{ method, mode, accept, path, to string }{
		{"GET", "navigate", "", "/app/deals?x=1", "/app/login?next=%2Fapp%2Fdeals%3Fx%3D1"}, {"GET", "", "text/html", "/app/deals", "/app/login?next=%2Fapp%2Fdeals"},
		{"GET", "", "*/*", "/app/deals", ""}, {"GET", "cors", "text/html", "/app/deals", ""}, {"POST", "navigate", "", "/app/deals", "/app/login"}, {"GET", "navigate", "", "/app/", "/app/login"},
	} {
		g := p.guest("10.0.0.1")
		g.header["Sec-Fetch-Mode"], g.header["Accept"] = x.mode, x.accept
		for name := range boss.cookies {
			g.cookies[name] = "a session that ended"
		}
		code := 303
		if x.to == "" {
			code = 401
		}
		if got := g.want(g.do(x.method, x.path, nil), x.path, code); got.to != x.to || len(g.cookies) != 0 {
			t.Errorf("%v: went to %q with %d cookies", x, got.to, len(g.cookies))
		}
	}
	// Signing in as somebody else on one browser ends the first session.
	p.person(boss, "maya@example.com", "2", "rep")
	boss.post("/app/login", 303, "login", "maya@example.com", "password", testWords)
	if n := len(p.sessionsOf("boss@example.com")); n != 0 {
		t.Fatal(n)
	}
	boss.get("/app/access", 403)
	boss.get("/app/my_access", 200)
	// Signing out that did not work says so.
	store := p.a.door.store
	p.a.door.store = &crossed{store, 1, func(accountTx) error { return errors.New("the secret address of the database") }}
	x = boss.post("/app/login", 503, "do", "leave")
	p.a.door.store = store
	holds(t, x.body, "still signed in")
	lacks(t, x.body, "secret address")
	boss.get("/app/my_access", 200)
	if x = boss.post("/app/login", 303, "do", "leave"); x.to != "/app/login?out" {
		t.Fatal(x.to)
	}
	boss.get("/app/my_access", 303)
	// At an address with numbers there are no passkeys, and the page says why.
	maya := p.signed("10.0.0.2", "maya@example.com", testWords)
	maya.header["Host"] = "127.0.0.1"
	for name, value := range maya.cookies {
		maya.cookies[name] = value
	}
	holds(t, maya.post("/app/my_access", 422, "do", "ready", "old", testWords).body, "wrong")
}

// Emails with a link go to people who can use one, and say what for.
func TestAccountLetters(t *testing.T) {
	folder := t.TempDir()
	p := newPorch(t, func(o *Options) { o.Mailer = &Mailer{From: "crm@example.com", Folder: folder} })
	letters := func() (out []string) {
		p.a.door.mailed.Wait()
		files, _ := filepath.Glob(filepath.Join(folder, "*.eml"))
		for _, f := range files {
			m, e := mail.ReadMessage(must(os.Open(f)))
			if e != nil {
				t.Fatal(e)
			}
			b, e := io.ReadAll(quotedprintable.NewReader(m.Body))
			if e != nil {
				t.Fatal(e)
			}
			out = append(out, m.Header.Get("From")+"\n"+m.Header.Get("To")+"\n"+m.Header.Get("Subject")+"\n"+string(b))
			os.Remove(f)
		}
		return out
	}
	boss := p.boss()
	// Without an address of its own the application sends no links.
	boss.post("/app/access", 200, "do", "invite", "user", "2", "login", "maya@example.com", "role", "rep", "mail", "yes")
	p.guest("10.0.0.2").post("/app/login", 200, "do", "forgot", "login", "boss@example.com")
	if all := letters(); len(all) != 0 {
		t.Fatal(all)
	}
	p.a.opt.Address = "http://localhost"
	x := boss.post("/app/access", 200, "do", "invite", "user", "3", "login", "sam@example.com", "role", "rep", "mail", "yes")
	all := letters()
	if len(all) != 1 {
		t.Fatal(len(all))
	}
	holds(t, all[0], p.a.door.name, "<crm@example.com>", "sam@example.com", "Your sign-in for", "You can now sign in", "three days", "Nothing changes until the link is used.")
	p.guest("10.0.0.3").post("/app/join", 200, "key", keyOf(boss.link(x)), "password", testWords)
	boss.post("/app/access", 200, "do", "link", "person", p.id("sam@example.com"))
	if all = letters(); len(all) != 0 {
		t.Fatal("an email nobody asked for")
	}
	boss.post("/app/access", 200, "do", "link", "person", p.id("sam@example.com"), "mail", "yes")
	if all = letters(); len(all) != 1 {
		t.Fatal(len(all))
	}
	holds(t, all[0], "A new password for", "one day")
	lacks(t, all[0], "You can now sign in")
	// Who is stopped, invited, a program, at a provider or without an address
	// gets no email. The page says the same to all.
	boss.post("/app/access", 200, "do", "invite", "user", "4", "login", "short", "role", "rep")
	p.tx(func(t accountTx) error {
		y, e := t.byLogin("short")
		if e != nil {
			return e
		}
		y.Secret = "x"
		if e = t.save(y); e != nil {
			return e
		}
		y, e = t.byLogin("sam@example.com")
		if e != nil {
			return e
		}
		y.Stopped = true
		if e = t.save(y); e != nil {
			return e
		}
		if e = t.save(&account{Login: "robot@example.com", Program: true, Role: "rep", User: 1, Secret: "y"}); e != nil {
			return e
		}
		return t.save(&account{Login: "far@example.com", Role: "rep", User: 5, Subject: "far", Secret: "z"})
	})
	boss.get("/app/access", 200)
	want := ""
	for i, login := range []string{"boss@example.com", "short", "sam@example.com", "maya@example.com", "robot@example.com", "far@example.com"} {
		g := p.guest(fmt.Sprintf("10.0.1.%d", i))
		x := g.post("/app/login", 200, "do", "forgot", "login", login)
		if want = cmpOr(want, said(x.body)); said(x.body) != want {
			t.Fatal(login, said(x.body))
		}
		n := 0
		if i == 0 {
			n = 1
		}
		if all = letters(); len(all) != n {
			t.Fatal(login, all)
		}
	}
	// One address may ask ten times an hour.
	g := p.guest("10.0.2.1")
	for i := range 10 {
		g.post("/app/login", 200, "do", "forgot", "login", fmt.Sprintf("n%d@example.com", i))
	}
	g.post("/app/login", 429, "do", "forgot", "login", "n10@example.com")
}
func must[T any](x T, e error) T {
	if e != nil {
		panic(e)
	}
	return x
}

// The last passkey of somebody, and what follows from removing it.
func TestAccountLastPasskey(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	p.person(boss, "maya@example.com", "2", "rep")
	maya := p.signed("10.0.0.2", "maya@example.com", testWords)
	d, other := newGadget(t), newGadget(t)
	maya.keep(d, "One", testWords)
	maya.post(mine, 303, "do", "single", "old", testWords)
	if !p.account("maya@example.com").Single {
		t.Fatal("the choice is not kept")
	}
	maya.post(mine, 303, "do", "remove", "passkey", d.id, "old", testWords)
	if x := p.account("maya@example.com"); x.Single || len(x.Passkeys) != 0 {
		t.Fatal("a new passkey would not be asked for: ", x.Single, len(x.Passkeys))
	}
	maya.keep(d, "One", testWords)
	maya.keep(other, "Two", testWords)
	if e := p.a.door.require(context.Background(), "rep", "Rep", true, visitor{}, p.sessionsOf("maya@example.com")[0].Hash); e != nil {
		t.Fatal(e)
	}
	boss.get("/app/access", 200)
	maya.post(mine, 303, "do", "remove", "passkey", d.id, "old", testWords)
	maya.says(maya.post(mine, 200, "do", "remove", "passkey", other.id, "old", testWords), "Your role needs a passkey")
	// A refused passkey after the password asks again. Alone it does not.
	g := p.half("10.0.0.3", "maya@example.com", testWords)
	g.says(g.post(onlyKey, 422, append(d.use(g.step("One more step")), "do", "step")...), "")
	g.step("One more step")
	x := g.post(onlyKey, 422, append(d.use(g.asks(onlyKey, "do", "ask")), "do", "passkey")...)
	lacks(t, x.body, "One more step")
}

// Both stores do the same, and every single step is still there for the next
// program that opens them.
func TestAccountStore(t *testing.T) {
	p := newPorch(t, nil)
	now := p.now
	do := func(work func(accountTx) error) {
		t.Helper()
		if e := p.a.door.store.change(context.Background(), work); e != nil {
			t.Fatal(e)
		}
		if f, ok := p.a.door.store.(*accountFile); ok {
			p.a.door.store = &accountFile{path: f.path}
		}
	}
	one, two := &account{Login: "one", Role: "rep", User: 2, Secret: "x"}, &account{Login: "two", Role: "rep", User: 3, Secret: "y"}
	do(func(t accountTx) error { return t.save(one) })
	do(func(t accountTx) error { return t.save(two) })
	if one.ID == 0 || one.ID == two.ID {
		t.Fatal(one.ID, two.ID)
	}
	hashes := func(id int) (out []string) {
		do(func(t accountTx) error {
			all, e := t.sessions(id)
			for _, s := range all {
				out = append(out, s.Hash)
			}
			return e
		})
		return out
	}
	same := func(what string, got, want any) {
		t.Helper()
		if a, b := fmt.Sprint(got), fmt.Sprint(want); a != b {
			t.Fatalf("%s: %s, wanted %s", what, a, b)
		}
	}
	for i, h := range []string{"a", "b", "c"} {
		do(func(t accountTx) error {
			return t.start(session{h, one.ID, now, now.Add(time.Duration(i) * time.Minute), "10.0.0.1", "x"})
		})
	}
	do(func(t accountTx) error { return t.start(session{"d", two.ID, now, now, "10.0.0.1", "x"}) })
	same("newest first", hashes(one.ID), []string{"c", "b", "a"})
	do(func(t accountTx) error { return t.touch("a", now.Add(time.Hour)) })
	same("touched", hashes(one.ID), []string{"a", "c", "b"})
	do(func(t accountTx) error { return t.end(one.ID, "c", "") })
	same("only one", hashes(one.ID), []string{"a", "b"})
	do(func(t accountTx) error { return t.end(one.ID, "d", "") })
	same("not of another", hashes(two.ID), []string{"d"})
	do(func(t accountTx) error { return t.end(one.ID, "", "a") })
	same("all but one", hashes(one.ID), []string{"a"})
	for i := range mostSessions + 3 {
		do(func(t accountTx) error {
			return t.start(session{fmt.Sprintf("s%02d", i), one.ID, now, now.Add(time.Duration(i+2) * time.Hour), "10.0.0.1", "x"})
		})
	}
	if got := hashes(one.ID); len(got) != mostSessions || got[0] != fmt.Sprintf("s%02d", mostSessions+2) || slices.Contains(got, "a") {
		t.Fatal("the oldest sessions stay: ", got)
	}
	// Even a clock that went back does not end the session that starts.
	do(func(t accountTx) error {
		return t.start(session{"early", one.ID, now, now.Add(-time.Hour), "10.0.0.1", "x"})
	})
	if !slices.Contains(hashes(one.ID), "early") {
		t.Fatal("a new session ended at once")
	}

	linked := func(hash string, at time.Time) (id int) {
		do(func(t accountTx) error {
			x, e := t.linked(hash, at)
			if x != nil {
				id = x.ID
			}
			return e
		})
		return id
	}
	do(func(t accountTx) error { return t.link(invitation{"l1", one.ID, now.Add(time.Hour)}) })
	do(func(t accountTx) error { return t.link(invitation{"l2", two.ID, now.Add(time.Hour)}) })
	same("link", linked("l1", now), one.ID)
	same("late link", linked("l1", now.Add(time.Hour)), 0)
	do(func(t accountTx) error { return t.unlink(one.ID) })
	same("used link", linked("l1", now), 0)
	same("link of another", linked("l2", now), two.ID)

	tries := func(login, address string) (n int) {
		do(func(t accountTx) error {
			all, e := t.tries(login, address, now.Add(-time.Hour))
			n = len(all)
			return e
		})
		return n
	}
	for _, x := range []try{{"k1", "a1", false, now}, {"k1", "a2", false, now}, {"k2", "a1", false, now}, {"k3", "a3", false, now}, {"k1", "a1", false, now.Add(-2 * time.Hour)}} {
		do(func(t accountTx) error { return t.try(x) })
	}
	same("tries", []int{tries("k1", "a1"), tries("k1", "none"), tries("none", "a1"), tries("none", "none")}, []int{3, 2, 2, 0})
	do(func(t accountTx) error { return t.forget("k1", "a2") })
	same("one address", tries("k1", "none"), 1)
	do(func(t accountTx) error { return t.forget("k1", "") })
	same("all of a login", []int{tries("k1", "none"), tries("k2", "none")}, []int{0, 1})

	waits := func(hash string, at time.Time) (found bool) {
		do(func(t accountTx) error { x, e := t.pending(hash, at); found = x != nil; return e })
		return found
	}
	for i, h := range []string{"p1", "p2", "p3"} {
		id := one.ID
		if i == 2 {
			id = two.ID
		}
		do(func(t accountTx) error {
			return t.pend(pending{Hash: h, Kind: "second", Account: id, Address: "10.0.0.1", Expires: now.Add(time.Duration(i+1) * time.Hour)})
		})
	}
	do(func(t accountTx) error { return t.settle("p1") })
	same("settled", []bool{waits("p1", now), waits("p2", now), waits("p2", now.Add(2*time.Hour))}, []bool{false, true, false})
	do(func(t accountTx) error { return t.end(one.ID, "s05", "") })
	same("ending one session", waits("p2", now), true)
	do(func(t accountTx) error { return t.end(one.ID, "", "") })
	same("ending all", []bool{waits("p2", now), waits("p3", now)}, []bool{false, true})

	notes := func(id, before, limit int) (out string) {
		do(func(t accountTx) error {
			all, e := t.notes(id, before, limit)
			for _, n := range all {
				out += n.What
			}
			return e
		})
		return out
	}
	for i, s := range []string{"A", "B", "C", "D"} {
		do(func(t accountTx) error {
			return t.note(accountNote{At: now, Account: []int{one.ID, two.ID}[i%2], What: s})
		})
	}
	var third accountNote
	do(func(t accountTx) error { all, e := t.notes(0, 0, 2); third = all[1]; return e })
	same("log", []string{notes(0, 0, 9), notes(one.ID, 0, 9), notes(0, third.ID, 9), notes(0, 0, 1), notes(two.ID, third.ID, 9)}, []string{"DCBA", "CA", "BA", "D", "B"})

	do(func(t accountTx) error { return t.setSecond([]string{"rep"}) })
	do(func(t accountTx) error {
		roles, e := t.second()
		same("roles", roles, []string{"rep"})
		return e
	})
	do(func(t accountTx) error { return t.close() })
	do(func(t accountTx) error {
		_, closed, e := t.version()
		same("closed", closed, true)
		return e
	})

	// Time takes away what nobody needs, not a moment early.
	do(func(t accountTx) error { return t.start(session{"idle", one.ID, now, now, "10.0.0.1", "x"}) })
	do(func(t accountTx) error { return t.end(two.ID, "", "") })
	do(func(t accountTx) error {
		return t.pend(pending{Hash: "p4", Kind: "enter", Address: "10.0.0.1", Expires: now.Add(time.Hour)})
	})
	kept := func() []int {
		var pend int
		do(func(t accountTx) (e error) { pend, e = t.pendings("10.0.0.1"); return e })
		return []int{len(hashes(one.ID)), pend, tries("k3", "none"), len(notes(0, 0, 9))}
	}
	prune := func(d time.Duration) { do(func(t accountTx) error { return t.prune(now.Add(d)) }) }
	prune(time.Hour - time.Second)
	same("before", kept(), []int{1, 1, 1, 4})
	prune(time.Hour + time.Second)
	same("after an hour", kept(), []int{1, 0, 1, 4})
	prune(sessionIdle - time.Second)
	same("before idle", kept(), []int{1, 0, 1, 4})
	prune(sessionIdle + time.Second)
	same("after idle", kept(), []int{0, 0, 1, 4})
	prune(24*time.Hour + time.Second)
	same("after a day", kept(), []int{0, 0, 0, 4})
	same("a link", linked("l2", now), two.ID)
	prune(time.Hour + sessionLife + time.Second)
	same("an old link", linked("l2", now), 0)
	// PostgreSQL itself refuses to forget anything sooner.
	for _, d := range []time.Duration{time.Hour, -time.Hour} {
		do(func(t accountTx) error { return t.note(accountNote{At: now.Add(d - keepNotes), What: "E"}) })
	}
	same("the log", notes(0, 0, 9), "EEDCBA")
	prune(0)
	same("an old log", notes(0, 0, 9), "EDCBA")

	do(func(t accountTx) error { return t.link(invitation{"l3", two.ID, now.Add(time.Hour)}) })
	do(func(t accountTx) error { return t.start(session{"z", two.ID, now, now, "10.0.0.1", "x"}) })
	do(func(t accountTx) error { return t.drop(two.ID) })
	do(func(t accountTx) error {
		all, e := t.accounts()
		if len(all) != 1 || all[0].Login != "one" {
			same("dropped", len(all), 1)
		}
		return e
	})
	same("what belongs to somebody who is gone", []int{linked("l3", now), len(hashes(two.ID))}, []int{0, 0})
}

// A file that somebody else wrote is read again, and a damaged one is never
// taken for an empty one.
func TestAccountFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.json")
	ctx := context.Background()
	here, there := &accountFile{path: path}, &accountFile{path: path}
	add := func(f *accountFile, login string) {
		t.Helper()
		if e := f.change(ctx, func(t accountTx) error { return t.save(&account{Login: login}) }); e != nil {
			t.Fatal(e)
		}
	}
	add(here, "one")
	add(there, "two")
	add(here, "three")
	if len(here.data.Accounts) != 3 {
		t.Fatal("one program writes over the other")
	}
	// A change that goes wrong leaves nothing behind.
	if e := here.change(ctx, func(t accountTx) error {
		t.pend(pending{Hash: "x"})
		t.save(&account{Login: "four"})
		one := here.data.Accounts[0].Body
		one.ID, one.Stopped = here.data.Accounts[0].ID, true
		t.save(&one)
		return forbidden
	}); e == nil || len(here.data.Accounts) != 3 || len(here.data.Pending) != 0 || here.data.Accounts[0].Body.Stopped {
		t.Fatal(e, len(here.data.Accounts))
	}
	was, _ := os.Stat(path)
	if e := here.change(ctx, func(t accountTx) error { _, e := t.accounts(); return e }); e != nil {
		t.Fatal(e)
	}
	if now, _ := os.Stat(path); !os.SameFile(was, now) {
		t.Fatal("reading writes")
	}
	for _, bad := range []string{"", "{", "{}", `{"version":0,"accounts":[]}`} {
		os.WriteFile(path, []byte(bad), 0600)
		for _, f := range []*accountFile{here, {path: path}} {
			if _, _, _, e := f.status(ctx, ""); e == nil {
				t.Fatalf("%q counts as a file", bad)
			}
		}
	}
	os.Remove(path)
	if _, _, _, e := here.status(ctx, ""); e == nil {
		t.Fatal("a file that disappears opens the workspace")
	}
	memory := &accountFile{}
	add(memory, "one")
	if v, _, _, e := memory.status(ctx, ""); e != nil || v < 2 || memory.exists() {
		t.Fatal(v, e)
	}
	if _, _, s, _ := memory.status(ctx, ""); s != nil {
		t.Fatal("a session without a name")
	}
}

// What the People page refuses, and what it says after each step.
func TestAccountPeople(t *testing.T) {
	const page = "/app/access"
	p := newPorch(t, nil)
	boss := p.boss()
	bossID := p.id("boss@example.com")
	says := func(text string, form ...string) heard {
		t.Helper()
		x := boss.post(page, 200, form...)
		boss.says(x, text)
		return x
	}
	x := says("is invited as", "do", "invite", "user", "2", "login", "maya@example.com", "role", "rep", "team", "3", "team", "3", "team", "0", "team", "-1", "team", "x", "team", "4")
	if got := p.account("maya@example.com").Team; !slices.Equal(got, []int{3, 4}) {
		t.Fatal(got)
	}
	holds(t, x.body, "http://localhost/app/join?key=")
	boss.header["X-Forwarded-Proto"] = "https"
	secure := p.guest("10.0.0.1")
	secure.header["X-Forwarded-Proto"] = "https"
	secure.post("/app/login", 303, "login", "boss@example.com", "password", testWords)
	id := p.id("maya@example.com")
	holds(t, secure.post(page, 200, "do", "link", "person", id).body, "https://localhost/app/join?key=")
	delete(boss.header, "X-Forwarded-Proto")

	// A person who is not there yet is only made when the rest is right.
	reader := p.guest("10.0.0.1")
	reader.cookies = boss.cookies
	reader.header["Accept"] = "application/json"
	people := func() int {
		var all []map[string]any
		if e := json.Unmarshal([]byte(reader.get("/api/users", 200).body), &all); e != nil {
			t.Fatal(e)
		}
		return len(all)
	}
	n := people()
	says("Choose a role", "do", "invite", "name", "Rosa Lind", "login", "rosa", "role", "queen")
	says("already in use", "do", "invite", "name", "Rosa Lind", "login", "maya@example.com", "role", "rep")
	says("Choose a person", "do", "invite", "name", "  ", "login", "rosa", "role", "rep")
	if people() != n {
		t.Fatal("a person without a sign-in stays behind")
	}
	says("Rosa Lind is invited", "do", "invite", "name", " Rosa   Lind ", "login", "rosa", "role", "rep")
	if people() != n+1 {
		t.Fatal(people())
	}

	// A link for somebody new works longer than one for a new password.
	says("There is a new link for", "do", "link", "person", id)
	until := func() time.Duration {
		var at time.Time
		p.tx(func(t accountTx) error { all, e := t.links(); at = all[parseID(id)]; return e })
		return at.Sub(p.now)
	}
	if until() != invitationFor {
		t.Fatal(until())
	}
	p.guest("10.0.0.2").post("/app/join", 200, "key", keyOf(boss.link(says("There is a new link for", "do", "link", "person", id))), "password", testWords)
	says("There is a new link for", "do", "link", "person", id)
	if until() != resetFor {
		t.Fatal(until())
	}
	says("under your sign-in", "do", "link", "person", bossID)
	says("under your sign-in", "do", "unkey", "person", bossID)
	for _, do := range []string{"link", "stop", "back", "out", "unkey", "withdraw", "end"} {
		says("does not exist", "do", do, "person", "9999")
	}
	says("Choose what to do", "do", "dance", "person", id)

	// Roles and passkeys.
	says("Choose a role", "do", "role", "person", id, "role", "queen")
	says("Choose a role", "do", "require", "role", "queen", "on", "yes")
	says("now has the role", "do", "role", "person", id, "role", "rep", "team", "3")
	holds(t, p.said("maya@example.com"), "sees the records of 1 others")
	lacks(t, p.said("maya@example.com"), ", was ")
	says("now has the role", "do", "role", "person", id, "role", "executive", "team", "3")
	holds(t, p.said("maya@example.com"), ", was Seller")
	if got := p.account("maya@example.com").Team; len(got) != 0 {
		t.Fatal("a role that sees everything has a team: ", got)
	}
	says("now has the role", "do", "role", "person", id, "role", "rep", "team", "3")
	says("The password is enough to sign in again", "do", "unkey", "person", id)
	says("now always needs a passkey", "do", "require", "role", "rep", "on", "yes")
	says("They add a new one", "do", "unkey", "person", id)
	boss.header["Host"] = "127.0.0.1"
	says("do not work at this address", "do", "require", "role", "executive", "on", "yes")
	says("only a password again", "do", "require", "role", "rep")
	delete(boss.header, "Host")

	// Keys of programs.
	for _, days := range []string{"0", "-1", "367", "x", ""} {
		says("at most a year", "do", "key", "login", "shop", "role", "rep", "user", "2", "days", days)
	}
	for _, login := range []string{"shop@example.com", "sh op", ""} {
		says("a short name", "do", "key", "login", login, "role", "rep", "user", "2", "days", "30")
	}
	says("cannot be an administrator", "do", "key", "login", "shop", "role", "admin", "user", "2", "days", "30")
	says("is ready", "do", "key", "login", "day", "role", "rep", "user", "2", "days", "1")
	says("is ready", "do", "key", "login", "shop", "role", "rep", "user", "2", "days", "366")
	key := p.id("shop")
	says("does not exist", "do", "role", "person", key, "role", "rep")
	says("does not exist", "do", "back", "person", key)
	says("does not exist", "do", "end", "person", id)
	says("The key shop no longer works", "do", "end", "person", key)
	if p.account("shop") != nil || p.account("day") == nil || p.account("maya@example.com") == nil {
		t.Fatal("ended the wrong one")
	}
	x = boss.get(page, 200)
	if x.h.Get("Referrer-Policy") != "same-origin" {
		t.Fatal(x.h)
	}
}

// Only an administrator comes to the People page, however they signed in.
func TestAccountPeopleClosed(t *testing.T) {
	p := newPorch(t, func(o *Options) {
		for _, role := range []string{"admin", "rep", "manager"} {
			o.Identities = append(o.Identities, Identity{Login: "i-" + role, Role: role, User: 1, Secret: role})
		}
	})
	for _, id := range p.o.Identities {
		g := p.guest("10.0.0.1")
		g.header["Authorization"] = "Bearer " + id.Secret
		code := 403
		if id.Role == "admin" {
			code = 200
		}
		g.get("/app/access", code)
		g.post("/app/access", code, "do", "invite", "user", "2", "login", "x-"+id.Role, "role", "admin")
		// A browser asks for the key by itself, unless somebody was signed in.
		h := p.guest("10.0.0.1")
		h.header["Sec-Fetch-Mode"] = "cors"
		if x := h.get("/api/opportunities", 401); x.h.Get("WWW-Authenticate") == "" {
			t.Fatal(x.h)
		}
		h.cookies["bk_"+tokenHash(p.a.door.name)[:10]] = "a session that ended"
		if x := h.get("/api/opportunities", 401); x.h.Get("WWW-Authenticate") != "" {
			t.Fatal(x.h)
		}
		if made := p.account("x-"+id.Role) != nil; made != (code == 200) {
			t.Fatal(id.Role, made)
		}
	}
}

// Which wrong passwords count, for whom, and for how long.
func TestAccountTries(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	p.person(boss, "maya@example.com", "2", "rep")
	try := func(address, login, password string, code int) {
		t.Helper()
		p.guest(address).post("/app/login", code, "login", login, "password", password)
	}
	// Mistakes at a known place do not count as those of strangers.
	for i := range 3 {
		at := fmt.Sprintf("10.0.3.%d", i)
		try(at, "maya@example.com", testWords, 303)
		for range freeTries - 1 {
			try(at, "maya@example.com", "wrong", 422)
		}
	}
	try("50.0.0.1", "maya@example.com", testWords, 303)
	p.later(24*time.Hour + time.Second)
	for i := range strangeTries {
		try(fmt.Sprintf("50.0.1.%d", i), "maya@example.com", "wrong", 422)
	}
	try("50.0.2.1", "maya@example.com", testWords, 429)
	p.later(tryWindow)
	try("50.0.2.1", "maya@example.com", testWords, 303)
	// The log says when a password no longer works, once.
	p.tx(func(t accountTx) error {
		x, e := t.byLogin("maya@example.com")
		if e != nil {
			return e
		}
		x.Failed = mostFailures - 2
		return t.save(x)
	})
	for i := range 4 {
		try(fmt.Sprintf("60.0.0.%d", i), "maya@example.com", "wrong", 422)
	}
	if n := strings.Count(p.said("maya@example.com"), "Password locked after many wrong attempts"); n != 1 || p.account("maya@example.com").Failed != mostFailures {
		t.Fatal(n, p.account("maya@example.com").Failed)
	}
	// A key remembers when it was used, without writing each time.
	m := keyShown.FindStringSubmatch(p.signed("10.0.0.1", "boss@example.com", testWords).post("/app/access?tab=keys", 200, "do", "key", "login", "robot", "role", "rep", "user", "2", "days", "30").body)
	g := p.guest("10.0.0.5")
	g.header = map[string]string{"Authorization": "Bearer " + m[1], "Accept": "application/json", "Sec-Fetch-Mode": "cors"}
	g.get("/api/opportunities", 200)
	first := p.clock()
	p.later(seenEvery - time.Second)
	g.get("/api/opportunities", 200)
	if x := p.account("robot"); x.Seen == nil || !x.Seen.Equal(first) {
		t.Fatal(x.Seen, first)
	}
	p.later(time.Second)
	g.get("/api/opportunities", 200)
	if x := p.account("robot"); !x.Seen.Equal(p.clock()) {
		t.Fatal(x.Seen)
	}
}
