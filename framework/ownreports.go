package binnenkern

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"
)

//go:embed reports.js
var reportsJS string

// OwnReports lets people build reports and keep them. A report is an address,
// so what is kept is its name, that address, who made it and who else sees it.
// Boards put several of them on one page.
//
// Shared is empty for the maker alone, * for everybody, or a list of roles.
// Whoever opens a shared report gets their own numbers, because it is worked
// out again with their rights.
type OwnReports struct {
	Resource, Name, Query, Owner, Shared, Removed string
	// Page shows one report, or all of them when the address names none.
	Page string
	// Ready are the reports that come with the application.
	Ready  map[string]ReadyReport `json:"Ready,omitempty"`
	Boards *OwnBoards             `json:"Boards,omitempty"`
	// Sends lets people send them by email at fixed times.
	Sends *ReportSends `json:"Sends,omitempty"`
}
type OwnBoards struct {
	Resource, Name, Tiles, Owner, Shared, Removed string
	Page                                          string
	Ready                                         map[string]ReadyBoard `json:"Ready,omitempty"`
}

// ReadyReport is for everybody who can see what it counts, or for some roles.
type ReadyReport struct {
	Name, Query string
	About       string   `json:"About,omitempty"`
	Roles       []string `json:"Roles,omitempty"`
}
type ReadyBoard struct {
	Name  string
	Tiles []BoardTile
	Roles []string `json:"Roles,omitempty"`
}

// BoardTile is one report on a board. Wide is how many of the four columns it
// takes.
type BoardTile struct {
	Report string `json:"report"`
	Wide   int    `json:"wide"`
	// Query is a report that is only on this board, with its Name.
	Query string `json:"query,omitempty"`
	Name  string `json:"name,omitempty"`
	// Period and Chart go before those of the report. A tile with a period of
	// its own keeps it when the reader chooses one for the whole board.
	Period string `json:"period,omitempty"`
	Chart  string `json:"chart,omitempty"`
	// Card is a list, a record or a text in place of a report.
	Card *PageCard `json:"card,omitempty"`
}

const (
	mostTiles  = 24
	mostShared = "*"
)

func (a *Engine) checkOwnReports() error {
	c := a.config.OwnReports
	if c == nil {
		return nil
	}
	if a.config.IdentityResource == "" {
		return fmt.Errorf("own reports need people")
	}
	fields := func(route string, kinds map[string]string, owner string) error {
		r := a.resource(route)
		if r == nil {
			return fmt.Errorf("own reports need the resource %q", route)
		}
		for name, kind := range kinds {
			if f := r.field(name); f == nil || f.Type != kind || f.protected() || name == owner && f.Ref != a.config.IdentityResource {
				return fmt.Errorf("invalid field %q for own reports", name)
			}
		}
		for role, p := range a.config.Policies {
			if p.sees(route) {
				return fmt.Errorf("role %s sees own reports on their page only", role)
			}
		}
		return nil
	}
	if e := fields(c.Resource, map[string]string{c.Name: "string", c.Query: "string", c.Owner: "integer", c.Shared: "string", c.Removed: "boolean"}, c.Owner); e != nil {
		return e
	}
	known := func(roles []string) bool {
		return !slices.ContainsFunc(roles, func(role string) bool { _, ok := a.config.Policies[role]; return !ok && role != "admin" })
	}
	if !ident.MatchString(c.Page) {
		return fmt.Errorf("own reports need a page")
	}
	for name, x := range c.Ready {
		if parseID(name) != 0 || strings.TrimSpace(x.Name) == "" || !known(x.Roles) {
			return fmt.Errorf("invalid ready report %q", name)
		}
		if q, e := url.ParseQuery(x.Query); e != nil {
			return fmt.Errorf("invalid ready report %q", name)
		} else if r := a.resource(q.Get("on")); r == nil {
			return fmt.Errorf("ready report %q is about nothing", name)
		} else if e := a.checkReport(r, q); e != nil {
			return fmt.Errorf("ready report %q: %w", name, e)
		}
	}
	if e := a.checkSends(); e != nil {
		return e
	}
	b := c.Boards
	if b == nil {
		return nil
	}
	if e := fields(b.Resource, map[string]string{b.Name: "string", b.Tiles: "string", b.Owner: "integer", b.Shared: "string", b.Removed: "boolean"}, b.Owner); e != nil {
		return e
	}
	if !ident.MatchString(b.Page) || b.Page == c.Page {
		return fmt.Errorf("dashboards need a page of their own")
	}
	for name, x := range b.Ready {
		if parseID(name) != 0 || strings.TrimSpace(x.Name) == "" || !known(x.Roles) || len(x.Tiles) == 0 {
			return fmt.Errorf("invalid ready dashboard %q", name)
		}
		for _, t := range x.Tiles {
			text := t.Query
			if x, ok := c.Ready[t.Report]; ok == (t.Query != "") || t.Card != nil || t.Wide < 1 || t.Wide > 4 {
				return fmt.Errorf("ready dashboard %q has an invalid tile %q", name, cmp.Or(t.Report, t.Name))
			} else if ok {
				text = x.Query
			}
			q, e := url.ParseQuery(text)
			r := a.resource(q.Get("on"))
			if e != nil || r == nil {
				return fmt.Errorf("ready dashboard %q has a tile about nothing", name)
			}
			t.over(q, "")
			if e := a.checkReport(r, q); e != nil {
				return fmt.Errorf("ready dashboard %q: %w", name, e)
			}
			if _, _, ok := a.span(a.moving(q.Get("period"))); q.Get("period") != "" && (!ok || q.Get("dated") == "") || t.Chart != "" && !isChart(t.Chart) {
				return fmt.Errorf("ready dashboard %q has a tile with an unknown period or chart", name)
			}
		}
	}
	return nil
}

