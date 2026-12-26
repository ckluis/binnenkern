package binnenkern

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
)

// People can come in through their company with SAML 2.0 as well. Everything
// after the answer is the same as with OpenID Connect, see signOn.
//
// Only an answer to a question of this server counts, and only in the browser
// that left with it. The provider sends the answer with a form from its own
// site, and then a browser keeps its cookies to itself. So the answer is checked
// and put aside first, and counts when the browser comes for it.

const (
	samlKind     = "saml"
	spaceAnswer  = "urn:oasis:names:tc:SAML:2.0:protocol"
	spaceClaim   = "urn:oasis:names:tc:SAML:2.0:assertion"
	spaceAbout   = "urn:oasis:names:tc:SAML:2.0:metadata"
	samlPost     = "urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST"
	samlRedirect = "urn:oasis:names:tc:SAML:2.0:bindings:HTTP-Redirect"
	samlBearer   = "urn:oasis:names:tc:SAML:2.0:cm:bearer"
	samlFine     = "urn:oasis:names:tc:SAML:2.0:status:Success"
	samlAddress  = "urn:oasis:names:tc:SAML:1.1:nameid-format:emailAddress"
	samlFleeting = "urn:oasis:names:tc:SAML:2.0:nameid-format:transient"
	mostKeys     = 10
	mostSAML     = 400 << 10
	keysOld      = 24 * time.Hour
)

// Providers have no common name for an email address.
var samlEmails = []string{"email", "mail", "emailaddress", "email_address", "user.email", "urn:oid:0.9.2342.19200300.100.1.3", "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/emailaddress"}

func (on *signOn) saml() bool { return on != nil && on.Kind == samlKind }

// samlBack is the address to which a provider sends its answers. It is also the
// name of this application there, and what it says about itself.
func (a *Engine) samlBack(r *http.Request) string {
	return a.publicBase(r) + "/" + a.main().opt.AppPrefix + "/login/saml"
}
func samlAsked(state string) string { return tokenHash("saml " + state) }

// readProvider reads what a provider with SAML says about itself.
func readProvider(raw []byte) (*signOn, error) {
	root, e := readMarks(raw)
	if e != nil {
		return nil, refuse("This is %s. Use the metadata of the provider, as a whole.", e)
	}
	if root.is(spaceAbout, "EntitiesDescriptor") {
		// Some wrap the only one there is.
		root = root.one(spaceAbout, "EntityDescriptor")
	}
	if !root.is(spaceAbout, "EntityDescriptor") {
		return nil, refuse("These are not the metadata of one provider.")
	}
	about := root.one(spaceAbout, "IDPSSODescriptor")
	if about == nil || !slices.Contains(strings.Fields(about.attr("protocolSupportEnumeration")), spaceAnswer) {
		return nil, refuse("These metadata are not about a provider where people sign in with SAML 2.0.")
	}
	if about.attr("WantAuthnRequestsSigned") == "true" || about.attr("WantAuthnRequestsSigned") == "1" {
		return nil, refuse("This provider only takes signed questions. Turn that off for this application, and use the new metadata.")
	}
	on := &signOn{Kind: samlKind, Issuer: root.attr("entityID")}
	if on.Issuer == "" || len(on.Issuer) > 1024 || strings.ContainsFunc(on.Issuer, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return nil, refuse("These metadata do not name the provider.")
	}
	for _, x := range about.all(spaceAbout, "SingleSignOnService") {
		if on.Address == "" && x.attr("Binding") == samlRedirect {
			on.Address = x.attr("Location")
		}
	}
	for _, x := range about.all(spaceAbout, "KeyDescriptor") {
		if use := x.attr("use"); use != "" && use != "signing" {
			continue
		}
		x.each(func(y *xtag) {
			if y.is(spaceSigned, "X509Certificate") && len(on.Keys) < mostKeys {
				on.Keys = append(on.Keys, strings.Join(strings.Fields(y.text()), ""))
			}
		})
	}
	good := on.Keys[:0]
	for _, s := range on.Keys {
		if key, _ := samlKey(s); key != nil && !slices.Contains(good, s) {
			good = append(good, s)
		}
	}
	if on.Keys = good; len(good) == 0 {
		return nil, refuse("These metadata have no certificate that can be used. It needs an RSA key of at least 2048 bits, or an elliptic curve.")
	}
	return on, nil
}

