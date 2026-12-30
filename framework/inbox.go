package binnenkern

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Inbox lists what waits for a person. Nothing is filed by hand: an item is a
// record in a view, and it goes away when the record leaves that view.
type Inbox struct {
	// Marks keeps what a person has read and put off. It is optional.
	Marks   *InboxMarks   `json:"Marks,omitempty"`
	Sources []InboxSource `json:"Sources"`
}

// InboxMarks names the records that keep the marks: whose it is, the item,
// whether it was read, and the day until it is put off. They are ordinary
// records, so they are stored, moved and backed up with the rest.
type InboxMarks struct {
	Resource, Person, Item, Read, Until string
}

// InboxSource turns a view into items. People see it when their role can run
// one of its Actions on the record. A source without actions names its Roles.
type InboxSource struct {
	Name, Label, Resource, Scope string
	// Owner names the field with the person an item belongs to.
	Owner   string   `json:"Owner,omitempty"`
	Actions []string `json:"Actions,omitempty"`
	Roles   []string `json:"Roles,omitempty"`
	// Due and Value replace the fields named in Presentation. Detail is a
	// field to show next to the title, such as the customer. It can name
	// several with spaces between them; the first one with a value shows.
	Due    string `json:"Due,omitempty"`
	Value  string `json:"Value,omitempty"`
	Detail string `json:"Detail,omitempty"`
	// Link is the page of an item when that is not the page of its record. A
	// field in braces is filled in, as in "/banks/{bkl_bnk_fk}?line={bkl_id}".
	Link string `json:"Link,omitempty"`
	// Open is the text of a button that opens the item, for work that needs a
	// look first, such as answering a customer. It takes the place of the
	// button for the first action.
	Open string `json:"Open,omitempty"`
	// Ahead leaves out items that are due in more than this many days.
	Ahead *int `json:"Ahead,omitempty"`
}

// Figure is one number on the home page of a role: how many records are in a
// view, or the sum of one of their fields.
type Figure struct {
	Label, Resource string
	Scope           string `json:"Scope,omitempty"`
	Sum             string `json:"Sum,omitempty"`
	Owner           string `json:"Owner,omitempty"`
	// Alert marks a number that should be zero.
	Alert bool `json:"Alert,omitempty"`
}

// maxWaiting limits how many items of one source are worked out in full.
const maxWaiting = 200

