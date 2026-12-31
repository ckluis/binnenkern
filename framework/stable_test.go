package binnenkern

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests keep the promise in docs/STABILITY.md. testdata/stable holds what
// people build on, one fact per line, and applications as they were when format
// 1 was promised. Nobody updates those applications: they stand for all the ones
// that we do not know.
//
// BK_SAVE_STABLE=1 adds what is new to the lists. It never takes away
// a line that still counts. That is done by hand, together with a new
// FormatVersion.

const stableDir = "testdata/stable"

func stableLines(t *testing.T, name string) []string {
	t.Helper()
	f, e := os.Open(filepath.Join(stableDir, name))
	if os.IsNotExist(e) && os.Getenv("BK_SAVE_STABLE") != "" {
		return nil
	}
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	lines, e := savedLines(f)
	if e != nil {
		t.Fatal(e)
	}
	return lines
}

func saveStable(t *testing.T, name string, lines []string) {
	t.Helper()
	if e := os.WriteFile(filepath.Join(stableDir, name), []byte(strings.Join(lines, "\n")+"\n"), 0o644); e != nil {
		t.Fatal(e)
	}
}

const (
	howToSave  = "If that is meant, promise it with\n  BK_SAVE_STABLE=1 go test -run TestStable ./framework"
	howToBreak = "Applications in use rely on this. Keep it working, or read \"When something has to change\" in docs/STABILITY.md."
)

// keep compares a list with the saved one.
func keep(t *testing.T, name string, now []string) {
	t.Helper()
	slices.Sort(now)
	now = slices.Compact(now)
	before := stableLines(t, name)
	var gone, added []string
	for _, line := range before {
		if _, ok := slices.BinarySearch(now, line); !ok {
			gone = append(gone, line)
		}
	}
	for _, line := range now {
		if !slices.Contains(before, line) {
			added = append(added, line)
		}
	}
	if len(gone) > 0 {
		t.Fatalf("%s: gone or different:\n  %s\nand new:\n  %s\n%s", name, strings.Join(gone, "\n  "), strings.Join(added, "\n  "), howToBreak)
	}
	if len(added) == 0 {
		return
	}
	if os.Getenv("BK_SAVE_STABLE") != "" {
		saveStable(t, name, now)
		return
	}
	t.Fatalf("%s: new:\n  %s\n%s", name, strings.Join(added, "\n  "), howToSave)
}

// formatTypes are the types that the files of an application are read into.
func formatTypes() map[reflect.Type]bool {
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type)
	walk = func(x reflect.Type) {
		switch x.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Array:
			walk(x.Elem())
		case reflect.Struct:
			if seen[x] || x.PkgPath() != reflect.TypeFor[Config]().PkgPath() {
				return
			}
			seen[x] = true
			for i := range x.NumField() {
				if f := x.Field(i); f.IsExported() && f.Tag.Get("json") != "-" {
					walk(f.Type)
				}
			}
		}
	}
	for _, x := range []reflect.Type{reflect.TypeFor[Config](), reflect.TypeFor[Resource](), reflect.TypeFor[Package](), reflect.TypeFor[Snapshot](), reflect.TypeFor[Example]()} {
		walk(x)
	}
	return seen
}

// The names and kinds of values in app.json, registry.json, examples.json,
// packages and exports.
func TestStableFormat(t *testing.T) {
	var now []string
	for x := range formatTypes() {
		for i := range x.NumField() {
			f := x.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if !f.IsExported() || name == "-" {
				continue
			}
			if name == "" {
				name = f.Name
			}
			now = append(now, fmt.Sprintf("%s.%s %s", x.Name(), name, strings.ReplaceAll(f.Type.String(), "binnenkern.", "")))
		}
	}
	if len(now) < 500 {
		t.Fatalf("only %d names", len(now))
	}
	keep(t, "format.txt", now)
}

// parsedGo reads the files of a package, without its tests.
func parsedGo(t *testing.T, dir string) []*ast.File {
	t.Helper()
	paths, _ := filepath.Glob(filepath.Join(dir, "*.go"))
	var out []*ast.File
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, e := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if e != nil {
			t.Fatal(e)
		}
		out = append(out, f)
	}
	if len(out) == 0 {
		t.Fatal("no files in " + dir)
	}
	return out
}

// typesOf writes parameters without their names, which callers do not use.
func typesOf(list *ast.FieldList) string {
	var out []string
	if list != nil {
		for _, f := range list.List {
			for range max(1, len(f.Names)) {
				out = append(out, types.ExprString(f.Type))
			}
		}
	}
	return "(" + strings.Join(out, ", ") + ")"
}

