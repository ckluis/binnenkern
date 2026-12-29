package binnenkern

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// issuerStandIn is an identity provider on this computer. A test tells it who
// signs in, and can let it lie.
type issuerStandIn struct {
	*httptest.Server
	t       *testing.T
	mu      sync.Mutex
	now     func() time.Time
	rsa     *rsa.PrivateKey
	ec      *ecdsa.PrivateKey
	id      string
	curve   bool
	who     map[string]any
	claims  func(map[string]any)
	head    func(map[string]any)
	foreign bool
	secret  string
	inForm  bool
	issuer  string
	left    map[string]url.Values
	asked   map[string]int
}

func newIssuer(t *testing.T) *issuerStandIn {
	x := &issuerStandIn{t: t, now: time.Now, id: "one", secret: "the secret & more", left: map[string]url.Values{}, asked: map[string]int{}}
	x.rsa, _ = rsa.GenerateKey(rand.Reader, 2048)
	x.ec, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	x.Server = httptest.NewServer(http.HandlerFunc(x.serve))
	x.issuer = x.URL
	t.Cleanup(x.Close)
	return x
}
func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
func (x *issuerStandIn) serve(w http.ResponseWriter, r *http.Request) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.asked[r.URL.Path]++
	refuses := func(word string) {
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(Row{"error": word, "error_description": "private words"})
	}
	switch r.URL.Path {
	case issuerPath:
		ways := []string{"client_secret_basic"}
		if x.inForm {
			ways = []string{"client_secret_post"}
		}
		json.NewEncoder(w).Encode(Row{"issuer": x.issuer, "authorization_endpoint": x.URL + "/ask?tenant=a", "token_endpoint": x.URL + "/token", "jwks_uri": x.URL + "/keys", "token_endpoint_auth_methods_supported": ways})
	case "/keys":
		json.NewEncoder(w).Encode(Row{"keys": []Row{
			{"kty": "RSA", "use": "sig", "alg": "RS256", "kid": x.id, "n": b64(x.rsa.N.Bytes()), "e": b64(big.NewInt(int64(x.rsa.E)).Bytes())},
			{"kty": "EC", "crv": "P-256", "kid": x.id + "-ec", "x": b64(x.ec.X.FillBytes(make([]byte, 32))), "y": b64(x.ec.Y.FillBytes(make([]byte, 32)))}}})
	case "/token":
		r.ParseForm()
		client, secret, basic := r.BasicAuth()
		client, _ = url.QueryUnescape(client)
		secret, _ = url.QueryUnescape(secret)
		if x.inForm {
			client, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
		}
		q := x.left[r.PostForm.Get("code")]
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		switch {
		case basic == x.inForm || client != "crm" || secret != x.secret:
			refuses("invalid_client")
			return
		case q == nil || q.Get("redirect_uri") != r.PostForm.Get("redirect_uri") || q.Get("code_challenge") != b64(sum[:]):
			refuses("invalid_grant")
			return
		}
		delete(x.left, r.PostForm.Get("code"))
		json.NewEncoder(w).Encode(Row{"access_token": "x", "token_type": "Bearer", "id_token": x.token(q.Get("nonce"))})
	default:
		http.NotFound(w, r)
	}
}
func (x *issuerStandIn) token(nonce string) string {
	now := x.now()
	body := map[string]any{"iss": x.issuer, "aud": "crm", "exp": now.Add(5 * time.Minute).Unix(), "iat": now.Unix(), "nonce": nonce}
	maps.Copy(body, x.who)
	head := map[string]any{"alg": "RS256", "kid": x.id}
	if x.curve {
		head = map[string]any{"alg": "ES256", "kid": x.id + "-ec"}
	}
	if x.claims != nil {
		x.claims(body)
	}
	if x.head != nil {
		x.head(head)
	}
	h, _ := json.Marshal(head)
	b, _ := json.Marshal(body)
	text := b64(h) + "." + b64(b)
	sum := sha256.Sum256([]byte(text))
	if x.curve {
		r, s, _ := ecdsa.Sign(rand.Reader, x.ec, sum[:])
		return text + "." + b64(append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...))
	}
	key := x.rsa
	if x.foreign {
		key, _ = rsa.GenerateKey(rand.Reader, 2048)
	}
	sign, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	return text + "." + b64(sign)
}
func (x *issuerStandIn) is(sub, email string, verified any) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.who = map[string]any{"sub": sub, "email": email}
	if verified != nil {
		x.who["email_verified"] = verified
	}
}
func (x *issuerStandIn) lies(claims, head func(map[string]any)) {
	x.mu.Lock()
	x.claims, x.head = claims, head
	x.mu.Unlock()
}

