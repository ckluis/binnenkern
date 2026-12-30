package binnenkern

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// Only framework-owned labels cross the diagnostics boundary.
type Budget struct{ P95MS, ErrorBPS int }
type Observation struct {
	sample
	Trace, Session, Release, Outcome, Template string
	Revision, Feedback                         int
	Spans                                      map[string]int64
	Frame                                      *Frame `json:",omitempty"`
}
type Frame struct {
	Kind, Target string
	X, Y, Scroll int
	Boxes        [][]int
}
type recorder struct {
	inbox       chan Observation
	stop, done  chan struct{}
	dropped     atomic.Uint64
	pruneFailed atomic.Bool
}

func (a *Engine) observeDDL(ctx context.Context, tx *sql.Tx) error {
	_, e := tx.ExecContext(ctx, strings.ReplaceAll(`
 CREATE TABLE IF NOT EXISTS @obs_control(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),since timestamptz NOT NULL DEFAULT '-infinity',
 replay_enabled boolean NOT NULL DEFAULT false, live_enabled boolean NOT NULL DEFAULT false,
 store_seconds integer NOT NULL DEFAULT 86400 CHECK(store_seconds BETWEEN 1 AND 2592000),
 use_seconds integer NOT NULL DEFAULT 3600 CHECK(use_seconds BETWEEN 1 AND store_seconds),
 diagnostics_seconds integer NOT NULL DEFAULT 604800 CHECK(diagnostics_seconds BETWEEN 60 AND 7776000),
 sample_percent integer NOT NULL DEFAULT 100 CHECK(sample_percent BETWEEN 0 AND 100),
 CHECK(NOT live_enabled OR replay_enabled), CHECK(store_seconds<=diagnostics_seconds),
 replay_since timestamptz NOT NULL DEFAULT '-infinity');
 INSERT INTO @obs_control(singleton) VALUES(true) ON CONFLICT DO NOTHING;
 CREATE TABLE IF NOT EXISTS @obs_event(
 recorded timestamptz NOT NULL,trace text PRIMARY KEY,session_key text NOT NULL,
 operation text NOT NULL,release text NOT NULL,feedback integer NOT NULL,body jsonb NOT NULL,expires timestamptz NOT NULL,view_until timestamptz NOT NULL);
 CREATE INDEX IF NOT EXISTS obs_expiry ON @obs_event(expires);
 CREATE TABLE IF NOT EXISTS @obs_contract_history(changed timestamptz NOT NULL DEFAULT clock_timestamp(),author text NOT NULL DEFAULT session_user,previous jsonb NOT NULL,current_policy jsonb NOT NULL);
 CREATE OR REPLACE FUNCTION @apply_obs_contract() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
 INSERT INTO @obs_contract_history(previous,current_policy) VALUES(to_jsonb(OLD),to_jsonb(NEW));
 IF OLD.replay_enabled IS DISTINCT FROM NEW.replay_enabled OR NEW.sample_percent<OLD.sample_percent THEN
 NEW.replay_since:=clock_timestamp();
 DELETE FROM @obs_event WHERE body ? 'Frame';
 ELSIF NEW.use_seconds<OLD.use_seconds OR NEW.store_seconds<OLD.store_seconds THEN
 UPDATE @obs_event SET expires=least(expires,recorded+make_interval(secs=>NEW.store_seconds)),view_until=least(view_until,recorded+make_interval(secs=>NEW.use_seconds)) WHERE body ? 'Frame';
 DELETE FROM @obs_event WHERE body ? 'Frame' AND recorded<=clock_timestamp()-make_interval(secs=>least(OLD.store_seconds,NEW.store_seconds));
 END IF;
 IF NEW.diagnostics_seconds<OLD.diagnostics_seconds THEN
 UPDATE @obs_event SET expires=least(expires,recorded+make_interval(secs=>NEW.diagnostics_seconds));
 END IF;
 DELETE FROM @obs_event WHERE expires<=clock_timestamp();
 RETURN NEW;
 END $$;
 CREATE OR REPLACE TRIGGER obs_contract BEFORE UPDATE OF replay_enabled,live_enabled,store_seconds,use_seconds,diagnostics_seconds,sample_percent ON @obs_control FOR EACH ROW EXECUTE FUNCTION @apply_obs_contract();
 CREATE INDEX IF NOT EXISTS obs_recent ON @obs_event(recorded DESC);
 CREATE INDEX IF NOT EXISTS obs_session ON @obs_event(session_key,recorded DESC);
 CREATE INDEX IF NOT EXISTS obs_operation ON @obs_event(operation,recorded DESC);
 CREATE INDEX IF NOT EXISTS obs_feedback ON @obs_event(feedback) WHERE feedback>0;
 `, "@", a.db.schema))
	return e
}
func (a *Engine) startObservation() {
	if a.db == nil || a.opt.ReadAPI || a.opt.DisableObservation {
		return
	}
	r := &recorder{inbox: make(chan Observation, 1024), stop: make(chan struct{}), done: make(chan struct{})}
	a.rec = r
	// Independent pool prevents a blocked sink taking business connections.
	db, err := sql.Open("pgx", a.opt.DatabaseURL)
	if err != nil {
		a.rec = nil
		return
	}
	db.SetMaxOpenConns(1)
	ns := a.db.schema
	go func() {
		defer close(r.done)
		defer db.Close()
		expiry := time.NewTicker(5 * time.Second)
		defer expiry.Stop()
		batch := make([]Observation, 0, 64)
		flush := func() {
			if len(batch) == 0 {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			defer cancel()
			_, err := db.ExecContext(ctx, `WITH gate AS MATERIALIZED (SELECT * FROM `+ns+`obs_control FOR SHARE)
 INSERT INTO `+ns+`obs_event SELECT (e->>'At')::timestamptz,e->>'Trace',e->>'Session',e->>'Operation',e->>'Release',(e->>'Feedback')::int,e,
 (e->>'At')::timestamptz+make_interval(secs=>CASE WHEN e ? 'Frame' THEN gate.store_seconds ELSE gate.diagnostics_seconds END),
 (e->>'At')::timestamptz+make_interval(secs=>gate.use_seconds)
 FROM jsonb_array_elements($1::jsonb) AS e CROSS JOIN gate WHERE (e->>'At')::timestamptz>gate.since
 AND (e->>'At')::timestamptz>clock_timestamp()-make_interval(secs=>gate.diagnostics_seconds)
 AND (NOT (e ? 'Frame') OR (gate.replay_enabled AND (e->>'At')::timestamptz>gate.replay_since
 AND (e->>'At')::timestamptz>clock_timestamp()-make_interval(secs=>gate.store_seconds)
 AND mod(get_byte(decode(substr(e->>'Session',1,2),'hex'),0)*100/256,100)<gate.sample_percent))`, encode(batch))
			if err != nil {
				r.dropped.Add(uint64(len(batch)))
			}
			clear(batch)
			batch = batch[:0]
		}
		prune := func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_, err := db.ExecContext(ctx, "DELETE FROM "+ns+"obs_event WHERE expires<=now()")
			r.pruneFailed.Store(err != nil)
		}
		if !a.opt.CheckOnly {
			prune()
		} // Offline service checks pruning errors synchronously.
		tick := time.NewTicker(125 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case e := <-r.inbox:
				batch = append(batch, e)
				if len(batch) == cap(batch) {
					flush()
				}
			case <-tick.C:
				flush()
			case <-expiry.C:
				prune()
			case <-r.stop:
				for len(r.inbox) > 0 {
					batch = append(batch, <-r.inbox)
				}
				flush()
				return
			}
		}
	}()
}
func (a *Engine) sendObservation(e Observation) {
	// The engine can close meanwhile.
	rec := a.rec
	if rec == nil {
		return
	}
	if e.Trace == "" {
		e.Trace = rand.Text()
	}
	select {
	case rec.inbox <- e:
	default:
		rec.dropped.Add(1)
	}
}
func (m *meterWriter) mark(stage string) {
	now := time.Now()
	if m.obs.Spans == nil {
		m.obs.Spans = map[string]int64{}
	}
	m.obs.Spans[stage] += now.Sub(m.tick).Microseconds()
	m.tick = now
}
func (a *Engine) releaseName() string {
	label := a.opt.Release
	if label == "" {
		label = "local"
	}
	return fmt.Sprintf("%s.v%d", label, a.version)
}

