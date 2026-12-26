package binnenkern

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// accountStore keeps accounts, sessions, links, attempts and the log. Changes
// happen one after the other, also those of several processes.
type accountStore interface {
	// status answers a request: the version of the accounts, whether the
	// workspace is closed, and the session with this hash.
	status(ctx context.Context, hash string) (version int64, closed bool, s *session, e error)
	change(ctx context.Context, work func(accountTx) error) error
}
type accountTx interface {
	version() (int64, bool, error)
	close() error
	accounts() ([]*account, error)
	byID(id int) (*account, error)
	byLogin(login string) (*account, error)
	save(*account) error
	drop(id int) error
	start(session) error
	touch(hash string, at time.Time) error
	sessions(account int) ([]session, error)
	// end removes the sessions of an account, or only one of them, or all but
	// one.
	end(account int, only, but string) error
	link(invitation) error
	linked(hash string, now time.Time) (*account, error)
	links() (map[int]time.Time, error)
	unlink(account int) error
	try(try) error
	tries(login, address string, since time.Time) ([]try, error)
	forget(login, address string) error
	note(accountNote) error
	notes(account, before, limit int) ([]accountNote, error)
	prune(now time.Time) error
	// second are the roles that need a passkey as well.
	second() ([]string, error)
	setSecond([]string) error
	signOn() (*signOn, error)
	setSignOn(*signOn) error
	directory() (*directory, error)
	setDirectory(*directory) error
	pend(pending) error
	pending(hash string, now time.Time) (*pending, error)
	pendings(address string) (int, error)
	settle(hash string) error
}

// accountTables keeps them in PostgreSQL, next to the records.
// Those of customers have a word of their own instead of access.
type accountTables struct {
	db   *database
	word string
}

func (s *accountTables) sql(q string) string {
	if s.word != "" {
		q = strings.NewReplacer("access_", s.word+"_", "sign-ins", "sign-ins from outside").Replace(q)
	}
	return strings.ReplaceAll(q, "@", s.db.schema)
}
func (s *accountTables) exists(ctx context.Context) (found bool, e error) {
	e = s.db.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", s.sql("@access_account")).Scan(&found)
	if e == nil && found {
		e = s.db.QueryRowContext(ctx, s.sql("SELECT EXISTS(SELECT FROM @access_account)")).Scan(&found)
	}
	return found, e
}

const accountDDL = `
 CREATE TABLE IF NOT EXISTS @access_control(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),version bigint NOT NULL DEFAULT 1,closed boolean NOT NULL DEFAULT false);
 INSERT INTO @access_control(singleton) VALUES(true) ON CONFLICT DO NOTHING;
 CREATE TABLE IF NOT EXISTS @access_account(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,login text NOT NULL UNIQUE,body jsonb NOT NULL);
 CREATE TABLE IF NOT EXISTS @access_session(hash text PRIMARY KEY,account bigint NOT NULL REFERENCES @access_account ON DELETE CASCADE,started timestamptz NOT NULL,seen timestamptz NOT NULL,address text NOT NULL,device text NOT NULL);
 CREATE INDEX IF NOT EXISTS access_session_account ON @access_session(account);
 CREATE TABLE IF NOT EXISTS @access_link(hash text PRIMARY KEY,account bigint NOT NULL REFERENCES @access_account ON DELETE CASCADE,expires timestamptz NOT NULL);
 CREATE TABLE IF NOT EXISTS @access_try(login text NOT NULL,address text NOT NULL,known boolean NOT NULL,at timestamptz NOT NULL);
 CREATE INDEX IF NOT EXISTS access_try_login ON @access_try(login,at);
 CREATE INDEX IF NOT EXISTS access_try_address ON @access_try(address,at);
 CREATE TABLE IF NOT EXISTS @access_log(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,at timestamptz NOT NULL,account bigint NOT NULL,body jsonb NOT NULL);
 CREATE INDEX IF NOT EXISTS access_log_account ON @access_log(account,id);
 CREATE INDEX IF NOT EXISTS access_log_at ON @access_log(at);
 ALTER TABLE @access_control ADD COLUMN IF NOT EXISTS second jsonb NOT NULL DEFAULT '[]';
 CREATE TABLE IF NOT EXISTS @access_pending(hash text PRIMARY KEY,kind text NOT NULL,account bigint REFERENCES @access_account ON DELETE CASCADE,address text NOT NULL,expires timestamptz NOT NULL);
 ALTER TABLE @access_pending ADD COLUMN IF NOT EXISTS body text NOT NULL DEFAULT '';
 CREATE INDEX IF NOT EXISTS access_pending_address ON @access_pending(address);
 CREATE INDEX IF NOT EXISTS access_pending_account ON @access_pending(account);
 ALTER TABLE @access_control ADD COLUMN IF NOT EXISTS provider jsonb;
 ALTER TABLE @access_control ADD COLUMN IF NOT EXISTS directory jsonb;
 CREATE OR REPLACE FUNCTION @keep_access_log() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
  IF TG_OP='DELETE' THEN IF OLD.at < now()-interval '395 days' THEN RETURN OLD; END IF; END IF;
  RAISE EXCEPTION 'the log of sign-ins cannot be changed';
 END $$;
 CREATE OR REPLACE TRIGGER keep_access_log BEFORE UPDATE OR DELETE ON @access_log FOR EACH ROW EXECUTE FUNCTION @keep_access_log();
 CREATE OR REPLACE TRIGGER keep_access_log_whole BEFORE TRUNCATE ON @access_log FOR EACH STATEMENT EXECUTE FUNCTION @keep_access_log();`