func (a *Engine) checkInbox() error {
	open := func(r *Resource, name string, kinds ...string) bool {
		f := r.field(name)
		return name == "" || f != nil && !f.protected() && (len(kinds) == 0 || slices.Contains(kinds, f.Type))
	}
	person := func(r *Resource, name string) bool {
		return name == "" || a.config.IdentityResource != "" && open(r, name) && r.field(name).Ref == a.config.IdentityResource
	}
	view := func(route, scope string) bool {
		return a.config.Views[route][scope] != nil
	}
	for role, figures := range a.config.Homes {
		if _, ok := a.config.Policies[role]; !ok && role != "admin" {
			return fmt.Errorf("figures for unknown role %s", role)
		}
		for _, f := range figures {
			r := a.resource(f.Resource)
			if r == nil || f.Label == "" || f.Scope != "" && !view(f.Resource, f.Scope) || f.Sum != "" && r.field(f.Sum) != nil && r.field(f.Sum).CurrencyField != "" || !open(r, f.Sum, "number", "integer") || !person(r, f.Owner) {
				return fmt.Errorf("invalid figure %q for %s", f.Label, role)
			}
		}
	}
	if a.config.Inbox == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, s := range a.config.Inbox.Sources {
		r := a.resource(s.Resource)
		if !ident.MatchString(s.Name) || seen[s.Name] || s.Name == "approvals" || s.Name == "queue" || s.Name == "discussions" || s.Name == "mail" || s.Name == "answers" || s.Name == "schedules" || s.Name == "automations" || s.Name == "calendar" || s.Label == "" || r == nil || a.isLine(s.Resource) || !view(s.Resource, s.Scope) {
			return fmt.Errorf("invalid inbox source %q", s.Name)
		}
		seen[s.Name] = true
		if s.Ahead != nil && (*s.Ahead < 0 || r.field(cmp.Or(s.Due, a.config.Presentation[s.Resource].Due)) == nil) {
			return fmt.Errorf("inbox source %s needs a due date to look ahead", s.Name)
		}
		if !person(r, s.Owner) || (!open(r, s.Due, "date") && !a.isTarget(s.Resource, s.Due)) || !open(r, s.Value, "number") || slices.ContainsFunc(strings.Fields(s.Detail), func(name string) bool { return !open(r, name) }) || len(s.Actions)+len(s.Roles) == 0 && s.Owner == "" {
			return fmt.Errorf("invalid field or audience in inbox source %s", s.Name)
		}
		for _, name := range s.Actions {
			if d, ok := a.config.Actions[name]; !ok || d.Resource != s.Resource {
				return fmt.Errorf("inbox source %s names action %s", s.Name, name)
			}
		}
		for _, role := range s.Roles {
			if _, ok := a.config.Policies[role]; !ok && role != "admin" {
				return fmt.Errorf("inbox source %s names unknown role %s", s.Name, role)
			}
		}
		if s.Link != "" {
			if !strings.HasPrefix(s.Link, "/") || strings.HasPrefix(s.Link, "//") {
				return fmt.Errorf("inbox source %s needs a page of this application", s.Name)
			}
			for _, m := range namedField.FindAllStringSubmatch(s.Link, -1) {
				if !open(r, m[1]) {
					return fmt.Errorf("inbox source %s names unknown field %s", s.Name, m[1])
				}
			}
		}
	}
	m := a.config.Inbox.Marks
	if m == nil {
		return nil
	}
	r := a.resource(m.Resource)
	if r == nil || a.config.IdentityResource == "" {
		return fmt.Errorf("inbox marks need a resource and people")
	}
	for name, kind := range map[string]string{m.Person: "integer", m.Item: "string", m.Read: "boolean", m.Until: "date"} {
		if f := r.field(name); f == nil || f.Type != kind || f.protected() || name == m.Person && f.Ref != a.config.IdentityResource || name == m.Until && !f.Optional {
			return fmt.Errorf("invalid field %q for inbox marks", name)
		}
	}
	for role, p := range a.config.Policies {
		if p.sees(m.Resource) {
			return fmt.Errorf("role %s sees inbox marks through its inbox only", role)
		}
	}
	return nil
}

// matched remembers which records are in a view. Many pages ask for the same
// counts, and they stay right until a record or the day changes.
type matched struct {
	sync.Mutex
	revision int
	day      string
	views    map[string][]Row
}

// inScope lists the stored records of a view that the caller may see, without
// preparing them for a page.
func (a *Engine) inScope(route, scope string) []Row {
	r := a.resource(route)
	if r == nil {
		return nil
	}
	for _, rule := range a.config.Views[route][scope] {
		if r.field(rule.Field) == nil {
			return nil
		}
	}
	for _, rule := range a.config.Views[route][scope] {
		if slices.ContainsFunc(rule.Values, timed) {
			return a.filtered(a.narrowed(&a.state, route, scope), r, scope)
		}
	}
	if !a.policy.whole(route) {
		return a.filtered(a.narrowed(&a.state, route, scope), r, scope)
	}
	root := a
	if a.root != nil {
		root = a.root
	}
	c := &root.matched
	c.Lock()
	defer c.Unlock()
	if day := a.day(0); c.views == nil || c.revision != root.state.Revision || c.day != day {
		c.revision, c.day, c.views = root.state.Revision, day, map[string][]Row{}
	}
	key := route + "/" + scope
	rows, ok := c.views[key]
	if !ok {
		rows = a.filtered(root.narrowed(&root.state, route, scope), root.resource(route), scope)
		if len(rows) <= 20000 {
			c.views[key] = rows
		}
	}
	return rows
}
func (a *Engine) filtered(rows []Row, r *Resource, scope string) []Row {
	rules := slices.Clone(a.config.Views[r.Route][scope])
	if len(rules) == 0 {
		return rows
	}
	keys := make([]string, len(rules))
	for i := range rules {
		keys[i] = r.field(rules[i].Field).Key
		values := slices.Clone(rules[i].Values)
		for j := range values {
			values[j] = a.resolveDay(values[j])
		}
		rules[i].Values = values
	}
	out := []Row{}
	for _, x := range rows {
		if holdsAll(rules, keys, x) {
			out = append(out, x)
		}
	}
	return out
}
func holdsAll(rules []Condition, keys []string, x Row) bool {
	for i := range rules {
		if !rules[i].holds(x[keys[i]]) {
			return false
		}
	}
	return true
}