// checkReport reads the parts of a ready report without a person or a page, so
// that a mistake shows when the application starts and not to its users.
func (a *Engine) checkReport(r *Resource, q url.Values) error {
	for _, text := range q["by"] {
		if _, ok := a.readBy(r, text); !ok {
			return fmt.Errorf("cannot group by %q", text)
		}
	}
	for _, text := range q["sum"] {
		if strings.HasPrefix(text, "=") {
			if _, e := (&reportAsk{a: a, r: r}).calc(text); e != nil {
				return fmt.Errorf("cannot work out %q: %w", text, e)
			}
		} else if _, ok := a.readSum(r, text); !ok {
			return fmt.Errorf("cannot work out %q", text)
		}
	}
	v := &view{a: a, path: "/" + r.Route, args: q}
	if _, e := v.filters(r); e != nil {
		return e
	}
	if scope := q.Get("scope"); scope != "" && a.config.Views[r.Route][scope] == nil {
		return fmt.Errorf("no view %q", scope)
	}
	if key := q.Get("dated"); key != "" {
		if f, _ := a.path(r, key); !reportField(f) || f.kind() != "date" {
			return fmt.Errorf("no day %q", key)
		}
	}
	for key := range q {
		if !slices.Contains(reportKeys, key) {
			return fmt.Errorf("unknown part %q", key)
		}
	}
	return nil
}

var reportKeys = []string{"on", "where", "scope", "q", "by", "sum", "dated", "period", "compare", "chart", "sort", "limit"}

// reportQuery puts the address of a report in one fixed form.
func reportQuery(q url.Values) string {
	out := url.Values{}
	for _, key := range reportKeys {
		if list := q[key]; len(list) > 0 {
			out[key] = slices.Clone(list)
		}
	}
	slices.Sort(out["where"])
	return strings.TrimPrefix(address("", out), "?")
}

// tidyReport turns the plain fields of a form into the address of a report.
// A calculation with a mistake stays, so that the page can say what it is.
func (a *Engine) tidyReport(q url.Values) (url.Values, bool) {
	if q.Has("calcText") {
		next, e := a.addCalc(q)
		return next, e == nil
	}
	next, tidy := tidyList(q)
	if !tidy {
		next = maps.Clone(q)
	}
	if q.Has("daysFrom") {
		if from, until := q.Get("daysFrom"), q.Get("daysUntil"); from != "" && until != "" && from != until {
			sums := slices.Clone(next["sum"])
			if len(sums) == 0 {
				sums = []string{"count"}
			}
			next["sum"] = append(sums, from+".."+until+":"+cmp.Or(q.Get("daysHow"), "avg"))
		}
		next.Del("daysHow")
		next.Del("daysFrom")
		next.Del("daysUntil")
		tidy = true
	}
	if q.Has("from") || q.Has("until") {
		if q.Get("from")+q.Get("until") != "" {
			next.Set("period", q.Get("from")+".."+q.Get("until"))
		}
		next.Del("from")
		next.Del("until")
		tidy = true
	}
	return next, tidy
}

