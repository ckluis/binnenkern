package binnenkern

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// authority signs certificates for a test, and stands in a file.
type authority struct {
	t    *testing.T
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	file string
}

func newAuthority(t *testing.T) *authority {
	t.Helper()
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	x := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test"}, NotBefore: time.Now().AddDate(-2, 0, 0), NotAfter: time.Now().AddDate(1, 0, 0), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	raw, e := x509.CreateCertificate(rand.Reader, x, x, &key.PublicKey, key)
	if e != nil {
		t.Fatal(e)
	}
	cert, e := x509.ParseCertificate(raw)
	if e != nil {
		t.Fatal(e)
	}
	a := &authority{t, cert, key, filepath.Join(t.TempDir(), "authority.pem")}
	if e := os.WriteFile(a.file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw}), 0600); e != nil {
		t.Fatal(e)
	}
	return a
}

// signs gives the settings of a server with a certificate for a name.
func (a *authority) signs(name string, from, to time.Time) *tls.Config {
	a.t.Helper()
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		a.t.Fatal(e)
	}
	x := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: name}, NotBefore: from, NotAfter: to, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	if ip := net.ParseIP(name); ip != nil {
		x.IPAddresses = []net.IP{ip}
	} else {
		x.DNSNames = []string{name}
	}
	raw, e := x509.CreateCertificate(rand.Reader, x, a.cert, &key.PublicKey, a.key)
	if e != nil {
		a.t.Fatal(e)
	}
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{raw}, PrivateKey: key}}}
}

// certificates are a good one and those that have to be refused.
func (a *authority) certificates() map[string]*tls.Config {
	now := time.Now()
	from, to := now.AddDate(0, -1, 0), now.AddDate(0, 1, 0)
	old := a.signs("127.0.0.1", from, to)
	old.MaxVersion = tls.VersionTLS11
	return map[string]*tls.Config{
		"":                      a.signs("127.0.0.1", from, to),
		"belongs to another":    a.signs("mail.example", from, to),
		"has expired":           a.signs("127.0.0.1", now.AddDate(-1, 0, 0), now.AddDate(0, 0, -1)),
		"is not valid yet":      a.signs("127.0.0.1", now.AddDate(0, 0, 2), to),
		"not from an authority": newAuthority(a.t).signs("127.0.0.1", from, to),
		"be":                    old, // too old a way to encrypt
	}
}

// A mailbox is read and changed over an encrypted connection, at once and
// after STARTTLS. Without a good certificate nobody signs in.
func TestMailboxSecure(t *testing.T) {
	a := newAuthority(t)
	for _, security := range []string{"", "tls", "starttls"} {
		for why, secure := range a.certificates() {
			t.Run(security+" "+why, func(t *testing.T) {
				p := openBoth(t, "MOVE UIDPLUS")
				p.h.Lock()
				p.h.secure, p.h.later = secure, security == "starttls"
				p.h.Unlock()
				p.b.Security, p.b.Authority, p.b.Password = security, a.file, "secret-word"
				if e := (&Mailer{Folder: "/tmp", From: "x@us.example", Boxes: []BoxServer{p.b}}).check(); e != nil {
					t.Fatal(e)
				}
				p.h.put("INBOX", "a", true)
				e := p.a.collect(context.Background(), p.b)
				if why == "" {
					if e != nil {
						t.Fatal(e)
					}
					p.does2("a", "do", "done")
					p.round()
					if at := p.h.find("a"); at != "Archief" {
						t.Error("finished here, there in", at)
					}
				} else if problem := argString(p.a.state.find("boxes", 1), "problem"); e == nil || !strings.Contains(e.Error(), why) || problem != e.Error() {
					t.Error(e, problem)
				}
				p.h.Lock()
				defer p.h.Unlock()
				if x := strings.Join(p.h.open, "\n"); strings.Contains(x, "LOGIN") || strings.Contains(x, "secret-word") {
					t.Error("without encryption:", x)
				}
				if x := strings.Join(p.h.asked, "\n"); why != "" && strings.Contains(x, "LOGIN") {
					t.Error("signed in:", x)
				}
			})
		}
	}
}