// What a Go program that embeds the framework can use.
func TestStableGo(t *testing.T) {
	files := map[string]bool{}
	for x := range formatTypes() {
		files[x.Name()] = true
	}
	var now []string
	// The file a setting is read from uses the name in the tag.
	kind := func(f *ast.Field) string {
		text := types.ExprString(f.Type)
		if f.Tag != nil {
			tag, _ := strconv.Unquote(f.Tag.Value)
			if name, _, _ := strings.Cut(reflect.StructTag(tag).Get("json"), ","); name != "" {
				text += " in files " + name
			}
		}
		return text
	}
	for name, dir := range map[string]string{"framework": ".", "calls": "../calls"} {
		say := func(format string, args ...any) { now = append(now, name+": "+fmt.Sprintf(format, args...)) }
		parsed := parsedGo(t, dir)
		shown := map[string]bool{}
		for _, file := range parsed {
			ast.Inspect(file, func(n ast.Node) bool {
				s, ok := n.(*ast.TypeSpec)
				if !ok || !s.Name.IsExported() {
					return true
				}
				if body, ok := s.Type.(*ast.StructType); ok {
					for _, f := range body.Fields.List {
						inner := strings.TrimLeft(types.ExprString(f.Type), "*[]")
						if len(f.Names) == 0 || f.Names[0].IsExported() {
							shown[inner] = !ast.IsExported(inner)
						}
					}
				}
				return true
			})
		}
		for _, file := range parsed {
			for _, d := range file.Decls {
				switch d := d.(type) {
				case *ast.FuncDecl:
					if !d.Name.IsExported() {
						continue
					}
					of := ""
					if d.Recv != nil {
						of = strings.TrimPrefix(types.ExprString(d.Recv.List[0].Type), "*")
						if !ast.IsExported(of) {
							continue
						}
						of += "."
					}
					say("func %s%s%s %s", of, d.Name.Name, typesOf(d.Type.Params), typesOf(d.Type.Results))
				case *ast.GenDecl:
					for _, s := range d.Specs {
						switch s := s.(type) {
						case *ast.ValueSpec:
							for _, n := range s.Names {
								if n.IsExported() {
									say("%s %s", d.Tok, n.Name)
								}
							}
						case *ast.TypeSpec:
							body, ok := s.Type.(*ast.StructType)
							if ok && shown[s.Name.Name] {
								// Its fields can be read through an exported type.
							} else if !s.Name.IsExported() {
								continue
							}
							if !ok {
								// Whoever implements an interface misses every new method.
								say("type %s %s", s.Name.Name, types.ExprString(s.Type))
								continue
							}
							say("type %s struct", s.Name.Name)
							if name == "framework" && files[s.Name.Name] {
								continue // format.txt has these
							}
							for _, f := range body.Fields.List {
								for _, n := range f.Names {
									if n.IsExported() {
										say("field %s.%s %s", s.Name.Name, n.Name, kind(f))
									}
								}
								if len(f.Names) == 0 {
									say("field %s has %s", s.Name.Name, types.ExprString(f.Type))
								}
							}
						}
					}
				}
			}
		}
	}
	if len(now) < 300 {
		t.Fatalf("only %d names", len(now))
	}
	keep(t, "go.txt", now)
}

var setting = regexp.MustCompile(`^BINNENKERN_[A-Z_]+$`)

// The commands with their flags, the variables that set up a server and the
// names in the files these point at.
func TestStableCommands(t *testing.T) {
	var now []string
	flags := 0
	for _, dir := range []string{"../cmd/binnenkern", "../cmd/mirror", "."} {
		tool := filepath.Base(dir)
		for _, file := range parsedGo(t, dir) {
			for _, d := range file.Decls {
				within, command := "", tool
				if f, ok := d.(*ast.FuncDecl); ok {
					within = f.Name.Name
				}
				ast.Inspect(d, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok && len(call.Args) == 2 && strings.HasSuffix(types.ExprString(call.Fun), ".NewFlagSet") {
						text, _ := strconv.Unquote(types.ExprString(call.Args[0]))
						command += " " + text
					}
					return true
				})
				ast.Inspect(d, func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.BasicLit:
						if text, e := strconv.Unquote(n.Value); e == nil && setting.MatchString(text) {
							now = append(now, "variable "+text)
						}
					case *ast.CaseClause:
						if within == "commands" {
							for _, x := range n.List {
								now = append(now, "command "+types.ExprString(x))
							}
						}
					case *ast.CallExpr:
						s, ok := n.Fun.(*ast.SelectorExpr)
						if !ok || dir == "." || len(n.Args) != 3 {
							return true
						}
						if name, ok := n.Args[0].(*ast.BasicLit); ok && slices.Contains([]string{"String", "Bool", "Int", "Int64", "Duration"}, s.Sel.Name) {
							text, _ := strconv.Unquote(name.Value)
							now = append(now, fmt.Sprintf("flag -%s of %s, %s", text, command, s.Sel.Name))
							flags++
						}
					case *ast.TypeSpec:
						// These two are read from files, and the others are not.
						if body, ok := n.Type.(*ast.StructType); ok && (n.Name.Name == "deployment" || n.Name.Name == "signUpFile") {
							for _, f := range body.Fields.List {
								for _, x := range f.Names {
									if x.IsExported() {
										now = append(now, fmt.Sprintf("setting %s.%s %s", n.Name.Name, x.Name, types.ExprString(f.Type)))
									}
								}
							}
						}
					}
					return true
				})
			}
		}
	}
	if flags < 40 {
		t.Fatalf("only %d flags", flags)
	}
	keep(t, "commands.txt", now)
}

