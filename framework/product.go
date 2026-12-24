package binnenkern

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

type Steward struct {
	Domain, Owner, Status string
	Revision              int
}
type Rate struct{ Limit, Cents int }
type Offer struct {
	MonthlyCents int
	Features     map[string]Rate
}
type Subscription struct {
	Offer string
	Until time.Time
}
type actionReceipt struct {
	Name string
	ID   int
}

func (a *Engine) definition(key string) any {
	k, n, _ := strings.Cut(key, ":")
	switch k {
	case "action":
		if v, ok := a.config.Actions[n]; ok {
			return v
		}
	case "report":
		if v, ok := a.config.Reports[n]; ok {
			return v
		}
	case "metric":
		r, m, _ := strings.Cut(n, ".")
		if v, ok := a.config.Reports[r].Metrics[m]; ok {
			return v
		}
	case "field":
		for _, r := range a.model {
			if f := r.field(n); f != nil {
				return *f
			}
		}
	case "workflow":
		if v, ok := a.config.Workflows[n]; ok {
			return v
		}
	}
	return nil
}
func (a *Engine) checkProduct() error {
	if e := a.checkRollouts(); e != nil {
		return e
	}
	for key, b := range a.config.Budgets {
		if a.definition(key) == nil || b.P95MS < 1 || b.P95MS > 3600000 || b.ErrorBPS < 0 || b.ErrorBPS > 10000 {
			return fmt.Errorf("invalid performance budget for %s", key)
		}
	}
	for key, d := range a.config.Stewards {
		if a.definition(key) == nil || !ident.MatchString(d.Domain) || d.Owner == "" || d.Revision < 1 || !slices.Contains([]string{"draft", "certified", "deprecated"}, d.Status) {
			return fmt.Errorf("invalid stewardship for %s", key)
		}
	}
	for name, p := range a.config.Offers {
		if !ident.MatchString(name) || p.MonthlyCents < 0 || p.MonthlyCents > 1000000000 || len(p.Features) == 0 {
			return fmt.Errorf("invalid offer %s", name)
		}
		for k, r := range p.Features {
			if a.definition(k) == nil || !strings.HasPrefix(k, "action:") && !strings.HasPrefix(k, "report:") || r.Limit < 0 || r.Cents < 0 || r.Cents > 100000000 || strings.HasPrefix(k, "report:") && (r.Cents != 0 || r.Limit != 0) {
				return fmt.Errorf("invalid entitlement %s", k)
			}
		}
	}
	if sub := a.state.Subscription; sub != nil {
		if _, ok := a.config.Offers[sub.Offer]; !ok {
			return fmt.Errorf("active offer missing")
		}
	}
	for key, d := range a.config.Deliveries {
		if !ident.MatchString(key) || a.config.Actions[d.Action].Resource == "" || !ident.MatchString(d.Destination) {
			return fmt.Errorf("invalid delivery %s", key)
		}
	}
	return nil
}
func (a *Engine) compatibility(b *Engine) error {
	for name, v := range a.state.Rollouts {
		if b.config.Rollouts[name].Target != v.Target {
			return fmt.Errorf("cannot silently remove or retarget managed rollout %s", name)
		}
	}
	for k, old := range a.config.Stewards {
		next, ok := b.config.Stewards[k]
		if old.Status == "certified" && (!ok || next.Revision < old.Revision || next.Revision == old.Revision && string(encode(a.definition(k))) != string(encode(b.definition(k)))) {
			return fmt.Errorf("advance the certified definition revision for %s", k)
		}
	}
	if sub := a.state.Subscription; sub != nil && string(encode(a.config.Offers[sub.Offer])) != string(encode(b.config.Offers[sub.Offer])) {
		return fmt.Errorf("publish a new offer before moving active subscribers")
	}
	return nil
}
func (a *Engine) included(key string) bool {
	for name, r := range a.config.Rollouts {
		if r.Target == key && !a.feature(name).Enabled {
			return false
		}
	}
	sub := a.state.Subscription
	if sub == nil {
		return true
	}
	_, ok := a.config.Offers[sub.Offer].Features[key]
	return ok && time.Now().Before(sub.Until)
}

