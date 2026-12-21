package binnenkern

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

type CaseFrame struct {
	At    time.Time
	Frame Frame
}

// A case refers only to events already visible at grant time. No recording
// or session identifier is copied into the support history or portfolio.
const caseVisible = `replay_enabled AND body ? 'Frame'
 AND expires>clock_timestamp() AND view_until>clock_timestamp()
 AND recorded>clock_timestamp()-make_interval(secs=>use_seconds)
 AND (live_enabled OR recorded<clock_timestamp()-interval '60 seconds')`

func (a *Engine) attachFrames(ctx context.Context, tx *sql.Tx, in SupportCommand, admin string) error {
	if len(in.Session) != 24 || !sessionToken.MatchString(in.Session) || in.Reveal != "" {
		return forbidden
	}
	q := `INSERT INTO @support_frame(grant_id,trace)
 SELECT $1,trace FROM @obs_event CROSS JOIN @obs_control WHERE session_key=$2 AND ` + caseVisible + `
 ORDER BY recorded DESC,trace LIMIT 30`
	res, err := tx.ExecContext(ctx, strings.ReplaceAll(q, "@", a.db.schema), in.Grant, in.Session)
	if err != nil {
		return err
	}
	if n, e := res.RowsAffected(); e != nil || n == 0 {
		return forbidden
	}
	return a.operatorLog(ctx, tx, "tenant/"+admin, "frames-approved", in.Grant)
}

func (a *Engine) caseFrames(ctx context.Context, tx *sql.Tx, grant int64) ([]CaseFrame, error) {
	q := `SELECT recorded,body->'Frame' FROM @support_frame JOIN @obs_event USING(trace) CROSS JOIN @obs_control WHERE grant_id=$1 AND ` + caseVisible + ` ORDER BY recorded,trace LIMIT 30`
	rows, e := tx.QueryContext(ctx, strings.ReplaceAll(q, "@", a.db.schema), grant)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []CaseFrame
	for rows.Next() {
		var raw []byte
		var v CaseFrame
		if rows.Scan(&v.At, &raw) != nil || json.Unmarshal(raw, &v.Frame) != nil || !validFrame(v.Frame) {
			return nil, forbidden
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
