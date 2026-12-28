package binnenkern

import "testing"

func TestLinkThatIsCopiedComesSecond(t *testing.T) {
	a := &Engine{model: []Resource{
		{Route: "both", Fields: []Field{{Name: "copy", Ref: "people", Follows: "x.y"}, {Name: "own", Ref: "people"}}},
		{Route: "copied", Fields: []Field{{Name: "copy", Ref: "people", Follows: "x.y"}}},
		{Route: "two", Fields: []Field{{Name: "one", Ref: "people"}, {Name: "other", Ref: "people"}}},
	}}
	for route, want := range map[string]string{"both": "own", "copied": "copy", "two": "", "none": ""} {
		got := ""
		if f := a.linkTo(route, "people"); f != nil {
			got = f.Name
		}
		if got != want {
			t.Errorf("%s: %q, wanted %q", route, got, want)
		}
	}
}
