package binnenkern

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// gadget is a device that keeps one passkey. A test bends what it says.
type gadget struct {
	t                          *testing.T
	key                        crypto.Signer
	id, user                   string
	count                      uint32
	flags                      byte
	origin, host, kind, client string
}

func newGadget(t *testing.T) *gadget {
	k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	id := make([]byte, 24)
	rand.Read(id)
	return &gadget{t: t, key: k, id: raw64.EncodeToString(id), flags: 1 | 4 | 8 | 16, origin: "http://localhost", host: "localhost"}
}

type asked struct {
	Challenge, Host, Token, User, Login string
	Known                               []string
}

func (d *gadget) data(more byte) []byte {
	host := sha256.Sum256([]byte(d.host))
	return binary.BigEndian.AppendUint32(append(host[:], d.flags|more), d.count)
}
func (d *gadget) said(kind, challenge string) []byte {
	if d.kind != "" {
		kind = d.kind
	}
	b := fmt.Sprintf(`{"type":%q,"challenge":%q,"origin":%q%s}`, kind, challenge, d.origin, d.client)
	return []byte(b)
}
func (d *gadget) make(w asked) []string {
	d.user = w.User
	id, _ := raw64.DecodeString(d.id)
	data := append(d.data(64), make([]byte, 16)...)
	data = append(binary.BigEndian.AppendUint16(data, uint16(len(id))), id...)
	der, e := x509.MarshalPKIXPublicKey(d.key.Public())
	if e != nil {
		d.t.Fatal(e)
	}
	return []string{"id", d.id, "client", raw64.EncodeToString(d.said("webauthn.create", w.Challenge)), "data", raw64.EncodeToString(append(data, 0xa0)), "public", raw64.EncodeToString(der), "token", w.Token}
}
func (d *gadget) use(w asked) []string {
	client, data := d.said("webauthn.get", w.Challenge), d.data(0)
	sum := sha256.Sum256(client)
	message := append(append([]byte{}, data...), sum[:]...)
	var how crypto.SignerOpts = crypto.SHA256
	if _, ok := d.key.(ed25519.PrivateKey); ok {
		how = crypto.Hash(0)
	} else {
		sum = sha256.Sum256(message)
		message = sum[:]
	}
	signature, e := d.key.Sign(rand.Reader, message, how)
	if e != nil {
		d.t.Fatal(e)
	}
	return []string{"id", d.id, "client", raw64.EncodeToString(client), "data", raw64.EncodeToString(data), "signature", raw64.EncodeToString(signature), "user", d.user, "token", w.Token}
}

func (g *guest) asks(path string, form ...string) (w asked) {
	g.p.t.Helper()
	if e := json.Unmarshal([]byte(g.post(path, 200, form...).body), &w); e != nil {
		g.p.t.Fatal(e)
	}
	return w
}

var wantedOf = regexp.MustCompile(`data-wanted="([^"]*)"`)

// step reads what the page after the password asks for.
func (g *guest) step(title string) (w asked) {
	g.p.t.Helper()
	x := g.get("/app/login?step", 200)
	holds(g.p.t, x.body, "<h1>"+title)
	m := wantedOf.FindStringSubmatch(x.body)
	if m == nil || json.Unmarshal([]byte(html.UnescapeString(m[1])), &w) != nil {
		g.p.t.Fatal("the page asks for nothing: ", x.body)
	}
	return w
}

// half gives the right password, which is not enough.
func (p *porch) half(address, login, password string) *guest {
	p.t.Helper()
	g := p.guest(address)
	x := g.post("/app/login", 303, "login", login, "password", password, "next", "/app/opportunities")
	if x.to != "/app/login?step&next=%2Fapp%2Fopportunities" {
		p.t.Fatalf("went to %q", x.to)
	}
	return g
}
func (g *guest) keep(d *gadget, name, password string) {
	g.p.t.Helper()
	w := g.asks("/app/my_access", "do", "ready", "old", password)
	x := g.post("/app/my_access", 303, append(d.make(w), "do", "add", "name", name)...)
	if x.to != "/app/my_access?done=added" {
		g.p.t.Fatal(x.to)
	}
}
func (g *guest) alone(d *gadget, code int) heard {
	g.p.t.Helper()
	return g.post("/app/login", code, append(d.use(g.asks("/app/login", "do", "ask")), "do", "passkey", "next", "/app/opportunities")...)
}

