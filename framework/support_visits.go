package binnenkern

import (
	"bytes"
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Support lets whoever runs the service look at the pages of a workspace, after
// an administrator of the company said yes to that one request. Support asks at
// the operator desk. It sees what one role sees, and it can only look:
//
//   - A request of support goes through one gate, supportGate. Only reading gets
//     past it, and after it only supportServes answers, whatever the address is.
//   - What support sees is a role without any right to write, without the
//     features in which people talk to each other, and without personal data.
//   - Every page is noted before it is sent. Without the note there is no page.
type Support struct {
	// Page is the page where administrators decide.
	Page string
	// Roles are the ones whose view an administrator can give. Without any it
	// is every role with pages.
	Roles []string `json:"Roles,omitempty"`
	// Plain are the pages without records of their own that support opens, such
	// as search. Without are records it never sees.
	Plain   []string `json:"Plain,omitempty"`
	Without []string `json:"Without,omitempty"`
	// Support reads no free text, unless the administrator lets it see personal
	// data. Shown lists the texts that say nothing about a person, such as
	// products.name, or *.unit for every record. Masked takes some out again, and
	// hides a number or a date.
	Shown  []string `json:"Shown,omitempty"`
	Masked []string `json:"Masked,omitempty"`
}

// names tells whether a list has a field of a record.
func (c *Support) names(list []string, r Resource, f Field) bool {
	_, short, _ := strings.Cut(f.Name, "_")
	return slices.Contains(list, r.Route+"."+short) || r.Own == nil && f.Own == nil && slices.Contains(list, "*."+short)
}

// masks tells whether support without personal data reads nothing in a field.
func (c *Support) masks(r Resource, f Field) bool {
	switch {
	case f.protected() || c.names(c.Masked, r, f) || f.Own != nil && f.Own.Personal:
		return true
	case f.Type != "string" || len(f.Enum) > 0 || f.Any || slices.ContainsFunc(r.Fields, func(g Field) bool { return g.CurrencyField == f.Name }):
		return false
	}
	return !c.names(c.Shown, r, f)
}

// supportField is a field that nothing can search, sort, add up or show.
func supportField(f Field) Field {
	f.Privacy = &DataPolicy{Class: "personal", Subject: "person", Purpose: "support_without"}
	return f
}

// maskOf stands where a value was. Support finds a record by its number, so that
// is what it reads in place of a name.
func (a *Engine) maskOf(r Resource, f Field, id int) string {
	title := a.config.Presentation[r.Route].Title
	if title == "" {
		title = r.prefix() + "_name"
	}
	if a.actor.Support != nil && id > 0 && f.Name == title {
		return numberOf(&r, id)
	}
	return "[masked]"
}

const (
	supportWord = "support"
	// mostSupport and leastSupport are the minutes that support can ask for.
	mostSupport, leastSupport = 480, 15
	// An unanswered question lapses.
	supportWaits = 7 * 24 * time.Hour
	// The key that carries somebody from the desk into the workspace.
	supportKeyLife = time.Minute
	// After this the desk has to open the workspace again, so that somebody who
	// is no longer an operator is out.
	supportSession = time.Hour
	mostAsked      = 3
	mostAskedDaily = 10
	mostSeen       = 200
	mostVisits     = 100
)

// supportVisit is one request of support, and what became of it.
type supportVisit struct {
	ID                          int64
	Operator, Ticket, Reason    string
	Minutes                     int
	Role, By                    string
	Personal                    bool
	Asked, Decided, Until, Over time.Time
	// State is asked, open, refused, ended or lapsed.
	State string
}

func (a *Engine) checkSupport() error {
	c := a.config.Support
	if c == nil {
		return nil
	}
	if !ident.MatchString(c.Page) || reserved(c.Page) || len(a.config.Policies) == 0 {
		return fmt.Errorf("support needs a page of its own and roles")
	}
	for _, role := range c.Roles {
		if p, ok := a.config.Policies[role]; !ok || role == "admin" || len(p.Pages) == 0 || len(p.Shared) == 0 {
			return fmt.Errorf("support cannot see the pages of %s", role)
		}
	}
	for _, route := range c.Without {
		if a.resource(route) == nil {
			return fmt.Errorf("support cannot do without %s, which is not there", route)
		}
	}
	for _, name := range slices.Concat(c.Shown, c.Masked) {
		route, short, ok := strings.Cut(name, ".")
		if known := ok && slices.ContainsFunc(a.model, func(r Resource) bool {
			return (route == "*" || route == r.Route) && slices.ContainsFunc(r.Fields, func(f Field) bool { _, s, _ := strings.Cut(f.Name, "_"); return s == short })
		}); !known {
			return fmt.Errorf("support names %s, which is not there", name)
		}
	}
	return nil
}

const supportTables = `
 CREATE TABLE IF NOT EXISTS @support_visit(
 id bigserial primary key, operator_name text not null, ticket text not null, reason text not null, minutes integer not null,
 asked timestamptz not null default clock_timestamp(), decision text not null default '', role text not null default '',
 personal boolean not null default false, decided timestamptz, decider text not null default '', expires timestamptz, over timestamptz,
 key_hash text not null default '', key_until timestamptz, session_hash text not null default '', session_until timestamptz);
 CREATE INDEX IF NOT EXISTS support_visit_session ON @support_visit(session_hash) WHERE session_hash<>'';
 CREATE TABLE IF NOT EXISTS @support_seen(
 id bigserial primary key, visit bigint not null references @support_visit, at timestamptz not null default clock_timestamp(),
 page text not null, record integer not null default 0, beside text not null default '');
 CREATE INDEX IF NOT EXISTS support_seen_visit ON @support_seen(visit,id);
 CREATE OR REPLACE FUNCTION @support_seen_stays() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'what support has seen stays'; END $$;
 CREATE OR REPLACE TRIGGER support_seen_stays BEFORE UPDATE OR DELETE OR TRUNCATE ON @support_seen FOR EACH STATEMENT EXECUTE FUNCTION @support_seen_stays();`

const supportColumns = `id,operator_name,ticket,reason,minutes,role,personal,decider,asked,coalesce(decided,'epoch'),coalesce(expires,'epoch'),coalesce(over,'epoch'),
 CASE WHEN decision='no' THEN 'refused' WHEN decision='' AND over IS NOT NULL THEN 'ended' WHEN decision='' AND asked<clock_timestamp()-interval '7 days' THEN 'lapsed' WHEN decision='' THEN 'asked'
 WHEN over IS NOT NULL OR expires<=clock_timestamp() THEN 'ended' ELSE 'open' END`

func readVisit(scan func(...any) error) (*supportVisit, error) {
	x := &supportVisit{}
	return x, scan(&x.ID, &x.Operator, &x.Ticket, &x.Reason, &x.Minutes, &x.Role, &x.Personal, &x.By, &x.Asked, &x.Decided, &x.Until, &x.Over, &x.State)
}

func (a *Engine) supportSQL(text string) string { return strings.ReplaceAll(text, "@", a.db.schema) }

func (a *Engine) visits(ctx context.Context, where string, args ...any) (out []*supportVisit, e error) {
	rows, e := a.db.QueryContext(ctx, a.supportSQL("SELECT "+supportColumns+" FROM @support_visit "+where), args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		x, e := readVisit(rows.Scan)
		if e != nil {
			return nil, e
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// supportSettings are the settings for the gate, which stands in front of the
// lock: somebody can be changing them at the same moment.
func (a *Engine) supportSettings() *Config {
	if c := a.main().announced.Load(); c != nil {
		return c
	}
	return &a.main().config
}

// takesSupport tells whether support can ask for a look here.
func (a *Engine) takesSupport() bool {
	return a.supportSettings().Support != nil && a.db != nil && a.opt.Tenant != ""
}

// The desk

// SupportAsk is what an operator does with a workspace of a company.
type SupportAsk struct {
	Do, Ticket, Reason string
	Minutes            int
	Visit              int64
	// Key opens the workspace once, within a minute.
	Key    string
	Visits []*supportVisit
	Wrong  string
}

func (a *Engine) deskVisit(ctx context.Context, c *fleetCall) error {
	in := c.Ask
	if in == nil || !a.takesSupport() {
		return forbidden
	}
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	who := "operator/" + c.Operator
	switch in.Do {
	case "look":
	case "ask":
		in.Reason = strings.Join(strings.Fields(in.Reason), " ")
		if n := utf8.RuneCountInString(in.Reason); n < 5 || n > 300 || !releaseLabel.MatchString(in.Ticket) || in.Minutes < leastSupport || in.Minutes > mostSupport {
			in.Wrong = "Write a case reference, a reason of 5 to 300 characters, and 15 to 480 minutes."
			break
		}
		// One at a time, so that two requests together do not pass the limits.
		if _, e = tx.ExecContext(ctx, a.supportSQL("LOCK TABLE @support_visit IN SHARE ROW EXCLUSIVE MODE")); e != nil {
			return e
		}
		var waiting, today int
		if e = tx.QueryRowContext(ctx, a.supportSQL(`SELECT count(*) FILTER(WHERE decision='' AND over IS NULL AND asked>clock_timestamp()-interval '7 days'),
 count(*) FILTER(WHERE asked>clock_timestamp()-interval '1 day') FROM @support_visit WHERE operator_name=$1`), c.Operator).Scan(&waiting, &today); e != nil {
			return e
		}
		if waiting >= mostAsked || today >= mostAskedDaily {
			in.Wrong = "You asked this company often enough for now. Wait for an answer."
			break
		}
		if e = tx.QueryRowContext(ctx, a.supportSQL("INSERT INTO @support_visit(operator_name,ticket,reason,minutes) VALUES($1,$2,$3,$4) RETURNING id"), c.Operator, in.Ticket, in.Reason, in.Minutes).Scan(&in.Visit); e != nil {
			return e
		}
		e = a.operatorLog(ctx, tx, who, fmt.Sprint("visit-asked:", in.Visit), 0)
	case "open":
		key, hash := newToken()
		if e = changedOne(tx.ExecContext(ctx, a.supportSQL(`UPDATE @support_visit SET key_hash=$3,key_until=clock_timestamp()+$4*interval '1 second'
 WHERE id=$1 AND operator_name=$2 AND decision='yes' AND over IS NULL AND expires>clock_timestamp()`), in.Visit, c.Operator, hash, int(supportKeyLife.Seconds()))); e == nil {
			in.Key = key
			e = a.operatorLog(ctx, tx, who, fmt.Sprint("visit-opened:", in.Visit), 0)
		} else if e == missing {
			in.Wrong, e = "This access is not open any more.", nil
		}
	case "leave":
		if e = changedOne(tx.ExecContext(ctx, a.supportSQL("UPDATE @support_visit SET over=clock_timestamp(),session_hash='',key_hash='' WHERE id=$1 AND operator_name=$2 AND over IS NULL AND decision<>'no'"), in.Visit, c.Operator)); e == nil {
			e = a.operatorLog(ctx, tx, who, fmt.Sprint("visit-left:", in.Visit), 0)
		} else if e == missing {
			e = nil
		}
	default:
		return forbidden
	}
	if e == nil {
		e = tx.Commit()
	}
	if e != nil {
		return e
	}
	in.Visits, e = a.visits(ctx, "WHERE operator_name=$1 ORDER BY id DESC LIMIT 20", c.Operator)
	return e
}

func changedOne(done sql.Result, e error) error {
	if e != nil {
		return e
	}
	if n, e := done.RowsAffected(); e != nil || n != 1 {
		return cmpErr(e, missing)
	}
	return nil
}
func cmpErr(e, other error) error {
	if e != nil {
		return e
	}
	return other
}

// The company

func (a *Engine) decidesSupport() bool {
	return a.main().takesSupport() && a.policy == nil && a.actor.Role == "admin" && a.actor.Login != "" && a.actor.Automation == nil && a.actor.Support == nil
}

// supportRoles are the roles whose view an administrator can give.
func (a *Engine) supportRoles() []string {
	c, out := a.supportSettings(), []string{}
	for _, role := range slices.Sorted(maps.Keys(c.Policies)) {
		if p := c.Policies[role]; role != "admin" && len(p.Pages) > 0 && len(p.Shared) > 0 && (len(c.Support.Roles) == 0 || slices.Contains(c.Support.Roles, role)) {
			out = append(out, role)
		}
	}
	return out
}

func (a *Engine) supportAccessHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if r.URL.Path != "/api/support-access" || a.supportSettings().Support == nil {
		return false
	}
	if !a.decidesSupport() {
		result(w, nil, forbidden)
		return true
	}
	a.answerOwn(w, r, editor, func() any { return a.supportAccess() }, func(in Row) (Row, error) { return a.decideSupport(r.Context(), in) })
	return true
}

func (a *Engine) decideSupport(ctx context.Context, in Row) (Row, error) {
	if !a.decidesSupport() {
		return nil, forbidden
	}
	m := a.main()
	id := int64(num(in["id"]))
	if text, ok := in["id"].(string); ok {
		id = int64(parseID(text))
	}
	yes := func(key string) bool { x := in[key]; return x == true || x == "true" || x == "on" || x == "yes" }
	tx, e := m.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	op := argString(in, "op")
	switch op {
	case "approve":
		role, minutes := argString(in, "role"), num(in["minutes"])
		if text, ok := in["minutes"].(string); ok {
			minutes = parseID(text)
		}
		if !slices.Contains(a.supportRoles(), role) {
			return nil, fmt.Errorf("choose whose pages support sees")
		}
		if minutes < 1 || minutes > mostSupport {
			return nil, fmt.Errorf("choose 1 to %d minutes", mostSupport)
		}
		// One reading of the clock, so that the visit lasts exactly as long as was decided.
		e = changedOne(tx.ExecContext(ctx, m.supportSQL(`UPDATE @support_visit SET decision='yes',role=$2,personal=$3,decided=statement_timestamp(),decider=$4,expires=statement_timestamp()+$5*interval '1 minute'
 WHERE id=$1 AND decision='' AND over IS NULL AND asked>clock_timestamp()-interval '7 days' AND minutes>=$5`), id, role, yes("personal"), a.actor.Login, minutes))
	case "refuse":
		e = changedOne(tx.ExecContext(ctx, m.supportSQL("UPDATE @support_visit SET decision='no',decided=clock_timestamp(),decider=$2 WHERE id=$1 AND decision='' AND over IS NULL"), id, a.actor.Login))
	case "stop":
		e = changedOne(tx.ExecContext(ctx, m.supportSQL("UPDATE @support_visit SET over=clock_timestamp(),session_hash='',key_hash='' WHERE id=$1 AND decision='yes' AND over IS NULL AND expires>clock_timestamp()"), id))
	default:
		return nil, forbidden
	}
	if e == missing {
		return nil, fmt.Errorf("this request has changed meanwhile, or asks for less time")
	}
	if e == nil {
		e = m.operatorLog(ctx, tx, "tenant/"+a.actor.Login, fmt.Sprintf("visit-%s:%d", op, id), 0)
	}
	if e == nil {
		e = tx.Commit()
	}
	return Row{"id": id}, e
}

// supportAccess is what the page for administrators shows.
// Older ones come after the number of the last.
func (a *Engine) supportAccess(before ...any) Row {
	if !a.decidesSupport() {
		return nil
	}
	m, ctx := a.main(), context.Background()
	out := Row{"asked": []Row{}, "open": []Row{}, "past": []Row{}, "roles": []Row{}, "most": mostSupport}
	for _, role := range a.supportRoles() {
		out["roles"] = append(out["roles"].([]Row), Row{"value": role, "label": a.say(label(role))})
	}
	list, e := m.visits(ctx, "WHERE $1::bigint=0 OR id<$1::bigint ORDER BY id DESC LIMIT $2", olderThan(before), mostVisits+1)
	if e != nil {
		panic(e)
	}
	if out["more"] = int64(0); len(list) > mostVisits {
		list = list[:mostVisits]
		out["more"] = list[len(list)-1].ID
	}
	// Whoever waits or looks now is always there, however many came later.
	now, e := m.visits(ctx, "WHERE over IS NULL AND (decision='' AND asked>clock_timestamp()-interval '7 days' OR decision='yes' AND expires>clock_timestamp()) ORDER BY id DESC")
	if e != nil {
		panic(e)
	}
	known := map[int64]bool{}
	for _, x := range now {
		known[x.ID] = true
	}
	list = append(now, slices.DeleteFunc(list, func(x *supportVisit) bool { return known[x.ID] })...)
	for _, x := range list {
		place := map[string]string{"asked": "asked", "open": "open"}[x.State]
		if place == "" {
			place = "past"
		}
		out[place] = append(out[place].([]Row), a.visitRow(x))
	}
	return out
}

func (a *Engine) visitRow(x *supportVisit) Row {
	when := func(t time.Time) string {
		if t.Unix() <= 0 {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	return Row{"id": x.ID, "operator": x.Operator, "ticket": x.Ticket, "reason": x.Reason, "minutes": x.Minutes, "role": a.say(label(x.Role)), "personal": x.Personal,
		"by": x.By, "asked": when(x.Asked), "decided": when(x.Decided), "until": when(x.Until), "over": when(x.Over), "state": x.State}
}

// supportSeen lists what support looked at during one visit, the latest first.
// With the number of the last one it goes on from there.
func (a *Engine) supportSeen(id any, before ...any) (Row, error) {
	if !a.decidesSupport() {
		return nil, nil
	}
	m, ctx := a.main(), context.Background()
	list, e := m.visits(ctx, "WHERE id=$1", idIn(id))
	if e != nil || len(list) == 0 {
		return nil, e
	}
	out := a.visitRow(list[0])
	rows, e := m.db.QueryContext(ctx, m.supportSQL("SELECT id,at,page,record,beside,(SELECT count(*) FROM @support_seen WHERE visit=$1) FROM @support_seen WHERE visit=$1 AND ($3::bigint=0 OR id<$3::bigint) ORDER BY id DESC LIMIT $2"), list[0].ID, mostSeen+1, olderThan(before))
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	seen, total, last := []Row{}, 0, int64(0)
	out["more"] = int64(0)
	record := func(route string, id int) Row {
		if r := a.resource(route); r != nil && id > 0 {
			x := a.state.find(route, id)
			if x == nil {
				return Row{"title": numberOf(r, id), "href": ""}
			}
			return Row{"title": a.recordTitle(*r, x), "href": a.recordPath(route, id)}
		}
		return Row{"title": "", "href": ""}
	}
	for rows.Next() {
		var at time.Time
		var page, beside string
		var id int
		var number int64
		if e = rows.Scan(&number, &at, &page, &id, &beside, &total); e != nil {
			return nil, e
		}
		if len(seen) == mostSeen {
			out["more"] = last
			break
		}
		last = number
		x := Row{"at": at.UTC().Format(time.RFC3339), "page": page, "record": record(page, id), "beside": []Row{}, "asked": ""}
		var asked []string
		args, _ := url.ParseQuery(beside)
		for _, part := range askedParts(args) {
			_, value, _ := strings.Cut(part, "=")
			if route, n := splitRecord(value); n > 0 && a.resource(route) != nil {
				x["beside"] = append(x["beside"].([]Row), record(route, n))
			} else {
				asked = append(asked, part)
			}
		}
		x["asked"] = strings.Join(asked, " · ")
		seen = append(seen, x)
	}
	out["seen"], out["total"] = seen, total
	return out, rows.Err()
}

// supportWaiting lists the requests that an administrator has to answer.
func (a *Engine) supportWaiting() []Row {
	if !a.decidesSupport() {
		return nil
	}
	list, e := a.main().visits(context.Background(), "WHERE decision='' AND over IS NULL AND asked>clock_timestamp()-interval '7 days' ORDER BY id")
	if e != nil {
		return nil
	}
	var out []Row
	for _, x := range list {
		out = append(out, Row{"key": fmt.Sprintf("support/%d", x.ID), "resource": "", "id": 0, "title": a.sayWith("{1} of support asks to look at your workspace", x.Operator), "number": x.Ticket, "detail": x.Reason, "value": "", "due": "", "href": "/" + a.main().config.Support.Page, "actions": []Row{}})
	}
	return out
}

// The gate

const supportEnd = "Support access has ended."

func (a *Engine) supportCookie(r *http.Request, secure bool) string {
	name := "bk_support_" + tokenHash(a.opt.Tenant)[:10]
	if secure {
		return "__Host-" + name
	}
	return name
}

func (a *Engine) writeSupportCookie(w http.ResponseWriter, r *http.Request, token string, until time.Time) {
	secure := a.overHTTPS(r)
	c := &http.Cookie{Name: a.supportCookie(r, secure), Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: secure, Expires: until}
	if token == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

// supportToken is what a browser of support carries.
func (a *Engine) supportToken(r *http.Request) string {
	if !a.takesSupport() {
		return ""
	}
	for _, secure := range []bool{true, false} {
		if c, e := r.Cookie(a.supportCookie(r, secure)); e == nil && c.Value != "" {
			return c.Value
		}
	}
	return ""
}

// supportPath is the path without the start of the application.
func (a *Engine) supportPath(r *http.Request) string {
	if rest, ok := strings.CutPrefix(r.URL.Path, "/"+a.opt.AppPrefix); ok && (rest == "" || rest[0] == '/') {
		return "/" + strings.TrimPrefix(rest, "/")
	}
	return r.URL.Path
}

func (a *Engine) takesSupportKey(r *http.Request) bool {
	return a.takesSupport() && !a.opt.ReadAPI && r.Method == "POST" && r.URL.Path == "/support/enter"
}

// supportGate stands in front of everything else and tells whether it answered.
// Whoever comes with the cookie of support is support, whatever else they bring
// along, and gets nothing that is not answered here.
func (a *Engine) supportGate(w http.ResponseWriter, r *http.Request, files http.Handler, alone bool) bool {
	if !a.takesSupport() || a.opt.ReadAPI {
		return false
	}
	path := a.supportPath(r)
	token := a.supportToken(r)
	if token == "" {
		if path == "/support/ended" {
			supportEnds(w, http.StatusOK)
			return true
		}
		if path == "/support/still" {
			// Another page took the key away already.
			w.WriteHeader(http.StatusForbidden)
			return true
		}
		return false
	}
	if !rightHost(w, r) {
		return true
	}
	x, e := a.supportSession(r.Context(), token)
	if e != nil {
		if !errors.Is(e, missing) {
			http.Error(w, "Support access cannot be checked now. Try again in a moment.", http.StatusServiceUnavailable)
			return true
		}
		a.writeSupportCookie(w, r, "", time.Time{})
		supportEnds(w, http.StatusForbidden)
		return true
	}
	switch {
	case path == "/support/still" && r.Method == "GET":
		// A page of an earlier visit does not stay because there is a new one.
		if r.URL.Query().Get("visit") != fmt.Sprint(x.ID) {
			w.WriteHeader(http.StatusForbidden)
			return true
		}
		w.WriteHeader(http.StatusNoContent)
		return true
	case path == "/support/leave" && r.Method == "POST" && rightPlace(w, r):
		if _, e = a.db.ExecContext(r.Context(), a.supportSQL("UPDATE @support_visit SET session_hash='',session_until=NULL WHERE id=$1"), x.ID); e != nil {
			http.Error(w, "Try again in a moment.", http.StatusServiceUnavailable)
			return true
		}
		a.writeSupportCookie(w, r, "", time.Time{})
		supportEnds(w, http.StatusOK)
		return true
	case r.Method != "GET" && r.Method != "HEAD" || r.Header.Get("Upgrade") != "" || strings.Contains(r.Header.Get("Accept"), "text/event-stream"):
		http.Error(w, "Support can look and cannot change anything.", http.StatusForbidden)
		return true
	case path == "/support/ended":
		http.Redirect(w, r, "/"+a.opt.AppPrefix+"/", http.StatusFound)
		return true
	}
	// No other sign-in counts from here on. Only the language and the colours
	// that the browser chose come along.
	clean := r.Clone(r.Context())
	clean.Header = http.Header{}
	if v := r.Header.Get("Accept-Language"); v != "" {
		clean.Header.Set("Accept-Language", v)
	}
	for _, name := range []string{languageCookie, "bk_theme"} {
		if c, e := r.Cookie(name); e == nil {
			clean.AddCookie(c)
		}
	}
	clean.Body, clean.ContentLength, clean.URL.Path, clean.URL.RawPath = http.NoBody, 0, path, ""
	a.supportServes(w, clean, x, files, alone)
	return true
}

func (a *Engine) supportSession(ctx context.Context, token string) (*supportVisit, error) {
	list, e := a.visits(ctx, "WHERE session_hash=$1 AND session_hash<>'' AND session_until>clock_timestamp() AND decision='yes' AND over IS NULL AND expires>clock_timestamp()", tokenHash(token))
	if e != nil {
		return nil, e
	}
	if len(list) != 1 || !slices.Contains(a.supportRoles(), list[0].Role) {
		return nil, missing
	}
	return list[0], nil
}

// supportEnters exchanges the key of the desk for a session. The key comes in
// the body, so it stays out of addresses and logs.
func (a *Engine) supportEnters(w http.ResponseWriter, r *http.Request) {
	if !rightHost(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	key := ""
	if r.ParseForm() == nil {
		key = r.PostForm.Get("key")
	}
	if len(key) < 40 {
		supportEnds(w, http.StatusForbidden)
		return
	}
	token, hash := newToken()
	var until time.Time
	tx, e := a.db.BeginTx(r.Context(), nil)
	if e == nil {
		defer tx.Rollback()
		var id int64
		var who string
		e = tx.QueryRowContext(r.Context(), a.supportSQL(`UPDATE @support_visit SET key_hash='',key_until=NULL,session_hash=$2,session_until=least(expires,clock_timestamp()+$3*interval '1 second')
 WHERE key_hash=$1 AND key_hash<>'' AND key_until>clock_timestamp() AND decision='yes' AND over IS NULL AND expires>clock_timestamp() RETURNING id,operator_name,session_until`), tokenHash(key), hash, int(supportSession.Seconds())).Scan(&id, &who, &until)
		if e == nil {
			if e = a.operatorLog(r.Context(), tx, "operator/"+who, fmt.Sprint("visit-entered:", id), 0); e == nil {
				e = tx.Commit()
			}
		}
	}
	if e != nil {
		code := http.StatusServiceUnavailable
		if errors.Is(e, sql.ErrNoRows) {
			code = http.StatusForbidden
		}
		supportEnds(w, code)
		return
	}
	a.writeSupportCookie(w, r, token, until)
	http.Redirect(w, r, "/"+a.opt.AppPrefix+"/", http.StatusSeeOther)
}

func supportEnds(w http.ResponseWriter, code int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Clear-Site-Data", `"cache"`)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	w.WriteHeader(code)
	fmt.Fprint(w, `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Support</title><h1>`+supportEnd+`</h1><p>Open the workspace again from the desk, or ask the company for access.</p></html>`)
}

// What support sees

func (x *supportVisit) identity(a *Engine) Identity {
	id := Identity{Login: supportWord + "/" + x.Operator, Role: x.Role, Support: x}
	if x.Personal {
		for i := range a.model {
			for _, f := range a.model[i].Fields {
				if f.personal() && !f.Private && f.Privacy != nil && f.Privacy.Class == "personal" && !slices.Contains(id.Purposes, f.Privacy.Purpose) {
					id.Purposes = append(id.Purposes, f.Privacy.Purpose)
				}
			}
		}
	}
	return id
}

// supportConfig is the application as if it had no way to talk, call, write
// together, keep files or reach another system.
func supportConfig(c Config) Config {
	c.Mail, c.Discussions, c.Writing, c.Canvas, c.Calls, c.Assistant, c.Calendar, c.Files = nil, nil, nil, nil, nil, nil, nil, nil
	c.Portal, c.Automations, c.SaveRules, c.Schedules, c.Inbox, c.Paying, c.DailyRates, c.Offline = nil, nil, nil, nil, nil, nil, nil, nil
	c.Statements = nil
	c.Imports, c.Prints, c.SavedViews, c.OwnReports, c.OwnPages, c.Notices, c.Clocks = nil, nil, nil, nil, nil, nil, nil
	return c
}

var fieldNamed = regexp.MustCompile(`[A-Za-z]+_[A-Za-z0-9_]+`)

// privately are the records of every feature in which people talk, write, meet or
// reach another system: whatever such a feature calls its Resource.
func (a *Engine) privately() (out []string) {
	c := a.config
	var walk func(any)
	walk = func(x any) {
		switch x := x.(type) {
		case map[string]any:
			if route, ok := x["Resource"].(string); ok {
				out = append(out, route)
			}
			for _, y := range x {
				walk(y)
			}
		case []any:
			for _, y := range x {
				walk(y)
			}
		}
	}
	for _, part := range []any{c.Discussions, c.Mail, c.Writing, c.Canvas, c.Calls, c.Assistant, c.Calendar, c.Files, c.SaveRules, c.Automations, c.Paying, c.SavedViews, c.OwnReports, c.OwnPages} {
		text, e := json.Marshal(part)
		var x any
		if e != nil || json.Unmarshal(text, &x) != nil {
			panic("the settings of the application cannot be read")
		}
		walk(x)
	}
	if c.Writing != nil {
		out = append(out, slices.Collect(maps.Keys(c.Writing.On))...)
	}
	if c.Canvas != nil {
		out = append(out, slices.Collect(maps.Keys(c.Canvas.On))...)
	}
	if c.Mail != nil && c.Mail.People != nil {
		// Mail knows the people of customers, and does not own them.
		out = slices.DeleteFunc(out, func(route string) bool { return route == c.Mail.People.Resource })
	}
	return slices.DeleteFunc(out, func(route string) bool { return route == c.IdentityResource })
}

// supportPolicy is a role that can look and not touch.
func (a *Engine) supportPolicy(p Policy, x *supportVisit) Policy {
	c := a.config
	p.Hidden = maps.Clone(p.Hidden)
	if p.Hidden == nil {
		p.Hidden = map[string][]string{}
	}
	unread := map[string]bool{}
	for _, r := range a.model {
		for _, f := range r.Fields {
			switch {
			case f.Private || f.protected() && !f.personal():
				p.Hidden[r.Route] = append(slices.Clone(p.Hidden[r.Route]), f.Name)
			case x.Personal || !c.Support.masks(r, f):
				continue
			case f.Type != "string":
				p.Hidden[r.Route] = append(slices.Clone(p.Hidden[r.Route]), f.Name)
			default:
				if p.masked == nil {
					p.masked = map[string][]string{}
				}
				p.masked[r.Route] = append(p.masked[r.Route], f.Name)
			}
			unread[f.Name] = true
		}
	}
	closed := slices.Concat(a.guarded(), a.privately())
	if s := c.Support; s != nil {
		closed = append(closed, s.Without...)
	}
	shut := func(route string) bool { return slices.Contains(closed, route) }
	p.Actions, p.Create, p.Edit, p.Merge, p.Email, p.Notes, p.Enters, p.Queue, p.Near, p.Inside = nil, nil, nil, nil, nil, nil, nil, nil, nil, nil
	p.Shared = slices.DeleteFunc(slices.Clone(p.Shared), shut)
	p.Owner = nil
	p.Changes = false
	// Figures add up records that a role cannot open, and a report can be about
	// a value that support does not read.
	p.Figures = nil
	p.Reports = slices.DeleteFunc(slices.Clone(p.Reports), func(name string) bool {
		d := c.Reports[name]
		for _, one := range d.Collections {
			if shut(one.Resource) || shut(c.Lines[one.Resource].Parent) {
				return true
			}
		}
		text, e := json.Marshal(d)
		return e != nil || slices.ContainsFunc(fieldNamed.FindAllString(string(text), -1), func(name string) bool { return unread[name] })
	})
	p.Pages = slices.DeleteFunc(slices.Clone(p.Pages), func(page string) bool {
		if a.resource(page) == nil {
			return c.Support == nil || page == c.Support.Page || !slices.Contains(c.Support.Plain, page)
		}
		return !slices.Contains(p.Shared, page)
	})
	return p
}

// supportServes answers everything that support asks for. An address that is
// not a page of the role does not exist here.
func (root *Engine) supportServes(w http.ResponseWriter, r *http.Request, x *supportVisit, files http.Handler, alone bool) {
	path := r.URL.Path
	if strings.Contains(path, "..") || strings.Contains(path, "//") || strings.Contains(path, "\\") {
		http.NotFound(w, r)
		return
	}
	text := func(kind, body string) {
		w.Header().Set("Content-Type", kind+"; charset=utf-8")
		w.Write([]byte(body))
	}
	switch path {
	case "/support.js":
		text("text/javascript", supportJS)
		return
	case "/support.css":
		text("text/css", supportCSS)
		return
	case "/commands.css":
		text("text/css", commandsCSS+"\n"+chartsCSS+"\n"+calendarCSS+"\n"+canvasCSS+"\n"+mirrorCSS+"\n"+cardsCSS)
		return
	case "/drawn.css":
		text("text/css", drawnCSS)
		return
	case "/early.js":
		text("text/javascript", earlyJS)
		return
	case "/accounts.css":
		text("text/css", accountsCSS)
		return
	}
	release, e := root.acquire(!alone)
	if e != nil {
		http.Error(w, "Model refresh failed", http.StatusServiceUnavailable)
		return
	}
	defer release()
	id := x.identity(root)
	id.Preferences = root.preferences(id, asks(r))
	if strings.HasPrefix(path, "/static/") {
		if !strings.HasSuffix(path, ".js") || !root.spokenScript(w, r, id, strings.TrimPrefix(path, "/static/")) {
			files.ServeHTTP(struct{ http.ResponseWriter }{w}, r)
		}
		return
	}
	a := root.as(id)
	speakTo(w, a.words())
	out := &mountedWriter{ResponseWriter: w, base: "/" + root.opt.AppPrefix, theme: themeOf(r)}
	if target := root.config.Aliases[path]; target != "" {
		path = target
	}
	if path == "/" || path == "/index.html" {
		http.Redirect(w, r, "/"+root.opt.AppPrefix+a.supportHome(), http.StatusFound)
		return
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 2 {
		if target := root.config.Aliases["/"+parts[0]+"/:id"]; target != "" {
			parts = strings.Split(strings.Trim(strings.Replace(target, ":id", parts[1], 1), "/"), "/")
		}
	}
	if len(parts) > 2 || !a.opens(parts[0]) {
		http.Error(w, "Support cannot open this.", http.StatusNotFound)
		return
	}
	r.URL.Path = "/" + strings.Join(parts, "/")
	if e := root.noteSeen(r.Context(), x, parts, r.URL.Query()); e != nil {
		http.Error(w, "What support sees cannot be noted now, so nothing is shown.", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Language", a.execution().Language)
	page := &supportWriter{header: w.Header()}
	a.page(page, r, parts)
	page.send(out, a, x)
	out.flush()
}

func (a *Engine) supportHome() string {
	if home := strings.Trim(a.home(), "/"); a.opens(home) {
		return "/" + home
	}
	for _, page := range a.policy.Pages {
		if a.opens(page) {
			return "/" + page
		}
	}
	return "/none"
}

// askedParts writes what an address asks for as name=value.
func askedParts(args url.Values) (out []string) {
	for _, name := range slices.Sorted(maps.Keys(args)) {
		for _, value := range args[name] {
			out = append(out, name+"="+value)
		}
	}
	return out
}

// olderThan is the number that an older part of a list goes on from.
func olderThan(before []any) int {
	if len(before) == 0 {
		return 0
	}
	return max(0, idIn(before[0]))
}

// noteSeen keeps the page and everything that its address asks for, as it was
// asked. Only the company reads it. What does not fit is no page.
func (a *Engine) noteSeen(ctx context.Context, x *supportVisit, parts []string, args url.Values) error {
	id := 0
	if len(parts) == 2 {
		id = parseID(parts[1])
	}
	asked := url.Values{}
	for name, values := range args {
		for _, value := range values {
			if value != "" {
				asked.Add(name, value)
			}
		}
	}
	beside := asked.Encode()
	if len(beside) > 4000 || !utf8.ValidString(strings.Join(askedParts(asked), "")) || strings.Contains(beside, "%00") {
		return fmt.Errorf("too much in one address")
	}
	return changedOne(a.db.ExecContext(ctx, a.supportSQL("INSERT INTO @support_seen(visit,page,record,beside) SELECT id,$2,$3,$4 FROM @support_visit WHERE id=$1 AND decision='yes' AND over IS NULL AND expires>clock_timestamp()"), x.ID, parts[0], id, beside))
}

// supportWriter holds a page back until it is whole, and puts the bar on it.
type supportWriter struct {
	header http.Header
	body   bytes.Buffer
	code   int
}

func (w *supportWriter) Header() http.Header { return w.header }
func (w *supportWriter) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = 200
	}
	return w.body.Write(b)
}
func (w *supportWriter) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
}

var supportHead = regexp.MustCompile(`(?i)<body[^>]*>`)

func (w *supportWriter) send(to http.ResponseWriter, a *Engine, x *supportVisit) {
	if w.code == 0 {
		w.code = 200
	}
	for _, name := range []string{"Content-Length", "ETag", "Last-Modified"} {
		w.header.Del(name)
	}
	w.header.Set("Cache-Control", "no-store")
	if w.code >= 400 {
		// What went wrong can name a value that support does not see.
		http.Error(to, map[bool]string{true: "This page cannot be shown to support.", false: "There is nothing here for support."}[w.code >= 500], w.code)
		return
	}
	body := w.body.Bytes()
	if at := supportHead.FindIndex(body); at != nil {
		bar := fmt.Sprintf(`<link rel="stylesheet" href="/support.css"><script defer src="/support.js?visit=%d"></script><div id="support-bar" role="status"><strong>%s</strong> <span>%s · %s · %s</span><form data-plain method="post" action="/support/leave"><button>%s</button></form></div>`,
			x.ID, html.EscapeString(a.say("Support, only looking")), html.EscapeString(x.Operator), html.EscapeString(a.say(label(x.Role))), html.EscapeString(a.sayWith("until {1}", x.Until.UTC().Format("15:04")+" UTC")), html.EscapeString(a.say("Leave")))
		body = slices.Concat(body[:at[1]], []byte(bar), body[at[1]:])
	}
	to.WriteHeader(w.code)
	to.Write(body)
}

//go:embed support.js
var supportJS string

const supportCSS = `#support-bar{position:sticky;top:0;z-index:2147483000;display:flex;flex-wrap:wrap;align-items:center;gap:4px 12px;padding:6px 14px;background:#7a2e00;color:#fff;font:13px/1.4 system-ui}#support-bar form{margin:0;margin-inline-start:auto}#support-bar button{min-height:28px;padding:2px 12px;border:1px solid #fff;border-radius:6px;background:transparent;color:#fff;font:inherit;cursor:pointer}a[href*="/export/"],a[href*="/print/"],a[href*="/import"],a[href*="/create"]{display:none!important}`

// supportOpen are the functions of pages that work for support, because they
// only read what its own narrowed view has. Every other one answers as if there
// was nothing, also one that somebody adds later without a thought of support:
// what people say, their mail, files and meetings, what changed before, other
// companies and other systems.
var supportOpen = strings.Fields(`
	activeChildren activeFilters address adds affects analysis ancestors anyOf arrange asks available average barcode beyond books booksIn branches
	businessZone canFigure canReport canState cardOf cell choice choices chosen closedThrough coalesce code columns combinations companyName connected count
	bundled couponWorks date daysOff daysSince decimal defaultValue dict difference drawnAttached drawnColumns drawnFields drawnForm drawnLists drawnPicker editable enabled envelopes exact exploded field fieldname fields figures
	findCode first fixed float folds forced forecast formParts from fullDate goals groupBy groupTotals groups hasField highlights home
	hoursSince href human id iff initials inputAmount items joined keep keys label laidOut languages latest layoutOf len lineName lineParent
	lineReference lineRoutes lines linkedHere list listBoard listCalendar listFields listMode load lower lowerFirst may menuLists moment monthName
	monthsOf naming nearest next noun number numberHistory numberHolders numberReach numberTrail numbersFor numeric offers onCalendar orderBy outlook
	ownFields ownLists ownRules page pageName party percent periodName periodRows periodSpan periods picker placedParts position prefix presentation prev
	principal printable prior probability problem proofMissing proposals puts quarter quarters query ratio ready record recordParts recordTitle reference
	relatable related relationWords relations report resource round roundNow rounded route rows running same scope search sentence sequence several
	severalOptions share shipped single sortKey sortedBy sorting sourceOf spans spares stamp statement states steady subtotals sum takes tallied tally
	textHTML timeline times title today top total totalIn under until up url usedIn version where whole window words yearBefore zones`)

// forSupport takes away what support does not see.
func (a *Engine) forSupport(all map[string]any) {
	// Pages greet who looks at them, and support is no person of the company.
	if record, ok := all["record"].(func(string, any) Row); ok {
		all["record"] = func(route string, id any) Row {
			if r := a.resource(route); r != nil && route == a.config.IdentityResource && idIn(id) == 0 {
				return Row{r.prefix() + "_id": 0, r.prefix() + "_name": a.say("Support")}
			}
			return record(route, id)
		}
	}
	for name, f := range all {
		if slices.Contains(supportOpen, name) {
			continue
		}
		kind := reflect.TypeOf(f)
		if kind.Kind() != reflect.Func {
			panic("a page gets something that is no function: " + name)
		}
		all[name] = reflect.MakeFunc(kind, func([]reflect.Value) []reflect.Value {
			out := make([]reflect.Value, kind.NumOut())
			for i := range out {
				out[i] = reflect.Zero(kind.Out(i))
				if t := kind.Out(i); t.Kind() == reflect.Map {
					out[i] = reflect.MakeMap(t)
				}
			}
			return out
		}).Interface()
	}
}
