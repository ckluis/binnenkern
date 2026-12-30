package binnenkern

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/quotedprintable"
	"net/http/httptest"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// withFirm is the example application with a record of the company, and a place
// to sign up.
func withFirm(t *testing.T) string {
	dir := withAccounts(t, func(app map[string]any) {
		app["Singles"] = []string{"firm"}
		app["SignUp"] = map[string]any{"Start": []string{"first.json"}, "Resource": "firm", "Name": "frm_name", "Title": "Start with fieldwork"}
	})
	add := func(name string, change func([]byte) []byte) {
		path := filepath.Join(dir, name)
		b, _ := os.ReadFile(path)
		if e := os.WriteFile(path, change(b), 0600); e != nil {
			t.Fatal(e)
		}
	}
	add("registry.json", func(b []byte) []byte {
		var x []json.RawMessage
		json.Unmarshal(b, &x)
		return encode(append(x, json.RawMessage(`{"route":"firm","table":"firm_frm","fields":[{"name":"frm_id","label":"id","type":"integer","description":"A field."},{"name":"frm_version","label":"version","type":"integer","description":"A field."},{"name":"frm_name","label":"name","type":"string","description":"A field."}]}`)))
	})
	add("seed.json", func(b []byte) []byte {
		var x map[string]json.RawMessage
		json.Unmarshal(b, &x)
		x["firm"] = json.RawMessage(`[{"id":1,"version":1,"name":"Fieldwork Inc"}]`)
		return encode(x)
	})
	add("first.json", func([]byte) []byte { return []byte(`{"firm":[{"id":1,"version":1,"name":"-"}]}`) })
	return dir
}

type lobbyTest struct {
	*testing.T
	h    *Hall
	o    HallOptions
	mail string
	mu   sync.Mutex
	now  time.Time
	read map[string]bool
}

func (x *lobbyTest) clock() time.Time { x.mu.Lock(); defer x.mu.Unlock(); return x.now }
func (x *lobbyTest) later(d time.Duration) {
	x.mu.Lock()
	x.now = x.now.Add(d)
	x.mu.Unlock()
}

// Set BK_SIGNUP_TEST_DATABASE to a database whose user can make others. What
// this test makes starts with BK_SIGNUP_TEST_PREFIX and is removed again.
func newLobby(t *testing.T) *lobbyTest {
	at := os.Getenv("BK_SIGNUP_TEST_DATABASE")
	if at == "" {
		t.Skip("workspaces of their own need PostgreSQL")
	}
	x := &lobbyTest{T: t, mail: t.TempDir(), now: time.Now().UTC().Truncate(time.Second), read: map[string]bool{}}
	kept := t.TempDir()
	os.Chmod(kept, 0700)
	x.o = HallOptions{Workspace: Options{Dir: withFirm(t), MaxResidentRows: 1000, HoldSchedules: true, Mailer: &Mailer{Folder: x.mail, From: "hello@example.com"}},
		DatabaseURL: at, Prefix: os.Getenv("BK_SIGNUP_TEST_PREFIX"), Directory: kept, Address: "http://start.localhost:8200", Domain: "localhost", Most: 10, Daily: 6, Each: 2, Reserved: []string{"acme"}, Now: x.clock}
	x.open()
	t.Cleanup(func() {
		list, e := x.h.read(context.Background(), x.h.db, "")
		if e != nil {
			t.Error(e)
		}
		for _, w := range list {
			if w.Database != "" {
				if _, e := x.h.db.Exec("DROP DATABASE IF EXISTS " + q(w.Database) + " WITH (FORCE)"); e != nil {
					t.Error(e)
				}
			}
		}
		x.h.Close()
	})
	return x
}
func (x *lobbyTest) open() {
	x.Helper()
	h, e := OpenHall(x.o)
	if e != nil {
		x.Fatal(e)
	}
	x.h = h
}
func (x *lobbyTest) do(address, method, path string, form ...string) heard {
	x.Helper()
	r := httptest.NewRequest(method, "http://start.localhost:8200"+path, strings.NewReader(twos(form).Encode()))
	r.RemoteAddr = "127.0.0.1:5000"
	r.Header.Set("X-Forwarded-For", address)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if method == "POST" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	w := httptest.NewRecorder()
	x.h.Handler().ServeHTTP(w, r)
	return heard{w.Code, w.Body.String(), w.Header().Get("Location"), w.Header()}
}

