package binnenkern

import (
	"cmp"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// signOn lets people come in through the identity provider of their company,
// with OpenID Connect or SAML. An administrator sets it up while the application runs.
// It only says who somebody is. Who may come in, and with which role, stays
// with the People page.
type signOn struct {
	Name string `json:"name"`
	// Kind is empty for OpenID Connect.
	Kind   string `json:"kind,omitempty"`
	Issuer string `json:"issuer"`
	Client string `json:"client,omitempty"`
	// With SAML, Address is where people sign in, Keys are the certificates of
	// the provider, and From is where it says so itself.
	Address string   `json:"address,omitempty"`
	Keys    []string `json:"keys,omitempty"`
	From    string   `json:"from,omitempty"`
	// Secret is encrypted with a key that is not in the database.
	Secret string `json:"secret,omitempty"`
	// Trust takes an address that the provider does not call confirmed.
	Trust bool `json:"trust,omitempty"`
	// Only closes the passwords of everybody who is not an administrator.
	Only bool `json:"only,omitempty"`
	// Proven says that somebody came in with these settings.
	Proven bool      `json:"proven,omitempty"`
	Since  time.Time `json:"since"`
}

// issuerDoc is what a provider says about itself.
type issuerDoc struct {
	Issuer string   `json:"issuer"`
	Asks   string   `json:"authorization_endpoint"`
	Tokens string   `json:"token_endpoint"`
	Keys   string   `json:"jwks_uri"`
	Ways   []string `json:"token_endpoint_auth_methods_supported"`
}
type issuerKey struct {
	Kind  string `json:"kty"`
	ID    string `json:"kid"`
	Use   string `json:"use"`
	Alg   string `json:"alg"`
	Curve string `json:"crv"`
	N     string `json:"n"`
	E     string `json:"e"`
	X     string `json:"x"`
	Y     string `json:"y"`
}

// issuerKnown keeps what a provider said, so that not every sign-in asks again.
type issuerKnown struct {
	mu       sync.Mutex
	address  string
	doc      *issuerDoc
	docAt    time.Time
	keys     []issuerKey
	keysAt   time.Time
	keysFrom string
	// reading holds a place for everybody whose answer is read now.
	reading chan struct{}
}

// signOnAsked is what this server remembers between leaving for the provider
// and coming back.
type signOnAsked struct {
	Nonce, Verifier, Next, Back string
	Since                       time.Time
	// Answer and Fault are what came of it with SAML, where the answer does not
	// come with the browser that waits for it.
	Answer *signOnClaims `json:",omitempty"`
	Fault  string        `json:",omitempty"`
}

// signOnClaims is what a provider says about a person, once it is checked.
type signOnClaims struct {
	Issuer   string          `json:"iss"`
	Subject  string          `json:"sub"`
	Audience json.RawMessage `json:"aud"`
	Party    string          `json:"azp"`
	Expires  float64         `json:"exp"`
	Issued   float64         `json:"iat"`
	From     float64         `json:"nbf"`
	Nonce    string          `json:"nonce"`
	Email    string          `json:"email"`
	Verified any             `json:"email_verified"`
	// Loose tells that the subject is an address, which somebody else can have
	// later on. Then the address decides every time.
	Loose bool `json:"loose,omitempty"`
}

const (
	signOnKind   = "provider"
	signOnCookie = "_from"
	issuerFresh  = time.Hour
	keysAgain    = time.Minute
	clockApart   = 2 * time.Minute
	mostSaid     = 1 << 20
	// Where only the provider lets people in, it is asked again every day. So
	// somebody who left the company is out here as well, soon.
	signOnLife = 24 * time.Hour
)

// house is how people come in through their company, or nothing.
func (b *book) house() *signOn {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.through
}

// closes tells whether the password of an account no longer counts.
func (on *signOn) closes(x *account) bool {
	return on != nil && on.Only && x != nil && !x.Program && x.Role != "admin"
}
func (on *signOn) refusal() error {
	return refuse("Passwords are closed here. Sign in with %s.", on.Name)
}

// lasts is how long a session goes on at most.
func (b *book) lasts(x *account) time.Duration {
	if b.house().closes(x) {
		return signOnLife
	}
	return sessionLife
}

// signOnBack is the one address to which a provider sends people back. All
// companies of a workspace share it.
func (a *Engine) signOnBack(r *http.Request) string {
	return a.publicBase(r) + "/" + a.main().opt.AppPrefix + "/login/provider"
}

// publicBase is where people open the application.
func (a *Engine) publicBase(r *http.Request) string {
	switch {
	case a.opt.Address != "":
		return a.opt.Address
	case a.overHTTPS(r):
		return "https://" + r.Host
	}
	return "http://" + r.Host
}

func (a *Engine) signOnContext(issuer string) []byte {
	m := a.main()
	return encode([]string{m.config.Name, m.opt.Tenant, "sign-on", issuer})
}

// askIssuer reads one answer of a provider. An administrator typed its address,
// so it has the same limits as every other address outside.
func (a *Engine) askIssuer(ctx context.Context, address string, form url.Values, prepare func(*http.Request), out any) error {
	raw, e := a.askRaw(ctx, address, form, "application/json", prepare)
	if e != nil {
		return e
	}
	if json.Unmarshal(raw, out) != nil {
		u, _ := url.Parse(strings.TrimSpace(address))
		return fmt.Errorf("%s does not answer in a way that can be read", u.Host)
	}
	return nil
}
func (a *Engine) askRaw(ctx context.Context, address string, form url.Values, accept string, prepare func(*http.Request)) ([]byte, error) {
	u, e := a.serviceAddress(address)
	if e != nil {
		if errors.Is(e, errInside) {
			e = refuse("The address %s is inside the network of the server.", address)
		}
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	method, body := "GET", ""
	if form != nil {
		method, body = "POST", form.Encode()
	}
	req, e := http.NewRequestWithContext(ctx, method, u.String(), strings.NewReader(body))
	if e != nil {
		return nil, e
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "Binnenkern")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if prepare != nil {
		prepare(req)
	}
	res, e := a.serviceClient(u).Do(req)
	if e != nil {
		if errors.Is(e, errInside) {
			return nil, refuse("The address %s is inside the network of the server.", u.Host)
		}
		return nil, fmt.Errorf("%s does not answer", u.Host)
	}
	defer res.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(res.Body, mostSaid+1))
	if e != nil || len(raw) > mostSaid {
		return nil, fmt.Errorf("%s does not answer in a way that can be read", u.Host)
	}
	if res.StatusCode != http.StatusOK {
		var said struct {
			Error string `json:"error"`
		}
		json.Unmarshal(raw, &said)
		return nil, &issuerRefusal{u.Host, res.StatusCode, cut(cleanLine(said.Error), 60)}
	}
	return raw, nil
}

type issuerRefusal struct {
	host string
	code int
	word string
}

func (e *issuerRefusal) Error() string {
	return strings.TrimSpace(fmt.Sprintf("%s answered %d %s", e.host, e.code, e.word))
}

const issuerPath = "/.well-known/openid-configuration"

// meet reads what a provider says about itself, and checks that it is the one
// that was asked for.
func (a *Engine) meet(ctx context.Context, issuer string) (*issuerDoc, error) {
	base := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(issuer), issuerPath), "/")
	doc := &issuerDoc{}
	if e := a.askIssuer(ctx, base+issuerPath, nil, nil, doc); e != nil {
		return nil, e
	}
	if strings.TrimSuffix(doc.Issuer, "/") != base {
		return nil, refuse("This provider calls itself %s. Enter exactly that address.", cut(cleanLine(cmp.Or(doc.Issuer, "nothing")), 200))
	}
	for _, address := range []string{doc.Asks, doc.Tokens, doc.Keys} {
		if _, e := a.serviceAddress(address); e != nil {
			return nil, refuse("This provider does not say where people sign in, or names an address that cannot be used.")
		}
	}
	if u, _ := url.Parse(doc.Asks); u.Fragment != "" {
		return nil, refuse("This provider does not say where people sign in.")
	}
	return doc, nil
}

