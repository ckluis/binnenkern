package binnenkern

import (
	"bufio"
	"context"
	"crypto/tls"
	"database/sql"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// bothHost is a mail server with folders, on which things change from both
// sides. It answers the way common servers do.
type bothHost struct {
	sync.Mutex
	t        *testing.T
	address  string
	can      string
	folders  []*bothFolder
	asked    []string
	cut      string // after this command the connection ends, and the command was done
	cutFirst string // before it, so it was not done
	refuse   string
	steady   bool // tells when nothing changed
	change   int
	secure   *tls.Config                 // with it, connections are encrypted
	later    bool                        // only after STARTTLS
	early    string                      // what somebody in between adds to the answer to STARTTLS
	open     []string                    // what came in without encryption
	before   func(command string)        // somebody acts right before a command
	between  func(command string) string // what the server says before its answer
}
type bothFolder struct {
	name, flags string
	epoch, next int
	list        []*bothMail
}
type bothMail struct {
	id            int
	read, deleted bool
	raw           string
}

func newBothHost(t *testing.T, can string) *bothHost {
	t.Helper()
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	h := &bothHost{t: t, address: l.Addr().String(), can: can}
	for i, x := range [][2]string{{"INBOX", ""}, {"Verzonden", `\Sent`}, {"Archief", `\Archive`}, {"Prullenbak", `\Trash`}, {"Spam", `\Junk`}, {"Projects/Roof", ""}, {"Drafts", `\Drafts`}, {"Top", `\Noselect`}} {
		h.folders = append(h.folders, &bothFolder{name: x[0], flags: x[1], epoch: 100 + i, next: 1})
	}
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
func (h *bothHost) in(name string) *bothFolder {
	for _, f := range h.folders {
		if f.name == name {
			return f
		}
	}
	return nil
}
func (h *bothHost) add(f *bothFolder, raw string, read bool) *bothMail {
	x := &bothMail{id: f.next, read: read, raw: raw}
	f.next++
	f.list = append(f.list, x)
	h.change++
	return x
}

// put is a new email in a folder.
func (h *bothHost) put(folder, name string, read bool, more ...string) {
	h.Lock()
	defer h.Unlock()
	from, to := "Zoe Ash <zoe@acme.example>", "ada@us.example"
	came := fmt.Sprintf("Received: from acme.example\n by us.example; delivery %d\n", h.change)
	if folder == "Verzonden" {
		from, to, came = to, from, ""
	}
	h.add(h.in(folder), strings.ReplaceAll(came+fmt.Sprintf("From: %s\nTo: %s\nSubject: About %s\nDate: Mon, 14 Dec 2026 08:00:00 +0000\nMessage-ID: <%s@acme.example>\n%s\nText of %s\n", from, to, name, name, strings.Join(append(more, ""), "\n"), name), "\n", "\r\n"), read)
}

// find tells in which folders an email is, and whether it is read there.
func (h *bothHost) find(name string) string {
	h.Lock()
	defer h.Unlock()
	var out []string
	for _, f := range h.folders {
		for _, x := range f.list {
			if strings.Contains(x.raw, "Message-ID: <"+name+"@") && !x.deleted {
				out = append(out, f.name+map[bool]string{true: "", false: " new"}[x.read])
			}
		}
	}
	return strings.Join(out, ", ")
}

// moves is what somebody does in another program.
func (h *bothHost) moves(name, to string) {
	h.Lock()
	defer h.Unlock()
	for _, f := range h.folders {
		if i := slices.IndexFunc(f.list, func(x *bothMail) bool { return !x.deleted && strings.Contains(x.raw, "Message-ID: <"+name+"@") }); i >= 0 {
			x := f.list[i]
			f.list = slices.Delete(f.list, i, i+1)
			if h.change++; to != "" {
				h.add(h.in(to), x.raw, x.read)
			}
			return
		}
	}
	h.t.Fatalf("no email %s", name)
}
func (h *bothHost) reads(name string, read bool) {
	h.Lock()
	defer h.Unlock()
	h.change++
	for _, f := range h.folders {
		for _, x := range f.list {
			if strings.Contains(x.raw, "Message-ID: <"+name+"@") {
				x.read = read
			}
		}
	}
}
func (h *bothHost) serve(c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(20 * time.Second))
	h.Lock()
	secure, early := h.secure, h.early
	safe := secure != nil && !h.later
	h.Unlock()
	if safe {
		c = tls.Server(c, secure)
	}
	fmt.Fprint(c, "* OK ready\r\n")
	r := bufio.NewReader(c)
	var at *bothFolder
	writes := false
	unquote := func(v string) string {
		v = strings.TrimSpace(v)
		return strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(v[1 : len(v)-1])
	}
	for {
		line, e := r.ReadString('\n')
		if e != nil {
			return
		}
		tag, command, _ := strings.Cut(strings.TrimSpace(line), " ")
		h.Lock()
		before := h.before
		h.Unlock()
		if before != nil {
			before(command)
		}
		if h.between != nil {
			io.WriteString(c, h.between(command))
		}
		h.Lock()
		h.asked = append(h.asked, command)
		if !safe {
			h.open = append(h.open, command)
		}
		if command == "STARTTLS" && h.refuse == "" && secure != nil && !safe {
			h.Unlock()
			fmt.Fprintf(c, "%s OK go\r\n%s", tag, early)
			c = tls.Server(c, secure)
			r, safe = bufio.NewReader(c), true
			continue
		}
		if h.cutFirst != "" && strings.HasPrefix(command, h.cutFirst) {
			h.cutFirst = ""
			h.Unlock()
			return
		}
		ok := "OK done"
		if h.refuse != "" && strings.HasPrefix(command, h.refuse) {
			h.Unlock()
			fmt.Fprintf(c, "%s NO not now\r\n", tag)
			continue
		}
		word, rest, _ := strings.Cut(command, " ")
		if word == "UID" {
			word, rest, _ = strings.Cut(rest, " ")
			word = "UID " + word
		}
		out := ""
		one := func(v string) *bothMail {
			n := parseID(v)
			for _, x := range at.list {
				if x.id == n {
					return x
				}
			}
			return nil
		}
		switch word {
		case "LOGIN", "NOOP":
		case "STARTTLS":
			ok = "BAD unknown"
		case "LOGOUT":
			out = "* BYE\r\n"
		case "CAPABILITY":
			out = "* CAPABILITY IMAP4rev1 " + h.can + "\r\n"
		case "LIST":
			for _, f := range h.folders {
				out += fmt.Sprintf("* LIST (%s) \"/\" \"%s\"\r\n", f.flags, f.name)
			}
		case "SELECT", "EXAMINE":
			if at = h.in(unquote(rest)); at == nil {
				ok = "NO no such folder"
				break
			}
			writes = word == "SELECT"
			out = fmt.Sprintf("* %d EXISTS\r\n* OK [UIDVALIDITY %d] v\r\n* OK [UIDNEXT %d] n\r\n", len(at.list), at.epoch, at.next)
			if h.steady {
				out += fmt.Sprintf("* OK [HIGHESTMODSEQ %d] m\r\n", h.change+1)
			}
		case "UID SEARCH":
			out = "* SEARCH"
			from := 0
			if _, v, ok := strings.Cut(rest, " UID "); ok {
				from = parseID(strings.Split(v, ":")[0])
			}
			name := ""
			if _, v, ok := strings.Cut(rest, "HEADER Message-ID "); ok {
				name = unquote(v)
			}
			since := time.Time{}
			if _, v, ok := strings.Cut(rest, "SINCE "); ok {
				since, _ = time.Parse("2-Jan-2006", v)
			}
			for i, x := range at.list {
				if !since.IsZero() && since.After(time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC)) {
					continue
				}
				if x.deleted && strings.Contains(rest, "UNDELETED") || x.read && strings.Contains(rest, "UNSEEN") || !strings.Contains(x.raw, name) || x.id < from && i < len(at.list)-1 {
					continue
				}
				out += fmt.Sprint(" ", x.id)
			}
			out += "\r\n"
		case "UID FETCH":
			v, what, _ := strings.Cut(rest, " ")
			x := one(v)
			if x == nil {
				break
			}
			flags := ""
			if x.read {
				flags += `\Seen `
			}
			if x.deleted {
				flags += `\Deleted`
			}
			part := x.raw
			if strings.Contains(what, "HEADER.FIELDS") {
				part, _, _ = strings.Cut(x.raw, "\r\n\r\n")
				part += "\r\n\r\n"
			}
			out = fmt.Sprintf("* 1 FETCH (UID %d FLAGS (%s) RFC822.SIZE %d BODY[] {%d}\r\n%s)\r\n", x.id, strings.TrimSpace(flags), len(x.raw), len(part), part)
		case "UID STORE":
			v, what, _ := strings.Cut(rest, " ")
			x, on := one(v), strings.HasPrefix(what, "+")
			if !writes {
				ok = "NO only to look at"
			} else if x != nil && strings.Contains(what, `\Seen`) {
				x.read = on
			} else if x != nil && strings.Contains(what, `\Deleted`) {
				x.deleted = on
			}
			h.change++
		case "UID MOVE", "UID COPY":
			v, to, _ := strings.Cut(rest, " ")
			f, x := h.in(unquote(to)), one(v)
			if f == nil || word == "UID MOVE" && (!strings.Contains(h.can, "MOVE") || !writes) {
				ok = "NO [TRYCREATE] no"
			} else if x != nil {
				h.add(f, x.raw, x.read)
				if word == "UID MOVE" {
					at.list = slices.DeleteFunc(at.list, func(y *bothMail) bool { return y == x })
				}
			}
		case "UID EXPUNGE":
			n := parseID(rest)
			at.list = slices.DeleteFunc(at.list, func(y *bothMail) bool { return y.id == n && y.deleted })
			h.change++
		case "APPEND":
			i := strings.LastIndex(rest, "{")
			raw := make([]byte, parseID(strings.TrimSuffix(rest[i+1:], "}")))
			fmt.Fprint(c, "+ go on\r\n")
			if _, e := io.ReadFull(r, raw); e != nil {
				h.Unlock()
				return
			}
			r.ReadString('\n')
			h.add(h.in(rest[1:strings.Index(rest[1:], `"`)+1]), string(raw), strings.Contains(rest[:i], `\Seen`))
		default:
			ok = "BAD unknown " + word
		}
		cut := h.cut != "" && strings.HasPrefix(command, h.cut)
		if cut {
			h.cut = ""
		}
		h.Unlock()
		if cut {
			return
		}
		fmt.Fprintf(c, "%s%s %s\r\n", out, tag, ok)
	}
}

