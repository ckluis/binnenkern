package binnenkern

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// stripeMoney takes payments through Stripe. People pay on Stripe's own page,
// so the details of a card never come near this server.
type stripeMoney struct {
	key  string
	at   string
	live bool
}

const (
	// stripeVersion fixes how Stripe answers, whatever the account is set to.
	stripeVersion = "2026-12-16.endive"
	stripeHome    = "https://api.stripe.com"
	// stripeSlack is how old a signed message can be.
	stripeSlack = 5 * time.Minute
	stripeMark  = "binnenkern"
)

var (
	stripeKey    = regexp.MustCompile(`^(sk|rk)_(test|live)_[A-Za-z0-9_]{10,240}$`)
	stripeSecret = regexp.MustCompile(`^whsec_[A-Za-z0-9+/=_-]{16,240}$`)
	stripeName   = regexp.MustCompile(`^[a-z]{2,6}_[A-Za-z0-9_]{4,250}$`)
	stripeCode   = regexp.MustCompile(`^[a-z0-9_]{1,80}$`)
	// The languages that Stripe's page speaks.
	stripeSpeaks = []string{"bg", "cs", "da", "de", "el", "en", "es", "et", "fi", "fil", "fr", "hr", "hu", "id", "it", "ja", "ko", "lt", "lv", "ms", "mt", "nb", "nl", "pl", "pt", "ro", "ru", "sk", "sl", "sv", "th", "tr", "vi", "zh"}
	stripeNews   = []string{"checkout.session.completed", "checkout.session.async_payment_succeeded", "checkout.session.async_payment_failed", "checkout.session.expired",
		"payment_intent.succeeded", "payment_intent.payment_failed", "charge.updated", "charge.failed", "charge.refunded", "refund.created", "refund.updated", "refund.failed",
		"charge.dispute.created", "charge.dispute.updated", "charge.dispute.closed", "charge.dispute.funds_withdrawn", "charge.dispute.funds_reinstated"}
)

// stripeWhole are the currencies that Stripe counts without cents.
var stripeWhole = []string{"BIF", "CLP", "DJF", "GNF", "JPY", "KMF", "KRW", "MGA", "PYG", "RWF", "VND", "VUV", "XAF", "XOF", "XPF"}

// stripeScale is how many decimals Stripe counts a currency in, or below zero
// for one that it does not take. That is not always what people use: the króna
// has no cents, and still has two decimals there.
func stripeScale(code string) int {
	switch {
	case moneyScale(code) < 0 || moneyScale(code) > 2:
		return -1
	case slices.Contains(stripeWhole, code):
		return 0
	}
	return 2
}

// stripeUnits is an amount in the smallest unit that Stripe counts in.
func stripeUnits(amount float64, code string) (int64, bool) {
	scale, own := stripeScale(code), moneyScale(code)
	n, ok := minorUnits(amount, code)
	if scale < 0 || !ok {
		return 0, false
	}
	for ; own < scale; own++ {
		n *= 10
	}
	for ; own > scale; own-- {
		if n%10 != 0 {
			return 0, false
		}
		n /= 10
	}
	return n, true
}
func stripeAmount(units int64, code string) float64 {
	n, scale := float64(units), max(0, stripeScale(code))
	for range scale {
		n /= 10
	}
	// Dividing in steps can leave a tail that no currency has.
	n, _ = strconv.ParseFloat(strconv.FormatFloat(n, 'f', scale, 64), 64)
	return n
}

func (s *stripeMoney) server() string {
	if u, e := url.Parse(s.at); e == nil {
		return u.Host
	}
	return s.at
}