func (s *accountTables) prepare(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", s.db.schema+cmpOr(s.word, "access")); e != nil {
		return e
	}
	// A server whose database user may not make tables starts as well, once
	// they are there.
	ready := false
	if e = tx.QueryRowContext(ctx, "SELECT to_regclass($2) IS NOT NULL AND (SELECT count(*)=2 FROM pg_attribute WHERE attrelid=to_regclass($1) AND attname IN ('provider','directory') AND NOT attisdropped)", s.sql("@access_control"), s.sql("@access_pending")).Scan(&ready); e != nil || ready {
		return e
	}
	if _, e = tx.ExecContext(ctx, s.sql(accountDDL)); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *accountTables) status(ctx context.Context, hash string) (version int64, closed bool, found *session, e error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var account sql.NullInt64
	var started, seen sql.NullTime
	var address, device sql.NullString
	e = s.db.QueryRowContext(ctx, s.sql("SELECT c.version,c.closed,s.account,s.started,s.seen,s.address,s.device FROM @access_control c LEFT JOIN @access_session s ON s.hash=$1"), hash).Scan(&version, &closed, &account, &started, &seen, &address, &device)
	if e == nil && account.Valid {
		found = &session{hash, int(account.Int64), started.Time.UTC(), seen.Time.UTC(), address.String, device.String}
	}
	return version, closed, found, e
}
func (s *accountTables) change(ctx context.Context, work func(accountTx) error) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, s.sql("SELECT FROM @access_control FOR UPDATE")); e != nil {
		return e
	}
	if e = work(&accountRows{ctx, tx, s}); e != nil {
		return e
	}
	return tx.Commit()
}

type accountRows struct {
	ctx context.Context
	tx  *sql.Tx
	s   *accountTables
}

