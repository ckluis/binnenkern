package binnenkern

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Operators are host identities. Tenant users cannot select a plane by sending
// headers, record fields or claims. A separate origin has no tenant API routes.
type OperatorDirectory struct {
	PublicStatus map[string][]string
	StoreEnv     string
	StaleSeconds int
	Portfolio    *Portfolio `json:"-"`
	// Hall has the workspaces that people made without help, and Reports what
	// those told last.
	Hall    *Hall      `json:"-"`
	Reports *Portfolio `json:"-"`
	// Every tells how long it takes at most until each of them reports again.
	Every func() time.Duration `json:"-"`
	Host  string
	Users []Operator
}
type Operator struct {
	Login, Secret, Role string
	Tenants             []string
	// Workspaces assigns every workspace from the sign-up, also later ones.
	Workspaces bool
}
type fleetKey struct{}
type fleetCall struct {
	Reply string
	// Counted allows a report with what was counted some minutes ago.
	Counted              bool
	Directive            *Directive
	Tenant, Operator, Op string
	Grant                int64
	Report               *TenantReport
	Record               *SupportRecord
	Ask                  *SupportAsk
	Err                  error
}
type TenantReport struct {
	Features                                            []FeatureStatus
	MRR                                                 int64
	Stale                                               bool
	Dead, Overdue                                       int
	Issues                                              []string
	Tenant, Application, Release, Zone, Plan            string
	Catalog                                             int64
	Revision, Pending, Failed, Feedback, Trials, Misses int
	Paused                                              bool
	At                                                  time.Time
	Health                                              *Health
	// Faults are the answers with a server error in 24 hours, as the desk saw them.
	Faults int
	// Refused is how often the database could not do its work in 24 hours.
	Refused int
}
type SupportRecord struct {
	Tenant           string
	Grant            int64
	Updates          []CaseUpdate
	Replies          map[string]string
	Frames           []CaseFrame
	Resource, Ticket string
	Record           int
	Until            time.Time
	Fields           []Row
}
type SupportGrant struct {
	Updates                                    []CaseUpdate
	Active                                     bool
	ID                                         int64
	Operator, Ticket, Resource, Author, Reveal string
	Record                                     int
	Until                                      time.Time
	Revoked                                    bool
}
type SupportEvent struct {
	At            time.Time
	Actor, Action string
	Grant         int64
}
type SupportCommand struct {
	Reply                                  string
	Session                                string
	Op, Operator, Ticket, Resource, Reveal string
	Record, Minutes                        int
	Grant                                  int64
}

