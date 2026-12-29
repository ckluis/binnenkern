package binnenkern

import (
	"cmp"
	"net/url"
	"slices"
	"strings"
)

// What people type around the thing they look for.
var smallWords = strings.Fields("a about am an and are be by can could did do does for from get give have how i if in is it me my need of on or our please see should show tell that the their them then there these this to use want was we what when where which who why will with would you your")

// stem brings the forms of a word together, such as receive and received.
func stem(w string) string {
	for _, end := range []string{"ings", "ing", "ies", "ied", "ed", "es", "s", "e", "y"} {
		if cut, ok := strings.CutSuffix(w, end); ok && len(cut) > 2 {
			w = cut
			break
		}
	}
	// Twice the same letter is only there for the ending, as in planned.
	if n := len(w); n > 3 && w[n-1] == w[n-2] && w[n-1] != 's' && w[n-1] != 'l' {
		w = w[:n-1]
	}
	return w
}

func stems(s string) []string {
	var out []string
	for _, w := range strings.Fields(normalize(s)) {
		if w = stem(w); !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

// answer is one thing the caller can do or read, with the page it is on.
type answer struct {
	title, text, page, href string
	kind                    string
	name, words, more       []string
	score                   float64
}

// helpAnswers finds what a person can do about a question, best first. Without a
// question it lists everything by page, and says where each page begins. Only what the
// caller may do is here, and every link leads to a page they can open.
func (a *Engine) helpAnswers(q string) []Row {
	list := []answer{}
	place := func(x *answer, link string) {
		page, _, _ := strings.Cut(strings.TrimPrefix(link, "/"), "?")
		page, _, _ = strings.Cut(page, "/")
		if x.page == "" && page != "" && a.opens(page) {
			// Without a view that this role has not got, the whole list is the place.
			if u, e := url.Parse(link); e == nil && u.Path == "/"+page && !a.tells(page, u.Query().Get("scope")) {
				link = u.Path
			}
			x.page, x.href = page, link
		}
	}
	// A list that shows only the records an action fits on is the best start.
	lists := func(x *answer, route, scope string) {
		if route == "" {
			return
		}
		if scope != "" && slices.Contains(a.viewsOf(route), scope) {
			place(x, "/"+route+"?"+url.Values{"scope": {scope}}.Encode())
		}
		place(x, "/"+route)
	}
	links, told := map[string]string{}, map[string]bool{}
	for _, t := range a.config.Topics {
		links[t.Title+"\x00"+t.Tool] = t.Link
	}
	for i, t := range a.topics("") {
		if t.Clarify {
			continue
		}
		x := answer{title: t.Title, text: t.Answer, kind: "do", name: stems(t.Title), words: stems(strings.Join(t.Terms, " "))}
		if name, ok := strings.CutPrefix(t.Tool, "act_"); ok {
			d := a.config.Actions[name]
			told[name] = true
			x.more = stems(a.caption(d, name) + " " + d.Description)
			x.text = cmpOr(x.text, d.Description)
			place(&x, links[t.Title+"\x00"+t.Tool])
			lists(&x, d.Resource, d.Scope)
		} else {
			x.kind = "read"
			place(&x, links[t.Title+"\x00"+t.Tool])
			lists(&x, t.Resource, t.Scope)
		}
		// A translated title has its link under the original one.
		if x.page == "" && a.policy == nil && i < len(a.config.Topics) {
			place(&x, t.Link)
		}
		list = append(list, x)
	}
	// Advice about a page is for everyone who has that page.
	for _, t := range a.config.Topics {
		if a.policy == nil || t.Tool != "" || t.Resource != "" || t.Clarify {
			continue
		}
		x := answer{title: t.Title, text: cmpOr(t.ScopedAnswer, t.Answer), kind: "do", name: stems(t.Title), words: stems(strings.Join(t.Terms, " "))}
		if place(&x, t.Link); x.page != "" {
			list = append(list, x)
		}
	}
	for _, op := range a.describe(a.policy == nil) {
		name := argString(op, "name")
		if op["kind"] != "action" || told[name] {
			continue
		}
		d := a.config.Actions[name]
		x := answer{title: a.caption(d, name), text: d.Description, kind: "do", name: stems(a.caption(d, name)), words: stems(name), more: stems(d.Description)}
		lists(&x, d.Resource, d.Scope)
		list = append(list, x)
	}
	for _, r := range a.model {
		x := answer{title: r.plural(), kind: "page", name: stems(r.plural() + " " + r.noun())}
		place(&x, "/"+r.Route)
		if x.page != "" {
			list = append(list, x)
		}
	}
	asked := slices.DeleteFunc(strings.Fields(normalize(q)), func(w string) bool { return slices.Contains(smallWords, w) })
	if len(asked) > 0 {
		list = best(list, asked, normalize(q))
		// Someone who asks about a word on a form gets what it means, and where.
		if len(list) < 3 {
			seen := []answer{}
			for _, r := range a.model {
				page := cmpOr(a.config.Lines[r.Route].Parent, r.Route)
				if !a.opens(page) {
					continue
				}
				for _, f := range r.Fields {
					if f.Key == "id" || f.Key == "version" || f.Managed || slices.ContainsFunc(seen, func(x answer) bool { return x.title == f.Label }) {
						continue
					}
					seen = append(seen, answer{title: f.Label, text: f.Description, kind: "field", page: page, href: "/" + page, name: stems(f.Label)})
				}
			}
			found := best(seen, asked, normalize(q))
			list = append(list, found[:min(len(found), 4-len(list))]...)
		}
	} else {
		list = slices.DeleteFunc(list, func(x answer) bool { return x.kind == "page" || x.page == "" })
		slices.SortStableFunc(list, func(x, y answer) int { return strings.Compare(x.page, y.page) })
	}
	out := []Row{}
	for i, x := range list {
		out = append(out, Row{"title": x.title, "text": x.text, "page": x.page, "href": x.href, "kind": x.kind,
			"first": i == 0 || x.page != list[i-1].page, "last": i == len(list)-1 || x.page != list[i+1].page})
	}
	return out
}

// best keeps the answers that say most of what was asked. A word in a title
// counts more than one in an explanation, and a rare word more than a common one.
func best(list []answer, asked []string, whole string) []answer {
	asked = slices.Clone(asked)
	for i := range asked {
		asked[i] = stem(asked[i])
	}
	near := func(words []string, w string) bool {
		return slices.ContainsFunc(words, func(x string) bool {
			return x == w || len(w) > 3 && strings.HasPrefix(x, w) || len(x) > 4 && strings.HasPrefix(w, x)
		})
	}
	rare := map[string]float64{}
	for _, w := range asked {
		n := 1.0
		for _, x := range list {
			if near(x.name, w) || near(x.words, w) {
				n++
			}
		}
		rare[w] = 1 + 4/n
	}
	most := 0.0
	for i := range list {
		x := &list[i]
		found := 0
		for _, w := range asked {
			weight := 0.0
			switch {
			case near(x.name, w):
				weight = 4
			case near(x.words, w):
				weight = 3
			case near(x.more, w):
				weight = 1
			}
			if weight > 0 {
				found++
			}
			x.score += weight * rare[w]
		}
		if found*2 < len(asked) {
			x.score = 0
		}
		if normalize(x.title) == whole {
			x.score *= 2
		}
		// With the same words, the shorter title is closer to the question.
		x.score -= x.score * float64(min(len(x.name), 10)) / 100
		if x.kind == "page" {
			x.score *= .95
		}
		most = max(most, x.score)
	}
	list = slices.DeleteFunc(list, func(x answer) bool { return x.score <= 0 || x.score < most/2.5 })
	slices.SortStableFunc(list, func(x, y answer) int { return cmp.Compare(y.score, x.score) })
	return list[:min(len(list), 8)]
}
