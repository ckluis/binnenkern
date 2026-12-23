package binnenkern

import (
	"context"
	"fmt"

	"strings"
	"time"
)

// Compute diagnostics from existing transaction metadata, without logging
// questions, exporting customer content, or issuing any write.
func (a *Engine) diagnostics() []Row {
	findings := []Row{}
	add := func(kind, target, reason, fix string) {
		findings = append(findings, Row{"kind": kind, "target": target, "reason": reason, "suggestion": fix})
	}
	for _, item := range a.qualityReport() {
		if item["count"].(int) > 0 {
			add("quality", argString(item, "node"), fmt.Sprintf("%s · %v of %v", item["label"], item["count"], item["population"]), argString(item, "remedy"))
		}
	}
	for _, item := range a.state.Feedback {
		if item.Status == "accepted" && item.Reopened > 0 {
			add("reopened", fmt.Sprintf("feedback:%d", item.ID), "Reporter remains blocked.", "Reproduce with the original permissions.")
		}
		if item.Status == "open" {
			add("review", fmt.Sprintf("feedback:%d", item.ID), "Feedback awaits review.", "Review the original request and attach an outcome check.")
		}
	}
	covered, topics := map[string]bool{}, map[string]bool{}
	for _, c := range a.config.Checks {
		covered[c.Tool] = true
	}
	for _, c := range a.state.Checks {
		covered[c.Tool] = true
	}
	for _, topic := range a.config.Topics {
		topics[topic.Tool] = true
	}
	for _, op := range a.describe(true) {
		tool := argString(op, "tool")
		if !covered[tool] {
			add("coverage", tool, "No regression check explicitly expects this tool.", "Review a representative role and question before adding a check.")
		}
		if !topics[tool] {
			add("guidance", tool, "No help topic explicitly links to this operation.", "Add a business question and explain its prerequisites.")
		}
	}
	for role, p := range a.config.Policies {
		for route, queue := range p.Queue {
			if queue.Due == "" {
				continue
			}
			r := a.resource(route)
			late := 0
			for _, x := range a.queued(*r, queue) {
				due := argString(x, r.field(queue.Due).Key)
				if x[r.field(queue.Field).Key] == queue.Value && due != "" && due < a.day(0) && !a.held(route, x) {
					late++
				}
			}
			if late > 0 {
				add("assignment", role+"/"+route, fmt.Sprintf("%d assignments overdue for acceptance.", late), "Review the queue and reassign overdue work.")
			}
		}
	}
	for _, job := range a.state.Jobs {
		target := fmt.Sprintf("%s #%d", job.Action, job.ID)
		if job.Status == "failed" {
			add("execution", target, "Timer exhausted retries or failed validation.", "Inspect the run and current eligibility before intervening.")
		}
		if job.Status == "pending" && time.Since(job.Due) > time.Minute {
			add("execution", target, "Timer is over one minute late.", "Check worker availability and database access.")
		}
	}
	for _, run := range a.state.Runs {
		if (run.Status == "waiting" || run.Status == "approval") && time.Since(run.Updated) > 7*24*time.Hour {
			add("waiting", fmt.Sprintf("%s #%d", run.Name, run.ID), "No continuation for seven days.", "Verify the expected signal or approver.")
		}
	}
	for _, r := range a.catalog(true) {
		for _, f := range r.Fields {

			if f.Type == "number" && f.Unit == "" && f.CurrencyField == "" && f.Rate == "" {
				add("semantics", f.Name, "No unit declared for this numeric field.", "Confirm whether a unit or currency would clarify the value.")
			}
		}
	}
	return findings
}
func (a *Engine) suggestedCheck(item Feedback) (Check, bool) {
	if a.root != nil && a.policy == nil {
		return a.root.suggestedCheck(item)
	}
	if item.Level == "workflow" && item.Target == "unlisted" && item.ID > 0 && a.db != nil && a.policy == nil && !a.opt.DisableObservation {
		// Limit the suggestion to an operation the reporter attempted before reporting.
		ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		defer cancel()
		ns := a.db.schema
		var op string
		err := a.db.QueryRowContext(ctx, `SELECT e.operation FROM `+ns+`obs_event f JOIN `+ns+`obs_event e ON f.session_key=e.session_key
 WHERE f.feedback=$1 AND f.expires>now() AND e.expires>now() AND e.recorded BETWEEN f.recorded-interval '5 minutes' AND f.recorded
 AND e.body->>'Outcome' IN ('conflict','rejected','quota_exhausted','internal','tool_error')
 AND (e.operation LIKE 'action:%' OR e.operation LIKE 'report:%') ORDER BY e.recorded DESC LIMIT 1`, item.ID).Scan(&op)
		if err == nil && a.definition(op) != nil {
			item.Level, item.Target, _ = strings.Cut(op, ":")
		}
	}
	user := 0
	role := "admin"
	if item.Reporter != "" {
		role = ""
		for _, id := range a.signins() {
			if id.Login == item.Reporter {
				user = id.User
				role = id.Role
			}
		}
	}
	check := Check{User: user, Role: role, Question: strings.ReplaceAll(item.Target, "_", " "), Expect: "available"}
	switch item.Level {
	case "workflow":
		if a.opt.StrictText || item.Target != "unlisted" || item.Page != "/help" {
			return Check{}, false
		}
		check.Question = a.scrub(item.Message)
		if strings.Contains(check.Question, "[redacted]") {
			return Check{}, false
		}
	case "field":
		check.Field = item.Target
		check.Shape = "fields"
		check.Question = item.Target
	case "action":
		check.Tool = "act_" + item.Target
		check.Shape = "input"
	case "report":
		check.Tool = "report_" + item.Target
	default:
		return Check{}, false
	}
	if item.Alias != "" {
		check.Question = item.Alias
	}
	return check, a.validCheck(check)
}
func (a *Engine) aliasChecks() []CheckResult {
	out := []CheckResult{}
	for _, item := range a.state.Feedback {
		if item.Status != "accepted" || item.Alias == "" {
			continue
		}
		c, ok := a.suggestedCheck(item)
		if !ok {
			continue
		}
		v := a.replay(fmt.Sprintf("Accepted alias #%d", item.ID), c)
		out = append(out, v)
	}
	return out
}
