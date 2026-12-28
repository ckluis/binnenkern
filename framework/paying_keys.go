package binnenkern

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// payConnection is the account of one company at a payment provider. It is not
// a record: no list, export, history or answer of the interface has it.
type payConnection struct {
	Provider string `json:"provider"`
	// Live says that real money moves. Without it only keys for tests count.
	Live bool `json:"live,omitempty"`
	// Key and Secret are encrypted. Secret signs the messages of the provider.
	// Local says that the key for them is a file of this server.
	Key    string `json:"key"`
	Secret string `json:"secret,omitempty"`
	Local  bool   `json:"local,omitempty"`
	// Unsigned says that there was a secret, and that it may be of another account.
	Unsigned bool `json:"unsigned,omitempty"`
	// End are the last letters of the key, to tell keys apart.
	End     string `json:"end,omitempty"`
	Account string `json:"account,omitempty"`
	Name    string `json:"name,omitempty"`
	// Into is the account where the money is booked. Party is the customer who
	// can try it out during a test.
	Into  int `json:"into,omitempty"`
	Party int `json:"party,omitempty"`
	// Tries is how often a saved card is tried, and Days how many days are in
	// between. Zero is what is usual.
	Tries int       `json:"tries,omitempty"`
	Days  int       `json:"days,omitempty"`
	At    time.Time `json:"at"`
	By    string    `json:"by,omitempty"`
}

// payKept keeps the connection at hand, and when its news was read.
type payKept struct {
	mu    sync.Mutex
	value *payConnection
	heard time.Time
	read  time.Time
	ready bool
}
type payFile struct {
	Connection *payConnection `json:"connection,omitempty"`
	Heard      time.Time      `json:"heard,omitzero"`
}

const (
	payTable = "payment_connection"
	payPath  = "/api/payments/connection"
	payHook  = "/api/payments/"
	paysFile = "payments.json"
	// payOwn begins the name of an account that the provider did not name.
	payOwn = "own-"
)

var payNames = map[string]string{"stripe": "Stripe"}

func (a *Engine) payAddress(provider string) string {
	return strings.TrimSuffix(a.main().opt.PaymentAddresses[provider], "/")
}

func (a *Engine) payConnection() (*payConnection, error) {
	a = a.main()
	k := &a.payKept
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.read.IsZero() && time.Since(k.read) < connectionFor {
		return k.value, nil
	}
	x, e := a.readPayFile()
	if e != nil {
		return nil, e
	}
	if x.Connection != nil && payNames[x.Connection.Provider] == "" {
		x.Connection = nil
	}
	k.value, k.heard, k.read = x.Connection, x.Heard, time.Now()
	return k.value, nil
}

func (a *Engine) readPayFile() (payFile, error) {
	var x payFile
	k := &a.payKept
	if a.db == nil {
		path := a.besideFile(paysFile)
		if path == "" {
			return payFile{k.value, k.heard}, nil
		}
		raw, e := os.ReadFile(path)
		if os.IsNotExist(e) {
			return x, nil
		}
		if e == nil {
			e = json.Unmarshal(raw, &x)
		}
		return x, e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if !k.ready {
		if e := a.db.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", a.db.schema+payTable).Scan(&k.ready); e != nil || !k.ready {
			return x, e
		}
	}
	var raw []byte
	e := a.db.QueryRowContext(ctx, "SELECT body FROM "+a.db.schema+payTable).Scan(&raw)
	if e == sql.ErrNoRows {
		return x, nil
	}
	if e == nil {
		e = json.Unmarshal(raw, &x)
	}
	return x, e
}

