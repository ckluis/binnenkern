package binnenkern_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

func textHouse() []string {
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, name[4:], kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	return []string{`{"route":"teams"`, table("texts", "text_txt", "txt", field("txt_language", "string", ""), field("txt_text", "string", ""), field("txt_words", "string", `,"optional":true`)) + "," +
		table("tongues", "tongue_tng", "tng", field("tng_locale", "string", ""), field("tng_on", "boolean", "")) + `,{"route":"teams"`,
		`"Presentation":{`, `"Defaults":{"Locale":"en-US"},"Regions":{"en-US":{"Language":"en","DateFormat":"Jan 2","Direction":"ltr"},"nl-NL":{"Language":"nl","DateFormat":"02-01-2006","Direction":"ltr"},"de-DE":{"Language":"de","DateFormat":"02.01.2006","Direction":"ltr"}},
		"Languages":{"Texts":{"Resource":"texts","Language":"txt_language","Text":"txt_text","Words":"txt_words","Added":"tongues","Locale":"tng_locale","On":"tng_on"}},"Presentation":{`}
}

func (a *suite) sendTexts(lang, body string, status int) string {
	a.t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	w.WriteField("language", lang)
	f, _ := w.CreateFormFile("file", "texts.csv")
	f.Write([]byte(body))
	w.Close()
	r := httptest.NewRequest("POST", "http://localhost/api/translations/file", &b)
	r.Header.Set("Content-Type", w.FormDataContentType())
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Authorization", "Bearer "+a.token)
	out := httptest.NewRecorder()
	a.h.ServeHTTP(out, r)
	if out.Code != status {
		a.t.Fatalf("%d %s, want %d", out.Code, out.Body, status)
	}
	return out.Body.String()
}

