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
	practiceStory  = regexp.MustCompile(`(?i)\b(catch me up|what happened|what is open|what is next|praat me|wat is er gebeurd)\b`)
	practiceScreen = regexp.MustCompile(`a record in the list (\w+) with the id (\d+)`)
	practiceTask   = regexp.MustCompile(`(?m)^Task: (\w+)\.`)
	practiceWish   = regexp.MustCompile(`(?m)^wish: (.+)$`)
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
	if len(q.Tools) == 0 {
		return practiceText(q), nil
	}
	asked, after := q.Said[at].Text, q.Said[at+1:]
	asked, screen, _ := strings.Cut(asked, "\n\n(On the screen now: ")
	say := func(text string) (ModelAnswer, error) { return ModelAnswer{Text: text}, nil }
	call := func(text, name string, in Row) (ModelAnswer, error) {
		return ModelAnswer{Text: text, Calls: []ModelCall{{ID: fmt.Sprintf("p%d", len(q.Said)), Name: name, In: in}}}, nil
	}
	if len(after) == 0 {
		if m := practiceScreen.FindStringSubmatch(screen); m != nil && practiceStory.MatchString(asked) {
			return call("", "story", Row{"record": m[1] + "/" + m[2]})
		}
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
	case "story":
		var x struct {
			Number  string
			Record  Row
			History []struct{ At, Who, Text string }
			Emails  []struct{ At, By, Subject string }
		}
		if e := json.Unmarshal([]byte(last.Text), &x); e != nil {
			return ModelAnswer{}, e
		}
		out := x.Number + practiceTitle(x.Record) + ". The newest first:\n"
		for i, y := range x.History {
			if i < 4 {
				day, _, _ := strings.Cut(y.At, "T")
				out += "- " + day + " " + strings.TrimPrefix(y.Who+": "+y.Text, ": ") + "\n"
			}
		}
		if len(x.Emails) > 0 {
			out += "- The last email, from " + x.Emails[0].By + ": " + x.Emails[0].Subject + "\n"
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

// practiceText does something simple with a text that somebody is writing.
func practiceText(q ModelQuestion) ModelAnswer {
	task, wish := "", ""
	if m := practiceTask.FindStringSubmatch(q.Rules); m != nil {
		task = m[1]
	}
	if m := practiceWish.FindStringSubmatch(q.Rules); m != nil {
		wish = m[1]
	}
	_, text, _ := strings.Cut(q.Said[len(q.Said)-1].Text, "The text now:\n")
	switch task {
	case "draft":
		out := "Hello,\n\nThank you for your message. " + strings.TrimRight(wish, ".") + "."
		if wish == "" {
			out = "Hello,\n\nThank you for your message. [what you want to say]"
		}
		// What is there already can start with a greeting.
		if hello, rest, _ := strings.Cut(strings.TrimSpace(text), "\n"); strings.HasSuffix(hello, ",") {
			out, text = strings.Replace(out, "Hello,", hello, 1), rest
		}
		return ModelAnswer{Text: strings.TrimSpace(out + "\n\n" + strings.TrimSpace(text))}
	case "shorter":
		if first, _, more := strings.Cut(text, ". "); more {
			text = first + "."
		}
	case "friendlier":
		text = strings.TrimSpace(text) + "\n\nThank you for your help!"
	case "translate":
		text = "A practice model cannot translate. " + text
	}
	return ModelAnswer{Text: strings.TrimSpace(text)}
}
