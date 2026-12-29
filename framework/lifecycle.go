package binnenkern

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type Schedule struct {
	RetentionDays int      `json:"retentionDays"`
	RotationDays  int      `json:"rotationDays"`
	Destinations  []string `json:"destinations"`
}

func (sc Schedule) valid(a *Engine) bool {
	if sc.RetentionDays < 0 || sc.RetentionDays > 36500 || sc.RotationDays < 0 || sc.RotationDays > 36500 || len(sc.Destinations) > 100 {
		return false
	}
	if sc.RotationDays > 0 && (a.opt.KeyDirectory == "" || a.keyID() == "") {
		return false
	}
	seen := map[string]bool{}
	for _, v := range sc.Destinations {
		if !ident.MatchString(v) || seen[v] {
			return false
		}
		seen[v] = true
	}
	return true
}
func (a *Engine) initLifecycle(ctx context.Context, tx *sql.Tx) error {
	ddl := strings.ReplaceAll(`
 CREATE TABLE IF NOT EXISTS @privacy_policy(singleton boolean PRIMARY KEY CHECK(singleton),require_archive boolean NOT NULL DEFAULT false,lineage uuid NOT NULL DEFAULT gen_random_uuid(), schedule jsonb NOT NULL DEFAULT '{}',rotated timestamptz NOT NULL DEFAULT now(), last_run text NOT NULL DEFAULT '', failure text NOT NULL DEFAULT '');
 INSERT INTO @privacy_policy(singleton) VALUES(true) ON CONFLICT DO NOTHING;
 CREATE TABLE IF NOT EXISTS @privacy_rotations(recorded timestamptz NOT NULL DEFAULT now(),previous text PRIMARY KEY,current_key text NOT NULL,changed bigint NOT NULL,actor text NOT NULL);
 CREATE TABLE IF NOT EXISTS @privacy_orders(archived boolean NOT NULL DEFAULT false,revision bigint PRIMARY KEY, ticket uuid UNIQUE NOT NULL DEFAULT gen_random_uuid(), operation text NOT NULL,resource text NOT NULL,record_id bigint NOT NULL,cutoff timestamptz,fields jsonb NOT NULL,recorded timestamptz NOT NULL DEFAULT now());
 CREATE TABLE IF NOT EXISTS @privacy_deliveries(ticket uuid REFERENCES @privacy_orders(ticket),destination text,acknowledged timestamptz,actor text,PRIMARY KEY(ticket,destination));
 CREATE TABLE IF NOT EXISTS @privacy_replayed(ticket uuid PRIMARY KEY,recorded timestamptz NOT NULL DEFAULT now());
 `, "@", a.db.schema)
	_, err := tx.ExecContext(ctx, ddl)
	return err
}
func (a *Engine) recordCleanup(ctx context.Context, tx *sql.Tx, s State) error {
	c := s.pendingCleanup
	ns := a.db.schema
	if c.schedule != nil {
		_, e := tx.ExecContext(ctx, "UPDATE "+ns+"privacy_policy SET schedule=$1,last_run='',failure='' WHERE singleton", encode(c.schedule))
		return e
	}
	if c.runDay != "" && a.replayTicket == "" {
		if _, e := tx.ExecContext(ctx, "UPDATE "+ns+"privacy_policy SET last_run=$1 WHERE singleton", c.runDay); e != nil {
			return e
		}
	}
	var cutoff any
	if !c.cutoff.IsZero() {
		cutoff = c.cutoff
	}
	fields := []string{}
	if len(c.erased) > 0 {
		fields = c.erased[0].fields
	} else if cutoff == nil {
		for _, r := range a.model {
			if c.resource != "" && r.Route != c.resource {
				continue
			}
			for _, f := range r.Fields {
				if f.historyExcluded() {
					fields = append(fields, f.Name)
				}
			}
		}
	}
	if a.replayTicket != "" {
		_, e := tx.ExecContext(ctx, "INSERT INTO "+ns+"privacy_replayed(ticket) VALUES($1)", a.replayTicket)
		return e
	}
	var ticket string
	if e := tx.QueryRowContext(ctx, "INSERT INTO "+ns+"privacy_orders(revision,operation,resource,record_id,cutoff,fields) VALUES($1,$2,$3,$4,$5,$6) RETURNING ticket::text", s.Revision, c.operation, c.resource, c.id, cutoff, encode(fields)).Scan(&ticket); e != nil {
		return e
	}
	_, e := tx.ExecContext(ctx, `INSERT INTO `+ns+`privacy_deliveries(ticket,destination)
 SELECT $1,consumer FROM `+ns+`consumer_offsets UNION SELECT $1::uuid,jsonb_array_elements_text(NULLIF(schedule->'destinations','null'::jsonb)) FROM `+ns+`privacy_policy`, ticket)
	return e
}
func (a *Engine) lifecycle(ctx context.Context) (Row, error) {
	out := Row{"managed": a.opt.KeyDirectory != "", "strict": a.opt.StrictText, "archive": a.opt.ErasureDirectory != ""}
	if a.db == nil {
		return out, nil
	}
	ns := a.db.schema
	var raw []byte
	e := a.db.QueryRowContext(ctx, `SELECT to_jsonb(p)-'singleton' || jsonb_build_object('unarchived',(SELECT count(*) FROM `+ns+`privacy_orders WHERE NOT archived),'pending',(SELECT count(*) FROM `+ns+`privacy_deliveries WHERE acknowledged IS NULL),'rotations',(SELECT count(*) FROM `+ns+`privacy_rotations),'orders',(SELECT count(*) FROM `+ns+`privacy_orders),'waiting',(SELECT coalesce(jsonb_agg(d),'[]') FROM (SELECT destination,count(*) AS outstanding FROM `+ns+`privacy_deliveries WHERE acknowledged IS NULL GROUP BY destination ORDER BY destination) d)) FROM `+ns+`privacy_policy p`).Scan(&raw)
	if e != nil {
		return nil, e
	}
	return out, strictJSON(raw, &out)
}
func (a *Engine) maintain(now time.Time) error {
	done, e := a.beginDecision()
	if e != nil {
		return e
	}
	defer done()
	a.principal = "worker"
	a.origin = "privacy schedule"
	ns := a.db.schema
	var raw []byte
	var day string
	var rotated time.Time
	if e = a.db.QueryRow("SELECT schedule,last_run,rotated FROM "+ns+"privacy_policy").Scan(&raw, &day, &rotated); e != nil {
		return e
	}
	var sc Schedule
	if e = strictJSON(raw, &sc); e != nil {
		return e
	}
	fail := ""
	if sc.RetentionDays > 0 && day < now.UTC().Format(time.DateOnly) {
		_, e = a.runCleanup(Row{"operation": "expire", "days": float64(sc.RetentionDays)}, now, true)
		if e != nil {
			fail = "Retention failed"
		}
	}
	if e == nil && sc.RotationDays > 0 && !now.Before(rotated.UTC().AddDate(0, 0, sc.RotationDays)) {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		if e = a.rotate(ctx, now); e != nil {
			fail = "Rotation failed"
		}
	}
	if e == nil {
		if e = a.archiveOrders(); e != nil {
			fail = "Archive delivery failed"
		}
	}
	_, err := a.db.Exec("UPDATE "+ns+"privacy_policy SET failure=$1 WHERE failure<>$1", fail)
	if e != nil {
		return e
	}
	return err
}

