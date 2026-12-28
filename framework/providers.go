package binnenkern

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// provider is a company that runs language models. The assistant speaks to each
// in its own way, so that nothing in between has to understand them all.
type provider struct {
	id, name string
	base     string
	// keys is where a customer makes a key.
	keys   string
	sign   func(h http.Header, key string)
	models func(ctx context.Context, r *remote) ([]offered, error)
	answer func(ctx context.Context, r *remote, q ModelQuestion) (ModelAnswer, error)
}

var providers = []*provider{
	{"anthropic", "Anthropic", "https://api.anthropic.com", "https://platform.claude.com/settings/keys", func(h http.Header, key string) {
		h.Set("X-Api-Key", key)
		h.Set("Anthropic-Version", "2026-10-21")
	}, anthropicModels, anthropicAnswer},
	{"openai", "OpenAI", "https://api.openai.com", "https://platform.openai.com/api-keys", bearer, openaiModels, openaiAnswer},
	{"google", "Google", "https://generativelanguage.googleapis.com", "https://aistudio.google.com/apikey", func(h http.Header, key string) { h.Set("X-Goog-Api-Key", key) }, googleModels, googleAnswer},
	{"openrouter", "OpenRouter", "https://openrouter.ai", "https://openrouter.ai/settings/keys", bearer, openrouterModels, openrouterAnswer},
}

func bearer(h http.Header, key string) { h.Set("Authorization", "Bearer "+key) }

func providerOf(id string) *provider {
	for _, p := range providers {
		if p.id == id {
			return p
		}
	}
	return nil
}

// offered is a model that a key can use, with what a million tokens cost.
type offered struct {
	ID   string  `json:"id"`
	Name string  `json:"name"`
	In   float64 `json:"in,omitempty"`
	Out  float64 `json:"out,omitempty"`
}

// price is in dollars for a million tokens. Kept is what a part costs that the
// provider remembered from the question before, and Keeping what it takes to
// remember it. Above a number of tokens some models cost more.
type price struct {
	in, kept, keeping, out float64
	above                  int
	inAbove, outAbove      float64
}

// known are the prices of the providers on 2026-12-24, from
// platform.claude.com/docs/en/about-claude/pricing,
// developers.openai.com/api/docs/pricing and aistudio.google.com/docs/pricing.
// They do not tell them to programs. OpenRouter does.
var known = map[string]price{
	"claude-fable-5-2":  {8, 0.2, 10, 40, 0, 0, 0},
	"claude-fable-5-1":  {10, 0.25, 12.5, 50, 0, 0, 0},
	"claude-fable-5":    {10, 1, 12.5, 50, 0, 0, 0},
	"claude-opus-5-6":   {4, 0.2, 5, 20, 0, 0, 0},
	"claude-opus-5-5":   {4, 0.2, 5, 20, 0, 0, 0},
	"claude-opus-5":     {5, 0.5, 6.25, 25, 0, 0, 0},
	"claude-opus-4-8":   {5, 0.5, 6.25, 25, 0, 0, 0},
	"claude-opus-4-7":   {5, 0.5, 6.25, 25, 0, 0, 0},
	"claude-opus-4-6":   {5, 0.5, 6.25, 25, 0, 0, 0},
	"claude-opus-4-5":   {5, 0.5, 6.25, 25, 0, 0, 0},
	"claude-sonnet-5-6": {2, 0.1, 2.5, 10, 0, 0, 0},
	"claude-sonnet-5-5": {2, 0.1, 2.5, 10, 0, 0, 0},
	"claude-sonnet-5":   {2, 0.2, 2.5, 10, 0, 0, 0},
	"claude-sonnet-4-6": {3, 0.3, 3.75, 15, 0, 0, 0},
	"claude-haiku-5-5":  {0.1, 0.01, 0.125, 0.5, 100_000, 5, 5},
	"claude-haiku-4-5":  {1, 0.1, 1.25, 5, 0, 0, 0},

	"gpt-6.3-astra": {8, 0.4, 10, 40, 272_000, 2, 1.5},
	"gpt-6.2-astra": {8, 0.4, 10, 40, 272_000, 2, 1.5},
	"gpt-6-astra":   {10, 1, 12.5, 50, 272_000, 2, 1.5},
	"gpt-6.2-sol":   {2, 0.1, 2.5, 10, 272_000, 2, 1.5},
	"gpt-6.1-sol":   {2, 0.1, 2.5, 10, 272_000, 2, 1.5},
	"gpt-6-sol":     {2, 0.2, 2.5, 10, 272_000, 2, 1.5},
	"gpt-6.1-terra": {1, 0.05, 1.25, 5, 272_000, 2, 1.5},
	"gpt-6-luna":    {0.1, 0.01, 0.125, 0.5, 272_000, 2, 1.5},
	"gpt-5.6-sol":   {5, 0.5, 6.25, 30, 272_000, 2, 1.5},
	"gpt-5.6-terra": {2, 0.2, 2.5, 12, 272_000, 2, 1.5},
	"gpt-5.6-luna":  {0.2, 0.02, 0.25, 1.2, 272_000, 2, 1.5},
	"gpt-5.5":       {5, 0.5, 5, 30, 272_000, 2, 1.5},
	"gpt-5.4":       {2.5, 0.25, 2.5, 15, 272_000, 2, 1.5},

	// These two cost half until the end of 2026.
	"gemini-3.8-flash":       {1.5, 0.15, 1.5, 7.5, 0, 0, 0},
	"gemini-3.6-flash":       {1.5, 0.15, 1.5, 7.5, 0, 0, 0},
	"gemini-4-carbon":        {4, 0.2, 5, 20, 0, 0, 0},
	"gemini-4-neon":          {3, 0.15, 3.75, 15, 0, 0, 0},
	"gemini-4-hydrogen":      {1.5, 0.075, 1.875, 7.5, 0, 0, 0},
	"gemini-helium":          {1.5, 0.075, 1.875, 7.5, 0, 0, 0},
	"gemini-3.5-flash-lite":  {0.3, 0.03, 0.3, 2.5, 0, 0, 0},
	"gemini-3.1-pro-preview": {2, 0.2, 2, 12, 200_000, 2, 1.5},
	"gemini-3.1-flash-lite":  {0.25, 0.025, 0.25, 1.5, 0, 0, 0},
	"gemini-3-flash-preview": {0.5, 0.05, 0.5, 3, 0, 0, 0},
}

