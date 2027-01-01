package binnenkern

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"
)

// PayingSaved lets a customer save a card while paying a document of an
// agreement, such as a subscription. Later documents of that agreement are then
// paid with it by themselves on the day they are due. The provider keeps the
// card. Here is only its name there and its last digits.
type PayingSaved struct {
	// Resource is one record for each card that a customer saved.
	Resource                                                  string
	Party, Person, Provider, Account, Test, Label, Status, At string
	Customer, Method, Words, Payment, Detail                  string
	Ready, Leaving, Gone                                      string
	// Auto, Save, With and Stopped are fields of a payment. Auto says that it
	// went by itself with the card in With. Save says that the customer agreed to
	// save the card. Stopped says that nobody tries again. Said, if there is one,
	// has the words that the customer agreed to, in the language they read.
	Auto, Save, With, Stopped string
	Said                      string `json:"Said,omitempty"`
	// Agreements are what the documents belong to, by the list of the documents.
	Agreements map[string]PayingAgreement
}
type PayingAgreement struct {
	// Link is the link of a document to its agreement, Card the link of an
	// agreement to the card, and Due the day when a document has to be paid.
	// Scope is the view of agreements that go on. When one has ended and nothing
	// of it is due any more, its card is removed.
	// Void is the view of documents that nobody has to pay any more. Left, if
	// there is one, is the view of agreements that have ended with something that
	// still has to go on a document.
	Link, Card, Due, Scope, Void string
	Left                         string `json:"Left,omitempty"`
}

const (
	// savedWord is what the button to stop a card sends.
	savedWord = "stop_card"
	payTries  = 4
	payDays   = 3
	// payRepeat is how long the provider knows a key, with room to spare. After
	// that the same request would be another payment.
	payRepeat      = 20 * time.Hour
	payCollectEach = time.Minute
	// payWords is what a customer agrees to. It is kept with the card.
	payWords = "Save this card, and pay the next invoices with it on the day they are due. I can stop this in the portal at any time."
	// paySpoiled is why a card was removed.
	paySpoiled = "A void document had an online payment, so no card pays this agreement by itself any more."
)

type payCharge struct {
	Key, Title, Currency, Customer, Method string
	Amount                                 float64
}

func (a *Engine) checkSaved(p *Paying, kept func(string, []wantedField) error, party string) error {
	v := p.Saved
	if v == nil {
		return nil
	}
	if e := kept(v.Resource, []wantedField{{v.Party, "integer", party, false, false, ""}, {v.Person, "integer", a.config.Portal.People, false, true, ""}, {v.Provider, "string", "", false, false, ""}, {v.Test, "boolean", "", false, false, ""},
		{v.Label, "string", "", false, false, ""}, {v.At, "string", "", false, false, ""}, {v.Customer, "string", "", false, false, ""}, {v.Method, "string", "", false, false, ""}, {v.Words, "string", "", false, false, ""}, {v.Payment, "integer", p.Payments.Resource, false, false, ""}, {v.Detail, "string", "", false, true, ""}, {v.Account, "string", "", false, true, ""}}); e != nil {
		return e
	}
	if e := kept(p.Payments.Resource, []wantedField{{v.Auto, "boolean", "", false, false, ""}, {v.Save, "boolean", "", false, false, ""}, {v.With, "integer", v.Resource, false, true, ""}, {v.Stopped, "boolean", "", false, false, ""}}); e != nil {
		return e
	}
	if v.Said != "" {
		if e := kept(p.Payments.Resource, []wantedField{{v.Said, "string", "", false, true, ""}}); e != nil {
			return e
		}
	}
	cards := a.resource(v.Resource)
	for _, x := range []string{v.Ready, v.Leaving, v.Gone} {
		if f := cards.fieldOrNil(v.Status); f == nil || !slices.Contains(f.Enum, x) {
			return fmt.Errorf("%q is no status of %s", x, v.Resource)
		}
	}
	if len(v.Agreements) == 0 {
		return fmt.Errorf("Agreements says what a saved card pays")
	}
	for _, route := range sortedKeys(v.Agreements) {
		y := v.Agreements[route]
		if _, ok := p.Documents[route]; !ok {
			return fmt.Errorf("nobody can pay %s online", route)
		}
		r := a.resource(route)
		link := r.fieldOrNil(y.Link)
		if link == nil || link.Ref == "" {
			return fmt.Errorf("%q is no link of %s to an agreement", y.Link, route)
		}
		if f := a.resource(link.Ref).fieldOrNil(y.Card); f == nil || f.Ref != v.Resource || !f.Optional || !f.Derived {
			return fmt.Errorf("%q is no optional link of %s to a card", y.Card, link.Ref)
		}
		if y.Void != "" && len(a.config.Views[route][y.Void]) == 0 {
			return fmt.Errorf("%q is no view of %s", y.Void, route)
		}
		if y.Left != "" && len(a.config.Views[link.Ref][y.Left]) == 0 {
			return fmt.Errorf("%q is no view of %s", y.Left, link.Ref)
		}
		if len(a.config.Views[link.Ref][y.Scope]) == 0 {
			return fmt.Errorf("%q is no view of %s that go on", y.Scope, link.Ref)
		}
		if f := r.fieldOrNil(y.Due); f == nil || f.Type != "date" {
			return fmt.Errorf("%q is no day of %s", y.Due, route)
		}
	}
	return nil
}

