package binnenkern

import (
	"bufio"
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/mail"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// BoxServer is a mailbox elsewhere that belongs to a mailbox of the
// application. It is a setting of the server, like the mail server itself, so
// its password never gets into the database or on a page.
type BoxServer struct {
	// Address is the one of the mailbox in the application.
	Address string `json:"address"`
	// IMAP is the host and port emails are read from. Nothing changes there,
	// except with Both.
	IMAP           string `json:"imap"`
	User, Password string
	// Security is tls, which is the default, or starttls. A server on this
	// computer may use none.
	Security string `json:"security,omitempty"`
	// Authority is a file with the certificate of a company that signs its
	// own. It counts for Server as well.
	Authority string `json:"authority,omitempty"`
	// Sent is the folder with what left by another program. Without it, the
	// server says which one that is.
	Sent string `json:"sent,omitempty"`
	// Both keeps the two mailboxes the same: what somebody reads, finishes or
	// deletes on one side is so on the other, and what leaves from here is in
	// the folder with what was sent.
	Both bool `json:"both,omitempty"`
	// Archive and Trash are the folders for what is done and for what was
	// deleted. Without them, the server says which ones those are.
	Archive string `json:"archive,omitempty"`
	Trash   string `json:"trash,omitempty"`
	// Days is how far back the first round goes.
	Days int `json:"days,omitempty"`
	// Server is the host and port its emails leave by, with the same user.
	// Without it they leave like all others. SendSecurity belongs to it.
	Server       string `json:"server,omitempty"`
	SendSecurity string `json:"sendSecurity,omitempty"`
}

const (
	fetchEvery  = time.Minute
	mostFetched = 100 // emails of one folder in one round
	mostDays    = 3650
	mostAnswer  = 1 << 20 // of an answer that is not an email
)

func (m *Mailer) checkBoxes() error {
	seen := map[string]bool{}
	for _, b := range m.Boxes {
		if list, e := addresses(b.Address); e != nil || len(list) != 1 || seen[strings.ToLower(b.Address)] {
			return fmt.Errorf("each mailbox in the mail settings needs an address of its own")
		}
		seen[strings.ToLower(b.Address)] = true
		host, port, e := net.SplitHostPort(b.IMAP)
		if e != nil || host == "" || port == "" {
			return fmt.Errorf("the mailbox %s needs a host and a port, such as imap.example.com:993", b.Address)
		}
		if !slices.Contains([]string{"", "tls", "starttls", "none"}, b.Security) || b.Security == "none" && !localHost(host) {
			return fmt.Errorf("use tls or starttls for a mailbox on another computer")
		}
		if _, e := secureTo(host, b.Authority); e != nil {
			return e
		}
		if strings.ContainsAny(b.User+b.Password+b.Sent+b.Archive+b.Trash, "\r\n\x00") || b.User == "" || b.Days < 0 || b.Days > mostDays {
			return fmt.Errorf("check the user, the folder and the days of the mailbox %s", b.Address)
		}
		if b.Both {
			// A folder with two meanings would finish or delete whatever arrives.
			names := map[string]bool{"inbox": true}
			for _, v := range []string{b.Sent, b.Archive, b.Trash} {
				if v = strings.ToLower(v); v != "" && names[v] {
					return fmt.Errorf("the folders for sent, finished and deleted emails of the mailbox %s need to differ, also from the inbox", b.Address)
				}
				names[v] = true
			}
		}
		if b.Server != "" {
			if e := (&Mailer{Server: b.Server, Security: b.SendSecurity, From: b.Address}).check(); e != nil {
				return e
			}
		}
	}
	return nil
}

// outlet is the server a letter leaves by.
func (m *Mailer) outlet(from []string) *Mailer {
	if m == nil || len(from) == 0 {
		return m
	}
	for _, b := range m.Boxes {
		if b.Server != "" && strings.EqualFold(b.Address, from[0]) {
			return &Mailer{Server: b.Server, User: b.User, Password: b.Password, Security: b.SendSecurity, Authority: b.Authority, From: b.Address}
		}
	}
	return m
}

// imapLink is a connection to a mailbox elsewhere.
type imapLink struct {
	conn  net.Conn
	r     *bufio.Reader
	n     int
	can   map[string]bool // what the server knows, in capitals
	open  string          // the folder that is open
	may   func() error    // tells before a change whether it is still allowed
	made  *boxWork        // remembers the copies we made
	until time.Time       // when the round ends
	last  time.Time       // when it ends at the latest
	host  string          // goes before the numbering of a folder, so that another server never fits
}

// imapAnswer is one line of a server, with the texts it holds apart.
type imapAnswer struct {
	size  int
	line  string
	texts [][]byte
}

// imapRefusal is what the server says no to.
type imapRefusal struct{ text string }

func (e *imapRefusal) Error() string { return e.text }

// openUntil opens a connection for a round.
func (b BoxServer) openUntil(ctx context.Context, until, last time.Time) (*imapLink, error) {
	c, e := b.open(ctx)
	if e == nil {
		c.until, c.last = until, last
		c.conn.SetDeadline(until)
	}
	return c, e
}

// waitFor gives one large email on a slow line its time, and gives back what
// ends that. The round lasts longer for it, so the rest has a chance as well.
func (c *imapLink) waitFor(size int) func() {
	if c.until.IsZero() {
		return func() {}
	}
	at := time.Now().Add(mostPerEmail + time.Duration(size/slowest)*time.Second)
	if size == 0 {
		at = earlier(at, c.until)
	}
	c.conn.SetDeadline(earlier(at, c.last))
	return func() {
		if size > 0 && time.Now().Add(time.Minute).After(c.until) {
			c.until = earlier(time.Now().Add(time.Minute), c.last)
		}
		c.conn.SetDeadline(c.until)
	}
}
func earlier(x, y time.Time) time.Time {
	if y.Before(x) {
		return y
	}
	return x
}

const signInTime = 30 * time.Second // a server that says nothing holds nobody up

func (b BoxServer) open(ctx context.Context) (*imapLink, error) {
	host, _, _ := net.SplitHostPort(b.IMAP)
	secure, e := secureTo(host, b.Authority)
	if e != nil {
		return nil, e
	}
	first, cancel := context.WithTimeout(ctx, signInTime)
	defer cancel()
	var conn net.Conn
	began := time.Now()
	switch {
	case b.Security == "" || b.Security == "tls":
		conn, e = (&tls.Dialer{Config: secure}).DialContext(first, "tcp", b.IMAP)
	case b.Security == "starttls" || b.Security == "none" && localHost(host):
		conn, e = (&net.Dialer{}).DialContext(first, "tcp", b.IMAP)
	default:
		return nil, fmt.Errorf("The mailbox offers no secure connection.")
	}
	if e != nil {
		noteAnswer(ctx, b.IMAP, began, e)
		if why := notSecure(host, e); why != nil {
			return nil, why
		}
		return nil, fmt.Errorf("The mailbox cannot be reached.")
	}
	at, _ := first.Deadline()
	conn.SetDeadline(at)
	// Stopping does not wait for a server that says nothing.
	context.AfterFunc(ctx, func() { conn.Close() })
	c := &imapLink{conn: conn, r: bufio.NewReader(conn)}
	fail := func(e error) (*imapLink, error) { conn.Close(); return nil, e }
	hello, e := c.answer(mostAnswer)
	noteAnswer(ctx, b.IMAP, began, e)
	if e != nil {
		return fail(e)
	}
	if !strings.HasPrefix(strings.ToUpper(hello.line), "* OK") {
		return fail(fmt.Errorf("The mailbox does not answer as expected."))
	}
	if b.Security == "starttls" {
		if _, e := c.do("STARTTLS"); e != nil {
			return fail(fmt.Errorf("The mailbox offers no secure connection."))
		}
		if c.r.Buffered() > 0 {
			// Something was said before the connection was secure.
			return fail(fmt.Errorf("The connection to the mailbox could not be secured."))
		}
		safe := tls.Client(conn, secure)
		if e := safe.HandshakeContext(first); e != nil {
			if why := notSecure(host, e); why != nil {
				return fail(why)
			}
			return fail(fmt.Errorf("The connection to the mailbox could not be secured."))
		}
		c.conn, c.r = safe, bufio.NewReader(safe)
	}
	if _, e := c.do("LOGIN " + imapText(b.User) + " " + imapText(b.Password)); e != nil {
		if refusal := (&imapRefusal{}); errors.As(e, &refusal) {
			e = fmt.Errorf("The mailbox refuses the user or the password.")
		}
		return fail(e)
	}
	conn.SetDeadline(time.Time{})
	return c, nil
}

func imapText(v string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`
}

var imapSize = regexp.MustCompile(`\{(\d+)\}$`)

// answer reads one line, together with the texts whose length it announces.
func (c *imapLink) answer(limit int) (*imapAnswer, error) {
	out := &imapAnswer{}
	size := 0
	for {
		var line []byte
		for {
			part, e := c.r.ReadSlice('\n')
			line = append(line, part...)
			if size += len(part); size > limit {
				return nil, fmt.Errorf("The mailbox sent more than it should.")
			}
			if e == nil {
				break
			}
			if !errors.Is(e, bufio.ErrBufferFull) {
				return nil, fmt.Errorf("The connection to the mailbox broke off.")
			}
		}
		text := strings.TrimRight(string(line), "\r\n")
		out.line += text
		n := imapSize.FindStringSubmatch(text)
		if n == nil {
			out.size = size
			return out, nil
		}
		length, e := strconv.Atoi(n[1])
		if size += length; e != nil || length > limit || size > limit {
			return nil, fmt.Errorf("The mailbox sent more than it should.")
		}
		raw := make([]byte, length)
		if _, e := io.ReadFull(c.r, raw); e != nil {
			return nil, fmt.Errorf("The connection to the mailbox broke off.")
		}
		out.texts = append(out.texts, raw)
	}
}

// do gives the server a command and collects what it answers. The limit counts
// for the whole answer.
func (c *imapLink) do(command string) ([]*imapAnswer, error) { return c.ask(command, mostAnswer) }
func (c *imapLink) ask(command string, limit int) ([]*imapAnswer, error) {
	c.n++
	tag := fmt.Sprintf("b%d", c.n)
	defer c.conn.SetWriteDeadline(c.until)
	if _, e := io.WriteString(c.conn, tag+" "+command+"\r\n"); e != nil {
		return nil, fmt.Errorf("The connection to the mailbox broke off.")
	}
	var out []*imapAnswer
	for lines := 0; ; lines++ {
		x, e := c.answer(limit)
		if e != nil {
			return nil, e
		}
		if limit -= x.size; lines > 100000 {
			return nil, fmt.Errorf("The mailbox sent more than it should.")
		}
		rest, ok := strings.CutPrefix(x.line, tag+" ")
		if !ok {
			out = append(out, x)
			continue
		}
		if word, text, _ := strings.Cut(rest, " "); !strings.EqualFold(word, "OK") {
			return nil, &imapRefusal{text}
		}
		return out, nil
	}
}

var (
	imapValidity = regexp.MustCompile(`(?i)\[UIDVALIDITY (\d+)\]`)
	imapFolder   = regexp.MustCompile(`(?i)^\* LIST \(([^)]*)\) (?:"(?:[^"\\]|\\.)*"|NIL) (.+)$`)
)

