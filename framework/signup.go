package binnenkern

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// SignUp says with what a workspace starts that somebody makes without help.
// It does nothing until the operator opens a place to sign up.
type SignUp struct {
	// Start lists files with the first records, written like seed.json. No two
	// of them have records of the same list.
	Start []string
	// Resource is the one record that describes the company, and Name its name.
	// They are those of Companies when nothing is written here.
	Resource string `json:"Resource,omitempty"`
	Name     string `json:"Name,omitempty"`
	// Title and Text stand above the form.
	Title string `json:"Title,omitempty"`
	Text  string `json:"Text,omitempty"`
}

func (a *Engine) checkSignUp() error {
	c := a.config.SignUp
	if c == nil {
		return nil
	}
	if a.config.Accounts == nil {
		return fmt.Errorf("SignUp needs Accounts")
	}
	resource, name := a.aboutCompany()
	r := a.resource(resource)
	if r == nil || !slices.Contains(a.config.Singles, resource) {
		return fmt.Errorf("SignUp needs a resource with the one record of the company")
	}
	if f := r.field(name); f == nil || f.Type != "string" || f.Formula != "" || f.protected() {
		return fmt.Errorf("invalid name %q in SignUp", name)
	}
	if a.resource(a.config.IdentityResource).field(a.personField()) == nil {
		return fmt.Errorf("SignUp needs people of whom only a name is required")
	}
	for _, file := range c.Start {
		if filepath.Base(file) != file || filepath.Ext(file) != ".json" {
			return fmt.Errorf("SignUp.Start names JSON files next to app.json")
		}
	}
	return nil
}
func (a *Engine) aboutCompany() (resource, name string) {
	c := a.config.SignUp
	resource, name = c.Resource, c.Name
	if m := a.config.Companies; m != nil {
		resource, name = cmp.Or(resource, m.Resource), cmp.Or(name, m.Name)
	}
	return
}

// personField is the name of a person. Unlike nameField it does not ask who
// may write it, because nobody is here yet.
func (a *Engine) personField() string {
	r := a.resource(a.config.IdentityResource)
	name := ""
	for _, f := range r.Fields {
		if f.Key == "id" || f.Key == "version" || f.Optional || f.Default != nil || f.Formula != "" || f.From != "" || f.Derived || f.Managed {
			continue
		}
		if name != "" || f.Type != "string" || len(f.Enum) > 0 {
			return ""
		}
		name = f.Name
	}
	return name
}

// firstRecords are what a new workspace starts with.
func (a *Engine) firstRecords(company, person string) (map[string]json.RawMessage, error) {
	seed := map[string]json.RawMessage{}
	for _, file := range a.config.SignUp.Start {
		var part map[string]json.RawMessage
		if e := load(filepath.Join(a.opt.Dir, file), &part); e != nil {
			return nil, e
		}
		for name, rows := range part {
			if _, given := seed[name]; given {
				return nil, fmt.Errorf("%s has %s, which another file has too", file, name)
			}
			seed[name] = rows
		}
	}
	fill := func(route, field string, id int, value string) error {
		r := a.resource(route)
		var rows []Row
		if raw := seed[r.Alias]; raw != nil && json.Unmarshal(raw, &rows) != nil {
			return fmt.Errorf("%s cannot be read", r.Alias)
		}
		at := slices.IndexFunc(rows, func(x Row) bool { return num(x["id"]) == id })
		if at < 0 {
			rows, at = append(rows, Row{"id": float64(id), "version": 1.0}), len(rows)
		}
		rows[at][r.field(field).Key] = value
		seed[r.Alias] = encode(rows)
		return nil
	}
	resource, name := a.aboutCompany()
	if e := fill(resource, name, 1, company); e != nil {
		return nil, e
	}
	return seed, fill(a.config.IdentityResource, a.personField(), a.firstPerson(), person)
}
func (a *Engine) firstPerson() int { return max(a.config.DefaultUser, 1) }

// HallOptions are the settings of the operator for a place to sign up.
type HallOptions struct {
	// Workspace holds what all new workspaces have in common: the directory of
	// the application, the limit on records and how email leaves.
	Workspace Options
	// DatabaseURL is where the list of workspaces is kept. Its user can make
	// databases, and owns those of the workspaces.
	DatabaseURL string
	// Prefix starts the names of the databases.
	Prefix string
	// Directory holds the files and keys of every workspace.
	Directory string
	// Address is where people sign up, and Domain what follows the word of a
	// workspace in its address.
	Address, Domain string
	// Most is how many workspaces there can be, Daily how many a day brings,
	// and Each how many one email address can have.
	Most, Daily, Each int
	// Reserved are words that nobody can take.
	Reserved []string
	Now      func() time.Time
	// Idle keeps this process from making workspaces, for a command that only
	// looks at them.
	Idle bool
}

