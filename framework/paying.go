package binnenkern

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// Paying lets a customer pay a document online, such as an invoice, on the page
// of a payment provider. What really happened is always asked from the
// provider. A browser that comes back and a message that arrives only say that
// it is time to ask.
//
// Every movement of money has a name of its own at the provider and becomes one
// record here. An action of the application books it. When that is refused, the
// record waits with the reason, because the money moved all the same.
type Paying struct {
	Payments PayingPayments
	Moves    PayingMoves
	// Documents are what people can pay, by their list.
	Documents map[string]PayingDocument
	// Into is the list of accounts where the money can arrive, such as banks.
	Into string
	// Page is where an administrator gives the keys.
	Page    string
	Refunds *PayingRefunds `json:"Refunds,omitempty"`
	// Saved are the cards that pay for an agreement by themselves.
	Saved *PayingSaved `json:"Saved,omitempty"`
}

// PayingPayments is one record for each time somebody went to pay.
type PayingPayments struct {
	Resource string
	// Key names the payment at the provider as well. Reference and Intent are
	// the names that the provider gave it, and Address is its page.
	Key, Provider, Reference, Intent, Address string
	Status, Test, Method, Detail, Disputed    string
	Amount, Currency, Party, Person, Into     string
	// At is when it began and Until when the page closes. Checked is when the
	// provider was asked last, Waits whether to ask again, and Next when.
	At, Until, Checked, Waits, Next string
	// Account is the account at the provider that the payment was made with.
	Account string
}

// PayingMoves is one record for each time that money moved.
type PayingMoves struct {
	Resource                                                       string
	Payment, Key, Kind, Status, At, Date, Amount, Currency, Reason string
	// Got is what arrived in the currency of the books when the payment was in
	// another one. Fee is what the provider kept, in the currency of FeeIn.
	Got, Fee, FeeIn string
	Waiting, Booked string
	// Book names the action that books each kind.
	Book map[string]string
	// Refund is the link to the refund that somebody here asked for.
	Refund string `json:"Refund,omitempty"`
}
type PayingDocument struct {
	// Link is the link of a payment to the document. Scope is the view of what
	// can be paid, and Open the amount that is still due.
	Link, Scope, Open string
	// Action and Amount name the action that records a payment by hand and its
	// input for the amount, so that both start with the same one.
	Action, Amount string
}

// PayingRefunds are the refunds that people here ask for.
type PayingRefunds struct {
	Resource                            string
	Payment, Amount, Status, Detail, At string
	Waiting, Sent, Done, Refused        string
}

const (
	payStarting = "Starting"
	payOpen     = "Open"
	payWorking  = "Under way"
	payPaid     = "Paid"
	payFailed   = "Refused"
	payEnded    = "Not paid"

	payIn      = "Payment"
	payBack    = "Returned"
	payRefund  = "Refund"
	payDispute = "Dispute"
	payUndone  = "Failed"
	payFee     = "Fee"

	// payPageFor is how long the page of the provider stays open.
	payPageFor = time.Hour
	// payWait is how long a question to the provider can take.
	payWait     = 20 * time.Second
	payNewsEach = 5 * time.Minute
	// The provider keeps its news for thirty days.
	payNewsKept = 29 * 24 * time.Hour
	payAtOnce   = 4

	// What can take all the time of a pass.
	payRefunds, payNewsList = "refunds", "news"
)

