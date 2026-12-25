package binnenkern_test

import (
	"fmt"
	"strings"
	"testing"
)

func severalHouse(change ...string) []string {
	return append(inlineHouse(
		`"Inline":["buy_name"`, `"Inline":["buy_name","buy_teams"`,
		`{"name":"buy_status"`, `{"name":"buy_teams","label":"Teams","type":"string","description":"The teams it is for.","optional":true,"many":"teams"},{"name":"buy_status"`,
	), change...)
}

// A row stands in the group of each record it holds, the same in memory as in
// PostgreSQL. A long group leads to the rest.
func TestSeveralGroups(t *testing.T) {
	a, check := house(t, severalHouse()...)
	a.made("teams", "tem", `{"tem_name":"Nobody"}`)
	for i := range 60 {
		id, teams := a.buy(fmt.Sprintf("Thing%02d", i)), `"2"`
		if i < 3 {
			teams = `"1,2"`
		} else if i > 56 {
			continue
		}
		a.do("PATCH", fmt.Sprintf("/api/buys/%d", id), fmt.Sprintf(`{"buy_version":1,"buy_teams":%s}`, teams), 200)
	}
	path := "/buys?group=buy_teams&sort=buy_name"
	check(path, path+"&page=2", "/buys?group=buy_teams&sort=-buy_name", "/buys?group=buy_teams&where=buy_teams:eq:1")
	text := a.get(path)
	for part, n := range map[string]int{"Thing01": 2, "Thing49": 1, "Thing50": 0, "Thing58": 1, "[Nobody": 0, "[North 3] buy_teams=1": 1, "[South 57] buy_teams=2": 1, "[Without teams 3]": 1, "filter=buy_teams": 1, "page=": 0, " buy_teams": 4} {
		if got := strings.Count(text, part); got != n {
			t.Errorf("%q %d times, wanted %d in %s", part, got, n, text)
		}
	}
}