// changePay saves another connection or the moment of the last news. The work
// gets what is there now, so two servers do not undo each other.
func (a *Engine) changePay(work func(x *payFile) error) error {
	a = a.main()
	k := &a.payKept
	k.mu.Lock()
	defer k.mu.Unlock()
	if a.db == nil {
		x, e := a.readPayFile()
		if e == nil {
			e = work(&x)
		}
		if e != nil {
			return e
		}
		if path := a.besideFile(paysFile); path != "" {
			if e = ownFile(path, encode(x)); e != nil {
				return e
			}
		}
		k.value, k.heard, k.read = x.Connection, x.Heard, time.Now()
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	table := a.db.schema + payTable
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", table); e != nil {
		return e
	}
	if !k.ready {
		if _, e = tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS "+table+"(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),body jsonb NOT NULL)"); e != nil {
			return e
		}
	}
	var x payFile
	var raw []byte
	if e = tx.QueryRowContext(ctx, "SELECT body FROM "+table).Scan(&raw); e == nil {
		e = json.Unmarshal(raw, &x)
	} else if e == sql.ErrNoRows {
		e = nil
	}
	if e == nil {
		e = work(&x)
	}
	if e == nil {
		_, e = tx.ExecContext(ctx, "INSERT INTO "+table+"(body) VALUES($1) ON CONFLICT(singleton) DO UPDATE SET body=excluded.body", string(encode(x)))
	}
	if e == nil {
		e = tx.Commit()
	}
	if e != nil {
		return e
	}
	k.ready, k.value, k.heard, k.read = true, x.Connection, x.Heard, time.Now()
	return nil
}

// payHeard is until when the news of a connection was read.
func (a *Engine) payHeard(x *payConnection) time.Time {
	k := &a.main().payKept
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.heard
}
func (a *Engine) keepHeard(x *payConnection, at time.Time) error {
	return a.changePay(func(now *payFile) error {
		if now.Connection == nil || !now.Connection.At.Equal(x.At) {
			return nil
		}
		now.Heard = at.UTC().Truncate(time.Second)
		return nil
	})
}

// payCrypt encrypts a key or reads it. It belongs to its provider and to a test
// or real money, so changing a word in the database cannot turn one into the
// other.
func (a *Engine) payCrypt(x *payConnection, what, value string, seal bool) (string, error) {
	a = a.main()
	about := fmt.Sprintf("payments/%s/%s/%t", what, x.Provider, x.Live)
	if !x.Local {
		return a.crypt(value, about, seal)
	}
	a.connected.mu.Lock()
	secret, e := a.localSecret(seal)
	a.connected.mu.Unlock()
	if e != nil {
		return "", e
	}
	box, e := sealer(secret)
	if e != nil {
		return "", e
	}
	context := encode([]string{a.config.Name, a.opt.Tenant, a.opt.Company, about})
	if seal {
		return base64.StdEncoding.EncodeToString(box.Seal(nil, nil, []byte(value), context)), nil
	}
	raw, e := base64.StdEncoding.DecodeString(value)
	if e != nil {
		return "", e
	}
	plain, e := box.Open(nil, nil, raw, context)
	return string(plain), e
}

// rotatePaying encrypts the keys again when the privacy key changes.
func (a *Engine) rotatePaying(ctx context.Context, tx *sql.Tx, next *Engine) error {
	table, ready := a.db.schema+payTable, false
	if e := tx.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&ready); e != nil || !ready {
		return e
	}
	var raw []byte
	if e := tx.QueryRowContext(ctx, "SELECT body FROM "+table+" FOR UPDATE").Scan(&raw); e != nil {
		if e == sql.ErrNoRows {
			return nil
		}
		return e
	}
	var file payFile
	if e := json.Unmarshal(raw, &file); e != nil || file.Connection == nil || file.Connection.Local {
		return e
	}
	x := file.Connection
	for what, to := range map[string]*string{"key": &x.Key, "secret": &x.Secret} {
		if *to == "" {
			continue
		}
		plain, e := a.payCrypt(x, what, *to, false)
		if e != nil {
			continue // It could not be read before either, and the page says so.
		}
		if *to, e = next.payCrypt(x, what, plain, true); e != nil {
			return e
		}
	}
	_, e := tx.ExecContext(ctx, "UPDATE "+table+" SET body=$1", string(encode(file)))
	return e
}

