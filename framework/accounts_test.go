package binnenkern

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/argon2"
)

// These passwords only exist in tests.
const testWords, otherWords = "seven quiet harbour lamps", "a ladder under brown rain"

type porch struct {
	t    *testing.T
	a    *Engine
	o    Options
	mu   sync.Mutex
	now  time.Time
	file string
}

func withAccounts(t *testing.T, change func(app map[string]any)) string {
	t.Helper()
	dir := t.TempDir()
	if e := os.CopyFS(dir, os.DirFS("../apps/fieldwork")); e != nil {
		t.Fatal(e)
	}
	os.RemoveAll(filepath.Join(dir, ".data"))
	path := filepath.Join(dir, "app.json")
	b, _ := os.ReadFile(path)
	var app map[string]any
	json.Unmarshal(b, &app)
	app["Accounts"] = map[string]any{"Style": "workspace.css", "Roles": map[string]any{"rep": map[string]any{"Label": "Seller", "Note": "Looks after customers."}}}
	if change != nil {
		change(app)
	}
	b, _ = json.Marshal(app)
	if e := os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
	return dir
}

// Set BK_ACCOUNTS_TEST_DATABASE to repeat these tests on PostgreSQL.
func newPorch(t *testing.T, more func(*Options)) *porch {
	t.Helper()
	p := &porch{t: t, now: time.Now().UTC().Truncate(time.Second)}
	p.o = Options{Dir: withAccounts(t, nil), DatabaseURL: os.Getenv("BK_ACCOUNTS_TEST_DATABASE"), HoldSchedules: true, Now: p.clock}
	if p.o.DatabaseURL == "" {
		p.file = filepath.Join(t.TempDir(), "state.json")
		p.o.File = p.file
	}
	if more != nil {
		more(&p.o)
	}
	p.start(true)
	t.Cleanup(func() { p.a.Close() })
	return p
}
func (p *porch) clock() time.Time { p.mu.Lock(); defer p.mu.Unlock(); return p.now }
func (p *porch) later(d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.now = p.now.Add(d)
}
func (p *porch) start(first bool) {
	p.t.Helper()
	if first && p.o.DatabaseURL != "" {
		o := p.o
		o.InitDatabase = true
		a, e := Open(o)
		if e != nil {
			p.t.Fatal(e)
		}
		a.Close()
	}
	a, e := Open(p.o)
	if e != nil {
		p.t.Fatal(e)
	}
	p.a = a
}

// guest is a browser at an address.
type guest struct {
	p       *porch
	address string
	cookies map[string]string
	header  map[string]string
}
type heard struct {
	code int
	body string
	to   string
	h    http.Header
}

func (p *porch) guest(address string) *guest {
	return &guest{p: p, address: address, cookies: map[string]string{}, header: map[string]string{}}
}
func (g *guest) do(method, path string, form url.Values) heard {
	g.p.t.Helper()
	r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(form.Encode()))
	r.RemoteAddr = "127.0.0.1:5000"
	r.Header.Set("X-Forwarded-For", g.address)
	r.Header.Set("Accept", "text/html")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	r.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/140.0 Safari/537.36")
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range g.header {
		if k == "Host" {
			r.Host = v
		} else if v == "" {
			r.Header.Del(k)
		} else {
			r.Header.Set(k, v)
		}
	}
	for k, v := range g.cookies {
		r.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	w := httptest.NewRecorder()
	g.p.a.Handler().ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.MaxAge < 0 {
			delete(g.cookies, c.Name)
		} else {
			g.cookies[c.Name] = c.Value
		}
	}
	return heard{w.Code, w.Body.String(), w.Header().Get("Location"), w.Header()}
}
func twos(list []string) url.Values {
	f := url.Values{}
	for i := 0; i < len(list); i += 2 {
		f.Add(list[i], list[i+1])
	}
	return f
}
func (g *guest) get(path string, code int) heard {
	g.p.t.Helper()
	return g.want(g.do("GET", path, nil), "GET "+path, code)
}
func (g *guest) post(path string, code int, form ...string) heard {
	g.p.t.Helper()
	return g.want(g.do("POST", path, twos(form)), "POST "+path, code)
}
func (g *guest) want(x heard, what string, code int) heard {
	g.p.t.Helper()
	if x.code != code {
		g.p.t.Fatalf("%s: %d to %q, wanted %d: %.600s", what, x.code, x.to, code, said(x.body))
	}
	return x
}

var saying = regexp.MustCompile(`(?s)<p class="ac-say"[^>]*>(.*?)</p>`)

func said(body string) string {
	if m := saying.FindStringSubmatch(body); m != nil {
		return html.UnescapeString(m[1])
	}
	return body
}
func (g *guest) says(x heard, text string) {
	g.p.t.Helper()
	if !strings.Contains(said(x.body), text) {
		g.p.t.Fatalf("wanted %q: %.600s", text, said(x.body))
	}
}

var joinLink = regexp.MustCompile(`value="[^"]*(/app/join\?key=[A-Za-z0-9_-]+)"`)
var keyShown = regexp.MustCompile(`value="(bkk_[A-Za-z0-9_-]+)"`)

func (g *guest) link(x heard) string {
	g.p.t.Helper()
	m := joinLink.FindStringSubmatch(x.body)
	if m == nil {
		g.p.t.Fatalf("no link: %.600s", said(x.body))
	}
	return m[1]
}
func keyOf(link string) string { return link[strings.Index(link, "=")+1:] }
func (p *porch) id(login string) string {
	p.t.Helper()
	x := p.a.door.find(func(x *account) bool { return x.Login == login })
	if x == nil {
		p.t.Fatal("no account for ", login)
	}
	return fmt.Sprint(x.ID)
}

// signed signs in and gives back the browser.
func (p *porch) signed(address, login, password string) *guest {
	p.t.Helper()
	g := p.guest(address)
	g.post("/app/login", 303, "login", login, "password", password)
	return g
}

// boss closes the workspace with a first administrator.
func (p *porch) boss() *guest {
	p.t.Helper()
	g := p.guest("10.0.0.1")
	x := g.post("/app/access", 200, "do", "invite", "user", "1", "login", "Boss@Example.com", "role", "admin")
	g.post("/app/join", 200, "key", keyOf(g.link(x)), "password", testWords)
	return p.signed("10.0.0.1", "boss@example.com", testWords)
}

