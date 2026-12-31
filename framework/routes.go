package binnenkern

import (
	"bytes"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var segment = regexp.MustCompile("^[a-z][a-z0-9-]{0,39}$")

func reserved(s string) bool {
	switch s {
	case "api", "actions", "mcp", "query", "static", "help", "feedback", "activity", "observe", "work", "platform", "review", "privacy", "history", "studio", "approvals", "export", "print", "attachment", "views", "own-reports", "own-boards", "own-sends", "own-pages", "login", "join", "access", "my_access", "marketing", "site", portalWord, doorWord:
		return true
	}
	return false
}
func validatePrefix(o *Options) error {
	if o.AppPrefix == "" {
		o.AppPrefix = "app"
	}
	if !segment.MatchString(o.AppPrefix) || reserved(o.AppPrefix) {
		return fmt.Errorf("invalid or reserved application prefix %q", o.AppPrefix)
	}
	for _, f := range []string{"marketing/" + o.AppPrefix + ".html", "pages/" + o.AppPrefix, "pages/" + o.AppPrefix + ".html", "pages/login", "pages/login.html"} {
		if _, err := os.Stat(filepath.Join(o.Dir, f)); err == nil {
			return fmt.Errorf("reserved page path %s", f)
		}
	}
	return nil
}

// Public pages never execute the application's template functions or load a record.
func (a *Engine) publicPage(w http.ResponseWriter, r *http.Request, base string, login bool) bool {
	if r.Method != "GET" && r.Method != "HEAD" {
		return false
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if login {
		name = "login.html"
	} else {
		switch name {
		case "":
			name = "index.html"
		case "site.css":

		default:
			if !segment.MatchString(name) || reserved(name) || name == a.opt.AppPrefix || name == "app" {
				return false
			}
			name += ".html"
		}
	}
	dir, e := os.OpenRoot(filepath.Join(a.opt.Dir, "marketing"))
	if e != nil {
		return false
	}
	defer dir.Close()
	b, e := dir.ReadFile(name)
	if e != nil {
		return false
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	if name == "site.css" {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	} else {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Add("Vary", "Accept-Language")
		texts := textsOf(w)
		text := string(b)
		if texts != nil {
			text = translateSource(text, texts.say)
			text = strings.Replace(text, `<html lang="en"`, `<html lang="`+texts.lang+`" dir="`+texts.side()+`"`, 1)
		}
		enter, note := texts.say("Open demo"), texts.say("This local demo opens with editor access. Use fictional data only.")
		if !a.open() {
			enter, note = texts.say("Sign in"), texts.say("Continue to the browser sign-in prompt using your workspace credentials.")
			if a.door != nil {
				note = texts.say("Sign in with your own login and password.")
			}
			if a.opt.Federation != nil && a.opt.Password == "" {
				note = texts.say("Use your organization’s authenticated gateway to open this workspace.")
			}
		}
		var other strings.Builder
		if all := tongues(w); all != nil {
			template.Must(template.New("").Parse(tonguesHTML+`{{template "tongues" .}}`)).Execute(&other, Row{"Tongues": all})
		}
		b = []byte(strings.NewReplacer("{{app}}", base, "{{enter}}", enter, "{{access}}", note, "{{languages}}", other.String()).Replace(text))
	}
	if r.Method == "GET" {
		w.Write(b)
	}
	return true
}

// Application templates use logical paths. Mount only page links, keeping
// stable service and asset URLs available to other clients.
func mounted(base, path string) string {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return path
	}
	head := strings.FieldsFunc(path, func(r rune) bool { return strings.ContainsRune("/?#", r) })
	if len(head) > 0 {
		switch head[0] {
		case "api", "actions", "static", "mcp", "query", portalWord:
			return path
		}
		if "/"+head[0] == base || strings.Contains(head[0], ".") {
			return path
		}
	}
	return base + path
}

// mountLinks puts the address of the application in front of every link and form
// on a page: href or action after a space, with a quoted address from the root.
// It goes from one = to the next. A pattern over the whole page took an eighth
// of the time of a request.
func mountLinks(page []byte, mount func(string) string) []byte {
	out := make([]byte, 0, len(page)+len(page)/16)
	done := 0
	for at := 0; ; {
		i := bytes.IndexByte(page[at:], '=')
		if i < 0 {
			return append(out, page[done:]...)
		}
		i += at
		at = i + 1
		// The name can't begin in what an earlier link already took.
		name := bytes.TrimRight(page[done:i], pageSpace)
		start := len(name)
		for start > 0 && (name[start-1]|0x20) >= 'a' && (name[start-1]|0x20) <= 'z' {
			start--
		}
		if start == 0 || !strings.ContainsRune(pageSpace+"\v", rune(name[start-1])) || !bytes.EqualFold(name[start:], []byte("href")) && !bytes.EqualFold(name[start:], []byte("action")) {
			continue
		}
		value := bytes.TrimLeft(page[at:], pageSpace)
		if len(value) < 2 || value[0] != '"' && value[0] != '\'' || value[1] != '/' {
			continue
		}
		from := len(page) - len(value) + 1
		n := bytes.IndexAny(page[from:], `"'<>`)
		if n < 0 || page[from+n] == '<' || page[from+n] == '>' {
			continue
		}
		out = append(append(out, page[done:from]...), mount(string(page[from:from+n]))...)
		done, at = from+n, from+n+1
	}
}

const pageSpace = " \t\n\f\r"

type mountedWriter struct {
	http.ResponseWriter
	base string
	// own puts the addresses of services below the base as well, because each
	// company answers its own.
	own    bool
	others *group
	html   bytes.Buffer
	// theme is what somebody chose in this browser: light or dark.
	theme string
}

func (w *mountedWriter) mount(path string) string {
	if w.others.leads(path) {
		return path
	}
	if w.own {
		head, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
		switch head, _, _ = strings.Cut(head, "?"); head {
		case "api", "actions", "mcp", "query":
			return w.base + path
		}
	}
	return mounted(w.base, path)
}

// Unwrap lets a stream reach the connection.
func (w *mountedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *mountedWriter) WriteHeader(status int) {
	if loc := w.Header().Get("Location"); loc != "" {
		w.Header().Set("Location", w.mount(loc))
	}
	w.ResponseWriter.WriteHeader(status)
}
func (w *mountedWriter) Write(b []byte) (int, error) {
	if strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		return w.html.Write(b)
	}
	return w.ResponseWriter.Write(b)
}
func (w *mountedWriter) flush() {
	if w.html.Len() == 0 {
		return
	}
	out := mountLinks(w.html.Bytes(), w.mount)
	if w.theme != "" {
		out = bytes.Replace(out, []byte("<html"), []byte(`<html data-theme="`+w.theme+`"`), 1)
	}
	w.ResponseWriter.Write(out)
}

// themeOf reads the choice of light or dark. Without one a page follows the
// device.
func themeOf(r *http.Request) string {
	if c, e := r.Cookie("bk_theme"); e == nil && (c.Value == "light" || c.Value == "dark") {
		return c.Value
	}
	return ""
}
func (a *Engine) routePage(w http.ResponseWriter, r *http.Request) (*http.Request, bool, bool) {
	base := "/" + a.opt.AppPrefix
	p := r.URL.Path
	inside := p == base || strings.HasPrefix(p, base+"/")
	if !inside {
		if a.publicPage(w, r, base, false) {
			return r, false, true
		}
		if base != "/app" && (p == "/app" || strings.HasPrefix(p, "/app/")) {
			http.NotFound(w, r)
			return r, false, true
		}
		if r.Method == "GET" && p != "/" && r.Header.Get("Sec-Fetch-Mode") == "navigate" {
			head, _, _ := strings.Cut(strings.TrimPrefix(p, "/"), "/")
			if segment.MatchString(head) && !reserved(head) {
				http.Redirect(w, r, base+r.URL.RequestURI(), http.StatusTemporaryRedirect)
				return r, false, true
			}
		}
		return r, false, false
	}
	path := strings.TrimPrefix(p, base)
	if path == "" || path == "/index.html" {
		path = "/"
	}
	head, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	own := a.opt.Company != "" && (head == "api" || head == "actions" || head == "mcp" || head == "query") && path != "/"+head+"/"
	if own && !strings.Contains(path, "..") && !strings.Contains(path, "//") {
		r = r.Clone(r.Context())
		r.URL.Path, r.URL.RawPath = path, ""
		return r, false, false
	}
	if strings.Contains(path, "//") || strings.Contains(path, "..") || strings.Contains(path, "\\") || head == "api" || head == "actions" || head == "mcp" || head == "query" || head == "static" || head == a.opt.AppPrefix || strings.Contains(head, ".") {
		http.NotFound(w, r)
		return r, true, true
	}
	r = r.Clone(r.Context())
	r.URL.Path = path
	r.URL.RawPath = ""
	if path == "/login" && a.door == nil {
		if a.publicPage(w, r, base, true) {
			return r, true, true
		}
		r.URL.Path = "/"
	}
	return r, true, false
}