// tries and days are how often a refused card is tried, and how many days are
// in between.
func (x *payConnection) tries() int { return cmp.Or(x.Tries, payTries) }
func (x *payConnection) days() int  { return cmp.Or(x.Days, payDays) }

func (c *cashier) cards() *Resource { return c.full.resource(c.Saved.Resource) }
func (c *cashier) card(x Row, name string) string {
	return argString(x, c.cards().field(name).Key)
}

// agreement is what a document belongs to, when saved cards can pay for it.
func (c *cashier) agreement(s *State, route string, doc Row) (*Resource, Row) {
	if c.Saved == nil || doc == nil {
		return nil, nil
	}
	y, ok := c.Saved.Agreements[route]
	if !ok {
		return nil, nil
	}
	link := c.full.resource(route).field(y.Link)
	r := c.full.resource(link.Ref)
	return r, s.find(r.Route, num(doc[link.Key]))
}

// cardOf is the card that pays an agreement, or nothing when it is not used any
// more. The card of a customer pays nothing of an agreement that was given to
// another one.
func (c *cashier) cardOf(s *State, agreements *Resource, x Row) Row {
	if card := c.linkedCard(s, agreements, x); card != nil && c.sameParty(agreements.Route, x, card) {
		return card
	}
	return nil
}

// sameParty tells whether a document or an agreement is of the customer who
// saved a card.
func (c *cashier) sameParty(route string, x, card Row) bool {
	id, ok := c.partyOf(route, x)
	return !ok || id == num(card[c.cards().field(c.Saved.Party).Key])
}

// partyOf is the customer of a document or an agreement.
func (c *cashier) partyOf(route string, x Row) (int, bool) {
	var link *Field
	if i := slices.IndexFunc(c.full.config.Portal.Records, func(r PortalRecord) bool { return r.Resource == route }); i >= 0 {
		link = c.full.resource(route).field(c.full.config.Portal.Records[i].Party)
	} else {
		link = c.full.linkTo(route, c.cards().field(c.Saved.Party).Ref)
	}
	if link == nil {
		return 0, false
	}
	return num(x[link.Key]), true
}

// linkedCard is the card in use that an agreement names, whoever saved it.
func (c *cashier) linkedCard(s *State, agreements *Resource, x Row) Row {
	if c.Saved == nil || x == nil {
		return nil
	}
	for _, route := range sortedKeys(c.Saved.Agreements) {
		y := c.Saved.Agreements[route]
		if c.full.resource(route).field(y.Link).Ref != agreements.Route {
			continue
		}
		if card := s.find(c.Saved.Resource, num(x[agreements.field(y.Card).Key])); card != nil && c.card(card, c.Saved.Status) == c.Saved.Ready {
			return card
		}
	}
	return nil
}