const mine, onlyKey = "/app/my_access", "/app/login"

func TestPasskeys(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	p.person(boss, "maya", "2", "rep")
	maya := p.signed("10.0.0.2", "maya", testWords)
	lacks(t, p.guest("10.0.0.2").get("/app/login", 200).body, "passkey")
	holds(t, maya.get(mine, 200).body, "Add a passkey")

	// Whoever finds an open computer cannot add one.
	x := maya.post(mine, 422, "do", "ready", "old", otherWords)
	holds(t, x.body, "Your present password is not right")
	lacks(t, x.body, "challenge")
	d := newGadget(t)
	maya.keep(d, "  My\n phone ", testWords)
	x = maya.get(mine+"?done=added", 200)
	holds(t, x.body, "Your passkey is ready", "<strong>My phone</strong>", "Not used yet", "kept in your password manager", "A password alone is not enough")
	holds(t, p.kept(), "Added the passkey My phone")

	// Alone, without a password or a login.
	g := p.guest("10.0.0.3")
	holds(t, g.get("/app/login", 200).body, "Sign in with a passkey", `autocomplete="username webauthn"`)
	if x = g.alone(d, 303); x.to != "/app/opportunities" {
		t.Fatal(x.to)
	}
	holds(t, g.get(mine, 200).body, "maya, Seller", "Used just now", "Signed in with a passkey")

	// After the password.
	g = p.half("10.0.0.4", "maya", testWords)
	g.get("/app/opportunities", 303)
	w := g.step("One more step")
	if len(w.Known) != 1 || w.Known[0] != d.id || w.Token != "" {
		t.Fatalf("%+v", w)
	}
	if x = g.post("/app/login", 303, append(d.use(w), "do", "step", "next", "/app/opportunities")...); x.to != "/app/opportunities" {
		t.Fatal(x.to)
	}
	holds(t, g.get(mine, 200).body, "Signed in with a password and a passkey", "Right password, waiting for a passkey")
	if len(g.cookies) != 1 {
		t.Fatal("the cookie for the step stays: ", g.cookies)
	}

	// The password can be enough again, for whoever knows it.
	g.says(g.post(mine, 200, "do", "single", "old", otherWords), "Your present password is not right")
	g.post(mine, 303, "do", "single", "old", testWords)
	p.signed("10.0.0.4", "maya", testWords).get("/app/opportunities", 200)
	g.post(mine, 303, "do", "both", "old", testWords)
	p.half("10.0.0.4", "maya", testWords)

	// A name, a second one, and removing them.
	g.post(mine, 303, "do", "name", "passkey", d.id, "name", "Work phone")
	other := newGadget(t)
	other.flags = 1 | 4
	g.keep(other, "", testWords)
	holds(t, g.get(mine, 200).body, "Work phone", "Chrome on Mac", "only on this device")
	g.says(g.post(mine, 200, "do", "remove", "passkey", d.id, "old", otherWords), "Your present password is not right")
	g.post(mine, 303, "do", "remove", "passkey", d.id, "old", testWords)
	x = p.guest("10.0.0.5").alone(d, 422)
	g.says(x, "This passkey is not known here any more")
	holds(t, x.body, `data-unknown="`+d.id+`"`, `data-host="localhost"`)
	p.guest("10.0.0.5").alone(other, 303)
	g.says(g.post(mine, 200, "do", "remove", "passkey", d.id, "old", testWords), "not there any more")
	g.says(g.post(mine, 200, "do", "name", "passkey", d.id, "name", "x"), "not there any more")
	g.post(mine, 303, "do", "remove", "passkey", other.id, "old", testWords)
	p.signed("10.0.0.4", "maya", testWords)

	// They stay when the application starts again.
	g.keep(d, "Phone", testWords)
	p.a.Close()
	p.start(false)
	p.guest("10.0.0.3").alone(d, 303)
}

