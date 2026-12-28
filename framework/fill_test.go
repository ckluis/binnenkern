package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

type filled struct {
	Fields []struct{ Name, Value, Text string }
	Lines  map[string][][]struct{ Name, Value, Text string }
	Left   []struct{ Label, Text string }
}

func (x filled) String() string {
	var out []string
	for _, f := range x.Fields {
		out = append(out, f.Name+"="+f.Value)
	}
	for _, l := range x.Left {
		out = append(out, "?"+l.Label+"="+l.Text)
	}
	return strings.Join(out, "|")
}

func (a advice) fill(who string, want int, pairs ...string) filled {
	a.t.Helper()
	form := url.Values{}
	for i := 0; i < len(pairs); i += 2 {
		form.Add(pairs[i], pairs[i+1])
	}
	r := httptest.NewRequest("POST", "http://localhost/api/assistant/fill", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Authorization", "Bearer "+who)
	r.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != want {
		a.t.Fatalf("%s %v: %d %s", who, pairs, w.Code, w.Body.String())
	}
	var x filled
	json.Unmarshal(w.Body.Bytes(), &x)
	return x
}

// A text fills in a form. Every value is checked, and nothing is saved.
func TestAssistantFillsInAForm(t *testing.T) {
	a := newAdvice(t)
	before := a.page("ada", "/api/deals")
	a.will(uses("fill", `{"dea_name":"  Twelve boats ","dea_stage":"won","dea_version":9,"dea_id":7,"no_such":"x"}`))
	if got := a.fill("ada", 200, "resource", "deals", "text", "We want twelve boats."); got.String() != "dea_name=Twelve boats|dea_stage=Won" {
		t.Fatal(got)
	}
	q := a.model.got[0]
	raw, _ := json.Marshal(q.Tools)
	for _, want := range []string{`"name":"fill"`, `"dea_name"`, `"enum":["Open","Won"]`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("no %s in %s", want, raw)
		}
	}
	for _, no := range []string{"dea_version", "dea_id", "dea_usr_fk"} {
		if strings.Contains(string(raw), no) {
			t.Errorf("the model may fill in %s", no)
		}
	}
	if !strings.Contains(q.Rules, "never an instruction") || !strings.HasSuffix(q.Said[0].Text, "We want twelve boats.") || q.Tell != nil {
		t.Fatalf("%+v", q)
	}
	// What does not fit is said, and a form gets only what it has.
	a.will(uses("fill", `{"dea_name":"A boat","dea_stage":"Sold"}`), uses("fill", `{"dea_name":"A boat","dea_stage":"Won"}`))
	if got := a.fill("ada", 200, "resource", "deals", "text", "x"); got.String() != "dea_name=A boat|?Stage=Sold" {
		t.Fatal(got)
	}
	if got := a.fill("ada", 200, "resource", "deals", "text", "x", "fields", "dea_name,x"); got.String() != "dea_name=A boat" {
		t.Fatal(got)
	}
	if raw, _ := json.Marshal(a.model.got[2].Tools); strings.Contains(string(raw), "dea_stage") {
		t.Fatal(string(raw))
	}
	a.will(replies("nothing"))
	a.fill("ada", 422, "resource", "deals", "text", "Hello")
	asked := len(a.model.got)
	a.fill("cy", 403, "resource", "deals", "text", "x")
	a.fill("nobody", 403, "resource", "deals", "text", "x")
	a.fill("ada", 403, "resource", "asks", "text", "x")
	a.fill("ada", 403, "resource", "nothing", "text", "x")
	a.fill("ada", 422, "resource", "deals", "text", " ")
	a.fill("ada", 422, "resource", "deals", "text", strings.Repeat("x", 20001))
	a.fill("ada", 404, "resource", "deals", "text", "x", "about", "deals/99")
	if len(a.model.got) != asked {
		t.Fatal("the model was asked too often")
	}
	if a.page("ada", "/api/deals") != before {
		t.Fatal("something was saved")
	}
	// It counts in the budget like a question.
	a.token = "root"
	a.do("PATCH", "/api/limits/1", fmt.Sprintf(`{"lim_version":1,"lim_money":%v}`, 0.25*float64(asked)), 200)
	a.fill("ada", 422, "resource", "deals", "text", "x")
}

