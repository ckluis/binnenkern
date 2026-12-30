package main

import (
	"context"
	"fmt"
	bk "github.com/ckluis/binnenkern/framework"
	"log"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Each slot always belongs to exactly one host. Never repoint a live engine,
// reuse a SQL session across tenants, or close an
// engine serving a request, unless the workspace was stopped: then those end,
// and a save that is under way is there completely or not at all.
type resident struct {
	handler http.Handler
	close   func()
	ready   chan struct{}
	users   int
	// life ends when the workspace is stopped. Pages that listen for changes
	// would otherwise keep it at work for as long as somebody has one open.
	life         context.Context
	end          context.CancelFunc
	used, opened time.Time
}

// leaveWithin is how long requests of a stopped workspace may still take.
const leaveWithin = 5 * time.Second

type tenantPool struct {
	mu    sync.Mutex
	limit int
	live  map[string]*resident
	retry map[string]time.Time
	hosts map[string]deployment
	// hall knows the workspaces that people made without help.
	hall *bk.Hall
	// reports takes what the workspaces of the hall tell about themselves.
	reports *bk.Portfolio
	// shut tells whether a host is not open any more.
	shut    func(context.Context, string) bool
	leaving sync.WaitGroup
	// interval is the rest between two passes, pass how long the last one took
	// and began when the present one started.
	interval, pass time.Duration
	began          time.Time
	load           func(string, deployment) (http.Handler, func(), error)
}

func openHost(host string, d deployment) (http.Handler, func(), error) {
	app, e := d.open(false)
	if e != nil {
		return nil, nil, e
	}
	h, e := bk.Fleet(map[string]*bk.Engine{host: app})
	if e != nil {
		app.Close()
		return nil, nil, e
	}
	return h, app.Close, nil
}

func newPool(hosts map[string]deployment, limit int, hall *bk.Hall) (*tenantPool, error) {
	if hall == nil || len(hosts) > 0 {
		if err := validateFleet(hosts); err != nil {
			return nil, err
		}
	}
	if limit < 1 {
		return nil, fmt.Errorf("positive fleet limit required")
	}
	for host, d := range hosts {
		if d.MaxResidentRows <= 0 {
			return nil, fmt.Errorf("%s needs MaxResidentRows in bounded mode", host)
		}
	}
	p := &tenantPool{limit: limit, hosts: hosts, hall: hall, live: map[string]*resident{}, retry: map[string]time.Time{}, load: openHost}
	p.shut = p.isShut
	return p, nil
}

// find tells what belongs to a host, and whether it is stopped.
func (p *tenantPool) find(ctx context.Context, host string) (d deployment, stopped, ok bool) {
	if d, ok = p.hosts[host]; ok || p.hall == nil {
		return d, false, ok
	}
	w, ok := p.hall.Find(ctx, host)
	return deployment{hall: p.hall, space: w, portfolio: p.reports}, ok && p.hall.Stopped(w), ok
}

// all are the hosts that are open now.
func (p *tenantPool) all(ctx context.Context) map[string]deployment {
	if p.hall == nil {
		return p.hosts
	}
	out := map[string]deployment{}
	for host, w := range p.hall.Hosts(ctx) {
		out[host] = deployment{hall: p.hall, space: w, portfolio: p.reports}
	}
	for host, d := range p.hosts {
		out[host] = d
	}
	return out
}

// isShut tells whether a host was open and is not any more.
func (p *tenantPool) isShut(ctx context.Context, host string) bool {
	_, stopped, ok := p.find(ctx, host)
	return stopped || !ok
}

// release ends what runs for hosts that are not open any more. Whoever comes
// after a new start gets an engine of its own, so nothing of the old one stays.
func (p *tenantPool) release(ctx context.Context) {
	p.mu.Lock()
	hosts := slices.Collect(maps.Keys(p.live))
	p.mu.Unlock()
	for _, host := range hosts {
		if !p.shut(ctx, host) {
			continue
		}
		p.mu.Lock()
		r := p.live[host]
		if r == nil || r.ready != nil {
			p.mu.Unlock()
			continue
		}
		delete(p.live, host)
		p.mu.Unlock()
		r.end()
		p.leaving.Go(func() {
			// Who still uses it gets a moment to leave. A slow download can take an
			// hour, and until the engine closes it goes on sending emails.
			for deadline := time.Now().Add(leaveWithin); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				p.mu.Lock()
				users := r.users
				p.mu.Unlock()
				if users == 0 {
					break
				}
			}
			r.close()
		})
	}
}

// watch looks every few seconds which workspaces were stopped, also by a
// command or another server.
func (p *tenantPool) watch(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
			p.release(ctx)
		}
	}
}

