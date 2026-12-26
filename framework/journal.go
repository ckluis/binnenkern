package binnenkern

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"time"
)

var journalPage = template.Must(template.New("journal").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Change history · {{.Name}}</title><link rel="stylesheet" href="/studio.css"></head>
<body><header><a class="brand" href="/">◈ {{.Name}}</a><nav><a href="/studio">Studio</a><a href="/review">Review</a><a href="/history">All changes</a></nav></header>
<section>
<h3>Change history · Administrator</h3>
{{if .Resource}}<h1>{{.Resource}} #{{.ID}}</h1><p>Each revision shows the values saved for this record. Field names use the current catalog.</p>
{{else}}<h1>Recent changes</h1><p>Each revision groups the records and events saved together. Select a record to inspect its history.</p>{{end}}
{{range .Rows}}
<article><h2>Revision {{.revision}} · {{.who}}</h2>
<small>{{.when}} UTC · Catalog v{{.version}} · {{.origin}}</small>
{{range .records}}<a class="rel" href="/history?resource={{.route}}&amp;id={{.id}}"><strong>{{.route}} #{{.id}}</strong><div>{{.name}}</div><span>Inspect record →</span></a>{{end}}
{{if .fields}}<div class="rel"><h3>Field</h3><h3>Before</h3><h3>After</h3></div>{{range .fields}}<div class="rel"><a href="/studio?node=field:{{.key}}">{{.label}}</a><span>{{.before}}</span><strong>{{.after}}</strong></div>{{end}}{{end}}
{{if .snapshot}}<details><summary>Stored record</summary><pre>{{.snapshot}}</pre></details>{{end}}
{{if .events}}<details><summary>Events in this transaction</summary><pre>{{.events}}</pre></details>{{end}}
</article>{{else}}<p>No revisions found.</p>{{end}}
<p>Showing up to 50 revisions. History begins at initial import or runtime upgrade.</p>
</section></body></html>`))

func (a *Engine) journal(w http.ResponseWriter, r *http.Request) {
	route := r.URL.Query().Get("resource")
	id := parseID(r.URL.Query().Get("id"))
	res := a.resource(route)
	ns := a.db.schema
	stmt := "SELECT revision,model,recorded,principal,origin,events,(SELECT coalesce(jsonb_agg(jsonb_build_object('route',resource,'id',record_id) ORDER BY resource,record_id),'[]') FROM " + ns + "record_changes d WHERE d.revision=c.revision AND d.resource<>$1) FROM " + ns + "commits c ORDER BY revision DESC LIMIT 50"
	args := []any{a.copiesRoute()}
	if route != "" {
		if res == nil || id < 1 || route == a.copiesRoute() {
			result(w, nil, missing)
			return
		}
		stmt = "SELECT revision,model,recorded,principal,origin,events,body FROM " + ns + "commits c JOIN " + ns + "record_changes d USING(revision) WHERE resource=$1 AND record_id=$2 ORDER BY revision DESC LIMIT 51"
		args = []any{route, id}
	}
	fail := func() { http.Error(w, "history unavailable", 503) }
	rows, err := a.db.QueryContext(r.Context(), stmt, args...)
	if err != nil {
		fail()
		return
	}
	defer rows.Close()
	out := []Row{}
	var newer Row
	for rows.Next() {
		var rev, version int64
		var when time.Time
		var who, origin string
		var events, body []byte
		if err = rows.Scan(&rev, &version, &when, &who, &origin, &events, &body); err != nil {
			fail()
			return
		}
		body = a.outbound(body, true)
		events = a.outbound(events, true)
		display := Row{"revision": rev, "version": version, "when": when.UTC().Format(time.DateTime), "who": who, "origin": origin}
		var pretty bytes.Buffer
		if len(events) > 2 && string(events) != "null" {
			if json.Indent(&pretty, events, "", "  ") == nil {
				display["events"] = pretty.String()
			}
		}
		if res == nil {
			var records []Row
			if json.Unmarshal(body, &records) != nil {
				fail()
				return
			}
			display["records"] = records
		} else {
			var current Row
			if json.Unmarshal(body, &current) != nil {
				fail()
				return
			}
			if newer != nil {
				var fields []Row
				for _, f := range res.Fields {
					if newer[f.Name] != current[f.Name] {
						fields = append(fields, Row{"key": f.Name, "label": f.Label, "before": valueText(current[f.Name]), "after": valueText(newer[f.Name])})
					}
				}
				out[len(out)-1]["fields"] = fields
			}
			pretty.Reset()
			if json.Indent(&pretty, body, "", "  ") == nil {
				display["snapshot"] = pretty.String()
			}
			newer = current
		}
		if len(out) == 50 {
			break
		}
		out = append(out, display)
	}
	if rows.Err() != nil {
		fail()
		return
	}
	var buf bytes.Buffer
	if err = journalPage.Execute(&buf, Row{"Name": a.config.Name, "Resource": route, "ID": id, "Rows": out}); err != nil {
		fail()
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	buf.WriteTo(w)
}
func valueText(x any) string {
	if x == nil {
		return "—"
	}
	return fmt.Sprint(x)
}