// tally counts the records of a view for a badge or a tab.
func (a *Engine) tally(route, scope string) int {
	if l := a.viewed(route, scope); l != nil {
		return l.count()
	}
	return len(a.inScope(route, scope))
}

// tallied adds up one field over the records of a view.
func (a *Engine) tallied(route, scope, name string) (float64, error) {
	r := a.resource(route)
	if r == nil || r.field(name) == nil || r.field(name).protected() {
		return 0, fmt.Errorf("no visible field %s of %s", name, route)
	}
	if l := a.viewed(route, scope); l != nil {
		if n, ok := l.addUp(name); ok {
			return n, nil
		}
	}
	return addUp(a.inScope(route, scope), r.field(name).Key), nil
}

// figures works out the numbers on the home page of the caller.
func (a *Engine) figures() []Row {
	role := "admin"
	if a.policy != nil {
		role = a.actor.Role
	}
	out := []Row{}
	for _, f := range a.config.Homes[role] {
		r := a.resource(f.Resource)
		if r == nil || f.Sum != "" && r.field(f.Sum) == nil || f.Owner != "" && r.field(f.Owner) == nil || !a.tells(f.Resource, f.Scope) {
			continue
		}
		q := url.Values{"scope": {f.Scope}}
		if f.Owner != "" {
			q.Set(f.Owner, strconv.Itoa(a.actor.User))
		}
		count, sum := a.figure(f, r)
		x := Row{"label": f.Label, "count": count, "value": strconv.Itoa(count), "summed": f.Sum != "", "alert": f.Alert && count > 0, "href": "", "noun": r.noun()}
		if f.Sum != "" {
			field := r.field(f.Sum)
			if field.Unit != "" {
				x["value"] = a.display(field.Unit, sum)
			} else {
				x["value"] = plain(sum)
			}
		}
		if a.policy == nil || len(a.policy.Pages) == 0 || a.opens(f.Resource) {
			x["href"] = address("/"+f.Resource, q)
		}
		out = append(out, x)
	}
	return out
}

// figure counts and adds up what one number of a home page stands for.
func (a *Engine) figure(f Figure, r *Resource) (int, float64) {
	if l := a.viewed(f.Resource, f.Scope); l != nil {
		if f.Owner != "" && a.actor.User > 0 {
			l = l.filter(f.Owner, "eq", a.actor.User)
		} else if f.Owner != "" {
			return 0, 0
		}
		if l != nil && f.Sum == "" {
			return l.count(), 0
		} else if l != nil {
			if sum, ok := l.addUp(f.Sum); ok {
				return l.count(), sum
			}
		}
	}
	rows := a.inScope(f.Resource, f.Scope)
	if f.Owner != "" {
		rows = a.ownedBy(rows, r, f.Owner)
	}
	if f.Sum == "" {
		return len(rows), 0
	}
	return len(rows), addUp(rows, r.field(f.Sum).Key)
}

