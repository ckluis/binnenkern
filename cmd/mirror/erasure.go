package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type requestFunc func(string, string, []byte) (*http.Response, error)

// A cleanup can change an already checkpointed revision. Rebuild only the
// dedicated mirror's revision files from the server's current projections.
// A crash before receipt safely repeats the replacement pass.
func reconcile(call requestFunc, dir string) error {
	response, e := call("GET", "/api/privacy/orders", nil)
	if e != nil {
		return e
	}
	var pending []struct {
		Ticket   string
		Revision int
	}
	e = json.NewDecoder(response.Body).Decode(&pending)
	response.Body.Close()
	if e != nil || len(pending) == 0 {
		return fmt.Errorf("missing cleanup instructions")
	}
	after := 0
	seen := map[int]bool{}
	for {
		res, e := call("GET", fmt.Sprintf("/api/changes?after=%d", after), nil)
		if e != nil {
			return e
		}
		var batch []json.RawMessage
		e = json.NewDecoder(res.Body).Decode(&batch)
		res.Body.Close()
		if e != nil {
			return e
		}
		if len(batch) == 0 {
			break
		}
		for _, raw := range batch {
			var row struct{ Revision int }
			if json.Unmarshal(raw, &row) != nil || row.Revision <= after || after > 0 && row.Revision != after+1 {
				return fmt.Errorf("invalid replacement revision")
			}
			after = row.Revision
			seen[after] = true
			f, e := os.CreateTemp(dir, ".replace-")
			if e != nil {
				return e
			}
			if _, e = f.Write(raw); e == nil {
				e = f.Sync()
			}
			ce := f.Close()
			if e == nil {
				e = ce
			}
			if e == nil {
				e = os.Rename(f.Name(), filepath.Join(dir, fmt.Sprintf("%020d.json", after)))
			}
			if e != nil {
				os.Remove(f.Name())
				return e
			}
		}
	}
	files, e := os.ReadDir(dir)
	if e != nil {
		return e
	}
	for _, f := range files {
		if len(f.Name()) == 25 && strings.HasSuffix(f.Name(), ".json") {
			if n, e := strconv.Atoi(f.Name()[:20]); e == nil && !seen[n] {
				return fmt.Errorf("unmatched revision %d requires review", n)
			}
		}
	}
	folder, e := os.Open(dir)
	if e != nil {
		return e
	}
	e = folder.Sync()
	folder.Close()
	if e != nil {
		return e
	}
	for _, order := range pending {
		if !seen[order.Revision] || order.Ticket == "" {
			return fmt.Errorf("cleanup revision unavailable")
		}
		payload, _ := json.Marshal(map[string]string{"ticket": order.Ticket})
		ack, e := call("POST", "/api/privacy/orders", payload)
		if e != nil {
			return e
		}
		_, e = io.Copy(io.Discard, ack.Body)
		ack.Body.Close()
		if e != nil {
			return e
		}
	}
	return nil
}
func bind(dir, lineage, consumer string) error {
	if lineage == "" {
		return nil
	}
	path := filepath.Join(dir, ".lineage")
	expected := lineage + " " + consumer
	raw, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return os.WriteFile(path, []byte(expected), 0600)
	}
	if e != nil || string(raw) != expected {
		return fmt.Errorf("different application or consumer in mirror directory")
	}
	return nil
}