// oldApp unpacks an application as it was when format 1 was promised, and opens
// it. The clock stands still at that day.
func oldApp(t *testing.T, name string, people ...Identity) (*Engine, string) {
	t.Helper()
	dir := t.TempDir()
	f, e := os.Open(filepath.Join(stableDir, name+".tar.gz"))
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	z, e := gzip.NewReader(f)
	if e != nil {
		t.Fatal(e)
	}
	for r := tar.NewReader(z); ; {
		h, e := r.Next()
		if e == io.EOF {
			break
		}
		if e != nil || !filepath.IsLocal(h.Name) {
			t.Fatal(h, e)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		path := filepath.Join(dir, h.Name)
		if e = os.MkdirAll(filepath.Dir(path), 0o700); e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(r)
		if e == nil {
			e = os.WriteFile(path, b, 0o600)
		}
		if e != nil {
			t.Fatal(e)
		}
	}
	// state.json has the records of somebody who worked with it for a while.
	o := Options{Dir: dir, File: filepath.Join(dir, "state.json"), Identities: people, HoldSchedules: true, Now: func() time.Time { return time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC) },
		Operations: map[string]Operation{"discount15": func(row, in Row) (Row, error) { return Row{"opp_amount": 1.0}, nil }}}
	a, e := Open(o)
	if e != nil {
		t.Fatalf("an application from format 1 does not open any more: %v\n%s", e, howToBreak)
	}
	t.Cleanup(func() { a.Close() })
	return a, dir
}

func ask(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
	r.Header.Set("Accept", "application/json")
	if !strings.HasPrefix(path, "/api/") && path != "/mcp" && path != "/query" && !strings.HasPrefix(path, "/help") {
		r.Header.Set("Accept", "text/html")
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// Applications from the day of the promise open, give programs what they
// gave them then, and show their pages.
func TestStableApps(t *testing.T) {
	for _, name := range []string{"fieldwork", "erp"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, dir := oldApp(t, name)
			// The many checks of the ERP would take minutes with the race detector.
			if name == "fieldwork" {
				for _, x := range a.checks() {
					if !x.Pass {
						t.Errorf("check %s fails now\n%s", x.Name, howToBreak)
					}
				}
			}
			saved, e := os.Open(filepath.Join(dir, "api.txt"))
			if e != nil {
				t.Fatal(e)
			}
			defer saved.Close()
			before, e := savedLines(saved)
			if e != nil {
				t.Fatal(e)
			}
			// What it got since then is promised as well, such as an input of a
			// tool that only an application with a canvas has.
			since, now := []string{}, a.API()
			if _, e = os.Stat(filepath.Join(stableDir, name+"-since.txt")); e == nil {
				since = stableLines(t, name+"-since.txt")
			}
			x, e := compareAPI(slices.Concat(before, since), now)
			if e != nil {
				t.Fatal(e)
			}
			if len(x.Breaks)+len(x.Retired) > 0 {
				t.Errorf("programs written for this application can break:\n  %s\n%s", strings.Join(slices.Concat(x.Breaks, x.Retired), "\n  "), howToBreak)
			} else if len(x.Added) > 0 && os.Getenv("BK_SAVE_STABLE") != "" {
				// A rule that asks for less takes the place of the earlier one.
				since = slices.DeleteFunc(since, func(line string) bool { return !slices.Contains(now, line) })
				saveStable(t, name+"-since.txt", slices.Sorted(slices.Values(slices.Concat(since, x.Added))))
			} else if len(x.Added) > 0 {
				t.Errorf("%s-since.txt: new:\n  %s\n%s", name, strings.Join(x.Added, "\n  "), howToSave)
			}
			// Every page calls only functions that are still there. The ones in
			// pages.txt are also shown.
			made, e := a.templates(&view{a: a, cache: map[string][]Row{}}, Row{}, io.Discard)
			if e != nil {
				t.Fatalf("%v\n%s", e, howToBreak)
			}
			e = filepath.WalkDir(filepath.Join(dir, "pages"), func(path string, d fs.DirEntry, e error) error {
				if e != nil || filepath.Ext(path) != ".html" {
					return e
				}
				text, e := os.ReadFile(path)
				if e != nil {
					return e
				}
				if _, e = made.page(string(text)); e != nil {
					t.Errorf("%s: %v\n%s", path, e, howToBreak)
				}
				return nil
			})
			if e != nil {
				t.Fatal(e)
			}
			if name == "fieldwork" {
				var pkg Package
				if e = load(filepath.Join(dir, "packages", "projects.json"), &pkg); e == nil {
					_, e = a.packageCandidate(pkg, 0, false)
				}
				if e != nil {
					t.Errorf("a package from format 1 does not fit any more: %v\n%s", e, howToBreak)
				}
				if a.state.Revision < 2 {
					t.Errorf("the saved records are not there, at revision %d", a.state.Revision)
				}
			}
			h := a.Handler()
			raw, e := os.ReadFile(filepath.Join(dir, "pages.txt"))
			if e != nil {
				t.Fatal(e)
			}
			paths := strings.Fields(string(raw))
			if len(paths) < 10 {
				t.Fatalf("only %d pages", len(paths))
			}
			var together sync.WaitGroup
			for n := range 4 {
				together.Go(func() {
					for i := n; i < len(paths); i += 4 {
						if w := ask(h, "GET", paths[i], ""); w.Code != 200 {
							t.Errorf("%s gives %d: %.300s\n%s", paths[i], w.Code, w.Body, howToBreak)
						}
					}
				})
			}
			together.Wait()
		})
	}
}