var (
	payStates = []string{payStarting, payOpen, payWorking, payPaid, payFailed, payEnded}
	payKinds  = []string{payIn, payBack, payRefund, payDispute, payUndone, payFee}
	// payClient follows no other address, because the key would go along.
	payClient = &http.Client{Timeout: payWait, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
)

// payProvider is what a payment provider has to be able to do.
type payProvider interface {
	// server is where it is asked.
	server() string
	// accept checks a new key.
	accept(context.Context) (payAccount, error)
	// start opens a page where somebody can pay, and stop closes it.
	start(context.Context, payOrder) (payStarted, error)
	stop(ctx context.Context, ref string) error
	// look says how things stand, with every movement of money so far.
	look(ctx context.Context, ref string) (payState, error)
	// news lists payments to look at since a moment, and heard reads a signed
	// message that says so.
	news(ctx context.Context, since time.Time) ([]payNews, error)
	heard(h http.Header, raw []byte, secret string, now time.Time) (payNews, error)
	refund(ctx context.Context, intent string, amount float64, currency, key string) error
	// charge takes a payment from a saved card and returns its name, seek finds
	// one by its key, and forget removes a card.
	charge(context.Context, payCharge) (string, error)
	seek(ctx context.Context, customer, key string) (string, error)
	forget(ctx context.Context, method string) error
}

type payAccount struct{ ID, Name string }
type payOrder struct {
	Key, Title, Currency, Email, Language, Back, Left string
	Amount                                            float64
	Until                                             time.Time
	// Save keeps the card for later payments.
	Save bool
}
type payStarted struct{ Ref, Address string }
type payState struct {
	Status, Key, Intent, Method, Currency string
	// Customer and Saved name a card that was saved with this payment.
	Customer, Saved string
	Live, Disputed  bool
	Moves           []payMove
	// Unsent are the refunds, by their key, that never reached the customer.
	Unsent []string
}
type payMove struct {
	Key, Kind, Currency, SettledCurrency string
	// Asked is the refund here that led to it.
	Asked                string
	Amount, Settled, Fee float64
	At                   time.Time
	// Pending says that the provider does not know its own fee yet.
	Pending bool
}
type payNews struct {
	Ref, Intent, Key string
	At               time.Time
}

// payTrouble says why a provider did not do something, in words for people, and
// in words for the log that hold nothing secret.
type payTrouble struct {
	text, detail, code, intent string
	again, gone, key, refused  bool
	// final says that the same card will not work the next time either.
	final bool
}

func (t *payTrouble) Error() string { return t.text }

func (p *Paying) resources() []string {
	if p == nil {
		return nil
	}
	return []string{p.Payments.Resource, p.Moves.Resource}
}

func (a *Engine) checkPaying() error {
	p := a.config.Paying
	if p == nil {
		return nil
	}
	if e := a.checkPayingOne(p); e != nil {
		return fmt.Errorf("Paying: %w", e)
	}
	return nil
}
func (a *Engine) checkPayingOne(p *Paying) error {
	if a.config.Portal == nil || a.config.AccountingCurrency == "" {
		return fmt.Errorf("online payments need a portal and an accounting currency")
	}
	party := a.resource(a.config.Portal.People).field(a.config.Portal.Party).Ref
	if a.resource(p.Into) == nil || a.isLine(p.Into) {
		return fmt.Errorf("Into names the list of accounts where money arrives")
	}
	if !strings.HasPrefix(p.Page, "/") {
		return fmt.Errorf("Page is where an administrator gives the keys")
	}
	kept := func(route string, fields []wantedField) error {
		r := a.resource(route)
		if r == nil || a.isLine(route) {
			return fmt.Errorf("unknown list %q", route)
		}
		for _, x := range fields {
			f := r.field(x.name)
			if f == nil || f.Type != x.kind || f.Ref != x.ref || f.Optional != x.optional || !f.Derived || f.Formula != "" || f.From != "" || f.Follows != "" {
				return fmt.Errorf("%q of %s cannot keep what the provider says", x.name, route)
			}
		}
		return nil
	}
	x, m := p.Payments, p.Moves
	if e := kept(x.Resource, []wantedField{{x.Key, "string", "", false, false, ""}, {x.Provider, "string", "", false, false, ""}, {x.Reference, "string", "", false, true, ""}, {x.Intent, "string", "", false, true, ""}, {x.Address, "string", "", false, true, ""},
		{x.Status, "string", "", false, false, ""}, {x.Test, "boolean", "", false, false, ""}, {x.Method, "string", "", false, true, ""}, {x.Detail, "string", "", false, true, ""}, {x.Disputed, "boolean", "", false, false, ""},
		{x.Amount, "number", "", false, false, ""}, {x.Currency, "string", "", false, false, ""}, {x.Party, "integer", party, false, false, ""}, {x.Person, "integer", a.config.Portal.People, false, true, ""}, {x.Into, "integer", p.Into, false, true, ""},
		{x.At, "string", "", false, false, ""}, {x.Until, "string", "", false, true, ""}, {x.Checked, "string", "", false, true, ""}, {x.Waits, "boolean", "", false, false, ""}, {x.Next, "string", "", false, true, ""}, {x.Account, "string", "", false, true, ""}}); e != nil {
		return e
	}
	if e := kept(m.Resource, []wantedField{{m.Payment, "integer", x.Resource, false, false, ""}, {m.Key, "string", "", false, false, ""}, {m.Kind, "string", "", false, false, ""}, {m.Status, "string", "", false, false, ""}, {m.At, "string", "", false, false, ""},
		{m.Amount, "number", "", false, false, ""}, {m.Currency, "string", "", false, false, ""}, {m.Reason, "string", "", false, true, ""}, {m.Got, "number", "", false, true, ""}, {m.Fee, "number", "", false, true, ""}, {m.FeeIn, "string", "", false, true, ""}}); e != nil {
		return e
	}
	list, moves := a.resource(x.Resource), a.resource(m.Resource)
	if list.field(x.Amount).CurrencyField != x.Currency || moves.field(m.Amount).CurrencyField != m.Currency {
		return fmt.Errorf("the amounts have to be in the currency of the payment")
	}
	if !list.field(x.Key).Unique || !moves.field(m.Key).Unique {
		return fmt.Errorf("the keys have to be unique")
	}
	if !slices.Equal(list.field(x.Status).Enum, payStates) {
		return fmt.Errorf("%s needs the values %v", x.Status, payStates)
	}
	if !slices.Equal(moves.field(m.Kind).Enum, payKinds) {
		return fmt.Errorf("%s needs the values %v", m.Kind, payKinds)
	}
	if f := moves.fieldOrNil(m.Date); f == nil || f.Type != "date" || f.Optional {
		return fmt.Errorf("%q is no day for the books", m.Date)
	}
	for _, v := range []string{m.Waiting, m.Booked} {
		if !slices.Contains(moves.field(m.Status).Enum, v) {
			return fmt.Errorf("%q is no status of %s", v, m.Resource)
		}
	}
	for _, kind := range payKinds {
		d, ok := a.config.Actions[m.Book[kind]]
		if !ok || d.Resource != m.Resource || d.Set[m.Status] != m.Booked {
			return fmt.Errorf("Book.%s is an action that sets %s to %s", kind, m.Status, m.Booked)
		}
		for _, in := range d.Inputs {
			if _, known := d.Suggest[in]; !slices.Contains(d.Optional, in) && !known {
				return fmt.Errorf("nobody is there to answer %s", in)
			}
		}
	}
	if len(p.Documents) == 0 {
		return fmt.Errorf("Documents says what people can pay")
	}
	for _, route := range sortedKeys(p.Documents) {
		d := p.Documents[route]
		r, shown := a.resource(route), a.config.Portal.record(route)
		if r == nil || shown == nil {
			return fmt.Errorf("the portal does not show %s", route)
		}
		if f := list.fieldOrNil(d.Link); f == nil || f.Ref != route || !f.Optional || !f.Derived {
			return fmt.Errorf("%q is no optional link to %s", d.Link, route)
		}
		if f := r.fieldOrNil(d.Open); f == nil || f.Type != "number" || f.CurrencyField == "" || len(a.config.Views[route][d.Scope]) == 0 {
			return fmt.Errorf("%s needs a view of what can be paid, and the amount that is due in its currency", route)
		}
		if act, ok := a.config.Actions[d.Action]; !ok || act.Resource != route || !slices.Contains(act.Inputs, d.Amount) {
			return fmt.Errorf("%q does not record a payment for %s", d.Action, route)
		}
	}
	if q := p.Refunds; q != nil {
		if e := kept(q.Resource, []wantedField{{q.Detail, "string", "", false, true, ""}, {q.At, "string", "", false, true, ""}}); e != nil {
			return e
		}
		r := a.resource(q.Resource)
		if f := r.fieldOrNil(q.Payment); f == nil || f.Ref != x.Resource || f.Optional {
			return fmt.Errorf("a refund needs its payment")
		}
		if f := r.fieldOrNil(q.Amount); f == nil || f.Type != "number" || f.Optional {
			return fmt.Errorf("a refund needs its amount")
		}
		if f := moves.fieldOrNil(m.Refund); f == nil || f.Ref != q.Resource || !f.Optional || !f.Derived {
			return fmt.Errorf("a movement needs a link to the refund that led to it")
		}
		for _, v := range []string{q.Waiting, q.Sent, q.Done, q.Refused} {
			if f := r.fieldOrNil(q.Status); f == nil || !slices.Contains(f.Enum, v) {
				return fmt.Errorf("%q is no status of %s", v, q.Resource)
			}
		}
	}
	return a.checkSaved(p, kept, party)
}

// cashier reads and writes the payments of a company.
type cashier struct {
	*Paying
	full        *Engine
	list, moves *Resource
}

func (a *Engine) cashier() *cashier {
	if a.config.Paying == nil {
		return nil
	}
	w := a.main().writer()
	return &cashier{Paying: a.config.Paying, full: w, list: w.resource(a.config.Paying.Payments.Resource), moves: w.resource(a.config.Paying.Moves.Resource)}
}

// of reads a field of a payment, and move one of a movement.
func (c *cashier) of(x Row, name string) any   { return x[c.list.field(name).Key] }
func (c *cashier) move(x Row, name string) any { return x[c.moves.field(name).Key] }
func (c *cashier) text(x Row, name string) string {
	return argString(x, c.list.field(name).Key)
}
func (c *cashier) time(x Row, name string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, c.text(x, name))
	return t
}
func (c *cashier) keep(s *State, r *Resource, id int, in Row) (Row, error) {
	if id > 0 {
		x := s.find(r.Route, id)
		if x == nil {
			return nil, missing
		}
		in[r.prefix()+"_version"] = x["version"]
	}
	return c.full.applyOperation(s, *r, id, in, true, "@workflow")
}

