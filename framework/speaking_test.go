package binnenkern

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const inDutch = `{"Tickets":"Vragen","Hello {1}":"Dag {1}","Saved":"Bewaard","{1} of {2} done":"Van {2} zijn er {1} klaar","Save":"Bewaren","Only here":"",
	"Offer":"Offerte","Price":"Prijs","Questions":"Vragen van u","Help for customers":"Hulp voor klanten","Sign in":"Inloggen","Sent":"Verstuurd","High":"Hoog","Open (state)":"Loopt","Open":"Openen","Your sign-in (customer)":"Uw aanmelding",
	"We have your question [{number}]":"We hebben uw vraag [{number}]","Thank you. The number is {number}.":"Dank u. Het nummer is {number}."}`

const spokenPage = `<html lang="en"><main live><h1>Tickets</h1><p>Hello {{(record "users" (principal).User).usr_name}}</p><b title="Save">{{plain 1}} of {{plain 3}} done</b><i>Only here</i><em>{{date "2026-12-24"}}</em>{{range languages}}<button value="{{.Locale}}"{{if .On}} aria-pressed="true"{{end}}>{{.Name}}</button>{{end}}{{label "Open"}}</main>`

// speakingApp is the help desk with offers, in English and in Dutch.
func speakingApp(t *testing.T, change ...string) string {
	t.Helper()
	field := func(name string) string {
		return fmt.Sprintf(`{"name":%q,"label":"Language","type":"string","description":"A field.","optional":true,"enum":["en-US","nl-NL"]}`, name)
	}
	dir := portalApp(t, append([]string{
		`"Schedules":{"Page"`, `"Singles":["house"],"Regions":{"en-US":{"Language":"en","DateFormat":"Jan 2","Direction":"ltr"},"nl-NL":{"Language":"nl","DateFormat":"02-01-2006","Direction":"ltr"},"de-DE":{"Language":"de","DateFormat":"02-01-2006","Direction":"ltr"}},"Defaults":{"Locale":"en-US"},
			"Languages":{"Company":"hou_language","Person":"usr_language","Parties":{"shops":"shp_language"}},
			"Prints":{"offers":{"Component":"offer-sheet","Name":"ofr_shp_fk","Outside":true},"tickets":{"Component":"ticket-sheet","Name":"tic_name"}},"Schedules":{"Page"`,
		`{"name":"usr_name"`, field("usr_language") + `,{"name":"usr_name"`,
		`{"name":"shp_name"`, field("shp_language") + `,{"name":"shp_name"`,
		`{"route":"runs"`, `{"route":"house","table":"house_hou","fields":[{"name":"hou_id","label":"Number","type":"integer","description":"A field."},{"name":"hou_version","label":"Version","type":"integer","description":"A field."},{"name":"hou_name","label":"Name","type":"string","description":"A field."},` + field("hou_language") + `]},{"route":"runs"`,
	}, change...)...)
	for name, text := range map[string]string{
		"languages/nl.json":            inDutch,
		"pages/hello.html":             spokenPage,
		"pages/offers/index.html":      `<main live></main>`,
		"components/offer-sheet.html":  `<h1>Offer</h1><p>Price</p>{{date "2026-12-24"}}`,
		"components/ticket-sheet.html": `<h1>Offer</h1>`,
		"public/own.js":                `alert(say('Saved'));alert(say('Only here'))`,
	} {
		path := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(path), 0o755)
		if e := os.WriteFile(path, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "seed.json"))
	os.WriteFile(filepath.Join(dir, "seed.json"), []byte(strings.Replace(string(raw), `{"users"`, `{"house":[{"id":1,"version":1,"name":"Help"}],"users"`, 1)), 0o600)
	return dir
}

