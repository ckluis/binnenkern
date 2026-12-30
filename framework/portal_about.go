package binnenkern

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// PortalAbout lets everybody choose what a public form is about, such as one
// of the open jobs. The form then has a page that lists them, and one for each.
type PortalAbout struct {
	Resource string
	// Scope is the view with the records that everybody may see, and Link the
	// field of the new record that names the one somebody chose.
	Scope, Link string
	// Columns are short facts for the list and the page, and Text is a long one
	// that only the page shows.
	Columns []string          `json:"Columns,omitempty"`
	Text    string            `json:"Text,omitempty"`
	Names   map[string]string `json:"Names,omitempty"`
	// Label is the title of the list, Intro stands below it, and None is what it
	// says when there is nothing to choose.
	Label string
	Intro string `json:"Intro,omitempty"`
	None  string
}

// PortalFiles lets people send files along with a public form, such as a CV.
// They end up on the new record.
type PortalFiles struct {
	Label    string
	Hint     string `json:"Hint,omitempty"`
	Optional bool   `json:"Optional,omitempty"`
	// Kinds are the endings it takes, and Size is the most megabytes of one.
	Kinds []string
	Most  int
	Size  int
}

// fileStarts are the first bytes of the kinds a public form can take. The name
// of a file alone says nothing.
var fileStarts = map[string][]string{
	"pdf": {"%PDF-"}, "docx": {"PK\x03\x04"}, "odt": {"PK\x03\x04"}, "png": {"\x89PNG"}, "jpg": {"\xff\xd8\xff"}, "jpeg": {"\xff\xd8\xff"},
}

func (a *Engine) checkPortalAbout(f *PortalForm, inside bool) error {
	r := a.resource(f.Opens)
	if (f.About != nil || f.Files != nil) && inside {
		return fmt.Errorf("only a public form can name its own subject or files")
	}
	if g := f.Files; g != nil {
		if e := a.checkPortalFiles(g); e != nil || f.Talk {
			return cmp.Or(e, fmt.Errorf("a form that opens a conversation takes no files"))
		}
	}
	c := f.About
	if c == nil {
		return nil
	}
	of := a.resource(c.Resource)
	if of == nil || a.isLine(c.Resource) || slices.Contains(a.internal(), c.Resource) || slices.Contains(a.guarded(), c.Resource) || len(a.config.Views[c.Resource][c.Scope]) == 0 || c.Label == "" || c.None == "" || a.headline(c.Resource) == nil || a.headline(c.Resource).protected() {
		return fmt.Errorf("a form about %q needs a view, a label and a text for an empty list", c.Resource)
	}
	if l := r.fieldOrNil(c.Link); l == nil || l.Ref != c.Resource || l.Derived || l.protected() || f.Values[c.Link] != nil {
		return fmt.Errorf("%s does not link %s to %s", c.Link, f.Opens, c.Resource)
	}
	shown := slices.Clone(c.Columns)
	if c.Text != "" {
		shown = append(shown, c.Text)
	}
	for _, k := range shown {
		if x := of.fieldOrNil(k); x == nil || x.protected() || x.historyExcluded() || x.Own != nil {
			return fmt.Errorf("everybody cannot see %s", k)
		}
	}
	for k := range c.Names {
		if !slices.Contains(shown, k) {
			return fmt.Errorf("%s has a name and is not shown", k)
		}
	}
	return nil
}

func (a *Engine) checkPortalFiles(g *PortalFiles) error {
	if a.filing() == nil || g.Label == "" || len(g.Kinds) == 0 || g.Most < 1 || g.Most > mostUploads || g.Size < 1 || int64(g.Size)<<20 > a.filing().limit() {
		return fmt.Errorf("a form needs a label, the kinds, the number and the size of its files")
	}
	for _, k := range g.Kinds {
		if fileStarts[k] == nil {
			return fmt.Errorf("a form cannot take files of the kind %q", k)
		}
	}
	return nil
}

