package binnenkern

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// makerStandIn plays both providers of mail. Like them, it gives nothing beyond
// the rights that somebody agreed to.
type makerStandIn struct {
	*httptest.Server
	mu      sync.Mutex
	t       *testing.T
	address string // who is signed in at the provider
	scope   string // what somebody ticked, when it is less than was asked
	codes   map[string]url.Values
	lasting map[string]string // a sign-in that lasts, with its rights
	passes  map[string]string
	mails   map[string][]standMail
	asked   []string // all calls for emails, as METHOD path
	revoked []string
	fault   func(w http.ResponseWriter, r *http.Request) bool
	page    int
	n       int
}
type standMail struct {
	id   string
	at   time.Time
	read bool
	raw  string
}

func newMaker(t *testing.T) *makerStandIn {
	x := &makerStandIn{t: t, address: "ada@us.example", codes: map[string]url.Values{}, lasting: map[string]string{}, passes: map[string]string{}, mails: map[string][]standMail{}, page: 2}
	x.Server = httptest.NewServer(http.HandlerFunc(x.serve))
	t.Cleanup(x.Close)
	return x
}
func (x *makerStandIn) breaks(how func(w http.ResponseWriter, r *http.Request) bool) {
	x.mu.Lock()
	x.fault = how
	x.mu.Unlock()
}
func (x *makerStandIn) put(folder, id string, at time.Time, read bool, raw string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.mails[folder] = append(x.mails[folder], standMail{id, at, read, strings.ReplaceAll(raw, "\n", "\r\n")})
	slices.SortStableFunc(x.mails[folder], func(a, b standMail) int { return a.at.Compare(b.at) })
}
func (x *makerStandIn) serve(w http.ResponseWriter, r *http.Request) {
	x.mu.Lock()
	defer x.mu.Unlock()
	say := func(code int, v any) {
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
	if x.fault != nil && x.fault(w, r) {
		return
	}
	switch r.URL.Path {
	case "/tokens":
		r.ParseForm()
		f := r.PostForm
		if f.Get("client_id") != "client-of-us" || f.Get("client_secret") != "secret-of-us" {
			say(401, Row{"error": "invalid_client", "error_description": "private words"})
			return
		}
		x.n++
		pass := fmt.Sprintf("pass-%d", x.n)
		out := Row{"access_token": pass, "expires_in": 3600, "token_type": "Bearer"}
		if f.Get("grant_type") == "refresh_token" {
			scope, ok := x.lasting[f.Get("refresh_token")]
			if !ok {
				say(400, Row{"error": "invalid_grant"})
				return
			}
			x.passes[pass], out["scope"] = scope, scope
			if strings.Contains(scope, "graph.") {
				// This provider gives a new one each time.
				next := fmt.Sprintf("lasting-%d", x.n)
				x.lasting[next], out["refresh_token"] = scope, next
				delete(x.lasting, f.Get("refresh_token"))
			}
			say(200, out)
			return
		}
		q := x.codes[f.Get("code")]
		sum := sha256.Sum256([]byte(f.Get("code_verifier")))
		if q == nil || q.Get("redirect_uri") != f.Get("redirect_uri") || q.Get("code_challenge") != b64(sum[:]) {
			say(400, Row{"error": "invalid_grant"})
			return
		}
		delete(x.codes, f.Get("code"))
		scope := q.Get("scope")
		if x.scope != "" {
			scope = x.scope
		}
		next := fmt.Sprintf("lasting-%d", x.n)
		x.passes[pass], x.lasting[next] = scope, scope
		out["scope"], out["refresh_token"] = scope, next
		say(200, out)
		return
	case "/revoke":
		r.ParseForm()
		x.revoked = append(x.revoked, r.PostForm.Get("token"))
		clear(x.lasting)
		clear(x.passes)
		say(200, Row{})
		return
	}
	x.asked = append(x.asked, r.Method+" "+r.URL.Path)
	scope, ok := x.passes[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	if !ok {
		say(401, Row{"error": Row{"code": 401}})
		return
	}
	sends := strings.HasSuffix(r.URL.Path, "/send") || strings.HasSuffix(r.URL.Path, "/sendMail")
	if r.Method != "GET" && !(sends && r.Method == "POST" && (strings.Contains(scope, "gmail.send") || strings.Contains(scope, "Mail.Send"))) {
		say(403, Row{"error": Row{"code": 403, "status": "PERMISSION_DENIED", "errors": []Row{{"reason": "insufficientPermissions"}}}})
		return
	}
	q := r.URL.Query()
	switch path := r.URL.Path; {
	case path == "/gmail/v1/users/me/profile":
		say(200, Row{"emailAddress": x.address})
	case path == "/v1.0/me":
		say(200, Row{"mail": nil, "userPrincipalName": x.address})
	case path == "/gmail/v1/users/me/messages":
		folder, after, ok := strings.Cut(q.Get("q"), " after:")
		since, e := strconv.ParseInt(after, 10, 64)
		if !ok || e != nil {
			say(400, Row{})
			return
		}
		var list []Row
		for _, m := range slices.Backward(x.mails[strings.TrimPrefix(folder, "in:")]) {
			if m.at.Unix() > since {
				list = append(list, Row{"id": m.id, "threadId": "t"})
			}
		}
		from, _ := strconv.Atoi(q.Get("pageToken"))
		out := Row{"messages": list[min(from, len(list)):min(from+x.page, len(list))]}
		if from+x.page < len(list) {
			out["nextPageToken"] = strconv.Itoa(from + x.page)
		}
		say(200, out)
	case path == "/v1.0/me/mailFolders/inbox" || path == "/v1.0/me/mailFolders/sentitems":
		say(200, Row{"id": "id-of-" + map[string]string{"inbox": "inbox", "sentitems": "sent"}[strings.Split(path, "/")[4]]})
	case strings.HasPrefix(path, "/v1.0/me/mailFolders/"):
		folder := map[string]string{"inbox": "inbox", "sentitems": "sent"}[strings.Split(path, "/")[4]]
		since, e := time.Parse(time.RFC3339, strings.TrimPrefix(q.Get("$filter"), "receivedDateTime ge "))
		if e != nil || q.Get("$orderby") != "receivedDateTime asc" || r.Header.Get("Prefer") != sameName {
			say(400, Row{})
			return
		}
		list := []Row{}
		for _, m := range x.mails[folder] {
			if !m.at.Before(since) {
				list = append(list, Row{"id": m.id, "receivedDateTime": m.at.Format(time.RFC3339), "isRead": m.read})
			}
		}
		from, _ := strconv.Atoi(q.Get("$skip"))
		out := Row{"value": list[min(from, len(list)):min(from+x.page, len(list))]}
		if from+x.page < len(list) {
			q.Set("$skip", strconv.Itoa(from+x.page))
			out["@odata.nextLink"] = x.URL + path + "?" + q.Encode()
		}
		say(200, out)
	case sends:
		raw, _ := io.ReadAll(r.Body)
		if strings.HasPrefix(path, "/v1.0") {
			raw, _ = base64.StdEncoding.DecodeString(string(raw))
		}
		x.mails["sent"] = append(x.mails["sent"], standMail{fmt.Sprintf("out%d", x.n), time.Now().UTC().Add(time.Hour), true, string(raw)})
		say(map[bool]int{true: 202, false: 200}[strings.HasPrefix(path, "/v1.0")], Row{"id": "x"})
	default:
		id := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(path, "/v1.0/me/messages/"), "/gmail/v1/users/me/messages/"), "/$value")
		for folder, m := range func(yield func(string, standMail) bool) {
			for _, folder := range []string{"inbox", "sent", "trash"} {
				for _, m := range x.mails[folder] {
					if !yield(folder, m) {
						return
					}
				}
			}
		} {
			if m.id != id {
				continue
			}
			if q.Get("$select") == "parentFolderId" {
				say(200, Row{"parentFolderId": "id-of-" + folder})
				return
			}
			if strings.HasSuffix(path, "/$value") {
				io.WriteString(w, m.raw)
				return
			}
			labels := []string{strings.ToUpper(folder)}
			if !m.read {
				labels = append(labels, "UNREAD")
			}
			say(200, Row{"id": id, "raw": base64.URLEncoding.EncodeToString([]byte(m.raw)), "labelIds": labels, "internalDate": strconv.FormatInt(m.at.UnixMilli(), 10)})
			return
		}
		say(404, Row{"error": Row{"code": 404}})
	}
}