type bothSides struct {
	*postOffice
	h *bothHost
	b BoxServer
}

// openBoth is the helpdesk with a mailbox that is the same on both sides.
func openBoth(t *testing.T, can string) *bothSides {
	t.Helper()
	if strings.Contains(can, "FAR") {
		// Every list stays in the database, as long ones do.
		postKeeps = -1
		defer func() { postKeeps = 0 }()
	}
	kept := `{"route":"copies","table":"copy_cop","fields":[{"name":"cop_id","label":"Id","type":"integer","description":"A field."},{"name":"cop_version","label":"Version","type":"integer","description":"A field."},{"name":"cop_eml_fk","label":"Email","type":"integer","description":"A field."},{"name":"cop_box_fk","label":"Box","type":"integer","description":"A field."},
		{"name":"cop_folder","label":"Folder","type":"string","optional":true,"description":"A field."},{"name":"cop_name","label":"Name","type":"string","optional":true,"description":"A field.","privacy":{"class":"personal","subject":"contact","purpose":"help"}},{"name":"cop_mark","label":"Mark","type":"string","optional":true,"description":"A field."},{"name":"cop_epoch","label":"Epoch","type":"string","optional":true,"description":"A field."},{"name":"cop_number","label":"Number","type":"integer","description":"A field."},{"name":"cop_read","label":"Read","type":"boolean","description":"A field."},{"name":"cop_want","label":"Want","type":"string","optional":true,"description":"A field."}]},{"route":"others"`
	if dsn := os.Getenv("BK_CLOCKS_TEST_DATABASE"); dsn != "" {
		if lastBoth != nil {
			lastBoth.a.Close() // What still works there would wait for the tables that go, and they for it.
		}
		db, e := sql.Open("pgx", dsn)
		if e != nil {
			t.Fatal(e)
		}
		// Each part starts with an empty database.
		if _, e = db.Exec(`DO $$ DECLARE n text; BEGIN FOR n IN SELECT nspname FROM pg_namespace WHERE nspname NOT LIKE 'pg\_%' AND nspname NOT IN ('public','information_schema') LOOP EXECUTE format('DROP SCHEMA %I CASCADE', n); END LOOP; END $$`); e != nil {
			t.Fatal(e)
		}
		db.Close()
	}
	p := openPost(t, `{"route":"others"`, kept, `"enum":["open","done"]`, `"enum":["open","done","trash"]`,
		`"Others":{"Resource":"others"`, `"Copies":{"Resource":"copies","Email":"cop_eml_fk","Box":"cop_box_fk","Folder":"cop_folder","Name":"cop_name","Mark":"cop_mark","Epoch":"cop_epoch","Number":"cop_number","Read":"cop_read","Want":"cop_want"},"Others":{"Resource":"others"`)
	h := newBothHost(t, can)
	b := BoxServer{Address: "ada@us.example", IMAP: h.address, User: "ada", Password: "x", Security: "none", Both: true}
	p.a.opt.Mailer.Boxes = []BoxServer{b}
	lastBoth = &bothSides{p, h, b}
	return lastBoth
}