func TestPasskeyKinds(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	_, edwards, _ := ed25519.GenerateKey(rand.Reader)
	good, _ := rsa.GenerateKey(rand.Reader, 2048)
	for _, k := range []crypto.Signer{edwards, good} {
		d := newGadget(t)
		d.key = k
		boss.keep(d, "Key", testWords)
		p.guest("10.0.0.3").alone(d, 303)
		bad := *d
		bad.key = newGadget(t).key
		p.guest("10.0.0.3").alone(&bad, 422)
	}
	weak, _ := rsa.GenerateKey(rand.Reader, 1024)
	large, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	for _, k := range []crypto.Signer{weak, large} {
		d := newGadget(t)
		d.key = k
		w := boss.asks(mine, "do", "ready", "old", testWords)
		boss.says(boss.post(mine, 200, append(d.make(w), "do", "add")...), "a kind of passkey that does not work here")
	}
}

// Everything a passkey says is held against what was asked.
func TestPasskeyAttacks(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	p.person(boss, "maya", "2", "rep")
	maya := p.signed("10.0.0.2", "maya", testWords)
	d, hers := newGadget(t), newGadget(t)
	d.count, hers.count = 5, 5
	boss.keep(d, "Boss", testWords)
	maya.keep(hers, "Maya", testWords)

	for name, bend := range map[string]func(d *gadget){
		"another site":           func(d *gadget) { d.origin = "http://localhost.evil.example" },
		"another port":           func(d *gadget) { d.origin = "http://localhost:81" },
		"a site under this one":  func(d *gadget) { d.origin = "http://x.localhost" },
		"another host":           func(d *gadget) { d.host = "evil.example" },
		"a frame":                func(d *gadget) { d.client = `,"crossOrigin":true` },
		"a frame that is hidden": func(d *gadget) { d.client = `,"topOrigin":"http://evil.example"` },
		"making instead of use":  func(d *gadget) { d.kind = "webauthn.create" },
		"nobody present":         func(d *gadget) { d.flags &^= 1 },
		"nobody checked":         func(d *gadget) { d.flags &^= 4 },
		"copied without leave":   func(d *gadget) { d.flags &^= 8 },
		"no longer copied":       func(d *gadget) { d.flags &^= 8 | 16 },
		"another key":            func(d *gadget) { d.key = newGadget(t).key },
		"an unknown passkey":     func(d *gadget) { d.id = newGadget(t).id },
		"the count stands still": func(d *gadget) { d.count = 5 },
		"the count goes back":    func(d *gadget) { d.count = 0 },
		"somebody else":          func(d *gadget) { d.user = hers.user },
		"nobody named":           func(d *gadget) { d.user = "" },
	} {
		bent := *d
		bent.count = 6
		bend(&bent)
		g := p.guest("10.0.0.6")
		g.alone(&bent, 422)
		if len(g.cookies) != 0 {
			t.Fatal(name, " gets in")
		}
		if name == "nobody checked" || name == "nobody named" {
			continue // After a password these two are fine, see TestPasskeyAlone.
		}
		// Right passwords without a passkey are tries as well.
		p.later(tryWindow)
		g = p.half("10.0.0.1", "boss@example.com", testWords)
		g.post("/app/login", 422, append(bent.use(g.step("One more step")), "do", "step")...)
		g.get("/app/opportunities", 303)
	}
	holds(t, p.kept(), "it may have been copied", "the device did not check who holds it", "Passkey refused")

	// What was signed cannot be changed or cut.
	g := p.guest("10.0.0.6")
	d.count = 6
	for _, field := range []string{"client", "data", "signature"} {
		for _, bend := range []func([]byte) []byte{
			func(b []byte) []byte { b[len(b)-1] ^= 1; return b },
			func(b []byte) []byte { return b[:len(b)/2] },
			func([]byte) []byte { return nil },
			func(b []byte) []byte { return append(b, ' ') },
		} {
			f := twos(d.use(g.asks(onlyKey, "do", "ask")))
			b, _ := raw64.DecodeString(f.Get(field))
			f.Set(field, raw64.EncodeToString(bend(b)))
			f.Set("do", "passkey")
			g.want(g.do("POST", onlyKey, f), field, 422)
		}
	}
	for _, id := range []string{"", "*", d.id + "=", strings.Repeat("A", 1400)} {
		f := twos(d.use(g.asks(onlyKey, "do", "ask")))
		f.Set("id", id)
		f.Set("do", "passkey")
		g.want(g.do("POST", onlyKey, f), id, 422)
	}

	// An answer works once, for its own question, and not for long.
	w := g.asks(onlyKey, "do", "ask")
	once := append(d.use(w), "do", "passkey")
	p.guest("10.0.0.1").post(onlyKey, 303, once...)
	d.count++
	g.says(g.post(onlyKey, 422, append(d.use(w), "do", "passkey")...), "took too long")
	w2 := g.asks(onlyKey, "do", "ask")
	w.Token = w2.Token
	g.post(onlyKey, 422, append(d.use(w), "do", "passkey")...)
	g.says(g.post(onlyKey, 422, append(d.use(w2), "do", "passkey")...), "took too long")
	w = g.asks(onlyKey, "do", "ask")
	p.later(pendingFor)
	g.says(g.post(onlyKey, 422, append(d.use(w), "do", "passkey")...), "took too long")

	// A right password of one person and the passkey of another.
	g = p.half("10.0.0.1", "boss@example.com", testWords)
	hers.count++
	g.post(onlyKey, 422, append(hers.use(g.step("One more step")), "do", "step")...)
	// The step does not work in another browser, nor as something else.
	w = g.step("One more step")
	p.guest("10.0.0.1").post(onlyKey, 422, append(d.use(w), "do", "step")...)
	g.post(onlyKey, 422, append(newGadget(t).make(w), "do", "first")...)
	g.post(onlyKey, 303, append(d.use(w), "do", "step")...)

	// One question for each kind of answer.
	w = maya.asks(mine, "do", "ready", "old", testWords)
	hers.count++
	g.post(onlyKey, 422, append(hers.use(w), "do", "passkey")...)
	thief := newGadget(t)
	boss.says(boss.post(mine, 200, append(thief.make(w), "do", "add")...), "took too long")
	p.guest("10.0.0.6").post(onlyKey, 422, append(thief.make(w), "do", "first")...)
	w = g.asks(onlyKey, "do", "ask")
	maya.says(maya.post(mine, 200, append(thief.make(w), "do", "add")...), "took too long")

	// Nobody takes the passkey of somebody else.
	thief.id = d.id
	w = maya.asks(mine, "do", "ready", "old", testWords)
	maya.says(maya.post(mine, 200, append(thief.make(w), "do", "add")...), "already in use")
	for name, bend := range map[string]func(d *gadget){
		"another site":  func(d *gadget) { d.origin = "http://evil.example" },
		"another host":  func(d *gadget) { d.host = "evil.example" },
		"use":           func(d *gadget) { d.kind = "webauthn.get" },
		"nobody there":  func(d *gadget) { d.flags &^= 1 },
		"half a backup": func(d *gadget) { d.flags &^= 8 },
	} {
		bent := newGadget(t)
		bend(bent)
		w = maya.asks(mine, "do", "ready", "old", testWords)
		if x := maya.post(mine, 200, append(bent.make(w), "do", "add")...); !strings.Contains(said(x.body), "did not work") {
			t.Fatal(name, said(x.body))
		}
	}
	// The name in the data is the name that is kept.
	f := twos(newGadget(t).make(maya.asks(mine, "do", "ready", "old", testWords)))
	f.Set("id", newGadget(t).id)
	f.Set("do", "add")
	maya.says(maya.want(maya.do("POST", mine, f), "another id", 200), "did not work")

	// Guessing the password here is as slow as at the door.
	for range freeTries {
		maya.do("POST", mine, url.Values{"do": {"ready"}, "old": {otherWords}})
	}
	maya.post(mine, 429, "do", "ready", "old", testWords)
	// Nor does anybody fill the store with questions.
	for range mostPending + 5 {
		g.do("POST", onlyKey, url.Values{"do": {"ask"}})
	}
	g.post(onlyKey, 429, "do", "ask")
	p.guest("10.0.0.8").post(onlyKey, 200, "do", "ask")
}