func (a *Engine) operatorDDL(ctx context.Context, tx *sql.Tx) error {
	_, e := tx.ExecContext(ctx, strings.ReplaceAll(`
 CREATE TABLE IF NOT EXISTS @support_grant(
 id bigserial primary key, operator_name text not null, ticket text not null, resource text not null,
 record integer not null, expires timestamptz not null, author text not null, revoked boolean not null default false,
 reveal text not null default '', catalog bigint not null, record_version bigint not null);
 CREATE TABLE IF NOT EXISTS @support_frame(
 grant_id bigint references @support_grant ON DELETE CASCADE,trace text references @obs_event ON DELETE CASCADE, PRIMARY KEY(grant_id,trace));
 CREATE INDEX IF NOT EXISTS support_trace ON @support_frame(trace);
 CREATE TABLE IF NOT EXISTS @operator_audit(
 id bigserial primary key, at timestamptz not null default clock_timestamp(), actor text not null, action text not null, grant_id bigint not null);
 CREATE INDEX IF NOT EXISTS case_events ON @operator_audit(grant_id,id);
 CREATE TABLE IF NOT EXISTS @operator_control(
 singleton boolean primary key check(singleton), paused boolean not null default false);
 INSERT INTO @operator_control(singleton) VALUES(true) ON CONFLICT DO NOTHING;`+supportTables, "@", a.db.schema))
	return e
}
func (a *Engine) operatorLog(ctx context.Context, tx *sql.Tx, actor, action string, grant int64) error {
	_, e := tx.ExecContext(ctx, "INSERT INTO "+a.db.schema+"operator_audit(actor,action,grant_id) VALUES($1,$2,$3)", actor, action, grant)
	return e
}
func (a *Engine) supportHistory(ctx context.Context) (Row, error) {
	ns := a.db.schema
	rows, e := a.db.QueryContext(ctx, "SELECT id,operator_name,ticket,resource,record,expires,author,revoked,reveal,NOT revoked AND expires>clock_timestamp() FROM "+ns+"support_grant ORDER BY id DESC LIMIT 100")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var grants []SupportGrant
	for rows.Next() {
		var g SupportGrant
		if e = rows.Scan(&g.ID, &g.Operator, &g.Ticket, &g.Resource, &g.Record, &g.Until, &g.Author, &g.Revoked, &g.Reveal, &g.Active); e != nil {
			return nil, e
		}
		grants = append(grants, g)
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	rows, e = a.db.QueryContext(ctx, "SELECT at,actor,action,grant_id FROM "+ns+"operator_audit ORDER BY id DESC LIMIT 200")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var events []SupportEvent
	for rows.Next() {
		var event SupportEvent
		if e = rows.Scan(&event.At, &event.Actor, &event.Action, &event.Grant); e != nil {
			return nil, e
		}
		if code, yes := strings.CutPrefix(event.Action, "reply:"); yes {
			party, text := "Customer", customerReplies[code]
			if strings.HasPrefix(event.Actor, "operator/") {
				party, text = "Support", deskReplies[code]
			}
			for i := range grants {
				if grants[i].ID == event.Grant && len(grants[i].Updates) < 30 {
					grants[i].Updates = append(grants[i].Updates, CaseUpdate{event.At, party, text})
					break
				}
			}
		}
		events = append(events, event)
	}
	var paused bool
	if e = rows.Err(); e != nil {
		return nil, e
	}
	if e = a.db.QueryRowContext(ctx, "SELECT paused FROM "+ns+"operator_control").Scan(&paused); e != nil {
		return nil, e
	}
	return Row{"Grants": grants, "Events": events, "Paused": paused}, nil
}
func (a *Engine) supportChange(ctx context.Context, in SupportCommand, admin string) (Row, error) {
	ns := a.db.schema
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if e = a.guardVersion(ctx, tx); e != nil {
		return nil, e
	}
	switch in.Op {
	case "grant":
		r := a.resource(in.Resource)
		x := a.state.find(in.Resource, in.Record)
		if r == nil || x == nil || !ident.MatchString(in.Operator) || !releaseLabel.MatchString(in.Ticket) || in.Minutes < 1 || in.Minutes > 30 {
			return nil, forbidden
		}
		if in.Reveal != "" {
			f := r.field(in.Reveal)
			if f == nil || !f.personal() || f.Private || f.Privacy == nil || f.Privacy.Class != "personal" {
				return nil, forbidden
			}
		}
		e = tx.QueryRowContext(ctx, `INSERT INTO `+ns+`support_grant(operator_name,ticket,resource,record,expires,author,reveal,catalog,record_version)
 VALUES($1,$2,$3,$4,clock_timestamp()+$5*interval '1 minute',$6,$7,$8,$9) RETURNING id`, in.Operator, in.Ticket, in.Resource, in.Record, in.Minutes, admin, in.Reveal, a.version, num(x["version"])).Scan(&in.Grant)
		if e == nil && in.Session != "" {
			if err := a.attachFrames(ctx, tx, in, admin); err != nil {
				return nil, err
			}
		}
	case "reply":
		if customerReplies[in.Reply] == "" {
			return nil, forbidden
		}
		var resource string
		var record, version int
		e = tx.QueryRowContext(ctx, "SELECT resource,record,record_version FROM "+ns+"support_grant WHERE id=$1 AND catalog=$2 AND NOT revoked AND expires>clock_timestamp() FOR UPDATE", in.Grant, a.version).Scan(&resource, &record, &version)
		if e != nil || num(a.state.find(resource, record)["version"]) != version {
			return nil, forbidden
		}
		in.Op = "reply:" + in.Reply
	case "revoke":
		e = tx.QueryRowContext(ctx, "UPDATE "+ns+"support_grant SET revoked=true WHERE id=$1 AND NOT revoked RETURNING id", in.Grant).Scan(&in.Grant)
		if e == nil {
			_, e = tx.ExecContext(ctx, "DELETE FROM "+ns+"support_frame WHERE grant_id=$1", in.Grant)
		}
	case "resume":
		in.Grant = 0
		_, e = tx.ExecContext(ctx, "UPDATE "+ns+"operator_control SET paused=false")
	default:
		return nil, forbidden
	}
	if e != nil {
		return nil, conflict
	}
	if e = a.operatorLog(ctx, tx, "tenant/"+admin, in.Op, in.Grant); e != nil {
		return nil, e
	}
	return Row{"op": in.Op, "grant": in.Grant}, tx.Commit()
}
func (a *Engine) supportHTTP(w http.ResponseWriter, r *http.Request, id Identity) {
	if a.db == nil || a.opt.Tenant == "" || id.Role != "admin" || id.Login == "" {
		result(w, nil, forbidden)
		return
	}
	var v Row
	var e error
	switch r.Method {
	case "GET":
		v, e = a.supportHistory(r.Context())
	case "POST":
		var in SupportCommand
		b, err := io.ReadAll(r.Body)
		if err != nil || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || strictJSON(b, &in) != nil || in.Session != "" && !id.Replay {
			result(w, nil, forbidden)
			return
		}
		v, e = a.supportChange(r.Context(), in, id.Login)
	default:
		w.WriteHeader(405)
		return
	}
	if e != nil && e != forbidden && e != conflict {
		http.Error(w, "operator history unavailable", 503)
		return
	}
	result(w, v, e)
}
func (a *Engine) fleetReport(ctx context.Context, counted bool) (*TenantReport, error) {
	v := &TenantReport{Tenant: a.opt.Tenant, Application: a.config.Name, Release: a.releaseName(), Catalog: a.version, Revision: a.state.Revision, Zone: a.location().String(), At: time.Now().UTC()}
	v.Features = a.features()
	if s := a.state.Subscription; s != nil {
		v.Plan = s.Offer
		v.MRR = int64(a.config.Offers[s.Offer].MonthlyCents)
		if !v.At.Before(s.Until) {
			v.Plan = "expired"
			v.MRR = 0
		}
	}
	for _, j := range a.state.Jobs {
		switch j.Status {
		case "pending":
			v.Pending++
		case "failed", "dead":
			v.Failed++
		}
	}
	v.Feedback = len(a.state.Feedback)
	ns := a.db.schema
	e := a.db.QueryRowContext(ctx, `SELECT (SELECT paused FROM `+ns+`operator_control),count(*),count(*) FILTER(WHERE NOT pass)
 FROM (SELECT pass FROM `+ns+`evaluation_run WHERE source='live' AND `+a.retained()+` ORDER BY id DESC LIMIT 100) recent`).Scan(&v.Paused, &v.Trials, &v.Misses)
	if e != nil {
		return nil, e
	}
	e = a.db.QueryRowContext(ctx, "SELECT count(*) FILTER(WHERE status='dead'),count(*) FILTER(WHERE status='ready' AND next_attempt<now()-interval '5 minutes') FROM "+ns+"outbox").Scan(&v.Dead, &v.Overdue)
	if e != nil {
		return nil, e
	}
	if v.Health, e = a.health(ctx, !counted); e != nil {
		return nil, e
	}
	if v.Failed > 0 {
		v.Issues = append(v.Issues, "Failed jobs")
	}
	if v.Misses > 0 {
		v.Issues = append(v.Issues, "Missed outcomes")
	}
	if v.Dead+v.Overdue > 0 {
		v.Issues = append(v.Issues, "Delivery backlog")
	}
	if v.Plan == "expired" {
		v.Issues = append(v.Issues, "Expired subscription")
	}
	if v.Paused {
		v.Issues = append(v.Issues, "Automation paused")
	}
	v.Issues = append(v.Issues, v.Health.issues()...)
	return v, nil
}
func (a *Engine) operate(ctx context.Context, c *fleetCall) error {
	if c.Tenant != a.opt.Tenant || a.db == nil {
		return forbidden
	}
	if c.Op == "rollout" {
		return a.applyDirective(ctx, c)
	}
	done, e := a.acquire(!a.distant())
	if e != nil {
		return e
	}
	defer done()
	if c.Op == "report" {
		c.Report, e = a.fleetReport(ctx, c.Counted)
		return e
	}
	if c.Op == "visit" {
		return a.deskVisit(ctx, c)
	}
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = a.guardVersion(ctx, tx); e != nil {
		return e
	}
	ns := a.db.schema
	switch c.Op {
	case "pause":
		if _, e = tx.ExecContext(ctx, "UPDATE "+ns+"operator_control SET paused=true"); e != nil {
			return e
		}
	case "support":
		v := &SupportRecord{Grant: c.Grant, Tenant: c.Tenant, Replies: deskReplies}
		var reveal string
		var version int
		e = tx.QueryRowContext(ctx, `SELECT resource,record,ticket,expires,reveal,record_version FROM `+ns+`support_grant WHERE id=$1 AND operator_name=$2 AND catalog=$3 AND NOT revoked AND expires>clock_timestamp() FOR UPDATE`, c.Grant, c.Operator, a.version).Scan(&v.Resource, &v.Record, &v.Ticket, &v.Until, &reveal, &version)
		if e != nil {
			return forbidden
		}
		r := a.resource(v.Resource)
		x := a.state.find(v.Resource, v.Record)
		if r == nil || x == nil || num(x["version"]) != version {
			return forbidden
		}
		var rev int
		if e = tx.QueryRowContext(ctx, "SELECT revision FROM "+ns+"registry WHERE id=1 FOR SHARE").Scan(&rev); e != nil || rev != a.state.Revision {
			return conflict
		}
		for _, f := range r.Fields {
			if f.Private {
				continue
			}
			value := "••••"
			if f.Name == reveal && f.personal() && f.Privacy != nil && f.Privacy.Class == "personal" {
				value = fmt.Sprint(x[f.Key])
			} else if !f.historyExcluded() && len(f.Enum) > 0 && slices.Contains(f.Enum, fmt.Sprint(x[f.Key])) {
				value = fmt.Sprint(x[f.Key])
			}
			v.Fields = append(v.Fields, Row{"field": f.Name, "label": f.Label, "value": value})
		}
		if c.Reply != "" {
			if deskReplies[c.Reply] == "" {
				return forbidden
			}
			if e = a.operatorLog(ctx, tx, "operator/"+c.Operator, "reply:"+c.Reply, c.Grant); e != nil {
				return e
			}
		}
		v.Updates, e = a.caseTimeline(ctx, tx, c.Grant)
		if e != nil {
			return e
		}
		v.Frames, e = a.caseFrames(ctx, tx, c.Grant)
		if e != nil {
			return e
		}
		if len(v.Frames) > 0 {
			if e = a.operatorLog(ctx, tx, "operator/"+c.Operator, "frames-viewed", c.Grant); e != nil {
				return e
			}
		}
		c.Record = v
	default:
		return forbidden
	}
	if e = a.operatorLog(ctx, tx, "operator/"+c.Operator, c.Op, c.Grant); e != nil {
		return e
	}
	return tx.Commit()
}

// The call is carried only by an in-process context. Tenant HTTP handlers
// never accept operator credentials, tenant overrides or remote RPC commands.
type operatorSink struct{ h http.Header }

func (s operatorSink) Header() http.Header       { return s.h }
func (operatorSink) Write(p []byte) (int, error) { return len(p), nil }
func (operatorSink) WriteHeader(int)             {}

type operatorPage struct {
	Days                 []FleetDay
	Directives           []Directive
	MRR                  int64
	Movements            []Movement
	Stale                []string
	Stored               bool
	Attention            int
	Login, Role, Notice  string
	Reports              []*TenantReport
	Offline              []string
	Record               *SupportRecord
	Total, Misses, Count int
	Suppressed           bool
	Ask                  *SupportAsk
	// Place is the tenant that support looks at, and Enter its address.
	Place, Enter string
	// Spaces are the workspaces from the sign-up, and Turns who stopped, started
	// or retried one.
	Spaces     []*DeskSpace
	Turns      []SpaceTurn
	Workspaces bool
	Since      time.Time
}

//go:embed operator.html
var operatorHTML string
var operatorPageTemplate = template.Must(template.New("operator").Funcs(template.FuncMap{"price": func(c int64) string { return fmt.Sprintf("$%d.%02d", c/100, c%100) }, "size": sizeText}).Parse(operatorHTML))

func OperatorFleet(next http.Handler, hosts map[string]string, d OperatorDirectory) (http.Handler, error) {
	if d.StoreEnv != "" && d.Portfolio == nil {
		return nil, fmt.Errorf("portfolio store not connected")
	}
	if d.Host == "" || strings.ContainsAny(d.Host, "/: @*") || d.Host != strings.ToLower(d.Host) || len(d.Users) == 0 {
		return nil, fmt.Errorf("invalid operator origin")
	}
	directory := map[string]string{}
	for host, key := range hosts {
		if host == d.Host || directory[key] != "" || key == "" {
			return nil, fmt.Errorf("ambiguous operator directory")
		}
		directory[key] = host
	}
	pages, err := d.statusPages(directory)
	if err != nil {
		return nil, err
	}
	users := map[string]Operator{}
	secrets := map[string]bool{}
	for _, u := range d.Users {
		if !ident.MatchString(u.Login) || users[u.Login].Login != "" || len(u.Secret) < 24 || secrets[u.Secret] || !slices.Contains([]string{"support", "operations", "aggregate"}, u.Role) || len(u.Tenants) == 0 && !u.Workspaces || u.Workspaces && (d.Hall == nil || u.Role == "aggregate") {
			return nil, fmt.Errorf("invalid operator")
		}
		seen := map[string]bool{}
		for _, k := range u.Tenants {
			if directory[k] == "" || seen[k] {
				return nil, fmt.Errorf("unknown or duplicate assignment")
			}
			seen[k] = true
		}
		users[u.Login] = u
		secrets[u.Secret] = true
	}
	faults := &faultWatch{since: time.Now()}
	place := func(ctx context.Context, u Operator, k string) string {
		if slices.Contains(u.Tenants, k) {
			return directory[k]
		}
		if u.Workspaces {
			return d.Hall.place(ctx, k)
		}
		return ""
	}
	desk := http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		// With no-referrer a browser hides where the desk's own forms come from,
		// and they would be refused.
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if o := r.Header.Get("Origin"); o != "" && o != "https://"+r.Host && o != "http://"+r.Host {
			result(w, nil, forbidden)
			return
		}
		if page := pages[r.URL.Path]; page != nil && r.Method == "GET" {
			page(w, r)
			return
		}
		login, secret, ok := r.BasicAuth()
		u := users[login]
		one, two := sha256.Sum256([]byte(secret)), sha256.Sum256([]byte(u.Secret))
		if !ok || u.Login == "" || subtle.ConstantTimeCompare(one[:], two[:]) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="Operator"`)
			http.Error(w, "Operator sign-in required", 401)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		call := func(k, op string, id int64, change ...any) *fleetCall {
			c := &fleetCall{Tenant: k, Op: op, Grant: id, Operator: u.Login, Err: forbidden}
			target := place(ctx, u, k)
			if target == "" || ctx.Err() != nil {
				return c
			}
			if op == "support" {
				c.Reply = r.PostForm.Get("reply")
			}
			if len(change) == 1 {
				c.Directive, _ = change[0].(*Directive)
				c.Ask, _ = change[0].(*SupportAsk)
			}
			req := &http.Request{Method: "GET", URL: &url.URL{Path: "/"}, Host: target, Header: make(http.Header)}
			next.ServeHTTP(operatorSink{make(http.Header)}, req.WithContext(context.WithValue(ctx, fleetKey{}, c)))
			return c
		}
		p := operatorPage{Login: u.Login, Role: u.Role, Workspaces: u.Workspaces, Since: faults.since}
		switch {
		case r.Method == "GET" && (r.URL.Path == "/" || r.URL.Path == "/api/portfolio"):
			if u.Role == "aggregate" && len(u.Tenants) < 5 {
				p.Suppressed = true
				break
			}
			var stored map[string]*TenantReport
			if hub := d.Portfolio; hub != nil {
				p.Stored = true
				var err error
				stored, err = hub.reports(ctx, u.Tenants)
				if err == nil && u.Role == "operations" {
					p.Movements, err = hub.movements(ctx, u.Tenants)
					if err == nil {
						p.Days, err = hub.days(ctx, u.Tenants)
					}
				}
				if err != nil {
					http.Error(w, "Portfolio unavailable", 503)
					return
				}
			}
			for _, k := range u.Tenants {
				c := &fleetCall{Report: stored[k]}
				if !p.Stored {
					c = call(k, "report", 0)
				}
				if c.Err != nil || c.Report == nil || c.Report.Stale {
					if u.Role == "aggregate" {
						p.Suppressed = true
						p.Total = 0
						p.Misses = 0
						p.Count = 0
						break
					}
					if c.Report != nil && c.Report.Stale {
						p.Stale = append(p.Stale, k)
					} else {
						p.Offline = append(p.Offline, k)
					}
					continue
				}
				p.Count++
				p.Total += c.Report.Trials
				p.Misses += c.Report.Misses
				if u.Role != "aggregate" {
					if c.Report.Faults = faults.count(k, time.Now()); c.Report.Faults >= manyFaults {
						c.Report.Issues = append(c.Report.Issues, faultsText(c.Report.Faults))
					}
					if c.Report.Refused = refusedWork.count(k, time.Now()); c.Report.Refused > 0 {
						c.Report.Issues = append(c.Report.Issues, refusedText(c.Report.Refused))
					}
					if len(c.Report.Issues) > 0 {
						p.Attention++
					}
					if u.Role == "operations" {
						p.MRR += c.Report.MRR
					} else {
						c.Report.MRR = 0
					}
					p.Reports = append(p.Reports, c.Report)
				}
			}
			if u.Workspaces {
				var err error
				if p.Spaces, err = d.Hall.spaces(ctx, d, faults); err == nil && u.Role == "operations" {
					p.Turns, err = d.Hall.turns(ctx, 30)
				}
				if err != nil {
					http.Error(w, "Workspaces unavailable", 503)
					return
				}
				for _, s := range p.Spaces {
					if len(s.Issues) > 0 {
						p.Attention++
					}
					if s.Report != nil && u.Role != "operations" {
						s.Report.MRR = 0
					}
				}
			}
		case r.Method == "POST" && r.URL.Path == "/workspace":
			r.Body = http.MaxBytesReader(w, r.Body, 2048)
			if u.Role != "operations" || !u.Workspaces || r.Header.Get("Origin") == "" || r.ParseForm() != nil {
				result(w, nil, forbidden)
				return
			}
			word, do := r.PostForm.Get("word"), r.PostForm.Get("do")
			if !spaceWord.MatchString(word) || r.PostForm.Get("confirm") != word {
				w.WriteHeader(422)
				p.Notice = "Nothing changed. Type the address of the workspace to confirm."
				break
			}
			switch err := d.Hall.Turn(ctx, word, do, u.Login); {
			case errors.Is(err, conflict):
				w.WriteHeader(409)
				p.Notice = "Nothing changed. Somebody else may have been first, so look at the desk again."
			case err != nil:
				http.Error(w, "Workspaces unavailable", 503)
				return
			default:
				p.Notice = map[string]string{"stop": word + " is stopped. Everything in it is kept, and people read that it is stopped.", "start": word + " is open again.", "retry": word + " is being made again."}[do]
			}
		case r.Method == "POST" && r.URL.Path == "/rollout":
			if u.Role != "operations" || r.Header.Get("Origin") == "" {
				result(w, nil, forbidden)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 32768)
			if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				raw, err := io.ReadAll(r.Body)
				if err != nil || strictJSON(raw, &p.Directives) != nil {
					result(w, nil, forbidden)
					return
				}
			} else {
				if r.ParseForm() != nil || r.PostForm.Get("confirm") != "apply" {
					result(w, nil, forbidden)
					return
				}
				percent, e1 := strconv.Atoi(r.PostForm.Get("percent"))
				generation, e2 := strconv.Atoi(r.PostForm.Get("generation"))
				catalog, e3 := strconv.ParseInt(r.PostForm.Get("catalog"), 10, 64)
				if e1 != nil || e2 != nil || e3 != nil {
					result(w, nil, forbidden)
					return
				}
				p.Directives = []Directive{{Key: r.PostForm.Get("key"), Target: r.PostForm.Get("target"), Tenant: r.PostForm.Get("tenant"), Catalog: catalog, Generation: generation, Percent: percent}}
			}
			if len(p.Directives) == 0 || len(p.Directives) > 50 {
				result(w, nil, forbidden)
				return
			}
			seen := map[string]bool{}
			for _, item := range p.Directives {
				if !slices.Contains(u.Tenants, item.Tenant) || item.Status != "" || item.Percent < 0 || item.Percent > 100 || !ident.MatchString(item.Key) || seen[item.Tenant] {
					result(w, nil, forbidden)
					return
				}
				seen[item.Tenant] = true
			}
			for i := range p.Directives {
				item := &p.Directives[i]
				c := call(item.Tenant, "rollout", 0, item)
				item.Status = "unconfirmed"
				if c.Err == nil {
					item.Status = "applied"
				} else if c.Err == conflict {
					item.Status = "stale"
				}
			}
		case r.Method == "POST" && (r.URL.Path == "/support" || r.URL.Path == "/pause"):
			if r.Header.Get("Origin") == "" {
				result(w, nil, forbidden)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 2048)
			if r.ParseForm() != nil {
				result(w, nil, forbidden)
				return
			}
			id, _ := strconv.ParseInt(r.PostForm.Get("grant"), 10, 64)
			op := strings.TrimPrefix(r.URL.Path, "/")
			if op == "pause" && !slices.Contains(u.Tenants, r.PostForm.Get("tenant")) {
				result(w, nil, forbidden)
				return
			}
			if op == "pause" && (u.Role != "operations" || r.PostForm.Get("confirm") != "pause") || op == "support" && (u.Role != "support" || id < 1) {
				result(w, nil, forbidden)
				return
			}
			c := call(r.PostForm.Get("tenant"), op, id)
			if c.Err != nil {
				result(w, nil, forbidden)
				return
			}
			p.Record = c.Record
			if op == "pause" {
				p.Notice = "Automation paused. Only a tenant administrator can resume writes."
			}
		case u.Role == "support" && r.URL.Path == "/visits" && (r.Method == "GET" || r.Method == "POST"):
			p.Ask, p.Place = &SupportAsk{Do: "look"}, r.URL.Query().Get("tenant")
			if r.Method == "POST" {
				r.Body = http.MaxBytesReader(w, r.Body, 4096)
				if r.Header.Get("Origin") == "" || r.ParseForm() != nil {
					result(w, nil, forbidden)
					return
				}
				form := r.PostForm
				p.Place = form.Get("tenant")
				minutes, _ := strconv.Atoi(form.Get("minutes"))
				visit, _ := strconv.ParseInt(form.Get("visit"), 10, 64)
				p.Ask = &SupportAsk{Do: form.Get("do"), Ticket: form.Get("ticket"), Reason: form.Get("reason"), Minutes: minutes, Visit: visit}
			}
			if c := call(p.Place, "visit", 0, p.Ask); c.Err != nil {
				result(w, nil, forbidden)
				return
			}
			if p.Ask.Key != "" {
				// The browser takes the key to the workspace itself.
				place := place(ctx, u, p.Place)
				if _, port, e := net.SplitHostPort(r.Host); e == nil {
					place += ":" + port
				}
				scheme := "http://"
				if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" || strings.HasPrefix(r.Header.Get("Origin"), "https://") {
					scheme = "https://"
				}
				p.Enter = scheme + place + "/support/enter"
				w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self' "+scheme+place+"; frame-ancestors 'none'; base-uri 'none'")
			}
		default:
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/api/portfolio" || strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || r.Header.Get("Accept") == "application/json" {
			reply(w, p)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		operatorPageTemplate.Execute(w, p)
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.ToLower(strings.Split(r.Host, ":")[0]) != d.Host {
			// A workspace looks itself where a request comes from, because some
			// have to come from elsewhere, such as the key of support.
			faults.watch(next, w, r, func() string {
				host := strings.ToLower(strings.Split(r.Host, ":")[0])
				if k := hosts[host]; k != "" || d.Hall == nil {
					return k
				}
				if s, ok := d.Hall.Find(context.WithoutCancel(r.Context()), host); ok {
					return tenantOf(s.Word)
				}
				return ""
			})
			return
		}
		desk.ServeHTTP(w, r)
	}), nil
}

// Only a named tenant administrator can approve a support session or lift a pause.
func (a *Engine) supportPage(w http.ResponseWriter, r *http.Request, id Identity) {
	if a.db == nil || a.opt.Tenant == "" || id.Role != "admin" || id.Login == "" {
		result(w, nil, forbidden)
		return
	}
	if r.Method == "POST" {
		if r.Header.Get("Origin") == "" || r.ParseForm() != nil {
			result(w, nil, forbidden)
			return
		}
		n, _ := strconv.Atoi(r.PostForm.Get("minutes"))
		record, _ := strconv.Atoi(r.PostForm.Get("record"))
		grant, _ := strconv.ParseInt(r.PostForm.Get("grant"), 10, 64)
		in := SupportCommand{Reply: r.PostForm.Get("reply"), Session: r.PostForm.Get("session"), Op: r.PostForm.Get("op"), Operator: r.PostForm.Get("operator"), Resource: r.PostForm.Get("resource"), Ticket: r.PostForm.Get("ticket"), Minutes: n, Record: record, Grant: grant, Reveal: r.PostForm.Get("reveal")}
		if in.Session != "" && (!id.Replay || r.PostForm.Get("share") != "frames") {
			result(w, nil, forbidden)
			return
		}
		if in.Reveal != "" && r.PostForm.Get("confirm") != "reveal" {
			http.Error(w, "Confirm the one-field disclosure before granting access.", 422)
			return
		}
		_, e := a.supportChange(r.Context(), in, id.Login)
		if e != nil {
			http.Error(w, "Access change refused. Check the resource, record, operator and field.", 422)
			return
		}
		http.Redirect(w, r, "/platform/access", 303)
		return
	}
	if r.Method != "GET" {
		w.WriteHeader(405)
		return
	}
	v, e := a.supportHistory(r.Context())
	if e != nil {
		http.Error(w, "Cannot retrieve access history", 503)
		return
	}
	v["Replies"] = customerReplies
	v["Replay"] = id.Replay
	v["Resources"] = a.model
	v["Tenant"] = a.opt.Tenant
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	supportTemplate.Execute(w, v)
}

var supportTemplate = template.Must(template.New("access").Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Support access</title><link rel="stylesheet" href="/guide.css"><body><header><a href="/platform">← Operations</a></header><main>
<small>{{.Tenant}} · Administrator</small><h1>Support access</h1>
{{if .Paused}}<form method="post"><p>Automated writes have been paused. Resuming keeps the individual agent approval rules in place.</p><button name="op" value="resume">Resume automation</button></form>{{end}}
<p>Grant one operator temporary read access to one record. Only predefined choices are visible by default. The operator will need the grant number below.</p>
<form method="post"><p><label>Operator login <input name="operator" required></label> <label>Case reference <input name="ticket" maxlength="48" required></label></p>
<p><label>Resource <select name="resource">{{range .Resources}}<option>{{.Route}}</option>{{end}}</select></label>
<label>Record number <input type="number" name="record" min="1" required></label>
<label>Minutes <input type="number" name="minutes" value="10" min="1" max="30" required></label></p>
<details><summary>Optional disclosure of one personal field</summary><p>Leave blank for masked access. Enter the exact column and confirm only if this case requires the value. Private fields remain hidden.</p><input aria-label="Personal column" name="reveal"><label><input type="checkbox" name="confirm" value="reveal"> Allow disclosure</label></details>
{{if .Replay}}<details><summary>Attach interaction history</summary><p>Share up to 30 existing wireframes from this session, including interactions outside the selected record. No future events. Leave the personal field blank.</p><label>Session from Observe <input name="session" maxlength="24"></label><label><input type="checkbox" name="share" value="frames"> Share these frames</label></details>{{end}}
<button name="op" value="grant">Grant read access</button></form>
<h2>Recent grants</h2>{{range .Grants}}<article><strong>#{{.ID}} · {{.Operator}} · {{.Ticket}}</strong><p>{{.Resource}} #{{.Record}} · {{or .Reveal "Masked"}} · expires {{.Until.UTC.Format "02 Jan 2006 15:04 UTC"}}</p>
{{range .Updates}}<p>{{.At.UTC.Format "15:04 UTC"}} · {{.Party}} · {{.Text}}</p>{{end}}
{{if .Revoked}}Revoked{{else if not .Active}}Expired{{else}}<form method="post"><input type="hidden" name="grant" value="{{.ID}}"><label>Case update <select name="reply">{{range $code,$text:=$.Replies}}<option value="{{$code}}">{{$text}}</option>{{end}}</select></label><button name="op" value="reply">Send update</button></form><form method="post"><input type="hidden" name="op" value="revoke"><button name="grant" value="{{.ID}}">Revoke</button></form>{{end}}</article>{{else}}<p>No grants.</p>{{end}}
<h2>Access history</h2>{{range .Events}}<p>{{.At.UTC.Format "02 Jan 2006 15:04 UTC"}} · {{.Actor}} · {{.Action}} {{if .Grant}}#{{.Grant}}{{end}}</p>{{end}}</main></body></html>`))
