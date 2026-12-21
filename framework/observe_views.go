package binnenkern

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"slices"
	"strings"
	"time"
)

type replayPolicy struct {
	Enabled, Live                                               bool
	StoreSeconds, UseSeconds, DiagnosticsSeconds, SamplePercent int
}

func (a *Engine) replayPolicy(ctx context.Context) (p replayPolicy, err error) {
	if a.db == nil {
		return p, missing
	}
	err = a.db.QueryRowContext(ctx, "SELECT replay_enabled,live_enabled,store_seconds,use_seconds,diagnostics_seconds,sample_percent FROM "+a.db.schema+"obs_control").Scan(&p.Enabled, &p.Live, &p.StoreSeconds, &p.UseSeconds, &p.DiagnosticsSeconds, &p.SamplePercent)
	return
}
func (a *Engine) recordingAllowed(ctx context.Context, session string) bool {
	p, e := a.replayPolicy(ctx)
	return e == nil && p.Enabled && len(session) == 24 && parseByte(session[:2])*100/256 < p.SamplePercent
}
func parseByte(s string) int { var n int; fmt.Sscanf(s, "%x", &n); return n }
func (a *Engine) frames(w http.ResponseWriter, r *http.Request, id Identity) {
	session := r.URL.Query().Get("session")
	if !id.Replay || id.Role != "admin" || len(session) != 24 || !sessionToken.MatchString(session) {
		result(w, nil, forbidden)
		return
	}
	// Check the current contract on every fetch, including playback on open tabs.
	ns := a.db.schema
	rows, e := a.db.QueryContext(r.Context(), `SELECT body,extract(epoch FROM (least(view_until,expires,recorded+make_interval(secs=>use_seconds))-clock_timestamp()))*1000
 FROM `+ns+`obs_event CROSS JOIN `+ns+`obs_control WHERE replay_enabled AND session_key=$1 AND body ? 'Frame'
 AND expires>clock_timestamp() AND view_until>clock_timestamp() AND recorded>clock_timestamp()-make_interval(secs=>use_seconds)
 AND (live_enabled OR (NOT $2 AND recorded<clock_timestamp()-interval '60 seconds'))
 ORDER BY recorded DESC LIMIT 300`, session, r.URL.Query().Get("live") == "1")
	if e != nil {
		http.Error(w, "Replay unavailable", 503)
		return
	}
	defer rows.Close()
	type step struct {
		Frame       Frame
		At          time.Time
		RemainingMS float64
	}
	out := []step{}
	for rows.Next() {
		var b []byte
		var v Observation
		var ms float64
		if rows.Scan(&b, &ms) != nil || json.Unmarshal(b, &v) != nil || v.Frame == nil || !validFrame(*v.Frame) {
			http.Error(w, "Replay unavailable", 503)
			return
		}
		out = append(out, step{*v.Frame, v.At, ms})
	}
	if rows.Err() != nil {
		http.Error(w, "Replay unavailable", 503)
		return
	}
	slices.Reverse(out)
	reply(w, out)
}

type breakdown struct {
	Key             string
	Calls, Failures int
	P50, P95        int64
	Budget          Budget
	Breach          bool
	Session, Trace  string
	Feedback        int
	At              time.Time
	durations       []int64
}
type evidence struct {
	Evaluations                           *assessment `json:",omitempty"`
	Dependencies, Impacts                 []string
	Checks, Reports                       int
	Name, View, Session, Trace, Operation string
	Policy                                replayPolicy
	CanReplay, Durable, PruneFailed       bool
	Count, Failures, Sessions             int
	Dropped                               uint64
	Logs                                  []Observation
	Groups                                []breakdown
	Tabs                                  []string
	Linked                                int
	Draft                                 *Check
}

var views = []string{"health", "performance", "logs", "traces", "sessions", "errors", "workflows", "releases", "friction", "evaluations"}
var observationTools = []string{"health", "performance", "trace", "session", "errors", "release", "friction", "dependencies", "regressions", "logs", "workflows"}