// leave starts a sign-in and returns the address with which the provider sends
// the browser back.
func (x *issuerStandIn) leave(g *guest, next string) string {
	x.t.Helper()
	out := g.get("/app/login/provider?next="+url.QueryEscape(next), 303)
	u, e := url.Parse(out.to)
	if e != nil || !strings.HasPrefix(out.to, x.URL+"/ask?") {
		x.t.Fatal(out.to)
	}
	q := u.Query()
	if q.Get("tenant") != "a" || q.Get("client_id") != "crm" || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("redirect_uri") != "http://localhost/app/login/provider" || !strings.Contains(q.Get("scope"), "openid") {
		x.t.Fatal(out.to)
	}
	code := tokenHash(q.Get("state"))[:20]
	x.mu.Lock()
	x.left[code] = q
	x.mu.Unlock()
	return "/app/login/provider?" + url.Values{"code": {code}, "state": {q.Get("state")}}.Encode()
}
func (x *issuerStandIn) enter(g *guest, code int) heard {
	x.t.Helper()
	return g.get(x.leave(g, "/app/opportunities"), code)
}

func signOnPorch(t *testing.T, x *issuerStandIn, more func(*Options)) *porch {
	at, _ := url.Parse(x.URL)
	p := newPorch(t, func(o *Options) {
		o.InsideServices, o.FileDirectory = []string{at.Host}, t.TempDir()
		if more != nil {
			more(o)
		}
	})
	x.now = p.clock
	return p
}
func (x *issuerStandIn) connect(boss *guest, more ...string) heard {
	x.t.Helper()
	form := twos([]string{"do", "connect", "name", "Harbour", "issuer", x.URL, "client", "crm", "secret", x.secret, "old", testWords})
	for i := 0; i < len(more); i += 2 {
		form.Set(more[i], more[i+1])
	}
	return boss.do("POST", "/app/access/provider", form)
}