// keptReport is a report or a board as its reader finds it.
type keptReport struct {
	// ID is a number, or the name of one that comes with the application.
	ID, Name, About, Query, By string
	// On is what it counts, such as orders.
	On          string
	Href        string
	Mine, Ready bool
	// Shared is who else sees it, and Roles the same in words.
	Shared string
	Roles  []string
	// Edits tells whether the reader may change it.
	Edits bool
	// Broken tells the maker that it uses something that is gone.
	Broken bool
	Tiles  []BoardTile
}

// ownReportsPage tells whether a page shows reports or dashboards.
func (a *Engine) ownReportsPage(page string) bool {
	c := a.config.OwnReports
	return c != nil && (page == c.Page || c.Boards != nil && page == c.Boards.Page)
}

// shelf is where reports or boards are kept.
type shelf struct {
	resource, name, body, owner, shared, removed, page string
}

func (c *OwnReports) shelf() shelf {
	return shelf{c.Resource, c.Name, c.Query, c.Owner, c.Shared, c.Removed, c.Page}
}
func (c *OwnBoards) shelf() shelf {
	return shelf{c.Resource, c.Name, c.Tiles, c.Owner, c.Shared, c.Removed, c.Page}
}

// sharedWith tells whether a role sees something that is shared.
func (a *Engine) sharedWith(shared string) bool {
	return shared == mostShared || shared != "" && (a.policy == nil || slices.Contains(strings.Split(shared, ","), a.actor.Role))
}
func (a *Engine) sharedWords(shared string) []string {
	if shared == mostShared {
		return []string{"Everyone"}
	}
	var out []string
	for _, role := range strings.Split(shared, ",") {
		if role != "" {
			out = append(out, a.roleLabel(role))
		}
	}
	return out
}

// onShelf lists what the caller made and what others share with them.
func (a *Engine) onShelf(s shelf) []keptReport {
	full := a.writer()
	r := full.resource(s.resource)
	key := func(name string) string { return r.field(name).Key }
	people := a.resource(a.config.IdentityResource)
	var out []keptReport
	for _, x := range full.state.all(s.resource) {
		mine, shared := num(x[key(s.owner)]) == a.actor.User, argString(x, key(s.shared))
		if x[key(s.removed)] == true || !mine && !a.sharedWith(shared) {
			continue
		}
		k := keptReport{ID: plain(x["id"]), Name: argString(x, key(s.name)), Query: argString(x, key(s.body)), Mine: mine, Shared: shared, Roles: a.sharedWords(shared), Edits: mine || a.policy == nil}
		if people != nil {
			if who := a.state.find(people.Route, num(x[key(s.owner)])); who != nil {
				k.By = a.recordTitle(*people, who)
			}
		}
		out = append(out, k)
	}
	return out
}
func (a *Engine) readyFor(roles []string) bool {
	return len(roles) == 0 || a.policy == nil || slices.Contains(roles, a.actor.Role)
}
func some(all []keptReport, fits func(k keptReport) bool) []keptReport {
	return slices.DeleteFunc(slices.Clone(all), func(k keptReport) bool { return !fits(k) })
}
func byName(x, y keptReport) int {
	return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
}

