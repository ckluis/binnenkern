package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

const goodKey = "test-key-0123456789-abcd"

// standIn plays a provider on this computer. It knows the shape of the real
// one from its documentation and refuses what that would refuse.
type standIn struct {
	t *testing.T
	*httptest.Server
	mu   sync.Mutex
	next []string // answers, or "429" and the like
	got  []map[string]any
	key  string
	seen int
	auth func(h http.Header) string
	path string
	list map[string]string // what other paths answer
	// check looks at a question.
	check func(x map[string]any) string
}

func (s *standIn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen++
	if got := s.auth(r.Header); got != s.key {
		w.WriteHeader(401)
		io.WriteString(w, `{"error":{"type":"authentication_error","message":"no such key `+got+`"}}`)
		return
	}
	if r.Method == "GET" {
		text, ok := s.list[r.URL.RequestURI()]
		if !ok {
			w.WriteHeader(404)
		}
		io.WriteString(w, text)
		return
	}
	if r.URL.Path != s.path || r.URL.RawQuery != "" || r.Header.Get("Content-Type") != "application/json" {
		w.WriteHeader(404)
		return
	}
	var x map[string]any
	if e := json.NewDecoder(r.Body).Decode(&x); e != nil {
		s.t.Error(e)
	}
	s.got = append(s.got, x)
	if wrong := s.check(x); wrong != "" {
		s.t.Errorf("the provider would refuse this: %s\n%s", wrong, asText(x))
		w.WriteHeader(400)
		return
	}
	if len(s.next) == 0 {
		w.WriteHeader(500)
		return
	}
	text := s.next[0]
	s.next = s.next[1:]
	if status, body, ok := strings.Cut(text, "|"); ok && len(status) == 3 {
		w.Header().Set("Retry-After", "0")
		code := 0
		fmt.Sscan(status, &code)
		w.WriteHeader(code)
		text = body
	}
	io.WriteString(w, text)
}
func (s *standIn) will(next ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next, s.got = next, nil
}
func (s *standIn) asked(i int) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i >= len(s.got) {
		s.t.Fatalf("only %d questions arrived", len(s.got))
	}
	return s.got[i]
}
func asText(v any) string { b, _ := json.Marshal(v); return string(b) }
func items(v any) []map[string]any {
	out := []map[string]any{}
	list, _ := v.([]any)
	for _, x := range list {
		y, _ := x.(map[string]any)
		out = append(out, y)
	}
	return out
}

// speaking is one provider: its stand-in, and its words for the same answers.
type speaking struct {
	id, name, model string
	stand           func(s *standIn)
	// looks wants to read the deals, proposes wants to win one, and says ends
	// with words. thought is what has to come back unchanged.
	looks, proposes, says, thought string
	costs                          float64 // of looks and says together
	short, refuses                 string
	again                          string // another model of the list
}

func bearerOf(h http.Header) string { return strings.TrimPrefix(h.Get("Authorization"), "Bearer ") }

// pairs tells what is wrong when calls and results do not belong together.
func pairs(calls, results []string) string {
	if strings.Join(calls, " ") != strings.Join(results, " ") {
		return fmt.Sprintf("calls %v and results %v", calls, results)
	}
	return ""
}

