package release_test

import (
	"bytes"
	"encoding/json"
	bk "github.com/ckluis/binnenkern/framework"
	"html"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
)

// Only read checked-in fixtures and the in-process file-mode models. No local
// state file, credentials, HTTP listeners or PostgreSQL connection are used.
func TestLandingRelease(t *testing.T) {
	read := func(p string) []byte {
		b, e := os.ReadFile(p)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	page := string(read("../site/tour/index.html"))
	original := page
	replace := func(start, end, value string) {
		left, rest, ok := strings.Cut(page, start)
		_, right, ok2 := strings.Cut(rest, end)
		if !ok || !ok2 {
			t.Fatal("missing landing marker", start)
		}
		page = left + start + value + end + right
	}
	var rel struct {
		Date, Title string
		Changes     [][2]string
	}
	if e := json.Unmarshal(read("release.json"), &rel); e != nil || rel.Date == "" || rel.Title == "" || len(rel.Changes) == 0 {
		t.Fatal("incomplete release notes", e)
	}
	replace("<!--date-->", "<!--/date-->", html.EscapeString(rel.Date))
	notes := "<h2>" + html.EscapeString(rel.Title) + "</h2><div class=\"release-grid\">"
	for _, c := range rel.Changes {
		notes += "<article><h4>" + html.EscapeString(c[0]) + "</h4><p>" + html.EscapeString(c[1]) + "</p></article>"
	}
	replace("<!--notes-->", "<!--/notes-->", notes+"</div>")
	replace("<!--outcomes-->", "<!--/outcomes-->", dealOutcomes(t))
	replace("<!--access-->", "<!--/access-->", accessExamples(t))
	type obj = map[string]any
	data := obj{"benchmark": json.RawMessage(read("benchmark.json")), "deals": json.RawMessage(read("landing-deals.json"))}
	for _, app := range []struct {
		dir, name string
		fields    []string
	}{{"fieldwork", "Fieldwork", []string{"opp_acc_fk", "opp_stage", "opp_amount"}}, {"dispatch", "Relay", []string{"ord_status", "ord_due"}}} {
		a, e := bk.Open(bk.Options{Dir: "../apps/" + app.dir, CheckOnly: true})
		if e != nil {
			t.Fatal(e)
		}
		defer a.Close()
		get := func(path string) []byte {
			w := httptest.NewRecorder()
			a.Handler().ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/"+path, nil))
			if w.Code != 200 {
				t.Fatal(path, w.Code)
			}
			return w.Body.Bytes()
		}
		var d struct {
			Graph    bk.Graph
			Entities []bk.Resource
		}
		if e = json.Unmarshal(get("ontology"), &d); e != nil {
			t.Fatal(e)
		}
		if app.dir == "fieldwork" {
			demo, err := bk.Open(bk.Options{Dir: "../apps/fieldwork", CheckOnly: true})
			if err != nil {
				t.Fatal(err)
			}
			defer demo.Close()
			var locales []obj
			for _, sample := range [][2]string{{"en-US", "win a deal"}, {"nl-NL", "Hoe sluit ik een deal af"}, {"de-DE", "Wie gewinne ich einen Deal"}, {"fr-FR", "Comment gagner une affaire"}} {
				fetch := func(path string) string {
					w := httptest.NewRecorder()
					r := httptest.NewRequest("GET", "http://localhost/"+path, nil)
					r.Header.Set("Accept-Language", sample[0])
					demo.Handler().ServeHTTP(w, r)
					if w.Code != 200 {
						t.Fatal(w.Code)
					}
					return w.Body.String()
				}
				matches := regexp.MustCompile(`<data data-type="money" value="185000">([^<]*)</data>`).FindStringSubmatch(fetch("opportunities"))
				var goal struct{ Topics []bk.Topic }
				if len(matches) != 2 || json.Unmarshal([]byte(fetch("help?mode=goal&q="+url.QueryEscape(sample[1]))), &goal) != nil || len(goal.Topics) == 0 || goal.Topics[0].Tool != "act_win_deal" {
					t.Fatal("invalid localized sample", sample)
				}
				locales = append(locales, obj{"amount": html.UnescapeString(matches[1]), "title": goal.Topics[0].Title, "answer": goal.Topics[0].Answer, "locale": sample[0]})
			}
			data["locales"] = locales
			for _, id := range []string{"100", "105"} {
				w := httptest.NewRecorder()
				demo.Handler().ServeHTTP(w, httptest.NewRequest("POST", "http://localhost/api/actions/win_deal", strings.NewReader(`{"id":`+id+`,"version":1}`)))
				if w.Code != 200 {
					t.Fatal(w.Body.String())
				}
			}
			w := httptest.NewRecorder()
			demo.Handler().ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/evaluations", nil))
			var result struct{ Runs []bk.Outcome }
			if json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Runs) != 2 || !result.Runs[1].Pass || !result.Runs[0].Critical {
				t.Fatal(w.Body.String())
			}
			data["outcomes"] = [][]bk.Verdict{result.Runs[1].Results, result.Runs[0].Results}
			replace("<!--ledger-->", "<!--/ledger-->", fieldLedger(t, d.Entities))
		}
		fields := []obj{}
		for _, name := range app.fields {
			for _, r := range d.Entities {
				for _, f := range r.Fields {
					if f.Name != name {
						continue
					}
					if f.Private {
						t.Fatal("refusing to publish private field", name)
					}
					var deps struct{ Impact []string }
					if e = json.Unmarshal(get("ontology?node=field:"+name), &deps); e != nil {
						t.Fatal(e)
					}
					fields = append(fields, obj{"name": name, "label": f.Label, "type": f.Type, "unit": f.Unit, "ref": f.Ref, "enum": f.Enum, "description": f.Description, "synonyms": f.Synonyms, "impact": deps.Impact})
				}
			}
		}
		if len(fields) != len(app.fields) {
			t.Fatal("update featured fields")
		}
		var privacy struct {
			Fields []struct {
				Name   string
				Policy bk.DataPolicy
			}
		}
		if err := json.Unmarshal(get("api/privacy"), &privacy); err != nil || len(privacy.Fields) == 0 {
			t.Fatal("missing field policies", err)
		}
		policies := map[string]bk.DataPolicy{}
		for _, f := range privacy.Fields {
			policies[f.Name] = f.Policy
		}
		data[app.name] = obj{"privacy": policies, "nodes": len(d.Graph.Nodes), "edges": len(d.Graph.Edges), "links": len(d.Graph.Relationships), "fields": fields}
	}
	files := obj{}
	for _, p := range []string{"pages/opportunities/index.html", "pages/opportunities/[id].html", "components/opportunity-table.html", "components/company-name.html", "components/deal-stage.html", "components/record-panel.html"} {
		files[p] = string(read("../apps/fieldwork/" + p))
	}
	var css []string
	for _, line := range strings.Split(string(read("../apps/fieldwork/public/workspace.css")), "\n") {
		if len(line) < 500 && (strings.Contains(line, "data-type") || strings.Contains(line, ".stage") || strings.Contains(line, ".deals data")) {
			css = append(css, line)
		}
	}
	files["public/workspace.css"] = strings.Join(css, "\n")
	data["files"] = files
	raw, e := json.Marshal(data)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(raw, []byte("@northwind.example")) || bytes.Contains(raw, []byte("202-555-0110")) {
		t.Fatal("sample contact leaked into release snapshot")
	}
	replace(`<script id="snapshot" type="application/json">`, "</script>", "\n"+string(raw))
	if page == original {
		return
	}
	if os.Getenv("BK_RENDER_RELEASE") != "1" {
		t.Fatal("stale project index. Run the release refresh described in docs/GUIDE.md")
	}
	if e = os.WriteFile("../site/tour/index.html", []byte(page), 0644); e != nil {
		t.Fatal(e)
	}
}