var lastBoth *bothSides // of the part before
func (p *bothSides) round() {
	p.t.Helper()
	if e := p.a.collect(context.Background(), p.b); e != nil {
		p.t.Fatal(e)
	}
}

// all gives copies of the records as they are now. What the server does by
// itself goes on meanwhile, so this looks while nothing is being written.
func (p *bothSides) all(route string) []Row {
	p.a.mu.RLock()
	defer p.a.mu.RUnlock()
	out := slices.Clone(p.a.state.all(route))
	for i, x := range out {
		out[i] = maps.Clone(x)
	}
	return out
}
func (p *bothSides) one(route string, id int) Row {
	p.a.mu.RLock()
	defer p.a.mu.RUnlock()
	return maps.Clone(p.a.state.find(route, id))
}
func (p *bothSides) about(name string) Row {
	p.t.Helper()
	for _, x := range p.all("talks") {
		if x["name"] == "About "+name {
			return x
		}
	}
	p.t.Fatalf("no conversation about %s", name)
	return nil
}
func (p *bothSides) does2(name string, pairs ...string) {
	p.t.Helper()
	if _, e := p.step(1, append(pairs, "id", fmt.Sprint(p.about(name)["id"]))...); e != nil {
		p.t.Fatal(e)
	}
}

// same checks both sides at once.
func (p *bothSides) same(what, name, state string, unread bool, there string) {
	p.t.Helper()
	if x := p.about(name); x["state"] != state || x["unread"] != unread {
		p.t.Errorf("%s: here %v, unread %v", what, x["state"], x["unread"])
	}
	if at := p.h.find(name); at != there {
		p.t.Errorf("%s: there %q, not %q", what, at, there)
	}
}