func TestAccountSignOn(t *testing.T) {
	x := newIssuer(t)
	p := signOnPorch(t, x, nil)
	p.guest("10.0.0.2").get("/app/login/provider", 303)
	boss := p.boss()
	lacks(t, p.guest("10.0.0.2").get("/app/login", 200).body, "/login/provider")
	page := boss.get("/app/access?tab=provider", 200).body
	holds(t, page, "http://localhost/app/login/provider")
	holds(t, page, "Connect your identity provider")

	// What is wrong is said before anything is kept.
	for _, c := range [][3]string{{"old", "wrong", "password is not right"}, {"name", " ", "short name"}, {"issuer", "https://10.0.0.1", "inside the network"}, {"issuer", "http://id.example.com", "https://"}, {"issuer", x.URL + "/other", "404"}, {"client", "", "client ID"}, {"secret", "", "secret"}} {
		out := x.connect(boss, c[0], c[1])
		if out.code != 200 {
			t.Fatal(c, out.code, out.to)
		}
		boss.says(out, c[2])
		lacks(t, out.body, "the secret &amp; more")
	}
	x.issuer = "https://somebody.example"
	boss.says(x.connect(boss), "calls itself https://somebody.example")
	x.issuer = x.URL
	if p.a.door.house() != nil {
		t.Fatal("kept something that does not work")
	}
	if out := x.connect(boss, "issuer", x.URL+issuerPath); out.code != 303 || !strings.Contains(out.to, "done=connect") {
		t.Fatal(out.code, said(out.body))
	}
	page = boss.get("/app/access?tab=provider&done=connect", 200).body
	holds(t, page, "/app/login/provider?next=%2fapp%2faccess%3ftab%3dprovider")
	holds(t, page, "nobody came in with it yet")
	lacks(t, page, "the secret")
	if on := p.a.door.house(); on.Secret == "" || strings.Contains(on.Secret, "secret") || on.Proven {
		t.Fatal(on)
	}

	// Only somebody with an account comes in, by a confirmed address.
	maya := p.guest("10.0.0.2")
	holds(t, maya.get("/app/login?next=/app/opportunities", 200).body, "Sign in with Harbour")
	x.is("s-maya", "Maya@Example.com", true)
	maya.says(x.enter(maya, 422), "Nobody here has the email address maya@example.com")
	invited := boss.link(boss.post("/app/access", 200, "do", "invite", "user", "2", "login", "maya@example.com", "role", "rep"))
	x.is("s-maya", "maya@example.com", nil)
	maya.says(x.enter(maya, 422), "did not confirm")
	x.is("s-maya", "maya@example.com", false)
	maya.says(x.enter(maya, 422), "did not confirm")
	x.is("s-maya", "", true)
	maya.says(x.enter(maya, 422), "did not say what your email address is")
	x.is("s-maya", "maya@example.com", true)
	if out := x.enter(maya, 303); out.to != "/app/opportunities" {
		t.Fatal(out.to)
	}
	maya.get("/app/opportunities", 200)
	holds(t, maya.get("/app/my_access", 200).body, "You sign in with Harbour")
	p.guest("10.0.0.3").get(invited, 410)
	holds(t, boss.get("/app/access?tab=provider", 200).body, "1 person came")

	// From now on the name at the provider counts, not the address.
	x.is("s-maya", "maya.new@example.com", true)
	x.enter(p.guest("10.0.0.2"), 303)
	x.is("s-other", "maya@example.com", true)
	maya.says(x.enter(p.guest("10.0.0.2"), 422), "knows somebody else")
	id := p.id("maya@example.com")
	holds(t, boss.get("/app/access?person="+id, 200).body, "Take in again from Harbour")
	boss.says(boss.post("/app/access", 200, "do", "forget", "person", id), "taken in again")
	maya.get("/app/opportunities", 303)
	x.enter(maya, 303)
	x.is("s-maya", "maya@example.com", true)
	x.enter(p.guest("10.0.0.2"), 422)
	x.is("s-other", "maya@example.com", true)
	boss.post("/app/access", 200, "do", "stop", "person", id)
	maya.says(x.enter(maya, 422), "Your access was stopped")
	boss.post("/app/access", 200, "do", "back", "person", id)
	x.enter(maya, 303)

	// It is still there after a restart, and only an administrator changes it.
	p.a.Close()
	p.start(false)
	x.enter(maya, 303)
	if out := maya.do("POST", "/app/access/provider", twos([]string{"do", "remove", "old", testWords})); out.code < 400 {
		t.Fatal("a seller removed the provider: ", out.code)
	}
	if out := p.guest("10.0.0.5").do("POST", "/app/access/provider", twos([]string{"do", "remove"})); out.code != 303 || !strings.Contains(out.to, "/login") {
		t.Fatal(out.code, out.to)
	}

	// Removing it leaves people without a password outside.
	boss.post("/app/access/provider", 303, "do", "remove", "old", testWords)
	p.guest("10.0.0.2").get("/app/login/provider", 303)
	log := boss.get("/app/access?tab=log", 200).body
	for _, s := range []string{"Set up the sign-in with Harbour", "Signed in with Harbour", "Refused after Harbour", "Removed the sign-in with Harbour"} {
		holds(t, log, s)
	}
	lacks(t, log, x.secret)
}