// A device that does not check who holds it can follow a password, and no more.
func TestPasskeyAlone(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	d := newGadget(t)
	d.flags = 1
	boss.keep(d, "Key", testWords)
	d.flags = 1 | 4
	g := p.guest("10.0.0.1")
	g.says(g.alone(d, 422), "did not check that it is you")
	// After a password it shows that it can.
	g = p.half("10.0.0.1", "boss@example.com", testWords)
	d.flags = 1
	user := d.user
	d.user = "" // Older devices do not say whose passkey it is.
	g.post(onlyKey, 303, append(d.use(g.step("One more step")), "do", "step")...)
	d.user, d.flags = user, 1|4
	p.guest("10.0.0.1").alone(d, 422)
	g = p.half("10.0.0.1", "boss@example.com", testWords)
	d.flags = 1 | 4
	g.post(onlyKey, 303, append(d.use(g.step("One more step")), "do", "step")...)
	for range 2 {
		p.guest("10.0.0.1").alone(d, 303)
	}
}

// What a browser sends is checked before anything in it is used.
func TestPasskeyShapes(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	add := func(bend func(f url.Values), text string) {
		t.Helper()
		f := twos(newGadget(t).make(boss.asks(mine, "do", "ready", "old", testWords)))
		f.Set("do", "add")
		bend(f)
		x := boss.do("POST", mine, f)
		if text == "" {
			boss.want(x, "add", 303)
			return
		}
		boss.says(boss.want(x, "add", 200), text)
	}
	sized := func(n int) func(f url.Values) {
		return func(f url.Values) {
			id := make([]byte, n)
			rand.Read(id)
			data, _ := raw64.DecodeString(f.Get("data"))
			data = append(binary.BigEndian.AppendUint16(data[:53:53], uint16(n)), id...)
			f.Set("id", raw64.EncodeToString(id))
			f.Set("data", raw64.EncodeToString(data))
		}
	}
	add(sized(1023), "")
	add(sized(1), "")
	add(sized(1024), "did not work")
	add(sized(0), "did not work")
	add(func(f url.Values) { f.Set("id", f.Get("id")+"=") }, "did not work")
	add(func(f url.Values) { f.Set("client", "*") }, "did not work")
	add(func(f url.Values) {
		b, _ := raw64.DecodeString(f.Get("data"))
		b[32] &^= 64
		f.Set("data", raw64.EncodeToString(b))
	}, "did not work")
	for _, n := range []int{0, 36, 37, 52, 54, 55, 78} {
		add(func(f url.Values) {
			b, _ := raw64.DecodeString(f.Get("data"))
			f.Set("data", raw64.EncodeToString(b[:n]))
		}, "did not work")
	}
	add(func(f url.Values) { f.Set("name", strings.Repeat("é", 60)+"x"); f.Set("public", f.Get("public")) }, "")
	add(func(f url.Values) { f.Set("name", "a\x00b\u202e") }, "")
	x := boss.get(mine, 200)
	holds(t, x.body, "<strong>"+strings.Repeat("é", 60)+"</strong>", "<strong>a b")
	lacks(t, x.body, "\u202e")
	for range mostPasskeys - 4 {
		add(func(url.Values) {}, "")
	}
	add(func(url.Values) {}, "Twenty is the most")
}

