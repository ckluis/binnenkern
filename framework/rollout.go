package binnenkern

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Target is a named action or report. A gate can narrow existing permissions
// only. A tenant stays in the same bucket as coverage increases.
type Rollout struct {
	Target  string
	Percent int
}
type RolloutDecision struct {
	Target              string
	Percent, Generation int
}
type FeatureStatus struct {
	Key, Target         string
	Percent, Generation int
	Enabled             bool
}
type Directive struct {
	Tenant, Key, Target string
	Percent, Generation int
	Catalog             int64
	Status              string
}

func (a *Engine) checkRollouts() error {
	targets := map[string]bool{}
	for name, f := range a.config.Rollouts {
		if !ident.MatchString(name) || f.Percent < 0 || f.Percent > 100 || targets[f.Target] || a.definition(f.Target) == nil || !strings.HasPrefix(f.Target, "action:") && !strings.HasPrefix(f.Target, "report:") {
			return fmt.Errorf("invalid rollout %s", name)
		}
		targets[f.Target] = true
	}
	return nil
}
func (a *Engine) feature(name string) FeatureStatus {
	r, ok := a.config.Rollouts[name]
	if !ok {
		return FeatureStatus{}
	}
	f := FeatureStatus{Key: name, Target: r.Target, Percent: r.Percent}
	if d, found := a.state.Rollouts[name]; found {
		if d.Target != r.Target {
			return FeatureStatus{}
		}
		f.Percent = d.Percent
		f.Generation = d.Generation
	}
	b := sha256.Sum256(encode([]string{a.config.Name, name, a.opt.Tenant}))
	f.Enabled = int(binary.BigEndian.Uint32(b[:4])%100) < f.Percent
	return f
}
func (a *Engine) features() []FeatureStatus {
	var out []FeatureStatus
	for _, name := range slices.Sorted(maps.Keys(a.config.Rollouts)) {
		out = append(out, a.feature(name))
	}
	return out
}
func (a *Engine) applyDirective(ctx context.Context, c *fleetCall) error {
	d := c.Directive
	if d == nil || d.Tenant != a.opt.Tenant || d.Percent < 0 || d.Percent > 100 {
		return forbidden
	}
	done, e := a.commandDecision(ctx)
	if e != nil {
		return e
	}
	defer done()
	f := a.feature(d.Key)
	if f.Key == "" || d.Catalog != a.version || f.Target != d.Target || d.Generation != f.Generation {
		return conflict
	}
	s := a.state.clone()
	if s.Rollouts == nil {
		s.Rollouts = map[string]RolloutDecision{}
	}
	s.Rollouts[f.Key] = RolloutDecision{f.Target, d.Percent, f.Generation + 1}
	a.principal = "operator/" + c.Operator
	a.origin = fmt.Sprintf("rollout %s %d -> %d", d.Key, f.Percent, d.Percent)
	return a.commit(s)
}
