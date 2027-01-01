package binnenkern

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// These look like keys, and belong to nobody.
const (
	mockKey    = "sk_test_" + "standinstandin1234"
	mockOther  = "sk_test_" + "standinstandin5678"
	mockLive   = "sk_live_" + "standinstandin9999"
	mockSecret = "whsec_" + "standinstandinstandin"
)

// mockStripe answers like Stripe does, as far as this is used.
type mockStripe struct {
	t        *testing.T
	mu       sync.Mutex
	server   *httptest.Server
	now      func() time.Time
	n        int
	sessions map[string]Row
	intents  map[string]Row
	refunds  []Row
	disputes []Row
	events   []Row
	known    map[string][]byte
	bodies   map[string]string
	calls    []string
	lacks    string
	down     bool
	live     bool
	// late leaves out what a payment cost, as Stripe does for a moment.
	late bool
	// declines is why the bank refuses saved cards, and gone the cards that were
	// removed.
	declines string
	gone     map[string]bool
	// lost takes a payment and gives no answer.
	lost bool
	// account is who the key is for.
	account string
	// only is the one key that works, when there is another account.
	only string
	// during happens once, while a page is made.
	during func()
	// takes is how long each answer takes.
	takes time.Duration
	// hangs has the questions that never get an answer, and hung is told of it.
	hangs string
	hung  func()
}

func newMockStripe(t *testing.T, now func() time.Time) *mockStripe {
	m := &mockStripe{t: t, account: "acct_standin", now: now, sessions: map[string]Row{}, intents: map[string]Row{}, gone: map[string]bool{}, known: map[string][]byte{}, bodies: map[string]string{}}
	m.server = httptest.NewServer(m)
	t.Cleanup(m.server.Close)
	return m
}
func (m *mockStripe) id(kind string) string { m.n++; return fmt.Sprintf("%s_test_%06d", kind, m.n) }
func (m *mockStripe) fail(w http.ResponseWriter, code int, kind, word string) {
	w.WriteHeader(code)
	w.Write(encode(Row{"error": Row{"type": kind, "code": word, "message": "Your key " + mockKey + " is part of this message"}}))
}
func (m *mockStripe) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if f := m.during; f != nil && r.Method == "POST" && r.URL.Path == "/v1/checkout/sessions" {
		m.during = nil
		defer f()
	}
	m.mu.Lock()
	takes, hung := m.takes, m.hung
	question := r.Method + " " + r.URL.Path
	hangs := slices.Contains(strings.Split(m.hangs, ", "), question)
	if hangs {
		m.calls = append(m.calls, question)
	}
	m.mu.Unlock()
	if hangs {
		io.Copy(io.Discard, r.Body)
		hung()
		<-r.Context().Done()
		return
	}
	time.Sleep(takes)
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	form, _ := url.ParseQuery(string(raw))
	m.calls = append(m.calls, r.Method+" "+r.URL.Path)
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	switch {
	case m.down:
		w.WriteHeader(503)
		return
	case key != mockKey && key != mockLive && key != mockOther || m.only != "" && key != m.only:
		m.fail(w, 401, "invalid_request_error", "api_key_invalid")
		return
	case r.Header.Get("Stripe-Version") != stripeVersion:
		m.fail(w, 400, "invalid_request_error", "version")
		return
	case m.lacks != "" && strings.HasPrefix(r.URL.Path, m.lacks):
		m.fail(w, 403, "invalid_request_error", "more_permissions_required")
		return
	}
	answer := func(x any) { w.Write(encode(x)) }
	list := func(rows []Row) { answer(Row{"object": "list", "data": rows, "has_more": false}) }
	// The same key with the same words gives the same answer.
	again := r.Header.Get("Idempotency-Key")
	if again != "" {
		if old, ok := m.known[again]; ok {
			if m.bodies[again] != string(raw) {
				m.fail(w, 400, "idempotency_error", "")
				return
			}
			w.Write(old)
			return
		}
	}
	keep := func(x any) {
		if again != "" {
			m.known[again], m.bodies[again] = encode(x), string(raw)
		}
		answer(x)
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch at := strings.Join(parts[1:min(3, len(parts))], "/"); {
	case at == "balance":
		answer(Row{"object": "balance", "livemode": key == mockLive})
	case at == "account":
		answer(Row{"id": m.account, "charges_enabled": true, "settings": Row{"dashboard": Row{"display_name": "Acme Lamps"}}})
	case at == "checkout/sessions" && r.Method == "POST" && len(parts) == 3:
		amount, _ := strconv.ParseInt(form.Get("line_items[0][price_data][unit_amount]"), 10, 64)
		if amount < 50 {
			m.fail(w, 400, "invalid_request_error", "amount_too_small")
			return
		}
		for _, k := range []string{"success_url", "cancel_url", "client_reference_id", "expires_at", "payment_intent_data[metadata][binnenkern]"} {
			if form.Get(k) == "" {
				m.t.Error("no", k)
			}
		}
		if form.Get("adaptive_pricing[enabled]") != "false" || form.Get("mode") != "payment" {
			m.t.Error("another kind of page", form)
		}
		id := m.id("cs")
		x := Row{"id": id, "object": "checkout.session", "status": "open", "payment_status": "unpaid", "amount_total": amount, "currency": form.Get("line_items[0][price_data][currency]"), "client_reference_id": form.Get("client_reference_id"), "livemode": key == mockLive, "url": m.server.URL + "/pay/" + id, "payment_intent": nil, "keeps": form.Get("payment_intent_data[setup_future_usage]")}
		if (x["keeps"] == "off_session") != (form.Get("customer_creation") == "always") {
			m.t.Error("a card without a customer", form)
		}
		m.sessions[id] = x
		keep(x)
	case at == "checkout/sessions" && len(parts) == 3:
		list(nil)
	case at == "checkout/sessions":
		x := m.sessions[parts[3]]
		if x == nil {
			m.fail(w, 404, "invalid_request_error", "resource_missing")
			return
		}
		if len(parts) == 5 && parts[4] == "expire" {
			if x["status"] != "open" {
				m.fail(w, 400, "invalid_request_error", "")
				return
			}
			x["status"], x["url"] = "expired", nil
		}
		y := cloneRow(x)
		if pi, ok := y["payment_intent"].(string); ok && r.Method == "GET" {
			y["payment_intent"] = m.shown(m.intents[pi], r)
		}
		answer(y)
	case at == "refunds" && r.Method == "POST":
		amount, _ := strconv.ParseInt(form.Get("amount"), 10, 64)
		x, word := m.back(form.Get("payment_intent"), amount, form.Get("metadata[binnenkern]"))
		if word != "" {
			m.fail(w, 400, "invalid_request_error", word)
			return
		}
		if m.lost {
			w.WriteHeader(500)
			return
		}
		keep(x)
	case at == "refunds" || at == "disputes":
		from := map[string][]Row{"refunds": m.refunds, "disputes": m.disputes}[at]
		var out []Row
		for _, x := range from {
			if x["payment_intent"] == r.URL.Query().Get("payment_intent") {
				out = append(out, x)
			}
		}
		list(out)
	case at == "events":
		since, _ := strconv.ParseInt(r.URL.Query().Get("created[gte]"), 10, 64)
		var out []Row
		for _, x := range slices.Backward(m.events) {
			if x["created"].(int64) >= since {
				out = append(out, x)
			}
		}
		list(out)
	case at == "payment_methods/"+parts[min(2, len(parts)-1)] && r.Method == "POST":
		if m.gone[parts[2]] {
			m.fail(w, 400, "invalid_request_error", "resource_missing")
			return
		}
		m.gone[parts[2]] = true
		answer(Row{"id": parts[2], "customer": nil})
	case at == "payment_intents" && r.Method == "POST":
		if form.Get("off_session") != "true" || form.Get("confirm") != "true" {
			m.t.Error("not a payment by itself", form)
		}
		if m.gone[form.Get("payment_method")] {
			m.fail(w, 400, "invalid_request_error", "resource_missing")
			return
		}
		amount, _ := strconv.ParseInt(form.Get("amount"), 10, 64)
		x := m.intent(amount, form.Get("currency"), form.Get("metadata[binnenkern]"), key == mockLive)
		x["customer"], x["payment_method"] = form.Get("customer"), form.Get("payment_method")
		if m.declines != "" {
			x["status"], x["latest_charge"].(Row)["status"] = "requires_payment_method", "failed"
			delete(x["latest_charge"].(Row), "balance_transaction")
			w.WriteHeader(402)
			w.Write(encode(Row{"error": Row{"type": "card_error", "code": "card_declined", "decline_code": m.declines, "payment_intent": x}}))
			return
		}
		if m.lost {
			w.WriteHeader(500)
			return
		}
		keep(x)
	case parts[1] == "payment_intents":
		if len(parts) == 2 {
			var out []Row
			for _, x := range m.intents {
				if c := r.URL.Query().Get("customer"); c != "" && x["customer"] == c {
					out = append(out, x)
				}
			}
			list(out)
		} else if x := m.intents[parts[2]]; x != nil {
			answer(m.shown(x, r))
		} else {
			m.fail(w, 404, "invalid_request_error", "resource_missing")
		}
	default:
		m.t.Error("unknown call", r.Method, r.URL)
		w.WriteHeader(500)
	}
}

