package binnenkern

import (
	"fmt"
	"math/big"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Who still has units when some come back, and nobody says who brought them.
// Nobody goes off the list because of a guess.
func TestWhoStillHasUnits(t *testing.T) {
	for _, x := range []struct{ has, back, want string }{
		{"1:5 2:3", "1:2", "1:3 2:3"}, {"1:5 2:3", "1:5", "1:0 2:3"},
		// More than they have comes off somebody else, as a guess.
		{"1:5 2:3", "1:7", "1:0 2:3?2"}, {"2:3 1:5 3:9", "2:5", "1:5?2 2:0 3:9"}, {"1:1 2:1 3:9", "3:12", "1:1?1 2:1?1 3:0"},
		// Without a name it can be anybody, the first ones first.
		{"2:3 1:5", "-:6", "1:5?5 2:3?1"}, {"1:5 -:2", "-:6", "-:2?2 1:5?4"}, {"-:4", "-:3", "-:1"}, {"1:0 -:4", "-:3", "-:1 1:0"}, {"1:5", "-:2 -:2", "1:5?4"}, {"1:5", "-:2 1:4", "1:1?1"}, {"1:5", "-:2 1:1", "1:4?2"}, {"1:5", "-:9", "1:5?5"}, {"1:5 2:5", "-:4 1:3", "1:2?2 2:5"},
	} {
		h := &held{map[any]*big.Rat{}, map[any]*big.Rat{}}
		read := func(text string) (any, *big.Rat) {
			who, n, _ := strings.Cut(text, ":")
			amount, _ := new(big.Rat).SetString(n)
			if who == "-" {
				return nil, amount
			}
			return float64(parseID(who)), amount
		}
		for _, text := range strings.Fields(x.has) {
			who, n := read(text)
			has, _ := h.of(who)
			has.Set(n)
		}
		for _, text := range strings.Fields(x.back) {
			who, n := read(text)
			h.back(who, n)
			if given, _ := read(text); given != nil && n.Sign() <= 0 {
				t.Fatal("the amount that came back was changed")
			}
		}
		var got []string
		for who, n := range h.by {
			if who == nil && n.Sign() == 0 && !strings.Contains(x.want, "-:0") {
				continue
			}
			text := "-"
			if who != nil {
				text = fmt.Sprint(who)
			}
			text += ":" + n.RatString()
			if h.maybe[who].Sign() != 0 {
				text += "?" + h.maybe[who].RatString()
			}
			got = append(got, text)
		}
		slices.Sort(got)
		if strings.Join(got, " ") != x.want {
			t.Errorf("%+v: %v", x, got)
		}
	}
}

func TestBeyondWhatIsNamed(t *testing.T) {
	trail := []Row{{"number": Row{"id": 1.0}}, {"number": Row{"id": 2.0}}, {"number": nil}, {"number": Row{"id": 3.0}}}
	got := beyond(trail, []Row{{"all_lot_fk": 2.0}, {"all_lot_fk": nil}}, "all_lot_fk")
	if len(got) != 2 || got[0]["number"].(Row)["id"] != 1.0 || got[1]["number"].(Row)["id"] != 3.0 {
		t.Fatal(got)
	}
	for text, want := range map[string]string{"12": " 12", "mov_arr_fk:3": "mov_arr_fk 3", "mov_arr_fk:x": "mov_arr_fk 0", "x": " 0"} {
		if by, id := reachPath(text); fmt.Sprint(by, " ", id) != want {
			t.Error(text, by, id)
		}
	}
}

// A chain of several steps, with things that were made twice, came back, or got
// no number at all.
func TestReachAddsUp(t *testing.T) {
	a, e := Open(Options{Dir: pantry(t, recalling()...), File: filepath.Join(t.TempDir(), "state.json"), HoldSchedules: true, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}, {Login: "packer", User: 1, Role: "packer", Secret: "packer"}}})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d := desk{t, a}
	moves := 0
	move := func(good int, amount, link, numbers string) {
		t.Helper()
		moves++
		d.post("boss", "/api/moves", fmt.Sprintf(`{"mov_goo_fk":%d,"mov_shl_fk":1,%s,%s,"mov_numbers":%q}`, good, amount, link, numbers), 200)
	}
	const truck, shake, party = `"mov_arr_fk":1`, `"mov_mix_fk":1`, `"mov_mix_fk":2`
	move(5, `"mov_in":10`, truck, "GREEN")
	move(5, `"mov_in":5`, truck, "GREEN")
	move(5, `"mov_out":4`, shake, "GREEN")
	// One of the four was not needed.
	move(5, `"mov_in":1`, shake, "GREEN")
	move(1, `"mov_in":6`, shake, "MILK-1")
	move(3, `"mov_in":5`, shake, "")
	move(3, `"mov_in":2`, shake, "")
	move(1, `"mov_out":2`, party, "MILK-1")
	move(5, `"mov_out":1`, party, "GREEN")
	move(4, `"mov_in":1`, party, "T1")
	move(3, `"mov_in":4`, party, "")
	green, milk, toaster := numberID(t, d, "GREEN"), numberID(t, d, "MILK-1"), numberID(t, d, "T1")
	reach := func(start string) Row {
		t.Helper()
		by, id := reachPath(start)
		x, e := a.numberReach("numbers", by, id)
		if e != nil {
			t.Fatal(e)
		}
		return x
	}
	names := func(rows any) string {
		var out []string
		for _, x := range rows.([]Row) {
			out = append(out, fmt.Sprintf("%v %v@%v", x["number"].(Row)["lot_name"], x["quantity"], x["depth"]))
		}
		return strings.Join(out, ", ")
	}
	x := reach(green)
	if got := names(x["into"]); got != "MILK-1 6@1, T1 1@1" {
		t.Fatal(got)
	}
	if got := names(reach(milk)["from"]); got != "GREEN 3@1" {
		t.Fatal(got)
	}
	if got := names(reach(toaster)["from"]); got != "GREEN 1@1, MILK-1 2@1" {
		t.Fatal(got)
	}
	// Salt came out of both, and it counts once for each.
	loose := x["loose"].([]Row)
	if len(loose) != 1 || loose[0]["quantity"] != 11.0 || loose[0]["item"].(Row)["goo_name"] != "Salt" {
		t.Fatal(loose)
	}
	uses := x["uses"].([]Row)
	if len(uses) != 3 || uses[0]["quantity"] != 3.0 || uses[1]["quantity"] != 1.0 || uses[2]["quantity"] != 2.0 || uses[0]["made"] != true || uses[0]["route"] != "mixes" {
		t.Fatal(uses)
	}
	if uses[0]["loose"].([]Row)[0]["quantity"] != 7.0 || uses[1]["loose"].([]Row)[0]["quantity"] != 4.0 {
		t.Fatal("one use changed what came out of another:", uses)
	}
	origins := x["origins"].([]Row)
	if len(origins) != 2 || origins[0]["quantity"] != 10.0 || origins[1]["quantity"] != 5.0 || origins[0]["date"] == nil {
		t.Fatal(origins)
	}
	if got := names(reach("mov_arr_fk:1")["start"]); got != "GREEN <nil>@0" {
		t.Fatal(got)
	}
	// What a role cannot see is counted, each number once, and nothing else of it.
	packer := a.as(Identity{Login: "packer", User: 1, Role: "packer"})
	y, e := packer.numberReach("numbers", "", parseID(green))
	if e != nil || y["hidden"] != 0 || len(y["uses"].([]Row)) != 3 || y["uses"].([]Row)[0]["about"] != nil {
		t.Fatal(y, e)
	}
	for _, x := range [][2]string{{"letters", green}, {"numbers", "99"}, {"numbers", "0"}} {
		if _, e = a.numberReach(x[0], "", parseID(x[1])); e != missing {
			t.Error(x, e)
		}
		if _, e = a.numberTrail(x[0], parseID(x[1])); e != missing {
			t.Error(x, e)
		}
	}
	for _, by := range []string{"mov_in", "mov_gone", "mov_arr_fk"} {
		if _, e = a.numberReach("numbers", by, 9); e != missing {
			t.Error(by, e)
		}
	}
	if _, e = a.numberHolders("letters", nil, "lot_id"); e != missing {
		t.Error(e)
	}
	rows := []Row{{"lot_id": 0.0}, {"lot_id": 99.0}, {"lot_id": nil}, {"lot_id": float64(parseID(green))}, {"lot_id": float64(parseID(green))}}
	if x, e = a.numberHolders("numbers", rows, "lot_id"); e != nil || len(x["parties"].([]Row)) != 0 || x["unknown"] != 0.0 {
		t.Error(x, e)
	}
}
