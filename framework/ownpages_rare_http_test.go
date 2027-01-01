package binnenkern_test

import (
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// What the bar above a page offers, and what a card says about its records.
func TestOwnPagesOfferWhatFits(t *testing.T) {
	dir := arranging(t,
		`{"name":"sal_day"`, `{"name":"sal_cus_also_fk","label":"Also for","type":"integer","description":"A field.","optional":true},{"name":"sal_day"`,
		`"Presentation":{"sales":{"Views":["sent"]}}`, `"Presentation":{"sales":{"Views":["sent"],"State":"sal_status"}}`)
	change := func(name, from, to string) {
		t.Helper()
		file := filepath.Join(dir, name)
		raw, e := os.ReadFile(file)
		if e != nil || !strings.Contains(string(raw), from) {
			t.Fatal(name, "has no", from, e)
		}
		if e = os.WriteFile(file, []byte(strings.Replace(string(raw), from, to, 1)), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	change("components/own-page-card.html", `total {{.total}}`, `total {{.total}} cells{{range .cells}} {{.}}{{end}}; add {{.add}};`)
	change("components/own-page-bar.html", `; fields`, `; record={{.record}} fields`)
	a, _ := houseIn(t, dir)
	const page = "/customers/1"
	a.sale(1, 1, "2026-07-01", "Sent", sold(1, 3, 500, 77))
	a.sale(2, 1, "2026-07-02", "Sent", sold(1, 1, 100, 20))
	a.keep("/own-reports", url.Values{"name": {"Number of sales"}, "query": {"on=sales"}, "shared": {"*"}}, 200)
	a.keep("/own-reports", url.Values{"name": {"Goods we have"}, "query": {"on=sale_lines"}, "shared": {"*"}}, 200)

	bar := func(path string) string {
		t.Helper()
		text := a.get(path)
		from, to := strings.Index(text, "<nav>"), strings.Index(text, "</nav>")
		if from < 0 || to < 0 {
			t.Fatal("no bar on", text)
		}
		return text[from:to]
	}
	own := bar(page + "?arrange=yes")
	// Two fields point at a customer, so the list has to say by which.
	has(t, own, "record=true", "sales/Also for", "Number of sales", "who=admin", "who=agent", "who=*")
	without(t, own, "Goods we have", "who=clerk")
	list := bar("/sales?arrange=yes")
	has(t, list, "record=false fields;", " sales", "sales/Sent", "Goods we have", "Number of sales")
	// Lists come by their name, and the lines of something are no list.
	without(t, list, "sale_lines")
	names := regexp.MustCompile(`lists([^;]*);`).FindStringSubmatch(list)[1]
	inOrder(t, names, "customers", "sales", "sales/Sent")

	// A card with a list knows its columns and where a new record starts.
	card := `{"kind":"list","on":"sales","link":"sal_cus_fk"}`
	drawn := a.keepText("/own-pages/card", url.Values{"page": {page}, "card": {card}})
	has(t, drawn, "total 1", "cells sal_")
	a.lay(page, "", 0, spread(t, "main: details card:x card:f -card:off", map[string]string{"card:x": card, "card:f": `{"kind":"fields","fields":["cus_name"]}`, "card:off": `{"kind":"text","name":"Later on","text":"Not now"}`}), 200)
	text := a.get(page)
	has(t, text, "fields Details|: cus_name=Harbor")
	without(t, text, "Not now")
	open := a.get(page + "?arrange=yes")
	has(t, open, `data-arrange-part="card:off" data-off`, "Later on", "on sales")

	// A card with a record shows its own fields, and not those without a value.
	record := a.keepText("/own-pages/card", url.Values{"page": {page}, "card": {`{"kind":"record","on":"customers","of":2,"fields":["cus_name","cus_grp_fk"]}`}})
	has(t, record, "cus_name=")
	for _, wrong := range []string{`{"kind":"record","on":"customers","of":99}`, `{"kind":"record","on":"nothing","of":1}`, `{"kind":"record","on":"customers","of":2,"fields":["cus_name","cus_name"]}`, `{"kind":"record","on":"customers","of":2,"fields":["cus_id"]}`, `{"kind":"record","on":"customers","of":2,"fields":["cus_gone"]}`} {
		a.keep("/own-pages/card", url.Values{"page": {page}, "card": {wrong}}, 422)
	}
	// A card with only empty fields has nothing to show, and says so.
	a.do("PATCH", "/api/customers/2", fmt.Sprintf(`{"cus_version":%v,"cus_grp_fk":null}`, a.one("customers/2")["cus_version"]), 200)
	if empty := a.send("/own-pages/card", url.Values{"page": {"/customers/2"}, "card": {`{"kind":"fields","fields":["cus_grp_fk"]}`}}); empty.Code != 422 || !strings.Contains(empty.Body.String(), "nothing in these fields") {
		t.Fatal(empty.Code, empty.Body)
	}

	// A form without a script goes back to the page it came from.
	form := url.Values{"page": {page + "?tab=more&arrange=yes"}, "version": {"1"}, "placed": {spread(t, "main: orders details", nil)}}
	w := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://localhost/own-pages", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Authorization", "Bearer "+a.token)
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		return w
	}()
	if w.Code != 303 || w.Header().Get("Location") != "/app"+page+"?tab=more" && w.Header().Get("Location") != page+"?tab=more" {
		t.Fatal(w.Code, w.Header(), w.Body)
	}
	for _, path := range []string{"/customers/0", "/customers/-1", "/customers/x", "/customers/1?%zz"} {
		a.lay(path, "", 0, spread(t, "main: details", nil), 404)
	}
	// Taking away what was never kept changes nothing.
	got := a.keep("/own-pages", url.Values{"page": {"/customers/2"}, "role": {"*"}, "version": {"0"}, "reset": {"yes"}}, 200)
	if got["changed"] != false {
		t.Fatal(got)
	}
	got = a.keep("/own-pages", url.Values{"page": {"/customers/2"}, "version": {"2"}, "reset": {"yes"}}, 200)
	if got["changed"] != true {
		t.Fatal(got)
	}
}
