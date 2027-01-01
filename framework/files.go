package binnenkern

import (
	"cmp"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Files lets people keep files with any record. What describes a file is an
// ordinary record, so it is stored, moved and backed up with the rest. The
// contents lie in a directory of their own, each sealed with its own key. The
// key is in the record: whoever has only the directory can read nothing, and a
// file is gone for good once its key is, also from older copies of the
// directory.
//
// The right to open a file is the right to read the record it belongs to.
type Files struct {
	Resource, About, Author, At, Title, Type, Size, Store, Key, Removed string
	// Message links a file to the message it was sent with. It still belongs to
	// the record or the room that the message is about.
	Message string `json:"Message,omitempty"`
	// MaxMegabytes limits one file. Without it, 25.
	MaxMegabytes int `json:"MaxMegabytes,omitempty"`
}

//go:embed files.js
var filesJS string

//go:embed letters.js
var lettersJS string

const (
	defaultFileMegabytes = 25
	mostFileMegabytes    = 100
	maxFileName          = 160
	// A form around the file needs some room of its own.
	formRoom = 64 * 1024
)

func (f *Files) resources() []string {
	if f == nil {
		return nil
	}
	return []string{f.Resource}
}
func (f *Files) limit() int64 {
	return int64(cmp.Or(f.MaxMegabytes, defaultFileMegabytes)) << 20
}

type wantedField struct {
	name, kind, ref string
	any, optional   bool
	// class is the privacy class a field needs, or empty for none at all.
	class string
}

// checkKept checks a resource that only the framework writes: its fields, and
// that no role can list it.
func (a *Engine) checkKept(what, route string, fields []wantedField) error {
	if e := a.checkFields(what, route, fields); e != nil {
		return e
	}
	for role, p := range a.config.Policies {
		if p.sees(route) {
			return fmt.Errorf("role %s sees %s through their records only", role, what)
		}
	}
	return nil
}

func (a *Engine) checkFiles() error {
	f := a.config.Files
	if f == nil {
		return nil
	}
	if a.config.IdentityResource == "" || a.resource("attachments") != nil || a.resource("attachment") != nil {
		return fmt.Errorf("files need people, and the names attachment and attachments for themselves")
	}
	if f.MaxMegabytes < 0 || f.MaxMegabytes > mostFileMegabytes {
		return fmt.Errorf("allow files of 1 to %d megabytes", mostFileMegabytes)
	}
	if f.Message != "" {
		d := a.config.Discussions
		if x := a.resource(f.Resource).fieldOrNil(f.Message); d == nil || x == nil || x.Ref != d.Messages.Resource || !x.Optional || x.protected() {
			return fmt.Errorf("invalid field %q for files", f.Message)
		}
	}
	author := a.resource(f.Resource).fieldOrNil(f.Author)
	return a.checkKept("files", f.Resource, []wantedField{
		{f.About, "string", "", true, false, ""}, {f.Author, "integer", a.config.IdentityResource, false, author != nil && author.Optional, ""}, {f.At, "string", "", false, false, ""},
		{f.Title, "string", "", false, false, "personal"}, {f.Type, "string", "", false, false, ""}, {f.Size, "integer", "", false, false, ""},
		{f.Store, "string", "", false, true, ""}, {f.Key, "string", "", false, true, "personal"}, {f.Removed, "boolean", "", false, false, ""},
	})
}

// main is the engine with the whole state and the settings of the server.
func (a *Engine) main() *Engine {
	if a.root != nil {
		return a.root
	}
	return a
}

// guarded lists the resources that only the framework writes.
func (a *Engine) guarded() []string {
	out := slices.Concat(a.config.Discussions.resources(), a.config.Files.resources(), a.config.Writing.resources(), a.config.Canvas.resources(), a.config.Assistant.resources(), a.config.Calendar.kept(), a.config.Calls.resources(), a.config.DailyRates.resources(), a.ownTexts().resources())
	if a.config.Mail != nil {
		out = append(out, a.config.Mail.Emails.Resource)
		if b := a.config.Mail.Boxes; b != nil {
			out = append(out, b.Others.Resource)
			if b.Copies != nil {
				out = append(out, b.Copies.Resource)
			}
		}
	}
	if a.config.Schedules != nil {
		out = append(out, a.config.Schedules.Log.Resource)
	}
	if c := a.config.SaveRules; c != nil {
		out = append(out, c.Resource)
	}
	if c := a.config.Automations; c != nil {
		out = append(out, c.Rules.Resource, c.Runs.Resource)
		if c.Services != nil && c.Calls != nil {
			out = append(out, c.Services.Resource, c.Calls.Resource)
		}
	}
	for _, t := range a.config.Traces {
		out = append(out, t.Entries.Resource, t.Places.Resource)
	}
	for _, route := range slices.Sorted(maps.Keys(a.config.Trends)) {
		out = append(out, route)
	}
	return append(out, a.relationLists()...)
}

// reads tells whether the caller can read a record that people work with.
func (a *Engine) reads(route string, id int) bool {
	return a.resource(route) != nil && !a.isLine(route) && !slices.Contains(a.internal(), route) && id > 0 && a.state.find(route, id) != nil
}

// The directory for contents. It is part of what a backup has to copy.
func (a *Engine) fileDir() string {
	o := a.main().opt
	if o.FileDirectory != "" {
		return o.FileDirectory
	}
	if o.File != "" {
		return ownDir(filepath.Join(filepath.Dir(o.File), "files"), o.Company)
	}
	return ownDir(filepath.Join(o.Dir, ".data", "files"), o.Company)
}

var storedName = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (a *Engine) blobPath(name string) (string, error) {
	if !storedName.MatchString(name) {
		return "", missing
	}
	return filepath.Join(a.fileDir(), name[:2], name), nil
}
func sealer(key string) (cipher.AEAD, error) {
	raw, e := base64.StdEncoding.DecodeString(key)
	if e != nil || len(raw) != 32 {
		return nil, fmt.Errorf("invalid file key")
	}
	block, e := aes.NewCipher(raw)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// saveBlob writes contents before the record that names them is committed. If
// the commit fails, what stays behind cannot be read and is cleared later.
func (a *Engine) saveBlob(raw []byte) (name, key string, e error) {
	id, secret := make([]byte, 16), make([]byte, 32)
	rand.Read(id)
	rand.Read(secret)
	name, key = hex.EncodeToString(id), base64.StdEncoding.EncodeToString(secret)
	path, e := a.blobPath(name)
	if e != nil {
		return "", "", e
	}
	box, e := sealer(key)
	if e != nil {
		return "", "", e
	}
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return "", "", fmt.Errorf("the directory for files cannot be written")
	}
	if e = writePrivate(path, box.Seal(nil, nil, raw, []byte(name))); e != nil {
		return "", "", fmt.Errorf("the file could not be stored")
	}
	return name, key, nil
}
func (a *Engine) readBlob(name, key string) ([]byte, error) {
	path, e := a.blobPath(name)
	if e != nil {
		return nil, e
	}
	sealed, e := os.ReadFile(path)
	if e != nil {
		return nil, fmt.Errorf("the contents of this file are missing")
	}
	box, e := sealer(key)
	if e != nil {
		return nil, e
	}
	raw, e := box.Open(nil, nil, sealed, []byte(name))
	if e != nil {
		return nil, fmt.Errorf("the contents of this file are damaged")
	}
	return raw, nil
}

// dropBlobs removes contents after the commit that gave them up.
func (a *Engine) dropBlobs(names []string) {
	for _, name := range names {
		if path, e := a.blobPath(name); e == nil {
			os.Remove(path)
		}
	}
}

// FileCheck compares the records with the directory. Contents without a record
// come from an upload that did not finish, or from a removal that could not
// delete them. Those older than a day are removed when clean is set. Never set
// it on a copy of a database that shares its directory with the original.
func (a *Engine) FileCheck(clean bool) (map[string]any, error) {
	f := a.config.Files
	if f == nil {
		return nil, fmt.Errorf("this application keeps no files")
	}
	k := a.filing()
	known, out := map[string]bool{}, Row{"files": 0, "missing": []int{}, "damaged": []int{}, "unused": 0, "removed": 0}
	for _, x := range a.state.all(f.Resource) {
		name := argString(x, k.store)
		if name == "" {
			continue
		}
		known[name] = true
		out["files"] = out["files"].(int) + 1
		if _, e := a.readBlob(name, argString(x, k.key)); e != nil {
			kind := "damaged"
			if path, _ := a.blobPath(name); path != "" {
				if _, gone := os.Stat(path); gone != nil {
					kind = "missing"
				}
			}
			out[kind] = append(out[kind].([]int), num(x["id"]))
		}
	}
	if d := a.recordingBook(); d != nil {
		for _, x := range a.state.all(d.r.Route) {
			known[argString(x, d.store)] = true
		}
	}
	paths, e := filepath.Glob(filepath.Join(a.fileDir(), "??", "*"))
	if e != nil {
		return nil, e
	}
	for _, path := range paths {
		name := filepath.Base(path)
		if known[name] || !storedName.MatchString(name) {
			continue
		}
		out["unused"] = out["unused"].(int) + 1
		if info, e := os.Stat(path); clean && e == nil && time.Since(info.ModTime()) > 24*time.Hour && os.Remove(path) == nil {
			out["removed"] = out["removed"].(int) + 1
		}
	}
	return out, nil
}

// filing gives the parts of the configuration their keys in stored records.
type filing struct {
	*Files
	full                                                      *Engine
	r                                                         *Resource
	about, author, at, title, kind, size, store, key, removed string
	// with is the message that new files go with.
	with int
}

func (a *Engine) filing() *filing {
	f := a.config.Files
	if f == nil {
		return nil
	}
	full := a.writer()
	r := full.resource(f.Resource)
	k := func(name string) string { return r.field(name).Key }
	return &filing{Files: f, full: full, r: r, about: k(f.About), author: k(f.Author), at: k(f.At), title: k(f.Title), kind: k(f.Type), size: k(f.Size), store: k(f.Store), key: k(f.Key), removed: k(f.Removed)}
}

// fileName keeps the last part of a name and what a header and a file system
// can hold.
func fileName(v string) string {
	if !utf8.ValidString(v) {
		v = strings.ToValidUTF8(v, "")
	}
	v = v[strings.LastIndexAny(v, `/\`)+1:]
	v = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"|?*`, r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, v)
	v = strings.TrimLeft(strings.Join(strings.Fields(v), " "), ".")
	letters := []rune(v)
	if len(letters) > maxFileName {
		end := []rune(filepath.Ext(v))
		if len(end) > 12 {
			end = nil
		}
		letters = append(letters[:maxFileName-len(end)], end...)
	}
	if v = string(letters); v == "" {
		return "file"
	}
	return v
}

// The browser shows only these itself. Anything that could run a script, such
// as a page or a drawing with code, is a download.
var shownTypes = map[string]string{"image/png": "image", "image/jpeg": "image", "image/gif": "image", "image/webp": "image", "application/pdf": "pdf", "text/plain": "text"}

// fileType names what the contents are, never what the sender says they are.
func fileType(name string, raw []byte) string {
	found, _, _ := strings.Cut(http.DetectContentType(raw), ";")
	if shownTypes[found] != "" && (found != "text/plain" || slices.Contains([]string{".txt", ".csv", ".md", ".log"}, strings.ToLower(filepath.Ext(name)))) {
		return found
	}
	// The name only chooses the word people see.
	if kind, _, _ := strings.Cut(mime.TypeByExtension(strings.ToLower(filepath.Ext(name))), ";"); kind != "" && len(kind) <= 100 && shownTypes[kind] == "" {
		return kind
	}
	return "application/octet-stream"
}

// add stores contents and adds their record to a state.
func (k *filing) add(a *Engine, s *State, about, name string, raw []byte) (int, error) {
	if len(raw) == 0 {
		return 0, fmt.Errorf("%s is empty", fileName(name))
	}
	if int64(len(raw)) > k.limit() {
		return 0, fmt.Errorf("%s is larger than %d MB", fileName(name), k.limit()>>20)
	}
	name = fileName(name)
	store, key, e := a.saveBlob(raw)
	if e != nil {
		return 0, e
	}
	in := Row{k.About: about, k.At: a.now().Format(time.RFC3339Nano), k.Title: name, k.Type: fileType(name, raw), k.Size: float64(len(raw)), k.Store: store, k.Key: key, k.Removed: false}
	if a.actor.User > 0 {
		in[k.Author] = float64(a.actor.User)
	}
	if k.with > 0 {
		in[k.Message] = float64(k.with)
	}
	x, e := k.full.applyDocument(s, *k.r, 0, in, true, keptAction)
	if e != nil {
		a.dropBlobs([]string{store})
		return 0, e
	}
	return num(x["id"]), nil
}

// keptAction marks a write of the framework to one of its own resources.
const keptAction = "@discussion"

// take gives up the contents of a file. The record stays, so that a message
// or an email that names it still makes sense.
func (k *filing) take(s *State, id int, title string) {
	x := s.edit(k.r.Route, id)
	if x == nil || x[k.removed] == true && x[k.store] == nil {
		return
	}
	if name := argString(x, k.store); name != "" {
		s.dropped = append(s.dropped, name)
	}
	delete(x, k.store)
	delete(x, k.key)
	if title != "" {
		x[k.title] = title
	}
	x[k.removed], x["version"] = true, float64(num(x["version"])+1)
}

// ofRecord lists the files of a record that still have contents.
func (k *filing) ofRecord(s *State, about string) []Row {
	var out []Row
	for _, x := range s.where(k.r.Route, k.about, about) {
		if x[k.removed] != true {
			out = append(out, x)
		}
	}
	return out
}

// filesUp gives the files of a line to its document, before the line goes. Nobody
// could open them or take them away otherwise.
func (a *Engine) filesUp(s *State, route string, id int) {
	k, l := a.filing(), a.config.Lines[route]
	if k == nil || l.Parent == "" {
		return
	}
	to := joinRecord(l.Parent, num(s.find(route, id)[a.resource(route).field(l.Link).Key]))
	for _, x := range slices.Clone(k.ofRecord(s, joinRecord(route, id))) {
		x = s.edit(k.r.Route, num(x["id"]))
		x[k.about], x["version"] = to, float64(num(x["version"])+1)
	}
}

// readsFiles tells whether the caller may open the files of a record. What
// people send each other in a direct message is for them alone. The files of a
// line, such as a photo with one check, are for whoever reads its document.
func (a *Engine) readsFiles(route string, id int) bool {
	if a.isLine(route) {
		r := a.resource(route)
		if r == nil {
			return false
		}
		l, x := a.config.Lines[route], a.state.find(route, id)
		return x != nil && a.readsFiles(l.Parent, num(x[r.field(l.Link).Key]))
	}
	return a.readsMail(route, id) && (!a.isRoom(route) || a.talks(route, id))
}

// mostRoomFiles is how many files of a room a page lists.
const mostRoomFiles = 100

// opened finds a file the caller may read. A file that went out with an email
// belongs to the record the email is about.
func (a *Engine) opened(id int) Row {
	k := a.filing()
	if k == nil {
		return nil
	}
	x := k.full.state.find(k.r.Route, id)
	if x == nil || x[k.removed] == true {
		return nil
	}
	route, record := splitRecord(x[k.about])
	if m := a.mailing(); m != nil && route == m.r.Route {
		route, record = splitRecord(m.full.state.find(route, record)[m.about])
		if a.isTalk(route) && a.readsMail(route, record) {
			return x
		}
	}
	if !a.readsFiles(route, record) {
		return nil
	}
	return x
}

// fileRow is a file as a page or a program sees it.
func (a *Engine) fileRow(k *filing, x Row) Row {
	name, kind, author := argString(x, k.title), argString(x, k.kind), num(x[k.author])
	return Row{"id": x["id"], "name": name, "type": kind, "shown": shownTypes[kind], "end": strings.ToUpper(strings.TrimPrefix(filepath.Ext(name), ".")), "size": x[k.size], "weight": weight(a.words(), num(x[k.size])), "author": author, "by": a.named(author), "at": argString(x, k.at), "href": "/attachment/" + strconv.Itoa(num(x["id"])), "remove": a.policy == nil || author == a.actor.User && author > 0}
}

// weight is a size people can read.
func weight(p *phrases, n int) string {
	switch {
	case n < 1000:
		return p.with("{1} bytes", strconv.Itoa(n))
	case n < 1000*1000:
		return fmt.Sprintf("%d KB", (n+500)/1000)
	}
	return strings.Replace(fmt.Sprintf("%.1f MB", float64(n)/1e6), ".0 ", " ", 1)
}

// besideMessages lists the files that went with some messages.
func (a *Engine) besideMessages(t *talk, ids []int) map[int][]Row {
	k := a.filing()
	if k == nil || k.Message == "" {
		return nil
	}
	out := t.beside(k.r, k.Message, ids)
	for id, list := range out {
		for i, x := range list {
			list[i] = nil
			if x[k.removed] != true {
				list[i] = a.fileRow(k, x)
			}
		}
		out[id] = slices.DeleteFunc(list, func(x Row) bool { return x == nil })
	}
	return out
}

// attachments is what a page shows of the files of one record. It is empty
// when the caller cannot read the record.
func (a *Engine) attachments(route string, id int) Row {
	k := a.filing()
	if k == nil || !a.readsFiles(route, id) {
		return nil
	}
	about := joinRecord(route, id)
	items := []Row{}
	list := slices.DeleteFunc(slices.Clone(k.ofRecord(&k.full.state, about)), func(x Row) bool { return argString(x, k.title) == logoTitle })
	count := len(list)
	if a.isRoom(route) {
		list = list[max(0, count-mostRoomFiles):]
	}
	for _, x := range list {
		items = append(items, a.fileRow(k, x))
	}
	slices.Reverse(items)
	return Row{"about": about, "count": count, "items": items, "may": a.actor.User > 0, "limit": k.limit(), "most": weight(a.words(), int(k.limit()>>20*1000*1000))}
}

// sent reads the files of a form.
func (k *filing) sent(r *http.Request) (out []receivedFile, e error) {
	if r.MultipartForm == nil {
		return nil, nil
	}
	for _, part := range r.MultipartForm.File["file"] {
		if part.Size == 0 && part.Filename == "" {
			continue // nothing was chosen
		}
		in, e := part.Open()
		if e != nil {
			return nil, e
		}
		raw, e := io.ReadAll(io.LimitReader(in, k.limit()+1))
		in.Close()
		if e != nil {
			return nil, e
		}
		out = append(out, receivedFile{part.Filename, raw})
	}
	return out, nil
}

// keepFiles stores and removes files for the caller.
func (a *Engine) keepFiles(r *http.Request) (Row, error) {
	k := a.filing()
	if a.actor.User <= 0 {
		return nil, forbidden
	}
	if e := r.ParseMultipartForm(k.limit() + formRoom); e != nil && !errors.Is(e, http.ErrNotMultipart) {
		return nil, fmt.Errorf("the upload is not complete")
	}
	s := k.full.state.clone()
	commit := func(out Row, e error) (Row, error) {
		if e == nil {
			e = a.main().commit(s)
		}
		if e != nil {
			return nil, e
		}
		return out, nil
	}
	if r.PostForm.Get("do") == "remove" {
		id := parseID(r.PostForm.Get("id"))
		x := a.opened(id)
		if x == nil {
			return nil, missing
		}
		if route, _ := splitRecord(x[k.about]); a.policy != nil && num(x[k.author]) != a.actor.User || slices.Contains(a.guarded(), route) {
			return nil, forbidden
		}
		about := x[k.about]
		k.take(&s, id, "")
		return commit(Row{"id": id, "about": about}, nil)
	}
	about := argString(Row{"about": a.recordLink(r.PostForm.Get("about"))}, "about")
	route, record := splitRecord(about)
	if !a.readsFiles(route, record) {
		return nil, missing
	}
	if a.isRoom(route) {
		return nil, fmt.Errorf("send a file here with a message")
	}
	if r.MultipartForm == nil || len(r.MultipartForm.File["file"]) == 0 {
		return nil, fmt.Errorf("choose a file")
	}
	sent, e := k.sent(r)
	if e != nil {
		return nil, e
	}
	added := []Row{}
	for _, x := range sent {
		id, e := k.add(a, &s, about, x.name, x.raw)
		if e != nil {
			return nil, e
		}
		added = append(added, a.fileRow(k, s.find(k.r.Route, id)))
	}
	return commit(Row{"about": about, "added": added}, nil)
}

// disposition names a file in a header, also with letters outside ASCII.
func disposition(way, name string) string {
	ascii := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' || r == '%' {
			return '_'
		}
		return r
	}, name)
	return way + `; filename="` + ascii + `"; filename*=UTF-8''` + strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
}