// viewed is the selection of a view when its list stays in PostgreSQL.
func (a *Engine) viewed(route, scope string) *list {
	l := (&view{a: a}).lazily(route)
	if l == nil || !a.tells(route, scope) {
		return nil
	}
	return l.scoped(route, scope)
}

// foremost gives the most urgent records of an inbox source, and how many
// there are.
func (a *Engine) foremost(s InboxSource, r *Resource, due *Field) ([]Row, int, bool) {
	l := a.viewed(s.Resource, s.Scope)
	if l != nil && s.Owner != "" && r.field(s.Owner) != nil {
		if a.actor.User <= 0 {
			return nil, 0, true
		}
		l = l.filter(s.Owner, "eq", a.actor.User)
	}
	if l == nil || due != nil && (due.Type != "date" || !l.plain(*due)) {
		return nil, 0, false
	}
	if due != nil {
		l = l.with()
		col := "t." + q(due.Name)
		if s.Ahead != nil {
			l.add("(" + col + " IS NULL OR " + col + "<=" + l.bind(a.day(*s.Ahead)) + "::text::date)")
		}
		l.by(col, false, false)
	}
	text := l.where() + " ORDER BY " + strings.Join(append(l.order, l.h.id()), ",") + " LIMIT " + strconv.Itoa(maxWaiting)
	return l.stored(l.h.read(text, l.args...)), l.count(), true
}
func addUp(rows []Row, key string) float64 {
	sum := decimal(0.0)
	for _, x := range rows {
		if x[key] != nil {
			sum.Add(sum, decimal(x[key]))
		}
	}
	n, _ := sum.Float64()
	return n
}
func (a *Engine) ownedBy(rows []Row, r *Resource, owner string) []Row {
	key := r.field(owner).Key
	mine := []Row{}
	for _, x := range rows {
		if num(x[key]) == a.actor.User && a.actor.User > 0 {
			mine = append(mine, x)
		}
	}
	return mine
}

type mark struct {
	id    int
	read  bool
	until string
}

func (a *Engine) marks() map[string]mark {
	out := map[string]mark{}
	if a.config.Inbox == nil || a.config.Inbox.Marks == nil || a.actor.User <= 0 {
		return out
	}
	m, full := a.config.Inbox.Marks, a.writer()
	r := full.resource(m.Resource)
	person, item, read, until := r.field(m.Person).Key, r.field(m.Item).Key, r.field(m.Read).Key, r.field(m.Until).Key
	for _, x := range full.state.where(m.Resource, person, float64(a.actor.User)) {
		out[argString(x, item)] = mark{num(x["id"]), x[read] == true, argString(x, until)}
	}
	return out
}

