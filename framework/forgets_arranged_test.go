package binnenkern

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestSignsOfAnAddress(t *testing.T) {
	for text, want := range map[string]string{
		"Zoe+Lamb": "Zoe Lamb", "Zoe%20Lamb": "Zoe Lamb", "q=%5AOE%20lamb%2C": "q=ZOE lamb,", "Zo%C3%AB": "Zoë", "100%": "100%", "100%2": "100%2", "5%zz+6": "5%zz 6", "%%20": "% ", "%41": "A", "": "", "plain": "plain",
	} {
		if got := looseUnescape(text); got != want {
			t.Errorf("%q became %q, not %q", text, got, want)
		}
	}
}

// keptApp is where people keep what they arranged, with nothing else around it.
func keptApp() (*Engine, State) {
	list := func(route string, names ...string) Resource {
		r := Resource{Route: route, Alias: route}
		for _, name := range names {
			r.Fields = append(r.Fields, Field{Name: name, Key: name[4:], Type: "string"})
		}
		return r
	}
	a := &Engine{model: []Resource{list("laid", "lay_body"), list("reports", "rep_name", "rep_query"), list("boards", "brd_name", "brd_tiles"), list("views", "viw_name", "viw_query"), list("firms", "frm_name")},
		config: Config{OwnPages: &OwnPages{Resource: "laid", Body: "lay_body"}, SavedViews: &SavedViews{Resource: "views", Name: "viw_name", Query: "viw_query"},
			OwnReports: &OwnReports{Resource: "reports", Name: "rep_name", Query: "rep_query", Boards: &OwnBoards{Resource: "boards", Name: "brd_name", Tiles: "brd_tiles"}}}}
	row := func(id int, pairs ...string) Row {
		x := Row{"id": float64(id), "version": 3.0}
		for i := 0; i < len(pairs); i += 2 {
			x[pairs[i]] = pairs[i+1]
		}
		return x
	}
	laid := Placed{Columns: map[string][]PlacedPart{"main": {{Part: "own"}, {Part: "card", Card: &PageCard{Kind: "text", Name: "About Zoe Lamb", Text: "Call Zoe Lamb, see /contacts?q=Zoe+Lamb&open=yes or /contacts/Zoe%20Lamb"}}, {Part: "two", Card: &PageCard{Kind: "list", On: "firms", Query: "q=Zoe%20Lamb&state=New"}}}}}
	tiles := []BoardTile{{Report: "own", Wide: 2, Name: "Deals of Zoe Lamb", Query: "on=firms&q=Zoe+Lamb"}, {Report: "card", Wide: 1, Card: &PageCard{Kind: "text", Text: "Zoe Lamb decides"}}}
	return a, State{Rows: map[string][]Row{
		"laid":    {row(1, "body", string(encode(laid))), row(2, "body", `{"columns":{"main":[{"part":"own"}]}}`), row(3, "body", "not for a page: Zoe Lamb")},
		"reports": {row(1, "name", "Zoe Lamb's deals", "query", "on=firms&by=frm_name"), row(2, "name", "All", "query", "on=firms&frm_name=Zoe+Lamb&sum=x"), row(3, "name", "Zoe Lambert", "query", "on=firms&q=Zoe+Lambert"), row(4, "name", "Empty")},
		"boards":  {row(1, "name", "Start", "tiles", string(encode(tiles))), row(2, "name", "For Zoe Lamb", "tiles", "[]"), row(3, "name", "Old", "tiles", "Zoe Lamb")},
		"views":   {row(1, "name", "Mine", "query", "q=zoe+lamb"), row(2, "name", "Zoe Lamb", "query", "q=zoe+lamb"), row(3, "name", "Odd", "query", "q=%zz;Zoe Lamb")},
	}}
}

