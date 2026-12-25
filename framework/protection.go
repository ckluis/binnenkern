package binnenkern

import (
	"context"
	"crypto/aes"
	"crypto/cipher"

	"database/sql"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (a *Engine) keyID() string { return fingerprint(a.opt.PrivacyKey) }
func (a *Engine) crypt(value, aad string, seal bool) (string, error) {
	block, err := aes.NewCipher(a.opt.PrivacyKey)
	if err != nil {
		return "", err
	}
	box, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return "", err
	}
	context := encode([]string{a.config.Name, a.opt.Tenant, aad})
	if seal {
		return "bk1:" + base64.StdEncoding.EncodeToString(box.Seal(nil, nil, []byte(value), context)), nil
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, "bk1:"))
	if !strings.HasPrefix(value, "bk1:") || err != nil {
		return "", fmt.Errorf("invalid protected data")
	}
	plain, err := box.Open(nil, nil, b, context)
	return string(plain), err
}
func (a *Engine) protectRow(r Resource, x Row, seal bool) error {
	if len(a.opt.PrivacyKey) == 0 {
		return nil
	}
	for _, f := range r.Fields {
		if !f.protected() || x[f.Name] == nil {
			continue
		}
		v, ok := x[f.Name].(string)
		if !ok || f.Unique {
			return fmt.Errorf("protection requires non-unique string fields")
		}
		s, err := a.crypt(v, fmt.Sprintf("%s/%s/%d", r.Table, f.Name, num(x[r.prefix()+"_id"])), seal)
		if err != nil {
			return fmt.Errorf("cannot authenticate %s", f.Name)
		}
		x[f.Name] = s
	}
	return nil
}
func (a *Engine) loadState(path string, s *State) error {
	raw, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	if strings.HasPrefix(string(raw), "bk1:") {
		v, e := a.crypt(string(raw), "state", false)
		if e != nil {
			return fmt.Errorf("state key missing or invalid")
		}
		raw = []byte(v)
	}
	return strictJSON(raw, s)
}
func (a *Engine) saveState(file *os.File, s State) error {
	raw := encode(s)
	if len(a.opt.PrivacyKey) > 0 {
		v, e := a.crypt(string(raw), "state", true)
		if e != nil {
			return e
		}
		raw = []byte(v)
	}
	_, err := file.Write(raw)
	return err
}

func (a *Engine) verifyKey(ctx context.Context, tx *sql.Tx) error {
	var key string
	if err := tx.QueryRowContext(ctx, "SELECT fingerprint FROM "+a.db.schema+"privacy_settings WHERE singleton").Scan(&key); err != nil {
		return err
	}
	return a.sameKey(key)
}
func (a *Engine) sameKey(key string) error {
	if key != a.keyID() {
		return fmt.Errorf("database privacy key mismatch. Use -protect offline to enable encryption")
	}
	return nil
}

// Import declarations once for catalogs created before field privacy existed.
// Subsequent starts and readers use only the versioned database model.
func (a *Engine) preparePrivacy(ctx context.Context, tx *sql.Tx) error {
	ns := a.db.schema
	var ready bool
	if err := tx.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", ns+"privacy_settings").Scan(&ready); err != nil {
		return err
	}
	if !ready {
		if !a.opt.InitDatabase {
			var resources []Resource
			if e := load(filepath.Join(a.opt.Dir, "registry.json"), &resources); e != nil && !os.IsNotExist(e) {
				return e
			}
			changed := false
			for _, r := range resources {
				for _, f := range r.Fields {
					if f.Privacy == nil {
						continue
					}
					for _, existing := range a.model {
						if existing.Table != r.Table {
							continue
						}
						if old := existing.field(f.Name); old != nil && old.Privacy == nil {
							old.Privacy = f.Privacy
							changed = true
						}
					}
				}
			}
			if changed {
				if err := a.checkModel(); err != nil {
					return err
				}
				if a.version != 0 {
					id, err := storeVersion(ctx, tx, a.storeName(), a.version, a.snapshotModel(), "system", "Import field privacy policies", a.graph(true))
					if err != nil {
						return err
					}
					a.version = id
				}
			}
		}
		if _, e := tx.ExecContext(ctx, "CREATE TABLE "+ns+"privacy_settings(singleton boolean primary key check(singleton), fingerprint text not null); CREATE TABLE "+ns+"privacy_access(sequence bigserial PRIMARY KEY, recorded timestamptz not null default clock_timestamp(), actor text not null, surface text not null, purposes text not null)"); e != nil {
			return e
		}
		key := ""
		if a.opt.InitDatabase {
			key = a.keyID()
		}
		if _, e := tx.ExecContext(ctx, "INSERT INTO "+ns+"privacy_settings VALUES(true,$1)", key); e != nil {
			return e
		}
	}
	if a.opt.Protect {
		if _, err := tx.ExecContext(ctx, "SET CONSTRAINTS ALL IMMEDIATE"); err != nil {
			return err
		}
		var current string
		if e := tx.QueryRowContext(ctx, "SELECT fingerprint FROM "+ns+"privacy_settings WHERE singleton FOR UPDATE").Scan(&current); e != nil {
			return e
		}
		if current != "" {
			return fmt.Errorf("database is already protected")
		}
		if e := a.trimDaily(ctx, tx); e != nil {
			return e
		}
		for _, r := range a.model {
			for _, f := range r.Fields {
				if !f.protected() {
					continue
				}
				table := ns + q(r.Table)
				col := q(f.Name)
				pk := q(r.prefix() + "_id")
				if _, e := tx.ExecContext(ctx, "ALTER TABLE "+table+" ALTER COLUMN "+col+" TYPE text"); e != nil {
					return e
				}
				var raw []byte
				if e := tx.QueryRowContext(ctx, "SELECT coalesce(jsonb_agg(jsonb_build_object('id',"+pk+",'value',"+col+")),'[]') FROM "+table+" WHERE "+col+" IS NOT NULL").Scan(&raw); e != nil {
					return e
				}
				var values []Row
				if e := strictJSON(raw, &values); e != nil {
					return e
				}
				for _, v := range values {
					row := Row{f.Name: v["value"], r.prefix() + "_id": v["id"]}
					if e := a.protectRow(r, row, true); e != nil {
						return e
					}
					if _, e := tx.ExecContext(ctx, "UPDATE "+table+" SET "+col+"=$1 WHERE "+pk+"=$2", row[f.Name], num(v["id"])); e != nil {
						return e
					}
				}
			}
		}
		if _, e := tx.ExecContext(ctx, "UPDATE "+ns+"privacy_settings SET fingerprint=$1", a.keyID()); e != nil {
			return e
		}
	}
	if e := a.resolveKey(ctx, tx); e != nil {
		return e
	}
	return a.initLifecycle(ctx, tx)
}