func (a *Engine) evidence(ctx context.Context, view, session, trace, op string, feedback int) (evidence, error) {
	d := evidence{Name: a.config.Name, View: view, Session: session, Trace: trace, Operation: op, Tabs: views, Linked: feedback}
	if !slices.Contains(views, view) {
		return d, missing
	}
	if view == "evaluations" {
		v, e := a.assessments(ctx)
		d.Evaluations = &v
		return d, e
	}
	if a.db == nil || a.opt.DisableObservation {
		return d, nil
	}
	var err error
	d.Policy, err = a.replayPolicy(ctx)
	if err != nil {
		return d, err
	}
	d.Durable = true
	if op != "" {
		g := a.graph(true)
		if slices.Contains(g.Nodes, op) {
			d.Dependencies = g.impact(op, true)
			d.Impacts = g.impact(op, false)
			kind, name, _ := strings.Cut(op, ":")
			tool := map[string]string{"action": "act_", "report": "report_"}[kind] + name
			for _, c := range a.config.Checks {
				if c.Tool == tool {
					d.Checks++
				}
			}
			for _, c := range a.state.Checks {
				if c.Tool == tool {
					d.Checks++
				}
			}
			for _, item := range a.state.Feedback {
				if item.Level == kind && item.Target == name && item.Status != "resolved" && item.Status != "rejected" {
					d.Reports++
				}
			}
		}
	}
	if a.rec != nil {
		d.Dropped = a.rec.dropped.Load()
		d.PruneFailed = a.rec.pruneFailed.Load()
	}
	ns := a.db.schema
	if feedback > 0 {
		err = a.db.QueryRowContext(ctx, "SELECT session_key FROM "+ns+"obs_event CROSS JOIN "+ns+"obs_control WHERE feedback=$1 AND expires>now() AND recorded>now()-make_interval(secs=>diagnostics_seconds) ORDER BY recorded DESC LIMIT 1", feedback).Scan(&d.Session)
		if err != nil {
			return d, nil
		}
		if feedback <= len(a.state.Feedback) {
			if c, ok := a.suggestedCheck(a.state.Feedback[feedback-1]); ok {
				d.Draft = &c
			}
		}
	}
	rows, err := a.db.QueryContext(ctx, `SELECT body FROM `+ns+`obs_event CROSS JOIN `+ns+`obs_control WHERE
 expires>now() AND recorded>now()-make_interval(secs=>diagnostics_seconds) AND NOT (body ? 'Frame')
 AND ($1='' OR session_key=$1) AND ($2='' OR trace=$2) AND ($3='' OR operation=$3) ORDER BY recorded DESC LIMIT 3000`, d.Session, trace, op)
	if err != nil {
		return d, err
	}
	defer rows.Close()
	groups := map[string]*breakdown{}
	sessions := map[string]bool{}
	for rows.Next() {
		var b []byte
		var o Observation
		if err = rows.Scan(&b); err != nil {
			return d, err
		}
		if err = json.Unmarshal(b, &o); err != nil {
			return d, err
		}
		failed := o.Outcome != "ok"
		if (view == "errors" || view == "friction") && !failed {
			continue
		}
		if view == "performance" && o.Surface == "worker" {
			continue
		}
		if view == "workflows" && o.Surface != "worker" && !strings.HasPrefix(o.Operation, "action:") {
			continue
		}
		d.Count++
		if failed {
			d.Failures++
		}
		if o.Session != "" {
			sessions[o.Session] = true
		}
		if len(d.Logs) < 200 {
			d.Logs = append(d.Logs, o)
		}
		key := o.Operation
		if o.Surface == "worker" {
			key += " · " + o.Mode
		}
		switch view {
		case "sessions":
			key = o.Session
		case "errors":
			key += " · " + o.Outcome
		case "friction":
			key += " · " + o.Outcome + " · " + o.Session
		case "releases":
			key += " · " + o.Release
		}
		if key == "" {
			continue
		}
		g := groups[key]
		if g == nil {
			g = &breakdown{Key: key, Session: o.Session, Trace: o.Trace, At: o.At, Budget: a.config.Budgets[o.Operation]}
			groups[key] = g
		}
		g.Calls++
		if failed {
			g.Failures++
		}
		if o.Feedback > 0 {
			g.Feedback = o.Feedback
		}
		g.durations = append(g.durations, o.Micros)
	}
	d.Sessions = len(sessions)
	for _, g := range groups {
		if view == "friction" && g.Calls < 2 {
			continue
		}
		slices.Sort(g.durations)
		g.P50 = g.durations[(g.Calls-1)/2]
		g.P95 = g.durations[(95*g.Calls-1)/100]
		g.Breach = (view == "performance" || view == "health" || view == "releases") && !strings.Contains(g.Key, " · delivery") && !strings.Contains(g.Key, " · timer") && g.Budget.P95MS > 0 && (g.P95 > int64(g.Budget.P95MS)*1000 || g.Failures*10000 > g.Calls*g.Budget.ErrorBPS)
		g.durations = nil
		d.Groups = append(d.Groups, *g)
	}
	slices.SortFunc(d.Groups, func(x, y breakdown) int {
		if view == "sessions" || view == "releases" {
			return y.At.Compare(x.At)
		}
		if x.Calls != y.Calls {
			return y.Calls - x.Calls
		}
		return strings.Compare(x.Key, y.Key)
	})
	if len(d.Groups) > 100 {
		d.Groups = d.Groups[:100]
	}
	return d, rows.Err()
}
func (a *Engine) observeCall(name string, in Row) (any, error) {
	if !slices.Contains(observationTools, name) || a.policy != nil {
		return nil, forbidden
	}
	root := a
	if a.root != nil {
		root = a.root
	}
	op := argString(in, "operation")
	switch name {
	case "dependencies":
		return a.ontology(true, op), nil
	case "regressions":
		return a.checks(), nil
	case "session", "trace", "release":
		name += "s"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	d, e := root.evidence(ctx, name, argString(in, "session"), argString(in, "trace"), op, 0)
	if e != nil {
		return nil, fmt.Errorf("diagnostics unavailable")
	}
	if len(d.Logs) > 25 {
		d.Logs = d.Logs[:25]
	}
	if len(d.Groups) > 25 {
		d.Groups = d.Groups[:25]
	}
	return Row{"dependencies": d.Dependencies, "impact": d.Impacts, "checks": d.Checks, "openFeedback": d.Reports, "events": d.Count, "failures": d.Failures, "groups": d.Groups, "recent": d.Logs, "dropped": d.Dropped, "durable": d.Durable}, nil
}

//go:embed observe.html
var observeHTML string

//go:embed capture.js
var captureJS string

//go:embed replay.js
var replayJS string
var observePage = template.Must(template.New("observe").Funcs(template.FuncMap{"ms": func(us int64) string { return fmt.Sprintf("%.2f", float64(us)/1000) }, "short": func(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}}).Parse(observeHTML))

func (a *Engine) observeHTTP(m *meterWriter, r *http.Request, id Identity, admin bool) {
	path := r.URL.Path
	if r.Method != "GET" || (!admin && (id.Role == "" || path != "/observe/policy" && path != "/observe/capture.js")) {
		result(m, nil, forbidden)
		return
	}
	if path == "/observe/capture.js" {
		m.Header().Set("Content-Type", "text/javascript")
		fmt.Fprint(m, captureJS)
		return
	}
	if path == "/observe/player.js" {
		m.Header().Set("Content-Type", "text/javascript")
		fmt.Fprint(m, replayJS)
		return
	}
	if path == "/observe/policy" {
		a.beginObservation(m, r, id)
		m.skip = true
		p, err := a.replayPolicy(r.Context())
		enabled := a.rec != nil && err == nil && p.Enabled && len(m.obs.Session) == 24 && parseByte(m.obs.Session[:2])*100/256 < p.SamplePercent
		reply(m, Row{"enabled": enabled, "viewSeconds": p.UseSeconds, "storeSeconds": p.StoreSeconds, "live": p.Live})
		return
	}
	if path == "/observe/frames" {
		if a.rec == nil {
			result(m, nil, forbidden)
			return
		}
		a.frames(m, r, id)
		return
	}
	q := r.URL.Query()
	view := strings.TrimPrefix(path, "/observe/")
	if path == "/api/observe" {
		view = q.Get("view")
	}
	if view == "" || path == "/observe" {
		view = "health"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	d, e := a.evidence(ctx, view, q.Get("session"), q.Get("trace"), q.Get("operation"), parseID(q.Get("feedback")))
	if e == missing {
		result(m, nil, e)
		return
	}
	if e != nil {
		http.Error(m, "Diagnostics unavailable", 503)
		return
	}
	d.CanReplay = id.Replay && id.Role == "admin" && d.Policy.Enabled && len(d.Session) == 24
	if path == "/api/observe" {
		reply(m, d)
		return
	}
	m.Header().Set("Content-Type", "text/html; charset=utf-8")
	var buf bytes.Buffer
	if err := observePage.Execute(&buf, d); err != nil {
		http.Error(m, "View unavailable", 500)
		return
	}
	m.Write(buf.Bytes())
}