// issuer is what the provider said about itself in the last hour.
func (a *Engine) issuer(ctx context.Context, on *signOn) (*issuerDoc, error) {
	k := &a.door.issuers
	k.mu.Lock()
	doc := k.doc
	if k.address != on.Issuer || a.door.time().Sub(k.docAt) > issuerFresh {
		doc = nil
	}
	k.mu.Unlock()
	if doc != nil {
		return doc, nil
	}
	doc, e := a.meet(ctx, on.Issuer)
	if e != nil {
		return nil, e
	}
	k.mu.Lock()
	k.address, k.doc, k.docAt = on.Issuer, doc, a.door.time()
	k.mu.Unlock()
	return doc, nil
}

// issuerKeys returns the keys with which a provider signs. A provider changes
// them now and then, so an unknown one is looked up, but not on every request.
func (a *Engine) issuerKeys(ctx context.Context, doc *issuerDoc, id string) ([]issuerKey, error) {
	k := &a.door.issuers
	now := a.door.time()
	k.mu.Lock()
	keys, age := k.keys, now.Sub(k.keysAt)
	if k.keysFrom != doc.Keys {
		keys = nil
	}
	k.mu.Unlock()
	known := slices.ContainsFunc(keys, func(x issuerKey) bool { return x.ID == id })
	if keys != nil && (known && age < issuerFresh || !known && age < keysAgain) {
		return keys, nil
	}
	var said struct {
		Keys []issuerKey `json:"keys"`
	}
	if e := a.askIssuer(ctx, doc.Keys, nil, nil, &said); e != nil {
		return nil, e
	}
	k.mu.Lock()
	k.keys, k.keysAt, k.keysFrom = append([]issuerKey{}, said.Keys...), now, doc.Keys
	k.mu.Unlock()
	return said.Keys, nil
}