// What pages and components can call, the attributes in the guide that the
// scripts of the framework look for, and what can be replaced in drawn pages.
func TestStablePages(t *testing.T) {
	a, _ := oldApp(t, "fieldwork")
	made, e := a.templates(&view{a: a, cache: map[string][]Row{}}, Row{}, io.Discard)
	if e != nil {
		t.Fatal(e)
	}
	var now []string
	for name, f := range made.funcs {
		x, in := reflect.TypeOf(f), []string{}
		for i := range x.NumIn() {
			in = append(in, strings.ReplaceAll(x.In(i).String(), "binnenkern.", ""))
		}
		if x.IsVariadic() {
			in[len(in)-1] = "..." + strings.TrimPrefix(in[len(in)-1], "[]")
		}
		now = append(now, fmt.Sprintf("function %s(%s)", name, strings.Join(in, ", ")))
	}
	attribute := regexp.MustCompile(`\bdata-[a-z][a-z-]*[a-z]\b`)
	guide, e := os.ReadFile("../docs/GUIDE.md")
	if e != nil {
		t.Fatal(e)
	}
	used := map[string]bool{}
	e = fs.WalkDir(os.DirFS("."), ".", func(path string, d fs.DirEntry, e error) error {
		if e != nil || d.IsDir() || strings.HasPrefix(path, "testdata/") || strings.HasSuffix(path, "_test.go") {
			return e
		}
		b, e := os.ReadFile(path)
		for _, x := range attribute.FindAll(b, -1) {
			used[string(x)] = true
		}
		// A script reads data-pick-all as dataset.pickAll, or asks for 'pickAll' in
		// the dataset.
		for _, m := range regexp.MustCompile(`dataset\.([a-zA-Z]+)|'([a-zA-Z]+)' in [a-zA-Z.]*dataset`).FindAllSubmatch(b, -1) {
			used["data-"+strings.ToLower(regexp.MustCompile(`[A-Z]`).ReplaceAllString(string(m[1])+string(m[2]), "-$0"))] = true
		}
		return e
	})
	if e != nil {
		t.Fatal(e)
	}
	for _, x := range attribute.FindAll(guide, -1) {
		if used[string(x)] {
			now = append(now, "attribute "+string(x))
		}
	}
	// The parts of drawn pages that an application can replace, and their colors.
	for _, m := range regexp.MustCompile(`define "(drawn-[a-z]+)"`).FindAllStringSubmatch(drawnParts, -1) {
		now = append(now, "part "+m[1])
	}
	drawn, e := os.ReadFile("drawn.css")
	if e != nil {
		t.Fatal(e)
	}
	for _, x := range slices.Compact(slices.Sorted(slices.Values(regexp.MustCompile(`var\(--drawn-[a-z]+`).FindAllString(string(drawn), -1)))) {
		now = append(now, "color "+strings.TrimPrefix(x, "var("))
	}
	keep(t, "pages.txt", now)
}

// shapeOf writes which names an answer has and of what kind they are.
func shapeOf(at, path string, x any, out map[string]bool) {
	kind := "nothing"
	switch x := x.(type) {
	case object:
		kind = "object"
		for k, v := range x {
			shapeOf(at, apiPath(path, k), v, out)
		}
	case []any:
		kind = "array"
		for _, v := range x {
			shapeOf(at, path+"[]", v, out)
		}
	case string:
		kind = "string"
	case float64:
		kind = "number"
	case bool:
		kind = "boolean"
	}
	if path != "" {
		out[at+": gives "+path+" as "+kind] = true
	}
}

