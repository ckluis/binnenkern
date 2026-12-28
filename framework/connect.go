package binnenkern

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// connection is the language model that one company uses, with its own key. It
// is not a record: no list, export, history or answer of the interface has it.
type connection struct {
	Provider string `json:"provider"`
	Model    string `json:"model,omitempty"`
	Title    string `json:"title,omitempty"`
	// In and Out are the price of a million tokens when an administrator said
	// it, because the provider does not.
	In  float64 `json:"in,omitempty"`
	Out float64 `json:"out,omitempty"`
	// Key is encrypted. Local says that the key for it is a file of this server
	// and not the privacy key of the installation.
	Key   string `json:"key"`
	Local bool   `json:"local,omitempty"`
	// End are the last letters, to tell keys apart.
	End    string    `json:"end,omitempty"`
	Offers []offered `json:"offers,omitempty"`
	At     time.Time `json:"at"`
	By     string    `json:"by,omitempty"`
}

// connected keeps the connection of a company at hand.
type connected struct {
	mu     sync.Mutex
	value  *connection
	read   time.Time
	ready  bool   // the table is there
	secret []byte // when there is no place for files
}

// connectionFor is how long another server may go on with the old connection.
const connectionFor = 3 * time.Second

func (a *Engine) connection() (*connection, error) {
	a = a.main()
	c := &a.connected
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.read.IsZero() && time.Since(c.read) < connectionFor {
		return c.value, nil
	}
	raw, e := a.readConnection()
	if e != nil {
		return c.value, e
	}
	var x *connection
	if len(raw) > 0 {
		x = &connection{}
		if e = json.Unmarshal(raw, x); e != nil {
			return c.value, e
		}
		if providerOf(x.Provider) == nil {
			x = nil
		}
	}
	c.value, c.read = x, time.Now()
	return x, nil
}

const connectionTable = "assistant_connection"

func (a *Engine) readConnection() ([]byte, error) {
	if a.db == nil {
		path := a.besideFile("assistant.json")
		if path == "" {
			if a.connected.value == nil {
				return nil, nil
			}
			return encode(a.connected.value), nil
		}
		raw, e := os.ReadFile(path)
		if os.IsNotExist(e) {
			e = nil
		}
		return raw, e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if !a.connected.ready {
		if e := a.db.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", a.db.schema+connectionTable).Scan(&a.connected.ready); e != nil || !a.connected.ready {
			return nil, e
		}
	}
	var raw []byte
	e := a.db.QueryRowContext(ctx, "SELECT body FROM "+a.db.schema+connectionTable).Scan(&raw)
	if e == sql.ErrNoRows {
		e = nil
	}
	return raw, e
}

// keepConnection saves another connection, or none. It fails when somebody else
// changed it since old was read.
func (a *Engine) keepConnection(old, x *connection) error {
	a = a.main()
	c := &a.connected
	c.mu.Lock()
	defer c.mu.Unlock()
	raw, e := a.readConnection()
	if e != nil {
		return e
	}
	var now *connection
	if len(raw) > 0 {
		now = &connection{}
		if e := json.Unmarshal(raw, now); e != nil {
			return e
		}
	}
	if old != nil && (now == nil || !now.At.Equal(old.At)) {
		return conflict
	}
	switch path := a.besideFile("assistant.json"); {
	case a.db != nil:
		e = a.storeConnection(x)
	case path == "":
	case x == nil:
		if e = os.Remove(path); os.IsNotExist(e) {
			e = nil
		}
	default:
		e = ownFile(path, encode(x))
	}
	if e != nil {
		return e
	}
	c.value, c.read = x, time.Now()
	return nil
}

func (a *Engine) storeConnection(x *connection) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	table := a.db.schema + connectionTable
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if !a.connected.ready {
		if _, e = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", table); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS "+table+"(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),body jsonb NOT NULL)"); e != nil {
			return e
		}
	}
	if x == nil {
		_, e = tx.ExecContext(ctx, "DELETE FROM "+table)
	} else {
		_, e = tx.ExecContext(ctx, "INSERT INTO "+table+"(body) VALUES($1) ON CONFLICT(singleton) DO UPDATE SET body=excluded.body", string(encode(x)))
	}
	if e == nil {
		e = tx.Commit()
	}
	if e == nil {
		a.connected.ready = true
	}
	return e
}

