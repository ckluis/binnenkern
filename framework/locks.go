package binnenkern

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Lock closes a stretch of time. Every record of Resource inside Scope closes
// the days up to its Date, such as the months an accountant has finished. No
// record with one of the Dates can then be added to those days, moved into or
// out of them, or changed there.
type Lock struct {
	Resource, Date string
	Scope          string   `json:"Scope,omitempty"`
	Dates          []string `json:"Dates"`
	Message        string   `json:"Message,omitempty"`
}

func (a *Engine) checkLocks() error {
	for name, l := range a.config.Locks {
		bad := fmt.Errorf("invalid lock %s", name)
		r := a.resource(l.Resource)
		if !ident.MatchString(name) || r == nil || l.Scope != "" && a.config.Views[l.Resource][l.Scope] == nil || len(l.Dates) == 0 {
			return bad
		}
		if f := r.field(l.Date); f == nil || f.Type != "date" || f.Optional || f.protected() {
			return bad
		}
		for _, key := range l.Dates {
			at := a.dated(key)
			if at == nil || at.Route == l.Resource || a.isLine(at.Route) || at.field(key).Type != "date" || at.field(key).protected() {
				return fmt.Errorf("invalid date %s in lock %s", key, name)
			}
		}
	}
	return nil
}

// dated finds the resource that owns a field.
func (a *Engine) dated(key string) *Resource {
	for i := range a.model {
		if a.model[i].field(key) != nil {
			return &a.model[i]
		}
	}
	return nil
}
func (a *Engine) closes(l Lock, x Row) bool {
	return x != nil && a.eligible(Action{Resource: l.Resource, Scope: l.Scope}, x)
}

// closedThrough is the last closed day, or empty. It can leave one record out.
func (a *Engine) closedThrough(s *State, l Lock, except int) string {
	key, last := a.resource(l.Resource).field(l.Date).Key, ""
	for _, x := range a.narrowed(s, l.Resource, l.Scope) {
		if num(x["id"]) != except && a.closes(l, x) {
			last = max(last, argString(x, key))
		}
	}
	return last
}
func readableDay(day string) string {
	if d, e := time.Parse(time.DateOnly, day); e == nil {
		return d.Format("Jan 2, 2006")
	}
	return day
}
func (l Lock) refuse(day string) error {
	text := l.Message
	if text == "" {
		text = "Everything through {date} is closed. Use a later date."
	}
	return fmt.Errorf("%s", strings.ReplaceAll(text, "{date}", readableDay(day)))
}

// lockedRecord refuses a change to a record that is dated in a closed stretch.
func (a *Engine) lockedRecord(s *State, r Resource, rows ...Row) error {
	for _, l := range a.config.Locks {
		for _, key := range l.Dates {
			f := r.field(key)
			if f == nil {
				continue
			}
			through := a.closedThrough(s, l, 0)
			for _, x := range rows {
				if day := argString(x, f.Key); day != "" && day <= through {
					return l.refuse(through)
				}
			}
		}
	}
	return nil
}

// enforceLocks runs before a record is saved. Before is nil for a new one.
func (a *Engine) enforceLocks(s *State, r Resource, before, x Row) error {
	if len(a.config.Locks) == 0 {
		return nil
	}
	// A formula can still settle, such as what was paid back on an old credit. So
	// does what follows another record, such as the state of the order on its hours.
	entered := before == nil || slices.ContainsFunc(r.Fields, func(f Field) bool {
		return f.Formula == "" && (f.Follows == "" || f.Type == "date") && f.Key != "version" && before[f.Key] != x[f.Key] && (f.Own == nil || !f.Own.Late)
	})
	if entered {
		if e := a.lockedRecord(s, r, before, x); e != nil {
			return e
		}
	}
	for _, l := range a.config.Locks {
		if l.Resource != r.Route {
			continue
		}
		key := r.field(l.Date).Key
		was, is := a.closes(l, before), a.closes(l, x)
		moved := was != is || is && before[key] != x[key]
		if !moved {
			continue
		}
		last := a.closedThrough(s, l, num(x["id"]))
		if was && argString(before, key) < last {
			return fmt.Errorf("undo the latest one first, through %s", readableDay(last))
		}
		if is && argString(x, key) <= last {
			return l.refuse(last)
		}
		if is && argString(x, key) >= a.day(0) {
			return fmt.Errorf("only days that are over can be closed")
		}
	}
	return nil
}
