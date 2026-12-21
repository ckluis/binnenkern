package binnenkern

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
)

type Baseline struct {
	Action, Release                       string
	Through, Samples, Passed, NewFailures int64
}
type assessment struct {
	Baselines   []Baseline
	Definitions map[string]Evaluation
	Gaps        []string
	Runs        []Outcome
	Feedback    map[int]string
	Agents      map[string]Gate
	Groups      []comparison
}
type comparison struct {
	Action, Source, Agent, Model, Harness, Release string
	Attempts, Passed                               int
	CostMicros, DurationMS                         int64
}

func (a *Engine) assessments(ctx context.Context) (assessment, error) {
	out := assessment{Definitions: a.config.Evaluations, Feedback: map[int]string{}, Agents: map[string]Gate{}}
	for _, k := range slices.Sorted(maps.Keys(a.config.Actions)) {
		if len(a.config.Evaluations[k].Criteria) == 0 {
			out.Gaps = append(out.Gaps, k)
		}
	}
	for id, c := range a.state.Checks {
		if c.Example != "" {
			out.Feedback[id] = c.Example
		}
	}
	for _, id := range a.opt.Identities {
		if g := id.Automation; g != nil {
			gate, e := a.gate(ctx, a.db, a.binding(*g))
			if e != nil {
				return out, e
			}
			out.Agents[g.Name] = gate
		}
	}
	runs, e := a.historyOutcomes(ctx)
	if e != nil {
		return out, e
	}
	if a.db != nil {
		ns := a.db.schema
		rows, err := a.db.QueryContext(ctx, `SELECT b.action,b.release,b.through,b.samples,b.passed,(SELECT count(*) FROM `+ns+`eval_regression x JOIN `+ns+`evaluation_run r ON r.id=x.run WHERE r.action=b.action AND x.baseline=b.through AND `+a.retained()+`) FROM `+ns+`eval_baseline b ORDER BY b.action`)
		if err != nil {
			return out, err
		}
		defer rows.Close()
		for rows.Next() {
			var b Baseline
			if err = rows.Scan(&b.Action, &b.Release, &b.Through, &b.Samples, &b.Passed, &b.NewFailures); err != nil {
				return out, err
			}
			out.Baselines = append(out.Baselines, b)
		}
		if err = rows.Err(); err != nil {
			return out, err
		}
	}
	out.Runs = runs
	if a.db == nil {
		out.Runs = slices.Clone(runs)
		slices.Reverse(out.Runs)
	}
	groups := map[comparison]int{}
	for _, r := range out.Runs {
		key := comparison{Action: r.Action, Source: r.Source, Agent: r.Agent, Model: r.Model, Harness: r.Harness, Release: r.Release}
		i, ok := groups[key]
		if !ok {
			i = len(out.Groups)
			groups[key] = i
			out.Groups = append(out.Groups, key)
		}
		g := &out.Groups[i]
		g.Attempts++
		if r.Pass {
			g.Passed++
		}
		g.CostMicros += r.CostMicros
		g.DurationMS += r.DurationMS
	}
	return out, nil
}

type evaluationCommand struct {
	Op, Agent, Scenario, Mode, Receipt, Judge, Action string
	Candidate                                         *Candidate
	Run                                               int64
	Pass                                              *bool
}

func (a *Engine) evaluationHTTP(w http.ResponseWriter, r *http.Request, id Identity) {
	ctx := r.Context()
	if r.Method == "GET" {
		if r.URL.Query().Get("replay") == "1" {
			v, e := a.replays()
			result(w, v, e)
			return
		}
		v, e := a.assessments(ctx)
		if e != nil {
			http.Error(w, "evaluation history unavailable", 503)
			return
		}
		reply(w, v)
		return
	}
	if r.Method != "POST" || a.db == nil || id.Login == "" || id.Role != "admin" || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		result(w, nil, forbidden)
		return
	}
	var in evaluationCommand
	raw, e := io.ReadAll(r.Body)
	if e != nil || strictJSON(raw, &in) != nil {
		result(w, nil, fmt.Errorf("invalid evaluation command"))
		return
	}
	v, e := a.manageEvaluation(ctx, in, id.Login)
	if e != nil && e != missing && e != conflict && e != forbidden {
		e = fmt.Errorf("evaluation refused: verify current mode, scenario coverage and retained evidence")
	}
	result(w, v, e)
}