// A token counts only when everything about it is right.
func TestAccountSignOnTokens(t *testing.T) {
	x := newIssuer(t)
	p := signOnPorch(t, x, nil)
	boss := p.boss()
	x.connect(boss)
	boss.post("/app/access", 200, "do", "invite", "user", "2", "login", "maya@example.com", "role", "rep")
	x.is("s-maya", "maya@example.com", true)
	g := p.guest("10.0.0.2")
	// An answer that names another provider than the one that was asked is refused
	// before its code goes anywhere, and so is one without a code.
	back := x.leave(g, "/app/opportunities")
	g.get(back+"&iss="+url.QueryEscape("https://other.example"), 502)
	if len(x.left) != 1 {
		t.Fatal("the code was used")
	}
	g.get(strings.Replace(x.leave(g, "/app/opportunities"), "code=", "none=", 1), 502)
	clear(x.left)
	set := func(k string, v any) func(map[string]any) { return func(m map[string]any) { m[k] = v } }
	soon := func(d time.Duration) int64 { return p.clock().Add(d).Unix() }
	for name, lie := range map[string][2]func(map[string]any){
		"issuer":    {set("iss", "https://other.example")},
		"audience":  {set("aud", "another")},
		"nobody":    {set("aud", nil)},
		"several":   {set("aud", []string{"crm", "another"})},
		"party":     {set("azp", "another")},
		"old":       {set("exp", soon(-3*time.Minute))},
		"no end":    {set("exp", 0)},
		"future":    {set("iat", soon(10*time.Minute))},
		"not yet":   {set("nbf", soon(10*time.Minute))},
		"no moment": {set("iat", 0)},
		"nonce":     {set("nonce", "another")},
		"no nonce":  {set("nonce", "")},
		"no person": {set("sub", "")},
		"none":      {nil, set("alg", "none")},
		"shared":    {nil, set("alg", "HS256")},
		"other alg": {nil, set("alg", "ES256")},
		"critical":  {nil, set("crit", []string{"b64"})},
		"key":       {nil, set("kid", "unknown")},
	} {
		x.lies(lie[0], lie[1])
		if out := x.enter(g, 502); !strings.Contains(said(out.body), "could not agree") {
			t.Fatal(name, said(out.body))
		}
	}
	x.lies(nil, nil)
	x.foreign = true
	x.enter(g, 502)
	x.foreign = false
	if len(g.cookies) != 0 {
		t.Fatal("something stayed behind: ", g.cookies)
	}
	x.lies(set("aud", []string{"crm", "another"}), nil)
	x.claims = func(m map[string]any) { m["aud"], m["azp"] = []string{"crm", "another"}, "crm" }
	x.enter(g, 303)
	x.lies(nil, nil)
	x.curve = true
	x.enter(p.guest("10.0.0.2"), 303)
	x.curve = false

	// New keys are found, and unknown ones are not looked up on every request.
	x.mu.Lock()
	x.rsa, _ = rsa.GenerateKey(rand.Reader, 2048)
	x.id = "two"
	x.mu.Unlock()
	p.later(2 * time.Minute)
	x.enter(p.guest("10.0.0.2"), 303)
	x.lies(nil, set("kid", "unknown"))
	was := x.asked["/keys"]
	for range 5 {
		x.enter(g, 502)
	}
	if n := x.asked["/keys"] - was; n > 1 {
		t.Fatal("asked for keys ", n, " times")
	}
	x.lies(nil, nil)

	// The way back works once, in the same browser, and not for long.
	g = p.guest("10.0.0.2")
	back = x.leave(g, "/app/opportunities")
	p.guest("10.0.0.6").get(back, 422)
	g.get(strings.Replace(back, "state=", "state=x", 1), 422)
	kept := maps.Clone(g.cookies)
	g.get(back, 303)
	g.cookies = kept
	g.get(back, 422)
	g = p.guest("10.0.0.2")
	back = x.leave(g, "/app/opportunities")
	p.later(11 * time.Minute)
	g.says(g.get(back, 422), "took too long")
	g = p.guest("10.0.0.2")
	back = x.leave(g, "/app/opportunities")
	u, _ := url.Parse(back)
	g.says(g.get("/app/login/provider?error=access_denied&state="+url.QueryEscape(u.Query().Get("state")), 422), "did not let you in")
	// Nobody is sent to another site afterwards.
	if out := g.get(x.leave(g, "https://evil.example/"), 303); strings.Contains(out.to, "evil") {
		t.Fatal(out.to)
	}
	if out := g.get(x.leave(g, "//evil.example/"), 303); strings.Contains(out.to, "evil") {
		t.Fatal(out.to)
	}

	// A wrong secret is told to administrators, in the log.
	x.secret = "another"
	x.enter(p.guest("10.0.0.2"), 502)
	holds(t, boss.get("/app/access?tab=log", 200).body, "does not take the client ID and the secret")
	x.inForm = true
	p.later(2 * time.Hour)
	x.connect(p.signed("10.0.0.1", "boss@example.com", testWords))
	x.enter(p.guest("10.0.0.2"), 303)

	// Somebody cannot fill the memory of the server with sign-ins.
	flood := p.guest("10.0.0.66")
	for i := 0; ; i++ {
		if out := flood.do("GET", "/app/login/provider", nil); out.code == 429 {
			break
		} else if i > mostPending {
			t.Fatal("no end to it")
		}
	}
	x.leave(p.guest("10.0.0.2"), "/")
}