// Coming in with a passkey counts like coming in with a password: the address
// is known from then on, and wrong passwords before it are forgotten.
func TestPasskeyKnownPlace(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	d := newGadget(t)
	boss.keep(d, "Phone", testWords)
	for i := range mostPlaces + 3 {
		p.guest(fmt.Sprintf("10.1.0.%d", i+1)).alone(d, 303)
	}
	p.guest("10.1.0.9").alone(d, 303)
	p.guest("10.1.0.9").alone(d, 303)
	x := p.a.door.find(func(x *account) bool { return x.Login == "boss@example.com" })
	if len(x.Places) != mostPlaces || x.Places[mostPlaces-1].Address != "10.1.0.9" || x.Places[mostPlaces-2].Address == "10.1.0.9" {
		t.Fatalf("%+v", x.Places)
	}
}

func TestPasskeySites(t *testing.T) {
	p := newPorch(t, nil)
	for _, x := range []struct{ address, host, origin, name string }{
		{"", "localhost", "http://localhost", "localhost"},
		{"", "127.0.0.1:8182", "", ""},
		{"", "[::1]:8182", "", ""},
		{"", "", "", ""},
		{"", "crm.example.com", "", ""},
		{"https://CRM.example.com", "localhost", "https://crm.example.com", "crm.example.com"},
		{"https://crm.example.com:8443", "localhost", "https://crm.example.com:8443", "crm.example.com"},
		{"https://192.0.2.7", "localhost", "", ""},
	} {
		p.a.opt.Address = x.address
		if s := p.a.passkeySite(&http.Request{Host: x.host}); s.origin != x.origin || s.host != x.name {
			t.Fatalf("%+v gives %+v", x, s)
		}
	}
	p.a.opt.Address, p.a.opt.Federation = "https://crm.example.com", &Federation{}
	if s := p.a.passkeySite(&http.Request{Host: "localhost"}); s.host != "" {
		t.Fatal("an identity provider leaves the passkeys to this server")
	}
	p.a.opt.Address, p.a.opt.Federation = "", nil
}