// ofDocument lists the payments of a document.
func (c *cashier) ofDocument(s *State, route string, id int) []Row {
	return s.where(c.list.Route, c.list.field(c.Documents[route].Link).Key, float64(id))
}

// document finds what a payment is for.
func (c *cashier) document(s *State, x Row) (string, Row) {
	for _, route := range sortedKeys(c.Documents) {
		if id := num(c.of(x, c.Documents[route].Link)); id > 0 {
			return route, s.find(route, id)
		}
	}
	return "", nil
}

// due is how much of a document somebody can still pay online. What is under
// way counts as paid.
func (c *cashier) due(s *State, route string, x Row) float64 { return c.dueBut(s, route, x, 0) }
func (c *cashier) dueBut(s *State, route string, x Row, but int) float64 {
	d := c.Documents[route]
	if x == nil || !c.full.eligible(Action{Resource: route, Scope: d.Scope}, x) {
		return 0
	}
	open, _ := x[c.full.resource(route).field(d.Open).Key].(float64)
	for _, y := range c.ofDocument(s, route, num(x["id"])) {
		if num(y["id"]) != but && !c.elsewhere(y) && (c.of(y, c.Payments.Status) == payWorking || c.going(y)) {
			amount, _ := c.of(y, c.Payments.Amount).(float64)
			open -= amount
		}
	}
	// Money that arrived and is not booked yet is not due either.
	for _, y := range c.ofDocument(s, route, num(x["id"])) {
		for _, m := range s.where(c.moves.Route, c.moves.field(c.Moves.Payment).Key, y["id"]) {
			if c.move(m, c.Moves.Status) == c.Moves.Waiting {
				amount, _ := c.move(m, c.Moves.Amount).(float64)
				if kind := c.move(m, c.Moves.Kind); kind == payIn || kind == payBack {
					open -= amount
				} else {
					open += amount
				}
			}
		}
	}
	return max(0, open)
}

// elsewhere tells whether a payment was made with the other kind of money than
// the key that is used now. A test says nothing about real money.
func (c *cashier) elsewhere(y Row) bool {
	conn, e := c.full.main().payConnection()
	return e == nil && conn != nil && c.of(y, c.Payments.Test) == conn.Live
}

// belongs tells whether the key that is used now can ask about a payment.
func (c *cashier) belongs(y Row, conn *payConnection) bool {
	p := c.Payments
	return conn != nil && c.of(y, p.Provider) == conn.Provider && c.of(y, p.Test) == !conn.Live && c.text(y, p.Account) == conn.Account
}

// payKey names a payment. It says nothing about anybody.
func payKey() string {
	raw := make([]byte, 16)
	rand.Read(raw)
	return "pay-" + hex.EncodeToString(raw)
}

// The worker

// paysOnline is what the worker keeps in memory.
type paysOnline struct {
	mu    sync.Mutex
	wakes map[int]bool
	asked time.Time
	// collected is when saved cards had their turn.
	collected time.Time
	// tired is when the key could not be read.
	tired time.Time
	// behind is what took all the time of a pass, refunds or news, so that the
	// others come first in the next one.
	behind string
	stop   context.CancelFunc
	done   chan struct{}
}

// wake has the worker look at payments right away.
func (a *Engine) wake(ids ...int) {
	p := &a.main().paysOnline
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.wakes == nil {
		p.wakes = map[int]bool{}
	}
	for _, id := range ids {
		p.wakes[id] = true
	}
}

func (a *Engine) startPaying() {
	if a.config.Paying == nil || a.opt.ReadAPI || a.opt.HoldSchedules {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &a.paysOnline
	p.stop, p.done = cancel, make(chan struct{})
	go func() {
		defer close(p.done)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			if e := steady(func() error { return a.payRound(ctx) }); e != nil && ctx.Err() == nil && !errors.Is(e, conflict) {
				log.Print("online payments: ", payDetail(e))
			}
		}
	}()
}
func (a *Engine) stopPaying() {
	if p := &a.paysOnline; p.stop != nil {
		p.stop()
		<-p.done
		p.stop = nil
	}
}

func payDetail(e error) string {
	var t *payTrouble
	if errors.As(e, &t) {
		return t.detail
	}
	return e.Error()
}

// payRound asks the provider about every payment whose time has come.
func (a *Engine) payRound(ctx context.Context) error {
	release, e := a.acquire(!a.distant())
	if e != nil {
		return e
	}
	c, now := a.cashier(), a.now()
	if c == nil {
		release()
		return nil
	}
	p := &a.paysOnline
	p.mu.Lock()
	ids := map[int]bool{}
	for id := range p.wakes {
		ids[id] = true
	}
	p.wakes = nil
	news := now.Sub(p.asked) >= payNewsEach || now.Before(p.asked)
	behind := p.behind
	p.behind = ""
	turn := c.Saved != nil && (now.Sub(p.collected) >= payCollectEach || now.Before(p.collected))
	p.mu.Unlock()
	any := false
	for _, y := range a.state.where(c.list.Route, c.list.field(c.Payments.Waits).Key, true) {
		any = true
		if !now.Before(c.time(y, c.Payments.Next)) {
			ids[num(y["id"])] = true
		}
	}
	any = any || len(a.state.all(c.list.Route)) > 0
	refunds := c.refundsToSend(&a.state)
	release()
	if len(ids) == 0 && len(refunds) == 0 && !(news && any) && !(turn && any) {
		return nil
	}
	provider, x, e := a.payProvider()
	if e != nil {
		// Saying so every second helps nobody.
		p.mu.Lock()
		defer p.mu.Unlock()
		if since := now.Sub(p.tired); since >= 0 && since < 10*time.Minute {
			return nil
		}
		p.tired = now
		return e
	}
	if provider == nil {
		refunds, news = nil, false
	}
	turn = turn && any && provider != nil
	news = news && any
	var failed error
	took := "" // Which of refunds and news was asked last.
	back := func() {
		for _, id := range refunds {
			if ctx.Err() != nil {
				return
			}
			took = payRefunds
			if e := a.sendRefund(ctx, provider, x, id); e != nil {
				log.Print("online payments: ", payDetail(e))
			}
		}
	}
	hear := func() {
		if !news || ctx.Err() != nil {
			return
		}
		news, took = false, payNewsList
		p.mu.Lock()
		before := p.asked
		p.asked = now
		p.mu.Unlock()
		if e := a.payNews(ctx, provider, x, ids); e != nil {
			log.Print("online payments: ", payDetail(e))
			if cutShort(ctx) && ctx.Value(heardMark{}) == nil {
				// The next pass has more time and asks again. When that is not enough
				// either, the payments go first.
				p.mu.Lock()
				p.asked = before
				p.mu.Unlock()
			}
		}
	}
	look := func() { a.payLooks(ctx, ids) }
	charge := func() {
		if !turn || ctx.Err() != nil {
			return
		}
		turn = false
		p.mu.Lock()
		p.collected = now
		p.mu.Unlock()
		failed = a.collectNow(ctx, provider, x)
	}
	// Cards come after payments and news, so that what was paid in another way is
	// known. Only news that took all the time before, or that gets no answer now,
	// does not keep them waiting.
	order := []func(){back, hear, look, charge}
	switch behind {
	case payRefunds:
		order = []func(){look, hear, look, charge, back}
	case payNewsList:
		order = []func(){look, charge, back, hear, look}
	}
	for _, step := range order {
		step()
	}
	// Whatever has no time left in this pass is still due at the next one, which
	// begins with the others.
	if (len(ids) > 0 || turn || news) && cutShort(ctx) {
		p.mu.Lock()
		p.behind = took
		p.mu.Unlock()
	}
	return failed
}

