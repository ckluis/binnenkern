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
	"time"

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
	// parts cuts an answer in the pieces that a stream of this provider has.
	parts func(whole map[string]any) []string
	cut   bool // the next stream ends too early
	// talks answers instead of next, for several people at the same time.
	talks func(w http.ResponseWriter, r *http.Request, x map[string]any) string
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
		if text, _ = strings.CutPrefix(text, "404|"); !ok || text != s.list[r.URL.RequestURI()] {
			w.WriteHeader(404)
		}
		io.WriteString(w, text)
		return
	}
	path, streams := s.path, false
	if r.URL.RequestURI() == strings.Replace(path, ":generateContent", ":streamGenerateContent", 1)+"?alt=sse" {
		streams, r.URL.RawQuery = true, ""
		path = r.URL.Path
	}
	if r.URL.Path != path || r.URL.RawQuery != "" || r.Header.Get("Content-Type") != "application/json" {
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
	text := ""
	if talks := s.talks; talks != nil {
		s.mu.Unlock()
		text = talks(w, r, x)
		s.mu.Lock()
	} else if len(s.next) == 0 {
		w.WriteHeader(500)
		return
	} else {
		text = s.next[0]
		s.next = s.next[1:]
	}
	fails := false
	if status, body, ok := strings.Cut(text, "|"); ok && len(status) == 3 {
		w.Header().Set("Retry-After", "0")
		code := 0
		fmt.Sscan(status, &code)
		w.WriteHeader(code)
		text, fails = body, true
	}
	var whole map[string]any
	if fails || x["stream"] != true && !streams || json.Unmarshal([]byte(text), &whole) != nil {
		io.WriteString(w, text)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	list := s.parts(whole)
	if s.cut {
		list = list[:len(list)-1]
	}
	for _, part := range list {
		io.WriteString(w, part+"\n\n")
	}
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

// halves cuts a text in two, in the middle of whatever it is.
func halves(v any) [2]string {
	text, _ := v.(string)
	r := []rune(text)
	return [2]string{string(r[:len(r)/2]), string(r[len(r)/2:])}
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
			s.parts = func(x map[string]any) []string {
				event := func(name string, v map[string]any) string {
					v["type"] = name
					return "event: " + name + "\ndata: " + asText(v)
				}
				usage, _ := x["usage"].(map[string]any)
				start := map[string]any{}
				for k, v := range usage {
					start[k] = v
				}
				start["output_tokens"] = 1
				out := []string{event("message_start", map[string]any{"message": map[string]any{"role": "assistant", "content": []any{}, "stop_reason": nil, "usage": start}}), event("ping", map[string]any{})}
				for i, y := range items(x["content"]) {
					empty, deltas := map[string]any{}, []map[string]any{}
					for k, v := range y {
						empty[k] = v
					}
					more := func(kind, key string, v any) {
						for _, half := range halves(v) {
							deltas = append(deltas, map[string]any{"type": kind, key: half})
						}
					}
					switch y["type"] {
					case "text":
						empty["text"] = ""
						more("text_delta", "text", y["text"])
					case "thinking":
						empty["thinking"], empty["signature"] = "", ""
						more("thinking_delta", "thinking", y["thinking"])
						deltas = append(deltas, map[string]any{"type": "signature_delta", "signature": y["signature"]})
					case "tool_use":
						empty["input"] = map[string]any{}
						more("input_json_delta", "partial_json", asText(y["input"]))
					}
					out = append(out, event("content_block_start", map[string]any{"index": i, "content_block": empty}))
					for _, d := range deltas {
						out = append(out, event("content_block_delta", map[string]any{"index": i, "delta": d}))
					}
					out = append(out, event("content_block_stop", map[string]any{"index": i}))
				}
				return append(out, event("message_delta", map[string]any{"delta": map[string]any{"stop_reason": x["stop_reason"]}, "usage": map[string]any{"output_tokens": usage["output_tokens"]}}), event("something_new", map[string]any{}), event("message_stop", map[string]any{}))
			}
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
			s.parts = func(x map[string]any) []string {
				event := func(name string, v map[string]any) string {
					v["type"] = name
					return "event: " + name + "\ndata: " + asText(v)
				}
				out := []string{event("response.created", map[string]any{"response": map[string]any{"status": "in_progress"}})}
				for i, y := range items(x["output"]) {
					for j, z := range items(y["content"]) {
						if z["type"] == "output_text" {
							for _, half := range halves(z["text"]) {
								out = append(out, event("response.output_text.delta", map[string]any{"output_index": i, "content_index": j, "delta": half}))
							}
						}
					}
				}
				return append(out, event("response."+x["status"].(string), map[string]any{"response": x}))
			}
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
			s.parts = func(x map[string]any) []string {
				all := items(x["candidates"])
				if len(all) == 0 {
					return []string{"data: " + asText(x)}
				}
				var out []string
				content, _ := all[0]["content"].(map[string]any)
				for _, part := range items(content["parts"]) {
					out = append(out, "data: "+asText(map[string]any{"candidates": []any{map[string]any{"content": map[string]any{"role": "model", "parts": []any{part}}}}, "usageMetadata": map[string]any{"promptTokenCount": 1, "candidatesTokenCount": 1}}))
				}
				return append(out, "data: "+asText(map[string]any{"candidates": []any{map[string]any{"content": map[string]any{"role": "model", "parts": []any{}}, "finishReason": all[0]["finishReason"]}}, "usageMetadata": x["usageMetadata"]}))
			}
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
			s.parts = func(x map[string]any) []string {
				piece := func(delta map[string]any, finish any) string {
					return "data: " + asText(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
				}
				one := items(x["choices"])[0]
				m := one["message"].(map[string]any)
				out := []string{": OPENROUTER PROCESSING", piece(map[string]any{"role": "assistant", "content": ""}, nil)}
				if x := m["reasoning_details"]; x != nil {
					out = append(out, piece(map[string]any{"content": nil, "reasoning_details": x}, nil))
				}
				for _, half := range halves(m["content"]) {
					out = append(out, piece(map[string]any{"content": half}, nil))
				}
				for i, c := range items(m["tool_calls"]) {
					f := c["function"].(map[string]any)
					cut := halves(f["arguments"])
					out = append(out, piece(map[string]any{"tool_calls": []any{map[string]any{"index": i, "id": c["id"], "type": "function", "function": map[string]any{"name": f["name"], "arguments": cut[0]}}}}, nil),
						piece(map[string]any{"tool_calls": []any{map[string]any{"index": i, "function": map[string]any{"arguments": cut[1]}}}}, nil))
				}
				return append(out, piece(map[string]any{}, one["finish_reason"]), "data: "+asText(map[string]any{"choices": []any{}, "usage": x["usage"]}), "data: [DONE]")
			}
			// Everybody can read the whole list. The one of a key leaves out what
			// the settings of its account block, and holds models without tools.
			large, small, auto := `{"id":"maker/large","name":"Maker: Large","supported_parameters":["max_tokens","tools"],"pricing":{"prompt":"0.000002","completion":"0.00001"}}`, `{"id":"maker/small","name":"Maker: Small","supported_parameters":["tools"],"pricing":{"prompt":"0","completion":"0"}}`, `{"id":"router/auto","name":"Auto","supported_parameters":["tools"],"pricing":{"prompt":"-1","completion":"-1"}}`
			blocked, plain := `{"id":"other/blocked","name":"Other: Blocked","supported_parameters":["tools"],"pricing":{"prompt":"0.000001","completion":"0.000001"}}`, `{"id":"maker/plain","name":"Maker: Plain","supported_parameters":["max_tokens"],"pricing":{"prompt":"0","completion":"0"}}`
			s.list = map[string]string{"/api/v1/key": `{"data":{"label":"x","limit":null}}`, "/api/v1/models?supported_parameters=tools": `{"data":[` + strings.Join([]string{large, small, auto, blocked}, ",") + `]}`,
				"/api/v1/models/user": `{"data":[` + strings.Join([]string{large, plain, small, auto}, ",") + `]}`}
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
		`401|{"error":{"message":"wrong key ` + goodKey + `"}}`:                   "does not accept the key",
		`402|{"error":{"code":402}}`:                                              "no credit left",
		`400|{"error":{"type":"invalid_request_error"}}`:                          "did not take this question",
		`403|{"error":{"code":"model_not_found","type":"invalid_request_error"}}`: "may not use this model",
		`404|{}`: map[bool]string{true: "no provider is left for it", false: "does not offer this model"}[x.id == "openrouter"],
		`<html>`: "makes no sense",
	} {
		s.will(next)
		y = a.ask("ada", "And now?")
		if last := y.Items[len(y.Items)-1]; y.State != "idle" || last.Kind != "problem" || !strings.Contains(last.Text, want) || strings.Contains(last.Text, "key-") {
			t.Errorf("%s gives %v", next, y)
		}
	}

	// A text is written in one go for a program, and in pieces for a page.
	s.will(x.says, x.says)
	if got := a.help("ada", 200, "do", "shorter", "text", "x"); !strings.Contains(got, `"One deal: DEA-1."`) {
		t.Fatal(got)
	}
	if more, last := a.write("ada", 200, "do", "shorter", "text", "x"); more != "One deal: DEA-1." || last["text"] != more {
		t.Fatalf("%q %v", more, last)
	}
	if one, two := s.asked(0), s.asked(1); x.id != "google" && (one["stream"] != nil || two["stream"] != true) {
		t.Fatal(one["stream"], two["stream"])
	}
	// A stream that ends too early is no answer.
	s.cut = true
	s.will(x.says)
	y = a.ask("ada", "And now?")
	if last := y.Items[len(y.Items)-1]; last.Kind != "problem" || !strings.Contains(last.Text, "did not arrive whole") {
		t.Fatal(y)
	}
	s.cut = false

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

// The account of a company at OpenRouter can block providers, or allow only
// those that keep nothing. Then a model is not offered, and a refusal says why.
func TestOpenRouterFollowsTheAccount(t *testing.T) {
	x := speakers[3]
	a, s := connecting(t, x, bk.Options{})
	const all = "/api/v1/models/user"
	const settings = "https://openrouter.ai/settings/privacy"
	refused := func(want string, pairs ...string) {
		t.Helper()
		form := url.Values{}
		for i := 0; i < len(pairs); i += 2 {
			form.Add(pairs[i], pairs[i+1])
		}
		r := httptest.NewRequest("POST", "http://localhost"+connection, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Authorization", "Bearer root")
		r.Header.Set("Accept", "application/json")
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		if w.Code != 422 || !strings.Contains(w.Body.String(), want) || strings.Contains(w.Body.String(), "test-key") {
			t.Errorf("%v: %d %s, wanted %q", pairs[:2], w.Code, w.Body.String(), want)
		}
	}
	ids := func(x link) (out string) {
		for _, y := range x.Models {
			out += y.ID + " "
		}
		return
	}
	usual := s.list[all]

	// Nothing is left, or nothing that can look things up.
	for _, none := range []string{`{"data":[]}`, `{"data":[{"id":"maker/plain","supported_parameters":["max_tokens"],"pricing":{"prompt":"0","completion":"0"}}]}`} {
		s.list[all] = none
		refused(settings, "do", "key", "provider", x.id, "key", goodKey)
	}
	s.list[all] = `404|{"error":{"message":"No endpoints found supporting your guardrail restrictions.","code":404}}`
	refused(settings, "do", "key", "provider", x.id, "key", goodKey)
	refused("does not accept this key", "do", "key", "provider", x.id, "key", "test-key-wrong-one")

	s.list[all] = usual
	if got := ids(a.connect("root", 200, "do", "key", "provider", x.id, "key", goodKey)); got != "maker/large maker/small " {
		t.Fatal("offered", got)
	}
	a.connect("root", 422, "do", "model", "model", "other/blocked")

	// The account changes later. The choice is checked, and the list follows.
	s.list[all] = strings.Replace(usual, `"maker/small"`, `"maker/tiny"`, 1)
	refused("block Maker: Small", "do", "model", "model", "maker/small")
	r := httptest.NewRequest("GET", "http://localhost"+connection, nil)
	r.Header.Set("Authorization", "Bearer root")
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if strings.Contains(w.Body.String(), "maker/small") || !strings.Contains(w.Body.String(), "maker/tiny") {
		t.Error("the old list stayed:", w.Body.String())
	}
	a.connect("root", 200, "do", "model", "model", "maker/large")

	// A question that is refused names the reason and the place to change it.
	for next, want := range map[string]string{
		`{"error":{"message":"No allowed providers are available for the selected model. Providers serving maker/large: other, third, but your account's allowed-providers setting permits only: stealth, cerebras. To change your allowed providers, visit: https://openrouter.ai/settings/privacy.","code":404,"metadata":{"failed_routing_step":"Filter by Allowed Providers"}}}`: "block every provider of this model",
		`{"error":{"message":"Nobody is left.","code":404,"metadata":{"failed_routing_step":"Filter by Allowed Providers"}}}`: "block every provider of this model",
		`{"error":{"message":"0 endpoints out of 3 requested are available matching your guardrail restrictions and data policy. We removed them for the following reasons (an endpoint may have matched multiple reasons):\nProvider ZDR not verified (account settings): 3 endpoints excluded; configurable at https://openrouter.ai/settings/privacy\nZDR violation (account settings): 1 endpoint excluded","code":404,"metadata":{"failed_routing_step":"Filter by Guardrails"}}}`: "only providers that keep no data",
		`{"error":{"message":"No endpoints found matching your data policy (Zero data retention)","code":404}}`:        "only providers that keep no data",
		`{"error":{"message":"Nobody is left.","code":404,"metadata":{"failed_routing_step":"Filter by Guardrails"}}}`: "may allow only some providers",
		`{"error":{"message":"No endpoints found for maker/large.","code":404}}`:                                       "no provider is left for it",
	} {
		s.will("404|" + next)
		y := a.ask("ada", "And now?")
		if last := y.Items[len(y.Items)-1]; last.Kind != "problem" || !strings.Contains(last.Text, want) || !strings.Contains(last.Text, settings) {
			t.Errorf("%s gives %v", next, last)
		}
	}
	s.will(`404|{"error":{"code":404,"message":"No endpoints found that support tool use."}}`)
	y := a.ask("ada", "And now?")
	if last := y.Items[len(y.Items)-1]; !strings.Contains(last.Text, "cannot look things up") || strings.Contains(last.Text, settings) {
		t.Error(last)
	}
}

// Claude behind OpenRouter keeps what it read when it is asked to, and then the
// next question costs less. Other models get no such words.
func TestOpenRouterKeepsWhatClaudeRead(t *testing.T) {
	x := speakers[3]
	a, s := connecting(t, x, bk.Options{})
	const all = "/api/v1/models/user"
	s.list[all] = strings.Replace(s.list[all], "maker/small", "anthropic/claude-new", 1)
	a.connect("root", 200, "do", "key", "provider", x.id, "key", goodKey)
	if got := a.connect("root", 200, "do", "key", "provider", x.id, "key", goodKey); got.Model != "" {
		t.Error("chosen by itself:", got.Model)
	}
	s.list[all] = strings.Replace(s.list[all], "anthropic/claude-new", "anthropic/claude-sonnet-5.6", 1)
	if got := a.connect("root", 200, "do", "key", "provider", x.id, "key", goodKey); got.Model != "anthropic/claude-sonnet-5.6" {
		t.Error("not chosen:", got.Model)
	}
	kept := func(i int) (out string) {
		for _, y := range items(s.asked(i)["messages"]) {
			out += y["role"].(string)
			if list := items(y["content"]); len(list) > 0 {
				if len(list) != 1 || list[0]["type"] != "text" || list[0]["text"] == "" || asText(list[0]["cache_control"]) != `{"type":"ephemeral"}` {
					t.Error(y)
				}
				out += "+"
			}
			out += " "
		}
		return
	}
	for model, want := range map[string][2]string{
		"anthropic/claude-sonnet-5.6": {"system+ user+ ", "system+ user assistant tool+ "},
		"maker/large":                 {"system user ", "system user assistant tool "},
	} {
		a.connect("root", 200, "do", "model", "model", model)
		s.will(x.looks, x.says)
		if y := a.ask("ada", "Which deals are open?"); y.State != "idle" || !strings.HasSuffix(y.String(), "One deal: DEA-1.") {
			t.Fatal(y)
		}
		if got := [2]string{kept(0), kept(1)}; got != want {
			t.Errorf("%s keeps %q", model, got)
		}
		if raw := asText(s.asked(1)); !strings.Contains(raw, "Boats") {
			t.Error("what it found is gone:", raw)
		}
	}
}

// Four people ask at the same moment. Each gets the answer to the own question,
// everything is counted, and nobody goes on when the budget is used.
func TestSeveralPeopleAskAtOnce(t *testing.T) {
	x := speakers[3]
	a, s := connecting(t, x, bk.Options{})
	a.connect("root", 200, "do", "key", "provider", x.id, "key", goodKey)
	a.connect("root", 200, "do", "model", "model", x.model)
	people := []string{"root", "ada", "bo", "cy"}
	round := func(answer string) map[string]string {
		var here sync.WaitGroup
		here.Add(len(people))
		s.mu.Lock()
		s.got = nil
		s.talks = func(_ http.ResponseWriter, _ *http.Request, x map[string]any) string {
			here.Done()
			here.Wait() // nobody is answered before all have asked
			said := items(x["messages"])
			return strings.Replace(answer, "WHO", said[len(said)-1]["content"].(string), 1)
		}
		s.mu.Unlock()
		ids := map[string]int{}
		for _, who := range people {
			ids[who] = a.tell(who, 200, "text", "I am "+who).ID
		}
		out := map[string]string{}
		for _, who := range people {
			out[who] = a.see(who, ids[who]).String()
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if len(s.got) != len(people) {
			t.Errorf("the model was asked %d times", len(s.got))
		}
		return out
	}
	spent := func() string {
		return fmt.Sprint(regexp.MustCompile(`spent ([0-9.e-]+)\.`).FindStringSubmatch(a.page("root", "/deals")))
	}
	for who, got := range round(`{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"Hello, WHO"}}],"usage":{"cost":0.5}}`) {
		if got != "idle|question:I am "+who+"|answer:Hello, I am "+who {
			t.Error(who, got)
		}
	}
	if got := spent(); got != "[spent 2. 2]" {
		t.Error(got)
	}
	// All four were let in, and each takes one step. Then it is over for all.
	for who, got := range round(strings.Replace(x.looks, `"cost":0.02`, `"cost":9`, 1)) {
		if !strings.HasSuffix(got, "problem:The assistant has used its budget for this month. An administrator can raise it.") {
			t.Error(who, got)
		}
	}
	if got := spent(); got != "[spent 38. 38]" {
		t.Error(got)
	}
	for _, who := range people {
		a.tell(who, 422, "text", "And now?")
	}
}

// Who stops an answer stops the provider as well, in the middle of a word.
func TestStoppedAnswerStopsTheProvider(t *testing.T) {
	x := speakers[3]
	a, s := connecting(t, x, bk.Options{})
	a.connect("root", 200, "do", "key", "provider", x.id, "key", goodKey)
	a.connect("root", 200, "do", "model", "model", x.model)
	begun, gone := make(chan bool), make(chan bool)
	s.mu.Lock()
	s.talks = func(w http.ResponseWriter, r *http.Request, _ map[string]any) string {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"One de\"}}]}\n\n")
		w.(http.Flusher).Flush()
		close(begun)
		<-r.Context().Done()
		close(gone)
		return ""
	}
	s.mu.Unlock()
	id := a.tell("ada", 200, "text", "Which deals are open?").ID
	<-begun
	if y := a.tell("ada", 200, "chat", fmt.Sprint(id), "do", "stop"); y.String() != "idle|question:Which deals are open?|problem:Stopped." {
		t.Fatal(y)
	}
	select {
	case <-gone:
	case <-time.After(10 * time.Second):
		t.Fatal("the provider still writes")
	}
	s.mu.Lock()
	s.talks = nil
	s.mu.Unlock()
	s.will(x.says)
	if y := a.ask("ada", "Go on", "chat", fmt.Sprint(id)); !strings.HasSuffix(y.String(), "problem:Stopped.|question:Go on|answer:One deal: DEA-1.") {
		t.Fatal(y)
	}
}

// A model without a known price needs one, or the budget could not count.
func TestModelNeedsAPrice(t *testing.T) {
	a, s := connecting(t, speakers[0], bk.Options{})
	a.connect("root", 200, "do", "key", "provider", "anthropic", "key", goodKey)
	a.connect("root", 422, "do", "model", "model", "claude-next-9")
	a.connect("root", 422, "do", "model", "model", "claude-next-9", "in", "3")
	a.connect("root", 422, "do", "model", "model", "claude-next-9", "in", "3", "out", "much")
	for _, price := range []string{"-3", "10001", "NaN", "Inf"} {
		a.connect("root", 422, "do", "model", "model", "claude-next-9", "in", price, "out", price)
	}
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
