package binnenkern

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Trusted host configuration binds one non-admin principal to one action.
// Caller-supplied model labels can never earn production rights.
type Automation struct{ Name, Action, Model, Harness string }

func (a *Engine) validAgent(id Identity) bool {
	g := id.Automation
	d, ok := a.config.Evaluations[g.Action]
	return ok && a.config.Actions[g.Action].Extension == nil && len(d.Scenarios) > 0 && d.MinSamples > 0 && a.opt.Release != "" && a.opt.DatabaseURL != "" && a.opt.Tenant != "" && ident.MatchString(g.Name) && releaseLabel.MatchString(g.Model) && releaseLabel.MatchString(g.Harness) && id.Role != "admin" && id.Role != "delivery" && slices.Contains(a.config.Policies[id.Role].Actions, g.Action)
}
func (o *Outcome) identify(g Automation) { o.Agent = g.Name; o.Model = g.Model; o.Harness = g.Harness }
func (a *Engine) binding(g Automation) string {
	for _, id := range a.opt.Identities {
		if id.Automation != nil && id.Automation.Name == g.Name {
			id.Secret = ""
			return fmt.Sprintf("%x", sha256.Sum256(encode([]any{a.opt.Tenant, a.config.Name, id, a.releaseName()})))
		}
	}
	return ""
}

//go:embed evaluation.sql
var evaluationViews string

func (a *Engine) evaluationDDL(ctx context.Context, tx *sql.Tx) error {
	if a.version > 0 {
		var installed bool
		if err := tx.QueryRowContext(ctx, "SELECT to_regclass('kern.evaluation_evl') IS NOT NULL AND to_regclass('kern.criterion_crt') IS NOT NULL AND to_regclass('kern.translation_trn') IS NOT NULL").Scan(&installed); err != nil {
			return err
		}
		if !installed {
			if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(22200481)"); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, evaluationViews); err != nil {
				return err
			}
		}
	}
	_, err := tx.ExecContext(ctx, strings.ReplaceAll(`
 CREATE TABLE IF NOT EXISTS @eval_control(singleton boolean primary key check(singleton),keep_days int not null default 30 check(keep_days between 1 and 365));
 INSERT INTO @eval_control(singleton) VALUES(true) ON CONFLICT DO NOTHING;
 CREATE TABLE IF NOT EXISTS @evaluation_run(
 id bigserial primary key, recorded timestamptz not null default clock_timestamp(),expires timestamptz not null,
 binding text not null, action text not null, source text not null, scenario text not null, release text not null,
 revision bigint not null, catalog bigint not null, pass boolean not null,critical boolean not null,
 evidence jsonb not null, graded boolean not null default false);
 CREATE INDEX IF NOT EXISTS eval_pending ON @evaluation_run(id) WHERE NOT graded;
 CREATE INDEX IF NOT EXISTS eval_cohort ON @evaluation_run(binding,source,id);
 CREATE INDEX IF NOT EXISTS eval_recorded ON @evaluation_run(recorded);
 CREATE INDEX IF NOT EXISTS eval_expiry ON @evaluation_run(expires);
 CREATE TABLE IF NOT EXISTS @evaluation_result(run bigint references @evaluation_run on delete cascade,criterion text,pass boolean not null,critical boolean not null,primary key(run,criterion));
 CREATE TABLE IF NOT EXISTS @eval_review(run bigint references @evaluation_run on delete cascade,judge text,pass boolean not null,reviewer text not null,primary key(run,judge));
 CREATE TABLE IF NOT EXISTS @eval_baseline(action text primary key,release text not null,through bigint,samples bigint,passed bigint,reviewer text not null);
 CREATE TABLE IF NOT EXISTS @eval_regression(run bigint references @evaluation_run on delete cascade,baseline bigint,primary key(run,baseline));
 CREATE TABLE IF NOT EXISTS @eval_gate(binding text primary key,mode text not null,reset_after bigint not null default 0,baseline bigint not null default 0);
 CREATE TABLE IF NOT EXISTS @eval_decision(id bigserial primary key, recorded timestamptz default clock_timestamp(),binding text,mode text,reviewer text,baseline bigint);
 CREATE TABLE IF NOT EXISTS @eval_approval(binding text,receipt text,reviewer text,expires timestamptz,primary key(binding,receipt));`, "@", a.db.schema))
	return err
}