func (a *Engine) manageEvaluation(ctx context.Context, in evaluationCommand, who string) (any, error) {
	if in.Op == "baseline" {
		d, ok := a.config.Evaluations[in.Action]
		if !ok {
			return nil, missing
		}
		ns := a.db.schema
		var b Baseline
		e := a.db.QueryRowContext(ctx, `INSERT INTO `+ns+`eval_baseline(action,release,through,samples,passed,reviewer)
 SELECT action,release,max(id),count(*),count(*) FILTER(WHERE pass),$3 FROM `+ns+`evaluation_run WHERE action=$1 AND release=$2 AND source='live' AND `+a.retained()+`
 GROUP BY action,release HAVING count(*) >= $4 AND bool_and(pass)
 ON CONFLICT(action) DO UPDATE SET release=excluded.release,through=excluded.through,samples=excluded.samples,passed=excluded.passed,reviewer=excluded.reviewer
 RETURNING action,release,through,samples,passed`, in.Action, a.releaseName(), who, max(1, d.MinSamples)).Scan(&b.Action, &b.Release, &b.Through, &b.Samples, &b.Passed)
		if e != nil {
			return nil, conflict
		}
		return b, nil
	}
	var g Automation
	for _, id := range a.opt.Identities {
		if id.Automation != nil && id.Automation.Name == in.Agent {
			g = *id.Automation
		}
	}
	if g.Name == "" {
		return nil, missing
	}
	key := a.binding(g)
	ns := a.db.schema
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return nil, e
	}
	defer tx.Rollback()
	if e = a.guardVersion(ctx, tx); e != nil {
		return nil, e
	}
	gate, e := a.lockedGate(ctx, tx, key)
	if e != nil {
		return nil, e
	}
	var response any
	switch in.Op {
	case "trial":
		if in.Candidate == nil || !slices.Contains(a.config.Evaluations[g.Action].Scenarios, in.Scenario) {
			return nil, missing
		}
		o, err := a.trial(g.Action, in.Scenario, in.Candidate)
		if err != nil {
			return nil, err
		}
		o.Source = "trial"
		o.identify(g)
		if e = a.saveOutcome(ctx, tx, &o, key); e != nil {
			return nil, e
		}
		response = o
	case "review":
		if in.Pass == nil || in.Judge != "human" && in.Judge != "model" {
			return nil, forbidden
		}
		var rid int64
		e = tx.QueryRowContext(ctx, "INSERT INTO "+ns+"eval_review SELECT id,$3,$4,$5 FROM "+ns+"evaluation_run WHERE binding=$1 AND id=$2 AND "+a.retained()+" RETURNING run", key, in.Run, in.Judge, *in.Pass, who).Scan(&rid)
		if e != nil {
			return nil, conflict
		}
		if !*in.Pass {
			var high int64
			if e = tx.QueryRowContext(ctx, "SELECT coalesce(max(id),0) FROM "+ns+"evaluation_run WHERE binding=$1", key).Scan(&high); e != nil {
				return nil, e
			}
			if e = a.changeGate(ctx, tx, key, "suspended", who, high, 0); e != nil {
				return nil, e
			}
		}
		response = Row{"run": rid, "judge": in.Judge, "pass": *in.Pass}
	case "approve":
		if gate.Mode != "assisted" || len(in.Receipt) != 64 || strings.Trim(in.Receipt, "0123456789abcdef") != "" {
			return nil, forbidden
		}
		if _, e = tx.ExecContext(ctx, "INSERT INTO "+ns+"eval_approval VALUES($1,$2,$3,clock_timestamp()+interval '5 minutes')", key, in.Receipt, who); e != nil {
			return nil, conflict
		}
		response = Row{"approved": true, "seconds": 300}
	case "mode":
		baseline := int64(0)
		switch in.Mode {
		case "observe", "suspended":
			if e = tx.QueryRowContext(ctx, "SELECT coalesce(max(id),0) FROM "+ns+"evaluation_run WHERE binding=$1", key).Scan(&gate.Reset); e != nil {
				return nil, e
			}
		case "shadow":
			if gate.Mode != "observe" {
				return nil, conflict
			}
		case "assisted", "conditional", "autonomous":
			prior := map[string]string{"assisted": "shadow", "conditional": "assisted", "autonomous": "conditional"}
			if gate.Mode != prior[in.Mode] || in.Mode == "conditional" && a.config.Evaluations[g.Action].Scope == "" {
				return nil, conflict
			}
			if baseline, e = a.qualified(ctx, tx, g, gate); e != nil {
				return nil, e
			}
		default:
			return nil, forbidden
		}
		if e = a.changeGate(ctx, tx, key, in.Mode, who, gate.Reset, baseline); e != nil {
			return nil, e
		}
		response = Gate{in.Mode, gate.Reset, baseline}
	default:
		return nil, missing
	}
	if e = tx.Commit(); e != nil {
		return nil, e
	}
	return response, nil
}

func evaluationHelp() Row {
	return Row{"status": "available", "title": "Evaluate business outcomes", "path": "/observe/evaluations", "api": "/api/evaluations", "tools": []string{"evaluations", "replay_evaluations"}, "next": "Inspect gaps and failed criteria. Replay fictional scenarios before publishing. Review agent trials before changing a mode."}
}