// Where only the provider counts, administrators keep a way in.
func TestAccountSignOnOnly(t *testing.T) {
	x := newIssuer(t)
	p := signOnPorch(t, x, nil)
	boss := p.boss()
	p.person(boss, "maya@example.com", "2", "rep")
	maya := p.signed("10.0.0.2", "maya@example.com", testWords)
	x.connect(boss)
	boss.says(boss.post("/app/access/provider", 200, "do", "only", "old", testWords), "once yourself first")
	x.is("s-boss", "boss@example.com", true)
	x.enter(boss, 303)
	boss.says(boss.post("/app/access/provider", 200, "do", "only", "old", "wrong"), "not right")
	boss.post("/app/access/provider", 303, "do", "only", "old", testWords)
	maya.get("/app/opportunities", 303)
	maya.says(maya.post("/app/login", 422, "login", "maya@example.com", "password", testWords), "Passwords are closed here")
	wrong := maya.post("/app/login", 422, "login", "maya@example.com", "password", otherWords)
	lacks(t, said(wrong.body), "closed")
	boss.says(boss.post("/app/access", 200, "do", "link", "person", p.id("maya@example.com")), "needs no password")
	boss.says(boss.post("/app/access", 200, "do", "invite", "user", "3", "login", "short", "role", "rep"), "Use the email address")
	out := boss.post("/app/access", 200, "do", "invite", "user", "3", "login", "rosa@example.com", "role", "rep")
	boss.says(out, "can now sign in with Harbour")
	lacks(t, out.body, "join?key")
	x.is("s-rosa", "rosa@example.com", true)
	x.enter(p.guest("10.0.0.3"), 303)
	x.is("s-maya", "maya@example.com", true)
	x.enter(maya, 303)
	for range 5 {
		p.later(5 * time.Hour)
		if out := maya.do("GET", "/app/opportunities", nil); out.code == 303 {
			break
		}
	}
	maya.get("/app/opportunities", 303)
	p.signed("10.0.0.1", "boss@example.com", testWords)
	if _, e := p.a.Invite("boss@example.com", "admin", 1); e != nil {
		t.Fatal(e)
	}

	// Another secret has to prove itself again, and does not keep anybody out.
	boss = p.signed("10.0.0.1", "boss@example.com", testWords)
	if out := x.connect(boss, "secret", "", "name", "Quay"); out.code != 303 || !strings.Contains(out.to, "done=connect") {
		t.Fatal(out.to, said(out.body))
	}
	p.guest("10.0.0.4").get("/app/login", 200)
	if on := p.a.door.house(); on.Name != "Quay" || !on.Only || !on.Proven {
		t.Fatal(on)
	}
	x.connect(boss)
	p.guest("10.0.0.4").get("/app/login", 200)
	if on := p.a.door.house(); on.Only || on.Proven {
		t.Fatal(on)
	}
	p.signed("10.0.0.2", "maya@example.com", testWords)

	// A role that needs a passkey still needs it.
	if out := boss.do("POST", "/app/access?tab=roles", twos([]string{"do", "require", "role", "rep", "on", "yes"})); out.code != 200 {
		t.Fatal(out.code)
	}
	g := p.guest("10.0.0.2")
	if out := x.enter(g, 303); !strings.Contains(out.to, "/app/login?step") {
		t.Fatal(out.to)
	}
	g.get("/app/opportunities", 303)
}

