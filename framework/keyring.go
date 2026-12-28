package binnenkern

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func fingerprint(key []byte) string {
	if len(key) == 0 {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(key))
}
func (a *Engine) keyDir() (string, error) {
	dir := a.opt.KeyDirectory
	info, e := os.Lstat(dir)
	if !filepath.IsAbs(dir) || e != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return "", fmt.Errorf("key directory must be absolute and owner-only")
	}
	return dir, nil
}

// Materialize and fsync a new generation before committing its fingerprint.
// A failed transaction can leave an unused key but cannot strand ciphertext.
func (a *Engine) newKey() ([]byte, error) {
	dir, e := a.keyDir()
	if e != nil {
		return nil, e
	}
	key := make([]byte, 32)
	if _, e = rand.Read(key); e != nil {
		return nil, e
	}
	path := filepath.Join(dir, fingerprint(key)+".key")
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return nil, e
	}
	if _, e = f.Write(key); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return nil, e
	}
	if ce != nil {
		return nil, ce
	}
	folder, e := os.Open(dir)
	if e != nil {
		return nil, e
	}
	defer folder.Close()
	return key, folder.Sync()
}
func (a *Engine) resolveKey(ctx context.Context, tx *sql.Tx) error {
	var fp string
	if e := tx.QueryRowContext(ctx, "SELECT fingerprint FROM "+a.db.schema+"privacy_settings WHERE singleton").Scan(&fp); e != nil {
		return e
	}
	return a.useKey(fp)
}

// useKey takes up the key of the database, which another server can change.
func (a *Engine) useKey(fp string) error {
	if fp == "" && a.opt.KeyDirectory != "" {
		return fmt.Errorf("run -protect before enabling managed keys")
	}
	if fp == a.keyID() {
		return nil
	}
	return a.loadGeneration(fp)
}
func (a *Engine) loadGeneration(fp string) error {
	dir, e := a.keyDir()
	if _, err := hex.DecodeString(fp); e != nil || err != nil || len(fp) != 64 {
		return fmt.Errorf("database key unavailable")
	}
	path := filepath.Join(dir, fp+".key")
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() != 32 {
		return fmt.Errorf("missing or unsafe key generation")
	}
	key, e := os.ReadFile(path)
	if e != nil || fingerprint(key) != fp {
		return fmt.Errorf("incorrect key generation")
	}
	a.opt.PrivacyKey = key
	return nil
}

// Caller holds the application decision lock. Read each original ciphertext
// from SQL so a failed authentication rolls back the entire generation.
func (a *Engine) rotate(ctx context.Context, now time.Time) error {
	if a.db == nil || len(a.opt.PrivacyKey) != 32 {
		return fmt.Errorf("protect PostgreSQL before rotating")
	}
	ns := a.db.schema
	tx, e := a.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = a.guardVersion(ctx, tx); e != nil {
		return e
	}
	var old string
	if e = tx.QueryRowContext(ctx, "SELECT fingerprint FROM "+ns+"privacy_settings WHERE singleton FOR UPDATE").Scan(&old); e != nil {
		return e
	}
	if old != a.keyID() {
		return conflict
	}
	key, e := a.newKey()
	if e != nil {
		return e
	}
	next := &Engine{config: a.config, opt: a.opt}
	next.opt.PrivacyKey = key
	changed := 0
	for _, r := range a.model {
		var cols []Field
		for _, f := range r.Fields {
			if f.protected() {
				cols = append(cols, f)
			}
		}
		if len(cols) == 0 {
			continue
		}
		table := ns + q(r.Table)
		pk := q(r.prefix() + "_id")
		cursor := -1
		for {
			rows, e := tx.QueryContext(ctx, "SELECT to_jsonb(t) FROM "+table+" t WHERE "+pk+">$1 ORDER BY "+pk+" LIMIT 256 FOR UPDATE", cursor)
			if e != nil {
				return e
			}
			batch := []Row{}
			for rows.Next() {
				var raw []byte
				var x Row
				if e = rows.Scan(&raw); e == nil {
					e = strictJSON(raw, &x)
				}
				if e != nil {
					rows.Close()
					return e
				}
				batch = append(batch, x)
			}
			rows.Close()
			if e = rows.Err(); e != nil {
				return e
			}
			if len(batch) == 0 {
				break
			}
			for _, x := range batch {
				cursor = num(x[r.prefix()+"_id"])
				if e = a.protectRow(r, x, false); e != nil {
					return e
				}
				if e = next.protectRow(r, x, true); e != nil {
					return e
				}
				for _, f := range cols {
					if x[f.Name] != nil {
						if _, e = tx.ExecContext(ctx, "UPDATE "+table+" SET "+q(f.Name)+"=$1 WHERE "+pk+"=$2", x[f.Name], cursor); e != nil {
							return e
						}
						changed++
					}
				}
			}
		}
	}
	if e = a.rotateConnection(ctx, tx, next); e != nil {
		return e
	}
	if e = a.rotateMailBook(ctx, tx, next); e != nil {
		return e
	}
	if e = a.rotatePaying(ctx, tx, next); e != nil {
		return e
	}
	if e = a.rotateJoinings(ctx, tx, next); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, "UPDATE "+ns+"privacy_settings SET fingerprint=$1", next.keyID()); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, "UPDATE "+ns+"privacy_policy SET rotated=$1 WHERE singleton", now); e != nil {
		return e
	}
	if _, e = tx.ExecContext(ctx, "INSERT INTO "+ns+"privacy_rotations(previous,current_key,changed,actor) VALUES($1,$2,$3,$4)", old, next.keyID(), changed, a.principal); e != nil {
		return e
	}
	if e = tx.Commit(); e != nil {
		return e
	}
	a.opt.PrivacyKey = key
	return nil
}
