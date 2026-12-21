package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

const guidanceUsage = `Discover an application
  binnenkern guide
  binnenkern evals [replay]
  binnenkern context
  binnenkern convert VALUE FROM TO [YYYY-MM-DD]
  binnenkern ask "How do I close a deal?"
  binnenkern ask won -previous "How do I close a deal?"
  binnenkern explore [RESOURCE]
  binnenkern explain FIELD_OR_NODE
  binnenkern inspect RESOURCE ID
  binnenkern why "Why can't I complete task 301?"
  binnenkern preview ACTION ID [-inputs JSON]
  binnenkern feedback "Reviewed question" -server URL
  binnenkern retry ID -server URL
  binnenkern retest ID REVIEW fixed|still_blocked -server URL
  binnenkern inbox | improvements | quality | check
  binnenkern verify -app DIR [-ready -max-resident-rows N]
Use -app DIRECTORY for local reads or -server URL for a running app.
Set BINNENKERN_TOKEN for authenticated calls. Add -json for structured results.
`

func guideArgs() (string, []string) {
	if len(os.Args) < 2 {
		return "", nil
	}
	name := os.Args[1]
	switch name {
	case "check":
		if os.Getenv("BINNENKERN_URL") == "" && !slices.Contains(os.Args, "-server") && !slices.ContainsFunc(os.Args, func(s string) bool { return strings.HasPrefix(s, "-server=") }) {
			return "", nil
		}
	case "inspect":
		if len(os.Args) < 3 || strings.HasPrefix(os.Args[2], "-") {
			return "", nil
		}
	case "context", "convert", "evals", "quality", "help", "guide", "ask", "explain", "explore", "why", "retry", "retest", "feedback", "improvements", "inbox", "preview":
	default:
		return "", nil
	}
	i := 2
	for i < len(os.Args) && (!strings.HasPrefix(os.Args[i], "-") || name == "convert" && i == 2) {
		i++
	}
	words := os.Args[2:i]
	os.Args = append([]string{os.Args[0]}, os.Args[i:]...)
	return name, words
}

type object = map[string]any