// every is how long it takes at most until a parked workspace reports again.
func (p *tenantPool) every() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	pass := p.pass
	if !p.began.IsZero() {
		pass = max(pass, time.Since(p.began))
	}
	return p.interval + pass
}

func (p *tenantPool) acquire(ctx context.Context, host string, d deployment) *resident {
	for ctx.Err() == nil {
		p.mu.Lock()
		if r := p.live[host]; r != nil {
			if wait := r.ready; wait != nil {
				p.mu.Unlock()
				select {
				case <-wait:
					continue
				case <-ctx.Done():
					return nil
				}
			}
			r.users++
			p.mu.Unlock()
			return r
		}
		if time.Now().Before(p.retry[host]) {
			p.mu.Unlock()
			return nil
		}
		var old *resident
		if len(p.live) >= p.limit {
			var victim string
			for k, r := range p.live {
				if r.ready == nil && r.users == 0 && (old == nil || r.used.Before(old.used)) {
					victim, old = k, r
				}
			}
			if old == nil {
				p.mu.Unlock()
				return nil
			}
			delete(p.live, victim)
		}
		r := &resident{ready: make(chan struct{}), users: 1}
		r.life, r.end = context.WithCancel(context.Background())
		p.live[host] = r
		p.mu.Unlock()
		if old != nil {
			old.end()
			old.close()
		}
		var h http.Handler
		var stop func()
		err := fmt.Errorf("it did not open")
		func() {
			// Nobody would get in any more if this ended halfway.
			defer func() {
				if v := recover(); v != nil {
					log.Printf("Fleet host %s: %v", host, v)
				}
			}()
			h, stop, err = p.load(host, d)
		}()
		p.mu.Lock()
		close(r.ready)
		r.ready = nil
		if err != nil {
			delete(p.live, host)
			p.retry[host] = time.Now().Add(5 * time.Second)
			p.mu.Unlock()
			log.Printf("Fleet host %s unavailable", host)
			return nil
		}
		delete(p.retry, host)
		r.handler, r.close, r.opened = h, stop, time.Now()
		p.mu.Unlock()
		return r
	}
	return nil
}

func (p *tenantPool) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	host := strings.ToLower(strings.Split(req.Host, ":")[0])
	d, stopped, ok := p.find(req.Context(), host)
	if !ok {
		http.NotFound(w, req)
		return
	}
	if stopped {
		stoppedPage(w)
		return
	}
	r := p.acquire(req.Context(), host, d)
	if r == nil {
		w.Header().Set("Retry-After", "5")
		http.Error(w, "Workspace unavailable", 503)
		return
	}
	defer func() { p.mu.Lock(); r.users--; r.used = time.Now(); p.mu.Unlock() }()
	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()
	defer context.AfterFunc(r.life, cancel)()
	r.handler.ServeHTTP(w, req.WithContext(ctx))
}

// A separate, sequential maintenance slot prevents a busy tenant from
// starving parked tenants. The sweep does not displace the request cache.
func (p *tenantPool) sweep(ctx context.Context) {
	hosts := p.all(ctx)
	p.release(ctx)
	names := make([]string, 0, len(hosts))
	for k := range hosts {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, host := range names {
		if ctx.Err() != nil {
			return
		}
		p.mu.Lock()
		r := p.live[host]
		warm := r != nil && r.ready == nil && time.Since(r.opened) >= time.Minute
		p.mu.Unlock()
		// A pass takes long, and somebody may have stopped it meanwhile.
		if warm || p.shut(ctx, host) {
			continue
		}
		var a *bk.Engine
		o, e := hosts[host].options(true)
		if e == nil {
			// A server that opens does not look at every record again either.
			o.Trusted = true
			a, e = bk.Open(o)
		}
		if e == nil {
			e = p.service(ctx, host, a.ServiceTenant)
			a.Close()
		}
		if e != nil {
			log.Printf("Fleet maintenance failed for %s", host)
		}
	}
}

// service lets a pass end soon after somebody stops the workspace.
func (p *tenantPool) service(ctx context.Context, host string, pass func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			select {
			case <-ctx.Done():
			case <-time.After(3 * time.Second):
				if p.shut(ctx, host) {
					cancel()
				}
			}
		}
	}()
	if e := pass(ctx); e != nil && !p.shut(ctx, host) {
		return e
	}
	return nil
}

func (p *tenantPool) run(ctx context.Context, interval time.Duration) {
	p.mu.Lock()
	p.interval = interval
	p.mu.Unlock()
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
		start := time.Now()
		p.mu.Lock()
		p.began = start
		p.mu.Unlock()
		p.sweep(ctx)
		p.mu.Lock()
		p.began, p.pass = time.Time{}, time.Since(start)
		p.mu.Unlock()
		log.Printf("Fleet maintenance pass duration=%s hosts=%d", time.Since(start), len(p.all(ctx)))
	}
}
