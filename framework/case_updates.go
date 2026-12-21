package binnenkern

import (
	"context"
	"database/sql"
	"time"
)

// The grant audit is the case timeline. The desk sees the sender's side
// and a fixed phrase, never a customer login, free text or another grant.
type CaseUpdate struct {
	At          time.Time
	Party, Text string
}

var deskReplies = map[string]string{
	"investigating":  "I’m investigating.",
	"reproduced":     "I reproduced the issue.",
	"retry":          "Please try again.",
	"request_frames": "Can you share a new grant with interaction history?",
}
var customerReplies = map[string]string{
	"blocked":      "We are blocked.",
	"intermittent": "The issue is intermittent.",
	"persists":     "We tried again and the issue persists.",
	"resolved":     "We tried again and it works.",
}

func (a *Engine) caseTimeline(ctx context.Context, tx *sql.Tx, id int64) ([]CaseUpdate, error) {
	rows, e := tx.QueryContext(ctx, `SELECT at,CASE WHEN actor LIKE 'operator/%' THEN 'Support' ELSE 'Customer' END,substr(action,7) FROM
 (SELECT id,at,actor,action FROM `+a.db.schema+`operator_audit WHERE grant_id=$1 AND action LIKE 'reply:%' ORDER BY id DESC LIMIT 30) recent ORDER BY id`, id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []CaseUpdate
	for rows.Next() {
		var v CaseUpdate
		var code string
		if e = rows.Scan(&v.At, &v.Party, &code); e != nil {
			return nil, e
		}
		v.Text = customerReplies[code]
		if v.Party == "Support" {
			v.Text = deskReplies[code]
		}
		if v.Text != "" {
			out = append(out, v)
		}
	}
	return out, rows.Err()
}