// payProvider is what takes payments in this company, or nothing.
func (a *Engine) payProvider() (payProvider, *payConnection, error) {
	x, e := a.payConnection()
	if e != nil || x == nil {
		return nil, nil, e
	}
	key, e := a.payCrypt(x, "key", x.Key, false)
	if e != nil {
		return nil, nil, &payTrouble{text: "Paying online is not possible now.", detail: "the key of the payment provider cannot be decrypted"}
	}
	return a.payWith(x, key), x, nil
}
func (a *Engine) payWith(x *payConnection, key string) payProvider {
	return &stripeMoney{key: key, at: cmp.Or(a.payAddress(x.Provider), stripeHome), live: x.Live}
}

// collects tells whether somebody may choose the provider and give the keys.
func (a *Engine) collects() bool {
	return a.config.Paying != nil && a.policy == nil && a.actor.Role == "admin" && a.actor.User > 0 && a.actor.Automation == nil
}

// paying is what the page for it shows. It never has a key.
func (v *view) paying() Row {
	a := v.a
	if !a.collects() {
		return nil
	}
	root := a.main()
	out := Row{"connected": false, "live": false, "unreadable": false, "heard": "", "hook": root.payHookHere(), "tries": payTries, "days": payDays, "saves": a.config.Paying.Saved != nil, "page": a.config.Paying.Page}
	x, e := root.payConnection()
	if e != nil {
		log.Printf("The connection for payments could not be read: %v", e)
	}
	if x == nil {
		return out
	}
	into := root.resource(a.config.Paying.Into)
	out["connected"], out["provider"], out["live"], out["end"], out["account"], out["name"], out["by"], out["at"] = true, payNames[x.Provider], x.Live, x.End, x.Account, x.Name, x.By, x.At.Format(time.RFC3339)
	out["tries"], out["days"] = x.tries(), x.days()
	out["unsigned"], out["signed"], out["into"], out["party"] = x.Unsigned, x.Secret != "", x.Into, x.Party
	if y := root.state.find(into.Route, x.Into); y == nil {
		out["into"] = 0
	}
	if t := root.payHeard(x); !t.IsZero() {
		out["heard"] = t.Format(time.RFC3339)
	}
	if _, e := root.payCrypt(x, "key", x.Key, false); e != nil {
		out["unreadable"] = true
	}
	out["ready"] = out["into"] != 0 && (x.Live || x.Party > 0) && out["unreadable"] == false
	return out
}

func (a *Engine) payHookHere() string {
	path := payHook + "stripe"
	if a.opt.Company != "" {
		path = "/" + a.opt.Company + path
	}
	return strings.TrimSuffix(a.opt.Address, "/") + path
}