// openTo finds a record that everybody may see. The caller holds the lock.
func (a *Engine) openTo(c *PortalAbout, id int) Row {
	if x := a.state.find(c.Resource, id); a.eligible(Action{Resource: c.Resource, Scope: c.Scope}, x) {
		return x
	}
	return nil
}

type portalSubject struct {
	Title, Href, Text string
	Cells             []portalCell
}

func (a *Engine) openSubject(c *PortalAbout, x Row, href string) portalSubject {
	r := a.resource(c.Resource)
	shown := r.project(x, true)
	out := portalSubject{Title: argString(x, a.headline(c.Resource).Key), Href: href}
	v := &view{a: a}
	for _, k := range c.Columns {
		f := r.field(k)
		if text := v.cell(*f, shown); text != "" {
			out.Cells = append(out.Cells, portalCell{Label: cmpOr(c.Names[k], f.Label), Text: text, Number: f.Type == "number" && f.Ref == ""})
		}
	}
	if c.Text != "" {
		out.Text = argString(x, r.field(c.Text).Key)
	}
	return out
}

// portalSubjects reads what a public form can be about: all of them, or one.
func (a *Engine) portalSubjects(f *PortalForm, base string, id int, accept string) ([]portalSubject, error) {
	release, e := a.acquire(true)
	if e != nil {
		return nil, e
	}
	defer release()
	who := Identity{Login: portalForm, Role: "admin"}
	who.Preferences = a.preferencesOutside(who, accept)
	b := a.as(who)
	if id > 0 {
		x := b.openTo(f.About, id)
		if x == nil {
			return nil, nil
		}
		return []portalSubject{b.openSubject(f.About, x, fmt.Sprintf("%s/%d", base, id))}, nil
	}
	var out []portalSubject
	for _, x := range b.sorted(f.About.Resource, f.About.Scope) {
		out = append(out, b.openSubject(f.About, x, fmt.Sprintf("%s/%d", base, num(x["id"]))))
	}
	return out, nil
}

// sorted lists a view the way its page does at first.
func (a *Engine) sorted(route, scope string) []Row {
	r := a.resource(route)
	rows := slices.DeleteFunc(slices.Clone(a.narrowed(&a.state, route, scope)), func(x Row) bool { return !a.eligible(Action{Resource: route, Scope: scope}, x) })
	sort := cmpOr(a.config.DefaultSort[route][scope], a.config.DefaultSort[route][""])
	name, down := strings.CutPrefix(sort, "-")
	if f := r.fieldOrNil(name); f != nil {
		key := f.Key
		if down {
			key = "-" + key
		}
		rows = orderBy(rows, key)
	}
	return rows
}

// formAddress takes the address of a form apart: its name, the record it is
// about and whether it says thanks.
func formAddress(path string, forms map[string]PortalForm) (name string, f PortalForm, id int, thanks, ok bool) {
	name, rest, more := strings.Cut(path, "/")
	if f, ok = forms[name]; !ok {
		return
	}
	if !more {
		return
	}
	if f.About != nil {
		first, last, two := strings.Cut(rest, "/")
		if id = parseID(first); id == 0 || strconv.Itoa(id) != first {
			ok = false
			return
		}
		if rest = last; !two {
			return
		}
	}
	thanks = rest == "thanks"
	ok = thanks
	return
}

// openForm reads what was sent to a public form, with its files.
func openForm(w http.ResponseWriter, r *http.Request, f *PortalForm) (url.Values, bool) {
	if kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); f.Files == nil || kind != "multipart/form-data" {
		return formOf(w, r)
	}
	r.Body = http.MaxBytesReader(w, r.Body, int64(f.Files.Most*f.Files.Size)<<20+formRoom)
	if e := r.ParseMultipartForm(1 << 20); e != nil {
		var large *http.MaxBytesError
		if errors.As(e, &large) {
			http.Error(w, fmt.Sprintf("Send up to %d MB in one file. Go back and choose a smaller one.", f.Files.Size), http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "expected a form", http.StatusBadRequest)
		}
		return nil, false
	}
	return r.MultipartForm.Value, true
}

