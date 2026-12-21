package binnenkern

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// Fixed cohorts prevent visitors from querying arbitrary combinations.
// One shared cache and request budget per public page, no client tracking.
func (d OperatorDirectory) statusPages(directory map[string]string) (map[string]http.HandlerFunc, error) {
	pages := map[string]http.HandlerFunc{}
	for slug, keys := range d.PublicStatus {
		if d.Portfolio == nil || !ident.MatchString(slug) || len(keys) < 5 {
			return nil, fmt.Errorf("public status needs a store and at least five tenants")
		}
		seen := map[string]bool{}
		for _, key := range keys {
			if seen[key] || directory[key] == "" {
				return nil, fmt.Errorf("invalid status cohort")
			}
			seen[key] = true
		}
		var mu sync.Mutex
		var reset, refresh time.Time
		var used int
		var state string
		pages["/status/"+slug] = func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			now := time.Now()
			if now.After(reset) {
				reset = now.Add(time.Minute)
				used = 0
			}
			used++
			if used > 120 {
				mu.Unlock()
				w.Header().Set("Retry-After", "60")
				http.Error(w, "Try later", 429)
				return
			}
			if now.After(refresh) {
				ctx, cancel := context.WithTimeout(r.Context(), time.Second)
				reports, e := d.Portfolio.reports(ctx, keys)
				cancel()
				state = deliveryStatus(keys, reports, e)
				refresh = now.Add(10 * time.Second)
			}
			message := state
			mu.Unlock()
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Delivery status</title><style>body{max-width:42rem;margin:18vh auto;padding:1rem;background:#fafaf7;color:#1b2422;font:16px/1.55 system-ui}h1{letter-spacing:-.045em}small{border-left:4px solid #ff692e;padding-left:10px}</style><small>Background delivery · %s</small><h1>%s</h1><p>Based on recent job failures and delayed deliveries. Reload for an update.</p></html>`, slug, message)
		}
	}
	return pages, nil
}
func deliveryStatus(keys []string, reports map[string]*TenantReport, e error) string {
	const unknown = "Status unavailable"
	if e != nil || len(keys) < 5 {
		return unknown
	}
	delayed := false
	for _, key := range keys {
		v := reports[key]
		if v == nil || v.Stale {
			return unknown
		}
		delayed = delayed || v.Failed+v.Dead+v.Overdue > 0
	}
	if delayed {
		return "Delivery issues reported"
	}
	return "No delivery issues reported"
}
