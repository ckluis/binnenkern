package binnenkern_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

func TestOpenPagesFollowSavedFiles(t *testing.T) {
	dir := t.TempDir()
	if e := os.CopyFS(dir, os.DirFS("../apps/fieldwork")); e != nil {
		t.Fatal(e)
	}
	save := func(name, text string) {
		t.Helper()
		f, e := os.OpenFile(filepath.Join(dir, name), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0644)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		if _, e = f.WriteString(text); e != nil {
			t.Fatal(e)
		}
	}
	a := open(t, bk.Options{Dir: dir, Develop: true})
	has(t, a.get("/opportunities"), `src="/develop.js"`, "data-files=")
	has(t, a.get("/develop.js"), "data-develop")
	parts := func() [3]string {
		var out [3]string
		text := a.get("/develop.js?files")
		for i, name := range []string{"pages", "styles", "others"} {
			_, rest, ok := strings.Cut(text, `"`+name+`":"`)
			if !ok {
				t.Fatal(text)
			}
			out[i], _, _ = strings.Cut(rest, `"`)
		}
		return out
	}
	before := parts()
	for i, name := range []string{"components/company-name.html", "public/workspace.css", "public/controls.js", "pages/fresh.html"} {
		save(name, "\n")
		after := parts()
		for part := range before {
			if want := part == i%3; (before[part] != after[part]) != want {
				t.Fatalf("%s: part %d changed %v", name, part, !want)
			}
		}
		before = after
	}
	save("pages/.fresh.swp", "x")
	if parts() != before {
		t.Fatal("a hidden file counts")
	}
	for _, o := range []bk.Options{{Dir: dir}, {Dir: dir, Develop: true, FixedPages: true}} {
		b := open(t, o)
		if strings.Contains(b.get("/opportunities"), "develop.js") {
			t.Fatal("a page follows files outside development")
		}
		b.do("GET", "/develop.js", "", 404)
		b.do("GET", "/develop.js?files", "", 404)
	}
}
