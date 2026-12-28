package binnenkern

import (
	"bytes"
	"cmp"
	"compress/flate"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"fmt"
	"html"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// samlStandIn is an identity provider with SAML on this computer. It writes its
// answers as text that is in the canonical form already, so nothing here uses
// the code that is tested.
type samlStandIn struct {
	// publish is what it says about itself, when that is something else.
	publish string
	*httptest.Server
	t       *testing.T
	now     func() time.Time
	key     *rsa.PrivateKey
	curve   *ecdsa.PrivateKey
	entity  string
	subject string
	format  string
	email   string
	// where is what to sign: claim, answer or both.
	where string
	// change alters what is said before it is signed, and forge after it.
	change func(what, text string) string
	reads  int
	extra  string
}

func newSAML(t *testing.T) *samlStandIn {
	x := &samlStandIn{t: t, now: time.Now, where: "claim", format: "urn:oasis:names:tc:SAML:2.0:nameid-format:persistent"}
	x.key, _ = rsa.GenerateKey(rand.Reader, 2048)
	x.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		x.reads++
		io.WriteString(w, cmp.Or(x.publish, x.metadata()))
	}))
	x.entity = "https://id.example/saml"
	t.Cleanup(x.Close)
	return x
}
func (x *samlStandIn) certificate() string {
	c := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "stand-in"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour)}
	public, private := any(&x.key.PublicKey), any(x.key)
	if x.curve != nil {
		public, private = &x.curve.PublicKey, x.curve
	}
	b, e := x509.CreateCertificate(rand.Reader, c, c, public, private)
	if e != nil {
		x.t.Fatal(e)
	}
	return base64.StdEncoding.EncodeToString(b)
}
func (x *samlStandIn) metadata() string {
	return `<?xml version="1.0"?><EntityDescriptor xmlns="` + spaceAbout + `" entityID="` + x.entity + `"><IDPSSODescriptor protocolSupportEnumeration="` + spaceAnswer + `"` + x.extra + `><KeyDescriptor use="signing"><KeyInfo xmlns="` + spaceSigned + `"><X509Data><X509Certificate>` + x.certificate() + `</X509Certificate></X509Data></KeyInfo></KeyDescriptor><SingleSignOnService Binding="` + samlPost + `" Location="` + x.URL + `/post"/><SingleSignOnService Binding="` + samlRedirect + `" Location="` + x.URL + `/ask?tenant=a"/></IDPSSODescriptor></EntityDescriptor>`
}

// sign puts a signature after the issuer of an element in canonical form.
func (x *samlStandIn) sign(text, id string) string {
	sum := sha256.Sum256([]byte(text))
	way := "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256"
	if x.curve != nil {
		way = "http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha256"
	}
	info := `<ds:CanonicalizationMethod Algorithm="` + plainForm + `"></ds:CanonicalizationMethod><ds:SignatureMethod Algorithm="` + way + `"></ds:SignatureMethod><ds:Reference URI="#` + id + `"><ds:Transforms><ds:Transform Algorithm="` + withoutSign + `"></ds:Transform><ds:Transform Algorithm="` + plainForm + `"></ds:Transform></ds:Transforms><ds:DigestMethod Algorithm="http://www.w3.org/2001/04/xmlenc#sha256"></ds:DigestMethod><ds:DigestValue>` + base64.StdEncoding.EncodeToString(sum[:]) + `</ds:DigestValue></ds:Reference></ds:SignedInfo>`
	sum = sha256.Sum256([]byte(`<ds:SignedInfo xmlns:ds="` + spaceSigned + `">` + info))
	var value []byte
	if x.curve != nil {
		r, s, _ := ecdsa.Sign(rand.Reader, x.curve, sum[:])
		value = append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	} else {
		value, _ = rsa.SignPKCS1v15(rand.Reader, x.key, crypto.SHA256, sum[:])
	}
	whole := `<ds:Signature xmlns:ds="` + spaceSigned + `"><ds:SignedInfo>` + info + `<ds:SignatureValue>` + base64.StdEncoding.EncodeToString(value) + `</ds:SignatureValue><ds:KeyInfo><ds:X509Data><ds:X509Certificate>` + x.certificate() + `</ds:X509Certificate></ds:X509Data></ds:KeyInfo></ds:Signature>`
	const after = "</saml:Issuer>"
	i := strings.Index(text, after) + len(after)
	return text[:i] + whole + text[i:]
}