// Somebody between the two cannot talk the server out of encryption.
func TestMailboxOpenLine(t *testing.T) {
	a := newAuthority(t)
	good := a.certificates()[""]
	for name, change := range map[string]func(p *bothSides){
		"no encryption at all": func(p *bothSides) { p.b.Security = "tls" },
		"no STARTTLS":          func(p *bothSides) { p.b.Security = "starttls" },
		"STARTTLS refused":     func(p *bothSides) { p.b.Security, p.h.refuse = "starttls", "STARTTLS" },
		"words before it": func(p *bothSides) {
			p.b.Security, p.h.secure, p.h.later, p.h.early = "starttls", good, true, "* OK hello\r\n"
		},
		"none far away":          func(p *bothSides) { p.b.Security, p.b.IMAP = "none", "mail.example:143" },
		"a word nobody knows":    func(p *bothSides) { p.b.Security = "TLS" },
		"an authority not there": func(p *bothSides) { p.b.Security, p.b.Authority = "starttls", "/nowhere.pem" },
	} {
		t.Run(name, func(t *testing.T) {
			p := openBoth(t, "MOVE")
			p.b.Authority = a.file
			p.h.Lock()
			change(p)
			p.h.Unlock()
			if e := p.a.collect(context.Background(), p.b); e == nil {
				t.Error("it signed in")
			}
			p.h.Lock()
			defer p.h.Unlock()
			if x := strings.Join(p.h.asked, "\n"); strings.Contains(x, "LOGIN") {
				t.Error("the password left:", x)
			}
		})
	}
	// Such settings are refused at the start already.
	for _, b := range []BoxServer{{Security: "none", IMAP: "mail.example:143"}, {Security: "TLS", IMAP: "127.0.0.1:1"}, {IMAP: "127.0.0.1:1", Authority: "/nowhere.pem"}} {
		b.Address, b.User = "ada@us.example", "ada"
		if (&Mailer{Folder: "/tmp", From: "x@us.example", Boxes: []BoxServer{b}}).check() == nil {
			t.Error("accepts", b)
		}
	}
}

// postHost takes in emails.
type postHost struct {
	sync.Mutex
	address, can string
	secure       *tls.Config
	later        bool
	open, asked  []string
	letters      int
	says         map[string]string // other answers, and empty ends the connection
}

func newPostHost(t *testing.T, secure *tls.Config, later bool, can string) *postHost {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { l.Close() })
	h := &postHost{address: l.Addr().String(), secure: secure, later: later, can: can}
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			go h.serve(c)
		}
	}()
	return h
}
func (h *postHost) serve(c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(20 * time.Second))
	safe := h.secure != nil && !h.later
	if safe {
		c = tls.Server(c, h.secure)
	}
	fmt.Fprint(c, "220 ready\r\n")
	r := bufio.NewReader(c)
	for {
		line, e := r.ReadString('\n')
		if e != nil {
			return
		}
		line = strings.TrimSpace(line)
		h.Lock()
		h.asked = append(h.asked, line)
		if !safe {
			h.open = append(h.open, line)
		}
		h.Unlock()
		word, _, _ := strings.Cut(line, " ")
		if x, ok := h.says[word]; ok {
			if x == "" {
				return
			}
			fmt.Fprint(c, x+"\r\n")
			continue
		}
		switch word {
		case "EHLO":
			fmt.Fprintf(c, "250-here\r\n%s250 AUTH PLAIN\r\n", map[bool]string{true: "250-" + h.can + "\r\n"}[h.can != "" && !safe])
		case "STARTTLS":
			if h.secure == nil {
				fmt.Fprint(c, "454 not now\r\n")
				continue
			}
			fmt.Fprint(c, "220 go\r\n")
			c = tls.Server(c, h.secure)
			r, safe = bufio.NewReader(c), true
		case "AUTH":
			fmt.Fprint(c, "235 welcome\r\n")
		case "DATA":
			fmt.Fprint(c, "354 go on\r\n")
			for line != ".\r\n" {
				if line, e = r.ReadString('\n'); e != nil {
					return
				}
			}
			h.Lock()
			h.letters++
			h.Unlock()
			fmt.Fprint(c, "250 taken\r\n")
		default:
			fmt.Fprint(c, "250 fine\r\n")
		}
	}
}