// samlKey reads the key in a certificate, and until when that is valid. Only
// the key counts: the administrator said that it belongs to the provider.
func samlKey(s string) (crypto.PublicKey, time.Time) {
	raw, e := readBase64(s)
	if e != nil {
		return nil, time.Time{}
	}
	c, e := x509.ParseCertificate(raw)
	if e != nil {
		return nil, time.Time{}
	}
	switch key := c.PublicKey.(type) {
	case *rsa.PublicKey:
		if n := key.N.BitLen(); n >= 2048 && n <= 8192 && key.E >= 3 {
			return key, c.NotAfter
		}
	case *ecdsa.PublicKey:
		if key.Curve == elliptic.P256() || key.Curve == elliptic.P384() || key.Curve == elliptic.P521() {
			return key, c.NotAfter
		}
	}
	return nil, time.Time{}
}
func (on *signOn) samlKeys() (out []crypto.PublicKey) {
	for _, s := range on.Keys {
		if key, _ := samlKey(s); key != nil {
			out = append(out, key)
		}
	}
	return out
}

// meetSAML finds the provider that an administrator entered, by the address of
// its metadata or with the text itself.
func (a *Engine) meetSAML(ctx context.Context, from, text string) (*signOn, error) {
	from, text = strings.TrimSpace(from), strings.TrimSpace(text)
	raw := []byte(text)
	if text == "" {
		if from == "" {
			return nil, refuse("Enter the address of the metadata, or paste them.")
		}
		var e error
		if raw, e = a.askRaw(ctx, from, nil, "application/samlmetadata+xml, application/xml, text/xml", nil); e != nil {
			return nil, e
		}
	} else {
		from = ""
	}
	on, e := readProvider(raw)
	if e != nil {
		return nil, e
	}
	on.From = from
	u, e := a.serviceAddress(on.Address)
	if e != nil || strings.ContainsAny(on.Address, " \t\r\n") {
		return nil, refuse("This provider does not say where people sign in, or names an address that cannot be used.")
	}
	on.Address = u.String()
	return on, nil
}

// connectSAML sets up a provider with SAML for an administrator.
func (a *Engine) connectSAML(ctx context.Context, form url.Values, v *visit) error {
	b := a.door
	was := b.house()
	name := cleanLine(form.Get("name"))
	if name == "" || len([]rune(name)) > 40 {
		return refuse("Give it a short name, such as the name of your company. It stands on the button.")
	}
	on := &signOn{}
	if was.saml() && strings.TrimSpace(form.Get("from")) == was.From && strings.TrimSpace(form.Get("metadata")) == "" {
		// Only the name on the button is another one.
		*on = *was
		on.Name = name
	} else {
		var e error
		if on, e = a.meetSAML(ctx, form.Get("from"), form.Get("metadata")); e != nil {
			return e
		}
		on.Name, on.Since = name, b.time()
		if was.saml() && was.Issuer == on.Issuer {
			// A new certificate does not open the passwords again.
			on.Proven, on.Only = was.Proven, was.Only
		}
	}
	return b.keepSignOn(ctx, on, v)
}

// takesAnswers tells whether a request is for the one address that a provider
// with SAML needs. A form from another site may only come here.
func (a *Engine) takesAnswers(r *http.Request) bool {
	return r.URL.Path == "/"+a.opt.AppPrefix+"/login/saml" && a.door != nil && !a.external && a.opt.Federation == nil && a.opt.Company == "" && !a.opt.ReadAPI
}

