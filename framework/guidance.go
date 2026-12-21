package binnenkern

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

func normalize(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
}
func termMatch(text, query string) bool {
	term := normalize(query)
	return query == "" || term != "" && strings.Contains(" "+normalize(text)+" ", " "+term+" ")
}
func (a *Engine) topics(query string) []Topic {
	out := []Topic{}
	for _, t := range a.config.Topics {
		if t.Tool != "" {
			name, action := strings.CutPrefix(t.Tool, "act_")
			if !action {
				name = strings.TrimPrefix(t.Tool, "report_")
			}
			if !a.permits(name, action, a.policy == nil) {
				continue
			}
		}
		if a.policy != nil {
			if t.Tool == "" && t.Resource == "" && !t.Clarify {
				continue
			}
			t.Link = "/work"
			if t.Resource != "" {
				if a.resource(t.Resource) == nil {
					continue
				}
				safe := true
				for _, rule := range a.config.Views[t.Resource][t.Scope] {
					if a.resource(t.Resource).field(rule.Field) == nil {
						safe = false
					}
				}
				if !safe {
					continue
				}
				t.Link = a.reportLink(t.Resource, url.Values{"scope": {t.Scope}})
			}
			if t.ScopedAnswer != "" {
				t.Answer = t.ScopedAnswer
			}
			fields := []string{}
			for _, key := range t.Fields {
				for _, r := range a.model {
					if r.field(key) != nil {
						fields = append(fields, key)
					}
				}
			}
			t.Fields = fields
		}
		tr := a.translation(t.Tool)
		if tr.Label != "" {
			t.Title = tr.Label
		}
		if tr.Answer != "" && a.policy == nil {
			t.Answer = tr.Answer
		}
		if tr.ScopedAnswer != "" && a.policy != nil {
			t.Answer = tr.ScopedAnswer
		}
		t.Terms = append(slices.Clone(t.Terms), tr.Terms...)
		hit := termMatch(t.Title, query)
		for _, term := range t.Terms {
			if termMatch(query, term) || termMatch(query, term+"s") || termMatch(query, term+"ing") {
				hit = true
				break
			}
		}
		if hit {
			out = append(out, t)
		}
	}
	if query == "" {
		return out
	}
	// A qualified outcome takes precedence over the question it answers.
	// Resolve through the same declared choices used by conversational follow-ups.
	for _, t := range out {
		if !t.Clarify {
			continue
		}
		selected := ""
		for choice, term := range t.Choices {
			if termMatch(query, choice) {
				if selected != "" {
					return []Topic{t}
				}
				selected = term
			}
		}
		if selected == "" {
			return []Topic{t}
		}
		for _, candidate := range a.topics("") {
			if candidate.Clarify {
				continue
			}
			for _, word := range candidate.Terms {
				if normalize(word) == normalize(selected) {
					return []Topic{candidate}
				}
			}
		}
		return []Topic{t}
	}
	for _, t := range out {
		for _, term := range t.Terms {
			if normalize(query) == normalize(term) {
				return []Topic{t}
			}
		}
	}
	// A narrower view of the same operation supersedes a broader one.
	return slices.DeleteFunc(slices.Clone(out), func(t Topic) bool {
		if t.Scope == "" {
			return false
		}
		rules := a.config.Views[t.Resource][t.Scope]
		for _, other := range out {
			if other.Tool != t.Tool || t.Resource != other.Resource {
				continue
			}
			narrower := a.config.Views[other.Resource][other.Scope]
			if len(narrower) > len(rules) && containsRules(narrower, rules) {
				return true
			}
		}
		return false
	})
}
func containsRules(all, required []Condition) bool {
	for _, rule := range required {
		if !slices.ContainsFunc(all, func(c Condition) bool {
			return c.Field == rule.Field && c.Op == rule.Op && slices.Equal(c.Values, rule.Values)
		}) {
			return false
		}
	}
	return true
}

