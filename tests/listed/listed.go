// Package listed looks after the lists of tests that run with PostgreSQL. A
// script names them one by one, and a merge of two such lists can lose a name
// without anybody noticing: the test then goes on with files only.
package listed

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	database = regexp.MustCompile(`^BK_\w*(DATABASE|DB)$`)
	testName = regexp.MustCompile(`^Test[A-Z]\w*$`)
	forNames = regexp.MustCompile(`(?m)\bfor name in ([^;$]*);`)
	slowOnes = regexp.MustCompile(`(?m)^slow="([^"$]*)"`)
	direct   = regexp.MustCompile(`\brun_test \S+ (Test\w+)`)
	runs     = regexp.MustCompile(`-run[ =](?:'([^']*)'|"([^"]*)"|(\S+))`)
)

// Check gives what is wrong with the lists in some scripts. The tests are in
// dirs. A test that can use a database, itself or through what it calls, has to
// be in a script or in the file that names those that run with files only. A
// function in aside looks at the database for something else, and does not count.
func Check(dirs, scripts []string, filesOnly string, aside ...string) ([]string, error) {
	tests, wrong := map[string]bool{}, []string{} // with whether it can use a database
	for _, dir := range dirs {
		some, e := testsIn(dir, aside)
		if e != nil {
			return nil, e
		}
		for name, uses := range some {
			tests[name] = tests[name] || uses
		}
	}
	say := func(text string, with ...any) { wrong = append(wrong, fmt.Sprintf(text, with...)) }
	listed := map[string]string{}
	for _, script := range scripts {
		b, e := os.ReadFile(script)
		if e != nil {
			return nil, e
		}
		text, here, at := string(b), map[string]bool{}, filepath.Base(script)
		for _, m := range forNames.FindAllStringSubmatch(text, -1) {
			for _, name := range strings.Fields(m[1]) {
				if !testName.MatchString(name) {
					continue
				}
				if _, ok := tests[name]; !ok {
					say("%s names %s, which does not exist", at, name)
				}
				if here[name] {
					say("%s names %s twice", at, name)
				}
				here[name], listed[name] = true, at
			}
		}
		for _, m := range slowOnes.FindAllStringSubmatch(text, -1) {
			for _, name := range strings.Fields(m[1]) {
				if !here[name] {
					say("%s calls %s slow, but it is not in its list", at, name)
				}
			}
		}
		for _, m := range direct.FindAllStringSubmatch(text, -1) {
			if _, ok := tests[m[1]]; !ok {
				say("%s runs %s, which does not exist", at, m[1])
			}
			listed[m[1]] = at
		}
		for _, m := range runs.FindAllStringSubmatch(text, -1) {
			pattern := m[1] + m[2] + m[3]
			if strings.Contains(pattern, "$name") {
				continue
			}
			some, e := regexp.Compile(pattern)
			if e != nil {
				return nil, fmt.Errorf("%s runs %q: %w", at, pattern, e)
			}
			found := false
			for name := range tests {
				if some.MatchString(name) {
					found, listed[name] = true, at
				}
			}
			if !found {
				say("%s runs %q, which no test has as its name", at, pattern)
			}
		}
	}
	known := map[string]bool{}
	f, e := os.Open(filesOnly)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	at := filepath.Base(filesOnly)
	for lines := bufio.NewScanner(f); lines.Scan(); {
		name, _, _ := strings.Cut(lines.Text(), "#")
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		uses, ok := tests[name]
		switch {
		case !ok:
			say("%s names %s, which does not exist", at, name)
		case known[name]:
			say("%s names %s twice", at, name)
		case listed[name] != "":
			say("%s names %s, but %s runs it with PostgreSQL", at, name, listed[name])
		case !uses:
			say("%s names %s, which cannot use a database any more", at, name)
		}
		known[name] = true
	}
	for name, uses := range tests {
		if uses && listed[name] == "" && !known[name] {
			say("%s can use a database and no script runs it with one. Add it to a list, or to %s when it needs only files", name, at)
		}
	}
	slices.Sort(wrong)
	return wrong, nil
}

// testsIn finds the tests of a folder, and tells which can use a database.
func testsIn(dir string, aside []string) (map[string]bool, error) {
	files, e := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if e != nil || len(files) == 0 {
		return nil, fmt.Errorf("no tests in %s", dir)
	}
	uses, needs := map[string][]string{}, map[string]bool{}
	tests := map[string]bool{}
	for _, file := range files {
		f, e := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if e != nil {
			return nil, e
		}
		// look keeps which names a function or a variable uses. A method has a dot
		// before its name, so that a field such as Pages is not a function.
		var look func(name string, in ast.Node)
		look = func(name string, in ast.Node) {
			ast.Inspect(in, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.SelectorExpr:
					uses[name] = append(uses[name], "."+n.Sel.Name)
					look(name, n.X)
					return false
				case *ast.KeyValueExpr:
					if _, field := n.Key.(*ast.Ident); !field {
						look(name, n.Key)
					}
					look(name, n.Value)
					return false
				case *ast.Ident:
					uses[name] = append(uses[name], n.Name)
				case *ast.BasicLit:
					if text, e := strconv.Unquote(n.Value); n.Kind == token.STRING && e == nil && database.MatchString(text) {
						needs[name] = true
					}
				}
				return true
			})
		}
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				if d.Body == nil {
					continue
				}
				if d.Recv != nil {
					look("."+d.Name.Name, d.Body)
					continue
				}
				look(d.Name.Name, d.Body)
				if testName.MatchString(d.Name.Name) && d.Name.Name != "TestMain" {
					tests[d.Name.Name] = true
				}
			case *ast.GenDecl:
				for _, s := range d.Specs {
					if v, ok := s.(*ast.ValueSpec); ok {
						for _, name := range v.Names {
							for _, x := range v.Values {
								look(name.Name, x)
							}
						}
					}
				}
			}
		}
	}
	for _, name := range aside {
		delete(needs, name)
		delete(uses, name)
	}
	for more := true; more; {
		more = false
		for name, all := range uses {
			if !needs[name] && slices.ContainsFunc(all, func(x string) bool { return needs[x] }) {
				needs[name], more = true, true
			}
		}
	}
	out := map[string]bool{}
	for name := range tests {
		out[name] = needs[name]
	}
	return out, nil
}
