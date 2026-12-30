package binnenkern

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// Health tells whether a workspace works, for whoever runs the service. It has
// counts, a size and a day, and never a text, a name or a record.
type Health struct {
	// EmailsFailed are those of the last week that were given up, RunsFailed the
	// automations that failed in that week, and SchedulesFailed the schedules
	// whose last run left something undone.
	EmailsFailed, RunsFailed, SchedulesFailed int
	// LastUse is the last day on which somebody signed in or saved something.
	LastUse string `json:",omitempty"`
	// Bytes is what the workspace takes in PostgreSQL, without its files.
	Bytes int64
	// Room is how much of the allowed number of records in memory is taken, in
	// percent. A workspace above 100 does not open again.
	Room int
}

const (
	healthFor = 5 * time.Minute
	fullRoom  = 90
	// manyFaults is how many answers with a fault in a day need a look.
	manyFaults = 5
)

type keptHealth struct {
	v  *Health
	at time.Time
}

func (h *Health) issues() (out []string) {
	if h == nil {
		return nil
	}
	note := func(n int, one, more string) {
		if n == 1 {
			out = append(out, one)
		} else if n > 1 {
			out = append(out, fmt.Sprintf(more, n))
		}
	}
	note(h.EmailsFailed, "1 email could not be sent in the last week", "%d emails could not be sent in the last week")
	note(h.RunsFailed, "1 automation failed in the last week", "%d automations failed in the last week")
	note(h.SchedulesFailed, "The last run of 1 schedule left something undone", "The last runs of %d schedules left something undone")
	if h.Room >= fullRoom {
		out = append(out, fmt.Sprintf("%d%% of the records it may keep in memory are there", h.Room))
	}
	return out
}

// health counts. Lists can be long and reports go out every half minute, so a
// worker reuses what it counted some minutes ago.
func (a *Engine) health(ctx context.Context, again bool) (*Health, error) {
	if k := a.counted.Load(); k != nil && !again && time.Since(k.at) < healthFor {
		return k.v, nil
	}
	v := &Health{}
	if limit := a.opt.MaxResidentRows; limit > 0 {
		n := 0
		for _, rows := range a.state.Rows {
			if len(rows) <= a.keeps() {
				n += len(rows)
			}
		}
		v.Room = n * 100 / limit
	}
	names := []string{a.storeName()}
	for _, c := range a.state.Companies {
		names = append(names, storeName(a.config.Name, c.Word))
	}
	since := a.now().UTC().AddDate(0, 0, -7).Format(time.DateOnly)
	for _, name := range names {
		if e := a.healthIn(ctx, v, "bk_"+name, since); e != nil {
			return nil, e
		}
	}
	a.counted.Store(&keptHealth{v, time.Now()})
	return v, nil
}

