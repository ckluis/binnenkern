package binnenkern

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"
)

// Only these explicitly published explanations may disclose a limitation.
// Arbitrary denied tool names remain indistinguishable from unknown names.
type Notice struct {
	Terms             []string
	Tool, Explanation string
}

func (a *Engine) guidanceStatus(q string, result Row) Row {
	status := "available"
	switch {
	case result["unavailable"] == true:
		status = "unavailable"
	case result["ambiguous"] == true:
		status = "ambiguous"
	case result["unanswered"] == true:
		status = "unknown"
	}
	for _, notice := range a.config.Notices {
		if !slices.ContainsFunc(notice.Terms, func(t string) bool { return termMatch(q, t) }) {
			continue
		}
		reason := "unsupported"
		if notice.Tool != "" {
			if slices.ContainsFunc(a.describe(a.policy == nil), func(x Row) bool { return x["tool"] == notice.Tool }) {
				continue
			}
			reason = "restricted"
		}
		return Row{"status": reason, "explanation": notice.Explanation, "unanswered": true, "topics": []Topic{}, "operations": []Row{}, "fields": []Field{}, "suggestion": Row{"level": "workflow", "target": "unlisted", "message": q}}
	}
	result["status"] = status
	return result
}

type Check struct {
	User   int    `json:"user,omitempty"`
	Forbid string `json:"forbid,omitempty"`
	Topic  string `json:"topic,omitempty"`

	Example  string `json:"example,omitempty"`
	Field    string `json:"field,omitempty"`
	Question string `json:"question"`
	Role     string `json:"role"`
	Expect   string `json:"expect"`
	Tool     string `json:"tool,omitempty"`
	Shape    string `json:"shape,omitempty"`
}
type CheckResult struct {
	Name   string `json:"name"`
	Check  Check  `json:"check"`
	Pass   bool   `json:"pass"`
	Actual string `json:"actual"`
}

func (a *Engine) validCheck(c Check) bool {
	_, role := a.config.Policies[c.Role]
	if (c.Role != "admin" && !role) || strings.TrimSpace(c.Question) == "" || utf8.RuneCountInString(c.Question) > 300 {
		return false
	}
	return c.User >= 0 && (c.Forbid == "" || ident.MatchString(c.Forbid) && c.Forbid != c.Tool) && slices.Contains([]string{"blocked", "unavailable", "available", "unknown", "restricted", "unsupported", "ambiguous"}, c.Expect) &&
		(c.Tool == "" || ident.MatchString(c.Tool)) && slices.Contains([]string{"", "matches", "groups", "metric", "weighted", "fields", "input"}, c.Shape)
}
func (a *Engine) replay(name string, c Check) CheckResult {
	return a.replayFor(name, c, "")
}
func (a *Engine) replayFor(name string, c Check, reporter string) CheckResult {
	out := CheckResult{Name: name, Check: c, Actual: "invalid role or expectation"}
	if !a.validCheck(c) {
		return out
	}
	root := a
	if a.root != nil {
		root = a.root
	}
	user := c.User
	if user == 0 {
		user = a.config.DefaultUser
	}
	identity := Identity{Role: c.Role, User: user}
	if reporter != "" && c.User > 0 {
		found := false
		for _, person := range root.signins() {
			if person.Login == reporter && person.Role == c.Role && person.User == c.User {
				identity = person
				found = true
				break
			}
		}
		if !found {
			out.Actual = "reporter scope changed"
			return out
		}
	}
	who := root.as(identity)
	answer := who.ask(c.Role == "admin", "", c.Question)
	out.Actual = fmt.Sprint(answer["status"])
	if out.Actual != c.Expect {
		return out
	}
	ops, _ := answer["operations"].([]Row)
	record, _ := answer["record"].(Row)
	actions, _ := record["actions"].([]Row)
	denied := func(row Row) bool { return row["tool"] == c.Forbid }
	if c.Forbid != "" && (slices.ContainsFunc(ops, denied) || slices.ContainsFunc(actions, denied)) {
		out.Actual += " · forbidden " + c.Forbid
		return out
	}
	if c.Topic != "" {
		topics, _ := answer["topics"].([]Topic)
		if len(topics) != 1 || topics[0].Title != c.Topic {
			out.Actual += " · expected only " + c.Topic
			return out
		}
	}
	if c.Tool != "" && !slices.ContainsFunc(ops, func(row Row) bool { return row["tool"] == c.Tool }) {
		out.Actual += " · missing " + c.Tool
		return out
	}
	ok := true
	switch c.Shape {
	case "fields":
		fields, _ := answer["fields"].([]Field)
		ok = slices.ContainsFunc(fields, func(f Field) bool { return c.Field == "" || f.Name == c.Field })
	case "input":
		ok = slices.ContainsFunc(ops, func(row Row) bool {
			return row["kind"] == "action" && (c.Tool == "" || row["tool"] == c.Tool) && row["input"] != nil
		})
	case "matches":
		_, ok = answer["matches"].([]Row)
	case "groups":
		_, ok = answer["groups"].([]*bucket)
	case "weighted":
		_, ok = answer["weighted"].(float64)
	case "metric":
		metric, valid := answer["metric"].(Row)
		_, value := metric["value"]
		ok = valid && value && metric["definition"] != nil
	}
	if !ok {
		out.Actual += " · missing " + c.Shape
	}
	if c.Example != "" {
		if err := a.reviewExample(c); err != nil {
			out.Actual += " · " + err.Error()
			return out
		}
	}
	out.Pass = ok
	return out
}
func (a *Engine) checks() []CheckResult {
	out := a.aliasChecks()
	for name, c := range a.config.Checks {
		out = append(out, a.replay(name, c))
	}
	for id, c := range a.state.Checks {
		reporter := ""
		if id > 0 && id <= len(a.state.Feedback) {
			reporter = a.state.Feedback[id-1].Reporter
		}
		out = append(out, a.replayFor(fmt.Sprintf("Feedback #%d", id), c, reporter))
	}
	slices.SortFunc(out, func(x, y CheckResult) int { return strings.Compare(x.Name, y.Name) })
	return out
}

