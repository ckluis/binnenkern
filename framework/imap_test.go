package binnenkern

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// mailHost is a small server for one mailbox, with an inbox and a sent folder.
type mailHost struct {
	sync.Mutex
	address  string
	folders  map[string][]hostMail
	validity int
	password string
	greeting string
	asked    []string
	break_   string // a command after which the connection ends
}
type hostMail struct {
	id    int
	flags string
	raw   string
}

func newMailHost(t *testing.T) *mailHost {
	t.Helper()
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	h := &mailHost{address: l.Addr().String(), folders: map[string][]hostMail{"INBOX": nil, `Sent "Items"`: nil}, validity: 7, password: `p"w\1`, greeting: "* OK ready"}
	t.Cleanup(func() { l.Close() })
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
func (h *mailHost) put(folder string, id int, flags, raw string) {
	h.Lock()
	defer h.Unlock()
	h.folders[folder] = append(h.folders[folder], hostMail{id, flags, strings.ReplaceAll(raw, "\n", "\r\n")})
}
func (h *mailHost) serve(c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	h.Lock()
	fmt.Fprint(c, h.greeting+"\r\n")
	h.Unlock()
	r := bufio.NewReader(c)
	folder := ""
	unquote := func(v string) string {
		return strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(v[1 : len(v)-1])
	}
	for {
		line, e := r.ReadString('\n')
		if e != nil {
			return
		}
		tag, command, _ := strings.Cut(strings.TrimSpace(line), " ")
		h.Lock()
		h.asked = append(h.asked, command)
		word, rest, _ := strings.Cut(command, " ")
		ok := "OK done"
		if h.break_ != "" && strings.HasPrefix(command, h.break_) {
			h.Unlock()
			return
		}
		switch word {
		case "LOGIN":
			if rest != `"ada" `+imapText(h.password) {
				ok = "NO wrong"
			}
		case "LIST":
			fmt.Fprint(c, "* LIST (\\HasNoChildren) \"/\" INBOX\r\n* LIST (\\HasNoChildren \\Sent) \"/\" \"Sent \\\"Items\\\"\"\r\n")
		case "EXAMINE":
			folder = unquote(rest)
			if _, known := h.folders[folder]; !known {
				ok = "NO no such folder"
				break
			}
			fmt.Fprintf(c, "* %d EXISTS\r\n* OK [UIDVALIDITY %d] valid\r\n", len(h.folders[folder]), h.validity)
		case "UID":
			if at, found := strings.CutPrefix(rest, "SEARCH UID "); found || strings.HasPrefix(rest, "SEARCH SINCE") {
				from := parseID(strings.Split(at, ":")[0])
				out := "* SEARCH"
				for i, x := range h.folders[folder] {
					// A real server gives the last one for a range beyond it.
					if x.id >= from || i == len(h.folders[folder])-1 {
						out += fmt.Sprintf(" %d", x.id)
					}
				}
				fmt.Fprint(c, out+"\r\n")
				break
			}
			var id int
			fmt.Sscanf(rest, "FETCH %d", &id)
			for i, x := range h.folders[folder] {
				if x.id != id {
					continue
				}
				if strings.Contains(rest, "SIZE") {
					fmt.Fprintf(c, "* %d FETCH (UID %d RFC822.SIZE %d)\r\n", i+1, id, len(x.raw))
				} else {
					fmt.Fprintf(c, "* %d FETCH (UID %d FLAGS (%s) BODY[] {%d}\r\n%s)\r\n", i+1, id, x.flags, len(x.raw), x.raw)
				}
			}
		case "LOGOUT":
			fmt.Fprint(c, "* BYE\r\n")
		default:
			ok = "BAD unknown"
		}
		h.Unlock()
		fmt.Fprintf(c, "%s %s\r\n", tag, ok)
	}
}

func TestMailboxElsewhere(t *testing.T) {
	p, h := openPost(t), newMailHost(t)
	b := BoxServer{Address: "Ada@us.example", IMAP: h.address, User: "ada", Password: h.password, Security: "none"}
	round := func() error { t.Helper(); return p.a.collect(context.Background(), b) }
	mail := func(n int, more, text string) string {
		return fmt.Sprintf("From: Zoe Ash <zoe@acme.example>\nTo: ada@us.example\nSubject: Letter %d\nDate: Mon, 14 Dec 2026 08:0%d:00 +0000\nMessage-ID: <h%d@acme.example>\n%s\n%s\n", n, n%10, n, more, text)
	}
	h.put("INBOX", 4, `\Seen`, mail(1, "", "An old one"))
	h.put("INBOX", 9, "", mail(2, "", "A new one (with a bracket) {12}"))
	h.put(`Sent "Items"`, 3, `\Seen`, "From: ada@us.example\nTo: zoe@acme.example\nSubject: Re: Letter 1\nDate: Mon, 14 Dec 2026 09:00:00 +0000\nMessage-ID: <s1@us.example>\nIn-Reply-To: <h1@acme.example>\n\nFrom my phone\n")
	if e := round(); e != nil {
		t.Fatal(e)
	}
	if n := len(p.a.state.all("talks")); n != 2 {
		t.Fatalf("%d conversations", n)
	}
	if x := p.talk(1); x["unread"] != false || x["start"] != "From my phone" || x["ours"] != true || x["last"] != "2026-12-14T09:00:00Z" || x["with"] != "Zoe Ash" {
		t.Errorf("the first: %v", x)
	}
	if x := p.talk(2); x["unread"] != true || x["start"] != "A new one (with a bracket) {12}" {
		t.Errorf("the second: %v", x)
	}
	box := func() Row { return p.a.state.find("boxes", 1) }
	if x := box(); x["seen"] != "7:9 7:3" || x["problem"] != nil {
		t.Errorf("the mailbox: %v", x)
	}
	// The next round finds only what is new.
	version, count := box()["version"], len(p.a.state.all("emails"))
	if e := round(); e != nil || box()["version"] != version || len(p.a.state.all("emails")) != count {
		t.Error("a round without news changed something", e)
	}
	h.put("INBOX", 10, "", mail(3, "References: <h1@acme.example>\n", "An answer"))
	h.put("INBOX", 11, "", "no email at all")
	if e := round(); e != nil || p.talk(1)["unread"] != true || box()["seen"] != "7:11 7:3" {
		t.Error("the next one:", e, p.talk(1), box())
	}
	// An email written here is not doubled by the copy in the sent folder.
	if _, e := p.writes(1, "helper", "about", "talks/1", "to", "zoe@acme.example", "subject", "Re: Letter 1", "body", "From here"); e != nil {
		t.Fatal(e)
	}
	h.put(`Sent "Items"`, 4, `\Seen`, strings.ReplaceAll(p.leaves(), "\r\n", "\n"))
	count = len(p.a.state.all("emails"))
	if e := round(); e != nil || len(p.a.state.all("emails")) != count {
		t.Error("a copy counts twice", e)
	}
	// After the numbers of the server start again, nothing comes twice.
	h.Lock()
	h.validity = 8
	h.Unlock()
	if e := round(); e != nil || len(p.a.state.all("emails")) != count || box()["seen"] != "8:11 8:4" {
		t.Error("new numbers:", e, len(p.a.state.all("emails")), count, box())
	}
	// What goes wrong stands at the mailbox, and goes away again.
	wrong := func(what, want string) {
		t.Helper()
		round()
		if x := box(); !strings.Contains(argString(x, "problem"), want) || strings.Contains(argString(x, "problem"), "p\"w") || x["seen"] != "8:11 8:4" {
			t.Errorf("%s: %v", what, x)
		}
	}
	b.Password = "other"
	wrong("a wrong password", "refuses the user or the password")
	b.Password = h.password
	b.Sent = "Nowhere"
	wrong("an unknown folder", "no such folder")
	b.Sent = ""
	h.Lock()
	h.break_ = "UID SEARCH"
	h.Unlock()
	wrong("a broken connection", "broke off")
	h.Lock()
	h.break_, h.greeting = "", "* BYE too many"
	h.Unlock()
	wrong("a server that refuses", "as expected")
	h.Lock()
	h.greeting = "* OK " + strings.Repeat("x", 2*mostAnswer)
	h.Unlock()
	wrong("endless text", "more than it should")
	h.Lock()
	h.greeting = "* OK {999999999999}"
	h.Unlock()
	wrong("a huge text", "more than it should")
	h.Lock()
	h.greeting = "* OK"
	h.Unlock()
	if e := round(); e != nil || box()["problem"] != nil {
		t.Error("the problem stays:", e, box())
	}
	for _, x := range h.asked {
		if word, _, _ := strings.Cut(strings.TrimPrefix(x, "UID "), " "); !strings.Contains("LOGIN LIST EXAMINE SEARCH FETCH LOGOUT", word) || strings.Contains(x, "BODY[") {
			t.Error("this can change something in the mailbox:", x)
		}
	}
	b.Address = "nobody@us.example"
	if e := round(); e != nil {
		t.Error("a mailbox that nobody made:", e)
	}
}

func TestMailboxSettings(t *testing.T) {
	ok := BoxServer{Address: "a@us.example", IMAP: "imap.us.example:993", User: "a"}
	for want, change := range map[string]func(*BoxServer){
		"":                    func(b *BoxServer) {},
		"address of its own":  func(b *BoxServer) { b.Address = "a" },
		"host and a port":     func(b *BoxServer) { b.IMAP = "imap.us.example" },
		"use tls or starttls": func(b *BoxServer) { b.Security = "none" },
		"check the user":      func(b *BoxServer) { b.Password = "a\r\nb1 LOGOUT" },
		"mail server needs":   func(b *BoxServer) { b.Server = "smtp" },
	} {
		b := ok
		change(&b)
		e := (&Mailer{Folder: "/tmp", From: "x@us.example", Boxes: []BoxServer{b}}).check()
		if (e == nil) != (want == "") || e != nil && !strings.Contains(e.Error(), want) {
			t.Errorf("%q: %v", want, e)
		}
	}
	if (&Mailer{Folder: "/tmp", From: "x@us.example", Boxes: []BoxServer{ok, ok}}).check() == nil {
		t.Error("one address twice")
	}
	m := &Mailer{Server: "all.example:587", Boxes: []BoxServer{{Address: "a@us.example", Server: "own.example:465", SendSecurity: "tls", User: "u"}, {Address: "b@us.example"}}}
	if m.outlet([]string{"A@us.example"}).Server != "own.example:465" || m.outlet([]string{"b@us.example"}) != m || m.outlet(nil) != m {
		t.Error("the wrong server for a letter")
	}
}
