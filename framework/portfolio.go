package binnenkern

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"
)

// The fleet store accepts a closed, typed projection. It has no connection
// strings, identities, replay data, record payloads or access to tenant engines.
type Portfolio struct {
	db  *sql.DB
	age time.Duration
	// kept is used instead of the database by KeptReports.
	mu   sync.Mutex
	kept map[string][]byte
}

//go:embed portfolio.sql
var portfolioDDL string

func OpenPortfolio(ctx context.Context, dsn string, maxAge time.Duration) (*Portfolio, error) {
	if dsn == "" || maxAge < time.Minute || maxAge > 24*time.Hour {
		return nil, fmt.Errorf("invalid portfolio configuration")
	}
	db, e := sql.Open("pgx", dsn)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(4)
	if _, e = db.ExecContext(ctx, portfolioDDL); e != nil {
		db.Close()
		return nil, e
	}
	return &Portfolio{db: db, age: maxAge}, nil
}
func (p *Portfolio) Close() {
	if p.db != nil {
		p.db.Close()
	}
}
func (p *Portfolio) publish(ctx context.Context, v *TenantReport) error {
	if v.Tenant == "" || v.At.IsZero() {
		return forbidden
	}
	if p.db == nil {
		p.keep(v)
		return nil
	}
	tx, e := p.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,337))", v.Tenant); e != nil {
		return e
	}
	var old int64
	var at time.Time
	var app string
	e = tx.QueryRowContext(ctx, "SELECT mrr,observed,app FROM bk_hub.tenant_tnt WHERE tenant=$1", v.Tenant).Scan(&old, &at, &app)
	if e != nil && e != sql.ErrNoRows {
		return e
	}
	if e == nil && app != v.Application {
		return conflict
	}
	if !v.At.After(at) {
		return nil
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO bk_hub.tenant_tnt(tenant,app,observed,mrr,report) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(tenant) DO UPDATE SET observed=excluded.observed,mrr=excluded.mrr,report=excluded.report`, v.Tenant, v.Application, v.At, v.MRR, encode(v))
	if e != nil {
		return e
	}
	if old != v.MRR {
		kind := "expansion"
		switch {
		case old == 0:
			kind = "activation"
		case v.MRR == 0:
			kind = "churn"
		case v.MRR < old:
			kind = "contraction"
		}
		if _, e = tx.ExecContext(ctx, "INSERT INTO bk_hub.movement_mov(tenant,observed,kind,prior,current_cents) VALUES($1,$2,$3,$4,$5)", v.Tenant, v.At, kind, old, v.MRR); e != nil {
			return e
		}
	}
	_, e = tx.ExecContext(ctx, `INSERT INTO bk_hub.daily_day(tenant,day,observed,mrr,failed,samples,misses) VALUES($1,($2::timestamptz AT TIME ZONE 'UTC')::date,$2,$3,$4,$5,$6)
 ON CONFLICT(tenant,day) DO UPDATE SET observed=excluded.observed,mrr=excluded.mrr,failed=excluded.failed,samples=excluded.samples,misses=excluded.misses`, v.Tenant, v.At, v.MRR, v.Failed, v.Trials, v.Misses)
	if e != nil {
		return e
	}
	return tx.Commit()
}
func (p *Portfolio) reports(ctx context.Context, keys []string) (map[string]*TenantReport, error) {
	if p.db == nil {
		return p.keptReports(keys)
	}
	rows, e := p.db.QueryContext(ctx, `SELECT tenant,report,observed<now()-make_interval(secs=>$2) FROM bk_hub.tenant_tnt WHERE tenant=ANY($1)`, keys, p.age.Seconds())
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := map[string]*TenantReport{}
	for rows.Next() {
		var key string
		var raw []byte
		var v TenantReport
		var stale bool
		if rows.Scan(&key, &raw, &stale) != nil || json.Unmarshal(raw, &v) != nil || v.Tenant != key {
			return nil, fmt.Errorf("invalid report")
		}
		v.Stale = stale
		out[key] = &v
	}
	return out, rows.Err()
}

type Movement struct {
	Tenant, Kind   string
	At             time.Time
	Prior, Current int64
}

func (p *Portfolio) movements(ctx context.Context, keys []string) ([]Movement, error) {
	rows, e := p.db.QueryContext(ctx, "SELECT tenant,kind,observed,prior,current_cents FROM bk_hub.movement_mov WHERE tenant=ANY($1) ORDER BY observed DESC LIMIT 30", keys)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []Movement
	for rows.Next() {
		var m Movement
		if e = rows.Scan(&m.Tenant, &m.Kind, &m.At, &m.Prior, &m.Current); e != nil {
			return nil, e
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
func (a *Engine) SendReport(ctx context.Context) error {
	if a.opt.Portfolio == nil || a.db == nil || a.opt.Tenant == "" {
		return forbidden
	}
	c := fleetCall{Tenant: a.opt.Tenant, Op: "report", Counted: true}
	if e := a.operate(ctx, &c); e != nil {
		return e
	}
	return a.opt.Portfolio.publish(ctx, c.Report)
}
func (a *Engine) reportWorker(ctx context.Context, done chan struct{}) {
	defer close(done)
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
		if a.SendReport(bounded) != nil && ctx.Err() == nil {
			log.Printf("Portfolio update unavailable for %s", a.opt.Tenant)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Each day is the last sample per reporting tenant, not a sum of samples.
type FleetDay struct {
	Day                                string
	Reporting, Failed, Misses, Samples int
	MRR                                int64
}

func (p *Portfolio) days(ctx context.Context, keys []string) ([]FleetDay, error) {
	rows, e := p.db.QueryContext(ctx, `SELECT to_char(day,'YYYY-MM-DD'),count(*),sum(failed),sum(misses),sum(samples),sum(mrr)
 FROM bk_hub.daily_day WHERE tenant=ANY($1) AND day>=(now() AT TIME ZONE 'UTC')::date-6 GROUP BY day ORDER BY day DESC`, keys)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []FleetDay
	for rows.Next() {
		var v FleetDay
		if e = rows.Scan(&v.Day, &v.Reporting, &v.Failed, &v.Misses, &v.Samples, &v.MRR); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