// fetched is an email from a mailbox elsewhere.
type fetched struct {
	raw        []byte
	sent, read bool
	place      string // where it is, to know it again
	// then is saved together with the email.
	then func(p *post, s *State, y Row) error
	may  func() error // says no when another server has the mailbox now
}

// sentFolder asks the server for the folder with what was sent.
func (c *imapLink) sentFolder() (string, error) {
	list, e := c.ask(`LIST "" "*"`, mostOfSearch)
	if refusal := (&imapRefusal{}); errors.As(e, &refusal) {
		return "", nil
	}
	if e != nil {
		return "", e
	}
	for _, x := range list {
		m := imapFolder.FindStringSubmatch(x.line)
		if m == nil || !slices.ContainsFunc(strings.Fields(m[1]), func(v string) bool { return strings.EqualFold(v, `\Sent`) }) {
			continue
		}
		name := m[2]
		if len(x.texts) > 0 {
			return string(x.texts[0]), nil
		}
		if len(name) > 1 && name[0] == '"' {
			name = strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(name[1 : len(name)-1])
		}
		return name, nil
	}
	return "", nil
}

// folder reads what is new in a folder. The place is the validity of its
// numbers and the last number that was read.
func (c *imapLink) folder(name, place string, sent bool, since time.Time, work boxHandled, again func() (*imapLink, error), take func(fetched) error) (string, error) {
	list, e := c.do("EXAMINE " + imapText(name))
	if e != nil {
		return place, e
	}
	validity, following := "", ""
	for _, x := range list {
		if m := imapValidity.FindStringSubmatch(x.line); m != nil {
			validity = m[1]
		}
		if m := imapWords["next"].FindStringSubmatch(x.line); m != nil {
			following = m[1]
		}
	}
	if validity == "" {
		return place, fmt.Errorf("The mailbox does not answer as expected.")
	}
	before, text, _ := strings.Cut(place, ":")
	last := 0
	search := "UID SEARCH SINCE " + since.UTC().Format("2-Jan-2006")
	if before == validity {
		last = parseID(text)
		search = fmt.Sprintf("UID SEARCH UID %d:*", last+1)
	}
	if list, e = c.do(search); e != nil {
		return place, e
	}
	var ids []int
	for _, x := range list {
		if rest, ok := strings.CutPrefix(strings.ToUpper(x.line), "* SEARCH"); ok {
			for _, v := range strings.Fields(rest) {
				if n := parseID(v); n > last {
					ids = append(ids, n)
				}
			}
		}
	}
	slices.Sort(ids)
	if before != validity {
		if last, e = c.begins(ids, following); e != nil {
			return place, e
		}
	}
	folder := work.key + " " + name + " " + validity
	// reached is up to where everything is done.
	reached := func() string {
		at := last
		for _, id := range ids {
			if !work.w.isHandled(folder, id) {
				break
			}
			at = id
		}
		work.w.isPast(folder, at)
		return validity + ":" + strconv.Itoa(at)
	}
	// What failed before goes last, so it keeps nothing else waiting.
	bad := func(id int) string { return folder + " bad " + strconv.Itoa(id) }
	todo := slices.DeleteFunc(slices.Clone(ids), func(id int) bool { return work.w.isHandled(folder, id) })
	slices.SortStableFunc(todo, func(x, y int) int { return work.w.fails(bad(x)) - work.w.fails(bad(y)) })
	defer func() {
		for _, id := range todo {
			if work.w.fails(bad(id)) > 0 {
				*work.missing++
			}
		}
	}()
	broke, refused := 0, 0
	for _, id := range todo[:min(len(todo), mostFetched)] {
		x, e := c.whole(id)
		if hollow := (&notHanded{}); errors.As(e, &hollow) {
			work.w.failed(bad(id))
			if refusal := (&imapRefusal{}); errors.As(hollow.why, &refusal) {
				if refused++; refused == mostRefused {
					break
				}
				continue
			}
			c.conn.Close()
			fresh, e := again()
			if e != nil {
				return reached(), e
			}
			*c = *fresh
			if broke++; broke == 3 {
				break
			}
			list, e := c.do("EXAMINE " + imapText(name))
			if e != nil {
				return reached(), e
			}
			if !slices.ContainsFunc(list, func(x *imapAnswer) bool {
				m := imapValidity.FindStringSubmatch(x.line)
				return m != nil && m[1] == validity
			}) {
				return reached(), nil // The next round starts again.
			}
			continue
		}
		if e != nil {
			return reached(), e
		}
		if x != nil {
			x.sent, x.place = sent, name+" "+validity+":"+strconv.Itoa(id)
			if e := take(*x); errors.Is(e, errAway) {
				return reached(), e
			} else if e != nil {
				work.w.failed(bad(id))
				continue // It is tried again, and the later ones come in.
			}
		}
		work.w.isDone(folder, id)
		work.w.fine(bad(id))
	}
	return reached(), nil
}

