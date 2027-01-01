package binnenkern_test

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// A dashboard has room for so many tiles, whatever somebody adds, and a tile
// that is not there changes nothing.
func TestBoardsAreFull(t *testing.T) {
	a, _ := arrangingHouse(t)
	a.sale(1, 1, "2026-07-01", "Sent", sold(1, 3, 500, 77))
	post := a.keep
	a.token = "admin"
	at := fmt.Sprintf("/own-boards/%d", num(post("/own-boards", url.Values{"name": {"Week"}}, 200)["id"]))
	ways := []url.Values{{"add": {"units"}}, {"query": {"on=sales"}}, {"record": {"sales/1"}}, {"card": {`{"kind":"list","on":"sales"}`}}, {"text": {"yes"}, "said": {"Hello"}}}
	for i := range 23 {
		post(at, ways[i%len(ways)], 200)
	}
	for _, way := range ways {
		post(at, way, 200)
		for _, more := range ways {
			if w := a.send(at, more); w.Code != 422 || !strings.Contains(w.Body.String(), "room for 24") {
				t.Fatal(more, w.Code, w.Body)
			}
		}
		key := cardKey(t, a, 23)
		// A full board can still change what it has.
		post(at, url.Values{"tile": {"23"}, "report": {key}, "wide": {"9"}}, 200)
		post(at, url.Values{"tile": {"23"}, "report": {key}, "drop": {"yes"}}, 200)
	}
	for _, tile := range []string{"23", "-1", "x", "", "1000"} {
		for _, form := range []url.Values{{"wide": {"2"}}, {"drop": {"yes"}}, {"query": {"on=sales"}}, {"fields": {"sal_status"}}, {"period": {""}}} {
			form.Set("tile", tile)
			form.Set("report", "units")
			post(at, form, 409)
		}
		post(at, url.Values{"order": {tile}}, 409)
		has(t, a.get("/report?board=1&at=units&tile="+url.QueryEscape(tile)), "missing")
	}
	post(at, url.Values{"order": {"0,0"}}, 409)
	post(at, url.Values{"order": {"0,1"}}, 409)
	// A card of another kind, or one that is no card, has no place here.
	for _, card := range []string{`{"kind":"report","report":"units"}`, `[`, `{"kind":"list","on":"sales","link":"sal_cus_fk"}`, `{"kind":"record","on":"sales","of":1}`, `{"kind":"list","on":"sales","more":1}`} {
		post(at, url.Values{"card": {card}}, 422)
	}
	// Only the card of a record has fields, and only a report a chart or a period.
	post(at, url.Values{"tile": {"3"}, "report": {cardKey(t, a, 3)}, "fields": {"sal_status"}}, 422)
	post(at, url.Values{"tile": {"3"}, "report": {cardKey(t, a, 3)}, "chart": {"table"}}, 422)
	post(at, url.Values{"tile": {"3"}, "report": {cardKey(t, a, 3)}, "period": {"thisYear"}}, 422)
}

func cardKey(t *testing.T, a *suite, i int) string {
	t.Helper()
	page := a.get("/board?board=1&edit=yes")
	key := regexp.MustCompile(fmt.Sprintf(`\[%d [^\]]* key ([^\]<]+?)(?: counts)?[\]<]`, i)).FindStringSubmatch(page)
	if key == nil {
		t.Fatal(page)
	}
	return key[1]
}