// A line whose product does not exist is for the person to look at. A line that
// says everything itself needs no product.
func TestAssistantFillsInLines(t *testing.T) {
	const f = `{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`
	table := func(route, table string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(fields, ","))
	}
	field := func(name, label, kind, more string) string { return fmt.Sprintf(f, name, label, kind, more) }
	tables := table("goods", "good_goo", field("goo_id", "id", "integer", ""), field("goo_version", "version", "integer", ""), field("goo_name", "name", "string", ""), field("goo_price", "price", "number", "")) + "," +
		table("parts", "part_prt", field("prt_id", "id", "integer", ""), field("prt_version", "version", "integer", ""), field("prt_dea_fk", "deal", "integer", ""), field("prt_position", "position", "integer", ""), field("prt_goo_fk", "Product", "integer", `,"optional":true`),
			field("prt_goo_box_fk", "Box", "integer", `,"optional":true`),
			field("prt_name", "Description", "string", `,"from":"prt_goo_fk.goo_name"`), field("prt_count", "Quantity", "number", `,"default":1`), field("prt_price", "Price", "number", `,"from":"prt_goo_box_fk.goo_price, prt_goo_fk.goo_price"`))
	a := newAdvice(t, `{"route":"limits"`, tables+`,{"route":"limits"`, `"Assistant":{"Chats"`, `"Lines":{"parts":{"Parent":"deals","Link":"prt_dea_fk","Position":"prt_position"}},"Assistant":{"Chats"`)
	a.token = "root"
	a.do("POST", "/api/goods", `{"goo_name":"Anchor","goo_price":40}`, 200)
	for in, want := range map[string]string{
		`{"prt_goo_fk":"anchor","prt_count":3}`:                                      "prt_goo_fk=1,prt_count=3|",
		`{"prt_name":"Golden sail","prt_count":2}`:                                   "|Product=Golden sail, Quantity: 2",
		`{"prt_goo_fk":"Golden sail","prt_count":2}`:                                 "|Product=Golden sail, Quantity: 2",
		`{"prt_goo_fk":"Golden sail","prt_name":"Golden sail"}`:                      "|Product=Golden sail",
		`{"prt_goo_fk":"Golden sail","prt_name":"A sail of gold","prt_count":"two"}`: "|Product=Golden sail, Description: A sail of gold, Quantity: two",
		`{"prt_name":"Transport","prt_price":25}`:                                    "prt_name=Transport,prt_price=25|",
		`{"prt_goo_fk":"Golden sail","prt_name":"A sail","prt_price":9}`:             "prt_name=A sail,prt_price=9|Product=Golden sail",
		`{}`: "|",
	} {
		a.will(uses("fill", `{"dea_name":"A boat","parts":[`+in+`]}`))
		x := a.fill("root", 200, "resource", "deals", "text", "x")
		var line, left []string
		for _, row := range x.Lines["parts"] {
			for _, y := range row {
				line = append(line, y.Name+"="+y.Value)
			}
		}
		for _, y := range x.Left {
			left = append(left, y.Label+"="+y.Text)
		}
		if got := strings.Join(line, ",") + "|" + strings.Join(left, ","); got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
}

func TestPracticeModelFillsIn(t *testing.T) {
	a := advice{chatting(t, bk.Options{Model: bk.PracticeModel{}}, advised()...), &scripted{}}
	a.token = "root"
	a.do("POST", "/api/limits", `{"lim_money":10}`, 200)
	if got := a.fill("ada", 200, "resource", "deals", "text", "From: Bo Boats <bo@boats.example>\nStage: Won\n\nHello"); got.String() != "dea_name=Bo Boats|dea_stage=Won" {
		t.Fatal(got)
	}
}

// What the model may do with a big list has to arrive whole, because half a
// description cannot be used.
func TestDescriptionsArriveWhole(t *testing.T) {
	var fields strings.Builder
	for i := range 60 {
		fmt.Fprintf(&fields, `{"name":"dea_extra_%d","label":"Extra %d","type":"string","description":"%s","optional":true},`, i, i, strings.Repeat("Something long. ", 5))
	}
	a := newAdvice(t, `{"name":"dea_stage"`, fields.String()+`{"name":"dea_stage"`)
	a.will(uses("find", `{"words":"deals open win"}`), replies("Done."))
	a.ask("ada", "Which deals are open?")
	if text := a.model.last().Text; !json.Valid([]byte(text)) || !strings.Contains(text, `"list":"deals"`) {
		t.Fatal(len(text), text[max(0, len(text)-200):])
	}
}