// Only the deployment control plane assigns subscriptions. A tenant editor
// cannot increase limits or change the renewal date through a business API.
func (a *Engine) Subscribe(offer string, until time.Time, revision int) error {
	if a.db == nil || a.opt.ReadAPI || a.opt.Tenant == "" || until.IsZero() {
		return forbidden
	}
	done, e := a.beginDecision()
	if e != nil {
		return e
	}
	defer done()
	if a.state.Revision != revision {
		return conflict
	}
	if _, ok := a.config.Offers[offer]; !ok {
		return missing
	}
	s := a.state.clone()
	s.Subscription = &Subscription{offer, until.UTC()}
	a.principal = "operator"
	a.origin = "subscription " + offer
	return a.commit(s)
}
func (a *Engine) productDDL(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, strings.ReplaceAll(`
 CREATE TABLE IF NOT EXISTS @product_usage(revision bigint PRIMARY KEY,recorded timestamptz NOT NULL DEFAULT now(),offer text NOT NULL,feature text NOT NULL,cents bigint NOT NULL,model bigint NOT NULL);
 CREATE INDEX IF NOT EXISTS usage_period ON @product_usage(feature,recorded);
 CREATE TABLE IF NOT EXISTS @outbox(ticket uuid PRIMARY KEY DEFAULT gen_random_uuid(),revision bigint NOT NULL,destination text NOT NULL,operation text NOT NULL,resource text NOT NULL,record_id bigint NOT NULL,model bigint NOT NULL,status text NOT NULL DEFAULT 'ready',attempts integer NOT NULL DEFAULT 0,next_attempt timestamptz NOT NULL DEFAULT now(),lease uuid,response integer,UNIQUE(revision,destination,operation));
 CREATE INDEX IF NOT EXISTS delivery_due ON @outbox(status,next_attempt);
 `, "@", a.db.schema))
	return err
}
func (a *Engine) productEffects(w *writes, s State) error {
	receipt := s.receipt
	if receipt == nil {
		return nil
	}
	ns := a.db.schema
	k := "action:" + receipt.Name
	plan := ""
	rate := Rate{}
	if sub := s.Subscription; sub != nil {
		if !a.included(k) {
			return forbidden
		}
		plan = sub.Offer
		rate = a.config.Offers[plan].Features[k]
		if rate.Limit > 0 {
			var count int
			tx, e := w.now()
			if e != nil {
				return e
			}
			if e := tx.QueryRowContext(w.ctx, "SELECT count(*) FROM "+ns+"product_usage WHERE feature=$1 AND recorded>=date_trunc('month',now(),'UTC')", k).Scan(&count); e != nil {
				return e
			}
			if count >= rate.Limit {
				if a.activeObservation != nil {
					a.activeObservation.obs.Outcome = "quota_exhausted"
				}
				return fmt.Errorf("monthly allowance exhausted for %s", k)
			}
		}
	}
	if e := w.add("INSERT INTO "+ns+"product_usage(revision,offer,feature,cents,model) VALUES($1,$2,$3,$4,$5)", s.Revision, plan, k, rate.Cents, a.version); e != nil {
		return e
	}
	for _, delivery := range a.config.Deliveries {
		if delivery.Action != receipt.Name {
			continue
		}
		if e := w.add("INSERT INTO "+ns+"outbox(revision,destination,operation,resource,record_id,model) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING", s.Revision, delivery.Destination, receipt.Name, a.config.Actions[receipt.Name].Resource, receipt.ID, a.version); e != nil {
			return e
		}
	}
	return nil
}
func (a *Engine) usage(ctx context.Context) (Row, error) {
	out := Row{"subscription": a.state.Subscription, "currency": "USD", "period": time.Now().UTC().Format("2006-01"), "baseCents": 0, "usageCents": 0}
	base, total := 0, 0
	if sub := a.state.Subscription; sub != nil {
		base = a.config.Offers[sub.Offer].MonthlyCents
		out["baseCents"] = base
		out["active"] = sub.Until.After(time.Now())
	}
	if a.db != nil {
		rows, e := a.db.QueryContext(ctx, "SELECT feature,count(*),sum(cents) FROM "+a.db.schema+"product_usage WHERE recorded>=date_trunc('month',now(),'UTC') GROUP BY feature ORDER BY feature")
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		var lines []Row
		for rows.Next() {
			var key string
			var count, cents int
			if e = rows.Scan(&key, &count, &cents); e != nil {
				return nil, e
			}
			total += cents
			lines = append(lines, Row{"feature": key, "units": count, "cents": cents})
		}
		if e = rows.Err(); e != nil {
			return nil, e
		}
		out["lines"] = lines
	}
	out["usageCents"] = total
	out["estimatedCents"] = base + total
	out["offers"] = slices.Sorted(maps.Keys(a.config.Offers))
	return out, nil
}
