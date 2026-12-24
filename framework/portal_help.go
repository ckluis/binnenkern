package binnenkern

import (
	"cmp"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// PortalHelp shows customers the published texts of a list, such as articles
// with answers. Drafts, comments and what a text says about people and records
// in here stay inside.
type PortalHelp struct {
	Resource, Label string
	Text            string `json:"Text,omitempty"`
	// Scope is the view of what is meant for customers.
	Scope string
	// Topic is a link that the list is grouped by, and Note a line of text on
	// each topic.
	Topic string `json:"Topic,omitempty"`
	Note  string `json:"Note,omitempty"`
}

func (a *Engine) checkPortalHelp(p *Portal, c *PortalHelp) error {
	r := a.resource(c.Resource)
	if r == nil || c.Label == "" || slices.Contains(portalPages, c.Resource) || p.record(c.Resource) != nil {
		return fmt.Errorf("it needs a list of its own, with a label")
	}
	if a.config.Writing == nil || a.config.Writing.On[c.Resource].Live == "" {
		return fmt.Errorf("%s has no published texts", c.Resource)
	}
	if t := a.headline(c.Resource); t == nil || t.Private || t.protected() {
		return fmt.Errorf("its name is protected")
	}
	if len(a.config.Views[c.Resource][c.Scope]) == 0 {
		return fmt.Errorf("it needs a view that says what customers see, and %q is none", c.Scope)
	}
	if c.Topic == "" {
		if c.Note != "" {
			return fmt.Errorf("a note needs a topic")
		}
		return nil
	}
	f := r.field(c.Topic)
	if f == nil || f.Private || f.Ref == "" || f.Ref == a.config.IdentityResource || f.Ref == p.People || slices.Contains(a.internal(), f.Ref) || slices.Contains(a.guarded(), f.Ref) || a.headline(f.Ref) == nil || a.headline(f.Ref).protected() {
		return fmt.Errorf("invalid topic %s", c.Topic)
	}
	if n := a.resource(f.Ref).field(c.Note); c.Note != "" && (n == nil || n.Type != "string" || n.Private || n.protected()) {
		return fmt.Errorf("invalid note %s", c.Note)
	}
	return nil
}

// told is a text that customers may read, as it was published.
type told struct {
	row    Row
	id     int
	title  string
	at     string
	leaves []leaf
}

// tells finds a text for customers. A draft, one for colleagues and one that
// does not exist are the same.
func (g *patron) tells(id int) *told {
	c, d := g.c.Help, g.a.scribe()
	if c == nil || d == nil || id <= 0 {
		return nil
	}
	x := g.a.state.find(c.Resource, id)
	if x == nil || !g.fits(c.Resource, c.Scope, x) {
		return nil
	}
	full := d.full.state.find(c.Resource, id)
	row, leaves := d.edition(&d.full.state, joinRecord(c.Resource, id), num(full[d.full.resource(c.Resource).field(d.On[c.Resource].Live).Key]))
	if row == nil {
		return nil
	}
	return &told{x, id, argString(x, g.a.headline(c.Resource).Key), argString(row, d.editions.field(d.Editions.At).Key), leaves}
}

func (g *patron) toldAll() []*told {
	var out []*told
	if g.c.Help != nil {
		for _, x := range g.a.state.all(g.c.Help.Resource) {
			if y := g.tells(num(x["id"])); y != nil {
				out = append(out, y)
			}
		}
	}
	slices.SortStableFunc(out, func(x, y *told) int {
		return cmp.Compare(strings.ToLower(x.title), strings.ToLower(y.title))
	})
	return out
}

func (x *told) words() string {
	var b strings.Builder
	for _, y := range x.leaves {
		if y.Kind != "file" {
			b.WriteString(plainText(y.Text) + "\n")
		}
	}
	return b.String()
}

type helpLine struct{ Href, Title, Text string }

func (g *patron) helpLine(x *told, near string) helpLine {
	text := x.words()
	return helpLine{fmt.Sprintf("%s/%s/%d", g.base, g.c.Help.Resource, x.id), x.title, around(text, strings.ToLower(near), 150)}
}

// helpFor finds the texts that answer a question: first those that have the
// words as they are, then those that have most of them.
func (g *patron) helpFor(question string, most int) []helpLine {
	all := g.toldAll()
	var out []helpLine
	seen := map[int]bool{}
	add := func(x *told) {
		if !seen[x.id] && len(out) < most {
			seen[x.id] = true
			out = append(out, g.helpLine(x, question))
		}
	}
	q := strings.ToLower(question)
	for _, part := range []func(*told) string{func(x *told) string { return x.title }, (*told).words} {
		for _, x := range all {
			if len([]rune(q)) > 1 && strings.Contains(strings.ToLower(part(x)), q) {
				add(x)
			}
		}
	}
	var texts []answering
	for _, x := range all {
		texts = append(texts, answering{x.title, x.words()})
	}
	for _, i := range answersTo(question, texts, most) {
		add(all[i])
	}
	return out
}

func (g *patron) helpPage(q url.Values) Row {
	c := g.c.Help
	type shelf struct {
		Label, Note string
		Items       []helpLine
	}
	search := cut(strings.TrimSpace(q.Get("q")), 200)
	out := Row{"Title": c.Label, "Text": c.Text, "At": c.Resource, "Search": search, "New": g.asks()}
	if search != "" {
		out["Found"] = g.helpFor(search, 20)
		return out
	}
	shelves, order := map[int]*shelf{}, []int{}
	f := g.a.resource(c.Resource).fieldOrNil(c.Topic)
	for _, x := range g.toldAll() {
		id, s := 0, &shelf{}
		if f != nil {
			id = num(x.row[f.Key])
		}
		if shelves[id] == nil {
			if to := g.a.resource(f.refOrNone()); to != nil {
				if y := g.a.state.find(to.Route, id); y != nil {
					s.Label = argString(y, g.a.headline(to.Route).Key)
					if n := to.fieldOrNil(c.Note); n != nil {
						s.Note = argString(y, n.Key)
					}
				}
			}
			shelves[id], order = s, append(order, id)
		}
		shelves[id].Items = append(shelves[id].Items, g.helpLine(x, ""))
	}
	list := []*shelf{}
	for _, id := range order {
		list = append(list, shelves[id])
	}
	// What has no topic comes last.
	slices.SortStableFunc(list, func(x, y *shelf) int {
		if (x.Label == "") != (y.Label == "") {
			return cmp.Compare(len(y.Label), len(x.Label))
		}
		return cmp.Compare(strings.ToLower(x.Label), strings.ToLower(y.Label))
	})
	if len(list) > 1 && list[len(list)-1].Label == "" {
		list[len(list)-1].Label = "More"
	}
	out["Shelves"] = list
	return out
}
func (f *Field) refOrNone() string {
	if f == nil {
		return ""
	}
	return f.Ref
}

// asks are the ways to write to us.
func (g *patron) asks() []Row {
	out := []Row{}
	for i := range g.c.Records {
		if c := &g.c.Records[i]; c.New != nil {
			out = append(out, Row{"Href": g.base + "/" + c.Resource + "/new", "Label": c.New.Title})
		}
	}
	return out
}

func (g *patron) helpText(x *told) Row {
	c := g.c.Help
	items := []Row{}
	for _, y := range x.leaves {
		row := Row{"key": y.Key, "kind": y.Kind, "depth": y.Depth, "checked": y.Checked, "html": template.HTML(""), "card": template.HTML("")}
		switch y.Kind {
		case "line":
			row["html"] = template.HTML("<hr>")
		case "code":
			row["html"] = template.HTML(template.HTMLEscapeString(y.Text))
		case "file":
			file := g.toldFile(x, parseID(y.Text))
			if file == nil {
				continue
			}
			shown := g.a.fileRow(g.a.filing(), file)
			shown["href"] = fmt.Sprintf("%s/%s/%d/file/%d", g.base, c.Resource, x.id, num(file["id"]))
			row["html"] = fileHTML(shown)
		default:
			row["html"] = markedHTML(y.Text, g.outsideHTML)
		}
		items = append(items, row)
	}
	topic := ""
	if f := g.a.resource(c.Resource).fieldOrNil(c.Topic); f != nil {
		if y := g.a.state.find(f.Ref, num(x.row[f.Key])); y != nil {
			topic = argString(y, g.a.headline(f.Ref).Key)
		}
	}
	return Row{"Title": x.title, "At": c.Resource, "Topic": topic, "Changed": g.a.moment(x.at), "HTML": textHTMLOf(Row{"items": items}), "Back": Row{"Href": g.base + "/" + c.Resource, "Label": c.Label}, "New": g.asks()}
}

// outsideHTML shows words of a text to a customer. The names of people and the
// numbers of records stay words, unless the number is of another text here.
func (g *patron) outsideHTML(text string) template.HTML {
	var b strings.Builder
	for _, p := range g.a.pieces(text, nil) {
		if p.kind == "web" {
			fmt.Fprintf(&b, `<a href="%s" target="_blank" rel="noopener noreferrer nofollow">%s</a>`, template.HTMLEscapeString(p.target), template.HTMLEscapeString(p.text))
			continue
		}
		b.WriteString(typedNumber.ReplaceAllStringFunc(template.HTMLEscapeString(p.text), func(word string) string {
			route, id := splitRecord(g.a.recordLink(word))
			if route != g.c.Help.Resource {
				return word
			}
			to := g.tells(id)
			if to == nil {
				return word
			}
			return fmt.Sprintf(`<a href="%s/%s/%d">%s</a>`, g.base, route, id, template.HTMLEscapeString(to.title))
		}))
	}
	return template.HTML(b.String())
}

var typedNumber = regexp.MustCompile(`\b[a-zA-Z]{3}-[1-9][0-9]{0,8}\b`)

// toldFile is a file that is part of a published text. One that was only added
// to the record, or taken out of the text since, has no address here.
func (g *patron) toldFile(x *told, id int) Row {
	k := g.a.filing()
	if k == nil || id <= 0 || !slices.ContainsFunc(x.leaves, func(y leaf) bool { return y.Kind == "file" && y.Text == strconv.Itoa(id) }) {
		return nil
	}
	y := k.full.state.find(k.r.Route, id)
	if y == nil || y[k.removed] == true || y[k.about] != joinRecord(g.c.Help.Resource, x.id) {
		return nil
	}
	return y
}

func (g *patron) helpHTTP(w http.ResponseWriter, r *http.Request, parts []string) {
	q := r.URL.Query()
	if len(parts) == 1 {
		if q.Has("like") {
			// The page with a question shows what may answer it already.
			showPortal(w, 200, "likely", Row{"Items": g.helpFor(cut(strings.TrimSpace(q.Get("like")), 500), 3)})
			return
		}
		g.show(w, 200, "help", g.helpPage(q))
		return
	}
	x := g.tells(parseID(parts[1]))
	if x == nil || parts[1] != strconv.Itoa(x.id) {
		g.a.main().portalMissing(w, r, g.c, g)
		return
	}
	switch {
	case len(parts) == 2:
		g.show(w, 200, "text", g.helpText(x))
	case len(parts) == 4 && parts[2] == "file" && g.toldFile(x, parseID(parts[3])) != nil:
		k := g.a.filing()
		y := g.toldFile(x, parseID(parts[3]))
		raw, e := g.a.readBlob(argString(y, k.store), argString(y, k.key))
		g.send(w, r, argString(y, k.title), argString(y, k.kind), raw, e)
	default:
		g.a.main().portalMissing(w, r, g.c, g)
	}
}
