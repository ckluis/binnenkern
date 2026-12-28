package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type wayBack struct {
	Undo *struct {
		Route string
		Rows  []json.RawMessage
	}
	Failed []struct{ Reason string }
}

// asked sends a change the way a page does, which wants to know the way back.
func asked(t *testing.T, a *suite, path, body string, status int) (out wayBack) {
	t.Helper()
	r := httptest.NewRequest("POST", "http://localhost"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if strings.HasPrefix(path, "/actions/") {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	r.Header.Set("Accept", "application/json")
	r.Header.Set("X-Undo", "yes")
	r.Header.Set("Authorization", "Bearer "+a.token)
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatal(path, w.Code, w.Body)
	}
	if status == http.StatusOK {
		if e := json.Unmarshal(w.Body.Bytes(), &out); e != nil {
			t.Fatal(e, w.Body)
		}
	}
	return
}
func undo(rows ...json.RawMessage) string {
	b, _ := json.Marshal(map[string]any{"undo": rows})
	return string(b)
}

func TestUndo(t *testing.T) {
	a, check := house(t, inlineHouse()...)
	one, two := a.buy("Rope"), a.buy("Saw")
	at := func(id int) string { return fmt.Sprintf("buys/%d", id) }
	a.token = "clerk"

	// One value in place, and back. Another change of the record stays.
	first := asked(t, a, "/actions/"+at(one), "buy_version=1&buy_name=Line", 200)
	if first.Undo == nil || first.Undo.Route != "buys" || len(first.Undo.Rows) != 1 {
		t.Fatalf("no way back: %+v", first)
	}
	asked(t, a, "/actions/"+at(one), "buy_version=2&buy_day=2026-07-09", 200)
	again := asked(t, a, "/api/buys/each", undo(first.Undo.Rows...), 200)
	if x := a.one(at(one)); x["buy_name"] != "Rope" || x["buy_day"] != "2026-07-09" || x["buy_version"] != 4.0 {
		t.Fatal(x)
	}
	// And once more the new one.
	if again.Undo == nil {
		t.Fatal("it cannot be done again")
	}
	asked(t, a, "/api/buys/each", undo(again.Undo.Rows...), 200)
	if x := a.one(at(one)); x["buy_name"] != "Line" {
		t.Fatal(x)
	}

	// A value that changed again since then stays.
	if out := asked(t, a, "/api/buys/each", undo(again.Undo.Rows...), 200); len(out.Failed) != 1 || !strings.Contains(out.Failed[0].Reason, "changed again") || out.Undo != nil {
		t.Fatalf("%+v", out)
	}

	// Several rows get back what each of them had, also nothing.
	asked(t, a, "/api/buys/each", fmt.Sprintf(`{"rows":[{"id":%d,"version":5}],"values":{"buy_tem_fk":1}}`, one), 200)
	many := asked(t, a, "/api/buys/each", fmt.Sprintf(`{"rows":[{"id":%d,"version":6},{"id":%d,"version":1}],"values":{"buy_tem_fk":2}}`, one, two), 200)
	if many.Undo == nil || len(many.Undo.Rows) != 2 {
		t.Fatalf("%+v", many)
	}
	asked(t, a, "/api/buys/each", undo(many.Undo.Rows...), 200)
	if x, y := a.one(at(one)), a.one(at(two)); x["buy_tem_fk"] != 1.0 || y["buy_tem_fk"] != nil {
		t.Fatal(x, y)
	}

	// Nobody gets a way back who did not ask, or when nothing changed.
	if out := a.do("POST", "/api/buys/each", fmt.Sprintf(`{"rows":[{"id":%d,"version":3}],"values":{"buy_tem_fk":2}}`, two), 200); strings.Contains(out, "undo") {
		t.Fatal(out)
	}
	if out := asked(t, a, "/actions/"+at(two), "buy_version=4&buy_name=Saw", 200); out.Undo != nil {
		t.Fatalf("%+v", out)
	}

	// It is not a way around the checks.
	raw := func(change string) string {
		return fmt.Sprintf(`{"undo":[{"id":%d,"changes":{%s}}]}`, two, change)
	}
	for _, wrong := range []string{
		raw(`"buy_version":{"from":1,"to":5}`), raw(`"buy_id":{"from":1,"to":2}`), raw(`"buy_colour":{"from":1,"to":2}`),
		raw(`"buy_name":{"from":"X"}`), raw(`"buy_name":"X"`), raw(``), `{"undo":[]}`, `{"undo":[{"id":1}]}`,
		`{"undo":[{"id":1,"changes":{"buy_name":{"from":"a","to":"b"}}}],"values":{}}`,
	} {
		asked(t, a, "/api/buys/each", wrong, 422)
	}
	name := raw(`"buy_name":{"from":"X","to":"Saw"}`)
	a.token = "chief"
	asked(t, a, "/api/buys/each", name, 403)
	a.token = "clerk"
	if out := asked(t, a, "/api/buys/each", raw(`"buy_name":{"from":"`+strings.Repeat("x", 21)+`","to":"Saw"}`), 200); len(out.Failed) != 1 {
		t.Fatal("a value that is too long went in")
	}
	if out := asked(t, a, "/api/buys/each", `{"undo":[{"id":999,"changes":{"buy_name":{"from":"a","to":"b"}}}]}`, 200); len(out.Failed) != 1 {
		t.Fatal("a record that is not there")
	}
	if x := a.one(at(two)); x["buy_name"] != "Saw" {
		t.Fatal(x)
	}
	check("/api/"+at(one), "/api/"+at(two))
}