// Roles that always need a passkey, and the ways back in.
func TestPasskeyRoles(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	p.person(boss, "maya", "2", "rep")
	maya := p.signed("10.0.0.2", "maya", testWords)
	maya.post("/app/access", 403, "do", "require", "role", "rep", "on", "yes")
	boss.says(boss.post("/app/access?tab=roles", 200, "do", "require", "role", "nobody", "on", "yes"), "Choose a role")
	boss.says(boss.post("/app/access?tab=roles", 200, "do", "require", "role", "admin", "on", "yes"), "Add a passkey to your own sign-in first")
	d := newGadget(t)
	boss.keep(d, "Phone", testWords)
	boss.post(mine, 303, "do", "single", "old", testWords)
	boss.says(boss.post("/app/access?tab=roles", 200, "do", "require", "role", "admin", "on", "yes"), "now always needs a passkey")
	holds(t, boss.get("/app/access?tab=roles", 200).body, "Password and passkey", "1 of 1 has a passkey")
	// What somebody chose for themselves does not go around it.
	p.half("10.0.0.1", "boss@example.com", testWords)
	boss.says(boss.post(mine, 200, "do", "remove", "passkey", d.id, "old", testWords), "Your role needs a passkey")
	holds(t, boss.get(mine, 200).body, "always needs a passkey after the password")

	// Who has none adds one, and is in.
	boss.post("/app/access?tab=roles", 200, "do", "require", "role", "rep", "on", "yes")
	maya.get("/app/opportunities", 303)
	g := p.half("10.0.0.2", "maya", testWords)
	g.get("/app/opportunities", 303)
	w := g.step("Add a passkey")
	hers := newGadget(t)
	stolen := p.half("10.0.0.7", "maya", testWords)
	late := stolen.step("Add a passkey")
	if x := g.post(onlyKey, 303, append(hers.make(w), "do", "first", "name", "Key", "next", "/app/opportunities")...); x.to != "/app/opportunities" {
		t.Fatal(x.to)
	}
	g.get("/app/opportunities", 200)
	// Only the first one is that easy.
	stolen.post(onlyKey, 422, append(newGadget(t).make(late), "do", "first")...)
	holds(t, p.kept(), "Signed in with a password and a new passkey", "Seller now always needs a passkey")

	// A lost phone.
	boss.says(boss.post("/app/access", 200, "do", "unkey", "person", p.id("boss@example.com")), "under your sign-in")
	holds(t, boss.get("/app/access?person="+p.id("maya"), 200).body, "Remove the passkeys", "There is 1.")
	half := p.half("10.0.0.2", "maya", testWords)
	w = half.step("One more step")
	boss.says(boss.post("/app/access", 200, "do", "unkey", "person", p.id("maya")), "add a new one when they sign in")
	g.get("/app/opportunities", 303)
	half.post(onlyKey, 422, append(hers.use(w), "do", "step")...)
	p.guest("10.0.0.2").alone(hers, 422)
	g = p.half("10.0.0.2", "maya", testWords)
	g.post(onlyKey, 303, append(hers.make(g.step("Add a passkey")), "do", "first")...)

	// A new password does not go around the passkey, and ends what waits.
	half = p.half("10.0.0.2", "maya", testWords)
	w = half.step("One more step")
	x := boss.post("/app/access", 200, "do", "link", "person", p.id("maya"))
	p.guest("10.0.0.9").post("/app/join", 200, "key", keyOf(boss.link(x)), "password", otherWords)
	half.post(onlyKey, 422, append(hers.use(w), "do", "step")...)
	half = p.half("10.0.0.2", "maya", otherWords)
	w = half.step("One more step")
	// Nor does stopping leave a way in.
	boss.post("/app/access", 200, "do", "stop", "person", p.id("maya"))
	half.post(onlyKey, 422, append(hers.use(w), "do", "step")...)
	half.says(p.guest("10.0.0.2").alone(hers, 422), "Your access was stopped")
	boss.post("/app/access", 200, "do", "back", "person", p.id("maya"))

	// Another role can ask for more.
	boss.post("/app/access?tab=roles", 200, "do", "require", "role", "rep", "on", "no")
	holds(t, p.kept(), "Seller no longer needs a passkey")

	// Whoever runs the server lets an administrator back in.
	p.a.Close()
	p.start(false)
	if _, e := p.a.Invite("boss@example.com", "", 0); e != nil {
		t.Fatal(e)
	}
	g = p.half("10.0.0.1", "boss@example.com", testWords)
	g.step("Add a passkey")
}