// mailPorch is a workspace with mailboxes where people sign in: Ada is an
// administrator, and Ben a helper. Rounds run only when a test asks.
func mailPorch(t *testing.T, x *makerStandIn, more func(*Options)) (*porch, *guest, *guest) {
	dir := posted(t)
	path := filepath.Join(dir, "app.json")
	b, _ := os.ReadFile(path)
	var app map[string]any
	json.Unmarshal(b, &app)
	app["Accounts"] = map[string]any{"Roles": map[string]any{"helper": map[string]any{"Label": "Helper", "Note": "Helps."}}}
	b, _ = json.Marshal(app)
	if e := os.WriteFile(path, b, 0o600); e != nil {
		t.Fatal(e)
	}
	p := newPorch(t, func(o *Options) {
		o.Dir, o.FileDirectory, o.KeepRows = dir, t.TempDir(), postKeeps
		o.MailAddresses = map[string]string{"google": x.URL, "microsoft": x.URL}
		if more != nil {
			more(o)
		}
	})
	p.rest()
	ada := p.boss()
	p.person(ada, "ben@us.example", "2", "helper")
	return p, ada, p.signed("10.0.0.2", "ben@us.example", testWords)
}

// rest stops the rounds, so that a test makes them.
func (p *porch) rest() {
	if p.a.stopSigned != nil {
		p.a.stopSigned()
		<-p.a.signedDone
		p.a.stopSigned = nil
	}
	if p.a.stopMail != nil {
		p.a.stopMail()
		<-p.a.mailDone
	}
}
func (x *makerStandIn) app(boss *guest, maker string) {
	x.t.Helper()
	boss.post("/api/mailbox/"+maker, 303, "do", "app", "client", "client-of-us", "secret", "secret-of-us")
}

// leaves starts a sign-in and returns with what the provider sends back.
func (x *makerStandIn) leaves(g *guest, maker string, form ...string) string {
	x.t.Helper()
	g.header["Accept"] = "application/json"
	w := g.post("/api/mailbox/"+maker, 200, append([]string{"do", "start"}, form...)...)
	delete(g.header, "Accept")
	var out struct{ Away string }
	json.Unmarshal([]byte(w.body), &out)
	u, e := url.Parse(out.Away)
	if e != nil || !strings.HasPrefix(out.Away, x.URL+"/asks?") {
		x.t.Fatal(w.body)
	}
	q := u.Query()
	if q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("client_id") != "client-of-us" || q.Get("redirect_uri") != "http://localhost/api/mailbox/"+maker {
		x.t.Fatal(out.Away)
	}
	code := tokenHash(q.Get("state"))[:20]
	x.mu.Lock()
	x.codes[code] = q
	x.mu.Unlock()
	return "/api/mailbox/" + maker + "?" + url.Values{"code": {code}, "state": {q.Get("state")}, "scope": {q.Get("scope")}}.Encode()
}
func (x *makerStandIn) connects(g *guest, maker, want string, form ...string) {
	x.t.Helper()
	if to := g.get(x.leaves(g, maker, form...), 303).to; !strings.HasSuffix(to, "?mail="+want) {
		x.t.Fatalf("came back to %s, wanted %s", to, want)
	}
}
func standLetter(id, subject string, at time.Time, more string) string {
	return fmt.Sprintf("From: Zoe Ash <zoe@acme.example>\nTo: ada@us.example\nSubject: %s\nDate: %s\nMessage-ID: <%s@acme.example>\n%s\nWords of %s\n", subject, at.Format(time.RFC1123Z), id, more, subject)
}

