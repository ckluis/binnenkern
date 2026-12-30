package binnenkern

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (a *Engine) access(r *http.Request, id Identity) error {
	if a.db == nil {
		return nil
	}
	surface := "page"
	path := r.URL.Path
	switch path {
	case "/observe/frames", "/observe/sessions", "/observe/traces", "/observe/logs", "/observe", "/mcp", "/query", "/feedback", "/help", "/history", "/privacy":
		surface = path
	default:
		if strings.HasPrefix(path, "/api/") {
			surface = "api"
			part, _, _ := strings.Cut(strings.TrimPrefix(path, "/api/"), "/")
			switch part {
			case "privacy", "snapshot", "history", "changes", "reports", "actions", "batch", "fields":
				surface = part
			default:
				if a.resource(part) != nil {
					surface = part
				}
			}
		}
	}
	actor := id.Login
	if actor == "" {
		actor = fmt.Sprintf("%s/%d", id.Role, id.User)
		if id.Role == "" {
			actor = "reader"
		}
	}
	method := "other"
	switch r.Method {
	case "GET", "PUT", "PATCH", "POST", "DELETE", "HEAD":
		method = r.Method
	}
	text, args := "INSERT INTO "+a.db.schema+"privacy_access(actor,surface,purposes) VALUES($1,$2,$3)", []any{actor, method + " " + surface, strings.Join(id.Purposes, ", ")}
	if b := a.bundle; b != nil {
		// The answer waits until this is saved as well.
		b.reads = append(b.reads, statement{text: text, args: args})
		return nil
	}
	_, e := a.db.ExecContext(r.Context(), text, args...)
	return e
}
func fake(f Field, id int) string {
	if strings.Contains(f.Name, "email") {
		return fmt.Sprintf("person-%d@example.invalid", id)
	}
	if strings.Contains(f.Name, "phone") {
		return "202-555-0100"
	}
	return fmt.Sprintf("Example %d", id)
}

func (a *Engine) inventory(ctx context.Context) (Row, error) {
	g := a.graph(true)
	reach := g.reach(false)
	fields := []Row{}
	sealed := 0
	samples := Row{}
	unclassified := []string{}
	for _, r := range a.model {
		for _, f := range r.Fields {
			p := f.Privacy
			if p == nil && f.Private {
				p = &DataPolicy{Class: "restricted", Subject: "unknown", Purpose: "admin"}
			}
			if p == nil {
				if f.Type == "string" && len(f.Enum) == 0 {
					unclassified = append(unclassified, f.Name)
				}
				continue
			}
			rule := "Role access"
			if f.Private {
				rule = "Editors only"
			} else if f.personal() {
				rule = "Masked without purpose"
			} else if p.Class == "text" {
				rule = "Pattern screening"
				if a.opt.StrictText || p.Handling == "withhold" {
					rule = "Withheld"
				}
			}
			storage := "Plain"
			if len(a.opt.PrivacyKey) > 0 && (f.protected() || a.db == nil) {
				storage = "AES-GCM"
				sealed++
			}
			fields = append(fields, Row{"name": f.Name, "resource": r.Route, "policy": p, "access": rule, "storage": storage, "impact": reach("field:" + f.Name)})
			samples[f.Name] = fake(f, 1)
		}
	}
	recent := []Row{}
	if a.db != nil {
		rows, e := a.db.QueryContext(ctx, "SELECT recorded,actor,surface,purposes FROM "+a.db.schema+"privacy_access ORDER BY sequence DESC LIMIT 20")
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		for rows.Next() {
			var when time.Time
			var actor, surface, purposes string
			if e = rows.Scan(&when, &actor, &surface, &purposes); e != nil {
				return nil, e
			}
			recent = append(recent, Row{"time": when.UTC().Format(time.DateTime), "actor": actor, "surface": surface, "purposes": purposes})
		}
		if e = rows.Err(); e != nil {
			return nil, e
		}
	}
	life, err := a.lifecycle(ctx)
	if err != nil {
		return nil, err
	}
	return Row{"lifecycle": life, "name": a.config.Name, "revision": a.state.Revision, "fields": fields, "examples": samples, "review": unclassified, "keyConfigured": len(a.opt.PrivacyKey) > 0, "encrypted": sealed > 0, "encryptedFields": sealed, "postgres": a.db != nil, "access": recent}, nil
}

