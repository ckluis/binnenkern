package binnenkern

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// drawnApp has offers with lines and shops, and no page for them.
func drawnApp(t *testing.T, change ...string) string {
	return portalApp(t, append([]string{`"Lines":{`, `"Drawn":["offers","shops"],"Lines":{`}, change...)...)
}

func TestDrawnPages(t *testing.T) {
	c := newCustomers(t, func(o *Options) { o.Dir = drawnApp(t) })
	id := c.offer(1, "Bread", false)
	page := func(who, path string, code int, has ...string) string {
		t.Helper()
		body := c.d.get(who, path, code)
		for _, text := range has {
			if !strings.Contains(body, text) {
				t.Fatalf("%s misses %q in %s", path, text, body)
			}
		}
		return body
	}
	page("boss", "/offers", 200, `href="/app/offers/1"`, `href="/app/offers?new=yes"`, `href="/app/shops"`, "New offer", "Bread")
	record := page("boss", "/offers/1", 200, `action="/api/actions/send"`, "Part of Bread", `href="/app/offers/1?edit=yes"`, `href="/app/shops/1"`)
	if strings.Contains(record, `action="/api/actions/accept"`) {
		t.Fatal("a draft cannot be accepted", record)
	}
	// The other side shows what points at it, and offers a new one.
	page("boss", "/shops/1", 200, `href="/app/offers/1"`, `href="/app/offers?new=yes&amp;ofr_shp_fk=1"`)
	form := page("boss", "/offers?new=yes&ofr_shp_fk=1", 200, `action="/actions/offers"`, `data-lines="offer_lines"`, `name="offer_lines[0][ofl_name]"`, ` selected>Acme</option>`)
	if strings.Contains(form, "ofl_position]") || strings.Contains(form, `name="ofr_id"`) {
		t.Fatal("the system numbers these", form)
	}
	page("boss", "/offers/1?edit=yes", 200, `action="/actions/offers/1"`, `name="ofr_version" value="1"`, `value="Part of Bread"`, `name="offer_lines[0][ofl_id]" value="1"`)

	// The buttons follow the record, and the action still checks everything.
	c.d.post("boss", "/api/actions/send", fmt.Sprintf(`{"id":%d,"version":1}`, id), 200)
	page("boss", "/offers/1", 200, `action="/api/actions/accept"`, `name="ofr_reference"`, `action="/api/actions/decline"`, `name="ofr_reason"`)
	page("boss", "/offers/99", 404)
	page("boss", "/offers?scope=open", 200, "Bread")
	page("boss", "/drawn.css", 200, ".drawn-box")
}

func TestDrawnPagesOfARole(t *testing.T) {
	c := newCustomers(t, func(o *Options) {
		o.Dir = drawnApp(t, `"helper":{"Shared":["users",`, `"helper":{"Hidden":{"offers":["ofr_margin"]},"Shared":["offers","users",`, `"Pages":["tickets"]`, `"Pages":["offers"]`)
	})
	c.offer(1, "Bread", true)
	body := c.d.get("ben", "/offers/1", 200)
	for _, text := range []string{"Margin", "77123", `action="/api/actions/`, "?edit=yes", `href="/app/shops`} {
		if strings.Contains(body, text) {
			t.Fatalf("a helper sees %q in %s", text, body)
		}
	}
	if list := c.d.get("ben", "/offers", 200); !strings.Contains(list, "Bread") || strings.Contains(list, "new=yes") || strings.Contains(list, `href="/app/shops`) {
		t.Fatal(list)
	}
	// Without the right to add one, the address of the form shows the list.
	if list := c.d.get("ben", "/offers?new=yes", 200); strings.Contains(list, `action="/actions/offers"`) {
		t.Fatal(list)
	}
	// Without the page, there is the plain list that every role has.
	if body := c.d.get("ben", "/shops", 200); strings.Contains(body, `class="drawn`) {
		t.Fatal(body)
	}
}