func TestMailboxBothSides(t *testing.T) {
	for _, can := range []string{"MOVE UIDPLUS", "UIDPLUS", "", "MOVE FAR"} {
		t.Run(can, func(t *testing.T) {
			p := openBoth(t, can)
			h := p.h
			h.steady = can != ""
			for _, name := range []string{"a", "b", "c", "d"} {
				h.put("INBOX", name, name == "d")
			}
			h.put("Archief", "old", true)
			h.put("Prullenbak", "rubbish", true)
			p.round()
			if n := len(p.a.state.all("talks")); n != 5 {
				t.Fatalf("%d conversations", n)
			}
			p.same("new", "a", "open", true, "INBOX new")
			p.same("read there before", "d", "open", false, "INBOX")
			p.same("archived there before", "old", "done", false, "Archief")

			// From here to there.
			p.does2("a", "do", "read")
			p.does2("b", "do", "done")
			p.does2("c", "do", "trash")
			p.round()
			p.same("read here", "a", "open", false, "INBOX")
			p.same("done here", "b", "done", false, "Archief")
			p.same("deleted here", "c", "trash", false, "Prullenbak")
			p.does2("a", "do", "unread")
			p.does2("b", "do", "open")
			p.does2("c", "do", "open")
			p.round()
			p.same("unread here", "a", "open", true, "INBOX new")
			p.same("back here", "b", "open", false, "INBOX")
			p.same("restored here", "c", "open", false, "INBOX")

			// From there to here.
			h.reads("a", true)
			h.moves("b", "Archief")
			h.moves("c", "Prullenbak")
			h.moves("d", "")
			p.round()
			p.same("read there", "a", "open", false, "INBOX")
			p.same("archived there", "b", "done", false, "Archief")
			p.same("deleted there", "c", "trash", false, "Prullenbak")
			p.same("gone there", "d", "trash", false, "")
			h.reads("a", false)
			h.moves("b", "INBOX")
			h.moves("c", "INBOX")
			p.round()
			p.same("unread there", "a", "open", true, "INBOX new")
			p.same("back there", "b", "open", false, "INBOX")
			p.same("restored there", "c", "open", false, "INBOX")
			h.moves("b", "Projects/Roof")
			h.moves("c", "Spam")
			p.round()
			p.same("in a folder of its own", "b", "done", false, "Projects/Roof")
			p.same("junk", "c", "trash", false, "Spam")
			p.does2("b", "do", "open")
			p.round()
			p.same("back from a folder", "b", "open", false, "INBOX")

			// Both at once: what somebody does here counts.
			p.does2("a", "do", "done")
			h.moves("a", "Prullenbak")
			p.round()
			p.same("both", "a", "done", false, "Archief")

			p.round()
			// Nothing doubles, and a quiet round changes nothing.
			count, revision := len(p.a.state.all("emails")), p.a.state.Revision
			asked := len(h.asked)
			p.round()
			p.round()
			if len(p.a.state.all("emails")) != count || count != 5 || p.a.state.Revision != revision {
				t.Error("a quiet round changed something", count, len(p.a.state.all("emails")), revision, p.a.state.Revision)
			}
			for _, x := range h.asked[asked:] {
				if strings.Contains(x, "STORE") || strings.Contains(x, "MOVE") || strings.Contains(x, "COPY") || strings.HasPrefix(x, "SELECT") || h.steady && strings.Contains(x, "UNSEEN") {
					t.Error("a quiet round asks", x)
				}
			}
			// The numbers start again.
			h.Lock()
			for _, f := range h.folders {
				f.epoch += 50
				for _, x := range f.list {
					x.id += 1000
				}
				f.next += 1000
			}
			h.change++
			h.Unlock()
			p.round()
			p.does2("b", "do", "done")
			p.round()
			p.same("new numbers", "b", "done", false, "Archief")
			if n := len(p.a.state.all("emails")); n != count {
				t.Error("new numbers double emails", n)
			}
			for _, x := range p.a.state.all("boxes") {
				if x["problem"] != nil {
					t.Error(x["problem"])
				}
			}
		})
	}
}

