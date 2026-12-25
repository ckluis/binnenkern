package binnenkern

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// The read service keeps only catalog metadata. Validate credential references
// by primary key on startup and catalog change, without loading business rows.
func (a *Engine) readerModel(ctx context.Context, tx *sql.Tx) error {
	var tenant string
	if err := tx.QueryRowContext(ctx, "SELECT tenant FROM "+a.db.schema+"runtime_version WHERE singleton AND version=3").Scan(&tenant); err != nil {
		return err
	}
	if tenant != a.opt.Tenant {
		return fmt.Errorf("tenant mismatch")
	}
	if err := a.checkModel(); err != nil {
		return err
	}
	if err := a.resolveKey(ctx, tx); err != nil {
		return err
	}
	if err := a.verifyColumns(ctx, tx); err != nil {
		return err
	}
	a.state.Rows = map[string][]Row{}
	defer func() { a.state = State{} }()
	require := func(route string, id int) error {
		res := a.resource(route)
		if res == nil {
			return missing
		}
		if a.state.find(route, id) != nil {
			return nil
		}
		var ok bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM "+a.db.schema+q(res.Table)+" WHERE "+q(res.prefix()+"_id")+"=$1)", id).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return missing
		}
		a.state.Rows[route] = append(a.state.Rows[route], Row{"id": float64(id)})
		return nil
	}
	for _, user := range a.opt.Identities {
		if user.Role == "delivery" {
			continue
		}
		for _, id := range append([]int{user.User}, user.Team...) {
			if err := require(a.config.IdentityResource, id); err != nil {
				return err
			}
		}
		for route, ids := range user.Grants {
			for _, id := range ids {
				if err := require(route, id); err != nil {
					return err
				}
			}
		}
	}
	return a.checkDefinitions()
}
func (a *Engine) openReader() error {
	if a.version == 0 || a.opt.InitDatabase || a.opt.Adopt || a.opt.CheckOnly || a.opt.Password == "" && len(a.opt.Identities) == 0 {
		return fmt.Errorf("read API requires an initialized PostgreSQL catalog, credentials and server mode")
	}
	db, err := sql.Open("pgx", a.opt.DatabaseURL)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(12)
	db.SetMaxIdleConns(12)
	db.SetConnMaxIdleTime(time.Minute)
	a.db = &database{DB: db, schema: q("bk_"+a.storeName()) + "."}
	a.actor = Identity{User: a.config.DefaultUser, Role: "admin"}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return a.readerModel(ctx, tx)
}
func (a *Engine) readRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		w.Header().Set("Allow", "GET")
		http.Error(w, "read only", 405)
		return
	}
	a.mu.RLock()
	auditID, _, authenticated := a.authenticate(r)
	logEngine := &Engine{db: a.db, model: a.model}
	a.mu.RUnlock()
	if authenticated && logEngine.access(r, auditID) != nil {
		http.Error(w, "audit unavailable", 503)
		return
	}
	ctx := r.Context()
	fail := func() { http.Error(w, "catalog unavailable", 503) }
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		fail()
		return
	}
	defer tx.Rollback()
	a.mu.RLock()
	key := a.storeName()
	b := &Engine{db: a.db, config: a.config, model: a.model, opt: a.opt, actor: a.actor, version: a.version}
	a.mu.RUnlock()
	if err = b.resolveKey(ctx, tx); err != nil {
		fail()
		return
	}
	var active int64
	if err = tx.QueryRowContext(ctx, "SELECT app_active FROM kern.application_app WHERE app_key=$1", key).Scan(&active); err != nil {
		fail()
		return
	}
	if active != b.version {
		s, e := readVersion(ctx, tx, key, active)
		if e != nil || storeName(s.Config.Name, a.opt.Company) != key {
			fail()
			return
		}
		b.config, b.model, b.version = s.Config, s.Model, active
		if b.readerModel(ctx, tx) != nil {
			fail()
			return
		}
		a.mu.Lock()
		if active > a.version {
			a.config, a.model, a.version = b.config, b.model, b.version
		}
		a.mu.Unlock()
	}
	who, reader, ok := b.authenticate(r)
	if !ok {
		w.Header().Set("WWW-Authenticate", `Basic realm="Binnenkern"`)
		http.Error(w, "Sign in required", 401)
		return
	}
	if who.Automation != nil || who.Role == "delivery" {
		result(w, nil, forbidden)
		return
	}
	if who.Role != "" {
		who.Preferences = b.preferences(who, asks(r))
		b = b.as(who)
		w.Header().Set("Content-Language", b.execution().Language)
		if r.URL.Path == "/api/context" {
			reply(w, b.execution())
			return
		}
	}
	b.readTx = tx
	w.Header().Set("X-Catalog-Version", fmt.Sprint(active))
	if r.URL.Path == "/api/contract" {
		reply(w, b.catalog(!reader))
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 2 || len(parts) > 3 || parts[0] != "api" || b.resource(parts[1]) == nil {
		http.NotFound(w, r)
		return
	}
	id := 0
	if len(parts) == 3 {
		id = parseID(parts[2])
		if id < 1 {
			http.NotFound(w, r)
			return
		}
	}
	b.collectionHTTP(w, r, *b.resource(parts[1]), id, !reader)
}