// Somebody connects their mailbox only to read, from a few days back.
func TestMailboxSignInGoogle(t *testing.T)    { mailboxSignIn(t, "google") }
func TestMailboxSignInMicrosoft(t *testing.T) { mailboxSignIn(t, "microsoft") }
func mailboxSignIn(t *testing.T, maker string) {
	x := newMaker(t)
	p, ada, ben := mailPorch(t, x, nil)
	ctx := context.Background()
	now := p.clock()
	subjects := func() (out []string) {
		for _, y := range p.a.state.all("talks") {
			out = append(out, argString(y, "name"))
		}
		slices.Sort(out)
		return
	}
	box := func() Row { return p.a.state.find("boxes", 1) }
	round := func() { t.Helper(); p.a.signedMail.read = time.Time{}; p.a.collectSigned(ctx, 1) }
	// Without the codes of an administrator there is nothing to offer.
	ada.post("/api/mailbox/"+maker, 422, "do", "start", "box", "1", "days", "3")
	ben.post("/api/mailbox/"+maker, 403, "do", "app", "client", "client-of-us", "secret", "secret-of-us")
	ada.post("/api/mailbox/"+maker, 422, "do", "app", "client", "short", "secret", "secret-of-us")
	x.app(ada, maker)
	ben.post("/api/mailbox/"+maker, 404, "do", "start", "box", "1", "days", "3")
	ada.post("/api/mailbox/"+maker, 422, "do", "start", "box", "2", "days", "3")
	ada.post("/api/mailbox/"+maker, 422, "do", "start", "box", "1", "days", "4000")

	x.put("inbox", "old", now.Add(-100*time.Hour), true, standLetter("old", "Too old", now, ""))
	for i, id := range []string{"a", "b", "c", "d", "e"} {
		at := now.Add(time.Duration(i-60) * time.Hour)
		x.put("inbox", id, at, id == "a", standLetter(id, "Letter "+id, at, ""))
	}
	x.put("sent", "s", now.Add(-50*time.Hour), true, strings.Replace(standLetter("s", "Re: Letter a", now, "In-Reply-To: <a@acme.example>\n"), "From: Zoe Ash <zoe@acme.example>\nTo: ada@us.example", "From: ada@us.example\nTo: zoe@acme.example", 1))
	back := x.leaves(ada, maker, "box", "1", "days", "3")
	if q := x.codes; len(q) != 1 {
		t.Fatal(q)
	} else {
		for _, v := range q {
			if s := v.Get("scope"); strings.Contains(strings.ToLower(s), "send") || strings.Contains(s, "mail.google.com") || strings.Contains(s, "ReadWrite") || strings.Contains(s, "modify") {
				t.Error("it asks for more than reading:", s)
			}
		}
	}
	// Another browser gets nowhere with the address, and it counts once.
	if to := ben.get(back, 303).to; !strings.HasSuffix(to, "?mail=late") {
		t.Error("another person comes back:", to)
	}
	if to := ada.get(back, 303).to; !strings.HasSuffix(to, "/boxes/1?mail=connected") {
		t.Fatal(to)
	}
	if to := ada.get(back, 303).to; !strings.HasSuffix(to, "?mail=late") {
		t.Error("a second time:", to)
	}
	round()
	if got := fmt.Sprint(subjects()); got != "[Letter a Letter b Letter c Letter d Letter e]" {
		t.Fatal("read:", got, box())
	}
	if box()["problem"] != nil || !strings.HasPrefix(argString(box(), "seen"), signedMark+" ") {
		t.Error(box())
	}
	for _, y := range p.a.state.all("talks") {
		if want := y["name"] != "Letter a"; y["unread"] != want {
			t.Error("read or not:", y)
		}
	}
	// A round without news reads no email again, and one with news only that.
	x.asked = nil
	version := box()["version"]
	round()
	if len(x.asked) > 6 || box()["version"] != version {
		t.Error("a quiet round:", x.asked)
	}
	x.put("inbox", "f", now.Add(time.Minute), false, standLetter("f", "Letter f", now, ""))
	round()
	if len(subjects()) != 6 {
		t.Error("news:", subjects())
	}
	// A server that starts again knows where it was.
	p.a.signedMail.folders = nil
	count := len(p.a.state.all("emails"))
	round()
	if len(p.a.state.all("emails")) != count {
		t.Error("emails came twice")
	}
	// Nothing leaves from it, not even by the mail server.
	if _, e := p.emails([]string{"do", "send", "about", "talks/1", "to", "zoe@acme.example", "subject", "Hello", "body", "Hi"}); e != nil {
		t.Fatal(e)
	}
	p.later(time.Hour)
	for range 5 {
		p.a.mailNext(ctx, p.a.now())
	}
	list := p.a.state.all("emails")
	if y := list[len(list)-1]; y["status"] != mailKept || y["detail"] != mailOnlyRead {
		t.Error("an email from a mailbox that is only read:", y)
	}
	for _, call := range x.asked {
		if !strings.HasPrefix(call, "GET ") {
			t.Error("this is more than reading:", call)
		}
	}
	// What gives access stands nowhere in the open.
	p.closed(t, x)
	// The provider ends it.
	clear(x.lasting)
	clear(x.passes)
	round()
	if !strings.Contains(argString(box(), "problem"), "Sign in again") {
		t.Error("an ended sign-in:", box())
	}
	calls := len(x.asked)
	round()
	if len(x.asked) != calls {
		t.Error("it goes on asking after the end")
	}
	x.connects(ada, maker, "connected", "box", "1", "days", "3")
	round()
	if box()["problem"] != nil || len(p.a.state.all("emails")) != count+1 {
		t.Error("signed in again:", box())
	}
	// A new address of the mailbox needs a sign-in of its own.
	p.a.state.find("boxes", 1)["address"] = "other@us.example"
	round()
	if !strings.Contains(argString(box(), "problem"), "address of this mailbox changed") {
		t.Error("another address:", box())
	}
	p.a.state.find("boxes", 1)["address"] = "ada@us.example"
	round()
	// Disconnecting ends it on both sides, and what was read stays.
	want := "left-microsoft"
	if maker == "google" {
		want = "withdrawn"
	}
	if to := ada.post("/api/mailbox/"+maker, 303, "do", "disconnect", "box", "1").to; !strings.HasSuffix(to, "/boxes/1?mail="+want) {
		t.Error(to)
	}
	if maker == "google" && len(x.revoked) != 1 {
		t.Error("not withdrawn:", x.revoked)
	}
	if b, _ := p.a.mailBook(); len(b.Boxes) != 0 || box()["seen"] != nil || len(subjects()) != 6 {
		t.Error("after disconnecting:", b.Boxes, box())
	}
}

// closed looks for codes and passes wherever people or files could show them.
func (p *porch) closed(t *testing.T, x *makerStandIn) {
	t.Helper()
	words := []string{"secret-of-us"}
	for k := range x.lasting {
		words = append(words, k+`"`, k+"&")
	}
	for k := range x.passes {
		words = append(words, k+`"`)
	}
	b, _ := p.a.mailBook()
	raw := string(encode(b))
	if p.file != "" {
		one, _ := os.ReadFile(p.file)
		two, _ := os.ReadFile(filepath.Join(filepath.Dir(p.file), "mailboxes.json"))
		if len(two) == 0 {
			t.Error("nothing was saved")
		}
		raw += string(one) + string(two)
		if info, e := os.Stat(filepath.Join(filepath.Dir(p.file), "mailboxes.json")); e != nil || info.Mode().Perm() != 0o600 {
			t.Error("others can read the file:", info.Mode())
		}
	}
	for _, w := range words {
		if strings.Contains(raw, w) {
			t.Errorf("%s is saved in the open", w)
		}
	}
}