func guideRequest(name string, words []string, previous, inputs string) []byte {
	q := strings.Join(words, " ")
	args := object{}
	switch name {
	case "help", "ask", "why", "explain":
		if q == "" {
			name = "guide"
		} else {
			if name != "explain" {
				name = "ask"
				if previous != "" {
					args["previous"] = previous
				}
			}
			args["query"] = q
		}
	case "explore":
		if q != "" {
			args["resource"] = q
		}
	case "inspect", "preview":
		if len(words) != 2 {
			log.Fatal(guidanceUsage)
		}
		id, e := strconv.Atoi(words[1])
		if e != nil || id < 1 {
			log.Fatal("expected a positive record ID")
		}
		args = object{"id": id, "resource": words[0]}
		if name == "preview" {
			name = "plan"
			args = object{"id": id, "action": words[0]}
			if inputs != "" {
				var fields object
				if json.Unmarshal([]byte(inputs), &fields) != nil || fields == nil {
					log.Fatal("expected an inputs object")
				}
				args["inputs"] = fields
			}
		}
	case "retry":
		id, e := strconv.Atoi(q)
		if e != nil || id < 1 {
			log.Fatal("expected a positive feedback ID")
		}
		name = "guide"
		args["retry"] = id
	case "retest":
		if len(words) != 3 {
			log.Fatal("expected ID REVIEW fixed|still_blocked")
		}
		id, e := strconv.Atoi(words[0])
		review, e2 := strconv.Atoi(words[1])
		if e != nil || e2 != nil || id < 1 || review < 1 || words[2] != "fixed" && words[2] != "still_blocked" {
			log.Fatal("invalid retest")
		}
		name = "feedback"
		args = object{"retest": id, "review": review, "outcome": words[2]}
	case "feedback":
		args = object{"message": q, "level": "workflow", "target": "unlisted", "page": "/help"}
	case "context":
		if len(words) != 0 {
			log.Fatal("usage: context")
		}
		name = "execution_context"
	case "convert":
		if len(words) != 3 && len(words) != 4 {
			log.Fatal("usage: convert VALUE FROM TO [YYYY-MM-DD]")
		}
		name = "convert_measure"
		args = object{"value": words[0], "from": words[1], "to": words[2]}
		if len(words) == 4 {
			args["date"] = words[3]
		}
	case "evals":
		if q == "" {
			name = "evaluations"
		} else if q == "replay" {
			name = "replay_evaluations"
		} else {
			log.Fatal("usage: evals [replay]")
		}
	case "check":
		name = "run_checks"
	case "quality":
		name = "guide"
		args["section"] = "quality"
	case "inbox":
		name = "list_feedback"
	case "improvements":
		name = "review_improvements"
	default:
		if q != "" {
			log.Fatal(guidanceUsage)
		}
	}
	b, _ := json.Marshal(object{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": object{"name": name, "arguments": args}})
	return b
}

// Use the same authenticated boundary in-process and over HTTP.
func readGuide(h http.Handler, server string, payload []byte, raw bool) {
	if h != nil {
		server = "http://127.0.0.1"
	}
	u, err := url.Parse(server)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !(u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1")) {
		log.Fatal("use an HTTPS server or HTTP loopback URL without credentials")
	}
	req, e := http.NewRequest("POST", strings.TrimRight(server, "/")+"/mcp", bytes.NewReader(payload))
	if e != nil {
		log.Fatal(e)
	}
	req.Header.Set("Content-Type", "application/json")
	if locale := os.Getenv("BINNENKERN_LOCALE"); locale != "" {
		req.Header.Set("Accept-Language", locale)
	}
	if token := os.Getenv("BINNENKERN_TOKEN"); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	var res *http.Response
	if h != nil {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		res = w.Result()
	} else {
		client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, e = client.Do(req)
		if e != nil {
			log.Fatal(e)
		}
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		log.Fatal(res.Status)
	}
	var rpc struct {
		Result struct {
			IsError bool
			Content []struct{ Text string }
		}
	}
	if json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&rpc) != nil || len(rpc.Result.Content) != 1 {
		log.Fatal("invalid guide response")
	}
	answer := rpc.Result.Content[0].Text
	if rpc.Result.IsError {
		log.Fatal(answer)
	}
	var data any
	if json.Unmarshal([]byte(answer), &data) != nil {
		log.Fatal("invalid answer")
	}
	var call struct {
		Params struct {
			Name      string
			Arguments object
		}
	}
	if e := json.Unmarshal(payload, &call); e != nil {
		log.Fatal("invalid request")
	}
	if !raw {
		if list, ok := data.([]any); ok {
			switch {
			case call.Params.Name == "list_feedback":
				if len(list) == 0 {
					fmt.Println("No feedback yet.")
				}
				for _, entry := range list {
					f, ok := entry.(object)
					if ok {
						printFeedback(f)
					}
				}
				return
			case call.Params.Arguments["section"] == "quality":
				if len(list) == 0 {
					fmt.Println("No quality rules assigned to this role.")
				}
				printGuide(object{"quality": list})
				return
			}
		}
		if item, ok := data.(object); ok && call.Params.Name == "feedback" {
			printFeedback(item)
			return
		}
		if x, ok := data.(object); ok && printGuide(x) {
			return
		}
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	if err := out.Encode(data); err != nil {
		log.Fatal(err)
	}
	if call.Params.Name == "replay_evaluations" {
		var outcomes []struct{ Pass bool }
		if json.Unmarshal([]byte(answer), &outcomes) != nil || len(outcomes) == 0 {
			log.Fatal("no evaluation coverage")
		}
		for _, o := range outcomes {
			if !o.Pass {
				log.Fatal("evaluation failed")
			}
		}
	}
	if call.Params.Name == "run_checks" {
		var checks []struct{ Pass bool }
		if json.Unmarshal([]byte(answer), &checks) != nil || slices.ContainsFunc(checks, func(c struct{ Pass bool }) bool { return !c.Pass }) {
			os.Exit(1)
		}
	}
}
func printChanges(op object) {
	changes, _ := op["changes"].([]any)
	for _, item := range changes {
		if c, ok := item.(object); ok {
			fmt.Printf("  %v · %v → %v\n", c["label"], c["from"], c["to"])
		}
	}
	if op["event"] != "" && op["event"] != nil {
		fmt.Println("  Record event", op["event"])
	}
	effects, _ := op["workflowEffects"].([]any)
	for _, effect := range effects {
		fmt.Println(" ", effect)
	}
}
func printFeedback(f object) {
	fmt.Printf("#%v · %v · %v/%v · %q\n", f["id"], f["status"], f["level"], f["target"], f["message"])
	if answer, ok := f["resolution"].(string); ok {
		fmt.Printf("  Reply %q\n", answer)
	}
	if f["page"] == "/help" && f["target"] == "unlisted" {
		fmt.Printf("  retry %v\n", f["id"])
	}
	if f["verified"] == true {
		fmt.Println("  Confirmed by reporter")
	} else if f["status"] == "resolved" && f["review"] != nil && f["reporter"] != nil {
		fmt.Printf("  Reporter can respond with retest %v %v fixed|still_blocked\n", f["id"], f["review"])
	}
}
func printGuide(x object) bool {
	rows := func(k string) []any { a, _ := x[k].([]any); return a }
	for _, v := range rows("quality") {
		d := v.(object)
		fmt.Printf("%v · %v of %v · %v  %v\n", d["label"], d["count"], d["population"], d["remedy"], d["link"])
	}
	if x["app"] != nil {
		fmt.Printf("%v · %v · catalog %v\n", x["app"], x["role"], x["version"])
		for _, v := range rows("tasks") {
			t := v.(object)
			fmt.Printf("  %v", t["title"])
			if t["count"] != nil {
				fmt.Printf(" (%v)", t["count"])
			}
			fmt.Printf("  →  ask %q\n", t["query"])
		}
		for _, v := range rows("resources") {
			fmt.Printf("  explore %v\n", v.(object)["resource"])
		}
		fmt.Println("Explain an operation", x["operationNames"])
		if len(rows("model")) > 0 {
			fmt.Println("Explore definitions with explore or explain", rows("model")[0])
		}
		for _, v := range rows("build") {
			fmt.Printf("  ask %q\n", v.(object)["query"])
		}
		fmt.Println(x["next"])
		return true
	}
	if c, ok := x["record"].(object); ok {
		return printGuide(c)
	}
	if op, ok := x["operation"].(object); ok {
		fmt.Printf("%v #%v · %v · %v\n", op["resource"], x["id"], op["name"], x["status"])
		printChanges(op)
		for _, k := range []string{"reason", "scope", "next"} {
			if k == "reason" {
				if op[k] != nil {
					fmt.Println(op[k])
				}
			} else if x[k] != nil {
				fmt.Println(x[k])
			}
		}
		return true
	}
	if x["access"] != nil {
		if x["title"] != nil {
			fmt.Println(x["title"])
		}
		fmt.Printf("%v #%v · %v · revision %v\n", x["resource"], x["id"], x["access"], x["version"])
		for _, v := range rows("actions") {
			op := v.(object)
			fmt.Printf("%v · %v  %v\n", op["name"], op["status"], op["description"])
			printChanges(op)
			for _, k := range []string{"reason", "unmet"} {
				if op[k] != nil {
					fmt.Println(" ", k, op[k])
				}
			}
			if op["status"] == "available" {
				fmt.Printf("  preview %v %v\n", op["name"], x["id"])
			}
		}
		if len(rows("actions")) == 0 {
			fmt.Println("No visible actions.")
		}
		return true
	}
	if x["status"] == "available" && x["operation"] == nil && x["build"] == nil {
		for _, v := range rows("records") {
			r := v.(object)
			fmt.Printf("  inspect %v %v\n", r["resource"], r["id"])
		}
		if x["node"] != nil {
			fmt.Println(x["node"])
		}
		for _, v := range rows("topics") {
			t := v.(object)
			fmt.Println(t["Title"])
			fmt.Println(t["Answer"])
			if t["Link"] != "" {
				fmt.Println(t["Link"])
			}
		}
		for _, v := range rows("fields") {
			f := v.(object)
			fmt.Printf("%v · %v — %v\n", f["name"], f["label"], f["description"])
		}
		for _, v := range rows("operations") {
			op := v.(object)
			fmt.Printf("%v · %v\n", op["name"], op["description"])
			if op["resource"] != nil {
				fmt.Printf("  inspect %v ID\n", op["resource"])
			}
		}
		for _, k := range []string{"count", "preview", "total", "weighted", "metric", "definition", "relationships", "dependencies", "impact", "next"} {
			if value := x[k]; value != nil {
				b, _ := json.Marshal(value)
				if string(b) != "[]" {
					fmt.Printf("%s  %s\n", k, b)
				}
			}
		}
		return true
	}
	if x["status"] == "ambiguous" || x["status"] == "unavailable" || x["status"] == "unknown" || x["status"] == "restricted" || x["status"] == "unsupported" || x["choices"] != nil || x["build"] != nil {
		fmt.Println(x["status"])
		if choices, ok := x["choices"].(object); ok {
			keys := []string{}
			for key := range choices {
				keys = append(keys, key)
			}
			slices.Sort(keys)
			fmt.Println("Choose", strings.Join(keys, " or "))
		}
		for _, r := range rows("related") {
			fmt.Println("  explore", r)
		}
		if draft, ok := x["suggestion"].(object); ok {
			fmt.Printf("Feedback draft  %q\n", draft["message"])
		}
		for _, b := range rows("build") {
			fmt.Printf("  ask %q\n", b.(object)["query"])
		}
		for _, k := range []string{"explanation", "next"} {
			if x[k] != nil {
				fmt.Println(k, x[k])
			}
		}
		return true
	}
	return false
}