func (t *accountRows) run(q string, args ...any) error {
	_, e := t.tx.ExecContext(t.ctx, t.s.sql(q), args...)
	return e
}
func (t *accountRows) changed() error { return t.run("UPDATE @access_control SET version=version+1") }
func (t *accountRows) version() (v int64, closed bool, e error) {
	e = t.tx.QueryRowContext(t.ctx, t.s.sql("SELECT version,closed FROM @access_control")).Scan(&v, &closed)
	return
}
func (t *accountRows) close() error { return t.run("UPDATE @access_control SET closed=true") }
func (t *accountRows) read(where string, args ...any) (out []*account, e error) {
	rows, e := t.tx.QueryContext(t.ctx, t.s.sql("SELECT id,login,body FROM @access_account "+where), args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		x := &account{}
		var body []byte
		if e = rows.Scan(&x.ID, &x.Login, &body); e == nil {
			e = json.Unmarshal(body, x)
		}
		if e != nil {
			return nil, e
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
func (t *accountRows) first(where string, arg any) (*account, error) {
	x, e := t.read(where, arg)
	if e != nil || len(x) == 0 {
		return nil, e
	}
	return x[0], nil
}
func (t *accountRows) accounts() ([]*account, error)      { return t.read("ORDER BY id") }
func (t *accountRows) byID(id int) (*account, error)      { return t.first("WHERE id=$1", id) }
func (t *accountRows) byLogin(s string) (*account, error) { return t.first("WHERE login=$1", s) }
func (t *accountRows) save(x *account) error {
	body, e := json.Marshal(x)
	if e != nil {
		return e
	}
	if x.ID == 0 {
		e = t.tx.QueryRowContext(t.ctx, t.s.sql("INSERT INTO @access_account(login,body) VALUES($1,$2) RETURNING id"), x.Login, string(body)).Scan(&x.ID)
	} else {
		e = t.run("UPDATE @access_account SET body=$2,login=$3 WHERE id=$1", x.ID, string(body), x.Login)
	}
	if e != nil {
		return e
	}
	return t.changed()
}
func (t *accountRows) drop(id int) error {
	if e := t.run("DELETE FROM @access_account WHERE id=$1", id); e != nil {
		return e
	}
	return t.changed()
}
func (t *accountRows) start(x session) error {
	if e := t.run("INSERT INTO @access_session(hash,account,started,seen,address,device) VALUES($1,$2,$3,$4,$5,$6)", x.Hash, x.Account, x.Started, x.Seen, x.Address, x.Device); e != nil {
		return e
	}
	return t.run("DELETE FROM @access_session WHERE account=$1 AND hash<>$3 AND hash NOT IN (SELECT hash FROM @access_session WHERE account=$1 ORDER BY seen DESC LIMIT $2)", x.Account, mostSessions, x.Hash)
}
func (t *accountRows) touch(hash string, at time.Time) error {
	return t.run("UPDATE @access_session SET seen=$2 WHERE hash=$1", hash, at)
}
func (t *accountRows) sessions(id int) (out []session, e error) {
	rows, e := t.tx.QueryContext(t.ctx, t.s.sql("SELECT hash,account,started,seen,address,device FROM @access_session WHERE account=$1 ORDER BY seen DESC"), id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var x session
		if e = rows.Scan(&x.Hash, &x.Account, &x.Started, &x.Seen, &x.Address, &x.Device); e != nil {
			return nil, e
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
func (t *accountRows) end(id int, only, but string) error {
	// What was started before everything ended does not go on after it.
	if only == "" {
		if e := t.run("DELETE FROM @access_pending WHERE account=$1", id); e != nil {
			return e
		}
	}
	return t.run("DELETE FROM @access_session WHERE account=$1 AND ($2='' OR hash=$2) AND hash<>$3", id, only, but)
}
func (t *accountRows) link(x invitation) error {
	return t.run("INSERT INTO @access_link(hash,account,expires) VALUES($1,$2,$3)", x.Hash, x.Account, x.Expires)
}
func (t *accountRows) linked(hash string, now time.Time) (*account, error) {
	var id int
	e := t.tx.QueryRowContext(t.ctx, t.s.sql("SELECT account FROM @access_link WHERE hash=$1 AND expires>$2"), hash, now).Scan(&id)
	if errors.Is(e, sql.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	x, e := t.byID(id)
	if x != nil && x.Stopped {
		x = nil
	}
	return x, e
}
func (t *accountRows) links() (map[int]time.Time, error) {
	rows, e := t.tx.QueryContext(t.ctx, t.s.sql("SELECT account,expires FROM @access_link"))
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := map[int]time.Time{}
	for rows.Next() {
		var id int
		var at time.Time
		if e = rows.Scan(&id, &at); e != nil {
			return nil, e
		}
		out[id] = at.UTC()
	}
	return out, rows.Err()
}
func (t *accountRows) unlink(id int) error {
	return t.run("DELETE FROM @access_link WHERE account=$1", id)
}
func (t *accountRows) try(x try) error {
	return t.run("INSERT INTO @access_try(login,address,known,at) VALUES($1,$2,$3,$4)", x.Login, x.Address, x.Known, x.At)
}
func (t *accountRows) tries(login, address string, since time.Time) (out []try, e error) {
	rows, e := t.tx.QueryContext(t.ctx, t.s.sql("SELECT login,address,known,at FROM @access_try WHERE (login=$1 OR address=$2) AND at>$3 ORDER BY at DESC LIMIT 1000"), login, address, since)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var x try
		if e = rows.Scan(&x.Login, &x.Address, &x.Known, &x.At); e != nil {
			return nil, e
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
func (t *accountRows) forget(login, address string) error {
	return t.run("DELETE FROM @access_try WHERE login=$1 AND ($2='' OR address=$2)", login, address)
}
func (t *accountRows) note(x accountNote) error {
	body, e := json.Marshal(x)
	if e != nil {
		return e
	}
	return t.run("INSERT INTO @access_log(at,account,body) VALUES($1,$2,$3)", x.At, x.Account, string(body))
}
func (t *accountRows) notes(id, before, limit int) (out []accountNote, e error) {
	rows, e := t.tx.QueryContext(t.ctx, t.s.sql("SELECT id,body FROM @access_log WHERE ($1=0 OR account=$1) AND ($2=0 OR id<$2) ORDER BY id DESC LIMIT $3"), id, before, limit)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var x accountNote
		var body []byte
		if e = rows.Scan(&x.ID, &body); e == nil {
			e = json.Unmarshal(body, &x)
		}
		if e != nil {
			return nil, e
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
func (t *accountRows) prune(now time.Time) error {
	for q, at := range map[string]time.Time{
		"DELETE FROM @access_session WHERE seen<$1":    now.Add(-sessionIdle),
		"DELETE FROM @access_link WHERE expires<$1":    now.Add(-sessionLife),
		"DELETE FROM @access_pending WHERE expires<$1": now,
		"DELETE FROM @access_try WHERE at<$1":          now.Add(-24 * time.Hour),
		"DELETE FROM @access_log WHERE at<$1":          now.Add(-keepNotes),
	} {
		if e := t.run(q, at); e != nil {
			return e
		}
	}
	return nil
}

func (t *accountRows) second() (out []string, e error) {
	var b []byte
	if e = t.tx.QueryRowContext(t.ctx, t.s.sql("SELECT second FROM @access_control")).Scan(&b); e == nil {
		e = json.Unmarshal(b, &out)
	}
	return out, e
}
func (t *accountRows) setSecond(roles []string) error {
	b, e := json.Marshal(append([]string{}, roles...))
	if e != nil {
		return e
	}
	return t.run("UPDATE @access_control SET second=$1,version=version+1", string(b))
}
func (t *accountRows) signOn() (*signOn, error) {
	var b []byte
	if e := t.tx.QueryRowContext(t.ctx, t.s.sql("SELECT provider FROM @access_control")).Scan(&b); e != nil || b == nil {
		return nil, e
	}
	on := &signOn{}
	return on, json.Unmarshal(b, on)
}
func (t *accountRows) setSignOn(on *signOn) error {
	if on == nil {
		return t.run("UPDATE @access_control SET provider=NULL,version=version+1")
	}
	return t.run("UPDATE @access_control SET provider=$1,version=version+1", string(encode(on)))
}
func (t *accountRows) directory() (*directory, error) {
	var b []byte
	if e := t.tx.QueryRowContext(t.ctx, t.s.sql("SELECT directory FROM @access_control")).Scan(&b); e != nil || b == nil {
		return nil, e
	}
	d := &directory{}
	return d, json.Unmarshal(b, d)
}
func (t *accountRows) setDirectory(d *directory) error {
	if d == nil {
		return t.run("UPDATE @access_control SET directory=NULL,version=version+1")
	}
	return t.run("UPDATE @access_control SET directory=$1,version=version+1", string(encode(d)))
}
func (t *accountRows) pend(x pending) error {
	return t.run("INSERT INTO @access_pending(hash,kind,account,address,expires,body) VALUES($1,$2,nullif($3::bigint,0),$4,$5,$6)", x.Hash, x.Kind, x.Account, x.Address, x.Expires, x.Body)
}
func (t *accountRows) pending(hash string, now time.Time) (*pending, error) {
	x := pending{Hash: hash}
	e := t.tx.QueryRowContext(t.ctx, t.s.sql("SELECT kind,coalesce(account,0),address,expires,body FROM @access_pending WHERE hash=$1 AND expires>$2"), hash, now).Scan(&x.Kind, &x.Account, &x.Address, &x.Expires, &x.Body)
	if errors.Is(e, sql.ErrNoRows) {
		return nil, nil
	}
	return &x, e
}
func (t *accountRows) pendings(address string) (n int, e error) {
	e = t.tx.QueryRowContext(t.ctx, t.s.sql("SELECT count(*) FROM @access_pending WHERE address=$1"), address).Scan(&n)
	return n, e
}
func (t *accountRows) settle(hash string) error {
	return t.run("DELETE FROM @access_pending WHERE hash=$1", hash)
}

// accountFile keeps them in a file next to the records, for one process and a
// few people. Without a path it only keeps them in memory.
type accountFile struct {
	path string
	mu   sync.Mutex
	read struct {
		at   time.Time
		size int64
	}
	data accountData
}
type accountData struct {
	Version  int64         `json:"version"`
	Closed   bool          `json:"closed"`
	Next     int           `json:"next"`
	Accounts []fileAccount `json:"accounts"`
	Sessions []session     `json:"sessions"`
	Links    []invitation  `json:"links"`
	Tries    []try         `json:"tries"`
	Log      []accountNote `json:"log"`
	Logged   int           `json:"logged"`
	Second   []string      `json:"second,omitempty"`
	Pending  []pending     `json:"pending,omitempty"`
	Provider *signOn       `json:"provider,omitempty"`
	// Directory is what keeps the people up to date.
	Directory *directory `json:"directory,omitempty"`
}
type fileAccount struct {
	ID    int     `json:"id"`
	Login string  `json:"login"`
	Body  account `json:"body"`
}

func (a *Engine) accountPath() string { return a.besideFile("access.json") }
func (a *Engine) besideFile(name string) string {
	if a.opt.File == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.opt.File), name)
}
func (f *accountFile) exists() bool {
	if f.path == "" {
		return false
	}
	_, e := os.Stat(f.path)
	return !os.IsNotExist(e)
}

// load reads the file again when another program, such as the command that
// makes a link, wrote it.
func (f *accountFile) load() error {
	if f.data.Version == 0 {
		f.data = accountData{Version: 1, Next: 1}
	}
	if f.path == "" {
		return nil
	}
	info, e := os.Stat(f.path)
	if os.IsNotExist(e) && f.read.at.IsZero() {
		return nil
	}
	if e != nil {
		return e
	}
	if info.ModTime().Equal(f.read.at) && info.Size() == f.read.size {
		return nil
	}
	b, e := os.ReadFile(f.path)
	if e != nil {
		return e
	}
	var data accountData
	if e = json.Unmarshal(b, &data); e != nil || data.Version < 1 {
		return errors.New("the file with the accounts is damaged")
	}
	f.data, f.read.at, f.read.size = data, info.ModTime(), info.Size()
	return nil
}
func (f *accountFile) status(_ context.Context, hash string) (int64, bool, *session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := f.load(); e != nil {
		return 0, false, nil, e
	}
	for _, x := range f.data.Sessions {
		if hash != "" && x.Hash == hash {
			return f.data.Version, f.data.Closed, &x, nil
		}
	}
	return f.data.Version, f.data.Closed, nil, nil
}
func (f *accountFile) change(_ context.Context, work func(accountTx) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := f.load(); e != nil {
		return e
	}
	t := &accountPage{data: f.data}
	d := &t.data
	d.Accounts, d.Sessions, d.Links, d.Tries, d.Log = slices.Clone(d.Accounts), slices.Clone(d.Sessions), slices.Clone(d.Links), slices.Clone(d.Tries), slices.Clone(d.Log)
	d.Pending = slices.Clone(d.Pending)
	if e := work(t); e != nil {
		return e
	}
	if !t.wrote {
		return nil
	}
	if f.path != "" {
		b, e := json.Marshal(t.data)
		if e != nil {
			return e
		}
		if e = os.MkdirAll(filepath.Dir(f.path), 0700); e != nil {
			return e
		}
		if e = writePrivate(f.path, b); e != nil {
			return e
		}
		info, e := os.Stat(f.path)
		if e != nil {
			return e
		}
		f.read.at, f.read.size = info.ModTime(), info.Size()
	}
	f.data = t.data
	return nil
}

type accountPage struct {
	data  accountData
	wrote bool
}

func (t *accountPage) version() (int64, bool, error) { return t.data.Version, t.data.Closed, nil }
func (t *accountPage) close() error                  { t.data.Closed, t.wrote = true, true; return nil }
func (x fileAccount) copy() *account {
	y := x.Body
	y.ID, y.Login, y.Team, y.Places, y.Passkeys = x.ID, x.Login, slices.Clone(y.Team), slices.Clone(y.Places), slices.Clone(y.Passkeys)
	if y.Listed != nil {
		l := *y.Listed
		y.Listed = &l
	}
	return &y
}
func (t *accountPage) accounts() (out []*account, _ error) {
	for _, x := range t.data.Accounts {
		out = append(out, x.copy())
	}
	return out, nil
}
func (t *accountPage) byID(id int) (*account, error) {
	for _, x := range t.data.Accounts {
		if x.ID == id {
			return x.copy(), nil
		}
	}
	return nil, nil
}
func (t *accountPage) byLogin(login string) (*account, error) {
	for _, x := range t.data.Accounts {
		if x.Login == login {
			return x.copy(), nil
		}
	}
	return nil, nil
}
func (t *accountPage) save(x *account) error {
	t.wrote = true
	t.data.Version++
	if x.ID == 0 {
		x.ID = t.data.Next
		t.data.Next++
		t.data.Accounts = append(t.data.Accounts, fileAccount{x.ID, x.Login, *x})
		return nil
	}
	for i := range t.data.Accounts {
		if t.data.Accounts[i].ID == x.ID {
			t.data.Accounts[i].Login, t.data.Accounts[i].Body = x.Login, *x
		}
	}
	return nil
}
func (t *accountPage) drop(id int) error {
	t.wrote = true
	t.data.Version++
	t.data.Accounts = slices.DeleteFunc(t.data.Accounts, func(x fileAccount) bool { return x.ID == id })
	t.unlink(id)
	return t.end(id, "", "")
}
func (t *accountPage) start(x session) error {
	t.wrote = true
	t.data.Sessions = append(t.data.Sessions, x)
	mine, _ := t.sessions(x.Account)
	for _, y := range mine[min(len(mine), mostSessions):] {
		if y.Hash != x.Hash {
			t.end(x.Account, y.Hash, "")
		}
	}
	return nil
}
func (t *accountPage) touch(hash string, at time.Time) error {
	for i := range t.data.Sessions {
		if t.data.Sessions[i].Hash == hash {
			t.data.Sessions[i].Seen, t.wrote = at, true
		}
	}
	return nil
}
func (t *accountPage) sessions(id int) (out []session, _ error) {
	for _, x := range t.data.Sessions {
		if x.Account == id {
			out = append(out, x)
		}
	}
	slices.SortStableFunc(out, func(x, y session) int { return y.Seen.Compare(x.Seen) })
	return out, nil
}
func (t *accountPage) end(id int, only, but string) error {
	t.wrote = true
	if only == "" {
		t.data.Pending = slices.DeleteFunc(t.data.Pending, func(x pending) bool { return x.Account == id })
	}
	t.data.Sessions = slices.DeleteFunc(t.data.Sessions, func(x session) bool {
		return x.Account == id && (only == "" || x.Hash == only) && x.Hash != but
	})
	return nil
}
func (t *accountPage) link(x invitation) error {
	t.wrote = true
	t.data.Links = append(t.data.Links, x)
	return nil
}
func (t *accountPage) linked(hash string, now time.Time) (*account, error) {
	for _, x := range t.data.Links {
		if x.Hash == hash && x.Expires.After(now) {
			y, _ := t.byID(x.Account)
			if y != nil && y.Stopped {
				return nil, nil
			}
			return y, nil
		}
	}
	return nil, nil
}
func (t *accountPage) links() (map[int]time.Time, error) {
	out := map[int]time.Time{}
	for _, x := range t.data.Links {
		out[x.Account] = x.Expires
	}
	return out, nil
}
func (t *accountPage) unlink(id int) error {
	t.wrote = true
	t.data.Links = slices.DeleteFunc(t.data.Links, func(x invitation) bool { return x.Account == id })
	return nil
}
func (t *accountPage) try(x try) error {
	t.wrote = true
	t.data.Tries = append(t.data.Tries, x)
	return nil
}
func (t *accountPage) tries(login, address string, since time.Time) (out []try, _ error) {
	for _, x := range t.data.Tries {
		if (x.Login == login || x.Address == address) && x.At.After(since) {
			out = append(out, x)
		}
	}
	return out, nil
}
func (t *accountPage) forget(login, address string) error {
	t.wrote = true
	t.data.Tries = slices.DeleteFunc(t.data.Tries, func(x try) bool { return x.Login == login && (address == "" || x.Address == address) })
	return nil
}
func (t *accountPage) note(x accountNote) error {
	t.wrote = true
	t.data.Logged++
	x.ID = t.data.Logged
	t.data.Log = append(t.data.Log, x)
	// A file is for a few people. PostgreSQL keeps everything.
	t.data.Log = t.data.Log[max(0, len(t.data.Log)-5000):]
	return nil
}
func (t *accountPage) notes(id, before, limit int) (out []accountNote, _ error) {
	first := t.data.Logged - len(t.data.Log) + 1
	for i := len(t.data.Log) - 1; i >= 0 && len(out) < limit; i-- {
		x := t.data.Log[i]
		x.ID = first + i
		if (id == 0 || x.Account == id) && (before == 0 || x.ID < before) {
			out = append(out, x)
		}
	}
	return out, nil
}
func (t *accountPage) prune(now time.Time) error {
	d := &t.data
	d.Sessions = slices.DeleteFunc(d.Sessions, func(x session) bool { return now.Sub(x.Seen) > sessionIdle })
	d.Pending = slices.DeleteFunc(d.Pending, func(x pending) bool { return x.Expires.Before(now) })
	d.Links = slices.DeleteFunc(d.Links, func(x invitation) bool { return now.Sub(x.Expires) > sessionLife })
	d.Tries = slices.DeleteFunc(d.Tries, func(x try) bool { return now.Sub(x.At) > 24*time.Hour })
	d.Log = slices.DeleteFunc(d.Log, func(x accountNote) bool { return now.Sub(x.At) > keepNotes })
	t.wrote = true
	return nil
}
func (t *accountPage) second() ([]string, error) { return slices.Clone(t.data.Second), nil }
func (t *accountPage) setSecond(roles []string) error {
	t.wrote = true
	t.data.Version++
	t.data.Second = slices.Clone(roles)
	return nil
}
func (t *accountPage) signOn() (*signOn, error) {
	if t.data.Provider == nil {
		return nil, nil
	}
	on := *t.data.Provider
	return &on, nil
}
func (t *accountPage) setSignOn(on *signOn) error {
	t.wrote = true
	t.data.Version++
	t.data.Provider = on
	return nil
}
func (t *accountPage) directory() (*directory, error) {
	if t.data.Directory == nil {
		return nil, nil
	}
	d := *t.data.Directory
	d.Groups = slices.Clone(d.Groups)
	return &d, nil
}
func (t *accountPage) setDirectory(d *directory) error {
	t.wrote = true
	t.data.Version++
	t.data.Directory = d
	return nil
}
func (t *accountPage) pend(x pending) error {
	t.wrote = true
	t.data.Pending = append(t.data.Pending, x)
	return nil
}
func (t *accountPage) pending(hash string, now time.Time) (*pending, error) {
	for _, x := range t.data.Pending {
		if x.Hash == hash && x.Expires.After(now) {
			return &x, nil
		}
	}
	return nil, nil
}
func (t *accountPage) pendings(address string) (n int, _ error) {
	for _, x := range t.data.Pending {
		if x.Address == address {
			n++
		}
	}
	return n, nil
}
func (t *accountPage) settle(hash string) error {
	t.wrote = true
	t.data.Pending = slices.DeleteFunc(t.data.Pending, func(x pending) bool { return x.Hash == hash })
	return nil
}