// signed checks the signature under a token of a provider.
func (k issuerKey) signed(alg string, sum, signature []byte) bool {
	number := func(s string) *big.Int {
		b, e := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
		if e != nil {
			return new(big.Int)
		}
		return new(big.Int).SetBytes(b)
	}
	if k.Use != "" && k.Use != "sig" || k.Alg != "" && k.Alg != alg {
		return false
	}
	switch alg {
	case "RS256":
		n, e := number(k.N), number(k.E)
		if k.Kind != "RSA" || n.BitLen() < 2048 || n.BitLen() > 8192 || !e.IsInt64() || e.Int64() < 3 || e.Int64() > 1<<31-1 {
			return false
		}
		return rsa.VerifyPKCS1v15(&rsa.PublicKey{N: n, E: int(e.Int64())}, crypto.SHA256, sum, signature) == nil
	case "ES256":
		if k.Kind != "EC" || k.Curve != "P-256" || len(signature) != 64 {
			return false
		}
		x, y := number(k.X), number(k.Y)
		if x.BitLen() > 256 || y.BitLen() > 256 {
			return false
		}
		point := append([]byte{4}, append(x.FillBytes(make([]byte, 32)), y.FillBytes(make([]byte, 32))...)...)
		key, e := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), point)
		return e == nil && ecdsa.Verify(key, sum, new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:]))
	}
	return false
}