// fits tells whether a card belongs to the account that is connected now.
func (c *cashier) fits(card Row, conn *payConnection) bool {
	r := c.cards()
	return conn != nil && conn.Into > 0 && c.atHand(card, conn) && (conn.Live || num(card[r.field(c.Saved.Party).Key]) == conn.Party)
}

// atHand tells whether the key that is used now is of the account with a card.
func (c *cashier) atHand(card Row, conn *payConnection) bool {
	return c.card(card, c.Saved.Provider) == conn.Provider && card[c.cards().field(c.Saved.Test).Key] == !conn.Live && c.card(card, c.Saved.Account) == conn.Account
}

// going tells whether a payment by itself is on its way, and its end is not
// known yet.
func (c *cashier) going(y Row) bool {
	return c.Saved != nil && c.of(y, c.Saved.Auto) == true && c.of(y, c.Payments.Status) == payStarting
}

// covers tells whether the customer agreed that a card pays a document: the ones
// that are due from the day on which it was saved. What was late already, and the
// rest of the document that they paid themselves, is not among them.
func (c *cashier) covers(s *State, route string, doc, card Row) bool {
	v := c.Saved
	at, e := time.Parse(time.RFC3339, c.card(card, v.At))
	day := argString(doc, c.full.resource(route).field(v.Agreements[route].Due).Key)
	if e != nil || !c.sameParty(route, doc, card) || day == "" || day < at.In(c.full.location()).Format(time.DateOnly) {
		return false
	}
	first := s.find(c.list.Route, num(card[c.cards().field(v.Payment).Key]))
	return first == nil || num(c.of(first, c.Documents[route].Link)) != num(doc["id"])
}

// saveCard keeps the card of a payment, when the customer agreed to that before
// paying. The provider said that it was paid.
func (c *cashier) saveCard(s *State, y Row, seen payState) error {
	v := c.Saved
	if v == nil || c.of(y, v.Save) != true || seen.Status != payPaid || seen.Customer == "" || seen.Saved == "" {
		return nil
	}
	r := c.cards()
	if len(s.where(r.Route, r.field(v.Payment).Key, y["id"])) > 0 {
		return nil
	}
	route, doc := c.document(s, y)
	agreements, x := c.agreement(s, route, doc)
	if x == nil {
		return nil
	}
	// A page that was open before a document became void can still save a card. It
	// pays nothing, and the provider has to forget it.
	_, spoiled := c.voided(s, route, x)
	status, detail := v.Ready, any(nil)
	if spoiled {
		status, detail = v.Leaving, paySpoiled
	}
	// Another card takes the place of the one before.
	if old := c.linkedCard(s, agreements, x); old != nil && !spoiled {
		if _, e := c.keep(s, r, num(old["id"]), Row{v.Status: v.Leaving}); e != nil {
			return e
		}
	}
	words := payWords
	if v.Said != "" {
		words = cmp.Or(c.text(y, v.Said), words)
	}
	made, e := c.keep(s, r, 0, Row{v.Party: c.of(y, c.Payments.Party), v.Person: c.of(y, c.Payments.Person), v.Provider: c.of(y, c.Payments.Provider), v.Account: c.of(y, c.Payments.Account), v.Test: c.of(y, c.Payments.Test), v.Label: clipped(cmp.Or(seen.Method, "Card"), 60), v.Status: status, v.Detail: detail,
		v.At: stamp(c.full.now()), v.Customer: seen.Customer, v.Method: seen.Saved, v.Words: words, v.Payment: y["id"]})
	if e != nil || spoiled {
		return e
	}
	_, e = c.keep(s, agreements, num(x["id"]), Row{v.Agreements[route].Card: made["id"]})
	return e
}