func TestMailboxBothSent(t *testing.T) {
	p := openBoth(t, "MOVE UIDPLUS")
	p.h.put("INBOX", "a", true)
	p.round()
	id := fmt.Sprint("talks/", p.about("a")["id"])
	in := func() int { p.h.Lock(); defer p.h.Unlock(); return len(p.h.in("Verzonden").list) }
	write := func() string {
		t.Helper()
		if _, e := p.writes(1, "helper", "about", id, "to", "zoe@acme.example", "subject", "Re: About a", "body", "From here"); e != nil {
			t.Fatal(e)
		}
		return p.leaves()
	}
	write()
	p.round()
	if in() != 0 {
		t.Error("too soon")
	}
	p.at = p.at.Add(5 * time.Minute)
	p.h.cut = "APPEND" // It arrives, and nobody says so.
	if p.a.collect(context.Background(), p.b) == nil {
		t.Error("a broken connection is no problem")
	}
	p.round()
	p.round()
	if in() != 1 {
		t.Error("in the sent folder:", in())
	}
	// A provider that keeps it by itself.
	raw := write()
	p.h.Lock()
	p.h.add(p.h.in("Verzonden"), raw, true)
	p.h.Unlock()
	p.at = p.at.Add(5 * time.Minute)
	p.round()
	p.round()
	if in() != 2 || len(p.a.state.all("emails")) != 3 {
		t.Error("twice:", in(), len(p.a.state.all("emails")))
	}
	// An answer that is written in another program.
	p.h.put("Verzonden", "phone", true, "In-Reply-To: <a@acme.example>")
	p.round()
	if n := len(p.a.state.where("emails", "about", id)); n != 4 {
		t.Error(n, "emails in the conversation")
	}
	// Deleting takes both sides of the conversation along, and back.
	p.does2("a", "do", "trash")
	p.round()
	if in() != 0 || p.h.find("a") != "Prullenbak" || p.h.find("phone") != "Prullenbak" {
		t.Error("deleted:", in(), p.h.find("a"))
	}
	p.does2("a", "do", "open")
	p.round()
	if in() != 3 || p.h.find("a") != "INBOX" {
		t.Error("restored:", in(), p.h.find("a"))
	}
	// Deleting only what came in, as phones do.
	p.h.moves("a", "Prullenbak")
	p.round()
	if p.about("a")["state"] != "trash" || in() != 3 {
		t.Error("deleted there:", p.about("a"), in())
	}
}

