package binnenkern

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// These are attacks that a second reader of the company sign-in and the
// directory thought of. Each of them has to fail.

func company(t *testing.T, more func(*Options)) (*samlStandIn, *porch, *guest, *registrar) {
	x := newSAML(t)
	p := samlPorch(t, x, more)
	boss := p.boss()
	x.connect(boss)
	return x, p, boss, p.registrar(boss)
}

// Whoever an administrator stopped stays out, in whatever order it happens.
func TestDirectoryStoppedHere(t *testing.T) {
	x, p, boss, c := company(t, nil)
	x.subject, x.email = "s-maya", "maya@example.com"
	id := c.add("maya@example.com", "Maya", "m1")
	x.enter(p.guest("10.0.0.2"), 303, nil)
	out := func(when string) {
		t.Helper()
		if !c.stands(id).Stopped {
			t.Fatal("back after ", when)
		}
		x.enter(p.guest("10.0.0.2"), 422, nil)
	}
	const again = `{"userName":"maya@example.com","externalId":"m1","displayName":"Maya","active":true}`
	boss.post("/app/access", 200, "do", "stop", "person", id)
	for range 2 {
		c.want(204, "DELETE", "Users/"+id, "")
		if got := c.want(201, "POST", "Users", again); got["active"] != false || got["id"] != id {
			t.Fatal(got)
		}
		out("removing and adding")
	}
	boss.post("/app/access", 200, "do", "back", "person", id)
	c.patch(200, "Users/"+id, `{"op":"replace","path":"active","value":false}`)
	boss.post("/app/access", 200, "do", "stop", "person", id)
	c.patch(200, "Users/"+id, `{"op":"replace","path":"active","value":true}`)
	out("both stopped them")
	// What the directory stopped itself, it opens again.
	boss.post("/app/access", 200, "do", "back", "person", id)
	c.want(204, "DELETE", "Users/"+id, "")
	c.want(201, "POST", "Users", again)
	x.enter(p.guest("10.0.0.2"), 303, nil)

	// The way back in on the server gives the person back to the directory.
	c.want(204, "DELETE", "Users/"+id, "")
	if _, e := p.a.Invite("maya@example.com", "rep", 0); e != nil {
		t.Fatal(e)
	}
	c.patch(200, "Users/"+id, `{"op":"replace","path":"active","value":false}`)
	out("an invitation from the server")
}

// An address that goes to somebody new does not bring the person who had it.
func TestAccountSAMLAddressReused(t *testing.T) {
	x, p, _, c := company(t, nil)
	as := func(address, id string) {
		t.Helper()
		x.subject, x.email = address, address
		g := p.guest("10.0.0.2")
		x.enter(g, 303, nil)
		for _, v := range g.cookies {
			if s, _ := p.a.door.look(t.Context(), tokenHash(v)); s != nil && s.Account == parseID(id) {
				return
			}
		}
		t.Fatal(address, " is not signed in as ", id)
	}
	for _, x.format = range []string{samlAddress, "urn:oasis:names:tc:SAML:2.0:nameid-format:persistent"} {
		n := fmt.Sprint(len(x.format))
		old := c.add("anna"+n+"@example.com", "Anna One", "a1"+n)
		as("anna"+n+"@example.com", old)
		c.patch(200, "Users/"+old, `{"op":"replace","path":"userName","value":"one`+n+`@example.com"}`)
		fresh := c.add("anna"+n+"@example.com", "Anna Two", "a2"+n)
		as("anna"+n+"@example.com", fresh)
		as("one"+n+"@example.com", old)
	}
	// A letter that only looks like a k is another letter.
	c.add("kim@example.com", "Kim", "k")
	x.subject, x.email = "s-other", "\u212aim@example.com"
	x.enter(p.guest("10.0.0.2"), 422, nil)
	c.want(400, "POST", "Users", `{"userName":"\u212aate@example.com"}`)
}

