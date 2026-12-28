package release_test

import (
	"path/filepath"
	"testing"

	"github.com/ckluis/binnenkern/tests/listed"
)

// Every test that can use PostgreSQL runs with it somewhere, or is in
// files-only.txt because it needs only files.
func TestEveryTestIsListed(t *testing.T) {
	scripts, _ := filepath.Glob("*.sh")
	wrong, e := listed.Check([]string{"../framework", "../cmd/binnenkern"}, scripts, "files-only.txt")
	if e != nil {
		t.Fatal(e)
	}
	for _, x := range wrong {
		t.Error(x)
	}
}
