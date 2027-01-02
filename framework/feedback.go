package binnenkern

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

type targets map[string]map[string]string

// Discover the same files that the HTML adapter renders. Never accept arbitrary URLs.
func (a *Engine) feedbackTargets() targets {
	t := targets{"field": {}, "component": {}, "page": {}, "workflow": {}}
	t["report"] = map[string]string{}
	t["action"] = map[string]string{}
	for _, op := range a.describe(a.policy == nil) {
		t[op["kind"].(string)][op["name"].(string)] = strings.ReplaceAll(op["name"].(string), "_", " ")
	}
	t["page"]["/help"] = "Help"
	t["page"]["/feedback"] = "Feedback"
	t["workflow"]["unlisted"] = "Suggest a new workflow"
	for _, r := range a.model {
		for _, f := range r.Fields {
			t["field"][f.Name] = r.plural() + " · " + f.Label
		}
	}
	if a.policy != nil {
		t["page"]["/work"] = "My workspace"
		return t
	}
	for k, v := range a.config.FeedbackWorkflows {
		t["workflow"][k] = v
	}
	components, _ := os.ReadDir(filepath.Join(a.opt.Dir, "components"))
	for _, file := range components {
		name := strings.TrimSuffix(file.Name(), ".html")
		if file.IsDir() || name == file.Name() || !strings.Contains(name, "-") {
			continue
		}
		text := a.config.ComponentLabels[name]
		if text == "" {
			text = a.word(strings.ReplaceAll(name, "-", " "))
		}
		t["component"][name] = text
	}
	root := filepath.Join(a.opt.Dir, "pages")
	pages, _ := os.ReadDir(root)
	for _, f := range pages {
		name := strings.TrimSuffix(f.Name(), ".html")
		if !ident.MatchString(name) || name == troublePage {
			continue
		}
		if f.IsDir() {
			for file, suffix := range map[string]string{"index.html": "", "[id].html": "/:id"} {
				if _, e := os.Stat(filepath.Join(root, name, file)); e == nil {
					t["page"]["/"+name+suffix] = "/" + name + suffix
				}
			}
		} else if name != f.Name() {
			t["page"]["/"+name] = "/" + name
		}
	}
	return t
}

// feedbackNear lists what somebody on one page can write about. A whole application has thousands of
// subjects, too many to choose from and too many to send along with every page.
func (v *view) feedbackNear(about ...string) targets {
	all := v.a.feedbackTargets()
	near := targets{"workflow": all["workflow"]}
	add := func(level, name string) {
		if text := all[level][name]; text != "" {
			if near[level] == nil {
				near[level] = map[string]string{}
			}
			near[level][name] = text
		}
	}
	for _, name := range about {
		if strings.HasPrefix(name, "/") {
			add("page", name)
		} else if r := v.a.resource(name); r != nil {
			for _, f := range r.Fields {
				add("field", f.Name)
			}
			for key, action := range v.a.config.Actions {
				if action.Resource == r.Route {
					add("action", key)
				}
			}
		}
	}
	return near
}

