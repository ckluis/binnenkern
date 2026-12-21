// Command mirror demonstrates an at-least-once local change-feed integration.
// It never overwrites an existing revision, including after a lost acknowledgement.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func save(dir string, revision int, body []byte) error {
	name := filepath.Join(dir, fmt.Sprintf("%020d.json", revision))
	if old, e := os.ReadFile(name); e == nil {
		if !bytes.Equal(old, body) {
			return fmt.Errorf("conflicting revision %d", revision)
		}
		return nil
	} else if !os.IsNotExist(e) {
		return e
	}
	f, err := os.CreateTemp(dir, ".revision-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(body); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Link(f.Name(), name)
}

func drain(client *http.Client, base, dir, consumer, token string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	call := func(method, path string, data []byte) (*http.Response, error) {
		if !strings.Contains(path, "?") {
			path += "?consumer=" + url.QueryEscape(consumer)
		}
		req, e := http.NewRequest(method, base+path, bytes.NewReader(data))
		if e != nil {
			return nil, e
		}
		if token != "" {
			req.SetBasicAuth("demo", token)
		}
		req.Header.Set("Content-Type", "application/json")
		res, e := client.Do(req)
		if e != nil {
			return nil, e
		}
		if res.StatusCode != 200 {
			res.Body.Close()
			return nil, fmt.Errorf("feed %s: %s", path, res.Status)
		}
		return res, nil
	}
	for {
		resp, e := call("GET", "/api/changes", nil)
		if e != nil {
			return e
		}
		if e = bind(dir, resp.Header.Get("X-Privacy-Lineage"), consumer); e != nil {
			resp.Body.Close()
			return e
		}
		if resp.Header.Get("X-Privacy-Pending") == "true" {
			resp.Body.Close()
			if e = reconcile(call, dir); e != nil {
				return e
			}
			continue
		}
		var batch []json.RawMessage
		e = json.NewDecoder(resp.Body).Decode(&batch)
		resp.Body.Close()
		if e != nil {
			return e
		}
		previous, e := strconv.Atoi(resp.Header.Get("X-Checkpoint"))
		if e != nil {
			return e
		}
		if len(batch) == 0 {
			return nil
		}
		rev := previous
		for _, raw := range batch {
			var envelope struct{ Revision int }
			if json.Unmarshal(raw, &envelope) != nil || envelope.Revision <= rev || rev > 0 && envelope.Revision != rev+1 {
				return fmt.Errorf("unexpected revision after %d", rev)
			}
			rev = envelope.Revision
			if e = save(dir, rev, raw); e != nil {
				return e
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
		payload, _ := json.Marshal(map[string]int{"previous": previous, "revision": rev})
		ack, e := call("POST", "/api/changes/ack", payload)
		if e != nil {
			return e
		}
		io.Copy(io.Discard, ack.Body)
		ack.Body.Close()
		log.Printf("Saved revisions through %d", rev)
	}
}
func main() {
	port := flag.Int("port", 8182, "local application port")
	dir := flag.String("out", "", "dedicated private directory for this application")
	consumer := flag.String("consumer", "mirror", "checkpoint name")
	flag.Parse()
	if *dir == "" || *port < 1 || *port > 65535 {
		log.Fatal("set -out and a valid -port")
	}
	client := &http.Client{Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if e := drain(client, fmt.Sprintf("http://127.0.0.1:%d", *port), *dir, *consumer, os.Getenv("BINNENKERN_PASSWORD")); e != nil {
		log.Fatal(e)
	}
}