var formStamp = regexp.MustCompile(`name="form" value="([^"]+)"`)

// ask fills in the form with an email address.
func (x *lobbyTest) ask(from, email string) heard {
	x.Helper()
	m := formStamp.FindStringSubmatch(x.do(from, "GET", "/").body)
	if m == nil {
		x.Fatal("no form")
	}
	x.later(5 * time.Second)
	return x.do(from, "POST", "/", "form", m[1], "email", email)
}

// letters are the emails that came since the last time.
func (x *lobbyTest) letters() (out []string) {
	x.Helper()
	x.h.book.finish(10 * time.Second)
	files, _ := os.ReadDir(x.mail)
	for _, f := range files {
		if x.read[f.Name()] {
			continue
		}
		x.read[f.Name()] = true
		b, _ := os.Open(filepath.Join(x.mail, f.Name()))
		m, e := mail.ReadMessage(b)
		if e != nil {
			x.Fatal(f.Name(), e)
		}
		body, _ := io.ReadAll(quotedprintable.NewReader(m.Body))
		b.Close()
		out = append(out, "To: "+m.Header.Get("To")+"\n"+string(body))
	}
	return
}

var startLink = regexp.MustCompile(`http://start\.localhost:8200(/start\?key=([A-Za-z0-9_-]+))`)

// link signs up with an address and returns the key from the email.
func (x *lobbyTest) link(from, email string) string {
	x.Helper()
	if out := x.ask(from, email); out.code != 303 || out.to != "/sent" {
		x.Fatal(out.code, said(out.body))
	}
	for _, text := range x.letters() {
		if m := startLink.FindStringSubmatch(text); m != nil && strings.Contains(text, strings.ToLower(email)) {
			return m[2]
		}
	}
	x.Fatal("no link for ", email)
	return ""
}
func (x *lobbyTest) begin(key, company, person, word string) heard {
	return x.do("10.0.0.1", "POST", "/start", "key", key, "company", company, "person", person, "word", word)
}

// until waits for a workspace to have a status.
func (x *lobbyTest) until(word, status string) Workspace {
	x.Helper()
	for range 600 {
		list, e := x.h.read(context.Background(), x.h.db, "WHERE word=$1", word)
		if e != nil {
			x.Fatal(e)
		}
		if len(list) == 1 && list[0].Status == status {
			return list[0]
		}
		time.Sleep(100 * time.Millisecond)
	}
	x.Fatal(word, " did not become ", status)
	return Workspace{}
}

// enter opens a workspace as a browser with an address outside.
func (x *lobbyTest) enter(w Workspace) *porch {
	x.Helper()
	o, e := x.h.Options(w)
	if e != nil {
		x.Fatal(e)
	}
	a, e := Open(o)
	if e != nil {
		x.Fatal(e)
	}
	x.Cleanup(a.Close)
	// Workspaces share the folder of the application, but no secret in it.
	if _, e = a.localSecret(true); e != nil {
		x.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(o.FileDirectory, "assistant.key")); e != nil {
		x.Error("the key of the assistant is with somebody else: ", e)
	}
	return &porch{t: x.T, a: a, o: o, now: x.clock()}
}