// person invites somebody, who chooses a password.
func (p *porch) person(boss *guest, login, user, role string) {
	p.t.Helper()
	x := boss.post("/app/access", 200, "do", "invite", "user", user, "login", login, "role", role)
	p.guest("10.0.0.9").post("/app/join", 200, "key", keyOf(boss.link(x)), "password", testWords)
}

// From an open workspace to one where everybody has a sign-in of their own.
func TestAccounts(t *testing.T) {
	p := newPorch(t, nil)
	g := p.guest("10.0.0.1")
	g.get("/app/opportunities", 200)
	holds(t, g.get("/app/access", 200).body, "Everybody on this computer is an administrator now")
	g.says(g.post("/app/access", 200, "do", "invite", "user", "2", "login", "maya", "role", "rep"), "Start with an administrator")
	x := g.post("/app/access", 200, "do", "invite", "user", "1", "login", "Boss@Example.com", "role", "admin")
	link := g.link(x)
	// The workspace stays open until the first administrator has a password.
	g.get("/app/opportunities", 200)
	holds(t, g.get(link, 200).body, "Welcome, Alex Morgan")
	for word, why := range map[string]string{"short": "at least 15", "passwordpassword": "easy to guess", "abababababababababab": "easy to guess", "abcdefghijklmnopq": "easy to guess", "boss@example.com": "only your name", "Alex Morgan 2026": "only your name", strings.Repeat("long ", 60): "at most 200"} {
		g.says(g.post("/app/join", 422, "key", keyOf(link), "password", word), why)
	}
	g.says(g.post("/app/join", 200, "key", keyOf(link), "password", testWords), "Your password is set")
	if x := g.get("/app/opportunities?scope=open", 303); x.to != "/app/login?next=%2Fapp%2Fopportunities%3Fscope%3Dopen" {
		t.Fatal(x.to)
	}
	holds(t, g.get("/app/login", 200).body, "/static/workspace.css")
	g.get("/static/workspace.css", 200)
	g.get("/accounts.css", 200)
	if x := g.post("/app/login", 303, "login", " BOSS@example.com ", "password", testWords, "next", "/app/opportunities?scope=open"); x.to != "/app/opportunities?scope=open" {
		t.Fatal(x.to)
	}
	g.get("/app/opportunities", 200)
	boss := g

	// A new person gets a record and a link.
	x = boss.post("/app/access", 200, "do", "invite", "name", "Rosa Lind", "login", "rosa@example.com", "role", "rep", "team", "2", "team", "3")
	boss.says(x, "Rosa Lind is invited as Seller.")
	link = boss.link(x)
	holds(t, boss.get("/app/access", 200).body, "link works for 3 days")
	boss.says(boss.post("/app/access", 200, "do", "invite", "user", "2", "login", "rosa@example.com", "role", "rep"), "already in use")
	boss.says(boss.post("/app/access", 200, "do", "invite", "user", "1", "login", "other", "role", "rep"), "already has a sign-in")
	boss.says(boss.post("/app/access", 200, "do", "invite", "user", "2", "login", "maya", "role", "queen"), "Choose a role")
	boss.says(boss.post("/app/access", 200, "do", "invite", "user", "99", "login", "maya", "role", "rep"), "Choose a person")
	boss.says(boss.post("/app/access", 200, "do", "invite", "user", "2", "login", "ma ya", "role", "rep"), "email address or a short name")
	rosa := p.guest("10.0.0.2")
	rosa.post("/app/join", 200, "key", keyOf(link), "password", testWords)
	rosa = p.signed("10.0.0.2", "rosa@example.com", testWords)
	rosa.header["Accept"] = "application/json"
	deals := rosa.get("/api/opportunities", 200).body
	var mine []map[string]any
	json.Unmarshal([]byte(deals), &mine)
	owners := map[int]bool{}
	for _, d := range mine {
		owners[num(d["opp_usr_owner_fk"])] = true
	}
	if !owners[2] || !owners[3] || owners[1] || owners[4] {
		t.Fatal("the team decides what is seen: ", owners)
	}
	rosa.get("/app/access", 403)
	rosa.post("/app/access", 403, "do", "stop", "person", p.id("boss@example.com"))
	rosa.header["Accept"] = "text/html"
	holds(t, rosa.get("/app/my_access", 200).body, "Chrome on Mac")

	// Another role counts at once.
	id := p.id("rosa@example.com")
	boss.says(boss.post("/app/access", 200, "do", "role", "person", id, "role", "manager"), "has to sign in again")
	rosa.get("/app/opportunities", 303)
	rosa = p.signed("10.0.0.2", "rosa@example.com", testWords)
	boss.says(boss.post("/app/access", 200, "do", "out", "person", id), "signed out everywhere")
	rosa.get("/app/my_access", 303)
	rosa = p.signed("10.0.0.2", "rosa@example.com", testWords)
	boss.says(boss.post("/app/access", 200, "do", "stop", "person", id), "can no longer come in")
	rosa.get("/app/my_access", 303)
	rosa.says(rosa.post("/app/login", 422, "login", "rosa@example.com", "password", testWords), "Your access was stopped")
	boss.says(boss.post("/app/access", 200, "do", "link", "person", id), "back in first")
	boss.says(boss.post("/app/access", 200, "do", "back", "person", id), "same password")
	rosa = p.signed("10.0.0.2", "rosa@example.com", testWords)

	// Nobody shuts out themselves or the last administrator.
	me := p.id("boss@example.com")
	boss.says(boss.post("/app/access", 200, "do", "stop", "person", me), "Another administrator")
	boss.says(boss.post("/app/access", 200, "do", "role", "person", me, "role", "rep"), "Another administrator")
	boss.post("/app/access", 200, "do", "role", "person", id, "role", "admin")
	rosa = p.signed("10.0.0.2", "rosa@example.com", testWords)
	rosa.says(rosa.post("/app/access", 200, "do", "role", "person", me, "role", "rep"), "now has the role Seller")
	if e := p.a.door.alter(context.Background(), parseID(id), visitor{login: "x"}, "Stop", func(_ accountTx, x *account) (string, error) { x.Stopped = true; return "", nil }); e == nil || !strings.Contains(e.Error(), "last administrator") {
		t.Fatal(e)
	}
	rosa.post("/app/access", 200, "do", "role", "person", me, "role", "admin")
	boss = p.signed("10.0.0.1", "boss@example.com", testWords)

	// Your own password.
	two := p.signed("10.0.0.7", "rosa@example.com", testWords)
	two.says(two.post("/app/my_access", 200, "do", "password", "old", "wrong", "password", otherWords), "present password is not right")
	two.says(two.post("/app/my_access", 200, "do", "password", "old", testWords, "password", testWords), "same as the present")
	was := maps.Clone(two.cookies)
	two.post("/app/my_access", 303, "do", "password", "old", testWords, "password", otherWords)
	if maps.Equal(was, two.cookies) {
		t.Fatal("the session kept its name")
	}
	two.get("/app/my_access?done=password", 200)
	rosa.get("/app/my_access", 303)
	three := p.signed("10.0.0.8", "rosa@example.com", otherWords)
	two.post("/app/my_access", 303, "do", "out")
	three.get("/app/my_access", 303)
	two.get("/app/my_access", 200)
	stale := maps.Clone(two.cookies)
	if x := two.post("/app/login", 303, "do", "leave"); x.to != "/app/login?out" || len(two.cookies) != 0 {
		t.Fatal(x.to, two.cookies)
	}
	two.cookies = stale
	two.get("/app/my_access", 303)

	// The log and the roles.
	log := boss.get("/app/access?tab=log", 200).body
	for _, s := range []string{"Signed in", "Signed out", "Access stopped", "Let back in", "Changed the password", "Role is now Administrator", "Refused, access is stopped", "Rosa Lind"} {
		holds(t, log, s)
	}
	roles := boss.get("/app/access?tab=roles", 200).body
	holds(t, roles, "Looks after customers.")
	holds(t, roles, "Everything this role may do")
	holds(t, boss.get("/app/access?person="+id, 200).body, "What happened")

	// Withdrawing an invitation takes the link along.
	x = boss.post("/app/access", 200, "do", "invite", "user", "4", "login", "noah", "role", "rep")
	link = boss.link(x)
	boss.says(boss.post("/app/access", 200, "do", "withdraw", "person", p.id("noah")), "withdrawn")
	p.guest("10.0.0.3").get(link, 410)
	boss.says(boss.post("/app/access", 200, "do", "withdraw", "person", id), "does not exist")

	// Everything is still there after a restart.
	p.a.Close()
	p.start(false)
	boss.get("/app/access", 200)
	p.guest("10.0.0.4").get("/app/opportunities", 303)
}

