package binnenkern

import (
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// PortalAnswer is a page where somebody outside answers one record, such as a
// supplier who fills in the prices of a request. They need no sign-in: the
// address holds a secret that belongs to this record and to whoever is asked.
// It is worked out with the key of the server, so nothing has to be kept, and
// it leads nowhere once the record leaves the scope.
type PortalAnswer struct {
	Resource string
	// Party is the link to whoever is asked. The page is in their language.
	Party string
	// Title and Text stand above the page, and Brand instead of the title of the
	// portal. Subject is the number that both sides know the record by, as a
	// link to another record, or else the number of the record itself.
	Title, Button string
	Text          string `json:"Text,omitempty"`
	Brand         string `json:"Brand,omitempty"`
	Subject       string `json:"Subject,omitempty"`
	// Scope is the view in which somebody can answer, and Answered the part of
	// it that has an answer already, which they can still change.
	Scope, Answered string
	// Fields are facts for them to read, also of a record that this one links
	// to, such as sqo_rfq_fk.rfq_until. Names gives a field another label.
	Fields []string          `json:"Fields,omitempty"`
	Names  map[string]string `json:"Names,omitempty"`
	// Inputs are fields of the record, and Lines asks something for each line.
	Inputs []PortalInput      `json:"Inputs,omitempty"`
	Lines  *PortalAnswerLines `json:"Lines,omitempty"`
	Totals []string           `json:"Totals,omitempty"`
	Files  *PortalFiles       `json:"Files,omitempty"`
	// Action follows the first answer. Decline is for who has none.
	Action  string
	Done    string        `json:"Done,omitempty"`
	Decline *PortalAction `json:"Decline,omitempty"`
}
type PortalAnswerLines struct {
	Resource string
	Columns  []string
	Inputs   []PortalInput
}

// answerWord is the word for the address of the page in emails.
const answerWord = "answer page"

// answerTries is how often one record takes an answer in an hour.
const answerTries = 30

// answerFiles is how many times over a record takes the most files of one
// answer, so that somebody can send a better version.
const answerFiles = 3

func (p *Portal) answer(route string) (string, *PortalAnswer) {
	if p != nil {
		for _, name := range sortedKeys(p.Answers) {
			if c := p.Answers[name]; c.Resource == route {
				return name, &c
			}
		}
	}
	return "", nil
}

// asks tells whether records of this kind answer a page.
func (p *Portal) asks(a *Engine, route string) bool {
	if p != nil {
		for _, c := range p.Answers {
			if a.main().resource(c.Resource).field(c.Party).Ref == route {
				return true
			}
		}
	}
	return false
}

func (a *Engine) checkPortalAnswer(c *PortalAnswer) error {
	r := a.resource(c.Resource)
	if r == nil || a.isLine(c.Resource) || slices.Contains(a.internal(), c.Resource) || slices.Contains(a.guarded(), c.Resource) || c.Resource == a.config.IdentityResource {
		return fmt.Errorf("people outside cannot answer this")
	}
	if c.Title == "" || c.Button == "" || len(c.Inputs) == 0 && c.Lines == nil {
		return fmt.Errorf("it needs a title, a button and something to fill in")
	}
	if f := r.fieldOrNil(c.Party); f == nil || f.Ref == "" || f.Private {
		return fmt.Errorf("%q is no link to who is asked", c.Party)
	}
	if f := r.fieldOrNil(c.Subject); c.Subject != "" && (f == nil || f.Ref == "" || f.Private) {
		return fmt.Errorf("%q is no link to a subject", c.Subject)
	}
	for _, view := range []string{c.Scope, c.Answered} {
		if len(a.config.Views[c.Resource][view]) == 0 {
			return fmt.Errorf("it needs a view that says when somebody can answer, and %q is none", view)
		}
	}
	shows := func(r *Resource, path string) error {
		link, rest, deeper := strings.Cut(path, ".")
		f := r.fieldOrNil(link)
		if deeper && (f == nil || f.Ref == "" || f.Ref == a.config.IdentityResource) {
			return fmt.Errorf("people outside cannot see %s", path)
		}
		if deeper && !f.Private {
			if r = a.resource(f.Ref); r != nil {
				f = r.fieldOrNil(rest)
			}
		}
		if r == nil || f == nil || f.Any || f.Many != "" || f.Key == "id" || f.Key == "version" || f.protected() || f.historyExcluded() || f.Own != nil || f.Privacy != nil && slices.Contains([]string{"personal", "restricted"}, f.Privacy.Class) {
			return fmt.Errorf("people outside cannot see %s", path)
		}
		if f.Ref == "" {
			return nil
		}
		if to := a.headline(f.Ref); f.Ref == a.config.IdentityResource || slices.Contains(a.guarded(), f.Ref) || to != nil && to.protected() {
			return fmt.Errorf("people outside cannot see who %s names", path)
		}
		return nil
	}
	seen := map[string]bool{}
	asks := func(r *Resource, list []PortalInput) error {
		for i := range list {
			in := &list[i]
			f := r.fieldOrNil(in.Name)
			if in.Label == "" || seen[in.Name] || pickName.MatchString(in.Name) {
				return fmt.Errorf("invalid input %q", in.Name)
			}
			seen[in.Name] = true
			if f == nil || f.Ref != "" || f.Any || f.Many != "" || f.Key == "id" || f.Key == "version" || f.Derived || f.Managed || f.Formula != "" || f.protected() || f.historyExcluded() || f.Own != nil {
				return fmt.Errorf("people outside cannot fill in %s", in.Name)
			}
			kinds := map[string][]string{"number": {"number"}, "date": {"date"}, "string": {"", "text", "long"}}[f.Type]
			// A choice offers the values of its field, or the ones that are given.
			if len(f.Enum) > 0 {
				kinds = []string{"choice"}
				if len(in.Choices) == 0 {
					in.Choices = slices.Clone(f.Enum)
				}
				if in.Limit == 0 {
					in.Limit = 200
				}
			}
			if !slices.Contains(kinds, in.Kind) || slices.ContainsFunc(in.Choices, func(v string) bool { return !slices.Contains(f.Enum, v) }) || in.Optional && !f.Optional && f.Default == nil {
				return fmt.Errorf("the input %s does not fit its field", in.Name)
			}
			if f.Type == "string" && (in.Limit == 0 || in.Limit > f.Limit && f.Limit > 0) {
				return fmt.Errorf("the input %s needs a limit that fits", in.Name)
			}
		}
		return nil
	}
	if e := asks(r, c.Inputs); e != nil {
		return e
	}
	for _, name := range slices.Concat(c.Fields, c.Totals) {
		if e := shows(r, name); e != nil {
			return e
		}
	}
	shown := slices.Concat(c.Fields, c.Totals)
	if l := c.Lines; l != nil {
		of := a.resource(l.Resource)
		if of == nil || a.config.Lines[l.Resource].Parent != c.Resource || len(l.Columns) == 0 || len(l.Inputs) == 0 {
			return fmt.Errorf("%s are not its lines", l.Resource)
		}
		for _, name := range l.Columns {
			if e := shows(of, name); e != nil {
				return e
			}
		}
		if e := asks(of, l.Inputs); e != nil {
			return e
		}
		shown = append(shown, l.Columns...)
	}
	for name := range c.Names {
		if !slices.Contains(shown, name) {
			return fmt.Errorf("%s has a name but is not shown", name)
		}
	}
	if g := c.Files; g != nil {
		if e := a.checkPortalFiles(g); e != nil {
			return e
		}
	}
	at := &PortalRecord{Resource: c.Resource}
	if e := a.checkPortalAction(at, PortalAction{Action: c.Action, Label: c.Button}); e != nil {
		return e
	}
	if d := c.Decline; d != nil {
		if len(d.Values) > 0 {
			return fmt.Errorf("%s cannot be filled in for somebody without a sign-in", d.Action)
		}
		return a.checkPortalAction(at, *d)
	}
	return nil
}

// answerMark is the secret in the address of one record.
func (a *Engine) answerMark(name string, c *PortalAnswer, x Row) (string, error) {
	return a.answerMarkFor(name, num(x["id"]), num(x[a.resource(c.Resource).field(c.Party).Key]))
}
func (a *Engine) answerMarkFor(name string, id, party int) (string, error) {
	key, e := a.serviceKey(true)
	if e != nil {
		return "", e
	}
	sum := hmac.New(sha256.New, []byte(strings.TrimSpace(key)))
	fmt.Fprintf(sum, "answer\x00%s\x00%s\x00%d\x00%d", a.opt.Company, name, id, party)
	return hex.EncodeToString(sum.Sum(nil))[:40], nil
}

// answerFits tells whether a secret opens a record. One from before its party
// became part of another keeps working, and so does one from while they were
// one after somebody took that back.
func (a *Engine) answerFits(name string, c *PortalAnswer, x Row, mark string) bool {
	f := a.resource(c.Resource).field(c.Party)
	party, s := num(x[f.Key]), a.writer().state
	may := append([]int{party}, s.absorbed(f.Ref, party)...)
	for key := range s.Apart {
		// Both that were one are noted as different.
		if route, one, two := pairOf(key); route == f.Ref && one == party {
			may = append(may, two)
		} else if route == f.Ref && two == party {
			may = append(may, one)
		}
	}
	for _, one := range may {
		if right, e := a.answerMarkFor(name, num(x["id"]), one); e == nil && hmac.Equal([]byte(right), []byte(mark)) {
			return true
		}
	}
	return false
}

// answerPath is the page to answer a record, or nothing while nobody can.
func (a *Engine) answerPath(route string, id int) string {
	root := a.main()
	name, c := root.config.Portal.answer(route)
	if c == nil || root.lobby == nil || root.opt.ReadAPI {
		return ""
	}
	x := a.writer().state.find(route, id)
	if x == nil || !a.writer().eligible(Action{Resource: route, Scope: c.Scope}, x) {
		return ""
	}
	mark, e := root.answerMark(name, c, x)
	if e != nil {
		log.Print("The link to a page for answers could not be made: ", e)
		return ""
	}
	return fmt.Sprintf("%s/answer/%s/%d-%s", root.portalBase(), name, id, mark)
}

// answerLink is the whole address, for an email. It is empty when the server
// does not know its own address.
func (a *Engine) answerLink(route string, id int) string {
	path := a.answerPath(route, id)
	if path == "" || a.main().opt.Address == "" {
		return ""
	}
	return strings.TrimSuffix(a.main().opt.Address, "/") + path
}

// answerKept stands for the address in an email that is kept. Everybody who sees
// the record can read the email, and whoever has the address can answer. The
// address of another record keeps its name and number.
const answerKept = "[[answer page]]"

var (
	answerAddress = regexp.MustCompile(`https?://[^\s"'<>]*/answer/([a-z0-9_-]+)/([0-9]+)-([0-9a-f]{40})`)
	answerStands  = regexp.MustCompile(`\[\[answer page(?: ([a-z0-9_-]+)/([0-9]+))?\]\]`)
)

// mayAnswer tells whether somebody can enter the answer as well.
func (a *Engine) mayAnswer(route string) bool {
	_, c := a.config.Portal.answer(route)
	return c != nil && a.permits(c.Action, true, a.policy == nil)
}

// answersKept takes the addresses out of a text that somebody sent.
func (a *Engine) answersKept(text string) string {
	if p := a.main().config.Portal; p == nil || len(p.Answers) == 0 {
		return text
	}
	return answerAddress.ReplaceAllString(text, answerKept)
}

// answersHidden takes the addresses out of an email about a record, so that
// answersSent can put them back. What somebody typed never becomes an address.
func (a *Engine) answersHidden(text, route string, id int) string {
	text = answerStands.ReplaceAllString(text, "")
	root := a.main()
	if p := root.config.Portal; p == nil || len(p.Answers) == 0 {
		return text
	}
	return answerAddress.ReplaceAllStringFunc(text, func(at string) string {
		m := answerAddress.FindStringSubmatch(at)
		c, ok := root.config.Portal.Answers[m[1]]
		if !ok {
			return at
		}
		n := parseID(m[2])
		if x := a.writer().state.find(c.Resource, n); x == nil || !root.answerFits(m[1], &c, x, m[3]) {
			return at
		}
		if c.Resource == route && n == id {
			return answerKept
		}
		return fmt.Sprintf("[[answer page %s/%d]]", m[1], n)
	})
}

// answerSecret is the secret of a record, also when it is closed by now.
func (a *Engine) answerSecret(name string, id int) string {
	root := a.main()
	c, ok := root.config.Portal.Answers[name]
	if !ok {
		return ""
	}
	x := a.writer().state.find(c.Resource, id)
	if x == nil {
		return ""
	}
	mark, _ := root.answerMark(name, &c, x)
	return mark
}

// answersShown is the text of an email for who reads it here.
func (a *Engine) answersShown(text string) string {
	return answerStands.ReplaceAllLiteralString(text, "["+a.say("private link")+"]")
}

// answersSent puts the addresses back into an email that goes out.
func (a *Engine) answersSent(text, route string, id int) string {
	if !strings.Contains(text, answerKept[:len(answerKept)-2]) {
		return text
	}
	root := a.main()
	return answerStands.ReplaceAllStringFunc(text, func(at string) string {
		m := answerStands.FindStringSubmatch(at)
		name, n := m[1], parseID(m[2])
		if name == "" {
			name, _ = root.config.Portal.answer(route)
			n = id
		}
		mark := ""
		if root.config.Portal != nil {
			mark = a.answerSecret(name, n)
		}
		if mark == "" || !a.mayAnswer(root.config.Portal.Answers[name].Resource) {
			return "[" + a.say("private link") + "]"
		}
		return fmt.Sprintf("%s%s/answer/%s/%d-%s", strings.TrimSuffix(root.opt.Address, "/"), root.portalBase(), name, n, mark)
	})
}

// answerPage gives the address to who can enter the answer as well. Whoever has
// it can answer, so nobody else sees it.
func (v *view) answerPage(route string, id any) string {
	n := idIn(id)
	if v.a.state.find(route, n) == nil || !v.a.mayAnswer(route) {
		return ""
	}
	return cmp.Or(v.a.answerLink(route, n), v.a.answerPath(route, n))
}

// answerer is the name of whoever answers, for the history.
func answerer(c *PortalAnswer, r *Resource, x Row) string {
	f := r.field(c.Party)
	return fmt.Sprintf("%s/%s-%d", portalWord, f.Ref, num(x[f.Key]))
}

// answerAt finds the record of an address. The caller holds the lock.
func (a *Engine) answerAt(name, token string) (*PortalAnswer, Row) {
	p := a.config.Portal
	if p == nil {
		return nil, nil
	}
	c, ok := p.Answers[name]
	id, mark, _ := strings.Cut(token, "-")
	n := parseID(id)
	if !ok || n == 0 || strconv.Itoa(n) != id || len(mark) != 40 {
		return nil, nil
	}
	x := a.state.find(c.Resource, n)
	if x == nil {
		return nil, nil
	}
	if !a.answerFits(name, &c, x, mark) {
		return nil, nil
	}
	return &c, x
}

func (a *Engine) inAnswer(c *PortalAnswer, view string, x Row) bool {
	return a.eligible(Action{Resource: c.Resource, Scope: view}, x)
}

type answerLine struct {
	Cells []portalCell
	Asked []portalAsk
}

// portalAnswerHTTP shows the page and takes what somebody fills in.
func (a *Engine) portalAnswerHTTP(w http.ResponseWriter, r *http.Request, path, base string, alone bool) {
	name, token, _ := strings.Cut(path, "/")
	w.Header().Set("Cache-Control", "no-store")
	gone := func() {
		a.portalStop(w, http.StatusNotFound, "This link does not work", "The address is not complete, or it is an old one. Look for a newer email from us.")
	}
	busy := func(e error) {
		log.Print("portal: ", e)
		a.portalStop(w, http.StatusServiceUnavailable, "This page does not answer now", "Try again in a moment.")
	}
	def, known := a.announced.Load().Portal.Answers[name]
	if !known {
		gone()
		return
	}
	var form url.Values
	var files []receivedFile
	var wrong error
	if r.Method == "POST" {
		// What is sent is read before anything waits for it.
		var ok bool
		if form, ok = openForm(w, r, &PortalForm{Files: def.Files}); !ok {
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		real := false
		if e := a.nowWith(func() { c, _ := a.answerAt(name, token); real = c != nil }); e != nil {
			busy(e)
			return
		}
		if !real {
			gone()
			return
		}
		if e := a.lobby.door.allow(r.Context(), "answer:"+a.opt.Company+":"+name+":"+token, "", time.Hour, answerTries, 0); e != nil {
			a.portalStop(w, wrongCode(w, e), "One moment", complain(e))
			return
		}
		files, wrong = openFiles(r, def.Files)
	}
	var release func()
	var e error
	if r.Method == "POST" {
		release, e = a.commandDecision(r.Context())
	} else {
		release, e = a.acquire(!alone)
	}
	if e != nil {
		busy(e)
		return
	}
	defer release()
	c, x := a.answerAt(name, token)
	if c == nil {
		gone()
		return
	}
	id := num(x["id"])
	who := Identity{Login: answerer(c, a.resource(c.Resource), x), Role: "admin"}
	seen := r.Clone(r.Context())
	seen.URL.Path = "/" + portalWord
	if e := a.access(seen, Identity{Login: who.Login}); e != nil {
		busy(e)
		return
	}
	accept := asks(r)
	if !strings.HasPrefix(accept, "=") {
		who.Preferences.Locale = a.partyLocale(c.Resource, id)
	}
	who.Preferences = a.preferencesOutside(who, accept)
	b := a.as(who)
	speakTo(w, b.words().customers())
	w.Header().Set("Content-Language", b.execution().Language)
	w.Header().Add("Vary", "Accept-Language")
	action := base + "/answer/" + name + "/" + token
	show := func(code int, data Row) {
		if data == nil {
			gone()
			return
		}
		data["Style"], data["Base"], data["Action"] = b.config.Portal.Style, base, action
		data["Lang"], data["Dir"] = textsOf(w).code(), textsOf(w).side()
		showPortal(w, code, "answers", data)
	}
	// The texts of the page are those of the portal in this language.
	one := b.config.Portal.Answers[name]
	said := &one
	if r.Method != "POST" {
		show(http.StatusOK, b.answerForm(said, b.state.find(c.Resource, id), nil, nil, r.URL.Query().Get("done")))
		return
	}
	declines := said.Decline != nil && form.Get("do") == said.Decline.Action
	if e = wrong; e == nil || declines {
		a.principal, a.origin = who.Login, "POST "+portalWord
		actor := a.actor
		a.actor = Identity{Role: "admin", Login: who.Login}
		if declines {
			e = a.takeNo(said, x, form)
		} else {
			e = a.takeAnswer(b, said, x, form, files)
		}
		a.actor = actor
	}
	if e == nil {
		http.Redirect(w, r, action+"?done=1", http.StatusSeeOther)
		return
	}
	code := http.StatusUnprocessableEntity
	if errors.Is(e, conflict) {
		code = http.StatusConflict
	}
	data := b.answerForm(said, x, form, errors.New(toldOutside(e)), "")
	if len(files) > 0 {
		data["Again"] = true
	}
	show(code, data)
}

func (b *Engine) answerCell(names map[string]string, r *Resource, path string, x Row) portalCell {
	name, rest, deeper := strings.Cut(path, ".")
	f := r.field(name)
	if deeper {
		r = b.resource(f.Ref)
		x, f = b.state.find(f.Ref, num(x[f.Key])), r.field(rest)
	}
	out := portalCell{Label: cmpOr(names[path], f.Label), Number: f.Type == "number" && f.Ref == ""}
	if x != nil && x[f.Key] != nil {
		out.Text = (&view{a: b}).cell(*f, r.project(x, true))
	}
	return out
}

func (b *Engine) answerAsks(r *Resource, list []PortalInput, x Row, suffix string, sent url.Values) []portalAsk {
	var out []portalAsk
	for _, in := range list {
		f := r.field(in.Name)
		in.Name += suffix
		ask := portalAsk{in, "", in.most(), ""}
		if f.CurrencyField != "" || f.Unit != "" {
			ask.Unit = b.in(*r, *f, x).Unit
		}
		if sent != nil {
			ask.Value = sent.Get(in.Name)
		} else if v := x[f.Key]; v != nil && (f.Type != "number" || f.Optional || v != f.Default) {
			ask.Value = plain(v)
		}
		out = append(out, ask)
	}
	return out
}

// answerLines are the lines of a record in their order.
func (a *Engine) answerLines(l *PortalAnswerLines, id int) []Row {
	rule, of := a.config.Lines[l.Resource], a.resource(l.Resource)
	rows := slices.Clone(a.state.where(l.Resource, of.field(rule.Link).Key, float64(id)))
	if rule.Position != "" {
		place := of.field(rule.Position).Key
		slices.SortStableFunc(rows, func(x, y Row) int { return num(x[place]) - num(y[place]) })
	}
	return rows
}

// answerForm is what the page shows: the form, or what was answered when it is
// too late to change it.
func (b *Engine) answerForm(c *PortalAnswer, x Row, sent url.Values, wrong error, done string) Row {
	r, id := b.resource(c.Resource), num(x["id"])
	number := numberOf(r, id)
	if c.Subject != "" {
		f := r.field(c.Subject)
		number = numberOf(b.resource(f.Ref), num(x[f.Key]))
	}
	open, answered := b.inAnswer(c, c.Scope, x), b.inAnswer(c, c.Answered, x)
	out := Row{"App": cmp.Or(c.Brand, b.companyName(), b.config.Portal.Title), "Title": c.Title, "Answer": c, "Number": number, "For": b.answerCell(nil, r, c.Party, x).Text, "Open": open, "Answered": answered, "Version": num(x["version"])}
	if f := b.headline(c.Resource); f != nil {
		out["Name"] = argString(x, f.Key)
	}
	if done != "" && !open {
		out["Said"] = "Thank you for telling us."
		if c.Decline != nil {
			out["Said"] = cmpOr(c.Decline.Done, "Thank you for telling us.")
		}
	} else if done != "" && answered {
		out["Said"] = cmpOr(c.Done, "Thank you. We have your answer.")
	}
	if wrong != nil && sent.Get("do") == "" {
		out["Wrong"] = wrong.Error()
	}
	var facts, texts, totals []portalCell
	for _, name := range c.Fields {
		y := b.answerCell(c.Names, r, name, x)
		if y.Text == "" {
			continue
		}
		if strings.Contains(y.Text, "\n") || len([]rune(y.Text)) > 80 {
			texts = append(texts, y)
			continue
		}
		facts = append(facts, y)
	}
	out["Cells"], out["Texts"] = facts, texts
	if !open {
		return out
	}
	if answered && sent == nil {
		for _, name := range c.Totals {
			if y := b.answerCell(c.Names, r, name, x); y.Text != "" {
				totals = append(totals, y)
			}
		}
	}
	out["Totals"] = totals
	mine := sent
	if sent.Get("do") != "" {
		mine = nil
	}
	if l := c.Lines; l != nil {
		of := b.resource(l.Resource)
		var heads, asked []portalCell
		var cells [][]portalCell
		var lines []answerLine
		for _, name := range l.Columns {
			heads = append(heads, b.answerCell(c.Names, of, name, Row{}))
		}
		for _, y := range b.answerLines(l, id) {
			var line []portalCell
			for _, name := range l.Columns {
				line = append(line, b.answerCell(c.Names, of, name, y))
			}
			cells = append(cells, line)
			lines = append(lines, answerLine{Asked: b.answerAsks(of, l.Inputs, y, "-"+strconv.Itoa(num(y["id"])), mine)})
		}
		heads, cells = filledCells(heads, cells)
		for i := range lines {
			lines[i].Cells = cells[i]
			if i == 0 {
				for _, ask := range lines[i].Asked {
					asked = append(asked, portalCell{Label: ask.Label, Text: ask.Unit})
				}
			}
		}
		out["Heads"], out["Asks"], out["Lines"] = heads, asked, lines
	}
	out["Asked"] = b.answerAsks(r, c.Inputs, x, "", mine)
	if c.Files != nil {
		out["Files"] = c.Files
	}
	if d := c.Decline; d != nil && b.unavailable(d.Action, x, true) == "" {
		no := portalWay{PortalAction: *d, Asked: portalAsks(d.Inputs, nil)}
		if sent.Get("do") == d.Action && wrong != nil {
			no.Asked, no.Wrong = portalAsks(d.Inputs, sent), wrong.Error()
		}
		out["No"] = no
	}
	return out
}

// answeredIn reads the inputs of a record or a line. It tells whether one of them
// has something in it.
func (a *Engine) answeredIn(r *Resource, x Row, list []PortalInput, suffix string, form url.Values) (out Row, some bool, e error) {
	out = Row{}
	for _, in := range list {
		f := r.field(in.Name)
		at := in
		at.Name += suffix
		said, e := saidIn([]PortalInput{at}, form)
		if e != nil {
			return nil, false, e
		}
		v, given := said[at.Name]
		if !given {
			out[in.Name] = nil
			if !f.Optional {
				out[in.Name] = f.Default
			}
			continue
		}
		some = true
		if n, ok := v.(float64); ok && (f.Minimum != nil && n < *f.Minimum || f.money() && !f.Signed && n < 0) {
			return nil, false, refuse("%q is too low.", in.Label)
		} else if in := a.in(*r, *f, x); ok && !in.minor(n) {
			return nil, false, refuse("%q can have %d decimals at most.", at.Label, in.places())
		} else if ok && !in.check(n) {
			return nil, false, refuse("%q cannot be that number.", at.Label)
		}
		out[in.Name] = v
	}
	return out, some, nil
}

// takeAnswer saves what somebody filled in, and the action follows the first
// time. The caller holds the lock for writing.
func (a *Engine) takeAnswer(b *Engine, c *PortalAnswer, x Row, form url.Values, files []receivedFile) error {
	r, id := a.resource(c.Resource), num(x["id"])
	if !a.inAnswer(c, c.Scope, x) {
		return refuse("This is no longer open.")
	}
	if form.Get("version") != strconv.Itoa(num(x["version"])) {
		return conflict
	}
	values, _, e := a.answeredIn(r, x, c.Inputs, "", form)
	if e != nil {
		return e
	}
	if l := c.Lines; l != nil {
		of, filled := a.resource(l.Resource), false
		var lines []Row
		for _, y := range a.answerLines(l, id) {
			line, some, e := a.answeredIn(of, y, l.Inputs, "-"+strconv.Itoa(num(y["id"])), form)
			if e != nil {
				return e
			}
			filled = filled || some
			line[of.prefix()+"_id"] = y["id"]
			lines = append(lines, line)
		}
		if !filled {
			return refuse("Fill in %q for one line or more.", l.Inputs[0].Label)
		}
		values[l.Resource] = lines
	}
	values[r.prefix()+"_version"] = x["version"]
	s := a.state.clone()
	if _, e = a.applyDocument(&s, *r, id, values, true, ""); e != nil {
		return e
	}
	// What follows has to be possible before anything is kept.
	first := !a.inAnswer(c, c.Answered, x)
	if first {
		before := a.state
		a.state = s
		why := a.unavailable(c.Action, s.find(c.Resource, id), true)
		a.state = before
		if why != "" {
			return refuse("%s", b.say(cmpOr(a.config.Actions[c.Action].Refusal, "This is no longer open.")))
		}
	}
	if g := c.Files; g != nil && len(files) > 0 && a.filesOutside(joinRecord(c.Resource, id))+len(files) > answerFiles*g.Most {
		return refuse("You have sent %d files, and there is no room for more. Send the rest by email.", a.filesOutside(joinRecord(c.Resource, id)))
	}
	stores, e := a.filesAlong(&s, joinRecord(c.Resource, id), files)
	if e != nil {
		return e
	}
	if e = a.commit(s); e != nil {
		a.dropBlobs(stores)
		return e
	}
	if !first {
		return nil
	}
	_, e = a.act(c.Action, Row{"id": x["id"], "version": a.state.find(c.Resource, id)["version"]}, true, nil)
	return e
}

// filesOutside counts the files of a record that nobody with a sign-in sent.
func (a *Engine) filesOutside(about string) (n int) {
	k := a.filing()
	for _, x := range k.full.state.where(k.r.Route, k.about, about) {
		if x[k.author] == nil {
			n++
		}
	}
	return n
}

func (a *Engine) takeNo(c *PortalAnswer, x Row, form url.Values) error {
	d := c.Decline
	if a.unavailable(d.Action, x, true) != "" {
		return refuse("This is no longer open.")
	}
	if form.Get("version") != strconv.Itoa(num(x["version"])) {
		return conflict
	}
	in, e := saidIn(d.Inputs, form)
	if e != nil {
		return e
	}
	in["id"], in["version"] = x["id"], x["version"]
	_, e = a.act(d.Action, in, true, nil)
	return e
}

// numberIn reads a number that a browser or a person wrote.
func numberIn(text string) (float64, bool) {
	n, e := strconv.ParseFloat(strings.ReplaceAll(text, ",", "."), 64)
	return n, e == nil && !math.IsNaN(n) && !math.IsInf(n, 0) && math.Abs(n) < 1e12
}