// other goes over to an account that knows nothing of this one, and gives the
// way back. The key of the first account does not work meanwhile.
func (m *mockStripe) other(name string) func() {
	was, sessions, intents, refunds, events := m.account, m.sessions, m.intents, m.refunds, m.events
	m.only = mockOther
	m.account, m.sessions, m.intents, m.refunds, m.events = name, map[string]Row{}, map[string]Row{}, nil, nil
	return func() {
		m.only = ""
		m.account, m.sessions, m.intents, m.refunds, m.events = was, sessions, intents, refunds, events
	}
}

// shown leaves out what the question did not ask for, as Stripe does.
func (m *mockStripe) shown(x Row, r *http.Request) Row {
	y := cloneRow(x)
	charge := cloneRow(y["latest_charge"].(Row))
	if b, ok := charge["failure_balance_transaction"].(Row); ok && !strings.Contains(strings.Join(r.URL.Query()["expand[]"], " "), "failure_balance_transaction") {
		charge["failure_balance_transaction"] = b["id"]
	}
	y["latest_charge"] = charge
	return y
}
func (m *mockStripe) event(kind string, x Row) Row {
	v := Row{"id": m.id("evt"), "object": "event", "type": kind, "created": m.now().Unix(), "livemode": m.live, "data": Row{"object": x}}
	m.events = append(m.events, v)
	return v
}