// What a person or a provider does differently on the way.
func TestMailboxSignInRefused(t *testing.T) {
	x := newMaker(t)
	p, ada, ben := mailPorch(t, x, nil)
	x.app(ada, "google")
	none := func(what string) {
		t.Helper()
		if b, _ := p.a.mailBook(); len(b.Boxes) != 0 {
			t.Error(what, "connected it")
		}
	}
	form := []string{"box", "1", "days", "3"}
	x.address = "somebody@else.example"
	x.connects(ada, "google", "other", form...)
	none("another account")
	if len(x.revoked) != 1 {
		t.Error("the access of another account stays:", x.revoked)
	}
	x.address = "Ada@US.example"
	x.scope = "openid"
	x.connects(ada, "google", "partly", form...)
	none("a part of the rights")
	x.scope = ""
	q, _ := url.Parse(x.leaves(ada, "google", form...))
	v := q.Query()
	v.Del("code")
	v.Set("error", "access_denied")
	if to := ada.get(q.Path+"?"+v.Encode(), 303).to; !strings.HasSuffix(to, "?mail=declined") {
		t.Error(to)
	}
	none("a no")
	x.breaks(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/gmail/v1/users/me/profile" {
			w.WriteHeader(403)
			io.WriteString(w, `{"error":{"code":403,"status":"PERMISSION_DENIED","message":"private words","errors":[{"reason":"accessNotConfigured"}]}}`)
			return true
		}
		return false
	})
	x.connects(ada, "google", "off", form...)
	none("a service that is off")
	x.breaks(nil)
	// The state of one browser does not fit another one, and a word that
	// nobody gave leads nowhere.
	back := x.leaves(ada, "google", form...)
	adas := ada.cookies
	ada.cookies = map[string]string{}
	for k, v := range adas {
		if !strings.HasSuffix(k, mailSignCookie) {
			ada.cookies[k] = v
		}
	}
	if to := ada.get(back, 303).to; !strings.HasSuffix(to, "?mail=late") {
		t.Error("without the cookie:", to)
	}
	none("a stranger")
	// Coming back a second time leads nowhere either, also with the cookie.
	back = x.leaves(ada, "google", form...)
	adas = maps.Clone(ada.cookies)
	if to := ada.get(back+"&error=access_denied", 303).to; strings.HasSuffix(to, "?mail=late") {
		t.Error("the first time:", to)
	}
	ada.cookies = adas
	if to := ada.get(back, 303).to; !strings.HasSuffix(to, "?mail=late") {
		t.Error("the second time:", to)
	}
	none("the second time")
	ada.get("/api/mailbox/google?code=x&state=other.x", 303)
	ada.get("/api/mailbox/google", 303)
	if w := p.guest("10.0.0.7").do("GET", back, nil); w.code == 200 {
		t.Error("somebody without a sign-in:", w.code)
	}
	ada.header["Origin"] = "https://evil.example"
	ada.post("/api/mailbox/google", 403, append([]string{"do", "start"}, form...)...)
	delete(ada.header, "Origin")

	// The team mailbox: whoever signed in has to stay in it.
	x.address = "sales@us.example"
	x.put("inbox", "one", p.clock().Add(-time.Hour), false, standLetter("one", "For the team", p.clock(), ""))
	x.connects(ben, "google", "connected", "box", "3", "days", "1")
	p.a.collectSigned(context.Background(), 3)
	if len(p.a.state.all("talks")) != 1 {
		t.Fatal(p.a.state.find("boxes", 3))
	}
	ada.post("/app/access", 200, "do", "stop", "person", p.id("ben@us.example"))
	x.asked = nil
	p.a.collectSigned(context.Background(), 3)
	if len(x.asked) != 0 || !strings.Contains(argString(p.a.state.find("boxes", 3), "problem"), "no longer in this mailbox") {
		t.Error("read for somebody who left:", x.asked, p.a.state.find("boxes", 3))
	}
	// Taking the application away ends all of it.
	ada.post("/api/mailbox/google", 303, "do", "forget")
	if b, _ := p.a.mailBook(); len(b.Apps)+len(b.Boxes) != 0 {
		t.Error("still there:", b)
	}
	// What cannot be a secret is refused before anything is kept.
	for _, secret := range []string{"", "two words", "a\nb", strings.Repeat("a", 5000)} {
		if w := ada.do("POST", "/api/mailbox/google", twos([]string{"do", "app", "client", "client-of-us", "secret", secret})); w.code != 422 {
			t.Errorf("%.20q: %d to %s", secret, w.code, w.to)
		}
	}
	if b, _ := p.a.mailBook(); len(b.Apps) != 0 {
		t.Error("kept:", b)
	}
}

// emails writes an email in a turn of its own, the way a request does, so that the
// work in the background never saves at the same moment.
func (p *porch) emails(pairs []string) (Row, error) {
	done, e := p.a.beginDecision()
	if e != nil {
		return nil, e
	}
	defer done()
	return p.a.as(Identity{User: 1, Role: "admin"}).email(twos(pairs))
}

// With the right to send, emails leave through the provider, and the copy it
// keeps does not come back as another one.
func TestMailboxSignInSendsGoogle(t *testing.T)    { mailboxSignInSends(t, "google") }
func TestMailboxSignInSendsMicrosoft(t *testing.T) { mailboxSignInSends(t, "microsoft") }
func mailboxSignInSends(t *testing.T, maker string) {
	x := newMaker(t)
	p, ada, _ := mailPorch(t, x, nil)
	ctx := context.Background()
	x.app(ada, maker)
	x.put("inbox", "a", p.clock().Add(-time.Hour), false, standLetter("a", "Letter a", p.clock(), ""))
	x.connects(ada, maker, "connected", "box", "1", "days", "1", "send", "true")
	p.a.collectSigned(ctx, 1)
	writes := func() Row {
		t.Helper()
		if _, e := p.emails([]string{"do", "send", "about", "talks/1", "to", "zoe@acme.example", "subject", "Re: Letter a", "body", "Hi"}); e != nil {
			t.Fatal(e)
		}
		p.later(time.Minute)
		p.a.mailNext(ctx, p.a.now())
		list := p.a.state.all("emails")
		return list[len(list)-1]
	}
	// Meanwhile the pass went out of date, so it takes a new one.
	clear(x.passes)
	if y := writes(); y["status"] != mailSent {
		t.Fatal(y)
	}
	if len(x.mails["sent"]) != 1 || !strings.Contains(x.mails["sent"][0].raw, "\r\nTo: zoe@acme.example\r\n") || !strings.Contains(x.mails["sent"][0].raw, "From: \"Ada Lin\" <ada@us.example>") {
		t.Fatal(x.mails["sent"])
	}
	// The provider gives it another name.
	m := &x.mails["sent"][0]
	m.raw = strings.Replace(m.raw, "\r\nMessage-ID: <", "\r\nMessage-ID: <other-", 1)
	count := len(p.a.state.all("emails"))
	p.a.collectSigned(ctx, 1)
	list := p.a.state.all("emails")
	if len(list) != count || !strings.HasPrefix(argString(list[count-1], "key"), "other-") {
		t.Error("the copy counts twice:", len(list), list[len(list)-1])
	}
	// A line that breaks after the email went out never sends it twice.
	x.breaks(func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == "POST" && r.URL.Path != "/tokens" {
			panic(http.ErrAbortHandler)
		}
		return false
	})
	if y := writes(); y["status"] != mailFailed || !strings.Contains(argString(y, "detail"), "may have arrived") {
		t.Error("a broken line:", y)
	}
	x.breaks(nil)
	// Who chooses only to read and turns back halfway sends nothing either, also
	// not by the mail server.
	x.leaves(ada, maker, "box", "1", "days", "1")
	if y := writes(); y["status"] != mailKept || y["detail"] != mailOnlyRead {
		t.Error("it left after all:", y)
	}
	if b, _ := p.a.mailBook(); b.Boxes[1].Send || !b.Boxes[1].Able {
		t.Error("it still sends:", b.Boxes[1])
	}
	x.connects(ada, maker, "connected", "box", "1", "days", "1")
	if b, _ := p.a.mailBook(); b.Boxes[1].Send || b.Boxes[1].Able {
		t.Error("it still sends:", b.Boxes[1])
	}
}