// Nobody has to be signed in to send an answer, so it may not cost much.
func TestSignedXMLCosts(t *testing.T) {
	var wide strings.Builder
	for i := range 59 {
		wide.WriteString("<a")
		for j := range 100 {
			fmt.Fprintf(&wide, ` xmlns:p%d="u"`, i*100+j)
		}
		wide.WriteString(">")
	}
	for name, doc := range map[string]string{
		"namespaces": wide.String() + strings.Repeat(`<a xmlns="b"/>`, 2000) + strings.Repeat("</a>", 59),
		"elements":   "<a>" + strings.Repeat("<b/>", mostMarks) + "</a>",
		"pieces":     "<a>" + strings.Repeat("<![CDATA[x]]>", 30000) + "</a>",
		"depth":      strings.Repeat("<a>", 61) + strings.Repeat("</a>", 61),
	} {
		if _, e := readMarks([]byte(doc)); e == nil {
			t.Error("read ", name)
		}
	}
	x, p, _, _ := company(t, nil)
	x.where, x.subject, x.email = "answer", "s", "s@example.com"
	g := p.guest("10.0.0.6")
	back, question := x.leave(g, "/app/")
	whole := x.answer(back, question)
	for _, list := range []string{strings.Repeat("a ", 100000), "a b c d e f g h i j k l m n o p q r s t u v w x y z"} {
		s := strings.Replace(whole, `<ds:Transform Algorithm="`+plainForm+`">`, `<ds:Transform Algorithm="`+plainForm+`"><i:InclusiveNamespaces xmlns:i="`+plainForm+`" PrefixList="`+list+`"/>`, 1)
		s = strings.Replace(s, "</samlp:Response>", strings.Repeat("<b/>", 4000)+"</samlp:Response>", 1)
		root, e := readMarks([]byte(s))
		if e != nil {
			t.Fatal(e)
		}
		at := time.Now()
		if _, e = p.a.readAnswer(p.a.door.house(), root, back, question); !errors.Is(e, errSignature) || time.Since(at) > 2*time.Second {
			t.Fatal(e, time.Since(at))
		}
	}
	// Too much is not even read.
	if out := g.do("POST", "/app/login/saml", url.Values{"SAMLResponse": {base64.StdEncoding.EncodeToString(make([]byte, 400<<10))}}); out.code < 400 {
		t.Fatal(out.code)
	}
}

type slowBody struct {
	io.Reader
	first func()
}

func (b *slowBody) Read(p []byte) (int, error) {
	if b.first != nil {
		b.first()
		b.first = nil
	}
	return b.Reader.Read(p)
}

// A key that ends also ends for what is still on its way.
func TestDirectoryKeyEndsAtOnce(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	c := p.registrar(boss)
	id := c.add("maya@example.com", "Maya", "m1")
	for _, do := range []string{"renew", "end"} {
		for _, q := range [][3]string{{"PATCH", "Users/" + id, `{"Operations":[{"op":"replace","path":"userName","value":"thief@example.com"}]}`}, {"POST", "Users", `{"userName":"new@example.com"}`}, {"POST", "Groups", `{"displayName":"x"}`}} {
			r := httptest.NewRequest(q[0], "http://localhost/app/scim/v2/"+q[1], &slowBody{strings.NewReader(q[2]), func() {
				if out := boss.do("POST", "/app/access/directory", twos([]string{"do", do, "old", testWords})); out.code >= 400 {
					t.Error(do, out.code)
				}
			}})
			r.Header.Set("Authorization", "Bearer "+c.key)
			w := httptest.NewRecorder()
			p.a.Handler().ServeHTTP(w, r)
			if w.Code != 401 || c.stands(id).Login != "maya@example.com" || len(p.a.door.list()) != 2 {
				t.Fatal(do, q, w.Code, w.Body)
			}
			if do == "end" {
				c = p.registrar(boss)
			} else {
				c = p.registrar(boss, "do", "renew")
			}
		}
	}
}

// What is not understood is refused, so that nobody thinks that it worked.
func TestDirectoryRefusesWhatItDoesNotKnow(t *testing.T) {
	p := newPorch(t, nil)
	c := p.registrar(p.boss())
	one, two := c.add("one@example.com", "One", "1"), c.add("two@example.com", "Two", "2")
	g := c.want(201, "POST", "Groups", fmt.Sprintf(`{"schemas":["x"],"displayName":"G","members":[{"value":%q},{"value":%q}]}`, one, two))["id"].(string)
	for _, path := range []string{fmt.Sprintf(`members[value eq \"%s\" or value eq \"%s\"]`, one, two), fmt.Sprintf(`members[value eq %s]`, one), "nonsense"} {
		c.patch(400, "Groups/"+g, `{"op":"remove","path":"`+path+`"}`)
	}
	c.patch(400, "Groups/"+g, `{"op":"replace","value":{"":{"":{}}}}`)
	c.want(200, "PUT", "Groups/"+g, fmt.Sprintf(`{"schemas":["x"],"id":%q,"meta":{},"displayName":"G","members":[{"value":%q}]}`, g, one))
	c.patch(400, "Users/"+one, `{"op":"replace","path":"urn:ietf:params:scim:schemas:core:2.0:User.active","value":false}`)
	c.patch(400, "Users/"+one, `{"op":"replace","value":{"active":true,"Active":false}}`)
	c.patch(200, "Users/"+one, `{"op":"replace","path":"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User:department","value":"Sales"}`)
}