// pays does what somebody does on the page of Stripe.
func (m *mockStripe) pays(session, how string) Row {
	m.mu.Lock()
	defer m.mu.Unlock()
	x := m.sessions[session]
	if x["status"] != "open" {
		m.t.Fatal("the page is closed")
	}
	intent := m.intent(x["amount_total"].(int64), x["currency"].(string), x["client_reference_id"].(string), x["livemode"] == true)
	pi, charge := intent["id"], intent["latest_charge"].(Row)
	if x["keeps"] == "off_session" {
		intent["customer"], intent["payment_method"], intent["setup_future_usage"] = m.id("cus"), m.id("pm"), "off_session"
	}
	x["status"], x["payment_status"], x["payment_intent"], x["url"] = "complete", "paid", pi, nil
	if how == "debit" {
		x["payment_status"], intent["status"], charge["status"] = "unpaid", "processing", "pending"
		charge["payment_method_details"] = Row{"type": "sepa_debit"}
	}
	return m.event("checkout.session.completed", x)
}
func (m *mockStripe) intent(amount int64, code, key string, live bool) Row {
	charge := Row{"id": m.id("ch"), "object": "charge", "amount": amount, "amount_captured": amount, "currency": code, "created": m.now().Unix(), "status": "succeeded", "payment_method_details": Row{"type": "card", "card": Row{"brand": "visa", "last4": "4242"}}}
	if !m.late {
		charge["balance_transaction"] = m.balance(amount, amount*15/1000+25, code)
	}
	x := Row{"id": m.id("pi"), "object": "payment_intent", "status": "succeeded", "amount": amount, "currency": code, "livemode": live, "metadata": Row{stripeMark: key}, "latest_charge": charge}
	m.intents[x["id"].(string)] = x
	return x
}
func (m *mockStripe) balance(amount, fee int64, code string) Row {
	if code == "jpy" {
		amount, fee, code = amount*2/3, fee*2/3, "usd"
	}
	return Row{"id": m.id("txn"), "amount": amount, "fee": fee, "net": amount - fee, "currency": code, "created": m.now().Unix()}
}
func (m *mockStripe) back(pi string, amount int64, asked string) (Row, string) {
	left := m.intents[pi]["amount"].(int64)
	for _, x := range m.refunds {
		if x["payment_intent"] == pi && x["status"] != "failed" {
			left -= x["amount"].(int64)
		}
	}
	if amount > left {
		return nil, "charge_already_refunded"
	}
	code := m.intents[pi]["currency"].(string)
	x := Row{"id": m.id("re"), "object": "refund", "amount": amount, "currency": code, "status": "succeeded", "created": m.now().Unix(), "payment_intent": pi, "metadata": Row{stripeMark: asked}, "balance_transaction": m.balance(-amount, 0, code)}
	m.refunds = append(m.refunds, x)
	m.event("refund.created", x)
	return x, ""
}

const payingConfig = `"AccountingCurrency":"USD","Paying":{"Page":"/online","Into":"vaults",
	"Payments":{"Resource":"online","Key":"onl_key","Provider":"onl_provider","Reference":"onl_reference","Intent":"onl_intent","Address":"onl_address","Status":"onl_status","Test":"onl_test","Method":"onl_method","Detail":"onl_detail","Disputed":"onl_disputed","Amount":"onl_amount","Currency":"onl_currency","Party":"onl_shp_fk","Person":"onl_psn_fk","Into":"onl_vlt_fk","At":"onl_at","Until":"onl_until","Checked":"onl_checked","Waits":"onl_waits","Next":"onl_next","Account":"onl_account"},
	"Moves":{"Resource":"moves","Payment":"mov_onl_fk","Key":"mov_key","Kind":"mov_kind","Status":"mov_status","At":"mov_at","Date":"mov_date","Amount":"mov_amount","Currency":"mov_currency","Reason":"mov_reason","Got":"mov_got","Fee":"mov_fee","FeeIn":"mov_fee_in","Waiting":"To book","Booked":"Booked","Refund":"mov_bck_fk","Book":{"Payment":"book","Returned":"book","Refund":"book","Dispute":"book","Failed":"book","Fee":"book"}},
	"Documents":{"offers":{"Link":"onl_ofr_fk","Scope":"owing","Open":"ofr_open","Action":"pay_by_hand","Amount":"ofr_hand"}},
	"Refunds":{"Resource":"backs","Payment":"bck_onl_fk","Amount":"bck_amount","Status":"bck_status","Detail":"bck_detail","At":"bck_at","Waiting":"To send","Sent":"Sent","Done":"Done","Refused":"Refused"}},`