// ownFile replaces a file that only this user of the computer reads.
func ownFile(path string, raw []byte) error {
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	out, e := os.CreateTemp(filepath.Dir(path), ".save-*") // with mode 0600
	if e != nil {
		return e
	}
	defer os.Remove(out.Name())
	if _, e = out.Write(raw); e == nil {
		e = out.Sync()
	}
	if ce := out.Close(); e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	return os.Rename(out.Name(), path)
}

// localSecret encrypts the key when the installation has no privacy key. It is
// a file next to the data and never in the database, so a copy of the database
// alone does not give the key away.
func (a *Engine) localSecret(create bool) (string, error) {
	path := a.besideFile("assistant.key")
	if path == "" && a.db == nil {
		if a.connected.secret == nil {
			a.connected.secret = make([]byte, 32)
			rand.Read(a.connected.secret)
		}
		return base64.StdEncoding.EncodeToString(a.connected.secret), nil
	}
	if path == "" {
		path = filepath.Join(ownDir(filepath.Join(a.opt.Dir, ".data"), a.opt.Company), "assistant.key")
		// Tenants can share the folder of the application, so a new key goes
		// to the files of the tenant. One that is there already stays in use.
		if a.opt.FileDirectory != "" {
			if _, e := os.Stat(path); os.IsNotExist(e) {
				path = filepath.Join(a.opt.FileDirectory, "assistant.key")
			}
		}
	}
	raw, e := os.ReadFile(path)
	if os.IsNotExist(e) && create {
		secret := make([]byte, 32)
		rand.Read(secret)
		raw = []byte(base64.StdEncoding.EncodeToString(secret))
		e = ownFile(path, raw)
	}
	return string(raw), e
}

// connectionKey encrypts the key or reads it. It belongs to its provider, so
// nobody can send it to another one by changing a word in the database.
func (a *Engine) connectionKey(x *connection, value string, seal bool) (string, error) {
	return a.sealed("assistant/key/"+x.Provider, x.Local, value, seal)
}

