package binnenkern

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// The records of a long list were right under the definitions they were saved
// with. A new definition that says the same about a list leaves them right, so
// nobody has to read them again. Most changes are about pages, roles and
// actions, and move nothing.

// aboutPeople are the parts of the configuration that say what people see and
// may do. They decide nothing about the records that are there. Whatever is
// not in this list, and not looked at below, counts for every record.
var aboutPeople = []string{
	"Format", "Name", "Home", "Topics", "Reports", "ReportPages", "Policies", "Everyone", "ComponentLabels", "Presentation", "Notices", "Checks", "Stewards",
	"SavedViews", "Prints", "Homes", "OwnReports", "OwnPages", "Imports", "Inbox", "Translations", "Languages", "Aliases", "FieldTerms", "DefaultSort", "Actions",
	"Statements", "Suggestions", "FeedbackWorkflows", "Arrangements", "Discussions", "Writing", "Canvas", "Calls", "Assistant", "Calendar", "Files",
	"Mail", "Portal", "SignUp", "Schedules", "Automations", "SaveRules", "Evaluations", "Budgets", "Offers", "Deliveries", "Forecasts", "Envelopes", "Analyses",
	"Outlooks", "Traces", "Keepers", "Accounts", "Layouts", "Designs", "Letterhead",
}
var wordIn = regexp.MustCompile(`[A-Za-z0-9_]+`)

func sections(c Config) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	if e := json.Unmarshal(encode(c), &out); e != nil {
		panic(e)
	}
	for _, name := range aboutPeople {
		delete(out, name)
	}
	return out
}

// told is what a field says about its values.
func (f Field) told() string {
	f.Label, f.Description, f.Synonyms, f.Quiet, f.Probabilities = "", "", nil, false, nil
	return string(encode(f))
}

// blank tells whether a new field can stay empty in every record there is.
func (f Field) blank() bool {
	return f.Optional && f.told() == Field{Optional: true, Name: f.Name, Key: f.Key, Type: f.Type, Limit: f.Limit, Unit: f.Unit, Enum: f.Enum, Pattern: f.Pattern, Unique: f.Unique, Private: f.Private, Privacy: f.Privacy, Minimum: f.Minimum, Maximum: f.Maximum, MultipleOf: f.MultipleOf, Signed: f.Signed}.told()
}

// unmoved names the lists whose records are right under the new definition of
// b because they are under this one. Whenever that is not certain, a list is
// left out.
func (a *Engine) unmoved(b *Engine) map[string]bool {
	none := map[string]bool{}
	if a.opt.Whole {
		return none
	}
	was, is := sections(a.config), sections(b.config)
	read, moved, views := map[string]bool{}, map[string]bool{}, map[string]bool{}
	whole := func(r *Resource) {
		if r != nil {
			read[r.Route] = true
			for _, f := range r.Fields {
				moved[f.Name] = true
			}
		}
	}
	names := map[string]bool{}
	for name := range was {
		names[name] = true
	}
	for name := range is {
		names[name] = true
	}
	for name := range names {
		if string(was[name]) == string(is[name]) {
			continue
		}
		switch name {
		case "Lifecycles":
			for _, k := range differing(a.config.Lifecycles, b.config.Lifecycles) {
				read[a.config.Lifecycles[k].Resource], read[b.config.Lifecycles[k].Resource] = true, true
			}
		case "Lines":
			for _, k := range differing(a.config.Lines, b.config.Lines) {
				read[k], read[a.config.Lines[k].Parent], read[b.config.Lines[k].Parent] = true, true, true
			}
		case "Records":
			for _, k := range differing(a.config.Records, b.config.Records) {
				whole(b.resource(k))
			}
		case "Views":
			for _, route := range differing(a.config.Views, b.config.Views) {
				for _, k := range differing(a.config.Views[route], b.config.Views[route]) {
					views[k] = true
				}
			}
		case "Workflows", "Workflow":
			for _, r := range b.model {
				if a.createdBy(r.Route) != b.createdBy(r.Route) {
					return none
				}
			}
		default:
			return none
		}
	}
	for _, r := range b.model {
		old := a.resource(r.Route)
		for _, f := range r.Fields {
			switch g := old.fieldOrNil(f.Name); {
			case g == nil && f.blank(), g != nil && g.told() == f.told():
			default:
				moved[f.Name], read[r.Route] = true, true
			}
		}
	}
	// A value that can change moves whatever is made from it.
	names = map[string]bool{}
	mentions := map[string][]string{}
	for _, r := range b.model {
		for _, f := range r.Fields {
			mentions[f.Name] = wordIn.FindAllString(f.told(), -1)
		}
	}
	for again := true; again; {
		again = false
		for _, list := range b.config.Views {
			for k, rules := range list {
				if !views[k] && slices.ContainsFunc(wordIn.FindAllString(string(encode(rules)), -1), func(w string) bool { return moved[w] }) {
					views[k], again = true, true
				}
			}
		}
		for _, r := range b.model {
			for _, f := range r.Fields {
				if moved[f.Name] {
					if f.Ref != "" && !names[r.Route] {
						// Its records can count for others than before.
						names[r.Route], again = true, true
						whole(&r)
					}
					continue
				}
				if slices.ContainsFunc(mentions[f.Name], func(w string) bool { return moved[w] || views[w] }) {
					moved[f.Name], read[r.Route], again = true, true, true
				}
			}
		}
	}
	for name, text := range is {
		if name == "Lifecycles" || name == "Views" || name == "Records" || name == "Workflows" || name == "Workflow" {
			continue
		}
		touches := func(text []byte) bool {
			return slices.ContainsFunc(wordIn.FindAllString(string(text), -1), func(w string) bool { return moved[w] || views[w] })
		}
		if name == "Lines" {
			for k, l := range b.config.Lines {
				if touches(encode(l)) {
					read[k], read[l.Parent] = true, true
				}
			}
		} else if touches(text) {
			return none
		}
	}
	idle := map[string]bool{}
	for _, r := range b.model {
		if !read[r.Route] {
			idle[r.Route] = true
		}
	}
	return idle
}

// createdBy writes down the rules that make records of a list.
func (a *Engine) createdBy(route string) string {
	var out []string
	for _, w := range a.creationRules(route) {
		out = append(out, string(encode(w)))
	}
	slices.Sort(out)
	return strings.Join(slices.Compact(out), "\n")
}

// differing names what is not the same in two groups of definitions.
func differing[T any](was, is map[string]T) (out []string) {
	for k, v := range is {
		if old, ok := was[k]; !ok || string(encode(old)) != string(encode(v)) {
			out = append(out, k)
		}
	}
	for k := range was {
		if _, ok := is[k]; !ok {
			out = append(out, k)
		}
	}
	return out
}
