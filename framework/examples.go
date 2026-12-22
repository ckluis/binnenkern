package binnenkern

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

func (a *Engine) exampleNames() []string {
	if a.policy != nil {
		return nil
	}
	var examples map[string]Example
	if load(filepath.Join(a.opt.Dir, "examples.json"), &examples) != nil {
		return nil
	}
	return slices.Sorted(maps.Keys(examples))
}

// Evaluate the reviewed definition on synthetic state. Never inherit storage,
// external handlers, secrets, deployment logs or records from the reviewer.
func (a *Engine) reviewExample(c Check) error {
	var cases map[string]Example
	if load(filepath.Join(a.opt.Dir, "examples.json"), &cases) != nil {
		return fmt.Errorf("fixture unavailable")
	}
	x, ok := cases[c.Example]
	if x.Role == "" {
		x.Role = "admin"
	}
	if !ok || x.Role != c.Role {
		return fmt.Errorf("expected an example for this role")
	}
	if x.Action != "" && c.Tool != "" && c.Tool != "act_"+x.Action {
		return fmt.Errorf("fixture action mismatch")
	}
	seed, e := Open(Options{Dir: a.opt.Dir, CheckOnly: true})
	if e != nil {
		return fmt.Errorf("invalid fixture")
	}
	defer seed.Close()
	var snapshot Snapshot
	if json.Unmarshal(encode(a.snapshotModel()), &snapshot) != nil {
		return fmt.Errorf("invalid definitions")
	}
	seed.config, seed.model = snapshot.Config, snapshot.Model
	if seed.checkModel() != nil || seed.validate(seed.state) != nil || seed.checkDefinitions() != nil {
		return fmt.Errorf("fixture incompatible with published model")
	}
	if err := seed.example(x); err != nil {
		return err
	}
	for _, o := range seed.recent {
		if !o.Pass {
			return fmt.Errorf("business outcome failed for %s", o.Action)
		}
	}
	return nil
}

// Examples always run against a fresh copy of the project's fictional seed.
// No database, local state, credentials or outbound destinations are inherited.
type Example struct {
	Then               []Example
	Previous, Status   string
	Role               string
	User               int
	Question           string
	IDs                []int
	Field              string
	Action             string
	Input              Row
	Resource           string
	ID                 int
	Expect             Row
	Jobs               []string
	Reject             bool
	Report, Collection string
	Count              *int
	Total              *float64
}