type cleanup struct {
	operation string
	schedule  *Schedule
	runDay    string
	resource  string
	id        int
	also      []int // records that became this one
	cutoff    time.Time
	// said lists the messages about the record that quoted a text.
	said []int
	// erased are the records that an action made forget a person.
	erased []erased
}

func (a *Engine) cleanupSQL(ctx context.Context, tx *sql.Tx, c *cleanup) error {
	// An administrator does not see every list, and this reaches all of them.
	a = a.main()
	ns := a.db.schema
	// No customer identifiers are copied into replay. Erasure invalidates the tenant window.
	if c.cutoff.IsZero() {
		if _, e := tx.ExecContext(ctx, "UPDATE "+ns+"obs_control SET since=clock_timestamp()"); e != nil {
			return e
		}
		if _, e := tx.ExecContext(ctx, "DELETE FROM "+ns+"obs_event"); e != nil {
			return e
		}
	} else if _, e := tx.ExecContext(ctx, "DELETE FROM "+ns+"obs_event WHERE recorded<$1", c.cutoff); e != nil {
		return e
	}
	for _, x := range c.erased {
		if err := cmp.Or(a.clearLinkedEvents(ctx, tx, &cleanup{resource: x.resource, id: x.id}), a.clearRuns(ctx, tx, x.resource, x.id)); err != nil {
			return err
		}
		if _, e := tx.ExecContext(ctx, "UPDATE "+ns+"record_changes SET body=body-$1::text[] WHERE resource=$2 AND ($3::bigint=0 OR record_id=$3) AND body ?| $1::text[]", x.fields, x.resource, x.id); e != nil {
			return e
		}
	}
	if e := a.clearQuotes(ctx, tx, c); e != nil {
		return e
	}
	if len(c.erased) > 0 {
		return nil
	}
	for _, id := range append([]int{c.id}, c.also...) {
		one := *c
		one.id = id
		if err := cmp.Or(a.clearLinkedEvents(ctx, tx, &one), a.clearRuns(ctx, tx, one.resource, one.id)); err != nil {
			return err
		}
	}
	if !c.cutoff.IsZero() {
		if _, e := tx.ExecContext(ctx, "DELETE FROM "+ns+"privacy_access WHERE recorded<$1", c.cutoff); e != nil {
			return e
		}
		_, e := tx.ExecContext(ctx, "UPDATE "+ns+"commits SET events='[]' WHERE recorded<$1 AND events<>'[]'", c.cutoff)
		return e
	}
	for _, r := range a.model {
		if c.resource != "" && r.Route != c.resource {
			continue
		}
		names := []string{}
		for _, f := range r.Fields {
			if f.historyExcluded() {
				names = append(names, f.Name)
			}
		}
		if len(names) == 0 {
			continue
		}
		for _, id := range append([]int{c.id}, c.also...) {
			if _, e := tx.ExecContext(ctx, "UPDATE "+ns+"record_changes SET body=body-$1::text[] WHERE resource=$2 AND ($3::bigint=0 OR record_id=$3) AND body ?| $1::text[]", names, r.Route, id); e != nil {
				return e
			}
		}
	}
	return nil
}

// clearRuns takes what automations said about a record out of the stored
// changes. A step can name a person.
func (a *Engine) clearRuns(ctx context.Context, tx *sql.Tx, route string, id int) error {
	c := a.automating()
	if c == nil || route == "" || id < 1 {
		return nil
	}
	fields := []string{c.Runs.Detail}
	if c.waits() {
		fields = append(fields, c.Runs.Left)
	}
	_, e := tx.ExecContext(ctx, "UPDATE "+a.db.schema+"record_changes SET body=body-$1::text[] WHERE resource=$2 AND body->>$3=$4 AND body ?| $1::text[]", fields, c.runs.Route, c.Runs.About, joinRecord(route, id))
	return e
}

