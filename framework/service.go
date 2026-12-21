package binnenkern

import (
	"context"
	"errors"
	"fmt"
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
	err := errors.Join(a.tick(now), a.maintain(now), a.indexEvaluations(ctx))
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