// ownReports lists the reports that the caller can open, their own first. One
// that counts what the caller cannot see is left out.
func (a *Engine) ownReports() []keptReport {
	c := a.config.OwnReports
	if c == nil || !a.opens(c.Page) {
		return nil
	}
	out := a.onShelf(c.shelf())
	for _, id := range sortedKeys(c.Ready) {
		if x := c.Ready[id]; a.readyFor(x.Roles) {
			out = append(out, keptReport{ID: id, Name: x.Name, About: x.About, Query: x.Query, Ready: true})
		}
	}
	out = slices.DeleteFunc(out, func(k keptReport) bool { return !k.Mine && !a.canAsk(k.Query) })
	for i := range out {
		out[i].Href = "/" + c.Page + "?report=" + out[i].ID
		out[i].Broken = !a.canAsk(out[i].Query)
		q, _ := url.ParseQuery(out[i].Query)
		out[i].On = q.Get("on")
	}
	slices.SortStableFunc(out, byName)
	return out
}
func (a *Engine) canAsk(query string) bool {
	q, e := url.ParseQuery(query)
	if e == nil {
		_, e = a.readReport(q, nil)
	}
	return e == nil
}
func (a *Engine) ownReport(id string) (keptReport, bool) {
	for _, k := range a.ownReports() {
		if k.ID == id {
			return k, true
		}
	}
	return keptReport{}, false
}

// ownBoards lists the dashboards of the caller. A ready one shows when at least
// one of its reports does.
func (a *Engine) ownBoards() []keptReport {
	c := a.config.OwnReports
	if c == nil || c.Boards == nil || !a.opens(c.Boards.Page) {
		return nil
	}
	out := a.onShelf(c.Boards.shelf())
	for i := range out {
		if json.Unmarshal([]byte(out[i].Query), &out[i].Tiles) != nil {
			out[i].Broken = true
		}
	}
	slices.SortStableFunc(out, func(x, y keptReport) int {
		if x.Mine != y.Mine {
			if x.Mine {
				return -1
			}
			return 1
		}
		return byName(x, y)
	})
	for _, id := range sortedKeys(c.Boards.Ready) {
		x := c.Boards.Ready[id]
		if a.readyFor(x.Roles) && slices.ContainsFunc(x.Tiles, func(t BoardTile) bool { k, ok := a.onTile(t); return ok && a.canAsk(k.Query) }) {
			out = append(out, keptReport{ID: id, Name: x.Name, Tiles: x.Tiles, Ready: true})
		}
	}
	for i := range out {
		out[i].Href = "/" + c.Boards.Page + "?board=" + out[i].ID
	}
	return out
}

// ownReportsHTTP saves, shares, renames and removes what the caller made, and
// answers a report as data.
func (a *Engine) ownReportsHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	c := a.config.OwnReports
	if c == nil || !editor && a.policy == nil {
		return false
	}
	if r.Method == "GET" {
		if r.URL.Path != "/api/own-reports" {
			return false
		}
		if !a.opens(c.Page) {
			http.NotFound(w, r)
			return true
		}
		ask := r.URL.Query()
		if !ask.Has("on") && !ask.Has("report") {
			result(w, a.reportList(), nil)
			return true
		}
		x, name, e := a.answerFor(ask, false)
		if e != nil || ask.Get("format") != "csv" {
			result(w, x, e)
			return true
		}
		a.reportCSV(w, name, x)
		return true
	}
	root, id, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if root != "own-reports" && (root != "own-boards" || c.Boards == nil) && (root != "own-sends" || c.Sends == nil) {
		return false
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return true
	}
	if r.ParseForm() != nil {
		http.Error(w, "Invalid form", 400)
		return true
	}
	var x Row
	var e error
	switch root {
	case "own-reports":
		x, e = a.keepReport(id, r.PostForm)
	case "own-boards":
		x, e = a.keepBoard(id, r.PostForm)
	default:
		x, e = a.keepSend(id, r.PostForm)
	}
	if e == nil && r.Header.Get("Accept") != "application/json" {
		next := x["href"].(string)
		if r.PostForm.Get("stay") == "yes" {
			next = a.formReturn(r)
		}
		http.Redirect(w, r, next, 303)
		return true
	}
	result(w, x, e)
	return true
}
func (a *Engine) reportList() Row {
	list := func(kept []keptReport) []Row {
		out := []Row{}
		for _, k := range kept {
			if ask, e := url.ParseQuery(k.Query); e != nil || a.tellsWithheld(ask) {
				continue
			}
			out = append(out, Row{"report": k.ID, "name": k.Name, "query": k.Query, "mine": k.Mine, "ready": k.Ready, "sharedWith": append([]string{}, k.Roles...)})
		}
		return out
	}
	return Row{"reports": list(a.ownReports())}
}