var datedModel = regexp.MustCompile(`-(\d{8}|\d{4}-\d{2}-\d{2})$`)

func priceOf(model string) (price, bool) {
	p, ok := known[model]
	if !ok {
		p, ok = known[datedModel.ReplaceAllString(model, "")]
	}
	return p, ok
}

// cost of an answer. All tokens that were read count for the limit above which
// a model costs more.
func (p price) cost(fresh, kept, keeping, written int) float64 {
	in, out := 1.0, 1.0
	if p.above > 0 && fresh+kept+keeping > p.above {
		in, out = p.inAbove, p.outAbove
	}
	return (in*(float64(fresh)*p.in+float64(kept)*p.kept+float64(keeping)*p.keeping) + out*float64(written)*p.out) / 1e6
}

// remote is a model at a provider, used with the key of one company.
type remote struct {
	*provider
	key, model, title string
	price             price
	at                string // the address, when it is not the usual one
}

func (r *remote) Name() string { return cmp.Or(r.title, r.model) }
func (r *remote) Answer(ctx context.Context, q ModelQuestion) (ModelAnswer, error) {
	return r.answer(ctx, r, q)
}

const (
	mostWritten = 25000 // tokens of one answer, thinking included
	mostReply   = 16 << 20
	// A stream repeats much around every word.
	mostStreamed = 128 << 20
)

// modelTrouble is what people read when a provider does not answer. Detail is
// for the log, and holds neither the key nor words of the conversation.
type modelTrouble struct{ text, detail string }

func (e *modelTrouble) Error() string { return e.detail }

// providerClient follows no other address, because the key would go along.
var providerClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func pause(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// call asks the provider something and reads the whole answer.
func (r *remote) call(ctx context.Context, method, path string, in, out any) error {
	res, e := r.ask(ctx, method, path, in)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	return r.whole(ctx, res, out)
}

func (r *remote) whole(ctx context.Context, res *http.Response, out any) error {
	raw, e := io.ReadAll(io.LimitReader(res.Body, mostReply+1))
	if e != nil || len(raw) > mostReply {
		return r.cut(ctx)
	}
	if json.Unmarshal(raw, out) != nil {
		return &modelTrouble{r.name + " gave an answer that makes no sense. Try again in a moment.", "no JSON from " + r.name}
	}
	return nil
}

func (r *remote) cut(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return cutAnswer{&modelTrouble{"The answer of " + r.name + " did not arrive whole. Try again in a moment.", "cut answer of " + r.name}}
}

type cutAnswer struct{ *modelTrouble }

func (e cutAnswer) Unwrap() error { return e.modelTrouble }

// stream asks the provider something and hands on each piece of the answer as
// it arrives, until piece says that it was the last. A provider that answers in
// one go fills out, and stream says so.
func (r *remote) stream(ctx context.Context, path string, in, out any, piece func(raw []byte) (done bool, e error)) (whole bool, e error) {
	res, e := r.ask(ctx, "POST", path, in)
	if e != nil {
		return false, e
	}
	defer res.Body.Close()
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		return true, r.whole(ctx, res, out)
	}
	lines := bufio.NewScanner(io.LimitReader(res.Body, mostStreamed))
	lines.Buffer(make([]byte, 0, 64<<10), mostReply)
	var data []byte
	for more := true; more; {
		more = lines.Scan()
		line := lines.Bytes()
		if more && len(line) > 0 {
			if text, ok := bytes.CutPrefix(line, []byte("data:")); ok {
				if len(data) > 0 {
					data = append(data, '\n')
				}
				data = append(data, bytes.TrimPrefix(text, []byte(" "))...)
			}
			continue
		}
		// An empty line ends an event, and so does the end of the stream.
		if len(data) == 0 {
			continue
		}
		done, e := piece(data)
		if e != nil || done {
			return false, e
		}
		data = data[:0]
	}
	return false, r.cut(ctx)
}

// broke is trouble that comes in the middle of a stream, where no status says
// what kind it is.
func (r *remote) broke(raw []byte) error {
	var x struct {
		Error struct {
			Type string
			Code any
		} `json:"error"`
		Code any
	}
	json.Unmarshal(raw, &x)
	status := 500
	if n, ok := x.Error.Code.(float64); ok && n >= 400 && n < 600 {
		status = int(n)
	}
	switch kind := cmp.Or(errorWord(x.Error.Type), errorWord(x.Error.Code), errorWord(x.Code)); kind {
	case "rate_limit_error", "rate_limit_exceeded":
		status = 429
	case "insufficient_quota":
		status = 402
	}
	return r.trouble(status, raw)
}

