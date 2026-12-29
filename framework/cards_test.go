package binnenkern

import (
	"fmt"
	"strings"
	"testing"
)

// The heading of a card comes first, then what the application names, and the
// other columns follow in the order of the list.
func TestCards(t *testing.T) {
	columns := func(text string) []Row {
		out := []Row{}
		for _, one := range strings.Fields(text) {
			name, kind, _ := strings.Cut(one, ":")
			out = append(out, Row{"name": name, "kind": kind})
		}
		return out
	}
	usual := Presentation{Title: "name", Party: "shop, maker", State: "state", Value: "sum", Due: "due"}
	for _, x := range []struct {
		p                        Presentation
		columns, places, looksAs string
	}{
		{usual, "maker:link name:text state:choice booked:date due:date sum:number", "2 1 3 6 5 4", "plain head state   amount"},
		{usual, "booked:date sum:number", "2 1", " head"},
		{Presentation{}, "day:date person:text kind:choice", "2 1 3", " head "},
		{Presentation{}, "day:date sum:number", "1 2", "head "},
		{Presentation{Title: "gone", State: "state"}, "code:text state:choice", "1 2", "head state"},
		{Presentation{Title: "name", State: "state", Value: "sum", First: []string{"shop", "level", "left", "sum", "hidden", "shop", "phone", "paid"}},
			"name:text shop:link state:choice level:choice left:number sum:number phone:text paid:yesno", "7 1 8 2 3 4 5 6", " head  state amount  plain "},
	} {
		list := columns(x.columns)
		onCards(x.p, list)
		places, looks := []string{}, []string{}
		for _, c := range list {
			places, looks = append(places, fmt.Sprint(c["place"])), append(looks, c["card"].(string))
		}
		if a, b := strings.Join(places, " "), strings.Join(looks, " "); a != x.places || b != x.looksAs {
			t.Errorf("%s: %q %q, not %q %q", x.columns, a, b, x.places, x.looksAs)
		}
	}
	onCards(usual, nil)
}

// The width at which a list turns into cards stands in the styles and in the
// script, and both have to agree.
func TestCardsWidth(t *testing.T) {
	const narrow = "(max-width:640px),(max-width:940px) and (max-height:500px)"
	if !strings.Contains(cardsCSS, "@media "+narrow+"{") || !strings.Contains(cardsJS, "'"+narrow+"'") {
		t.Fatal("the styles and the script of the cards use other widths")
	}
}