// collectable is what a card has to pay of a document now, and which try it is.
// Nothing is paid twice: a document that was paid by itself once, or from which money
// went back, is for people.
func (c *cashier) collectable(s *State, conn *payConnection, route string, doc, card Row) (amount float64, try int) {
	a, v, p := c.full, c.Saved, c.Payments
	amount = c.due(s, route, doc)
	day := argString(doc, a.resource(route).field(v.Agreements[route].Due).Key)
	if amount <= 0 || day > a.now().In(a.location()).Format(time.DateOnly) || !c.covers(s, route, doc, card) {
		return 0, 0
	}
	if _, x := c.agreement(s, route, doc); x != nil {
		if waits, spoiled := c.voided(s, route, x); waits || spoiled {
			return 0, 0
		}
	}
	d := c.Documents[route]
	if early, ok := a.config.Actions[d.Action].Early[d.Amount]; ok {
		// Whoever pays in time pays less, also with a card.
		n, until := a.lowerUntil(s, early, record{a.resource(route), doc})
		if less, _ := n.(float64); less > 0 && until != "" && a.now().In(a.location()).Format(time.DateOnly) <= until {
			amount = min(amount, less)
		}
	}
	kind := c.moves.field(c.Moves.Kind).Key
	var last time.Time
	wait := time.Duration(0)
	for _, y := range c.ofDocument(s, route, num(doc["id"])) {
		for _, m := range s.where(c.moves.Route, c.moves.field(c.Moves.Payment).Key, y["id"]) {
			if x := m[kind]; x == payRefund || x == payDispute || x == payUndone {
				return 0, 0
			}
		}
		status := c.of(y, p.Status)
		if c.elsewhere(y) && status != payPaid {
			continue
		}
		if c.of(y, v.Auto) != true {
			// Somebody may be paying right now. Such a page closes within an hour.
			if status == payOpen || status == payStarting && a.now().Sub(c.time(y, p.At)) < 5*time.Minute {
				return 0, 0
			}
			continue
		}
		try++
		switch {
		case status != payFailed && status != payEnded:
			// It paid already, or nobody knows yet whether it did.
			return 0, 0
		case num(c.of(y, v.With)) != num(card["id"]):
			// That was another card.
			continue
		case c.of(y, v.Stopped) == true:
			return 0, 0
		}
		if at := c.time(y, p.At); at.After(last) {
			last = at
			// Without an answer of the bank it did not count as a try.
			wait = map[bool]time.Duration{true: time.Duration(conn.days()) * 24 * time.Hour, false: 24 * time.Hour}[status == payFailed]
		}
	}
	if !last.IsZero() && a.now().Before(last.Add(wait)) {
		return 0, 0
	}
	return amount, try + 1
}

// voided looks at documents of an agreement that nobody has to pay any more.
// What was on them can come back on a later one. When a payment of such a
// document is not over yet, cards wait. When its money moved, because it went back
// or came in after all, a payment by itself could take what the customer took back
// or paid already. Nobody can tell on which later document that is, so the
// agreement is spoiled for cards, and people pay and settle the rest.
func (c *cashier) voided(s *State, route string, x Row) (waits, spoiled bool) {
	y := c.Saved.Agreements[route]
	if y.Void == "" || x == nil {
		return false, false
	}
	link := c.full.resource(route).field(y.Link)
	party, known := c.partyOf(link.Ref, x)
	for _, doc := range s.where(route, link.Key, x["id"]) {
		if !c.full.eligible(Action{Resource: route, Scope: y.Void}, doc) {
			continue
		}
		for _, z := range c.ofDocument(s, route, num(doc["id"])) {
			if c.elsewhere(z) || known && num(c.of(z, c.Payments.Party)) != party {
				// A test, or the money of another customer.
				continue
			}
			if len(s.where(c.moves.Route, c.moves.field(c.Moves.Payment).Key, z["id"])) > 0 {
				return false, true
			}
			status := c.of(z, c.Payments.Status)
			waits = waits || status == payStarting || status == payOpen || status == payWorking
		}
	}
	return waits, false
}