// payLooks asks after payments, a few at a time. Those that had their turn leave
// the list.
func (a *Engine) payLooks(ctx context.Context, ids map[int]bool) {
	list := slices.Sorted(maps.Keys(ids))
	for len(list) > 0 && ctx.Err() == nil {
		var all sync.WaitGroup
		now := list[:min(len(list), payAtOnce)]
		for _, id := range now {
			delete(ids, id)
			all.Go(func() {
				if e := steady(func() error { return a.payLook(ctx, id) }); e != nil {
					log.Print("online payments: ", payDetail(e))
					if ctx.Err() == nil && !errors.Is(e, conflict) {
						// Whatever went wrong, the next time is later.
						a.payPause(id, e)
					}
				}
			})
		}
		all.Wait()
		list = list[len(now):]
	}
}

// payNews asks what happened since the last time, so that a message that never
// arrived is not missed.
func (a *Engine) payNews(ctx context.Context, provider payProvider, x *payConnection, ids map[int]bool) error {
	now := a.now()
	since := a.payHeard(x)
	if since.IsZero() || now.Sub(since) > payNewsKept {
		since = now.Add(-payNewsKept)
	}
	list, e := provider.news(ctx, since.Add(-10*time.Minute))
	if e != nil {
		return e
	}
	release, e := a.acquire(!a.distant())
	if e != nil {
		return e
	}
	c := a.cashier()
	fresh := map[int]bool{}
	for _, n := range list {
		if y := c.find(&a.state, n); y != nil && c.time(y, c.Payments.Checked).Before(n.At.Add(2*time.Minute)) {
			fresh[num(y["id"])] = true
		}
	}
	release()
	if len(fresh) > 0 {
		// They are looked at right after this, but there may be no time for all of
		// them. The same news does not come twice, so each payment keeps that it
		// has some.
		mark := func(list ...int) error {
			return steady(func() error {
				return a.payChange(func(c *cashier, s *State) error {
					same := true
					for _, id := range list {
						if y := s.find(c.list.Route, id); y != nil && c.belongs(y, x) && c.asksAgain(y, now) {
							same = false
							if _, e := c.keep(s, c.list, id, Row{c.Payments.Waits: true, c.Payments.Next: stamp(now)}); e != nil {
								return e
							}
						}
					}
					if same {
						return errPaySame
					}
					return nil
				})
			})
		}
		maps.Copy(ids, fresh)
		list := slices.Sorted(maps.Keys(fresh))
		if e = mark(list...); e != nil {
			// One that cannot be saved keeps the others from nothing. Its news is
			// asked for again.
			e = nil
			for _, id := range list {
				e = errors.Join(e, mark(id))
			}
			if e != nil {
				return e
			}
		}
	}
	return a.keepHeard(x, now)
}

// asksAgain tells whether a payment would not be looked at now by itself.
func (c *cashier) asksAgain(y Row, now time.Time) bool {
	return c.of(y, c.Payments.Waits) != true || now.Before(c.time(y, c.Payments.Next))
}

// find is the payment that some news is about, or nothing when it was not made
// here.
func (c *cashier) find(s *State, n payNews) Row {
	for _, x := range [][2]string{{c.Payments.Reference, n.Ref}, {c.Payments.Intent, n.Intent}, {c.Payments.Key, n.Key}} {
		if x[1] == "" {
			continue
		}
		if list := s.where(c.list.Route, c.list.field(x[0]).Key, x[1]); len(list) > 0 {
			return list[0]
		}
	}
	return nil
}

// payLook asks the provider about one payment and keeps what it says. Nothing
// is held while it waits.
func (a *Engine) payLook(ctx context.Context, id int) error {
	provider, x, e := a.payProvider()
	if e != nil {
		return e
	}
	release, e := a.acquire(!a.distant())
	if e != nil {
		return e
	}
	c := a.cashier()
	y := a.state.find(c.list.Route, id)
	var ref string
	surplus, mine, charge := false, false, false
	if y != nil {
		ref, mine = c.text(y, c.Payments.Reference), provider != nil && c.belongs(y, x)
		// Also one that ended without an answer, when news says there is more.
		charge = mine && ref == "" && c.Saved != nil && c.of(y, c.Saved.Auto) == true
		if route, doc := c.document(&a.state, y); c.of(y, c.Payments.Status) == payOpen {
			amount, _ := c.of(y, c.Payments.Amount).(float64)
			surplus = c.due(&a.state, route, doc) < amount-tiny
		}
	}
	release()
	if y == nil {
		return nil
	}
	started := a.now()
	if charge {
		return a.payCharge(ctx, id, true)
	}
	if !mine || ref == "" {
		// Another key is in use now, or the page was never made.
		return a.payUnseen(id, mine)
	}
	outer := ctx
	ctx, cancel := context.WithTimeout(outer, 3*payWait)
	defer cancel()
	if surplus {
		// Somebody paid in another way meanwhile, or the document is void.
		if e := provider.stop(ctx, ref); e != nil {
			log.Print("online payments: ", payDetail(e))
		}
	}
	seen, e := provider.look(ctx, ref)
	if e != nil && cutShort(outer) {
		return e
	}
	if e != nil {
		return errors.Join(e, a.payLater(id, e))
	}
	return a.paySettle(id, seen, started)
}

// payActor is who a history names for what happens by itself.
var payActor = Identity{Role: "admin", Login: "Online payments"}

// payChange saves something about payments under the lock for changes.
func (a *Engine) payChange(work func(c *cashier, s *State) error) error {
	done, e := a.beginDecision()
	if e != nil {
		return e
	}
	defer done()
	a.principal, a.origin = "worker", "payments"
	who := a.actor
	a.actor = payActor
	defer func() { a.actor = who }()
	c := a.cashier()
	if c == nil {
		return missing
	}
	s := a.state.clone()
	if e := work(c, &s); e != nil {
		if errors.Is(e, errPaySame) {
			return nil
		}
		return e
	}
	return a.commit(s)
}

var errPaySame = errors.New("nothing changes")

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// payKeeps is how long a payment is tried that cannot be kept.
const payKeeps = 48 * time.Hour