// ask sends a question, and again when the provider is busy.
func (r *remote) ask(ctx context.Context, method, path string, in any) (*http.Response, error) {
	var body []byte
	if in != nil {
		var e error
		if body, e = json.Marshal(in); e != nil {
			return nil, e
		}
	}
	for try := 1; ; try++ {
		req, e := http.NewRequestWithContext(ctx, method, cmp.Or(r.at, r.base)+path, bytes.NewReader(body))
		if e != nil {
			return nil, &modelTrouble{"The assistant is not set up well. An administrator can look at it.", "wrong address of " + r.name}
		}
		r.sign(req.Header, r.key)
		req.Header.Set("Content-Type", "application/json")
		res, e := providerClient.Do(req)
		if e != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, &modelTrouble{r.name + " cannot be reached right now. Try again in a moment.", "no connection with " + r.name}
		}
		if res.StatusCode == 200 {
			return res, nil
		}
		raw, e := io.ReadAll(io.LimitReader(res.Body, mostReply+1))
		res.Body.Close()
		if e != nil || len(raw) > mostReply {
			return nil, r.cut(ctx)
		}
		trouble := r.trouble(res.StatusCode, raw)
		if !slices.Contains([]int{408, 429, 500, 502, 503, 504, 529}, res.StatusCode) || try == 3 || errors.Is(trouble, errNoCredit) {
			return nil, trouble
		}
		delay := time.Duration(try*try) * time.Second
		if s, e := strconv.ParseFloat(res.Header.Get("Retry-After"), 64); e == nil && s >= 0 {
			delay = time.Duration(min(s, 3600) * float64(time.Second))
		}
		if delay > 20*time.Second {
			return nil, trouble
		}
		if e := pause(ctx, delay); e != nil {
			return nil, e
		}
	}
}

var errNoCredit = errors.New("no credit")

type noCredit struct{ *modelTrouble }

func (noCredit) Is(e error) bool { return e == errNoCredit }
func (e noCredit) Unwrap() error { return e.modelTrouble }
func errorWord(v any) string     { s, _ := v.(string); return wordOnly.FindString(s) }