// over tells whether an agreement has ended and nothing of it can still be due
// for the customer who saved a card.
func (c *cashier) over(s *State, route string, x, card Row) bool {
	y, r := c.Saved.Agreements[route], c.full.resource(route)
	link := r.field(y.Link)
	if c.full.eligible(Action{Resource: link.Ref, Scope: y.Scope}, x) {
		return false
	}
	if y.Left != "" && c.full.eligible(Action{Resource: link.Ref, Scope: y.Left}, x) && c.sameParty(link.Ref, x, card) {
		return false
	}
	for _, doc := range s.where(route, link.Key, x["id"]) {
		if !c.sameParty(route, doc, card) {
			continue
		}
		void := y.Void != "" && c.full.eligible(Action{Resource: route, Scope: y.Void}, doc)
		if open, _ := doc[r.field(c.Documents[route].Open).Key].(float64); open > tiny && !void {
			return false
		}
		for _, z := range c.ofDocument(s, route, num(doc["id"])) {
			if c.of(z, c.Payments.Status) == payWorking || c.going(z) {
				return false
			}
		}
	}
	return true
}

type payTurn struct {
	route     string
	doc, card int
}

// collectNow has the saved cards pay what is due.
func (a *Engine) collectNow(ctx context.Context, provider payProvider, conn *payConnection) error {
	release, e := a.acquire(!a.distant())
	if e != nil {
		return e
	}
	c := a.cashier()
	v := c.Saved
	r := c.cards()
	var turns []payTurn
	var leaving, ended, spoiled []int
	for _, card := range a.state.where(r.Route, r.field(v.Status).Key, v.Leaving) {
		leaving = append(leaving, num(card["id"]))
	}
	for _, card := range a.state.where(r.Route, r.field(v.Status).Key, v.Ready) {
		if !c.fits(card, conn) {
			continue
		}
		for _, route := range sortedKeys(v.Agreements) {
			y := v.Agreements[route]
			docs := a.resource(route)
			link := docs.field(y.Link)
			for _, x := range a.state.where(link.Ref, a.resource(link.Ref).field(y.Card).Key, card["id"]) {
				if _, wrong := c.voided(&a.state, route, x); wrong {
					spoiled = append(spoiled, num(card["id"]))
				} else if c.over(&a.state, route, x, card) {
					ended = append(ended, num(card["id"]))
				}
				for _, doc := range a.state.where(route, link.Key, x["id"]) {
					if amount, _ := c.collectable(&a.state, conn, route, doc, card); amount > 0 {
						turns = append(turns, payTurn{route: route, doc: num(doc["id"]), card: num(card["id"])})
					}
				}
			}
		}
	}
	release()
	if len(ended)+len(spoiled) > 0 {
		e = a.payChange(func(c *cashier, s *State) error {
			for _, id := range ended {
				if _, e := c.keep(s, c.cards(), id, Row{c.Saved.Status: c.Saved.Leaving}); e != nil {
					return e
				}
			}
			for _, id := range spoiled {
				if _, e := c.keep(s, c.cards(), id, Row{c.Saved.Status: c.Saved.Leaving, c.Saved.Detail: paySpoiled}); e != nil {
					return e
				}
			}
			return nil
		})
	}
	for _, t := range turns {
		if ctx.Err() != nil {
			break
		}
		e = errors.Join(e, steady(func() error { return a.collectOne(ctx, conn, t) }))
	}
	// Cards that go have time, and the provider can be silent about them.
	for _, id := range leaving {
		if ctx.Err() != nil {
			break
		}
		e = errors.Join(e, a.forgetCard(ctx, provider, conn, id))
	}
	return e
}