func (a *Engine) Examples() []CheckResult {
	results := []CheckResult{}
	add := func(name string, e error) {
		actual := "ok"
		if e != nil {
			actual = e.Error()
		}
		results = append(results, CheckResult{Name: name, Actual: actual, Pass: e == nil})
	}
	fresh := func() (*Engine, error) {
		return Open(Options{Dir: a.opt.Dir, AppPrefix: a.opt.AppPrefix, CheckOnly: true, Operations: a.opt.Operations})
	}
	seed, err := fresh()
	if err != nil {
		add("seed", err)
		return results
	}
	defer seed.Close()
	add("template bindings", seed.bindings())
	roles := []string{"admin"}
	for role := range seed.config.Policies {
		roles = append(roles, role)
	}
	slices.Sort(roles)
	for _, role := range roles {
		who := seed.as(Identity{Role: role, User: seed.config.DefaultUser})
		r := httptest.NewRequest("GET", "http://localhost"+seed.config.Home, nil)
		w := httptest.NewRecorder()
		if role == "admin" {
			who.page(w, r, strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/"))
		} else {
			r.URL.Path = "/"
			if len(who.policy.Pages) > 0 && who.opens(strings.Trim(who.home(), "/")) {
				r.URL.Path = who.home()
			}
			if !who.rolePage(w, r) && !who.workspace(w, r) {
				add(role+" home", fmt.Errorf("no visible home resource"))
				continue
			}
		}
		var e error
		if w.Code != 200 || w.Body.Len() == 0 {
			e = fmt.Errorf("home HTTP %d %.320s", w.Code, w.Body.String())
		}
		add(role+" home", e)
	}
	path := filepath.Join(a.opt.Dir, "examples.json")
	if _, e := os.Stat(path); os.IsNotExist(e) {
		return results
	}
	var cases map[string]Example
	if e := load(path, &cases); e != nil {
		add("examples.json", e)
		return results
	}
	for name, c := range cases {
		b, e := fresh()
		if e == nil {
			e = b.example(c)
			b.Close()
		}
		add(name, e)
	}
	slices.SortFunc(results, func(a, b CheckResult) int { return strings.Compare(a.Name, b.Name) })
	return results
}
func (a *Engine) example(c Example) error {
	if err := a.exampleStep(c); err != nil {
		return err
	}
	for i, next := range c.Then {
		if len(next.Then) > 0 || next.Role == "" || next.User < 1 {
			return fmt.Errorf("step %d requires an explicit role and user and no nested steps", i+2)
		}
		if err := a.exampleStep(next); err != nil {
			return fmt.Errorf("step %d (%s): %w", i+2, next.Role, err)
		}
	}
	return nil
}
func (a *Engine) exampleStep(c Example) error {
	if c.Role == "" {
		c.Role = "admin"
	}
	if c.User == 0 {
		c.User = a.config.DefaultUser
	}
	if _, ok := a.config.Policies[c.Role]; c.Role != "admin" && !ok {
		return fmt.Errorf("unknown role")
	}
	if route := a.config.IdentityResource; route != "" && a.state.find(route, c.User) == nil {
		return fmt.Errorf("unknown fixture user")
	}
	who := a.as(Identity{Role: c.Role, User: c.User})
	if c.Report != "" {
		report, err := who.runReport(c.Report, "", c.Role == "admin")
		if err != nil {
			return err
		}
		g := report["collections"].(map[string]*collectionResult)[c.Collection]
		if g == nil || (c.Count == nil && c.Total == nil) {
			return fmt.Errorf("expected a collection with count or total")
		}
		if c.Count != nil && *c.Count != g.Count || c.Total != nil && *c.Total != g.Total {
			return fmt.Errorf("unexpected %s count %d total %.2f", c.Collection, g.Count, g.Total)
		}
		return nil
	}
	if c.Question != "" {
		ans := who.ask(c.Role == "admin", c.Previous, c.Question)
		if c.Status != "" {
			if ans["status"] != c.Status {
				return fmt.Errorf("expected %s, got %v", c.Status, ans["status"])
			}
			if c.IDs == nil {
				return nil
			}
		}
		rows, ok := ans["matches"].([]Row)
		if !ok || c.IDs == nil || c.Field == "" {
			return fmt.Errorf("expected a scoped collection and explicit IDs")
		}
		ids := []int{}
		for _, x := range rows {
			if num(x[c.Field]) < 1 {
				return fmt.Errorf("missing identifier %s", c.Field)
			}
			ids = append(ids, num(x[c.Field]))
		}
		slices.Sort(ids)
		slices.Sort(c.IDs)
		if !slices.Equal(ids, c.IDs) {
			return fmt.Errorf("got IDs %v, expected %v", ids, c.IDs)
		}
		return nil
	}
	if c.Action == "" || c.Resource == "" || c.ID < 1 || len(c.Expect) == 0 {
		return fmt.Errorf("expected an action and record assertions")
	}
	if _, ok := a.config.Actions[c.Action]; !ok {
		return fmt.Errorf("unknown action %q", c.Action)
	}
	before := encode(a.state)
	_, err := who.runAction(c.Action, c.Input, c.Role == "admin")
	if c.Reject {
		if err == nil || string(before) != string(encode(a.state)) {
			return fmt.Errorf("expected rejection with unchanged state")
		}
	} else if err != nil {
		return err
	}
	r := a.resource(c.Resource)
	row := a.state.find(c.Resource, c.ID)
	if r == nil || row == nil {
		return fmt.Errorf("missing target")
	}
	for k, want := range c.Expect {
		f := r.field(k)
		if f == nil || string(encode(row[f.Key])) != string(encode(want)) {
			return fmt.Errorf("unexpected %s on %s #%d", k, c.Resource, c.ID)
		}
	}
	if c.Jobs != nil {
		jobs := []string{}
		for _, j := range a.state.Jobs {
			jobs = append(jobs, j.Action)
		}
		if !slices.Equal(jobs, c.Jobs) {
			return fmt.Errorf("expected jobs %v, got %v", c.Jobs, jobs)
		}
	}
	return nil
}

// Check inactive branches too. Only registered field namespaces are reserved.
func (a *Engine) bindings() error {
	expr := regexp.MustCompile("(?s)\\{\\{.*?\\}\\}")
	for _, pattern := range []string{"workspace/*.html", "components/*.html", "pages/*.html", "pages/*/*.html"} {
		files, _ := filepath.Glob(filepath.Join(a.opt.Dir, pattern))
		for _, file := range files {
			data, e := os.ReadFile(file)
			if e != nil {
				return e
			}
			for _, loc := range expr.FindAllIndex(data, -1) {
				for _, name := range tokenPattern.FindAllString(string(data[loc[0]:loc[1]]), -1) {
					prefix, suffix, ok := strings.Cut(name, "_")
					if !ok || suffix == "" {
						continue
					}
					for _, r := range a.model {
						// A resource or an action can begin like a field, such as
						// bom_lines of a bom, or pay_claim next to a payment.
						_, action := a.config.Actions[name]
						if r.prefix() != prefix || r.field(name) != nil || a.resource(name) != nil || action {
							continue
						}
						best := ""
						common := 0
						for _, f := range r.Fields {
							i := 0
							for i < len(name) && i < len(f.Name) && name[i] == f.Name[i] {
								i++
							}
							if i > common {
								common = i
								best = f.Name
							}
						}
						path, _ := filepath.Rel(a.opt.Dir, file)
						return fmt.Errorf("%s:%d unknown %s binding %s. Check %s", path, 1+strings.Count(string(data[:loc[0]]), "\n"), r.Route, name, best)
					}
				}
			}
		}
	}
	return nil
}