// payClose closes the open pages of a connection that another one replaces, and
// asks once more about everything that is not over. After that nobody could.
func (a *Engine) payClose(ctx context.Context) {
	provider, conn, e := a.payProvider()
	if e != nil || provider == nil {
		return
	}
	release, e := a.acquire(!a.distant())
	if e != nil {
		return
	}
	c := a.cashier()
	var open, others, charges []int
	for _, y := range a.state.where(c.list.Route, c.list.field(c.Payments.Waits).Key, true) {
		if !c.belongs(y, conn) {
			continue
		}
		if c.of(y, c.Payments.Status) == payOpen {
			open = append(open, num(y["id"]))
		} else if c.text(y, c.Payments.Reference) != "" {
			others = append(others, num(y["id"]))
		} else if c.Saved != nil && c.of(y, c.Saved.Auto) == true {
			charges = append(charges, num(y["id"]))
		}
	}
	release()
	several := func(list []int, work func(id int) error) {
		for len(list) > 0 && ctx.Err() == nil {
			n := min(len(list), payAtOnce)
			var all sync.WaitGroup
			for _, id := range list[:n] {
				all.Go(func() {
					if e := steady(func() error { return work(id) }); e != nil {
						log.Print("online payments: before another account: ", payDetail(e))
					}
				})
			}
			all.Wait()
			list = list[n:]
		}
	}
	// Pages come first, because somebody can still pay there.
	several(open, func(id int) error { return a.payStop(ctx, provider, id) })
	several(others, func(id int) error { return a.payLook(ctx, id) })
	// Whoever leaves an account does not want it to charge a card now.
	several(charges, func(id int) error { return a.payCharge(ctx, id, false) })
}

// unpriced tells whether money of a payment came without what it cost.
func (c *cashier) unpriced(s *State, id int) bool {
	m := c.Moves
	key := c.moves.field(m.Key).Key
	rows := s.where(c.moves.Route, c.moves.field(m.Payment).Key, float64(id))
	for _, x := range rows {
		if c.move(x, m.Fee) == nil && !slices.ContainsFunc(rows, func(y Row) bool { return y[key] == argString(x, key)+"-fee" }) {
			return true
		}
	}
	return false
}

// payUnseen ends a payment for which no page was made, and leaves one alone
// that belongs to another key.
func (a *Engine) payUnseen(id int, mine bool) error {
	return a.payChange(func(c *cashier, s *State) error {
		y := s.find(c.list.Route, id)
		if y == nil || c.of(y, c.Payments.Waits) != true {
			return errPaySame
		}
		in := Row{c.Payments.Waits: false, c.Payments.Next: nil}
		if c.of(y, c.Payments.Status) == payPaid {
			if !mine && !c.elsewhere(y) && c.unpriced(s, id) {
				in[c.Payments.Detail] = "This was paid with another key, so its costs may be missing."
				if a.now().Sub(c.time(y, c.Payments.At)) < 60*24*time.Hour {
					// The first key can come back.
					in[c.Payments.Waits], in[c.Payments.Next] = true, stamp(a.now().Add(24*time.Hour))
				}
			}
		} else if !mine && c.elsewhere(y) && c.of(y, c.Payments.Test) == true {
			in[c.Payments.Status], in[c.Payments.Address], in[c.Payments.Detail] = payEnded, nil, "The test was over before this ended."
		} else if mine && c.of(y, c.Payments.Status) == payStarting {
			in[c.Payments.Status], in[c.Payments.Detail] = payEnded, "The page of the provider did not open."
		} else if !mine {
			in[c.Payments.Detail] = "This was started with another key, so nobody can ask how it ended."
			if until := c.time(y, c.Payments.Until); c.of(y, c.Payments.Status) == payOpen && a.now().Before(until) {
				// Somebody can still pay on that page, so nobody ends this yet.
				in[c.Payments.Waits], in[c.Payments.Next] = true, stamp(until.Add(time.Minute))
			}
		}
		_, e := c.keep(s, c.list, id, in)
		return e
	})
}

// payLater notes that the provider gave no answer.
func (a *Engine) payLater(id int, why error) error {
	return a.payChange(func(c *cashier, s *State) error {
		y := s.find(c.list.Route, id)
		if y == nil {
			return errPaySame
		}
		var t *payTrouble
		gone := errors.As(why, &t) && t.gone
		wait := min(time.Hour, max(time.Minute, a.now().Sub(c.time(y, c.Payments.At))/10))
		in := Row{c.Payments.Waits: !gone, c.Payments.Next: stamp(a.now().Add(wait))}
		if t != nil && t.key && c.of(y, c.Payments.Status) != payPaid {
			in[c.Payments.Detail] = t.text
		}
		if gone && c.of(y, c.Payments.Status) == payOpen {
			// Nobody can pay on a page that is closed.
			if until := c.time(y, c.Payments.Until); a.now().Before(until) {
				in[c.Payments.Waits], in[c.Payments.Next] = true, stamp(until.Add(time.Minute))
			} else {
				in[c.Payments.Status], in[c.Payments.Address] = payEnded, nil
			}
		}
		if gone {
			if in[c.Payments.Waits] == true {
				_, e := c.keep(s, c.list, id, in)
				return e
			}
			in[c.Payments.Next], in[c.Payments.Detail] = nil, "The provider does not know this payment with the key that is used now."
		} else if c.of(y, c.Payments.Waits) != true && c.of(y, c.Payments.Status) != payPaid {
			return errPaySame
		}
		_, e := c.keep(s, c.list, id, in)
		return e
	})
}

// payPause puts off a payment whose time has come and that went wrong here, and
// keeps why.
func (a *Engine) payPause(id int, why error) {
	e := a.payChange(func(c *cashier, s *State) error {
		y := s.find(c.list.Route, id)
		if y == nil || c.of(y, c.Payments.Waits) == true && a.now().Before(c.time(y, c.Payments.Next)) {
			return errPaySame
		}
		var t *payTrouble
		if c.of(y, c.Payments.Waits) != true && errors.As(why, &t) {
			// The provider answered, and that is kept already.
			return errPaySame
		}
		_, e := c.keep(s, c.list, id, Row{c.Payments.Waits: true, c.Payments.Next: stamp(a.now().Add(time.Hour)), c.Payments.Detail: clipped(why.Error(), 400)})
		return e
	})
	if e != nil {
		log.Print("online payments: ", payDetail(e))
	}
}

