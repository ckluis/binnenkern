package binnenkern

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Events, workflow runs, timers and once-only markers grow for as long as a
// workspace is used. PostgreSQL keeps one row for each, so a commit writes the
// ones it added or changed and not the whole history.

const historyDDL = `CREATE TABLE @history(kind text NOT NULL,key text NOT NULL,revision bigint NOT NULL,body jsonb NOT NULL,PRIMARY KEY(kind,key));
 CREATE INDEX history_revision ON @history(revision);`

type historyEntry struct {
	Kind string `json:"kind"`
	Key  string `json:"key"`
	Body any    `json:"body"`
}

// brief is what the registry row holds. It leaves out the records and the
// history. The revision has its own column, and a process of an older release
// refuses a registry without one instead of reading an empty history.
func (s State) brief() []byte {
	s.Rows, s.Events, s.Runs, s.Jobs, s.Fired, s.Revision = nil, nil, nil, nil, nil, 0
	return encode(s)
}

// historySince lists what s holds and old does not.
func (s State) historySince(old State) []historyEntry {
	var out []historyEntry
	add := func(kind string, i int, body any) {
		out = append(out, historyEntry{kind, strconv.Itoa(i), body})
	}
	for _, i := range slices.Sorted(maps.Keys(s.retold)) {
		if i < min(len(old.Events), len(s.Events)) {
			add("event", i, s.Events[i])
		}
	}
	for _, i := range slices.Sorted(maps.Keys(s.recast)) {
		add("event", i, s.recast[i])
	}
	for i := len(old.Events); i < len(s.Events); i++ {
		add("event", s.past+i, s.Events[i])
	}
	for i, x := range s.Runs {
		if i < len(old.Runs) {
			y := &old.Runs[i]
			if x.Status == y.Status && x.Waiting == y.Waiting && x.Next == y.Next && x.Updated.Equal(y.Updated) && len(x.History) == len(y.History) {
				continue
			}
		}
		add("run", i, x)
	}
	for i, x := range s.Jobs {
		if i >= len(old.Jobs) || x != old.Jobs[i] {
			add("job", i, x)
		}
	}
	if len(s.Fired) != len(old.Fired) {
		for _, k := range slices.Sorted(maps.Keys(s.Fired)) {
			if s.Fired[k] && !old.Fired[k] {
				out = append(out, historyEntry{"fired", k, true})
			}
		}
	}
	return out
}

func (a *Engine) saveHistory(w *writes, s, old State) error {
	for part := range slices.Chunk(s.historySince(old), 2000) {
		if e := w.add("INSERT INTO "+a.db.schema+"history SELECT kind,key,$1,body FROM jsonb_to_recordset($2::jsonb) AS x(kind text,key text,body jsonb) ON CONFLICT(kind,key) DO UPDATE SET revision=excluded.revision,body=excluded.body", s.Revision, encode(part)); e != nil {
			return e
		}
	}
	return nil
}

// loadHistory applies the entries written after a revision.
func (a *Engine) loadHistory(ctx context.Context, tx *sql.Tx, s *State, after int) error {
	if s.past > 0 {
		// Texts of old events may be new as well. Nobody here holds them.
		if e := tx.QueryRowContext(ctx, "SELECT greatest($2::bigint,coalesce(max(key::bigint)+1,0)) FROM "+a.db.schema+"history WHERE revision>$1 AND kind='event'", after, s.past).Scan(&s.past); e != nil {
			return e
		}
	}
	rows, e := tx.QueryContext(ctx, "SELECT kind,key,body FROM "+a.db.schema+"history WHERE revision>$1 AND NOT ($2 AND kind='event') ORDER BY kind,length(key),key", after, s.past > 0)
	if e != nil {
		return e
	}
	defer rows.Close()
	if s.Fired == nil {
		s.Fired = map[string]bool{}
	}
	if s.Events == nil {
		s.Events = []Row{}
	}
	for rows.Next() {
		var kind, key string
		var body []byte
		if e = rows.Scan(&kind, &key, &body); e != nil {
			return e
		}
		if kind == "fired" {
			s.Fired[key] = true
			continue
		}
		i, e := strconv.Atoi(key)
		if e != nil {
			return fmt.Errorf("invalid history entry %s %s", kind, key)
		}
		switch kind {
		case "event":
			e = placeEntry(&s.Events, i, body)
		case "run":
			e = placeEntry(&s.Runs, i, body)
		case "job":
			e = placeEntry(&s.Jobs, i, body)
		default:
			e = fmt.Errorf("unknown kind")
		}
		if e != nil {
			return fmt.Errorf("invalid history entry %s %s: %w", kind, key, e)
		}
	}
	return rows.Err()
}
func placeEntry[T any](list *[]T, i int, body []byte) error {
	var x T
	if e := json.Unmarshal(body, &x); e != nil {
		return e
	}
	switch {
	case i < len(*list):
		(*list)[i] = x
	case i == len(*list):
		*list = append(*list, x)
	default:
		return fmt.Errorf("an earlier entry is missing")
	}
	return nil
}