// An administrator changes texts, adds a language and moves texts in and out
// while the application runs.
// Set BK_FIGURES_TEST_DATABASE to repeat this on PostgreSQL.
func TestOwnTexts(t *testing.T) {
	_, _, o := openLists(t, textHouse()...)
	page := func(name, text string) {
		t.Helper()
		file := filepath.Join(o.Dir, name)
		os.MkdirAll(filepath.Dir(file), 0o700)
		if e := os.WriteFile(file, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	page("languages/nl.json", `{"Open deals":"Open kansen","{1} of {2} open":"{1} van {2} open","Asked (state)":"Gevraagd"}`)
	page("pages/menu.html", `<h1 title="Open deals">Open deals</h1><p>{{len menuLists}} of {{len languages}} open</p><b>Not known</b><i>{{printf "Deals for %s" "Ada"}}</i>{{range menuLists}}{{.name}};{{end}}{{range languages}}[{{.Locale}}]{{end}}{{label "Red"}}{{label "Asked"}}`)
	page("pages/texts.html", `{{with languageTexts}}{{range .languages}}{{.language}} {{.missing}}/{{.changed}} {{.on}};{{end}}{{range .rows}}<li>{{.key}}|{{.came}}|{{.own}}|{{.where}}</li>{{end}}{{end}}`)
	o.Identities = nil
	for i, x := range []struct{ login, role, locale string }{{"admin", "admin", "en-US"}, {"boss", "admin", "nl-NL"}, {"jan", "clerk", "nl-NL"}, {"kurt", "clerk", "de-DE"}, {"ann", "clerk", "en-US"}} {
		o.Identities = append(o.Identities, bk.Identity{Login: x.login, User: 1 + i%3, Role: x.role, Secret: x.login, Preferences: bk.Preferences{Locale: x.locale}})
	}
	again := func() *suite { a := open(t, o); a.token = "admin"; return a }
	a := again()
	as := func(who, path string) string {
		t.Helper()
		was := a.token
		defer func() { a.token = was }()
		a.token = who
		return a.get(path)
	}
	save := func(lang, text, words string, status int) string {
		t.Helper()
		raw, _ := json.Marshal(map[string]string{"op": "save", "language": lang, "text": text, "words": words})
		return a.do("POST", "/api/translations", string(raw), status)
	}
	has(t, as("jan", "/menu"), "Open kansen</h1>", "Not known", "[en-US][nl-NL]", "Gevraagd")

	// A correction shows at the next look, and only in its language.
	save("nl", "Open deals", "Lopende kansen", 200)
	save("nl", "Not known", "Onbekend", 200)
	save("nl", "Deals for {1}", "{1} heeft 100% deals", 200)
	has(t, as("jan", "/menu"), `<h1 title="Lopende kansen">Lopende kansen</h1>`, "<b>Onbekend</b>", "Ada heeft 100% deals")
	has(t, as("ann", "/menu"), "Open deals</h1>", "Not known")
	save("nl", "Open deals", "", 200)
	has(t, as("jan", "/menu"), "Open kansen</h1>")

	// English words can be others too.
	save("en", "Open deals", "Open chances", 200)
	has(t, as("ann", "/menu"), "Open chances</h1>", "Not known")
	has(t, as("jan", "/menu"), "Open kansen</h1>")

	// What a page would read as more than words stays out.
	for words, why := range map[string]string{"{{.secret}}": "braces", "<script>": "Leave out", "{1} open": "Keep {1}, {2}"} {
		from := "Not known"
		if words == "{1} open" {
			from = "{1} of {2} open"
		}
		has(t, save("nl", from, words, 422), why)
	}
	save("nl", "Open deals", `Kansen" onmouseover="alert(1)`, 200)
	without(t, as("jan", "/menu"), `" onmouseover="`)
	save("nl", "Never heard of", "Iets", 422)
	save("fr", "Not known", "Inconnu", 404)

	// A new language waits until people can choose it.
	without(t, as("kurt", "/menu"), "Unbekannt")
	a.do("POST", "/api/translations", `{"op":"add","locale":"de-DE"}`, 200)
	a.do("POST", "/api/translations", `{"op":"add","locale":"de-DE"}`, 422)
	a.do("POST", "/api/translations", `{"op":"add","locale":"nl-NL"}`, 422)
	save("de", "Not known", "Unbekannt", 200)
	has(t, as("kurt", "/menu"), "Not known", "[en-US][nl-NL]")
	a.do("POST", "/api/translations", `{"op":"on","language":"de"}`, 200)
	has(t, as("kurt", "/menu"), "Unbekannt", "[en-US][de-DE][nl-NL]")
	a.do("POST", "/api/translations", `{"op":"off","language":"de"}`, 200)
	without(t, as("kurt", "/menu"), "Unbekannt")
	a.do("POST", "/api/translations", `{"op":"on","language":"de"}`, 200)

	// What an administrator made has words in each language, and keeps its own
	// on the pages where it is made.
	a.lists(200, `{"op":"add","name":"Vehicles","one":"Vehicle","place":"Sales","roles":{"clerk":"write"}}`)
	a.own(200, `{"op":"add","resource":"x_vehicles","kind":"choice","label":"Colour","group":"Looks","choices":["Red","Blue"]}`)
	a.made("x_vehicles", "x0a", `{"x0a_name":"Van","x0a_x_colour":"Red"}`)
	for from, to := range map[string]string{"Vehicles": "Voertuigen", "Vehicle": "Voertuig", "Colour": "Kleur", "Looks": "Uiterlijk", "Red": "Rood"} {
		save("nl", from+" (own)", to, 200)
	}
	look := func() {
		t.Helper()
		has(t, as("jan", "/menu"), "Voertuigen;", "Rood")
		has(t, as("jan", "/x_vehicles"), "<title>Voertuigen</title>")
		has(t, as("jan", "/x_vehicles/1"), "[Uiterlijk: Kleur=Rood")
		has(t, as("ann", "/x_vehicles/1"), "[Looks: Colour=Red")
		has(t, as("boss", "/api/own-lists"), `"name":"Vehicles"`, `"one":"Vehicle"`)
		has(t, as("boss", "/api/own-fields?resource=x_vehicles"), `"label":"Colour"`, `"group":"Looks"`, `"name":"Red"`)
		has(t, as("boss", "/api/layouts?resource=x_vehicles"), `"name":"Looks"`)
		has(t, as("kurt", "/menu"), "Unbekannt")
	}
	look()
	a = again()
	look()

	// The page tells what is missing and what was changed.
	has(t, a.get("/texts?in=nl&show=own"), "<li>Colour (own)||Kleur|Vehicles</li>", "<li>Blue (own)|||Vehicles</li>")
	without(t, a.get("/texts?in=nl&show=missing&q=known"), "<li>Not known|")
	has(t, a.get("/texts?in=de&show=all&q=open+deals"), "<li>Open deals|||")
	has(t, a.get("/texts?in=nl&q=open+kansen"), "")

	// A file goes out and comes back in.
	has(t, a.get("/api/translations/file?language=nl&show=changed"), "\ufeffEnglish,Translation,Where\r\n", "Not known,Onbekend,")
	has(t, a.get("/api/translations/file?language=nl&show=changed&format=json"), `"Not known": "Onbekend"`)
	without(t, a.get("/api/translations/file?language=nl&show=changed"), "{1} of {2} open")
	out := a.sendTexts("de", "\ufeffEnglish;Translation;Where\r\nNot known;Unbekannt;\r\nOpen deals;Offene Chancen;\r\n{1} of {2} open;{1} offen;\r\nGone;Weg;\r\nEmpty;;\r\n", 200)
	has(t, out, `"saved":1`, `"same":1`, `"gone":1`, `"refused":1`, `"line":4`, "Keep {1}, {2}")
	has(t, as("kurt", "/menu"), "Offene Chancen</h1>")
	a.sendTexts("de", `{"Open deals":"Offene Geschäfte"}`, 200)
	has(t, as("kurt", "/menu"), "Offene Geschäfte</h1>")
	a.sendTexts("de", "a,b\n1,2\n", 422)

	// Only an administrator does this.
	a.token = "jan"
	a.do("GET", "/api/translations", "", 403)
	save("nl", "Not known", "Iets", 403)
	a.do("GET", "/api/translations/file?language=nl", "", 403)
	a.sendTexts("nl", `{"Not known":"Iets"}`, 403)
	a.do("GET", "/api/translations/1", "", 404)
	a.do("GET", "/texts?in=nl", "", 404)
}