// paySettle keeps what the provider says. First every movement of money is
// saved, so that none is lost, and then each is booked on its own.
func (a *Engine) paySettle(id int, seen payState, started time.Time) error {
	var waiting []int
	e := a.payChange(func(c *cashier, s *State) error {
		y := s.find(c.list.Route, id)
		if y == nil {
			return errPaySame
		}
		p, m, now := c.Payments, c.Moves, a.now()
		in := Row{p.Checked: stamp(started), p.Waits: false, p.Next: nil}
		if seen.Key != "" && seen.Key != c.text(y, p.Key) || seen.Live == (c.of(y, p.Test) == true) {
			in[p.Detail] = "The provider answers with another payment. Nothing was booked."
			_, e := c.keep(s, c.list, id, in)
			return e
		}
		known := map[string]Row{}
		for _, x := range s.where(c.moves.Route, c.moves.field(m.Payment).Key, float64(id)) {
			known[argString(x, c.moves.field(m.Key).Key)] = x
		}
		books := a.config.AccountingCurrency
		held, unpriced, since := false, false, now
		// One movement that cannot be kept does not stop the others.
		var trouble error
		keep := func(id int, row Row) bool {
			// Try it on a copy first. The copy does not know what changed before it,
			// so it never takes the place of the state itself.
			next := s.clone()
			_, e := c.keep(&next, c.moves, id, maps.Clone(row))
			if e == nil {
				_, e = c.keep(s, c.moves, id, maps.Clone(row))
			}
			if e != nil {
				trouble = e
			}
			return e == nil
		}
		slices.SortStableFunc(seen.Moves, func(x, y payMove) int { return x.At.Compare(y.At) })
		for _, x := range seen.Moves {
			old := known[x.Key]
			if old != nil {
				if c.move(old, m.Fee) != nil || known[x.Key+"-fee"] != nil {
					continue
				}
				if x.Pending {
					unpriced = true
					continue
				}
				// The fee became known after the money was booked.
				x = payMove{Key: x.Key + "-fee", Kind: payFee, At: x.At, Currency: x.Currency, Fee: x.Fee, SettledCurrency: x.SettledCurrency}
				if x.Fee == 0 {
					// Nothing to book, and nothing to ask for any more.
					keep(num(old["id"]), Row{m.Fee: 0.0, m.FeeIn: x.SettledCurrency})
					continue
				}
			} else if x.Pending {
				if unpriced = true; x.Currency != books && now.Sub(x.At) < time.Hour {
					// What arrives in the currency of the books is known in a moment.
					held = true
					continue
				}
			}
			row := Row{m.Payment: float64(id), m.Key: x.Key, m.Kind: x.Kind, m.Status: m.Waiting, m.At: stamp(x.At), m.Date: x.At.In(a.location()).Format(time.DateOnly), m.Amount: x.Amount, m.Currency: x.Currency}
			if !x.Pending {
				row[m.Fee], row[m.FeeIn] = x.Fee, x.SettledCurrency
				if x.SettledCurrency == books && x.Currency != books && x.Settled > 0 {
					row[m.Got] = x.Settled
				}
			}
			if refund := c.refundOf(s, y, x.Asked); refund > 0 {
				row[m.Refund] = float64(refund)
			}
			if kept := keep(0, row); !kept && x.Kind != payFee && !x.Pending {
				// What it cost may be what does not fit. The rest is worth more.
				row[m.Fee], row[m.FeeIn], row[m.Got] = nil, nil, nil
				if kept = keep(0, row); !kept && x.Kind == payIn {
					held, since = true, x.At
				}
			} else if !kept && x.Kind == payIn {
				// Nobody is asked for this money again.
				held, since = true, x.At
			}
		}
		status := seen.Status
		if was := c.text(y, p.Status); was == payPaid || held && status == payPaid {
			status = cmp.Or(map[bool]string{true: payPaid}[was == payPaid], payWorking)
		}
		in[p.Status], in[p.Disputed] = status, seen.Disputed
		if seen.Intent != "" {
			in[p.Intent] = seen.Intent
		}
		if seen.Method != "" {
			in[p.Method] = clipped(seen.Method, 60)
		}
		if status != payOpen {
			in[p.Address] = nil
		}
		if status != payFailed || c.text(y, p.Status) != payFailed {
			in[p.Detail] = nil
		}
		if v := c.Saved; v != nil && status == payFailed && c.of(y, v.Auto) == true && c.text(y, p.Status) != payFailed {
			in[p.Detail] = "The card was refused."
			if conn, e := a.payConnection(); e == nil && conn != nil {
				in[v.Stopped] = c.triedOut(s, conn, y)
			}
		}
		// The money counts, also when the card cannot be kept.
		next := s.clone()
		e := c.saveCard(&next, y, seen)
		if e == nil {
			e = c.saveCard(s, y, seen)
		}
		if e != nil {
			log.Print("online payments: a card cannot be kept: ", e)
			in[p.Detail] = clipped("The payment is here, but the card could not be saved: "+e.Error(), 400)
		}
		for _, x := range s.where(c.moves.Route, c.moves.field(m.Payment).Key, float64(id)) {
			if c.move(x, m.Status) == m.Waiting {
				waiting = append(waiting, num(x["id"]))
			}
		}
		wait := payAgain(status, now.Sub(c.time(y, p.At)), len(waiting) > 0, unpriced)
		if held {
			wait = 2 * time.Minute
		}
		if trouble != nil {
			// Money moved, so somebody has to know until it is here.
			log.Print("online payments: a movement cannot be kept: ", trouble)
			in[p.Detail], wait = clipped("The provider reports money that cannot be kept here: "+trouble.Error(), 400), min(24*time.Hour, max(time.Hour, now.Sub(c.time(y, p.At))/10))
			if held && now.Sub(since) > payKeeps {
				// Asking again does not help. Now somebody has to decide.
				wait = 0
			}
		}
		if wait > 0 {
			in[p.Waits], in[p.Next] = true, stamp(now.Add(wait))
		}
		_, e = c.keep(s, c.list, id, in)
		return e
	})
	if e != nil {
		return e
	}
	slices.Sort(waiting)
	for _, x := range waiting {
		e = errors.Join(e, a.payBook(x))
	}
	if len(seen.Unsent) > 0 {
		e = errors.Join(e, a.payUnsent(id, seen.Unsent))
	}
	return e
}

// payUnsent notes the refunds that did not reach the customer. Booking comes
// first, because a refund can fail after it left.
func (a *Engine) payUnsent(id int, keys []string) error {
	return a.payChange(func(c *cashier, s *State) error {
		y, same := s.find(c.list.Route, id), true
		for _, key := range keys {
			q := c.refundOf(s, y, key)
			if q == 0 {
				continue
			}
			r := c.full.resource(c.Refunds.Resource)
			if s.find(r.Route, q)[r.field(c.Refunds.Status).Key] == c.Refunds.Refused {
				continue
			}
			same = false
			if _, e := c.keep(s, r, q, Row{c.Refunds.Status: c.Refunds.Refused, c.Refunds.Detail: "The money did not reach the customer."}); e != nil {
				return e
			}
		}
		if same {
			return errPaySame
		}
		return nil
	})
}