// clearQuotes takes what messages quoted out of the stored changes, all at once
// because one text can have many comments.
func (a *Engine) clearQuotes(ctx context.Context, tx *sql.Tx, c *cleanup) error {
	ids, t := slices.Clone(c.said), a.talk()
	for _, x := range c.erased {
		ids = append(ids, x.said...)
	}
	if len(ids) == 0 || t == nil {
		return nil
	}
	fields, texts, these := []string{}, make([]string, len(ids)), make([]string, len(ids))
	for _, name := range []string{t.Messages.Quote, t.Messages.Proposal, t.Messages.Before} {
		if name != "" {
			fields = append(fields, name)
		}
	}
	for i, id := range ids {
		texts[i], these[i] = strconv.Itoa(id), string(encode([]Row{{"kind": t.messages.Alias, "id": id}}))
	}
	ns := a.db.schema
	if _, e := tx.ExecContext(ctx, "UPDATE "+ns+"record_changes SET body=body-$1::text[] WHERE resource=$2 AND record_id=ANY($3::text[]::bigint[]) AND body ?| $1::text[]", fields, t.messages.Route, texts); e != nil {
		return e
	}
	_, e := tx.ExecContext(ctx, `UPDATE `+ns+`commits SET events=(SELECT coalesce(jsonb_agg(CASE WHEN item->>'kind'=$1 AND item->>'id'=ANY($2::text[]) THEN item-'text'-'changes' ELSE item END ORDER BY ord),'[]') FROM jsonb_array_elements(events) WITH ORDINALITY AS e(item,ord)) WHERE jsonb_typeof(events)='array' AND events @> ANY($3::text[]::jsonb[])`, t.messages.Alias, texts, these)
	return e
}