// payingHTTP connects a provider. It runs before the engine is held, because it
// asks the provider, and nobody else should wait for that.
func (root *Engine) payingHTTP(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != payPath || root.announced.Load().Paying == nil {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return true
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	raw, e := io.ReadAll(r.Body)
	if e == nil {
		r.Body = io.NopCloser(strings.NewReader(string(raw)))
		e = r.ParseForm()
	}
	if e != nil {
		http.Error(w, "Invalid form", 400)
		return true
	}
	release, e := root.acquire(!root.distant())
	if e != nil {
		http.Error(w, "Model refresh failed", 503)
		return true
	}
	id, _, ok := root.authenticate(r)
	may, page, by := false, "", ""
	var found func(route, text string) int
	if ok && root.access(r, id) == nil {
		a := root
		if id.Role != "" {
			a = root.as(id)
		}
		// Programs have keys of their own, and none of them touches the money.
		v := visitOf(r)
		if may = a.collects() && (v == nil || v.person == nil || !v.person.Program); may {
			// A form that chooses a record names the field.
			for name, field := range map[string]string{"into": a.config.Paying.Payments.Into, "party": a.config.Paying.Payments.Party} {
				if r.PostForm.Get(name) == "" {
					r.PostForm.Set(name, r.PostForm.Get(field))
				}
			}
			page, by = a.config.Paying.Page, cmp.Or(a.named(id.User), id.Login)
			known := map[string]bool{}
			for _, route := range []string{a.config.Paying.Into, a.resource(a.config.Portal.People).field(a.config.Portal.Party).Ref} {
				if n := parseID(r.PostForm.Get(map[bool]string{true: "into", false: "party"}[route == a.config.Paying.Into])); n > 0 && root.state.find(route, n) != nil {
					known[joinRecord(route, n)] = true
				}
			}
			into, party := a.config.Paying.Into, a.resource(a.config.Portal.People).field(a.config.Portal.Party).Ref
			found = func(what, text string) int {
				n := parseID(text)
				if known[joinRecord(map[string]string{"into": into, "party": party}[what], n)] {
					return n
				}
				return 0
			}
		}
	}
	release()
	if !may {
		result(w, nil, forbidden)
		return true
	}
	if e = root.payingWith(r, by, found); e == nil && r.Header.Get("Accept") != "application/json" {
		http.Redirect(w, r, page, 303)
		return true
	}
	result(w, Row{"saved": e == nil, "href": page}, e)
	return true
}

func (root *Engine) payingWith(r *http.Request, by string, found func(what, text string) int) error {
	form := r.PostForm
	now := time.Now().UTC().Truncate(time.Microsecond)
	old, e := root.payConnection()
	if e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*payWait)
	defer cancel()
	switch form.Get("do") {
	case "key":
		key, live := strings.TrimSpace(form.Get("key")), form.Get("mode") == "live"
		if form.Get("mode") != "live" && form.Get("mode") != "test" {
			return fmt.Errorf("choose a test or real money")
		}
		if live && form.Get("sure") != "yes" {
			return fmt.Errorf("say that real money may move")
		}
		m := stripeKey.FindStringSubmatch(key)
		switch {
		case strings.HasPrefix(key, "pk_"):
			return fmt.Errorf("this is the publishable key. Copy the secret key, which starts with sk_, or a restricted one, which starts with rk_")
		case strings.HasPrefix(key, "whsec_"):
			return fmt.Errorf("this is the secret for messages. Copy the secret key, which starts with sk_, or a restricted one, which starts with rk_")
		case m == nil:
			return fmt.Errorf("this does not look like a secret key of Stripe")
		case m[2] == "live" && !live:
			return fmt.Errorf("this key moves real money. Use a key for tests, which has _test_ in it, or choose real money")
		case m[2] == "test" && live:
			return fmt.Errorf("this is a key for tests. Real money needs a key with _live_ in it")
		}
		x := &payConnection{Provider: "stripe", Live: live, Local: len(root.opt.PrivacyKey) == 0, End: key[len(key)-4:], At: now, By: by}
		account, e := root.payWith(x, key).accept(ctx)
		if e != nil {
			var t *payTrouble
			if errors.As(e, &t) {
				log.Print("The payment provider was not connected: ", t.detail)
				if t.key && strings.Contains(t.detail, "401") {
					return errors.New("Stripe does not accept this key. Copy it again.")
				}
			}
			return e
		}
		x.Name = clipped(account.Name, 120)
		if x.Account, e = root.payAccountOf(ctx, x, key, clipped(account.ID, 80)); e != nil {
			return e
		}
		if old != nil && (old.Account != x.Account || old.Live != x.Live) {
			root.payClose(ctx)
		}
		if x.Key, e = root.payCrypt(x, "key", key, true); e != nil {
			log.Printf("The key for payments could not be encrypted: %v", e)
			return fmt.Errorf("the key cannot be kept safely on this server")
		}
		if e = root.changePay(func(f *payFile) error {
			if (f.Connection == nil) != (old == nil) || old != nil && !f.Connection.At.Equal(old.At) {
				return conflict
			}
			if old != nil {
				if x.Tries, x.Days = old.Tries, old.Days; old.Live == x.Live {
					// Real money does not arrive on an account that was for a test.
					x.Into, x.Party = old.Into, old.Party
				}
				if old.Live == x.Live && old.Account == x.Account && old.Secret != "" {
					// Another key of the same account hears the same messages.
					plain, e := root.payCrypt(old, "secret", old.Secret, false)
					if e == nil {
						x.Secret, e = root.payCrypt(x, "secret", plain, true)
					}
					if e != nil {
						x.Secret = ""
					}
				}
			}
			x.Unsigned = old != nil && x.Secret == "" && (old.Secret != "" || old.Unsigned)
			f.Connection, f.Heard = x, time.Time{}
			return nil
		}); e != nil {
			return e
		}
		return root.payRewake()
	case "secret":
		secret := strings.TrimSpace(form.Get("secret"))
		if old == nil {
			return missing
		}
		if secret != "" && !stripeSecret.MatchString(secret) {
			return fmt.Errorf("the secret for messages starts with whsec_")
		}
		return root.changeConnection(old, now, by, func(x *payConnection) (e error) {
			x.Unsigned = false
			if x.Secret = ""; secret != "" {
				if x.Secret, e = root.payCrypt(x, "secret", secret, true); e != nil {
					return fmt.Errorf("the secret cannot be kept safely on this server")
				}
			}
			return nil
		})
	case "settings":
		if old == nil {
			return missing
		}
		into, party := found("into", form.Get("into")), 0
		if into == 0 {
			return fmt.Errorf("choose the bank account where the money is booked")
		}
		if !old.Live {
			if party = found("party", form.Get("party")); party == 0 {
				return fmt.Errorf("choose the customer who tries it out")
			}
		}
		tries, days := old.Tries, old.Days
		for _, x := range []struct {
			name, wrong string
			most        int
			to          *int
		}{{"tries", "a saved card is tried one to ten times", 10, &tries}, {"days", "between two tries are one to thirty days", 30, &days}} {
			if text := strings.TrimSpace(form.Get(x.name)); text != "" {
				if *x.to = parseID(text); *x.to < 1 || *x.to > x.most {
					return errors.New(x.wrong)
				}
			}
		}
		return root.changeConnection(old, now, by, func(x *payConnection) error {
			x.Into, x.Party, x.Tries, x.Days = into, cmp.Or(party, x.Party), tries, days
			return nil
		})
	case "ask":
		// Nobody has to wait for the next round.
		if old == nil {
			return missing
		}
		root.paysOnline.mu.Lock()
		root.paysOnline.asked, root.paysOnline.collected = time.Time{}, time.Time{}
		root.paysOnline.mu.Unlock()
		if e := root.payRewake(); e != nil {
			return e
		}
		return root.payRound(ctx)
	case "disconnect":
		root.payClose(ctx)
		return root.changePay(func(f *payFile) error { *f = payFile{}; return nil })
	}
	return fmt.Errorf("choose key, secret, settings, ask or disconnect")
}