var speakers = []speaking{
	{
		id: "anthropic", name: "Anthropic", model: "claude-opus-5-6", again: "claude-haiku-5-5",
		stand: func(s *standIn) {
			s.path = "/v1/messages"
			s.auth = func(h http.Header) string {
				if h.Get("Anthropic-Version") != "2026-10-21" {
					return "no version"
				}
				return h.Get("X-Api-Key")
			}
			s.list = map[string]string{"/v1/models?limit=1000": `{"data":[{"type":"model","id":"claude-fable-5-2","display_name":"Claude Fable 5.2"},{"type":"model","id":"claude-opus-5-6","display_name":"Claude Opus 5.6"},{"type":"model","id":"claude-haiku-5-5","display_name":"Claude Haiku 5.5"},{"type":"model","id":"claude-next-9","display_name":"Claude Next 9"}],"has_more":false}`}
			s.check = func(x map[string]any) string {
				for _, no := range []string{"thinking", "temperature", "top_p", "tool_choice"} {
					if x[no] != nil {
						return no
					}
				}
				if x["max_tokens"] == nil || x["system"] == "" {
					return "max_tokens or system"
				}
				for _, y := range items(x["tools"]) {
					if y["name"] == nil || y["input_schema"].(map[string]any)["type"] != "object" {
						return "tools"
					}
				}
				before, calls := "assistant", []string{}
				for _, y := range items(x["messages"]) {
					if y["role"] == before {
						return "the same role twice"
					}
					before = y["role"].(string)
					results, uses := []string{}, []string{}
					for i, z := range items(y["content"]) {
						switch z["type"] {
						case "tool_result":
							if i > len(results) {
								return "a result after words"
							}
							results = append(results, z["tool_use_id"].(string))
						case "tool_use":
							uses = append(uses, z["id"].(string))
						case "text":
							if strings.TrimSpace(z["text"].(string)) == "" {
								return "empty text"
							}
						}
					}
					if before == "user" {
						if wrong := pairs(calls, results); wrong != "" {
							return wrong
						}
					}
					calls = uses
				}
				if before != "user" {
					return "it ends with the model"
				}
				return ""
			}
		},
		looks:    `{"model":"claude-opus-5-6","role":"assistant","content":[{"type":"thinking","thinking":"","signature":"c2ln+/="},{"type":"tool_use","id":"toolu_1","name":"records","input":{"list":"deals"}}],"stop_reason":"tool_use","usage":{"input_tokens":1000,"cache_creation_input_tokens":2000,"cache_read_input_tokens":0,"output_tokens":100}}`,
		says:     `{"content":[{"type":"thinking","thinking":"","signature":"bW9yZQ=="},{"type":"text","text":"One deal: DEA-1."}],"stop_reason":"end_turn","usage":{"input_tokens":500,"cache_read_input_tokens":3000,"output_tokens":200}}`,
		proposes: `{"content":[{"type":"text","text":"I can do that."},{"type":"tool_use","id":"toolu_2","name":"change","input":{"name":"act_win","in":{"id":1,"version":1}}}],"stop_reason":"tool_use","usage":{"input_tokens":10,"output_tokens":10}}`,
		thought:  `{"signature":"c2ln+/=","thinking":"","type":"thinking"}`,
		costs:    (1000*4 + 2000*5 + 500*4 + 3000*0.2 + 300*20) / 1e6,
		short:    `{"content":[{"type":"tool_use","id":"toolu_3","name":"change","input":{"name":"act_win"}}],"stop_reason":"max_tokens","usage":{"input_tokens":10,"output_tokens":10}}`,
		refuses:  `{"content":[],"stop_reason":"refusal","usage":{"input_tokens":10,"output_tokens":0}}`,
	},
	{
		id: "openai", name: "OpenAI", model: "gpt-6.3-astra", again: "gpt-6-luna",
		stand: func(s *standIn) {
			s.path, s.auth = "/v1/responses", bearerOf
			s.list = map[string]string{"/v1/models": `{"object":"list","data":[{"id":"gpt-6-luna","created":1},{"id":"gpt-6.3-astra","created":3},{"id":"gpt-image-3","created":4},{"id":"gpt-6.3-realtime","created":5},{"id":"text-embedding-3-large","created":1},{"id":"gpt-9","created":9}]}`}
			s.check = func(x map[string]any) string {
				if x["store"] != false || x["instructions"] == "" {
					return "store or instructions"
				}
				for _, y := range items(x["tools"]) {
					if y["type"] != "function" || y["name"] == nil || y["parameters"] == nil {
						return "tools"
					}
				}
				calls, results := []string{}, []string{}
				for _, y := range items(x["input"]) {
					switch y["type"] {
					case "function_call":
						var in map[string]any
						if json.Unmarshal([]byte(y["arguments"].(string)), &in) != nil {
							return "arguments"
						}
						calls = append(calls, y["call_id"].(string))
					case "function_call_output":
						if _, ok := y["output"].(string); !ok {
							return "output"
						}
						results = append(results, y["call_id"].(string))
					case "reasoning", "message":
					case nil:
						if y["role"] != "user" && y["role"] != "assistant" {
							return "role"
						}
					default:
						return fmt.Sprint(y["type"])
					}
				}
				return pairs(calls, results)
			}
		},
		looks:    `{"status":"completed","error":null,"output":[{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"gAAA+/="},{"type":"function_call","id":"fc_1","call_id":"call_1","name":"records","arguments":"{\"list\":\"deals\"}","status":"completed"}],"usage":{"input_tokens":3000,"input_tokens_details":{"cached_tokens":0,"cache_write_tokens":2000},"output_tokens":100}}`,
		says:     `{"status":"completed","output":[{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"One deal: DEA-1.","annotations":[]}]}],"usage":{"input_tokens":3500,"input_tokens_details":{"cached_tokens":3000},"output_tokens":200}}`,
		proposes: `{"status":"completed","output":[{"type":"function_call","id":"fc_2","call_id":"call_2","name":"change","arguments":"{\"name\":\"act_win\",\"in\":{\"id\":1,\"version\":1}}"}],"usage":{"input_tokens":10,"output_tokens":10}}`,
		thought:  `{"encrypted_content":"gAAA+/=","id":"rs_1","summary":[],"type":"reasoning"}`,
		costs:    (1000*8 + 2000*10 + 500*8 + 3000*0.4 + 300*40) / 1e6,
		short:    `{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"function_call","call_id":"call_3","name":"change","arguments":"{\"name\":\"act_"}],"usage":{"input_tokens":10,"output_tokens":10}}`,
		refuses:  `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"refusal","refusal":"No."}]}],"usage":{"input_tokens":10,"output_tokens":1}}`,
	},
	{
		id: "google", name: "Google", model: "gemini-4-carbon", again: "gemini-3.5-flash-lite",
		stand: func(s *standIn) {
			s.path = "/v1beta/models/gemini-4-carbon:generateContent"
			s.auth = func(h http.Header) string { return h.Get("X-Goog-Api-Key") }
			s.list = map[string]string{"/v1beta/models?pageSize=1000": `{"models":[{"name":"models/gemini-new","displayName":"Gemini New","supportedGenerationMethods":["generateContent"]},{"name":"models/gemini-4-carbon","displayName":"Gemini 4 Carbon","supportedGenerationMethods":["generateContent","countTokens"]},{"name":"models/gemini-3.5-flash-lite","displayName":"Gemini 3.5 Flash-Lite","supportedGenerationMethods":["generateContent"]},{"name":"models/gemini-embedding","displayName":"Embedding","supportedGenerationMethods":["embedContent"]},{"name":"models/imagen-9","displayName":"Imagen","supportedGenerationMethods":["predict"]}]}`}
			s.check = func(x map[string]any) string {
				if x["systemInstruction"] == nil {
					return "systemInstruction"
				}
				for _, y := range items(items(x["tools"])[0]["functionDeclarations"]) {
					if y["name"] == nil || y["description"] == "" || y["parametersJsonSchema"] == nil {
						return "tools"
					}
				}
				calls, results := []string{}, []string{}
				for _, y := range items(x["contents"]) {
					first := true
					for _, z := range items(y["parts"]) {
						if c, ok := z["functionCall"].(map[string]any); ok {
							if y["role"] != "model" || first && z["thoughtSignature"] == nil {
								return "a call without its signature"
							}
							first = false
							calls = append(calls, fmt.Sprint(c["id"], c["name"]))
						}
						if c, ok := z["functionResponse"].(map[string]any); ok {
							if _, ok := c["response"].(map[string]any); !ok || y["role"] != "user" {
								return "functionResponse"
							}
							results = append(results, fmt.Sprint(c["id"], c["name"]))
						}
					}
				}
				return pairs(calls, results)
			}
		},
		looks:    `{"candidates":[{"content":{"role":"model","parts":[{"text":"I should look.","thought":true},{"functionCall":{"name":"records","args":{"list":"deals"}},"thoughtSignature":"R29v+/="}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3000,"candidatesTokenCount":60,"thoughtsTokenCount":40,"totalTokenCount":3100}}`,
		says:     `{"candidates":[{"content":{"role":"model","parts":[{"text":"One deal: "},{"text":"DEA-1."}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3500,"cachedContentTokenCount":3000,"candidatesTokenCount":200}}`,
		proposes: `{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"id":"g2","name":"change","args":{"name":"act_win","in":{"id":1,"version":1}}},"thoughtSignature":"eA=="}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":10}}`,
		thought:  `"thoughtSignature":"R29v+/="`,
		costs:    (3000*4 + 500*4 + 3000*0.2 + 300*20) / 1e6,
		short:    `{"candidates":[{"content":{"parts":[]},"finishReason":"MAX_TOKENS"}],"usageMetadata":{"promptTokenCount":10}}`,
		refuses:  `{"promptFeedback":{"blockReason":"PROHIBITED_CONTENT"},"usageMetadata":{"promptTokenCount":10}}`,
	},
	{
		id: "openrouter", name: "OpenRouter", model: "maker/large", again: "maker/small",
		stand: func(s *standIn) {
			s.path, s.auth = "/api/v1/chat/completions", bearerOf
			s.list = map[string]string{"/api/v1/key": `{"data":{"label":"x","limit":null}}`, "/api/v1/models?supported_parameters=tools": `{"data":[{"id":"maker/large","name":"Maker: Large","pricing":{"prompt":"0.000002","completion":"0.00001"}},{"id":"maker/small","name":"Maker: Small","pricing":{"prompt":"0","completion":"0"}},{"id":"router/auto","name":"Auto","pricing":{"prompt":"-1","completion":"-1"}}]}`}
			s.check = func(x map[string]any) string {
				if p, _ := x["provider"].(map[string]any); p["data_collection"] != "deny" || p["require_parameters"] != true {
					return "provider"
				}
				calls, results := []string{}, []string{}
				for i, y := range items(x["messages"]) {
					if (i == 0) != (y["role"] == "system") {
						return "system"
					}
					for _, c := range items(y["tool_calls"]) {
						if _, ok := c["function"].(map[string]any)["arguments"].(string); !ok || c["type"] != "function" {
							return "tool_calls"
						}
						calls = append(calls, c["id"].(string))
					}
					if y["role"] == "tool" {
						results = append(results, y["tool_call_id"].(string))
					}
				}
				return pairs(calls, results)
			}
		},
		looks:    `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"reasoning_details":[{"type":"reasoning.encrypted","data":"eHk+/="}],"tool_calls":[{"id":"or_1","type":"function","function":{"name":"records","arguments":"{\"list\":\"deals\"}"}}]}}],"usage":{"prompt_tokens":3000,"completion_tokens":100,"cost":0.02}}`,
		says:     `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"One deal: DEA-1."}}],"usage":{"prompt_tokens":1000,"completion_tokens":100}}`,
		proposes: `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":"","tool_calls":[{"id":"or_2","type":"function","function":{"name":"change","arguments":"{\"name\":\"act_win\",\"in\":{\"id\":1,\"version\":1}}"}}]}}],"usage":{"prompt_tokens":10,"completion_tokens":10,"cost":0}}`,
		thought:  `"reasoning_details":[{"data":"eHk+/=","type":"reasoning.encrypted"}]`,
		costs:    0.02 + (1000*2+100*10)/1e6,
		short:    `{"choices":[{"finish_reason":"length","message":{"role":"assistant","content":"One"}}],"usage":{"cost":0}}`,
		refuses:  `{"choices":[{"finish_reason":"content_filter","message":{"role":"assistant","content":""}}],"usage":{"cost":0}}`,
	},
}

