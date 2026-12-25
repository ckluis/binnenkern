package binnenkern

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// PracticeModel follows a few rules and understands little. It costs nothing,
// needs no key and sends nothing anywhere, so an application can show and test
// its assistant without a language model.
type PracticeModel struct{}

func (PracticeModel) Name() string { return "Practice model" }

var (
	practiceNumber = regexp.MustCompile(`(?i)\b[a-z]{2,4}-\d+\b`)
	practiceNew    = regexp.MustCompile(`(?i)^(?:please )?(?:add|create|make|new)(?: an?| the)? ([\p{L} ]+?)(?: called| named|:) (.+?)[.]?$`)
)

func (PracticeModel) Answer(ctx context.Context, q ModelQuestion) (ModelAnswer, error) {
	if e := ctx.Err(); e != nil {
		return ModelAnswer{}, e
	}
	at := 0
	for i, x := range q.Said {
		if x.Who == "person" {
			at = i
		}
	}
	asked, after := q.Said[at].Text, q.Said[at+1:]
	say := func(text string) (ModelAnswer, error) { return ModelAnswer{Text: text}, nil }
	call := func(text, name string, in Row) (ModelAnswer, error) {
		return ModelAnswer{Text: text, Calls: []ModelCall{{ID: fmt.Sprintf("p%d", len(q.Said)), Name: name, In: in}}}, nil
	}
	if len(after) == 0 {
		if number := practiceNumber.FindString(asked); number != "" {
			return call("", "search", Row{"words": number})
		}
		if m := practiceNew.FindStringSubmatch(asked); m != nil {
			return call("", "find", Row{"words": "create " + m[1]})
		}
		return call("", "find", Row{"words": cut(asked, 200)})
	}
	last := after[len(after)-1]
	if last.Who != "tool" {
		return say("That is all I know about it.")
	}
	if last.Wrong {
		return say("That did not work: " + last.Text)
	}
	var made ModelCall
	for _, x := range after {
		for _, c := range x.Calls {
			if c.ID == last.Call {
				made = c
			}
		}
	}
	switch made.Name {
	case "change":
		return say(strings.Replace(last.Text, "The person approved this and it is done.", "Done.", 1))
	case "find":
		var ways struct {
			Lists []struct {
				List  string
				Views []string
			}
			Tools []struct {
				Name, Use string
				In        struct {
					Required   []string
					Properties map[string]Row
				}
			}
		}
		if e := json.Unmarshal([]byte(last.Text), &ways); e != nil {
			return ModelAnswer{}, e
		}
		if m := practiceNew.FindStringSubmatch(asked); m != nil {
			for _, t := range ways.Tools {
				// Something else that can be made is not what was asked for.
				if route, ok := strings.CutPrefix(t.Name, "create_"); !ok || !slices.Equal(asking(strings.ReplaceAll(route, "_", " ")), asking(m[1])) {
					continue
				}
				for _, name := range slices.Concat(t.In.Required, sortedKeys(t.In.Properties)) {
					if strings.HasSuffix(name, "_name") {
						return call("I can add this for you.", "change", Row{"name": t.Name, "in": Row{name: m[2]}})
					}
				}
			}
			return say("You cannot add that here, or a practice model does not know how.")
		}
		for _, t := range ways.Tools {
			if strings.HasPrefix(t.Name, "report_") && len(t.In.Required) == 0 && len(ways.Lists) == 0 {
				return call("", "look", Row{"name": t.Name, "in": Row{}})
			}
		}
		if len(ways.Lists) == 0 {
			return say("I found nothing about that. I am a practice model and only know simple questions, such as **open tasks** or a number like SOR-9.")
		}
		in, most := Row{"list": ways.Lists[0].List, "limit": 5.0}, 0
		want := asking(asked)
		for _, v := range ways.Lists[0].Views {
			n := 0
			for _, w := range asking(label(v)) {
				if slices.Contains(want, w) {
					n++
				}
			}
			if n > most {
				in["view"], most = v, n
			}
		}
		return call("", "records", in)
	case "records":
		var x struct {
			Count   int
			Records []Row
		}
		if e := json.Unmarshal([]byte(last.Text), &x); e != nil {
			return ModelAnswer{}, e
		}
		if x.Count == 0 {
			return say("There are none.")
		}
		out := fmt.Sprintf("There are **%d**. The newest:\n", x.Count)
		if x.Count == 1 {
			out = "There is **one**:\n"
		}
		for _, y := range x.Records {
			out += "- " + argString(y, "number") + practiceTitle(y) + "\n"
		}
		return say(out)
	case "search":
		var x []Row
		if e := json.Unmarshal([]byte(last.Text), &x); e != nil {
			return ModelAnswer{}, e
		}
		if len(x) == 0 {
			return say("I found nothing you can open with that number.")
		}
		return say(fmt.Sprintf("%s is a %s: **%s**.", argString(x[0], "number"), inside(argString(x[0], "noun")), argString(x[0], "title")))
	}
	return say("I read it, but a practice model cannot explain it.")
}

func practiceTitle(x Row) string {
	for _, end := range []string{"_name", "_title", "_subject"} {
		for _, key := range sortedKeys(x) {
			if v := argString(x, key); v != "" && strings.HasSuffix(key, end) {
				return " " + v
			}
		}
	}
	return ""
}