// Continue only an explicitly declared choice. Never infer a write from prose.
func (a *Engine) followUp(previous, query string) Row {
	if previous != "" && len(previous) <= 512 {
		topics := a.topics(previous)
		if len(topics) == 1 && topics[0].Clarify {
			if term := topics[0].Choices[normalize(query)]; term != "" {
				query = term
			}
		}
	}
	answer := a.objective(query)
	if answer["unanswered"] == true {
		answer["next"] = "Review the draft, remove personal information and submit feedback. Track it in My feedback."
		related := []string{}
		for _, r := range a.catalog(a.policy == nil) {
			if termMatch(query, r.Route) || termMatch(query, strings.TrimSuffix(r.Route, "s")) {
				related = append(related, r.Route)
			}
		}
		answer["related"] = related
	} else if answer["ambiguous"] == true {
		answer["next"] = "Choose one outcome and pass the original question as previous."
	}
	return answer
}
func (a *Engine) objective(query string) Row {
	query = a.scrub(query)
	q := strings.TrimSpace(query)
	topics := a.topics(q)
	editor := a.policy == nil
	ops := a.searchOperations(editor, q)
	// An explicit topic binding takes priority over incidental description matches.
	if len(topics) == 1 && topics[0].Tool != "" {
		ops = slices.DeleteFunc(ops, func(op Row) bool { return op["tool"] != topics[0].Tool })
	}
	fields := a.fields(editor, q)
	result := Row{"operations": ops, "topics": topics, "fields": fields}
	if q != "" && len(topics) == 1 && topics[0].Resource != "" {
		t := topics[0]
		v := view{a: a, cache: map[string][]Row{}}
		all := v.rows(t.Resource)
		coverage := Row{}
		for _, key := range t.Coverage {
			if a.resource(t.Resource).field(key) != nil {
				coverage[key] = len(filterRows(all, key, "eq", nil))
			}
		}
		matches := []Row{}
		records := []Row{}
		for _, x := range v.scope(all, t.Resource, t.Scope) {
			if id := x[a.resource(t.Resource).prefix()+"_id"]; id != nil && len(records) < 5 {
				records = append(records, Row{"resource": t.Resource, "id": id})
			}
			item := Row{}
			for _, key := range t.ResultFields {
				if a.resource(t.Resource).field(key) != nil {
					item[key] = x[key]
				}
			}
			matches = append(matches, item)
		}
		names := []string{}
		for _, match := range matches {
			if name, ok := match[a.resource(t.Resource).prefix()+"_name"].(string); ok && len(names) < 8 {
				names = append(names, name)
			}
		}
		result["preview"] = names
		result["records"] = records
		result["matches"] = matches
		result["count"] = len(matches)
		result["missingCounts"] = coverage
		result["asOf"] = a.day(0)
	}
	if q != "" && len(topics) == 1 && topics[0].Collection != "" {
		t := topics[0]
		name := strings.TrimPrefix(t.Tool, "report_")
		report, err := a.runReport(name, "", editor)
		if err != nil {
			result["unavailable"] = true
		} else {
			c := a.config.Reports[name].Collections[t.Collection]
			result["measure"] = a.resource(c.Resource).field(c.Sum).Label
			collection := report["collections"].(map[string]*collectionResult)[t.Collection]
			result["groups"] = collection.Groups[t.Group]
			result["total"] = collection.Total
			if c.Weight != "" {
				result["weighted"] = collection.Weighted
			}
			result["asOf"] = report["asOf"]
		}
	}
	if q != "" && len(topics) == 1 && topics[0].Metric != "" {
		t := topics[0]
		report, err := a.runReport(strings.TrimPrefix(t.Tool, "report_"), "", editor)
		if err != nil {
			result["unavailable"] = true
		} else {
			result["metric"] = report["metricDetails"].(Row)[t.Metric]
		}
	}
	if len(topics) == 1 && topics[0].Clarify {
		result["ambiguous"] = true
		result["operations"] = []Row{}
		result["explanation"] = topics[0].Answer
		result["choices"] = topics[0].Choices
	}
	if len(topics) > 1 {
		result["operations"] = []Row{}
		result["ambiguous"] = true
	}
	if q != "" && len(topics) == 0 && len(ops) == 0 && len(fields) == 0 {
		result["unanswered"] = true
		result["suggestion"] = Row{"level": "workflow", "target": "unlisted", "message": q}
	}
	return a.guidanceStatus(q, result)
}