func (s *stripeMoney) call(ctx context.Context, method, path string, form url.Values, key string, out any) error {
	at, body := s.at+path, io.Reader(nil)
	if method == "GET" {
		if len(form) > 0 {
			at += "?" + form.Encode()
		}
	} else {
		body = strings.NewReader(form.Encode())
	}
	req, e := http.NewRequestWithContext(ctx, method, at, body)
	if e != nil {
		return &payTrouble{text: "Stripe cannot be reached.", detail: "the address of Stripe is not right"}
	}
	req.Header.Set("Authorization", "Bearer "+s.key)
	req.Header.Set("Stripe-Version", stripeVersion)
	req.Header.Set("User-Agent", "Binnenkern")
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	began := time.Now()
	res, e := payClient.Do(req)
	noteAnswer(ctx, req.URL.Host, began, e)
	if e != nil {
		return &payTrouble{text: "Stripe does not answer now. Try again in a moment.", detail: "Stripe did not answer", again: true}
	}
	defer res.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if e != nil {
		return &payTrouble{text: "Stripe does not answer now. Try again in a moment.", detail: "Stripe broke off", again: true}
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		if e = json.Unmarshal(raw, out); e != nil {
			return &payTrouble{text: "Stripe does not answer now. Try again in a moment.", detail: "Stripe answered something else", again: true}
		}
		return nil
	}
	var wrong struct {
		Error struct {
			Type, Code, Param string
			Decline           string              `json:"decline_code"`
			Intent            struct{ ID string } `json:"payment_intent"`
		}
	}
	json.Unmarshal(raw, &wrong)
	// The message can hold a part of the key, so only the words that Stripe
	// chooses from a list go any further.
	words := []string{strconv.Itoa(res.StatusCode)}
	for _, w := range []string{wrong.Error.Type, wrong.Error.Code, wrong.Error.Decline} {
		if stripeCode.MatchString(w) {
			words = append(words, w)
		}
	}
	t := &payTrouble{detail: "Stripe answered " + strings.Join(words, " "), code: wrong.Error.Code, intent: wrong.Error.Intent.ID}
	switch code := res.StatusCode; {
	case code == 401:
		t.text, t.key = "Stripe does not accept the key any more. An administrator can give another one.", true
	case code == 403:
		t.text, t.key = "The key at Stripe has too few permissions.", true
	case code == 402:
		t.text, t.refused = "The card was refused.", true
		if x := stripeFinal[wrong.Error.Decline]; x != "" {
			t.text, t.final = x, true
		} else if x := stripeFinal[wrong.Error.Code]; x != "" {
			t.text, t.final = x, true
		} else if wrong.Error.Decline == "insufficient_funds" {
			t.text = "There was not enough money for this card."
		}
	case code == 404:
		t.text, t.gone = "Stripe does not know this payment.", true
	case code == 429 || code == 409 || code >= 500:
		t.text, t.again = "Stripe is busy. Try again in a moment.", true
	case wrong.Error.Code == "resource_missing":
		t.text, t.gone = "Stripe does not know this any more.", true
	case wrong.Error.Code == "amount_too_small":
		t.text = "This amount is too small to pay online."
	case wrong.Error.Code == "amount_too_large":
		t.text = "This amount is too large to pay online."
	default:
		t.text = "Stripe does not accept this payment."
	}
	return t
}

func (s *stripeMoney) start(ctx context.Context, o payOrder) (payStarted, error) {
	units, ok := stripeUnits(o.Amount, o.Currency)
	if !ok || units <= 0 {
		return payStarted{}, &payTrouble{text: "Stripe cannot take this amount in this currency.", detail: "no units for " + o.Currency}
	}
	form := url.Values{
		"mode":                                              {"payment"},
		"submit_type":                                       {"pay"},
		"line_items[0][quantity]":                           {"1"},
		"line_items[0][price_data][currency]":               {strings.ToLower(o.Currency)},
		"line_items[0][price_data][unit_amount]":            {strconv.FormatInt(units, 10)},
		"line_items[0][price_data][product_data][name]":     {o.Title},
		"client_reference_id":                               {o.Key},
		"metadata[" + stripeMark + "]":                      {o.Key},
		"payment_intent_data[metadata][" + stripeMark + "]": {o.Key},
		"payment_intent_data[description]":                  {o.Title},
		"success_url":                                       {o.Back}, "cancel_url": {o.Left},
		"expires_at": {strconv.FormatInt(o.Until.Unix(), 10)},
		// What people pay is what the invoice says, in its own currency.
		"adaptive_pricing[enabled]": {"false"},
		"locale":                    {"auto"},
	}
	if o.Save {
		// Only a card can be kept in a way that the customer recognizes later.
		form.Set("payment_method_types[0]", "card")
		form.Set("customer_creation", "always")
		form.Set("payment_intent_data[setup_future_usage]", "off_session")
	}
	if o.Email != "" {
		form.Set("customer_email", o.Email)
	}
	if word, _, _ := strings.Cut(strings.ToLower(o.Language), "-"); slices.Contains(stripeSpeaks, word) {
		form.Set("locale", word)
	}
	var x stripeSession
	if e := s.call(ctx, "POST", "/v1/checkout/sessions", form, o.Key, &x); e != nil {
		return payStarted{}, e
	}
	if !stripeName.MatchString(x.ID) || x.URL == "" || x.Live != s.live || x.Amount != units || !strings.EqualFold(x.Currency, o.Currency) {
		return payStarted{}, &payTrouble{text: "Stripe answered something else than we asked. Try again in a moment.", detail: "the payment page of Stripe does not fit what was asked"}
	}
	return payStarted{Ref: x.ID, Address: x.URL}, nil
}

