package binnenkern

import (
	_ "embed"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// Somebody who writes down a customer, a supplier or an applicant sees at once
// when there is one like it already. Lists that can be merged say with Merges
// what gives two records away, and others say so here.

// Lookalike says by what a new record looks like one that is there.
type Lookalike struct {
	// Alike and Typos mean the same as in Merge.
	Alike [][]string
	Typos []string `json:"Typos,omitempty"`
}

const (
	shownAlike  = 5
	lookedAlike = 300 // records of a long list that are compared
)

//go:embed lookalikes.js
var lookalikesJS string

func (a *Engine) checkLookalikes() error {
	for route, c := range a.config.Lookalikes {
		r := a.resource(route)
		if _, both := a.config.Merges[route]; r == nil || both || a.isLine(route) || slices.Contains(a.internal(), route) || len(c.Alike) == 0 {
			return fmt.Errorf("new records of %s cannot be compared with others", route)
		}
		if e := c.check(r); e != nil {
			return fmt.Errorf("comparing new records of %s: %w", route, e)
		}
	}
	return nil
}

func (c Lookalike) check(r *Resource) error {
	for _, set := range c.Alike {
		if len(set) == 0 {
			return fmt.Errorf("it needs fields that are alike")
		}
		for _, name := range set {
			if f := r.field(name); f == nil || f.Private || f.Many != "" || f.Formula != "" {
				return fmt.Errorf("it cannot compare %s", name)
			}
		}
	}
	for _, name := range c.Typos {
		if f := r.field(name); f == nil || f.kind() != "text" || !slices.ContainsFunc(c.Alike, func(set []string) bool { return slices.Contains(set, name) }) {
			return fmt.Errorf("it cannot allow for typing errors in %s", name)
		}
	}
	return nil
}

// lookalike is what a list compares by.
func (a *Engine) lookalike(route string) Lookalike {
	if m, ok := a.config.Merges[route]; ok {
		return Lookalike{m.Alike, m.Typos}
	}
	return a.config.Lookalikes[route]
}

// alikeBy names the fields that a form has to send to hear of records like the
// one in it. It is empty when the reader does not write such records.
func (a *Engine) alikeBy(route string, id any) string {
	r, at := a.resource(route), idIn(id)
	if r == nil || a.actor.Support != nil || !a.mayWrite(route, at > 0, a.policy == nil) {
		return ""
	}
	var out []string
	for _, set := range a.lookalike(route).Alike {
		for _, name := range set {
			if f := r.field(name); f != nil && !a.masks(*f) && !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	return strings.Join(out, " ")
}

// lookalikes lists the records this person sees that are probably what they
// are writing down, the surest first.
func (v *view) lookalikes(route string, at int, in Row) []Row {
	r := v.a.resource(route)
	x := Row{}
	for name := range strings.FieldsSeq(v.a.alikeBy(route, at)) {
		f := r.field(name)
		switch value := in[name].(type) {
		case string:
			if value = strings.TrimSpace(value); len(value) > 2000 || value == "" {
				continue
			}
			if x[f.Key] = value; f.Ref != "" {
				x[f.Key] = float64(parseID(value))
			}
		case float64, bool:
			x[f.Key] = value
		}
	}
	mine := v.a.likeness(*r, x)
	if len(mine) == 0 {
		return []Row{}
	}
	apart, merges := v.a.main().state.Apart, v.a.mayMerge(route, v.a.policy == nil)
	type match struct {
		row  Row
		sure int
	}
	var found []match
	near := v.a.nearBy(r, x)
	for _, y := range v.couldBe(r, x) {
		if !near(y) {
			continue
		}
		id := num(y["id"])
		if id == at || at > 0 && apart[pairKey(route, at, id)] {
			continue
		}
		var why []string
		sure := 0
		for i, set := range v.a.lookalike(route).Alike {
			begin := strconv.Itoa(i) + "|"
			if !slices.ContainsFunc(v.a.likeness(*r, y), func(k string) bool {
				_, ok := slices.BinarySearch(mine, k)
				return ok && strings.HasPrefix(k, begin)
			}) {
				continue
			}
			exact := true
			for _, name := range set {
				f := r.field(name)
				exact = exact && core(plain(x[f.Key])) == core(plain(y[f.Key]))
				if f.Ref == "" && !slices.Contains(why, f.Label) {
					why = append(why, f.Label)
				}
			}
			if sure++; exact {
				sure += 10
			}
		}
		if sure > 0 {
			out := Row{"id": id, "number": numberOf(r, id), "title": v.a.readTitle(*r, y), "why": strings.Join(why, ", "), "href": fmt.Sprintf("/%s/%d", route, id), "merge": ""}
			if merges && at > 0 {
				out["merge"] = fmt.Sprintf("/merge?resource=%s&keep=%d&other=%d", route, id, at)
			}
			found = append(found, match{out, sure})
		}
	}
	slices.SortStableFunc(found, func(x, y match) int { return y.sure - x.sure })
	out := []Row{}
	for _, m := range found[:min(len(found), shownAlike)] {
		out = append(out, m.row)
	}
	return out
}

// nearBy tells quickly that a record cannot look like x, because its texts are
// longer or shorter by more than a letter.
func (a *Engine) nearBy(r *Resource, x Row) func(Row) bool {
	type text struct {
		key  string
		size int
	}
	var sets [][]text
	for _, set := range a.lookalike(r.Route).Alike {
		var texts []text
		for _, name := range set {
			if f := r.field(name); f != nil && f.kind() == "text" {
				texts = append(texts, text{f.Key, len([]rune(core(plain(x[f.Key]))))})
			}
		}
		sets = append(sets, texts)
	}
	return func(y Row) bool {
		return slices.ContainsFunc(sets, func(set []text) bool {
			return !slices.ContainsFunc(set, func(t text) bool {
				n := len([]rune(core(plain(y[t.key])))) - t.size
				return n < -1 || n > 1
			})
		})
	}
}

// couldBe are the records worth comparing with what somebody writes. A long
// list stays in PostgreSQL, which finds the ones that have a word of it.
func (v *view) couldBe(r *Resource, x Row) []Row {
	rows := v.a.maybeTwins(r, x, true)
	if v.a.main().state.distant(r.Route) == nil {
		return rows
	}
	seen := map[int]bool{}
	for _, y := range rows {
		seen[num(y["id"])] = true
	}
	for _, set := range v.a.lookalike(r.Route).Alike {
		for _, name := range set {
			f := r.field(name)
			if f == nil || f.kind() != "text" {
				continue
			}
			text, _ := x[f.Key].(string)
			words := []string{strings.ToLower(text)} // an address is one word
			if !strings.Contains(text, "@") {
				words = slices.DeleteFunc(strings.Fields(normalize(text)), func(w string) bool { return slices.Contains(legalForms, w) })
			}
			words = words[:min(len(words), 8)]
			longest := ""
			for _, word := range words {
				if len([]rune(word)) > len([]rune(longest)) {
					longest = word
				}
			}
			all, ok := v.listOf(r.Route).(*list)
			if !ok || len([]rune(longest)) < 3 {
				continue
			}
			take := func(words []string) (n int) {
				l := all
				for _, word := range words {
					if l = l.found(word); l == nil {
						return 0
					}
				}
				for _, y := range l.newest(lookedAlike) {
					n++
					if id := num(y["id"]); !seen[id] {
						if y = v.a.state.find(r.Route, id); y != nil {
							seen[id] = true
							rows = append(rows, y)
						}
					}
				}
				return n
			}
			// The longest word says most when one of them has a typing error.
			if take(words) == 0 && len(words) > 1 {
				take([]string{longest})
			}
		}
	}
	return rows
}

// alikeHTTP answers a form while somebody fills it in. What they typed travels
// in the body, so that it stays out of addresses and logs.
func (a *Engine) alikeHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	route, ok := strings.CutPrefix(r.URL.Path, "/api/alike/")
	if !ok || r.Method != "POST" || !editor && a.policy == nil {
		return false
	}
	in, e := parse(r)
	if e != nil {
		result(w, nil, e)
		return true
	}
	id := num(in["id"])
	if a.alikeBy(route, id) == "" || id > 0 && !a.reads(route, id) {
		result(w, nil, missing)
		return true
	}
	values, _ := in["values"].(map[string]any)
	w.Header().Set("Cache-Control", "no-store")
	reply(w, Row{"found": (&view{a: a, path: "/" + route, cache: map[string][]Row{}}).lookalikes(route, id, values)})
	return true
}