// Hall is where people sign up. It keeps a list of workspaces, and makes one
// after the other.
type Hall struct {
	o      HallOptions
	at     *url.URL
	app    *Engine
	db     *database
	book   *book
	wake   chan struct{}
	stop   context.CancelFunc
	done   chan struct{}
	mu     sync.Mutex
	known  map[string]Workspace
	seen   time.Time
	broken func(*Workspace, string) error
}

// Workspace is one line in the list.
type Workspace struct {
	Word, Database, Company, Person, Login string
	// Status is waiting, making, ready, stopped or failed.
	Status  string
	Tries   int
	Created time.Time
	Problem string
}

const (
	spaceWaiting = "waiting"
	spaceMaking  = "making"
	spaceReady   = "ready"
	spaceStopped = "stopped"
	spaceFailed  = "failed"

	hallKind    = "signup"
	hallLasts   = 24 * time.Hour
	hallLetters = 3
	hallTries   = 3
	hallFresh   = 3 * time.Second
)

var spaceWord = regexp.MustCompile(`^[a-z][a-z0-9-]{1,22}[a-z0-9]$`)

// takenWords mean something in the address of a site or of its email.
var takenWords = strings.Fields("www web mail email smtp imap pop mx ns ns1 ns2 dns ftp api app apps admin administrator root host hosting server static assets cdn img images files media start signup sign-up register join login signin sign-in account accounts auth sso oauth id identity billing pay payments shop store support help helpdesk docs doc blog news status about contact legal privacy security abuse postmaster webmaster hostmaster noreply no-reply autoconfig autodiscover mta-sts localhost local internal test tests testing demo dev staging stage production prod beta operator system portal")

const hallDDL = `
 CREATE TABLE IF NOT EXISTS @workspace(word text PRIMARY KEY,tenant text NOT NULL UNIQUE,db text NOT NULL,company text NOT NULL,person text NOT NULL,login text NOT NULL,status text NOT NULL,tries int NOT NULL DEFAULT 0,created timestamptz NOT NULL,problem text NOT NULL DEFAULT '');
 CREATE INDEX IF NOT EXISTS workspace_login ON @workspace(login);
 CREATE INDEX IF NOT EXISTS workspace_created ON @workspace(created);
 CREATE TABLE IF NOT EXISTS @workspace_turn(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,at timestamptz NOT NULL DEFAULT clock_timestamp(),word text NOT NULL,did text NOT NULL,by text NOT NULL);
 CREATE OR REPLACE FUNCTION @workspace_turn_stays() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'who stopped or started a workspace stays'; END $$;
 CREATE OR REPLACE TRIGGER workspace_turn_stays BEFORE UPDATE OR DELETE OR TRUNCATE ON @workspace_turn FOR EACH STATEMENT EXECUTE FUNCTION @workspace_turn_stays();`