type link struct {
	Provider, Model, End, By string
	Models                   []struct {
		ID, Name string
		In, Out  float64
		Priced   bool
	}
}

const connection = "/api/assistant/connection"

// connect does something with the connection.
func (a advice) connect(who string, want int, pairs ...string) link {
	a.t.Helper()
	form := url.Values{}
	for i := 0; i < len(pairs); i += 2 {
		form.Add(pairs[i], pairs[i+1])
	}
	r := httptest.NewRequest("POST", "http://localhost"+connection, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Authorization", "Bearer "+who)
	r.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != want {
		a.t.Fatalf("%s: %d %s", who, w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "test-key") {
		a.t.Fatal("the key came back:", w.Body.String())
	}
	var x link
	json.Unmarshal(w.Body.Bytes(), &x)
	return x
}

func connecting(t *testing.T, x speaking, o bk.Options) (advice, *standIn) {
	s := &standIn{t: t, key: goodKey}
	x.stand(s)
	s.Server = httptest.NewServer(s)
	t.Cleanup(s.Close)
	o.ModelAddresses = map[string]string{x.id: s.URL}
	a := advice{chatting(t, o, advised()...), nil}
	a.token = "root"
	a.do("POST", "/api/limits", `{"lim_money":10}`, 200)
	return a, s
}

// Set BK_TALK_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestProviderAnthropic(t *testing.T)  { provided(t, speakers[0]) }
func TestProviderOpenAI(t *testing.T)     { provided(t, speakers[1]) }
func TestProviderGoogle(t *testing.T)     { provided(t, speakers[2]) }
func TestProviderOpenRouter(t *testing.T) { provided(t, speakers[3]) }

func provided(t *testing.T, x speaking) {
	a, s := connecting(t, x, bk.Options{})
	a.tell("ada", 403, "text", "Which deals are open?") // nothing answers yet
	a.connect("ada", 403, "do", "key", "provider", x.id, "key", goodKey)
	a.connect("root", 422, "do", "key", "provider", x.id, "key", "test-key-wrong-one")
	if s.seen != 1 {
		t.Fatal("asked", s.seen)
	}
	got := a.connect("root", 200, "do", "key", "provider", x.id, "key", " "+goodKey+"\n")
	if x.id == "openrouter" {
		if got.Model != "" || len(got.Models) != 2 {
			t.Fatalf("%+v", got)
		}
		got = a.connect("root", 200, "do", "model", "model", x.model)
	}
	if got.Provider != x.id || got.Model != x.model || got.End != "abcd" || len(got.Models) < 2 || got.By == "" {
		t.Fatalf("%+v", got)
	}

	// A question, a look and an answer.
	s.will(x.looks, x.says)
	y := a.ask("ada", "Which deals are open?")
	if y.String() != "idle|question:Which deals are open?|look:Read deals|answer:One deal: DEA-1." {
		t.Fatal(y)
	}
	if second := asText(s.asked(1)); !strings.Contains(second, x.thought) || !strings.Contains(second, "Boats") {
		t.Fatal("the model does not get back what it thought or found:", second)
	}
	if asText(s.asked(0)["tools"]) != asText(s.asked(1)["tools"]) {
		t.Fatal("the tools changed on the way")
	}
	found, money := regexp.MustCompile(`spent ([0-9.e-]+)\.`).FindStringSubmatch(a.page("root", "/deals")), 0.0
	if found != nil {
		money, _ = strconv.ParseFloat(found[1], 64)
	}
	if math.Abs(money-x.costs) > 1e-9 {
		t.Fatal("it cost", found, "and not", x.costs)
	}

	// A change, which the conversation goes on from with an old memory.
	s.will(x.proposes)
	y = a.ask("ada", "Win it", "chat", fmt.Sprint(y.ID))
	if y.State != "waiting" {
		t.Fatal(y)
	}
	if first := asText(s.asked(0)); strings.Contains(first, "Boats") || strings.Contains(first, x.thought) {
		t.Fatal("an old question kept what was found:", first)
	}
	s.will("529|{}", x.says)
	a.tell("ada", 200, "chat", fmt.Sprint(y.ID), "turn", fmt.Sprint(y.Items[len(y.Items)-1].ID), "do", "approve")
	if y = a.see("ada", y.ID); !strings.Contains(y.String(), "=done") || !strings.HasSuffix(y.String(), "answer:One deal: DEA-1.") {
		t.Fatal(y)
	}

	// What goes wrong is said in words, without the key.
	for next, want := range map[string]string{
		x.short:   "not complete",
		x.refuses: "does not want to answer",
		`401|{"error":{"message":"wrong key ` + goodKey + `"}}`: "does not accept the key",
		`402|{"error":{"code":402}}`:                            "no credit left",
		`400|{"error":{"type":"invalid_request_error"}}`:        "did not take this question",
		`404|{}`: "does not offer this model",
		`<html>`: "makes no sense",
	} {
		s.will(next)
		y = a.ask("ada", "And now?")
		if last := y.Items[len(y.Items)-1]; y.State != "idle" || last.Kind != "problem" || !strings.Contains(last.Text, want) || strings.Contains(last.Text, "key-") {
			t.Errorf("%s gives %v", next, y)
		}
	}

	// Another model, a new list, and the end of it.
	if got = a.connect("root", 200, "do", "model", "model", x.again); got.Model != x.again {
		t.Fatalf("%+v", got)
	}
	a.connect("root", 422, "do", "model", "model", "no-such-model")
	if got = a.connect("root", 200, "do", "models"); got.Model != x.again || len(got.Models) < 2 {
		t.Fatalf("%+v", got)
	}
	a.token = "root"
	for _, path := range []string{connection, "/api/snapshot", "/api/history"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "http://localhost"+path, nil)
		r.Header.Set("Authorization", "Bearer root")
		a.h.ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), "test-key") {
			t.Error("the key is in", path)
		}
	}
	a.connect("root", 200, "do", "disconnect")
	a.tell("ada", 403, "text", "Still there?")
}