// payingApp is the portal of the other tests, where offers can be paid.
func payingApp(t *testing.T, change ...string) string {
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	const kept, maybe, code = `,"derived":true`, `,"derived":true,"optional":true`, `,"enum":["USD","EUR","JPY","ISK"]`
	lists := strings.Join([]string{
		table("vaults", "vault_vlt", "vlt", field("vlt_name", "string", "")),
		table("online", "online_onl", "onl", field("onl_key", "string", kept+`,"unique":true`), field("onl_provider", "string", kept), field("onl_account", "string", maybe), field("onl_reference", "string", maybe), field("onl_intent", "string", maybe), field("onl_address", "string", maybe+`,"limit":4000`),
			field("onl_status", "string", kept+`,"enum":["Starting","Open","Under way","Paid","Refused","Not paid"]`), field("onl_test", "boolean", kept), field("onl_method", "string", maybe), field("onl_detail", "string", maybe+`,"limit":400`), field("onl_disputed", "boolean", kept),
			field("onl_amount", "number", kept+`,"currencyField":"onl_currency"`), field("onl_currency", "string", kept+code), field("onl_shp_fk", "integer", kept), field("onl_psn_fk", "integer", maybe), field("onl_vlt_fk", "integer", maybe), field("onl_ofr_fk", "integer", maybe),
			field("onl_at", "string", kept), field("onl_until", "string", maybe), field("onl_checked", "string", maybe), field("onl_waits", "boolean", kept), field("onl_next", "string", maybe)),
		table("backs", "back_bck", "bck", field("bck_onl_fk", "integer", ""), field("bck_currency", "string", `,"follows":"bck_onl_fk.onl_currency","derived":true,"optional":true`+code), field("bck_amount", "number", `,"currencyField":"bck_currency"`), field("bck_status", "string", `,"enum":["To send","Sent","Done","Refused"],"default":"To send"`), field("bck_detail", "string", maybe), field("bck_at", "string", maybe)),
		table("moves", "move_mov", "mov", field("mov_onl_fk", "integer", kept), field("mov_ofr_fk", "integer", `,"from":"mov_onl_fk.onl_ofr_fk","derived":true,"optional":true,"agrees":{"mov_currency":"ofr_currency"}`), field("mov_key", "string", kept+`,"unique":true`), field("mov_kind", "string", kept+`,"enum":["Payment","Returned","Refund","Dispute","Failed","Fee"]`), field("mov_status", "string", kept+`,"enum":["To book","Booked"]`), field("mov_at", "string", kept), field("mov_date", "date", ""),
			field("mov_amount", "number", kept+`,"currencyField":"mov_currency"`), field("mov_currency", "string", kept+code), field("mov_reason", "string", maybe+`,"limit":400`), field("mov_got", "number", maybe+`,"unit":"USD"`), field("mov_fee", "number", maybe), field("mov_fee_in", "string", maybe), field("mov_bck_fk", "integer", maybe),
			field("mov_in", "number", `,"formula":"mov_amount * is(mov_status, Booked) * (is(mov_kind, Payment) + is(mov_kind, Returned))","currencyField":"mov_currency"`), field("mov_out", "number", `,"formula":"mov_amount * is(mov_status, Booked) * (is(mov_kind, Refund) + is(mov_kind, Dispute) + is(mov_kind, Failed))","currencyField":"mov_currency"`)),
	}, ",")
	return portalApp(t, append([]string{
		`{"route":"runs"`, lists + `,{"route":"runs"`,
		`{"name":"ofr_price","label":"Price","type":"number","description":"A field."}`, field("ofr_currency", "string", `,"default":"USD"`+code) + `,` + field("ofr_price", "number", `,"currencyField":"ofr_currency"`) + `,` + field("ofr_hand", "number", `,"default":0,"currencyField":"ofr_currency"`) + `,` + field("ofr_open", "number", `,"formula":"ofr_price - ofr_hand - sum(mov_in) + sum(mov_out)","currencyField":"ofr_currency"`),
		`"Portal":{`, payingConfig + `"Portal":{`,
		`"offers":{"sent":`, `"moves":{"waiting":[{"Field":"mov_status","Op":"eq","Values":["To book"]}]},"offers":{"owing":[{"Field":"ofr_status","Op":"eq","Values":["Sent"]},{"Field":"ofr_open","Op":"gt","Values":["0"]}],"sent":`,
		`"Actions":{"accept"`, `"Actions":{"book":{"Description":"Book.","Resource":"moves","Scope":"waiting","Inputs":["mov_date"],"Optional":["mov_date"],"Set":{"mov_status":"Booked","mov_reason":null}},"pay_by_hand":{"Description":"Paid.","Resource":"offers","Scope":"owing","Inputs":["ofr_hand"],"Suggest":{"ofr_hand":"$ofr_open"}},"accept"`,
	}, change...)...)
}

// counter is a workspace where Zoe can pay offers on the page of the stand-in.
type counter struct {
	*customers
	m   *mockStripe
	zoe *guest
}

