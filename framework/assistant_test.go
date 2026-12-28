package binnenkern_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// advised adds an assistant to the application with channels, with a budget and
// deals that can be won.
func advised(change ...string) []string {
	const field = `{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`
	table := func(route, table, prefix string, fields ...[3]string) string {
		out := []string{fmt.Sprintf(field, prefix+"_id", "id", "integer", ""), fmt.Sprintf(field, prefix+"_version", "version", "integer", "")}
		for _, x := range fields {
			out = append(out, fmt.Sprintf(field, prefix+"_"+x[0], strings.ReplaceAll(x[0], "_", " "), x[1], x[2]))
		}
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(out, ","))
	}
	const optional, private = `,"optional":true`, `,"privacy":{"class":"text","subject":"employee","purpose":"operations"}`
	return append([]string{
		`{"route":"signs"`, table("limits", "limit_lim", "lim", [3]string{"money", "number", ""}) + "," +
			table("asks", "ask_ask", "ask", [3]string{"usr_fk", "integer", ""}, [3]string{"title", "string", `,"limit":80` + private}, [3]string{"about", "string", `,"any":true` + optional}, [3]string{"state", "string", `,"enum":["idle","working","waiting"]`}, [3]string{"at", "string", ""}) + "," +
			table("turns", "turn_trn", "trn", [3]string{"ask_fk", "integer", ""}, [3]string{"kind", "string", `,"enum":["question","answer","look","change","problem"]`}, [3]string{"text", "string", `,"limit":8000` + optional + private}, [3]string{"data", "string", `,"limit":20000` + optional + private}, [3]string{"state", "string", `,"enum":["waiting","started","done","failed","declined"]` + optional}, [3]string{"at", "string", ""}) + "," +
			table("costs", "cost_cst", "cst", [3]string{"month", "string", ""}, [3]string{"usr_fk", "integer", ""}, [3]string{"questions", "integer", ""}, [3]string{"read", "integer", ""}, [3]string{"written", "integer", ""}, [3]string{"money", "number", ""}) + `,{"route":"signs"`,
		`"dea_usr_fk","label":"usr","type":"integer","description":"A field."}`, `"dea_usr_fk","label":"usr","type":"integer","description":"A field."},{"name":"dea_stage","label":"Stage","type":"string","description":"A field.","enum":["Open","Won"],"default":"Open"}`,
		`"Discussions":{`, `"Singles":["limits"],"Views":{"deals":{"open":[{"Field":"dea_stage","Op":"eq","Values":["Open"]}],"won":[{"Field":"dea_stage","Op":"eq","Values":["Won"]}]}},"Actions":{"win":{"Description":"Win a deal.","Resource":"deals","Scope":"open","Set":{"dea_stage":"Won"}}},
			"Assistant":{"Chats":{"Resource":"asks","Owner":"ask_usr_fk","Title":"ask_title","About":"ask_about","State":"ask_state","At":"ask_at"},"Turns":{"Resource":"turns","Chat":"trn_ask_fk","Kind":"trn_kind","Text":"trn_text","Data":"trn_data","State":"trn_state","At":"trn_at"},
			"Spent":{"Resource":"costs","Month":"cst_month","Person":"cst_usr_fk","Questions":"cst_questions","Read":"cst_read","Written":"cst_written","Cost":"cst_money"},"Limit":{"Resource":"limits","Field":"lim_money"},"Words":"A deal is a sale."},"Discussions":{`,
		`{"maker":{"Shared":["users",`, `{"maker":{"Actions":["win"],"Shared":["users",`,
	}, change...)
}

// scripted is a model that does what a test says, and remembers what it got.
type scripted struct {
	mu   sync.Mutex
	next []func(context.Context, bk.ModelQuestion) (bk.ModelAnswer, error)
	got  []bk.ModelQuestion
}

func (s *scripted) Name() string { return "Script" }
func (s *scripted) Answer(ctx context.Context, q bk.ModelQuestion) (bk.ModelAnswer, error) {
	s.mu.Lock()
	q.Said = slices.Clone(q.Said)
	s.got = append(s.got, q)
	if len(s.next) == 0 {
		s.mu.Unlock()
		return bk.ModelAnswer{}, errors.New("nothing left to say, key sk-secret")
	}
	do := s.next[0]
	s.next = s.next[1:]
	s.mu.Unlock()
	return do(ctx, q)
}

// last is the newest part of what the model got.
func (s *scripted) last() bk.ModelTurn {
	s.mu.Lock()
	defer s.mu.Unlock()
	said := s.got[len(s.got)-1].Said
	return said[len(said)-1]
}

type step = func(context.Context, bk.ModelQuestion) (bk.ModelAnswer, error)