// whole reads one new email. It gives nothing when the email is gone or too
// large.
func (c *imapLink) whole(id int) (*fetched, error) {
	defer c.waitFor(0)()
	line, _, e := c.message(id, "RFC822.SIZE")
	if e != nil {
		return nil, &notHanded{why: e}
	}
	size := parseID(imapWord(line, "RFC822.SIZE"))
	if size > maxIncoming {
		return nil, nil
	}
	done := c.waitFor(size)
	raw, read, there, e := c.contents(id)
	done()
	if e == nil && there && len(raw) == 0 {
		e = errHollow
	}
	if e != nil {
		return nil, &notHanded{why: e}
	}
	if !there {
		return nil, c.absent(id)
	}
	return &fetched{raw: raw, read: read}, nil
}

// message asks for parts of one email. It can be gone in the meantime.
func (c *imapLink) message(id int, parts string) (string, []byte, error) {
	list, e := c.ask(fmt.Sprintf("UID FETCH %d (UID %s)", id, parts), maxIncoming+mostAnswer)
	if e != nil {
		return "", nil, e
	}
	line, raw := "", []byte(nil)
	for _, x := range list {
		// A server may also tell in between that something else changed.
		if strings.Contains(strings.ToUpper(x.line), " FETCH ") && imapWord(x.line, "UID") == strconv.Itoa(id) {
			if len(x.texts) > 0 {
				line, raw = x.line, x.texts[0]
			} else if raw == nil {
				line = x.line
			}
		}
	}
	return line, raw, nil
}