// answer is what this provider says to a question.
func (x *samlStandIn) answer(back, question string) string {
	at := func(d time.Duration) string { return x.now().Add(d).UTC().Format("2006-01-02T15:04:05.000Z") }
	altered := func(what, text string) string {
		if x.change != nil {
			return x.change(what, text)
		}
		return text
	}
	claim := altered("claim", `<saml:Assertion xmlns:saml="`+spaceClaim+`" ID="claim1" IssueInstant="`+at(0)+`" Version="2.0"><saml:Issuer>`+x.entity+`</saml:Issuer><saml:Subject><saml:NameID Format="`+x.format+`">`+html.EscapeString(x.subject)+`</saml:NameID><saml:SubjectConfirmation Method="`+samlBearer+`"><saml:SubjectConfirmationData InResponseTo="`+question+`" NotOnOrAfter="`+at(5*time.Minute)+`" Recipient="`+back+`"></saml:SubjectConfirmationData></saml:SubjectConfirmation></saml:Subject><saml:Conditions NotBefore="`+at(-time.Minute)+`" NotOnOrAfter="`+at(5*time.Minute)+`"><saml:AudienceRestriction><saml:Audience>`+back+`</saml:Audience></saml:AudienceRestriction></saml:Conditions><saml:AuthnStatement AuthnInstant="`+at(0)+`"><saml:AuthnContext><saml:AuthnContextClassRef>urn:oasis:names:tc:SAML:2.0:ac:classes:Password</saml:AuthnContextClassRef></saml:AuthnContext></saml:AuthnStatement><saml:AttributeStatement><saml:Attribute Name="Email"><saml:AttributeValue>`+x.email+`</saml:AttributeValue></saml:Attribute></saml:AttributeStatement></saml:Assertion>`)
	if x.where != "answer" && x.where != "none" {
		claim = x.sign(claim, "claim1")
	}
	// In the answer the namespace of the claim is not in use at the top.
	answer := altered("answer", `<samlp:Response xmlns:samlp="`+spaceAnswer+`" Destination="`+back+`" ID="answer1" InResponseTo="`+question+`" IssueInstant="`+at(0)+`" Version="2.0"><saml:Issuer xmlns:saml="`+spaceClaim+`">`+x.entity+`</saml:Issuer><samlp:Status><samlp:StatusCode Value="`+samlFine+`"></samlp:StatusCode></samlp:Status>`+claim+`</samlp:Response>`)
	if x.where == "answer" || x.where == "both" {
		answer = x.sign(answer, "answer1")
	}
	return answer
}

// leave starts a sign-in, and gives the question that arrives here.
func (x *samlStandIn) leave(g *guest, next string) (back, question string) {
	x.t.Helper()
	out := g.get("/app/login/provider?next="+url.QueryEscape(next), 303)
	u, e := url.Parse(out.to)
	if e != nil || !strings.HasPrefix(out.to, x.URL+"/ask?") || u.Query().Get("tenant") != "a" {
		x.t.Fatal(out.to)
	}
	raw, _ := base64.StdEncoding.DecodeString(u.Query().Get("SAMLRequest"))
	text, e := io.ReadAll(flate.NewReader(bytes.NewReader(raw)))
	if e != nil {
		x.t.Fatal(e)
	}
	part := func(name string) string {
		m := regexp.MustCompile(` ` + name + `="([^"]+)"`).FindSubmatch(text)
		if m == nil {
			x.t.Fatalf("no %s in %s", name, text)
		}
		return html.UnescapeString(string(m[1]))
	}
	return part("AssertionConsumerServiceURL"), part("ID")
}