// answerFor works out a kept report, or the one that the address describes.
// When outward, the answer goes to an agent or a model.
func (a *Engine) answerFor(ask url.Values, outward bool) (*reportAnswer, string, error) {
	name := ""
	if id := ask.Get("report"); id != "" {
		k, ok := a.ownReport(id)
		if !ok {
			return nil, "", missing
		}
		name = k.Name
		if !ask.Has("on") {
			ask, _ = url.ParseQuery(k.Query)
		}
	}
	if outward && a.tellsWithheld(ask) {
		return nil, "", errWithheld
	}
	p, e := a.readReport(ask, nil)
	if e != nil {
		return nil, "", e
	}
	p.v.outward = outward
	x, e := p.work()
	if e == nil && name == "" {
		name = x.Title
	}
	return x, name, e
}

// tellsWithheld finds a report that chooses its records by a private field. How
// many there are, or that there are any, says what is in the field.
func (a *Engine) tellsWithheld(ask url.Values) bool {
	r := a.resource(ask.Get("on"))
	return r != nil && slices.ContainsFunc(ask["where"], r.asksWithheld)
}

func (a *Engine) reportCSV(w http.ResponseWriter, name string, x *reportAnswer) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.csv"`, cmp.Or(plainName(name, 60), "report"), a.day(0)))
	x.csv(w)
}

// put writes a report or a board. Its maker changes it, and an administrator
// what is shared.
func (a *Engine) put(s shelf, id string, form url.Values, body func(old string) (string, error)) (Row, error) {
	full := a.writer()
	r := *full.resource(s.resource)
	key := func(name string) string { return r.field(name).Key }
	in := Row{}
	if form.Has("name") {
		name := strings.TrimSpace(form.Get("name"))
		if name == "" || utf8.RuneCountInString(name) > 80 {
			return nil, fmt.Errorf("give it a name of up to 80 characters")
		}
		in[s.name] = name
	}
	if form.Has("shared") {
		var roles []string
		for _, role := range form["shared"] {
			if role == mostShared {
				roles = []string{mostShared}
				break
			}
			if _, ok := a.config.Policies[role]; ok && role != "" {
				roles = append(roles, role)
			} else if role != "" {
				return nil, fmt.Errorf("unknown role %s", role)
			}
		}
		slices.Sort(roles)
		in[s.shared] = strings.Join(slices.Compact(roles), ",")
	}
	n, old := parseID(id), ""
	if id != "" {
		x := full.state.find(s.resource, n)
		if x == nil || x[key(s.removed)] == true || num(x[key(s.owner)]) != a.actor.User && (a.policy != nil || argString(x, key(s.shared)) == "") {
			return nil, missing
		}
		old = argString(x, key(s.body))
		if form.Get("remove") == "yes" {
			in[s.removed] = true
		}
		in[r.prefix()+"_version"] = x["version"]
	} else {
		if a.actor.User <= 0 {
			return nil, forbidden
		}
		if in[s.name] == nil {
			return nil, fmt.Errorf("give it a name of up to 80 characters")
		}
		in[s.owner], in[s.removed] = float64(a.actor.User), false
		if in[s.shared] == nil {
			in[s.shared] = ""
		}
	}
	if in[s.removed] != true {
		text, e := body(old)
		if e != nil {
			return nil, e
		}
		if text != old || id == "" {
			in[s.body] = text
		}
	}
	// An empty text is no text for a field that may stay empty.
	if in[s.shared] == "" && r.field(s.shared).Optional {
		in[s.shared] = nil
	}
	state := full.state.clone()
	x, e := full.applyDocument(&state, r, n, in, true, "")
	if e != nil {
		return nil, e
	}
	if e = a.main().commit(state); e != nil {
		return nil, e
	}
	href := "/" + s.page
	if x[key(s.removed)] != true {
		href += "?" + map[bool]string{true: "report", false: "board"}[s.page == a.config.OwnReports.Page] + "=" + plain(x["id"])
	}
	return Row{"id": x["id"], "href": href, "name": x[key(s.name)], "shared": argString(x, key(s.shared)), "removed": x[key(s.removed)] == true}, nil
}
func (a *Engine) keepReport(id string, form url.Values) (Row, error) {
	c := a.config.OwnReports
	if !a.opens(c.Page) {
		return nil, forbidden
	}
	return a.put(c.shelf(), id, form, func(old string) (string, error) {
		if id != "" && !form.Has("query") {
			return old, nil
		}
		return a.keptText(form.Get("query"))
	})
}