var releaseLabel = regexp.MustCompile("^[a-zA-Z0-9_.-]{1,48}$")
var sessionToken = regexp.MustCompile("^[A-Za-z0-9_-]{16,64}$")

func (a *Engine) beginObservation(m *meterWriter, r *http.Request, id Identity) {
	if a.rec == nil {
		return
	}
	name := fmt.Sprintf("bkobs_%x", sha256.Sum256([]byte(a.config.Name+"|"+a.opt.Tenant)))[:18]
	token := r.Header.Get("X-BK-Session")
	if token == "" {
		if c, e := r.Cookie(name); e == nil {
			token = c.Value
		}
	}
	if !sessionToken.MatchString(token) {
		token = rand.Text()
		http.SetCookie(m, &http.Cookie{Name: name, Value: token, MaxAge: 1800, HttpOnly: true, Secure: a.opt.Tenant != "" || r.TLS != nil, SameSite: http.SameSiteStrictMode, Path: "/"})
	}
	m.obs.Session = fmt.Sprintf("%x", sha256.Sum256(encode([]any{a.opt.Tenant, a.config.Name, id.Login, id.User, id.Role, token})))[:24]
	m.obs.Release = a.releaseName()
	m.obs.Trace = rand.Text()
	m.Header().Set("X-BK-Trace", m.obs.Trace)
	m.before = len(a.state.Feedback)
}
func (a *Engine) finishObservation(m *meterWriter, s sample) {
	if a.rec == nil || m.obs.Trace == "" || m.skip {
		return
	}
	m.mark("handler")
	e := m.obs
	if e.Operation != "" {
		s.Operation = e.Operation
	}
	if e.Surface != "" {
		s.Surface = e.Surface
	}
	e.sample = s
	if e.Frame != nil {
		e.Mode = "interaction"
	}
	if e.Outcome == "" {
		e.Outcome = map[int]string{401: "unauthorized", 403: "forbidden", 404: "missing", 409: "conflict", 422: "rejected", 500: "internal", 503: "unavailable"}[s.Status]
		if e.Outcome == "" {
			if s.Status >= 400 {
				e.Outcome = "error"
			} else {
				e.Outcome = "ok"
			}
		}
	}
	e.Revision = a.state.Revision
	if len(a.state.Feedback) > m.before {
		e.Feedback = len(a.state.Feedback)
	}
	a.sendObservation(e)
}
func (a *Engine) recordTool(m *meterWriter, name string, err error) {
	for _, t := range a.tools(a.policy == nil) {
		if name == t["name"] {
			m.obs.Operation = "tool:" + name
			break
		}
	}
	if k, ok := strings.CutPrefix(name, "act_"); ok && a.config.Actions[k].Resource != "" {
		m.obs.Operation = "action:" + k
	}
	if k, ok := strings.CutPrefix(name, "report_"); ok && a.config.Reports[k].Collections != nil {
		m.obs.Operation = "report:" + k
	}
	if err != nil {
		m.obs.Outcome = "tool_error"
		if errors.Is(err, forbidden) {
			m.obs.Outcome = "forbidden"
		}
		if errors.Is(err, conflict) {
			m.obs.Outcome = "conflict"
		}
	}
}
func (a *Engine) capture(m *meterWriter, r *http.Request) {
	m.skip = true
	if a.rec == nil || r.Method != "POST" || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		result(m, nil, forbidden)
		return
	}
	if !a.recordingAllowed(r.Context(), m.obs.Session) {
		result(m, nil, forbidden)
		return
	}
	r.Body = http.MaxBytesReader(m, r.Body, 4096)
	var frame Frame
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(&frame) != nil || dec.Decode(new(any)) != io.EOF || !validFrame(frame) {
		http.Error(m, "invalid interaction", 422)
		return
	}
	m.obs.Surface = "browser"
	m.obs.Operation = "ui:" + frame.Kind
	if frame.Kind == "error" {
		m.obs.Outcome = "browser_error"
	}
	m.obs.Frame = &frame
	m.skip = false
	m.WriteHeader(202)
}
func validFrame(f Frame) bool {
	if !slices.Contains([]string{"start", "stop", "click", "focus", "scroll", "panel", "drag", "drop", "error", "resize"}, f.Kind) || !slices.Contains([]string{"view", "list", "link", "button", "control", "panel", "navigation"}, f.Target) || len(f.Boxes) > 32 {
		return false
	}
	for _, v := range []int{f.X, f.Y, f.Scroll} {
		if v < 0 || v > 100 {
			return false
		}
	}
	for _, b := range f.Boxes {
		if len(b) != 5 || b[0] < 0 || b[0] > 5 {
			return false
		}
		for _, v := range b[1:] {
			if v < 0 || v > 100 {
				return false
			}
		}
	}
	return true
}