func TestDrawnFrameAndParts(t *testing.T) {
	dir := drawnApp(t)
	for name, text := range map[string]string{
		"pages/_drawn/index.html":       `<title>Ours</title><main source=":list" live><h1>Our {{title ":list"}}</h1><drawn-list></drawn-list></main>`,
		"pages/_drawn/[id].html":        `<title>One</title><main source=":list" record=":id" live><h1>One of our {{title ":list"}}</h1><drawn-record></drawn-record></main>`,
		"components/drawn-actions.html": `<b>Our buttons for {{.route}}</b>`,
	} {
		file := filepath.Join(dir, name)
		if e := os.MkdirAll(filepath.Dir(file), 0o700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(file, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	c := newCustomers(t, func(o *Options) { o.Dir = dir })
	c.offer(1, "Bread", false)
	if body := c.d.get("boss", "/offers", 200); !strings.Contains(body, "<h1>Our Offers</h1>") || !strings.Contains(body, "Bread") {
		t.Fatal(body)
	}
	if body := c.d.get("boss", "/offers/1", 200); !strings.Contains(body, "<h1>One of our Offers</h1>") || !strings.Contains(body, "Our buttons for offers") || strings.Contains(body, `action="/api/actions/send"`) {
		t.Fatal(body)
	}
	// The promise in STABILITY.md: frames load this address.
	if body := c.d.get("boss", "/drawn.css", 200); !strings.Contains(body, "--drawn-brand") {
		t.Fatal(body)
	}
}

// A form asks for everything that a record needs, and for nothing that the
// person cannot answer. Saving it keeps what the person does not see.
func TestDrawnFormAsksWhatItNeeds(t *testing.T) {
	c := newCustomers(t, func(o *Options) {
		o.Dir = drawnApp(t,
			`"Drawn":["offers","shops"]`, `"Presentation":{"offers":{"Columns":["ofr_reference","ofr_shp_fk"]},"offer_lines":{"Columns":["ofl_cost"]}},"Drawn":["offers","shops","persons"]`,
			`"Views":{`, `"Views":{"shops":{"first":[{"Field":"shp_id","Op":"eq","Values":["1"]}]},`,
			`"helper":{"Shared":["users",`, `"helper":{"Only":{"shops":"first"},"Shared":["offers","users",`,
			`"Create":["tickets"],"Edit":["tickets"]`, `"Create":["offers","persons"],"Edit":["offers","persons"]`, `"Pages":["tickets"]`, `"Pages":["offers","persons"]`)
	})
	form := c.d.get("boss", "/offers?new=yes", 200)
	for _, name := range []string{"ofr_reference", "ofr_name", "ofr_shp_fk", "ofr_price", "offer_lines[0][ofl_cost]", "offer_lines[0][ofl_name]"} {
		if !strings.Contains(form, `name="`+name+`"`) {
			t.Error("nobody asks for", name)
		}
	}
	if strings.Contains(form, `name="ofr_margin"`) {
		t.Error("a field that is not in Columns is there")
	}
	// Eve helps people, but not with the purpose of their names.
	if form = c.d.get("eve", "/persons/1?edit=yes", 200); strings.Contains(form, `name="psn_name"`) || strings.Contains(form, "[masked]\"") {
		t.Error("a masked name can be overwritten", form)
	}
	// Bolt is not among the shops of a helper.
	c.offer(2, "Buns", false)
	id := c.a.state.size("offers")
	form = c.d.get("ben", fmt.Sprintf("/offers/%d?edit=yes", id), 200)
	if !strings.Contains(form, `<option value="2"`) || !strings.Contains(form, "You cannot open this") || strings.Contains(form, "Bolt") {
		t.Error("the link is lost", form)
	}
	// The page says so too, and a number in the address is no link to keep.
	if body := c.d.get("ben", fmt.Sprintf("/offers/%d", id), 200); !strings.Contains(body, "You cannot open this") || strings.Contains(body, "Bolt") {
		t.Error("the page hides that there is a link", body)
	}
	if form = c.d.get("ben", "/offers?new=yes&ofr_shp_fk=2", 200); strings.Contains(form, "You cannot open this") || strings.Contains(form, `<option value="2"`) {
		t.Error("a made-up link can be chosen", form)
	}
	c.d.form("ben", fmt.Sprintf("/actions/offers/%d", id), 200, "ofr_version", "1", "ofr_shp_fk", "2", "ofr_name", "Rolls")
	if x := c.a.state.find("offers", id); num(x["shp_fk"]) != 2 || x["name"] != "Rolls" {
		t.Error(x)
	}
}

// A record that belongs to one of two others has the name of the one it has.
func TestNamedAfterEither(t *testing.T) {
	c := newCustomers(t, func(o *Options) {
		o.Dir = drawnApp(t, `"Drawn":[`, `"Presentation":{"offer_lines":{"Named":"{ofl_cost}{ofl_name}"}},"Drawn":[`)
	})
	c.offer(1, "Bread", false)
	c.d.post("boss", "/api/offers", `{"ofr_name":"Rolls","ofr_shp_fk":1,"ofr_price":5,"offer_lines":[{"ofl_name":"A bag","ofl_price":5}]}`, 200)
	r := c.a.resource("offer_lines")
	for id, want := range map[int]string{1: "43219", 2: "A bag"} {
		if got := c.a.recordTitle(*r, c.a.state.find("offer_lines", id)); got != want {
			t.Error(id, got, want)
		}
	}
}

func TestDrawnRefusals(t *testing.T) {
	for list, want := range map[string]string{"nothing": "cannot draw", "offer_lines": "cannot draw", `offers","offers`: "cannot draw"} {
		_, e := Open(Options{Dir: portalApp(t, `"Lines":{`, `"Drawn":["`+list+`"],"Lines":{`), CheckOnly: true})
		if e == nil || !strings.Contains(e.Error(), want) {
			t.Fatal(list, e)
		}
	}
	dir := drawnApp(t)
	if e := os.WriteFile(filepath.Join(dir, "pages", "shops.html"), []byte(`<main source="shops"></main>`), 0o600); e != nil {
		t.Fatal(e)
	}
	if _, e := Open(Options{Dir: dir, CheckOnly: true}); e == nil || !strings.Contains(e.Error(), "page of its own") {
		t.Fatal(e)
	}
}