// keptText checks a report that somebody wants to keep.
func (a *Engine) keptText(query string) (string, error) {
	q, e := url.ParseQuery(query)
	if e != nil {
		return "", errReport
	}
	text := reportQuery(q)
	if _, e = a.readReport(q, nil); e != nil {
		return "", e
	}
	if len(text) > 4000 {
		return "", fmt.Errorf("this report has too many filters to keep")
	}
	return text, nil
}

// ownReportTools let an assistant count what its person can see.
func (a *Engine) ownReportTools() []Row {
	c := a.config.OwnReports
	if c == nil || !a.opens(c.Page) {
		return nil
	}
	var routes []string
	for _, r := range a.model {
		if a.reportable(r.Route) != nil {
			routes = append(routes, r.Route)
		}
	}
	if len(routes) == 0 {
		return nil
	}
	text, list := Row{"type": "string"}, Row{"type": "array", "items": Row{"type": "string"}, "maxItems": maxFilters}
	on := Row{"type": "string", "enum": routes}
	return []Row{
		tool("report_choices", "List the reports that are kept, or with on what records of that kind can be grouped by and what can be worked out.", schema(Row{"on": on})),
		tool("report", "Count and add up records in groups. by is a field, or a day such as sor_booked:month, twice at most. sum is count, FIELD:sum, avg, med, min or max, or DAY..DAY:avg for how many days lie between two days. A sum can also be worked out from others: =([a:sum]-[b:sum])/[a:sum]|%|Margin has a calculation with + - * / min, max, up and total([a:sum]), then % for a percentage or nothing, then its name. where is FIELD:OP:VALUE as on a list. dated names the day that period is about, such as thisMonth, 2026-Q3 or 2026-01-05..2026-02-04, and compare is prior or year. report gives the number or name of a kept one instead.", schema(Row{"on": on, "report": text, "by": list, "sum": list, "where": list, "scope": text, "q": text, "dated": text, "period": text, "compare": Row{"type": "string", "enum": []string{"prior", "year"}}, "sort": text, "limit": Row{"type": "integer", "minimum": 0, "maximum": mostGroups}})),
	}
}
func (a *Engine) ownReportCall(name string, in Row) (any, error) {
	if !a.opens(a.config.OwnReports.Page) {
		return nil, forbidden
	}
	ask := url.Values{}
	for k, v := range in {
		if list, ok := v.([]any); ok {
			for _, one := range list {
				ask.Add(k, plain(one))
			}
		} else if text := plain(v); text != "" && text != "0" {
			ask.Set(k, text)
		}
	}
	if name == "report" {
		x, _, e := a.answerFor(ask, true)
		return x, e
	}
	if ask.Get("on") == "" {
		return a.reportList(), nil
	}
	r := a.reportable(ask.Get("on"))
	if r == nil {
		return nil, errReport
	}
	v := &view{a: a, args: url.Values{}}
	by, sum, days := []Row{}, []Row{}, []Row{}
	for _, menu := range v.byMenus(r, func(string) reportEntry { return reportEntry{} }) {
		for _, x := range menu.Entries {
			by = append(by, Row{"key": x.Key, "label": strings.TrimPrefix(menu.Title+" · "+x.Label, " · ")})
		}
	}
	for _, pick := range v.sumMenus(r, func(key string) reportEntry { return reportEntry{Key: key} }) {
		for _, x := range pick.Ways {
			sum = append(sum, Row{"key": x.Key, "label": x.Label + " · " + pick.Label})
		}
	}
	for i := range r.Fields {
		if f := &r.Fields[i]; reportField(f) && f.kind() == "date" && !f.Quiet {
			days = append(days, Row{"key": f.Name, "label": f.Label})
		}
	}
	if len(days) > 1 {
		sum = append(sum, Row{"key": days[0]["key"].(string) + ".." + days[1]["key"].(string) + ":avg", "label": a.say("Average days between two days")})
	}
	return Row{"on": r.Route, "by": by, "sum": sum, "days": days, "views": append([]string{}, a.viewsOf(r.Route)...)}, nil
}
