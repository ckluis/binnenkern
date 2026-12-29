package binnenkern

import (
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const savedConfig = `"Saved":{"Resource":"cards","Party":"crd_shp_fk","Person":"crd_psn_fk","Provider":"crd_provider","Test":"crd_test","Label":"crd_name","Status":"crd_status","At":"crd_at","Customer":"crd_customer","Method":"crd_method","Words":"crd_words","Payment":"crd_onl_from_fk","Detail":"crd_detail","Account":"crd_account",
	"Ready":"In use","Leaving":"Leaving","Gone":"Removed","Auto":"onl_auto","Save":"onl_save","With":"onl_crd_fk","Stopped":"onl_stopped",
	"Agreements":{"offers":{"Link":"ofr_pln_fk","Card":"pln_crd_fk","Due":"ofr_due","Scope":"going","Void":"void"}}},`

// planned adds plans, whose offers a saved card can pay.
func planned(change ...string) []string {
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	const kept, maybe = `,"derived":true`, `,"derived":true,"optional":true`
	return append([]string{
		`{"route":"moves"`, `{"route":"plans","table":"plan_pln","fields":[` + strings.Join([]string{field("pln_id", "integer", ""), field("pln_version", "integer", ""), field("pln_name", "string", ""), field("pln_shp_fk", "integer", ""), field("pln_ended", "boolean", `,"default":false`), field("pln_crd_fk", "integer", maybe)}, ",") + `]},
			{"route":"cards","table":"card_crd","fields":[` + strings.Join([]string{field("crd_id", "integer", ""), field("crd_version", "integer", ""), field("crd_name", "string", kept), field("crd_shp_fk", "integer", kept), field("crd_psn_fk", "integer", maybe), field("crd_provider", "string", kept), field("crd_account", "string", maybe), field("crd_test", "boolean", kept), field("crd_status", "string", kept+`,"enum":["In use","Leaving","Removed"]`),
			field("crd_at", "string", kept), field("crd_customer", "string", kept), field("crd_method", "string", kept), field("crd_words", "string", kept+`,"limit":400`), field("crd_onl_from_fk", "integer", kept), field("crd_detail", "string", maybe)}, ",") + `]},{"route":"moves"`,
		`{"name":"onl_at"`, field("onl_auto", "boolean", kept) + `,` + field("onl_save", "boolean", kept) + `,` + field("onl_stopped", "boolean", kept) + `,` + field("onl_crd_fk", "integer", maybe) + `,{"name":"onl_at"`,
		`{"name":"ofr_hand"`, field("ofr_pln_fk", "integer", `,"optional":true`) + `,` + field("ofr_due", "date", `,"optional":true`) + `,{"name":"ofr_hand"`,
		`"Documents":{"offers":{"Link":"onl_ofr_fk"`, savedConfig + `"Documents":{"offers":{"Link":"onl_ofr_fk"`,
		`{"Resource":"offers","Party":"ofr_shp_fk"`, `{"Resource":"plans","Party":"pln_shp_fk","Label":"Plans","One":"Plan","Scope":"going"},{"Resource":"offers","Party":"ofr_shp_fk"`,
		`"offers":{"owing"`, `"plans":{"going":[{"Field":"pln_ended","Op":"eq","Values":["false"]}]},"offers":{"void":[{"Field":"ofr_status","Op":"eq","Values":["Declined"]}],"owing"`,
	}, change...)
}

// bill is an offer of a plan that has to be paid some days from now.
func (x *counter) bill(plan, days int) int {
	x.t.Helper()
	x.d.post("boss", "/api/offers", fmt.Sprintf(`{"ofr_name":"Month","ofr_shp_fk":1,"ofr_price":120,"ofr_pln_fk":%d,"ofr_due":%q,"ofr_status":"Sent","offer_lines":[{"ofl_name":"Month","ofl_price":120}]}`, plan, x.clock().AddDate(0, 0, days).Format(time.DateOnly)), 200)
	return x.a.state.size("offers")
}

// saves pays a first offer of a plan, and saves the card with it.
func (x *counter) saves(plan int) int {
	x.t.Helper()
	one := x.bill(plan, 30)
	page := fmt.Sprintf("/portal/offers/%d", one)
	holds(x.t, x.zoe.get(page, 200).body, payWords)
	to := x.zoe.post(page+"/pay", 303, "amount", "120", "save", "yes").to
	at := goesTo.FindStringSubmatch(x.zoe.get(to, 200).h.Get("Refresh"))
	x.m.pays(at[1][strings.LastIndex(at[1], "/")+1:], "card")
	x.later(2 * time.Minute)
	x.round()
	x.opens(one, 0)
	return one
}
func (x *counter) autos(want ...string) {
	x.t.Helper()
	var got []string
	for _, y := range x.a.state.all("online") {
		if y["auto"] == true {
			s := y["status"].(string)
			if y["stopped"] == true {
				s += " for good"
			}
			got = append(got, s)
		}
	}
	if !slices.Equal(got, want) {
		x.t.Fatalf("cards were tried like %q instead of %q", got, want)
	}
}

// again signs Zoe in once more, after days.
func (x *counter) again() {
	x.t.Helper()
	x.zoe.cookies = map[string]string{}
	x.zoe.post("/portal/login", 303, "login", "zoe@acme.example", "password", testWords)
}
func (x *counter) charges() (n int) {
	for _, c := range x.m.calls {
		if c == "POST /v1/payment_intents" {
			n++
		}
	}
	return
}

func newPlans(t *testing.T) *counter {
	x := newCounter(t, true, planned()...)
	x.d.post("boss", "/api/plans", `{"pln_name":"Lamps","pln_shp_fk":1}`, 200)
	return x
}

func TestPayingBySavedCard(t *testing.T) {
	x := newPlans(t)
	x.saves(1)
	card := x.a.state.find("cards", 1)
	if card == nil || card["name"] != "Visa ···· 4242" || card["status"] != "In use" || card["words"] != payWords || num(x.a.state.find("plans", 1)["crd_fk"]) != 1 {
		t.Fatal("kept as", card)
	}
	holds(t, x.zoe.get("/portal/plans/1", 200).body, "Visa ···· 4242 pays each invoice")
	two := x.bill(1, 5)
	holds(t, x.zoe.get(fmt.Sprintf("/portal/offers/%d", two), 200).body, "pays this automatically on", "You can also pay now")
	x.later(2 * time.Minute)
	x.round()
	x.autos()
	x.later(5 * 24 * time.Hour)
	x.round()
	x.autos(payPaid)
	x.opens(two, 0)
	x.moves("Payment 120 Booked fee 2.05", "Payment 120 Booked fee 2.05")
	// Nothing happens twice, not even after money went back.
	x.m.back(x.payment(2)["intent"].(string), 12000, "")
	for range 5 {
		x.later(24 * time.Hour)
		x.round()
	}
	x.opens(two, 120)
	x.autos(payPaid)
	if x.charges() != 1 {
		t.Fatal(x.charges(), "charges")
	}

	// Without the tick nothing is saved.
	x.d.post("boss", "/api/plans", `{"pln_name":"Desks","pln_shp_fk":1}`, 200)
	x.again()
	three := x.bill(2, 0)
	x.m.pays(x.begin(x.zoe, three, "120"), "card")
	x.later(2 * time.Minute)
	x.round()
	if x.a.state.size("cards") != 1 {
		t.Fatal("a card was saved without asking")
	}
	// Somebody stops it, and the card goes at the provider too.
	four := x.bill(1, 0)
	x.zoe.post("/portal/plans/1", 303, "do", "stop_card")
	lacks(t, x.zoe.get("/portal/plans/1", 200).body, "Visa ···· 4242 pays")
	x.later(2 * time.Minute)
	x.round()
	x.opens(four, 120)
	x.autos(payPaid)
	if x.a.state.find("cards", 1)["status"] != "Removed" || !x.m.gone[card["method"].(string)] {
		t.Fatal("the card is still there", x.a.state.find("cards", 1))
	}
}

func TestPayingBySavedCardRefused(t *testing.T) {
	x := newPlans(t)
	x.connect(200, "do", "settings", "into", "1", "party", "1", "tries", "3", "days", "2")
	x.connect(422, "do", "settings", "into", "1", "party", "1", "tries", "11")
	x.saves(1)
	two := x.bill(1, 0)
	page := fmt.Sprintf("/portal/offers/%d", two)
	x.m.declines = "insufficient_funds"
	x.later(2 * time.Minute)
	x.round()
	x.autos(payFailed)
	if x.payment(2)["detail"] != "There was not enough money for this card." {
		t.Fatal(x.payment(2)["detail"])
	}
	holds(t, x.zoe.get(page, 200).body, "We try it again in a few days")
	x.later(47 * time.Hour)
	x.round()
	x.autos(payFailed)
	x.later(2 * time.Hour)
	x.round()
	x.autos(payFailed, payFailed)
	x.later(49 * time.Hour)
	x.round()
	x.autos(payFailed, payFailed, payFailed+" for good")
	x.again()
	holds(t, x.zoe.get(page, 200).body, "was refused, so this is not paid yet", payWords)
	for range 10 {
		x.later(49 * time.Hour)
		x.round()
	}
	x.autos(payFailed, payFailed, payFailed+" for good")
	x.opens(two, 120)

	// Another card starts again, and the old one goes.
	x.again()
	x.m.declines = ""
	to := x.zoe.post(page+"/pay", 303, "amount", "50", "save", "yes").to
	at := goesTo.FindStringSubmatch(x.zoe.get(to, 200).h.Get("Refresh"))
	x.m.pays(at[1][strings.LastIndex(at[1], "/")+1:], "card")
	x.later(2 * time.Minute)
	x.round()
	x.later(2 * time.Minute)
	x.round()
	// The rest of what somebody paid in part is for them to pay.
	x.opens(two, 70)
	x.autos(payFailed, payFailed, payFailed+" for good")
	if x.a.state.find("cards", 1)["status"] != "Removed" || x.a.state.find("cards", 2)["status"] != "In use" {
		t.Fatal("the wrong card stays")
	}

	// What another try cannot change is not tried again.
	x.m.declines = "authentication_required"
	x.bill(1, 0)
	x.later(2 * time.Minute)
	x.round()
	x.autos(payFailed, payFailed, payFailed+" for good", payFailed+" for good")
}

func TestPayingBySavedCardLosesNoAnswer(t *testing.T) {
	x := newPlans(t)
	x.saves(1)
	two := x.bill(1, 0)
	x.m.lost = true
	x.later(2 * time.Minute)
	x.round()
	x.autos(payStarting)
	// The customer cannot pay it once more meanwhile.
	x.zoe.post(fmt.Sprintf("/portal/offers/%d/pay", two), 422, "amount", "120")
	x.m.lost = false
	x.later(5 * time.Minute)
	x.round()
	x.autos(payPaid)
	x.opens(two, 0)
	if x.charges() != 1 {
		t.Fatal(x.charges(), "charges")
	}

	// Paid by hand while nobody knows: then it is only looked for.
	three := x.bill(1, 0)
	x.m.down = true
	x.later(2 * time.Minute)
	x.round()
	x.autos(payPaid, payStarting)
	x.d.post("boss", "/api/actions/pay_by_hand", fmt.Sprintf(`{"id":%d,"version":%v,"ofr_hand":120}`, three, x.a.state.find("offers", three)["version"]), 200)
	x.m.down = false
	x.later(10 * time.Minute)
	x.round()
	x.autos(payPaid, payEnded)
	x.opens(three, 0)

	// Somebody on the page of the provider is not overtaken.
	four := x.bill(1, 0)
	cs := x.begin(x.zoe, four, "120")
	x.later(2 * time.Minute)
	x.round()
	x.autos(payPaid, payEnded)
	x.m.pays(cs, "card")
	x.later(2 * time.Minute)
	x.round()
	x.opens(four, 0)
	x.autos(payPaid, payEnded)

	// A key with too few permissions tries again the next day, without counting.
	x.bill(1, 0)
	x.m.lacks = "/v1/payment_intents"
	x.later(2 * time.Minute)
	x.round()
	x.later(2 * time.Hour)
	x.round()
	x.autos(payPaid, payEnded, payStarting)
	holds(t, x.payment(5)["detail"].(string), "too few permissions")
	x.m.lacks = ""
	x.later(2 * time.Hour)
	x.round()
	x.autos(payPaid, payEnded, payPaid)
}

func (x *counter) ends(plan int) { x.t.Helper(); x.changes("plans", plan, `"pln_ended":true`, "pln") }

// changes edits a record as somebody of the company.
func (x *counter) changes(route string, id int, field, prefix string) {
	x.t.Helper()
	r := httptest.NewRequest("PATCH", fmt.Sprintf("http://localhost/api/%s/%d", route, id), strings.NewReader(fmt.Sprintf(`{"%s_version":%v,%s}`, prefix, x.a.state.find(route, id)["version"], field)))
	r.Header.Set("Content-Type", "application/json")
	r.SetBasicAuth("boss", "boss")
	w := httptest.NewRecorder()
	if x.a.Handler().ServeHTTP(w, r); w.Code != 200 {
		x.t.Fatal(w.Code, w.Body)
	}
}

// succeeded counts what the bank really paid.
func (x *counter) succeeded() (n int) {
	for _, pi := range x.m.intents {
		if pi["status"] == "succeeded" {
			n++
		}
	}
	return
}

// The answer to a charge was lost, and then the key does not work for a while.
func TestPayingBySavedCardWithoutAKey(t *testing.T) {
	x := newPlans(t)
	x.saves(1)
	two := x.bill(1, 0)
	x.m.lost = true
	x.later(2 * time.Minute)
	x.round()
	x.m.lost, x.m.lacks = false, "/v1/payment_intents"
	for range 3 {
		x.later(25 * time.Hour)
		x.round()
	}
	x.autos(payStarting)
	x.m.lacks = ""
	x.later(2 * time.Hour)
	x.round()
	x.autos(payPaid)
	x.opens(two, 0)
	if x.succeeded() != 2 || x.charges() != 1 {
		t.Fatal(x.succeeded(), "payments and", x.charges(), "charges")
	}

	// Another kind of key in between makes no difference either.
	three := x.bill(1, 0)
	x.m.lost = true
	x.later(2 * time.Minute)
	x.round()
	x.m.lost = false
	x.connect(200, "do", "key", "mode", "test", "key", mockKey)
	x.connect(200, "do", "settings", "into", "1", "party", "1")
	x.later(26 * time.Hour)
	x.round()
	x.autos(payPaid, payPaid)
	x.opens(three, 0)
	if x.succeeded() != 3 || x.charges() != 2 {
		t.Fatal(x.succeeded(), "payments and", x.charges(), "charges")
	}
}

// A card pays what the customer agreed to, and nothing that was open before.
func TestPayingBySavedCardOnlyWhatWasAgreed(t *testing.T) {
	x := newPlans(t)
	old := x.bill(1, -40)
	now := x.bill(1, 0)
	to := x.zoe.post(fmt.Sprintf("/portal/offers/%d/pay", now), 303, "amount", "20", "save", "yes").to
	at := goesTo.FindStringSubmatch(x.zoe.get(to, 200).h.Get("Refresh"))[1]
	x.m.pays(at[strings.LastIndex(at, "/")+1:], "card")
	next := x.bill(1, 2)
	for range 4 {
		x.later(24 * time.Hour)
		x.round()
	}
	x.opens(now, 100)
	x.opens(old, 120)
	x.opens(next, 0)
	x.autos(payPaid)
	x.again()
	lacks(t, x.zoe.get(fmt.Sprintf("/portal/offers/%d", old), 200).body, "4242")

	// A plan that ended keeps its last document, where the card can be stopped.
	last := x.bill(1, 3)
	x.ends(1)
	x.zoe.get("/portal/plans/1", 404)
	x.later(2 * time.Minute)
	x.round()
	if x.a.state.find("cards", 1)["status"] != "In use" {
		t.Fatal("the card went before the last document")
	}
	page := fmt.Sprintf("/portal/offers/%d", last)
	holds(t, x.zoe.get(page, 200).body, "Stop, and remove the card", "pays this automatically on")
	x.zoe.post(page, 303, "do", "stop_card")
	lacks(t, x.zoe.get(page, 200).body, "Stop, and remove the card", "pays this automatically on")
	x.later(5 * 24 * time.Hour)
	x.round()
	x.opens(last, 120)
	x.autos(payPaid)
}

func TestPayingBySavedCardUntilTheEnd(t *testing.T) {
	x := newPlans(t)
	x.saves(1)
	last := x.bill(1, 1)
	// A document that was dropped keeps its amount, and nobody has to pay it.
	void := x.bill(1, 1)
	x.changes("offers", void, `"ofr_status":"Declined"`, "ofr")
	x.ends(1)
	x.later(25 * time.Hour)
	x.round()
	x.opens(last, 0)
	x.later(2 * time.Minute)
	x.round()
	x.later(2 * time.Minute)
	x.round()
	if card := x.a.state.find("cards", 1); card["status"] != "Removed" || !x.m.gone[card["method"].(string)] {
		t.Fatal("nothing is due any more, and the card stays", card)
	}
}

func TestPayingBySavedCardIsChecked(t *testing.T) {
	for _, c := range [][3]string{
		{`"Label":"crd_name"`, `"Label":"crd_detail"`, "crd_detail"},
		{`"Gone":"Removed"`, `"Gone":"Lost"`, "Lost"},
		{`"Card":"pln_crd_fk"`, `"Card":"pln_shp_fk"`, "pln_shp_fk"},
		{`"Due":"ofr_due"`, `"Due":"ofr_name"`, "ofr_name"},
		{`"Scope":"going","Void"`, `"Scope":"gone","Void"`, "gone"},
		{`"Agreements":{"offers"`, `"Agreements":{"plans"`, "plans"},
		{`"Auto":"onl_auto"`, `"Auto":"onl_nothing"`, "onl_nothing"},
	} {
		a, e := Open(Options{Dir: payingApp(t, planned(c[0], c[1])...), File: filepath.Join(t.TempDir(), "state.json"), HoldSchedules: true})
		if e == nil {
			a.Close()
		}
		if e == nil || !strings.Contains(e.Error(), c[2]) {
			t.Error(c[1], "gave", e)
		}
	}
}

// Who paid by hand and got the money back does not lose it again to the card.
func TestPayingBySavedCardAfterARefundByHand(t *testing.T) {
	x := newPlans(t)
	x.saves(1)
	two := x.bill(1, 5)
	x.m.pays(x.begin(x.zoe, two, "120"), "card")
	x.later(2 * time.Minute)
	x.round()
	x.opens(two, 0)
	x.d.post("boss", "/api/backs", `{"bck_onl_fk":2,"bck_amount":120}`, 200)
	for range 2 {
		x.later(6 * time.Minute)
		x.round()
	}
	x.opens(two, 120)
	for range 8 {
		x.later(24 * time.Hour)
		x.round()
	}
	x.autos()
	x.opens(two, 120)
	if x.charges() != 0 {
		t.Fatal(x.charges(), "charges")
	}
}