// At an address without a name there are no passkeys, and no way around them.
func TestPasskeyPlaces(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	d := newGadget(t)
	boss.keep(d, "Phone", testWords)
	bare := p.guest("10.0.0.1")
	bare.header["Host"] = "127.0.0.1"
	x := bare.post(onlyKey, 303, "login", "boss@example.com", "password", testWords)
	if !strings.Contains(x.to, "?step") {
		t.Fatal("no step at another address: ", x.to)
	}
	x = bare.get("/app/login?step", 200)
	holds(t, x.body, "Passkeys do not work at this address")
	bare.get("/app/opportunities", 303)
	bare.post(onlyKey, 422, "do", "ask")
	bare.post(onlyKey, 422, append(d.use(asked{}), "do", "step")...)

	// With an address of its own only that one counts.
	p.a.Close()
	p.o.Address = "https://crm.example.com"
	p.start(false)
	g := p.guest("10.0.0.1")
	g.header["Origin"], g.header["Host"] = "", "localhost"
	if x := g.alone(d, 422); !strings.Contains(said(x.body), "did not work") {
		t.Fatal(said(x.body))
	}
	d.origin, d.host = "https://crm.example.com", "crm.example.com"
	g.alone(d, 422)
	if s := p.a.passkeySite(nil); s.host != "crm.example.com" {
		t.Fatal(s)
	}
}

// Two answers at the same time let one in.
func TestPasskeyRace(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	d := newGadget(t)
	boss.keep(d, "Phone", testWords)
	g := p.guest("10.0.0.1")
	form := twos(append(d.use(g.asks(onlyKey, "do", "ask")), "do", "passkey"))
	var in sync.Map
	var all sync.WaitGroup
	for i := range 8 {
		all.Add(1)
		go func() {
			defer all.Done()
			in.Store(i, p.guest("10.0.0.1").do("POST", onlyKey, form).code)
		}()
	}
	all.Wait()
	n := 0
	in.Range(func(_, code any) bool {
		if code == 303 {
			n++
		}
		return true
	})
	if n != 1 {
		t.Fatal(n, " came in with one answer")
	}
}

// Sign-ins that were made before there were passkeys go on.
func TestPasskeyUpgrade(t *testing.T) {
	p := newPorch(t, nil)
	p.boss()
	if s, ok := p.a.door.store.(*accountTables); ok {
		for _, q := range []string{"DROP TABLE @access_pending", "ALTER TABLE @access_control DROP COLUMN second"} {
			if _, e := s.db.Exec(s.sql(q)); e != nil {
				t.Fatal(e)
			}
		}
	}
	p.a.Close()
	p.start(false)
	d := newGadget(t)
	p.signed("10.0.0.1", "boss@example.com", testWords).keep(d, "Phone", testWords)
	p.guest("10.0.0.1").alone(d, 303)
}