// inbox works out what waits for the caller, the most urgent first.
func (a *Engine) inbox() Row {
	today, soon := a.day(0), a.day(7)
	marks := a.marks()
	items, later, sources := []Row{}, []Row{}, []Row{}
	unread, late, count := 0, 0, 0
	add := func(source Row, item Row) {
		m := marks[item["key"].(string)]
		item["source"], item["label"], item["unread"], item["until"] = source["name"], source["label"], !m.read, ""
		due, _ := item["due"].(string)
		switch {
		case due == "":
			item["when"] = "open"
		case due < today:
			item["when"] = "late"
		case due == today:
			item["when"] = "today"
		case due <= soon:
			item["when"] = "soon"
		default:
			item["when"] = "later"
		}
		if m.until > today {
			item["until"], item["unread"] = m.until, false
			later = append(later, item)
			return
		}
		if !m.read {
			unread++
		}
		if item["when"] == "late" {
			late++
			source["late"] = source["late"].(int) + 1
		}
		source["count"] = source["count"].(int) + 1
		items = append(items, item)
	}
	begin := func(name, label, href string) Row {
		return Row{"name": name, "label": label, "count": 0, "late": 0, "more": 0, "href": href}
	}
	finish := func(source Row) {
		if n := source["count"].(int) + source["more"].(int); n > 0 {
			count += n
			source["all"] = float64(n)
			sources = append(sources, source)
		}
	}
	talks := begin("discussions", a.say("Discussions"), "/inbox?source=discussions")
	for _, x := range a.unheard() {
		if add(talks, x); x["until"] == "" {
			x["when"] = "talk"
		}
	}
	finish(talks)
	heard := begin("answers", a.say("Answers by email"), "/inbox?source=answers")
	for _, x := range a.answers() {
		if add(heard, x); x["until"] == "" {
			x["when"] = "talk"
		}
	}
	finish(heard)
	if a.config.Calendar != nil {
		meets := begin("calendar", a.say("Meetings"), "/inbox?source=calendar")
		for _, x := range a.awaited(marks) {
			add(meets, x)
		}
		finish(meets)
	}
	unsent := begin("mail", a.say("Emails that did not go out"), "/inbox?source=mail")
	for _, x := range a.undelivered() {
		add(unsent, x)
	}
	for _, x := range a.unsentReports() {
		add(unsent, x)
	}
	for _, x := range a.heldMailings() {
		add(unsent, x)
	}
	finish(unsent)
	wants := begin("support", a.say("Support asks for access"), "/inbox?source=support")
	for _, x := range a.supportWaiting() {
		add(wants, x)
	}
	finish(wants)
	undone := begin("schedules", a.say("Schedules with a problem"), "/inbox?source=schedules")
	for _, x := range a.stuck() {
		add(undone, x)
	}
	finish(undone)
	rates := begin("rates", a.say("Exchange rates to look at"), "/inbox?source=rates")
	for _, x := range a.ratesToSee() {
		add(rates, x)
	}
	finish(rates)
	wrong := begin("automations", a.say("Automations with a problem"), "/inbox?source=automations")
	for _, x := range a.broken() {
		add(wrong, x)
	}
	finish(wrong)
	stopped := begin("rules", a.say("Rules that no longer work"), "/inbox?source=rules")
	for _, x := range a.stoppedRules() {
		add(stopped, x)
	}
	finish(stopped)
	approvals := begin("approvals", a.say("Approvals"), "/approvals")
	for _, x := range a.approvalList() {
		add(approvals, Row{"key": fmt.Sprintf("approvals/%v-%v", x["run"], x["step"]), "resource": x["resource"], "id": x["record"], "title": x["title"], "number": "", "detail": label(argString(x, "workflow")), "value": "", "due": "", "href": "/approvals", "actions": []Row{}})
	}
	finish(approvals)
	if a.policy != nil {
		for _, r := range a.model {
			queue, ok := a.policy.Queue[r.Route]
			if !ok {
				continue
			}
			source := begin("queue", a.say("To claim"), "/"+r.Route+"?queue=1")
			for _, x := range a.queued(r, queue) {
				if x[r.field(queue.Field).Key] == queue.Value && !a.held(r.Route, x) {
					if source["count"].(int) >= maxWaiting {
						source["more"] = source["more"].(int) + 1
						continue
					}
					add(source, a.waiting(InboxSource{Name: "queue", Resource: r.Route, Due: queue.Due}, &r, x, nil))
				}
			}
			finish(source)
		}
	}
	if a.config.Inbox != nil {
		for _, s := range a.config.Inbox.Sources {
			source, rows := begin(s.Name, s.Label, address("/"+s.Resource, url.Values{"scope": {s.Scope}})), []Row(nil)
			r := a.resource(s.Resource)
			total, picked := 0, false
			if r != nil && a.hears(s) {
				rows, total, picked = a.foremost(s, r, r.field(cmp.Or(s.Due, a.config.Presentation[s.Resource].Due)))
			}
			if r != nil && !picked && a.hears(s) {
				if rows = a.inScope(s.Resource, s.Scope); s.Owner != "" && r.field(s.Owner) != nil {
					rows = a.ownedBy(rows, r, s.Owner)
				}
				due := r.field(cmp.Or(s.Due, a.config.Presentation[s.Resource].Due))
				if s.Ahead != nil && due != nil {
					last := a.day(*s.Ahead)
					near := []Row{}
					for _, x := range rows {
						if x[due.Key] == nil || day(x[due.Key]) <= last {
							near = append(near, x)
						}
					}
					rows = near
				}
				if due != nil && len(rows) > maxWaiting {
					rows = slices.Clone(rows)
					slices.SortStableFunc(rows, func(x, y Row) int { return cmp.Compare(day(x[due.Key]), day(y[due.Key])) })
				}
			}
			total = max(total, len(rows))
			tried := 0
			for _, x := range rows {
				if tried++; tried > maxWaiting {
					break
				}
				seen := a.state.find(s.Resource, num(x["id"]))
				if seen == nil || a.held(s.Resource, seen) {
					continue
				}
				actions := []Row{}
				for _, name := range s.Actions {
					if a.unavailable(name, seen, a.policy == nil) == "" {
						actions = append(actions, Row{"name": name, "label": a.heading(a.config.Actions[name], name)})
					}
				}
				if len(s.Actions) == 0 || len(actions) > 0 {
					add(source, a.waiting(s, r, seen, actions))
				}
			}
			if total > maxWaiting {
				source["more"] = total - maxWaiting
			}
			finish(source)
		}
	}
	// People come before paper: what someone wrote is at the top.
	slices.SortStableFunc(items, func(x, y Row) int {
		if talk := x["when"] == "talk"; talk != (y["when"] == "talk") {
			if talk {
				return -1
			}
			return 1
		}
		return cmp.Compare(day(x["due"]), day(y["due"]))
	})
	slices.SortStableFunc(later, func(x, y Row) int { return cmp.Compare(x["until"].(string), y["until"].(string)) })
	return Row{"count": count, "unread": unread, "late": late, "items": items, "snoozed": later, "sources": sources, "marks": a.config.Inbox != nil && a.config.Inbox.Marks != nil && a.actor.User > 0}
}

