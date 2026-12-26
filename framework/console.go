package binnenkern

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

type probes struct {
	mu     sync.Mutex
	recent []sample
}
type meterWriter struct {
	http.ResponseWriter
	status int
	obs    Observation
	tick   time.Time
	before int
	skip   bool
}

func (m *meterWriter) WriteHeader(n int) { m.status = n; m.ResponseWriter.WriteHeader(n) }
func (a *Engine) observe(m *meterWriter, r *http.Request, start time.Time, write bool) {
	path := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	surface, op := "html", "page"
	if len(path) > 0 {
		switch path[0] {
		case "mcp", "query", "feedback", "help":
			surface = path[0]
			op = surface
		case "api", "actions":
			surface = path[0]
			op = "other"
			if len(path) > 1 && a.resource(path[1]) != nil {
				op = "entity:" + path[1]
			}
			if len(path) > 2 && path[1] == "reports" && a.config.Reports[path[2]].Collections != nil {
				op = "report:" + path[2]
			}
			if len(path) > 2 && path[1] == "actions" && a.config.Actions[path[2]].Resource != "" {
				op = "action:" + path[2]
			}
		default:
			if a.resource(path[0]) != nil {
				op = "entity:" + path[0]
			}
		}
	}
	mode := "read"
	if write {
		mode = a.lastMode
		if mode == "" {
			mode = "command"
		}
		if a.lastOperation != "" {
			op = a.lastOperation
		}
	}
	s := sample{time.Now().UTC(), surface, op, mode, m.status, time.Since(start).Microseconds(), a.version}
	a.finishObservation(m, s)
	p := &a.probes
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.recent) >= 200 {
		p.recent = p.recent[1:]
	}
	p.recent = append(p.recent, s)
}
func (a *Engine) Inspect() (Row, error) {
	if a.opt.CheckOnly && a.state.long() {
		// The servers next to it go on saving.
		defer a.lock()()
		return a.overview(context.Background())
	}
	done, e := a.acquire(!a.distant())
	if e != nil {
		return nil, e
	}
	defer done()
	return a.overview(context.Background())
}
func (a *Engine) overview(ctx context.Context) (Row, error) {
	usage, e := a.usage(ctx)
	if e != nil {
		return nil, e
	}
	g := a.graph(true)
	a.probes.mu.Lock()
	trace := slices.Clone(a.probes.recent)
	a.probes.mu.Unlock()
	slices.Reverse(trace)
	routes := map[string]int{}
	for _, r := range a.model {
		routes[r.Route] = a.state.size(r.Route)
	}
	var outbox []Row
	var queued, dead, late int
	if a.db != nil {
		ns := a.db.schema
		if e = a.db.QueryRowContext(ctx, "SELECT count(*) FILTER(WHERE status IN ('ready','sending')),count(*) FILTER(WHERE status='dead'),coalesce(greatest(0,extract(epoch from now()-min(next_attempt) FILTER(WHERE status IN ('ready','sending'))))::int,0) FROM "+ns+"outbox").Scan(&queued, &dead, &late); e != nil {
			return nil, e
		}
		rows, err := a.db.QueryContext(ctx, "SELECT ticket::text,operation,destination,status,attempts,revision,coalesce(response,0) FROM "+ns+"outbox ORDER BY status='dead' DESC,revision DESC LIMIT 40")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var id, op, dest, status string
			var tries, rev, code int
			if e = rows.Scan(&id, &op, &dest, &status, &tries, &rev, &code); e != nil {
				return nil, e
			}
			_, connected := a.opt.Destinations[dest]
			outbox = append(outbox, Row{"id": id, "operation": op, "destination": dest, "status": status, "attempts": tries, "revision": rev, "response": code, "connected": connected})
		}
		if e = rows.Err(); e != nil {
			return nil, e
		}
	}
	ready := map[string]bool{"postgres": a.db != nil, "authenticated": !a.open(), "tenant": a.opt.Tenant != "", "bounded resident rows": a.opt.MaxResidentRows > 0, "delivery": dead == 0 && !a.deliveryFault.Load() && late <= 60}
	return Row{"readiness": ready, "app": a.config.Name, "tenant": a.opt.Tenant, "catalog": a.version, "revision": a.state.Revision, "postgres": a.db != nil, "authenticated": !a.open(), "federated": a.opt.Federation != nil, "entities": routes, "nodes": len(g.Nodes), "usage": usage, "stewards": a.config.Stewards, "offers": a.config.Offers, "outbox": outbox, "queued": queued, "maxResidentRows": a.opt.MaxResidentRows, "oldestDueSeconds": late, "deliveryOverdue": late > 60, "dead": dead, "deliveryFault": a.deliveryFault.Load(), "requests": trace, "findings": a.diagnostics()}, nil
}
func (a *Engine) platformHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	path := r.URL.Path
	if path != "/platform" && path != "/api/platform" && path != "/api/platform/retry" && path != "/api/plan" && path != "/api/usage" {
		return false
	}
	if !editor {
		result(w, nil, forbidden)
		return true
	}
	if path == "/api/platform/retry" && r.Method == "POST" && a.db != nil {
		var ticket string
		form := strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded")
		if form {
			ticket = r.PostFormValue("ticket")
		} else {
			in, e := parse(r)
			if e != nil {
				result(w, nil, e)
				return true
			}
			ticket = argString(in, "ticket")
		}
		res, e := a.db.ExecContext(r.Context(), "UPDATE "+a.db.schema+"outbox SET status='ready',attempts=0,next_attempt=now() WHERE ticket::text=$1 AND status='dead'", ticket)
		if e != nil {
			http.Error(w, "retry unavailable", 503)
			return true
		}
		if n, _ := res.RowsAffected(); n != 1 {
			result(w, nil, conflict)
			return true
		}
		if form {
			http.Redirect(w, r, "/platform", 303)
		} else {
			reply(w, Row{"queued": true})
		}
		return true
	}
	if r.Method != "GET" || path == "/api/platform/retry" {
		w.WriteHeader(405)
		return true
	}
	if path == "/api/plan" {
		query := r.URL.Query()
		res := a.resource(query.Get("resource"))
		if res == nil || query.Get("fields") == "" {
			result(w, nil, missing)
			return true
		}
		fields := Row{}
		impact := map[string][]string{}
		g := a.graph(true)
		reach := g.reach(false)
		for _, k := range strings.Split(query.Get("fields"), ",") {
			if res.field(k) == nil {
				result(w, nil, missing)
				return true
			}
			fields[k] = true
			impact[k] = reach("field:" + k)
		}
		reply(w, Row{"plan": a.planEdit(*res, fields), "impact": impact, "catalog": a.version})
		return true
	}
	if path == "/api/usage" {
		v, e := a.usage(r.Context())
		result(w, v, e)
		return true
	}
	v, e := a.overview(r.Context())
	if e != nil {
		http.Error(w, "platform unavailable", 503)
		return true
	}
	if path == "/api/platform" {
		reply(w, v)
	} else {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		consolePage.Execute(w, v)
	}
	return true
}