// A field can hold several records, and a list finds what holds one of them,
// the same in memory as in PostgreSQL.
func TestSeveral(t *testing.T) {
	a, check := house(t, severalHouse()...)
	three := a.made("teams", "tem", `{"tem_name":"West, far"}`)
	none, one, both, all := a.buy("Rope"), a.buy("Saw"), a.buy("Nails"), a.buy("Glue")
	set := func(id int, value string, status int) string {
		t.Helper()
		v := a.one(fmt.Sprintf("buys/%d", id))["buy_version"]
		return a.do("PATCH", fmt.Sprintf("/api/buys/%d", id), fmt.Sprintf(`{"buy_version":%v,"buy_teams":%s}`, v, value), status)
	}
	is := func(id int, want any) {
		t.Helper()
		if x := a.one(fmt.Sprintf("buys/%d", id)); x["buy_teams"] != want {
			t.Fatalf("%v, wanted %v", x["buy_teams"], want)
		}
	}
	set(one, `"2"`, 200)
	set(both, `"2, 1,2"`, 200)
	set(all, fmt.Sprintf(`[%d,1,2]`, three), 200)
	is(none, nil)
	is(one, "2")
	is(both, "1,2")
	is(all, "1,2,3")
	for _, bad := range []string{`"9"`, `"x"`, `"1;2"`, `[1.5]`, `["1"]`, `4`, `true`, `"0"`, `"-1"`} {
		set(one, bad, 422)
	}
	is(one, "2")

	list := func(where string) string { return "/export/buys?" + where }
	paths := []string{"where=buy_teams:eq:1", "where=buy_teams:eq:2", "where=buy_teams:eq:1&where=buy_teams:eq:3", "where=buy_teams:not:1", "where=buy_teams:missing", "where=buy_teams:present", "where=buy_teams:has:west", "buy_teams=3", "buy_teams=missing", "q=2", "q=north"}
	for i, path := range paths {
		paths[i] = list(path)
	}
	check(paths...)
	for path, want := range map[string]string{
		"where=buy_teams:eq:1": "Nails Glue", "where=buy_teams:eq:2": "Saw Nails Glue", "where=buy_teams:eq:3": "Glue", "where=buy_teams:eq:1&where=buy_teams:eq:3": "Nails Glue",
		"where=buy_teams:not:1": "Rope Saw", "where=buy_teams:missing": "Rope", "where=buy_teams:has:west": "Glue", "buy_teams=3": "Glue", "buy_teams=missing": "Rope",
	} {
		text := a.get(list(path))
		for _, name := range []string{"Rope", "Saw", "Nails", "Glue"} {
			if strings.Contains(text, name) != strings.Contains(want, name) {
				t.Errorf("%s: %s in %s", path, name, text)
			}
		}
	}
	has(t, a.get(list("where=buy_teams:eq:3&cols=buy_name,buy_teams")), `"North, South, West, far"`)
	a.do("GET", list("where=buy_teams:eq:x"), "", 422)
	a.do("GET", list("where=buy_teams:gte:1"), "", 422)

	// The control shows what is chosen, and a form sends each choice.
	at := fmt.Sprintf("resource=buys&id=%d&field=buy_teams", both)
	html := a.do("POST", "/query/field", at, 200)
	has(t, html, `<input type="hidden" name="buy_teams" value="">`, "<select multiple data-several", `<option value="1" selected>North`, `<option value="2" selected>South`, `<option value="3" >West, far`)
	form := func(id int, choices string) {
		t.Helper()
		v := a.one(fmt.Sprintf("buys/%d", id))["buy_version"]
		a.do("POST", fmt.Sprintf("/actions/buys/%d", id), fmt.Sprintf("buy_version=%v&buy_teams=%s", v, choices), 303)
	}
	form(both, "&buy_teams=3&buy_teams=1")
	is(both, "1,3")
	form(both, "")
	is(both, nil)

	// Several rows get one more, or lose one, and keep the others.
	picks := fmt.Sprintf(`{"rows":[{"id":%d,"version":%v},{"id":%d,"version":%v}],"values":`, one, a.one(fmt.Sprintf("buys/%d", one))["buy_version"], all, a.one(fmt.Sprintf("buys/%d", all))["buy_version"])
	a.do("POST", "/api/buys/each", picks+`{"buy_teams":{"add":[1],"take":[2]}}}`, 422)
	has(t, a.do("POST", "/api/buys/each", picks+`{"buy_teams":{"add":[1],"remove":"2"}}}`, 200), `"failed":[]`)
	is(one, "1")
	is(all, "1,3")
	a.do("POST", "/actions/buys/each", fmt.Sprintf("buy_teams=&buy_teams=2&_rows=%d:%v&_rows=%d:%v", one, a.one(fmt.Sprintf("buys/%d", one))["buy_version"], all, a.one(fmt.Sprintf("buys/%d", all))["buy_version"]), 303)
	is(one, "1,2")
	is(all, "1,2,3")
}

// A role keeps what it cannot see, and adds nothing it cannot see.
func TestSeveralOfRoles(t *testing.T) {
	a, _ := house(t, severalHouse(
		`{"name":"tem_name"`, `{"name":"tem_usr_fk","label":"Person","type":"integer","description":"A person.","optional":true},{"name":"tem_name"`,
		`"Shared":["users","buys","teams","ledger"]`, `"Owner":{"teams":"tem_usr_fk"},"Shared":["users","buys","ledger"]`)...)
	own := a.made("teams", "tem", `{"tem_name":"Mine","tem_usr_fk":4}`)
	id := a.buy("Rope")
	path := fmt.Sprintf("/api/buys/%d", id)
	a.do("PATCH", path, `{"buy_version":1,"buy_teams":"1,2"}`, 200)
	a.token = "clerk"
	html := a.do("POST", "/query/field", fmt.Sprintf("resource=buys&id=%d&field=buy_teams", id), 200)
	if strings.Contains(html, "North") || !strings.Contains(html, "Mine") {
		t.Fatal(html)
	}
	a.do("PATCH", path, fmt.Sprintf(`{"buy_version":2,"buy_teams":"%d"}`, own), 200)
	a.token = "admin"
	if x := a.one(path[5:]); x["buy_teams"] != fmt.Sprintf("1,2,%d", own) {
		t.Fatal(x)
	}
	a.token = "clerk"
	a.do("PATCH", path, `{"buy_version":3,"buy_teams":""}`, 200)
	other := a.buy("Saw")
	a.do("PATCH", fmt.Sprintf("/api/buys/%d", other), `{"buy_version":1,"buy_teams":"1"}`, 422)
	a.token = "admin"
	if x := a.one(path[5:]); x["buy_teams"] != "1,2" {
		t.Fatal(x)
	}
}