// Keys let programs in with the rights of one role.
func TestAccountKeys(t *testing.T) {
	p := newPorch(t, nil)
	p.guest("10.0.0.1").says(p.guest("10.0.0.1").post("/app/access?tab=keys", 200, "do", "key", "login", "early", "role", "rep", "user", "2", "days", "30"), "administrator first")
	boss := p.boss()
	make := func(login, role, user, days string) heard {
		return boss.post("/app/access?tab=keys", 200, "do", "key", "login", login, "role", role, "user", user, "days", days)
	}
	boss.says(make("robot", "admin", "2", "30"), "cannot be an administrator")
	boss.says(make("robot", "rep", "2", "4000"), "at most a year")
	boss.says(make("robot", "rep", "2", "-1"), "at most a year")
	boss.says(make("robot@example.com", "rep", "2", "30"), "short name")
	x := make("robot", "rep", "2", "30")
	m := keyShown.FindStringSubmatch(x.body)
	if m == nil {
		t.Fatal(said(x.body))
	}
	lacks(t, boss.get("/app/access?tab=keys", 200).body, m[1])
	robot := p.guest("10.0.0.5")
	robot.header = map[string]string{"Authorization": "Bearer " + m[1], "Accept": "application/json", "Sec-Fetch-Mode": "", "Sec-Fetch-Site": ""}
	robot.get("/api/opportunities", 200)
	robot.get("/access", 403)
	robot.get("/my_access", 404)
	robot.post("/access", 403, "do", "key", "login", "more", "role", "rep", "user", "2", "days", "30")
	robot.get("/api/snapshot", 404)
	// A key is no password and no session.
	thief := p.guest("10.0.0.6")
	thief.post("/app/login", 422, "login", "robot", "password", m[1])
	for name := range boss.cookies {
		thief.cookies[name] = m[1]
	}
	thief.get("/app/opportunities", 303)
	p.later(29 * 24 * time.Hour)
	robot.get("/api/opportunities", 200)
	p.later(25 * time.Hour)
	robot.get("/api/opportunities", 401)
	boss = p.signed("10.0.0.1", "boss@example.com", testWords)
	m = keyShown.FindStringSubmatch(make("other", "rep", "2", "30").body)
	robot.header["Authorization"] = "Bearer " + m[1]
	robot.get("/api/opportunities", 200)
	holds(t, boss.get("/app/access?tab=keys", 200).body, "Used just now")
	boss.says(boss.post("/app/access?tab=keys", 200, "do", "end", "person", p.id("other")), "no longer works")
	robot.get("/api/opportunities", 401)
	robot.header["Authorization"] = "Bearer bkk_"
	robot.get("/api/opportunities", 401)
}

