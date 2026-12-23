package binnenkern

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
)

//go:embed develop.js
var developJS string

// savedFiles names the state of the files that a browser shows. An open page
// compares it with the state it was made from.
type savedFiles struct {
	Pages  string `json:"pages"`
	Styles string `json:"styles"`
	Others string `json:"others"`
}

// develops reports whether open pages follow the files. Files that are read
// once have nothing to follow.
func (a *Engine) develops() bool { return a.main().opt.Develop && !a.main().opt.FixedPages }

func (a *Engine) savedFiles() savedFiles {
	pages, styles, others := sha256.New(), sha256.New(), sha256.New()
	root := os.DirFS(a.opt.Dir)
	for _, dir := range []string{"pages", "components", "workspace", "public"} {
		// A folder is optional, and a file can disappear while an editor saves it.
		fs.WalkDir(root, dir, func(name string, d fs.DirEntry, e error) error {
			if e != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") {
				return nil
			}
			info, e := fs.Stat(root, name)
			if e != nil {
				return nil
			}
			to := pages
			if dir == "public" {
				to = others
				if path.Ext(name) == ".css" {
					to = styles
				}
			}
			fmt.Fprintf(to, "%s\x00%d\x00%d\x00", name, info.Size(), info.ModTime().UnixNano())
			return nil
		})
	}
	short := func(sum []byte) string { return fmt.Sprintf("%x", sum[:12]) }
	return savedFiles{short(pages.Sum(nil)), short(styles.Sum(nil)), short(others.Sum(nil))}
}

// developHTTP answers the script of the dev command and its question. It needs
// no sign-in, because it tells only whether files changed.
func (a *Engine) developHTTP(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/develop.js" || r.Method != "GET" || !a.develops() {
		return false
	}
	if r.URL.Query().Has("files") {
		reply(w, a.savedFiles())
		return true
	}
	w.Header().Set("Content-Type", "application/javascript")
	fmt.Fprint(w, developJS)
	return true
}