// The answers of the addresses that every application has, and of a record that
// is made, changed, changed too late and refused.
func TestStableAnswers(t *testing.T) {
	a, _ := oldApp(t, "fieldwork")
	h, out := a.Handler(), map[string]bool{}
	call := func(name, method, path, body string, code int) any {
		t.Helper()
		w := ask(h, method, path, body)
		if w.Code != code {
			t.Fatalf("%s %s gives %d instead of %d: %.300s\n%s", method, path, w.Code, code, w.Body, howToBreak)
		}
		out[name+": exists"] = true
		var x any
		if code == 200 {
			if e := json.Unmarshal(w.Body.Bytes(), &x); e != nil {
				t.Fatalf("%s: %v", path, e)
			}
			shapeOf(name, "", x, out)
		}
		return x
	}
	for _, path := range []string{"/api/contract", "/api/fields", "/api/operations", "/api/quality", "/api/snapshot", "/api/revision", "/api/approvals", "/api/workflows", "/api/checks",
		"/api/diagnostics", "/api/improvements", "/api/context", "/api/evaluations", "/api/capabilities?resource=opportunities&id=100", "/api/reports/forecast", "/activity?resource=opportunities&id=100",
		"/feedback/targets", "/ontology", "/ontology?node=field:opp_amount", "/help?mode=guide", "/help?mode=ask&q=How+do+I+close+a+deal", "/help?mode=fields&q=amount"} {
		call("GET "+path, "GET", path, "", 200)
	}
	call("POST /query", "POST", "/query", `{"from":"opportunities","concept":"open","group":"opp_acc_fk.acc_name","sum":"opp_amount"}`, 200)
	made := call("a new record", "POST", "/api/accounts", `{"acc_name":"Stable","acc_industry":"Software","acc_city":"Utrecht","acc_segment":"Enterprise","acc_usr_owner_fk":1}`, 200).(object)
	path := fmt.Sprintf("/api/accounts/%v", made["acc_id"])
	call("a changed record", "PATCH", path, fmt.Sprintf(`{"acc_version":%v,"acc_name":"Stabler"}`, made["acc_version"]), 200)
	call("a stale change", "PATCH", path, fmt.Sprintf(`{"acc_version":%v,"acc_name":"Late"}`, made["acc_version"]), 409)
	call("a wrong value", "PATCH", path, fmt.Sprintf(`{"acc_version":%v,"acc_name":7}`, 2), 422)
	call("no such record", "GET", "/api/accounts/999999", "", 404)
	call("no such list", "GET", "/api/nothing", "", 404)
	call("an action", "POST", "/api/actions/win_deal", `{"id":100,"version":1}`, 200)
	for _, x := range [][2]string{{"initialize", `{}`}, {"tools/list", `{}`}, {"resources/list", `{}`}, {"tools/call", `{"name":"list_accounts","arguments":{"limit":1}}`}, {"tools/call", `{"name":"no_such_tool","arguments":{}}`}} {
		call("MCP "+x[0], "POST", "/mcp", fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":%s}`, x[0], x[1]), 200)
	}
	if got := call("a condition", "GET", "/api/accounts?where=acc_name:has:Stabl", "", 200).([]any); len(got) != 2 {
		t.Errorf("a condition finds %d records instead of the one in state.json and the new one", len(got))
	}
	for _, x := range []string{"acc_city:eq:Utrecht", "acc_city:not:Utrecht", "acc_health:missing", "acc_health:present"} {
		call("a condition "+x, "GET", "/api/accounts?where="+x, "", 200)
	}
	for _, x := range []string{"opp_amount:gte:1000", "opp_amount:lte:1000", "opp_amount:gt:1000", "opp_amount:lt:1000", "opp_closeDate:in:2027-01", "1~opp_amount:gte:1000&where=1~opp_stage:eq:proposal"} {
		call("a condition "+x, "GET", "/api/opportunities?where="+x, "", 200)
	}
	b, _ := oldApp(t, "fieldwork", Identity{Login: "rep", User: 1, Role: "rep", Secret: "rep"})
	r := httptest.NewRequest("GET", "http://localhost/api/snapshot", nil)
	w := httptest.NewRecorder()
	if b.Handler().ServeHTTP(w, r); w.Code != 401 {
		t.Errorf("somebody without a name gets %d instead of 401", w.Code)
	}
	r = httptest.NewRequest("POST", "http://localhost/api/quotas", strings.NewReader("{}"))
	r.Header.Set("Authorization", "Bearer rep")
	r.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	if b.Handler().ServeHTTP(w, r); w.Code != 403 {
		t.Errorf("somebody without the right gets %d instead of 403: %s", w.Code, w.Body)
	}
	now := slices.Sorted(maps.Keys(out))
	saved := stableLines(t, "answers.txt")
	if len(saved) == 0 && os.Getenv("BK_SAVE_STABLE") != "" {
		saveStable(t, "answers.txt", now)
		return
	}
	x, e := compareAPI(saved, now)
	if e != nil {
		t.Fatal(e)
	}
	if len(x.Breaks)+len(x.Retired) > 0 {
		t.Fatalf("answers.txt:\n  %s\n%s", strings.Join(x.Breaks, "\n  "), howToBreak)
	}
	if len(x.Added) > 0 {
		if os.Getenv("BK_SAVE_STABLE") == "" {
			t.Fatalf("answers.txt: new:\n  %s\n%s", strings.Join(x.Added, "\n  "), howToSave)
		}
		saveStable(t, "answers.txt", now)
	}
}

// Every change that breaks a program is found, and none that does not.
func TestCompareAPI(t *testing.T) {
	list := func(change func(r *Resource, a *Action)) []string {
		r := Resource{Route: "orders", Table: "order_ord", Alias: "ord", Fields: []Field{
			{Name: "ord_id", Key: "id", Type: "integer"}, {Name: "ord_version", Key: "version", Type: "integer"},
			{Name: "ord_name", Key: "name", Type: "string", Limit: 40},
			{Name: "ord_state", Key: "state", Type: "string", Enum: []string{"New", "Done"}},
			{Name: "ord_count", Key: "count", Type: "integer", Optional: true},
			{Name: "ord_note", Key: "note", Type: "string", Optional: true},
		}}
		d := Action{Resource: "orders", Description: "Finish it.", Inputs: []string{"ord_note", "ord_name"}, Optional: []string{"ord_note"}, Set: Row{"ord_state": "Done"}}
		c := Config{Name: "Shop", Actions: map[string]Action{"other": {Resource: "orders", Description: "Stay."}}, Stewards: map[string]Steward{}}
		if change != nil {
			change(&r, &d)
		}
		if d.Label == "announced" {
			c.Stewards["field:ord_note"] = Steward{Status: "deprecated"}
			c.Stewards["action:finish"] = Steward{Status: "deprecated"}
		}
		if d.Label != "gone" {
			c.Actions["finish"] = d
		}
		a := &Engine{config: c, model: []Resource{r}}
		a.state.ready()
		return a.API()
	}
	// drop removes a field from the list and from the action.
	drop := func(name string) func(r *Resource, a *Action) {
		return func(r *Resource, a *Action) {
			r.Fields = slices.DeleteFunc(r.Fields, func(f Field) bool { return f.Name == name })
			a.Inputs = slices.DeleteFunc(slices.Clone(a.Inputs), func(x string) bool { return x == name })
			a.Optional = slices.DeleteFunc(slices.Clone(a.Optional), func(x string) bool { return x == name })
		}
	}
	field := func(name string, change func(*Field)) func(*Resource, *Action) {
		return func(r *Resource, a *Action) { change(r.field(name)) }
	}
	plain, step := list(nil), 5.0
	for _, x := range []struct {
		name   string
		change func(*Resource, *Action)
		breaks string // a part of one of the lines, or empty when nothing breaks
	}{
		{"nothing", nil, ""},
		{"a field goes", drop("ord_note"), "record orders: gives ord_note as string"},
		{"another kind", field("ord_note", func(f *Field) { f.Type = "integer" }), "takes ord_note as string"},
		{"numbers with parts come back", field("ord_count", func(f *Field) { f.Type = "number" }), "gone: record orders: gives ord_count as integer"},
		{"a shorter text", field("ord_name", func(f *Field) { f.Limit = 20 }), "limits ord_name by maxLength 20"},
		{"a longer text", field("ord_name", func(f *Field) { f.Limit = 60 }), ""},
		{"any length", field("ord_name", func(f *Field) { f.Limit = 0 }), ""},
		{"a first limit", field("ord_note", func(f *Field) { f.Limit = 60 }), "limits ord_note by maxLength 60"},
		{"smaller steps", func(r *Resource, a *Action) { r.field("ord_count").MultipleOf = &step }, "limits ord_count by multipleOf 5"},
		{"a pattern", field("ord_note", func(f *Field) { f.Pattern = "^x" }), "limits ord_note by pattern"},
		{"a choice goes", field("ord_state", func(f *Field) { f.Enum = []string{"New"} }), `takes ord_state with "Done"`},
		{"a choice more", field("ord_state", func(f *Field) { f.Enum = append(slices.Clone(f.Enum), "Held") }), ""},
		{"free text instead of a choice", field("ord_state", func(f *Field) { f.Enum = nil }), ""},
		{"a choice instead of free text", field("ord_note", func(f *Field) { f.Enum = []string{"A"} }), "limits ord_note to a choice"},
		{"has to be filled in", field("ord_note", func(f *Field) { f.Optional = false }), "new: POST /api/orders: needs ord_note"},
		{"can be empty", field("ord_name", func(f *Field) { f.Optional = true }), "new: record orders: leaves ord_name empty"},
		{"a default", field("ord_name", func(f *Field) { f.Default = "x" }), ""},
		{"written by rules only", field("ord_note", func(f *Field) { f.Derived = true }), "gone: POST /api/orders: takes ord_note as string"},
		{"an optional field more", func(r *Resource, a *Action) {
			r.Fields = append(r.Fields, Field{Name: "ord_more", Key: "more", Type: "string", Optional: true, Limit: 5, Enum: []string{"A"}})
		}, ""},
		{"a required field more", func(r *Resource, a *Action) {
			r.Fields = append(r.Fields, Field{Name: "ord_more", Key: "more", Type: "string"})
		}, "new: POST /api/orders: needs ord_more"},
		{"an action goes", func(r *Resource, a *Action) { a.Label = "gone" }, "gone: POST /api/actions/finish: exists"},
		{"an input is needed", func(r *Resource, a *Action) { a.Optional = nil }, "new: POST /api/actions/finish: needs ord_note"},
		{"an input is not needed", func(r *Resource, a *Action) { a.Optional = []string{"ord_note", "ord_name"} }, ""},
		{"an announcement", func(r *Resource, a *Action) { a.Label = "announced" }, ""},
		{"other words", field("ord_note", func(f *Field) { f.Label, f.Description, f.Synonyms = "Remark", "Other.", []string{"x"} }), ""},
	} {
		out, e := compareAPI(plain, list(x.change))
		if e != nil {
			t.Fatal(e)
		}
		all := strings.Join(out.Breaks, "\n")
		if x.breaks == "" && all != "" || x.breaks != "" && !strings.Contains(all, x.breaks) {
			t.Errorf("%s: wanted %q, got\n%s", x.name, x.breaks, all)
		}
		if len(out.Retired) > 0 {
			t.Errorf("%s was not announced: %v", x.name, out.Retired)
		}
	}
	// What was announced can go, and the rest still counts.
	announced := list(func(r *Resource, a *Action) { a.Label = "announced" })
	out, e := compareAPI(announced, list(func(r *Resource, a *Action) { drop("ord_note")(r, a); a.Label = "gone" }))
	if e != nil || len(out.Breaks) > 0 || len(out.Retired) < 4 {
		t.Errorf("%+v %v", out, e)
	}
	// Until it goes it keeps working, and so does the action that takes it.
	for name, change := range map[string]func(*Resource, *Action){
		"another kind": field("ord_note", func(f *Field) { f.Type = "integer" }),
		"a choice":     field("ord_note", func(f *Field) { f.Enum = []string{"A"} }),
		"rules only":   field("ord_note", func(f *Field) { f.Derived = true }),
		"no input":     func(r *Resource, a *Action) { a.Inputs, a.Optional = []string{"ord_name"}, nil },
	} {
		out, e := compareAPI(announced, list(func(r *Resource, a *Action) { a.Label = "announced"; change(r, a) }))
		if e != nil || len(out.Breaks) == 0 || len(out.Retired) > 0 {
			t.Errorf("%s for a field that was announced: %+v %v", name, out, e)
		}
	}
	// The field goes and the action stays without it.
	out, e = compareAPI(announced, list(func(r *Resource, a *Action) { a.Label = "announced"; drop("ord_note")(r, a) }))
	if e != nil || len(out.Breaks) > 0 || len(out.Retired) == 0 {
		t.Errorf("%+v %v", out, e)
	}
	// A report that groups by the field loses that group.
	groups := func(fields ...string) []string {
		var model []Field
		for _, name := range append([]string{"ord_id", "ord_version"}, fields...) {
			model = append(model, Field{Name: name, Key: name[4:], Type: "string", Optional: true})
		}
		c := Config{Name: "Shop", Reports: map[string]Report{"all": {Collections: map[string]Collection{"orders": {Resource: "orders", Groups: fields}}}}, Stewards: map[string]Steward{"field:ord_kind": {Status: "deprecated"}}}
		a := &Engine{config: c, model: []Resource{{Route: "orders", Table: "order_ord", Alias: "ord", Fields: model}}}
		a.state.ready()
		return a.API()
	}
	if out, e = compareAPI(groups("ord_kind", "ord_city"), groups("ord_city")); e != nil || len(out.Breaks) > 0 || len(out.Retired) == 0 {
		t.Errorf("%+v %v", out, e)
	}
	if out, e = compareAPI(groups("ord_kind", "ord_city"), groups("ord_kind")); e != nil || len(out.Breaks) == 0 {
		t.Errorf("%+v %v", out, e)
	}
	then := []string{"POST /api/actions/a: exists", "POST /api/actions/a: retires itself", "POST /api/x: exists", "POST /api/x: takes ?then as string", `POST /api/x: takes ?then with "a"`, "POST /api/x: limits ?then to a choice"}
	if out, e = compareAPI(then, []string{"POST /api/x: exists"}); e != nil || len(out.Breaks) > 0 || len(out.Retired) == 0 {
		t.Errorf("%+v %v", out, e)
	}
	then[1] = "POST /api/actions/a: takes id as integer"
	if out, e = compareAPI(then, []string{"POST /api/x: exists"}); e != nil || len(out.Breaks) < 3 {
		t.Errorf("%+v %v", out, e)
	}
	fives := list(func(r *Resource, a *Action) { x := 5.0; r.field("ord_count").MultipleOf = &x })
	if out, _ = compareAPI(fives, list(func(r *Resource, a *Action) { x := 1.0; r.field("ord_count").MultipleOf = &x })); len(out.Breaks) > 0 {
		t.Errorf("steps of 1 allow less than steps of 5: %v", out.Breaks)
	}
	if out, _ = compareAPI(fives, list(func(r *Resource, a *Action) { x := 2.0; r.field("ord_count").MultipleOf = &x })); len(out.Breaks) == 0 {
		t.Error("steps of 2 allow all steps of 5")
	}
	if _, e = compareAPI(nil, plain); e == nil {
		t.Error("an empty list was taken for a saved one")
	}
	if out, _ = compareAPI(announced, list(drop("ord_count"))); len(out.Breaks) == 0 {
		t.Error("a field that nobody announced went")
	}
	if _, e = compareAPI([]string{"role sales opens home"}, plain); e == nil {
		t.Error("another list was taken for one of an API")
	}
}

// Definitions of a later version say so in the files of an application, an export
// and a package. TestKernDatabase has the same for the catalog.
func TestNewerFormat(t *testing.T) {
	const later = "these definitions are in format 2, and this version of Binnenkern reads up to format 1. Update Binnenkern first"
	path := filepath.Join(t.TempDir(), "x.json")
	try := func(text string, out any) string {
		if e := os.WriteFile(path, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
		if e := load(path, out); e != nil {
			return e.Error()
		}
		return ""
	}
	for _, x := range []struct {
		text string
		out  any
		want string
	}{
		{`{"Format":2,"Name":"X","NotYet":{"a":1}}`, &Config{}, later},
		{`{"config":{"Format":2,"NotYet":1},"entities":[]}`, &Snapshot{}, later},
		{`{"Format":2,"Entities":{"x":1}}`, &Package{}, later},
		{`{"Format":-1,"Name":"X"}`, &Config{}, "Format is a number from 1 to 1"},
		{`{"Format":1,"Name":"X"}`, &Config{}, ""},
		{`{"Name":"X"}`, &Config{}, ""},
		{`{"Format":1,"Nam":"X"}`, &Config{}, `unknown field "Nam"`},
		{`{"Format":2}`, &map[string]any{}, ""},
	} {
		if got := try(x.text, x.out); x.want == "" && got != "" || !strings.Contains(got, x.want) {
			t.Errorf("%s: %q", x.text, got)
		}
	}
	if c, e := mergeConfig(splitConfig(Config{Name: "X", Format: 1})); e != nil || c.Format != 1 {
		t.Fatal(c.Format, e)
	}
	// Definitions without a number stay as they were, byte for byte.
	if bytes.Contains(encode(Config{}), []byte("Format")) || bytes.Contains(encode(Package{}), []byte("Format")) {
		t.Error("a format appears by itself")
	}
}

// A steward who marks a definition deprecated tells every program about it.
func TestDeprecatedInDescriptions(t *testing.T) {
	a, _ := oldApp(t, "fieldwork")
	a.config.Stewards = map[string]Steward{"field:opp_amount": {Status: "deprecated"}, "action:win_deal": {Status: "deprecated"}, "report:forecast": {Status: "deprecated"}, "field:opp_name": {Status: "certified"}}
	doc := jsonRow(a.openapi(true))
	paths := doc["paths"].(object)
	props := doc["components"].(object)["schemas"].(object)["opportunities"].(object)["properties"].(object)
	for name, x := range map[string]any{"field": props["opp_amount"], "action": paths["/api/actions/win_deal"].(object)["post"], "report": paths["/api/reports/forecast"].(object)["get"]} {
		if x.(object)["deprecated"] != true {
			t.Errorf("the %s does not say it: %v", name, x)
		}
	}
	if props["opp_name"].(object)["deprecated"] != nil {
		t.Error("a certified field says it is deprecated")
	}
	if n := strings.Count(a.client(true), "@deprecated"); n != 1 {
		t.Errorf("the client says it %d times", n)
	}
}