func (s *stripeMoney) stop(ctx context.Context, ref string) error {
	if !stripeName.MatchString(ref) {
		return missing
	}
	var x stripeSession
	return s.call(ctx, "POST", "/v1/checkout/sessions/"+ref+"/expire", url.Values{}, "", &x)
}

// stripeFinal are the refusals that another try does not change.
var stripeFinal = map[string]string{
	"authentication_required":          "The bank wants the customer to confirm this payment, so the customer has to pay it in the portal.",
	"expired_card":                     "The card has expired.",
	"lost_card":                        "The bank does not accept this card any more.",
	"stolen_card":                      "The bank does not accept this card any more.",
	"pickup_card":                      "The bank does not accept this card any more.",
	"revocation_of_authorization":      "The customer told the bank to stop these payments.",
	"revocation_of_all_authorizations": "The customer told the bank to stop these payments.",
	"stop_payment_order":               "The customer told the bank to stop these payments.",
	"card_not_supported":               "This card cannot pay by itself.",
	"invalid_account":                  "The bank does not accept this card any more.",
}

func (s *stripeMoney) charge(ctx context.Context, o payCharge) (string, error) {
	units, ok := stripeUnits(o.Amount, o.Currency)
	if !ok || units <= 0 {
		return "", &payTrouble{text: "Stripe cannot take this amount in this currency.", detail: "no units for " + o.Currency}
	}
	form := url.Values{"amount": {strconv.FormatInt(units, 10)}, "currency": {strings.ToLower(o.Currency)}, "customer": {o.Customer}, "payment_method": {o.Method}, "payment_method_types[0]": {"card"},
		"confirm": {"true"}, "off_session": {"true"}, "description": {o.Title}, "metadata[" + stripeMark + "]": {o.Key}}
	var x stripeIntent
	if e := s.call(ctx, "POST", "/v1/payment_intents", form, o.Key, &x); e != nil {
		return "", e
	}
	if !stripeName.MatchString(x.ID) || x.Live != s.live {
		return "", &payTrouble{text: "Stripe answered something else than we asked.", detail: "the payment of Stripe does not fit what was asked", again: true}
	}
	return x.ID, nil
}

// seek finds a payment of a customer by the name it has here.
func (s *stripeMoney) seek(ctx context.Context, customer, key string) (string, error) {
	after := ""
	for range 50 {
		form := url.Values{"customer": {customer}, "limit": {"100"}}
		if after != "" {
			form.Set("starting_after", after)
		}
		var list struct {
			More bool `json:"has_more"`
			Data []struct {
				ID       string
				Metadata map[string]string `json:"metadata"`
			}
		}
		if e := s.call(ctx, "GET", "/v1/payment_intents", form, "", &list); e != nil {
			return "", e
		}
		for _, x := range list.Data {
			if after = x.ID; x.Metadata[stripeMark] == key {
				return x.ID, nil
			}
		}
		if !list.More || len(list.Data) == 0 {
			return "", nil
		}
	}
	return "", &payTrouble{text: "Stripe has too many payments of this customer.", detail: "too many payments to look through", again: true}
}

func (s *stripeMoney) forget(ctx context.Context, method string) error {
	if !stripeName.MatchString(method) {
		return missing
	}
	var x struct{}
	return s.call(ctx, "POST", "/v1/payment_methods/"+method+"/detach", url.Values{}, "", &x)
}