// TopicChecks exercises every published phrase with the permissions of each role.
// Run explicitly at release time, outside the request and transaction paths.
func (a *Engine) TopicChecks() []CheckResult {
	defer a.lock()()
	return a.topicChecks()
}
func (a *Engine) topicChecks() []CheckResult {
	var out []CheckResult
	roles := []string{"admin"}
	for role := range a.config.Policies {
		roles = append(roles, role)
	}
	slices.Sort(roles)
	for _, role := range roles {
		who := a.as(Identity{Role: role, User: a.config.DefaultUser})
		start := len(out)
		n := 0
		for _, topic := range who.topics("") {
			for _, term := range topic.Terms {
				n++
				res := who.ask(role == "admin", "", term)
				got, _ := res["topics"].([]Topic)
				want := "available"
				if topic.Clarify {
					want = "ambiguous"
				}
				ops, _ := res["operations"].([]Row)
				ok := len(got) == 1 && got[0].Title == topic.Title && res["status"] == want
				if topic.Tool != "" {
					ok = ok && len(ops) == 1 && ops[0]["tool"] == topic.Tool
				}
				if topic.Clarify {
					ok = ok && len(ops) == 0
				}
				if !ok {
					out = append(out, CheckResult{Name: role + " · " + topic.Title, Actual: fmt.Sprintf("%q returned %v with %d topics and %d operations", term, res["status"], len(got), len(ops))})
				}
			}
		}
		out = append(out, CheckResult{Name: role + " vocabulary", Pass: len(out) == start, Actual: fmt.Sprintf("%d phrases exercised", n)})
	}
	return out
}
func (a *Engine) Checks() []CheckResult { defer a.lock()(); return a.checks() }
func (a *Engine) flows() Row {
	return Row{"definitions": a.config.Workflows, "runs": a.state.Runs, "jobs": a.state.Jobs}
}
func (a *Engine) reviewHTTP(w http.ResponseWriter, r *http.Request) bool {
	switch r.Method + " " + r.URL.Path {
	case "GET /api/diagnostics":
		reply(w, a.diagnostics())
	case "GET /api/workflows":
		reply(w, a.flows())
	case "GET /api/checks":
		if r.URL.Query().Get("topics") == "1" {
			reply(w, a.topicChecks())
			return true
		}
		reply(w, a.checks())
	case "GET /review":
		renderGuide(w, "review", Row{"Name": a.config.Name, "Improvements": a.improvements(), "Diagnostics": a.diagnostics(), "Checks": a.checks(), "Flows": a.config.Workflows, "Runs": a.state.Runs, "Jobs": a.state.Jobs})
	default:
		return false
	}
	return true
}