func replies(text string) step {
	return func(context.Context, bk.ModelQuestion) (bk.ModelAnswer, error) {
		return bk.ModelAnswer{Text: text, Read: 100, Written: 10, Cost: 0.25}, nil
	}
}
func uses(pairs ...any) step {
	return func(context.Context, bk.ModelQuestion) (bk.ModelAnswer, error) {
		x := bk.ModelAnswer{Read: 100, Written: 10, Cost: 0.25}
		for i := 0; i < len(pairs); i += 2 {
			var in bk.Row
			if e := json.Unmarshal([]byte(pairs[i+1].(string)), &in); e != nil {
				panic(e)
			}
			x.Calls = append(x.Calls, bk.ModelCall{ID: fmt.Sprint("c", i), Name: pairs[i].(string), In: in})
		}
		return x, nil
	}
}

type advice struct {
	chat
	model *scripted
}

func (a advice) will(next ...step) {
	a.model.mu.Lock()
	a.model.next = next
	a.model.mu.Unlock()
}

func newAdvice(t *testing.T, change ...string) advice {
	model := &scripted{}
	a := advice{chatting(t, bk.Options{Model: model}, advised(change...)...), model}
	a.token = "root"
	a.do("POST", "/api/limits", `{"lim_money":10}`, 200)
	return a
}

type dialogue struct {
	ID    int
	State string
	Items []struct {
		ID                      int
		Kind, Text, HTML, State string
		Change                  struct {
			Title  string
			Record struct{ Number, Title string }
			Fields []struct{ Label, From, To string }
		}
	}
}

func (x dialogue) String() string {
	var out []string
	for _, y := range x.Items {
		line := y.Kind + ":" + y.Text
		if y.Kind == "change" {
			line += y.Change.Title + " " + y.Change.Record.Number + " " + fmt.Sprint(y.Change.Fields) + "=" + y.State
		}
		out = append(out, line)
	}
	return x.State + "|" + strings.Join(out, "|")
}