// Nothing is missed without a word: not between two sign-ins, not behind an
// email with an odd time, and not what comes back to the inbox later.
func TestMailboxSignInMisses(t *testing.T) {
	x := newMaker(t)
	p, ada, ben := mailPorch(t, x, nil)
	ctx := context.Background()
	for _, maker := range []string{"google", "microsoft"} {
		x.app(ada, maker)
	}
	names := func() string {
		var out []string
		for _, y := range p.a.state.all("emails") {
			out = append(out, argString(y, "subject"))
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	round := func() Row {
		t.Helper()
		p.a.signedMail.read = time.Time{}
		if e := p.a.collectSigned(ctx, 1); e != nil {
			t.Log(e)
		}
		return p.a.state.find("boxes", 1)
	}
	put := func(id string, ago time.Duration) {
		at := p.clock().Add(-ago)
		x.put("inbox", id, at, true, standLetter(id, id, at, ""))
	}
	for _, maker := range []string{"google", "microsoft"} {
		start := names()
		news := func(want string) {
			t.Helper()
			if got := strings.TrimSpace(strings.Replace(names(), start, "", 1)); got != want {
				t.Errorf("%s: %q came in, wanted %q", maker, got, want)
			}
		}
		clear(x.mails)
		start = names()
		m := maker[:1]
		x.connects(ada, maker, "connected", "box", "1", "days", "3")
		put(m+"a", time.Hour)
		put(m+"z-later", -90*24*time.Hour)
		round()
		news(m + "a " + m + "z-later")
		// One with a time to come hides nothing.
		p.later(3 * time.Hour)
		put(m+"b", 0)
		round()
		news(m + "a " + m + "b " + m + "z-later")
		// What comes back to the inbox has its old time.
		put(m+"c", 30*time.Hour)
		round()
		for _, st := range p.a.signedMail.folders {
			st.wide = time.Time{}
		}
		round()
		news(m + "a " + m + "b " + m + "c " + m + "z-later")
		// It ends, and somebody signs in again after ten days.
		clear(x.lasting)
		clear(x.passes)
		round()
		p.later(5 * 24 * time.Hour)
		put(m+"d", 0)
		p.later(5 * 24 * time.Hour)
		ada, ben = p.signed("10.0.0.1", "boss@example.com", testWords), p.signed("10.0.0.2", "ben@us.example", testWords)
		x.connects(ada, maker, "connected", "box", "1", "days", "3")
		round()
		news(m + "a " + m + "b " + m + "c " + m + "d " + m + "z-later")
		// One email that the provider keeps back holds up no other.
		put(m+"e", 2*time.Minute)
		put(m+"f", time.Minute)
		x.breaks(func(w http.ResponseWriter, r *http.Request) bool {
			if strings.HasPrefix(strings.TrimSuffix(r.URL.Path, "/$value"), "/gmail/v1/users/me/messages/"+m+"e") || strings.Contains(r.URL.Path, "/me/messages/"+m+"e") {
				w.WriteHeader(403)
				return true
			}
			return false
		})
		if y := round(); !strings.Contains(argString(y, "problem"), "(1) could not be taken in") {
			t.Error("nothing says so:", y)
		}
		news(m + "a " + m + "b " + m + "c " + m + "d " + m + "f " + m + "z-later")
		x.breaks(nil)
		if y := round(); y["problem"] != nil {
			t.Error(y)
		}
		news(m + "a " + m + "b " + m + "c " + m + "d " + m + "e " + m + "f " + m + "z-later")
		// A provider that asks for patience gets it.
		x.breaks(func(w http.ResponseWriter, r *http.Request) bool {
			w.Header().Set("Retry-After", "600")
			w.WriteHeader(503)
			return true
		})
		x.asked = nil
		if y := round(); !strings.Contains(argString(y, "problem"), "asks to wait") {
			t.Error(y)
		}
		x.breaks(nil)
		round()
		if len(x.asked) != 0 {
			t.Error("it does not wait:", x.asked)
		}
		// A server that stops says nothing is wrong.
		p.a.signedMail.rests = nil
		round()
		gone, stop := context.WithCancel(ctx)
		x.breaks(func(http.ResponseWriter, *http.Request) bool { stop(); time.Sleep(50 * time.Millisecond); return false })
		p.a.collectSigned(gone, 1)
		x.breaks(nil)
		if y := p.a.state.find("boxes", 1); y["problem"] != nil {
			t.Error("a false alarm:", y)
		}
		ada.post("/api/mailbox/"+maker, 303, "do", "disconnect", "box", "1")
	}

	// A sign-in that fails for one mailbox leaves the other one alone.
	x.connects(ada, "google", "connected", "box", "1", "days", "3")
	x.revoked = nil
	x.address, x.scope = "sales@us.example", "openid"
	x.fault = func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/profile") {
			w.WriteHeader(403)
			return true
		}
		return false
	}
	x.connects(ben, "google", "partly", "box", "3", "days", "1")
	x.breaks(nil)
	if len(x.revoked) != 0 {
		t.Error("another mailbox ended")
	}
	x.scope = ""
	// The key of a program with the same person keeps nothing open, and the
	// access goes at the provider too.
	x.connects(ben, "google", "connected", "box", "3", "days", "1")
	p.tx(func(t accountTx) error {
		y := *p.a.door.list()[1]
		y.ID, y.Login, y.Program = 0, "scanner", true
		return t.save(&y)
	})
	ada.post("/app/access", 200, "do", "stop", "person", p.id("ben@us.example"))
	x.asked = nil
	p.a.signedMail.read = time.Time{}
	if e := p.a.collectSigned(ctx, 3); e != nil {
		t.Fatal(e)
	}
	if b, _ := p.a.mailBook(); len(x.asked) != 0 || len(x.revoked) != 1 || b.Boxes[3].Token != "" || !b.Boxes[3].Left {
		t.Error("it stays open:", x.asked, x.revoked, b.Boxes[3])
	}
}

// Two servers share a mailbox: one that cannot reach the provider leaves it to
// the other, and a new privacy key on one ends nothing on the other.
func TestMailboxSignInTwoServers(t *testing.T) {
	if os.Getenv("BK_ACCOUNTS_TEST_DATABASE") == "" {
		t.Skip("requires disposable postgres")
	}
	x := newMaker(t)
	keys := t.TempDir()
	os.Chmod(keys, 0o700)
	p, ada, _ := mailPorch(t, x, func(o *Options) { o.KeyDirectory = keys })
	ctx := context.Background()
	x.app(ada, "microsoft")
	x.connects(ada, "microsoft", "connected", "box", "1", "days", "3")
	o := p.o
	o.MailAddresses = map[string]string{"microsoft": "http://127.0.0.1:1"}
	other, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	defer other.Close()
	other.stopSigned()
	<-other.signedDone
	other.collectSigned(ctx, 1)
	x.put("inbox", "a", p.clock().Add(-time.Hour), true, standLetter("a", "Letter a", p.clock(), ""))
	if e := p.a.collectSigned(ctx, 1); e != nil {
		t.Fatal(e)
	}
	count := func(want int) {
		t.Helper()
		p.a.looks(func(*post) {})
		if got := len(p.a.state.all("emails")); got != want {
			t.Errorf("%d emails, wanted %d: %v", got, want, p.a.state.find("boxes", 1))
		}
	}
	count(1)
	// The other server changes the key while this one waits for the provider.
	turned := false
	x.breaks(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/tokens" && !turned {
			turned = true
			done, e := other.beginDecision()
			if e == nil {
				e = other.rotate(ctx, p.clock())
				done()
			}
			if e != nil {
				t.Error(e)
			}
		}
		return false
	})
	x.mu.Lock()
	clear(x.passes)
	x.mu.Unlock()
	for i, id := range []string{"b", "c"} {
		x.put("inbox", id, p.clock().Add(time.Duration(i-5)*time.Minute), true, standLetter(id, "Letter "+id, p.clock(), ""))
		if e := p.a.collectSigned(ctx, 1); e != nil {
			t.Fatal(e)
		}
		count(i + 2)
		x.mu.Lock()
		clear(x.passes)
		x.mu.Unlock()
	}
	if !turned {
		t.Error("the key did not change")
	}
	if b, _ := p.a.mailBook(); b.Boxes[1].Ended {
		t.Error("the new key ended the sign-in")
	}
	x.app(ada, "google")
}

