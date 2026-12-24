package binnenkern

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

type answered struct {
	key, hash string
	revision  int
}

const mostRepeats = 2000

// Retried commands receive a minimal receipt. Returning the original body
// could reveal data after a role change.
func (a *Engine) replayCommand(w http.ResponseWriter, r *http.Request) bool {
	key := r.Header.Get("Idempotency-Key")
	if key == "" {
		return false
	}
	if len(key) > 160 || (!strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/actions/") && r.URL.Path != "/mcp" && r.URL.Path != "/feedback") || r.URL.Path == "/api/changes/ack" || r.Method != "POST" && r.Method != "PATCH" {
		http.Error(w, "unsupported idempotency key", 400)
		return true
	}
	raw, e := io.ReadAll(r.Body)
	if e != nil {
		http.Error(w, "invalid request body", 400)
		return true
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	a.commandKey = fmt.Sprintf("%x", sha256.Sum256([]byte(a.principal+"\x00"+key)))
	a.commandHash = fmt.Sprintf("%x", sha256.Sum256(append([]byte(a.origin+"\x00"+r.URL.RawQuery+"\x00"+r.Header.Get("Content-Type")+"\x00"), raw...)))
	var hash string
	var rev int
	if a.db == nil {
		// Without a database this lasts until the server stops.
		e = sql.ErrNoRows
		for _, x := range a.repeats {
			if x.key == a.commandKey {
				hash, rev, e = x.hash, x.revision, nil
			}
		}
	} else {
		from, ctx := a.latest(r.Context())
		e = from.QueryRowContext(ctx, "SELECT digest,revision FROM "+a.db.schema+"receipts WHERE token=$1", a.commandKey).Scan(&hash, &rev)
	}
	if e == sql.ErrNoRows {
		return false
	}
	if e != nil {
		http.Error(w, "receipt unavailable", 503)
		return true
	}
	if hash != a.commandHash {
		result(w, nil, conflict)
		return true
	}
	w.Header().Set("Idempotency-Replayed", "true")
	receipt := Row{"revision": rev, "replayed": true}
	if r.URL.Path == "/mcp" {
		var m rpcMessage
		if json.Unmarshal(raw, &m) != nil {
			http.Error(w, "invalid RPC", 400)
			return true
		}
		reply(w, Row{"jsonrpc": "2.0", "id": m.ID, "result": Row{"isError": false, "content": []Row{{"type": "text", "text": string(encode(receipt))}}}})
	} else {
		reply(w, receipt)
	}
	return true
}