// errHollow is an email that came without its contents.
var errHollow error = &imapRefusal{"the server gave no contents"}

// contents reads a whole email.
func (c *imapLink) contents(id int) (raw []byte, read, there bool, e error) {
	line, raw, e := c.message(id, "FLAGS BODY.PEEK[]")
	// An email of nothing at all is told as two quotes.
	there = line != "" && (len(raw) > 0 || !strings.Contains(strings.ToUpper(line), "BODY[]"))
	return raw, strings.Contains(strings.ToLower(line), `\seen`), there, e
}
func imapWord(line, name string) string {
	fields := strings.FieldsFunc(strings.ToUpper(line), func(r rune) bool { return r == ' ' || r == '(' || r == ')' })
	if i := slices.Index(fields, name); i >= 0 && i+1 < len(fields) {
		return fields[i+1]
	}
	return ""
}

const roundTime = 5 * time.Minute

// startBoxes reads the mailboxes elsewhere every minute.
func (a *Engine) startBoxes() {
	if a.config.Mail == nil || a.config.Mail.Boxes == nil || a.opt.ReadAPI || a.opt.Mailer == nil || len(a.opt.Mailer.Boxes) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.stopBoxes, a.boxesDone = cancel, make(chan struct{})
	var all sync.WaitGroup
	busy := make(chan struct{}, 8)
	for _, b := range a.opt.Mailer.Boxes {
		// Each has its own pace, so a slow server keeps no other mailbox waiting.
		all.Go(func() {
			wait := time.NewTimer(2 * time.Second)
			defer wait.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-wait.C:
				}
				select {
				case <-ctx.Done():
					return
				case busy <- struct{}{}:
				}
				steady(func() error { return a.collect(ctx, b) })
				<-busy
				wait.Reset(fetchEvery)
			}
		})
	}
	go func() {
		all.Wait()
		close(a.boxesDone)
	}()
}