// samlHTTP trusts nothing in such a form but the signature in it.
func (a *Engine) samlHTTP(w http.ResponseWriter, r *http.Request) {
	base := "/" + a.opt.AppPrefix
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !rightHost(w, r) {
		return
	}
	b := a.door
	switch r.Method {
	case "GET", "HEAD":
		// This says nothing that the page to sign in does not show as well.
		at := xmlText(a.samlBack(r))
		w.Header().Set("Content-Type", "application/samlmetadata+xml; charset=utf-8")
		fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<md:EntityDescriptor xmlns:md="%s" entityID="%s"><md:SPSSODescriptor AuthnRequestsSigned="false" WantAssertionsSigned="true" protocolSupportEnumeration="%s"><md:AssertionConsumerService Binding="%s" Location="%s" index="0" isDefault="true"/></md:SPSSODescriptor></md:EntityDescriptor>
`, spaceAbout, at, spaceAnswer, samlPost, at)
		return
	case "POST":
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	form, ok := formUpTo(w, r, mostSAML)
	if !ok {
		return
	}
	if _, e := b.look(r.Context(), ""); e != nil {
		log.Print("accounts: ", e)
		http.Error(w, "The sign-in cannot be checked now. Try again in a moment.", http.StatusServiceUnavailable)
		return
	}
	to := base + "/login/provider"
	if on := b.house(); on.saml() {
		state, e := a.samlArrives(r.Context(), on, form.Get("SAMLResponse"), form.Get("RelayState"))
		if e != nil {
			log.Print("accounts: ", on.Name, ": ", e)
		}
		if state != "" {
			to += "?state=" + url.QueryEscape(state)
		} else if e != nil {
			to = base + "/login"
		}
		// Without a question that it answers, somebody started at the provider.
		// This server asks then, and the provider knows them already.
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// samlArrives puts an answer aside for the browser that waits for it. It says
// which question the answer is for, or nothing when it is for none.
func (a *Engine) samlArrives(ctx context.Context, on *signOn, said, relay string) (state string, e error) {
	// Anybody can send something here, so only a few are read at once.
	select {
	case a.door.issuers.reading <- struct{}{}:
		defer func() { <-a.door.issuers.reading }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	var root *xtag
	raw, broken := readBase64(said)
	if broken != nil {
		broken = errors.New("an answer that cannot be read")
	} else if root, broken = readMarks(raw); broken == nil && !root.is(spaceAnswer, "Response") {
		broken = errors.New("something that is no answer")
	}
	name := root.attr("InResponseTo")
	if broken != nil {
		// What came along with it still says who waits, so that somebody gets to
		// read what went wrong. It decides nothing else.
		name = "_" + relay
	}
	if name == "" {
		return "", nil
	}
	state, ok := strings.CutPrefix(name, "_")
	if !ok || len(state) != len(challenge("")) || strings.ContainsFunc(state, func(r rune) bool {
		return r > 127 || !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_'
	}) {
		if broken == nil {
			broken = errors.New("an answer to a question of somebody else")
		}
		return "", broken
	}
	b := a.door
	hash := samlAsked(state)
	// waits finds the question, when nobody answered it yet.
	waits := func(t accountTx) (*pending, *signOnAsked, error) {
		p, e := t.pending(hash, b.time())
		if e != nil || p == nil || p.Kind != signOnKind {
			return nil, nil, e
		}
		asked := &signOnAsked{}
		if e = json.Unmarshal([]byte(p.Body), asked); e != nil || asked.Answer != nil || asked.Fault != "" {
			return nil, nil, e
		}
		return p, asked, nil
	}
	var asked *signOnAsked
	if e = b.store.change(ctx, func(t accountTx) error {
		_, asked, e = waits(t)
		return e
	}); e != nil || asked == nil {
		// The page after this says that it took too long.
		return state, e
	}
	var claims *signOnClaims
	wrong := broken
	if wrong == nil {
		// A certificate that the provider took away has to stop here as well.
		if fresh := a.samlAgain(ctx, on, keysOld); fresh != nil {
			on = fresh
		}
		claims, wrong = a.readAnswer(on, root, asked.Back, name)
	}
	if errors.Is(wrong, errSignature) {
		if fresh := a.samlAgain(ctx, on, keysAgain); fresh != nil {
			claims, wrong = a.readAnswer(fresh, root, asked.Back, name)
		}
	}
	return state, b.store.change(ctx, func(t accountTx) error {
		p, asked, e := waits(t)
		if e != nil || p == nil {
			return e
		}
		if asked.Answer = claims; wrong != nil {
			asked.Answer, asked.Fault = nil, cut(wrong.Error(), 250)
		}
		if e = t.settle(hash); e != nil {
			return e
		}
		p.Body = string(encode(asked))
		return t.pend(*p)
	})
}

// samlAgain asks a provider for its present keys, unless it did so a short while
// ago: once a day, and at most once a minute after a signature that none of the
// known ones made.
func (a *Engine) samlAgain(ctx context.Context, on *signOn, while time.Duration) *signOn {
	b, k := a.door, &a.door.issuers
	now := b.time()
	k.mu.Lock()
	soon := on.From == "" || k.keysFrom == on.From && now.Sub(k.keysAt) < while
	if !soon {
		k.keysFrom, k.keysAt, k.keys = on.From, now, nil
	}
	k.mu.Unlock()
	if soon {
		return nil
	}
	fresh, e := a.meetSAML(ctx, on.From, "")
	if e != nil || fresh.Issuer != on.Issuer || slices.Equal(fresh.Keys, on.Keys) {
		return nil
	}
	var out *signOn
	if e = b.store.change(ctx, func(t accountTx) error {
		is, e := t.signOn()
		if e != nil || is == nil || !is.Since.Equal(on.Since) {
			return e
		}
		is.Keys, is.Address = fresh.Keys, fresh.Address
		if e = t.setSignOn(is); e != nil {
			return e
		}
		out = is
		return t.note(accountNote{At: now, What: cut("New certificate of "+is.Name+", read at "+is.From, 300)})
	}); e != nil {
		log.Print("accounts: ", e)
		return nil
	}
	return out
}

// readAnswer checks everything that SAML asks for in an answer about a person.
// It reads from nothing that is not under a signature, except to refuse.
func (a *Engine) readAnswer(on *signOn, root *xtag, back, question string) (*signOnClaims, error) {
	if root.attr("Version") != "2.0" {
		return nil, errors.New("an answer in another version of SAML")
	}
	status := root.one(spaceAnswer, "Status").one(spaceAnswer, "StatusCode")
	if code := status.attr("Value"); code != samlFine {
		if more := status.one(spaceAnswer, "StatusCode").attr("Value"); more != "" {
			code = more
		}
		return nil, fmt.Errorf("it answered %s", cut(cleanLine(code[strings.LastIndex(code, ":")+1:]), 60))
	}
	// Exactly one statement about a person, at the place where it belongs, and
	// no two things with one name. A second one could be read by mistake.
	claims, hidden, twice := 0, 0, false
	names, signs := map[string]bool{}, []*xtag{}
	root.each(func(m *xtag) {
		switch {
		case m.is(spaceClaim, "Assertion"):
			claims++
		case m.is(spaceClaim, "EncryptedAssertion"), m.is(spaceClaim, "EncryptedID"), m.is(spaceClaim, "EncryptedAttribute"):
			hidden++
		case m.is(spaceSigned, "Signature"):
			signs = append(signs, m)
		case m != root && m.is(spaceAnswer, "Response"):
			twice = true
		}
		for _, x := range m.attrs {
			if strings.EqualFold(x.local, "id") {
				twice = twice || names[x.value]
				names[x.value] = true
			}
		}
	})
	claim := root.one(spaceClaim, "Assertion")
	switch {
	case hidden > 0:
		return nil, errors.New("an encrypted answer. Turn the encryption off there. The answer travels over https")
	case twice || claims != 1 || claim == nil:
		return nil, errors.New("an answer without exactly one person in it")
	case len(signs) == 0:
		return nil, errors.New("an answer without a signature")
	}
	keys := on.samlKeys()
	seen := map[*xtag]bool{}
	for _, sign := range signs {
		if sign.up != claim && sign.up != root || seen[sign.up] {
			return nil, errors.New("an answer with a signature in a strange place")
		}
		seen[sign.up] = true
		if e := sign.up.vouched(sign, keys); e != nil {
			return nil, e
		}
	}
	now := a.door.time()
	early := func(m *xtag, name string) bool {
		s := m.attr(name)
		at, e := time.Parse(time.RFC3339Nano, s)
		return s != "" && (e != nil || at.After(now.Add(clockApart)))
	}
	late := func(m *xtag, name string) bool {
		s := m.attr(name)
		at, e := time.Parse(time.RFC3339Nano, s)
		return s != "" && (e != nil || !now.Before(at.Add(clockApart)))
	}
	from := root.one(spaceClaim, "Issuer")
	who, limits := claim.one(spaceClaim, "Subject"), claim.one(spaceClaim, "Conditions")
	switch {
	case claim.attr("Version") != "2.0":
		return nil, errors.New("an answer in another version of SAML")
	case claim.one(spaceClaim, "Issuer").text() != on.Issuer || len(root.all(spaceClaim, "Issuer")) > 0 && from.text() != on.Issuer:
		return nil, errors.New("an answer of another provider")
	case root.attr("Destination") != "" && root.attr("Destination") != back || root.attr("InResponseTo") != question:
		return nil, errors.New("an answer for another address")
	case claim.attr("IssueInstant") == "" || early(claim, "IssueInstant"):
		return nil, errors.New("an answer from the future. Check the clock of the server")
	case who == nil || limits == nil:
		return nil, errors.New("an answer without a person")
	case early(limits, "NotBefore"):
		return nil, errors.New("an answer from the future. Check the clock of the server")
	case late(limits, "NotOnOrAfter"):
		return nil, errors.New("an answer that is too old. Check the clock of the server")
	}
	// Every condition has to be one that is understood here.
	for _, x := range limits.in {
		if x.mark != nil && !x.mark.is(spaceClaim, "AudienceRestriction") && !x.mark.is(spaceClaim, "OneTimeUse") && !x.mark.is(spaceClaim, "ProxyRestriction") {
			return nil, errors.New("an answer with a condition that nobody knows here")
		}
	}
	places := limits.all(spaceClaim, "AudienceRestriction")
	if len(places) == 0 || slices.ContainsFunc(places, func(m *xtag) bool {
		return !slices.ContainsFunc(m.all(spaceClaim, "Audience"), func(x *xtag) bool { return x.text() == back })
	}) {
		return nil, fmt.Errorf("an answer for another application. The name of this one there is %s", back)
	}
	meant := slices.ContainsFunc(who.all(spaceClaim, "SubjectConfirmation"), func(m *xtag) bool {
		x := m.one(spaceClaim, "SubjectConfirmationData")
		return m.attr("Method") == samlBearer && x != nil && x.attr("Recipient") == back && x.attr("InResponseTo") == question &&
			x.attr("NotOnOrAfter") != "" && !late(x, "NotOnOrAfter") && !early(x, "NotBefore")
	})
	if !meant {
		return nil, errors.New("an answer that was meant for another sign-in, or is too old")
	}
	signed := claim.all(spaceClaim, "AuthnStatement")
	if len(signed) == 0 || slices.ContainsFunc(signed, func(m *xtag) bool { return late(m, "SessionNotOnOrAfter") }) {
		return nil, errors.New("an answer that does not say that somebody signed in")
	}
	name := who.one(spaceClaim, "NameID")
	c := &signOnClaims{Issuer: on.Issuer, Subject: name.text()}
	switch {
	case c.Subject == "" || len(c.Subject) > 255 || strings.ContainsFunc(c.Subject, unicode.IsControl):
		return nil, errors.New("an answer without a person")
	case name.attr("Format") == samlFleeting:
		return nil, errors.New("a name that is another one every time. Let it send the email address or a persistent name as NameID")
	}
	for _, list := range claim.all(spaceClaim, "AttributeStatement") {
		for _, x := range list.all(spaceClaim, "Attribute") {
			// With several addresses nobody can tell which one counts.
			if value := x.one(spaceClaim, "AttributeValue"); c.Email == "" && slices.Contains(samlEmails, strings.ToLower(x.attr("Name"))) && len(x.all(spaceClaim, "AttributeValue")) == 1 {
				c.Email = value.text()
			}
		}
	}
	if c.Loose = strings.Contains(c.Subject, "@") || name.attr("Format") == samlAddress; c.Loose && c.Email == "" {
		c.Email = c.Subject
	}
	// SAML has no word for a confirmed address. The administrator vouches for the
	// directory of the company, see the page where it is set up.
	c.Verified = true
	return c, nil
}

// samlLeave is the address with which somebody goes to the provider.
func samlLeave(on *signOn, back, state string, now time.Time) (string, error) {
	var b bytes.Buffer
	z, e := flate.NewWriter(&b, flate.BestCompression)
	if e != nil {
		return "", e
	}
	fmt.Fprintf(z, `<samlp:AuthnRequest xmlns:samlp="%s" xmlns:saml="%s" ID="_%s" Version="2.0" IssueInstant="%s" Destination="%s" AssertionConsumerServiceURL="%s" ProtocolBinding="%s"><saml:Issuer>%s</saml:Issuer></samlp:AuthnRequest>`,
		spaceAnswer, spaceClaim, state, now.UTC().Format("2006-01-02T15:04:05Z"), xmlText(on.Address), xmlText(back), samlPost, xmlText(back))
	if e = z.Close(); e != nil {
		return "", e
	}
	u, e := url.Parse(on.Address)
	if e != nil {
		return "", e
	}
	q := u.Query()
	q.Set("SAMLRequest", base64.StdEncoding.EncodeToString(b.Bytes()))
	q.Set("RelayState", state)
	u.RawQuery = q.Encode()
	return u.String(), nil
}
func xmlText(s string) string {
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// rightHost refuses a request for another host.
func rightHost(w http.ResponseWriter, r *http.Request) bool {
	host := r.Host
	if h, _, e := net.SplitHostPort(host); e == nil {
		host = h
	}
	if !slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, host) {
		http.Error(w, "Unexpected host", 403)
		return false
	}
	return true
}

// certified says until when the last certificate of the provider is valid.
func (on *signOn) certified() (last time.Time) {
	if !on.saml() {
		return last
	}
	for _, s := range on.Keys {
		if _, at := samlKey(s); at.After(last) {
			last = at
		}
	}
	return last
}
