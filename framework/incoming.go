package binnenkern

import (
	"bytes"
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"html"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/http"
	"net/mail"
	"net/textproto"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Incoming takes email from outside. An answer joins the record that the
// first email was about, whatever kind of record that is. Any other email
// opens a record of its own, such as a question to support.
//
// The mail server hands over each email with a signed call, so the
// application needs no password of a mailbox. See receiveHTTP.
type Incoming struct {
	// Opens is the resource for an email that belongs to nothing yet. Values
	// can use {subject}, {text}, {address} and {name}.
	Opens  string
	Values Row
	// Party and Person are links on that resource. They are filled in when the
	// address is known.
	Party  string `json:"Party,omitempty"`
	Person string `json:"Person,omitempty"`
	// Then names the action that follows an email about a kind of record, such
	// as opening a question again.
	Then map[string]string `json:"Then,omitempty"`
	// Subject and Body answer the first email by themselves.
	Subject string `json:"Subject,omitempty"`
	Body    string `json:"Body,omitempty"`
}

const (
	mailReceived = "received"
	mailRead     = "read"
	// maxIncoming is the largest email that is taken, with its files.
	maxIncoming = 30 << 20
	mostParts   = 40
	receivePath = "/api/mail/incoming"
)

var (
	incomingWord = regexp.MustCompile(`\{([a-z]+)\}`)
	namedRecord  = regexp.MustCompile(`\b([A-Z]{3})-([1-9][0-9]{0,8})\b`)
	ownMessage   = regexp.MustCompile(`^([0-9]+)\.([0-9]+)@`)
	messageName  = regexp.MustCompile(`<([^<>\s]+)>`)
	// attribution is the line mail programs put above the text they quote.
	attribution = regexp.MustCompile(`(?i)^(on .+ wrote|am .+ schrieb.*|le .+ a écrit|el .+ escribió|op .+ schreef.*)\s*:$`)
	divider     = regexp.MustCompile(`(?i)^(-{2,} ?original message ?-{2,}|-{2,} ?ursprüngliche nachricht ?-{2,}|_{20,})$`)
	unseen      = regexp.MustCompile(`(?is)<(head|style|script|title)\b.*?</(head|style|script|title)>|<!--.*?-->`)
	lineTag     = regexp.MustCompile(`(?i)<br\s*/?>|</(p|div|tr|li|h[1-6]|blockquote|table)>`)
	anyTag      = regexp.MustCompile(`(?s)<[^>]*>`)
	blankLines  = regexp.MustCompile(`\n{3,}`)
)

func (a *Engine) checkIncoming() error {
	m := a.config.Mail
	in, e := m.Incoming, m.Emails
	if in == nil {
		return nil
	}
	emails, r := a.resource(e.Resource), a.resource(in.Opens)
	if !emails.field(e.Author).Optional || !a.resource(a.config.Files.Resource).field(a.config.Files.Author).Optional {
		return fmt.Errorf("email from outside has no author here, so the authors of emails and files are optional")
	}
	if f := emails.field(e.From); f == nil || f.Type != "string" || !f.Optional || f.Privacy == nil || f.Privacy.Class != "personal" {
		return fmt.Errorf("invalid field %q for mail", e.From)
	}
	if f := emails.field(e.Key); f == nil || f.Type != "string" || !f.Optional || f.historyExcluded() {
		return fmt.Errorf("invalid field %q for mail", e.Key)
	}
	if _, ok := m.Records[in.Opens]; !ok || r == nil {
		return fmt.Errorf("incoming email opens %q, which people cannot answer by email", in.Opens)
	}
	for name, v := range in.Values {
		f := r.field(name)
		text, _ := v.(string)
		words := incomingWord.FindAllStringSubmatch(text, -1)
		if f == nil || f.Derived || f.Formula != "" || f.Managed || len(words) == 0 && !f.check(v) || len(words) > 0 && (f.Type != "string" || len(f.Enum) > 0) {
			return fmt.Errorf("incoming email cannot set %s", name)
		}
		for _, w := range words {
			if !slices.Contains([]string{"subject", "text", "address", "name"}, w[1]) {
				return fmt.Errorf("unknown word %q for incoming email", w[1])
			}
		}
	}
	if f := r.field(in.Person); in.Person != "" && (f == nil || m.People == nil || f.Ref != m.People.Resource || !f.Optional) {
		return fmt.Errorf("incoming email cannot set the person %s", in.Person)
	}
	if f := r.field(in.Party); in.Party != "" && (f == nil || m.Addresses[f.Ref] == "" || !f.Optional) {
		return fmt.Errorf("incoming email cannot set the party %s", in.Party)
	}
	for route, name := range in.Then {
		if d, ok := a.config.Actions[name]; !ok || d.Resource != route || len(d.Inputs) > 0 || m.Records[route].Subject == "" && m.Records[route].Body == "" {
			return fmt.Errorf("invalid action %q after an email about %s", name, route)
		}
	}
	if (in.Subject == "") != (in.Body == "") {
		return fmt.Errorf("an answer to incoming email needs a subject and a text")
	}
	for _, w := range mailWord.FindAllStringSubmatch(in.Subject+" "+in.Body, -1) {
		if m.Records[in.Opens].Words[w[1]] == "" && !slices.Contains([]string{"number", "title", "company", "today"}, w[1]) {
			return fmt.Errorf("unknown word %q in the answer to incoming email", w[1])
		}
	}
	return nil
}

// received is an email from outside, taken apart.
type received struct {
	from                    *mail.Address
	to, copy, subject, text string
	key                     string
	refs                    []string
	// reached are the addresses it was delivered to, which can differ from
	// those in To.
	reached []string
	// read tells that somebody read it in another program.
	read bool
	at   time.Time
	// automatic marks answers of programs, such as an absence note.
	automatic bool
	files     []receivedFile
	// styled is the text with its formatting, if it has any.
	styled *letterText
}
type receivedFile struct {
	name string
	raw  []byte
}

var headerWords = mime.WordDecoder{CharsetReader: func(set string, r io.Reader) (io.Reader, error) {
	raw, e := io.ReadAll(r)
	return strings.NewReader(readable(raw, set)), e
}}

// Windows puts these letters where Latin-1 has none.
var windows = []rune("€\u0081‚ƒ„…†‡ˆ‰Š‹Œ\u008dŽ\u008f\u0090‘’“”•–—˜™š›œ\u009džŸ")

// readable turns bytes into text. A wrong name of the character set does not
// make a mess of text that is UTF-8.
func readable(raw []byte, set string) string {
	if !utf8.Valid(raw) || strings.HasPrefix(strings.ToLower(set), "iso-8859-1") && !utf8.Valid(raw) {
		out := make([]rune, len(raw))
		for i, b := range raw {
			out[i] = rune(b)
			if b >= 0x80 && b < 0xa0 {
				out[i] = windows[b-0x80]
			}
		}
		return string(out)
	}
	return string(raw)
}

// clean leaves out what a database or a page cannot hold.
func cleanText(v string) string {
	v = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u00a0", " ").Replace(v)
	v = strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\t' || r == 0x7f || r == utf8.RuneError {
			return -1
		}
		return r
	}, v)
	lines := strings.Split(v, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	return strings.TrimSpace(blankLines.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}
func plainOf(page string) string {
	page = unseen.ReplaceAllString(page, "")
	page = strings.Join(strings.Fields(page), " ")
	page = lineTag.ReplaceAllString(page, "\n")
	lines := strings.Split(html.UnescapeString(anyTag.ReplaceAllString(page, "")), "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return cleanText(strings.Join(lines, "\n"))
}

// answerOf leaves out the earlier emails that a mail program quotes below or
// above an answer. An answer between the quoted lines stays as it is.
func answerOf(text string) string {
	lines := strings.Split(text, "\n")
	from, to := answerIn(lines)
	return cleanText(strings.Join(lines[from:to], "\n"))
}

// answerIn finds the lines of the answer.
func answerIn(lines []string) (from, to int) {
	quoted := func(i int) bool { return strings.HasPrefix(lines[i], ">") || lines[i] == "" }
	cut := len(lines)
	for i := range lines {
		line := strings.TrimSpace(lines[i])
		joined := line
		if i+1 < len(lines) {
			// A long line above a quote goes on in the next one.
			joined += " " + strings.TrimSpace(lines[i+1])
		}
		if divider.MatchString(line) {
			cut = i
			break
		}
		if n := i + 1; attribution.MatchString(line) || attribution.MatchString(joined) {
			if !attribution.MatchString(line) {
				n++
			}
			rest := n
			for rest < len(lines) && quoted(rest) {
				rest++
			}
			if rest == len(lines) {
				cut = i
				break
			}
			if i == 0 && rest > n {
				return rest, len(lines)
			}
		}
	}
	for cut > 0 && quoted(cut-1) {
		cut--
	}
	if cut == 0 {
		return 0, len(lines)
	}
	return 0, cut
}

func takeApart(raw []byte) (*received, error) {
	m, e := mail.ReadMessage(bytes.NewReader(raw))
	if e != nil {
		return nil, fmt.Errorf("this is not an email")
	}
	header := func(name string) string {
		v, e := headerWords.DecodeHeader(m.Header.Get(name))
		if e != nil {
			v = readable([]byte(m.Header.Get(name)), "")
		}
		return strings.Join(strings.Fields(cleanText(v)), " ")
	}
	parser := mail.AddressParser{WordDecoder: &headerWords}
	list := func(name string) string {
		found, _ := parser.ParseList(m.Header.Get(name))
		return joinAddresses(found[:min(len(found), maxRecipients)])
	}
	out := &received{to: list("To"), copy: list("Cc"), subject: header("Subject")}
	from, e := parser.ParseList(cmp.Or(m.Header.Get("From"), m.Header.Get("Sender")))
	if e != nil || len(from) == 0 {
		return nil, fmt.Errorf("the email has no sender")
	}
	if _, e := addresses(from[0].Address); e != nil {
		return nil, e
	}
	out.from = from[0]
	if at, e := m.Header.Date(); e == nil {
		out.at = at
	}
	if x := messageName.FindStringSubmatch(m.Header.Get("Message-Id")); x != nil {
		out.key = x[1]
	} else {
		// Without a name, the contents tell two emails apart.
		sum := sha256.Sum256(raw)
		out.key = hex.EncodeToString(sum[:])
	}
	out.key = out.key[:min(len(out.key), 200)]
	// The email it answers comes first, then the latest of the others.
	for _, x := range messageName.FindAllStringSubmatch(m.Header.Get("In-Reply-To"), -1) {
		out.refs = append(out.refs, x[1])
	}
	others := messageName.FindAllStringSubmatch(m.Header.Get("References"), -1)
	for _, x := range slices.Backward(others[max(0, len(others)-50):]) {
		out.refs = append(out.refs, x[1])
	}
	for _, name := range []string{"Delivered-To", "X-Original-To", "Envelope-To"} {
		for _, v := range m.Header[textproto.CanonicalMIMEHeaderKey(name)] {
			if y, e := mail.ParseAddress(v); e == nil && len(out.reached) < maxRecipients {
				out.reached = append(out.reached, y.Address)
			}
		}
	}
	auto := strings.ToLower(m.Header.Get("Auto-Submitted"))
	out.automatic = auto != "" && auto != "no" || slices.Contains([]string{"bulk", "junk", "list", "auto_reply"}, strings.ToLower(m.Header.Get("Precedence"))) || m.Header.Get("X-Autoreply") != "" || strings.HasPrefix(strings.ToLower(from[0].Address), "mailer-daemon@")
	var text, page string
	parts := 0
	var walk func(head textproto.MIMEHeader, body io.Reader, depth int)
	walk = func(head textproto.MIMEHeader, body io.Reader, depth int) {
		if parts++; parts > mostParts || depth > 6 {
			return
		}
		kind, set, e := mime.ParseMediaType(head.Get("Content-Type"))
		if e != nil && kind == "" {
			kind = "text/plain"
		}
		if strings.HasPrefix(kind, "multipart/") && set["boundary"] != "" {
			r := multipart.NewReader(body, set["boundary"])
			for {
				p, e := r.NextRawPart()
				if e != nil {
					return
				}
				walk(p.Header, p, depth+1)
			}
		}
		switch strings.ToLower(strings.TrimSpace(head.Get("Content-Transfer-Encoding"))) {
		case "base64":
			body = base64.NewDecoder(base64.StdEncoding, body)
		case "quoted-printable":
			body = quotedprintable.NewReader(body)
		}
		contents, _ := io.ReadAll(body)
		how, more, _ := mime.ParseMediaType(head.Get("Content-Disposition"))
		name, e := headerWords.DecodeHeader(cmp.Or(more["filename"], set["name"]))
		if e != nil {
			name = cmp.Or(more["filename"], set["name"])
		}
		switch {
		case how != "attachment" && name == "" && kind == "text/plain":
			text += readable(contents, set["charset"]) + "\n"
		case how != "attachment" && name == "" && kind == "text/html":
			page += readable(contents, set["charset"])
		case len(contents) > 0:
			if name == "" {
				name = "file"
				if ends, _ := mime.ExtensionsByType(kind); len(ends) > 0 {
					name += ends[0]
				}
			}
			out.files = append(out.files, receivedFile{cleanText(name), contents})
		}
	}
	walk(textproto.MIMEHeader(m.Header), m.Body, 0)
	if out.text = cleanText(text); out.text == "" {
		out.text = plainOf(page)
	}
	out.text = answerOf(out.text)
	if page != "" {
		if d := readStyled(page).answer(); d.shaped() {
			out.styled = d
		}
	}
	return out, nil
}

// knownSender finds the person and the customer or supplier an address belongs
// to.
func (m *mailing) knownSender(address string) (person Row, party record) {
	same := func(x Row, key string) bool { return strings.EqualFold(argString(x, key), address) }
	find := func(route, name string) Row {
		r := m.full.resource(route)
		for _, x := range m.full.sameText(r, name, address) {
			if same(x, r.field(name).Key) {
				return x
			}
		}
		return nil
	}
	if p := m.People; p != nil {
		if person = find(p.Resource, p.Address); person != nil {
			r := m.full.resource(p.Resource)
			for _, route := range slices.Sorted(maps.Keys(p.Parties)) {
				if to := m.full.state.find(route, num(person[r.field(p.Parties[route]).Key])); to != nil {
					return person, record{m.full.resource(route), to}
				}
			}
		}
	}
	for _, route := range slices.Sorted(maps.Keys(m.Addresses)) {
		if x := find(route, m.Addresses[route]); x != nil {
			return person, record{m.full.resource(route), x}
		}
	}
	return person, record{}
}

// ownEmail finds an email of ours by the name it left with.
func (m *mailing) ownEmail(ref string) Row {
	n := ownMessage.FindStringSubmatch(ref)
	if n == nil {
		return nil
	}
	if y := m.full.state.find(m.r.Route, parseID(n[2])); y != nil && y[m.key] == nil {
		if at, e := time.Parse(time.RFC3339Nano, argString(y, m.at)); e == nil && strconv.FormatInt(at.UnixNano(), 10) == n[1] {
			return y
		}
	}
	return nil
}

// belongs finds the record an email is about. An answer names the email it
// answers. A number in the subject counts only from somebody who already took
// part, because anyone can write a number.
func (m *mailing) belongs(x *received, party record) (route string, id int, answered Row) {
	for _, ref := range x.refs {
		before := m.ownEmail(ref)
		if before == nil {
			if list := m.full.state.where(m.r.Route, m.key, ref); len(list) > 0 {
				before = list[0]
			}
		}
		// An answer to a report that was sent is like any other new email, since
		// nobody can open the schedule it came from.
		if before != nil && !m.full.isDigest(m, before) {
			if route, id = splitRecord(before[m.about]); m.full.state.find(route, id) != nil {
				return route, id, before
			}
		}
	}
	for _, n := range namedRecord.FindAllStringSubmatch(x.subject, -1) {
		for route := range m.Records {
			r := m.full.resource(route)
			to := m.full.state.find(route, parseID(n[2]))
			if !strings.EqualFold(r.prefix(), n[1]) || to == nil {
				continue
			}
			if f := r.fieldOrNil(m.Records[route].Party); f != nil && party.resource != nil && f.Ref == party.resource.Route && to[f.Key] == party.row["id"] {
				return route, num(to["id"]), nil
			}
			for _, y := range m.full.state.where(m.r.Route, m.about, joinRecord(route, num(to["id"]))) {
				list, _ := addresses(argString(y, m.to) + "," + argString(y, m.copy) + "," + argString(y, m.from))
				if slices.ContainsFunc(list, func(z *mail.Address) bool { return strings.EqualFold(z.Address, x.from.Address) }) {
					return route, num(to["id"]), nil
				}
			}
		}
	}
	return "", 0, nil
}

func cut(v string, limit int) string {
	if r := []rune(v); limit > 0 && len(r) > limit {
		return strings.TrimSpace(string(r[:limit-1])) + "…"
	}
	return v
}

// receive saves an email from outside. The same email counts once.
func (a *Engine) receive(raw []byte) (Row, error) {
	x, e := takeApart(raw)
	if e != nil {
		return nil, e
	}
	m := a.mailing()
	c := m.Incoming
	if boxes := a.post().boxesOf(x); len(boxes) > 0 {
		route, _, answered := m.belongs(x, record{})
		if answered == nil || a.isTalk(route) {
			var out Row
			for _, box := range boxes {
				// Each mailbox has the email once, whatever happens to the others.
				if out, e = a.boxed(box, x, false, nil); e != nil {
					return nil, e
				}
			}
			if !x.reaches(a.opt.Mailer) {
				return out, nil
			}
		}
	}
	for _, y := range a.state.where(m.r.Route, m.key, x.key) {
		if route, _ := splitRecord(y[m.about]); !a.isTalk(route) {
			return Row{"about": y[m.about], "opened": false, "repeated": true}, nil
		}
	}
	if own, e := mail.ParseAddress(a.opt.Mailer.From); e == nil && strings.EqualFold(own.Address, x.from.Address) {
		return Row{"ignored": "sent from this application"}, nil
	}
	if said, done, e := a.takesAnswer(m, x); done {
		return said, e
	}
	person, party := m.knownSender(x.from.Address)
	route, id, answered := m.belongs(x, party)
	if a.isTalk(route) {
		// The mailbox has it. What reached the general address starts there.
		route, id, answered = "", 0, nil
	}
	if route == "" && x.automatic {
		return Row{"ignored": "sent by a program"}, nil
	}
	return a.take(m, x, wrote{person: person, party: party, route: route, id: id, answered: answered, values: c.Values, thank: c.Subject != ""})
}

// reaches tells whether an email also went to the address of the application.
func (x *received) reaches(set *Mailer) bool {
	list, _ := addresses(x.to + "," + x.copy)
	for _, y := range []string{set.From, set.ReplyTo} {
		own, e := mail.ParseAddress(y)
		if e == nil && slices.ContainsFunc(list, func(z *mail.Address) bool { return strings.EqualFold(z.Address, own.Address) }) {
			return true
		}
	}
	return false
}

// wrote says what is known about something that somebody outside wrote.
type wrote struct {
	person Row
	party  record
	// route and id are the record it is about. Without them it opens one with
	// these values.
	route    string
	id       int
	answered Row
	values   Row
	// ready values are used as they are, so nothing somebody wrote counts as a
	// word to replace.
	ready bool
	// then is saved together with an email in a mailbox.
	then func(p *post, s *State, y Row) error
	// author is the colleague who hears of it when nobody wrote before.
	author int
	thank  bool
	// login is who the history names, when that is known better than by email.
	login string
	// box is the mailbox it came to, and sent tells that it left from there.
	box  int
	sent bool
	// fetched is an email from a mailbox elsewhere or a call, whose time
	// counts however old it is.
	fetched bool
}

// take saves what somebody outside wrote, by email or on a page.
func (a *Engine) take(m *mailing, x *received, of wrote) (Row, error) {
	c, route, id, answered := m.Incoming, of.route, of.id, of.answered
	person, party, opened := of.person, of.party, route == ""
	var e error
	who := a.actor
	a.actor = Identity{Role: "admin", Login: of.login}
	defer func() { a.actor = who }()

	at := a.now()
	if e := m.r.field(m.Emails.At); e != nil && !x.at.IsZero() && x.at.Before(at) && (of.fetched || at.Sub(x.at) < 7*24*time.Hour) {
		// The clock of the sender can be wrong, so only a likely time counts.
		at = x.at.UTC()
	}
	text := a.answersKept(cmp.Or(x.text, "(no text)"))
	subject := cmp.Or(x.subject, "(no subject)")
	status := mailReceived
	if of.sent {
		status = mailSent
	} else if x.read {
		status = mailRead
	}
	p := a.post()
	k := a.filing()
	stored := []string{}
	add := func(s *State) error {
		in := Row{m.Emails.About: joinRecord(route, id), m.Emails.At: at.Format(time.RFC3339Nano), m.Emails.From: x.from.String(), m.Emails.Key: x.key, m.Emails.Status: status, m.Emails.Tries: 0.0,
			m.Emails.To: cut(cmp.Or(x.to, a.sender(), a.main().lobbyName(), "-"), cmp.Or(m.r.field(m.Emails.To).Limit, 2000)), m.Emails.Subject: cut(subject, cmp.Or(m.r.field(m.Emails.Subject).Limit, 250))}
		if x.copy != "" {
			in[m.Emails.Copy] = cut(x.copy, cmp.Or(m.r.field(m.Emails.Copy).Limit, 2000))
		}
		if of.box > 0 {
			// A conversation has readers of its own, who see what is new there.
			if y := s.find(p.talks.Route, id); p.taker != "" && y[p.taker] != nil && !of.sent {
				in[m.Emails.Author] = y[p.taker]
			}
		} else if author := cmp.Or(num(m.lastAuthor(route, id, answered)), of.author); author > 0 {
			in[m.Emails.Author] = float64(author)
		}
		// Their answer can quote the email with the address in it.
		if m.keepsStyled(in, x.styled); m.styled != "" && in[m.Emails.Styled] != nil {
			in[m.Emails.Styled] = a.answersKept(argString(in, m.Emails.Styled))
		}
		y, e := m.full.applyDocument(s, *m.r, 0, withBody(in, m, text), true, keptAction)
		if e != nil {
			return e
		}
		mailID, files := num(y["id"]), []string{}
		left := []string{}
		for _, f := range x.files {
			n, e := k.add(a, s, joinRecord(m.r.Route, mailID), f.name, f.raw)
			if e != nil {
				left = append(left, e.Error())
				continue
			}
			files = append(files, strconv.Itoa(n))
			stored = append(stored, argString(s.find(k.r.Route, n), k.store))
		}
		z := s.edit(m.r.Route, mailID)
		if len(files) > 0 {
			z[m.files] = strings.Join(files, ",")
		}
		if len(left) > 0 {
			// Whoever reads it should know that something is missing.
			note := cut("Not kept: "+strings.Join(left, ", "), 190)
			z[m.body] = cut(text, cmp.Or(m.r.field(m.Emails.Body).Limit, 10000)-200) + "\n\n" + note
			if m.styled != "" && z[m.styled] != nil {
				z[m.styled] = argString(z, m.styled) + "<p>" + html.EscapeString(note) + "</p>"
			}
		}
		if of.box > 0 {
			people, _ := addresses(x.to + "," + x.copy)
			if e := p.said(s, id, of.sent, append([]*mail.Address{x.from}, people...), x.text, at); e != nil {
				return e
			}
			if !of.sent && !x.read {
				p.fresh(s, id)
			}
			if of.then != nil {
				return of.then(p, s, s.find(m.r.Route, mailID))
			}
		}
		return nil
	}
	out := Row{"opened": opened}
	then := c.Then[route]
	if !opened && then != "" && !x.automatic {
		if y := a.state.find(route, id); a.unavailable(then, y, true) == "" {
			status = mailRead
			a.also = add
			_, e = a.act(then, Row{"id": float64(id), "version": y["version"]}, true, nil)
			a.also = nil
			if e != nil {
				a.dropBlobs(stored)
				return nil, e
			}
			out["about"] = joinRecord(route, id)
			return out, nil
		}
	}
	s := a.state.clone()
	if opened && of.box > 0 {
		if id, e = p.opens(&s, of.box, x.subject, at); e != nil {
			return nil, e
		}
		route = p.talks.Route
	} else if opened {
		r := a.resource(c.Opens)
		in := Row{}
		for name, v := range of.values {
			if text, ok := v.(string); ok && !of.ready && incomingWord.MatchString(text) {
				v = cut(strings.TrimSpace(strings.NewReplacer("{subject}", subject, "{text}", cmp.Or(x.text, "(no text)"), "{address}", x.from.Address, "{name}", x.from.Name).Replace(text)), r.field(name).Limit)
				if v == "" {
					continue
				}
			}
			in[name] = v
		}
		if c.Person != "" && person != nil {
			in[c.Person] = person["id"]
		}
		if c.Party != "" && party.resource != nil && r.field(c.Party).Ref == party.resource.Route {
			in[c.Party] = party.row["id"]
		}
		y, e := a.applyDocument(&s, *r, 0, in, true, "")
		if e != nil {
			return nil, e
		}
		route, id, status = r.Route, num(y["id"]), mailRead
	}
	if e = add(&s); e == nil && opened && of.thank {
		e = a.acknowledge(&s, m, x, route, id)
	}
	if e == nil && answered != nil && !x.automatic && !of.sent {
		e = a.heard(&s, num(answered["id"]))
	}
	if e == nil {
		e = a.commit(s)
	}
	if e != nil {
		a.dropBlobs(stored)
		return nil, e
	}
	out["about"] = joinRecord(route, id)
	return out, nil
}
func withBody(in Row, m *mailing, text string) Row {
	in[m.Emails.Body] = cut(text, cmp.Or(m.r.field(m.Emails.Body).Limit, 10000))
	return in
}

// lastAuthor is the colleague an answer goes to: who wrote the email it
// answers, or the last one about the record.
func (m *mailing) lastAuthor(route string, id int, answered Row) any {
	if answered != nil && answered[m.author] != nil {
		return answered[m.author]
	}
	var out any
	for _, y := range m.full.state.where(m.r.Route, m.about, joinRecord(route, id)) {
		if y[m.author] != nil {
			out = y[m.author]
		}
	}
	return out
}

// acknowledge tells the sender that the email arrived, with the number of the
// new record. It has no author, and says so to other programs.
func (a *Engine) acknowledge(s *State, m *mailing, x *received, route string, id int) error {
	said := a.amid(s).towards(route, id)
	at := a.now()
	_, e := m.full.applyDocument(s, *m.r, 0, Row{m.Emails.About: joinRecord(route, id), m.Emails.At: at.Format(time.RFC3339Nano), m.Emails.To: x.from.String(),
		m.Emails.Subject: cut(said.mailText(said.config.Mail.Incoming.Subject, route, id, ""), cmp.Or(m.r.field(m.Emails.Subject).Limit, 250)),
		m.Emails.Body:    said.mailText(said.config.Mail.Incoming.Body, route, id, ""), m.Emails.Status: mailQueued, m.Emails.Tries: 0.0, m.Emails.Next: at.Format(time.RFC3339Nano)}, true, keptAction)
	return e
}

// answers lists the emails from outside that nobody has read yet, for the
// person they answer.
func (a *Engine) answers() []Row {
	m := a.mailing()
	if m == nil || m.Incoming == nil || a.actor.User <= 0 {
		return nil
	}
	var out []Row
	for _, x := range m.full.state.where(m.r.Route, m.status, mailReceived) {
		route, id := splitRecord(x[m.about])
		if num(x[m.author]) != a.actor.User || !a.reads(route, id) {
			continue
		}
		path := a.mailPath(route, id)
		if path != "" {
			path += "#emails"
		}
		r := a.resource(route)
		out = append(out, Row{"key": joinRecord(m.r.Route, num(x["id"])), "resource": route, "id": id, "title": argString(x, m.subject), "number": numberOf(r, id), "detail": a.recordTitle(*r, a.state.find(route, id)), "value": "", "due": "", "href": path, "actions": []Row{}})
	}
	return out
}

// Sign writes the headers that prove who sends a body. The secret is the one
// both sides know.
func Sign(secret string, body []byte, now time.Time) (stamp, signature string) {
	stamp = strconv.FormatInt(now.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(stamp + "."))
	mac.Write(body)
	return stamp, hex.EncodeToString(mac.Sum(nil))
}

// receiveHTTP takes one email as the mail server has it. The call is signed
// like the calls this framework makes itself: X-BK-Time holds the seconds and
// X-BK-Signature the HMAC-SHA256 of the time, a dot and the body.
func (a *Engine) receiveHTTP(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != receivePath {
		return false
	}
	set, mail := a.opt.Mailer, a.announced.Load().Mail
	if set == nil || set.Incoming == "" || mail == nil || mail.Incoming == nil || a.opt.ReadAPI {
		http.NotFound(w, r)
		return true
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return true
	}
	at, e := strconv.ParseInt(r.Header.Get("X-BK-Time"), 10, 64)
	if age := time.Since(time.Unix(at, 0)); e != nil || age > 5*time.Minute || age < -5*time.Minute {
		http.Error(w, "The call is too old. Check the clock of the mail server.", 401)
		return true
	}
	raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, maxIncoming))
	if e != nil {
		http.Error(w, "The email is too large.", 413)
		return true
	}
	if _, want := Sign(set.Incoming, raw, time.Unix(at, 0)); !hmac.Equal([]byte(want), []byte(r.Header.Get("X-BK-Signature"))) {
		http.Error(w, "The signature is not valid.", 401)
		return true
	}
	done, e := a.commandDecision(r.Context())
	if e != nil {
		http.Error(w, "Try again later.", 503)
		return true
	}
	defer done()
	a.principal, a.origin = "worker", "mail"
	x, e := a.receive(raw)
	result(w, x, e)
	return true
}