func newCounter(t *testing.T, connect bool, change ...string) *counter {
	t.Helper()
	x := &counter{}
	x.customers = newCustomers(t, func(o *Options) {
		o.Dir = payingApp(t, change...)
		x.m = newMockStripe(t, o.Now)
		o.PaymentAddresses = map[string]string{"stripe": x.m.server.URL}
	})
	x.d.post("boss", "/api/vaults", `{"vlt_name":"Stripe"}`, 200)
	if connect {
		x.connect(200, "do", "key", "mode", "test", "key", mockKey)
		x.connect(200, "do", "settings", "into", "1", "party", "1")
		x.connect(200, "do", "secret", "secret", mockSecret)
	}
	x.zoe = x.invited(1, "zoe@acme.example", "203.0.113.5")
	return x
}
func (x *counter) as(who string, code int, form ...string) string {
	x.t.Helper()
	q := url.Values{}
	for i := 0; i < len(form); i += 2 {
		q.Set(form[i], form[i+1])
	}
	r := httptest.NewRequest("POST", "http://localhost"+payPath, strings.NewReader(q.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.SetBasicAuth(who, who)
	w := httptest.NewRecorder()
	x.a.Handler().ServeHTTP(w, r)
	if w.Code != code {
		x.t.Fatalf("%v gave %d instead of %d: %s", form, w.Code, code, w.Body)
	}
	return w.Body.String()
}
func (x *counter) connect(code int, form ...string) string {
	x.t.Helper()
	return x.as("boss", code, form...)
}
func (x *counter) round() {
	x.t.Helper()
	if e := x.a.payRound(x.t.Context()); e != nil {
		x.t.Fatal(e)
	}
}
func (x *counter) payment(id int) Row { return x.a.state.find("online", id) }
func (x *counter) open(offer int) float64 {
	v, _ := x.a.state.find("offers", offer)["open"].(float64)
	return v
}

var goesTo = regexp.MustCompile(`0; url=(\S+)$`)

// begin goes to the page of the stand-in, and returns its session.
func (x *counter) begin(g *guest, offer int, amount string) string {
	x.t.Helper()
	to := g.post(fmt.Sprintf("/portal/offers/%d/pay", offer), 303, "amount", amount).to
	at := goesTo.FindStringSubmatch(g.get(to, 200).h.Get("Refresh"))
	if at == nil || !strings.HasPrefix(at[1], x.m.server.URL+"/pay/cs_") {
		x.t.Fatal("no page to go to", at)
	}
	return at[1][strings.LastIndex(at[1], "/")+1:]
}
func (x *counter) hook(v Row, change func(h http.Header, body []byte) []byte, code int) {
	x.t.Helper()
	raw := encode(v)
	r := httptest.NewRequest("POST", "http://localhost/api/payments/stripe", nil)
	r.Header.Set("Stripe-Signature", signedLike(raw, mockSecret, x.clock()))
	if change != nil {
		raw = change(r.Header, raw)
	}
	r.Body = io.NopCloser(strings.NewReader(string(raw)))
	w := httptest.NewRecorder()
	x.a.Handler().ServeHTTP(w, r)
	if w.Code != code {
		x.t.Fatalf("a message gave %d instead of %d: %s", w.Code, code, w.Body)
	}
}
func signedLike(raw []byte, secret string, at time.Time) string {
	h := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(h, "%d.%s", at.Unix(), raw)
	return fmt.Sprintf("t=%d,v1=%s,v0=ignored", at.Unix(), hex.EncodeToString(h.Sum(nil)))
}
func (x *counter) moves(want ...string) {
	x.t.Helper()
	var got []string
	for _, y := range x.a.state.all("moves") {
		s := fmt.Sprintf("%v %v %v", y["kind"], y["amount"], y["status"])
		if y["fee"] != nil {
			s += fmt.Sprintf(" fee %v", y["fee"])
		}
		if y["reason"] != nil && !strings.Contains(strings.Join(want, " "), "To book") {
			x.t.Log(y["reason"])
		}
		got = append(got, s)
	}
	if !slices.Equal(got, want) {
		x.t.Fatalf("the money moved like %q instead of %q", got, want)
	}
}
func (x *counter) opens(offer int, want float64) {
	x.t.Helper()
	if got := x.open(offer); got != want {
		x.t.Fatalf("offer %d has %v open instead of %v", offer, got, want)
	}
}

func TestPayingOnline(t *testing.T) {
	x := newCounter(t, true)
	one := x.offer(1, "Lamps", true)
	page := fmt.Sprintf("/portal/offers/%d", one)
	holds(t, x.zoe.get(page, 200).body, "Pay online", "This is a test", `value="120.00"`, "Go on to pay")

	// The browser that comes back proves nothing.
	cs := x.begin(x.zoe, one, "50")
	key := x.payment(1)["key"].(string)
	holds(t, x.zoe.get(page+"?paid="+key, 200).body, "We are checking your payment")
	x.round()
	x.opens(one, 120)
	x.moves()
	// The same amount once more goes to the same page.
	if x.begin(x.zoe, one, "50") != cs {
		t.Fatal("two pages for one payment")
	}
	v := x.m.pays(cs, "card")
	x.opens(one, 120)
	x.hook(v, nil, 200)
	x.round()
	x.moves("Payment 50 Booked fee 1")
	x.opens(one, 70)
	holds(t, x.zoe.get(page+"?paid="+key, 200).body, "Your payment has arrived", `value="70.00"`)
	if y := x.payment(1); y["status"] != payPaid || y["address"] != nil || y["method"] != "Visa ···· 4242" || y["test"] != true {
		t.Fatal("kept as", y)
	}

	// The same message again, and all the news again, book nothing twice.
	x.hook(v, nil, 200)
	x.round()
	x.later(time.Hour)
	x.round()
	x.moves("Payment 50 Booked fee 1")
	if y := x.payment(1); y["waits"] != false {
		t.Fatal("still asks", y)
	}

	// Another amount closes the page that was open.
	first := x.begin(x.zoe, one, "10")
	second := x.begin(x.zoe, one, "20")
	if x.m.sessions[first]["status"] != "expired" || x.m.sessions[second]["status"] != "open" {
		t.Fatal("two pages are open")
	}
	// Without any message the news says so.
	x.m.pays(second, "card")
	x.later(6 * time.Minute)
	x.round()
	x.opens(one, 50)
	for _, amount := range []string{"0", "-1", "50.001", "51", "x", "", "NaN", "1e9"} {
		x.zoe.post(page+"/pay", 422, "amount", amount)
	}
	// Money that goes back opens the document again.
	pi := x.m.sessions[cs]["payment_intent"].(string)
	x.m.back(pi, 2000, "")
	x.later(6 * time.Minute)
	x.round()
	x.opens(one, 70)
	x.moves("Payment 50 Booked fee 1", "Payment 20 Booked fee 0.55", "Refund 20 Booked fee 0")
}

func TestPayingOnlineBelongsToTheCustomer(t *testing.T) {
	x := newCounter(t, true)
	mine, theirs, draft := x.offer(1, "Lamps", true), x.offer(2, "Bolts", true), x.offer(1, "Draft", false)
	max := x.invited(2, "max@bolt.example", "203.0.113.6")
	// In a test only the chosen customer pays.
	lacks(t, max.get(fmt.Sprintf("/portal/offers/%d", theirs), 200).body, "Pay online")
	max.post(fmt.Sprintf("/portal/offers/%d/pay", theirs), 404, "amount", "1")
	for _, id := range []int{theirs, draft, 99} {
		x.zoe.post(fmt.Sprintf("/portal/offers/%d/pay", id), 404, "amount", "1")
	}
	x.zoe.post("/portal/tickets/1/pay", 404, "amount", "1")
	x.begin(x.zoe, mine, "5")
	key := x.payment(1)["key"].(string)
	max.get(fmt.Sprintf("/portal/offers/%d/pay?key=%s", theirs, key), 404)
	max.get(fmt.Sprintf("/portal/offers/%d/pay?key=%s", mine, key), 404)
	lacks(t, max.get(fmt.Sprintf("/portal/offers/%d?paid=%s", theirs, key), 200).body, "checking")
	if len(x.m.sessions) != 1 {
		t.Fatal("pages were made for", len(x.m.sessions))
	}
	// Nobody writes these lists by hand, not even an administrator.
	for _, route := range []string{"online", "moves"} {
		if code, body := x.d.try("POST", "/api/"+route, `{}`); code < 400 {
			t.Fatal(route, "was written by hand", code, body)
		}
	}
}

func TestPayingMessagesAreSigned(t *testing.T) {
	x := newCounter(t, true)
	one := x.offer(1, "Lamps", true)
	cs := x.begin(x.zoe, one, "120")
	v := x.m.pays(cs, "card")
	x.hook(v, func(h http.Header, b []byte) []byte { h.Del("Stripe-Signature"); return b }, 400)
	x.hook(v, func(h http.Header, b []byte) []byte { return append(b, ' ') }, 400)
	x.hook(v, func(h http.Header, b []byte) []byte {
		h.Set("Stripe-Signature", signedLike(b, "whsec_other", x.clock()))
		return b
	}, 400)
	x.hook(v, func(h http.Header, b []byte) []byte {
		h.Set("Stripe-Signature", signedLike(b, mockSecret, x.clock().Add(-6*time.Minute)))
		return b
	}, 400)
	x.hook(v, func(h http.Header, b []byte) []byte {
		h.Set("Stripe-Signature", signedLike(b, mockSecret, x.clock())+",v1=00")
		return b
	}, 200)
	// A message that lies about the money changes nothing, because Stripe is asked.
	lie := cloneRow(v)
	lie["data"] = Row{"object": Row{"id": cs, "object": "checkout.session", "amount_total": 999999, "payment_status": "paid"}}
	x.hook(lie, nil, 200)
	x.round()
	x.moves("Payment 120 Booked fee 2.05")
	x.opens(one, 0)
	// About something that was not made here.
	x.hook(Row{"id": "evt_x", "type": "charge.refunded", "created": 1, "livemode": false, "data": Row{"object": Row{"id": "ch_other", "object": "charge", "payment_intent": "pi_other"}}}, nil, 200)
	x.connect(200, "do", "secret", "secret", "")
	x.hook(v, nil, 404)
}

func TestPayingTakesTime(t *testing.T) {
	x := newCounter(t, true)
	one := x.offer(1, "Lamps", true)
	cs := x.begin(x.zoe, one, "100")
	x.m.pays(cs, "debit")
	x.later(2 * time.Minute)
	x.round()
	x.moves()
	page := fmt.Sprintf("/portal/offers/%d", one)
	holds(t, x.zoe.get(page, 200).body, "is under way", `value="20.00"`)
	x.zoe.post(page+"/pay", 422, "amount", "120")
	// It fails after days, and everything is due again.
	pi := x.m.sessions[cs]["payment_intent"].(string)
	x.m.intents[pi]["status"] = "requires_payment_method"
	x.m.intents[pi]["latest_charge"].(Row)["status"] = "failed"
	x.later(16 * time.Minute)
	x.round()
	if x.payment(1)["status"] != payFailed {
		t.Fatal(x.payment(1))
	}
	x.moves()
	holds(t, x.zoe.get(page, 200).body, `value="120.00"`)

	// One that arrives later, whose cost Stripe tells after that.
	cs = x.begin(x.zoe, one, "120")
	x.m.late = true
	x.m.pays(cs, "card")
	x.later(2 * time.Minute)
	x.round()
	x.moves("Payment 120 Booked")
	pi = x.m.sessions[cs]["payment_intent"].(string)
	x.m.intents[pi]["latest_charge"].(Row)["balance_transaction"] = x.m.balance(12000, 205, "usd")
	x.later(3 * time.Minute)
	x.round()
	x.moves("Payment 120 Booked", "Fee 0 Booked fee 2.05")
	x.later(24 * time.Hour)
	x.round()
	x.moves("Payment 120 Booked", "Fee 0 Booked fee 2.05")
	if x.payment(2)["waits"] != false {
		t.Fatal("still asks", x.payment(2))
	}
}

func TestPayingDisputes(t *testing.T) {
	x := newCounter(t, true)
	one := x.offer(1, "Lamps", true)
	cs := x.begin(x.zoe, one, "120")
	x.m.pays(cs, "card")
	x.later(2 * time.Minute)
	x.round()
	pi := x.m.sessions[cs]["payment_intent"].(string)
	d := Row{"id": "dp_1", "object": "dispute", "status": "needs_response", "amount": int64(12000), "currency": "usd", "created": x.clock().Unix(), "payment_intent": pi, "balance_transactions": []Row{x.m.balance(-12000, 1500, "usd")}}
	x.m.disputes = append(x.m.disputes, d)
	x.m.event("charge.dispute.created", d)
	x.later(6 * time.Minute)
	x.round()
	x.moves("Payment 120 Booked fee 2.05", "Dispute 120 Booked fee 15")
	x.opens(one, 120)
	if x.payment(1)["disputed"] != true {
		t.Fatal(x.payment(1))
	}
	d["status"] = "won"
	d["balance_transactions"] = append(d["balance_transactions"].([]Row), x.m.balance(12000, -1500, "usd"))
	x.m.event("charge.dispute.closed", d)
	x.later(6 * time.Minute)
	x.round()
	x.opens(one, 0)
	x.moves("Payment 120 Booked fee 2.05", "Dispute 120 Booked fee 15", "Returned 120 Booked fee -15")
	if x.payment(1)["disputed"] != false {
		t.Fatal(x.payment(1))
	}
}

func TestPayingRefunds(t *testing.T) {
	x := newCounter(t, true)
	one := x.offer(1, "Lamps", true)
	x.m.pays(x.begin(x.zoe, one, "120"), "card")
	x.later(2 * time.Minute)
	x.round()
	x.m.down = true
	x.d.post("boss", "/api/backs", `{"bck_onl_fk":1,"bck_amount":30}`, 200)
	x.d.post("boss", "/api/backs", `{"bck_onl_fk":1,"bck_amount":500}`, 200)
	x.a.payRound(t.Context())
	if y := x.a.state.find("backs", 1); y["status"] != "To send" || y["detail"] == nil {
		t.Fatal(y)
	}
	x.m.down = false
	x.later(11 * time.Minute)
	x.round()
	if a, b := x.a.state.find("backs", 1), x.a.state.find("backs", 2); a["status"] != "Sent" || b["status"] != "Refused" {
		t.Fatal(a, b)
	}
	x.round()
	x.moves("Payment 120 Booked fee 2.05", "Refund 30 Booked fee 0")
	if y := x.a.state.find("moves", 2); num(y["bck_fk"]) != 1 {
		t.Fatal(y)
	}
	// One that the bank of the customer sends back.
	x.m.refunds[0]["status"], x.m.refunds[0]["failure_balance_transaction"] = "failed", x.m.balance(3000, 0, "usd")
	x.m.event("refund.failed", x.m.refunds[0])
	x.later(6 * time.Minute)
	x.round()
	x.moves("Payment 120 Booked fee 2.05", "Refund 30 Booked fee 0", "Returned 30 Booked fee 0")
	x.opens(one, 0)
}

func TestPayingWhatCannotBeBooked(t *testing.T) {
	x := newCounter(t, true, `"waiting":[{"Field":"mov_status","Op":"eq","Values":["To book"]}]}`, `"waiting":[{"Field":"mov_status","Op":"eq","Values":["To book"]},{"Field":"mov_amount","Op":"lt","Values":["100"]}]}`)
	one := x.offer(1, "Lamps", true)
	x.m.pays(x.begin(x.zoe, one, "110"), "card")
	x.later(2 * time.Minute)
	x.round()
	x.moves("Payment 110 To book fee 1.9")
	if y := x.a.state.find("moves", 1); y["reason"] == nil || x.payment(1)["waits"] != true {
		t.Fatal(y, x.payment(1))
	}
	// It is not due any more all the same, so nobody pays it twice.
	holds(t, x.zoe.get(fmt.Sprintf("/portal/offers/%d", one), 200).body, `value="10.00"`)
	x.zoe.post(fmt.Sprintf("/portal/offers/%d/pay", one), 422, "amount", "11")
}

func TestPayingElsewhereMeanwhile(t *testing.T) {
	x := newCounter(t, true)
	one := x.offer(1, "Lamps", true)
	cs := x.begin(x.zoe, one, "120")
	x.d.post("boss", "/api/actions/pay_by_hand", fmt.Sprintf(`{"id":%d,"version":%v,"ofr_hand":100}`, one, x.a.state.find("offers", one)["version"]), 200)
	x.later(2 * time.Minute)
	x.round()
	if x.m.sessions[cs]["status"] != "expired" || x.payment(1)["status"] != payEnded {
		t.Fatal(x.m.sessions[cs], x.payment(1))
	}
	// Stripe is away when somebody wants to pay.
	x.m.down = true
	holds(t, x.zoe.post(fmt.Sprintf("/portal/offers/%d/pay", one), 422, "amount", "20").body, "Try again in a moment")
	x.m.down = false
	if x.payment(2)["status"] != payEnded {
		t.Fatal(x.payment(2))
	}
	// A small one is refused with a reason.
	holds(t, x.zoe.post(fmt.Sprintf("/portal/offers/%d/pay", one), 422, "amount", "0.10").body, "too small")
}

func TestPayingInOtherCurrencies(t *testing.T) {
	for _, c := range []struct {
		amount float64
		code   string
		want   int64
		ok     bool
	}{{12.34, "USD", 1234, true}, {0.29, "EUR", 29, true}, {1500, "JPY", 1500, true}, {15.5, "JPY", 1550, false}, {1500, "ISK", 150000, true}, {1.001, "USD", 0, false}, {5, "KWD", 0, false}} {
		n, ok := stripeUnits(c.amount, c.code)
		if ok != c.ok || ok && n != c.want {
			t.Error(c, "gave", n, ok)
		}
		if ok && stripeAmount(n, c.code) != c.amount {
			t.Error(c, "came back as", stripeAmount(n, c.code))
		}
	}
	x := newCounter(t, true)
	x.d.post("boss", "/api/offers", `{"ofr_name":"Paper","ofr_shp_fk":1,"ofr_currency":"JPY","ofr_price":15000,"ofr_status":"Sent","offer_lines":[{"ofl_name":"Paper","ofl_price":1}]}`, 200)
	holds(t, x.zoe.get("/portal/offers/1", 200).body, `value="15000"`, `step="1"`)
	x.zoe.post("/portal/offers/1/pay", 422, "amount", "10.5")
	cs := x.begin(x.zoe, 1, "15000")
	if x.m.sessions[cs]["amount_total"] != int64(15000) {
		t.Fatal(x.m.sessions[cs])
	}
	x.m.late = true
	x.m.pays(cs, "card")
	x.later(2 * time.Minute)
	x.round()
	// What arrived in dollars is known a moment later.
	x.moves()
	pi := x.m.sessions[cs]["payment_intent"].(string)
	x.m.intents[pi]["latest_charge"].(Row)["balance_transaction"] = x.m.balance(15000, 250, "jpy")
	x.later(3 * time.Minute)
	x.round()
	x.moves("Payment 15000 Booked fee 1.66")
	if got := x.a.state.find("moves", 1)["got"]; got != 100.0 {
		t.Fatal("arrived as", got)
	}
}

// People are only sent to a page of the provider itself.
func TestPayingPlaces(t *testing.T) {
	for address, want := range map[string]bool{
		"https://checkout.stripe.com/c/pay/1": true, "http://checkout.stripe.com/c/pay/1": false, "https:///c/pay/1": false,
		"https://checkout.stripe.com@example.com/": false, "javascript:alert(1)": false, "https://a.example/%zz": false,
		"https://a.example/" + strings.Repeat("a", 4000): false, "http://127.0.0.1:9/pay": true, "http://127.0.0.1:99/pay": false,
	} {
		if got := payPlace(address, "http://127.0.0.1:9"); got != want {
			t.Errorf("%.60s: %v", address, got)
		}
	}
	if payPlace("http://127.0.0.1:9/pay", "") {
		t.Error("a page without a lock")
	}
}

func TestPayingKeys(t *testing.T) {
	x := newCounter(t, false)
	one := x.offer(1, "Lamps", true)
	lacks(t, x.zoe.get(fmt.Sprintf("/portal/offers/%d", one), 200).body, "Pay online")
	for who, code := range map[string]int{"ben": 403, "eve": 403} {
		x.as(who, code, "do", "key", "mode", "test", "key", mockKey)
	}
	for text, form := range map[string][]string{
		"moves real money":      {"mode", "test", "key", mockLive},
		"say that real money":   {"mode", "live", "key", mockLive},
		"key for tests":         {"mode", "live", "sure", "yes", "key", mockKey},
		"publishable":           {"mode", "test", "key", "pk_test_standinstandin"},
		"secret for messages":   {"mode", "test", "key", mockSecret},
		"does not look like":    {"mode", "test", "key", "hunter2"},
		"choose a test or real": {"key", mockKey},
		"does not accept":       {"mode", "test", "key", "sk_test_somebodyelse12345"},
	} {
		body := x.connect(422, append([]string{"do", "key"}, form...)...)
		if !strings.Contains(body, text) || strings.Contains(body, "standin") || strings.Contains(body, "hunter2") {
			t.Fatal(form, "gave", body)
		}
	}
	x.m.lacks = "/v1/disputes"
	holds(t, x.connect(422, "do", "key", "mode", "test", "key", mockKey), "Disputes")
	x.m.lacks = "/v1/balance"
	holds(t, x.connect(422, "do", "key", "mode", "test", "key", mockKey), "Balance")
	x.m.lacks = ""
	x.connect(200, "do", "key", "mode", "test", "key", mockKey)
	x.connect(422, "do", "settings", "into", "9", "party", "1")
	x.connect(422, "do", "settings", "into", "1")
	x.connect(200, "do", "settings", "into", "1", "party", "1")
	x.connect(422, "do", "secret", "secret", "nonsense")
	x.connect(200, "do", "secret", "secret", mockSecret)

	// Neither the kept state nor a page has the keys.
	v := (&view{a: x.a.as(Identity{User: 1, Role: "admin"})}).paying()
	raw := string(encode(v)) + string(encode(x.a.payKept.value))
	if strings.Contains(raw, "standinstandin") || v["end"] != "1234" || v["name"] != "Acme Lamps" || v["ready"] != true || v["live"] != false {
		t.Fatal(raw)
	}
	if (&view{a: x.a.as(Identity{User: 1, Role: "helper"})}).paying() != nil {
		t.Fatal("somebody else sees the connection")
	}
	// A test key cannot become one for real money by a word in the storage.
	y := *x.a.payKept.value
	y.Live = true
	if _, e := x.a.payCrypt(&y, "key", y.Key, false); e == nil {
		t.Fatal("a key for tests was read as a live one")
	}
	cs := x.begin(x.zoe, one, "20")
	// Somebody goes over to real money while a test is open.
	x.connect(200, "do", "key", "mode", "live", "sure", "yes", "key", mockLive)
	if x.a.payKept.value.Into != 0 {
		t.Fatal("real money goes to the account of the test")
	}
	lacks(t, x.zoe.get(fmt.Sprintf("/portal/offers/%d", one), 200).body, "Pay online")
	x.connect(200, "do", "settings", "into", "1")
	if x.a.payKept.value.Secret != "" {
		t.Fatal("the secret of the test stays")
	}
	if x.m.sessions[cs]["status"] != "expired" {
		t.Fatal("somebody can still pay on the page of the test")
	}
	x.later(2 * time.Minute)
	x.round()
	x.moves()
	x.opens(one, 120)
	lacks(t, x.zoe.get(fmt.Sprintf("/portal/offers/%d", one), 200).body, "This is a test")
	holds(t, x.zoe.get(fmt.Sprintf("/portal/offers/%d", one), 200).body, "Pay online")
	x.connect(200, "do", "disconnect")
	lacks(t, x.zoe.get(fmt.Sprintf("/portal/offers/%d", one), 200).body, "Pay online")
	x.zoe.post(fmt.Sprintf("/portal/offers/%d/pay", one), 422, "amount", "1")
}

func TestPayingIsChecked(t *testing.T) {
	for _, c := range [][3]string{
		{`"Into":"vaults",
`, `"Into":"nowhere",
`, "Into"},
		{`"Key":"onl_key"`, `"Key":"onl_method"`, "onl_method"},
		{`"Booked":"Booked","Refund"`, `"Booked":"Gone","Refund"`, "Gone"},
		{`"Fee":"book"}`, `"Fee":"accept"}`, "Book.Fee"},
		{`"Scope":"owing","Open"`, `"Scope":"none","Open"`, "view"},
		{`"Link":"onl_ofr_fk"`, `"Link":"onl_shp_fk"`, "onl_shp_fk"},
		{`"Page":"/online"`, `"Page":"online"`, "Page"},
	} {
		a, e := Open(Options{Dir: payingApp(t, c[0], c[1]), File: filepath.Join(t.TempDir(), "state.json"), HoldSchedules: true})
		if e == nil {
			a.Close()
		}
		if e == nil || !strings.Contains(e.Error(), c[2]) {
			t.Error(c[1], "gave", e)
		}
	}
}

// Many people pay the same document at the same time.
func TestPayingAtOnce(t *testing.T) {
	x := newCounter(t, true)
	one := x.offer(1, "Lamps", true)
	var all sync.WaitGroup
	for i := range 6 {
		all.Go(func() {
			g := &guest{p: x.porch, address: x.zoe.address, cookies: map[string]string{}}
			for k, v := range x.zoe.cookies {
				g.cookies[k] = v
			}
			r := httptest.NewRequest("POST", fmt.Sprintf("http://localhost/portal/offers/%d/pay", one), strings.NewReader(fmt.Sprintf("amount=%d", 100+i%3)))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			for k, v := range g.cookies {
				r.Header.Add("Cookie", k+"="+v)
			}
			x.a.Handler().ServeHTTP(httptest.NewRecorder(), r)
		})
	}
	all.Wait()
	open := 0
	for _, s := range x.m.sessions {
		if s["status"] == "open" {
			open++
		}
	}
	if open != 1 {
		t.Fatal(open, "pages are open")
	}
}