func (a *Engine) retryQuestion(id int) string {
	for _, item := range a.visibleFeedback() {
		if item.ID == id && item.Page == "/help" && item.Target == "unlisted" {
			return a.scrub(item.Message)
		}
	}
	return ""
}

func (a *Engine) visibleFeedback() []Feedback {
	if a.policy == nil {
		return a.state.Feedback
	}
	out := []Feedback{}
	for _, item := range a.root.state.Feedback {
		if item.Reporter == a.actor.Login && item.Reporter != "" {
			out = append(out, item)
		}
	}
	return out
}

//go:embed guide.css
var guideStyle string

//go:embed guidance.html
var guidanceHTML string
var guide = template.Must(template.New("guide").Funcs(template.FuncMap{"human": humanName, "pretty": func(x any) string { b, _ := json.MarshalIndent(x, "", "  "); return string(b) }}).Parse(guidanceHTML))

func renderGuide(w http.ResponseWriter, name string, data Row) {
	var b bytes.Buffer
	if err := guide.ExecuteTemplate(&b, name, data); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(b.Bytes())
}

func (a *Engine) feedbackHTTP(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path == "/feedback/targets" && r.Method == "GET" {
		reply(w, a.feedbackTargets())
		return true
	}
	if r.URL.Path != "/feedback" {
		return false
	}
	switch r.Method {
	case "GET":
		items := a.visibleFeedback()
		if !strings.Contains(r.Header.Get("Accept"), "text/html") {
			reply(w, items)
			return true
		}
		q := r.URL.Query()
		level, status := q.Get("level"), q.Get("status")
		targets := a.feedbackTargets()
		filtered := []Feedback{}
		for i := len(items) - 1; i >= 0; i-- {
			item := items[i]
			if (level == "" || item.Level == level) && (status == "" || item.Status == status) {
				filtered = append(filtered, item)
			}
		}
		subject := q.Get("subject")
		kind, target, _ := strings.Cut(subject, ":")
		if targets[kind][target] == "" {
			subject = "workflow:unlisted"
		}
		drafts := map[int]Check{}
		if a.policy == nil {
			for _, item := range filtered {
				if item.Alias == "" && item.Status == "open" {
					if c, ok := a.suggestedCheck(item); ok {
						drafts[item.ID] = c
					}
				}
			}
		}
		renderGuide(w, "feedback", Row{"Login": a.actor.Login, "Examples": a.exampleNames(), "Drafts": drafts, "Name": a.config.Name, "Items": filtered, "Roles": a.config.Policies, "Checks": a.state.Checks, "Admin": a.policy == nil, "Targets": targets, "Subject": subject, "Level": level, "Status": status})
	case "POST":
		var input Row
		var err error
		form := strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded")
		if form {
			if r.ParseForm() != nil {
				http.Error(w, "Invalid form", 400)
				return true
			}
			input = Row{}
			for k, v := range r.PostForm {
				if len(v) != 1 {
					http.Error(w, "Duplicate input", 422)
					return true
				}
				input[k] = v[0]
			}
			for _, key := range []string{"id", "retest", "review"} {
				if raw, ok := input[key]; ok {
					id, e := strconv.Atoi(raw.(string))
					if e != nil {
						err = fmt.Errorf("invalid review ID")
					}
					input[key] = float64(id)
				}
			}
		} else {
			input, err = parse(r)
		}
		if err != nil {
			result(w, nil, err)
			return true
		}
		item, err := a.feedback(input)
		if err == nil && form && !strings.Contains(r.Header.Get("Accept"), "application/json") {
			http.Redirect(w, r, fmt.Sprintf("/feedback#item-%d", item.ID), 303)
		} else {
			result(w, item, err)
		}
	default:
		w.WriteHeader(405)
	}
	return true
}
