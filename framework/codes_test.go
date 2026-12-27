package binnenkern

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// cards adds cards with a secret number to the office, and uses that name one
// by the number somebody typed.
func cards() []string {
	f := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	return []string{
		`[{"route":"users"`, `[{"route":"cards","table":"card_crd","fields":[` + strings.Join([]string{f("crd_id", "integer", ""), f("crd_version", "integer", ""), f("crd_name", "string", `,"unique":true,"bare":true,"default":"$code"`), f("crd_worth", "number", "")}, ",") + `]},` +
			`{"route":"uses","table":"use_use","fields":[` + strings.Join([]string{f("use_id", "integer", ""), f("use_version", "integer", ""), f("use_card", "string", `,"optional":true,"bare":true`),
			f("use_crd_fk", "integer", `,"optional":true,"derived":true,"infer":{"match":{"crd_name":"use_card"},"always":true,"look":true,"still":true}`),
			f("use_crd_new_fk", "integer", `,"optional":true,"derived":true,"infer":{"match":{"crd_name":"use_card"},"always":true,"look":true}`)}, ",") + `]},{"route":"users"`,
		`"People":{`, `"Codes":[{"Resource":"cards","Field":"crd_name"}],"People":{`,
		`"Actions":{`, `"Actions":{"renumber":{"Description":"Give it a new number.","Resource":"cards","Set":{"crd_name":"$code"}},
			"another":{"Description":"Make another one.","Resource":"cards","Creates":{"Create":"cards","Values":{"crd_name":"$code","crd_worth":"$crd_worth"}}},`,
		`"Shared":["users","staff","kinds"]`, `"Shared":["users","staff","kinds","cards","uses"]`,
	}
}

func TestCodesNobodyCanGuess(t *testing.T) {
	for _, x := range [][2]string{
		{`"crd_name","label":"Name","type":"string"`, `"crd_name","label":"Name","type":"number"`},
		{`"bare":true,"default":"$code"`, `"default":5`},
		{`{"crd_name":"$code"}`, `{"crd_worth":"$code"}`},
	} {
		if a, e := Open(Options{Dir: office(t, append(cards(), x[0], x[1])...), CheckOnly: true}); e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		}
	}
	a, e := Open(Options{Dir: office(t, cards()...), File: filepath.Join(t.TempDir(), "state.json"), Identities: []Identity{{Login: "bo", Secret: "bo", User: 1, Role: "admin"}}})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d := desk{t, a}
	d.post("bo", "/api/cards", `{"crd_worth":50}`, 200)
	d.post("bo", "/api/cards", `{"crd_name":" abc-12 34 ","crd_worth":25}`, 200)
	d.post("bo", "/api/cards", `{"crd_name":"ABC 1234","crd_worth":25}`, 422)
	d.post("bo", "/api/cards", `{"crd_name":" - ","crd_worth":25}`, 422)
	number := func(id int) string { return argString(a.state.find("cards", id), "name") }
	first := number(1)
	if !regexp.MustCompile(`^[2-9A-HJKMNP-TW-Z]{12}$`).MatchString(first) || number(2) != "ABC1234" {
		t.Fatalf("got %q and %q", first, number(2))
	}
	// Whatever way it is written, the card is found.
	typed := strings.ToLower(first[:4] + "-" + first[4:8] + " " + first[8:])
	d.post("bo", "/api/uses", fmt.Sprintf(`{"use_card":%q}`, typed), 200)
	d.post("bo", "/api/uses", `{"use_card":"nothing"}`, 200)
	d.post("bo", "/api/uses", `{}`, 200)
	if x, y, z := a.state.find("uses", 1), a.state.find("uses", 2), a.state.find("uses", 3); num(x["crd_fk"]) != 1 || y["crd_fk"] != nil || z["crd_fk"] != nil {
		t.Fatalf("found %v, %v and %v", x, y, z)
	}
	// A card that is made later is not for what was written before, also when
	// that is saved again. Typing the number again finds it.
	d.post("bo", "/api/uses", `{"use_card":"later"}`, 200)
	d.post("bo", "/api/cards", `{"crd_name":"later","crd_worth":25}`, 200)
	d.patch("bo", "/api/uses/4", `{"use_version":1}`)
	if x := a.state.find("uses", 4); x["crd_fk"] != nil {
		t.Fatalf("a later card was found: %v", x)
	} else if num(x["crd_new_fk"]) != 3 {
		t.Fatalf("a link that does not stand still looks again when somebody saves: %v", x)
	}
	d.patch("bo", "/api/uses/4", `{"use_version":1,"use_card":"abc1234"}`)
	d.patch("bo", "/api/uses/4", `{"use_version":2,"use_card":"later"}`)
	if x := a.state.find("uses", 4); num(x["crd_fk"]) != 3 {
		t.Fatalf("the card was not found: %v", x)
	}
	if got := a.scanned(typed); len(got) != 1 || num(got[0]["id"]) != 1 {
		t.Fatalf("scanned %v", got)
	}
	d.post("bo", "/api/actions/renumber", `{"id":1,"version":1}`, 200)
	d.post("bo", "/api/actions/another", `{"id":1,"version":2}`, 200)
	if len(number(1)) != 12 || number(1) == first || len(number(4)) != 12 || number(4) == number(1) {
		t.Fatalf("got %q and %q after %q", number(1), number(4), first)
	}
}