// collectOne pays one document. The payment is saved before the provider hears
// of it, so that a server that stops in between knows what to ask.
func (a *Engine) collectOne(ctx context.Context, conn *payConnection, t payTurn) error {
	id := 0
	e := a.payChange(func(c *cashier, s *State) error {
		v, p := c.Saved, c.Payments
		card, doc := s.find(v.Resource, t.card), s.find(t.route, t.doc)
		agreements, x := c.agreement(s, t.route, doc)
		now, e := a.payConnection()
		if e != nil {
			return e
		}
		if card == nil || x == nil || now == nil || !now.At.Equal(conn.At) || !c.fits(card, now) {
			return errPaySame
		}
		if y := c.cardOf(s, agreements, x); y == nil || num(y["id"]) != t.card {
			return errPaySame
		}
		amount, try := c.collectable(s, now, t.route, doc, card)
		if amount <= 0 {
			return errPaySame
		}
		r := c.full.resource(t.route)
		// Two copies of a workspace that try the same are one payment there.
		sum := sha256.Sum256(encode([]any{now.Account, a.config.Name, a.opt.Tenant, a.opt.Company, t.route, t.doc, c.card(card, v.Method), try}))
		made, e := c.keep(s, c.list, 0, Row{p.Key: "pay-" + hex.EncodeToString(sum[:16]), p.Provider: now.Provider, p.Account: now.Account, p.Status: payStarting, p.Test: !now.Live, p.Disputed: false, p.Amount: amount, p.Currency: argString(doc, r.field(r.field(c.Documents[t.route].Open).CurrencyField).Key),
			p.Party: card[c.cards().field(v.Party).Key], p.Person: card[c.cards().field(v.Person).Key], p.Into: float64(now.Into), p.Method: c.card(card, v.Label), p.At: stamp(a.now()), p.Waits: true, p.Next: stamp(a.now().Add(2 * time.Minute)),
			c.Documents[t.route].Link: float64(t.doc), v.Auto: true, v.Save: false, v.Stopped: false, v.With: card["id"]})
		id = num(made["id"])
		return e
	})
	if e != nil || id == 0 {
		return e
	}
	return a.payCharge(ctx, id, true)
}

// payCharge asks the provider to take a payment from a saved card, or finds out
// what became of it. The same key again is the same payment there.
func (a *Engine) payCharge(ctx context.Context, id int, may bool) error {
	provider, conn, e := a.payProvider()
	if e != nil {
		return e
	}
	release, e := a.acquire(!a.distant())
	if e != nil {
		return e
	}
	c := a.cashier()
	y := a.state.find(c.list.Route, id)
	if y == nil || provider == nil || c.of(y, c.Saved.Auto) != true || c.text(y, c.Payments.Reference) != "" {
		release()
		return nil
	}
	v := c.Saved
	card := a.state.find(v.Resource, num(c.of(y, v.With)))
	route, doc := c.document(&a.state, y)
	if card == nil || doc == nil || !c.belongs(y, conn) {
		release()
		return a.payUnseen(id, false)
	}
	going := c.going(y)
	r := a.resource(route)
	title := numberOf(r, num(doc["id"]))
	amount, _ := c.of(y, c.Payments.Amount).(float64)
	order := payCharge{Key: c.text(y, c.Payments.Key), Title: title, Currency: c.text(y, c.Payments.Currency), Customer: c.card(card, v.Customer), Method: c.card(card, v.Method), Amount: amount}
	// What was settled in another way since, a card that was removed and a key
	// that the provider forgot by now are no reason to pay any more.
	fresh := going && c.fits(card, conn) && a.now().Sub(c.time(y, c.Payments.At)) < payRepeat && c.card(card, v.Status) == v.Ready && c.dueBut(&a.state, route, doc, id) >= amount-tiny
	release()
	outer := ctx
	ctx, cancel := context.WithTimeout(outer, 2*payWait)
	defer cancel()
	// First the provider says whether it has this payment already. An answer can
	// have been lost, and a workspace can come from an older copy.
	asked := false
	ref, e := provider.seek(ctx, order.Customer, order.Key)
	if e == nil && ref == "" {
		if !going {
			return a.payRest(id)
		}
		if !may {
			return a.payEnd(id, payEnded, "The card was not charged before another key took over.", false)
		}
		if !fresh {
			return a.payEnd(id, payEnded, "It was not needed any more.", false)
		}
		asked = true
		ref, e = provider.charge(ctx, order)
	}
	var t *payTrouble
	if errors.As(e, &t) {
		log.Print("online payments: ", t.detail)
	}
	switch {
	case e == nil:
	case t == nil:
		return e
	case t.again && cutShort(outer):
		return e // The next pass asks again, and first whether it went through.
	case t.again || t.key && !asked:
		// Without an answer nobody knows whether an earlier try took the money.
		return a.payLater(id, e)
	case !going:
		return a.payRest(id)
	case t.key:
		return a.payEnd(id, payEnded, t.text, false)
	case t.refused && t.intent != "":
		return a.payRefused(conn, id, t.intent, t.text, t.final)
	default:
		return a.payRefused(conn, id, "", t.text, true)
	}
	if e := a.payChange(func(c *cashier, s *State) error {
		_, e := c.keep(s, c.list, id, Row{c.Payments.Reference: ref, c.Payments.Intent: ref, c.Payments.Status: payWorking})
		return e
	}); e != nil {
		return e
	}
	e = a.payLook(ctx, id)
	if e != nil && cutShort(ctx) && !cutShort(outer) {
		// Only the time for this charge is over, and not that of the pass.
		e = errors.Join(e, a.payLater(id, e))
	}
	return e
}

