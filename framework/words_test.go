package binnenkern

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// These parts are for whoever builds or runs an application, in English.
var englishFiles = regexp.MustCompile(`^(architecture|blueprints?|case_updates|checks|companies_cli|console|capture|cli|contract|develop|diagnostics|evaluations?|evaluation_\w+|examples?|fleet\w*|impact|infer|kern|migrat\w*|observ\w*|ontology|operator|postgres|privacy_admin|provenance|semantics|studio|support_\w+|portfolio|practice|product|releases?|replay|studio|trial|upgrade\w*|verif\w*|wire\w*)\.(go|js|html)$`)
var englishFuncs = regexp.MustCompile(`^(check|validate)([A-Z]|$)`)

// saysTo are the functions whose first text is for a person, and spokenKeys the
// names of texts that a page shows.
var saysTo = map[string]bool{"say": true, "sayWith": true, "with": true, "refuse": true, "badRequest": true, "Errorf": true}
var spokenKeys = map[string]bool{"Title": true, "Text": true, "Wrong": true, "Done": true, "Note": true, "Problem": true, "Error": true, "Button": true, "Label": true, "Reason": true}
var wordLists = map[string]bool{"mailWords": true, "spans": true, "comparisons": true, "compareWords": true, "compareDays": true, "reportHows": true, "reportSteps": true, "reportCharts": true, "wordOrder": true, "shareWords": true, "ownKinds": true}

