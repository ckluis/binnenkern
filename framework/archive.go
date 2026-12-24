package binnenkern

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Copy only erasure instructions to an independent, operator-mounted store.
// Binding to the database lineage prevents another installation's record IDs
// from being interpreted as local deletion requests.
type archiveEntry struct {
	Ticket, Operation, Resource string
	ID                          int
	Cutoff                      *time.Time
}

func (a *Engine) archivePath() (string, error) {
	dir := a.opt.ErasureDirectory
	info, e := os.Lstat(dir)
	if e != nil || !filepath.IsAbs(dir) || !info.IsDir() || info.Mode().Perm()&0077 != 0 || a.keyID() == "" || dir == a.opt.KeyDirectory {
		return "", fmt.Errorf("use an independent owner-only erasure directory and encryption")
	}
	return dir, nil
}
func writePrivate(path string, raw []byte) error {
	dir := filepath.Dir(path)
	f, e := os.CreateTemp(dir, ".pending-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(raw); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if e = os.Rename(f.Name(), path); e != nil {
		return e
	}
	folder, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer folder.Close()
	return folder.Sync()
}
func (a *Engine) archiveOrders() error {
	if a.opt.ErasureDirectory == "" {
		return nil
	}
	dir, e := a.archivePath()
	if e != nil {
		return e
	}
	ns := a.db.schema
	rows, e := a.db.Query("SELECT lineage::text,ticket::text,operation,resource,record_id,cutoff FROM " + ns + "privacy_orders CROSS JOIN " + ns + "privacy_policy WHERE NOT archived ORDER BY revision")
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var item archiveEntry
		var lineage string
		if e = rows.Scan(&lineage, &item.Ticket, &item.Operation, &item.Resource, &item.ID, &item.Cutoff); e != nil {
			return e
		}
		file := lineage + "." + item.Ticket + ".erase"
		blob, e := a.crypt(string(encode(item)), file, true)
		if e != nil {
			return e
		}
		if e = writePrivate(filepath.Join(dir, file), []byte(a.keyID()+"\n"+blob)); e != nil {
			return e
		}
		if _, e = a.db.Exec("UPDATE "+ns+"privacy_orders SET archived=true WHERE ticket=$1", item.Ticket); e != nil {
			return e
		}
	}
	return rows.Err()
}
func (a *Engine) checkArchive() error {
	if a.db == nil {
		if a.opt.ErasureDirectory != "" || a.opt.ReplayPrivacy {
			return fmt.Errorf("restore protection requires PostgreSQL")
		}
		return nil
	}
	ns := a.db.schema
	var lineage string
	var required bool
	if e := a.db.QueryRow("SELECT lineage::text,require_archive FROM "+ns+"privacy_policy").Scan(&lineage, &required); e != nil {
		return e
	}
	if a.opt.ErasureDirectory == "" {
		if required || a.opt.ReplayPrivacy {
			return fmt.Errorf("mount the erasure archive before startup")
		}
		return nil
	}
	dir, e := a.archivePath()
	if e != nil {
		return e
	}
	marker := filepath.Join(dir, lineage+".bound")
	if required || a.opt.ReadAPI || a.opt.ReplayPrivacy {
		if raw, e := os.ReadFile(marker); e != nil || string(raw) != lineage {
			return fmt.Errorf("missing erasure archive marker")
		}
	} else {
		if e = writePrivate(marker, []byte(lineage)); e != nil {
			return e
		}
		if _, e = a.db.Exec("UPDATE " + ns + "privacy_policy SET require_archive=true"); e != nil {
			return e
		}
	}
	if !a.opt.ReadAPI {
		if e = a.archiveOrders(); e != nil {
			return e
		}
	}
	entries, e := os.ReadDir(dir)
	if e != nil {
		return e
	}
	for _, entry := range entries {
		file := entry.Name()
		if !strings.HasPrefix(file, lineage+".") || !strings.HasSuffix(file, ".erase") {
			continue
		}
		ticket := strings.TrimSuffix(strings.TrimPrefix(file, lineage+"."), ".erase")
		var exists bool
		if e = a.db.QueryRow("SELECT EXISTS(SELECT 1 FROM "+ns+"privacy_orders WHERE ticket::text=$1 UNION ALL SELECT 1 FROM "+ns+"privacy_replayed WHERE ticket::text=$1)", ticket).Scan(&exists); e != nil {
			return e
		}
		if exists {
			continue
		}
		if !a.opt.ReplayPrivacy {
			return fmt.Errorf("outstanding erasure instructions, run -replay-privacy offline before serving")
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("unexpected archive symlink")
		}
		raw, e := os.ReadFile(filepath.Join(dir, file))
		if e != nil {
			return e
		}
		fp, blob, _ := strings.Cut(string(raw), "\n")
		opener := &Engine{config: a.config, opt: a.opt}
		if fp == fingerprint(a.initialKey) {
			opener.opt.PrivacyKey = a.initialKey
		} else if fp != a.keyID() {
			if e = opener.loadGeneration(fp); e != nil {
				return e
			}
		}
		plain, e := opener.crypt(blob, file, false)
		var item archiveEntry
		if e != nil || strictJSON([]byte(plain), &item) != nil || item.Ticket != ticket {
			return fmt.Errorf("archive authentication failed")
		}
		if e = a.replayEntry(item); e != nil {
			return e
		}
	}
	if !a.opt.ReadAPI {
		return a.archiveOrders()
	}
	return nil
}
func (a *Engine) replayEntry(item archiveEntry) error {
	done, e := a.beginDecision()
	if e != nil {
		return e
	}
	defer done()
	a.principal = "restore"
	a.origin = "erasure replay"
	in := Row{"operation": item.Operation, "resource": item.Resource, "id": float64(item.ID)}
	now := time.Now().UTC()
	switch item.Operation {
	case "expire":
		if item.Cutoff == nil {
			return fmt.Errorf("missing cutoff")
		}
		now = item.Cutoff.AddDate(0, 0, 1)
		in["days"] = float64(1)
	case "pseudonymize", "forget":
		if a.state.find(item.Resource, item.ID) == nil {
			// A record created after the backup has no restored values.
			_, e = a.db.ExecContext(context.Background(), "INSERT INTO "+a.db.schema+"privacy_replayed VALUES($1,now()) ON CONFLICT DO NOTHING", item.Ticket)
			return e
		}
	case "scrub_history":
	default:
		return fmt.Errorf("unrecognized erasure instruction")
	}
	a.replayTicket = item.Ticket
	defer func() { a.replayTicket = "" }()
	_, e = a.runCleanup(in, now, true)
	return e
}