// An administrator who has another name in the directory can still be stopped.
func TestDirectoryAdministratorLeaves(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	c := p.registrar(boss)
	p.person(boss, "ann", "2", "admin")
	ann := p.id("ann")
	if out := c.want(200, "PUT", "Users/"+ann, `{"userName":"ann@example.com","active":false}`); out["active"] != false {
		t.Fatal(out)
	}
	if x := c.stands(ann); !x.Stopped || x.Login != "ann" {
		t.Fatalf("%+v", x)
	}
	holds(t, boss.get("/app/access?tab=log", 200).body, "An administrator keeps the one from here")
}

// With only the key nobody reads the work of somebody else.
func TestDirectoryKeyOpensNobody(t *testing.T) {
	folder := t.TempDir()
	p := newPorch(t, func(o *Options) {
		o.Address = "http://localhost"
		o.Mailer = &Mailer{From: "crm@example.com", Folder: folder}
	})
	boss := p.boss()
	c := p.registrar(boss)
	p.person(boss, "maya@example.com", "2", "rep")
	id := p.id("maya@example.com")
	mails := func(address string) int {
		t.Helper()
		p.guest("10.0.0.6").post("/app/login", 200, "do", "forgot", "login", address)
		p.a.door.finish(10 * time.Second)
		files, _ := filepath.Glob(filepath.Join(folder, "*"))
		n := 0
		for _, f := range files {
			b, _ := os.ReadFile(f)
			if strings.Contains(string(b), address) {
				n++
			}
		}
		return n
	}
	c.patch(200, "Users/"+id, `{"op":"replace","path":"userName","value":"thief@evil.example"}`)
	if mails("thief@evil.example") != 0 {
		t.Fatal("a link went to an address that only the directory knows")
	}
	c.want(200, "PUT", "Users/"+id, `{"userName":"thief@evil.example","externalId":"m1"}`)
	c.want(204, "DELETE", "Users/"+id, "")
	c.want(201, "POST", "Users", `{"userName":"thief@evil.example","externalId":"m1"}`)
	if mails("thief@evil.example") != 0 {
		t.Fatal("a link went out after removing and adding")
	}
	// Somebody who came in with the new address gets links again.
	p.person(boss, "rosa@example.com", "3", "rep")
	c.patch(200, "Users/"+p.id("rosa@example.com"), `{"op":"replace","path":"userName","value":"rosa.b@example.com"}`)
	p.signed("10.0.0.2", "rosa.b@example.com", testWords)
	if mails("rosa.b@example.com") != 1 {
		t.Fatal("no link for the person")
	}
}

// New metadata of the same provider leave the passwords closed, and a
// certificate that was taken away stops working within a day.
func TestAccountSAMLNewKeys(t *testing.T) {
	x, p, boss, _ := company(t, nil)
	p.person(boss, "maya@example.com", "2", "rep")
	x.subject, x.email = "s-maya", "maya@example.com"
	x.enter(p.guest("10.0.0.2"), 303, nil)
	boss.post("/app/access/provider", 303, "do", "only", "old", testWords)
	x.connect(boss, "metadata", x.metadata())
	p.guest("10.0.0.2").post("/app/login", 422, "login", "maya@example.com", "password", testWords)
	x.enter(p.guest("10.0.0.2"), 303, nil)

	x.connect(boss)
	x.enter(p.guest("10.0.0.2"), 303, nil)
	reads := x.reads
	x.enter(p.guest("10.0.0.2"), 303, nil)
	if x.reads != reads {
		t.Fatal("asked again at once")
	}
	old := x.key
	x.key, _ = rsa.GenerateKey(rand.Reader, 2048)
	x.publish = x.metadata()
	x.key = old
	p.later(25 * time.Hour)
	x.enter(p.guest("10.0.0.2"), 502, nil)
}