// OpenHall opens the place to sign up. It first makes a workspace in memory, so
// that a mistake in the first records stops the operator and not a customer.
func OpenHall(o HallOptions) (*Hall, error) {
	at, e := url.Parse(o.Address)
	switch {
	case o.Address == "" || e != nil || checkAddress(o.Address) != nil:
		return nil, fmt.Errorf("the place to sign up needs its https address without a path")
	case !regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`).MatchString(o.Domain) || strings.Contains(o.Domain, ".."):
		return nil, fmt.Errorf("the place to sign up needs the domain under which workspaces get their address, such as example.com")
	case at.Scheme != "https" && o.Domain != "localhost":
		return nil, fmt.Errorf("workspaces need https, except under localhost")
	case !regexp.MustCompile(`^[a-z][a-z0-9_]{0,19}$`).MatchString(o.Prefix):
		return nil, fmt.Errorf("the names of the databases need a prefix of small letters, digits and underscores, such as workspace_")
	case o.Workspace.MaxResidentRows <= 0:
		return nil, fmt.Errorf("new workspaces need MaxResidentRows")
	case o.Workspace.Mailer == nil && !o.Idle:
		return nil, fmt.Errorf("signing up needs a way to send email")
	case o.Most <= 0 || o.Daily <= 0 || o.Each <= 0:
		return nil, fmt.Errorf("set how many workspaces there can be, how many a day brings and how many one person can have")
	}
	if info, e := os.Stat(o.Directory); e != nil || !filepath.IsAbs(o.Directory) || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("the directory of the workspaces needs a full path, and nobody else may read it")
	}
	h := &Hall{o: o, at: at, wake: make(chan struct{}, 1), done: make(chan struct{})}
	plain := Options{Dir: o.Workspace.Dir, CheckOnly: true, Operations: o.Workspace.Operations, Now: o.Now, AppPrefix: o.Workspace.AppPrefix}
	probe := &Engine{opt: plain}
	files, e := probe.filesWith(custom{})
	if e != nil {
		return nil, e
	}
	probe.config, probe.model = files.Config, files.Model
	probe.config.expand()
	if e = probe.checkModel(); e != nil {
		return nil, e
	}
	if probe.config.SignUp == nil {
		return nil, fmt.Errorf("%s does not say in SignUp with what a new workspace starts", probe.config.Name)
	}
	if plain.seed, e = probe.firstRecords("Example", "Example"); e != nil {
		return nil, e
	}
	if h.app, e = Open(plain); e != nil {
		return nil, fmt.Errorf("a new workspace would not work: %w", e)
	}
	h.app.opt.Mailer, h.app.opt.Address = o.Workspace.Mailer, o.Address
	fail := func(e error) (*Hall, error) { h.Close(); return nil, e }
	if e = h.app.opt.Mailer.check(); e != nil {
		return fail(e)
	}
	db, e := openPostgres(o.DatabaseURL)
	if e != nil {
		return fail(fmt.Errorf("the database for signing up cannot be reached"))
	}
	db.SetMaxOpenConns(6)
	h.db = &database{db, q("bk_signup") + "."}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// A server and the command can start together.
	alone, e := db.Conn(ctx)
	if e != nil {
		return fail(e)
	}
	defer alone.Close()
	if _, e = alone.ExecContext(ctx, "SELECT pg_advisory_lock(hashtext('bk_signup tables'))"); e != nil {
		return fail(e)
	}
	defer alone.ExecContext(context.Background(), "SELECT pg_advisory_unlock(hashtext('bk_signup tables'))")
	if _, e = db.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS "+q("bk_signup")); e != nil {
		return fail(e)
	}
	tables := &accountTables{db: h.db}
	if e = tables.prepare(ctx); e != nil {
		return fail(e)
	}
	if _, e = db.ExecContext(ctx, tables.sql(hallDDL)); e != nil {
		return fail(e)
	}
	h.book = &book{store: tables, version: -1, now: o.Now, name: h.app.config.Name, style: h.app.config.Accounts.Style}
	h.app.door = h.book
	if o.Idle {
		return h, nil
	}
	run, stop := context.WithCancel(context.Background())
	h.stop = stop
	go h.work(run)
	return h, nil
}
func (h *Hall) Close() {
	if h.stop != nil {
		h.stop()
		<-h.done
	}
	if h.app != nil {
		h.app.Close()
	}
	if h.db != nil {
		h.db.Close()
	}
}

// The addresses

func (h *Hall) host(word string) string { return word + "." + h.o.Domain }
func (h *Hall) address(word string) string {
	host := h.host(word)
	if port := h.at.Port(); port != "" {
		host += ":" + port
	}
	return h.at.Scheme + "://" + host
}

// Host is where people sign up.
func (h *Hall) Host() string { return strings.ToLower(h.at.Hostname()) }

// Options are the settings with which a workspace opens.
func (h *Hall) Options(w Workspace) (Options, error) {
	o := h.o.Workspace
	u, e := pgx.ParseConfig(h.o.DatabaseURL)
	if e != nil {
		return o, fmt.Errorf("the database for signing up cannot be reached")
	}
	o.DatabaseURL = u.ConnString()
	if at, e := url.Parse(o.DatabaseURL); e == nil && strings.HasPrefix(at.Scheme, "postgres") {
		at.Path = "/" + w.Database
		o.DatabaseURL = at.String()
	} else {
		// The last of two settings with the same name counts.
		o.DatabaseURL += " dbname=" + w.Database
	}
	dir := filepath.Join(h.o.Directory, w.Database)
	o.Accounts, o.Tenant, o.Address, o.Now = true, tenantOf(w.Word), h.address(w.Word), h.o.Now
	o.FileDirectory, o.KeyDirectory, o.ErasureDirectory = filepath.Join(dir, "files"), filepath.Join(dir, "keys"), filepath.Join(dir, "erasures")
	return o, nil
}
func tenantOf(word string) string { return "signup_" + strings.ReplaceAll(word, "-", "_") }

// Find returns the workspace at a host. It asks the database every few seconds.
func (h *Hall) Find(ctx context.Context, host string) (Workspace, bool) {
	word, ok := strings.CutSuffix(host, "."+h.o.Domain)
	if !ok || !spaceWord.MatchString(word) {
		return Workspace{}, false
	}
	list := h.List(ctx)
	w, ok := list[word]
	return w, ok && (w.Status == spaceReady || w.Status == spaceStopped)
}

// Hosts are the workspaces that are open.
func (h *Hall) Hosts(ctx context.Context) map[string]Workspace {
	out := map[string]Workspace{}
	for word, w := range h.List(ctx) {
		if w.Status == spaceReady {
			out[h.host(word)] = w
		}
	}
	return out
}
func (h *Hall) Stopped(w Workspace) bool { return w.Status == spaceStopped }

// List is every workspace by its word. While the database does not answer it is
// what was known before.
func (h *Hall) List(ctx context.Context) map[string]Workspace {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.known != nil && time.Since(h.seen) < hallFresh {
		return h.known
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	list, e := h.read(ctx, h.db, "")
	h.seen = time.Now()
	if e != nil {
		log.Print("sign-up: ", e)
		return h.known
	}
	h.known = map[string]Workspace{}
	for _, w := range list {
		h.known[w.Word] = w
	}
	return h.known
}
func (h *Hall) forget() { h.mu.Lock(); h.seen = time.Time{}; h.mu.Unlock() }

type asker interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func (h *Hall) sql(text string) string { return strings.ReplaceAll(text, "@", h.db.schema) }
func (h *Hall) read(ctx context.Context, from asker, where string, args ...any) (out []Workspace, e error) {
	rows, e := from.QueryContext(ctx, h.sql("SELECT word,db,company,person,login,status,tries,created,problem FROM @workspace "+where), args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var w Workspace
		if e = rows.Scan(&w.Word, &w.Database, &w.Company, &w.Person, &w.Login, &w.Status, &w.Tries, &w.Created, &w.Problem); e != nil {
			return nil, e
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// Turn stops a workspace, starts it again, or tries once more to make it. It
// writes down who did so.
func (h *Hall) Turn(ctx context.Context, word, do, by string) error {
	turn, ok := map[string][2]string{"stop": {spaceReady, spaceStopped}, "start": {spaceStopped, spaceReady}, "retry": {spaceFailed, spaceWaiting}}[do]
	if !ok {
		return refused{conflict, "choose stop, start or retry"}
	}
	from, to := turn[0], turn[1]
	tx, e := h.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	done, e := tx.ExecContext(ctx, h.sql("UPDATE @workspace SET status=$3,tries=0 WHERE word=$1 AND status=$2"), word, from, to)
	if e != nil {
		return e
	}
	if n, _ := done.RowsAffected(); n == 0 {
		return refused{conflict, fmt.Sprintf("there is no workspace %s that is %s", word, from)}
	}
	if _, e = tx.ExecContext(ctx, h.sql("INSERT INTO @workspace_turn(word,did,by) VALUES($1,$2,$3)"), word, do, by); e != nil {
		return e
	}
	if e = tx.Commit(); e != nil {
		return e
	}
	h.forget()
	return nil
}

// Making a workspace

func (h *Hall) work(ctx context.Context) {
	defer close(h.done)
	for {
		if e := h.makeAll(ctx); e != nil && ctx.Err() == nil {
			log.Print("sign-up: ", e)
		}
		select {
		case <-ctx.Done():
			return
		case <-h.wake:
		case <-time.After(5 * time.Second):
		}
	}
}

// makeAll makes what people wait for. Only one process does so at a time. So
// one that is half made while nobody else is at work was left by a process
// that stopped, and starts over.
func (h *Hall) makeAll(ctx context.Context) error {
	conn, e := h.db.Conn(ctx)
	if e != nil {
		return e
	}
	defer conn.Close()
	mine := false
	if e = conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock(hashtext($1))", h.db.schema+"make").Scan(&mine); e != nil || !mine {
		return e
	}
	defer conn.ExecContext(context.Background(), "SELECT pg_advisory_unlock(hashtext($1))", h.db.schema+"make")
	for ctx.Err() == nil {
		list, e := h.read(ctx, conn, "WHERE status IN ('waiting','making') ORDER BY created LIMIT 1")
		if e != nil || len(list) == 0 {
			return e
		}
		w := &list[0]
		if e = h.make(ctx, conn, w); e == nil {
			h.forget()
			h.tellReady(w)
			continue
		}
		if ctx.Err() != nil {
			return nil
		}
		log.Printf("sign-up: workspace %s: %v", w.Word, e)
		status := spaceWaiting
		if w.Tries >= hallTries {
			status = spaceFailed
		}
		if e := h.dropHalf(ctx, conn, w); e != nil {
			return e
		}
		if _, e := conn.ExecContext(ctx, h.sql("UPDATE @workspace SET status=$2,problem=$3,db='' WHERE word=$1"), w.Word, status, cut(e.Error(), 500)); e != nil {
			return e
		}
		h.forget()
		if status == spaceWaiting {
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	}
	return nil
}

// dropHalf removes what an attempt left behind. Its name has a part that is
// made up for each attempt and written down first, so nothing else can have it.
func (h *Hall) dropHalf(ctx context.Context, conn *sql.Conn, w *Workspace) error {
	if w.Database == "" {
		return nil
	}
	if !h.ours(w.Database) {
		return fmt.Errorf("unexpected database name %q", w.Database)
	}
	if _, e := conn.ExecContext(ctx, "DROP DATABASE IF EXISTS "+q(w.Database)+" WITH (FORCE)"); e != nil {
		return e
	}
	return os.RemoveAll(filepath.Join(h.o.Directory, w.Database))
}
func (h *Hall) ours(name string) bool {
	rest, ok := strings.CutPrefix(name, h.o.Prefix)
	return ok && regexp.MustCompile(`^[a-z][a-z0-9_]*_[0-9a-f]{10}$`).MatchString(rest)
}

func (h *Hall) make(ctx context.Context, conn *sql.Conn, w *Workspace) error {
	if e := h.dropHalf(ctx, conn, w); e != nil {
		return e
	}
	token, _ := newToken()
	w.Database = h.o.Prefix + strings.ReplaceAll(w.Word, "-", "_") + "_" + tokenHash(token)[:10]
	w.Tries++
	w.Status = spaceMaking
	if _, e := conn.ExecContext(ctx, h.sql("UPDATE @workspace SET status='making',db=$2,tries=$3 WHERE word=$1"), w.Word, w.Database, w.Tries); e != nil {
		return e
	}
	reach := func(step string) error {
		if h.broken != nil {
			return h.broken(w, step)
		}
		return ctx.Err()
	}
	if _, e := conn.ExecContext(ctx, "CREATE DATABASE "+q(w.Database)+" TEMPLATE template0"); e != nil {
		return e
	}
	// PostgreSQL lets every user into a new database.
	if _, e := conn.ExecContext(ctx, "REVOKE ALL ON DATABASE "+q(w.Database)+" FROM PUBLIC"); e != nil {
		return e
	}
	if e := reach("database"); e != nil {
		return e
	}
	o, e := h.Options(*w)
	if e != nil {
		return e
	}
	for _, dir := range []string{o.FileDirectory, o.KeyDirectory, o.ErasureDirectory} {
		if e = os.MkdirAll(dir, 0700); e != nil {
			return e
		}
	}
	if o.seed, e = h.app.firstRecords(w.Company, w.Person); e != nil {
		return e
	}
	o.InitDatabase, o.Mailer = true, nil
	a, e := Open(o)
	if e != nil {
		return e
	}
	defer a.Close()
	if e = reach("records"); e != nil {
		return e
	}
	x := &account{Login: w.Login, Name: a.userName(a.firstPerson()), Role: "admin", User: a.firstPerson()}
	if e = a.checkAccount(x); e != nil {
		return e
	}
	if e = a.door.add(ctx, x, visitor{login: "the sign-up"}, "Made this workspace"); e != nil {
		return e
	}
	if e = reach("person"); e != nil {
		return e
	}
	_, e = conn.ExecContext(ctx, h.sql("UPDATE @workspace SET status='ready',problem='' WHERE word=$1"), w.Word)
	return e
}

func (h *Hall) post(address, subject, text string) {
	h.book.mailed.Add(1)
	go func() {
		defer h.book.mailed.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		if e := h.app.mailShort(ctx, address, subject, strings.ReplaceAll(text, "\n", "\r\n")); e != nil {
			log.Print("sign-up: ", e)
		}
	}()
}
func (h *Hall) tellReady(w *Workspace) {
	p := h.app.words()
	h.post(w.Login, p.with("{1} is ready", w.Company), p.with("Your workspace for {1} is ready. This is its address:", w.Company)+"\n\n"+h.address(w.Word)+"\n\n"+p.with("You sign in there with {1}. If you have no password yet, open the link in our first email once more.", w.Login)+"\n")
}

// The pages

//go:embed signup.html
var signupHTML string

//go:embed signup.js
var signupJS string

func (h *Hall) page(w http.ResponseWriter, code int, name string, data Row) {
	c := h.app.config.SignUp
	data["App"], data["Style"], data["Assets"], data["Base"] = h.book.name, h.book.style, "", ""
	data["Title"], data["Text"] = cmp.Or(c.Title, "Start with "+h.book.name), cmp.Or(c.Text, "Enter your email address. We send you a link to make your workspace.")
	data["Domain"] = h.o.Domain
	var out bytes.Buffer
	if e := accountPages.execute(&out, name, data, textsOf(w)); e != nil {
		log.Print("sign-up: ", e)
		http.Error(w, "The page cannot be shown", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	w.Write(out.Bytes())
}

// Handler serves the pages. They hold no session: what somebody may do follows
// from the link in the email.
func (h *Hall) Handler() http.Handler {
	port := ""
	if p := h.at.Port(); p != "" {
		port = ":" + p
	}
	policy := "default-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'self' " + h.at.Scheme + "://*." + h.o.Domain + port
	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w = &spokenWriter{ResponseWriter: w, texts: h.app.guest(r), others: h.app.spokenHere()}
		if h.app.picksLanguage(w, r) {
			return
		}
		head := w.Header()
		head.Set("Cache-Control", "no-store")
		head.Set("Content-Security-Policy", policy)
		head.Set("X-Content-Type-Options", "nosniff")
		head.Set("Referrer-Policy", "same-origin")
		read := r.Method == "GET" || r.Method == "HEAD"
		if !read && r.Method != "POST" {
			head.Set("Allow", "GET, POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		serve := func(kind, text string) {
			head.Set("Content-Type", kind+"; charset=utf-8")
			w.Write([]byte(text))
		}
		switch path := r.URL.Path; {
		case path == "/" && read:
			work, e := h.book.formAsks(r.Context(), "form:"+hallKind, caller(r).address, formHourly, nil)
			if wait := (waiting{}); e != nil && !errors.As(e, &wait) {
				log.Print("sign-up: ", e)
			}
			h.first(w, 200, Row{"Work": work})
		case path == "/":
			h.ask(w, r)
		case path == "/sent" && read:
			h.page(w, 200, "hall-sent", Row{})
		case path == "/start":
			h.begin(w, r)
		case path == "/accounts.css" && read:
			serve("text/css", accountsCSS+mirrorCSS)
		case path == "/accounts.js" && read:
			serve("text/javascript", sayJS+accountsJS)
		case path == "/portal.js" && read:
			serve("text/javascript", sayJS+portalJS)
		case path == "/work.js" && read:
			serve("text/javascript", sayJS+workJS)
		case path == "/signup.js" && read:
			serve("text/javascript", sayJS+signupJS)
		case h.book.style != "" && path == "/static/"+h.book.style && read:
			http.ServeFile(struct{ http.ResponseWriter }{w}, r, filepath.Join(h.app.opt.Dir, "public", h.book.style))
		default:
			h.page(w, 404, "dead", Row{"Title": "This page does not exist", "Text": "The address may be incomplete."})
		}
	}))
}

func (h *Hall) first(w http.ResponseWriter, code int, data Row) {
	if data["Nonce"] == nil {
		data["Nonce"] = fmt.Sprintf("%d-%s", h.book.time().Unix(), newNonce())
	}
	h.page(w, code, "hall", data)
}
func wholeEmail(text string) (string, bool) {
	address := tidyLogin(text)
	x, e := mail.ParseAddress(address)
	return address, e == nil && x.Address == address && len(address) <= 180 && loginName.MatchString(address) && strings.Contains(address, "@")
}

// ask takes an email address. The answer is the same for everybody, so nobody
// learns here who has a workspace.
func (h *Hall) ask(w http.ResponseWriter, r *http.Request) {
	form, ok := formOf(w, r)
	if !ok {
		return
	}
	data := Row{"Email": form.Get("email")}
	address, ok := wholeEmail(form.Get("email"))
	e := h.book.fair(form)
	if e == nil && !ok {
		e = refuse("Enter your whole email address, such as ann@example.com.")
	}
	work := 0
	if e == nil {
		work, e = h.book.onceOnly(r, hallKind, form, formHourly, func() error { return h.letter(r.Context(), address, textsOf(w)) })
	}
	if e != nil {
		data["Wrong"] = toldOutside(e)
		h.first(w, wrongCode(w, e), data)
		return
	}
	if work > 0 {
		data["Work"], data["Busy"], data["Nonce"] = work, true, form.Get("form")
		h.first(w, http.StatusUnprocessableEntity, data)
		return
	}
	http.Redirect(w, r, "/sent", http.StatusSeeOther)
}

// hallStep is what the link in an email leads to: first the questions, and
// once they are answered the workspace.
type hallStep struct{ Login, Word string }

func (h *Hall) letter(ctx context.Context, address string, p *phrases) error {
	// Nobody can fill the mailbox of somebody else from here.
	if e := h.book.allow(ctx, "letter:"+address, "", 24*time.Hour, hallLetters, 0); e != nil {
		if errors.As(e, &waiting{}) {
			return nil
		}
		return e
	}
	mine, e := h.read(ctx, h.db, "WHERE login=$1 ORDER BY created", address)
	if e != nil {
		return e
	}
	text := ""
	if len(mine) > 0 {
		text = p.say("You have this already:") + "\n\n"
		for _, w := range mine {
			text += w.Company + "\n" + h.address(w.Word) + "\n\n"
		}
	}
	full, e := h.full(ctx, h.db, address)
	if e != nil {
		return e
	}
	if full != nil {
		h.post(address, p.with("Your workspace in {1}", h.book.name), p.with("Somebody, probably you, asked for a new workspace in {1} with this email address.", h.book.name)+"\n\n"+p.message(full.Error())+"\n\n"+text)
		return nil
	}
	token, hash := newToken()
	if e = h.book.store.change(ctx, func(t accountTx) error {
		if e := t.prune(h.book.time()); e != nil {
			return e
		}
		return t.pend(pending{Hash: hash, Kind: hallKind, Address: "letter", Expires: h.book.time().Add(hallLasts), Body: string(encode(hallStep{Login: address}))})
	}); e != nil {
		return e
	}
	h.post(address, p.with("Make your workspace in {1}", h.book.name), p.with("Open this link to make your workspace in {1}. It works for 24 hours:", h.book.name)+"\n\n"+h.o.Address+"/start?key="+token+"\n\n"+text+p.say("If you did not ask for this, you can ignore this email. Nothing happens without the link.")+"\n")
	return nil
}

// full says why there is no room for another workspace of somebody.
func (h *Hall) full(ctx context.Context, from asker, address string) (why, e error) {
	rows, e := from.QueryContext(ctx, h.sql("SELECT count(*),count(*) FILTER (WHERE created>$1),count(*) FILTER (WHERE login=$2) FROM @workspace"), h.book.time().Add(-24*time.Hour), address)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	all, today, own := 0, 0, 0
	for rows.Next() {
		if e = rows.Scan(&all, &today, &own); e != nil {
			return nil, e
		}
	}
	switch {
	case own >= h.o.Each:
		why = refuse("You have as many workspaces as one person can make here.")
	case all >= h.o.Most:
		why = refuse("There is no room for new workspaces at the moment.")
	case today >= h.o.Daily:
		why = refuse("Many workspaces were made today. Try again tomorrow.")
	}
	return why, rows.Err()
}

const deadStart = "This link is too old, or is not complete. Enter your email address again to get a new one."

// begin is what the link in the email opens.
func (h *Hall) begin(w http.ResponseWriter, r *http.Request) {
	key, form := r.URL.Query().Get("key"), url.Values{}
	post := r.Method == "POST"
	if post {
		var ok bool
		if form, ok = formOf(w, r); !ok {
			return
		}
		key = form.Get("key")
	}
	broke := func(e error) {
		log.Print("sign-up: ", e)
		h.page(w, http.StatusServiceUnavailable, "hall-dead", Row{"Heading": "This does not work now", "Says": "Try again in a moment.", "Again": "/start?key=" + url.QueryEscape(key)})
	}
	step, e := h.step(r.Context(), key)
	if e != nil {
		broke(e)
		return
	}
	if step == nil {
		h.page(w, http.StatusGone, "hall-dead", Row{"Heading": "This link does not work", "Says": deadStart, "Again": "/"})
		return
	}
	if step.Word == "" {
		data := Row{"Key": key, "Login": step.Login, "Company": form.Get("company"), "Person": form.Get("person"), "Word": form.Get("word")}
		if !post {
			h.page(w, 200, "hall-start", data)
			return
		}
		if e = h.take(r.Context(), key, form); e == nil {
			select {
			case h.wake <- struct{}{}:
			default:
			}
			http.Redirect(w, r, "/start?key="+url.QueryEscape(key), http.StatusSeeOther)
			return
		}
		if !errors.Is(e, errAccount) {
			broke(e)
			return
		}
		data["Wrong"] = complain(e)
		h.page(w, http.StatusUnprocessableEntity, "hall-start", data)
		return
	}
	list, e := h.read(r.Context(), h.db, "WHERE word=$1", step.Word)
	if e != nil || len(list) != 1 {
		broke(cmp.Or(e, fmt.Errorf("workspace %s is gone", step.Word)))
		return
	}
	x := list[0]
	data := Row{"Key": key, "Company": x.Company, "Where": h.host(x.Word), "Status": x.Status}
	if post && x.Status == spaceReady {
		to, e := h.way(r.Context(), x, caller(r))
		if e != nil {
			broke(e)
			return
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	h.page(w, 200, "hall-made", data)
}
func (h *Hall) step(ctx context.Context, key string) (out *hallStep, e error) {
	if key == "" || len(key) > 100 {
		return nil, nil
	}
	e = h.book.store.change(ctx, func(t accountTx) error {
		p, e := t.pending(tokenHash(key), h.book.time())
		if e != nil || p == nil || p.Kind != hallKind {
			return e
		}
		out = &hallStep{}
		return json.Unmarshal([]byte(p.Body), out)
	})
	return out, e
}

// take writes down a workspace that has to be made. The control row of the
// accounts is locked meanwhile, so two people cannot take the last place.
func (h *Hall) take(ctx context.Context, key string, form url.Values) error {
	company, person, word := cleanLine(form.Get("company")), cleanLine(form.Get("person")), tidyLogin(form.Get("word"))
	resource, name := h.app.aboutCompany()
	if f := h.app.resource(resource).field(name); company == "" || len([]rune(company)) > 80 || !f.check(company) {
		return refuse("Enter the name of your company, in at most 80 letters.")
	}
	if f := h.app.resource(h.app.config.IdentityResource).field(h.app.personField()); person == "" || len([]rune(person)) > 80 || !f.check(person) {
		return refuse("Enter your own name, in at most 80 letters.")
	}
	if word == "" {
		word = wordOf(company)
	}
	switch {
	case !spaceWord.MatchString(word) || strings.Contains(word, "--"):
		return refuse("Choose another address. It has 3 to 24 small letters, digits and hyphens, and starts with a letter.")
	case slices.Contains(takenWords, word) || slices.Contains(h.o.Reserved, word) || h.host(word) == h.Host():
		return refuse("%s is taken. Choose another address.", h.host(word))
	}
	return h.book.store.change(ctx, func(t accountTx) error {
		hash := tokenHash(key)
		p, e := t.pending(hash, h.book.time())
		if e != nil {
			return e
		}
		var step hallStep
		if p == nil || p.Kind != hallKind || json.Unmarshal([]byte(p.Body), &step) != nil {
			return refuse(deadStart)
		}
		if step.Word != "" {
			// The button was pressed twice.
			return nil
		}
		tx := t.(*accountRows).tx
		full, e := h.full(ctx, tx, step.Login)
		if e != nil {
			return e
		}
		if full != nil {
			return full
		}
		done, e := tx.ExecContext(ctx, h.sql("INSERT INTO @workspace(word,tenant,db,company,person,login,status,created) VALUES($1,$2,'',$3,$4,$5,'waiting',$6) ON CONFLICT DO NOTHING"), word, tenantOf(word), company, person, step.Login, h.book.time())
		if e != nil {
			return e
		}
		if n, _ := done.RowsAffected(); n == 0 {
			return refuse("%s is taken. Choose another address.", h.host(word))
		}
		step.Word = word
		if e = t.settle(hash); e != nil {
			return e
		}
		p.Body = string(encode(step))
		return t.pend(*p)
	})
}

// way leads into a workspace. Until its first person has a password, the link
// in the email is enough to choose one. After that it only shows where to sign
// in.
func (h *Hall) way(ctx context.Context, x Workspace, by visitor) (string, error) {
	o, e := h.Options(x)
	if e != nil {
		return "", e
	}
	db, e := openPostgres(o.DatabaseURL)
	if e != nil {
		return "", e
	}
	defer db.Close()
	b := &book{store: &accountTables{db: &database{db, q("bk_"+h.app.storeName()) + "."}}, version: -1, now: h.o.Now}
	if _, e = b.look(ctx, ""); e != nil {
		return "", e
	}
	in := o.Address + "/" + cmp.Or(o.AppPrefix, "app") + "/login"
	b.mu.Lock()
	closed := b.closed
	b.mu.Unlock()
	y := b.find(func(y *account) bool { return y.Login == x.Login })
	if closed || y == nil || !y.invited() || y.Stopped {
		return in, nil
	}
	token, e := b.link(ctx, y.ID, by, resetFor, "Got a link to set a password")
	if e != nil {
		return "", e
	}
	return o.Address + "/" + cmp.Or(o.AppPrefix, "app") + "/join?key=" + token, nil
}
