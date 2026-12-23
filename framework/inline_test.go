package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

const inlineShown = `"Presentation":{"buys":{"Title":"buy_name","Inline":["buy_name","buy_day","buy_status","buy_tem_fk"],"Asks":{"buy_status":{"Dropped":"drop"}},"Actions":["approve","drop"]}},`

func inlineHouse(change ...string) []string {
	return append([]string{
		`"Actions":{"approve"`, inlineShown + `"Actions":{"drop":{"Description":"Drop it.","Resource":"buys","Require":{"buy_status":"Asked"},"Inputs":["buy_day"],"Set":{"buy_status":"Dropped"}},"approve"`,
		`"Edit":["buys"],"Create":["buys"],"Actions":["approve"]`, `"Edit":["buys"],"Create":["buys"],"Actions":["approve","drop"]`,
		`"name":"buy_name","label":"name"`, `"name":"buy_name","label":"name","limit":20`,
	}, change...)
}

func (a *suite) buy(name string) int {
	return a.made("buys", "buy", fmt.Sprintf(`{"buy_name":%q,"buy_day":"2026-07-01","buy_lines":[{"byl_act_fk":2,"byl_amount":5}]}`, name))
}

// The control for one field shows what the record has and what it can become.
func TestInlineForm(t *testing.T) {
	a, _ := house(t, inlineHouse()...)
	id := a.buy("Rope")
	ask := func(status int, body string) string {
		t.Helper()
		return a.do("POST", "/query/field", body, status)
	}
	at := fmt.Sprintf("resource=buys&id=%d&field=", id)
	for _, role := range []string{"admin", "clerk"} {
		a.token = role
		if html := ask(200, at+"buy_name"); !strings.Contains(html, fmt.Sprintf(`action="/actions/buys/%d"`, id)) || !strings.Contains(html, `name="buy_version" value="1"`) || !strings.Contains(html, `value="Rope"`) || !strings.Contains(html, `maxlength="20"`) || !strings.Contains(html, "required") {
			t.Fatal(html)
		}
		if html := ask(200, at+"buy_day"); !strings.Contains(html, `type="date"`) || !strings.Contains(html, `value="2026-07-01"`) {
			t.Fatal(html)
		}
		if html := ask(200, at+"buy_status"); !strings.Contains(html, `value="Asked" selected`) || !strings.Contains(html, `data-ask="drop"`) {
			t.Fatal(html)
		}
		if html := ask(200, "resource=buys&field=buy_status"); strings.Contains(html, "<form") || strings.Contains(html, "Dropped") {
			t.Fatal("several records cannot take a choice that asks for more:", html)
		}
		ask(422, "resource=buys&field=buy_name")
		ask(422, at+"buy_id")
		ask(404, "resource=buys&id=999&field=buy_name")
		ask(422, "resource=nothing&field=buy_name")
	}
	a.token = "chief"
	ask(422, at+"buy_name")
	a.token = "seller"
	ask(404, at+"buy_name")
}

// Each picked record is saved or refused by itself.
func TestChangeMany(t *testing.T) {
	a, _ := house(t, inlineHouse()...)
	one, two, three := a.buy("Rope"), a.buy("Saw"), a.buy("Nails")
	change := func(status int, values string, picks ...string) (out struct {
		Label  string
		Done   []struct{ ID int }
		Failed []struct {
			ID     int
			Reason string
		}
	}) {
		t.Helper()
		body := a.do("POST", "/api/buys/each", fmt.Sprintf(`{"rows":[%s],"values":%s}`, strings.Join(picks, ","), values), status)
		if status == 200 {
			if e := json.Unmarshal([]byte(body), &out); e != nil {
				t.Fatal(e, body)
			}
		}
		return
	}
	pick := func(id, version int) string { return fmt.Sprintf(`{"id":%d,"version":%d}`, id, version) }
	a.token = "clerk"
	out := change(200, `{"buy_tem_fk":2}`, pick(one, 1), pick(two, 7), pick(999, 1), pick(three, 1))
	if len(out.Done) != 2 || out.Done[0].ID != one || out.Done[1].ID != three || len(out.Failed) != 2 || !strings.Contains(out.Failed[0].Reason, "changed since") || !strings.Contains(out.Failed[1].Reason, "not available") {
		t.Fatalf("%+v", out)
	}
	for id, want := range map[int]any{one: 2.0, two: nil, three: 2.0} {
		if x := a.one(fmt.Sprintf("buys/%d", id)); x["buy_tem_fk"] != want {
			t.Fatal(id, x)
		}
	}
	if out = change(200, `{"buy_tem_fk":null}`, pick(one, 2)); len(out.Done) != 1 || a.one(fmt.Sprintf("buys/%d", one))["buy_tem_fk"] != nil {
		t.Fatalf("not emptied: %+v", out)
	}
	if out = change(200, `{"buy_day":"soon"}`, pick(one, 3)); len(out.Failed) != 1 || strings.Contains(out.Failed[0].Reason, "buy_day") {
		t.Fatalf("%+v", out)
	}
	// What needs an action, does not exist or is not theirs is refused as a whole.
	change(422, `{"buy_status":"Dropped"}`, pick(one, 3))
	change(422, `{"buy_id":4}`, pick(one, 3))
	change(422, `{"buy_colour":4}`, pick(one, 3))
	change(422, `{}`, pick(one, 3))
	change(422, `{"buy_day":"2026-07-02"}`)
	change(422, `{"buy_day":"2026-07-02"}`, pick(one, 3), pick(one, 3))
	a.token = "chief"
	change(403, `{"buy_day":"2026-07-02"}`, pick(one, 3))
	a.token = "admin"
	if x := a.one(fmt.Sprintf("buys/%d", one)); x["buy_version"] != 3.0 || x["buy_status"] != "Asked" || x["buy_day"] != "2026-07-01" {
		t.Fatal("a refused change was kept:", x)
	}
}

func TestInlineIsChecked(t *testing.T) {
	for _, x := range [][2]string{
		{`"Inline":["buy_name",`, `"Inline":["buy_id",`},
		{`"Inline":["buy_name",`, `"Inline":["buy_day",`},
		{`"Inline":["buy_name",`, `"Inline":["buy_nothing",`},
		{`"buy_status":{"Dropped":"drop"}`, `"buy_status":{"Approved":"drop"}`},
		{`"buy_status":{"Dropped":"drop"}`, `"buy_status":{"Gone":"drop"}`},
		{`"buy_status":{"Dropped":"drop"}`, `"buy_version":{"Dropped":"drop"}`},
	} {
		a, e := bk.Open(bk.Options{Dir: countingHouse(t, inlineHouse(x[0], x[1])...), File: filepath.Join(t.TempDir(), "state.json")})
		if e == nil {
			a.Close()
			t.Error("accepted:", x[1])
		}
	}
}