// A database from before gets what it needs, and keeps its people.
func TestAccountSignOnUpgrade(t *testing.T) {
	x := newIssuer(t)
	p := signOnPorch(t, x, nil)
	if p.a.db == nil {
		t.Skip("a file has no columns")
	}
	p.boss()
	if _, e := p.a.db.Exec("ALTER TABLE " + p.a.db.schema + "access_control DROP COLUMN provider"); e != nil {
		t.Fatal(e)
	}
	p.a.Close()
	p.start(false)
	boss := p.signed("10.0.0.1", "boss@example.com", testWords)
	if out := x.connect(boss); out.code != 303 {
		t.Fatal(said(out.body))
	}
	x.is("s-boss", "boss@example.com", true)
	x.enter(boss, 303)
}

// A key that is too weak, meant for something else or for another way to sign
// proves nothing, also when the signature itself is right.
func TestKeysOfAnIssuer(t *testing.T) {
	b64 := base64.RawURLEncoding.EncodeToString
	sum := sha256.Sum256([]byte("who this is"))
	of := func(bits int) (issuerKey, []byte) {
		t.Helper()
		key, e := rsa.GenerateKey(rand.Reader, bits)
		if e != nil {
			t.Fatal(e)
		}
		s, e := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
		if e != nil {
			t.Fatal(e)
		}
		return issuerKey{Kind: "RSA", N: b64(key.N.Bytes()), E: b64(big.NewInt(int64(key.E)).Bytes())}, s
	}
	good, right := of(2048)
	weak, small := of(1024)
	pair, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	m, n, e := ecdsa.Sign(rand.Reader, pair, sum[:])
	if e != nil {
		t.Fatal(e)
	}
	curve := issuerKey{Kind: "EC", Curve: "P-256", X: b64(pair.X.FillBytes(make([]byte, 32))), Y: b64(pair.Y.FillBytes(make([]byte, 32)))}
	short := append(m.FillBytes(make([]byte, 32)), n.FillBytes(make([]byte, 32))...)
	with := func(k issuerKey, change func(*issuerKey)) issuerKey { change(&k); return k }
	for name, c := range map[string]struct {
		key  issuerKey
		alg  string
		sign []byte
		want bool
	}{
		"right":                 {good, "RS256", right, true},
		"right and named":       {with(good, func(k *issuerKey) { k.Use, k.Alg = "sig", "RS256" }), "RS256", right, true},
		"right with a curve":    {curve, "ES256", short, true},
		"too weak":              {weak, "RS256", small, false},
		"for hiding":            {with(good, func(k *issuerKey) { k.Use = "enc" }), "RS256", right, false},
		"for another algorithm": {with(good, func(k *issuerKey) { k.Alg = "RS512" }), "RS256", right, false},
		"of another kind":       {with(good, func(k *issuerKey) { k.Kind = "EC" }), "RS256", right, false},
		"no kind of curve":      {with(curve, func(k *issuerKey) { k.Kind = "RSA" }), "ES256", short, false},
		"another curve":         {with(curve, func(k *issuerKey) { k.Curve = "P-384" }), "ES256", short, false},
		"a longer signature":    {curve, "ES256", append(slices.Clone(short), 0), false},
		"no signature":          {curve, "ES256", nil, false},
		"a number too large":    {with(curve, func(k *issuerKey) { k.X = b64(append([]byte{1}, make([]byte, 32)...)) }), "ES256", short, false},
		"not a point":           {with(curve, func(k *issuerKey) { k.X = k.Y }), "ES256", short, false},
		"no algorithm":          {good, "none", nil, false},
	} {
		if got := c.key.signed(c.alg, sum[:], c.sign); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
