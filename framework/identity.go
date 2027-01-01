package binnenkern

import (
	"cmp"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Identity struct {
	Preferences Preferences `json:",omitzero"`
	Automation  *Automation `json:",omitempty"`
	Replay      bool
	Subject     string
	Destination string
	Purposes    []string
	Login       string
	Secret      string `json:"secret"`
	Role        string
	User        int
	Team        []int
	Grants      map[string][]int
	Expires     *time.Time
	// Companies are the words of the companies somebody works in, and first for
	// the first one. Without any it is the first one only. See Companies.
	Companies []string `json:"Companies,omitempty"`
	// Support is the approved visit of somebody who runs the service.
	Support *supportVisit `json:"-"`
}
type ActionGate struct {
	Scope, Explanation string
	// Inside keeps the action to members of the group the record belongs to.
	Inside bool `json:"Inside,omitempty"`
	// Person names a link to a user, and only that user may do it.
	Person string `json:"Person,omitempty"`
}
type ClaimQueue struct {
	Field, Value, Assignee string
	Due                    string `json:"Due,omitempty"`
}
type Policy struct {
	Queue                    map[string]ClaimQueue `json:"Queue,omitempty"`
	Home                     string                `json:"Home,omitempty"`
	Gates                    map[string]ActionGate `json:"Gates,omitempty"`
	Owner                    map[string]string
	Shared, Reports, Actions []string
	// Pages lists the application pages this role opens instead of the plain
	// workspace. Create and Edit list the records it may write directly.
	Pages  []string `json:"Pages,omitempty"`
	Create []string `json:"Create,omitempty"`
	Edit   []string `json:"Edit,omitempty"`
	// Merge lists the records of which this role can make one out of two.
	Merge []string `json:"Merge,omitempty"`
	// Email lists the records this role may write emails about.
	Email []string `json:"Email,omitempty"`
	// Notes lists the records this role writes notes and calls on. It reads the
	// ones of others there as well.
	Notes []string `json:"Notes,omitempty"`
	// Hidden lists fields this role never sees, such as what a project costs.
	// Only names a view that shared records have to be in for this role. With
	// several, separated by spaces, one of them is enough.
	Hidden map[string][]string `json:"Hidden,omitempty"`
	// Enters lists hidden fields that this role fills in although it never reads
	// them back, such as the number of a gift card that a customer pays with.
	Enters map[string][]string `json:"Enters,omitempty"`
	Only   map[string]string   `json:"Only,omitempty"`
	// Near lists records this role sees because of the person they are about.
	Near map[string]Near `json:"Near,omitempty"`
	// Inside lists records a role sees when it is a member of their group. See
	// Circles.
	Inside []string `json:"Inside,omitempty"`
	// Figures lists the analyses and outlooks this role reads. They add up all
	// records, also those the role cannot open. A subject that links to a user
	// keeps the role to its own figures and those of its team.
	Figures map[string]string `json:"Figures,omitempty"`
	// Changes lets this role look through the changes of all records that it
	// sees. An administrator always can.
	Changes bool `json:"Changes,omitempty"`
	// masked lists texts that are there and say nothing. See Support.
	masked map[string][]string
	// apart lists what a private group can keep from this role.
	apart []string
}

func parseID(s string) int                { n, _ := strconv.Atoi(s); return n }
func argString(in Row, key string) string { v, _ := in[key].(string); return v }
func (a *Engine) authenticate(r *http.Request) (Identity, bool, bool) {
	if v := visitOf(r); v != nil && v.person != nil {
		id, ok := a.admit(v.person)
		return id, id.Role != "admin", ok
	}
	auth := r.Header.Get("Authorization")
	if a.open() {
		return a.actor, false, true
	}
	u, p, basic := r.BasicAuth()
	match := func(secret string) bool {
		one, two := sha256.Sum256([]byte(p)), sha256.Sum256([]byte(secret))
		return secret != "" && subtle.ConstantTimeCompare(one[:], two[:]) == 1
	}
	if basic && u == "demo" && match(a.opt.Password) {
		return a.actor, false, true
	}
	if strings.HasPrefix(auth, "Bearer ") {
		p = strings.TrimPrefix(auth, "Bearer ")
		if match(a.opt.ReaderToken) {
			return Identity{}, true, true
		}
	}
	if !basic && !strings.HasPrefix(auth, "Bearer ") {
		return Identity{}, false, false
	}
	for _, id := range a.opt.Identities {
		subject, _ := r.Context().Value(subjectKey{}).(string)
		if (id.Subject != "" && subject == id.Subject) || (id.Subject == "" && (!basic || u == id.Login) && match(id.Secret)) {
			if id.Expires != nil && !time.Now().Before(*id.Expires) {
				return Identity{}, false, false
			}
			id.Secret = ""
			return id, id.Role != "admin", true
		}
	}
	if subject, _ := r.Context().Value(subjectKey{}).(string); subject != "" && a.door != nil {
		if x := a.door.find(func(x *account) bool { return x.Subject == subject }); x != nil && x.live(a.door.time()) {
			if v := visitOf(r); v != nil {
				v.person, v.login, v.account = x, x.Login, x.ID
			}
			id, ok := a.admit(x)
			return id, id.Role != "admin", ok
		}
	}
	return Identity{}, false, false
}

// admit turns an account into an identity, as long as its role and its person
// still exist.
func (a *Engine) admit(x *account) (Identity, bool) {
	id := x.identity()
	_, known := a.config.Policies[id.Role]
	exists := func(user int) bool { return a.state.find(a.config.IdentityResource, user) != nil }
	id.Team = slices.DeleteFunc(id.Team, func(user int) bool { return !exists(user) })
	return id, (known || id.Role == "admin") && exists(id.User)
}
func (a *Engine) permits(name string, action, editor bool) bool {
	key := "report:" + name
	if action {
		key = "action:" + name
	}
	if !a.included(key) {
		return false
	}
	if a.policy == nil {
		return editor
	}
	if action {
		return slices.Contains(a.policy.Actions, name)
	}
	for _, c := range a.config.Reports[name].Collections {
		if !a.tells(c.Resource, c.Scope) {
			return false
		}
	}
	return slices.Contains(a.policy.Reports, name)
}
func (a *Engine) ownerSQL(r *Resource, alias string, bind func(any) string) string {
	if a.policy == nil {
		return ""
	}
	rules := a.rulesSQL(r, alias, bind)
	if home, _ := a.circleOf(r.Route); home != "" {
		rules = a.withCircle(r.Route, alias, rules, bind)
	}
	if c := a.planner(); c != nil && r.Route == c.meetings.Route {
		return c.openSQL(a, alias, rules, bind)
	}
	return a.tiedSQL(r.Route, alias, rules, bind)
}

// rulesSQL is what the policy of a role says about a list.
func (a *Engine) rulesSQL(r *Resource, alias string, bind func(any) string) string {
	if views := strings.Fields(a.policy.Only[r.Route]); len(views) > 0 {
		var any []string
		for _, view := range views {
			any = append(any, strings.Join(a.conditionsSQL(r.Route, view, func(k string) string { return alias + "." + q(k) }, bind), " AND "))
		}
		if len(any) == 1 {
			return any[0]
		}
		return "((" + strings.Join(any, ") OR (") + "))"
	}
	if slices.Contains(a.policy.Shared, r.Route) {
		return ""
	}
	if l := a.config.Lines[r.Route]; l.Parent != "" {
		root := a
		if a.root != nil {
			root = a.root
		}
		parent := root.resource(l.Parent)
		scope := a.ownerSQL(parent, "d", bind)
		if scope == "" {
			return ""
		}
		return alias + "." + q(l.Link) + " IN (SELECT d." + q(parent.prefix()+"_id") + " FROM " + a.db.schema + q(parent.Table) + " d WHERE " + scope + ")"
	}
	k, near := a.policy.Owner[r.Route], ""
	if n := a.policy.Near[r.Route]; n.Field != "" {
		field, column := a.main().resource(r.Route).field(n.Field), alias+"."+q(n.Field)
		in := func(near, view string) string {
			return "(" + near + " AND " + strings.Join(a.conditionsSQL(r.Route, view, func(k string) string { return alias + "." + q(k) }, bind), " AND ") + ")"
		}
		near = a.nearSQL(n, field, column, bind)
		if n.Others != "" {
			near = "(" + in(near, n.Others) + " OR " + a.nearSQL(Near{Reach: reachSelf}, field, column, bind) + ")"
		}
		if n.Scope != "" {
			near = in(near, n.Scope)
		}
	}
	if k == "" {
		return cmp.Or(near, "false")
	}
	terms := []string{bind(a.actor.User)}
	for _, owner := range a.actor.Team {
		terms = append(terms, bind(owner))
	}
	predicate := alias + "." + q(k) + " IN (" + strings.Join(terms, ",") + ")"
	if queue, ok := a.policy.Queue[r.Route]; ok {
		stage := alias + "." + q(queue.Field)
		assignee := alias + "." + q(queue.Assignee)
		predicate = "(CASE WHEN " + stage + "=" + bind(queue.Value) + " THEN (" + assignee + " IS NULL OR " + assignee + " IN (" + strings.Join(terms, ",") + ")) ELSE " + predicate + " END)"
	}
	var ids []string
	for _, id := range a.actor.Grants[r.Route] {
		ids = append(ids, bind(id))
	}
	if len(ids) > 0 {
		predicate = "(" + predicate + " OR " + alias + "." + q(r.prefix()+"_id") + " IN (" + strings.Join(ids, ",") + "))"
	}
	if near != "" {
		predicate = "(" + predicate + " OR " + near + ")"
	}
	return predicate
}

// Project from the locked engine per request. Scoped clients cannot reach raw state or generic mutations.
func (a *Engine) as(id Identity) *Engine {
	if id.Role == "admin" && id.User == a.actor.User && id.Login == "" && id.Preferences == a.actor.Preferences {
		return a
	}
	policy := a.config.Policies[id.Role]
	b := &Engine{version: a.version, root: a, actor: id, policy: &policy, config: a.config, db: a.db, state: State{Revision: a.state.Revision, Rows: map[string][]Row{}}}
	b.state.Subscription = a.state.Subscription
	b.state.Rollouts = a.state.Rollouts
	b.opt.Dir = a.opt.Dir
	spoken := b.inLanguage()
	policy = b.config.Policies[id.Role]
	key := id.Role
	if id.Support != nil {
		// From here on the role can look and not touch.
		policy = a.supportPolicy(policy, id.Support)
		b.config = supportConfig(b.config)
		key += " of support"
		if id.Support.Personal {
			key += " with names"
		}
	}
	b.opt.AppPrefix = a.opt.AppPrefix
	b.opt.Release = a.opt.Release
	b.opt.Operations = a.opt.Operations
	b.opt.StrictText = a.opt.StrictText
	b.opt.KeyDirectory = a.opt.KeyDirectory
	b.opt.ErasureDirectory = a.opt.ErasureDirectory
	b.opt.PrivacyKey = a.opt.PrivacyKey
	b.opt.Tenant = a.opt.Tenant
	b.opt.Mailer = a.opt.Mailer
	if id.Role == "admin" {
		b.policy = nil
		b.compiled = a.compiled
		b.state = a.state
		b.model = a.model
		if spoken != nil {
			b.model = spoken
		}
		// What people say to each other and write together is read where they did
		// so, also by an administrator. The same goes for meetings, of which the
		// calendar shows that somebody is busy.
		hidden := slices.Concat(a.config.Writing.resources(), a.config.Canvas.resources(), a.config.Assistant.resources(), a.config.Calendar.resources(), a.config.Calendar.kept(), a.config.Calls.resources())
		if d := a.config.Discussions; d != nil && d.Rooms != nil {
			hidden = append(hidden, d.resources()...)
		}
		// The page for services leaves out how to get into them.
		if c := a.config.Automations; c != nil && c.Services != nil {
			hidden = append(hidden, c.Services.Resource)
		}
		if len(hidden) > 0 {
			b.model = slices.DeleteFunc(slices.Clone(b.model), func(r Resource) bool { return slices.Contains(hidden, r.Route) })
		}
		return b
	}
	catalog, model := a.roleModel(b, key, policy)
	b.model = model
	visible := map[string]func(Row) bool{}
	for _, res := range catalog {
		if a.isLine(res.Route) {
			continue
		}
		shared := slices.Contains(policy.Shared, res.Route)
		owner := res.field(policy.Owner[res.Route])
		close := func(Row) bool { return false }
		if n := policy.Near[res.Route]; n.Field != "" {
			close = b.nearby(id.User, n, a.resource(res.Route), a.resource(res.Route).field(n.Field))
		} else if !shared && owner == nil && !slices.Contains(policy.Inside, res.Route) {
			continue
		}
		queue, queued := policy.Queue[res.Route]
		var stage, assignee string
		if queued && !shared {
			stage, assignee = res.field(queue.Field).Key, res.field(queue.Assignee).Key
		}
		only := a.inSome(a.resource(res.Route), policy.Only[res.Route])
		rules := func(x Row) bool {
			if shared {
				return only == nil || only(x)
			}
			if close(x) {
				return true
			}
			if owner == nil {
				return false
			}
			assigned := x[owner.Key]
			if queued && x[stage] == queue.Value {
				if assigned = x[assignee]; assigned == nil {
					return true
				}
			}
			return num(assigned) == id.User || slices.Contains(id.Team, num(assigned)) || slices.Contains(id.Grants[res.Route], num(x["id"]))
		}
		visible[res.Route] = rules
		if shut, member := a.encircled(res.Route, id.User); shut != nil {
			inside := slices.Contains(policy.Inside, res.Route)
			shown := func(Row) bool { return true }
			if home, _ := a.circleOf(res.Route); a.config.Circles[home].Shown[res.Route] != "" {
				shown = a.inView(a.resource(res.Route), a.config.Circles[home].Shown[res.Route])
			}
			visible[res.Route] = func(x Row) bool { return inside && member(x) && shown(x) || rules(x) && !shut(x) }
		}
	}
	scope := &scoped{root: a.state, seen: map[string]map[int]Row{}, list: map[string][]Row{}}
	if c := a.planner(); c != nil && id.Support == nil {
		c.openTo(id.User, visible, scope)
	}
	for route := range a.config.Tied {
		rules, f := visible[route], a.tiedTo(route)
		if rules == nil {
			continue
		}
		visible[route] = func(x Row) bool {
			if !rules(x) {
				return false
			}
			if x[f.Key] == nil {
				return true
			}
			to, id := splitRecord(x[f.Key])
			return a.config.Tied[to] == "" && visible[to] != nil && scope.find(to, id) != nil
		}
	}
	// Lines carry no permission of their own. They follow their document.
	for _, res := range catalog {
		l := a.config.Lines[res.Route]
		if l.Parent == "" || b.resource(l.Parent) == nil {
			continue
		}
		link := a.resource(res.Route).field(l.Link).Key
		visible[res.Route] = func(x Row) bool { return scope.find(l.Parent, num(x[link])) != nil }
	}
	scope.show = func(route string, x Row) Row {
		if may := visible[route]; may == nil || !may(x) {
			return nil
		}
		y := b.projection(*a.resource(route), x, false, true)
		for _, name := range policy.Hidden[route] {
			delete(y, a.resource(route).field(name).Key)
		}
		for _, name := range policy.masked[route] {
			if f := a.resource(route).field(name); y[f.Key] != nil {
				y[f.Key] = b.maskOf(*a.resource(route), *f, num(x["id"]))
			}
		}
		return y
	}
	scope.count = func(route string) int {
		if l := (&view{a: b}).lazily(route); l != nil {
			return l.count()
		}
		return len(scope.all(route))
	}
	b.state.scope = scope
	return b
}

// roleModel is what a role can see of the model, with everything public next to
// it. Both stay the same until the model or an accepted word changes, so every
// request of a role shares them.
type roleModel struct {
	model          *Resource
	role, words    string
	texts          *phrases
	catalog, trims []Resource
}

type roleModels struct {
	mu    sync.Mutex
	known []roleModel
}

func (a *Engine) roleModel(reader *Engine, role string, policy Policy) (catalog, model []Resource) {
	var words strings.Builder
	fmt.Fprint(&words, a.version, reader.execution().Language)
	for _, p := range a.state.Feedback {
		if p.Status == "accepted" && p.Alias != "" {
			fmt.Fprintf(&words, "\x00%s\x00%s", p.Field, p.Alias)
		}
	}
	key := roleModel{role: role, words: words.String(), texts: reader.words()}
	if len(a.model) > 0 {
		key.model = &a.model[0]
	}
	c := &a.main().roles
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, k := range c.known {
		if k.model == key.model && k.role == role && k.words == key.words && k.texts == key.texts {
			return k.catalog, k.trims
		}
	}
	// The words are the same for every role, so the roles share them.
	for _, k := range c.known {
		if k.model == key.model && k.words == key.words && k.texts == key.texts {
			key.catalog = k.catalog
		}
	}
	if key.catalog == nil {
		key.catalog = a.catalog(false)
		if key.texts != nil || reader.execution().Language != "en" {
			for n := range key.catalog {
				r := &key.catalog[n]
				r.many = reader.word(r.Route)
				for i := range r.Fields {
					r.Fields[i] = reader.localized(r.Fields[i])
				}
				if r.Own != nil && key.texts != nil {
					key.texts.ownSpokenList(r)
				}
			}
		}
	}
	sees := map[string]bool{}
	for _, res := range key.catalog {
		if a.isLine(res.Route) {
			continue
		}
		if slices.Contains(policy.Shared, res.Route) || res.field(policy.Owner[res.Route]) != nil || policy.Near[res.Route].Field != "" || slices.Contains(policy.Inside, res.Route) {
			sees[res.Route] = true
			key.trims = append(key.trims, policy.trim(res))
		}
	}
	// Lines follow their document.
	for _, res := range key.catalog {
		if l := a.config.Lines[res.Route]; l.Parent != "" && sees[l.Parent] {
			key.trims = append(key.trims, policy.trim(res))
		}
	}
	if len(c.known) >= 60 {
		c.known = c.known[1:]
	}
	c.known = append(c.known, key)
	return key.catalog, key.trims
}

// trim takes the fields out of a resource that a role does not see.
func (p Policy) trim(r Resource) Resource {
	hidden, masked := p.Hidden[r.Route], p.masked[r.Route]
	if len(hidden)+len(masked) == 0 {
		return r
	}
	r.Fields = slices.DeleteFunc(slices.Clone(r.Fields), func(f Field) bool { return slices.Contains(hidden, f.Name) })
	for i, f := range r.Fields {
		if slices.Contains(masked, f.Name) {
			r.Fields[i] = supportField(f)
		}
	}
	return r
}

// whole tells whether a role reads every record and field of a resource.
func (p *Policy) whole(route string) bool {
	return p == nil || slices.Contains(p.Shared, route) && !slices.Contains(p.apart, route) && p.Only[route] == "" && len(p.Hidden[route]) == 0
}

func (a *Engine) checkSight(role string, p Policy, visible func(string) bool) error {
	for route, names := range p.Hidden {
		r := a.resource(route)
		if r == nil || !visible(route) {
			return fmt.Errorf("role %s hides fields of %s, which it cannot see", role, route)
		}
		for _, name := range names {
			f := r.field(name)
			needed := f != nil && slices.Contains(p.Create, route) && !f.Optional && f.Default == nil && f.From == "" && f.Formula == "" && !f.Derived && !f.Managed
			if f == nil || f.Key == "id" || f.Key == "version" || f.Key == "name" || p.Owner[route] == name || p.Near[route].Field == name || needed {
				return fmt.Errorf("role %s cannot do without %s", role, name)
			}
		}
	}
	for route, names := range p.Enters {
		for _, name := range names {
			if !slices.Contains(p.Hidden[route], name) {
				return fmt.Errorf("role %s enters %s, which is not hidden from it", role, name)
			}
			if f := a.resource(route).field(name); f.Ref != "" || f.Many != "" || f.Any || f.Formula != "" || f.Derived || f.Managed {
				return fmt.Errorf("role %s cannot enter %s, which is not typed", role, name)
			}
		}
	}
	for route, names := range p.Only {
		var rules []Condition
		view := names
		for _, name := range strings.Fields(names) {
			if len(a.config.Views[route][name]) == 0 {
				rules, view = nil, name
				break
			}
			rules = append(rules, a.config.Views[route][name]...)
		}
		if !slices.Contains(p.Shared, route) || len(rules) == 0 {
			return fmt.Errorf("role %s needs a view of the shared %s", role, route)
		}
		for _, rule := range rules {
			if slices.Contains(p.Hidden[route], rule.Field) {
				return fmt.Errorf("role %s cannot be limited by the hidden %s", role, rule.Field)
			}
			// A day would open or close a record without a change to it.
			if slices.ContainsFunc(rule.Values, func(v string) bool { return a.resolveDay(v) != v }) {
				return fmt.Errorf("view %s of role %s depends on the day", view, role)
			}
		}
	}
	for _, name := range p.Actions {
		d := a.config.Actions[name]
		for _, rule := range a.config.Views[d.Resource][d.Scope] {
			if slices.Contains(p.Hidden[d.Resource], rule.Field) {
				return fmt.Errorf("role %s needs %s for the action %s", role, rule.Field, name)
			}
		}
	}
	for _, name := range p.Reports {
		for _, c := range a.config.Reports[name].Collections {
			for _, rule := range a.config.Views[c.Resource][c.Scope] {
				if slices.Contains(p.Hidden[c.Resource], rule.Field) {
					return fmt.Errorf("role %s needs %s for the report %s", role, rule.Field, name)
				}
			}
		}
	}
	return nil
}
func (a *Engine) checkDefinitions() error {
	if err := a.checkPeople(); err != nil {
		return err
	}
	if err := a.checkAccounts(); err != nil {
		return err
	}
	if err := a.checkLimits(); err != nil {
		return err
	}
	if err := a.validateRegion(); err != nil {
		return err
	}
	if err := a.validateEvaluations(); err != nil {
		return err
	}
	if err := a.validateSemantics(); err != nil {
		return err
	}
	if err := a.checkProduct(); err != nil {
		return err
	}
	for route, views := range a.config.Views {
		r := a.resource(route)
		if r == nil {
			return fmt.Errorf("unknown concept entity %s", route)
		}
		for name, conditions := range views {
			for _, rule := range conditions {
				if r.field(rule.Field) == nil || rule.Op != "missing" && rule.Op != "present" && (len(rule.Values) == 0 || !slices.Contains([]string{"eq", "not", "gt", "lt", "gte", "lte"}, rule.Op)) {
					return fmt.Errorf("invalid condition in %s.%s", route, name)
				}
				if kind := r.field(rule.Field).Type; kind == "number" || kind == "integer" {
					for _, v := range rule.Values {
						var x float64
						if strictJSON([]byte(v), &x) != nil || strings.TrimSpace(v) == "null" {
							return fmt.Errorf("invalid numeric threshold on %s", rule.Field)
						}
					}
				}
			}
		}
	}
	for name, d := range a.config.Reports {
		if !ident.MatchString(name) || len(d.Collections) == 0 {
			return fmt.Errorf("invalid report %s", name)
		}
		for key, c := range d.Collections {
			r := a.resource(c.Resource)
			if r == nil || !ident.MatchString(key) || c.Offset != 0 && c.Offset != -1 {
				return fmt.Errorf("invalid collection %s", key)
			}
			if !a.checkAges(r, c) {
				return fmt.Errorf("invalid ages in %s", key)
			}
			if slices.Contains(c.Groups, "") {
				return fmt.Errorf("empty group in %s", key)
			}
			if f, to := a.path(r, c.Date); c.Until && c.Date == "" || c.Date != "" && (f == nil || f.protected() || to != r && f.Type != "date") {
				return fmt.Errorf("invalid report date %s", c.Date)
			}
			for _, k := range append([]string{c.PeriodKey, c.Sum, c.Weight}, c.Groups...) {
				if k != "" && (r.field(k) == nil || r.field(k).protected()) {
					return fmt.Errorf("invalid report field %s", k)
				}
			}
			if c.Scope != "" {
				rules, ok := a.config.Views[c.Resource][c.Scope]
				if !ok {
					return fmt.Errorf("unknown scope %s", c.Scope)
				}
				for _, rule := range rules {
					if r.field(rule.Field) == nil || r.field(rule.Field).protected() || rule.Op != "missing" && rule.Op != "present" && (len(rule.Values) == 0 || !slices.Contains([]string{"eq", "not", "lt", "gt", "gte", "lte"}, rule.Op)) {
						return fmt.Errorf("invalid condition in %s", c.Scope)
					}
				}
			}
			if c.Less != "" {
				less := r.field(c.Less)
				if c.Sum == "" || c.Less == c.Sum || c.Weight != "" || c.Items || less == nil || less.protected() || !numeric(less) || !less.alike(*r.field(c.Sum)) || len(c.NetBy) != 1 || !slices.Contains(c.Groups, c.NetBy[0]) || r.field(c.NetBy[0]).Optional {
					return fmt.Errorf("expected two amounts and one required group in %s", key)
				}
			} else if len(c.NetBy) > 0 {
				if len(c.NetBy) != 2 || c.NetBy[0] == c.NetBy[1] || c.Sum == "" || !isMoney(r.field(c.Sum).Unit) {
					return fmt.Errorf("expected a monetary sum and two distinct groups in %s", key)
				}
				for _, field := range c.NetBy {
					if !slices.Contains(c.Groups, field) || r.field(field).Type != "string" || r.field(field).Optional {
						return fmt.Errorf("expected a required group in %s", key)
					}
				}
			}
			if c.Weight != "" && len(r.field(c.Weight).Probabilities) == 0 {
				return fmt.Errorf("missing weights on %s", key)
			}
			if c.Sum != "" && r.field(c.Sum).CurrencyField != "" {
				return fmt.Errorf("group %s by currency through semantic_query", c.Sum)
			}
			if c.Sum != "" && !slices.Contains([]string{"integer", "number"}, r.field(c.Sum).Type) {
				return fmt.Errorf("non-numeric sum on %s", key)
			}
		}
		for k, m := range d.Metrics {
			if !ident.MatchString(k) || !slices.Contains([]string{"", "count", "known", "total", "weighted"}, m.Measure) || !slices.Contains([]string{"percent", "ratio", "difference"}, m.Op) {
				return fmt.Errorf("invalid metric %s", k)
			}
			for _, key := range []string{m.Left, m.Right} {
				c := d.Collections[key]
				if c.Resource == "" || m.Measure != "count" && c.Sum == "" || m.Measure == "weighted" && c.Weight == "" {
					return fmt.Errorf("invalid source %s for metric %s", key, k)
				}
			}
			if m.Measure != "count" && m.Measure != "known" {
				left, right := d.Collections[m.Left], d.Collections[m.Right]
				l, u := a.resource(left.Resource).field(left.Sum).Unit, a.resource(right.Resource).field(right.Sum).Unit
				if l != u || m.Op == "difference" && m.Unit != "" && m.Unit != l {
					return fmt.Errorf("metric %s requires matching units", k)
				}
			}
			if m.Unit == "%" && m.Op != "percent" {
				return fmt.Errorf("invalid metric %s", k)
			}
		}
	}
	for k, d := range a.config.Actions {
		r := a.resource(d.Resource)
		if !ident.MatchString(k) || r == nil {
			return fmt.Errorf("invalid action %s", k)
		}
		if e := a.checkExtension(d, r); e != nil {
			return fmt.Errorf("%s: %w", k, e)
		}
		if d.Scope != "" && a.config.Views[r.Route][d.Scope] == nil {
			return fmt.Errorf("invalid scope %s", d.Scope)
		}
		if d.DifferentFrom != "" && (a.config.IdentityResource == "" || r.field(d.DifferentFrom) == nil || r.field(d.DifferentFrom).Ref != a.config.IdentityResource || r.field(d.DifferentFrom).protected()) {
			return fmt.Errorf("invalid separation rule")
		}
		if e := a.checkAgain(d); e != nil {
			return fmt.Errorf("%s: %w", k, e)
		}
		if e := a.checkChoices(k, d); e != nil {
			return e
		}
		if e := a.checkForgets(k, d); e != nil {
			return e
		}
		if e := a.checkAttach(k, d); e != nil {
			return e
		}
		if e := a.checkBatch(k, d); e != nil {
			return e
		}
		if e := a.checkCreates(k, d); e != nil {
			return e
		}
		if d.Self != "" && (!slices.Contains(d.Inputs, d.Self) || r.field(d.Self) == nil || r.field(d.Self).Ref != a.config.IdentityResource) {
			return fmt.Errorf("invalid identity binding %s", k)
		}
		for _, key := range d.Inputs {
			f := a.input(d, key)
			if f == nil || f.protected() || f.Managed || f.Key == "id" || f.Key == "version" {
				return fmt.Errorf("invalid action input %s", key)
			}
		}
		if d.Amount != nil && (len(d.Amount.Of) == 0 || d.Amount.While != "" && r.field(d.Amount.While) == nil || d.Amount.Refusal == "" || slices.ContainsFunc(d.Amount.Of, func(key string) bool {
			f := a.input(d, key)
			return !slices.Contains(d.Inputs, key) || f.Type != "number" && f.Type != "integer"
		})) {
			return fmt.Errorf("Amount of %s needs number inputs of the action and a refusal", k)
		}
		if slices.ContainsFunc(slices.Collect(maps.Values(d.Require)), func(v any) bool { return isRelativeDay(fmt.Sprint(v)) }) {
			return fmt.Errorf("invalid action requirement %s", k)
		}
		for name, text := range d.Refusals {
			looked := slices.ContainsFunc(a.config.Views[d.Resource][d.Scope], func(rule Condition) bool { return rule.Field == name })
			if _, needed := d.Require[name]; text == "" || !looked && !needed {
				return fmt.Errorf("Refusals of %s names %s, which neither Scope nor Require looks at", k, name)
			}
		}
		if d.Told && !a.isTold(k) {
			return fmt.Errorf("no company tells another one to run %s", k)
		}
		for i, values := range []Row{d.Require, d.Set} {
			for key, v := range values {
				f := r.field(key)
				if f == nil || f.protected() || f.Managed || !f.check(v) && !relativeDay(*f, v) && !(i == 1 && (a.isWho(*f, v) || isNow(*f, v) || isCode(*f, v) || r.laterDay(*f, v) || r.ownValue(*f, v, a.alwaysFilled(d, v)) != nil)) || f.Key == "id" || f.Key == "version" {
					return fmt.Errorf("invalid action value %s", key)
				}
			}
		}
		if d.Event != "" && (!ident.MatchString(strings.ToLower(d.Event)) || len(d.Inputs)+len(d.Set) > 0 || d.After != "") {
			return fmt.Errorf("invalid event %s", k)
		}
		if d.After != "" && (a.config.Actions[d.After].watched() || a.config.Actions[d.After].Extension != nil || a.config.Actions[d.After].Event != "" || a.config.Actions[d.After].Resource != d.Resource || a.config.Actions[d.After].After != "" || len(a.config.Actions[d.After].Inputs) != 0 || d.Delay < 1) {
			return fmt.Errorf("invalid deferred action %s", k)
		}
	}
	for role, p := range a.config.Policies {
		visible := func(route string) bool {
			if l := a.config.Lines[route]; l.Parent != "" {
				route = l.Parent
			}
			return p.sees(route)
		}
		if e := a.checkRoleAccess(role, p, visible); e != nil {
			return e
		}
		if e := a.checkSight(role, p, visible); e != nil {
			return e
		}
		if p.Home != "" && !visible(p.Home) && !slices.Contains(p.Pages, p.Home) {
			return fmt.Errorf("role %s cannot see its home", role)
		}
		for name, gate := range p.Gates {
			route := a.config.Actions[name].Resource
			rules := a.config.Views[route][gate.Scope]
			home, _ := a.circleOf(route)
			if !slices.Contains(p.Actions, name) || gate.Scope == "" && !gate.Inside && gate.Person == "" || gate.Scope != "" && len(rules) == 0 || gate.Inside && home == "" || gate.Explanation == "" {
				return fmt.Errorf("invalid action gate %s", name)
			}
			if f := a.resource(route).field(gate.Person); gate.Person != "" && (f == nil || f.Ref != a.config.IdentityResource || f.protected()) {
				return fmt.Errorf("action gate %s needs a link to a user", name)
			}
			for _, rule := range rules {
				if a.resource(route).field(rule.Field).protected() {
					return fmt.Errorf("private action gate %s", name)
				}
			}
		}
		for route, key := range p.Owner {
			r := a.resource(route)
			if r == nil || a.isLine(route) || r.field(key) == nil || r.field(key).Type != "integer" || r.field(key).protected() || slices.Contains(p.Shared, route) {
				return fmt.Errorf("invalid owner for %s", role)
			}
		}
		for route, queue := range p.Queue {
			r := a.resource(route)
			if r == nil || p.Owner[route] == "" {
				return fmt.Errorf("queue requires owner on %s", route)
			}
			field, to := r.field(queue.Field), r.field(queue.Assignee)
			if queue.Due != "" {
				if due := r.field(queue.Due); due == nil || due.protected() || due.Type != "date" {
					return fmt.Errorf("invalid due field in %s queue", role)
				}
			}
			if field == nil || field.protected() || !slices.Contains(field.Enum, queue.Value) || to == nil || to.protected() || to.Ref != a.config.IdentityResource || !to.Optional {
				return fmt.Errorf("invalid queue on %s", route)
			}
		}
		for _, route := range p.Shared {
			if a.resource(route) == nil {
				return fmt.Errorf("unknown resource %s", route)
			}
			if a.isLine(route) {
				return fmt.Errorf("role %s sees %s through %s", role, route, a.config.Lines[route].Parent)
			}
		}
		for _, name := range p.Actions {
			if !visible(a.config.Actions[name].Resource) {
				return fmt.Errorf("invalid action permission %s", name)
			}
		}
		if e := a.checkFigures(p); e != nil {
			return fmt.Errorf("role %s %w", role, e)
		}
		for _, name := range p.Reports {
			d, ok := a.config.Reports[name]
			if !ok {
				return fmt.Errorf("invalid report permission %s", name)
			}
			for _, c := range d.Collections {
				if !visible(c.Resource) {
					return fmt.Errorf("missing report permission %s", c.Resource)
				}
				if _, to := a.path(a.resource(c.Resource), c.Date); to != nil && !visible(to.Route) {
					return fmt.Errorf("missing report permission %s", to.Route)
				}
				for _, key := range c.Groups {
					if ref := a.resource(c.Resource).field(key).Ref; ref != "" && !slices.Contains(p.Shared, ref) {
						return fmt.Errorf("group labels require shared %s", ref)
					}
				}
			}
		}
	}
	for _, notice := range a.config.Notices {
		if notice.Explanation == "" || len(notice.Terms) == 0 || notice.Tool != "" && !a.registeredTool(notice.Tool) {
			return fmt.Errorf("invalid capability notice %s", notice.Tool)
		}
	}
	for _, topic := range a.config.Topics {
		if topic.Tool != "" {
			name, isAction := strings.CutPrefix(topic.Tool, "act_")
			if isAction {
				if _, ok := a.config.Actions[name]; !ok {
					return fmt.Errorf("unknown help action %s", name)
				}
			} else if name, ok := strings.CutPrefix(topic.Tool, "report_"); !ok || a.config.Reports[name].Collections == nil {
				return fmt.Errorf("unknown help report %s", topic.Tool)
			}
		}
		if topic.Metric != "" {
			if _, ok := a.config.Reports[strings.TrimPrefix(topic.Tool, "report_")].Metrics[topic.Metric]; !ok {
				return fmt.Errorf("unknown help metric %s", topic.Metric)
			}
		}
		if topic.Group != "" || topic.Collection != "" {
			name, ok := strings.CutPrefix(topic.Tool, "report_")
			c := a.config.Reports[name].Collections[topic.Collection]
			if !ok || c.Sum == "" || (topic.Group != "" && !slices.Contains(c.Groups, topic.Group)) {
				return fmt.Errorf("unknown report group in help topic %s", topic.Title)
			}
		}
		if topic.Resource != "" {
			r := a.resource(topic.Resource)
			if r == nil || topic.Scope != "" && a.config.Views[topic.Resource][topic.Scope] == nil {
				return fmt.Errorf("invalid help scope for %s", topic.Title)
			}
			for _, keys := range [][]string{topic.Coverage, topic.ResultFields} {
				for _, key := range keys {
					if r.field(key) == nil {
						return fmt.Errorf("unknown help field %s", key)
					}
				}
			}
		}
	}
	users := map[string]bool{"demo": true}
	secrets := map[string]bool{"": true, a.opt.Password: true, a.opt.ReaderToken: true}
	agents := map[string]bool{}
	for _, id := range a.opt.Identities {
		if id.Automation != nil {
			if agents[id.Automation.Name] {
				return fmt.Errorf("duplicate automation name")
			}
			agents[id.Automation.Name] = true
		}
		if id.Automation != nil && !a.validAgent(id) {
			return fmt.Errorf("invalid automation binding")
		}
		if id.Replay && id.Role != "admin" {
			return fmt.Errorf("replay access requires an administrator")
		}
		if id.Role == "delivery" {
			if !ident.MatchString(id.Destination) || id.Login == "" || users[id.Login] || (id.Subject == "" && secrets[id.Secret]) || id.User != 0 || len(id.Grants)+len(id.Team)+len(id.Purposes) != 0 {
				return fmt.Errorf("invalid delivery identity")
			}
			users[id.Login] = true
			secrets[id.Secret] = true
			continue
		}
		if id.Destination != "" {
			return fmt.Errorf("only delivery identities may bind a destination")
		}
		_, ok := a.config.Policies[id.Role]
		if !ok && id.Role != "admin" || id.Login == "" || users[id.Login] || (id.Subject == "" && secrets[id.Secret]) || id.User < 1 || a.state.find(a.config.IdentityResource, id.User) == nil {
			return fmt.Errorf("invalid login, role, user or duplicate credential for %q", id.Login)
		}
		for _, member := range id.Team {
			if member < 1 || a.state.find(a.config.IdentityResource, member) == nil {
				return fmt.Errorf("unknown team member")
			}
		}
		for route, records := range id.Grants {
			if a.config.Policies[id.Role].Owner[route] == "" {
				return fmt.Errorf("grant requires an owned resource")
			}
			for _, rid := range records {
				if rid <= 0 || a.state.find(route, rid) == nil {
					return fmt.Errorf("invalid granted record")
				}
			}
		}
		users[id.Login] = true
		secrets[id.Secret] = true
	}
	return nil
}

// alwaysFilled tells whether the view of an action only has records with a value
// in the field that it copies.
func (a *Engine) alwaysFilled(d Action, v any) bool {
	return slices.ContainsFunc(a.config.Views[d.Resource][d.Scope], func(rule Condition) bool {
		return rule.Op == "present" && "$"+rule.Field == v
	})
}
