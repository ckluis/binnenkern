package binnenkern

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Two people who write in the same paragraph both start from a text and end
// with another one. merged brings the two together word by word. It keeps every
// word that either of them added. merge.js does the same under the caret, so a
// change here needs the same change there, and tests/merge.test.mjs runs both
// on the same cases.

var wordParts = regexp.MustCompile(`[\p{L}\p{N}]+|\s|[^\p{L}\p{N}\s]`)

// hunk replaces the words of the old text from from up to to.
type hunk struct {
	from, to int
	words    []string
}

const mostCompared = 4000000

// hunks says how one list of words became another.
func hunks(old, now []string) []hunk {
	start := 0
	for start < len(old) && start < len(now) && old[start] == now[start] {
		start++
	}
	end := 0
	for end < len(old)-start && end < len(now)-start && old[len(old)-1-end] == now[len(now)-1-end] {
		end++
	}
	a, b := old[start:len(old)-end], now[start:len(now)-end]
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	if len(a) == 0 || len(b) == 0 || len(a)*len(b) > mostCompared {
		return []hunk{{start, start + len(a), b}}
	}
	// same[i][j] is how many words the rest of both have in common.
	wide := len(b) + 1
	same := make([]int32, (len(a)+1)*wide)
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				same[i*wide+j] = same[(i+1)*wide+j+1] + 1
			} else {
				same[i*wide+j] = max(same[(i+1)*wide+j], same[i*wide+j+1])
			}
		}
	}
	var out []hunk
	for i, j := 0, 0; i < len(a) || j < len(b); {
		if i < len(a) && j < len(b) && a[i] == b[j] {
			i, j = i+1, j+1
			continue
		}
		x := hunk{from: start + i}
		at := j
		for (i < len(a) || j < len(b)) && !(i < len(a) && j < len(b) && a[i] == b[j]) {
			if j == len(b) || i < len(a) && same[(i+1)*wide+j] >= same[i*wide+j+1] {
				i++
			} else {
				j++
			}
		}
		x.to, x.words = start+i, b[at:j]
		out = append(out, x)
	}
	return out
}

// merged is what two people made of the same text. The words of theirs come
// first where both wrote at the same place.
func merged(base, theirs, mine string) string {
	switch {
	case theirs == base || theirs == mine:
		return mine
	case mine == base:
		return theirs
	}
	old := wordParts.FindAllString(base, -1)
	left, right := hunks(old, wordParts.FindAllString(theirs, -1)), hunks(old, wordParts.FindAllString(mine, -1))
	var out []string
	at := 0
	for len(left) > 0 || len(right) > 0 {
		from := len(old)
		if len(left) > 0 {
			from = left[0].from
		}
		if len(right) > 0 {
			from = min(from, right[0].from)
		}
		out = append(out, old[at:from]...)
		// Changes that touch the same words belong together.
		to, l, r := from, 0, 0
		for grown := true; grown; {
			grown = false
			for l < len(left) && (left[l].from < to || left[l].from == from) {
				to, l, grown = max(to, left[l].to), l+1, true
			}
			for r < len(right) && (right[r].from < to || right[r].from == from) {
				to, r, grown = max(to, right[r].to), r+1, true
			}
		}
		x, y := applied(old, left[:l], from, to), applied(old, right[:r], from, to)
		switch {
		case l == 0 || slices.Equal(x, y):
			out = append(out, y...)
		case r == 0:
			out = append(out, x...)
		case len(x) == 0:
			// What one of them took away stays away, but not what the other added.
			out = append(out, added(right[:r])...)
		case len(y) == 0:
			out = append(out, added(left[:l])...)
		default:
			out = append(out, both(old[from:to], x, y)...)
		}
		at, left, right = to, left[l:], right[r:]
	}
	return strings.Join(append(out, old[at:]...), "")
}

func added(changes []hunk) (out []string) {
	for _, x := range changes {
		out = append(out, x.words...)
	}
	return out
}
func applied(old []string, changes []hunk, from, to int) []string {
	var out []string
	for _, x := range changes {
		out = append(append(out, old[from:x.from]...), x.words...)
		from = x.to
	}
	return append(out, old[from:to]...)
}

// both keeps what two people put in the place of the same words.
func both(old, x, y []string) []string {
	// One of them may only have added to what was there.
	if len(old) > 0 {
		if n := len(old); len(x) >= n && slices.Equal(x[:n], old) {
			return append(slices.Clone(y), x[n:]...)
		} else if len(y) >= n && slices.Equal(y[:n], old) {
			return append(slices.Clone(x), y[n:]...)
		}
	}
	last, _ := utf8.DecodeLastRuneInString(x[len(x)-1])
	first, _ := utf8.DecodeRuneInString(y[0])
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	out := slices.Clone(x)
	if word(last) && word(first) {
		out = append(out, " ")
	}
	return append(out, y...)
}
