package binnenkern

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// helpedApp has firms with something of every kind in them that support may or
// may not read.
func helpedApp(t *testing.T, change ...string) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field.","optional":true%s}`, name, label(name[4:]), kind, more)
	}
	needed := func(name, kind, more string) string {
		return strings.Replace(field(name, kind, more), `,"optional":true`, "", 1)
	}
	table := func(route, name, prefix string, fields ...string) string {
		whole := func(name string) string {
			return fmt.Sprintf(`{"name":%q,"label":%q,"type":"integer","description":"A field."}`, name, label(name[4:]))
		}
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, name, strings.Join(append([]string{whole(prefix + "_id"), whole(prefix + "_version")}, fields...), ","))
	}
	of := func(class, purpose string) string {
		return fmt.Sprintf(`,"privacy":{"class":%q,"subject":"customer","purpose":%q}`, class, purpose)
	}
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("firms", "firm_frm", "frm", field("frm_name", "string", of("personal", "contact")), field("frm_mail", "string", of("personal", "letters")), field("frm_city", "string", ""), field("frm_memo", "string", ""),
			field("frm_state", "string", `,"enum":["New","Known"]`), field("frm_worth", "number", ""), field("frm_size", "number", ""), field("frm_rank", "string", of("text", "credit")),
			field("frm_key", "string", `,"private":true`+of("restricted", "vault")), field("frm_money", "string", `,"enum":["EUR","USD"]`), field("frm_price", "number", `,"currencyField":"frm_money"`), field("frm_usr_fk", "integer", "")),
		table("jobs", "job_job", "job", field("job_name", "string", ""), field("job_frm_fk", "integer", ""), field("job_hours", "number", "")),
		table("notes", "note_nte", "nte", field("nte_name", "string", ""), field("nte_frm_fk", "integer", "")),
		table("messages", "message_msg", "msg", needed("msg_about", "string", `,"any":true`), needed("msg_text", "string", `,"limit":4000,"privacy":{"class":"text","subject":"employee","purpose":"operations"}`), needed("msg_usr_fk", "integer", ""), needed("msg_at", "string", ""), field("msg_edited", "string", ""), needed("msg_removed", "boolean", "")),
		table("mentions", "mention_mnt", "mnt", needed("mnt_msg_fk", "integer", ""), needed("mnt_target", "string", `,"any":true`)),
		table("follows", "follow_flw", "flw", needed("flw_usr_fk", "integer", ""), needed("flw_about", "string", `,"any":true`), needed("flw_seen", "integer", ""), needed("flw_muted", "boolean", "")),
	}, ",") + "]"
	app := `{"name":"Helped","home":"/firms","IdentityResource":"users","DefaultUser":1,"AccountingCurrency":"EUR",
	"Regions":{"en-US":{"Language":"en","DateFormat":"Jan 2","Direction":"ltr"},"nl-NL":{"Language":"nl","DateFormat":"02-01-2006","Direction":"ltr"}},"Defaults":{"Locale":"en-US"},
	"Aliases":{"/customers":"/firms","/customers/:id":"/firms/:id"},
	"Support":{"Page":"support_access","Roles":["clerk","maker"],"Plain":["today","support_access"],"Without":["notes"],"Shown":["firms.city","*.name"],"Masked":["firms.worth"]},
	"Discussions":{"Messages":{"Resource":"messages","About":"msg_about","Text":"msg_text","Author":"msg_usr_fk","At":"msg_at","Edited":"msg_edited","Removed":"msg_removed"},
		"Mentions":{"Resource":"mentions","Message":"mnt_msg_fk","Target":"mnt_target"},
		"Follows":{"Resource":"follows","Person":"flw_usr_fk","About":"flw_about","Seen":"flw_seen","Muted":"flw_muted"}},
	"Actions":{"know":{"Description":"Get to know a firm.","Resource":"firms","Set":{"frm_state":"Known"}}},
	"Reports":{"hours":{"Description":"The hours.","Collections":{"all":{"Resource":"jobs","Sum":"job_hours"}}},
		"worth":{"Description":"The worth.","Collections":{"all":{"Resource":"firms","Sum":"frm_worth"}}},
		"written":{"Description":"The notes.","Collections":{"all":{"Resource":"notes"}}}},
	"Policies":{
		"clerk":{"Pages":["firms","jobs","notes","today","other","support_access"],"Shared":["users","firms","jobs","notes"],"Create":["firms"],"Edit":["firms"],"Actions":["know"],"Hidden":{"firms":["frm_size"]},"Reports":["hours","worth","written"]},
		"maker":{"Pages":["jobs","firms"],"Shared":["users","jobs"],"Owner":{"firms":"frm_usr_fk"}},
		"seller":{"Pages":["firms"],"Shared":["users","firms"]},
		"guard":{"Pages":["today"]},
		"clean":{"Shared":["users"]}}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	dir := t.TempDir()
	page := func(body string) string {
		return `<!doctype html><html><head><title>Helped</title></head><body class="all">` + body + `</body></html>`
	}
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "languages/nl.json": `{"Changes":"Wijzigingen"}`,
		"seed.json": `{"users":[{"id":1,"version":1,"name":"Ada"},{"id":2,"version":1,"name":"Ben"}],
			"firms":[{"id":1,"version":1,"name":"Grace Farms","mail":"grace@example.test","city":"Delft","memo":"Calls at night","state":"Known","worth":7311,"size":4422,"rank":"Rank B","key":"Vault 9","money":"EUR","price":12,"usr_fk":1}],
			"jobs":[{"id":1,"version":1,"name":"Repair","frm_fk":1,"hours":3}],"notes":[{"id":1,"version":1,"name":"Whisper","frm_fk":1}]}`,
		"pages/firms/index.html": page(`{{range rows "firms"}}<p>{{.frm_name}}|{{.frm_mail}}|{{.frm_city}}|{{.frm_memo}}|{{.frm_state}}|{{.frm_worth}}|{{.frm_size}}|{{.frm_rank}}|{{.frm_money}}|{{.frm_price}}</p>{{end}}<i>{{len (activity "firms" 1)}} changes</i>`),
		"pages/firms/[id].html":  page(`<main source="firms" record=":id"><b>{{.frm_city}}</b>{{index (record "users" 0) "usr_name"}} {{index (record "users" 1) "usr_name"}}</main>`),
		"pages/jobs/index.html":  page(`{{range rows "jobs"}}<p>{{.job_name}}</p>{{end}}`),
		"pages/notes/index.html": page(`{{range rows "notes"}}<p>{{.nte_name}}</p>{{end}}`), "pages/messages/index.html": page(`Talk`),
		"pages/today/index.html": page(`<p>Today is plain {{lang .}}</p>`), "pages/other/index.html": page(`Other`), "pages/support_access/index.html": page(`Access`),
	} {
		file := filepath.Join(dir, name)
		if e := os.MkdirAll(filepath.Dir(file), 0o700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(file, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

// helped is a company with a desk for whoever runs the service.
type helped struct {
	*testing.T
	a      *Engine
	h      http.Handler
	cookie string
}

func newHelped(t *testing.T, change ...string) *helped {
	t.Helper()
	at := os.Getenv("BK_LISTS_TEST_DATABASE")
	if at == "" {
		t.Skip("use tests/lines.sh")
	}
	o := Options{Dir: helpedApp(t, change...), DatabaseURL: at, InitDatabase: true, HoldSchedules: true, Tenant: "north", Identities: []Identity{
		{Login: "ada", User: 1, Role: "admin", Secret: "ada"}, {Login: "ben", User: 2, Role: "clerk", Secret: "ben"}}}
	a, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	a.Close()
	o.InitDatabase = false
	if a, e = Open(o); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(a.Close)
	fleet, e := Fleet(map[string]*Engine{"north.test": a})
	if e != nil {
		t.Fatal(e)
	}
	desk, e := OperatorFleet(fleet, map[string]string{"north.test": "north"}, OperatorDirectory{Host: "desk.test", Users: []Operator{
		{Login: "helen", Role: "support", Secret: strings.Repeat("helen", 5), Tenants: []string{"north"}},
		{Login: "hugo", Role: "support", Secret: strings.Repeat("hugoo", 5), Tenants: []string{"north"}}}})
	if e != nil {
		t.Fatal(e)
	}
	return &helped{T: t, a: a, h: desk}
}

func (s *helped) ask(r *http.Request, code int) *httptest.ResponseRecorder {
	s.Helper()
	w := httptest.NewRecorder()
	s.h.ServeHTTP(w, r)
	if w.Code != code {
		s.Fatalf("%s %s: %d, not %d: %.300s", r.Method, r.URL, w.Code, code, w.Body.String())
	}
	return w
}
func (s *helped) desk(login string, pairs ...string) string {
	s.Helper()
	form := url.Values{"tenant": {"north"}}
	for i := 0; i+1 < len(pairs); i += 2 {
		form.Set(pairs[i], pairs[i+1])
	}
	r := httptest.NewRequest("POST", "http://desk.test/visits", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "http://desk.test")
	r.SetBasicAuth(login, map[string]string{"helen": strings.Repeat("helen", 5), "hugo": strings.Repeat("hugoo", 5)}[login])
	return s.ask(r, 200).Body.String()
}
func (s *helped) asks(reason string, minutes int) string {
	s.Helper()
	return s.desk("helen", "do", "ask", "ticket", "case-7", "reason", reason, "minutes", fmt.Sprint(minutes))
}
func (s *helped) decide(login string, code int, in Row) string {
	s.Helper()
	body, _ := json.Marshal(in)
	r := httptest.NewRequest("POST", "http://north.test/api/support-access", strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "http://north.test")
	r.SetBasicAuth(login, login)
	return s.ask(r, code).Body.String()
}
func (s *helped) key(id int) string {
	s.Helper()
	m := regexp.MustCompile(`name="key" value="([^"]+)"`).FindStringSubmatch(s.desk("helen", "do", "open", "visit", fmt.Sprint(id)))
	if m == nil {
		s.Fatal("no key for", id)
	}
	return m[1]
}
func (s *helped) enters(key string, code int) *httptest.ResponseRecorder {
	s.Helper()
	r := httptest.NewRequest("POST", "http://north.test/support/enter", strings.NewReader(url.Values{"key": {key}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return s.ask(r, code)
}

// visit asks, approves and enters, and gives the number.
func (s *helped) visit(role string, personal bool) int {
	s.Helper()
	s.asks("An order looks wrong", 60)
	id := s.count("SELECT max(id) FROM @support_visit")
	s.decide("ada", 200, Row{"id": id, "op": "approve", "role": role, "minutes": 60, "personal": personal})
	for _, c := range s.enters(s.key(id), 303).Result().Cookies() {
		if strings.HasPrefix(c.Name, "bk_support_") {
			s.cookie = c.Name + "=" + c.Value
		}
	}
	return id
}
func (s *helped) look(method, path string, code int, headers ...string) *httptest.ResponseRecorder {
	s.Helper()
	r := httptest.NewRequest(method, "http://north.test"+path, nil)
	r.Header.Set("Accept", "text/html")
	r.Header.Set("Cookie", s.cookie)
	for i := 0; i < len(headers); i += 2 {
		if headers[i] == "Cookie" {
			headers[i+1] = s.cookie + "; " + headers[i+1]
		}
		r.Header.Set(headers[i], headers[i+1])
	}
	return s.ask(r, code)
}
func (s *helped) see(path string) string {
	s.Helper()
	return s.look("GET", "/app"+path, 200).Body.String()
}
func (s *helped) count(text string) (n int) {
	s.Helper()
	if e := s.a.db.QueryRow(s.a.supportSQL(text)).Scan(&n); e != nil {
		s.Fatal(text, e)
	}
	return n
}
func (s *helped) change(text string) {
	s.Helper()
	if _, e := s.a.db.Exec(s.a.supportSQL(text)); e != nil {
		s.Fatal(text, e)
	}
}

// boss is what an administrator of the company sees.
func (s *helped) boss() *Engine { return s.a.as(Identity{Login: "ada", User: 1, Role: "admin"}) }

func TestSupportRules(t *testing.T) {
	for _, x := range [][3]string{
		{`"Page":"support_access"`, `"Page":"Support access"`, "a page of its own"},
		{`"Page":"support_access"`, `"Page":"api"`, "a page of its own"},
		{`"Roles":["clerk","maker"]`, `"Roles":["nobody"]`, "the pages of nobody"},
		{`"Roles":["clerk","maker"]`, `"Roles":["guard"]`, "the pages of guard"},
		{`"Roles":["clerk","maker"]`, `"Roles":["clean"]`, "the pages of clean"},
		{`"Without":["notes"]`, `"Without":["secrets"]`, "do without secrets"},
		{`"firms.city"`, `"firms.town"`, "names firms.town"},
		{`"firms.city"`, `"jobs.city"`, "names jobs.city"},
		{`"firms.city"`, `"city"`, "names city"},
		{`"firms.worth"`, `"*.wealth"`, "names *.wealth"},
	} {
		a, e := Open(Options{Dir: helpedApp(t, x[0], x[1])})
		if e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
	// Without a database nobody can ask, and the page says nothing.
	a, e := Open(Options{Dir: helpedApp(t)})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	if a.takesSupport() || a.deskVisit(t.Context(), &fleetCall{Operator: "helen", Ask: &SupportAsk{Do: "look"}}) != forbidden {
		t.Fatal("support can ask here")
	}
}

func TestSupportRequests(t *testing.T) {
	s := newHelped(t)
	wrong := "Write a case reference"
	for _, x := range []struct {
		ticket, reason string
		minutes        int
		fine           bool
	}{
		{"case-7", "Four", 60, false}, {"case-7", "  a \n b ", 60, false}, {"case-7", strings.Repeat("é", 301), 60, false}, {"case 7", "Something is wrong", 60, false}, {"", "Something is wrong", 60, false},
		{"case-7", "Something is wrong", 14, false}, {"case-7", "Something is wrong", 481, false},
		{"case-7", "Fives", 15, true}, {"case-7", strings.Repeat("é", 300), 480, true}, {"case-7", "  Something \n is  wrong ", 60, true},
	} {
		if got := s.desk("helen", "do", "ask", "ticket", x.ticket, "reason", x.reason, "minutes", fmt.Sprint(x.minutes)); strings.Contains(got, wrong) == x.fine {
			t.Fatalf("%+v: %.400s", x, got)
		}
	}
	if s.count("SELECT count(*) FROM @support_visit") != 3 || s.count("SELECT count(*) FROM @support_visit WHERE reason='Something is wrong'") != 1 {
		t.Fatal("not as it was asked")
	}
	// Three that wait are enough. Somebody else has three of their own.
	often := "often enough"
	holds(t, s.asks("Something is wrong", 60), often)
	lacks(t, s.desk("hugo", "do", "ask", "ticket", "case-7", "reason", "Something is wrong", "minutes", "60"), often)
	// What was answered or lapsed waits no more, and ten a day are enough.
	s.change("UPDATE @support_visit SET decision='no'")
	for range 7 {
		lacks(t, s.asks("Something is wrong", 60), often)
		s.change("UPDATE @support_visit SET decision='no'")
	}
	holds(t, s.asks("Something is wrong", 60), often)
	s.change("UPDATE @support_visit SET asked=asked-interval '25 hours'")
	lacks(t, s.asks("Something is wrong", 60), often)

	id := s.count("SELECT max(id) FROM @support_visit")
	log := func(action string) int {
		return s.count(fmt.Sprintf("SELECT count(*) FROM @operator_audit WHERE action='%s:%d'", action, id))
	}
	if log("visit-asked") != 1 {
		t.Fatal("nobody noted the request")
	}
	// Support cannot walk away from what it was refused, or from what is over.
	s.decide("ada", 200, Row{"id": id, "op": "refuse"})
	s.desk("helen", "do", "leave", "visit", fmt.Sprint(id))
	if log("visit-refuse") != 1 || log("visit-left") != 0 {
		t.Fatal("the log is wrong")
	}
	s.decide("ada", 422, Row{"id": id, "op": "approve", "role": "clerk", "minutes": 60})
	s.asks("Something is wrong", 60)
	id++
	// Not after a week either.
	s.change("UPDATE @support_visit SET asked=asked-interval '8 days'")
	s.decide("ada", 422, Row{"id": id, "op": "approve", "role": "clerk", "minutes": 60})
	holds(t, s.desk("helen", "do", "look"), "lapsed")
}

func TestSupportDecisions(t *testing.T) {
	s := newHelped(t)
	s.asks("An order looks wrong", 480)
	approve := func(change Row) Row {
		in := Row{"id": 1, "op": "approve", "role": "clerk", "minutes": 60}
		maps.Copy(in, change)
		return in
	}
	// Only an administrator who is a person decides.
	s.decide("ben", 403, approve(nil))
	for _, role := range []string{"", "admin", "seller", "guard", "clean", "nobody"} {
		s.decide("ada", 422, approve(Row{"role": role}))
	}
	for _, minutes := range []any{0, -1, 481, "0", "no", nil} {
		s.decide("ada", 422, approve(Row{"minutes": minutes}))
	}
	s.decide("ada", 403, approve(Row{"op": "keep"}))
	s.decide("ada", 422, approve(Row{"id": 2}))
	// A form sends texts.
	s.decide("ada", 200, approve(Row{"id": "1", "minutes": "480", "personal": "on"}))
	if s.count("SELECT count(*) FROM @support_visit WHERE personal AND role='clerk' AND decider='ada' AND expires=decided+interval '480 minutes'") != 1 {
		t.Fatal("not as it was decided")
	}
	s.asks("An order looks wrong", 15)
	s.decide("ada", 422, approve(Row{"id": 2, "minutes": 16}))
	s.decide("ada", 200, approve(Row{"id": 2, "minutes": 1, "personal": "off"}))
	if s.count("SELECT count(*) FROM @support_visit WHERE id=2 AND NOT personal AND expires=decided+interval '1 minute'") != 1 {
		t.Fatal("not as it was decided")
	}
	if s.count("SELECT count(*) FROM @operator_audit WHERE actor='tenant/ada' AND action IN ('visit-approve:1','visit-approve:2')") != 2 {
		t.Fatal("nobody noted the decisions")
	}
	if got := s.a.supportRoles(); !slices.Equal(got, []string{"clerk", "maker"}) {
		t.Fatal(got)
	}
	s.a.announced.Load().Support.Roles = nil
	if got := s.a.supportRoles(); !slices.Equal(got, []string{"clerk", "maker", "seller"}) {
		t.Fatal(got)
	}
}

func TestSupportKeys(t *testing.T) {
	s := newHelped(t)
	// Without a visit the gate says that it is over, and nothing else.
	w := s.look("GET", "/app/support/ended", 200)
	holds(t, w.Body.String(), supportEnd)
	for name, want := range map[string]string{"Cache-Control": "no-store", "Clear-Site-Data": `"cache"`, "Content-Type": "text/html; charset=utf-8"} {
		if got := w.Header().Get(name); got != want {
			t.Fatal(name, got)
		}
	}
	holds(t, w.Header().Get("Content-Security-Policy"), "default-src 'none'", "frame-ancestors 'none'")
	s.look("GET", "/app/support/still?visit=1", 403)
	s.look("GET", "/support/enter", 401)

	id := s.visit("clerk", false)
	first := s.cookie
	if s.count(fmt.Sprintf("SELECT count(*) FROM @operator_audit WHERE actor='operator/helen' AND action IN ('visit-opened:%d','visit-entered:%d')", id, id)) != 2 {
		t.Fatal("nobody noted the visit")
	}
	// A key counts once, and for a minute. So does a second browser.
	key := s.key(id)
	s.change("UPDATE @support_visit SET key_until=clock_timestamp()-interval '1 second'")
	holds(t, s.enters(key, 403).Body.String(), supportEnd)
	holds(t, s.enters("short", 403).Body.String(), supportEnd)
	holds(t, s.enters(strings.Repeat("x", 2000), 403).Body.String(), supportEnd)
	key = s.key(id)
	w = s.enters(key, 303)
	c := w.Result().Cookies()[0]
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || time.Until(c.Expires) > supportSession+time.Minute || time.Until(c.Expires) < supportSession-time.Minute || w.Header().Get("Location") != "/app/" {
		t.Fatal(c, w.Header())
	}
	s.enters(key, 403)
	// The browser of before is out, and forgets its cookie.
	s.cookie = first
	w = s.look("GET", "/app/firms", 403)
	if gone := w.Result().Cookies(); len(gone) != 1 || gone[0].MaxAge != -1 || gone[0].Value != "" {
		t.Fatal(gone)
	}
	s.cookie = c.Name + "=" + c.Value
	s.look("GET", "/app/support/still?visit="+fmt.Sprint(id), 204)
	s.look("GET", "/app/support/still?visit=99", 403)
	if to := s.look("GET", "/app/support/ended", 302).Header().Get("Location"); to != "/app/" {
		t.Fatal(to)
	}
	// After an hour the desk has to open it again.
	s.change("UPDATE @support_visit SET session_until=clock_timestamp()-interval '1 second'")
	s.look("GET", "/app/firms", 403)
	s.change("UPDATE @support_visit SET session_until=clock_timestamp()+interval '1 hour'")
	s.see("/firms")
	// A role that is no longer open to support ends it.
	roles := s.a.announced.Load().Support.Roles
	s.a.announced.Load().Support.Roles = []string{"maker"}
	s.look("GET", "/app/firms", 403)
	s.a.announced.Load().Support.Roles = roles
	// Leaving takes the same page, and is not for another site.
	s.look("GET", "/app/support/leave", 404)
	s.look("POST", "/app/support/leave", 403, "Origin", "http://elsewhere.test", "Sec-Fetch-Site", "cross-site")
	s.see("/firms")
	w = s.look("POST", "/app/support/leave", 200, "Origin", "http://north.test", "Sec-Fetch-Site", "same-origin")
	holds(t, w.Body.String(), supportEnd)
	if gone := w.Result().Cookies(); len(gone) != 1 || gone[0].MaxAge != -1 {
		t.Fatal(gone)
	}
	s.look("GET", "/app/firms", 403)
	// The desk can open it again until somebody ends it.
	s.key(id)
	s.desk("helen", "do", "leave", "visit", fmt.Sprint(id))
	holds(t, s.desk("helen", "do", "open", "visit", fmt.Sprint(id)), "not open any more")
	if s.count("SELECT count(*) FROM @operator_audit WHERE action LIKE 'visit-left:%'") != 1 {
		t.Fatal("nobody noted the end")
	}
}

func TestSupportSeesLittle(t *testing.T) {
	s := newHelped(t)
	id := s.visit("clerk", false)
	w := s.look("GET", "/app/firms", 200)
	body := w.Body.String()
	holds(t, body, "<p>FRM-1|[masked]|Delft|[masked]|Known||", "|EUR|12</p>", "<i>0 changes</i>", `<body class="all"><link rel="stylesheet" href="/support.css">`, fmt.Sprintf("/support.js?visit=%d", id), "Support, only looking", "helen", "Clerk")
	lacks(t, body, "Grace", "grace@", "night", "7311", "4422", "Rank B", "Vault")
	if got := w.Header(); got.Get("Cache-Control") != "no-store" || got.Get("ETag") != "" || got.Get("Content-Language") != "en" {
		t.Fatal(got)
	}
	// Nobody of the company looks, so nobody of it is greeted.
	body = s.see("/firms/1")
	holds(t, body, "<b>Delft</b>Support Ada")
	holds(t, s.see("/customers/1"), "<b>Delft</b>")
	holds(t, s.see("/customers"), "Delft")
	holds(t, s.see("/jobs"), "Repair")
	holds(t, s.see("/today"), "Today is plain en")
	for _, path := range []string{"/app/", "/app", "/app/index.html"} {
		if to := s.look("GET", path, 302).Header().Get("Location"); to != "/app/firms" {
			t.Fatal(path, to)
		}
	}
	// What is not for support does not exist.
	for _, path := range []string{"/app/notes", "/app/messages", "/app/other", "/app/support_access", "/app/nothing", "/app/firms/1/more", "/app/a//b", `/app/firms/..%5cnotes`, "/app/firms/%2e%2e/notes", "/api/firms", "/app/export/firms", "/mcp"} {
		lacks(t, s.look("GET", path, 404).Body.String(), "Whisper", "Talk", "Delft")
	}
	holds(t, s.look("GET", "/app/firms/99", 404).Body.String(), "There is nothing here for support.")
	for _, method := range []string{"POST", "PUT", "DELETE", "PATCH"} {
		holds(t, s.look(method, "/app/firms", 403).Body.String(), "cannot change anything")
	}
	s.look("GET", "/app/firms", 403, "Accept", "text/event-stream")
	s.look("GET", "/app/firms", 403, "Upgrade", "websocket")
	// A sign-in beside the cookie does not widen what support sees.
	other := httptest.NewRequest("GET", "http://north.test/app/firms", nil)
	other.SetBasicAuth("ada", "ada")
	other.Header.Set("Cookie", s.cookie)
	lacks(t, s.ask(other, 200).Body.String(), "Grace", "7311")
	for path, kind := range map[string]string{"/support.js": "text/javascript", "/early.js": "text/javascript", "/support.css": "text/css", "/commands.css": "text/css", "/drawn.css": "text/css", "/accounts.css": "text/css"} {
		if w := s.look("GET", path, 200); w.Body.Len() < 100 || w.Header().Get("Content-Type") != kind+"; charset=utf-8" {
			t.Fatal(path, w.Body.Len(), w.Header())
		}
	}
	// Only the language and the colours come along.
	r := httptest.NewRequest("GET", "http://north.test/app/today", nil)
	r.Header.Set("Cookie", s.cookie+"; "+languageCookie+"=nl-NL")
	if got := s.ask(r, 200); got.Header().Get("Content-Language") != "nl" {
		t.Fatal(got.Header())
	}
	if got := s.look("GET", "/app/today", 200, "Accept-Language", "nl"); got.Header().Get("Content-Language") != "nl" {
		t.Fatal(got.Header())
	}
	holds(t, s.look("GET", "/app/today", 200, "Cookie", "bk_theme=dark").Body.String(), "dark")
}

func TestSupportSeesNamesWhenTheyMay(t *testing.T) {
	s := newHelped(t)
	s.visit("clerk", true)
	body := s.see("/firms")
	holds(t, body, "<p>Grace Farms|grace@example.test|Delft|Calls at night|Known|7311|", "|Rank B|")
	// What the role itself does not read stays away, and so does what nobody reads.
	lacks(t, body, "4422", "Vault")
	s.look("GET", "/app/notes", 404)
	s.visit("maker", false)
	// This role reads only its own firms, and support has none.
	s.look("GET", "/app/firms", 404)
	if to := s.look("GET", "/app/", 302).Header().Get("Location"); to != "/app/jobs" {
		t.Fatal(to)
	}
}

// The narrowed view of support is a copy. The role of the company stays as it is.
func TestSupportViewIsACopy(t *testing.T) {
	a, e := Open(Options{Dir: helpedApp(t)})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	before, _ := json.Marshal(a.config.Policies)
	visit := &supportVisit{ID: 1, Operator: "helen", Role: "clerk"}
	p := a.supportPolicy(a.config.Policies["clerk"], visit)
	b := a.as(visit.identity(a))
	if after, _ := json.Marshal(a.config.Policies); string(after) != string(before) {
		t.Fatalf("the role changed from\n%s\nto\n%s", before, after)
	}
	if !slices.Equal(p.Shared, []string{"users", "firms", "jobs"}) || !slices.Equal(p.Pages, []string{"firms", "jobs", "today"}) || !slices.Equal(p.Reports, []string{"hours"}) {
		t.Fatal(p.Shared, p.Pages, p.Reports)
	}
	if len(p.Create)+len(p.Edit)+len(p.Actions)+len(p.Owner)+len(p.Figures) > 0 {
		t.Fatal(p)
	}
	hidden, masked := slices.Sorted(slices.Values(p.Hidden["firms"])), slices.Sorted(slices.Values(p.masked["firms"]))
	if !slices.Equal(hidden, []string{"frm_key", "frm_size", "frm_worth"}) || !slices.Equal(masked, []string{"frm_mail", "frm_memo", "frm_name", "frm_rank"}) || len(p.masked["jobs"])+len(p.masked["users"]) > 0 {
		t.Fatal(hidden, masked, p.masked)
	}
	if b.config.Discussions != nil || a.config.Discussions == nil {
		t.Fatal("support reaches what people say")
	}
	if got := a.privately(); !slices.Contains(got, "messages") || !slices.Contains(got, "follows") || slices.Contains(got, "users") || slices.Contains(got, "firms") {
		t.Fatal(got)
	}
	r := *a.resource("firms")
	if got := b.readTitle(r, a.state.find("firms", 1)); got != "FRM-1" {
		t.Fatal(got)
	}
	if got := visit.identity(a).Purposes; len(got) != 0 {
		t.Fatal(got)
	}
	visit.Personal = true
	if got := visit.identity(a).Purposes; !slices.Equal(got, []string{"contact", "letters"}) {
		t.Fatal(got)
	}
	// A role without hidden fields has none afterwards either.
	p = a.supportPolicy(a.config.Policies["maker"], visit)
	if !slices.Contains(p.Hidden["firms"], "frm_key") || a.config.Policies["maker"].Hidden != nil || p.Owner != nil {
		t.Fatal(p)
	}
	// Every feature in which people talk or reach another system is off.
	full := Config{Mail: &Mail{}, Discussions: &Discussions{}, Automations: &Automations{}, SavedViews: &SavedViews{}, OwnReports: &OwnReports{}, OwnPages: &OwnPages{}, SaveRules: &SaveRules{}, DailyRates: &DailyRates{}}
	if got := supportConfig(full); got.Mail != nil || got.Discussions != nil || got.Automations != nil || got.SavedViews != nil || got.OwnReports != nil || got.OwnPages != nil || got.SaveRules != nil || got.DailyRates != nil {
		t.Fatal(got)
	}
}

// The company reads back what support opened, with what each address asked for.
func TestSupportIsReadBack(t *testing.T) {
	s := newHelped(t)
	id := s.visit("clerk", false)
	s.see("/firms?frm_city=Delft&empty=&about=jobs/1&about=jobs/77&frm_state=Known")
	s.see("/customers/1")
	s.look("GET", "/app/firms/99", 404)
	s.look("GET", "/app/notes", 404) // Not there, so nobody saw it.
	s.look("GET", "/app/firms?q="+strings.Repeat("x", 4000), 503)
	s.look("GET", "/app/firms?q=%00", 503)
	s.look("GET", "/app/firms?q=%ff", 503)
	x, e := s.boss().supportSeen(id)
	if e != nil {
		t.Fatal(e)
	}
	seen := x["seen"].([]Row)
	if len(seen) != 3 || x["total"] != 3 || x["more"] != int64(0) || x["operator"] != "helen" || x["state"] != "open" || x["over"] != "" || x["until"] == "" {
		t.Fatal(x)
	}
	if r := seen[0]["record"].(Row); seen[0]["page"] != "firms" || r["title"] != "FRM-99" || r["href"] != "" {
		t.Fatal(seen[0])
	}
	if r := seen[1]["record"].(Row); r["title"] != s.boss().recordTitle(*s.a.resource("firms"), s.a.state.find("firms", 1)) || r["href"] != "/firms/1" {
		t.Fatal(seen[1])
	}
	beside := seen[2]["beside"].([]Row)
	if seen[2]["asked"] != "frm_city=Delft · frm_state=Known" || len(beside) != 2 || beside[0]["title"] != "Repair" || beside[1]["title"] != "JOB-77" || seen[2]["record"].(Row)["title"] != "" {
		t.Fatal(seen[2])
	}
	// Nobody else reads it, and nobody changes it.
	if x, e := s.a.as(Identity{Login: "ben", User: 2, Role: "clerk"}).supportSeen(id); x != nil || e != nil {
		t.Fatal(x, e)
	}
	if x, e := s.boss().supportSeen(99); x != nil || e != nil {
		t.Fatal(x, e)
	}
	if _, e := s.a.db.Exec(s.a.supportSQL("DELETE FROM @support_seen")); e == nil {
		t.Fatal("what support saw can go away")
	}
	// A long visit goes on from the last one that is shown.
	s.change(fmt.Sprintf("INSERT INTO @support_seen(visit,page) SELECT %d,'jobs' FROM generate_series(1,%d)", id, mostSeen-3))
	if x, _ = s.boss().supportSeen(id); len(x["seen"].([]Row)) != mostSeen || x["more"] != int64(0) {
		t.Fatal(x["more"])
	}
	s.change(fmt.Sprintf("INSERT INTO @support_seen(visit,page) VALUES(%d,'jobs')", id))
	if x, _ = s.boss().supportSeen(id); len(x["seen"].([]Row)) != mostSeen || x["total"] != mostSeen+1 {
		t.Fatal(x["total"], x["more"])
	}
	if x, _ = s.boss().supportSeen(id, x["more"]); len(x["seen"].([]Row)) != 1 || x["more"] != int64(0) || x["seen"].([]Row)[0]["asked"] != "frm_city=Delft · frm_state=Known" {
		t.Fatal(x)
	}
}

// Whoever waits or looks now is always on the page, however many came later.
func TestSupportVisitsGoOn(t *testing.T) {
	s := newHelped(t)
	s.visit("clerk", false)
	s.asks("Another order is wrong", 60)
	s.change(fmt.Sprintf("INSERT INTO @support_visit(operator_name,ticket,reason,minutes,decision) SELECT 'hugo','case-'||n,'Something is wrong',60,'no' FROM generate_series(1,%d) n", mostVisits-2))
	sizes := func(x Row) []int {
		return []int{len(x["asked"].([]Row)), len(x["open"].([]Row)), len(x["past"].([]Row))}
	}
	x := s.boss().supportAccess()
	if got := sizes(x); !slices.Equal(got, []int{1, 1, mostVisits - 2}) || x["more"] != int64(0) || x["most"] != mostSupport {
		t.Fatal(got, x["more"])
	}
	if roles := x["roles"].([]Row); len(roles) != 2 || roles[0]["value"] != "clerk" || roles[0]["label"] != "Clerk" {
		t.Fatal(roles)
	}
	s.change("INSERT INTO @support_visit(operator_name,ticket,reason,minutes,decision) SELECT 'hugo','late','Something is wrong',60,'no' FROM generate_series(1,5)")
	x = s.boss().supportAccess()
	if got := sizes(x); !slices.Equal(got, []int{1, 1, mostVisits}) || x["more"] != int64(6) {
		t.Fatal(got, x["more"])
	}
	if got := sizes(s.boss().supportAccess(x["more"])); !slices.Equal(got, []int{1, 1, 3}) {
		t.Fatal(got)
	}
	if waiting := s.boss().supportWaiting(); len(waiting) != 1 || waiting[0]["number"] != "case-7" || waiting[0]["detail"] != "Another order is wrong" || waiting[0]["href"] != "/support_access" {
		t.Fatal(waiting)
	}
	clerk := s.a.as(Identity{Login: "ben", User: 2, Role: "clerk"})
	if clerk.supportAccess() != nil || clerk.supportWaiting() != nil {
		t.Fatal("a clerk reads who asks")
	}
	// Support itself does not decide, whatever role it looks with, and neither
	// does a program or somebody without a name.
	for _, id := range []Identity{{Login: "support/helen", Role: "admin", Support: &supportVisit{}}, {Login: "robot", Role: "admin", Automation: &Automation{}}, {Role: "admin"}} {
		if b := (&Engine{root: s.a, actor: id}); b.decidesSupport() {
			t.Fatal(id.Login, "decides")
		}
	}
	if changedOne(nil, sql.ErrConnDone) != sql.ErrConnDone {
		t.Fatal("a lost database is no missing visit")
	}
}