// The name of somebody who is forgotten goes out of everything that people
// arranged and kept, also where it is written in an address.
func TestForgottenNameLeavesWhatPeopleKept(t *testing.T) {
	a, s := keptApp()
	names := []alias{{regexp.MustCompile(`(?i)Zoe[\s|]+Lamb`), "Lamb"}}
	was := map[string][]Row{}
	for route, rows := range s.Rows {
		was[route] = slices.Clone(rows)
	}
	out := a.eraseArranged(&s, names)
	var got []string
	for _, x := range out {
		got = append(got, fmt.Sprintf("%s%d%v", x.resource, x.id, x.fields))
	}
	slices.Sort(got)
	want := []string{"boards1[brd_tiles]", "boards2[brd_name]", "boards3[brd_tiles]", "laid1[lay_body]", "laid3[lay_body]", "reports1[rep_name]", "reports2[rep_query]", "views1[viw_query]", "views2[viw_name viw_query]", "views3[viw_query]"}
	if !slices.Equal(got, want) {
		t.Fatalf("took the name out of\n%v\nand not\n%v", got, want)
	}
	for route, rows := range s.Rows {
		for i, x := range rows {
			text := strings.ToLower(looseUnescape(string(encode(x))))
			if left := strings.ReplaceAll(text, "zoe lambert", ""); strings.Contains(left, "zoe") || strings.Contains(left, "lamb") {
				t.Errorf("%s %v still has the name: %s", route, x["id"], text)
			}
			// What changed is another version, and the rest is as it was.
			changed := slices.ContainsFunc(out, func(y erased) bool { return y.resource == route && y.id == num(x["id"]) })
			if want := map[bool]float64{true: 4, false: 3}[changed]; x["version"] != want {
				t.Errorf("%s %v has version %v", route, x["id"], x["version"])
			}
			if !changed && string(encode(x)) != string(encode(was[route][i])) {
				t.Errorf("%s %v changed without a reason", route, x["id"])
			}
		}
	}
	if x := s.Rows["reports"][1]["query"]; !strings.Contains(x.(string), "on=firms") || !strings.Contains(x.(string), "sum=x") {
		t.Fatal(x)
	}
	if x := s.Rows["laid"][0]["body"].(string); !strings.Contains(x, "open=yes") || !strings.Contains(x, "state=New") || !strings.Contains(x, `"part":"own"`) {
		t.Fatal(x)
	}
	// A second time there is nothing left to do.
	if out = a.eraseArranged(&s, names); len(out) != 0 {
		t.Fatal(out)
	}
}

// The history keeps only the start of a long text, so every older version of
// what people arranged goes, whether the name can be seen in it or not.
func TestForgottenNameLeavesTheHistory(t *testing.T) {
	a, s := keptApp()
	s.Events = []Row{
		{"kind": "laid", "id": 1.0, "text": "Changed body", "changes": []any{map[string]any{"field": "lay_body", "from": "a cut te", "to": "b"}}},
		{"kind": "views", "id": 1.0, "text": "Made a list"},
		{"kind": "views", "id": 1.0, "text": removedText},
		{"kind": "views", "id": 1.0, "text": expiredText},
		{"kind": "reports", "id": 1.0, "text": removedText, "merge": map[string]any{"x": 1.0}},
		{"kind": "firms", "id": 7.0, "text": "Wrote to Zoe Lamb"},
		{"kind": "firms", "id": 8.0, "text": "Changed name", "changes": []any{map[string]any{"from": "Zoe Lamb", "to": "Zoe"}}},
		{"kind": "firms", "id": 9.0, "text": "Merged", "merge": map[string]any{"name": "Zoe Lamb"}},
		{"kind": "firms", "id": 10.0, "text": "Moved to Oslo", "changes": []any{map[string]any{"from": "Delft", "to": "Oslo"}}},
	}
	out := a.hushNames(&s, []alias{{regexp.MustCompile(`(?i)Zoe[\s|]+Lamb`), "Lamb"}}, map[string][]string{"firms": {"frm_name"}})
	for i, x := range s.Events {
		want := removedText
		switch i {
		case 3:
			want = expiredText
		case 8:
			want = "Moved to Oslo"
		}
		if x["text"] != want || i != 8 && (x["changes"] != nil || x["merge"] != nil) || i == 8 && x["changes"] == nil {
			t.Errorf("%d became %v", i, x)
		}
	}
	var got []string
	for _, x := range out {
		got = append(got, fmt.Sprintf("%s%d%v", x.resource, x.id, x.fields))
	}
	if want := []string{"boards0[brd_name brd_tiles]", "laid0[lay_body]", "reports0[rep_name rep_query]", "views0[viw_name viw_query]", "firms7[frm_name]", "firms8[frm_name]", "firms9[frm_name]"}; !slices.Equal(got, want) {
		t.Fatalf("what has to be cleaned up elsewhere is\n%v\nand not\n%v", got, want)
	}
}