// payRest has nobody look again at a payment that is over, whatever the news
// about it was.
func (a *Engine) payRest(id int) error {
	return a.payChange(func(c *cashier, s *State) error {
		y := s.find(c.list.Route, id)
		if y == nil || c.of(y, c.Payments.Waits) != true || c.going(y) {
			return errPaySame
		}
		_, e := c.keep(s, c.list, id, Row{c.Payments.Waits: false, c.Payments.Next: nil})
		return e
	})
}

func (a *Engine) payEnd(id int, status, why string, stopped bool) error {
	return a.payChange(func(c *cashier, s *State) error {
		_, e := c.keep(s, c.list, id, Row{c.Payments.Status: status, c.Payments.Waits: false, c.Payments.Next: nil, c.Payments.Detail: why, c.Saved.Stopped: stopped})
		return e
	})
}

// payRefused notes that a card did not pay, and whether anybody tries again.
func (a *Engine) payRefused(conn *payConnection, id int, ref, why string, final bool) error {
	return a.payChange(func(c *cashier, s *State) error {
		y := s.find(c.list.Route, id)
		if y == nil {
			return errPaySame
		}
		in := Row{c.Payments.Status: payFailed, c.Payments.Waits: false, c.Payments.Next: nil, c.Payments.Detail: why, c.Saved.Stopped: final || c.triedOut(s, conn, y)}
		if ref != "" {
			in[c.Payments.Reference], in[c.Payments.Intent] = ref, ref
		}
		_, e := c.keep(s, c.list, id, in)
		return e
	})
}

// triedOut tells whether this was the last try with a card.
func (c *cashier) triedOut(s *State, conn *payConnection, y Row) bool {
	n := 1
	route, doc := c.document(s, y)
	if doc == nil {
		return true
	}
	for _, x := range c.ofDocument(s, route, num(doc["id"])) {
		if num(x["id"]) != num(y["id"]) && c.of(x, c.Saved.Auto) == true && c.of(x, c.Payments.Status) == payFailed && num(c.of(x, c.Saved.With)) == num(c.of(y, c.Saved.With)) {
			n++
		}
	}
	return n >= conn.tries()
}

// forgetCard has the provider remove a card.
func (a *Engine) forgetCard(ctx context.Context, provider payProvider, conn *payConnection, id int) error {
	release, e := a.acquire(!a.distant())
	if e != nil {
		return e
	}
	c := a.cashier()
	v := c.Saved
	card := a.state.find(v.Resource, id)
	method, mine := "", false
	if card != nil {
		method = c.card(card, v.Method)
		mine = c.atHand(card, conn)
	}
	release()
	if card == nil {
		return nil
	}
	detail := card[c.cards().field(v.Detail).Key]
	if mine {
		if e = provider.forget(ctx, method); e != nil {
			var t *payTrouble
			if !errors.As(e, &t) || t.again {
				return e
			}
			if !t.gone {
				detail = "Remove it at the provider as well. It did not work from here."
			}
		}
	} else {
		detail = "Another key is in use now, so remove it at the provider as well."
	}
	return a.payChange(func(c *cashier, s *State) error {
		if x := s.find(v.Resource, id); x == nil || c.card(x, v.Status) != v.Leaving {
			return errPaySame
		}
		_, e := c.keep(s, c.cards(), id, Row{v.Status: v.Gone, v.Detail: detail})
		return e
	})
}