// wordOnly keeps the names of errors out of which nobody can read a question.
var wordOnly = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,60}$`)

func (r *remote) trouble(status int, raw []byte) error {
	var x struct {
		Error struct {
			Type, Message string
			Code, Status  any
			Metadata      struct {
				Limit string `json:"limit_source"`
				Step  string `json:"failed_routing_step"`
			}
		} `json:"error"`
	}
	json.Unmarshal(raw, &x)
	kind := cmp.Or(errorWord(x.Error.Type), errorWord(x.Error.Code), errorWord(x.Error.Status))
	t := &modelTrouble{detail: strings.TrimSpace(fmt.Sprintf("%s answered %d %s", r.name, status, kind))}
	message := strings.ToLower(x.Error.Message)
	switch {
	case status == 402, errorWord(x.Error.Code) == "insufficient_quota", strings.Contains(message, "credit balance is too low"):
		t.text = "The account of your company at " + r.name + " has no credit left."
		return noCredit{t}
	case status == 403 && x.Error.Metadata.Limit != "":
		t.text = "The limit that your company set at " + r.name + " is used up. An administrator can raise it there."
	case status == 403:
		t.text = "The key of your company at " + r.name + " may not use this model. An administrator can choose another one, or look at the settings of the key there."
	case status == 401, status == 400 && (strings.Contains(message, "api key not valid") || strings.Contains(message, "api_key_invalid")):
		t.text = r.name + " does not accept the key of your company. An administrator can connect the assistant again."
	case status == 404 && r.id == "openrouter":
		t.text = blockedAt(strings.ToLower(x.Error.Metadata.Step), message)
	case status == 404:
		t.text = r.name + " does not offer this model to your company. An administrator can choose another one."
	case status == 429:
		t.text = r.name + " gets too many questions from your company at the moment. Try again in a minute."
	case status >= 500:
		t.text = r.name + " is busy or has a fault. Try again in a moment."
	case status == 413:
		t.text = "This conversation is too long for the model. Start a new one."
	default:
		t.text = r.name + " did not take this question. Start a new conversation, or ask an administrator to choose another model."
	}
	return t
}

// openrouterSettings is where a company allows providers, and says what they
// may keep. Both decide which models it can use.
const openrouterSettings = "https://openrouter.ai/settings/privacy"

// blockedAt says why OpenRouter found nobody to run a model. It names the
// step that left no provider. The words are for more detail, and for an answer
// without a step. An unknown one gives the general reason.
func blockedAt(step, message string) string {
	switch {
	case strings.Contains(message, "tool use"), strings.Contains(message, "requested parameters"):
		return "This model cannot look things up at any provider that your company can use. An administrator can choose another one."
	case step == "filter by allowed providers", strings.Contains(message, "allowed providers"):
		return fmt.Sprintf("The settings of your company at OpenRouter block every provider of this model. An administrator can change that at %s, or choose another model.", openrouterSettings)
	case strings.Contains(message, "zdr"), strings.Contains(message, "data retention"):
		return fmt.Sprintf("The settings of your company at OpenRouter allow only providers that keep no data, and none that they allow has this model. An administrator can change that at %s, or choose another model.", openrouterSettings)
	case step == "filter by guardrails", strings.Contains(message, "data policy"), strings.Contains(message, "guardrail"):
		return fmt.Sprintf("The settings of your company at OpenRouter block this model. They may allow only some providers, or only those that keep no data. An administrator can change that at %s, or choose another model.", openrouterSettings)
	}
	return fmt.Sprintf("The settings of your company at OpenRouter may block this model, because no provider is left for it. An administrator can change that at %s, or choose another model.", openrouterSettings)
}

const (
	modelCut     = "The answer was too long and is not complete. Try a smaller question."
	modelRefused = "The model does not want to answer this. Try to say it in another way."
)

// anthropicAnswer speaks the Messages API.
func anthropicAnswer(ctx context.Context, r *remote, q ModelQuestion) (ModelAnswer, error) {
	tools := []Row{}
	for _, t := range q.Tools {
		tools = append(tools, Row{"name": t["name"], "description": t["description"], "input_schema": t["inputSchema"]})
	}
	said := []Row{}
	add := func(who string, content ...any) {
		if n := len(said); n > 0 && said[n-1]["role"] == who {
			if old, ok := said[n-1]["content"].([]any); ok {
				said[n-1]["content"] = append(old, content...)
				return
			}
		}
		said = append(said, Row{"role": who, "content": content})
	}
	for _, x := range q.Said {
		switch {
		case x.Who == "person":
			add("user", Row{"type": "text", "text": x.Text})
		case x.Who == "tool":
			add("user", Row{"type": "tool_result", "tool_use_id": x.Call, "content": cmp.Or(x.Text, "Nothing."), "is_error": x.Wrong})
		case x.Raw != nil:
			// What the model thought is signed, and has to come back as it was.
			said = append(said, Row{"role": "assistant", "content": x.Raw})
		default:
			content := []any{}
			if strings.TrimSpace(x.Text) != "" {
				content = append(content, Row{"type": "text", "text": x.Text})
			}
			for _, c := range x.Calls {
				content = append(content, Row{"type": "tool_use", "id": c.ID, "name": c.Name, "input": orEmpty(c.In)})
			}
			if len(content) > 0 {
				add("assistant", content...)
			}
		}
	}
	var out struct {
		Content []json.RawMessage
		Stop    string `json:"stop_reason"`
		Usage   struct {
			Input   int `json:"input_tokens"`
			Output  int `json:"output_tokens"`
			Kept    int `json:"cache_read_input_tokens"`
			Keeping int `json:"cache_creation_input_tokens"`
		}
	}
	in := Row{"model": r.model, "max_tokens": mostWritten, "system": q.Rules, "tools": tools, "messages": said, "cache_control": Row{"type": "ephemeral"}}
	if q.Tell == nil {
		if e := r.call(ctx, "POST", "/v1/messages", in, &out); e != nil {
			return ModelAnswer{}, e
		}
	} else {
		in["stream"] = true
		blocks, inputs, tell := []Row{}, map[int]string{}, q.telling()
		grow := func(at int, key, more string) {
			old, _ := blocks[at][key].(string)
			blocks[at][key] = old + more
		}
		whole, e := r.stream(ctx, "/v1/messages", in, &out, func(raw []byte) (bool, error) {
			var x struct {
				Type    string
				Index   int
				Message json.RawMessage
				Block   Row `json:"content_block"`
				Delta   struct {
					Type, Text, Thinking, Signature string
					Partial                         string          `json:"partial_json"`
					Citation                        json.RawMessage `json:"citation"`
					Stop                            string          `json:"stop_reason"`
				}
				Usage json.RawMessage
			}
			if json.Unmarshal(raw, &x) != nil {
				return false, r.cut(ctx)
			}
			switch x.Type {
			case "message_start":
				json.Unmarshal(x.Message, &out)
				out.Content = nil
			case "content_block_start":
				if x.Index != len(blocks) || x.Block == nil {
					return false, r.cut(ctx)
				}
				blocks = append(blocks, x.Block)
				if text, _ := x.Block["text"].(string); x.Block["type"] == "text" {
					tell(x.Index, text)
				}
			case "content_block_delta":
				if x.Index < 0 || x.Index >= len(blocks) {
					return false, r.cut(ctx)
				}
				switch d := x.Delta; d.Type {
				case "text_delta":
					grow(x.Index, "text", d.Text)
					tell(x.Index, d.Text)
				case "thinking_delta":
					grow(x.Index, "thinking", d.Thinking)
				case "signature_delta":
					grow(x.Index, "signature", d.Signature)
				case "input_json_delta":
					inputs[x.Index] += d.Partial
				}
			case "message_delta":
				out.Stop = cmp.Or(x.Delta.Stop, out.Stop)
				if x.Usage != nil { // It counts from the start, and leaves out what did not change.
					json.Unmarshal(x.Usage, &out.Usage)
				}
			case "error":
				return false, r.broke(raw)
			case "message_stop":
				return true, nil
			}
			return false, nil
		})
		if e != nil {
			return ModelAnswer{}, e
		}
		if !whole {
			for i, block := range blocks {
				if text := inputs[i]; text != "" {
					input, ok := calledIn(text)
					if !ok && out.Stop == "tool_use" {
						out.Stop = "max_tokens"
					}
					block["input"] = orEmpty(input)
				}
				out.Content = append(out.Content, encode(block))
			}
		}
	}
	u := out.Usage
	a := ModelAnswer{Read: u.Input + u.Kept + u.Keeping, Written: u.Output, Cost: r.price.cost(u.Input, u.Kept, u.Keeping, u.Output), Raw: encode(out.Content)}
	for _, raw := range out.Content {
		var c struct {
			Type, Text, ID, Name string
			Input                Row
		}
		if json.Unmarshal(raw, &c) != nil {
			continue
		}
		switch c.Type {
		case "text":
			a.say(c.Text)
		case "tool_use":
			a.Calls = append(a.Calls, ModelCall{ID: c.ID, Name: c.Name, In: c.Input})
		}
	}
	switch out.Stop {
	case "end_turn", "stop_sequence", "tool_use":
	case "max_tokens", "model_context_window_exceeded":
		a.stop(modelCut)
	default:
		a.stop(modelRefused)
	}
	return a, nil
}

// say adds words, and stop ends an answer that is not whole. What it still
// wanted to do does not count then.
func (a *ModelAnswer) say(text string) {
	if strings.TrimSpace(text) != "" {
		if a.Text != "" {
			a.Text += "\n\n"
		}
		a.Text += text
	}
}
func (a *ModelAnswer) stop(why string) { a.Calls, a.Trouble = nil, why }

func orEmpty(x Row) Row {
	if x == nil {
		return Row{}
	}
	return x
}

// calledIn reads what a call gets when it comes as a text.
func calledIn(text string) (Row, bool) {
	in := Row{}
	if strings.TrimSpace(text) == "" {
		return in, true
	}
	return in, json.Unmarshal([]byte(text), &in) == nil && in != nil
}

// openaiAnswer speaks the Responses API and asks to keep nothing there.
func openaiAnswer(ctx context.Context, r *remote, q ModelQuestion) (ModelAnswer, error) {
	tools := []Row{}
	for _, t := range q.Tools {
		tools = append(tools, Row{"type": "function", "name": t["name"], "description": t["description"], "parameters": t["inputSchema"], "strict": false})
	}
	said := []any{}
	for _, x := range q.Said {
		switch {
		case x.Who == "person":
			said = append(said, Row{"role": "user", "content": x.Text})
		case x.Who == "tool":
			said = append(said, Row{"type": "function_call_output", "call_id": x.Call, "output": toldModel(x)})
		case x.Raw != nil:
			var items []json.RawMessage
			if e := json.Unmarshal(x.Raw, &items); e != nil {
				return ModelAnswer{}, e
			}
			for _, y := range items {
				said = append(said, y)
			}
		default:
			if strings.TrimSpace(x.Text) != "" {
				said = append(said, Row{"role": "assistant", "content": x.Text})
			}
			for _, c := range x.Calls {
				said = append(said, Row{"type": "function_call", "call_id": c.ID, "name": c.Name, "arguments": string(encode(orEmpty(c.In)))})
			}
		}
	}
	var out struct {
		Status     string
		Error      struct{ Code string }
		Incomplete struct{ Reason string } `json:"incomplete_details"`
		Output     []json.RawMessage
		Usage      struct {
			Input   int `json:"input_tokens"`
			Output  int `json:"output_tokens"`
			Details struct {
				Kept    int `json:"cached_tokens"`
				Keeping int `json:"cache_write_tokens"`
			} `json:"input_tokens_details"`
		}
	}
	in := Row{"model": r.model, "instructions": q.Rules, "input": said, "tools": tools, "store": false, "max_output_tokens": mostWritten}
	if q.Tell == nil {
		if e := r.call(ctx, "POST", "/v1/responses", in, &out); e != nil {
			return ModelAnswer{}, e
		}
	} else {
		in["stream"] = true
		tell := q.telling()
		if _, e := r.stream(ctx, "/v1/responses", in, &out, func(raw []byte) (bool, error) {
			var x struct {
				Type, Delta string
				Output      int `json:"output_index"`
				Content     int `json:"content_index"`
				Response    json.RawMessage
			}
			if json.Unmarshal(raw, &x) != nil {
				return false, r.cut(ctx)
			}
			switch x.Type {
			case "response.output_text.delta":
				tell(x.Output*1000+x.Content, x.Delta)
			case "error":
				return false, r.broke(raw)
			case "response.completed", "response.incomplete", "response.failed":
				// The last piece holds the whole answer once more.
				if json.Unmarshal(x.Response, &out) != nil {
					return false, r.cut(ctx)
				}
				if x.Type == "response.failed" {
					return false, r.broke(x.Response)
				}
				return true, nil
			}
			return false, nil
		}); e != nil {
			return ModelAnswer{}, e
		}
	}
	u := out.Usage
	a := ModelAnswer{Read: u.Input, Written: u.Output, Cost: r.price.cost(max(0, u.Input-u.Details.Kept-u.Details.Keeping), u.Details.Kept, u.Details.Keeping, u.Output), Raw: encode(out.Output)}
	broken, no := false, false
	for _, raw := range out.Output {
		var c struct {
			Type, Name, Arguments string
			Call                  string `json:"call_id"`
			Content               []struct{ Type, Text string }
		}
		if json.Unmarshal(raw, &c) != nil {
			continue
		}
		switch c.Type {
		case "message":
			for _, y := range c.Content {
				if y.Type == "output_text" {
					a.say(y.Text)
				}
				no = no || y.Type == "refusal"
			}
		case "function_call":
			in, ok := calledIn(c.Arguments)
			broken = broken || !ok
			a.Calls = append(a.Calls, ModelCall{ID: c.Call, Name: c.Name, In: in})
		}
	}
	switch {
	case out.Status == "incomplete" && out.Incomplete.Reason != "content_filter", broken:
		a.stop(modelCut)
	case out.Status == "incomplete", no:
		a.stop(modelRefused)
	case out.Status != "completed":
		a.stop("The model did not answer. Try again in a moment.")
	}
	return a, nil
}

// toldModel is the result of a call for a provider that has no word for a failure.
func toldModel(x ModelTurn) string {
	if x.Wrong {
		return "This failed: " + x.Text
	}
	return cmp.Or(x.Text, "Nothing.")
}

// openrouterAnswer speaks the chat completions of OpenRouter, which passes them
// on to many providers. Only those get them that do not collect what they read.
func openrouterAnswer(ctx context.Context, r *remote, q ModelQuestion) (ModelAnswer, error) {
	tools := []Row{}
	for _, t := range q.Tools {
		tools = append(tools, Row{"type": "function", "function": Row{"name": t["name"], "description": t["description"], "parameters": t["inputSchema"]}})
	}
	said := []any{Row{"role": "system", "content": q.Rules}}
	for _, x := range q.Said {
		switch {
		case x.Who == "person":
			said = append(said, Row{"role": "user", "content": x.Text})
		case x.Who == "tool":
			said = append(said, Row{"role": "tool", "tool_call_id": x.Call, "content": toldModel(x)})
		case x.Raw != nil:
			said = append(said, x.Raw)
		default:
			one := Row{"role": "assistant", "content": x.Text}
			calls := []Row{}
			for _, c := range x.Calls {
				calls = append(calls, Row{"id": c.ID, "type": "function", "function": Row{"name": c.Name, "arguments": string(encode(orEmpty(c.In)))}})
			}
			if len(calls) > 0 {
				one["tool_calls"] = calls
			}
			said = append(said, one)
		}
	}
	if strings.HasPrefix(r.model, "anthropic/") {
		// Claude keeps what it read only when it is asked to: the tools with the
		// rules, and the conversation so far. Other models do so by themselves.
		for _, at := range []int{0, len(said) - 1} {
			if x, ok := said[at].(Row); ok && x["role"] != "assistant" {
				x["content"] = []Row{{"type": "text", "text": x["content"], "cache_control": Row{"type": "ephemeral"}}}
			}
		}
	}
	var out struct {
		Error   *struct{ Code any }
		Choices []struct {
			Finish  string `json:"finish_reason"`
			Error   *struct{ Code any }
			Message json.RawMessage
		}
		Usage struct {
			Prompt     int `json:"prompt_tokens"`
			Completion int `json:"completion_tokens"`
			Cost       *float64
			Own        bool `json:"is_byok"`
			Details    struct {
				Upstream float64 `json:"upstream_inference_cost"`
			} `json:"cost_details"`
		}
	}
	in := Row{"model": r.model, "messages": said, "tools": tools, "max_tokens": mostWritten, "usage": Row{"include": true},
		"provider": Row{"data_collection": "deny", "require_parameters": true}}
	if q.Tell == nil {
		if e := r.call(ctx, "POST", "/api/v1/chat/completions", in, &out); e != nil {
			return ModelAnswer{}, e
		}
	} else {
		in["stream"] = true
		var m pieces
		tell := q.telling()
		whole, e := r.stream(ctx, "/api/v1/chat/completions", in, &out, func(raw []byte) (bool, error) {
			if string(raw) == "[DONE]" {
				return true, nil
			}
			var x struct {
				Error   json.RawMessage
				Usage   json.RawMessage
				Choices []struct {
					Finish string `json:"finish_reason"`
					Delta  saidPiece
				}
			}
			if json.Unmarshal(raw, &x) != nil {
				return false, r.cut(ctx)
			}
			if len(x.Error) > 0 && string(x.Error) != "null" {
				return false, r.broke(raw)
			}
			if len(x.Usage) > 0 {
				json.Unmarshal(x.Usage, &out.Usage)
			}
			if len(x.Choices) > 0 {
				m.finish = cmp.Or(x.Choices[0].Finish, m.finish)
				m.add(x.Choices[0].Delta)
				tell(0, x.Choices[0].Delta.Content)
			}
			return false, nil
		})
		if e != nil {
			return ModelAnswer{}, e
		}
		if !whole {
			raw := encode(Row{"finish_reason": m.finish, "message": m.message()})
			if e := json.Unmarshal(encode([]json.RawMessage{raw}), &out.Choices); e != nil {
				return ModelAnswer{}, e
			}
		}
	}
	if out.Error != nil || len(out.Choices) == 0 {
		return ModelAnswer{}, &modelTrouble{"The model behind OpenRouter did not answer. Try again in a moment.", "OpenRouter gave no answer"}
	}
	u, c := out.Usage, out.Choices[0]
	a := ModelAnswer{Read: u.Prompt, Written: u.Completion, Raw: c.Message}
	if u.Cost != nil {
		if a.Cost = *u.Cost; u.Own {
			a.Cost += u.Details.Upstream
		}
	} else {
		a.Cost = r.price.cost(u.Prompt, 0, 0, u.Completion)
	}
	var m struct {
		Content any
		Calls   []struct {
			ID       string
			Function struct{ Name, Arguments string }
		} `json:"tool_calls"`
	}
	if json.Unmarshal(c.Message, &m) != nil {
		return a, &modelTrouble{"The model behind OpenRouter did not answer. Try again in a moment.", "OpenRouter gave no message"}
	}
	text, _ := m.Content.(string)
	a.say(text)
	broken := false
	for _, y := range m.Calls {
		in, ok := calledIn(y.Function.Arguments)
		broken = broken || !ok
		a.Calls = append(a.Calls, ModelCall{ID: y.ID, Name: y.Function.Name, In: in})
	}
	switch {
	case c.Finish == "length", broken:
		a.stop(modelCut)
	case c.Finish == "content_filter":
		a.stop(modelRefused)
	case c.Finish == "error", c.Error != nil:
		a.stop("The model did not answer. Try again in a moment.")
	}
	return a, nil
}

// unsigned tells Google that a call comes from an earlier conversation, of
// which the thoughts are not kept.
const unsigned = "skip_thought_signature_validator"

// ownCall starts the name of calls that Google gave no name.
const ownCall = "bk-call-"

func googleAnswer(ctx context.Context, r *remote, q ModelQuestion) (ModelAnswer, error) {
	tools := []Row{}
	for _, t := range q.Tools {
		tools = append(tools, Row{"name": t["name"], "description": t["description"], "parametersJsonSchema": t["inputSchema"]})
	}
	said := []Row{}
	add := func(part Row) {
		if n := len(said); n > 0 && said[n-1]["role"] == "user" {
			said[n-1]["parts"] = append(said[n-1]["parts"].([]Row), part)
			return
		}
		said = append(said, Row{"role": "user", "parts": []Row{part}})
	}
	names := map[string]string{}
	for _, x := range q.Said {
		for _, c := range x.Calls {
			names[c.ID] = c.Name
		}
		switch {
		case x.Who == "person":
			// A question starts a turn of its own.
			said = append(said, Row{"role": "user", "parts": []Row{{"text": x.Text}}})
		case x.Who == "tool":
			answer := Row{"name": names[x.Call], "response": Row{"result": x.Text}}
			if x.Wrong {
				answer["response"] = Row{"error": x.Text}
			}
			if !strings.HasPrefix(x.Call, ownCall) {
				answer["id"] = x.Call
			}
			add(Row{"functionResponse": answer})
		case x.Raw != nil:
			said = append(said, Row{"role": "model", "parts": x.Raw})
		default:
			parts := []Row{}
			if strings.TrimSpace(x.Text) != "" {
				parts = append(parts, Row{"text": x.Text})
			}
			for j, c := range x.Calls {
				part := Row{"functionCall": Row{"id": c.ID, "name": c.Name, "args": orEmpty(c.In)}}
				if j == 0 {
					part["thoughtSignature"] = unsigned
				}
				parts = append(parts, part)
			}
			if len(parts) > 0 {
				said = append(said, Row{"role": "model", "parts": parts})
			}
		}
	}
	var out struct {
		Candidates []struct {
			Content struct{ Parts []json.RawMessage }
			Finish  string `json:"finishReason"`
		}
		Usage struct {
			Prompt   int `json:"promptTokenCount"`
			Kept     int `json:"cachedContentTokenCount"`
			Written  int `json:"candidatesTokenCount"`
			Thoughts int `json:"thoughtsTokenCount"`
			Tools    int `json:"toolUsePromptTokenCount"`
		} `json:"usageMetadata"`
	}
	in := Row{"systemInstruction": Row{"parts": []Row{{"text": q.Rules}}}, "contents": said, "tools": []Row{{"functionDeclarations": tools}}, "generationConfig": Row{"maxOutputTokens": mostWritten}}
	path := "/v1beta/models/" + url.PathEscape(r.model)
	if q.Tell == nil {
		if e := r.call(ctx, "POST", path+":generateContent", in, &out); e != nil {
			return ModelAnswer{}, e
		}
	} else {
		// Each piece looks like a small answer. The last says why it ends, and
		// after that the stream closes.
		tell, all := q.telling(), out
		_, e := r.stream(ctx, path+":streamGenerateContent?alt=sse", in, &all, func(raw []byte) (bool, error) {
			x := out
			x.Candidates = nil
			var wrong struct {
				Error  json.RawMessage
				Prompt struct {
					Blocked string `json:"blockReason"`
				} `json:"promptFeedback"`
			}
			if json.Unmarshal(raw, &x) != nil || json.Unmarshal(raw, &wrong) != nil {
				return false, r.cut(ctx)
			}
			if wrong.Error != nil {
				return false, r.broke(raw)
			}
			// What is used counts from the start in every piece.
			all.Usage, out.Usage = x.Usage, x.Usage
			if wrong.Prompt.Blocked != "" {
				return true, nil
			}
			if len(x.Candidates) == 0 {
				return false, nil
			}
			if len(all.Candidates) == 0 {
				all.Candidates = x.Candidates[:1]
			} else {
				c := &all.Candidates[0]
				c.Content.Parts = append(c.Content.Parts, x.Candidates[0].Content.Parts...)
				c.Finish = cmp.Or(x.Candidates[0].Finish, c.Finish)
			}
			for _, part := range x.Candidates[0].Content.Parts {
				var p struct {
					Text    string
					Thought bool
				}
				if json.Unmarshal(part, &p) == nil && !p.Thought {
					tell(0, p.Text)
				}
			}
			return false, nil
		})
		// A stream that closes after its reason is whole.
		if e != nil && (ctx.Err() != nil || !errors.As(e, new(cutAnswer)) || len(all.Candidates) == 0 || all.Candidates[0].Finish == "") {
			return ModelAnswer{}, e
		}
		out = all
	}
	u := out.Usage
	a := ModelAnswer{Read: u.Prompt + u.Tools, Written: u.Written + u.Thoughts, Cost: r.price.cost(max(0, u.Prompt-u.Kept)+u.Tools, u.Kept, 0, u.Written+u.Thoughts)}
	if len(out.Candidates) == 0 {
		a.stop(modelRefused)
		return a, nil
	}
	c := out.Candidates[0]
	a.Raw = encode(c.Content.Parts)
	for _, raw := range c.Content.Parts {
		var p struct {
			Text    string
			Thought bool
			Call    *struct {
				ID, Name string
				Args     Row
			} `json:"functionCall"`
		}
		if json.Unmarshal(raw, &p) != nil || p.Thought {
			continue
		}
		if p.Call != nil {
			a.Calls = append(a.Calls, ModelCall{ID: cmp.Or(p.Call.ID, fmt.Sprintf("%s%d-%d", ownCall, len(q.Said), len(a.Calls))), Name: p.Call.Name, In: orEmpty(p.Call.Args)})
		} else {
			// A text comes in pieces that belong together.
			a.Text += p.Text
		}
	}
	switch c.Finish {
	case "STOP":
	case "MAX_TOKENS":
		a.stop(modelCut)
	case "MALFORMED_FUNCTION_CALL", "UNEXPECTED_TOOL_CALL", "TOO_MANY_TOOL_CALLS", "MALFORMED_RESPONSE", "MISSING_THOUGHT_SIGNATURE", "OTHER":
		a.stop("The model got stuck. Try to ask it in another way.")
	default:
		a.stop(modelRefused)
	}
	return a, nil
}

// priced adds what is known about the price.
func priced(id, name string) offered {
	p, _ := priceOf(id)
	return offered{ID: id, Name: cmp.Or(name, id), In: p.in, Out: p.out}
}

func anthropicModels(ctx context.Context, r *remote) (list []offered, e error) {
	var out struct {
		Data []struct {
			ID   string
			Name string `json:"display_name"`
		}
	}
	e = r.call(ctx, "GET", "/v1/models?limit=1000", nil, &out)
	for _, x := range out.Data {
		list = append(list, priced(x.ID, x.Name))
	}
	return
}

// OpenAI lists every kind of model without saying what each is for.
var (
	forWords    = regexp.MustCompile(`^(gpt-[5-9]|gpt-\d\d|o\d)`)
	notForWords = regexp.MustCompile(`audio|realtime|image|transcribe|tts|search|codex|chat|live|instruct|embedding|moderation`)
)

func openaiModels(ctx context.Context, r *remote) (list []offered, e error) {
	var out struct {
		Data []struct {
			ID      string
			Created float64
		}
	}
	e = r.call(ctx, "GET", "/v1/models", nil, &out)
	slices.SortStableFunc(out.Data, func(x, y struct {
		ID      string
		Created float64
	}) int {
		return cmp.Compare(y.Created, x.Created)
	})
	for _, x := range out.Data {
		if forWords.MatchString(x.ID) && !notForWords.MatchString(x.ID) {
			list = append(list, priced(x.ID, ""))
		}
	}
	return
}

func googleModels(ctx context.Context, r *remote) (list []offered, e error) {
	var out struct {
		Models []struct {
			Name    string
			Display string   `json:"displayName"`
			Does    []string `json:"supportedGenerationMethods"`
		}
	}
	e = r.call(ctx, "GET", "/v1beta/models?pageSize=1000", nil, &out)
	for _, x := range out.Models {
		id := strings.TrimPrefix(x.Name, "models/")
		if strings.HasPrefix(id, "gemini-") && slices.Contains(x.Does, "generateContent") && !notForWords.MatchString(id) {
			list = append(list, priced(id, x.Display))
		}
	}
	// The ones with a known price are the current ones.
	slices.SortStableFunc(list, func(x, y offered) int { return cmp.Compare(min(1, y.In), min(1, x.In)) })
	return
}

func openrouterModels(ctx context.Context, r *remote) (list []offered, e error) {
	// This list leaves out what the settings of the account block. The other
	// one, which everybody can read, does not.
	var out struct {
		Data []struct {
			ID, Name string
			Pricing  struct{ Prompt, Completion string }
			Takes    []string `json:"supported_parameters"`
		}
	}
	e = r.call(ctx, "GET", "/api/v1/models/user", nil, &out)
	for _, x := range out.Data {
		if !slices.Contains(x.Takes, "tools") {
			continue
		}
		in, _ := strconv.ParseFloat(x.Pricing.Prompt, 64)
		written, _ := strconv.ParseFloat(x.Pricing.Completion, 64)
		if in < 0 || written < 0 {
			continue // It varies, so a budget cannot count with it.
		}
		list = append(list, offered{ID: x.ID, Name: cmp.Or(x.Name, x.ID), In: fourDecimals(in * 1e6), Out: fourDecimals(written * 1e6)})
	}
	return
}
func fourDecimals(v float64) float64 {
	f, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', 4, 64), 64)
	return f
}

// telling passes on words as they arrive. Texts that stand apart in the answer
// get an empty line between them, as they do in the whole answer.
func (q ModelQuestion) telling() func(part int, text string) {
	last, any := -1, false
	return func(part int, text string) {
		if text == "" {
			return
		}
		if part != last && any {
			text = "\n\n" + text
		}
		last, any = part, true
		q.Tell(text)
	}
}

// saidPiece is a part of a message in the chat completions, and pieces puts the
// message together again.
type saidPiece struct {
	Content string
	Calls   []struct {
		Index    int
		ID       string
		Function struct{ Name, Arguments string }
	} `json:"tool_calls"`
	Thoughts []Row `json:"reasoning_details"`
}

type pieces struct {
	finish, text string
	calls        []Row
	thoughts     []Row
}

func (m *pieces) add(p saidPiece) {
	m.text += p.Content
	for _, c := range p.Calls {
		if c.Index < 0 || c.Index > len(m.calls) {
			continue
		}
		if c.Index == len(m.calls) {
			m.calls = append(m.calls, Row{"id": "", "type": "function", "function": Row{"name": "", "arguments": ""}})
		}
		call := m.calls[c.Index]
		call["id"] = cmp.Or(argString(call, "id"), c.ID)
		f := call["function"].(Row)
		f["name"], f["arguments"] = cmp.Or(argString(f, "name"), c.Function.Name), argString(f, "arguments")+c.Function.Arguments
	}
	for _, x := range p.Thoughts {
		// A thought comes in many pieces, and its signature closes it. What is
		// encrypted comes whole. The index does not tell thoughts apart: some
		// models give all of them the same one.
		key := map[string]string{"reasoning.text": "text", "reasoning.summary": "summary"}[argString(x, "type")]
		if n := len(m.thoughts); key != "" && n > 0 && m.thoughts[n-1]["type"] == x["type"] && argString(m.thoughts[n-1], "signature") == "" {
			old := m.thoughts[n-1]
			for name, value := range x {
				if name == key {
					old[key] = argString(old, key) + argString(x, key)
				} else if value != nil {
					old[name] = value
				}
			}
			continue
		}
		m.thoughts = append(m.thoughts, x)
	}
}

func (m *pieces) message() Row {
	out := Row{"role": "assistant", "content": m.text}
	if len(m.calls) > 0 {
		out["tool_calls"] = m.calls
	}
	if len(m.thoughts) > 0 {
		out["reasoning_details"] = m.thoughts
	}
	return out
}