// payAgain is when to ask the next time, or zero for never. News about a
// payment that is done comes by itself.
func payAgain(status string, age time.Duration, waiting, unpriced bool) time.Duration {
	day := 24 * time.Hour
	switch {
	case status == payOpen && age < 15*time.Minute:
		return time.Minute
	case status == payOpen:
		return 5 * time.Minute
	case status == payWorking && age < day:
		return 15 * time.Minute
	case status == payWorking && age < 60*day:
		return 6 * time.Hour
	case unpriced && age < time.Hour:
		return 2 * time.Minute
	case waiting && age < 60*day:
		return time.Hour
	case unpriced && age < 30*day:
		return 3 * time.Hour
	}
	return 0
}

// payBook has the application book one movement. When it cannot, the movement
// waits with the reason, and somebody can look at it.
func (a *Engine) payBook(id int) error {
	done, e := a.beginDecision()
	if e != nil {
		return e
	}
	defer done()
	a.principal, a.origin = "worker", "payments"
	c := a.cashier()
	x := a.state.find(c.moves.Route, id)
	if x == nil || c.move(x, c.Moves.Status) != c.Moves.Waiting {
		return nil
	}
	who := a.actor
	a.actor = payActor
	defer func() { a.actor = who }()
	name, in := c.Moves.Book[argString(x, c.moves.field(c.Moves.Kind).Key)], Row{"id": x["id"], "version": x["version"]}
	d := a.config.Actions[name]
	for _, key := range d.Inputs {
		// What a person would find filled in, such as the day.
		if _, known := d.Suggest[key]; known {
			in[key] = a.suggest(d, key, x)
		}
	}
	_, wrong := a.act(name, in, true, nil)
	if wrong == nil {
		return nil
	}
	reason := clipped(wrong.Error(), 400)
	if argString(x, c.moves.field(c.Moves.Reason).Key) == reason {
		return nil
	}
	s := a.state.clone()
	if _, e = c.keep(&s, c.moves, id, Row{c.Moves.Reason: reason}); e != nil {
		return e
	}
	return a.commit(s)
}

// Refunds

// refundKey names a refund at the provider.
func (c *cashier) refundKey(payment Row, id int) string {
	return fmt.Sprintf("%s-back-%d", c.text(payment, c.Payments.Key), id)
}
func (c *cashier) refundOf(s *State, payment Row, asked string) int {
	if c.Refunds == nil || asked == "" {
		return 0
	}
	r := c.full.resource(c.Refunds.Resource)
	for _, x := range s.where(r.Route, r.field(c.Refunds.Payment).Key, payment["id"]) {
		if c.refundKey(payment, num(x["id"])) == asked {
			return num(x["id"])
		}
	}
	return 0
}
func (c *cashier) refundsToSend(s *State) []int {
	if c.Refunds == nil {
		return nil
	}
	r := c.full.resource(c.Refunds.Resource)
	var out []int
	for _, x := range s.where(r.Route, r.field(c.Refunds.Status).Key, c.Refunds.Waiting) {
		if at, e := time.Parse(time.RFC3339, argString(x, r.field(c.Refunds.At).Key)); e != nil || !c.full.now().Before(at) {
			out = append(out, num(x["id"]))
		}
	}
	return out
}

// sendRefund asks the provider to pay something back. The same refund twice is
// one refund there, because it has the same key.
func (a *Engine) sendRefund(ctx context.Context, provider payProvider, conn *payConnection, id int) error {
	release, e := a.acquire(!a.distant())
	if e != nil {
		return e
	}
	c := a.cashier()
	q, r := c.Refunds, c.full.resource(c.Refunds.Resource)
	x := a.state.find(r.Route, id)
	var y Row
	if x != nil {
		y = a.state.find(c.list.Route, num(x[r.field(q.Payment).Key]))
	}
	if x == nil || y == nil || x[r.field(q.Status).Key] != q.Waiting {
		release()
		return nil
	}
	amount, _ := x[r.field(q.Amount).Key].(float64)
	intent, code, key := c.text(y, c.Payments.Intent), c.text(y, c.Payments.Currency), c.refundKey(y, id)
	mine := c.belongs(y, conn)
	release()
	if !mine {
		e = &payTrouble{text: "This was paid with another account than the one that is used now. Look there whether the money went back, before you refund it in another way.", detail: "a refund for another key"}
	} else {
		e = provider.refund(ctx, intent, amount, code, key)
	}
	var t *payTrouble
	if errors.As(e, &t) && t.again && cutShort(ctx) {
		return e // It stays due. The same refund again is still one refund.
	}
	payment := num(y["id"])
	return errors.Join(a.payChange(func(c *cashier, s *State) error {
		x := s.find(r.Route, id)
		if x == nil || x[r.field(q.Status).Key] != q.Waiting {
			return errPaySame
		}
		in := Row{q.Status: q.Sent, q.At: stamp(a.now()), q.Detail: nil}
		switch {
		case t != nil && (t.again || t.key):
			in[q.Status], in[q.At], in[q.Detail] = q.Waiting, stamp(a.now().Add(10*time.Minute)), t.text
		case t != nil:
			in[q.Status], in[q.Detail] = q.Refused, t.text
		}
		if _, e := c.keep(s, r, id, in); e != nil || in[q.Status] != q.Sent {
			return e
		}
		// What it moved is asked for next, also by another server when this one
		// stops here.
		if y := s.find(c.list.Route, payment); y != nil && c.asksAgain(y, a.now()) {
			_, e := c.keep(s, c.list, payment, Row{c.Payments.Waits: true, c.Payments.Next: stamp(a.now())})
			return e
		}
		return nil
	}), func() error { a.wake(payment); return nil }())
}

// Starting

// payOffer is what a customer can do about a document.
type payOffer struct {
	Amount, Most float64
	Test         bool
	Provider     string
}

// offers tells whether a customer can pay a document online, and how much.
func (g *patron) offers(route string, x Row) *payOffer {
	root := g.a.main()
	c := root.cashier()
	if c == nil || !g.pays(route) {
		return nil
	}
	conn, e := root.payConnection()
	if e != nil || conn == nil {
		return nil
	}
	d := c.Documents[route]
	most := c.due(&root.state, route, x)
	if most <= 0 {
		return nil
	}
	amount, ok := root.suggest(root.config.Actions[d.Action], d.Amount, x).(float64)
	if !ok || amount <= 0 || amount > most {
		amount = most
	}
	return &payOffer{Amount: amount, Most: most, Test: !conn.Live, Provider: payNames[conn.Provider]}
}

// pays tells whether this customer can pay such documents online at all. In a
// test only one customer can, so that nobody settles a real invoice with a card
// that does not exist.
func (g *patron) pays(route string) bool {
	root := g.a.main()
	if root.config.Paying == nil || root.opt.ReadAPI {
		return false
	}
	if _, ok := root.config.Paying.Documents[route]; !ok {
		return false
	}
	conn, e := root.payConnection()
	return e == nil && conn != nil && conn.Into > 0 && (conn.Live || conn.Party == g.party)
}

