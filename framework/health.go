package binnenkern

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Health tells whether a workspace works, for whoever runs the service. It has
// counts, a size and a day, and never a text, a name or a record.
type Health struct {
	// EmailsFailed are those of the last week that were given up, RunsFailed the
	// automations that failed in that week, and SchedulesFailed the schedules
	// whose last run left something undone.
	EmailsFailed, RunsFailed, SchedulesFailed int
	// RunsWaiting are the automations that wait between two steps, and RunsLate
	// those that should have gone on more than an hour ago.
	RunsWaiting, RunsLate int
	// MailboxesFailing and CalendarsFailing cannot be read now. RatesFailing says
	// that the daily rates do not arrive, PaymentsSilent in how many companies
	// the payment provider gave no answer for over an hour, and DealsLate how
	// many messages between two companies are on their way for as long.
	MailboxesFailing, CalendarsFailing, PaymentsSilent, DealsLate int
	RatesFailing                                                  bool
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
	// minutesLate is how old a report is before anybody wonders.
	minutesLate = 5 * time.Minute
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
	note(h.RunsLate, "1 automation should have gone on more than an hour ago", "%d automations should have gone on more than an hour ago")
	note(h.SchedulesFailed, "The last run of 1 schedule left something undone", "The last runs of %d schedules left something undone")
	note(h.MailboxesFailing, "1 mailbox cannot be read", "%d mailboxes cannot be read")
	note(h.CalendarsFailing, "1 outside calendar cannot be read", "%d outside calendars cannot be read")
	note(h.PaymentsSilent, "The payment provider gave no answer for more than an hour", "The payment providers of %d companies gave no answer for more than an hour")
	if h.RatesFailing {
		out = append(out, "The daily exchange rates do not arrive")
	}
	note(h.DealsLate, "1 message between companies is on its way for more than an hour", "%d messages between companies are on their way for more than an hour")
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
	if d := a.dailyRates(); d != nil && !a.opt.HoldSchedules {
		if x := d.setting(&a.state); x != nil && x[d.on] == true {
			word, _, _ := strings.Cut(argString(x, d.problem), " ")
			v.RatesFailing = word == ratesAway || word == ratesWrong || word == ratesOld
		}
	}
	since := a.now().UTC().AddDate(0, 0, -7).Format(time.DateOnly)
	for _, name := range names {
		if e := a.healthIn(ctx, v, "bk_"+name, since); e != nil {
			return nil, e
		}
	}
	if limit := a.opt.MaxResidentRows; limit > 0 && len(names) > 1 {
		// The others open by themselves, each with the same limit. PostgreSQL
		// knows about how long their lists are.
		var tables []string
		for _, r := range a.model {
			tables = append(tables, r.Table)
		}
		for _, name := range names[1:] {
			n := 0
			if e := a.db.QueryRowContext(ctx, "SELECT coalesce(sum(n_live_tup),0)::bigint FROM pg_stat_user_tables WHERE schemaname=$1 AND relname=ANY($2) AND n_live_tup<=$3", "bk_"+name, tables, max(a.keeps(), 0)).Scan(&n); e != nil {
				return nil, e
			}
			v.Room = max(v.Room, n*100/limit)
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
		// These times are texts in UTC, so they sort. A company that did not open
		// since the field was added has no such column.
		hour := instant(a.now().Add(-time.Hour))
		if c.Runs.Until != "" {
			if e := count(&v.RunsWaiting, c.Runs.Resource, "SELECT count(*) FROM @ WHERE "+q(c.Runs.Status)+"=$1", runPaused); e != nil {
				return e
			}
			if e := count(&v.RunsLate, c.Runs.Resource, "SELECT count(*) FROM @ x WHERE "+q(c.Runs.Status)+"=$1 AND to_jsonb(x)->>$2::text<$3", runPaused, c.Runs.Until, hour); e != nil {
				return e
			}
		}
		if e := count(&v.RunsLate, c.Runs.Resource, "SELECT count(*) FROM @ WHERE "+q(c.Runs.Status)+"=$1 AND left("+q(c.Runs.At)+"::text,19)<$2", runWaiting, strings.TrimSuffix(hour, "Z")); e != nil {
			return e
		}
	}
	if c := a.config.Mail; c != nil && c.Boxes != nil && c.Boxes.Problem != "" {
		if e := count(&v.MailboxesFailing, c.Boxes.Resource, "SELECT count(*) FROM @ x WHERE coalesce(to_jsonb(x)->>$1::text,'')<>''", c.Boxes.Problem); e != nil {
			return e
		}
	}
	if c := a.config.Calendar; c != nil && c.Outside != nil {
		if e := count(&v.CalendarsFailing, c.Outside.Resource, "SELECT count(*) FROM @ x WHERE coalesce(to_jsonb(x)->>$1::text,'')<>''", c.Outside.Problem); e != nil {
			return e
		}
	}
	ago := a.now().Add(-time.Hour).UTC().Format(time.RFC3339)
	if c := a.config.Companies; c != nil && c.Dealings != nil {
		// One that waits for an earlier one, which a person has to take in, is not
		// late.
		d := c.Dealings
		if e := count(&v.DealsLate, d.Resource, "SELECT count(*) FROM @ x WHERE "+q(d.At)+"<$1 AND ("+q(d.Status)+"=$2 OR "+q(d.Status)+"=$3 AND NOT EXISTS(SELECT FROM @ y WHERE y."+q(d.Company)+"=x."+q(d.Company)+" AND y."+q(d.Status)+"=$4 AND y."+q(d.Way)+"=$5))", ago, dealTaken, dealSending, dealWaiting, dealSent); e != nil {
			return e
		}
	}
	if c := a.config.Paying; c != nil && !a.opt.HoldSchedules {
		silent := 0
		ok, e := there(payTable)
		if e == nil && ok {
			e = count(&silent, c.Payments.Resource, "SELECT count(*) FROM "+ns+payTable+" WHERE (body->'connection'->>'at')::timestamptz<$1::timestamptz AND coalesce((body->>'heard')::timestamptz,'-infinity')<$1::timestamptz AND EXISTS(SELECT FROM @)", ago)
		}
		if e != nil {
			return e
		}
		v.PaymentsSilent += silent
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
	for _, look := range []struct{ table, text string }{{"commits", used}, {"access_account", "SELECT coalesce(max(left(body->>'seen',10)),'') FROM " + ns + "access_account WHERE NOT coalesce((body->>'program')::boolean,false)"}, {"access_session", "SELECT coalesce(to_char(max(seen) AT TIME ZONE 'UTC','YYYY-MM-DD'),'') FROM " + ns + "access_session"}} {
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
func KeptReports() *Portfolio {
	return &Portfolio{kept: map[string][]byte{}}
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
	Faults, Refused      int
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
	turned, e := h.lastTurns(ctx)
	if e != nil {
		return nil, e
	}
	late := d.lateAfter()
	for _, s := range out {
		// It waits, or is open, since somebody last turned it.
		since := s.Created
		if at := turned[s.Word]; at.After(since) {
			since = at
		}
		switch s.Status {
		case spaceFailed:
			s.Issues = append(s.Issues, "It could not be made. The command binnenkern workspaces says why")
		case spaceWaiting, spaceMaking:
			if now.Sub(since) > 10*time.Minute {
				s.Issues = append(s.Issues, "It is still waiting to be made")
			}
		case spaceReady:
			s.Faults = faults.count(s.Tenant, now)
			s.Report = reports[s.Tenant]
			switch {
			case s.Report == nil && now.Sub(since) > late && now.Sub(faults.since) > late:
				s.Issues = append(s.Issues, "It gives no report")
			case s.Report != nil && now.Sub(s.Report.At) > late && now.Sub(since) > late && now.Sub(faults.since) > late:
				s.Issues = append(s.Issues, "It gave no report since "+s.Report.At.UTC().Format("2 Jan 15:04")+" UTC")
			}
			if s.Report != nil {
				s.Issues = append(s.Issues, s.Report.Issues...)
			}
			if s.Faults >= manyFaults {
				s.Issues = append(s.Issues, faultsText(s.Faults))
			}
			if s.Refused = refusedWork.count(s.Tenant, now); s.Refused > 0 {
				s.Issues = append(s.Issues, refusedText(s.Refused))
			}
		}
	}
	slices.SortFunc(out, func(x, y *DeskSpace) int {
		return cmp.Or(cmp.Compare(min(len(y.Issues), 1), min(len(x.Issues), 1)), cmp.Compare(x.Word, y.Word))
	})
	return out, nil
}

// lateAfter is when a report is missing. A long pass over many workspaces is
// no fault of any of them.
func (d OperatorDirectory) lateAfter() time.Duration {
	if d.Every == nil {
		return minutesLate
	}
	return max(minutesLate, 3*d.Every())
}
func refusedText(n int) string {
	return fmt.Sprintf("The database could not do its work %d times in the last 24 hours, for example because the disk is full", n)
}
func faultsText(n int) string {
	return fmt.Sprintf("%d answers with a server error in the last 24 hours", n)
}

// SpaceTurn is a stop, a start or a retry, and who did it.
type SpaceTurn struct {
	At            time.Time
	Word, Did, By string
}

func (h *Hall) lastTurns(ctx context.Context) (map[string]time.Time, error) {
	rows, e := h.db.QueryContext(ctx, h.sql("SELECT word,max(at) FROM @workspace_turn GROUP BY word"))
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var word string
		var at time.Time
		if e = rows.Scan(&word, &at); e != nil {
			return nil, e
		}
		out[word] = at
	}
	return out, rows.Err()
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

// refusedWork counts for each workspace of this server what its database could
// not do: no room, no connections, a broken file. A save that fails so gets an
// answer that looks like any refusal, so the codes of the answers do not tell.
var refusedWork = &faultWatch{}

type refusals string

func (t refusals) see(e error) {
	var said *pgconn.PgError
	if errors.As(e, &said) && len(said.Code) == 5 && (slices.Contains([]string{"53", "58", "XX"}, said.Code[:2]) || said.Code == "25006") {
		refusedWork.add(string(t), time.Now())
	}
}
func (t refusals) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return ctx
}
func (t refusals) TraceQueryEnd(_ context.Context, _ *pgx.Conn, x pgx.TraceQueryEndData) {
	t.see(x.Err)
}
func (t refusals) TraceBatchStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchStartData) context.Context {
	return ctx
}

// TraceBatchQuery says nothing: the end of the batch has the same error.
func (t refusals) TraceBatchQuery(context.Context, *pgx.Conn, pgx.TraceBatchQueryData) {}
func (t refusals) TraceBatchEnd(_ context.Context, _ *pgx.Conn, x pgx.TraceBatchEndData) {
	t.see(x.Err)
}
func (t refusals) TraceConnectStart(ctx context.Context, _ pgx.TraceConnectStartData) context.Context {
	return ctx
}
func (t refusals) TraceConnectEnd(_ context.Context, x pgx.TraceConnectEndData) { t.see(x.Err) }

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
