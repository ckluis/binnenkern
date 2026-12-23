package release_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Links between the pages of the website have to lead to a file, and their
// anchors to an element. Links to source lines have to name one commit.
func TestSiteLinks(t *testing.T) {
	root := "../site"
	read := func(p string) string {
		b, e := os.ReadFile(p)
		if e != nil {
			t.Fatal(e)
		}
		markup, _, _ := strings.Cut(string(b), `<script id="snapshot"`)
		return markup
	}
	link := regexp.MustCompile(`\s(?:href|src)="([^"]*)"`)
	pin := regexp.MustCompile(`binnenkern/blob/([0-9a-f]{7,40})/([^"#]+)#L`)
	pins := map[string]bool{}
	for _, page := range []string{"index.html", "architecture/index.html", "tour/index.html", "why/index.html"} {
		file := filepath.Join(root, page)
		markup := read(file)
		for _, m := range link.FindAllStringSubmatch(markup, -1) {
			target := m[1]
			if regexp.MustCompile(`^(https?|data|mailto):`).MatchString(target) || strings.HasPrefix(target, "/") || strings.Contains(target, "{{") {
				continue
			}
			name, anchor, _ := strings.Cut(target, "#")
			to := file
			if name != "" {
				to = filepath.Join(filepath.Dir(file), name)
			}
			if info, e := os.Stat(to); e == nil && info.IsDir() {
				to = filepath.Join(to, "index.html")
			}
			if _, e := os.Stat(to); e != nil {
				t.Errorf("%s links to %s, which does not exist", page, target)
			} else if anchor != "" && !strings.Contains(read(to), `id="`+anchor+`"`) {
				t.Errorf("%s links to %s, which has no such anchor", page, target)
			}
		}
		for _, m := range pin.FindAllStringSubmatch(markup, -1) {
			pins[m[1]] = true
			if _, e := os.Stat(filepath.Join("..", m[2])); e != nil {
				t.Errorf("%s links to source %s, which does not exist", page, m[2])
			}
		}
	}
	if len(pins) != 1 {
		t.Errorf("source links name %d commits", len(pins))
	}
}