type stripeSession struct {
	ID, Status, URL, Currency string
	Paid                      string        `json:"payment_status"`
	Amount                    int64         `json:"amount_total"`
	Live                      bool          `json:"livemode"`
	Key                       string        `json:"client_reference_id"`
	Intent                    *stripeIntent `json:"payment_intent"`
}
type stripeIntent struct {
	ID, Status, Currency string
	Amount               int64
	Live                 bool              `json:"livemode"`
	Metadata             map[string]string `json:"metadata"`
	Charge               *stripeCharge     `json:"latest_charge"`
	Customer             string            `json:"customer"`
	Way                  string            `json:"payment_method"`
	Later                string            `json:"setup_future_usage"`
}
type stripeCharge struct {
	ID, Status, Currency string
	Amount, Created      int64
	Captured             int64          `json:"amount_captured"`
	Balance              *stripeBalance `json:"balance_transaction"`
	// Undone is what took the money back when a payment failed after all.
	Undone *stripeBalance `json:"failure_balance_transaction"`
	Method struct {
		Type string
		Card struct{ Brand, Last4 string }
	} `json:"payment_method_details"`
}
type stripeBalance struct {
	ID, Currency         string
	Amount, Fee, Created int64
}

// UnmarshalJSON also reads only the name of a movement. Then the rest is not
// known yet.
func (b *stripeBalance) UnmarshalJSON(raw []byte) error {
	if json.Unmarshal(raw, &b.ID) == nil {
		return nil
	}
	type whole stripeBalance
	return json.Unmarshal(raw, (*whole)(b))
}

// moved fills in what a movement did on the account at Stripe.
func (b *stripeBalance) moved(m *payMove) {
	if b == nil || b.Currency == "" {
		m.Pending = true
		return
	}
	m.SettledCurrency = strings.ToUpper(b.Currency)
	m.Settled = stripeAmount(max(b.Amount, -b.Amount), m.SettledCurrency)
	m.Fee = stripeAmount(b.Fee, m.SettledCurrency)
}

// stripeWay writes a way to pay as people know it.
func stripeWay(name string) string {
	if known := map[string]string{"visa": "Visa", "mastercard": "Mastercard", "amex": "American Express", "sepa_debit": "SEPA", "us_bank_account": "ACH", "ideal": "iDEAL", "paypal": "PayPal", "card": "Card"}[name]; known != "" {
		return known
	}
	if name == "" {
		return ""
	}
	return strings.ToUpper(name[:1]) + strings.ReplaceAll(name[1:], "_", " ")
}

// look asks what became of a payment. It works everything out from how things
// stand at Stripe now, so it does not matter which messages came, how often and
// in what order.
func (s *stripeMoney) look(ctx context.Context, ref string) (payState, error) {
	if !stripeName.MatchString(ref) {
		return payState{}, missing
	}
	var out payState
	intent := &stripeIntent{}
	if strings.HasPrefix(ref, "pi_") {
		if e := s.call(ctx, "GET", "/v1/payment_intents/"+ref, url.Values{"expand[]": {"latest_charge.balance_transaction", "latest_charge.failure_balance_transaction"}}, "", intent); e != nil {
			return out, e
		}
		out = payState{Key: intent.Metadata[stripeMark], Live: intent.Live, Status: payWorking}
		switch intent.Status {
		case "succeeded":
			out.Status = payPaid
		case "canceled", "requires_payment_method", "requires_action", "requires_confirmation":
			out.Status = payFailed
		}
		out.Currency = strings.ToUpper(intent.Currency)
	} else {
		var x stripeSession
		if e := s.call(ctx, "GET", "/v1/checkout/sessions/"+ref, url.Values{"expand[]": {"payment_intent.latest_charge.balance_transaction", "payment_intent.latest_charge.failure_balance_transaction"}}, "", &x); e != nil {
			return out, e
		}
		out = payState{Key: x.Key, Live: x.Live, Currency: strings.ToUpper(x.Currency), Status: payOpen}
		if x.Intent != nil {
			intent = x.Intent
		}
		switch {
		case x.Paid == "paid" || intent.Status == "succeeded":
			out.Status = payPaid
		case x.Status == "expired":
			out.Status = payEnded
		case x.Status == "complete" && (intent.Status == "requires_payment_method" || intent.Status == "canceled"):
			out.Status = payFailed
		case x.Status == "complete":
			out.Status = payWorking
		}
	}
	out.Intent = intent.ID
	if intent.Later == "off_session" && stripeName.MatchString(intent.Customer) && stripeName.MatchString(intent.Way) {
		out.Customer, out.Saved = intent.Customer, intent.Way
	}
	c := intent.Charge
	if c == nil {
		if out.Status == payPaid {
			return out, &payTrouble{text: "Stripe does not say yet how this was paid.", detail: "a paid payment without a charge", again: true}
		}
		return out, nil
	}
	if out.Method = stripeWay(c.Method.Type); c.Method.Card.Last4 != "" {
		out.Method = strings.TrimSpace(stripeWay(c.Method.Card.Brand) + " ···· " + c.Method.Card.Last4)
	}
	// Money that came in and went back again counts both ways.
	undone := c.Undone != nil
	if c.Status == "succeeded" && out.Status == payPaid || undone {
		units := c.Captured
		if units == 0 {
			units = c.Amount
		}
		m := payMove{Key: c.ID, Kind: payIn, At: time.Unix(c.Created, 0), Amount: stripeAmount(units, strings.ToUpper(c.Currency)), Currency: strings.ToUpper(c.Currency)}
		c.Balance.moved(&m)
		if c.Balance != nil && c.Balance.Created > c.Created {
			// A bank debit begins days before the money is there.
			m.At = time.Unix(c.Balance.Created, 0)
		}
		out.Moves = append(out.Moves, m)
		if undone {
			back := payMove{Key: c.ID + "-failed", Kind: payUndone, At: m.At, Amount: m.Amount, Currency: m.Currency}
			if c.Undone.moved(&back); c.Undone.Created > 0 {
				back.At = time.Unix(c.Undone.Created, 0)
			}
			out.Moves = append(out.Moves, back)
		}
	}
	if len(out.Moves) == 0 || intent.ID == "" {
		return out, nil
	}
	if e := s.refunds(ctx, intent.ID, &out); e != nil {
		return out, e
	}
	return out, s.disputes(ctx, intent.ID, c, &out)
}