// looks reads something of the mailboxes.
func (a *Engine) looks(read func(p *post)) error {
	release, e := a.acquire(!a.distant())
	if e != nil {
		return e
	}
	defer release()
	read(a.post())
	return nil
}

// collect reads what is new in one mailbox elsewhere. The connection stays
// outside of the decisions of the application, so nobody waits for it.
func (a *Engine) collect(ctx context.Context, b BoxServer) error {
	stopped := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Two servers would each add what was sent, and undo what the other did. What
	// is known about the mailbox is read after the other one is done.
	lock := a.onlyOne(b)
	if lock == nil {
		return nil
	}
	id, seen, before, room := 0, "", "", 0
	if e := a.looks(func(p *post) {
		if p == nil {
			return
		}
		if box := p.find(b.Address); box != nil {
			id, seen, before = num(box["id"]), p.kept(box, p.Seen), p.kept(box, p.Problem)
			if f := p.boxes.fieldOrNil(p.Seen); f != nil {
				room = cmp.Or(f.Limit, 300)
			}
		}
	}); e != nil {
		return e
	}
	if id == 0 {
		return nil // Nobody made this mailbox yet.
	}
	inbox, sent, _ := strings.Cut(strings.TrimPrefix(seen, bothMark), " ")
	sent, _, _ = strings.Cut(sent, " ")
	since := a.now().AddDate(0, 0, -cmp.Or(b.Days, 30))
	last := time.Now().Add(roundTime * 6)
	again := func() (*imapLink, error) { return b.openUntil(ctx, earlier(time.Now().Add(roundTime), last), last) }
	problem := ""
	c, e := again()
	if e != nil && stopped.Err() == nil {
		defer lock.free()
	}
	if e == nil {
		defer func() { c.conn.Close() }()
		unsaved := 0
		take := func(x fetched) error {
			e := errHollow
			if x.may = lock.held; len(x.raw) > 0 {
				e = a.fetchedMail(id, x)
			}
			if e == nil || errors.Is(e, errAway) {
				return e
			}
			// It waits, and does not keep later ones out.
			log.Printf("An email in %s cannot be saved yet: %v", b.Address, e)
			return fmt.Errorf("An email could not be saved. The next round tries again.")
		}
		if b.Both {
			if seen, e = a.keepBoth(&boxRound{b: b, c: c, box: id, take: take, since: since, lock: lock, room: room, again: again, stopped: func() bool { return stopped.Err() != nil }}, seen); e == nil {
				c.do("LOGOUT")
			}
		} else if inbox, e = c.folder("INBOX", inbox, false, since, boxHandled{&a.boxWork, b.Address, &unsaved}, again, take); e == nil {
			name := b.Sent
			if name == "" {
				name, e = c.sentFolder()
			}
			if e == nil && name != "" {
				sent, e = c.folder(name, sent, true, since, boxHandled{&a.boxWork, b.Address, &unsaved}, again, take)
			}
		}
		if e == nil && !b.Both {
			c.do("LOGOUT")
			if unsaved > 0 {
				e = fmt.Errorf("Some new emails (%d) could not be taken in. The next tries follow.", unsaved)
			}
		}
	}
	if !b.Both {
		seen = strings.TrimSpace(inbox + " " + sent)
	}
	if e != nil {
		problem = e.Error()
		if refusal := (&imapRefusal{}); errors.As(e, &refusal) {
			problem = "The mailbox answers: " + refusal.text
		}
	}
	if stopped.Err() != nil || errors.Is(e, errAway) {
		problem = before // We went away, and the mailbox did nothing wrong.
	}
	if errors.Is(e, errAway) {
		e = nil
	}
	if e := a.boxNote(id, seen, problem, lock); e != nil {
		return e
	}
	return e
}