// payAccountOf names the account that a key is for. A key with few permissions
// does not say so. Then a payment that was made before tells: only the account that
// has it knows it. Payments, cards and refunds of another account are never asked
// for with this key, because its answer that they do not exist would mean nothing.
func (root *Engine) payAccountOf(ctx context.Context, x *payConnection, key, id string) (string, error) {
	release, e := root.acquire(!root.distant())
	if e != nil {
		return "", e
	}
	c := root.cashier()
	refs := map[string][]string{}
	paid := map[string]int{}
	var names []string
	rows := root.state.where(c.list.Route, c.list.field(c.Payments.Test).Key, !x.Live)
	for _, y := range slices.Backward(rows) {
		name := c.text(y, c.Payments.Account)
		ref, intent := c.text(y, c.Payments.Reference), c.text(y, c.Payments.Intent)
		if c.of(y, c.Payments.Provider) != x.Provider || ref == "" {
			continue
		}
		if refs[name] == nil {
			names = append(names, name)
		}
		// One can be gone, and what was paid stays the longest.
		if intent != "" && paid[name] < 3 {
			paid[name]++
			refs[name] = append([]string{intent}, refs[name]...)
		} else if len(refs[name]) < 2 {
			refs[name] = append(refs[name], ref)
		}
	}
	release()
	if id != "" && refs[id] != nil {
		return id, nil
	}
	provider := root.payWith(x, key)
	for _, name := range names {
		if id != "" && !strings.HasPrefix(name, payOwn) {
			continue
		}
		for _, ref := range refs[name] {
			_, e := provider.look(ctx, ref)
			if e == nil {
				return name, nil
			}
			if t := (*payTrouble)(nil); !errors.As(e, &t) || !t.gone {
				log.Print("The payment provider was not connected: ", payDetail(e))
				return "", errors.New("Stripe did not say whether earlier payments are of this account. Try it again.")
			}
		}
	}
	return cmp.Or(id, payOwn+strings.TrimPrefix(payKey(), "pay-")[:16]), nil
}
func (root *Engine) changeConnection(old *payConnection, now time.Time, by string, work func(*payConnection) error) error {
	return root.changePay(func(f *payFile) error {
		if f.Connection == nil || !f.Connection.At.Equal(old.At) {
			return conflict
		}
		x := *f.Connection
		if e := work(&x); e != nil {
			return e
		}
		x.At, x.By = now, by
		f.Connection = &x
		return nil
	})
}