// asked is an answer to somebody whose browser prefers a language.
func (d desk) asked(token, path, accept string, cookies ...string) *httptest.ResponseRecorder {
	d.t.Helper()
	r := httptest.NewRequest("GET", "http://localhost"+path, nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	r.Header.Set("Accept", "text/html")
	r.Header.Set("Accept-Language", accept)
	for _, c := range cookies {
		r.AddCookie(&http.Cookie{Name: languageCookie, Value: c})
	}
	w := httptest.NewRecorder()
	d.a.Handler().ServeHTTP(w, r)
	return w
}

func (d desk) patch(token, path, body string) {
	d.t.Helper()
	d.send(token, "PATCH", path, "application/json", strings.NewReader(body), 200)
}

func TestLanguageOfThePersonAndTheCompany(t *testing.T) {
	c := newCustomers(t, func(o *Options) { o.Dir = speakingApp(t) })
	d := c.d
	page := func(who, accept string, cookies ...string) string {
		t.Helper()
		w := d.asked(who, "/hello", accept, cookies...)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	// Without a choice it is the language of the browser. What has no
	// translation stays in English.
	holds(t, page("boss", "en"), `lang="en"`, "<h1>Tickets</h1>", "Hello Ada", "Dec 24", `value="en-US" aria-pressed="true"`, "Nederlands")
	dutch := page("boss", "nl-BE,nl;q=0.8")
	holds(t, dutch, `lang="nl"`, "<h1>Vragen</h1>", "Dag Ada", `title="Bewaren"`, "Van 3 zijn er 1 klaar", "Only here", "24-12-2026", "Loopt", `value="nl-NL" aria-pressed="true"`)
	// German is a region without texts, so nobody can choose it.
	lacks(t, dutch, "Deutsch")
	holds(t, page("boss", "de"), "<h1>Tickets</h1>")

	// The company comes before the browser, and the person before the company.
	d.patch("boss", "/api/house/1", `{"hou_version":1,"hou_language":"nl-NL"}`)
	holds(t, page("boss", "en"), "<h1>Vragen</h1>")
	d.form("boss", "/api/language", 200, "language", "en-US")
	holds(t, page("boss", "nl"), "<h1>Tickets</h1>")
	if got := argString(c.a.state.find("users", 1), "language"); got != "en-US" {
		t.Fatal("kept", got)
	}
	d.form("boss", "/api/language", 422, "language", "de-AT")
	d.form("boss", "/api/language", 200, "language", "")
	holds(t, page("boss", "en"), "<h1>Vragen</h1>")

	// Somebody can try a language in one browser.
	w := d.asked("boss", "/hello?language=en-US&tab=2", "nl")
	if to := w.Header().Get("Location"); w.Code != 303 || to != "/hello?tab=2" {
		t.Fatal(w.Code, to)
	}
	for _, x := range w.Result().Cookies() {
		if x.Name == languageCookie {
			holds(t, page("boss", "nl", x.Value), "<h1>Tickets</h1>")
		}
	}
	holds(t, page("boss", "nl", "xx-YY<b>"), "<h1>Vragen</h1>")
	// The server itself writes its history in English.
	if got := c.a.say("Tickets"); got != "Tickets" {
		t.Fatal(got)
	}
	// Scripts bring their texts along.
	script := d.asked("boss", "/static/own.js", "nl").Body.String()
	holds(t, script, "Bewaard", "Only here", "globalThis.say")
	// They run before those of the framework, so they bring say along in
	// English as well.
	plain := d.asked("boss", "/static/own.js", "nl", "en-US")
	holds(t, plain.Body.String(), "Saved", "globalThis.say")
	if plain.Header().Get("ETag") == "" {
		t.Fatal("the script has no tag")
	}
}

func TestLanguageOfTheCustomer(t *testing.T) {
	c := newCustomers(t, func(o *Options) { o.Dir = speakingApp(t) })
	d := c.d
	c.offer(1, "Boats", true)
	c.offer(2, "Bikes", true)
	d.patch("boss", "/api/shops/2", `{"shp_version":1,"shp_language":"nl-NL"}`)
	// Paper for a customer is in their language, whoever prints it. Paper for
	// the workplace is in the language of the reader.
	first, second := d.get("boss", "/print/offers/1", 200), d.get("boss", "/print/offers/2", 200)
	holds(t, first, "<h1>Offer</h1>", "Price", "Dec 24")
	holds(t, second, "<h1>Offerte</h1>", "Prijs", "24-12-2026", `lang="nl"`)
	holds(t, d.get("boss", "/print/offers/2?language=en-US", 200), "<h1>Offer</h1>")
	holds(t, d.asked("boss", "/print/offers/1", "nl").Body.String(), "<h1>Offer</h1>")
	d.post("boss", "/api/tickets", `{"tic_name":"Leak","tic_shp_fk":2}`, 200)
	holds(t, d.get("boss", "/print/tickets/1", 200), "<h1>Offer</h1>")

	// So is the portal, unless the person chooses another.
	max, zoe := c.invited(2, "max@bolt.example", "9.9.9.2"), c.invited(1, "zoe@acme.example", "9.9.9.1")
	holds(t, max.get("/portal/", 200).body, `lang="nl"`, "Hulp voor klanten", "Vragen van u")
	holds(t, max.get("/portal/my_access", 200).body, "<h1>Uw aanmelding</h1>")
	holds(t, zoe.get("/portal/", 200).body, `lang="en"`, "Help for customers")
	max.get("/portal/?language=en-US", 303)
	holds(t, max.get("/portal/", 200).body, `lang="en"`, "Help for customers")
	holds(t, zoe.get("/portal/", 200).body, "?language=nl-NL")
}

func TestLanguageFilesAreChecked(t *testing.T) {
	refused := func(want string, change func(dir string), more ...string) {
		t.Helper()
		dir := speakingApp(t, more...)
		if change != nil {
			change(dir)
		}
		a, e := Open(Options{Dir: dir})
		if e == nil {
			a.Close()
			t.Fatal("taken, but it should say", want)
		}
		if !regexp.MustCompile(want).MatchString(e.Error()) {
			t.Fatal(e)
		}
	}
	file := func(text string) func(string) {
		return func(dir string) { os.WriteFile(filepath.Join(dir, "languages", "nl.json"), []byte(text), 0o600) }
	}
	refused("fills in", file(`{"Hello {1}":"Dag"}`))
	refused("nl.json", file(`{"Hello":`))
	refused("is not a region", nil, `"enum":["en-US","nl-NL"]`, `"enum":["en-US","fy-NL"]`)
	refused("one record", nil, `"Singles":["house"],`, ``)
	refused("not a field", nil, `"shp_language"}}`, `"shp_name2"}}`)

	// What is missing is a list, and a file can be filled from it.
	dir := speakingApp(t)
	a, e := Open(Options{Dir: dir, CheckOnly: true})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	missing, unused := a.Untranslated("nl")
	if all := strings.Join(missing, "|"); !strings.Contains(all, "Only here") || strings.Contains(all, "Tickets|") {
		t.Fatal(all)
	}
	if e := a.AddUntranslated("nl"); e != nil {
		t.Fatal(e)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "languages", "nl.json"))
	holds(t, string(raw), `"Tickets": "Vragen"`, `"Only here": ""`)
	_ = unused
}