// What somebody who wants to come in would try.
func TestAccountAttacks(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	p.person(boss, "maya@example.com", "2", "rep")
	x := boss.post("/app/access", 200, "do", "invite", "user", "3", "login", "sam", "role", "rep")
	samLink := boss.link(x)
	body := func(login string, address string) (int, string) {
		x := p.guest(address).do("POST", "/app/login", twos([]string{"login", login, "password", "not the password at all"}))
		return x.code, strings.ReplaceAll(x.body, html.EscapeString(login), "")
	}

	// The answer does not tell whether a login exists, is invited or a program.
	code, first := body("maya@example.com", "20.0.0.1")
	for i, login := range []string{"nobody@example.com", "sam", "boss@example.com", "' OR 1=1 --"} {
		if c, b := body(login, fmt.Sprintf("20.0.1.%d", i)); c != code || b != first {
			t.Fatalf("%s gets another answer: %d %s", login, c, said(b))
		}
	}
	// Attempts are limited for one login from one address, for logins that do
	// not exist too, and the right password does not help until the time is up.
	for _, login := range []string{"maya@example.com", "ghost@example.com"} {
		for range freeTries - 1 {
			body(login, "20.0.0.1")
		}
		if login == "ghost@example.com" {
			body(login, "20.0.0.1")
		}
		if c, b := body(login, "20.0.0.1"); c != 429 || !strings.Contains(said(b), "in a minute") {
			t.Fatal(login, c, said(b))
		}
	}
	g := p.guest("20.0.0.1")
	if x := g.post("/app/login", 429, "login", "maya@example.com", "password", testWords); x.h.Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
	p.later(61 * time.Second)
	if c, _ := body("maya@example.com", "20.0.0.1"); c != 422 {
		t.Fatal(c)
	}
	p.later(61 * time.Second)
	if c, b := body("maya@example.com", "20.0.0.1"); c != 429 || !strings.Contains(said(b), "minute") {
		t.Fatal("the wait does not grow", c)
	}
	// Many addresses together cannot guess on, and do not keep out somebody who
	// signed in from a known address.
	maya := p.signed("10.0.0.2", "maya@example.com", testWords)
	for i := range 30 {
		body("maya@example.com", fmt.Sprintf("30.0.0.%d", i))
	}
	if c, _ := body("maya@example.com", "30.0.1.1"); c != 429 {
		t.Fatal("strangers may guess on", c)
	}
	p.signed("10.0.0.2", "maya@example.com", testWords)
	// One address that tries many logins.
	for i := range addressTries {
		body(fmt.Sprintf("name%d", i), "40.0.0.1")
	}
	if c, _ := body("another", "40.0.0.1"); c != 429 {
		t.Fatal("one address may go on", c)
	}
	// One connection with very many addresses is one address.
	for i := range addressTries {
		body(fmt.Sprintf("name%d", i), fmt.Sprintf("2001:db8:7:7::%x", i+1))
	}
	if c, _ := body("another", "2001:db8:7:7:ffff::1"); c != 429 {
		t.Fatal("a connection may go on with its other addresses", c)
	}
	if c, _ := body("another", "2001:db8:7:8::1"); c != 422 {
		t.Fatal("the neighbors have to wait too", c)
	}
	// All at the same time counts one by one.
	var wait sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	for range 20 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			c, _ := body("boss@example.com", "50.0.0.1")
			mu.Lock()
			codes[c]++
			mu.Unlock()
		}()
	}
	wait.Wait()
	if codes[422] != freeTries || codes[429] != 20-freeTries {
		t.Fatal("at the same time: ", codes)
	}
	// A header that somebody adds does not make another address.
	p.later(time.Hour)
	for i := range freeTries + 1 {
		c, _ := body("boss@example.com", fmt.Sprintf("9.9.9.%d, 60.0.0.1", i))
		if want := map[bool]int{true: 429, false: 422}[i == freeTries]; c != want {
			t.Fatal(i, c)
		}
	}

	// Another site cannot send forms, and an address alone changes nothing.
	id := p.id("maya@example.com")
	for _, h := range []map[string]string{{"Sec-Fetch-Site": "cross-site"}, {"Sec-Fetch-Site": "same-site"}, {"Origin": "https://evil.example"}, {"Sec-Fetch-Site": "", "Origin": "null"}} {
		e := &guest{p, "10.0.0.1", boss.cookies, h}
		e.post("/app/access", 403, "do", "stop", "person", id)
		e.post("/app/login", 403, "do", "leave")
		e.post("/app/login", 403, "login", "maya@example.com", "password", testWords)
	}
	boss.get("/app/access?do=stop&person="+id, 200)
	boss.do("GET", "/app/login?do=leave", nil)
	boss.post("/app/access?do=stop&person="+id, 200)
	maya.get("/app/my_access", 200)
	p.guest("10.0.0.2").post("/app/login?login=maya@example.com&password="+url.QueryEscape(testWords), 422)
	e := &guest{p, "10.0.0.1", boss.cookies, map[string]string{"Content-Type": "text/plain"}}
	e.post("/app/access", 400, "do", "stop", "person", id)

	// Where to go after signing in stays inside.
	for _, next := range []string{"https://evil.example", "//evil.example", "/\\evil.example", "/app//evil.example", "/app/../evil", "javascript:alert(1)", "/apple", "/app/login?do=leave", "/app/\r\nSet-Cookie: x=y", ""} {
		if x := p.guest("10.0.0.2").post("/app/login", 303, "login", "maya@example.com", "password", testWords, "next", next); x.to != "/app/" {
			t.Fatalf("%q leads to %q", next, x.to)
		}
	}
	// What is typed is text.
	lacks(t, p.guest("70.0.0.1").do("POST", "/app/login", twos([]string{"login", `"><script>x</script>`, "password", "y"})).body, "<script>x")
	lacks(t, p.guest("70.0.0.1").do("GET", "/app/login?next="+url.QueryEscape(`/app/"><script>x</script>`), nil).body, "<script>x")

	// A session that somebody else chose is never used.
	name := slices.Collect(maps.Keys(boss.cookies))[0]
	fixed := p.guest("10.0.0.2")
	fixed.cookies[name] = "chosen-by-somebody-else"
	fixed.post("/app/login", 303, "login", "maya@example.com", "password", testWords)
	if fixed.cookies[name] == "chosen-by-somebody-else" {
		t.Fatal("the session was chosen from outside")
	}
	// Signing in again ends the session before it.
	old := maps.Clone(fixed.cookies)
	fixed.post("/app/login", 303, "login", "maya@example.com", "password", testWords)
	(&guest{p, "10.0.0.2", old, nil}).get("/app/my_access", 303)

	// A link works once, one at a time, and not when it is old.
	newer := boss.link(boss.post("/app/access", 200, "do", "link", "person", p.id("sam")))
	p.guest("10.0.0.3").get(samLink, 410)
	sam := p.guest("10.0.0.3")
	sam.get(newer, 200)
	sam.get(newer, 200)
	good := 0
	for range 5 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			x := p.guest("10.0.0.3").do("POST", "/app/join", twos([]string{"key", keyOf(newer), "password", testWords}))
			mu.Lock()
			defer mu.Unlock()
			if x.code == 200 {
				good++
			}
		}()
	}
	wait.Wait()
	if good != 1 {
		t.Fatal("a link worked ", good, " times")
	}
	sam.get(newer, 410)
	sam.get("/app/join", 410)
	sam.get("/app/join?key=", 410)
	reset := boss.link(boss.post("/app/access", 200, "do", "link", "person", p.id("sam")))
	p.signed("10.0.0.3", "sam", testWords)
	p.later(resetFor + time.Minute)
	sam.get(reset, 410)
	sam.post("/app/join", 410, "key", keyOf(reset), "password", otherWords)

	// A computer that was left open is not enough to take over a sign-in.
	boss = p.signed("10.0.0.1", "boss@example.com", testWords)
	boss.says(boss.post("/app/access", 200, "do", "link", "person", p.id("boss@example.com")), "asks for the present one")
	boss.says(boss.post("/app/my_access", 200, "do", "password", "old", "a guess", "password", otherWords), "not right")
	boss.says(boss.get("/app/access?tab=log", 200), "Wrong password while changing the sign-in")

	// Sessions end, and a page that looks for news does not keep one alive.
	boss = p.signed("10.0.0.1", "boss@example.com", testWords)
	for range 13 {
		p.later(time.Hour)
		if x := boss.do("GET", "/api/revision", nil); x.code != 200 && x.code != 303 {
			t.Fatal(x.code)
		}
		boss.header["X-By-Itself"] = "1"
		boss.do("GET", "/app/opportunities", nil)
		delete(boss.header, "X-By-Itself")
	}
	boss.get("/app/access", 303)
	boss = p.signed("10.0.0.1", "boss@example.com", testWords)
	for range 59 {
		p.later(12*time.Hour - time.Minute)
		boss.get("/app/my_access", 200)
	}
	p.later(12*time.Hour - time.Minute)
	boss.do("GET", "/app/my_access", nil)
	p.later(12*time.Hour - time.Minute)
	boss.get("/app/my_access", 303)

	// Nothing that is kept lets anybody in.
	boss = p.signed("10.0.0.1", "boss@example.com", testWords)
	link := boss.link(boss.post("/app/access", 200, "do", "link", "person", p.id("sam")))
	kept := p.kept()
	for _, secret := range []string{testWords, otherWords, boss.cookies[name], keyOf(link)} {
		if strings.Contains(kept, secret) {
			t.Fatal("a secret is kept as it is")
		}
	}
	for _, hash := range regexp.MustCompile(`[0-9a-f]{64}`).FindAllString(kept, -1)[:3] {
		(&guest{p, "80.0.0.1", map[string]string{name: hash}, nil}).get("/app/my_access", 303)
		p.guest("80.0.0.1").get("/app/join?key="+hash, 410)
	}
	boss.header["Accept"] = "application/json"
	for _, path := range []string{"/api/snapshot", "/api/contract", "/history", "/activity?resource=users&id=2"} {
		if s := boss.do("GET", path, nil).body; strings.Contains(s, "argon2id") || strings.Contains(s, "maya@example.com") {
			t.Fatal(path, " shows accounts")
		}
	}

	// Somebody whose record or role is gone does not come in.
	p.a.mu.Lock()
	policy := p.a.config.Policies["rep"]
	delete(p.a.config.Policies, "rep")
	p.a.mu.Unlock()
	lost := p.signed("10.0.0.2", "maya@example.com", testWords)
	lost.get("/app/my_access", 403)
	p.a.mu.Lock()
	p.a.config.Policies["rep"] = policy
	p.a.mu.Unlock()
	lost.get("/app/my_access", 200)
}

