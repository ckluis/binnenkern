package binnenkern

import (
	"context"
	"fmt"
	"maps"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// another makes room for one more workspace in a test. The database has only one,
// so the next ones are kept in files.
func another(t *testing.T) { t.Setenv("BK_PORTAL_TEST_DATABASE", "") }

// paid is an offer that Zoe paid, and what the provider knows about it.
func (x *counter) paid(how string) (offer int, intent Row) {
	x.t.Helper()
	offer = x.offer(1, "Lamps", true)
	cs := x.begin(x.zoe, offer, "120")
	x.m.pays(cs, how)
	x.later(2 * time.Minute)
	x.round()
	return offer, x.m.intents[x.m.sessions[cs]["payment_intent"].(string)]
}

func TestPayingCountsLikeStripe(t *testing.T) {
	for code, want := range map[string]int64{"USD": 10000, "HUF": 10000, "IDR": 10000, "COP": 10000, "PKR": 10000, "RSD": 10000, "TWD": 10000, "ISK": 10000, "UGX": 10000, "JPY": 100, "KRW": 100, "CLP": 100, "VND": 100, "XAF": 100, "MGA": 100, "KWD": 0, "BHD": 0, "ABC": 0} {
		n, ok := stripeUnits(100, code)
		if n != want || ok != (want > 0) {
			t.Error(code, "is sent as", n, ok)
		}
		if ok && stripeAmount(n, code) != 100 {
			t.Error(code, "comes back as", stripeAmount(n, code))
		}
	}
	if _, ok := stripeUnits(10.5, "JPY"); ok {
		t.Error("half a yen")
	}
}

// A bank debit can fail days after it was paid.
func TestPayingFailsAfterwards(t *testing.T) {
	x := newCounter(t, true)
	one, pi := x.paid("debit")
	started := x.clock()
	x.later(6 * 24 * time.Hour)
	charge := pi["latest_charge"].(Row)
	pi["status"], charge["status"] = "succeeded", "succeeded"
	charge["balance_transaction"] = x.m.balance(12000, 200, "usd")
	x.m.event("payment_intent.succeeded", pi)
	x.round()
	x.opens(one, 0)
	if day := x.a.state.find("moves", 1)["date"]; day != x.clock().Format(time.DateOnly) || day == started.Format(time.DateOnly) {
		t.Fatal("booked on", day)
	}
	x.later(3 * 24 * time.Hour)
	charge["status"], charge["failure_balance_transaction"] = "failed", x.m.balance(-12000, 400, "usd")
	x.m.event("charge.failed", charge)
	x.m.events[len(x.m.events)-1]["data"].(Row)["object"] = Row{"id": charge["id"], "object": "charge", "payment_intent": pi["id"]}
	x.later(6 * time.Minute)
	x.round()
	x.moves("Payment 120 Booked fee 2", "Failed 120 Booked fee 4")
	x.opens(one, 120)
}

func TestPayingDisputeInAnotherCurrency(t *testing.T) {
	x := newCounter(t, true)
	one, pi := x.paid("card")
	d := Row{"id": "dp_1", "object": "dispute", "status": "needs_response", "amount": int64(11000), "currency": "eur", "created": x.clock().Unix(), "payment_intent": pi["id"], "balance_transactions": []Row{x.m.balance(-12500, 1500, "usd")}}
	x.m.disputes = append(x.m.disputes, d)
	x.m.event("charge.dispute.created", d)
	x.later(6 * time.Minute)
	x.round()
	// What the bank took above the payment is a cost.
	x.moves("Payment 120 Booked fee 2.05", "Dispute 120 Booked fee 20")
	x.opens(one, 120)
	// A part comes back.
	d["status"], d["balance_transactions"] = "won", append(d["balance_transactions"].([]Row), x.m.balance(5000, 0, "usd"))
	x.m.event("charge.dispute.closed", d)
	x.later(6 * time.Minute)
	x.round()
	x.moves("Payment 120 Booked fee 2.05", "Dispute 120 Booked fee 20", "Returned 50 Booked fee 0")
	x.opens(one, 70)
}

const feeField = `{"name":"mov_fee_in","label":"Fee in","type":"string","description":"A field.","derived":true,"optional":true`

// A fee in a currency that nobody knows here does not stop the money itself.
// Somebody hears of it, and Stripe is not asked every second.
func TestPayingWhatCannotBeKept(t *testing.T) {
	x := newCounter(t, true, feeField+`}`, feeField+`,"enum":["USD"]}`)
	one := x.offer(1, "Lamps", true)
	cs := x.begin(x.zoe, one, "120")
	x.m.pays(cs, "card")
	charge := x.m.intents[x.m.sessions[cs]["payment_intent"].(string)]["latest_charge"].(Row)
	good := charge["balance_transaction"]
	charge["balance_transaction"] = x.m.balance(400000, 9000, "thb")
	x.later(2 * time.Minute)
	x.round()
	x.moves("Payment 120 Booked")
	x.opens(one, 0)
	holds(t, x.payment(1)["detail"].(string), "cannot be kept here")
	n := len(x.m.calls)
	for range 60 {
		x.later(time.Second)
		x.round()
	}
	if len(x.m.calls)-n > 2 {
		t.Fatal(len(x.m.calls)-n, "calls in a minute")
	}
	charge["balance_transaction"] = good
	x.later(2 * time.Hour)
	x.round()
	x.moves("Payment 120 Booked", "Fee 0 Booked fee 2.05")
	if y := x.payment(1); y["detail"] != nil {
		t.Fatal(y)
	}
}

// Money that cannot be kept at all is not asked for once more, by nobody.
func TestPayingIsNotAskedTwice(t *testing.T) {
	x := newCounter(t, true, planned(`{"name":"mov_key","label":"Key","type":"string"`, `{"name":"mov_key","label":"Key","limit":4,"type":"string"`)...)
	x.d.post("boss", "/api/plans", `{"pln_name":"Lamps","pln_shp_fk":1}`, 200)
	one := x.bill(1, 0)
	x.m.pays(x.begin(x.zoe, one, "120"), "card")
	for range 3 {
		x.later(2 * time.Hour)
		x.round()
	}
	if y := x.payment(1); y["status"] != payWorking || y["waits"] != true || x.a.state.size("moves") != 0 {
		t.Fatal(y)
	}
	holds(t, x.payment(1)["detail"].(string), "cannot be kept here")
	x.zoe.post(fmt.Sprintf("/portal/offers/%d/pay", one), 422, "amount", "120")
	// After two days it is for people to decide.
	x.later(49 * time.Hour)
	x.round()
	if y := x.payment(1); y["status"] != payWorking || y["waits"] == true {
		t.Fatal(y)
	}
}

// A page that is open while the account changes and that nobody can close any
// more stays in the way until it is over, and then somebody decides.
func TestPayingPageOfAnotherAccount(t *testing.T) {
	x := newCounter(t, true)
	one := x.offer(1, "Lamps", true)
	x.begin(x.zoe, one, "120")
	x.m.other("acct_another")
	x.connect(200, "do", "key", "mode", "test", "key", mockOther)
	x.connect(200, "do", "settings", "into", "1", "party", "1")
	x.later(5 * time.Minute)
	x.round()
	if y := x.payment(1); y["status"] != payOpen || y["waits"] != true {
		t.Fatal(y)
	}
	holds(t, x.zoe.post(fmt.Sprintf("/portal/offers/%d/pay", one), 422, "amount", "120").body, "still checking an earlier payment")
	x.later(2 * time.Hour)
	x.round()
	if y := x.payment(1); y["status"] != payOpen || y["waits"] == true {
		t.Fatal(y)
	}
}

// Stripe does not know the newest page any more, and it is the same account.
func TestPayingKnowsItsAccount(t *testing.T) {
	x := newPlans(t)
	x.m.lacks = "/v1/account"
	x.connect(200, "do", "secret", "secret", mockSecret)
	x.connect(200, "do", "key", "mode", "test", "key", mockKey)
	if y := x.a.payKept.value; y.Secret != "" || !y.Unsigned {
		t.Fatal("nobody hears that the secret went")
	}
	x.connect(200, "do", "settings", "into", "1", "party", "1")
	x.connect(200, "do", "secret", "secret", mockSecret)
	x.saves(1)
	name := x.a.payKept.value.Account
	delete(x.m.sessions, x.begin(x.zoe, x.offer(1, "Lamps", true), "120"))
	x.later(3 * time.Hour)
	x.round()
	x.connect(200, "do", "key", "mode", "test", "key", mockKey)
	if y := x.a.payKept.value; y.Account != name || y.Secret == "" || y.Unsigned {
		t.Fatal("another account", y.Account, name)
	}
}

// Another account knows nothing about what was paid with the one before.
func TestPayingWithAnotherAccount(t *testing.T) {
	for _, silent := range []bool{false, true} {
		x := newPlans(t)
		if silent {
			// The key may not say whose it is.
			x.m.lacks = "/v1/account"
			x.connect(200, "do", "key", "mode", "test", "key", mockKey)
			x.connect(200, "do", "settings", "into", "1", "party", "1")
			x.connect(200, "do", "secret", "secret", mockSecret)
		}
		x.saves(1)
		name := x.a.payKept.value.Account
		two := x.bill(1, 0)
		x.m.lost = true
		x.later(2 * time.Minute)
		x.round()
		x.m.lost = false
		x.autos(payStarting)
		back := x.m.other("acct_another")
		x.connect(200, "do", "key", "mode", "test", "key", mockOther)
		if now := x.a.payKept.value; now.Account == name || now.Secret != "" {
			t.Fatal(silent, "the same account", now.Account)
		}
		x.connect(200, "do", "settings", "into", "1", "party", "1")
		x.later(5 * time.Minute)
		x.round()
		// Nobody knows how it ended, so nobody pays it again.
		x.autos(payStarting)
		if y := x.payment(2); y["waits"] == true || y["detail"] != "This was started with another key, so nobody can ask how it ended." {
			t.Fatal(silent, y)
		}
		x.zoe.post(fmt.Sprintf("/portal/offers/%d/pay", two), 422, "amount", "120")
		// A refund does not go out there either.
		x.d.post("boss", "/api/backs", `{"bck_onl_fk":1,"bck_amount":30}`, 200)
		x.round()
		if y := x.a.state.find("backs", 1); y["status"] != "Refused" {
			t.Fatal(silent, y)
		}
		holds(t, x.a.state.find("backs", 1)["detail"].(string), "Look there")
		if x.m.lacks == "" && len(x.m.refunds) > 0 || x.succeeded() != 0 {
			t.Fatal("the other account did something")
		}
		// The first account comes back, and knows it all.
		back()
		x.connect(200, "do", "key", "mode", "test", "key", mockKey)
		if now := x.a.payKept.value; now.Account != name {
			t.Fatal(silent, "another account", now.Account, name)
		}
		x.connect(200, "do", "settings", "into", "1", "party", "1")
		x.later(5 * time.Minute)
		x.round()
		x.autos(payPaid)
		x.opens(two, 0)
		if x.succeeded() != 2 {
			t.Fatal(x.succeeded(), "payments")
		}
		another(t)
	}
}

// A dispute that was won leaves nothing to pay, also when the rate moved.
func TestPayingDisputeWonAtAnotherRate(t *testing.T) {
	x := newCounter(t, true)
	x.d.post("boss", "/api/offers", `{"ofr_name":"Lamps","ofr_shp_fk":1,"ofr_currency":"JPY","ofr_price":12000,"ofr_status":"Sent","offer_lines":[{"ofl_name":"Lamp","ofl_price":12000}]}`, 200)
	one := x.a.state.size("offers")
	cs := x.begin(x.zoe, one, "12000")
	x.m.pays(cs, "card")
	x.later(2 * time.Minute)
	x.round()
	x.opens(one, 0)
	d := Row{"id": "dp_1", "object": "dispute", "status": "needs_response", "amount": int64(12000), "currency": "jpy", "created": x.clock().Unix(), "payment_intent": x.m.sessions[cs]["payment_intent"], "balance_transactions": []Row{x.m.balance(-8000, 1500, "usd")}}
	x.m.disputes = append(x.m.disputes, d)
	x.m.event("charge.dispute.created", d)
	x.later(6 * time.Minute)
	x.round()
	x.opens(one, 12000)
	d["status"], d["balance_transactions"] = "won", append(d["balance_transactions"].([]Row), x.m.balance(7800, 0, "usd"))
	x.m.event("charge.dispute.closed", d)
	x.later(6 * time.Minute)
	x.round()
	x.opens(one, 0)
}

// What was left open in a test does not stand in the way of real money.
func TestPayingAfterATest(t *testing.T) {
	for _, how := range []string{"", "debit"} {
		x := newCounter(t, true)
		one := x.offer(1, "Lamps", true)
		if cs := x.begin(x.zoe, one, "120"); how != "" {
			x.m.pays(cs, how)
		}
		x.later(2 * time.Minute)
		x.round()
		x.connect(200, "do", "key", "mode", "live", "sure", "yes", "key", mockLive)
		x.connect(200, "do", "settings", "into", "1")
		x.zoe.post(fmt.Sprintf("/portal/offers/%d/pay", one), 303, "amount", "120")
		x.later(2 * time.Minute)
		x.round()
		if x.payment(1)["status"] != payEnded || x.payment(2)["status"] != payOpen || x.payment(2)["test"] == true {
			t.Fatal(how, x.payment(1), x.payment(2))
		}
		another(t)
	}
	// A page that Stripe does not know any more is over within the hour.
	x := newCounter(t, true)
	one := x.offer(1, "Lamps", true)
	cs := x.begin(x.zoe, one, "120")
	delete(x.m.sessions, cs)
	x.later(2 * time.Minute)
	x.round()
	x.later(2 * time.Hour)
	x.round()
	if x.payment(1)["status"] != payEnded {
		t.Fatal(x.payment(1))
	}
	x.begin(x.zoe, one, "100")
}

// The answer to a refund was lost, and Stripe forgot by the time it is asked again.
func TestPayingRefundsOnce(t *testing.T) {
	x := newCounter(t, true)
	x.paid("card")
	x.d.post("boss", "/api/backs", `{"bck_onl_fk":1,"bck_amount":30}`, 200)
	x.m.lost = true
	provider, conn, e := x.a.payProvider()
	if e != nil {
		t.Fatal(e)
	}
	x.a.sendRefund(t.Context(), provider, conn, 1)
	x.a.paysOnline.wakes, x.m.lost, x.m.known = nil, false, map[string][]byte{}
	x.later(26 * time.Hour)
	x.round()
	x.later(6 * time.Minute)
	x.round()
	if len(x.m.refunds) != 1 {
		t.Fatal(len(x.m.refunds), "refunds")
	}
	x.moves("Payment 120 Booked fee 2.05", "Refund 30 Booked fee 0")
}

// A refund that does not reach the customer is told.
func TestPayingRefundsThatFail(t *testing.T) {
	for _, status := range []string{"canceled", "failed"} {
		x := newCounter(t, true)
		x.paid("card")
		x.d.post("boss", "/api/backs", `{"bck_onl_fk":1,"bck_amount":30}`, 200)
		x.round()
		re := x.m.refunds[0]
		if re["status"] = status; status == "canceled" {
			delete(re, "balance_transaction")
		} else {
			re["failure_balance_transaction"] = x.m.balance(3000, 0, "usd")
		}
		x.m.events = slices.DeleteFunc(x.m.events, func(v Row) bool { return v["type"] == "refund.created" })
		x.m.event("refund.failed", re)
		x.later(6 * time.Minute)
		x.round()
		if y := x.a.state.find("backs", 1); y["status"] != "Refused" || y["detail"] != "The money did not reach the customer." {
			t.Fatal(status, y)
		}
		x.opens(1, 0)
		another(t)
	}
}

// A key that cannot be read any more is said once, and not every second.
func TestPayingWithoutAReadableKey(t *testing.T) {
	x := newCounter(t, true)
	x.begin(x.zoe, x.offer(1, "Lamps", true), "120")
	x.a.payKept.value.Key = "nonsense"
	x.later(2 * time.Minute)
	said := 0
	for range 30 {
		x.later(time.Second)
		if x.a.payRound(t.Context()) != nil {
			said++
		}
	}
	if said != 1 {
		t.Fatal("said", said, "times")
	}
}

// Two movements that are new in one look are both kept.
func TestPayingTwoMovementsAtOnce(t *testing.T) {
	x := newCounter(t, true)
	one := x.offer(1, "Lamps", true)
	cs := x.begin(x.zoe, one, "120")
	x.m.pays(cs, "card")
	pi := x.m.sessions[cs]["payment_intent"].(string)
	x.m.back(pi, 2000, "")
	x.later(2 * time.Minute)
	x.round()
	x.moves("Payment 120 Booked fee 2.05", "Refund 20 Booked fee 0")
	x.opens(one, 20)
	x.m.back(pi, 1000, "")
	x.m.back(pi, 500, "")
	x.later(2 * time.Hour)
	x.connect(200, "do", "ask")
	x.round()
	x.moves("Payment 120 Booked fee 2.05", "Refund 20 Booked fee 0", "Refund 10 Booked fee 0", "Refund 5 Booked fee 0")
	x.opens(one, 35)
}

// The fee that comes later is asked for before another account takes over, and
// when the first one is back.
func TestPayingFeeOfAnotherAccount(t *testing.T) {
	x := newCounter(t, true)
	x.m.late = true
	one := x.offer(1, "Lamps", true)
	cs := x.begin(x.zoe, one, "120")
	x.m.pays(cs, "card")
	x.later(2 * time.Minute)
	x.round()
	x.moves("Payment 120 Booked")
	back := x.m.other("acct_another")
	x.connect(200, "do", "key", "mode", "test", "key", mockOther)
	x.later(5 * time.Minute)
	x.round()
	holds(t, x.payment(1)["detail"].(string), "costs may be missing")
	back()
	x.m.intents[x.m.sessions[cs]["payment_intent"].(string)]["latest_charge"].(Row)["balance_transaction"] = x.m.balance(12000, 205, "usd")
	x.connect(200, "do", "key", "mode", "test", "key", mockKey)
	x.connect(200, "do", "settings", "into", "1", "party", "1")
	x.later(5 * time.Minute)
	x.round()
	if n := x.a.state.size("moves"); n != 2 || x.payment(1)["detail"] != nil {
		t.Fatal(n, x.payment(1))
	}
	x.opens(one, 0)
}

// The account changes while a page of the first one is made.
func TestPayingPageWhileTheAccountChanges(t *testing.T) {
	x := newCounter(t, true)
	one := x.offer(1, "Lamps", true)
	x.m.during = func() {
		x.m.other("acct_another")
		x.connect(200, "do", "key", "mode", "test", "key", mockOther)
		x.connect(200, "do", "settings", "into", "1", "party", "1")
		x.round()
	}
	x.zoe.post(fmt.Sprintf("/portal/offers/%d/pay", one), 422, "amount", "120")
	for range 3 {
		if y := x.payment(1); y["status"] != payOpen || y["waits"] != true {
			t.Fatal(y)
		}
		x.zoe.post(fmt.Sprintf("/portal/offers/%d/pay", one), 422, "amount", "120")
		x.later(10 * time.Minute)
		x.round()
	}
	x.later(2 * time.Hour)
	x.round()
	if y := x.payment(1); y["status"] != payOpen || y["waits"] == true {
		t.Fatal(y)
	}
}

// Money that arrives after days and cannot be kept is tried for two days more.
func TestPayingLateMoneyThatCannotBeKept(t *testing.T) {
	x := newCounter(t, true, planned(`{"name":"mov_key","label":"Key","type":"string"`, `{"name":"mov_key","label":"Key","limit":4,"type":"string"`)...)
	x.d.post("boss", "/api/plans", `{"pln_name":"Lamps","pln_shp_fk":1}`, 200)
	cs := x.begin(x.zoe, x.bill(1, 0), "120")
	x.m.pays(cs, "debit")
	x.later(5 * 24 * time.Hour)
	pi := x.m.intents[x.m.sessions[cs]["payment_intent"].(string)]
	charge := pi["latest_charge"].(Row)
	x.m.sessions[cs]["payment_status"], pi["status"], charge["status"] = "paid", "succeeded", "succeeded"
	charge["balance_transaction"] = x.m.balance(12000, 205, "usd")
	x.round()
	if y := x.payment(1); y["status"] != payWorking || y["waits"] != true {
		t.Fatal(y)
	}
	holds(t, x.payment(1)["detail"].(string), "cannot be kept here")
	x.later(49 * time.Hour)
	x.round()
	if y := x.payment(1); y["status"] != payWorking || y["waits"] == true {
		t.Fatal(y)
	}
}

// A card that cannot be kept does not stop the payment.
func TestPayingWhenTheCardCannotBeKept(t *testing.T) {
	x := newCounter(t, true, planned(`{"name":"crd_name","label":"Name","type":"string"`, `{"name":"crd_name","label":"Name","limit":3,"type":"string"`)...)
	x.d.post("boss", "/api/plans", `{"pln_name":"Lamps","pln_shp_fk":1}`, 200)
	x.saves(1)
	x.moves("Payment 120 Booked fee 2.05")
	if y := x.payment(1); y["status"] != payPaid || x.a.state.size("cards") != 0 {
		t.Fatal(y)
	}
	holds(t, x.payment(1)["detail"].(string), "card could not be saved")
}

// Whoever disconnects does not start a charge that never arrived.
func TestPayingNoChargeWhenDisconnecting(t *testing.T) {
	x := newPlans(t)
	x.saves(1)
	two := x.bill(1, 0)
	x.m.down = true
	x.later(2 * time.Minute)
	x.round()
	x.m.down = false
	x.autos(payStarting)
	n := x.succeeded()
	x.connect(200, "do", "disconnect")
	x.autos(payEnded)
	x.opens(two, 120)
	if x.succeeded() != n {
		t.Fatal("the card was charged")
	}
}

// What was paid and has its costs is over, whoever connects next.
func TestPayingNothingMissingAfterAnotherAccount(t *testing.T) {
	x := newCounter(t, true)
	x.paid("card")
	x.later(2 * time.Minute)
	x.round()
	// Something is still asked about it.
	x.m.other("acct_another")
	x.a.wake(1)
	x.connect(200, "do", "key", "mode", "test", "key", mockOther)
	x.later(5 * time.Minute)
	x.round()
	if y := x.payment(1); y["status"] != payPaid || y["waits"] == true || y["detail"] != nil {
		t.Fatal(y)
	}
	another(t)

	// A test that is over leaves what was paid as it is.
	x = newCounter(t, true)
	x.m.late = true
	x.paid("card")
	x.later(2 * time.Minute)
	x.round()
	x.connect(200, "do", "key", "mode", "live", "sure", "yes", "key", mockLive)
	x.later(time.Hour)
	x.round()
	if y := x.payment(1); y["status"] != payPaid || y["waits"] == true {
		t.Fatal(y)
	}
}

// The card of one customer pays nothing for another, neither a document nor an
// agreement that somebody gave to them.
func TestPayingCardStaysWithItsCustomer(t *testing.T) {
	// Without the link that says so, an offer and its plan can differ.
	x := newCounter(t, true, planned(`{"name":"pln_shp_fk",`, `{"name":"pln_shp_fk","loose":true,`)...)
	x.d.post("boss", "/api/plans", `{"pln_name":"Lamps","pln_shp_fk":1}`, 200)
	x.saves(1)
	x.d.post("boss", "/api/shops", `{"shp_name":"Other"}`, 200)
	other := x.a.state.size("shops")
	give := func(route, prefix string, id, to int) {
		t.Helper()
		x.d.send("boss", "PATCH", fmt.Sprintf("/api/%s/%d", route, id), "application/json", strings.NewReader(fmt.Sprintf(`{"%s_version":%d,"%s_shp_fk":%d}`, prefix, num(x.a.state.find(route, id)["version"]), prefix, to)), 200)
	}
	tries := func() {
		t.Helper()
		x.later(2 * time.Minute)
		x.round()
	}
	two := x.bill(1, 0)
	give("offers", "ofr", two, other)
	tries()
	x.opens(two, 120)
	x.autos()

	three := x.bill(1, 0)
	give("plans", "pln", 1, other)
	tries()
	x.opens(three, 120)
	x.autos()

	// Back with its own customer the card pays again, once.
	give("plans", "pln", 1, 1)
	tries()
	tries()
	x.opens(two, 120)
	x.opens(three, 0)
	x.autos(payPaid)
	if x.charges() != 1 {
		t.Fatal(x.charges(), "charges")
	}
}

// What was on a void document can come back on the next one. The card takes
// nothing that the customer took back, or that is on its way already.
func TestPayingCardAfterAVoidDocument(t *testing.T) {
	x := newPlans(t)
	x.saves(1)
	void := func(id int) {
		t.Helper()
		x.d.send("boss", "PATCH", fmt.Sprintf("/api/offers/%d", id), "application/json", strings.NewReader(fmt.Sprintf(`{"ofr_version":%d,"ofr_status":"Declined"}`, num(x.a.state.find("offers", id)["version"]))), 200)
	}
	tries := func() {
		t.Helper()
		for range 3 {
			x.later(2 * time.Minute)
			x.round()
		}
	}
	// A void document without a payment changes nothing.
	void(x.bill(1, 5))
	x.bill(1, 0)
	tries()
	x.autos(payPaid)

	// This one is being paid when it becomes void.
	four := x.bill(1, 5)
	x.again()
	cs := x.begin(x.zoe, four, "120")
	x.m.pays(cs, "debit")
	tries()
	void(four)
	five := x.bill(1, 0)
	tries()
	x.opens(five, 120)
	x.autos(payPaid)
	if s := x.a.state.find("cards", 1)["status"]; s != "In use" {
		t.Fatal("the card is", s)
	}

	// Its money arrives after all.
	pi := x.m.sessions[cs]["payment_intent"].(string)
	x.m.sessions[cs]["payment_status"], x.m.intents[pi]["status"] = "paid", "succeeded"
	x.m.intents[pi]["latest_charge"].(Row)["status"] = "succeeded"
	x.later(24 * time.Hour)
	tries()
	x.opens(five, 120)
	x.autos(payPaid)
	if card := x.a.state.find("cards", 1); card["status"] != "Removed" || !strings.HasPrefix(card["detail"].(string), "A void document") {
		t.Fatal("the card is", card)
	}
}

// A page that was open before can still save a card after that. The card pays
// nothing, and the provider forgets it.
func TestPayingCardFromAnOlderPage(t *testing.T) {
	x := newPlans(t)
	one, two := x.bill(1, 5), x.bill(1, 5)
	debit := x.begin(x.zoe, one, "120")
	x.m.pays(debit, "debit")
	x.later(2 * time.Minute)
	x.round()
	to := x.zoe.post(fmt.Sprintf("/portal/offers/%d/pay", two), 303, "amount", "120", "save", "yes").to
	at := goesTo.FindStringSubmatch(x.zoe.get(to, 200).h.Get("Refresh"))
	x.d.send("boss", "PATCH", fmt.Sprintf("/api/offers/%d", one), "application/json", strings.NewReader(fmt.Sprintf(`{"ofr_version":%d,"ofr_status":"Declined"}`, num(x.a.state.find("offers", one)["version"]))), 200)
	pi := x.m.sessions[debit]["payment_intent"].(string)
	x.m.sessions[debit]["payment_status"], x.m.intents[pi]["status"] = "paid", "succeeded"
	x.m.intents[pi]["latest_charge"].(Row)["status"] = "succeeded"
	x.later(20 * time.Minute)
	x.round()
	x.m.pays(at[1][strings.LastIndex(at[1], "/")+1:], "card")
	for range 3 {
		x.later(2 * time.Minute)
		x.round()
	}
	x.opens(two, 0)
	card := x.a.state.find("cards", 1)
	if card == nil || card["status"] != "Removed" || len(x.m.gone) != 1 || x.a.state.find("plans", 1)["card"] != nil {
		t.Fatal(card, x.m.gone, x.a.state.find("plans", 1))
	}
	three := x.bill(1, 0)
	x.later(2 * time.Minute)
	x.round()
	x.opens(three, 120)
	x.autos()
}

// The provider tells once that money went back. When there is no time left to
// look at a payment after that, a later round still does.
func TestPayingNewsWithoutTime(t *testing.T) {
	x := newCounter(t, true)
	_, intent := x.paid("card")
	x.later(time.Hour)
	x.round()
	x.moves("Payment 120 Booked fee 2.05")
	forget := func() {
		// Another server goes on, which knows only what is saved.
		p := &x.a.paysOnline
		p.wakes, p.asked = nil, time.Time{}
	}
	x.m.back(intent["id"].(string), 4000, "")
	provider, conn, e := x.a.payProvider()
	if e != nil {
		t.Fatal(e)
	}
	if e = x.a.payNews(t.Context(), provider, conn, map[int]bool{}); e != nil {
		t.Fatal(e)
	}
	forget()
	x.later(25 * time.Minute)
	x.round()
	x.moves("Payment 120 Booked fee 2.05", "Refund 40 Booked fee 0")

	// The same for a refund that was asked for here, also when no news comes.
	x.d.post("boss", "/api/backs", `{"bck_onl_fk":1,"bck_amount":30}`, 200)
	if e = x.a.sendRefund(t.Context(), provider, conn, 1); e != nil {
		t.Fatal(e)
	}
	forget()
	x.m.events = nil
	x.later(25 * time.Minute)
	x.round()
	x.moves("Payment 120 Booked fee 2.05", "Refund 40 Booked fee 0", "Refund 30 Booked fee 0")
	if y := x.payment(1); y["waits"] == true && x.clock().Sub(x.a.cashier().time(y, x.a.cashier().Payments.Next)) >= 0 {
		t.Fatal("it is asked for without end: ", y)
	}
}

// A provider can need seconds for each answer, and one look at a payment asks
// several things. A pass whose time is up leaves the payment due, and the next
// one goes on as long as answers come.
func TestPayingWithASlowProvider(t *testing.T) {
	x := newCounter(t, true)
	offer := x.offer(1, "Lamps", true)
	x.m.pays(x.begin(x.zoe, offer, "120"), "card")
	x.later(2 * time.Minute)
	takes := func(d time.Duration) {
		x.m.mu.Lock()
		x.m.takes = d
		x.m.mu.Unlock()
	}
	takes(700 * time.Millisecond)
	due := x.payment(1)["next"]
	pass := x.a.inPass(t.Context())
	turn, cancel := context.WithTimeout(pass, 1800*time.Millisecond)
	defer cancel()
	for range 2 {
		// The news comes first, and can take all the time.
		x.a.payTurn(turn)
	}
	if y := x.payment(1); turn.Err() == nil || due == nil || y["next"] != due || y["waits"] != true {
		t.Fatal("the payment has to wait for what the pass had no time for: ", due, y)
	}
	x.opens(offer, 120)
	more, cancel := payTime(pass, turn, 1)
	defer cancel()
	if e := x.a.payTurn(more); e != nil || more.Err() != nil {
		t.Fatal(e, more.Err())
	}
	x.opens(offer, 0)
	x.moves("Payment 120 Booked fee 2.05")

	// A provider that is away for one payment puts off that one.
	offer = x.offer(1, "Chairs", true)
	x.begin(x.zoe, offer, "120")
	x.later(2 * time.Minute)
	takes(0)
	x.m.mu.Lock()
	x.m.down = true
	x.m.mu.Unlock()
	due = x.payment(2)["next"]
	x.a.payTurn(pass)
	if x.payment(2)["next"] == due {
		t.Fatal("a payment without an answer is asked at every pass")
	}
	if same, _ := payTime(pass, turn, 0); same != turn {
		t.Fatal("the first try lasts longer than the rest")
	}
}

// Refunds and news that a pass had no time for are asked for again by the next
// one, which has longer.
func TestPayingBackWithASlowProvider(t *testing.T) {
	x := newCounter(t, true)
	x.paid("card")
	takes := func(d time.Duration) {
		x.m.mu.Lock()
		x.m.takes = d
		x.m.mu.Unlock()
	}
	pass := x.a.inPass(t.Context())
	brief := func() {
		t.Helper()
		turn, cancel := context.WithTimeout(pass, 300*time.Millisecond)
		defer cancel()
		x.a.payTurn(turn)
		if turn.Err() == nil {
			t.Fatal("there was time enough")
		}
	}
	longer := func() {
		t.Helper()
		turn, cancel := payTime(pass, pass, 1)
		defer cancel()
		if e := x.a.payTurn(turn); e != nil || turn.Err() != nil {
			t.Fatal(e, turn.Err())
		}
	}
	x.later(time.Hour)
	longer() // Nothing else is due after this.
	x.d.post("boss", "/api/backs", `{"bck_onl_fk":1,"bck_amount":30}`, 200)
	x.a.paysOnline.wakes = nil
	back := func() Row { return x.a.state.find("backs", 1) }
	before := maps.Clone(back())
	takes(800 * time.Millisecond)
	brief()
	if !reflect.DeepEqual(before, back()) {
		t.Fatal("a refund that was cut off has to stay due: ", before, back())
	}
	longer()
	takes(0)
	if len(x.m.refunds) != 1 {
		t.Fatal(len(x.m.refunds), "refunds")
	}
	x.round()
	x.moves("Payment 120 Booked fee 2.05", "Refund 30 Booked fee 0")

	x.later(time.Hour)
	longer()
	x.later(time.Hour)
	asked := x.a.paysOnline.asked
	takes(800 * time.Millisecond)
	brief()
	if x.a.paysOnline.asked != asked {
		t.Fatal("news that was cut off counts as read")
	}
	// Time that was longer and still not enough leaves the news for later, so
	// that the payments get their turn.
	turn, cancel := whileAnswers(pass, 300*time.Millisecond, time.Minute)
	defer cancel()
	x.a.payTurn(turn)
	if turn.Err() == nil || x.a.paysOnline.asked == asked {
		t.Fatal("the news keeps the payments waiting")
	}
}

// Refunds or news that never get an answer can take all the time of a pass. The
// next one then begins with the payments and the saved cards, and the one after
// that with the others again. In a database each pass opens the workspace anew,
// with only what earlier passes kept.
func TestPayingWhenOneQuestionHangs(t *testing.T) {
	for _, hangs := range []string{"POST /v1/refunds", "GET /v1/events"} {
		t.Run(path.Base(hangs), func(t *testing.T) {
			if strings.HasPrefix(hangs, "GET") {
				another(t)
			}
			x := newPlans(t)
			x.saves(1)
			bill := x.bill(1, 5)
			x.later(5 * 24 * time.Hour)
			x.again()
			offer := x.offer(1, "Lamps", true)
			x.m.pays(x.begin(x.zoe, offer, "120"), "card")
			x.d.post("boss", "/api/backs", `{"bck_onl_fk":1,"bck_amount":30}`, 200)
			x.later(2 * time.Minute)
			// pass gives what was asked until the time was over.
			pass := func() []string {
				t.Helper()
				x.a.paysOnline.wakes = nil
				turn, cancel := context.WithTimeout(x.a.inPass(t.Context()), 20*time.Second)
				defer cancel()
				x.m.mu.Lock()
				x.m.hangs, x.m.hung = hangs, cancel
				before := len(x.m.calls)
				x.m.mu.Unlock()
				if x.a.db == nil {
					x.a.payTurn(turn)
				} else {
					defer x.a.leaveOutside()
					clear(x.a.outsideMemory().next) // It does not rest first.
					x.a.paysOnline = paysOnline{}
					x.a.opt.HoldSchedules = false
					e := x.a.askOutside(turn, time.Now().Add(20*time.Second))()
					if x.a.opt.HoldSchedules = true; e != nil {
						t.Fatal(e)
					}
				}
				x.m.mu.Lock()
				defer x.m.mu.Unlock()
				list := x.m.calls[before:]
				if !slices.Contains(list, hangs) {
					t.Fatal("not asked: ", list)
				}
				return list
			}
			pass()
			x.opens(offer, 120)
			x.autos()
			list := pass()
			x.opens(offer, 0)
			x.opens(bill, 0)
			// The news is known before a card pays, unless nobody answers it.
			if news, charge := slices.Index(list, "GET /v1/events"), slices.Index(list, "POST /v1/payment_intents"); charge < 0 || news < 0 || (news < charge) != (hangs == "POST /v1/refunds") {
				t.Fatal("asked in another order: ", list)
			}
			x.autos(payPaid)
			again := x.offer(1, "Chairs", true)
			x.m.pays(x.begin(x.zoe, again, "120"), "card")
			x.later(2 * time.Minute)
			pass()
			x.opens(again, 120)
			pass()
			x.opens(again, 0)
			if n := x.charges(); n != 1 {
				t.Fatal(n, "charges instead of 1")
			}
		})
	}
}

// When refunds and news both hang, each is still asked, and the payments and the
// saved cards get their turn in between.
func TestPayingWhenTwoQuestionsHang(t *testing.T) {
	x := newPlans(t)
	x.saves(1)
	bill := x.bill(1, 5)
	x.later(5 * 24 * time.Hour)
	x.again()
	offer := x.offer(1, "Lamps", true)
	x.m.pays(x.begin(x.zoe, offer, "120"), "card")
	x.d.post("boss", "/api/backs", `{"bck_onl_fk":1,"bck_amount":30}`, 200)
	x.later(2 * time.Minute)
	for i, want := range []struct {
		last        string
		offer, bill float64
	}{{"POST /v1/refunds", 120, 120}, {"GET /v1/events", 0, 120}, {"POST /v1/refunds", 0, 0}, {"GET /v1/events", 0, 0}, {"POST /v1/refunds", 0, 0}} {
		x.a.paysOnline.wakes = nil
		turn, cancel := context.WithTimeout(x.a.inPass(t.Context()), 20*time.Second)
		x.m.mu.Lock()
		x.m.hangs, x.m.hung = "POST /v1/refunds, GET /v1/events", cancel
		x.m.mu.Unlock()
		x.a.payTurn(turn)
		cancel()
		x.m.mu.Lock()
		last := x.m.calls[len(x.m.calls)-1]
		x.m.mu.Unlock()
		if last != want.last || x.open(offer) != want.offer || x.open(bill) != want.bill {
			t.Fatalf("pass %d ended with %s, and %v and %v are open", i+1, last, x.open(offer), x.open(bill))
		}
	}
	if n := x.charges(); n != 1 {
		t.Fatal(n, "charges instead of 1")
	}
}

// A card that cannot be removed now keeps no other card from paying.
func TestPayingWhileACardCannotGo(t *testing.T) {
	x := newPlans(t)
	x.saves(1)
	x.d.post("boss", "/api/plans", `{"pln_name":"Chairs","pln_shp_fk":1}`, 200)
	x.saves(2)
	x.ends(1)
	x.later(2 * time.Minute)
	x.m.mu.Lock()
	method := x.a.state.find("cards", 1)["method"].(string)
	x.m.mu.Unlock()
	turn, cancel := context.WithTimeout(x.a.inPass(t.Context()), 20*time.Second)
	defer cancel()
	x.m.mu.Lock()
	x.m.hangs, x.m.hung = "POST /v1/payment_methods/"+method+"/detach", cancel
	x.m.mu.Unlock()
	x.a.payRound(turn) // It notes that the card goes.
	if n := x.charges(); n != 0 || turn.Err() != nil {
		t.Fatal("too early: ", x.m.calls)
	}
	bill := x.bill(2, 0)
	x.later(2 * time.Minute)
	x.a.payRound(turn)
	if x.opens(bill, 0); turn.Err() == nil {
		t.Fatal("the card was not asked to go: ", x.m.calls, x.a.state.all("cards"))
	}
}