// readToken checks everything that OpenID Connect asks for in a token about a
// person.
func (a *Engine) readToken(ctx context.Context, on *signOn, doc *issuerDoc, token, nonce string) (*signOnClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || len(token) > 64*1024 {
		return nil, fmt.Errorf("no token about a person")
	}
	var head struct {
		Alg  string          `json:"alg"`
		ID   string          `json:"kid"`
		Crit json.RawMessage `json:"crit"`
	}
	first, e := base64.RawURLEncoding.DecodeString(parts[0])
	body, f := base64.RawURLEncoding.DecodeString(parts[1])
	signature, g := base64.RawURLEncoding.DecodeString(parts[2])
	c := &signOnClaims{}
	if e != nil || f != nil || g != nil || json.Unmarshal(first, &head) != nil || head.Crit != nil || json.Unmarshal(body, c) != nil {
		return nil, fmt.Errorf("a token that cannot be read")
	}
	if head.Alg != "RS256" && head.Alg != "ES256" {
		return nil, fmt.Errorf("a token signed with %q, and only RS256 and ES256 count", cut(cleanLine(head.Alg), 20))
	}
	keys, e := a.issuerKeys(ctx, doc, head.ID)
	if e != nil {
		return nil, e
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !slices.ContainsFunc(keys, func(k issuerKey) bool {
		return (head.ID == "" || k.ID == head.ID) && k.signed(head.Alg, sum[:], signature)
	}) {
		return nil, fmt.Errorf("a token with a signature that is not right")
	}
	var one string
	var many []string
	if json.Unmarshal(c.Audience, &one) == nil {
		many = []string{one}
	} else if json.Unmarshal(c.Audience, &many) != nil {
		return nil, fmt.Errorf("a token for nobody")
	}
	now, moment := a.door.time(), func(v float64) time.Time { return time.Unix(int64(v), 0) }
	switch {
	case c.Issuer != doc.Issuer:
		return nil, fmt.Errorf("a token of another provider")
	case !slices.Contains(many, on.Client) || len(many) > 1 && c.Party != on.Client || c.Party != "" && c.Party != on.Client:
		return nil, fmt.Errorf("a token for another application")
	case !now.Before(moment(c.Expires).Add(clockApart)):
		return nil, fmt.Errorf("a token that is too old. Check the clock of the server")
	case c.Issued == 0 || moment(c.Issued).After(now.Add(clockApart)) || moment(c.From).After(now.Add(clockApart)):
		return nil, fmt.Errorf("a token from the future. Check the clock of the server")
	case subtle.ConstantTimeCompare([]byte(c.Nonce), []byte(nonce)) != 1:
		return nil, fmt.Errorf("a token for another sign-in")
	case c.Subject == "" || len(c.Subject) > 255 || strings.ContainsFunc(c.Subject, unicode.IsControl):
		return nil, fmt.Errorf("a token without a person")
	}
	return c, nil
}

// signOnHTTP sends somebody to the provider, and takes them in when they come
// back.
func (a *Engine) signOnHTTP(w http.ResponseWriter, r *http.Request, v *visit) {
	b := a.door
	on := b.house()
	if r.Method != "GET" {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	if on == nil {
		http.Redirect(w, r, "/"+a.opt.AppPrefix+"/login", http.StatusSeeOther)
		return
	}
	// What the provider answered belongs in the log of the server. The person
	// gets to read what they can do.
	back := false
	stop := func(e error, next string) {
		code := wrongCode(w, e)
		text := complain(e)
		if !errors.Is(e, errAccount) && code != http.StatusTooManyRequests {
			code, text = http.StatusBadGateway, on.Name+" and this application could not agree. Try again in a moment. If it stays this way, tell an administrator."
			// Before anybody left there is nothing worth keeping, and a flood of
			// requests would fill the list.
			if !back {
				log.Print("accounts: ", on.Name, ": ", e)
			} else if e := b.store.change(r.Context(), func(t accountTx) error {
				return t.note(accountNote{At: b.time(), What: cut("Sign-in with "+on.Name+" failed: "+e.Error(), 300), Address: v.address, Device: v.device})
			}); e != nil {
				log.Print("accounts: ", e)
			}
		}
		a.doorPage(w, code, "login", Row{"Next": cmp.Or(next, a.inward("")), "Wrong": text, "Mails": a.mailsLinks()})
	}
	if !q.Has("state") {
		to, token, e := a.signOnStart(r, on, a.inward(q.Get("next")), v)
		if e != nil {
			stop(e, a.inward(q.Get("next")))
			return
		}
		a.writeNamed(w, r, signOnCookie, token)
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	token := a.readNamed(r, signOnCookie)
	asked, e := b.signOnAsked(r.Context(), on, token, q.Get("state"))
	if e != nil {
		stop(e, "")
		return
	}
	back = true
	a.writeNamed(w, r, signOnCookie, "")
	made, step, e := a.signOnReturn(r.Context(), on, asked, q, v)
	if e != nil {
		stop(e, asked.Next)
		return
	}
	if step != "" {
		a.writeNamed(w, r, stepCookie, made)
		http.Redirect(w, r, "/"+a.opt.AppPrefix+"/login?step&next="+url.QueryEscape(asked.Next), http.StatusSeeOther)
		return
	}
	a.settleIn(w, r, v, made)
	// This address was checked before anybody left with it.
	http.Redirect(w, r, asked.Next, http.StatusSeeOther)
}

// signOnStart remembers who leaves, and returns where to.
func (a *Engine) signOnStart(r *http.Request, on *signOn, next string, v *visit) (to, token string, e error) {
	b := a.door
	var doc *issuerDoc
	if !on.saml() {
		if doc, e = a.issuer(r.Context(), on); e != nil {
			// Words for an administrator who types an address are not for
			// everybody.
			return "", "", fmt.Errorf("%s", e)
		}
	}
	token, hash := newToken()
	nonce, _ := newToken()
	verifier, _ := newToken()
	back := a.signOnBack(r)
	if on.saml() {
		back, hash = a.samlBack(r), samlAsked(challenge(token))
	}
	body := string(encode(signOnAsked{Nonce: nonce, Verifier: verifier, Next: next, Back: back, Since: on.Since}))
	if e = b.store.change(r.Context(), func(t accountTx) error {
		if e := t.prune(b.time()); e != nil {
			return e
		}
		n, e := t.pendings(v.address)
		if e != nil {
			return e
		}
		if n >= mostPending {
			return waiting{pendingFor}
		}
		return t.pend(pending{Hash: hash, Kind: signOnKind, Address: v.address, Expires: b.time().Add(pendingFor), Body: body})
	}); e != nil {
		return "", "", e
	}
	if on.saml() {
		to, e = samlLeave(on, back, challenge(token), b.time())
		return to, token, e
	}
	sum := sha256.Sum256([]byte(verifier))
	u, _ := url.Parse(doc.Asks)
	q := u.Query()
	for name, value := range map[string]string{"response_type": "code", "client_id": on.Client, "redirect_uri": back, "scope": "openid email profile", "state": challenge(token), "nonce": nonce, "code_challenge": raw64.EncodeToString(sum[:]), "code_challenge_method": "S256"} {
		q.Set(name, value)
	}
	u.RawQuery = q.Encode()
	return u.String(), token, nil
}

// signOnAsked finds what this browser left with, once. Another browser that
// follows the same address has no cookie and gets nowhere.
func (b *book) signOnAsked(ctx context.Context, on *signOn, token, state string) (*signOnAsked, error) {
	over := refuse("This took too long, or was started in another browser. Sign in again.")
	if token == "" || subtle.ConstantTimeCompare([]byte(state), []byte(challenge(token))) != 1 {
		return nil, over
	}
	var out *signOnAsked
	e := b.store.change(ctx, func(t accountTx) error {
		hash := tokenHash(token)
		if on.saml() {
			hash = samlAsked(state)
		}
		p, e := t.pending(hash, b.time())
		if e != nil || p == nil || p.Kind != signOnKind {
			return e
		}
		out = &signOnAsked{}
		if e = json.Unmarshal([]byte(p.Body), out); e != nil {
			return e
		}
		return t.settle(hash)
	})
	if e == nil && out == nil {
		e = over
	}
	return out, e
}

// signOnReturn trades the code for a token about the person, and lets the
// person in.
func (a *Engine) signOnReturn(ctx context.Context, on *signOn, asked *signOnAsked, q url.Values, v *visit) (made, step string, e error) {
	if word := q.Get("error"); word != "" {
		if word == "access_denied" {
			return "", "", refuse("%s did not let you in here. Ask whoever looks after it to give you this application.", on.Name)
		}
		return "", "", fmt.Errorf("it answered %s", cut(cleanLine(word), 60))
	}
	if !asked.Since.Equal(on.Since) {
		return "", "", refuse("The settings changed in the meantime. Sign in again.")
	}
	if on.saml() {
		if asked.Fault != "" || asked.Answer == nil {
			return "", "", errors.New(cmp.Or(asked.Fault, "it came back without an answer"))
		}
		return a.door.arrive(ctx, on, asked.Answer, v.visitor)
	}
	if q.Get("code") == "" || q.Has("iss") && q.Get("iss") != on.Issuer {
		return "", "", fmt.Errorf("it came back without a code of its own")
	}
	var secret string
	if e = a.unseal(a.signOnContext(on.Issuer), on.Secret, &secret); e != nil {
		return "", "", fmt.Errorf("the secret cannot be read any more. An administrator can enter it again")
	}
	doc, e := a.issuer(ctx, on)
	if e != nil {
		return "", "", fmt.Errorf("%s", e)
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "redirect_uri": {asked.Back}, "code_verifier": {asked.Verifier}}
	inForm := len(doc.Ways) > 0 && !slices.Contains(doc.Ways, "client_secret_basic")
	if inForm {
		form.Set("client_id", on.Client)
		form.Set("client_secret", secret)
	}
	var said struct {
		Token string `json:"id_token"`
	}
	if e = a.askIssuer(ctx, doc.Tokens, form, func(r *http.Request) {
		if !inForm {
			r.SetBasicAuth(url.QueryEscape(on.Client), url.QueryEscape(secret))
		}
	}, &said); e != nil {
		if no := (&issuerRefusal{}); errors.As(e, &no) && no.word == "invalid_client" {
			e = fmt.Errorf("it does not take the client ID and the secret")
		}
		return "", "", fmt.Errorf("%s", e)
	}
	c, e := a.readToken(ctx, on, doc, said.Token, asked.Nonce)
	if e != nil {
		return "", "", fmt.Errorf("%s", e)
	}
	return a.door.arrive(ctx, on, c, v.visitor)
}

// names is what stands before the name of somebody at this provider. The two ways
// have names of their own, so that they never mean each other's people.
func (on *signOn) names() string {
	if on.saml() {
		return samlKind + " " + on.Issuer + " "
	}
	return on.Issuer + " "
}

// arrive finds the account of a person whom the provider vouches for. The first
// time the email address decides, and after that the name that the provider
// never gives to somebody else.
func (b *book) arrive(ctx context.Context, on *signOn, c *signOnClaims, v visitor) (made, step string, e error) {
	now := b.time()
	var refused error
	e = b.store.change(ctx, func(t accountTx) error {
		made, step, refused = "", "", nil
		is, e := t.signOn()
		if e != nil {
			return e
		}
		if is == nil || !is.Since.Equal(on.Since) {
			refused = refuse("The settings changed in the meantime. Sign in again.")
			return nil
		}
		all, e := t.accounts()
		if e != nil {
			return e
		}
		find := func(fits func(*account) bool) *account {
			if i := slices.IndexFunc(all, func(x *account) bool { return !x.Program && fits(x) }); i >= 0 {
				return all[i]
			}
			return nil
		}
		line := accountNote{At: now, Address: v.address, Device: v.device}
		no := func(what, text string, args ...any) error {
			line.What, refused = "Refused after "+on.Name+": "+what, refuse(text, args...)
			return t.note(line)
		}
		name := on.names() + c.Subject
		x := find(func(x *account) bool { return !c.Loose && x.Provider == name })
		fresh := x == nil
		if fresh {
			address := tidyLogin(c.Email)
			sure := c.Verified == true || c.Verified == "true" || c.Verified == nil && on.Trust
			switch {
			case address == "" || !strings.Contains(address, "@"):
				return no("it gave no email address", "%s did not say what your email address is. An administrator can let it send that.", on.Name)
			case !sure:
				return no("it did not confirm the email address", "%s did not confirm your email address, so it does not count here. Tell an administrator.", on.Name)
			}
			if x = find(func(x *account) bool { return x.Login == address }); x == nil {
				x = listedAt(all, address)
			}
			if x == nil {
				return no("nobody here has this email address", "Nobody here has the email address %s. Ask an administrator to invite you.", address)
			}
			line.Account, line.Who = x.ID, x.Login
			if before, ok := strings.CutPrefix(x.Provider, on.names()); ok && !(c.Loose && strings.Contains(before, "@")) {
				return no("the address belongs to somebody else there than before", "%s knows somebody else with your email address. Ask an administrator to take you in again.", on.Name)
			}
		}
		line.Account, line.Who = x.ID, x.Login
		if x.Stopped || x.Expires != nil && !now.Before(*x.Expires) {
			return no("access is stopped", "Your access was stopped. Ask an administrator.")
		}
		if fresh {
			// Whoever still has an invitation for this person does not need it now.
			x.Provider = name
			if e = t.unlink(x.ID); e != nil {
				return e
			}
			if x.Role == "admin" {
				if e = t.close(); e != nil {
					return e
				}
			}
		}
		if !is.Proven {
			is.Proven = true
			if e = t.setSignOn(is); e != nil {
				return e
			}
		}
		roles, e := t.second()
		if e != nil {
			return e
		}
		if !slices.Contains(roles, x.Role) {
			made, e = b.admit(t, x, v, "Signed in with "+on.Name)
			return e
		}
		// The role asks for a passkey, whatever came before it.
		step = "second"
		if len(x.Passkeys) == 0 {
			step = "first"
		}
		if e = b.handle(t, x); e != nil {
			return e
		}
		if e = t.save(x); e != nil {
			return e
		}
		if made, e = b.begin(t, step, x.ID, v.address); e != nil {
			return e
		}
		line.What = "Came from " + on.Name + ", waiting for a passkey"
		return t.note(line)
	})
	if e == nil {
		e = refused
	}
	if e != nil {
		return "", "", e
	}
	return made, step, nil
}

// changeSignOn is for the administrator who sets up the provider. It asks the
// provider first, so it runs before the application is locked, and like every
// change of who can come in it asks for the password.
func (a *Engine) changeSignOn(w http.ResponseWriter, r *http.Request, v *visit) (*http.Request, bool) {
	// The metadata of a provider can be long.
	form, ok := formUpTo(w, r, mostSaid)
	if !ok {
		return r, true
	}
	done, e := form.Get("do"), error(nil)
	switch {
	case v.person.Secret == "":
		e = refuse("You have no password here. Another administrator can make you a link to choose one. Whoever changes this needs a way in without the provider.")
	default:
		_, e = a.door.ownPassword(r.Context(), v.account, form.Get("old"), v.visitor)
	}
	if e == nil {
		switch done {
		case "connect":
			if form.Get("kind") == samlKind {
				e = a.connectSAML(r.Context(), form, v)
			} else {
				e = a.connectSignOn(r.Context(), form, v)
			}
		case "only", "both", "remove":
			e = a.door.turnSignOn(r.Context(), done, v)
		default:
			e = refuse("Choose what to do.")
		}
	}
	if e == nil {
		http.Redirect(w, r, "/"+a.opt.AppPrefix+"/access?tab=provider&done="+done, http.StatusSeeOther)
		return r, true
	}
	if !errors.Is(e, errAccount) && !errors.As(e, &waiting{}) {
		e = refuse("This did not work: %s.", e)
	}
	v.wrong = complain(e)
	form.Del("secret")
	form.Del("old")
	v.form = form
	r = r.Clone(r.Context())
	r.Method, r.Body = "GET", http.NoBody
	r.URL.Path, r.URL.RawQuery = "/access", "tab=provider"
	return r, false
}

func (a *Engine) connectSignOn(ctx context.Context, form url.Values, v *visit) error {
	b := a.door
	was := b.house()
	on := signOn{Name: cleanLine(form.Get("name")), Client: strings.TrimSpace(form.Get("client")), Trust: form.Get("trust") == "yes", Since: b.time()}
	secret := strings.TrimSpace(form.Get("secret"))
	switch {
	case on.Name == "" || len([]rune(on.Name)) > 40:
		return refuse("Give it a short name, such as the name of your company. It stands on the button.")
	case on.Client == "" || len(on.Client) > 300 || strings.ContainsFunc(on.Client, unicode.IsControl):
		return refuse("Enter the client ID that the provider gave you.")
	case len(secret) > 2000:
		return refuse("This secret is too long.")
	}
	doc, e := a.meet(ctx, form.Get("issuer"))
	if e != nil {
		return e
	}
	on.Issuer = doc.Issuer
	same := was != nil && !was.saml() && was.Issuer == on.Issuer
	switch {
	case secret != "":
		if on.Secret, e = a.seal(a.signOnContext(on.Issuer), secret); e != nil {
			return e
		}
	case same:
		on.Secret = was.Secret
	default:
		return refuse("Enter the secret that belongs to the client ID.")
	}
	if same && secret == "" && was.Client == on.Client && was.Trust == on.Trust {
		// Only the name on the button is another one.
		on.Proven, on.Only, on.Since = was.Proven, was.Only, was.Since
	}
	return b.keepSignOn(ctx, &on, v)
}

// keepSignOn keeps what an administrator set up.
func (b *book) keepSignOn(ctx context.Context, on *signOn, v *visit) error {
	return b.store.change(ctx, func(t accountTx) error {
		if e := t.setSignOn(on); e != nil {
			return e
		}
		return t.note(accountNote{At: b.time(), Account: v.account, Who: v.login, By: v.login, What: cut("Set up the sign-in with "+on.Name+" at "+on.Issuer, 300), Address: v.address, Device: v.device})
	})
}

// turnSignOn closes or opens the passwords, or takes the provider away.
func (b *book) turnSignOn(ctx context.Context, do string, v *visit) error {
	return b.store.change(ctx, func(t accountTx) error {
		on, e := t.signOn()
		if e != nil {
			return e
		}
		if on == nil {
			return refuse("There is no provider here any more.")
		}
		what := ""
		switch do {
		case "only":
			if !on.Proven {
				return refuse("Sign in with %s once yourself first. Otherwise a wrong setting keeps everybody out.", on.Name)
			}
			on.Only, what = true, "Closed the passwords. People come in with "+on.Name
			all, e := t.accounts()
			if e != nil {
				return e
			}
			for _, x := range all {
				// Who came in with a password comes in again.
				if on.closes(x) {
					if e = t.end(x.ID, "", ""); e != nil {
						return e
					}
					if e = t.unlink(x.ID); e != nil {
						return e
					}
				}
			}
		case "both":
			on.Only, what = false, "Opened the passwords again, next to "+on.Name
		case "remove":
			what = "Removed the sign-in with " + on.Name
			on = nil
		}
		if e = t.setSignOn(on); e != nil {
			return e
		}
		return t.note(accountNote{At: b.time(), Account: v.account, Who: v.login, By: v.login, What: what, Address: v.address, Device: v.device})
	})
}

// listedAt finds the one person who has an address in the directory, when that is
// not the login. It never finds an administrator that way, because whoever keeps
// the directory cannot make one either.
func listedAt(all []*account, address string) (found *account) {
	for _, x := range all {
		if l := x.Listed; l == nil || x.Program || l.Gone || tidyLogin(l.Email) != address && tidyLogin(l.User) != address {
			continue
		}
		if found != nil || x.Role == "admin" {
			return nil
		}
		found = x
	}
	return found
}