// A model without a known price needs one, or the budget could not count.
func TestModelNeedsAPrice(t *testing.T) {
	a, s := connecting(t, speakers[0], bk.Options{})
	a.connect("root", 200, "do", "key", "provider", "anthropic", "key", goodKey)
	a.connect("root", 422, "do", "model", "model", "claude-next-9")
	a.connect("root", 422, "do", "model", "model", "claude-next-9", "in", "3")
	a.connect("root", 422, "do", "model", "model", "claude-next-9", "in", "3", "out", "much")
	a.connect("root", 200, "do", "model", "model", "claude-next-9", "in", "1000", "out", "9000")
	s.will(speakers[0].says)
	a.ask("ada", "Which deals are open?") // costs 5.30 of 10
	s.will(speakers[0].says)
	a.ask("ada", "Which deals are open?")
	a.tell("ada", 422, "text", "Once more")
	// A new key keeps the model and what it costs.
	if got := a.connect("root", 200, "do", "key", "provider", "anthropic", "key", goodKey); got.Model != "claude-next-9" {
		t.Fatalf("%+v", got)
	}
}

// The key is never on the disk as it is, and only its own server reads it.
func TestKeyIsKeptEncrypted(t *testing.T) {
	x := speakers[0]
	for _, privacy := range [][]byte{nil, []byte(strings.Repeat("k", 32))} {
		dir := chatFiles(t, advised()...)
		data := filepath.Join(t.TempDir(), "data")
		o := bk.Options{Dir: dir, File: filepath.Join(data, "state.json"), PrivacyKey: privacy}
		if os.Getenv("BK_TALK_TEST_DATABASE") != "" {
			t.Skip("this one is about files")
		}
		a, s := connecting(t, x, o)
		a.connect("root", 200, "do", "key", "provider", x.id, "key", goodKey)
		files, _ := os.ReadDir(data)
		found := false
		for _, f := range files {
			if f.IsDir() {
				continue
			}
			raw, e := os.ReadFile(filepath.Join(data, f.Name()))
			if e != nil {
				t.Fatal(e)
			}
			if strings.Contains(string(raw), "test-key") {
				t.Error("the key is in", f.Name())
			}
			if strings.HasPrefix(f.Name(), "assistant.") {
				found = true
				if info, _ := f.Info(); info.Mode().Perm() != 0600 {
					t.Error(f.Name(), info.Mode())
				}
			}
		}
		if !found {
			t.Fatal("nothing was kept")
		}
		// It is there after a new start.
		o.ModelAddresses = map[string]string{x.id: s.URL}
		b := advice{chatting(t, o), nil}
		s.will(x.says)
		if y := b.ask("ada", "Which deals are open?"); !strings.HasSuffix(y.String(), "One deal: DEA-1.") {
			t.Fatal(y)
		}
		// Without its secret, the file is worth nothing, and people read why.
		if privacy == nil {
			os.Remove(filepath.Join(data, "assistant.key"))
			c := advice{chatting(t, o), nil}
			if y := c.ask("ada", "Which deals are open?"); !strings.Contains(y.String(), "connect the assistant again") {
				t.Fatal(y)
			}
			c.connect("root", 200, "do", "key", "provider", x.id, "key", goodKey)
			s.will(x.says)
			c.ask("ada", "Which deals are open?")
		}
	}
}

// A provider that sends people elsewhere does not get the key there.
func TestKeyFollowsNoRedirect(t *testing.T) {
	x := speakers[1]
	a, s := connecting(t, x, bk.Options{})
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("the key went to somebody else:", r.Header)
	}))
	defer other.Close()
	s.Config.Handler = http.RedirectHandler(other.URL, 307)
	a.connect("root", 422, "do", "key", "provider", x.id, "key", goodKey)
}
