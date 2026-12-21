package binnenkern

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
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
	for i := len(old.Events); i < len(s.Events); i++ {
		add("event", i, s.Events[i])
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

func (a *Engine) saveHistory(ctx context.Context, tx *sql.Tx, s, old State) error {
	for part := range slices.Chunk(s.historySince(old), 2000) {
		if _, e := tx.ExecContext(ctx, "INSERT INTO "+a.db.schema+"history SELECT kind,key,$1,body FROM jsonb_to_recordset($2::jsonb) AS x(kind text,key text,body jsonb) ON CONFLICT(kind,key) DO UPDATE SET revision=excluded.revision,body=excluded.body", s.Revision, encode(part)); e != nil {
			return e
		}
	}
	return nil
}

// loadHistory applies the entries written after a revision.
func (a *Engine) loadHistory(ctx context.Context, tx *sql.Tx, s *State, after int) error {
	rows, e := tx.QueryContext(ctx, "SELECT kind,key,body FROM "+a.db.schema+"history WHERE revision>$1 ORDER BY kind,length(key),key", after)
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
	if e := a.saveHistory(ctx, tx, *s, State{}); e != nil {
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