// kept is everything that is stored about sign-ins.
func (p *porch) kept() string {
	p.t.Helper()
	if p.a.db == nil {
		b, e := os.ReadFile(p.a.accountPath())
		if e != nil {
			p.t.Fatal(e)
		}
		if info, _ := os.Stat(p.a.accountPath()); info.Mode().Perm() != 0600 {
			p.t.Fatal("others can read the accounts: ", info.Mode())
		}
		return string(b)
	}
	out := ""
	for _, table := range []string{"account", "session", "link", "try", "log"} {
		var s string
		if e := p.a.db.QueryRow("SELECT coalesce(string_agg(row_to_json(t)::text,' '),'') FROM " + p.a.db.schema + "access_" + table + " t").Scan(&s); e != nil {
			p.t.Fatal(e)
		}
		out += s
	}
	return out
}

// After very many wrong passwords only a new link helps, and the server can
// always make one.
func TestAccountLock(t *testing.T) {
	p := newPorch(t, nil)
	p.boss()
	b := p.a.door
	ctx := context.Background()
	if e := b.store.change(ctx, func(t accountTx) error {
		x, e := t.byLogin("boss@example.com")
		if e != nil {
			return e
		}
		x.Near = mostFailures - 1
		return t.save(x)
	}); e != nil {
		t.Fatal(e)
	}
	// Strangers lock the password for strangers only.
	count := func(change func(*account)) {
		t.Helper()
		if e := b.store.change(ctx, func(t accountTx) error {
			x, e := t.byLogin("boss@example.com")
			if e != nil {
				return e
			}
			change(x)
			return t.save(x)
		}); e != nil {
			t.Fatal(e)
		}
	}
	count(func(x *account) { x.Failed, x.Near = mostFailures-1, 0 })
	p.guest("50.0.0.1").post("/app/login", 422, "login", "boss@example.com", "password", "wrong")
	p.guest("50.0.0.2").post("/app/login", 422, "login", "boss@example.com", "password", testWords)
	p.signed("10.0.0.1", "boss@example.com", testWords)
	p.signed("50.0.0.2", "boss@example.com", testWords)
	count(func(x *account) { x.Failed, x.Near = 0, mostFailures-1 })
	g := p.guest("10.0.0.1")
	g.post("/app/login", 422, "login", "boss@example.com", "password", "wrong")
	p.guest("50.0.0.3").post("/app/login", 422, "login", "boss@example.com", "password", testWords)
	g.says(g.post("/app/login", 422, "login", "boss@example.com", "password", testWords), "do not match")
	if _, e := p.a.Invite("new@example.com", "queen", 2); e == nil {
		t.Fatal("a role that does not exist")
	}
	link, e := p.a.Invite("boss@example.com", "admin", 0)
	if e != nil {
		t.Fatal(e)
	}
	g.post("/app/join", 200, "key", keyOf(link), "password", otherWords)
	p.signed("10.0.0.1", "boss@example.com", otherWords)
	g.post("/app/login", 422, "login", "boss@example.com", "password", testWords)

	// The log can only grow.
	if p.a.db != nil {
		for _, q := range []string{"UPDATE @access_log SET account=0", "DELETE FROM @access_log", "TRUNCATE @access_log"} {
			if _, e := p.a.db.Exec(strings.ReplaceAll(q, "@", p.a.db.schema)); e == nil {
				t.Fatal("changed the log: ", q)
			}
		}
	}

	// An application that no longer asks for accounts does not open up.
	p.a.Close()
	o := p.o
	o.Dir = "../apps/fieldwork"
	if a, e := Open(o); e == nil {
		open := a.door == nil || a.open()
		a.Close()
		if open || p.a.db == nil {
			t.Fatal("the workspace is open to everybody")
		}
	}
	p.start(false)
	p.guest("10.0.0.1").get("/app/opportunities", 303)
}