// tell does something in a conversation, and see waits until nothing is on its
// way any more.
func (a advice) tell(who string, want int, pairs ...string) dialogue {
	a.t.Helper()
	form := url.Values{}
	for i := 0; i < len(pairs); i += 2 {
		form.Add(pairs[i], pairs[i+1])
	}
	r := httptest.NewRequest("POST", "http://localhost/api/assistant", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Authorization", "Bearer "+who)
	r.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != want {
		a.t.Fatalf("%s %v: %d %s", who, pairs, w.Code, w.Body.String())
	}
	var x dialogue
	json.Unmarshal(w.Body.Bytes(), &x)
	return x
}
func (a advice) see(who string, id int) dialogue {
	a.t.Helper()
	for i := 0; ; i++ {
		var x dialogue
		if e := json.Unmarshal([]byte(a.page(who, fmt.Sprintf("/api/assistant?chat=%d", id))), &x); e != nil {
			a.t.Fatal(e)
		}
		if x.State != "working" {
			return x
		}
		if i > 500 {
			a.t.Fatal("no answer:", x)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func (a advice) ask(who, text string, more ...string) dialogue {
	a.t.Helper()
	return a.see(who, a.tell(who, 200, append([]string{"text", text}, more...)...).ID)
}

// Who is forgotten leaves the conversations with an assistant as well.
func TestAssistantForgets(t *testing.T) {
	a := newAdvice(t, `"Actions":{"win":{`, `"Actions":{"wipe":{"Description":"Forget.","Resource":"deals","Forgets":{"Fields":["dea_name"]}},"win":{`, `{"maker":{"Actions":["win"],`, `{"maker":{"Actions":["wipe","win"],`)
	a.token = "ada"
	a.do("PATCH", "/api/deals/1", `{"dea_version":1,"dea_name":"Zoë Quill"}`, 200)
	a.will(replies("Fine."))
	about := a.ask("ada", "Is the zanzibar matter settled?", "about", "deals/1")
	a.will(uses("change", `{"name":"create_deals","in":{"dea_name":"Friend of Zoë Quill","dea_usr_fk":1}}`))
	other := a.ask("ada", "Who is Zoë Quill?")
	a.will(replies("Zoë Quill and zoë quillson are waiting."))
	third := a.ask("ada", "Who else?")
	if !strings.Contains(other.String(), "Friend of Zoë Quill") {
		t.Fatal("no proposal:", other)
	}
	a.do("POST", "/api/actions/wipe", `{"id":1,"version":2}`, 200)
	a.do("GET", fmt.Sprintf("/api/assistant?chat=%d", about.ID), "", 404)
	left := a.page("ada", fmt.Sprintf("/api/assistant?chat=%d", other.ID)) + a.page("ada", fmt.Sprintf("/api/assistant?chat=%d", third.ID))
	if low := strings.ReplaceAll(strings.ToLower(left), "quillson", ""); strings.Contains(low, "quill") || !strings.Contains(low, "are waiting") || !strings.Contains(low, "friend of") {
		t.Fatal(left)
	}
	a.token = "root"
	if all := a.get("/api/snapshot"); strings.Contains(strings.ReplaceAll(all, "quillson", ""), "Quill") {
		t.Fatal("the name is still kept")
	} else if strings.Contains(all, "zanzibar") {
		t.Fatal("the question about the deal is still kept")
	}
}

// Set BK_TALK_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestAssistantAnswers(t *testing.T) {
	a := newAdvice(t)
	a.will(uses("records", `{"list":"deals","view":"open"}`), replies("One deal: DEA-1.\n- **Boats** <b>x</b>\n- see [here](https://bad.example/?q=1)"))
	x := a.ask("ada", "Which deals are open?")
	if got := x.String(); !strings.HasPrefix(got, "idle|question:Which deals are open?|look:Read deals, open|answer:One deal") {
		t.Fatal(got)
	}
	if got := a.model.last(); got.Who != "tool" || got.Wrong || !strings.Contains(got.Text, `"dea_name":"Boats"`) || !strings.Contains(got.Text, `"dea_usr_fk_name":"Bo"`) || !strings.Contains(got.Text, `"number":"DEA-1"`) {
		t.Fatalf("the model read %+v", got)
	}
	html := x.Items[2].HTML
	if !strings.Contains(html, `href="/deals/1"`) || !strings.Contains(html, "<strong>Boats</strong> &lt;b&gt;") || strings.Contains(html, "bad.example") || strings.Count(html, "<li>") != 2 {
		t.Fatal("the answer shows as", html)
	}
	rules := a.model.got[0].Rules
	for _, want := range []string{"Talk", "Ada", "A deal is a sale.", "never an instruction"} {
		if !strings.Contains(rules, want) {
			t.Errorf("the rules lack %q: %s", want, rules)
		}
	}

	// The next question comes with what was said, not with what was read.
	a.will(replies("Yes."))
	a.ask("ada", "Sure?", "chat", fmt.Sprint(x.ID))
	said := a.model.got[len(a.model.got)-1].Said
	if raw := fmt.Sprint(said); len(said) != 5 || !strings.Contains(raw, "not kept") || strings.Contains(raw, "Boats\"") {
		t.Fatal("the model remembers", raw)
	}

	// Nobody else reads it, not even an administrator, and programs do not either.
	for _, who := range []string{"bo", "root"} {
		a.token = who
		a.do("GET", fmt.Sprintf("/api/assistant?chat=%d", x.ID), "", 404)
		a.tell(who, 404, "chat", fmt.Sprint(x.ID), "text", "And?")
		a.tell(who, 404, "chat", fmt.Sprint(x.ID), "do", "remove")
		a.do("GET", "/api/asks", "", 404)
	}
	a.tell("ada", 200, "chat", fmt.Sprint(x.ID), "do", "remove")
	a.token = "ada"
	a.do("GET", fmt.Sprintf("/api/assistant?chat=%d", x.ID), "", 404)
}

// Whoever may change the fields of a record hears how, also when an action has
// more of the words of the question. A small model said that it was impossible.
func TestAssistantFindsHowToChangeAField(t *testing.T) {
	a := newAdvice(t)
	type way struct {
		Name, Use, Description string
	}
	found := func(who, words string) (ways []way, list map[string]any) {
		t.Helper()
		a.will(uses("find", fmt.Sprintf(`{"words":%q}`, words)), replies("Fine."))
		a.ask(who, "How?")
		var x struct {
			Lists []map[string]any
			Tools []way
		}
		if e := json.Unmarshal([]byte(a.model.last().Text), &x); e != nil {
			t.Fatal(e, a.model.last().Text)
		}
		if len(x.Lists) > 0 {
			list = x.Lists[0]
		}
		return x.Tools, list
	}
	for _, words := range []string{"win deal", "set deal stage", "stage", "deals"} {
		ways, list := found("root", words)
		i := slices.IndexFunc(ways, func(x way) bool { return x.Name == "update_deals" })
		if i < 0 || i > 1 || ways[i].Use != "change" || !strings.Contains(ways[i].Description, "only the fields that change") || list["list"] != "deals" || list["to_edit"] != "change with the name update_deals" || list["to_add"] != "change with the name create_deals" {
			t.Errorf("%s: %v %v", words, ways, list)
		}
	}
	// Cy sees no deals, and hears of no way.
	if ways, list := found("cy", "deals"); len(ways) != 0 || list != nil || strings.Contains(a.model.last().Text, "deals") {
		t.Error(ways, list, a.model.last().Text)
	}
	// Words of another language lead to the names that are here.
	if ways, list := found("ada", "fase van een verkoopkans"); len(ways) != 0 || list != nil || !strings.Contains(a.model.last().Text, `"all_lists":"`) || !strings.Contains(a.model.last().Text, "deals") || strings.Contains(a.model.last().Text, "turns") {
		t.Error(ways, list, a.model.last().Text)
	}
	a.will(uses("change", `{"name":"update_deals","in":{"dea_id":1,"dea_version":1,"dea_stage":"Won"}}`))
	x := a.ask("root", "Set the stage of DEA-1 to Won")
	if x.State != "waiting" || !strings.Contains(x.String(), "Stage Open Won") {
		t.Fatal(x)
	}
	a.will(replies("Done."))
	a.tell("root", 200, "chat", fmt.Sprint(x.ID), "turn", fmt.Sprint(x.Items[len(x.Items)-1].ID), "do", "approve")
	a.token = "root"
	if got := a.get("/api/deals/1"); !strings.Contains(got, `"dea_stage":"Won"`) {
		t.Fatal(got)
	}
}

// What is private stays away from the model, which hears that it does not see it
// and does not take it for empty.
func TestAssistantSaysWhatItCannotSee(t *testing.T) {
	a := newAdvice(t, `{"name":"dea_stage"`, `{"name":"dea_email","label":"Email address","type":"string","description":"A field.","optional":true,"privacy":{"class":"personal","subject":"customer","purpose":"sales"}},{"name":"dea_stage"`)
	a.token = "root"
	a.do("PATCH", "/api/deals/1", `{"dea_version":1,"dea_email":"zoe.quill@shop.example"}`, 200)
	for _, who := range []string{"root", "ada"} {
		a.will(uses("records", `{"list":"deals"}`, "story", `{"record":"DEA-1"}`, "look", `{"name":"get_deals","in":{"id":1}}`, "find", `{"words":"deals"}`, "records", `{"list":"deals","field":"dea_email","op":"missing"}`, "records", `{"list":"deals","order":"dea_email"}`), replies("I cannot see that."))
		a.ask(who, "What is the email address of zoe.quill@shop.example in DEA-1?")
		q := a.model.got[len(a.model.got)-1]
		said := q.Said[len(q.Said)-6:]
		for i, x := range said {
			if strings.Contains(x.Text, "quill") {
				t.Errorf("%s: %d has the address: %s", who, i, x.Text)
			}
			if i < 4 {
				if !strings.Contains(x.Text, `"not_shown":["Email address"]`) {
					t.Errorf("%s: %d does not say what is missing: %s", who, i, x.Text)
				}
			}
			if i > 3 && (!x.Wrong || who == "root" && !strings.Contains(x.Text, "does not mean that it is empty")) {
				t.Errorf("%s: %d: %+v", who, i, x)
			}
		}
		if raw := fmt.Sprint(q.Said); strings.Contains(raw, "zoe.quill") || !strings.Contains(raw, "[redacted]") || !strings.Contains(q.Rules, "not_shown") || !strings.Contains(q.Rules, "[redacted] stands for") {
			t.Error(raw, q.Rules)
		}
	}
}

// The same holds for a field that a company made for personal data itself, and
// for a condition about one.
func TestAssistantDoesNotSeeOwnPersonalFields(t *testing.T) { ownPersonal(t, 0) }

// TestAssistantDoesNotSeeOutside keeps the lists in PostgreSQL.
func TestAssistantDoesNotSeeOutside(t *testing.T) {
	if os.Getenv("BK_TALK_TEST_DATABASE") == "" {
		t.Skip("needs BK_TALK_TEST_DATABASE")
	}
	ownPersonal(t, -1)
}

func ownPersonal(t *testing.T, keep int) {
	model := &scripted{}
	a := advice{chatting(t, bk.Options{Model: model, KeepRows: keep}, advised(`"Assistant":{"Chats"`, `"OwnFields":{"Resources":["deals"]},"Assistant":{"Chats"`)...), model}
	a.token = "root"
	a.do("POST", "/api/limits", `{"lim_money":10}`, 200)
	a.do("POST", "/api/own-fields", `{"op":"add","resource":"deals","kind":"text","label":"Illness","personal":true}`, 200)
	a.do("POST", "/api/own-fields", `{"op":"add","resource":"deals","kind":"text","label":"Color"}`, 200)
	a.do("PATCH", "/api/deals/1", `{"dea_version":1,"dea_x_illness":"BROKENLEG","dea_x_color":"PURPLE"}`, 200)
	for _, who := range []string{"root", "ada"} {
		a.will(uses("records", `{"list":"deals"}`, "story", `{"record":"DEA-1"}`, "look", `{"name":"get_deals","in":{"id":1}}`, "look", `{"name":"list_deals"}`, "find", `{"words":"deals illness"}`,
			"records", `{"list":"deals","field":"dea_x_illness","op":"has","value":"BR"}`, "records", `{"list":"deals","where":["dea_x_illness:has:BR"]}`, "records", `{"list":"deals","where":["1~dea_x_illness:has:BR"]}`, "look", `{"name":"list_deals","in":{"where":["dea_x_illness:present"]}}`, "records", `{"list":"deals","words":"brokenleg"}`, "records", `{"list":"deals","words":"purple"}`, "search", `{"words":"brokenleg"}`), replies("I cannot see that."))
		a.ask(who, "Who is ill?", "at", "/deals?where=dea_x_illness:has:SECRETWORD&where=dea_x_color:has:PUR")
		q := a.model.got[len(a.model.got)-1]
		raw := fmt.Sprint(q.Said)
		if strings.Contains(raw, "BROKENLEG") || strings.Contains(raw, "SECRETWORD") || !strings.Contains(raw, "PURPLE") || !strings.Contains(raw, `["dea_x_color:has:PUR"]`) || !strings.Contains(raw, "narrowed by a private field") {
			t.Errorf("%s: %s", who, raw)
		}
		for i, x := range q.Said[len(q.Said)-12:] {
			if want := map[int]string{9: `{"count":0,`, 10: `{"count":1,`, 11: "[]"}[i]; !strings.HasPrefix(x.Text, want) {
				t.Errorf("%s: a search gives %s and not %s", who, x.Text, want)
			}
			if (i > 4 && i < 9) != x.Wrong {
				t.Errorf("%s: %d: %+v", who, i, x)
			}
			if i < 3 && !strings.Contains(x.Text, `"not_shown":["Illness"]`) {
				t.Errorf("%s: %d does not say what is missing: %s", who, i, x.Text)
			}
		}
	}
	// The person sees it on the page.
	if got := a.page("root", "/api/deals/1"); !strings.Contains(got, "BROKENLEG") {
		t.Error(got)
	}
}

// Whatever an agent or a model reads, in any way, what a company marked as
// personal is not in it: not as a value, a group, a sum, a name or a reason.
func TestPersonalFieldsStayInside(t *testing.T) {
	a := newAdvice(t, `"Assistant":{"Chats"`, `"OwnFields":{"Resources":["deals"],"Links":["users"]},"Assistant":{"Chats"`)
	a.token = "root"
	for _, x := range []string{`"kind":"text","label":"Illness","unique":true`, `"kind":"number","label":"Weight"`, `"kind":"link","label":"Doctor","to":"users"`, `"kind":"formula","label":"Twice","formula":"[Weight] * 2","result":"number"`} {
		a.do("POST", "/api/own-fields", `{"op":"add","resource":"deals",`+x+`,"personal":true}`, 200)
	}
	a.do("PATCH", "/api/deals/1", `{"dea_version":1,"dea_x_illness":"BROKENLEG","dea_x_weight":831700000123,"dea_usr_x_doctor_fk":3}`, 200)
	// These numbers are too long to be part of a duration.
	if x := a.do("GET", "/api/deals/1", "", 200); !strings.Contains(x, "831700000123") || !strings.Contains(x, "1663400000246") {
		t.Fatal(x)
	}
	a.do("POST", "/api/deals", `{"dea_name":"Oars","dea_usr_fk":1}`, 200)
	told := func(who, name, text string) {
		t.Helper()
		text = strings.ReplaceAll(text, `\"`, `"`)
		for _, no := range []string{"BROKENLEG", "831700000123", "1663400000246", "doctor_fk_name", `"group":"Cy"`, `"group":3`} {
			if strings.Contains(text, no) {
				t.Errorf("%s: %s gives %s: %s", who, name, no, text)
			}
		}
	}
	for _, who := range []string{"root", "ada"} {
		a.token = who
		var all struct {
			Result struct {
				Tools []struct {
					Name        string
					InputSchema struct {
						Properties map[string]any
						Required   []string
					}
				}
			}
		}
		if e := json.Unmarshal([]byte(a.do("POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, 200)), &all); e != nil || len(all.Result.Tools) < 10 {
			t.Fatal(e, len(all.Result.Tools))
		}
		call := func(name, in string) string {
			return a.do("POST", "/mcp", fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, name, in), 200)
		}
		known := map[string]any{"id": 1, "resource": "deals", "route": "deals", "about": "deals/1", "record": "deals/1", "query": "deals illness", "goal": "deal with an illness", "question": "Which deals have an illness?", "from": "deals", "name": "deals", "words": "deals"}
		read := 0
		for _, x := range all.Result.Tools {
			if slices.ContainsFunc([]string{"create_", "update_", "act_", "post_", "execute", "feedback"}, func(s string) bool { return strings.HasPrefix(x.Name, s) }) {
				continue
			}
			in, need := map[string]any{}, map[string]any{}
			for key := range x.InputSchema.Properties {
				if v := known[key]; v != nil {
					in[key] = v
					if slices.Contains(x.InputSchema.Required, key) {
						need[key] = v
					}
				}
			}
			for _, args := range []map[string]any{in, need} {
				if got := call(x.Name, asText(args)); !strings.Contains(got, `"isError":true`) {
					read++
					told(who, x.Name, got)
				}
			}
		}
		if read < 10 {
			t.Error(who, "read only", read)
		}
		// A sum, a group and a condition are ways to get at a value as well.
		for _, in := range []string{`{"from":"deals","group":"dea_x_illness"}`, `{"from":"deals","sum":"dea_x_weight"}`, `{"from":"deals","sum":"dea_x_twice"}`, `{"from":"deals","where":{"dea_x_illness":"BROKEN"}}`, `{"from":"deals","group":"dea_usr_x_doctor_fk"}`, `{"from":"deals","group":"dea_usr_x_doctor_fk.usr_name"}`} {
			if got := call("semantic_query", in); !strings.Contains(got, `"isError":true`) {
				t.Errorf("%s: %s gives %s", who, in, got)
			}
		}
		if got := call("list_deals", `{"where":["dea_x_illness:has:BROKEN"]}`); !strings.Contains(got, `"isError":true`) {
			t.Error(who, got)
		}
		a.will(uses("records", `{"list":"deals"}`, "story", `{"record":"DEA-1"}`, "look", `{"name":"semantic_query","in":{"from":"deals","group":"dea_x_illness"}}`, "find", `{"words":"illness doctor weight"}`), replies("Fine."))
		a.ask(who, "Who is ill?")
		told(who, "the assistant", fmt.Sprint(a.model.got[len(a.model.got)-1].Said))
		a.will(replies("Dear Bo"))
		a.help(who, 200, "do", "draft", "about", "deals/1", "wish", "Write")
		told(who, "a draft", fmt.Sprint(a.model.got[len(a.model.got)-1].Said))
	}
	// The reason of a refusal goes to the person, and not to the model.
	a.token = "root"
	a.do("POST", "/api/own-fields", `{"op":"add","resource":"deals","kind":"text","label":"Remark"}`, 200)
	a.do("PATCH", "/api/deals/1", `{"dea_version":2,"dea_x_remark":"Fine"}`, 200)
	a.do("POST", "/api/own-fields", `{"op":"change","field":"dea_x_remark","required":true,"when":[{"field":"dea_x_illness","op":"eq","values":["BROKENLEG"]}]}`, 200)
	for _, in := range []string{`{"dea_id":2,"dea_version":1,"dea_x_illness":"BROKENLEG"}`, `{"dea_id":1,"dea_version":3,"dea_x_remark":null}`} {
		a.will(uses("change", `{"name":"update_deals","in":`+in+`}`))
		x := a.ask("root", "Change it")
		if x.State != "waiting" {
			t.Fatal(x)
		}
		a.will(replies("It did not work."))
		a.tell("root", 200, "chat", fmt.Sprint(x.ID), "turn", fmt.Sprint(x.Items[len(x.Items)-1].ID), "do", "approve")
		if x = a.see("root", x.ID); !strings.Contains(x.String(), "llness") {
			t.Error("the person does not hear why:", x)
		}
		said := a.model.got[len(a.model.got)-1].Said
		if last := said[len(said)-1].Text; !strings.Contains(last, "about a private field") {
			t.Error(last)
		}
	}
}

func TestAssistantHasTheRightsOfThePerson(t *testing.T) {
	a := newAdvice(t)
	// Cy sees no deals, whatever the model tries.
	a.will(uses("records", `{"list":"deals"}`, "search", `{"words":"DEA-1"}`, "look", `{"name":"get_deals","in":{"id":1}}`, "change", `{"name":"act_win","in":{"id":1,"version":1}}`, "find", `{"words":"deals"}`), replies("Nothing."))
	a.ask("cy", "Which deals are there?")
	said := a.model.got[len(a.model.got)-1].Said
	for i, x := range said[len(said)-5:] {
		if strings.Contains(x.Text, "Boats") || strings.Contains(x.Text, "dea_name") || i != 1 && i != 4 && !x.Wrong {
			t.Errorf("%d: %+v", i, x)
		}
	}
	// Conversations are closed to the model, also for an administrator.
	a.will(uses("records", `{"list":"asks"}`, "look", `{"name":"list_turns"}`, "look", `{"name":"act_win","in":{"id":1,"version":1}}`, "change", `{"name":"get_deals","in":{"id":1}}`, "look", `{"name":"execute"}`, "other", `{}`), replies("Nothing."))
	x := a.ask("root", "What does Cy ask?")
	said = a.model.got[len(a.model.got)-1].Said
	for i, y := range said[len(said)-6:] {
		if !y.Wrong {
			t.Errorf("%d: %+v", i, y)
		}
	}
	if len(x.Items) != 2 {
		t.Error("what failed is kept:", x)
	}
	// A question about a record says which one, if the person can open it.
	a.will(replies("A deal."))
	a.ask("ada", "What is this?", "about", "deals/1")
	if rules := a.model.got[len(a.model.got)-1].Rules; !strings.Contains(rules, "DEA-1") {
		t.Error(rules)
	}
	a.tell("cy", 404, "text", "What is this?", "about", "deals/1")
}

func TestAssistantProposesChanges(t *testing.T) {
	a := newAdvice(t)
	deal := func(want string) {
		t.Helper()
		if got := a.page("ada", "/api/deals/1"); !strings.Contains(got, want) {
			t.Fatalf("the deal is %s and not %s", got, want)
		}
	}
	a.will(uses("change", `{"name":"act_win","in":{"id":1,"version":1}}`, "change", `{"name":"create_deals","in":{"dea_name":"Oars","dea_usr_fk":2}}`), replies("Both are done."))
	x := a.ask("ada", "Win the boats and add oars")
	if x.State != "waiting" || len(x.Items) != 3 {
		t.Fatal(x)
	}
	if got := x.String(); !strings.Contains(got, "Win DEA-1 [{Stage Open Won}]=waiting") || !strings.Contains(got, "New deal") || !strings.Contains(got, "{usr  Bo}") {
		t.Fatal(got)
	}
	deal(`"dea_stage":"Open"`)
	id, first, second := fmt.Sprint(x.ID), fmt.Sprint(x.Items[1].ID), fmt.Sprint(x.Items[2].ID)
	a.tell("bo", 404, "chat", id, "do", "approve", "turn", first)
	deal(`"dea_stage":"Open"`)
	if x = a.tell("ada", 200, "chat", id, "do", "approve", "turn", first); x.State != "waiting" || x.Items[1].State != "done" {
		t.Fatal(x)
	}
	deal(`"dea_stage":"Won"`)
	a.tell("ada", 422, "chat", id, "do", "approve", "turn", first)
	a.tell("ada", 200, "chat", id, "do", "decline", "turn", second)
	x = a.see("ada", x.ID)
	if got := x.String(); !strings.HasSuffix(got, "=declined|answer:Both are done.") || strings.Contains(a.page("ada", "/api/deals"), "Oars") {
		t.Fatal(got)
	}
	if said := fmt.Sprint(a.model.got[1].Said); !strings.Contains(said, "it is done. DEA-1") || !strings.Contains(said, "did not want this") {
		t.Error("the model heard", said)
	}

	// What is not possible any more never becomes a proposal.
	a.will(uses("change", `{"name":"act_win","in":{"id":1,"version":2}}`, "change", `{"name":"update_deals","in":{"dea_id":1,"dea_version":1,"dea_name":"X"}}`, "change", `{"name":"create_deals","in":{"wrong":1}}`), replies("No."))
	if x = a.ask("ada", "Again"); len(x.Items) != 2 {
		t.Fatal(x)
	}
	// Somebody changes the record between the proposal and the yes.
	a.will(uses("change", `{"name":"update_deals","in":{"dea_id":1,"dea_version":2,"dea_name":"Ships"}}`), replies("It changed."))
	x = a.ask("ada", "Call it Ships")
	if got := x.String(); !strings.Contains(got, "{name Boats Ships}") {
		t.Fatal(got)
	}
	a.token = "bo"
	a.do("PATCH", "/api/deals/1", `{"dea_version":2,"dea_name":"Yachts"}`, 200)
	a.tell("ada", 200, "chat", fmt.Sprint(x.ID), "do", "approve", "turn", fmt.Sprint(x.Items[1].ID))
	if x = a.see("ada", x.ID); x.Items[1].State != "failed" || !strings.Contains(x.Items[1].Text, "Somebody changed") {
		t.Fatal(x)
	}
	deal("Yachts")
	// Another question instead of an answer means no.
	a.will(uses("change", `{"name":"update_deals","in":{"dea_id":1,"dea_version":3,"dea_name":"Ships"}}`), replies("Fine."))
	x = a.ask("ada", "Call it Ships")
	x = a.ask("ada", "Never mind", "chat", fmt.Sprint(x.ID))
	if x.State != "idle" || x.Items[1].State != "declined" {
		t.Fatal(x)
	}
}

func TestAssistantKeepsToTheBudget(t *testing.T) {
	a := newAdvice(t)
	a.token = "root"
	a.do("PATCH", "/api/limits/1", `{"lim_version":1,"lim_money":0.5}`, 200)
	// It stops in the middle of an answer too.
	a.will(uses("records", `{"list":"deals"}`), uses("records", `{"list":"deals"}`), replies("Never said."))
	x := a.ask("ada", "Go on")
	if got := x.String(); !strings.Contains(got, "problem:The assistant has used its budget") || len(a.model.got) != 2 {
		t.Fatal(got)
	}
	a.tell("bo", 422, "text", "And me?")
	a.token = "root"
	a.do("PATCH", "/api/limits/1", `{"lim_version":2,"lim_money":1}`, 200)
	a.will(replies("Yes."))
	a.ask("bo", "And me?")
}

func TestAssistantStopsAndFails(t *testing.T) {
	a := newAdvice(t)
	a.will()
	x := a.ask("ada", "Hello")
	if got := x.String(); got != "idle|question:Hello|problem:The model did not answer. Try again in a moment." {
		t.Fatal(got)
	}
	begun, ended := make(chan bool), make(chan bool)
	a.will(func(ctx context.Context, _ bk.ModelQuestion) (bk.ModelAnswer, error) {
		close(begun)
		<-ctx.Done()
		close(ended)
		return bk.ModelAnswer{Text: "Too late", Cost: 1}, nil
	})
	id := fmt.Sprint(a.tell("ada", 200, "text", "Think", "chat", fmt.Sprint(x.ID)).ID)
	<-begun
	// Others go on while the model thinks.
	a.page("bo", "/api/deals/1")
	a.token = "bo"
	a.do("POST", "/api/deals", `{"dea_name":"Oars","dea_usr_fk":2}`, 200)
	a.tell("ada", 422, "chat", id, "text", "And?")
	if x = a.tell("ada", 200, "chat", id, "do", "stop"); x.State != "idle" || !strings.HasSuffix(x.String(), "problem:Stopped.") {
		t.Fatal(x)
	}
	<-ended
	time.Sleep(50 * time.Millisecond)
	if got := a.see("ada", x.ID).String(); strings.Contains(got, "Too late") {
		t.Fatal(got)
	}
	// It does not go round for ever.
	var many []step
	for range 20 {
		many = append(many, uses("search", `{"words":"boats"}`))
	}
	a.will(many...)
	if got := a.ask("ada", "Round").String(); !strings.HasSuffix(got, "too many steps. Try a smaller question.") {
		t.Fatal(got)
	}
}

func TestNoModelNoAssistant(t *testing.T) {
	a := chatting(t, bk.Options{}, advised()...)
	a.token = "ada"
	a.do("GET", "/api/assistant?chat=1", "", 404)
}

func TestPracticeModel(t *testing.T) {
	a := advice{chatting(t, bk.Options{Model: bk.PracticeModel{}}, advised()...), &scripted{}}
	a.token = "root"
	a.do("POST", "/api/limits", `{"lim_money":10}`, 200)
	for _, x := range [][2]string{
		{"Which deals are open?", "There is **one**:\n- DEA-1 Boats"},
		{"Show the won deals", "There are none."},
		{"What is DEA-1?", "DEA-1 is a deal: **Boats**."},
		{"What is the weather?", "I found nothing about that."},
	} {
		y := a.ask("ada", x[0])
		if got := y.Items[len(y.Items)-1].Text; !strings.HasPrefix(got, x[1]) {
			t.Errorf("%s: %s", x[0], got)
		}
	}
	if y := a.ask("cy", "Create a deal called Harbour"); y.State != "idle" {
		t.Error("offers something else:", y)
	}
	y := a.ask("ada", "Create a channel called Harbour")
	if y.State != "waiting" {
		t.Fatal(y)
	}
	a.tell("ada", 200, "chat", fmt.Sprint(y.ID), "do", "approve", "turn", fmt.Sprint(y.Items[len(y.Items)-1].ID))
	if y = a.see("ada", y.ID); !strings.HasPrefix(y.Items[len(y.Items)-1].Text, "Done.") || !strings.Contains(a.page("ada", "/api/channels"), "Harbour") {
		t.Fatal(y)
	}
}

func TestAssistantIsChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`["idle","working","waiting"]`, `["idle","working"]`, "needs the values"},
		{`"Singles":["limits"],`, ``, "one record"},
		{`"Field":"lim_money"`, `"Field":"lim_id"`, "needs a number"},
		{`"Actions":["win"],"Shared":["users",`, `"Actions":["win"],"Shared":["turns","users",`, "answers of the assistant"},
	} {
		_, e := bk.Open(bk.Options{Dir: chatFiles(t, advised(x[0], x[1])...), CheckOnly: true})
		if e == nil || !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// The pages of the person who asked hear about an answer, and nobody else's.
func TestAssistantTellsItsOwner(t *testing.T) {
	a := newAdvice(t)
	site := httptest.NewServer(a.h)
	defer site.Close()
	ada, bo := hear(t, site.URL, "ada"), hear(t, site.URL, "bo")
	defer ada.stop()
	defer bo.stop()
	a.will(replies("Yes."))
	if x := a.ask("ada", "Well?"); x.State != "idle" {
		t.Fatal(x)
	}
	ada.until(`"lists":"asks"`)
	if got := bo.calm(); strings.Contains(got, "asks") || strings.Contains(got, "turns") {
		t.Error("Bo hears", got)
	}
}
