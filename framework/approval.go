package binnenkern

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Approval is a continuation of one particular run and step, never a general
// record permission. The initiator cannot approve their own request.
func (a *Engine) approvalList() []Row {
	root := a
	if a.root != nil {
		root = a.root
	}
	rows := []Row{}
	for _, run := range root.state.Runs {
		if run.Status != "approval" || run.Waiting != a.actor.Role || run.Actor == a.actor.User {
			continue
		}
		x := a.state.find(run.Resource, run.Record)
		if x == nil {
			continue
		}
		title := fmt.Sprintf("%s #%d", run.Resource, run.Record)
		r := a.resource(run.Resource)
		if f := r.field(r.prefix() + "_name"); f != nil && !f.protected() {
			title = argString(x, f.Key)
		}
		rows = append(rows, Row{"run": run.ID, "step": run.Next, "resource": run.Resource, "record": run.Record, "title": title, "workflow": run.Name, "version": x["version"]})
	}
	return rows
}
func (a *Engine) decide(in Row) error {
	root := a
	if a.root != nil {
		root = a.root
	}
	id := num(in["run"])
	if id <= 0 || id > len(root.state.Runs) || in["run"] != float64(id) {
		return missing
	}
	state := root.state.clone()
	run := state.Runs[id-1]
	if run.Status != "approval" || run.Waiting != a.actor.Role || run.Actor == a.actor.User {
		return forbidden
	}
	x := a.state.find(run.Resource, run.Record)
	if x == nil {
		return missing
	}
	if x["version"] != in["version"] || in["step"] != float64(run.Next) || run.Definition != root.digest(root.config.Workflows[run.Name]) {
		return conflict
	}
	decision := argString(in, "decision")
	if decision != "approve" && decision != "reject" {
		return fmt.Errorf("choose approve or reject")
	}
	now := time.Now().UTC()
	detail := fmt.Sprintf("%s · run %d step %d · user %d", decision, id, run.Next, a.actor.User)
	run.History = append(run.History, detail)
	run.Updated = now
	run.Waiting = ""
	state.event(*root.resource(run.Resource), run.Record, detail, "approval")
	if decision == "approve" {
		if err := a.writer().advance(&state, &run, now); err != nil {
			return err
		}
	} else {
		run.Status = "rejected"
	}
	state.Runs[id-1] = run
	return root.commit(state)
}
func (a *Engine) approvalHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if r.URL.Path != "/api/approvals" && r.URL.Path != "/approvals" {
		return false
	}
	if !editor && a.policy == nil {
		result(w, nil, forbidden)
		return true
	}
	if r.Method == "GET" {
		if r.URL.Path == "/approvals" {
			renderGuide(w, "approvals", Row{"Name": a.config.Name, "Items": a.approvalList()})
		} else {
			reply(w, a.approvalList())
		}
		return true
	}
	if r.Method != "POST" {
		http.Error(w, "method not allowed", 405)
		return true
	}
	if r.URL.Path == "/approvals" && strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		if r.ParseForm() != nil {
			http.Error(w, "invalid form", 400)
			return true
		}
		v := Row{"decision": r.PostForm.Get("decision")}
		for _, key := range []string{"run", "step", "version"} {
			v[key] = float64(parseID(r.PostForm.Get(key)))
		}
		if e := a.decide(v); e != nil {
			result(w, nil, e)
		} else {
			http.Redirect(w, r, "/approvals", 303)
		}
		return true
	}
	v, e := parse(r)
	if e == nil {
		e = a.decide(v)
	}
	result(w, Row{"saved": true}, e)
	return true
}