func (a *Engine) ordersHTTP(w http.ResponseWriter, r *http.Request) {
	if a.db == nil {
		result(w, nil, missing)
		return
	}
	ns := a.db.schema
	dest := r.URL.Query().Get("consumer")
	if !ident.MatchString(dest) {
		http.Error(w, "invalid consumer", 400)
		return
	}
	switch r.Method {
	case "GET":
		var raw []byte
		err := a.db.QueryRowContext(r.Context(), "SELECT coalesce(jsonb_agg(x),'[]') FROM (SELECT o.* FROM "+ns+"privacy_orders o JOIN "+ns+"privacy_deliveries d USING(ticket) WHERE destination=$1 AND acknowledged IS NULL ORDER BY revision LIMIT 100)x", dest).Scan(&raw)
		if err != nil {
			http.Error(w, "orders unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(raw)
	case "POST":
		in, e := parse(r)
		if e != nil {
			result(w, nil, e)
			return
		}
		actor := a.actor.Login
		if actor == "" {
			actor = "admin"
		}
		res, e := a.db.ExecContext(r.Context(), "UPDATE "+ns+"privacy_deliveries SET acknowledged=coalesce(acknowledged,now()),actor=coalesce(actor,$3) WHERE destination=$1 AND ticket::text=$2", dest, argString(in, "ticket"), actor)
		if e != nil {
			http.Error(w, "receipt unavailable", 503)
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			result(w, nil, missing)
			return
		}
		reply(w, Row{"acknowledged": true})
	default:
		w.WriteHeader(405)
	}
}

func (a *Engine) clearLinkedEvents(ctx context.Context, tx *sql.Tx, c *cleanup) error {
	if c.resource == "" {
		return nil
	}
	r := a.resource(c.resource)
	if r == nil {
		return fmt.Errorf("unknown cleanup resource")
	}
	if c.id == 0 {
		_, err := tx.ExecContext(ctx, `UPDATE `+a.db.schema+`commits SET events=(SELECT coalesce(jsonb_agg(CASE WHEN item->>'kind'=$1 THEN item-'text'-'changes' ELSE item END ORDER BY ord),'[]') FROM jsonb_array_elements(events) WITH ORDINALITY AS e(item,ord)) WHERE jsonb_typeof(events)='array' AND events @> $2::jsonb`, r.Alias, encode([]Row{{"kind": r.Alias}}))
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE `+a.db.schema+`commits SET events=(SELECT coalesce(jsonb_agg(CASE WHEN item->>'kind'=$1 AND item->>'id'=$2 THEN item-'text'-'changes' ELSE item END ORDER BY ord),'[]') FROM jsonb_array_elements(events) WITH ORDINALITY AS e(item,ord)) WHERE jsonb_typeof(events)='array' AND events @> $3::jsonb`, r.Alias, fmt.Sprint(c.id), encode([]Row{{"kind": r.Alias, "id": c.id}}))
	return err
}
