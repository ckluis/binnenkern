package binnenkern

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

// ServiceTenant runs one catch-up pass on a privately owned engine opened
// with CheckOnly. The caller must close it after the pass. No HTTP traffic.
func (a *Engine) ServiceTenant(ctx context.Context) error {
	if a.db == nil || a.opt.Tenant == "" || !a.opt.CheckOnly || a.opt.InitDatabase || a.rec != nil {
		return fmt.Errorf("expected offline tenant engine")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	a.startObservation()
	defer a.leaveOutside()
	until := time.Now().Add(catchUpFor)
	if a.config.Companies != nil && a.opt.Company == "" {
		// The first company also has to know that there are others.
		a.group = newGroup(a)
	}
	err := a.serve(ctx, until)
	if ctx.Err() == nil {
		err = errors.Join(err, a.askBank(ctx))
	}
	err = errors.Join(err, a.serveCompanies(ctx, until))
	if a.group != nil && ctx.Err() == nil {
		err = errors.Join(err, a.group.carryParked(ctx, until))
	}
	err = errors.Join(err, steady(func() error { return a.indexEvaluations(ctx) }))
	if ctx.Err() != nil {
		return errors.Join(err, ctx.Err())
	}
	if a.opt.Portfolio != nil {
		err = errors.Join(err, steady(func() error { return a.SendReport(ctx) }))
	}
	return err
}

// serve does the work of one company.
func (a *Engine) serve(ctx context.Context, until time.Time) error {
	now := time.Now()
	err := errors.Join(steady(func() error { return a.tick(now) }), steady(func() error { return a.maintain(now) }))
	stood, e := a.stands()
	answers := a.askOutside(ctx, until)
	err = errors.Join(err, a.doWaiting(ctx, until))
	err = errors.Join(err, e, answers())
	if now, e := a.stands(); ctx.Err() == nil && e == nil && now != stood {
		// What came in can give work, such as the answer to an email.
		err = errors.Join(err, a.doWaiting(ctx, until))
	}
	if !a.opt.DisableObservation {
		_, e := a.db.ExecContext(ctx, "DELETE FROM "+a.db.schema+"obs_event WHERE expires<=now()")
		err = errors.Join(err, e)
	}
	for name, d := range a.opt.Destinations {
		if ctx.Err() != nil {
			return errors.Join(err, ctx.Err())
		}
		err = errors.Join(err, steady(func() error { return a.deliverBatch(ctx, name, d, 1) }))
	}
	return err
}

// serveCompanies opens the companies after the first one by one, so that many
// of them take no more memory and connections than one. The next pass goes on
// where the time was up.
func (a *Engine) serveCompanies(ctx context.Context, until time.Time) error {
	g := a.group
	if g == nil || len(a.state.Companies) == 0 {
		return nil
	}
	list, e := g.listed()
	if e != nil {
		return e
	}
	kept := a.betweenPasses()
	from := max(0, slices.IndexFunc(list, func(c Company) bool { return c.Word == kept.next }))
	kept.next = ""
	defer func() { a.keepBetween(kept) }()
	var err error
	for i, c := range slices.Concat(list[from:], list[:from]) {
		if ctx.Err() != nil || i > 0 && time.Now().After(until) {
			kept.next = c.Word
			return err
		}
		m, _, e := g.member(c.Word)
		if e == nil {
			// A company takes over what changed before it does any work.
			e = steady(func() error {
				done, e := m.beginDecision()
				if e == nil {
					done()
				}
				return e
			})
		}
		if e == nil {
			e = m.serve(ctx, until)
			m.leaveOutside()
		}
		err = errors.Join(err, e)
		g.empty()
	}
	return err
}

// empty closes the companies that are open, also those that others needed.
func (g *group) empty() {
	g.mu.Lock()
	open := slices.Collect(maps.Values(g.members))
	clear(g.members)
	clear(g.doors)
	g.mu.Unlock()
	for _, m := range open {
		m.Close()
	}
}

// catchUpFor is how long one pass starts new work in one workspace. The next
// pass goes on with the rest, so that a long campaign holds up nobody. Every
// kind of work gets one turn, however long the workspace took to open.
const catchUpFor = 20 * time.Second

// between is what an engine that stays open remembers, for one that opens at
// every pass: the records that a schedule failed on today, the automations
// that lost the database, the campaigns that wait after a fault, and the
// company that is next.
type between struct {
	tried map[string]bool
	lost  map[int]int
	held  map[int]heldMailing
	next  string
}

var passes = struct {
	sync.Mutex
	of map[string]between
}{of: map[string]between{}}

func (a *Engine) betweenPasses() between {
	passes.Lock()
	defer passes.Unlock()
	k := passes.of[a.opt.DatabaseURL+" "+a.db.schema]
	k.tried, k.lost, k.held = maps.Clone(k.tried), maps.Clone(k.lost), maps.Clone(k.held)
	return k
}

func (a *Engine) keepBetween(k between) {
	if len(k.tried) > 0 {
		// Others may be saving at this moment.
		steady(func() error {
			return a.nowWith(func() {
				today := "/" + a.day(0)
				maps.DeleteFunc(k.tried, func(at string, _ bool) bool { return !strings.HasSuffix(at, today) })
			})
		})
	}
	name := a.opt.DatabaseURL + " " + a.db.schema
	passes.Lock()
	defer passes.Unlock()
	if len(k.tried)+len(k.lost)+len(k.held) == 0 && k.next == "" {
		delete(passes.of, name)
	} else {
		passes.of[name] = k
	}
}

// doWaiting does what a workspace that nobody visits would do by itself: its
// schedules and automations, also those that waited, and its emails and calls.
// Each marks what it takes in the database first, as with several servers, so
// an engine that opens meanwhile does nothing twice.
func (a *Engine) doWaiting(ctx context.Context, until time.Time) error {
	c := a.config
	if a.opt.ReadAPI || c.Mail == nil && c.Schedules == nil && c.Automations == nil {
		return nil
	}
	kept := a.betweenPasses()
	a.tried, a.lostRuns, a.mailingsHeld = kept.tried, kept.lost, kept.held
	defer func() {
		kept := a.betweenPasses()
		kept.tried, kept.lost, kept.held = a.tried, a.lostRuns, a.mailingsHeld
		a.keepBetween(kept)
	}()
	var jobs []func() (bool, error)
	if !a.opt.HoldSchedules {
		if c.Schedules != nil {
			jobs = append(jobs, a.runSchedules)
		}
		if c.Automations != nil {
			jobs = append(jobs, a.runAutomations)
			if c.Automations.Calls != nil {
				jobs = append(jobs, func() (bool, error) { return a.makeCalls(ctx) })
			}
		}
		if c.OwnReports != nil && c.OwnReports.Sends != nil {
			jobs = append(jobs, a.runSends)
		}
		if c.Mail != nil && c.Mail.Mailings != nil {
			jobs = append(jobs, a.runMailings)
		}
	}
	if c.Mail != nil {
		jobs = append(jobs, func() (bool, error) { return a.mailNext(ctx, a.now()) })
	}
	var err error
	// One step of each at a time, until a whole round finds nothing. What one
	// did can give another work, such as the email of an automation.
	for round, busy := 0, true; busy; round++ {
		busy = false
		for i, job := range jobs {
			if ctx.Err() != nil || round > 0 && time.Now().After(until) {
				return err
			}
			if job == nil {
				continue
			}
			var more bool
			if e := steady(func() (e error) { more, e = job(); return }); e != nil {
				// The next pass tries this one again.
				err, jobs[i] = errors.Join(err, e), nil
			}
			busy = busy || more
		}
	}
	return err
}