// separateHistory moves the history of an older database out of the registry
// row. The new revision makes every process that still runs an older release
// stop with an error at its next request.
func (a *Engine) separateHistory(ctx context.Context, tx *sql.Tx, s *State) error {
	ns := a.db.schema
	if _, e := tx.ExecContext(ctx, "INSERT INTO "+ns+"commits(revision,model,principal,origin,events) VALUES($1,$2,'system','history','[]')", s.Revision+1, a.version); e != nil {
		return e
	}
	s.Revision++
	if e := a.saveHistory(directly(ctx, tx), *s, State{}); e != nil {
		return e
	}
	res, e := tx.ExecContext(ctx, "UPDATE "+ns+"registry SET revision=$1,meta=$2 WHERE id=1 AND revision=$3", s.Revision, s.brief(), s.Revision-1)
	if e != nil {
		return e
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return conflict
	}
	return nil
}

// The events of a long history stay in PostgreSQL. What follows reads the ones
// that a page or a cleanup needs.

// remote decides whether the events stay there.
func (a *Engine) remote(ctx context.Context, tx *sql.Tx, s *State) error {
	if a.opt.CheckOnly {
		return nil
	}
	var n int
	if e := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+a.db.schema+"history WHERE kind='event'").Scan(&n); e != nil || n <= a.keeps() {
		return e
	}
	s.past = n
	if e := a.index(ctx, tx, "history", "history_subject", "((body->>'kind'),(body->>'id')) WHERE kind='event'"); e != nil {
		return e
	}
	if e := a.index(ctx, tx, "history", "history_order", "((key::bigint)) WHERE kind='event'"); e != nil {
		return e
	}
	if e := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM pg_collation WHERE collname='und-x-icu')").Scan(&a.unicode); e != nil || !a.unicode {
		return e
	}
	if e := a.partIndex(ctx, tx, "history", "history_text", lowered("(body->>'text')"), " WHERE kind='event'"); e != nil {
		return e
	}
	return a.partIndex(ctx, tx, "history", "history_values", lowered("(body->>'changes')"), " WHERE kind='event' AND (body->>'changes') IS NOT NULL")
}

type pastEvent struct {
	at   int
	body Row
}

// pastEvents reads events in their order. The condition follows AND.
func (a *Engine) pastEvents(s *State, condition string, args ...any) []pastEvent {
	var out []pastEvent
	if s.past == 0 {
		return out
	}
	a.query("SELECT json_build_array(key::bigint,body)::text AS body FROM "+a.db.schema+"history WHERE kind='event' AND "+condition+" ORDER BY key::bigint", args, func(raw []byte) error {
		var x struct {
			at   int
			body Row
		}
		if e := json.Unmarshal(raw, &[]any{&x.at, &x.body}); e != nil {
			return e
		}
		if y, ok := s.recast[x.at]; ok {
			x.body = y
		}
		out = append(out, pastEvent(x))
		return nil
	})
	return out
}

// retell replaces the text of an event that stays in PostgreSQL.
func (s *State) retell(x pastEvent, text string) {
	y := maps.Clone(x.body)
	y["text"] = text
	if text == removedText || text == expiredText {
		delete(y, "changes")
		delete(y, "merge")
	}
	if s.recast == nil {
		s.recast = map[int]Row{}
	}
	s.recast[x.at] = y
}

// eventsOf lists the events of some records in the order they happened.
func (a *Engine) eventsOf(subjects []subject) []Row {
	s := a.state
	var out []Row
	if s.past > 0 {
		byKind := map[string][]string{}
		for _, x := range subjects {
			byKind[x.alias] = append(byKind[x.alias], strconv.Itoa(x.id))
		}
		var args []any
		var either []string
		for _, kind := range slices.Sorted(maps.Keys(byKind)) {
			args = append(args, kind, strings.Join(byKind[kind], ","))
			either = append(either, fmt.Sprintf("body->>'kind'=$%d AND body->>'id'=ANY(string_to_array($%d,','))", len(args)-1, len(args)))
		}
		if len(either) == 0 {
			return nil
		}
		for _, x := range a.pastEvents(&s, "("+strings.Join(either, " OR ")+")", args...) {
			out = append(out, withoutNote(x.body))
		}
	}
	var places []int
	for _, x := range subjects {
		places = append(places, s.about(x.alias, x.id)...)
	}
	slices.Sort(places)
	for _, n := range places {
		out = append(out, withoutNote(s.Events[n]))
	}
	return out
}

// everyEvent reads the whole history of events.
func (a *Engine) everyEvent() []Row {
	if a.state.past == 0 {
		return a.state.Events
	}
	var out []Row
	for _, x := range a.pastEvents(&a.state, "true") {
		out = append(out, x.body)
	}
	return append(out, a.state.Events...)
}