// boxHandled remembers the emails of a folder that were handled after one that
// waits.
type boxHandled struct {
	w       *boxWork
	key     string
	missing *int // those that could not be taken in
}

// fetchedMail saves one email from elsewhere.
func (a *Engine) fetchedMail(box int, f fetched) error {
	x, e := takeApart(f.raw)
	if e != nil {
		return nil // Some things in a mailbox are no emails.
	}
	done, e := a.beginDecision()
	if e != nil {
		return e
	}
	defer done()
	if f.may != nil {
		if e := f.may(); e != nil {
			return e
		}
	}
	a.principal, a.origin = "worker", "mail"
	at := a.post().full.state.find(a.config.Mail.Boxes.Resource, box)
	if at == nil {
		return missing
	}
	x.read = f.read
	_, e = a.boxed(at, x, f.sent, f.then)
	return e
}

// boxNote keeps how far a mailbox was read, and what is wrong with it.
func (a *Engine) boxNote(id int, seen, problem string, lock *boxLock) error {
	done, e := a.beginDecision()
	if e != nil {
		return e
	}
	defer done()
	a.principal, a.origin = "worker", "mail"
	p := a.post()
	box := p.full.state.find(p.Resource, id)
	if lock.held() != nil {
		return nil // The server that has the mailbox now knows better.
	}
	if box == nil || p.kept(box, p.Seen) == seen && p.kept(box, p.Problem) == problem {
		return nil
	}
	s := a.state.clone()
	x := s.edit(p.Resource, id)
	for name, v := range map[string]string{p.Seen: seen, p.Problem: problem} {
		if f := p.boxes.fieldOrNil(name); f != nil {
			if x[f.Key] = cut(v, cmp.Or(f.Limit, 300)); v == "" {
				delete(x, f.Key)
			}
		}
	}
	x["version"] = float64(num(x["version"]) + 1)
	return a.commit(s)
}

// find gives the mailbox with an address.
func (p *post) find(address string) Row {
	list := p.full.state.all(p.Resource)
	if i := slices.IndexFunc(list, func(x Row) bool { return strings.EqualFold(argString(x, p.address), address) }); i >= 0 {
		return list[i]
	}
	return nil
}
func (p *post) kept(box Row, name string) string {
	if f := p.boxes.fieldOrNil(name); f != nil {
		return argString(box, f.Key)
	}
	return ""
}

// fromBox tells whether an email left from a mailbox itself.
func (p *post) fromBox(box Row, from *mail.Address) bool {
	return strings.EqualFold(argString(box, p.address), from.Address)
}