var consolePage = template.Must(template.New("console").Funcs(template.FuncMap{"price": func(v int) string { return fmt.Sprintf("$%d.%02d", v/100, v%100) }}).Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>{{.app}} · Operations</title><link rel="stylesheet" href="/studio.css"></head>
<body><header><a class="brand" href="/">◈ {{.app}}</a><nav><a href="/observe">Observe</a><a href="/studio">Studio</a><a href="/privacy">Privacy</a><a href="/review">Review</a><a href="/api/platform">JSON ↗</a></nav></header>
<section><div class="top"><span>{{or .tenant "Local workspace"}} / Catalog {{.catalog}}</span><span>Revision {{.revision}} · {{.nodes}} graph nodes</span></div>
<h1>Operations</h1>{{if and .tenant .authenticated}}<a href="/platform/access">Manage support access and automation</a>{{end}}
{{if not .authenticated}}<p role="alert">Demo access · Anyone on this loopback server has editor permissions.</p>{{end}}
<div class="stats"><div><strong>{{.queued}}</strong>Pending deliveries</div><div><strong>{{.dead}}</strong>Need intervention</div><div><strong>{{price .usage.estimatedCents}}</strong>Estimated this month</div></div>
<h2>Recent requests</h2><p>Choose an operation to trace its dependencies in Studio. Durations include time waiting for the application lock.</p>
<div class="rel"><h3>Surface</h3><h3>Operation</h3><h3>Path · time · status</h3></div>
{{range $i,$r:=.requests}}{{if lt $i 15}}<div class="rel"><span>{{.Surface}} · v{{.Version}}</span><a href="/studio?node={{.Operation}}">{{.Operation}}</a><span>{{.Mode}} · {{.Micros}} µs · {{.Status}}</span></div>{{end}}{{else}}<p>Open a record or run a report, then refresh.</p>{{end}}
<h2>Deliveries</h2>{{if .deliveryFault}}<p role="alert">Worker error. Check the database and destination configuration.</p>{{end}}
{{range .outbox}}<div class="rel"><span>{{.destination}} · #{{.revision}}</span><a href="/studio?node=action:{{.operation}}">{{.operation}}</a><div>{{.status}} · {{.attempts}} attempts{{if not .connected}} · disconnected{{end}}{{if eq .status "dead"}}<form method="post" action="/api/platform/retry"><input type="hidden" name="ticket" value="{{.id}}"><button>Retry</button></form>{{end}}</div></div>{{else}}<p>No delivery requests yet.</p>{{end}}
<h2>Usage · {{.usage.period}}</h2><p>{{with .usage.subscription}}{{.Offer}} · until {{.Until}}{{else}}No subscription assigned. Usage is recorded without fees.{{end}}</p>
{{range .usage.lines}}<div class="rel"><span>{{.units}} calls</span><strong>{{.feature}}</strong><span>{{price .cents}}</span></div>{{end}}
{{range $name,$plan:=.offers}}<details><summary>{{$name}} · {{price $plan.MonthlyCents}} / month</summary>{{range $k,$v:=$plan.Features}}<div class="rel"><span>{{$k}}</span><span>{{if $v.Limit}}{{$v.Limit}} per month{{else}}Included{{end}}</span><span>{{price $v.Cents}} per call</span></div>{{end}}</details>{{end}}
<h2>Definition ownership</h2>{{range $key,$d:=.stewards}}<div class="rel"><span>{{$d.Domain}}</span><a href="/studio?node={{$key}}">{{$key}} · v{{$d.Revision}}</a><span>{{$d.Owner}} · {{$d.Status}}</span></div>{{else}}<p>No stewards assigned.</p>{{end}}
</section></body></html>`))