func (s *stripeMoney) refunds(ctx context.Context, intent string, out *payState) error {
	after := ""
	for range 20 {
		form := url.Values{"payment_intent": {intent}, "limit": {"100"}, "expand[]": {"data.balance_transaction", "data.failure_balance_transaction"}}
		if after != "" {
			form.Set("starting_after", after)
		}
		var list struct {
			More bool `json:"has_more"`
			Data []struct {
				ID, Status, Currency string
				Amount, Created      int64
				Metadata             map[string]string
				Why                  string         `json:"failure_reason"`
				Balance              *stripeBalance `json:"balance_transaction"`
				Back                 *stripeBalance `json:"failure_balance_transaction"`
			}
		}
		if e := s.call(ctx, "GET", "/v1/refunds", form, "", &list); e != nil {
			return e
		}
		for _, r := range list.Data {
			after = r.ID
			if r.Metadata[stripeMark] != "" && (r.Status == "failed" || r.Status == "canceled") {
				out.Unsent = append(out.Unsent, r.Metadata[stripeMark])
			}
			// A refund that waits already took the money when Stripe says so.
			if r.Balance == nil && r.Status != "succeeded" || r.Status == "canceled" && r.Back == nil {
				continue
			}
			code := strings.ToUpper(r.Currency)
			m := payMove{Key: r.ID, Kind: payRefund, At: time.Unix(r.Created, 0), Amount: stripeAmount(r.Amount, code), Currency: code, Asked: r.Metadata[stripeMark]}
			r.Balance.moved(&m)
			out.Moves = append(out.Moves, m)
			if r.Back != nil {
				back := payMove{Key: r.ID + "-failed", Kind: payBack, At: time.Unix(r.Back.Created, 0), Amount: m.Amount, Currency: code}
				r.Back.moved(&back)
				out.Moves = append(out.Moves, back)
			}
		}
		if !list.More || after == "" {
			return nil
		}
	}
	return nil
}

