package binnenkern

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
)

// API lists what programs can ask of this application and what they get back,
// one fact per line and in a fixed order. Saved next to the application, the
// list shows which change would break a program that somebody else wrote.
//
// The facts come from the descriptions in /openapi.json and in the tools of
// /mcp, as an administrator sees them. What each role may use of it is in Rights.
func (a *Engine) API() []string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	b := a.as(Identity{Login: "api", User: max(1, a.config.DefaultUser), Role: "admin"})
	l := &apiList{facts: map[string]bool{}}
	doc := jsonRow(b.openapi(true))
	schemas := doc["components"].(object)["schemas"].(object)
	for route, x := range schemas {
		l.answer("record "+route, "", x.(object))
	}
	for path, x := range doc["paths"].(object) {
		verbs := x.(object)
		shared, _ := verbs["parameters"].([]any)
		for verb, x := range verbs {
			op, ok := x.(object)
			if !ok {
				continue
			}
			at := strings.ToUpper(verb) + " " + path
			l.say(at, "exists")
			if op["deprecated"] == true {
				l.say(at, "retires", "itself")
			}
			own, _ := op["parameters"].([]any)
			for _, p := range slices.Concat(shared, own) {
				p := p.(object)
				if p["in"] != "query" {
					continue
				}
				name := "?" + p["name"].(string)
				s, _ := p["schema"].(object)
				l.input(at, name, s)
				if p["required"] == true {
					l.say(at, "needs", name)
				}
			}
			if s := bodyOf(op["requestBody"]); s != nil {
				l.input(at, "", s)
			}
			if done, ok := op["responses"].(object)["200"].(object); ok {
				if s := bodyOf(done); s != nil {
					many := ""
					if items, ok := s["items"].(object); ok {
						many, s = "list of ", items
					}
					if ref, ok := s["$ref"].(string); ok {
						l.say(at, "answers with", many+"record "+ref[strings.LastIndexByte(ref, '/')+1:])
					}
				}
			}
		}
	}
	for name, d := range b.config.Reports {
		at := "GET /api/reports/" + name
		for k := range d.Metrics {
			l.say(at, "gives", "metrics."+k, "as number")
		}
		for k, c := range d.Collections {
			k = "collections." + k
			l.say(at, "gives", k, "as object")
			said := map[string]bool{"items": c.Items, "total": c.Sum != "", "weighted": c.Weight != "", "less": c.Less != "", "balances": len(c.NetBy) > 0}
			for part, there := range said {
				if there {
					l.say(at, "gives", k+"."+part, "as value")
				}
			}
			for _, group := range c.Groups {
				l.say(at, "gives", k+".groups."+group, "as array")
				if b.retired("field:" + lastName(group)) {
					l.say(at, "retires", k+".groups."+group)
				}
			}
		}
	}
	mirrored, going := map[string]bool{}, map[string]bool{}
	for _, r := range b.model {
		for _, verb := range []string{"list_", "get_", "create_", "update_"} {
			mirrored[verb+r.Route] = true
		}
	}
	for _, x := range b.describe(true) {
		tool := x["tool"].(string)
		mirrored[tool], going[tool] = true, b.retired(x["kind"].(string)+":"+x["name"].(string))
	}
	for _, t := range b.tools(true) {
		t := jsonRow(t)
		at := "tool " + t["name"].(string)
		l.say(at, "exists")
		if going[t["name"].(string)] {
			l.say(at, "retires", "itself")
		}
		// A tool for a list or an action takes what the address for it takes.
		if !mirrored[t["name"].(string)] {
			l.input(at, "", t["inputSchema"].(object))
		}
	}
	return slices.Sorted(maps.Keys(l.facts))
}

// APIChanges is what is different from a saved list.
type APIChanges struct {
	// Breaks are changes that a program written for the saved list can trip over.
	Breaks []string
	// Retired is what went after a steward marked it deprecated in that list.
	Retired []string
	// Added is new and leaves every such program right, and so are rules that
	// ask for less than before.
	Added []string
}

// CompareAPI tells what changed since a list was saved.
func (a *Engine) CompareAPI(saved io.Reader) (APIChanges, error) {
	var out APIChanges
	before, e := savedLines(saved)
	if e != nil {
		return out, e
	}
	return compareAPI(before, a.API())
}

// savedLines reads a saved list, without its notes.
func savedLines(saved io.Reader) ([]string, error) {
	var out []string
	lines := bufio.NewScanner(saved)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		if text := strings.TrimSpace(lines.Text()); text != "" && !strings.HasPrefix(text, "#") {
			out = append(out, text)
		}
	}
	return out, lines.Err()
}

type apiList struct{ facts map[string]bool }

// say writes a fact as "at: verb rest".
func (l *apiList) say(at string, words ...string) {
	l.facts[at+": "+strings.Join(words, " ")] = true
}

func jsonRow(x any) object {
	var out object
	if e := json.Unmarshal(encode(x), &out); e != nil {
		panic(e)
	}
	return out
}