func (a *Engine) cleanupRequest(in Row) (Row, error) {
	return a.runCleanup(in, time.Now().UTC(), false)
}
func (a *Engine) runCleanup(in Row, now time.Time, automatic bool) (Row, error) {
	s := a.state.clone()
	op := argString(in, "operation")
	c := &cleanup{operation: op}
	fields := []string{}
	affected := 0
	confirm := op
	switch op {
	case "schedule":
		if a.db == nil || in["schedule"] == nil {
			return nil, missing
		}
		var sc Schedule
		var keys Row
		if strictJSON(encode(in["schedule"]), &keys) != nil || keys["rotationDays"] == nil || keys["retentionDays"] == nil || keys["destinations"] == nil {
			return nil, fmt.Errorf("supply retentionDays, rotationDays and destinations")
		}
		if err := strictJSON(encode(in["schedule"]), &sc); err != nil || !sc.valid(a) {
			return nil, fmt.Errorf("invalid schedule or unavailable key directory")
		}
		c.schedule = &sc
		confirm += fmt.Sprintf(" keep %d rotate %d destinations [%s]", sc.RetentionDays, sc.RotationDays, strings.Join(sc.Destinations, ","))
	case "rotate":
		if a.db == nil || a.opt.KeyDirectory == "" || a.keyID() == "" {
			return nil, fmt.Errorf("managed encryption required")
		}
		confirm += " " + a.keyID()[:12]
	case "pseudonymize":
		c.resource = argString(in, "resource")
		c.id = num(in["id"])
		r := a.resource(c.resource)
		x := s.edit(c.resource, c.id)
		if r == nil || x == nil || c.id < 1 || in["id"] != float64(c.id) {
			return nil, missing
		}
		if root := a.main(); !automatic && root.follower() && a.isShared(c.resource) {
			return nil, fmt.Errorf("%s are the same in every company. Remove personal data in %s, and it goes everywhere", label(c.resource), *root.first.name.Load())
		}
		for _, f := range a.physical(*r).Fields {
			if !f.protected() && (f.Own == nil || !f.Own.Personal) {
				continue
			}
			fields = append(fields, f.Name)
			if f.Optional {
				delete(x, f.Key)
			} else {
				x[f.Key] = removedValue(c.id)
				if strings.Contains(f.Name, "email") {
					x[f.Key] = fake(f, c.id)
				}
			}
		}
		if len(fields) == 0 {
			return nil, missing
		}
		x["version"] = float64(num(x["version"]) + 1)
		// What became this record had personal data of the same person.
		c.also = s.absorbed(c.resource, c.id)
		for _, id := range append([]int{c.id}, c.also...) {
			for i, event := range s.Events {
				if event["kind"] == r.Alias && num(event["id"]) == id {
					s.retext(i, removedText)
				}
			}
			for _, x := range a.main().pastEvents(&s, "body->>'kind'=$1 AND body->>'id'=$2", r.Alias, strconv.Itoa(id)) {
				s.retell(x, removedText)
			}
		}
		c.said = a.forget(&s, c.resource, c.id)
		s.event(*r, c.id, "Protected fields removed", "privacy")
		affected = 1
		confirm += fmt.Sprintf(" %s/%d", c.resource, c.id)
	case "forget":
		// The same as the action does, such as for a backup that is restored.
		c.resource, c.id = argString(in, "resource"), num(in["id"])
		g := a.forgetter(c.resource)
		if g == nil || c.id < 1 || in["id"] != float64(c.id) {
			return nil, missing
		}
		var e error
		if c, e = a.writer().erase(&s, c.resource, c.id, g); e != nil {
			return nil, e
		}
		fields = c.erased[0].fields
		for _, x := range c.erased {
			if x.id > 0 {
				affected++
			}
		}
		confirm += fmt.Sprintf(" %s/%d", c.resource, c.id)
	case "expire":
		days := num(in["days"])
		if days < 1 || days > 36500 || in["days"] != float64(days) {
			return nil, fmt.Errorf("choose 1 to 36500 days")
		}
		c.cutoff = now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -days)
		older := func(v string) bool { t, e := time.Parse(time.RFC3339Nano, v); return e == nil && t.Before(c.cutoff) }
		for i := range s.Feedback {
			p := &s.Feedback[i]
			if older(p.Created) && p.Status != "open" && p.Message != "[expired]" {
				p.Message = "[expired]"
				p.Resolution = ""
				affected++
			}
		}
		for i, x := range s.Events {
			if older(argString(x, "at")) && x["text"] != expiredText {
				s.retext(i, expiredText)
				affected++
			}
		}
		for _, x := range a.main().pastEvents(&s, "body->>'text'<>'[expired]' AND left(body->>'at',10)<=$1", c.cutoff.Format(time.DateOnly)) {
			if older(argString(x.body, "at")) {
				s.retell(x, expiredText)
				affected++
			}
		}
		confirm += " before " + c.cutoff.Format(time.DateOnly)
	case "scrub_history":
		if a.db == nil {
			return nil, missing
		}
		for _, r := range a.model {
			for _, f := range r.Fields {
				if f.historyExcluded() {
					fields = append(fields, f.Name)
				}
			}
		}
	default:
		return nil, fmt.Errorf("unknown cleanup operation")
	}
	confirm += fmt.Sprintf(" revision %d", s.Revision)
	out := Row{"confirmation": confirm, "revision": s.Revision, "fields": fields, "liveItems": affected, "applied": false}
	if _, ok := in["confirm"]; !ok && !automatic {
		return out, nil
	}
	if !automatic && (argString(in, "confirm") != confirm || in["revision"] != float64(s.Revision)) {
		return nil, conflict
	}
	if automatic {
		c.runDay = now.UTC().Format(time.DateOnly)
	}
	s.pendingCleanup = c
	if op == "rotate" {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		target := a
		if a.root != nil {
			target = a.root
		}
		if e := target.rotate(ctx, now); e != nil {
			return nil, e
		}
	} else if e := a.commit(s); e != nil {
		return nil, e
	}
	if a.root != nil {
		a.opt.PrivacyKey = a.root.opt.PrivacyKey
	}
	if a.db != nil && a.opt.ErasureDirectory != "" && a.replayTicket == "" {
		out["archivePending"] = a.archiveOrders() != nil
	}
	if op == "pseudonymize" {
		if e := a.main().shutOut(c.resource, c.id); e != nil {
			return nil, e
		}
	}
	out["applied"] = true
	out["revision"] = a.state.Revision
	return out, nil
}
func (a *Engine) privacyHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	path := r.URL.Path
	if path == "/api/privacy/orders" {
		if !editor {
			result(w, nil, forbidden)
		} else {
			a.ordersHTTP(w, r)
		}
		return true
	}
	if path != "/privacy" && path != "/api/privacy" && path != "/api/privacy/cleanup" {
		return false
	}
	if !editor {
		result(w, nil, forbidden)
		return true
	}
	var preview Row
	if path == "/privacy" && r.Method == "POST" {
		if e := r.ParseForm(); e != nil {
			http.Error(w, "invalid form", 400)
			return true
		}
		in := Row{"operation": r.PostForm.Get("operation"), "resource": r.PostForm.Get("resource"), "id": float64(parseID(r.PostForm.Get("id"))), "days": float64(parseID(r.PostForm.Get("days")))}
		if in["operation"] == "schedule" {
			for _, name := range []string{"retentionDays", "rotationDays"} {
				n, err := strconv.Atoi(r.PostForm.Get(name))
				if err != nil {
					http.Error(w, "choose whole days", 400)
					return true
				}
				in[name] = n
			}
			in["destinations"] = strings.Join(strings.Fields(r.PostForm.Get("destinations")), " ")
			in["schedule"] = Schedule{in["retentionDays"].(int), in["rotationDays"].(int), append([]string{}, strings.Fields(argString(in, "destinations"))...)}
		}
		if r.PostForm.Has("confirm") {
			in["confirm"] = r.PostForm.Get("confirm")
			in["revision"] = float64(parseID(r.PostForm.Get("revision")))
		}
		v, err := a.cleanupRequest(in)
		if err != nil {
			result(w, nil, err)
			return true
		}
		if v["applied"] == true {
			http.Redirect(w, r, "/privacy#cleanup", 303)
			return true
		}
		preview = v
		delete(in, "schedule")
		preview["input"] = in
	}
	if path == "/api/privacy/cleanup" && r.Method == "POST" {
		in, e := parse(r)
		var v Row
		if e == nil {
			v, e = a.cleanupRequest(in)
		}
		result(w, v, e)
		return true
	}
	if r.Method != "GET" && preview == nil || path == "/api/privacy/cleanup" {
		w.WriteHeader(405)
		return true
	}
	v, e := a.inventory(r.Context())
	if e != nil {
		http.Error(w, "audit unavailable", 503)
		return true
	}
	if path == "/api/privacy" {
		reply(w, v)
	} else {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		v["preview"] = preview
		privacyPage.Execute(w, v)
	}
	return true
}

