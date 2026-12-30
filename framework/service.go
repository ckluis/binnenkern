package binnenkern

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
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
	now := time.Now()
	err := errors.Join(a.tick(now), a.maintain(now), a.doWaiting(ctx, now.Add(catchUpFor)), a.indexEvaluations(ctx))
	if !a.opt.DisableObservation {
		_, e := a.db.ExecContext(ctx, "DELETE FROM "+a.db.schema+"obs_event WHERE expires<=now()")
		err = errors.Join(err, e)
	}
	for name, d := range a.opt.Destinations {
		if ctx.Err() != nil {
			return errors.Join(err, ctx.Err())
		}
		err = errors.Join(err, a.deliverBatch(ctx, name, d, 1))
	}
	if a.opt.Portfolio != nil {
		err = errors.Join(err, a.SendReport(ctx))
	}
	return err
}

// catchUpFor is how long one pass works on what waits in one workspace. The
// next pass goes on with the rest, so that a long campaign holds up nobody.
const catchUpFor = 20 * time.Second

// doWaiting does what a workspace that nobody visits would do by itself: its
// schedules and automations, also those that waited, and its emails and calls.
// Each marks what it takes in the database first, as with several servers, so
// an engine that opens meanwhile does nothing twice.
func (a *Engine) doWaiting(ctx context.Context, until time.Time) error {
	c := a.config
	if a.opt.ReadAPI || c.Mail == nil && c.Schedules == nil && c.Automations == nil {
		return nil
	}
	a.openCompanies()
	all := []*Engine{a}
	var err error
	if g := a.group; g != nil {
		g.mu.Lock()
		words := slices.Sorted(maps.Keys(g.members))
		for _, word := range words {
			all = append(all, g.members[word])
		}
		g.mu.Unlock()
		for _, m := range all[1:] {
			// A company takes over what changed before it does any work.
			err = errors.Join(err, steady(func() error {
				done, e := m.beginDecision()
				if e == nil {
					done()
				}
				return e
			}))
		}
	}
	var jobs []func() (bool, error)
	for _, m := range all {
		if !m.opt.HoldSchedules {
			if c.Schedules != nil {
				jobs = append(jobs, m.runSchedules)
			}
			if c.Automations != nil {
				jobs = append(jobs, m.runAutomations)
				if c.Automations.Calls != nil {
					jobs = append(jobs, func() (bool, error) { return m.makeCalls(ctx) })
				}
			}
			if c.OwnReports != nil && c.OwnReports.Sends != nil {
				jobs = append(jobs, m.runSends)
			}
			if c.Mail != nil && c.Mail.Mailings != nil {
				jobs = append(jobs, m.runMailings)
			}
		}
		if c.Mail != nil {
			jobs = append(jobs, func() (bool, error) { return m.mailNext(ctx, m.now()) })
		}
	}
	// One step of each at a time, until a whole round finds nothing. What one
	// did can give another work, such as the email of an automation.
	for busy := true; busy; {
		busy = false
		for i, job := range jobs {
			if ctx.Err() != nil || time.Now().After(until) {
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