// Inspect the projected record first. Never enumerate hidden actions or
// distinguish a hidden record from a missing one.
func (a *Engine) capabilities(route string, id int, editor bool) (Row, error) {
	r := a.resource(route)
	if r == nil || id < 1 {
		return nil, missing
	}
	x := a.state.find(route, id)
	if x == nil {
		return nil, missing
	}
	actions := []Row{}
	for _, op := range a.describe(editor) {
		if op["kind"] != "action" || op["resource"] != route {
			continue
		}
		d := a.config.Actions[op["name"].(string)]
		op["status"] = "available"
		if !a.eligible(d, x) {
			op["status"] = "blocked"
			op["reason"] = a.refusalOf(d, x)
			row := r.project(x, false)
			unmet := Row{}
			for k, required := range d.Require {
				if row[k] != required {
					unmet[k] = Row{"current": row[k], "required": required}
				}
			}
			if len(unmet) > 0 {
				op["unmet"] = unmet
			}
		}
		if changes := a.declaredChanges(r, x, d, nil); len(changes) > 0 {
			op["changes"] = changes
		}
		offered := Row{}
		for _, k := range d.Inputs {
			if list, limited := a.chosen(d, k, x); limited {
				options := []Row{}
				for _, row := range list[:min(len(list), 50)] {
					options = append(options, Row{"id": row["id"], "title": a.recordTitle(*a.resource(a.input(d, k).Ref), row)})
				}
				offered[k] = options
			}
		}
		if len(offered) > 0 {
			op["options"] = offered
		}
		signal := d.signal(op["name"].(string))
		var follow []string
		for _, flow := range a.config.Workflows {
			if flow.Resource != route {
				continue
			}
			if flow.On != "" && flow.On != signal || flow.On == "" && (d.Set[flow.Field] == nil || d.Set[flow.Field] != flow.Equals) {
				continue
			}
			for _, step := range flow.Steps {
				switch {
				case step.Emit != "":
					follow = append(follow, "May add an activity entry")
				case step.After > 0 && a.permits(step.Action, true, editor):
					follow = append(follow, fmt.Sprintf("Schedule %s after %d seconds if eligible", step.Action, step.After))
				case step.WaitFor != "" && a.permits(step.WaitFor, true, editor):
					follow = append(follow, "Wait for "+step.WaitFor)
				case step.After > 0 || step.WaitFor != "":
					follow = append(follow, "A follow-up may run when eligible")
				case step.Do != "" && a.permits(step.Do, true, editor):
					follow = append(follow, "Also runs "+step.Do+" if eligible")
				case step.Do != "":
					follow = append(follow, "A follow-up may run when eligible")
				case step.Add != nil && a.resource(step.Add.Into) != nil:
					follow = append(follow, "May add "+step.Add.Into)
				case step.Create != nil && a.resource(step.Create.Create) != nil:
					follow = append(follow, "May create "+step.Create.Create)
				}
			}
		}
		if len(follow) > 0 {
			slices.Sort(follow)
			op["workflowEffects"] = follow
		}
		if why := a.unavailable(op["name"].(string), x, editor); why != "" {
			op["status"] = "blocked"
			op["reason"] = why
		}
		actions = append(actions, op)
	}
	access := "administrator"
	if a.policy != nil {
		access = "shared"
		if a.policy.Near[route].Field != "" {
			access = "about the caller or their team"
		}
		if f := r.field(a.policy.Owner[route]); f != nil {
			switch {
			case num(x[f.Key]) == a.actor.User:
				access = "owner"
			case slices.Contains(a.actor.Team, num(x[f.Key])):
				access = "team"
			case slices.Contains(a.actor.Grants[route], num(x["id"])):
				access = "explicit grant"
			default:
				access = "about the caller or their team"
			}
		}
	}
	if a.policy != nil {
		if queue, ok := a.policy.Queue[route]; ok && x[r.field(queue.Field).Key] == queue.Value {
			access = "assigned queue"
			if x[r.field(queue.Assignee).Key] == nil {
				access = "shared queue"
			}
		}
	}
	return Row{"highlights": a.highlights(*r, x), "onHold": a.held(route, x), "resource": route, "id": id, "title": a.recordTitle(*r, x), "version": x["version"], "actions": actions, "access": access}, nil
}
