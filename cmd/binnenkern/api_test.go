package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The command saves what programs rely on, and fails only for a change that
// breaks one of them.
func TestAPICommand(t *testing.T) {
	dir := t.TempDir()
	if e := os.CopyFS(dir, os.DirFS("../../apps/reading")); e != nil {
		t.Fatal(e)
	}
	list := filepath.Join(t.TempDir(), "api.txt")
	run := func(want int, args ...string) string {
		t.Helper()
		var out, problems bytes.Buffer
		if code := apiCommand(append([]string{"-app", dir}, args...), &out, &problems); code != want {
			t.Fatalf("%v gives %d: %s%s", args, code, out.String(), problems.String())
		}
		return out.String()
	}
	model := filepath.Join(dir, "registry.json")
	first, e := os.ReadFile(model)
	if e != nil {
		t.Fatal(e)
	}
	change := func(from, to string) {
		t.Helper()
		if strings.Count(string(first), from) != 1 {
			t.Fatal(from)
		}
		if e := os.WriteFile(model, []byte(strings.Replace(string(first), from, to, 1)), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	run(0, "-save", list)
	if out := run(0, "-compare", list); out != "" {
		t.Fatal(out)
	}
	change(`"limit": 120`, `"limit": 100`)
	if out := run(1, "-compare", list); !strings.Contains(out, "breaks  new: POST /api/books: limits bok_title by maxLength 100") {
		t.Fatal(out)
	}
	change(`"limit": 120`, `"limit": 140`)
	if out := run(0, "-compare", list); !strings.Contains(out, "fine    POST /api/books: limits bok_title by maxLength 140") || strings.Contains(out, "breaks") {
		t.Fatal(out)
	}
	run(2, "-compare", list, "-save", list)
	run(2, "-compare", filepath.Join(dir, "none.txt"))
}