// A connection that ends at any moment delays things and doubles nothing.
func TestMailboxBothBroken(t *testing.T) {
	for _, can := range []string{"MOVE UIDPLUS", "UIDPLUS"} {
		for _, at := range []string{"UID MOVE", "UID COPY", "UID STORE", "UID EXPUNGE", "UID SEARCH", "UID FETCH", "SELECT", "EXAMINE", "LIST"} {
			for _, done := range []bool{true, false} {
				t.Run(fmt.Sprint(can, " ", at, " ", done), func(t *testing.T) {
					p := openBoth(t, can)
					p.h.put("INBOX", "a", false)
					p.h.put("INBOX", "b", false)
					p.round()
					p.does2("a", "do", "done")
					p.h.moves("b", "Prullenbak")
					if done {
						p.h.cut = at
					} else {
						p.h.cutFirst = at
					}
					p.a.collect(context.Background(), p.b)
					p.round()
					p.round()
					p.same("a", "a", "done", false, "Archief")
					p.same("b", "b", "trash", true, "Prullenbak new")
					if n := len(p.a.state.all("emails")); n != 2 {
						t.Error(n, "emails")
					}
				})
			}
		}
	}
}

// Nothing happens to an email that has another name than ours.
func TestMailboxBothWrong(t *testing.T) {
	p := openBoth(t, "MOVE UIDPLUS")
	p.h.put("INBOX", "a", true)
	p.h.put("INBOX", "b", true)
	p.round()
	p.does2("a", "do", "trash")
	p.h.Lock()
	in := p.h.in("INBOX")
	in.list = in.list[1:]
	in.list[0].id = 1 // The number of a is now b.
	p.h.Unlock()
	p.round()
	if at := p.h.find("b"); at != "INBOX" {
		t.Error("the wrong email moved to", at)
	}
	// A refusal does not keep the others waiting.
	p.h.put("INBOX", "c", true)
	p.h.put("INBOX", "d", false)
	p.round()
	p.h.refuse = "UID MOVE"
	p.does2("c", "do", "done")
	p.does2("d", "do", "read")
	for range 5 {
		p.a.collect(context.Background(), p.b)
	}
	if p.h.find("d") != "INBOX" || p.h.find("c") != "INBOX" {
		t.Error("after a refusal:", p.h.find("c"), p.h.find("d"))
	}
	// The change waits, and people see why.
	if x := p.a.state.find("boxes", 1); x["problem"] != "The mailbox answers: not now" {
		t.Error("the problem:", x)
	}
	p.h.refuse = ""
	p.at = p.at.Add(time.Hour)
	p.round()
	p.same("after the refusal", "c", "done", false, "Archief")
	// Without the setting nothing changes there.
	p.b.Both = false
	asked := len(p.h.asked)
	p.does2("d", "do", "done")
	p.round()
	for _, x := range p.h.asked[asked:] {
		if strings.HasPrefix(x, "SELECT") || strings.Contains(x, "MOVE") {
			t.Error("changes without the setting:", x)
		}
	}
	p.b.Both = true
	p.round()
	p.same("later", "d", "done", false, "Archief")
}

func TestMailboxFolderNames(t *testing.T) {
	for v, want := range map[string]string{"Sent": "Sent", "R&D": "R&-D", "Gelöscht": "Gel&APY-scht", "日本語": "&ZeVnLIqe-", "Entwürfe 😀": "Entw&APw-rfe &2D3eAA-"} {
		if got := folderName(v); got != want {
			t.Errorf("%s: %s, not %s", v, got, want)
		}
	}
}

// Nobody learns from the lists of an administrator how somebody sorts their
// emails, and one deleted email does not take the conversation along.
func TestMailboxBothPrivate(t *testing.T) {
	p := openBoth(t, "MOVE")
	p.h.put("INBOX", "a", true)
	p.h.put("INBOX", "b", true, "In-Reply-To: <a@acme.example>")
	p.round()
	p.h.moves("a", "Prullenbak")
	p.h.moves("b", "Projects/Roof")
	p.round()
	p.same("one of two", "a", "done", false, "Prullenbak")
	items := p.as(1, "helper").emails("talks", num(p.about("a")["id"]))["items"].([]Row)
	if len(items) != 2 || items[0]["gone"] != false || items[1]["gone"] != true {
		t.Error("the emails:", items)
	}
	for _, who := range []Identity{{Role: "admin", User: 3}, {Role: "admin", User: 1}, {Role: "helper", User: 1}} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/copies", nil)
		p.a.as(who).Handler().ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), "Roof") {
			t.Errorf("%v sees the folders: %s", who, w.Body)
		}
	}
}