// frameworkWords reads the texts of the framework from its own source, so a
// new one cannot be forgotten.
func frameworkWords(t *testing.T) []string {
	seen := map[string]bool{}
	found := func(s string) {
		if s = strings.TrimSpace(s); hasWords(s) && s != "(?i)" && !verb.MatchString(s) && !strings.ContainsAny(s, "<>") {
			seen[s] = true
		}
	}
	format := func(s string) {
		text, _ := gaps(s)
		found(text)
	}
	each := func(s string) string { found(s); return s }
	set := token.NewFileSet()
	files, _ := filepath.Glob("*")
	for _, name := range files {
		if englishFiles.MatchString(name) || strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, _ := os.ReadFile(name)
		switch filepath.Ext(name) {
		case ".html":
			translateSource(string(raw), each)
		case ".js":
			scriptTexts(string(raw), found)
		case ".go":
			f, e := parser.ParseFile(set, name, raw, 0)
			if e != nil {
				t.Fatal(e)
			}
			goWords(f, found, format, notSpokenFiles.MatchString(name), each)
		}
	}
	calendarWords(found)
	for _, s := range pieced {
		found(s)
	}
	for kind, hows := range reportHows {
		for _, how := range hows {
			if found(how[1] + " {1}"); kind == "days" {
				found(how[1] + " days from {1} to {2}")
			}
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

// pieced are texts that the source puts together from parts.
var pieced = []string{
	"{1} coming", "{1} maybe", "{1} not coming", "{1} not answered",
	"This month", "Last month", "This quarter", "Last quarter", "This year", "Last year", "Last 30 days", "Last 90 days", "Last 12 months",
	"Every day", "Every week", "Every month", "Every year", "Every second day", "Every second week", "Every second month", "Every second year",
	"Every {1} days", "Every {1} weeks", "Every {1} months", "Every {1} years", "1 time", "{1} times",
	"Wrote a message", "Wrote an email: {1}", "Gave it to {1}", "Added {1}", "Otherwise:",
	"Invitation: {1}, {2}", "Changed: {1}, {2}", "Canceled: {1}, {2}",
}

// Texts in capitals and with several words are for people, unless one of these
// says otherwise: they are for the assistant or another program, for whoever
// builds an application, or they go into the history, which stays in English.
var notSpoken = regexp.MustCompile(`^(SELECT|INSERT|UPDATE|DELETE|CREATE|DROP|ALTER|WITH|WHERE|ORDER|LOCK|SET|Mac OS X|Content|MIME|Basic|Bearer|Mozilla|Bar code|Propose up to|What this found|The person (approved|did not want|is looking)|Waiting for the person|You are the assistant|Not kept:|Wrote |Published |Took the |Drew |In the text:|Gave it |Filled in |Updated lines|Change the (form|list) |Add the list |Archive the list |Delete the list |Order the |Go back to: |Add the add-on |Renew the add-on |Take away the add-on |Put %v in the catalogue |Before the first change|Workflow definition changed|Import field privacy|Follow the first company|Personal data removed$|The system$|Numbers of the |The lines of this record|The complete lines|Their amounts |Leave it out |Moment such as |For one day of a series|Open /observe/|Two or more failures|Not numbered$|This has to run again|Stable |Current revision |Send this revision |Display name for |What people call it|Who looks after it|A program,$|A test from |(Every|Added|Removed|Created|Updated|Called|Import|Install|Because|Merged|Give|Take|Change|Archive|Delete|Add) (the list )?%|Every (second )?[%{])`)
var dayLayout = regexp.MustCompile(`^(Mon|Monday|Jan|January)\b.*\b(2|2006)\b`)
var notSpokenFiles = regexp.MustCompile(`^(guide|guidance|planner|eliminations|feedback|health|history|lifecycle)\.go$`)
var builderCalls = map[string]bool{"bad": true, "text": true, "tool": true, "Print": true, "Printf": true, "Fatal": true, "MustCompile": true, "NewReplacer": true, "Parse": true}

// sentences finds each text that starts with a capital and has several words.
// What the source adds in between becomes a gap.
func sentences(d ast.Decl, format func(string)) {
	var chain func(ast.Expr) string
	taken := map[ast.Node]bool{}
	chain = func(e ast.Expr) string {
		switch x := e.(type) {
		case *ast.BasicLit:
			if s, e := strconv.Unquote(x.Value); x.Kind == token.STRING && e == nil {
				taken[x] = true
				return s
			}
		case *ast.BinaryExpr:
			if x.Op == token.ADD {
				taken[x] = true
				return chain(x.X) + chain(x.Y)
			}
		}
		return "%v"
	}
	ast.Inspect(d, func(n ast.Node) bool {
		if taken[n] {
			return true
		}
		switch x := n.(type) {
		case *ast.CallExpr:
			name := ""
			switch y := x.Fun.(type) {
			case *ast.Ident:
				name = y.Name
			case *ast.SelectorExpr:
				name = y.Sel.Name
			}
			return !builderCalls[name]
		case *ast.KeyValueExpr:
			if key, ok := x.Key.(*ast.BasicLit); ok && (key.Value == `"description"` || key.Value == `"instructions"`) {
				return false
			}
		case *ast.BasicLit, *ast.BinaryExpr:
			s := strings.TrimSpace(chain(x.(ast.Expr)))
			if strings.HasPrefix(s, "%v ") && len(s) > 3 && s[3] >= 'A' && s[3] <= 'Z' {
				s = s[3:]
			}
			if severalWords.MatchString(s) && !notSpoken.MatchString(s) && !dayLayout.MatchString(s) && !strings.ContainsAny(s, "\n<>") {
				format(s)
			}
		}
		return true
	})
}

var severalWords = regexp.MustCompile(`^[A-Z][a-z']*,? [^ ]`)

func goWords(f *ast.File, found, format func(string), quiet bool, each func(string) string) {
	text := func(e ast.Expr) (string, bool) {
		if l, ok := e.(*ast.BasicLit); ok && l.Kind == token.STRING {
			s, e := strconv.Unquote(l.Value)
			return s, e == nil
		}
		return "", false
	}
	// The last text of each entry is the one that people read.
	last := func(list *ast.CompositeLit) {
		if kind, ok := list.Type.(*ast.ArrayType); ok {
			if name, ok := kind.Elt.(*ast.Ident); ok && name.Name == "ownKind" {
				for _, e := range list.Elts {
					for _, e := range e.(*ast.CompositeLit).Elts[1:3] {
						s, _ := text(e)
						found(s)
					}
				}
				return
			}
		}
		for _, e := range list.Elts {
			if pair, ok := e.(*ast.KeyValueExpr); ok {
				e = pair.Value
			}
			ast.Inspect(e, func(n ast.Node) bool {
				if x, ok := n.(*ast.CompositeLit); ok && len(x.Elts) > 0 {
					if s, ok := text(x.Elts[len(x.Elts)-1]); ok {
						found(s)
					}
				}
				return true
			})
			if s, ok := text(e); ok {
				found(s)
			}
		}
	}
	for _, d := range f.Decls {
		if x, ok := d.(*ast.FuncDecl); ok && englishFuncs.MatchString(x.Name.Name) {
			continue
		}
		if !quiet {
			sentences(d, format)
		}
		ast.Inspect(d, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.ValueSpec:
				if wordLists[x.Names[0].Name] && len(x.Values) > 0 {
					if list, ok := x.Values[0].(*ast.CompositeLit); ok {
						last(list)
					}
				}
			case *ast.CompositeLit:
				// Pairs of a key and its words.
				if list, ok := x.Type.(*ast.ArrayType); ok {
					if pair, ok := list.Elt.(*ast.ArrayType); ok && pair.Len != nil {
						last(x)
					}
				}
			case *ast.BasicLit:
				if s, ok := text(x); ok && (strings.Contains(s, "</") || strings.Contains(s, "{{")) && !strings.Contains(s, "CREATE ") {
					translateSource(s, each)
				}
			case *ast.KeyValueExpr:
				key, _ := text(x.Key)
				if id, ok := x.Key.(*ast.Ident); ok {
					key = id.Name
				}
				if s, ok := text(x.Value); ok && (spokenKeys[key] || wordKeys[key]) {
					found(s)
				}
			case *ast.CallExpr:
				name := ""
				switch y := x.Fun.(type) {
				case *ast.Ident:
					name = y.Name
				case *ast.SelectorExpr:
					name = y.Sel.Name
					if id, ok := y.X.(*ast.Ident); ok && id.Name == "errors" && name == "New" {
						name = "Errorf"
					}
					if id, ok := y.X.(*ast.Ident); ok && id.Name == "http" && name == "Error" && len(x.Args) == 3 {
						if s, ok := text(x.Args[1]); ok {
							found(s)
						}
					}
				}
				if len(x.Args) > 0 && (name == "say" || name == "word") {
					// One of several texts, chosen by a key.
					if at, ok := x.Args[0].(*ast.IndexExpr); ok {
						if list, ok := at.X.(*ast.CompositeLit); ok {
							last(list)
						}
					}
				}
				if len(x.Args) > 0 && saysTo[name] {
					if s, ok := text(x.Args[0]); ok {
						if name == "say" || name == "with" || name == "sayWith" {
							found(s)
						} else {
							format(s)
						}
					}
				}
				if name == "add" || name == "alter" || name == "require" {
					// Notes in the log of a sign-in.
					for _, a := range x.Args {
						if s, ok := text(a); ok && s != "" && s[0] >= 'A' && s[0] <= 'Z' {
							found(s)
						} else if sum, ok := a.(*ast.BinaryExpr); ok {
							if s, ok := text(sum.X); ok && s != "" && s[0] >= 'A' && s[0] <= 'Z' {
								found(strings.TrimSpace(s) + " {1}")
							}
						}
					}
				}
				if name == "portalStop" {
					for _, a := range x.Args {
						if s, ok := text(a); ok {
							found(s)
						}
					}
				}
			}
			return true
		})
	}
}

// TestFrameworkWords keeps the list of texts that applications can translate,
// and the Dutch that comes with the framework. BK_SAVE=1 writes the list anew.
func TestFrameworkWords(t *testing.T) {
	words := frameworkWords(t)
	path := "languages/texts.json"
	if os.Getenv("BK_SAVE") != "" {
		if e := os.WriteFile(path, wordFile(words), 0644); e != nil {
			t.Fatal(e)
		}
	}
	var kept []string
	raw, _ := os.ReadFile(path)
	json.Unmarshal(raw, &kept)
	for _, s := range words {
		if !slices.Contains(kept, s) {
			t.Errorf("languages/texts.json lacks %q. BK_SAVE=1 writes it again", s)
		}
	}
	for _, s := range kept {
		if !slices.Contains(words, s) {
			t.Errorf("languages/texts.json has %q, which nothing says", s)
		}
	}
	files, _ := fs.Glob(ownLanguages, "languages/??.json")
	for _, name := range files {
		own := map[string]string{}
		raw, _ := ownLanguages.ReadFile(name)
		if e := json.Unmarshal(raw, &own); e != nil {
			t.Fatal(e)
		}
		// Arabic leaves out what only a developer reads.
		partial := name == "languages/ar.json"
		for _, s := range words {
			if own[s] == "" && !partial {
				t.Errorf("%s lacks %q", name, s)
			}
		}
		if partial && len(own)*100 < len(words)*85 {
			t.Errorf("%s has %d of %d texts", name, len(own), len(words))
		}
		for s := range own {
			if !slices.Contains(words, withoutUse(s)) {
				t.Errorf("%s has %q, which nothing says", name, s)
			}
		}
	}
}