func TestSignUp(t *testing.T) {
	x := newLobby(t)
	page := x.do("10.0.0.1", "GET", "/")
	holds(t, page.body, "Start with fieldwork")
	for _, path := range []string{"/accounts.css", "/portal.js", "/work.js", "/signup.js", "/static/workspace.css", "/sent"} {
		if out := x.do("10.0.0.1", "GET", path); out.code != 200 {
			t.Fatal(path, out.code)
		}
	}
	for _, path := range []string{"/app/", "/static/../app.json", "/start?key=x"} {
		if out := x.do("10.0.0.1", "GET", path); out.code < 300 {
			t.Fatal(path, out.code)
		}
	}
	key := x.link("10.0.0.1", "Ann@Harbour.example")
	holds(t, x.do("10.0.0.1", "GET", "/start?key="+key).body, "ann@harbour.example")
	for _, c := range [][4]string{{"", "Ann", "", "name of your company"}, {"Harbour", " ", "", "your own name"}, {"Harbour", "Ann", "a b", "Choose another address"}, {"Harbour", "Ann", "-ab", "Choose another"}, {"Harbour", "Ann", "xn--ab", "Choose another"}, {"Harbour", "Ann", "www", "taken"}, {"Harbour", "Ann", "acme", "taken"}, {"Harbour", "Ann", "start", "taken"}, {strings.Repeat("x", 81), "Ann", "", "at most 80"}} {
		if out := x.begin(key, c[0], c[1], c[2]); out.code != 422 || !strings.Contains(said(out.body), c[3]) {
			t.Fatal(c, out.code, said(out.body))
		}
	}
	if out := x.begin(key, "Harbour & Söhne", "Ann Lee", ""); out.code != 303 {
		t.Fatal(out.code, said(out.body))
	}
	// Pressing the button twice makes one workspace.
	x.begin(key, "Another", "Ann Lee", "another")
	w := x.until("harbour-sohne", spaceReady)
	if n := len(x.h.List(t.Context())); n != 1 || w.Tries != 1 || !x.h.ours(w.Database) {
		t.Fatal(n, w)
	}
	page = x.do("10.0.0.1", "GET", "/start?key="+key)
	holds(t, page.body, "Harbour &amp; Söhne is ready")
	holds(t, page.body, "harbour-sohne.localhost")
	if !strings.Contains(page.h.Get("Content-Security-Policy"), "form-action 'self' http://*.localhost:8200") {
		t.Fatal(page.h)
	}
	x.h.book.finish(10 * time.Second)
	if text := strings.Join(x.letters(), "\n"); !strings.Contains(text, "http://harbour-sohne.localhost:8200") {
		t.Fatal(text)
	}

	// Nobody comes in before the first person has a password.
	p := x.enter(w)
	p.guest("127.0.0.1").get("/app/opportunities", 303)
	p.guest("127.0.0.1").get("/app/access", 303)
	out := x.do("10.0.0.1", "POST", "/start", "key", key)
	join, _ := strings.CutPrefix(out.to, "http://harbour-sohne.localhost:8200")
	if out.code != 303 || !strings.HasPrefix(join, "/app/join?key=") {
		t.Fatal(out.code, out.to)
	}
	g := p.guest("10.0.0.1")
	holds(t, g.get(join, 200).body, "Welcome, Ann Lee")
	g.post("/app/join", 200, "key", keyOf(join), "password", testWords)
	g = p.signed("10.0.0.1", "ann@harbour.example", testWords)
	holds(t, g.get("/app/access", 200).body, "Ann Lee")
	g.header["Accept"] = "application/json"
	holds(t, g.get("/api/firm", 200).body, "Söhne")
	if body := strings.TrimSpace(g.get("/api/accounts", 200).body); body != "[]" {
		t.Fatal("a new workspace has customers of somebody else: ", body)
	}
	// Signing out does not take away the last day of use, and the key of a
	// program is not somebody who uses it.
	for _, text := range []string{"DELETE FROM @access_session", `UPDATE @access_account SET body=body||'{"seen":"2031-01-02T09:00:00Z"}'`, `INSERT INTO @access_account(login,body) VALUES('robot','{"program":true,"role":"admin","seen":"2032-01-02T09:00:00Z"}')`} {
		if _, e := p.a.db.Exec(strings.ReplaceAll(text, "@", p.a.db.schema)); e != nil {
			t.Fatal(e)
		}
	}
	if v, e := p.a.health(t.Context(), true); e != nil || v.LastUse != "2031-01-02" {
		t.Fatal(v, e)
	}
	// From then on the link of the email only shows the way.
	if out = x.do("10.0.0.1", "POST", "/start", "key", key); out.to != "http://harbour-sohne.localhost:8200/app/login" {
		t.Fatal(out.to)
	}
	x.later(25 * time.Hour)
	if out = x.do("10.0.0.1", "GET", "/start?key="+key); out.code != 410 {
		t.Fatal(out.code)
	}

	// Another workspace shares nothing with it.
	other := x.link("10.0.1.1", "bob@quay.example")
	if out = x.begin(other, "Harbour Sohne", "Bob", "harbour-sohne"); !strings.Contains(said(out.body), "taken") {
		t.Fatal(said(out.body))
	}
	x.begin(other, "Quay", "Bob", "quay")
	two := x.until("quay", spaceReady)
	q2 := x.enter(two)
	if a, b := p.o, q2.o; a.DatabaseURL == b.DatabaseURL || a.KeyDirectory == b.KeyDirectory || a.FileDirectory == b.FileDirectory || a.Tenant == b.Tenant {
		t.Fatal("shared: ", a.Tenant, b.Tenant)
	}
	stranger := q2.guest("10.0.0.1")
	stranger.cookies = g.cookies
	stranger.get("/app/opportunities", 303)
	stranger.post("/app/login", 422, "login", "ann@harbour.example", "password", testWords)

	// The operator stops one, and starts it again.
	if e := x.h.Turn(t.Context(), "quay", "stop", "lee"); e != nil {
		t.Fatal(e)
	}
	if w, ok := x.h.Find(t.Context(), "quay.localhost"); !ok || !x.h.Stopped(w) {
		t.Fatal(w, ok)
	}
	if n := len(x.h.Hosts(t.Context())); n != 1 {
		t.Fatal(n)
	}
	if x.h.Turn(t.Context(), "quay", "stop", "lee") == nil || x.h.Turn(t.Context(), "nobody", "start", "lee") == nil || x.h.Turn(t.Context(), "quay", "drop", "lee") == nil {
		t.Fatal("turned what cannot be turned")
	}
	if e := x.h.Turn(t.Context(), "quay", "start", "lee"); e != nil {
		t.Fatal(e)
	}
	for _, host := range []string{"nobody.localhost", "localhost", "a.quay.localhost", "quay.example.com", "start.localhost"} {
		if _, ok := x.h.Find(t.Context(), host); ok {
			t.Fatal(host)
		}
	}
}