// inbox is worked out once for a page: the navigation and the list share it.
func (v *view) inbox() Row {
	if v.box == nil {
		v.box = v.a.inbox()
	}
	return v.box
}

// day puts records without a date behind the others.
func day(v any) string {
	if s, _ := v.(string); s != "" {
		return s
	}
	return "9999"
}

// hears tells whether a source concerns the role of the caller at all.
func (a *Engine) hears(s InboxSource) bool {
	if len(s.Roles) > 0 {
		role := "admin"
		if a.policy != nil {
			role = a.actor.Role
		}
		if !slices.Contains(s.Roles, role) {
			return false
		}
	}
	return len(s.Actions) == 0 || slices.ContainsFunc(s.Actions, func(name string) bool { return a.permits(name, true, a.policy == nil) })
}
func (a *Engine) waiting(s InboxSource, r *Resource, x Row, actions []Row) Row {
	p := a.config.Presentation[s.Resource]
	v := view{a: a}
	row := r.project(x, false)
	text := func(name string) string {
		if f := r.field(name); f != nil && !f.protected() {
			return v.cell(*f, row)
		}
		return ""
	}
	detail := ""
	for _, name := range strings.Fields(s.Detail) {
		detail = cmp.Or(detail, text(name))
	}
	id := num(x["id"])
	out := Row{"key": fmt.Sprintf("%s/%d", s.Name, id), "resource": s.Resource, "id": id, "version": x["version"], "title": a.recordTitle(*r, x), "number": fmt.Sprintf("%s-%d", r.code(), id), "detail": detail, "value": text(cmp.Or(s.Value, p.Value)), "due": "", "href": a.recordPath(s.Resource, id), "open": s.Open, "actions": actions}
	if f := r.field(cmp.Or(s.Due, p.Due)); f != nil && f.Type == "date" && !f.protected() {
		out["due"] = argString(x, f.Key)
	} else if f != nil && a.main().isTarget(s.Resource, f.Name) {
		// People see the day in their own list, and the time next to it.
		if at, ok := momentOf(x[f.Key]); ok {
			out["due"], out["time"] = at.In(a.location()).Format(time.DateOnly), a.moment(x[f.Key])
		}
	}
	if s.Link != "" {
		out["href"] = namedField.ReplaceAllStringFunc(s.Link, func(m string) string {
			if f := r.field(m[1 : len(m)-1]); f != nil {
				return url.QueryEscape(plain(x[f.Key]))
			}
			return ""
		})
	}
	return out
}