// Unsigned or wrapped people at every place of a rightly signed answer.
func TestAccountSAMLWrapping(t *testing.T) {
	x, p, _, _ := company(t, nil)
	x.subject, x.email = "s-maya", "maya@example.com"
	on := p.a.door.house()
	const back = "http://localhost/app/login/saml"
	claimAt := regexp.MustCompile(`(?s)<saml:Assertion.*</saml:Assertion>`)
	signAt := regexp.MustCompile(`(?s)<ds:Signature .*?</ds:Signature>`)
	tried, fine := 0, 0
	for _, x.where = range []string{"claim", "answer", "both"} {
		s := x.answer(back, "_q")
		real := claimAt.FindString(s)
		evil := strings.NewReplacer("s-maya", "s-boss", "maya@", "boss@").Replace(real)
		bare := signAt.ReplaceAllString(evil, "")
		subject := regexp.MustCompile(`(?s)<saml:Subject>.*</saml:Subject>`).FindString(bare)
		parts := []string{evil, bare, strings.Replace(bare, "claim1", "e", 1), strings.Replace(bare, `ID="claim1"`, `Id="claim1"`, 1), strings.Replace(evil, "claim1", "e", 1), subject,
			`<saml:NameID>s-boss</saml:NameID>`, `<saml:Issuer>x</saml:Issuer>`, `<x xmlns="urn:x">` + real + `</x>`, `<![CDATA[x]]>`, "&#x20;", `<saml:Attribute Name="mail"><saml:AttributeValue>boss@example.com</saml:AttributeValue></saml:Attribute>`}
		// Every place between two tags, and in place of the real one.
		var docs []string
		for i := range s {
			if s[i] == '<' && i > 0 {
				for _, y := range parts {
					docs = append(docs, s[:i]+y+s[i:])
				}
			}
		}
		for i := range s {
			if s[i] == '<' && i > 0 {
				rest := strings.Replace(s, real, bare, 1)
				if i < len(rest) && rest[i] == '<' {
					docs = append(docs, rest[:i]+real+rest[i:], rest[:i]+signAt.FindString(s)+rest[i:])
				}
			}
		}
		for _, d := range docs {
			tried++
			root, e := readMarks([]byte(d))
			if e != nil || !root.is(spaceAnswer, "Response") {
				continue
			}
			c, e := p.a.readAnswer(on, root, back, "_q")
			if e != nil {
				continue
			}
			fine++
			if c.Subject != "s-maya" || c.Email != "maya@example.com" {
				t.Fatalf("fooled: %+v\n%s", c, d)
			}
		}
	}
	if tried < 1000 || fine == 0 {
		t.Fatal(tried, fine)
	}
}

// One answer opens one session, however many ask at once, and none later.
func TestAccountSAMLTogether(t *testing.T) {
	x, p, _, c := company(t, nil)
	c.add("maya@example.com", "Maya", "m1")
	x.subject, x.email = "s-maya", "maya@example.com"
	g := p.guest("10.0.0.2")
	back, question := x.leave(g, "/app/opportunities")
	answer := x.answer(back, question)
	to := x.post(g, answer).to
	var wait sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		h := p.guest("10.0.0.2")
		for k, v := range g.cookies {
			h.cookies[k] = v
		}
		wait.Add(1)
		go func() {
			defer wait.Done()
			codes[i] = h.do("GET", to, nil).code
		}()
	}
	wait.Wait()
	in := 0
	for _, code := range codes {
		if code == 303 {
			in++
		}
	}
	if in != 1 {
		t.Fatal(codes)
	}
	p.a.Close()
	p.start(false)
	if code := g.do("GET", x.post(g, answer).to, nil).code; code != 422 {
		t.Fatal(code)
	}
}

// With several companies on one address each, a form of a provider reaches only
// the address for its answers.
func TestAccountSAMLFleet(t *testing.T) {
	if os.Getenv("BK_ACCOUNTS_TEST_DATABASE") == "" {
		t.Skip("companies with their own address need a database")
	}
	x := newSAML(t)
	p := samlPorch(t, x, func(o *Options) { o.Tenant, o.Address, o.Accounts = "north", "https://north.test", true })
	fleet, e := Fleet(map[string]*Engine{"north.test": p.a})
	if e != nil {
		t.Fatal(e)
	}
	for _, c := range []struct {
		method, path string
		code         int
	}{{"POST", "/app/login/saml", 303}, {"POST", "/app/login", 403}, {"POST", "/app/access/provider", 403}, {"POST", "/app/access/directory", 403}, {"POST", "/app/login/saml/x", 403}, {"POST", "/app//login/saml", 403}, {"PUT", "/app/login/saml", 405}} {
		r := httptest.NewRequest(c.method, "https://north.test"+c.path, strings.NewReader("SAMLResponse=x"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", x.URL)
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		w := httptest.NewRecorder()
		fleet.ServeHTTP(w, r)
		if w.Code != c.code || len(w.Result().Cookies()) > 0 {
			t.Fatal(c, w.Code, w.Body)
		}
	}
}
