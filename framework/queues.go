package binnenkern

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
)

// A Queue lets records wait for a place under another one, such as people for a
// training that is full. As soon as there is room, the first one moves up.
type Queue struct {
	// Under links to the record with the places, and Free is a calculated number
	// on it: how many are left.
	Under, Free string
	// Do is the action that takes a place. Its Scope says who waits.
	Do string
	// Since is the moment from which somebody waits. Whoever waits longest goes
	// first. Without it that is whoever came first.
	Since string `json:"Since,omitempty"`
	// News is a yes or no that turns to yes for somebody who had to wait.
	News string `json:"News,omitempty"`
}

func (a *Engine) checkQueues() error {
	for _, route := range sortedKeys(a.config.Queues) {
		q, r := a.config.Queues[route], a.resource(route)
		bad := func(what string) error { return fmt.Errorf("the queue of %s needs %s", route, what) }
		if r == nil || a.isLine(route) {
			return bad("a list of its own")
		}
		under := r.field(q.Under)
		if under == nil || under.Ref == "" || under.Optional || under.protected() {
			return bad("a link to the record with the places")
		}
		if f := a.resource(under.Ref).fieldOrNil(q.Free); f == nil || f.Formula == "" || f.protected() {
			return bad("a calculated number of places that are left")
		}
		d, ok := a.config.Actions[q.Do]
		if !ok || d.Resource != route || d.Scope == "" || len(d.Set) == 0 || len(d.Inputs) > 0 || d.watched() || d.Event != "" || d.After != "" || d.Creates != nil || d.Attach != nil || d.Extension != nil || d.Forgets != nil {
			return bad("an action that takes a place and asks for nothing")
		}
		if f := r.field(q.Since); q.Since != "" && (f == nil || f.Type != "string" && f.Type != "date" || f.protected()) {
			return bad("the moment from which somebody waits")
		}
		if f := r.field(q.News); q.News != "" && (f == nil || f.Type != "boolean" || f.Formula != "" || f.protected()) {
			return bad("a yes or no for the news")
		}
	}
	return nil
}

// moveUp gives the places that are left to whoever waits. It looks only where
// something changed, and at the end of a save, when all totals are right.
func (a *Engine) moveUp(s *State) error {
	if s.trial || s.touched == nil {
		return nil
	}
	for _, route := range sortedKeys(a.config.Queues) {
		q, r := a.config.Queues[route], a.resource(route)
		under, d := r.field(q.Under), a.config.Actions[q.Do]
		free := a.resource(under.Ref).field(q.Free).Key
		places := map[int]bool{}
		maps.Copy(places, s.touched[under.Ref])
		for id := range s.touched[route] {
			if x := s.find(route, id); x != nil {
				places[num(x[under.Key])] = true
			}
		}
		for _, id := range slices.Sorted(maps.Keys(places)) {
			at := s.find(under.Ref, id)
			if at == nil {
				continue
			}
			var waiting []Row
			for _, x := range s.where(route, under.Key, float64(id)) {
				if a.eligible(d, x) && !a.held(route, x) {
					waiting = append(waiting, x)
				}
			}
			slices.SortStableFunc(waiting, func(x, y Row) int {
				if q.Since != "" {
					key := r.field(q.Since).Key
					if n := cmp.Compare(argString(x, key), argString(y, key)); n != 0 {
						return n
					}
				}
				return num(x["id"]) - num(y["id"])
			})
			for _, x := range waiting {
				left, _ := at[free].(float64)
				if left <= 0 {
					break
				}
				one := num(x["id"])
				if _, e := a.runOn(s, r, x, q.Do, nil); e != nil {
					return e
				}
				if old := a.state.find(route, one); q.News != "" && old != nil && a.eligible(d, old) {
					y := s.edit(route, one)
					y[r.field(q.News).Key] = true
				}
				if at = s.find(under.Ref, id); at == nil {
					break
				}
				if now, _ := at[free].(float64); now >= left {
					return fmt.Errorf("%s does not take a place", q.Do)
				}
			}
		}
	}
	return nil
}