func bodyOf(x any) object {
	body, _ := x.(object)
	content, _ := body["content"].(object)
	kind, _ := content["application/json"].(object)
	s, _ := kind["schema"].(object)
	return s
}

// apiKind reads the type of a value, and whether it can be empty.
func apiKind(s object) (string, bool) {
	kind, empty := "value", false
	switch x := s["type"].(type) {
	case string:
		kind = x
	case []any:
		for _, x := range x {
			if x == "null" {
				empty = true
			} else {
				kind = fmt.Sprint(x)
			}
		}
	}
	if s["format"] == "date" {
		kind = "date"
	}
	return kind, empty
}

func required(s object) []string {
	var out []string
	list, _ := s["required"].([]any)
	for _, x := range list {
		out = append(out, x.(string))
	}
	return out
}

func apiPath(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

// apiLimits are the rules that a value from outside has to keep.
var apiLimits = []string{"minimum", "maximum", "multipleOf", "pattern", "minLength", "maxLength", "minItems", "maxItems", "maxProperties"}

// input lists what a program may send, and what it has to.
func (l *apiList) input(at, path string, s object) {
	if s == nil {
		return
	}
	if path != "" {
		kind, empty := apiKind(s)
		l.say(at, "takes", path, "as", kind)
		if empty {
			l.say(at, "takes", path, "empty")
		}
		if s["deprecated"] == true {
			l.say(at, "retires", path)
		}
		if list, ok := s["enum"].([]any); ok {
			l.say(at, "limits", path, "to a choice")
			for _, x := range list {
				l.say(at, "takes", path, "with", string(encode(x)))
			}
		}
		for _, rule := range apiLimits {
			if x := s[rule]; x != nil && !(strings.HasPrefix(rule, "min") && rule != "minimum" && x == 0.0) {
				l.say(at, "limits", path, "by", rule, string(encode(x)))
			}
		}
	}
	// Bodies with several shapes are few, and any change of those counts.
	for _, k := range []string{"oneOf", "anyOf"} {
		if s[k] != nil {
			l.say(at, "limits", apiPath(path, k), "to", string(encode(withoutWords(s[k]))))
		}
	}
	for _, name := range required(s) {
		l.say(at, "needs", apiPath(path, name))
	}
	props, _ := s["properties"].(object)
	for name, x := range props {
		l.input(at, apiPath(path, name), x.(object))
	}
	if items, ok := s["items"].(object); ok {
		l.input(at, path+"[]", items)
	}
}

// answer lists what a program gets.
func (l *apiList) answer(at, path string, s object) {
	if path != "" {
		kind, empty := apiKind(s)
		l.say(at, "gives", path, "as", kind)
		if empty {
			l.say(at, "leaves", path, "empty")
		}
		if s["deprecated"] == true {
			l.say(at, "retires", path)
		}
	}
	props, _ := s["properties"].(object)
	for name, x := range props {
		l.answer(at, apiPath(path, name), x.(object))
	}
	if items, ok := s["items"].(object); ok {
		l.answer(at, path+"[]", items)
	}
}

func withoutWords(x any) any {
	switch x := x.(type) {
	case object:
		out := object{}
		for k, v := range x {
			// A field can be called title as well, and then it holds an object.
			if _, text := v.(string); !text || k != "description" && k != "title" {
				out[k] = withoutWords(v)
			}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, v := range x {
			out[i] = withoutWords(v)
		}
		return out
	}
	return x
}

// lastName is the last name of a path, such as orl_qty in order_lines[].orl_qty.
func lastName(path string) string {
	path = path[strings.LastIndexByte(path, ' ')+1:]
	return strings.TrimSuffix(path[strings.LastIndexByte(path, '.')+1:], "[]")
}

type apiFact struct{ at, verb, name, rest string }

func readFact(line string) (apiFact, error) {
	at, said, ok := strings.Cut(line, ": ")
	f := apiFact{at: at}
	if f.verb, f.name, _ = strings.Cut(said, " "); f.verb != "answers" {
		f.name, f.rest, _ = strings.Cut(f.name, " ")
	}
	if !ok || !slices.Contains([]string{"exists", "retires", "takes", "needs", "limits", "gives", "leaves", "answers"}, f.verb) {
		return f, fmt.Errorf("not a line of an API list: %.80s", line)
	}
	return f, nil
}

func compareAPI(before, after []string) (APIChanges, error) {
	var out APIChanges
	old, now := map[string]bool{}, map[string]bool{}
	oldRules := map[string]string{}
	for _, line := range before {
		f, e := readFact(line)
		if e != nil {
			return out, e
		}
		old[line] = true
		if rule, value, ok := numberRule(f); ok {
			oldRules[rule] = value
		}
	}
	for _, line := range after {
		now[line] = true
	}
	// known tells whether a list had an operation, or a name of one.
	names := func(lines []string) map[string]bool {
		out := map[string]bool{}
		for _, line := range lines {
			f, _ := readFact(line)
			if f.verb == "exists" {
				out[f.at] = true
			}
			if f.verb == "takes" || f.verb == "gives" {
				out[f.at+": "+f.name] = true
			}
			if f.verb == "gives" && strings.HasPrefix(f.at, "record ") {
				out[f.at] = true
			}
		}
		return out
	}
	was, is := names(before), names(after)
	if !slices.ContainsFunc(before, func(line string) bool { return strings.HasSuffix(line, ": exists") }) {
		return out, fmt.Errorf("the saved list is empty")
	}
	// The whole that a name is a part of.
	above := func(f apiFact) string {
		if i := strings.LastIndexByte(f.name, '.'); i > 0 {
			return f.at + ": " + f.name[:i]
		}
		return f.at
	}
	// Every field that is still somewhere in the list, by its own name.
	still := map[string]bool{}
	for name := range is {
		still[lastName(name)] = true
	}
	// announced tells whether a line is about something that a steward marked
	// deprecated and that is gone now. What stays has to keep working.
	announced := func(f apiFact) bool {
		if old[f.at+": retires itself"] && !is[f.at] {
			return true
		}
		for name := f.name; name != ""; {
			if old[f.at+": retires "+name] {
				return !still[lastName(name)]
			}
			i := strings.LastIndexByte(name, '.')
			name = name[:max(i, 0)]
		}
		// Saving a record can run an action in the same step.
		if f.name != "?then" {
			return false
		}
		going := func(action string) bool {
			at := "POST /api/actions/" + strings.Trim(action, `"`)
			return old[at+": retires itself"] && !is[at]
		}
		if action, one := strings.CutPrefix(f.rest, "with "); one {
			return going(action)
		}
		for line := range old {
			if action, ok := strings.CutPrefix(line, f.at+": takes ?then with "); ok && !going(action) {
				return false
			}
		}
		return !is[f.at+": ?then"]
	}
	for _, line := range before {
		if now[line] {
			continue
		}
		f, _ := readFact(line)
		hurts := false
		switch f.verb {
		case "exists", "answers":
			hurts = true
		case "takes":
			hurts = true
			switch {
			case strings.HasPrefix(f.rest, "with "):
				// Without the choice every value is right.
				hurts = now[f.at+": limits "+f.name+" to a choice"] || !is[f.at+": "+f.name]
			case f.rest == "as integer":
				hurts = !now[f.at+": takes "+f.name+" as number"]
			case f.rest == "as date":
				hurts = !now[f.at+": takes "+f.name+" as string"]
			}
		case "gives":
			hurts = !(f.rest == "as number" && now[f.at+": gives "+f.name+" as integer"])
		}
		switch {
		case !hurts:
		case announced(f):
			out.Retired = append(out.Retired, line)
		case f.verb != "exists" && was[f.at] && !is[f.at]:
			// The line about the whole says it already.
			if strings.HasPrefix(f.at, "record ") {
				out.Breaks = append(out.Breaks, "gone: "+line)
			}
		default:
			out.Breaks = append(out.Breaks, "gone: "+line)
		}
	}
	for _, line := range after {
		if old[line] {
			continue
		}
		f, e := readFact(line)
		if e != nil {
			return out, e
		}
		hurts := false
		switch f.verb {
		case "needs":
			hurts = was[above(f)]
		case "leaves":
			hurts = was[f.at+": "+f.name]
		case "limits":
			hurts = was[f.at+": "+f.name] || !was[f.at+": "+f.name] && strings.HasPrefix(f.rest, "to ") && f.rest != "to a choice" && was[f.at]
			if rule, value, ok := numberRule(f); ok && hurts {
				if before, had := oldRules[rule]; had {
					hurts = !looser(rule, before, value)
				}
			}
		}
		if hurts {
			out.Breaks = append(out.Breaks, "new: "+line)
		} else {
			out.Added = append(out.Added, line)
		}
	}
	return out, nil
}

// numberRule reads a rule with a number, such as the longest text.
func numberRule(f apiFact) (rule, value string, ok bool) {
	if f.verb != "limits" || !strings.HasPrefix(f.rest, "by m") {
		return
	}
	kind, value, ok := strings.Cut(strings.TrimPrefix(f.rest, "by "), " ")
	return f.at + ": " + f.name + " " + kind, value, ok
}

// looser tells whether everything that kept the old rule keeps the new one.
func looser(rule, before, after string) bool {
	x, e := strconv.ParseFloat(before, 64)
	y, e2 := strconv.ParseFloat(after, 64)
	if e != nil || e2 != nil {
		return false
	}
	kind := rule[strings.LastIndexByte(rule, ' ')+1:]
	if strings.HasPrefix(kind, "max") {
		return y >= x
	}
	if kind == "multipleOf" {
		// Whatever came in steps of 5 also comes in steps of 1.
		steps := x / y
		return y > 0 && math.Abs(steps-math.Round(steps)) < 1e-9
	}
	return strings.HasPrefix(kind, "min") && y <= x
}