func (a *Engine) healthIn(ctx context.Context, v *Health, schema, since string) error {
	ns := q(schema) + "."
	there := func(table string) (ok bool, e error) {
		e = a.db.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", ns+q(table)).Scan(&ok)
		return ok, e
	}
	// A list can be missing in a company that did not open since it was added.
	count := func(to *int, route, text string, args ...any) error {
		r := a.resource(route)
		if r == nil {
			return nil
		}
		ok, e := there(r.Table)
		if e != nil || !ok {
			return e
		}
		n := 0
		e = a.db.QueryRowContext(ctx, strings.ReplaceAll(text, "@", ns+q(r.Table)), args...).Scan(&n)
		*to += n
		return e
	}
	// These times are texts that start with the day.
	if a.config.Mail != nil {
		m := a.config.Mail.Emails
		if e := count(&v.EmailsFailed, m.Resource, "SELECT count(*) FROM @ WHERE "+q(m.Status)+"=$1 AND left("+q(m.At)+"::text,10)>=$2", mailFailed, since); e != nil {
			return e
		}
	}
	if c := a.config.Automations; c != nil {
		if e := count(&v.RunsFailed, c.Runs.Resource, "SELECT count(*) FROM @ WHERE "+q(c.Runs.Status)+"=$1 AND left("+q(c.Runs.At)+"::text,10)>=$2", runFailed, since); e != nil {
			return e
		}
	}
	if c := a.config.Schedules; c != nil {
		id := q(a.resource(c.Log.Resource).prefix() + "_id")
		if e := count(&v.SchedulesFailed, c.Log.Resource, "SELECT count(*) FROM (SELECT DISTINCT ON ("+q(c.Log.Schedule)+") "+q(c.Log.Failed)+" AS failed FROM @ WHERE "+q(c.Log.Status)+" IN ($1,$2) ORDER BY "+q(c.Log.Schedule)+","+id+" DESC) x WHERE failed>0", scheduleRan, scheduleRunning); e != nil {
			return e
		}
	}
	var size int64
	if e := a.db.QueryRowContext(ctx, "SELECT coalesce(sum(pg_total_relation_size(c.oid)),0)::bigint FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname=$1 AND c.relkind IN ('r','m')", schema).Scan(&size); e != nil {
		return e
	}
	v.Bytes += size
	used := "SELECT coalesce(to_char(max(recorded) AT TIME ZONE 'UTC','YYYY-MM-DD'),'') FROM (SELECT recorded,origin FROM " + ns + "commits ORDER BY revision DESC LIMIT 2000) x WHERE origin ~ '^(POST|PATCH|PUT|DELETE) '"
	for _, look := range []struct{ table, text string }{{"commits", used}, {"access_session", "SELECT coalesce(to_char(max(seen) AT TIME ZONE 'UTC','YYYY-MM-DD'),'') FROM " + ns + "access_session"}} {
		ok, e := there(look.table)
		if e != nil {
			return e
		}
		day := ""
		if ok {
			if e = a.db.QueryRowContext(ctx, look.text).Scan(&day); e != nil {
				return e
			}
		}
		v.LastUse = max(v.LastUse, day)
	}
	return nil
}

// faultWatch counts by the hour which workspaces answered with a fault. It
// knows no address, person or text, and forgets everything after a day or when
// the server stops.
type faultWatch struct {
	mu    sync.Mutex
	since time.Time
	of    map[string]*[24]hourOfFaults
}
type hourOfFaults struct {
	hour int64
	n    int
}

func (f *faultWatch) add(tenant string, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.of == nil {
		f.of = map[string]*[24]hourOfFaults{}
	}
	if f.of[tenant] == nil {
		f.of[tenant] = &[24]hourOfFaults{}
	}
	hour := now.Unix() / 3600
	h := &f.of[tenant][hour%24]
	if h.hour != hour {
		*h = hourOfFaults{hour: hour}
	}
	h.n++
}
func (f *faultWatch) count(tenant string, now time.Time) (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if hours := f.of[tenant]; hours != nil {
		for _, h := range hours {
			if h.hour > now.Unix()/3600-24 {
				n += h.n
			}
		}
	}
	return n
}

// watched notes the code of an answer.
type watched struct {
	http.ResponseWriter
	code int
}

func (w *watched) WriteHeader(code int) {
	// What comes before the answer, such as 103, is not it.
	if w.code == 0 && code >= 200 {
		w.code = code
	}
	w.ResponseWriter.WriteHeader(code)
}
func (w *watched) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// watch serves a request, and calls fault when the answer was one of the server.
func (f *faultWatch) watch(next http.Handler, w http.ResponseWriter, r *http.Request, tenant func() string) {
	out := &watched{ResponseWriter: w}
	defer func() {
		v := recover()
		if out.code >= 500 || v != nil && v != http.ErrAbortHandler {
			if k := tenant(); k != "" {
				f.add(k, time.Now())
			}
		}
		if v != nil {
			panic(v)
		}
	}()
	next.ServeHTTP(out, r)
}

// KeptReports holds the last report of every workspace in memory. It is for a
// server without a database for its operators.
func KeptReports(maxAge time.Duration) *Portfolio {
	return &Portfolio{age: maxAge, kept: map[string][]byte{}}
}

