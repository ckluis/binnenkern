package binnenkern

import (
	"encoding/json"
	"math/rand"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestMerged(t *testing.T) {
	b, e := os.ReadFile("testdata/merge.json")
	if e != nil {
		t.Fatal(e)
	}
	var cases [][4]string
	if e = json.Unmarshal(b, &cases); e != nil {
		t.Fatal(e)
	}
	for _, x := range cases {
		if got := merged(x[0], x[1], x[2]); got != x[3] {
			t.Errorf("%q with %q and %q gives %q, want %q", x[0], x[1], x[2], got, x[3])
		}
	}
	// Whatever two people do, each word that one of them added is still there.
	r := rand.New(rand.NewSource(1))
	base := strings.Fields("a b c d e f g h")
	for i := 0; i < 3000; i++ {
		var added []string
		change := func(who string) string {
			words := slices.Clone(base)
			for k := 0; k < 3; k++ {
				at := r.Intn(len(words))
				switch new := who + string(rune('0'+k)); r.Intn(3) {
				case 0:
					words = slices.Insert(words, at, new)
					added = append(added, new)
				case 1:
					if !slices.Contains(added, words[at]) {
						words[at] = new
						added = append(added, new)
					}
				default:
					if len(words) > 1 && !slices.Contains(added, words[at]) {
						words = slices.Delete(words, at, at+1)
					}
				}
			}
			return strings.Join(words, " ")
		}
		x, y := change("x"), change("y")
		got := merged(strings.Join(base, " "), x, y)
		for _, word := range added {
			if !strings.Contains(got, word) {
				t.Fatalf("%q and %q lost %q: %q", x, y, word, got)
			}
		}
	}
}