// Over https the cookie cannot leave it, and nobody next door can set it.
func TestAccountCookies(t *testing.T) {
	folder := t.TempDir()
	p := newPorch(t, func(o *Options) {
		o.Address = "https://crm.example.com"
		o.Accounts = true
		o.Mailer = &Mailer{From: "crm@example.com", Folder: folder}
	})
	g := p.guest("10.0.0.1")
	g.get("/app/", 303)
	g.post("/app/access", 303, "do", "invite", "user", "1", "login", "boss@example.com", "role", "admin")
	link, e := p.a.Invite("boss@example.com", "admin", 0)
	if e != nil || !strings.HasPrefix(link, "https://crm.example.com/app/join?key=") {
		t.Fatal(link, e)
	}
	g.post("/app/join", 200, "key", keyOf(link), "password", testWords)
	x := g.post("/app/login", 303, "login", "boss@example.com", "password", testWords)
	set := x.h.Get("Set-Cookie")
	for _, s := range []string{"__Host-bk_", "Path=/", "HttpOnly", "Secure", "SameSite=Lax"} {
		holds(t, set, s)
	}
	lacks(t, set, "Domain")
	g.get("/app/access", 200)
	plain := p.guest("10.0.0.1")
	for name, value := range g.cookies {
		plain.cookies[strings.TrimPrefix(name, "__Host-")] = value
	}
	plain.get("/app/access", 303)
	if x := g.get("/app/join?key="+keyOf(link), 410); x.h.Get("Referrer-Policy") != "same-origin" || x.h.Get("Cache-Control") != "no-store" {
		t.Fatal(x.h)
	}

	// A new password by email. The answer does not tell who has a sign-in, and
	// the link never leads to another host.
	letters := func() (out []string) {
		p.a.door.mailed.Wait()
		files, _ := filepath.Glob(filepath.Join(folder, "*.eml"))
		for _, f := range files {
			b, _ := os.ReadFile(f)
			out = append(out, strings.ReplaceAll(strings.ReplaceAll(string(b), "=\r\n", ""), "=3D", "="))
		}
		return out
	}
	g.header["X-Forwarded-Host"] = "evil.example"
	one := p.guest("10.0.0.1").post("/app/login", 200, "do", "forgot", "login", "boss@example.com")
	two := p.guest("10.0.0.2").post("/app/login", 200, "do", "forgot", "login", "nobody@example.com")
	if said(one.body) != said(two.body) || !strings.Contains(said(one.body), "on its way") {
		t.Fatal(said(one.body), said(two.body))
	}
	all := letters()
	if len(all) != 1 || !strings.Contains(all[0], "To: <boss@example.com>") {
		t.Fatal(all)
	}
	m := regexp.MustCompile(`https://crm\.example\.com(/app/join\?key=[A-Za-z0-9_-]+)`).FindStringSubmatch(all[0])
	if m == nil {
		t.Fatal(all[0])
	}
	g.post("/app/access", 200, "do", "invite", "user", "2", "login", "maya@example.com", "role", "rep", "mail", "yes")
	if all = letters(); len(all) != 2 {
		t.Fatal(len(all))
	}
	for range 2 {
		p.guest("10.0.0.1").post("/app/login", 200, "do", "forgot", "login", "boss@example.com")
	}
	p.guest("10.0.0.1").post("/app/login", 429, "do", "forgot", "login", "boss@example.com")
	p.guest("10.0.0.3").post("/app/login", 429, "do", "forgot", "login", "boss@example.com")
	for range 3 {
		p.guest("10.0.0.2").post("/app/login", 200, "do", "forgot", "login", "nobody2@example.com")
	}
	p.guest("10.0.0.4").post("/app/login", 429, "do", "forgot", "login", "nobody2@example.com")
	// Asking for a link does not end the session or the password.
	g.get("/app/access", 200)
}