func (p *Portfolio) keep(v *TenantReport) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.kept[v.Tenant] = []byte(encode(v))
}
func (p *Portfolio) keptReports(keys []string) (map[string]*TenantReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := map[string]*TenantReport{}
	for _, key := range keys {
		if raw := p.kept[key]; raw != nil {
			v := &TenantReport{}
			if e := json.Unmarshal(raw, v); e != nil {
				return nil, e
			}
			v.Stale = time.Since(v.At) > p.age
			out[key] = v
		}
	}
	return out, nil
}

// DeskSpace is a workspace from the sign-up as an operator sees it. Who made it
// and why it could not be made are not there, because those can name a person.
type DeskSpace struct {
	Word, Tenant, Status string
	Created              time.Time
	Faults               int
	Report               *TenantReport
	Issues               []string
	// Do is what an operator can do with it now: stop, start, retry or nothing.
	Do string
}

func (h *Hall) spaces(ctx context.Context, d OperatorDirectory, faults *faultWatch) ([]*DeskSpace, error) {
	out, keys, now := []*DeskSpace{}, []string{}, time.Now()
	for word, w := range h.List(ctx) {
		s := &DeskSpace{Word: word, Tenant: tenantOf(word), Status: w.Status, Created: w.Created}
		s.Do = map[string]string{spaceReady: "stop", spaceStopped: "start", spaceFailed: "retry"}[w.Status]
		out, keys = append(out, s), append(keys, s.Tenant)
	}
	reports := map[string]*TenantReport{}
	if d.Reports != nil {
		var e error
		if reports, e = d.Reports.reports(ctx, keys); e != nil {
			return nil, e
		}
	}
	for _, s := range out {
		switch s.Status {
		case spaceFailed:
			s.Issues = append(s.Issues, "It could not be made. The command binnenkern workspaces says why")
		case spaceWaiting, spaceMaking:
			if now.Sub(s.Created) > 10*time.Minute {
				s.Issues = append(s.Issues, "It is still waiting to be made")
			}
		case spaceReady:
			s.Faults = faults.count(s.Tenant, now)
			s.Report = reports[s.Tenant]
			switch {
			case s.Report == nil && now.Sub(s.Created) > d.Reports.lateAfter() && now.Sub(faults.since) > d.Reports.lateAfter():
				s.Issues = append(s.Issues, "It gives no report")
			case s.Report != nil && s.Report.Stale:
				s.Issues = append(s.Issues, "It gave no report since "+s.Report.At.UTC().Format("2 Jan 15:04")+" UTC")
			}
			if s.Report != nil {
				s.Issues = append(s.Issues, s.Report.Issues...)
			}
			if s.Faults >= manyFaults {
				s.Issues = append(s.Issues, faultsText(s.Faults))
			}
		}
	}
	slices.SortFunc(out, func(x, y *DeskSpace) int {
		return cmp.Or(cmp.Compare(min(len(y.Issues), 1), min(len(x.Issues), 1)), cmp.Compare(x.Word, y.Word))
	})
	return out, nil
}
func (p *Portfolio) lateAfter() time.Duration {
	if p == nil {
		return 0
	}
	return p.age
}
func faultsText(n int) string {
	return fmt.Sprintf("%d answers with a server error in the last 24 hours", n)
}

// SpaceTurn is a stop, a start or a retry, and who did it.
type SpaceTurn struct {
	At            time.Time
	Word, Did, By string
}

func (h *Hall) turns(ctx context.Context, n int) (out []SpaceTurn, e error) {
	rows, e := h.db.QueryContext(ctx, h.sql("SELECT at,word,did,by FROM @workspace_turn ORDER BY id DESC LIMIT $1"), n)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var x SpaceTurn
		if e = rows.Scan(&x.At, &x.Word, &x.Did, &x.By); e != nil {
			return nil, e
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// place tells at which host a workspace from the sign-up answers.
func (h *Hall) place(ctx context.Context, tenant string) string {
	if h == nil || !strings.HasPrefix(tenant, tenantOf("")) {
		return ""
	}
	for word, w := range h.List(ctx) {
		if tenantOf(word) == tenant && w.Status == spaceReady {
			return h.host(word)
		}
	}
	return ""
}

// sizeText writes a number of bytes for people.
func sizeText(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%d MB", n>>20)
	}
	return fmt.Sprintf("%d kB", n>>10)
}