// sealed encrypts something or reads it, with the privacy key or with the file
// of this server.
func (a *Engine) sealed(about string, local bool, value string, seal bool) (string, error) {
	if !local {
		return a.crypt(value, about, seal)
	}
	secret, e := a.localSecret(seal)
	if e != nil {
		return "", e
	}
	box, e := sealer(secret)
	if e != nil {
		return "", e
	}
	context := encode([]string{a.config.Name, a.opt.Tenant, about})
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

// rotateConnection encrypts the key again when the privacy key changes.
func (a *Engine) rotateConnection(ctx context.Context, tx *sql.Tx, next *Engine) error {
	table, ready := a.db.schema+connectionTable, false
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
	x := connection{}
	if e := json.Unmarshal(raw, &x); e != nil || x.Local {
		return e
	}
	key, e := a.connectionKey(&x, x.Key, false)
	if e != nil {
		return nil // It could not be read before either, and the page says so.
	}
	if x.Key, e = next.connectionKey(&x, key, true); e != nil {
		return e
	}
	_, e = tx.ExecContext(ctx, "UPDATE "+table+" SET body=$1", string(encode(x)))
	return e
}

// talker is what answers in this company: its own connection, or else the model
// that the program brought along.
func (a *Engine) talker() (Model, error) {
	a = a.main()
	x, e := a.connection()
	if e != nil {
		return nil, e
	}
	if x == nil {
		return a.opt.Model, nil
	}
	if x.Model == "" {
		return nil, nil
	}
	key, e := a.connectionKey(x, x.Key, false)
	if e != nil {
		return nil, &modelTrouble{"The key of your company cannot be read any more. An administrator can connect the assistant again.", "the key of the assistant cannot be decrypted"}
	}
	return a.speaker(x, key), nil
}

func (a *Engine) speaker(x *connection, key string) *remote {
	p := providerOf(x.Provider)
	r := &remote{provider: p, key: key, model: x.Model, title: x.Title, at: strings.TrimSuffix(a.opt.ModelAddresses[p.id], "/")}
	r.price, _ = x.priceFor(x.Model)
	return r
}

// priceFor finds what a model costs: what an administrator said, what is known
// about it, or what the provider said.
func (x *connection) priceFor(model string) (price, bool) {
	if x.Model == model && (x.In > 0 || x.Out > 0) {
		return price{in: x.In, kept: x.In, keeping: x.In, out: x.Out}, true
	}
	if x.Provider != "openrouter" {
		return priceOf(model)
	}
	for _, y := range x.Offers {
		if y.ID == model {
			return price{in: y.In, kept: y.In, keeping: y.In, out: y.Out}, true
		}
	}
	return price{}, false
}

// modelName is what people see, or nothing without a model.
func (a *Engine) modelName() string {
	a = a.main()
	x, e := a.connection()
	switch {
	case e != nil:
		log.Printf("The connection of the assistant could not be read: %v", e)
		return ""
	case x != nil:
		if x.Model == "" {
			return ""
		}
		return cmp.Or(x.Title, x.Model)
	case a.opt.Model != nil:
		return a.opt.Model.Name()
	}
	return ""
}

// connects tells whether somebody may choose the model and give a key.
func (a *Engine) connects() bool {
	return a.config.Assistant != nil && a.policy == nil && a.actor.Role == "admin" && a.actor.User > 0 && a.actor.Automation == nil
}

// connecting is what the page for it shows. It never has the key.
func (a *Engine) connecting() Row {
	list := []Row{}
	for _, p := range providers {
		list = append(list, Row{"id": p.id, "name": p.name, "keys": p.keys})
	}
	out := Row{"href": a.config.Assistant.page(0), "providers": list, "provider": "", "models": []Row{}, "model": ""}
	x, _ := a.connection()
	if x == nil {
		return out
	}
	p := providerOf(x.Provider)
	models := []Row{}
	for _, y := range x.Offers {
		models = append(models, Row{"id": y.ID, "name": y.Name, "in": y.In, "out": y.Out, "priced": y.priced(x.Provider)})
	}
	out["provider"], out["name"], out["keys"], out["end"], out["model"], out["models"], out["by"], out["at"] = p.id, p.name, p.keys, x.End, x.Model, models, x.By, x.At.Format(time.RFC3339)
	out["in"], out["out"] = x.In, x.Out
	return out
}

func (y offered) priced(provider string) bool {
	return provider == "openrouter" || y.In > 0 || y.Out > 0
}

// firstChoice are the models that a new key starts with.
var firstChoice = map[string][]string{
	"anthropic": {"claude-opus-5-6", "claude-opus-5-5", "claude-sonnet-5-6"},
	"openai":    {"gpt-6.3-astra", "gpt-6.2-astra", "gpt-6.1-terra"},
	"google":    {"gemini-4-carbon", "gemini-4-neon", "gemini-3.8-flash"},
	// It answered all of a short test with real questions.
	"openrouter": {"anthropic/claude-sonnet-5.6"},
}

const connectionPath = "/api/assistant/connection"

// longestConnecting is how long somebody waits for a provider to accept a key.
const longestConnecting = 20 * time.Second

// connectHTTP connects a model. It runs before the engine is held, because it
// asks the provider, and nobody else should wait for that.
func (root *Engine) connectHTTP(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != connectionPath || root.announced.Load().Assistant == nil {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "GET" && r.Method != "POST" {
		w.Header().Set("Allow", "GET, POST")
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
	if ok && root.access(r, id) == nil {
		a := root
		if id.Role != "" {
			a = root.as(id)
		}
		// Programs have keys of their own, and none of them connects a model.
		v := visitOf(r)
		if may = a.connects() && (v == nil || v.person == nil || !v.person.Program); may {
			page, by = a.config.Assistant.page(0), cmp.Or(a.named(id.User), id.Login)
		}
	}
	release()
	if !may {
		result(w, nil, forbidden)
		return true
	}
	if r.Method == "POST" {
		if e = root.connectWith(r, by); e == nil && r.Header.Get("Accept") != "application/json" {
			http.Redirect(w, r, page, 303)
			return true
		}
	}
	result(w, root.connecting(), e)
	return true
}

var keyShape = regexp.MustCompile(`^[\x21-\x7e]{8,400}$`)

var errNoneLeft = errors.New("The settings of your company at OpenRouter leave no model for the assistant. Look at the providers it allows and at what they may keep, at " + openrouterSettings + ", and try again.")

func (root *Engine) connectWith(r *http.Request, by string) error {
	form := r.PostForm
	old, e := root.connection()
	if e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(r.Context(), longestConnecting)
	defer cancel()
	offers := func(x *connection, key string) ([]offered, error) {
		p := providerOf(x.Provider)
		list, e := p.models(ctx, root.speaker(x, key))
		var trouble *modelTrouble
		switch {
		case errors.As(e, &trouble):
			log.Printf("The assistant could not be connected: %v", e)
			if p.id == "openrouter" && strings.Contains(trouble.detail, "answered 404") {
				return nil, errNoneLeft
			}
			if strings.Contains(trouble.detail, "answered 40") {
				return nil, errors.New(p.name + " does not accept this key. Copy it again, and check that it may read the list of models.")
			}
			if strings.Contains(trouble.detail, "answered") && !strings.Contains(trouble.detail, "answered 5") && !strings.Contains(trouble.detail, "answered 429") {
				return nil, errors.New(p.name + " did not give its list of models. Try again in a moment.")
			}
			return nil, errors.New(trouble.text)
		case e != nil:
			return nil, errors.New(p.name + " takes too long to answer. Try again in a moment.")
		case len(list) == 0 && p.id == "openrouter":
			return nil, errNoneLeft
		case len(list) == 0:
			return nil, errors.New(p.name + " offers no model for this key.")
		}
		return list, nil
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	switch form.Get("do") {
	case "key":
		p, key := providerOf(form.Get("provider")), strings.TrimSpace(form.Get("key"))
		if p == nil {
			return fmt.Errorf("choose a provider")
		}
		if !keyShape.MatchString(key) {
			return fmt.Errorf("this does not look like a key of %s", p.name)
		}
		x := &connection{Provider: p.id, Local: len(root.opt.PrivacyKey) == 0, At: now, By: by}
		if len(key) >= 20 {
			x.End = key[len(key)-4:]
		}
		if x.Offers, e = offers(x, key); e != nil {
			return e
		}
		if old != nil && old.Provider == x.Provider {
			// A new key for the same provider keeps the model.
			if i := slices.IndexFunc(x.Offers, func(y offered) bool { return y.ID == old.Model }); i >= 0 {
				x.Model, x.Title, x.In, x.Out = old.Model, x.Offers[i].Name, old.In, old.Out
			}
		}
		for _, id := range firstChoice[p.id] {
			if i := slices.IndexFunc(x.Offers, func(y offered) bool { return datedModel.ReplaceAllString(y.ID, "") == id }); i >= 0 && x.Model == "" {
				x.Model, x.Title = x.Offers[i].ID, x.Offers[i].Name
			}
		}
		if x.Key, e = root.connectionKey(x, key, true); e != nil {
			log.Printf("The key of the assistant could not be encrypted: %v", e)
			return fmt.Errorf("the key cannot be kept safely on this server")
		}
		return root.keepConnection(nil, x)
	case "models":
		if old == nil {
			return missing
		}
		key, e := root.connectionKey(old, old.Key, false)
		if e != nil {
			return fmt.Errorf("the key cannot be read any more. Give it again")
		}
		x := *old
		if x.Offers, e = offers(&x, key); e != nil {
			return e
		}
		x.At = now
		return root.keepConnection(old, &x)
	case "model":
		if old == nil {
			return missing
		}
		i := slices.IndexFunc(old.Offers, func(y offered) bool { return y.ID == form.Get("model") })
		if i < 0 {
			return fmt.Errorf("choose a model from the list")
		}
		x := *old
		if x.Provider == "openrouter" {
			// Its settings may block the model by now.
			key, e := root.connectionKey(old, old.Key, false)
			if e != nil {
				return fmt.Errorf("the key cannot be read any more. Give it again")
			}
			if x.Offers, e = offers(&x, key); e != nil {
				return e
			}
			title := old.Offers[i].Name
			if i = slices.IndexFunc(x.Offers, func(y offered) bool { return y.ID == old.Offers[i].ID }); i < 0 {
				if e := root.keepConnection(old, &x); e != nil {
					return e
				}
				return fmt.Errorf("the settings of your company at OpenRouter block %s now. Choose another model, or change them at %s", title, openrouterSettings)
			}
		}
		x.Model, x.Title, x.In, x.Out, x.At, x.By = x.Offers[i].ID, x.Offers[i].Name, 0, 0, now, by
		for name, to := range map[string]*float64{"in": &x.In, "out": &x.Out} {
			text := strings.TrimSpace(form.Get(name))
			if text == "" {
				continue
			}
			v, e := strconv.ParseFloat(text, 64)
			if e != nil || !(v >= 0 && v <= 10000) {
				return fmt.Errorf("write the price as a number of dollars, such as 2.50")
			}
			*to = v
		}
		if (x.In > 0) != (x.Out > 0) {
			return fmt.Errorf("give both prices, or none")
		}
		if _, ok := x.priceFor(x.Model); !ok {
			return fmt.Errorf("the price of %s is not known here. Look it up at %s and fill it in, so that the budget can count", x.Title, providerOf(x.Provider).name)
		}
		return root.keepConnection(old, &x)
	case "disconnect":
		return root.keepConnection(nil, nil)
	}
	return fmt.Errorf("choose key, model, models or disconnect")
}