// openFiles checks the files of a public form before anything is kept.
func openFiles(r *http.Request, g *PortalFiles) (out []receivedFile, e error) {
	if g == nil {
		return nil, nil
	}
	if r.MultipartForm != nil {
		for _, part := range r.MultipartForm.File["files"] {
			if part.Size == 0 && part.Filename == "" {
				continue
			}
			name := fileName(part.Filename)
			if len(out) == g.Most {
				if g.Most == 1 {
					return nil, refuse("Send one file.")
				}
				return nil, refuse("Send up to %d files.", g.Most)
			}
			if part.Size > int64(g.Size)<<20 {
				return nil, refuse("%s is larger than %d MB.", name, g.Size)
			}
			in, e := part.Open()
			if e != nil {
				return nil, e
			}
			raw, e := io.ReadAll(in)
			in.Close()
			if e != nil {
				return nil, e
			}
			kind := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
			if !slices.Contains(g.Kinds, kind) || !slices.ContainsFunc(fileStarts[kind], func(start string) bool { return bytes.HasPrefix(raw, []byte(start)) }) {
				return nil, refuse("%s does not fit. This takes %s.", name, g.kinds())
			}
			out = append(out, receivedFile{name, raw})
		}
	}
	if len(out) == 0 && !g.Optional {
		return nil, refuse("Choose a file for %q.", g.Label)
	}
	return out, nil
}

func (g *PortalFiles) kinds() string {
	var out []string
	for _, k := range g.Kinds {
		if k != "jpeg" {
			out = append(out, strings.ToUpper(k))
		}
	}
	return strings.Join(out, ", ")
}

// Accept tells the browser which files to offer.
func (g *PortalFiles) Accept() string { return "." + strings.Join(g.Kinds, ",.") }

// Rule is the line below the input.
func (g *PortalFiles) Rule() string {
	return strings.TrimSpace(fmt.Sprintf("%s %s, up to %d MB.", g.Hint, g.kinds(), g.Size))
}

// filesAlong puts the files of a public form on the record it made. It returns
// their stores, so that a commit that fails leaves nothing behind.
func (a *Engine) filesAlong(s *State, about string, files []receivedFile) (stores []string, e error) {
	k := a.filing()
	for _, x := range files {
		id, e := k.add(a, s, about, x.name, x.raw)
		if e != nil {
			a.dropBlobs(stores)
			return nil, e
		}
		stores = append(stores, argString(s.find(k.r.Route, id), k.store))
	}
	return stores, nil
}

// portalChoice shows what a form can be about.
func (a *Engine) portalChoice(w http.ResponseWriter, f *PortalForm, base, name, accept string, page func(int, string, Row)) {
	all, e := a.portalSubjects(f, base+"/form/"+name, 0, accept)
	if e != nil {
		log.Print("portal: ", e)
		a.portalStop(w, http.StatusServiceUnavailable, "This page does not answer now", "Try again in a moment.")
		return
	}
	page(200, "choice", Row{"Title": f.About.Label, "About": f.About, "Subjects": all, "Found": true})
}

// formLink is the whole address of a form, or its path while the server does
// not know its own address.
func (v *view) formLink(name string) string {
	path := v.formPath(name)
	if at := v.a.main().opt.Address; at != "" && path != "" {
		return strings.TrimSuffix(at, "/") + path
	}
	return path
}

// formPath is the public address of a form, or of the form about one record
// while somebody can fill it in.
func (v *view) formPath(name string, id ...any) string {
	c := v.a.config.Portal
	if c == nil {
		return ""
	}
	f, ok := c.Forms[name]
	if !ok {
		if f, _, ok = v.a.writer().ownForm(name); !ok {
			return ""
		}
	}
	path := "/" + portalWord + "/form/" + name
	if company := v.a.main().opt.Company; company != "" {
		path = "/" + company + path
	}
	if len(id) == 0 {
		return path
	}
	n := idIn(id[0])
	if f.About == nil || v.a.writer().openTo(f.About, n) == nil {
		return ""
	}
	return fmt.Sprintf("%s/%d", path, n)
}