type verdictStore interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func (a *Engine) outcomeSQL(o *Outcome, binding string) (string, []any) {
	ns := a.db.schema
	return `INSERT INTO ` + ns + `evaluation_run(expires,binding,action,source,scenario,release,revision,catalog,pass,critical,evidence)
 SELECT clock_timestamp()+keep_days*interval '1 day',$1,$2,$3,$4,$5,$6,$7,$8,$9,$10 FROM ` + ns + `eval_control`, []any{binding, o.Action, o.Source, o.Scenario, o.Release, o.Revision, o.Catalog, o.Pass, o.Critical, encode(o)}
}
func (a *Engine) saveOutcome(ctx context.Context, tx *sql.Tx, o *Outcome, binding string) error {
	text, args := a.outcomeSQL(o, binding)
	err := tx.QueryRowContext(ctx, text+" RETURNING id", args...).Scan(&o.ID)
	if err != nil {
		return err
	}
	if o.Critical && binding != "" {
		return a.changeGate(ctx, tx, binding, "suspended", "system", o.ID, 0)
	}
	return nil
}

// Evaluate critical invariants inside the same commit as the business write.
// Index individual verdicts asynchronously, even with diagnostics turned off.
func (a *Engine) indexEvaluations(ctx context.Context) error {
	if a.db == nil {
		return nil
	}
	ns := a.db.schema
	_, e := a.db.ExecContext(ctx, `WITH batch AS (SELECT id FROM `+ns+`evaluation_run WHERE NOT graded ORDER BY id LIMIT 250 FOR UPDATE SKIP LOCKED),
 work AS (UPDATE `+ns+`evaluation_run SET graded=true FROM batch WHERE evaluation_run.id=batch.id RETURNING evaluation_run.*),
 results AS (INSERT INTO `+ns+`evaluation_result SELECT id,v->>'Name',(v->>'Pass')::boolean,(v->>'Critical')::boolean FROM work CROSS JOIN LATERAL jsonb_array_elements(evidence->'Results') v)
 INSERT INTO `+ns+`eval_regression
 SELECT r.id,b.through FROM work r JOIN `+ns+`eval_baseline b USING(action)
 WHERE r.source='live' AND r.id>b.through AND NOT r.pass AND `+a.retained()+` ON CONFLICT DO NOTHING`)
	if e != nil {
		return e
	}
	_, e = a.db.ExecContext(ctx, "DELETE FROM "+ns+"eval_approval WHERE expires<=now()")
	if e != nil {
		return e
	}
	_, e = a.db.ExecContext(ctx, `WITH expired AS (
 SELECT id FROM `+ns+`evaluation_run WHERE expires<=now() OR recorded<=now()-(SELECT keep_days FROM `+ns+`eval_control)*interval '1 day'
 LIMIT 1000 FOR UPDATE SKIP LOCKED)
 DELETE FROM `+ns+`evaluation_run r USING expired x WHERE r.id=x.id`)
	return e
}

type Gate struct {
	Mode            string
	Reset, Baseline int64
}

// Serialize changes and commits across server processes, including the first
// decision before there is an eval_gate row to lock.
func (a *Engine) lockedGate(ctx context.Context, tx *sql.Tx, key string) (Gate, error) {
	if key == "" {
		return Gate{}, forbidden
	}
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 91277))", key); err != nil {
		return Gate{}, err
	}
	return a.gate(ctx, tx, key)
}
func (a *Engine) gate(ctx context.Context, db verdictStore, binding string) (Gate, error) {
	var g Gate
	e := db.QueryRowContext(ctx, "SELECT mode,reset_after,baseline FROM "+a.db.schema+"eval_gate WHERE binding=$1", binding).Scan(&g.Mode, &g.Reset, &g.Baseline)
	if e == sql.ErrNoRows {
		return Gate{Mode: "observe"}, nil
	}
	return g, e
}
func (a *Engine) changeGate(ctx context.Context, tx *sql.Tx, key, mode, who string, reset, baseline int64) error {
	ns := a.db.schema
	if _, e := tx.ExecContext(ctx, "DELETE FROM "+ns+"eval_approval WHERE binding=$1", key); e != nil {
		return e
	}
	if _, e := tx.ExecContext(ctx, "INSERT INTO "+ns+"eval_gate VALUES($1,$2,$3,$4) ON CONFLICT(binding) DO UPDATE SET mode=excluded.mode,reset_after=excluded.reset_after,baseline=excluded.baseline", key, mode, reset, baseline); e != nil {
		return e
	}
	_, e := tx.ExecContext(ctx, "INSERT INTO "+ns+"eval_decision(binding,mode,reviewer,baseline) VALUES($1,$2,$3,$4)", key, mode, who, baseline)
	return e
}