// disputes adds what the bank of the customer took back, and gave back again. What
// counts is what moved on the account, in the currency of the payment: a part can
// come back, and a dispute can be in the currency of the customer's bank.
func (s *stripeMoney) disputes(ctx context.Context, intent string, c *stripeCharge, out *payState) error {
	var list struct {
		Data []struct {
			ID, Status, Currency string
			Amount, Created      int64
			Balances             []stripeBalance `json:"balance_transactions"`
		}
	}
	if e := s.call(ctx, "GET", "/v1/disputes", url.Values{"payment_intent": {intent}, "limit": {"100"}}, "", &list); e != nil {
		return e
	}
	for _, d := range list.Data {
		if !slices.Contains([]string{"won", "lost", "warning_closed", "prevented"}, d.Status) {
			out.Disputed = true
		}
		all, code := cmp.Or(c.Captured, c.Amount), strings.ToUpper(c.Currency)
		whole, taken := all, int64(0)
		if strings.EqualFold(d.Currency, code) {
			whole = d.Amount
		}
		for _, b := range d.Balances {
			if b.Amount < 0 && taken == 0 {
				taken = -b.Amount
			}
		}
		for _, b := range d.Balances {
			units := max(b.Amount, -b.Amount)
			if !strings.EqualFold(b.Currency, code) && taken > 0 {
				units = int64(math.Round(float64(whole) * float64(units) / float64(taken)))
			}
			if len(d.Balances) == 2 && d.Status == "won" && b.Amount > 0 && !strings.EqualFold(b.Currency, code) {
				// All of it came back. The rate moved in between, and not the debt.
				units = whole
			}
			// What the bank took above the payment is lost, and so a cost.
			if above := units - all; above > 0 {
				if units = all; strings.EqualFold(b.Currency, code) {
					if b.Amount > 0 {
						above = -above
					}
					b.Fee += above
					b.Amount += above
				}
			}
			m := payMove{Key: b.ID, Kind: payDispute, At: time.Unix(b.Created, 0), Amount: stripeAmount(units, code), Currency: code}
			if b.Amount > 0 {
				m.Kind = payBack
			}
			if b.Amount == 0 {
				m.Kind, m.Amount = payFee, 0
			}
			b.moved(&m)
			out.Moves = append(out.Moves, m)
		}
	}
	return nil
}

type stripeEvent struct {
	ID, Type string
	Created  int64
	Live     bool `json:"livemode"`
	Data     struct {
		Object struct {
			ID, Object string
			Key        string            `json:"client_reference_id"`
			Intent     json.RawMessage   `json:"payment_intent"`
			Metadata   map[string]string `json:"metadata"`
		}
	}
}

// about names the payments an event can belong to.
func (v stripeEvent) about() payNews {
	x := v.Data.Object
	n := payNews{At: time.Unix(v.Created, 0), Key: x.Key}
	if n.Key == "" {
		n.Key = x.Metadata[stripeMark]
	}
	if x.Object == "checkout.session" || x.Object == "payment_intent" {
		n.Ref = x.ID
	}
	var id string
	var whole struct{ ID string }
	if json.Unmarshal(x.Intent, &id) == nil && id != "" {
		n.Intent = id
	} else if json.Unmarshal(x.Intent, &whole) == nil {
		n.Intent = whole.ID
	}
	if x.Object == "payment_intent" {
		n.Intent = x.ID
	}
	return n
}

// news lists what happened since a moment, for when no message came through.
func (s *stripeMoney) news(ctx context.Context, since time.Time) ([]payNews, error) {
	var out []payNews
	after := ""
	for range 200 {
		form := url.Values{"limit": {"100"}, "created[gte]": {strconv.FormatInt(since.Unix(), 10)}, "types[]": stripeNews}
		if after != "" {
			form.Set("starting_after", after)
		}
		var list struct {
			More bool `json:"has_more"`
			Data []stripeEvent
		}
		if e := s.call(ctx, "GET", "/v1/events", form, "", &list); e != nil {
			return nil, e
		}
		for _, v := range list.Data {
			after = v.ID
			if v.Live == s.live {
				out = append(out, v.about())
			}
		}
		if !list.More || after == "" {
			return out, nil
		}
	}
	return nil, &payTrouble{text: "Stripe has too much news at once.", detail: "more than 20000 events", again: true}
}