// Two servers need a new pass at the same moment, and the provider ends a sign-in
// that comes twice. One of them renews it, and the other goes on with that.
func TestMailboxSignInRenewedAtOnce(t *testing.T) {
	if os.Getenv("BK_ACCOUNTS_TEST_DATABASE") == "" {
		t.Skip("requires disposable postgres")
	}
	x := newMaker(t)
	p, ada, _ := mailPorch(t, x, nil)
	x.app(ada, "microsoft")
	x.connects(ada, "microsoft", "connected", "box", "1", "days", "3")
	other, e := Open(p.o)
	if e != nil {
		t.Fatal(e)
	}
	defer other.Close()
	other.stopSigned()
	<-other.signedDone
	servers := []*Engine{p.a, other}
	of := func(a *Engine) *mailAccess {
		b, e := a.mailBook()
		if e != nil || b.Boxes[1] == nil {
			t.Fatal(e)
		}
		return b.Boxes[1]
	}
	x.breaks(func(_ http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/tokens" {
			time.Sleep(100 * time.Millisecond)
		}
		return false
	})
	for range 5 {
		var all sync.WaitGroup
		for _, a := range servers {
			a.signedMail.work.Lock()
			clear(a.signedMail.passes)
			a.signedMail.work.Unlock()
			access := of(a)
			all.Go(func() {
				if _, e := a.mailToken(t.Context(), 1, access, ""); e != nil {
					t.Error(e)
				}
			})
		}
		all.Wait()
	}
	p.a.signedMail.mu.Lock()
	p.a.signedMail.read = time.Time{}
	p.a.signedMail.mu.Unlock()
	if y := of(p.a); y.Ended || !y.Renewing.IsZero() {
		t.Fatal("it ended, or is still being renewed: ", y.Ended, y.Renewing)
	}

	// A server that stopped halfway keeps it from the others for a short time.
	if e = p.a.changeMailBook(func(b *mailBook, _ *Engine) error {
		b.Boxes[1].Renewing = time.Now().Add(700 * time.Millisecond)
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	soon, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	access := of(other)
	other.signedMail.work.Lock()
	clear(other.signedMail.passes)
	other.signedMail.work.Unlock()
	if _, e = other.mailToken(soon, 1, access, ""); e == nil {
		t.Fatal("it does not wait for the other server")
	}
	if _, e = other.mailToken(t.Context(), 1, access, ""); e != nil {
		t.Fatal("it is kept away for good: ", e)
	}
}

// The days that somebody chose hold, also after more days before, and what the
// provider does not hand over is tried again, however old it is.
func TestMailboxSignInDaysGoogle(t *testing.T)    { mailboxDays(t, "google") }
func TestMailboxSignInDaysMicrosoft(t *testing.T) { mailboxDays(t, "microsoft") }
func mailboxDays(t *testing.T, maker string) {
	x := newMaker(t)
	p, ada, _ := mailPorch(t, x, nil)
	x.app(ada, maker)
	day := 24 * time.Hour
	round := func() Row {
		p.a.signedMail.read = time.Time{}
		for _, st := range p.a.signedMail.folders {
			st.wide = time.Time{}
		}
		p.a.collectSigned(context.Background(), 1)
		return p.a.state.find("boxes", 1)
	}
	has := func(want string) {
		t.Helper()
		var out []string
		for _, y := range p.a.state.all("emails") {
			out = append(out, argString(y, "subject"))
		}
		slices.Sort(out)
		if got := strings.Join(out, " "); got != want {
			t.Errorf("%s: %q came in, wanted %q", maker, got, want)
		}
	}
	put := func(folder, id string, ago time.Duration) {
		at := p.clock().Add(-ago)
		x.put(folder, id, at, true, standLetter(id, id, at, ""))
	}
	put("inbox", "new", time.Hour)
	put("inbox", "old", 5*day)
	put("sent", "older", 40*day)
	// A mistake that somebody corrects at once.
	x.connects(ada, maker, "connected", "box", "1", "days", "90")
	x.connects(ada, maker, "connected", "box", "1", "days", "1")
	round()
	has("new")
	// Nothing was sent, so that folder still stands at its start.
	x.mu.Lock()
	x.mails["sent"] = nil
	x.mu.Unlock()
	x.connects(ada, maker, "connected", "box", "1", "days", "90")
	x.mu.Lock()
	x.mails["inbox"] = nil
	x.mu.Unlock()
	round()
	put("inbox", "old", 5*day)
	put("sent", "older", 40*day)
	x.connects(ada, maker, "connected", "box", "1", "days", "1")
	round()
	has("new")

	// One of twenty days fails for a long time, and then does not.
	down := func(ids ...string) {
		x.breaks(func(w http.ResponseWriter, r *http.Request) bool {
			for _, id := range ids {
				if strings.HasSuffix(strings.TrimSuffix(r.URL.Path, "/$value"), "/messages/"+id) {
					w.WriteHeader(500)
					return true
				}
			}
			return false
		})
	}
	x.mu.Lock()
	clear(x.mails)
	x.mu.Unlock()
	put("inbox", "slow", 20*day)
	put("inbox", "swift", time.Hour)
	down("slow")
	x.connects(ada, maker, "connected", "box", "1", "days", "30")
	for range mostMailTries + 5 {
		round()
	}
	has("new swift")
	if y := round(); !strings.Contains(argString(y, "problem"), "(1) could not be taken in") {
		t.Error("the warning went away:", y)
	}
	// A server that starts again knows it too.
	p.a.signedMail.folders = nil
	x.breaks(nil)
	if y := round(); y["problem"] != nil {
		t.Error(y)
	}
	has("new slow swift")
	if b, _ := p.a.mailBook(); len(b.Boxes[1].Later) != 0 {
		t.Error("it is still noted:", b.Boxes[1].Later)
	}

	// Three that fail keep nothing out that came back to the inbox.
	for _, id := range []string{"f1", "f2", "f3"} {
		put("inbox", id, time.Minute)
	}
	down("f1", "f2", "f3")
	round()
	put("inbox", "back", 3*day)
	round()
	has("back new slow swift")
	// What fails for a week is left out.
	for range mostMailTries {
		round()
	}
	p.later(8 * day)
	p.a.signedMail.folders = nil
	round()
	round()
	if b, _ := p.a.mailBook(); len(b.Boxes[1].Later) != 0 {
		t.Error("it goes on for ever:", b.Boxes[1].Later)
	}
}

// What a sign-in still owed goes along to the next one, and what somebody threw
// away meanwhile does not come in.
func TestMailboxSignInOwesGoogle(t *testing.T)    { mailboxOwes(t, "google") }
func TestMailboxSignInOwesMicrosoft(t *testing.T) { mailboxOwes(t, "microsoft") }
func mailboxOwes(t *testing.T, maker string) {
	x := newMaker(t)
	p, ada, _ := mailPorch(t, x, nil)
	x.app(ada, maker)
	day := 24 * time.Hour
	round := func() Row {
		p.a.signedMail.read = time.Time{}
		for _, st := range p.a.signedMail.folders {
			st.wide = time.Time{}
		}
		p.a.collectSigned(context.Background(), 1)
		return p.a.state.find("boxes", 1)
	}
	has := func(want string) {
		t.Helper()
		var out []string
		for _, y := range p.a.state.all("emails") {
			out = append(out, argString(y, "subject"))
		}
		slices.Sort(out)
		if got := strings.Join(out, " "); got != want {
			t.Errorf("%q came in, wanted %q", got, want)
		}
	}
	put := func(folder, id string, ago time.Duration) {
		at := p.clock().Add(-ago)
		x.put(folder, id, at, true, standLetter(id, id, at, ""))
	}
	ends := func() {
		x.mu.Lock()
		clear(x.lasting)
		clear(x.passes)
		x.mu.Unlock()
		round()
	}
	joins := func(days string) {
		ada = p.signed("10.0.0.1", "boss@example.com", testWords)
		x.connects(ada, maker, "connected", "box", "1", "days", days)
	}
	joins("1")
	round()
	want := []string{}
	// Twice in a row, with as many days, fewer or more.
	for i, days := range []string{"1", "3", "1"} {
		ends()
		p.later(10 * day)
		id := fmt.Sprint("between", i)
		put("inbox", id, 6*day)
		joins([]string{"1", "1", "3"}[i])
		joins(days)
		round()
		want = append(want, id)
		has(strings.Join(want, " "))
	}

	// One that failed ten times goes along as well.
	down := func(id string) {
		x.breaks(func(w http.ResponseWriter, r *http.Request) bool {
			if id != "" && strings.HasSuffix(strings.TrimSuffix(r.URL.Path, "/$value"), "/messages/"+id) {
				w.WriteHeader(500)
				return true
			}
			return false
		})
	}
	fails := func(id string) {
		t.Helper()
		put("inbox", id, time.Minute)
		put("inbox", id+"-next", 0)
		down(id)
		for range mostMailTries + 2 {
			round()
		}
		want = append(want, id+"-next")
		has(strings.Join(want, " "))
		if b, _ := p.a.mailBook(); len(b.Boxes[1].Later) != 1 {
			t.Fatal("it is not noted:", b.Boxes[1].Later)
		}
	}
	fails("c-slow")
	ends()
	p.later(3 * day)
	down("")
	joins("1")
	round()
	want = append(want[:len(want)-1], "c-slow", "c-slow-next")
	has(strings.Join(want, " "))

	// Somebody throws one away before it could be read.
	fails("d-gone")
	x.mu.Lock()
	for i, m := range x.mails["inbox"] {
		if m.id == "d-gone" {
			x.mails["inbox"] = slices.Delete(x.mails["inbox"], i, i+1)
			x.mails["trash"] = append(x.mails["trash"], m)
			break
		}
	}
	x.mu.Unlock()
	down("")
	if y := round(); y["problem"] != nil {
		t.Error(y)
	}
	has(strings.Join(want, " "))
	if b, _ := p.a.mailBook(); len(b.Boxes[1].Later) != 0 {
		t.Error("it is still noted:", b.Boxes[1].Later)
	}
}

// Somebody signs in again and again, with other days each time. Each step says
// what happens before it, and which emails are there after it.
func TestMailboxSignInAgainGoogle(t *testing.T)    { mailboxAgain(t, "google") }
func TestMailboxSignInAgainMicrosoft(t *testing.T) { mailboxAgain(t, "microsoft") }
func mailboxAgain(t *testing.T, maker string) {
	day := 24 * time.Hour
	start := time.Now().UTC().Truncate(time.Second)
	at := func(days int) time.Time { return start.Add(time.Duration(days) * day) }
	mail := func(days int) *mailAccess {
		return &mailAccess{Provider: maker, Address: "ada@us.example", Days: days}
	}
	// chain signs in at each step and says from when the inbox is read then. A
	// step is the day, the days that somebody chose, how far the one before had
	// read, and whether it had ended.
	type step struct {
		on, days, read int
		ended          bool
	}
	const nothing = -1000
	chain := func(want int, steps ...step) {
		t.Helper()
		var x *mailAccess
		for _, s := range steps {
			y := mail(s.days)
			y.At, y.From = at(s.on), at(s.on-s.days)
			if x != nil {
				seen := ""
				if s.read != nothing {
					seen = x.mark([2]int64{at(s.read).Unix(), at(s.read).Unix()})
				}
				x.Ended = s.ended
				y.follows(x, seen)
			}
			x = y
		}
		if got := x.places("")[0]; got != at(want).Unix() {
			t.Errorf("%v: it reads from day %v, wanted %d", steps, time.Unix(got, 0).Sub(start).Hours()/24, want)
		}
	}
	// Fewer days hold at once, also after the many were chosen twice.
	chain(-1, step{0, 90, 0, false}, step{0, 1, nothing, false})
	chain(-1, step{0, 90, 0, false}, step{0, 90, nothing, false}, step{0, 1, nothing, false})
	chain(4, step{0, 90, 0, false}, step{5, 1, nothing, false})
	// As many days go on where it was.
	chain(-1, step{0, 1, 0, false}, step{5, 1, nothing, false})
	chain(3, step{0, 1, 0, false}, step{5, 1, 3, false})
	// So do more days, and they start earlier.
	chain(-9, step{0, 1, 0, false}, step{5, 14, 4, false})
	// What came in after one had ended stays owed, whatever follows.
	chain(0, step{0, 1, 0, false}, step{10, 1, 0, true})
	chain(0, step{0, 1, 0, false}, step{10, 1, 0, true}, step{10, 1, nothing, false})
	chain(0, step{0, 1, 0, false}, step{10, 3, 0, true}, step{10, 1, nothing, false})
	chain(0, step{0, 1, 0, false}, step{10, 90, 0, true}, step{10, 1, nothing, false})
	chain(0, step{0, 1, 0, false}, step{10, 14, 0, true}, step{10, 90, nothing, false}, step{10, 1, nothing, false})
	chain(0, step{0, 1, 0, false}, step{10, 1, 0, true}, step{12, 1, nothing, true}, step{12, 1, nothing, false})
	// When many days had ended before they were read, fewer hold from the moment
	// that one began.
	chain(0, step{0, 90, 0, false}, step{10, 1, nothing, true})
	chain(0, step{0, 90, 0, false}, step{10, 90, nothing, true}, step{10, 1, nothing, false})
	// Read past it, and nothing is owed any more.
	chain(29, step{0, 1, 0, false}, step{10, 1, 0, true}, step{30, 1, 29, false})
	chain(29, step{0, 1, 0, false}, step{10, 3, 0, true}, step{30, 1, 11, false})

	// The provider fails for days, and somebody signs in again because of it.
	x := newMaker(t)
	p, ada, _ := mailPorch(t, x, nil)
	x.app(ada, maker)
	round := func() Row {
		p.a.signedMail.read = time.Time{}
		for _, st := range p.a.signedMail.folders {
			st.wide = time.Time{}
		}
		p.a.collectSigned(context.Background(), 1)
		return p.a.state.find("boxes", 1)
	}
	has := func(want string) {
		t.Helper()
		var out []string
		for _, y := range p.a.state.all("emails") {
			out = append(out, argString(y, "subject"))
		}
		slices.Sort(out)
		if got := strings.Join(out, " "); got != want {
			t.Errorf("%q came in, wanted %q", got, want)
		}
	}
	put := func(folder, id string, ago time.Duration) {
		at := p.clock().Add(-ago)
		x.put(folder, id, at, true, standLetter(id, id, at, ""))
	}
	down := func(id string) {
		x.breaks(func(w http.ResponseWriter, r *http.Request) bool {
			if id != "" && (id == "all" && r.URL.Path != "/tokens" && !strings.HasSuffix(r.URL.Path, "/profile") && r.URL.Path != "/v1.0/me" || strings.HasSuffix(strings.TrimSuffix(r.URL.Path, "/$value"), "/messages/"+id)) {
				w.WriteHeader(500)
				return true
			}
			return false
		})
	}
	joins := func() {
		ada = p.signed("10.0.0.1", "boss@example.com", testWords)
		x.connects(ada, maker, "connected", "box", "1", "days", "1")
	}
	joins()
	round()
	down("all")
	p.later(5 * day)
	put("inbox", "a-dark", 3*day)
	round()
	joins()
	down("")
	round()
	has("a-dark")

	// One that failed ten times goes along when somebody signs in twice.
	noted := func(id string) {
		t.Helper()
		put("inbox", id, time.Minute)
		put("inbox", id+"-next", 0)
		down(id)
		for range mostMailTries + 2 {
			round()
		}
		if b, _ := p.a.mailBook(); len(b.Boxes[1].Later) != 1 {
			t.Fatal("it is not noted:", b.Boxes[1].Later)
		}
	}
	noted("b-slow")
	p.later(3 * day)
	joins()
	joins()
	down("")
	round()
	has("a-dark b-slow b-slow-next")

	// One that is thrown away and put back comes in after all.
	noted("c-back")
	moves := func(from, to string) {
		x.mu.Lock()
		defer x.mu.Unlock()
		for i, m := range x.mails[from] {
			if m.id == "c-back" {
				x.mails[from] = slices.Delete(x.mails[from], i, i+1)
				x.mails[to] = append(x.mails[to], m)
				slices.SortStableFunc(x.mails[to], func(a, b standMail) int { return a.at.Compare(b.at) })
				return
			}
		}
		t.Error("it is not in", from)
	}
	moves("inbox", "trash")
	down("")
	round()
	has("a-dark b-slow b-slow-next c-back-next")
	moves("trash", "inbox")
	round()
	has("a-dark b-slow b-slow-next c-back c-back-next")

	// One that was noted goes along too when that sign-in has ended, and somebody
	// chooses fewer days then. So does one that arrives with an older date.
	signs := func(days string) {
		ada = p.signed("10.0.0.1", "boss@example.com", testWords)
		x.connects(ada, maker, "connected", "box", "1", "days", days)
	}
	all := func(more ...string) string {
		out := append([]string{"a-dark", "b-slow", "b-slow-next", "c-back", "c-back-next"}, more...)
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	signs("3")
	round()
	p.later(4 * day)
	noted("e-noted")
	p.later(2 * day)
	put("inbox", "e-last", 0)
	round()
	if b, e := p.a.mailBook(); e != nil {
		t.Fatal(e)
	} else if e = p.a.endAccess(1, b.Boxes[1]); e != nil {
		t.Fatal(e)
	}
	put("inbox", "e-older", 10*time.Minute)
	p.later(3 * day)
	down("")
	signs("1")
	round()
	has(all("e-last", "e-noted", "e-noted-next", "e-older"))
	p.later(6 * day)
	round()
	signs("1")
	round()
	put("inbox", "f-spam", 4*day)
	round()
	has(all("e-last", "e-noted", "e-noted-next", "e-older", "f-spam"))
	// Fewer days hold again when it still works.
	signs("3")
	round()
	signs("1")
	put("inbox", "g-before", 2*day)
	round()
	has(all("e-last", "e-noted", "e-noted-next", "e-older", "f-spam"))

	// A folder that cannot be found says nothing about the email.
	if maker == "microsoft" {
		noted("d-far")
		x.mu.Lock()
		x.mails["inbox"] = nil
		at := p.clock().Add(-time.Minute)
		x.mails["trash"] = append(x.mails["trash"], standMail{"d-far", at, true, standLetter("d-far", "d-far", at, "")})
		x.mu.Unlock()
		x.breaks(func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Query().Get("$select") == "id" {
				w.WriteHeader(404)
				return true
			}
			return false
		})
		round()
		if b, _ := p.a.mailBook(); len(b.Boxes[1].Later) != 1 {
			t.Error("it was given up:", b.Boxes[1].Later)
		}
	}
}

// Who gives up the right to send and then turns back is told that nothing leaves
// any more.
func TestMailboxSignInLess(t *testing.T) {
	x := newMaker(t)
	_, ada, _ := mailPorch(t, x, nil)
	x.app(ada, "google")
	x.connects(ada, "google", "connected", "box", "1", "days", "3", "send", "true")
	to := x.leaves(ada, "google", "box", "1", "days", "3")
	u, e := url.Parse(to)
	if e != nil {
		t.Fatal(e)
	}
	q := u.Query()
	q.Del("code")
	q.Set("error", "access_denied")
	u.RawQuery = q.Encode()
	back := ada.get(u.String(), 303).to
	if !strings.HasSuffix(back, "?mail=less") {
		t.Fatal(back)
	}
	// Another reason does not hide it either.
	x.connects(ada, "google", "connected", "box", "1", "days", "3", "send", "true")
	to = x.leaves(ada, "google", "box", "1", "days", "3")
	x.scope = "openid"
	if back = ada.get(to, 303).to; !strings.HasSuffix(back, "?mail=partly&less=1") {
		t.Error(back)
	}
}