// Emails leave the same way: encrypted, to the right server, or not at all.
func TestMailSecure(t *testing.T) {
	a := newAuthority(t)
	send := func(h *postHost, security string) error {
		box := BoxServer{Address: "ada@us.example", IMAP: "127.0.0.1:1", User: "ada", Password: "secret-word", Server: h.address, SendSecurity: security, Authority: a.file}
		m := (&Mailer{Folder: "/tmp", From: "x@us.example", Boxes: []BoxServer{box}}).outlet([]string{"ada@us.example"})
		if e := m.check(); e != nil {
			t.Fatal(e)
		}
		return m.send(context.Background(), &letter{id: 1, from: []string{"ada@us.example"}, to: []string{"zoe@acme.example"}, raw: []byte("Subject: x\r\n\r\nx\r\n")})
	}
	closed := func(h *postHost, what string) {
		t.Helper()
		h.Lock()
		defer h.Unlock()
		if x := strings.Join(h.open, "\n"); strings.Contains(x, "AUTH") || strings.Contains(x, "MAIL") {
			t.Error(what, "without encryption:", x)
		}
	}
	for _, security := range []string{"", "starttls", "tls"} {
		for why, secure := range a.certificates() {
			h := newPostHost(t, secure, security != "tls", "STARTTLS")
			e := send(h, security)
			closed(h, security+" "+why)
			if why == "" {
				if e != nil || h.letters != 1 {
					t.Error(security, e, h.letters)
				}
				continue
			}
			if e == nil || !strings.Contains(e.Error(), why) || h.letters != 0 || strings.Contains(strings.Join(h.asked, "\n"), "AUTH") {
				t.Error(security, why, e, h.asked)
			}
			// A certificate gets renewed, so the email waits for the next try.
			if x, ok := e.(*mailFault); why != "be" && (!ok || !x.again) {
				t.Error(security, why, "is not tried again")
			}
		}
	}
	for security, can := range map[string]string{"": "", "starttls": "STARTTLS", "tls": ""} {
		h := newPostHost(t, nil, true, can)
		if e := send(h, security); e == nil {
			t.Error(security, "sends without encryption")
		}
		closed(h, security)
	}
	if e := (&Mailer{Server: "mail.example:25", Security: "none", From: "a@us.example"}).send(context.Background(), &letter{}); e == nil || !strings.Contains(e.Error(), "no secure") {
		t.Error("far away without encryption:", e)
	}
}

// Trouble before the encryption passes, so the email is tried again. What a
// server says about a sign-in is not repeated.
func TestMailTrouble(t *testing.T) {
	a := newAuthority(t)
	good := a.certificates()[""]
	for name, x := range map[string]struct {
		says  map[string]string
		again bool
	}{
		"not now":          {map[string]string{"STARTTLS": "454 not available for now"}, true},
		"too busy":         {map[string]string{"EHLO": "421 too busy", "HELO": "421 too busy"}, true},
		"gone at hello":    {map[string]string{"EHLO": ""}, true},
		"gone at STARTTLS": {map[string]string{"STARTTLS": ""}, true},
		"never":            {map[string]string{"EHLO": "250 AUTH PLAIN"}, false},
		"wrong password":   {map[string]string{"AUTH": "535 you said AGFkYQBzZWNyZXQtd29yZA=="}, false},
	} {
		h := newPostHost(t, good, true, "STARTTLS")
		h.says = x.says
		m := &Mailer{Server: h.address, User: "ada", Password: "secret-word", From: "ada@us.example", Authority: a.file}
		e := m.send(context.Background(), &letter{id: 1, from: []string{"ada@us.example"}, to: []string{"zoe@acme.example"}, raw: []byte("Subject: x\r\n\r\nx\r\n")})
		if fault, ok := e.(*mailFault); !ok || fault.again != x.again || strings.Contains(e.Error(), "AGFk") || h.letters != 0 {
			t.Errorf("%s: %v", name, e)
		}
	}
}