func feedbackSchema() Row {
	text := Row{"type": "string"}
	positive := Row{"type": "integer", "minimum": 1}
	s := schema(Row{"retest": positive, "review": positive, "outcome": Row{"type": "string", "enum": []string{"fixed", "still_blocked"}}, "level": Row{"type": "string", "enum": []string{"field", "component", "page", "workflow", "report", "action"}}, "target": text, "field": text, "page": text, "message": Row{"type": "string", "maxLength": 2000, "minLength": 1}, "alias": Row{"type": "string", "maxLength": 80}})
	s["oneOf"] = []Row{{"required": []string{"message"}, "anyOf": []Row{{"required": []string{"field"}}, {"required": []string{"level", "target"}}}, "not": Row{"anyOf": []Row{{"required": []string{"retest"}}, {"required": []string{"review"}}, {"required": []string{"outcome"}}}}}, {"required": []string{"retest", "review", "outcome"}, "maxProperties": 3}}
	return s
}
func decisionSchema() Row {
	return schema(Row{"id": Row{"type": "integer"}, "status": Row{"enum": []string{"accepted", "rejected", "resolved"}}, "question": Row{"type": "string", "maxLength": 300}, "role": Row{"type": "string"}, "expect": Row{"type": "string"}, "forbid": Row{"type": "string"}, "topic": Row{"type": "string"}, "tool": Row{"type": "string"}, "shape": Row{"type": "string"}, "example": Row{"type": "string", "maxLength": 120}, "resolution": Row{"type": "string", "maxLength": 1000}, "level": Row{"type": "string"}, "target": Row{"type": "string"}}, "id", "status")
}
func (a *Engine) feedback(input Row) (Feedback, error) {
	root := a
	if a.root != nil {
		root = a.root
	}
	if raw, ok := input["retest"]; ok {
		id, iok := raw.(float64)
		round, rok := input["review"].(float64)
		outcome := argString(input, "outcome")
		if len(input) != 3 || !iok || !rok || id < 1 || id != float64(num(id)) || round < 1 || round != float64(num(round)) || outcome != "fixed" && outcome != "still_blocked" {
			return Feedback{}, fmt.Errorf("invalid retest")
		}
		if a.actor.Login == "" || id > float64(len(root.state.Feedback)) || root.state.Feedback[num(id)-1].Reporter != a.actor.Login {
			return Feedback{}, missing
		}
		s := root.state.clone()
		item := &s.Feedback[num(id)-1]
		if item.Status != "resolved" || item.Verified || item.Review != num(round) {
			return Feedback{}, conflict
		}
		if outcome == "fixed" {
			item.Verified = true
		} else {
			item.Status = "accepted"
			item.Reopened++
		}
		return *item, root.commit(s)
	}
	if a.policy != nil {
		for _, key := range []string{"id", "status", "resolution"} {
			if _, ok := input[key]; ok {
				return Feedback{}, forbidden
			}
		}
	}
	for k, v := range input {
		switch k {
		case "id":
			if n, ok := v.(float64); !ok || n != float64(num(n)) {
				return Feedback{}, fmt.Errorf("invalid review ID")
			}
		case "example", "level", "target", "field", "subject", "question", "role", "expect", "forbid", "topic", "tool", "shape", "page", "message", "alias", "status", "resolution":
			if _, ok := v.(string); !ok {
				return Feedback{}, fmt.Errorf("invalid %s", k)
			}
		default:
			return Feedback{}, fmt.Errorf("unexpected feedback input")
		}
	}
	scrub := root.scrubber(nil)
	for _, k := range []string{"message", "resolution", "question", "alias", "expect", "page", "shape", "topic", "forbid", "tool"} {
		if v, ok := input[k].(string); ok {
			safe := scrub(v)
			if root.opt.StrictText && v != "" {
				switch k {
				case "alias", "question":
					return Feedback{}, fmt.Errorf("free-form guidance disabled by text policy")
				case "resolution", "message":
					safe = root.textValue(v)
				}
			}
			if safe != v && k != "message" && k != "resolution" && k != "question" {
				return Feedback{}, fmt.Errorf("remove sensitive text from %s", k)
			}
			input[k] = safe
		}
	}
	s := root.state.clone()
	text := func(k string) string { x, _ := input[k].(string); return strings.TrimSpace(x) }
	level, target := text("level"), text("target")
	if ref := text("subject"); ref != "" {
		if level != "" || target != "" {
			return Feedback{}, fmt.Errorf("conflicting subject")
		}
		level, target, _ = strings.Cut(ref, ":")
	}
	t := a.feedbackTargets()
	valid := func() bool { _, ok := t[level][target]; return ok }
	if input["id"] != nil {
		id := num(input["id"])
		if id < 1 || id > len(s.Feedback) {
			return Feedback{}, missing
		}
		item := &s.Feedback[id-1]
		status := text("status")
		if status == "draft" {
			c, ok := a.suggestedCheck(*item)
			if !ok || item.Alias != "" || item.Status != "open" || level != "" || target != "" {
				return Feedback{}, conflict
			}
			input["question"] = c.Question
			input["expect"] = c.Expect
			input["role"] = c.Role
			input["tool"] = c.Tool
			input["shape"] = c.Shape
			status = "accepted"
		}
		if item.Status != "open" && !(item.Status == "accepted" && item.Alias == "" && status == "resolved") {
			return Feedback{}, conflict
		}
		if text("example") != "" && (text("question") == "" || len(text("example")) > 120 || !slices.Contains(a.exampleNames(), text("example"))) {
			return Feedback{}, fmt.Errorf("attach a redacted question to the example")
		}
		if text("question") != "" {
			check := Check{Forbid: text("forbid"), Topic: text("topic"), Example: text("example"), Question: text("question"), Role: text("role"), Expect: text("expect"), Tool: text("tool"), Shape: text("shape")}
			for _, id := range root.signins() {
				if item.Reporter == id.Login && check.Role == id.Role {
					check.User = id.User
				}
			}
			if prior, ok := s.Checks[id]; ok && prior.User == 0 {
				check.User = 0
			}
			if !a.validCheck(check) || item.Alias != "" || status != "accepted" && status != "resolved" {
				return Feedback{}, fmt.Errorf("invalid regression check")
			}
			if check.Shape == "fields" && item.Level == "field" {
				check.Field = item.Target
			}
			if s.Checks == nil {
				s.Checks = map[int]Check{}
			}
			if prev, exists := s.Checks[id]; exists && prev != check {
				return Feedback{}, fmt.Errorf("existing check cannot be replaced during resolution")
			}
			s.Checks[id] = check
		}
		if _, ok := s.Checks[id]; !ok && status == "resolved" && item.Level == "workflow" && item.Target == "unlisted" {
			return Feedback{}, fmt.Errorf("attach a regression check for this missing workflow")
		}
		if check, ok := s.Checks[id]; ok && status == "resolved" {
			if replay := a.replayFor("review", check, item.Reporter); !replay.Pass {
				return Feedback{}, fmt.Errorf("regression check failed: %s", replay.Actual)
			}
		}
		if level != "" || target != "" {
			if !valid() || item.Alias != "" && (level != item.Level || target != item.Target) {
				return Feedback{}, fmt.Errorf("invalid review target")
			}
			item.Level, item.Target = level, target
		}
		switch status {
		case "accepted":
			if item.Alias != "" {
				for _, prior := range s.Feedback {
					if prior.Status == "accepted" && normalize(prior.Alias) == normalize(item.Alias) {
						return Feedback{}, fmt.Errorf("synonym already accepted")
					}
				}
				for _, op := range a.describe(true) {
					if normalize(op["name"].(string)) == normalize(item.Alias) {
						return Feedback{}, fmt.Errorf("operation name already exists")
					}
				}
				for _, f := range a.fields(true, "") {
					for _, term := range append(f.Synonyms, f.Name, f.Label) {
						if normalize(term) == normalize(item.Alias) {
							return Feedback{}, fmt.Errorf("alias already used by %s", f.Name)
						}
					}
				}
			}
		case "rejected":
		case "resolved":
			if item.Alias != "" || text("resolution") == "" {
				return Feedback{}, fmt.Errorf("describe the fix to resolve a report, or accept a synonym")
			}
		default:
			return Feedback{}, fmt.Errorf("unknown decision")
		}
		item.Resolution = text("resolution")
		if utf8.RuneCountInString(item.Resolution) > 1000 {
			return Feedback{}, fmt.Errorf("resolution too long")
		}
		if status == "resolved" {
			item.Review++
		}
		item.Status = status
		return *item, a.commit(s)
	}
	for _, k := range []string{"question", "expect", "role", "tool", "forbid", "topic", "shape", "example"} {
		if input[k] != nil {
			return Feedback{}, fmt.Errorf("checks require a reviewer")
		}
	}
	if input["status"] != nil || input["resolution"] != nil {
		return Feedback{}, fmt.Errorf("review needs an ID")
	}
	field, alias, msg, source := text("field"), text("alias"), text("message"), text("page")
	if field != "" {
		if level != "" && level != "field" || target != "" && target != field {
			return Feedback{}, fmt.Errorf("conflicting field and target")
		}
		level, target = "field", field
	}
	if level == "field" {
		field = target
	}
	if !valid() || msg == "" || utf8.RuneCountInString(msg) > 2000 {
		return Feedback{}, fmt.Errorf("choose a valid feedback target and enter a message up to 2000 characters")
	}
	if source != "" && t["page"][source] == "" {
		return Feedback{}, fmt.Errorf("invalid page context")
	}
	if level == "workflow" && target == "unlisted" && len([]rune(msg)) < 5 {
		return Feedback{}, fmt.Errorf("describe the missing workflow")
	}
	if alias != "" && ((level != "field" && level != "action" && level != "report") || normalize(alias) == "" || utf8.RuneCountInString(alias) > 80) {
		return Feedback{}, fmt.Errorf("only fields, reports and actions accept synonyms up to 80 characters")
	}
	for _, old := range s.Feedback {
		if (old.Status == "open" || old.Status == "accepted" && old.Alias == "") && old.Reporter == a.actor.Login && old.Level == level && old.Target == target && old.Message == msg && old.Page == source && old.Alias == alias {
			return old, nil
		}
	}
	item := Feedback{Reporter: a.actor.Login, Created: time.Now().UTC().Format(time.RFC3339Nano), ID: len(s.Feedback) + 1, Level: level, Target: target, Page: source, Field: field, Alias: alias, Message: msg, Status: "open"}
	s.Feedback = append(s.Feedback, item)
	return item, root.commit(s)
}

// Accepted synonyms affect discovery only, after the caller's policy was applied.
func (a *Engine) operationAlias(op Row, q string) bool {
	if q == "" {
		return false
	}
	source := a
	if a.root != nil {
		source = a.root
	}
	for _, f := range source.state.Feedback {
		if f.Status == "accepted" && f.Level == op["kind"] && f.Target == op["name"] && termMatch(q, f.Alias) {
			return true
		}
	}
	return false
}