// post is the form with which a provider sends an answer from its own site.
func (x *samlStandIn) post(g *guest, answer string, relay ...string) heard {
	x.t.Helper()
	other := g.p.guest(g.address)
	for k, v := range g.header {
		other.header[k] = v
	}
	// A browser sends no cookies with a form from another site.
	other.header["Origin"], other.header["Sec-Fetch-Site"] = x.URL, "cross-site"
	out := other.post("/app/login/saml", 303, "SAMLResponse", base64.StdEncoding.EncodeToString([]byte(answer)), "RelayState", strings.TrimPrefix(strings.Join(relay, ""), "_"))
	if len(other.cookies) > 0 {
		x.t.Fatal("somebody came in with a form of another site: ", other.cookies)
	}
	return out
}

// enter goes the whole way, with an answer that forge may change on the way.
func (x *samlStandIn) enter(g *guest, code int, forge func(string) string) heard {
	x.t.Helper()
	back, question := x.leave(g, "/app/opportunities")
	answer := x.answer(back, question)
	if forge != nil {
		was := answer
		if answer = forge(answer); answer == was {
			x.t.Fatal("nothing was forged")
		}
	}
	return g.want(g.do("GET", x.post(g, answer, question).to, nil), "coming back", code)
}
func (x *samlStandIn) connect(boss *guest, more ...string) heard {
	x.t.Helper()
	form := twos([]string{"do", "connect", "kind", "saml", "name", "Harbour", "from", x.URL + "/metadata", "old", testWords})
	for i := 0; i < len(more); i += 2 {
		form.Set(more[i], more[i+1])
	}
	return boss.do("POST", "/app/access/provider", form)
}
func samlPorch(t *testing.T, x *samlStandIn, more func(*Options)) *porch {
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

func TestAccountSAML(t *testing.T) {
	x := newSAML(t)
	p := samlPorch(t, x, nil)
	boss := p.boss()
	holds(t, boss.get("/app/access?tab=provider", 200).body, "http://localhost/app/login/saml")
	holds(t, p.guest("10.0.0.2").get("/app/login/saml", 200).body, `entityID="http://localhost/app/login/saml"`)

	// What is wrong is said before anything is kept.
	for _, c := range [][3]string{{"old", "wrong", "password is not right"}, {"name", " ", "short name"}, {"from", "", "or paste them"}, {"from", "https://10.0.0.1/", "inside the network"}, {"from", "http://id.example.com", "https://"}, {"metadata", "hello", "cannot be read"}, {"metadata", "<a/>", "not the metadata"}, {"metadata", strings.Replace(x.metadata(), "2.0:protocol", "1.1:protocol", 1), "SAML 2.0"}, {"metadata", regexp.MustCompile(`<X509Certificate>[^<]+`).ReplaceAllString(x.metadata(), "<X509Certificate>AAAA"), "no certificate"}, {"metadata", strings.Replace(x.metadata(), x.URL+"/ask", "javascript:alert(1)//", 1), "cannot be used"}, {"metadata", `<!DOCTYPE a [<!ENTITY b SYSTEM "file:///etc/passwd">]>` + x.metadata()[21:], "document type"}} {
		out := x.connect(boss, c[0], c[1])
		if out.code != 200 {
			t.Fatal(c, out.code, out.to)
		}
		boss.says(out, c[2])
	}
	x.extra = ` WantAuthnRequestsSigned="true"`
	boss.says(x.connect(boss), "signed questions")
	x.extra = ""
	if p.a.door.house() != nil {
		t.Fatal("kept something that does not work")
	}
	if out := x.connect(boss); out.code != 303 || !strings.Contains(out.to, "done=connect") {
		t.Fatal(out.code, said(out.body))
	}
	holds(t, boss.get("/app/access?tab=provider", 200).body, "nobody came in with it yet")

	// Only somebody with an account comes in.
	maya := p.guest("10.0.0.2")
	holds(t, maya.get("/app/login", 200).body, "Sign in with Harbour")
	x.subject, x.email = "s-maya", "Maya@Example.com"
	maya.says(x.enter(maya, 422, nil), "Nobody here has the email address maya@example.com")
	boss.post("/app/access", 200, "do", "invite", "user", "2", "login", "maya@example.com", "role", "rep")
	if out := x.enter(maya, 303, nil); out.to != "/app/opportunities" {
		t.Fatal(out.to)
	}
	maya.get("/app/opportunities", 200)
	holds(t, boss.get("/app/access?tab=provider", 200).body, "1 person came")
	x.subject = "s-other"
	maya.says(x.enter(p.guest("10.0.0.2"), 422, nil), "knows somebody else")
	x.subject = "s-maya"
	for _, x.where = range []string{"answer", "both"} {
		x.enter(p.guest("10.0.0.2"), 303, nil)
	}
	x.where = "claim"

	// Somebody who starts at the provider is asked for, and is in at once.
	if out := x.post(maya, strings.ReplaceAll(x.answer("http://localhost/app/login/saml", "Q"), ` InResponseTo="Q"`, "")); out.to != "/app/login/provider" {
		t.Fatal(out.to)
	}
	// Refusals of the provider are told to administrators.
	x.enter(maya, 502, func(s string) string {
		return strings.Replace(s, samlFine, "urn:oasis:names:tc:SAML:2.0:status:Responder", 1)
	})
	holds(t, boss.get("/app/access?tab=log", 200).body, "it answered Responder")

	// The provider got a new key, also one of another kind.
	x.key, _ = rsa.GenerateKey(rand.Reader, 2048)
	p.later(2 * time.Minute)
	x.enter(p.guest("10.0.0.2"), 303, nil)
	x.curve, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	was := x.reads
	x.enter(p.guest("10.0.0.2"), 502, nil)
	x.enter(p.guest("10.0.0.2"), 502, nil)
	if x.reads != was {
		t.Fatal("asked again within a minute")
	}
	p.later(2 * time.Minute)
	x.enter(p.guest("10.0.0.2"), 303, nil)
	holds(t, boss.get("/app/access?tab=log", 200).body, "New certificate of Harbour")
	p.a.Close()
	p.start(false)
	x.enter(p.guest("10.0.0.2"), 303, nil)

	// Another name on the button changes nothing else.
	x.connect(boss, "name", "Quay")
	if p.guest("10.0.0.2").get("/app/login", 200); !p.a.door.house().Proven || p.a.door.house().Name != "Quay" {
		t.Fatal(p.a.door.house())
	}
	// Metadata can be pasted. The key then stays the one that was in them.
	if out := x.connect(boss, "metadata", x.metadata()); out.code != 303 {
		t.Fatal(said(out.body))
	}
	x.enter(p.guest("10.0.0.2"), 303, nil)
	x.curve = nil
	p.later(2 * time.Minute)
	x.enter(p.guest("10.0.0.2"), 502, nil)
}

// Everything that somebody could change, repeat or make up is refused.
func TestAccountSAMLForgeries(t *testing.T) {
	x := newSAML(t)
	p := samlPorch(t, x, nil)
	boss := p.boss()
	x.connect(boss)
	for i, name := range []string{"maya", "rosa"} {
		boss.post("/app/access", 200, "do", "invite", "user", fmt.Sprint(i+2), "login", name+"@example.com", "role", "rep")
	}
	x.subject, x.email = "s-maya", "maya@example.com"
	x.enter(p.guest("10.0.0.2"), 303, nil)
	fails := func(name string, forge func(string) string) {
		t.Helper()
		g := p.guest("10.0.0.2")
		if out := x.enter(g, 502, forge); !strings.Contains(said(out.body), "could not agree") || len(g.cookies) != 0 {
			t.Fatal(name, g.cookies, said(out.body))
		}
	}
	swap := func(old, new string) func(string) string {
		return func(s string) string { return strings.Replace(s, old, new, 1) }
	}
	claim := regexp.MustCompile(`(?s)<saml:Assertion.*</saml:Assertion>`)
	sign := regexp.MustCompile(`(?s)<ds:Signature .*</ds:Signature>`)
	// evil is the same statement about the boss, without a signature.
	evil := func(s string) string {
		s = sign.ReplaceAllString(claim.FindString(s), "")
		return strings.NewReplacer("s-maya", "s-boss", "maya@example.com", "boss@example.com", "claim1", "evil1").Replace(s)
	}
	for _, x.where = range []string{"claim", "answer", "both"} {
		for name, forge := range map[string]func(string) string{
			"another address":  swap("maya@example.com", "boss@example.com"),
			"another person":   swap("s-maya", "s-boss"),
			"a space":          swap("s-maya", "s-maya "),
			"no signature":     func(s string) string { return sign.ReplaceAllString(s, "") },
			"comment":          swap("maya@example.com", "maya<!-- -->@example.com"),
			"comment in name":  swap("s-maya", "s-<!---->maya"),
			"instruction":      swap("s-maya", "s-maya<?x y?>"),
			"document type":    func(s string) string { return "<!DOCTYPE x>" + s },
			"entity":           func(s string) string { return `<!DOCTYPE x [<!ENTITY e "boss@example.com">]>` + s },
			"key inside":       func(s string) string { return x.resign(s) },
			"two people":       func(s string) string { return strings.Replace(s, "</samlp:Response>", evil(s)+"</samlp:Response>", 1) },
			"two, first":       func(s string) string { return strings.Replace(s, "<saml:Assertion", evil(s)+"<saml:Assertion", 1) },
			"wrapped":          func(s string) string { return wrap(s, claim, evil(s), "samlp:Extensions") },
			"in the signature": func(s string) string { return inSignature(s, claim, sign, evil(s), "claim1") },
			"same name": func(s string) string {
				return inSignature(s, claim, sign, strings.ReplaceAll(evil(s), "evil1", "claim1"), "claim1")
			},
			"whole in the sign": func(s string) string { return wrapWhole(s, sign, evil(s), claim) },
		} {
			fails(x.where+": "+name, forge)
		}
	}
	// The provider signed something else in the answer, not who somebody is.
	x.where = "claim"
	other := x.sign(`<saml:Advice xmlns:saml="`+spaceClaim+`" ID="other1"><saml:Issuer>`+x.entity+`</saml:Issuer></saml:Advice>`, "other1")
	fails("signed elsewhere", func(s string) string {
		s = sign.ReplaceAllString(s, "")
		return strings.Replace(strings.Replace(s, claim.FindString(s), evil(s), 1), "</samlp:Response>", other+"</samlp:Response>", 1)
	})
	// The parts of a signature that decide what it covers.
	for name, forge := range map[string]func(string) string{
		"about nothing":     swap(`URI="#claim1"`, `URI=""`),
		"about another":     swap(`URI="#claim1"`, `URI="#answer1"`),
		"sum with SHA-1":    swap("http://www.w3.org/2001/04/xmlenc#sha256", "http://www.w3.org/2000/09/xmldsig#sha1"),
		"signed with SHA-1": swap("http://www.w3.org/2001/04/xmldsig-more#rsa-sha256", "http://www.w3.org/2000/09/xmldsig#rsa-sha1"),
		"shared key":        swap("http://www.w3.org/2001/04/xmldsig-more#rsa-sha256", "http://www.w3.org/2001/04/xmldsig-more#hmac-sha256"),
		"a change of text":  swap(withoutSign, "http://www.w3.org/TR/1999/REC-xslt-19991116"),
		"a part":            swap(withoutSign, "http://www.w3.org/TR/1999/REC-xpath-19991116"),
		"other form":        swap(plainForm, "http://www.w3.org/TR/2001/REC-xml-c14n-20010315"),
		"no value": func(s string) string {
			return regexp.MustCompile(`<ds:SignatureValue>[^<]*`).ReplaceAllString(s, "<ds:SignatureValue>")
		},
		"two references": func(s string) string {
			ref := regexp.MustCompile(`(?s)<ds:Reference.*</ds:Reference>`).FindString(s)
			return strings.Replace(s, ref, ref+ref, 1)
		},
		"moved": func(s string) string {
			one := sign.FindString(s)
			return strings.Replace(strings.Replace(s, one, "", 1), "<saml:Subject>", "<saml:Subject>"+one, 1)
		},
	} {
		fails(name, forge)
	}

	// Signed by the right provider, and still not for this sign-in.
	at := func(d time.Duration) string { return p.clock().Add(d).UTC().Format("2006-01-02T15:04:05.000Z") }
	drop := func(expr string) func(string) string {
		return func(s string) string { return regexp.MustCompile(expr).ReplaceAllString(s, "") }
	}
	for name, change := range map[string]func(string) string{
		"another application": swap("<saml:Audience>http://localhost", "<saml:Audience>https://other.example"),
		"no application":      drop(`<saml:AudienceRestriction>.*</saml:AudienceRestriction>`),
		"another receiver":    swap(`Recipient="http://localhost`, `Recipient="https://other.example`),
		"another question":    swap(`InResponseTo="_`, `InResponseTo="_x`),
		"no question":         drop(` InResponseTo="[^"]*"`),
		"no end":              drop(` NotOnOrAfter="[^"]*"`),
		"not a bearer":        swap("cm:bearer", "cm:sender-vouches"),
		"another provider":    swap(x.entity, "https://other.example"),
		"no person":           drop(`<saml:Subject>.*</saml:Subject>`),
		"empty":               swap("s-maya", ""),
		"nobody signed in":    drop(`<saml:AuthnStatement.*</saml:AuthnStatement>`),
		"session over":        swap("<saml:AuthnStatement ", `<saml:AuthnStatement SessionNotOnOrAfter="2020-01-01T00:00:00Z" `),
		"condition":           swap("<saml:AudienceRestriction>", "<saml:Condition></saml:Condition><saml:AudienceRestriction>"),
		"too old":             func(s string) string { return strings.ReplaceAll(s, at(5*time.Minute), at(-3*time.Minute)) },
		"not yet":             func(s string) string { return strings.ReplaceAll(s, at(-time.Minute), at(3*time.Minute)) },
		"future":              swap(at(0), at(3*time.Minute)),
		"no clock":            func(s string) string { return strings.ReplaceAll(s, at(5*time.Minute), "tomorrow") },
		"fleeting":            swap("nameid-format:persistent", "nameid-format:transient"),
		"version":             swap(`Version="2.0"`, `Version="1.1"`),
		"encrypted":           swap("<saml:AttributeStatement>", "<saml:EncryptedAssertion></saml:EncryptedAssertion><saml:AttributeStatement>"),
	} {
		x.change = func(what, text string) string {
			if what != "claim" {
				return text
			}
			out := change(text)
			if out == text {
				t.Fatal(name, " changed nothing")
			}
			return out
		}
		fails(name, nil)
	}
	x.change = nil
	foreign, _ := rsa.GenerateKey(rand.Reader, 2048)
	own := x.key
	x.key = foreign
	x.reads = -1000
	fails("a key of somebody else", func(s string) string { return s + "\n" })
	x.key = own

	// An answer counts once, for a while, and in the browser that asked.
	g := p.guest("10.0.0.2")
	back, question := x.leave(g, "/app/opportunities")
	answer := x.answer(back, question)
	to := x.post(g, answer).to
	kept := g.cookies
	p.guest("10.0.0.6").get(to, 422)
	g.cookies = map[string]string{}
	for k, v := range kept {
		g.cookies[k] = v
	}
	g.get(to, 303)
	g.cookies = kept
	g.get(to, 422)
	g.get(x.post(g, answer).to, 422)
	// Whoever knows an answer of somebody else gets nothing out of it.
	thief := p.guest("10.0.0.66")
	x.leave(thief, "/app/opportunities")
	thief.get(x.post(thief, answer).to, 422)
	_, mine := x.leave(thief, "/app/opportunities")
	if out := thief.do("GET", x.post(thief, strings.ReplaceAll(answer, question, mine)).to, nil); out.code != 502 {
		t.Fatal("an answer to another question counted: ", out.code)
	}
	// The first answer stays. A second one cannot replace it.
	back, question = x.leave(g, "/app/opportunities")
	to = x.post(g, x.answer(back, question)).to
	x.post(g, strings.Replace(x.answer(back, question), "s-maya", "s-boss", 1))
	g.get(to, 303)
	back, question = x.leave(g, "/app/opportunities")
	p.later(11 * time.Minute)
	g.says(g.get(x.post(g, x.answer(back, question)).to, 422), "took too long")

	// Garbage leaves nothing behind, and no form gets further than this address.
	for _, s := range []string{"", "x", "<a/>", "<samlp:Response/>", strings.Repeat("<a>", 5000), `<samlp:Response xmlns:samlp="` + spaceAnswer + `" InResponseTo="_x"/>`} {
		if out := x.post(g, s); !strings.HasPrefix(out.to, "/app/login") {
			t.Fatal(s, out.to)
		}
	}
	g.header["Origin"] = x.URL
	for _, path := range []string{"/app/login", "/app/login/provider", "/app/access/provider", "/app/login/saml/", "/app/access"} {
		if out := g.do("POST", path, twos([]string{"SAMLResponse", "x"})); out.code != 403 {
			t.Fatal(path, out.code)
		}
	}
	g.header["Origin"], g.header["Host"] = "", "evil.example"
	g.post("/app/login/saml", 403, "SAMLResponse", "x")
}

// resign takes the signature away and signs with a key of its own, which it
// names in the document.
func (x *samlStandIn) resign(s string) string {
	y := *x
	y.key, _ = rsa.GenerateKey(rand.Reader, 2048)
	return y.answer("http://localhost/app/login/saml", regexp.MustCompile(` InResponseTo="([^"]+)"`).FindStringSubmatch(s)[1])
}

// wrap puts another statement where the real one was, and keeps that one
// somewhere else.
func wrap(s string, claim *regexp.Regexp, evil, in string) string {
	real := claim.FindString(s)
	return strings.Replace(s, real, "<"+in+">"+real+"</"+in+">"+evil, 1)
}

// inSignature hides the real statement in the signature of the other one.
func inSignature(s string, claim, sign *regexp.Regexp, evil, _ string) string {
	real := claim.FindString(s)
	one := sign.FindString(real)
	if one == "" {
		one = sign.FindString(s)
	}
	bare := strings.Replace(real, one, "", 1)
	hidden := strings.Replace(one, "</ds:Signature>", "<ds:Object>"+bare+"</ds:Object></ds:Signature>", 1)
	i := strings.Index(evil, "</saml:Issuer>") + len("</saml:Issuer>")
	return strings.Replace(s, real, evil[:i]+hidden+evil[i:], 1)
}

// wrapWhole hides the whole real answer in a new one.
func wrapWhole(s string, sign *regexp.Regexp, evil string, claim *regexp.Regexp) string {
	outer := claim.ReplaceAllString(sign.ReplaceAllString(s, ""), "")
	outer = strings.Replace(outer, "answer1", "evil2", 1)
	return strings.Replace(outer, "</samlp:Response>", evil+"<samlp:Extensions>"+s+"</samlp:Extensions></samlp:Response>", 1)
}

// An answer for one workspace opens no other one, although both use the same
// provider and know the same address.
func TestAccountSAMLWorkspaces(t *testing.T) {
	if os.Getenv("BK_ACCOUNTS_TEST_DATABASE") != "" {
		t.Skip("two workspaces need two databases")
	}
	x := newSAML(t)
	var all []*porch
	for _, name := range []string{"north", "south"} {
		p := samlPorch(t, x, func(o *Options) { o.Address = "https://" + name + ".example.com" })
		boss := p.guest("10.0.0.1")
		boss.header["X-Forwarded-Proto"] = "https"
		link, e := p.a.Invite("boss@example.com", "admin", 1)
		if e != nil {
			t.Fatal(e)
		}
		boss.post("/app/join", 200, "key", keyOf(link), "password", testWords)
		boss.post("/app/login", 303, "login", "boss@example.com", "password", testWords)
		if out := x.connect(boss); out.code != 303 {
			t.Fatal(said(out.body))
		}
		all = append(all, p)
	}
	x.subject, x.email = "s-boss", "boss@example.com"
	north, south := all[0].guest("10.0.0.2"), all[1].guest("10.0.0.2")
	back, question := x.leave(north, "/app/opportunities")
	if back != "https://north.example.com/app/login/saml" {
		t.Fatal(back)
	}
	answer := x.answer(back, question)
	// It is not known at all there, and with the question of the other one it is
	// for another address.
	south.get(x.post(south, answer).to, 422)
	_, other := x.leave(south, "/app/opportunities")
	south.get(x.post(south, x.answer(back, other)).to, 502)
	north.get(x.post(north, answer).to, 303)
}

// The canonical form is that of another program.
func TestSignedXMLForm(t *testing.T) {
	const doc = `<?xml version="1.0"?>
<a:top  xmlns:a="urn:a" xmlns="urn:d" xmlns:c="urn:c" z='1' b = "2" c:y="3" a:y="4" xml:lang="nl"><b/>
 <c:in xmlns:a="urn:other" a:q="&quot;&amp;&lt;>'"><a:deep/>&#13;&gt;&amp;<![CDATA[<x>&]]></c:in><none xmlns=""><b xmlns="urn:d"/><c/></none><b xmlns="urn:d" xmlns:unused="urn:u">é</b></a:top>
`
	const want = `<a:top xmlns:a="urn:a" xmlns:c="urn:c" b="2" z="1" xml:lang="nl" a:y="4" c:y="3"><b xmlns="urn:d"></b>
 <c:in xmlns:a="urn:other" a:q="&quot;&amp;&lt;>'"><a:deep></a:deep>&#xD;&gt;&amp;&lt;x&gt;&amp;</c:in><none><b xmlns="urn:d"></b><c></c></none><b xmlns="urn:d">é</b></a:top>`
	root, e := readMarks([]byte(doc))
	if e != nil {
		t.Fatal(e)
	}
	got, e := root.canonical(nil, nil)
	if e != nil || string(got) != want {
		t.Fatalf("%v\n%s\n%s", e, got, want)
	}
	if path, e := exec.LookPath("xmllint"); e == nil {
		file := filepath.Join(t.TempDir(), "a.xml")
		os.WriteFile(file, []byte(doc), 0600)
		out, e := exec.Command(path, "--exc-c14n", file).Output()
		if e != nil || string(out) != want {
			t.Fatalf("%v\n%s\n%s", e, out, want)
		}
	}
	// Prefixes that the signer wants to keep come along where they hold.
	got, _ = root.canonical([]string{"c", "", "unknown"}, nil)
	holds(t, string(got), `<a:top xmlns="urn:d" xmlns:a="urn:a" xmlns:c="urn:c" b="2"`)
	holds(t, string(got), `<none xmlns=""><b xmlns="urn:d"></b><c></c></none>`)
	for _, bad := range []string{`<a b="1" b="2"/>`, `<a xmlns:x="u" xmlns:y="u" x:b="1" y:b="2"/>`, `<a></b>`, `<x:a/>`, `<a/><b/>`, `<a/>x`, `<a xmlns:xml="u"/>`, `<a xmlns:p=""/>`, `<a:b:c xmlns:a="u"/>`, `<a>&nbsp;</a>`, "<a>\xff</a>", `<a>`, ``, strings.Repeat("<a>", 100) + strings.Repeat("</a>", 100)} {
		if _, e := readMarks([]byte(bad)); e == nil {
			t.Fatal("took ", bad)
		}
	}
}