func (a *Engine) sendFile(w http.ResponseWriter, r *http.Request, name, kind string, raw []byte) {
	h := w.Header()
	way := "attachment"
	if shownTypes[kind] == "" {
		kind = "application/octet-stream"
	} else if r.URL.Query().Has("view") {
		way = "inline"
	}
	if kind == "text/plain" {
		kind += "; charset=utf-8"
	}
	h.Set("Content-Type", kind)
	h.Set("Content-Disposition", disposition(way, name))
	h.Set("Content-Length", strconv.Itoa(len(raw)))
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; form-action 'none'; base-uri 'none'")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "private, no-store")
	if r.Method != "HEAD" {
		w.Write(raw)
	}
}

func (a *Engine) filesHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if a.config.Files == nil || !editor && a.policy == nil {
		return false
	}
	if text, ok := strings.CutPrefix(r.URL.Path, "/attachment/"); ok && (r.Method == "GET" || r.Method == "HEAD") {
		x := a.opened(parseID(text))
		if x == nil {
			http.NotFound(w, r)
			return true
		}
		k := a.filing()
		raw, e := a.readBlob(argString(x, k.store), argString(x, k.key))
		if e != nil {
			http.Error(w, e.Error(), 410)
			return true
		}
		a.sendFile(w, r, argString(x, k.title), argString(x, k.kind), raw)
		return true
	}
	if r.URL.Path != "/api/attachments" {
		return false
	}
	switch r.Method {
	case "GET":
		out := a.attachments(splitRecord(a.recordLink(r.URL.Query().Get("about"))))
		if out == nil {
			result(w, nil, missing)
			return true
		}
		reply(w, out)
	case "POST":
		x, e := a.keepFiles(r)
		if e == nil && r.Header.Get("Accept") != "application/json" {
			http.Redirect(w, r, a.formReturn(r), 303)
			return true
		}
		result(w, x, e)
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(405)
	}
	return true
}