// The identities file and accounts work next to each other.
func TestAccountsAndIdentities(t *testing.T) {
	p := newPorch(t, func(o *Options) {
		o.Identities = []Identity{{Login: "owner", Role: "admin", User: 1, Secret: "owner"}, {Login: "staff", Role: "rep", User: 2, Secret: "staff"}}
	})
	g := p.guest("10.0.0.1")
	holds(t, g.get("/app/login", 200).body, "Use a workspace key")
	if x := g.get("/app/login?with=key", 401); x.h.Get("WWW-Authenticate") == "" {
		t.Fatal("no question for the key")
	}
	owner := p.guest("10.0.0.1")
	owner.header["Authorization"] = "Bearer owner"
	owner.get("/app/opportunities", 200)
	owner.says(owner.post("/app/access", 200, "do", "invite", "user", "3", "login", "Staff", "role", "rep"), "already in use")
	x := owner.post("/app/access", 200, "do", "invite", "user", "3", "login", "sam", "role", "rep")
	owner.get("/app/my_access", 404)
	g.post("/app/join", 200, "key", keyOf(owner.link(x)), "password", testWords)
	p.signed("10.0.0.3", "sam", testWords).get("/app/my_access", 200)
	staff := p.guest("10.0.0.2")
	staff.header["Authorization"] = "Bearer staff"
	staff.get("/app/access", 403)
	holds(t, owner.get("/app/access?tab=log", 200).body, "by owner")
	// A mention reaches somebody with an account.
	if !p.a.canRead(3, "users", 1) || p.a.canRead(4, "users", 1) {
		t.Fatal("who can read is not known")
	}
	p.a.Close()
	p.o.Identities = append(p.o.Identities, Identity{Login: "sam", Role: "admin", User: 1, Secret: "sam"})
	if _, e := Open(p.o); e == nil || !strings.Contains(e.Error(), "has an account") {
		t.Fatal(e)
	}
	p.o.Identities = p.o.Identities[:2]
	p.start(false)
}