// heard reads a message that Stripe sent and signed.
func (s *stripeMoney) heard(h http.Header, raw []byte, secret string, now time.Time) (payNews, error) {
	stamp, marks := "", []string{}
	for _, part := range strings.Split(h.Get("Stripe-Signature"), ",") {
		switch k, v, _ := strings.Cut(strings.TrimSpace(part), "="); k {
		case "t":
			stamp = v
		case "v1":
			marks = append(marks, v)
		}
	}
	at, e := strconv.ParseInt(stamp, 10, 64)
	if e != nil || len(marks) == 0 {
		return payNews{}, fmt.Errorf("the message is not signed")
	}
	sum := hmac.New(sha256.New, []byte(secret))
	sum.Write([]byte(stamp + "."))
	sum.Write(raw)
	want, ok := sum.Sum(nil), false
	for _, m := range marks {
		if got, e := hex.DecodeString(m); e == nil && hmac.Equal(got, want) {
			ok = true
		}
	}
	if !ok {
		return payNews{}, fmt.Errorf("the signature is not right")
	}
	if age := now.Sub(time.Unix(at, 0)); age > stripeSlack || age < -stripeSlack {
		return payNews{}, fmt.Errorf("the message is too old")
	}
	var v stripeEvent
	if e := json.Unmarshal(raw, &v); e != nil {
		return payNews{}, fmt.Errorf("the message cannot be read")
	}
	if v.Live != s.live {
		// A test message says nothing about real money, and the other way around.
		return payNews{}, nil
	}
	return v.about(), nil
}

// accept checks a key before it is kept: that it works, and may do what is
// needed.
func (s *stripeMoney) accept(ctx context.Context) (payAccount, error) {
	var out payAccount
	var balance struct {
		Live bool `json:"livemode"`
	}
	lacks := func(e error) bool { t, ok := e.(*payTrouble); return ok && t.key && strings.Contains(t.detail, "403") }
	if e := s.call(ctx, "GET", "/v1/balance", nil, "", &balance); lacks(e) {
		// What a payment cost is under the same permission.
		return out, &payTrouble{text: "This key may not read Balance at Stripe. Give it that permission, or use the secret key.", detail: "no permission for Balance"}
	} else if e != nil {
		return out, e
	} else if balance.Live != s.live {
		return out, &payTrouble{text: "Stripe says that this key is of another kind than it looks.", detail: "livemode differs"}
	}
	for _, x := range [][2]string{{"/v1/checkout/sessions", "Checkout Sessions"}, {"/v1/payment_intents", "PaymentIntents"}, {"/v1/refunds", "Charges and Refunds"}, {"/v1/disputes", "Disputes"}, {"/v1/events", "Events"}} {
		var list struct{}
		if e := s.call(ctx, "GET", x[0], url.Values{"limit": {"1"}}, "", &list); lacks(e) {
			return out, &payTrouble{text: "This key may not read " + x[1] + " at Stripe. Give it that permission, or use the secret key.", detail: "no permission for " + x[1]}
		} else if e != nil {
			return out, e
		}
	}
	var account struct {
		ID       string
		Charges  *bool                 `json:"charges_enabled"`
		Profile  struct{ Name string } `json:"business_profile"`
		Settings struct {
			Dashboard struct {
				Name string `json:"display_name"`
			}
		}
	}
	if e := s.call(ctx, "GET", "/v1/account", nil, "", &account); e == nil {
		out.ID, out.Name = account.ID, cmpOr(account.Settings.Dashboard.Name, account.Profile.Name)
		if s.live && account.Charges != nil && !*account.Charges {
			return out, &payTrouble{text: "This account at Stripe cannot take real payments yet. Finish its activation at Stripe first.", detail: "charges are not enabled"}
		}
	} else if !lacks(e) {
		return out, e
	}
	return out, nil
}

func (s *stripeMoney) refund(ctx context.Context, intent string, amount float64, code, key string) error {
	units, ok := stripeUnits(amount, code)
	if !ok || units <= 0 || !stripeName.MatchString(intent) {
		return &payTrouble{text: "Stripe cannot pay back this amount.", detail: "no units for " + code}
	}
	// Stripe forgets after a day that it had a refund already, so ask for it.
	after := ""
	for more := true; more; {
		form := url.Values{"payment_intent": {intent}, "limit": {"100"}}
		if after != "" {
			form.Set("starting_after", after)
		}
		var list struct {
			More bool `json:"has_more"`
			Data []struct {
				ID       string
				Metadata map[string]string
			}
		}
		if e := s.call(ctx, "GET", "/v1/refunds", form, "", &list); e != nil {
			return e
		}
		for _, r := range list.Data {
			if after = r.ID; r.Metadata[stripeMark] == key {
				return nil
			}
		}
		more = list.More && len(list.Data) > 0
	}
	var x struct{ ID string }
	return s.call(ctx, "POST", "/v1/refunds", url.Values{"payment_intent": {intent}, "amount": {strconv.FormatInt(units, 10)}, "metadata[" + stripeMark + "]": {key}}, key, &x)
}