// The form says the same to everybody, and takes little.
func TestSignUpLimits(t *testing.T) {
	x := newLobby(t)
	stamp := func() string {
		x.Helper()
		return formStamp.FindStringSubmatch(x.do("10.9.0.1", "GET", "/").body)[1]
	}
	at := stamp()
	if out := x.do("10.9.0.1", "POST", "/", "form", at, "email", "a@b.example"); out.code != 422 || !strings.Contains(said(out.body), "very quick") {
		t.Fatal(out.code, said(out.body))
	}
	x.later(5 * time.Second)
	if out := x.do("10.9.0.1", "POST", "/", "form", at, "email", "a@b.example", "website", "x"); out.code != 422 {
		t.Fatal(out.code)
	}
	for _, email := range []string{"", "ann", "ann@", "Ann <a@b.example>", "a@b.example\r\nBcc: c@d.example", "a@b.example,c@d.example"} {
		if out := x.do("10.9.0.1", "POST", "/", "form", at, "email", email); out.code != 422 {
			t.Fatal(email, out.code)
		}
	}
	r := httptest.NewRequest("POST", "http://start.localhost:8200/", strings.NewReader("form="+at+"&email=a@b.example"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://evil.example")
	w := httptest.NewRecorder()
	if x.h.Handler().ServeHTTP(w, r); w.Code != 403 {
		t.Fatal("another site sent the form: ", w.Code)
	}
	// Sending a page again brings no second email.
	for range 2 {
		if out := x.do("10.9.0.1", "POST", "/", "form", at, "email", "a@b.example"); out.code != 303 {
			t.Fatal(out.code, said(out.body))
		}
	}
	if n := len(x.letters()); n != 1 {
		t.Fatal(n, " emails")
	}
	// Three emails a day for one address, whoever asks, and the same answer.
	for i := range 5 {
		if out := x.ask(fmt.Sprintf("10.%d.0.1", 20+i), "a@b.example"); out.code != 303 || out.to != "/sent" {
			t.Fatal(out.code, said(out.body))
		}
	}
	if n := len(x.letters()); n != hallLetters-1 {
		t.Fatal(n, " more emails")
	}
	// One sender gets a few an hour.
	last := 0
	for i := range formPerHour + 1 {
		last = x.ask("10.50.0.1", fmt.Sprintf("p%d@b.example", i)).code
	}
	if last != 429 {
		t.Fatal(last)
	}
	// A busy form asks for work.
	busy := false
	for i := range formHourly + 5 {
		out := x.ask(fmt.Sprintf("10.%d.7.1", 60+i), fmt.Sprintf("q%d@b.example", i))
		if busy = out.code == 422 && strings.Contains(out.body, "data-go"); busy {
			break
		}
	}
	if !busy {
		t.Fatal("a flood costs nothing")
	}

	// One person, one day and the whole place have their limits.
	x.letters()
	x.later(2 * time.Hour)
	x.h.stop()
	<-x.h.done
	x.h.stop = nil
	key := x.link("10.1.1.1", "one@b.example")
	x.begin(key, "One", "One", "one-a")
	first, second := x.link("10.1.2.1", "one@b.example"), x.link("10.1.3.1", "one@b.example")
	x.begin(first, "One", "One", "one-b")
	if out := x.begin(second, "One", "One", "one-c"); !strings.Contains(said(out.body), "as many workspaces") {
		t.Fatal(said(out.body))
	}
	x.later(25 * time.Hour)
	x.ask("10.1.4.1", "one@b.example")
	if text := strings.Join(x.letters(), ""); startLink.MatchString(text) || !strings.Contains(text, "http://one-b.localhost:8200") {
		t.Fatal(text)
	}
	x.h.o.Daily = 1
	a, b := x.link("10.1.5.1", "two@b.example"), x.link("10.1.6.1", "three@b.example")
	// Two people at the same moment: one gets the last place.
	var wg sync.WaitGroup
	var codes [2]heard
	for i, key := range []string{a, b} {
		wg.Go(func() { codes[i] = x.begin(key, "Two", "Two", fmt.Sprintf("two-%d", i)) })
	}
	wg.Wait()
	if codes[0].code+codes[1].code != 303+422 {
		t.Fatal(codes[0].code, codes[1].code)
	}
	x.h.o.Daily, x.h.o.Most = 100, 3
	x.later(time.Hour)
	x.ask("10.1.7.1", "four@b.example")
	if text := strings.Join(x.letters(), ""); !strings.Contains(text, "no room") {
		t.Fatal(text)
	}
}

// Whatever goes wrong halfway, one whole workspace comes out or none.
func TestSignUpInterrupted(t *testing.T) {
	x := newLobby(t)
	count := func() (n int) {
		if e := x.h.db.QueryRow("SELECT count(*) FROM pg_database WHERE starts_with(datname,$1) AND datname ~ '_[0-9a-f]{10}$'", x.o.Prefix).Scan(&n); e != nil {
			t.Fatal(e)
		}
		return
	}
	dirs := func() int { list, _ := os.ReadDir(x.o.Directory); return len(list) }
	x.h.stop()
	<-x.h.done
	x.h.stop = nil
	key := x.link("10.0.0.1", "ann@harbour.example")
	x.begin(key, "Harbour", "Ann", "harbour")
	holds(t, x.do("10.0.0.1", "GET", "/start?key="+key).body, "Making your workspace")
	// The process stops at each step. The next one starts over.
	for _, at := range []string{"database", "records", "person"} {
		ctx, cancel := context.WithCancel(t.Context())
		x.h.broken = func(_ *Workspace, step string) error {
			if step == at {
				cancel()
				return ctx.Err()
			}
			return nil
		}
		x.h.makeAll(ctx)
		if w := x.until("harbour", spaceMaking); w.Database == "" || count() != 1 {
			t.Fatal(at, w, count())
		}
		x.h.db.Exec(x.h.sql("UPDATE @workspace SET tries=0"))
	}
	if out := x.do("10.0.0.1", "POST", "/start", "key", key); out.code != 200 {
		t.Fatal("a half made workspace let somebody in: ", out.code)
	}
	x.h.broken = nil
	if e := x.h.makeAll(t.Context()); e != nil {
		t.Fatal(e)
	}
	x.until("harbour", spaceReady)
	if count() != 1 || dirs() != 1 {
		t.Fatal(count(), " databases and ", dirs(), " directories")
	}

	// What fails three times stays out of the way until the operator looks.
	other := x.link("10.0.2.1", "bob@quay.example")
	x.begin(other, "Quay", "Bob", "quay")
	x.h.broken = func(*Workspace, string) error { return fmt.Errorf("no room on the disk") }
	if e := x.h.makeAll(t.Context()); e != nil {
		t.Fatal(e)
	}
	if w := x.until("quay", spaceFailed); w.Problem != "no room on the disk" || w.Database != "" || count() != 1 || dirs() != 1 {
		t.Fatal(w, count(), dirs())
	}
	page := x.do("10.0.2.1", "GET", "/start?key="+other).body
	holds(t, page, "This did not work")
	lacks(t, page, "disk")
	x.h.broken = nil
	if e := x.h.Turn(t.Context(), "quay", "retry", "lee"); e != nil {
		t.Fatal(e)
	}
	// The server and the command can start at the same moment.
	var doors sync.WaitGroup
	for range 4 {
		doors.Go(func() {
			for range 6 {
				o := x.o
				o.Idle = true
				h, e := OpenHall(o)
				if e != nil {
					t.Error(e)
					return
				}
				h.Close()
			}
		})
	}
	doors.Wait()
	// Two processes at once make it once.
	two, e := OpenHall(func() HallOptions { o := x.o; o.Idle = true; return o }())
	if e != nil {
		t.Fatal(e)
	}
	defer two.Close()
	var wg sync.WaitGroup
	for _, h := range []*Hall{x.h, two} {
		wg.Go(func() {
			if e := h.makeAll(t.Context()); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	if w := x.until("quay", spaceReady); w.Tries != 1 || count() != 2 {
		t.Fatal(w, count())
	}
}

// The operator hears at the start what would not work.
func TestSignUpSettings(t *testing.T) {
	x := newLobby(t)
	open := os.TempDir()
	for name, change := range map[string]func(*HallOptions){
		"address":   func(o *HallOptions) { o.Address = "" },
		"path":      func(o *HallOptions) { o.Address = "https://start.example.com/x" },
		"domain":    func(o *HallOptions) { o.Domain = "" },
		"plain":     func(o *HallOptions) { o.Domain = "example.com" },
		"prefix":    func(o *HallOptions) { o.Prefix = `x"; DROP` },
		"rows":      func(o *HallOptions) { o.Workspace.MaxResidentRows = 0 },
		"mail":      func(o *HallOptions) { o.Workspace.Mailer = nil },
		"most":      func(o *HallOptions) { o.Most = 0 },
		"directory": func(o *HallOptions) { o.Directory = filepath.Join(open, "nothing here") },
		"relative":  func(o *HallOptions) { o.Directory = "." },
		"app":       func(o *HallOptions) { o.Workspace.Dir = "../apps/fieldwork" },
		"start": func(o *HallOptions) {
			o.Workspace.Dir = withFirm(t)
			os.WriteFile(filepath.Join(o.Workspace.Dir, "first.json"), []byte(`{"nothing":[]}`), 0600)
		},
	} {
		o := x.o
		o.Idle = name != "mail"
		change(&o)
		if h, e := OpenHall(o); e == nil {
			h.Close()
			t.Fatal(name, " was accepted")
		}
	}
	o, e := x.h.Options(Workspace{Word: "a", Database: "one"})
	if u, _ := url.Parse(o.DatabaseURL); e != nil || u.Path != "/one" || o.Address != "http://a.localhost:8200" || !o.Accounts {
		t.Fatal(o.DatabaseURL, e)
	}
}
