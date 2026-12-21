package binnenkern

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"
)

type Delivery struct{ Action, Destination string }
type Destination struct {
	Endpoint, Secret string
	Transport        http.RoundTripper `json:"-"`
}

func (a *Engine) checkDestinations() error {
	for k, d := range a.opt.Destinations {
		u, e := url.Parse(d.Endpoint)
		if !ident.MatchString(k) || e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(d.Secret) < 32 || a.db == nil && a.opt.DatabaseURL == "" {
			return fmt.Errorf("invalid HTTPS destination %s", k)
		}
	}
	return nil
}

// A worker claims one durable receipt at a time. No database transaction or
// decision lock is held while calling the configured receiver.
func (a *Engine) deliverBatch(ctx context.Context, name string, d Destination, limit int) error {
	ns := a.db.schema
	for n := 0; n < limit; n++ {
		var ticket, lease, action, resource string
		var revision, record, model, attempt int
		e := a.db.QueryRowContext(ctx, `UPDATE `+ns+`outbox SET status='sending',attempts=attempts+1,lease=gen_random_uuid(),next_attempt=now()+interval '60 seconds'
 WHERE ticket=(SELECT ticket FROM `+ns+`outbox WHERE destination=$1 AND status IN ('ready','sending') AND next_attempt<=now() ORDER BY next_attempt,revision FOR UPDATE SKIP LOCKED LIMIT 1)
 RETURNING ticket::text,lease::text,operation,resource,revision,record_id,model,attempts`, name).Scan(&ticket, &lease, &action, &resource, &revision, &record, &model, &attempt)
		if e == sql.ErrNoRows {
			return nil
		}
		if e != nil {
			return e
		}
		body := encode(Row{"id": ticket, "tenant": a.opt.Tenant, "revision": revision, "action": action, "resource": resource, "record": record, "model": model})
		req, e := http.NewRequestWithContext(ctx, "POST", d.Endpoint, bytes.NewReader(body))
		if e != nil {
			return e
		}
		stamp := fmt.Sprint(time.Now().Unix())
		mac := hmac.New(sha256.New, []byte(d.Secret))
		mac.Write([]byte(stamp + "."))
		mac.Write(body)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", ticket)
		req.Header.Set("X-BK-Time", stamp)
		req.Header.Set("X-BK-Signature", fmt.Sprintf("%x", mac.Sum(nil)))
		client := http.Client{Timeout: 5 * time.Second, Transport: d.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		started := time.Now()
		res, e := client.Do(req)
		code := 0
		if e == nil {
			code = res.StatusCode
			res.Body.Close()
		}
		state := "ready"
		if code >= 200 && code < 300 {
			state = "sent"
		} else if attempt >= 6 {
			state = "dead"
		}
		outcome := "ok"
		if state != "sent" {
			outcome = "delivery_" + state
		}
		a.sendObservation(Observation{sample: sample{time.Now().UTC(), "worker", "action:" + action, "delivery", code, time.Since(started).Microseconds(), int64(model)}, Revision: revision, Release: fmt.Sprintf("%s.v%d", a.opt.Release, model), Outcome: outcome})
		_, e = a.db.ExecContext(ctx, "UPDATE "+ns+"outbox SET status=$1,response=$2,next_attempt=now()+$3::int*interval '1 second',lease=NULL WHERE ticket=$4 AND lease=$5", state, code, 5<<min(attempt-1, 8), ticket, lease)
		if e != nil {
			return e
		}
	}
	return nil
}
func (a *Engine) startDelivery() {
	if len(a.opt.Destinations) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancelDelivery = cancel
	a.deliveryDone = make(chan struct{})
	// Each destination advances independently. Limit active batches across the tenant.
	slots := make(chan struct{}, 4)
	var workers sync.WaitGroup
	var faults int
	var mu sync.Mutex
	for name, d := range a.opt.Destinations {
		workers.Add(1)
		go func() {
			defer workers.Done()
			tick := time.NewTicker(500 * time.Millisecond)
			defer tick.Stop()
			failed := false
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
				}
				select {
				case <-ctx.Done():
					return
				case slots <- struct{}{}:
				}
				err := a.deliverBatch(ctx, name, d, 32)
				<-slots
				if (err != nil) != failed {
					failed = err != nil
					mu.Lock()
					if failed {
						faults++
					} else {
						faults--
					}
					a.deliveryFault.Store(faults > 0)
					mu.Unlock()
				}
			}
		}()
	}
	go func() { workers.Wait(); close(a.deliveryDone) }()
}