// payStart makes a page at the provider for a document, and returns the key of
// the payment. It holds nothing while the provider answers.
func (a *Engine) payStart(ctx context.Context, who *account, accept, route string, id int, amount float64, save bool, base string) (string, error) {
	provider, conn, e := a.payProvider()
	if e != nil || provider == nil {
		return "", cmp.Or(e, error(&payTrouble{text: "Paying online is not possible now.", detail: "no provider"}))
	}
	ctx, cancel := context.WithTimeout(ctx, 2*payWait)
	defer cancel()
	until := a.now().Add(payPageFor)
	key, payment := payKey(), 0
	var order payOrder
	for range 40 {
		var again string
		var others []int
		wait := false
		e = a.payChange(func(c *cashier, s *State) error {
			g := a.patron(who, accept)
			if g == nil || !g.pays(route) {
				return missing
			}
			x := g.sees(route, id)
			if x == nil {
				return missing
			}
			p, r := c.Payments, c.full.resource(route)
			most := c.due(s, route, x)
			code := argString(x, r.field(r.field(c.Documents[route].Open).CurrencyField).Key)
			if most <= 0 {
				return refuse("Nothing is left to pay here.")
			}
			if _, ok := minorUnits(amount, code); !ok || amount <= 0 || amount > most+tiny {
				return refuse("Choose an amount up to what is still to pay.")
			}
			saves := false
			if agreements, y := c.agreement(s, route, x); save && y != nil {
				_, spoiled := c.voided(s, route, y)
				saves = !spoiled && g.sees(agreements.Route, num(y["id"])) != nil
			}
			for _, y := range c.ofDocument(s, route, id) {
				old, _ := c.of(y, p.Amount).(float64)
				if c.elsewhere(y) {
					continue
				}
				switch c.of(y, p.Status) {
				case payStarting:
					if a.now().Sub(c.time(y, p.At)) < time.Minute {
						wait = true
					}
				case payOpen:
					if !c.belongs(y, conn) {
						return refuse("We are still checking an earlier payment of this. Ask us before you pay again.")
					}
					if same := num(c.of(y, p.Person)) == g.contact && old == amount && c.time(y, p.Until).After(a.now().Add(10*time.Minute)) && c.belongs(y, conn) && (c.Saved == nil || c.of(y, c.Saved.Save) == saves); same {
						again = c.text(y, p.Key)
					} else {
						others = append(others, num(y["id"]))
					}
				}
			}
			if again != "" || wait || len(others) > 0 {
				return errPaySame
			}
			title := numberOf(r, id)
			if t := g.title(g.c.record(route), x); t != "" {
				title += " " + t
			}
			order = payOrder{Key: key, Title: clipped(title, 200), Currency: code, Email: g.address, Language: g.a.execution().Language, Amount: amount, Until: until, Save: saves,
				Back: fmt.Sprintf("%s/%s/%d?paid=%s", base, route, id, key), Left: fmt.Sprintf("%s/%s/%d?left=%s", base, route, id, key)}
			row := Row{p.Key: key, p.Provider: conn.Provider, p.Account: conn.Account, p.Status: payStarting, p.Test: !conn.Live, p.Disputed: false, p.Amount: amount, p.Currency: code, p.Party: float64(g.party), p.Person: float64(g.contact), p.Into: float64(conn.Into),
				p.At: stamp(a.now()), p.Until: stamp(until), p.Waits: true, p.Next: stamp(a.now().Add(2 * time.Minute)), c.Documents[route].Link: float64(id)}
			if c.Saved != nil {
				row[c.Saved.Auto], row[c.Saved.Save], row[c.Saved.Stopped] = false, saves, false
				if saves && c.Saved.Said != "" {
					row[c.Saved.Said] = g.a.say(payWords)
				}
			}
			made, e := c.keep(s, c.list, 0, row)
			payment = num(made["id"])
			return e
		})
		if e != nil {
			return "", e
		}
		if again != "" {
			return again, nil
		}
		if payment > 0 {
			break
		}
		for _, other := range others {
			// Only one page for a document stays open, so that nobody pays twice.
			if e := a.payStop(ctx, provider, other); e != nil {
				return "", e
			}
		}
		if wait {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(300 * time.Millisecond):
			}
		}
	}
	if payment == 0 {
		return "", &payTrouble{text: "Somebody else is paying this right now. Try again in a moment.", detail: "another page stays open"}
	}
	made, wrong := provider.start(ctx, order)
	if wrong == nil && !payPlace(made.Address, a.payAddress(conn.Provider)) {
		wrong = &payTrouble{text: "Paying online is not possible now.", detail: "the page of the provider has a strange address"}
	}
	e = a.payChange(func(c *cashier, s *State) error {
		p := c.Payments
		in := Row{p.Status: payOpen, p.Reference: made.Ref, p.Address: made.Address, p.Waits: true, p.Next: stamp(a.now().Add(time.Minute))}
		if wrong != nil {
			in = Row{p.Status: payEnded, p.Waits: false, p.Next: nil, p.Detail: clipped(cmp.Or(payDetail(wrong), "The page did not open."), 400)}
		}
		_, e := c.keep(s, c.list, payment, in)
		return e
	})
	if wrong != nil {
		log.Print("online payments: ", payDetail(wrong))
		return "", wrong
	}
	if now, x := a.payConnection(); e == nil && x == nil && (now == nil || now.Account != conn.Account || now.Live != conn.Live) {
		// Another account took over while the page was made.
		if e := provider.stop(ctx, made.Ref); e != nil {
			log.Print("online payments: ", payDetail(e))
		}
		seen, e := provider.look(ctx, made.Ref)
		if e == nil {
			e = a.paySettle(payment, seen, a.now())
		}
		return "", errors.Join(&payTrouble{text: "Somebody else is paying this right now. Try again in a moment.", detail: "the account changed"}, e)
	}
	return key, e
}

// payPlace tells whether a page of a provider is one that people can be sent to.
func payPlace(address, home string) bool {
	u, e := url.Parse(address)
	if e != nil || u.Hostname() == "" || u.User != nil || len(address) > 4000 {
		return false
	}
	return u.Scheme == "https" || home != "" && strings.HasPrefix(address, home+"/")
}

// payStop closes the page of a payment, and finds out how it ended.
func (a *Engine) payStop(ctx context.Context, provider payProvider, id int) error {
	release, e := a.acquire(!a.distant())
	if e != nil {
		return e
	}
	c := a.cashier()
	y := a.state.find(c.list.Route, id)
	ref := ""
	if y != nil {
		ref = c.text(y, c.Payments.Reference)
	}
	release()
	if ref != "" {
		// A page where somebody just paid cannot be closed. Looking says so.
		if e := provider.stop(ctx, ref); e != nil {
			log.Print("online payments: ", payDetail(e))
		}
	}
	if e := a.payLook(ctx, id); e != nil {
		return e
	}
	release, e = a.acquire(!a.distant())
	if e != nil {
		return e
	}
	defer release()
	c = a.cashier()
	if y = a.state.find(c.list.Route, id); y != nil && c.of(y, c.Payments.Status) == payOpen {
		return &payTrouble{text: "Somebody else is paying this right now. Try again in a moment.", detail: "a page could not be closed"}
	}
	return nil
}