// The portal

// payingCard is the card behind a page: that of an agreement, or of a document
// whose agreement this person cannot open any more because it has ended.
func (g *patron) payingCard(route string, x Row) Row {
	root := g.a.main()
	c := root.cashier()
	agreements := c.full.resource(route)
	if _, ok := c.Saved.Agreements[route]; ok {
		if agreements, x = c.agreement(&root.state, route, x); x == nil || g.c.record(agreements.Route) != nil && g.sees(agreements.Route, num(x["id"])) != nil {
			return nil
		}
	}
	card := c.cardOf(&root.state, agreements, x)
	if card == nil || num(card[c.cards().field(c.Saved.Party).Key]) != g.party {
		return nil
	}
	return card
}

// savedPanel says on the page of an agreement which card pays for it.
func (g *patron) savedPanel(route string, x Row) Row {
	root := g.a.main()
	c := root.cashier()
	if c == nil || c.Saved == nil {
		return nil
	}
	card := g.payingCard(route, x)
	if card == nil {
		return nil
	}
	conn, e := root.payConnection()
	return Row{"Label": c.card(card, c.Saved.Label), "Works": e == nil && c.fits(card, conn)}
}

// savedOffer says on the page of a document whether a card pays it by itself,
// or whether somebody can save one.
func (g *patron) savedOffer(c *cashier, route string, x Row, out Row) {
	root := g.a.main()
	agreements, y := c.agreement(&root.state, route, x)
	if y == nil {
		return
	}
	seen := g.c.record(agreements.Route) != nil && g.sees(agreements.Route, num(y["id"])) != nil
	if seen {
		out["Agreement"] = Row{"Href": fmt.Sprintf("%s/%s/%d", g.base, agreements.Route, num(y["id"])), "Label": g.number(agreements.Route, num(y["id"]))}
	}
	conn, e := root.payConnection()
	card := c.cardOf(&root.state, agreements, y)
	if card == nil || e != nil || !c.fits(card, conn) {
		// Somebody who does not see the agreement cannot decide about it.
		if _, spoiled := c.voided(&root.state, route, y); seen && !spoiled {
			out["Words"] = g.a.say(payWords)
		}
		return
	}
	if waits, spoiled := c.voided(&root.state, route, y); waits || spoiled {
		// It pays nothing now.
		return
	}
	if !c.covers(&root.state, route, x, card) || !seen && g.payingCard(route, x) == nil {
		return
	}
	r := c.full.resource(route)
	due := r.field(c.Saved.Agreements[route].Due)
	out["Card"] = c.card(card, c.Saved.Label)
	stopped, tried := false, false
	for _, z := range c.ofDocument(&root.state, route, num(x["id"])) {
		if c.of(z, c.Saved.Auto) == true && c.of(z, c.Payments.Status) == payFailed && num(c.of(z, c.Saved.With)) == num(card["id"]) {
			tried, stopped = true, stopped || c.of(z, c.Saved.Stopped) == true
		}
	}
	switch {
	case stopped:
		if out["Refused"] = true; seen {
			out["Words"] = g.a.say(payWords)
		}
	case tried:
		out["Again"] = true
	default:
		out["On"] = (&view{a: g.a}).cell(*due, r.project(x, true))
	}
}

// portalCard is a customer who does not want a card to pay any more.
func (a *Engine) portalCard(g *patron, c *PortalRecord, id int) error {
	root := a.main()
	k := root.cashier()
	if k == nil || k.Saved == nil {
		return missing
	}
	card := g.payingCard(c.Resource, root.state.find(c.Resource, id))
	if card == nil {
		return nil
	}
	s := root.state.clone()
	if _, e := k.keep(&s, k.cards(), num(card["id"]), Row{k.Saved.Status: k.Saved.Leaving}); e != nil {
		return e
	}
	return root.commit(s)
}
