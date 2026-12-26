package binnenkern

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
)

// Filter historical images again for legacy journals.
// It is deliberately restricted to administrators and is never a reader tool.
func (a *Engine) auditHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	path := r.URL.Path
	if path == "/history" && r.Method == "GET" && editor && a.db != nil {
		a.journal(w, r)
		return true
	}
	if path != "/api/history" && path != "/api/changes" && path != "/api/changes/ack" && path != "/api/improvements" {
		return false
	}
	if !editor {
		result(w, nil, forbidden)
		return true
	}
	if path == "/api/improvements" && r.Method == "GET" {
		reply(w, a.improvements())
		return true
	}
	if a.db == nil {
		http.Error(w, "requires PostgreSQL", 400)
		return true
	}
	ns := a.db.schema
	ctx := r.Context()
	query := r.URL.Query()
	consumer := query.Get("consumer")
	if consumer != "" && ident.MatchString(consumer) {
		var lineage string
		if err := a.db.QueryRowContext(ctx, "SELECT lineage::text FROM "+ns+"privacy_policy").Scan(&lineage); err != nil {
			http.Error(w, "lineage unavailable", 503)
			return true
		}
		w.Header().Set("X-Privacy-Lineage", lineage)
		var pending bool
		if err := a.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+ns+"privacy_deliveries WHERE destination=$1 AND acknowledged IS NULL)", consumer).Scan(&pending); err != nil {
			http.Error(w, "delivery check failed", 503)
			return true
		}
		if pending {
			w.Header().Set("X-Privacy-Pending", "true")
			if r.Method == "POST" {
				result(w, nil, conflict)
				return true
			}
		}
	}
	if path == "/api/changes/ack" && r.Method == "POST" {
		input, e := parse(r)
		rev, previous := num(input["revision"]), num(input["previous"])
		if e != nil || !ident.MatchString(consumer) || previous < 0 || rev <= previous || input["revision"] != float64(rev) || input["previous"] != float64(previous) {
			http.Error(w, "invalid checkpoint", 400)
			return true
		}
		var saved int
		e = a.db.QueryRowContext(ctx, `INSERT INTO `+ns+`consumer_offsets AS o(consumer,revision)
 SELECT $1,$2 WHERE EXISTS(SELECT 1 FROM `+ns+`commits WHERE revision=$2) AND
 ($3::bigint=0 OR EXISTS(SELECT 1 FROM `+ns+`consumer_offsets WHERE consumer=$1 AND revision=$3))
 ON CONFLICT(consumer) DO UPDATE SET revision=excluded.revision WHERE o.revision=$3 RETURNING revision`, consumer, rev, previous).Scan(&saved)
		if e != nil {
			result(w, nil, conflict)
		} else {
			reply(w, Row{"revision": saved})
		}
		return true
	}
	if r.Method != "GET" || path == "/api/changes/ack" {
		http.Error(w, "method not allowed", 405)
		return true
	}
	var args []any
	var stmt string
	if path == "/api/history" {
		route := query.Get("resource")
		id := parseID(query.Get("id"))
		if id <= 0 || a.resource(route) == nil || route == a.copiesRoute() {
			result(w, nil, missing)
			return true
		}
		stmt = "SELECT to_jsonb(c)-'events'||jsonb_build_object('record',d.body) FROM " + ns + "commits c JOIN " + ns + "record_changes d USING(revision) WHERE d.resource=$1 AND d.record_id=$2"
		args = []any{route, id}
		if query.Has("at") {
			v, e := strconv.Atoi(query.Get("at"))
			if e != nil || v < 1 {
				http.Error(w, "invalid revision", 400)
				return true
			}
			stmt += " AND c.revision<=$3 ORDER BY c.revision DESC LIMIT 1"
			args = append(args, v)
		} else {
			stmt += " ORDER BY c.revision DESC LIMIT 100"
		}
	} else {
		after := 0
		if consumer != "" {
			if !ident.MatchString(consumer) || query.Has("after") {
				http.Error(w, "invalid consumer", 400)
				return true
			}
			if err := a.db.QueryRowContext(ctx, "SELECT coalesce((SELECT revision FROM "+ns+"consumer_offsets WHERE consumer=$1),0)", consumer).Scan(&after); err != nil {
				http.Error(w, "checkpoint unavailable", 503)
				return true
			}
			w.Header().Set("X-Checkpoint", fmt.Sprint(after))
		} else if query.Has("after") {
			n, e := strconv.Atoi(query.Get("after"))
			if e != nil || n < 0 {
				http.Error(w, "invalid revision", 400)
				return true
			}
			after = n
		}
		stmt = `SELECT to_jsonb(c)||jsonb_build_object('records',coalesce((SELECT jsonb_agg(jsonb_build_object('resource',resource,'id',record_id,'body',body) ORDER BY resource,record_id) FROM ` + ns + `record_changes d WHERE d.revision=c.revision AND d.resource<>$2),'[]')) FROM ` + ns + `commits c WHERE revision>$1 ORDER BY revision LIMIT 50`
		args = []any{after, a.copiesRoute()}
	}
	rows, e := a.db.QueryContext(ctx, stmt, args...)
	if e != nil {
		http.Error(w, "history unavailable", 503)
		return true
	}
	defer rows.Close()
	out := []json.RawMessage{}
	for rows.Next() {
		var raw []byte
		if e = rows.Scan(&raw); e != nil {
			http.Error(w, "invalid history", 503)
			return true
		}
		out = append(out, a.outbound(raw, true))
	}
	if rows.Err() != nil {
		http.Error(w, "history unavailable", 503)
		return true
	}
	reply(w, out)
	return true
}

// Group unresolved reports by canonical subject. Propose read-only checks from
// curated names, never by sending free-form customer text to an external service.
func (a *Engine) improvements() []Row {
	groups := map[string]Row{}
	out := []Row{}
	for _, item := range a.state.Feedback {
		if item.Status != "open" && !(item.Status == "accepted" && item.Alias == "") {
			continue
		}
		key := item.Level + ":" + item.Target
		g := groups[key]
		if g == nil {
			g = Row{"subject": key, "ids": []int{}, "suggestion": "Review and redact a representative question"}
			groups[key] = g
			out = append(out, g)
		}
		if item.Reopened > 0 {
			n, _ := g["reopened"].(int)
			g["reopened"] = n + item.Reopened
		}
		g["ids"] = append(g["ids"].([]int), item.ID)
		if item.Level != "workflow" && item.Level != "action" && item.Level != "report" && item.Level != "field" {
			continue
		}
		check, valid := a.suggestedCheck(item)
		if valid {
			if _, ok := g["drafts"]; !ok {
				g["drafts"] = []CheckResult{}
			}
			g["drafts"] = append(g["drafts"].([]CheckResult), a.replayFor(fmt.Sprintf("feedback %d", item.ID), check, item.Reporter))
			g["suggestion"] = "Review the proposed check and reproduce the original request before accepting"
		}
	}
	return out
}