// inboxHTTP answers with the inbox and changes the marks of the caller.
func (a *Engine) inboxHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if r.URL.Path != "/api/inbox" || !editor && a.policy == nil {
		return false
	}
	switch r.Method {
	case "GET":
		reply(w, a.inbox())
	case "POST":
		if r.ParseForm() != nil {
			http.Error(w, "Invalid form", 400)
			return true
		}
		x, e := a.markItems(r.PostForm["item"], r.PostForm.Get("do"), r.PostForm.Get("until"))
		if e == nil && r.Header.Get("Accept") != "application/json" {
			http.Redirect(w, r, a.formReturn(r), 303)
			return true
		}
		result(w, x, e)
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(405)
	}
	return true
}

// markItems marks items as read or unread, puts them off until a day, or
// brings them back. An item that no longer waits is left alone.
func (a *Engine) markItems(keys []string, do, until string) (Row, error) {
	if a.config.Inbox == nil || a.config.Inbox.Marks == nil || a.actor.User <= 0 {
		return nil, forbidden
	}
	if len(keys) == 0 || len(keys) > maxWaiting {
		return nil, fmt.Errorf("choose 1 to %d items", maxWaiting)
	}
	m, full := a.config.Inbox.Marks, a.writer()
	r := *full.resource(m.Resource)
	values := Row{}
	switch do {
	case "read", "unread":
		values[m.Read] = do == "read"
	case "snooze":
		until = a.resolveDay(until)
		if _, e := time.Parse(time.DateOnly, until); e != nil || until <= a.day(0) {
			return nil, fmt.Errorf("choose a day after today")
		}
		// It comes back as something new.
		values[m.Until], values[m.Read] = until, false
	case "wake":
		values[m.Until], values[m.Read] = nil, false
	default:
		return nil, fmt.Errorf("choose read, unread, snooze or wake")
	}
	box, waits := a.inbox(), map[string]bool{}
	for _, list := range []string{"items", "snoozed"} {
		for _, x := range box[list].([]Row) {
			waits[x["key"].(string)] = true
		}
	}
	marks, s, done := a.marks(), full.state.clone(), 0
	slices.Sort(keys)
	for _, key := range slices.Compact(keys) {
		if about, ok := strings.CutPrefix(key, discussionTag); ok && do == "read" && waits[key] {
			// Reading a conversation is all it asks for, so it leaves the inbox.
			t := a.talk()
			said := t.said(&s, about)
			if e := t.hear(&s, a.actor.User, about, num(said[len(said)-1]["id"]), true); e != nil {
				return nil, e
			}
			done++
			continue
		}
		old, known := marks[key]
		if !waits[key] || do == "read" && old.read || do == "unread" && !old.read {
			continue
		}
		in, id := Row{}, old.id
		for k, v := range values {
			in[k] = v
		}
		if known {
			in[r.prefix()+"_version"] = full.state.find(m.Resource, id)["version"]
		} else {
			in[m.Person], in[m.Item] = float64(a.actor.User), key
			if in[m.Read] == nil {
				in[m.Read] = false
			}
		}
		if _, e := full.applyDocument(&s, r, id, in, true, ""); e != nil {
			return nil, e
		}
		done++
	}
	if done > 0 {
		root := a
		if a.root != nil {
			root = a.root
		}
		if e := root.commit(s); e != nil {
			return nil, e
		}
	}
	return Row{"done": done}, nil
}