var shadowComplete = errors.New("shadow evaluation only")

func (a *Engine) recordOutcome(w *writes, s State) error {
	o := a.score(s)
	if a.machine == nil {
		text, args := a.outcomeSQL(&o, "")
		return w.only(text, args...)
	}
	ctx := w.ctx
	tx, e := w.now()
	if e != nil {
		return e
	}
	key := ""
	if g := a.machine; g != nil {
		if g.Action != o.Action || a.machineReceipt == "" {
			return forbidden
		}
		var paused bool
		if err := tx.QueryRowContext(ctx, "SELECT paused FROM "+a.db.schema+"operator_control FOR SHARE").Scan(&paused); err != nil || paused {
			return forbidden
		}
		key = a.binding(*g)
		gate, e := a.lockedGate(ctx, tx, key)
		if e != nil {
			return e
		}
		switch gate.Mode {
		case "shadow":
			o.Source = "shadow"
			o.Revision = a.state.Revision
			if e = a.saveOutcome(ctx, tx, &o, key); e != nil {
				return e
			}
			if e = tx.Commit(); e != nil {
				return e
			}
			return shadowComplete
		case "assisted":
			if _, e = a.qualified(ctx, tx, *g, gate); e != nil {
				return e
			}
			res, e := tx.ExecContext(ctx, "DELETE FROM "+a.db.schema+"eval_approval WHERE binding=$1 AND receipt=$2 AND expires>statement_timestamp()", key, a.machineReceipt)
			if e != nil {
				return e
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return forbidden
			}
		case "conditional", "autonomous":
			if gate.Mode == "conditional" {
				d := a.config.Actions[o.Action]
				scope := a.config.Evaluations[o.Action].Scope
				if scope == "" || !a.eligible(Action{Resource: d.Resource, Scope: scope}, a.state.find(d.Resource, s.receipt.ID)) {
					return forbidden
				}
			}
			if _, e = a.qualified(ctx, tx, *g, gate); e != nil {
				return e
			}
		default:
			return forbidden
		}
	}
	return a.saveOutcome(ctx, tx, &o, key)
}

func (a *Engine) retained() string {
	return " expires>statement_timestamp() AND recorded>statement_timestamp()-(SELECT keep_days FROM " + a.db.schema + "eval_control)*interval '1 day' "
}
func (a *Engine) qualified(ctx context.Context, tx *sql.Tx, g Automation, gate Gate) (int64, error) {
	d := a.config.Evaluations[g.Action]
	ns := a.db.schema
	var last int64
	for _, scenario := range d.Scenarios {
		var id int64
		var pass bool
		e := tx.QueryRowContext(ctx, "SELECT id,pass AND NOT EXISTS(SELECT 1 FROM "+ns+"eval_review WHERE run=r.id AND NOT pass) FROM "+ns+"evaluation_run r WHERE binding=$1 AND source='trial' AND scenario=$2 AND id>$3 AND "+a.retained()+" ORDER BY id DESC LIMIT 1", a.binding(g), scenario, gate.Reset).Scan(&id, &pass)
		if e != nil || !pass {
			return 0, fmt.Errorf("fresh passing trial required for every scenario")
		}
		last = max(id, last)
	}
	var samples int
	e := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+ns+"evaluation_run WHERE binding=$1 AND source='trial' AND pass AND id>$2 AND "+a.retained(), a.binding(g), gate.Reset).Scan(&samples)
	if e != nil || samples < d.MinSamples {
		return 0, fmt.Errorf("insufficient trial samples")
	}
	return last, nil
}

func (a *Engine) historyOutcomes(ctx context.Context) ([]Outcome, error) {
	if a.db == nil {
		return a.recent, nil
	}
	rows, e := a.db.QueryContext(ctx, "SELECT id,evidence,coalesce((select jsonb_object_agg(judge,pass) from "+a.db.schema+"eval_review where run=r.id),'{}') FROM "+a.db.schema+"evaluation_run r WHERE "+a.retained()+" ORDER BY id DESC LIMIT 100")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []Outcome
	for rows.Next() {
		var id int64
		var raw []byte
		var o Outcome
		var reviews []byte
		if rows.Scan(&id, &raw, &reviews) != nil || json.Unmarshal(raw, &o) != nil || json.Unmarshal(reviews, &o.Reviews) != nil {
			return nil, fmt.Errorf("invalid outcome")
		}
		o.ID = id
		out = append(out, o)
	}
	return out, rows.Err()
}
func (a *Engine) backgroundEvaluations() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return a.indexEvaluations(ctx)
}