// payRewake asks again about payments whose end is not known, after another key
// was given.
func (root *Engine) payRewake() error {
	release, e := root.acquire(!root.distant())
	if e != nil {
		return e
	}
	defer release()
	c := root.cashier()
	if c == nil {
		return nil
	}
	for _, status := range []string{payStarting, payOpen, payWorking} {
		for _, y := range root.state.where(c.list.Route, c.list.field(c.Payments.Status).Key, status) {
			root.wake(num(y["id"]))
		}
	}
	// Of what was paid, the fee may still be missing.
	for _, y := range root.state.where(c.list.Route, c.list.field(c.Payments.Waits).Key, true) {
		root.wake(num(y["id"]))
	}
	return nil
}

// payHeardHTTP takes the messages of a provider. They only say where to look.
func (root *Engine) payHeardHTTP(w http.ResponseWriter, r *http.Request) bool {
	name, ok := strings.CutPrefix(r.URL.Path, payHook)
	if !ok || payNames[name] == "" || root.announced.Load().Paying == nil {
		return false
	}
	provider, x, e := root.payProvider()
	if e != nil {
		http.Error(w, "Try again later.", 503)
		return true
	}
	if x == nil || x.Provider != name || x.Secret == "" || root.opt.ReadAPI {
		http.NotFound(w, r)
		return true
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return true
	}
	raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if e != nil {
		http.Error(w, "The message is too large.", 413)
		return true
	}
	secret, e := root.payCrypt(x, "secret", x.Secret, false)
	if e != nil {
		http.Error(w, "Try again later.", 503)
		return true
	}
	n, e := provider.heard(r.Header, raw, secret, root.now())
	if e != nil {
		http.Error(w, "The message was not accepted: "+e.Error()+".", 400)
		return true
	}
	release, e := root.acquire(!root.distant())
	if e != nil {
		http.Error(w, "Try again later.", 503)
		return true
	}
	if c := root.cashier(); c != nil && n != (payNews{}) {
		if y := c.find(&root.state, n); y != nil {
			root.wake(num(y["id"]))
		}
	}
	release()
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{"received":true}`))
	return true
}

// byKey finds a payment by the name that an address of the portal has.
func (c *cashier) byKey(s *State, key string) Row {
	if len(key) != 36 || !strings.HasPrefix(key, "pay-") {
		return nil
	}
	list := s.where(c.list.Route, c.list.field(c.Payments.Key).Key, key)
	if len(list) == 0 {
		return nil
	}
	return list[0]
}
