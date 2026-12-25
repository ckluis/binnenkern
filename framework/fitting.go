package binnenkern

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// fitting finds the records whose text answers a question, such as the articles
// that help with an issue. Words that few of them use count most, and a word in
// the title counts three times. It reads what the caller can read, and of a list
// that publishes its texts only what was published. A scope narrows the list.
func (v *view) fitting(route, question string, most int, scope ...string) []Row {
	a, d := v.a, v.a.scribe()
	r := a.resource(route)
	if d == nil || r == nil || most < 1 {
		return nil
	}
	on, ok := d.On[route]
	if !ok || len(keyWords(question)) == 0 {
		return nil
	}
	var rows []Row
	var texts []answering
	for _, x := range v.scope(v.rows(route), route, strings.Join(scope, "")) {
		id := num(x[r.prefix()+"_id"])
		if !a.hasText(route, id) {
			continue
		}
		about, full := joinRecord(route, id), d.full.state.find(route, id)
		var leaves []leaf
		if on.Live != "" {
			if _, leaves = d.edition(&d.full.state, about, num(full[d.full.resource(route).field(on.Live).Key])); leaves == nil {
				continue
			}
		} else {
			leaves = d.leaves(d.of(&d.full.state, about))
		}
		var words strings.Builder
		for _, y := range leaves {
			if y.Kind != "file" {
				words.WriteString(plainText(spoken(y.Kind, y.Text)) + "\n")
			}
		}
		rows, texts = append(rows, x), append(texts, answering{a.recordTitle(*r, a.state.find(route, id)), words.String()})
	}
	var out []Row
	for _, i := range answersTo(question, texts, most) {
		out = append(out, rows[i])
	}
	return out
}

// answering is a text that may answer a question.
type answering struct{ title, text string }

// answersTo gives the places of the texts that answer a question, the best
// first.
func answersTo(question string, texts []answering, most int) []int {
	words := keyWords(question)
	if len(words) == 0 {
		return nil
	}
	type found struct {
		at          int
		title, text map[string]bool
		score       float64
		hits        int
	}
	var list []found
	uses := map[string]int{}
	for i, x := range texts {
		one := found{at: i, title: keyWords(x.title), text: keyWords(x.text)}
		for w := range words {
			if one.title[w] || one.text[w] {
				uses[w]++
			}
		}
		list = append(list, one)
	}
	for i := range list {
		x := &list[i]
		for _, w := range sortedKeys(words) {
			rare := math.Log(1 + float64(len(list))/float64(max(uses[w], 1)))
			if x.title[w] {
				x.score, x.hits = x.score+3*rare, x.hits+2
			} else if x.text[w] {
				x.score, x.hits = x.score+rare, x.hits+1
			}
		}
	}
	// One word somewhere in a text says little.
	list = slices.DeleteFunc(list, func(x found) bool { return x.hits < 2 })
	slices.SortStableFunc(list, func(x, y found) int { return cmp.Compare(y.score, x.score) })
	var out []int
	for _, x := range list[:min(most, len(list))] {
		// Far behind the best answer is no answer.
		if x.score < list[0].score/3 {
			break
		}
		out = append(out, x.at)
	}
	return out
}

// keyWords are the words of a text that say something, without the s of a plural.
func keyWords(text string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if utf8.RuneCountInString(w) > 3 && !idle[w] {
			out[strings.TrimSuffix(w, "s")] = true
		}
	}
	return out
}

var idle = func() map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields("about after again also another anyone back because been before being cannot could does doing done down each else even every from have having hello here into just last like made make many more most much must need never only other over please same shall should since some such than thank thanks that their them then there these they this those through under until very want were what when where which while will with without would your") {
		out[w] = true
	}
	return out
}()