func TestAccountSettings(t *testing.T) {
	for want, change := range map[string]func(map[string]any){
		"stylesheet": func(app map[string]any) { app["Accounts"] = map[string]any{"Style": "../app.json"} },
		"unknown role": func(app map[string]any) {
			app["Accounts"] = map[string]any{"Roles": map[string]any{"x": map[string]any{"Label": "X"}}}
		},
	} {
		if a, e := Open(Options{Dir: withAccounts(t, change), CheckOnly: true}); e == nil || !strings.Contains(e.Error(), want) {
			t.Fatal(want, e)
		} else if a != nil {
			a.Close()
		}
	}
	for _, address := range []string{"http://crm.example.com", "crm.example.com", "https://crm.example.com/app", "https://u:p@crm.example.com", "https://", "https://crm.example.com?x=1", "https://crm.example.com#x", "ftp://localhost"} {
		if checkAddress(address) == nil {
			t.Fatal(address)
		}
	}
	for _, address := range []string{"", "https://crm.example.com", "http://localhost:8182", "http://127.0.0.1"} {
		if e := checkAddress(address); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := Open(Options{Dir: "../apps/fieldwork", Accounts: true}); e == nil {
		t.Fatal("an application without accounts asks for them")
	}
	for agent, want := range map[string]string{"": "A program", "curl/8": "A program", "Mozilla/5.0 (iPhone; CPU iPhone OS 26_0 like Mac OS X) Version/26.0 Mobile/15E148 Safari/604.1": "Safari on iPhone", "Mozilla/5.0 (Windows NT 10.0) Chrome/140 Safari/537 Edg/140": "Edge on Windows"} {
		if got := device(agent); got != want {
			t.Fatal(agent, got)
		}
	}
	// The hash names how it was made, so it can become stronger later.
	hash, _ := hashPassword(context.Background(), "caf\u00e9 with four words")
	if ok, _ := passwordFits(context.Background(), "cafe\u0301 with four words", hash); !ok || !strings.HasPrefix(hash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatal(hash)
	}
	for _, bad := range []string{"", "x", "$argon2id$v=19$m=4294967295,t=9999,p=1$AAAAAAAAAAA$AAAA", strings.Replace(hash, "v=19", "v=16", 1)} {
		if ok, _ := passwordFits(context.Background(), "", bad); ok {
			t.Fatal(bad)
		}
	}
}

type gateway func(*http.Request) (*http.Response, error)

func (g gateway) RoundTrip(r *http.Request) (*http.Response, error) { return g(r) }

// With an identity provider the page only says who has which role. Nobody has a
// password here, and the provider never sees a key.
func TestAccountsOfAProvider(t *testing.T) {
	if os.Getenv("BK_ACCOUNTS_TEST_DATABASE") == "" {
		t.Skip("a provider belongs to a tenant on PostgreSQL")
	}
	asked := []string{}
	var p *porch
	p = newPorch(t, func(o *Options) {
		o.Tenant, o.Accounts = "north", true
		o.Identities = []Identity{{Login: "owner", Role: "admin", User: 1, Subject: "s-owner"}}
		o.Federation = &Federation{Endpoint: "https://id.example/introspect", Issuer: "https://id.example", Audience: "crm", ClientID: "crm", ClientSecret: "x", Client: &http.Client{Transport: gateway(func(r *http.Request) (*http.Response, error) {
			r.ParseForm()
			token := r.PostForm.Get("token")
			asked = append(asked, token)
			w := httptest.NewRecorder()
			json.NewEncoder(w).Encode(Row{"active": true, "sub": token, "iss": "https://id.example", "aud": "crm", "tenant": "north", "exp": time.Now().Add(time.Hour).Unix()})
			return w.Result(), nil
		})}}
	})
	owner := p.guest("10.0.0.1")
	owner.header["Authorization"] = "Bearer s-owner"
	owner.says(owner.post("/app/access", 200, "do", "invite", "user", "2", "login", "maya", "role", "rep"), "identity provider")
	owner.says(owner.post("/app/access", 200, "do", "invite", "user", "2", "login", "maya", "role", "rep", "subject", "s-owner"), "Somebody else")
	x := owner.post("/app/access", 200, "do", "invite", "user", "2", "login", "maya", "role", "rep", "subject", "s-maya")
	owner.says(x, "through the identity provider")
	lacks(t, x.body, "join?key")
	maya := p.guest("10.0.0.2")
	maya.header = map[string]string{"Authorization": "Bearer s-maya", "Accept": "application/json"}
	maya.get("/api/opportunities", 200)
	maya.get("/access", 403)
	maya.header["Authorization"] = "Bearer s-stranger"
	maya.get("/api/opportunities", 401)
	owner.says(owner.post("/app/access", 200, "do", "link", "person", p.id("maya")), "does not exist")
	owner.post("/app/access", 200, "do", "stop", "person", p.id("maya"))
	maya.header["Authorization"] = "Bearer s-maya"
	maya.get("/api/opportunities", 401)
	if _, e := p.a.Invite("maya", "rep", 2); e == nil {
		t.Fatal("a password next to the provider")
	}
	p.guest("10.0.0.3").get("/app/login", 303)
	m := keyShown.FindStringSubmatch(owner.post("/app/access?tab=keys", 200, "do", "key", "login", "robot", "role", "rep", "user", "2", "days", "30").body)
	maya.header["Authorization"] = "Bearer " + m[1]
	maya.get("/api/opportunities", 200)
	maya.header["Authorization"] = "Bearer bkk_wrong"
	maya.get("/api/opportunities", 401)
	for _, token := range asked {
		if strings.HasPrefix(token, keyPrefix) {
			t.Fatal("the provider saw a key")
		}
	}
}

func TestAccountPasswords(t *testing.T) {
	for password, why := range map[string]string{
		"passwordpassword": "easy to guess", " IloveyouForever ": "easy to guess", "abcabcabcabcabcabc": "easy to guess", "abcdefghijklmno": "easy to guess",
		"fourteen signs": "at least 15", strings.Repeat("aé9 ", 50) + "x": "at most 200",
		"ann bakker ann bakker x": "", "Ann-Bakker 1234567": "only your name", "123456789 98 7654 2": "",
		"seven quiet\tharbour lamps": "letters, digits", "seven quiet \xff harbour": "letters, digits", testWords: "",
	} {
		got := weakPassword(password, "Ann Bakker", "", "12")
		if why == "" && got != "" || !strings.Contains(got, why) {
			t.Errorf("%q: %q", password, got)
		}
	}
	ctx := context.Background()
	one, _ := hashPassword(ctx, testWords)
	two, _ := hashPassword(ctx, testWords)
	if one == two {
		t.Fatal("two people with one password have the same hash")
	}
	// A hash that somebody tampered with never costs much, and never fits.
	b := base64.RawStdEncoding
	hash := func(kind, version string, memory, rounds uint32, salt, size int) string {
		s := make([]byte, salt)
		sum := argon2.IDKey([]byte(testWords), s, max(rounds, 1), max(min(memory, 1<<20), 8), 1, uint32(size))
		return fmt.Sprintf("$%s$%s$m=%d,t=%d,p=1$%s$%s", kind, version, memory, rounds, b.EncodeToString(s), b.EncodeToString(sum))
	}
	for x, want := range map[string]bool{
		hash("argon2id", "v=19", 8, 1, 8, 32): true, hash("argon2id", "v=19", 64, 20, 16, 32): true,
		hash("argon2i", "v=19", 64, 1, 16, 32): false, hash("argon2id", "v=16", 64, 1, 16, 32): false,
		hash("argon2id", "v=19", 7, 1, 16, 32): false, hash("argon2id", "v=19", 64, 0, 16, 32): false,
		hash("argon2id", "v=19", 64, 21, 16, 32): false, hash("argon2id", "v=19", 64, 1, 7, 32): false,
		hash("argon2id", "v=19", 64, 1, 16, 31): false,
	} {
		if got, e := passwordFits(ctx, testWords, x); got != want || e != nil {
			t.Error(x, got, e)
		}
	}
}

// When a workspace is open to everybody on the computer, and when it never is.
func TestAccountsNeverOpen(t *testing.T) {
	p := newPorch(t, nil)
	if !p.a.open() {
		t.Fatal("a local try starts open")
	}
	for name, change := range map[string]func(o *Options){
		"asked for":            func(o *Options) { o.Accounts = true },
		"an identity":          func(o *Options) { o.Identities = []Identity{{Login: "x"}} },
		"a password":           func(o *Options) { o.Password = "x" },
		"an identity provider": func(o *Options) { o.Federation = &Federation{} },
		"on the internet":      func(o *Options) { o.Address = "https://crm.example.com" },
	} {
		a := &Engine{opt: p.a.opt, door: p.a.door}
		change(&a.opt)
		if a.open() {
			t.Fatal(name)
		}
	}
	// Once there was an administrator, an application that forgets about its
	// accounts does not start open.
	p.boss()
	p.a.Close()
	dir := p.o.Dir
	defer func() { p.o.Dir = dir; p.start(false) }()
	p.o.Dir = "../apps/fieldwork"
	if a, e := Open(p.o); e == nil {
		// PostgreSQL keeps the application itself too, with its accounts.
		if p.o.DatabaseURL == "" || a.door == nil || a.open() {
			t.Error("open again")
		}
		a.Close()
	} else if !strings.Contains(e.Error(), "has to ask for them") {
		t.Fatal(e)
	}
	for _, more := range []func(o *Options){func(o *Options) { o.Password = "a long password for this" }, func(o *Options) {
		o.Identities = []Identity{{Login: "x", User: 1, Role: "admin", Secret: strings.Repeat("x", 40)}}
	}} {
		o := p.o
		more(&o)
		a, e := Open(o)
		if e != nil {
			t.Fatal(e)
		}
		a.Close()
	}
}

// An address stays known as long as a session could have lasted.
func TestAccountPlaces(t *testing.T) {
	now := time.Now()
	x := &account{Secret: "x", Places: []station{{"10.0.0.1", now.Add(-sessionLife)}, {"10.0.0.2", now.Add(-sessionLife + time.Second)}}}
	if x.knows("10.0.0.1", now) || !x.knows("10.0.0.2", now) || x.knows("10.0.0.3", now) {
		t.Fatal("places")
	}
	x.Near = mostFailures
	if !x.shut(true) || !x.shut(false) {
		t.Fatal("wrong passwords from a known place lock everywhere")
	}
	x.Near, x.Failed = 0, mostFailures
	if x.shut(true) || !x.shut(false) {
		t.Fatal("wrong passwords of strangers lock strangers")
	}
	if (&account{}).live(now) || !(&account{Program: true}).live(now) || !(&account{Subject: "s"}).live(now) || !x.live(now) {
		t.Fatal("somebody who is invited is not in yet")
	}
}