var privacyPage = template.Must(template.New("privacy").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Privacy · {{.name}}</title><link rel="stylesheet" href="/studio.css"></head>
<body><header><a class="brand" href="/">◈ {{.name}}</a><nav><a href="/studio">Studio</a><a href="/help">Help</a><a href="/api/privacy">JSON ↗</a></nav></header>
<section><h3>Privacy · Revision {{.revision}}</h3><h1>Where personal data goes</h1>
<p>{{if .keyConfigured}}{{if .postgres}}{{.encryptedFields}} classified columns use AES-256-GCM.{{else}}The next local save encrypts the state file.{{end}}{{else}}Storage encryption is off. Use fictional records.{{end}} Editors can read original values. Agent results and new history omit personal and restricted fields.</p>
{{with .lifecycle}}<div class="stats"><div><h3>Key management</h3><strong>{{if .managed}}Managed directory{{else if $.keyConfigured}}Operator key{{else}}Off{{end}}</strong>{{if $.postgres}}<p>{{.rotations}} rotations</p>{{end}}</div>
<div><h3>Text policy</h3><strong>{{if .strict}}Withhold free text{{else}}Screen recognized values{{end}}</strong><p>Declared text fields and feedback</p></div>
<div><h3>Restore protection</h3><strong>{{if .archive}}Archive connected{{else}}Off{{end}}</strong>{{if .archive}}<p>{{.unarchived}} instructions waiting</p>{{end}}</div></div>
{{if $.postgres}}<h2>Scheduled maintenance</h2>
<p>Expire after {{with .schedule.retentionDays}}{{.}} days{{else}}manual approval{{end}} · Rotate {{with .schedule.rotationDays}}every {{.}} days{{else}}manually{{end}} · Last expiry {{or .last_run "never"}}</p>
{{if .failure}}<article role="alert">{{.failure}}. The worker will retry.</article>{{end}}
<h2>Downstream copies · {{.pending}} pending</h2><p>{{.orders}} cleanup orders. Registered destinations and feed consumers acknowledge each order independently.</p>
{{range .waiting}}<div class="rel"><strong>{{.destination}}</strong><span>{{.outstanding}} waiting</span><a href="/api/privacy/orders?consumer={{.destination}}">Inspect orders →</a></div>{{end}}
<a href="#cleanup">Manage schedule and cleanup ↓</a>{{end}}{{end}}
<h2>Field policies · {{len .fields}}</h2>
{{range .fields}}<article><a class="rel" href="/studio?node=field:{{.name}}"><strong>{{.name}}</strong><div>{{.policy.Class}} · {{.policy.Subject}} · {{.policy.Purpose}}</div><span>{{.storage}} ↗</span></a>
<small>{{.access}} · {{.resource}}</small><details><summary>Dependencies and sample value</summary><p>{{index $.examples .name}} · fictional</p>{{range .impact}}<a href="/studio?node={{.}}">{{.}}</a> {{end}}</details></article>{{end}}
<details><summary>{{len .review}} string fields to review</summary><p>These fields have no explicit classification.</p>{{range .review}}<a href="/studio?node=field:{{.}}">{{.}}</a> {{end}}</details>
<details><summary>Recent requests · {{len .access}}</summary><p>Authenticated requests show the identity, surface and granted purposes. These entries do not establish which values were seen.</p>
{{range .access}}<div class="rel"><small>{{.time}} UTC</small><strong>{{.actor}} · {{.surface}}</strong><span>{{.purposes}}</span></div>{{else}}<p>Request auditing requires PostgreSQL.</p>{{end}}</details>
<h2 id="cleanup">Cleanup</h2><p>Preview a change before applying it. Backups, external mirrors and unstructured references require separate review.</p>
{{with .preview}}<article><h3>Preview · No changes saved</h3>
<p>{{.liveItems}} live items affected. {{range .fields}}<code>{{.}}</code> {{end}}</p>
{{if eq .input.operation "schedule"}}<p>This replaces the schedule. Expiry runs on the next worker check, including existing eligible data. Zero disables the corresponding job.</p>{{else if eq .input.operation "rotate"}}<p>Re-encrypt all protected columns together. Previous key generations remain available for recovery.</p>{{else if eq .input.operation "expire"}}<p>Includes earlier PostgreSQL access entries and commit events, which are outside this live count.</p>{{else if eq .input.operation "scrub_history"}}<p>Removes listed fields from all earlier PostgreSQL record images. Live records remain unchanged.</p>{{else}}<p>Replaces protected fields, clears linked activity text and removes protected history fields for this record. Links and record IDs remain.</p>{{end}}
<form method="post" action="/privacy#cleanup">
{{range $k,$v:=.input}}<input type="hidden" name="{{$k}}" value="{{$v}}">{{end}}
<input type="hidden" name="revision" value="{{.revision}}"><label>To apply this irreversible change, type <code>{{.confirmation}}</code><input name="confirm" required autocomplete="off"></label><button>Apply cleanup</button> <a href="/privacy#cleanup">Cancel</a></form></article>
{{else}}
{{if .postgres}}
<details><summary>Set the retention and rotation schedule</summary>
<form method="post" action="/privacy#cleanup"><input type="hidden" name="operation" value="schedule">
<label>Retention days · 0 disables automatic expiry<input name="retentionDays" type="number" required min="0" max="36500" value="{{or .lifecycle.schedule.retentionDays 0}}"></label>
<label>Rotation days · requires managed keys<input name="rotationDays" type="number" required min="0" max="36500" value="{{or .lifecycle.schedule.rotationDays 0}}"></label>
<label>Additional destinations · separate names with spaces<input name="destinations" value="{{range .lifecycle.schedule.destinations}}{{.}} {{end}}"></label><button>Preview schedule</button></form></details>
{{if and .keyConfigured .lifecycle.managed}}<details><summary>Rotate the active encryption key</summary><form method="post" action="/privacy#cleanup"><input type="hidden" name="operation" value="rotate"><button>Preview rotation</button></form></details>{{end}}{{end}}
<details><summary>Replace identifying fields on one record</summary><form method="post" action="/privacy#cleanup"><input type="hidden" name="operation" value="pseudonymize"><label>Resource<input name="resource" required placeholder="Resource name"></label><label>Record ID<input required name="id" type="number" min="1"></label><button>Preview replacement</button></form></details>
<details><summary>Expire activity and closed feedback text</summary><form method="post" action="/privacy#cleanup"><input type="hidden" name="operation" value="expire"><label>Days to keep<input required name="days" type="number" min="1" max="36500"></label><button>Preview expiry</button></form></details>
{{if .postgres}}<details><summary>Scrub legacy record history</summary><form method="post" action="/privacy#cleanup"><input type="hidden" name="operation" value="scrub_history"><button>Preview historical fields</button></form></details>{{end}}
{{end}}
</section></body></html>`))
