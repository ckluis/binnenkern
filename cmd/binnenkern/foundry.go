package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// Management runs offline against explicitly provisioned database credentials.
// No tenant route can select a database, seed file or catalog snapshot.
type tenantPlan struct {
	Host, Tenant, App, Operation, Digest string
	Base                                 int64
}
type fleetPlan struct {
	Targets []tenantPlan
	Receipt string
}

func fleetCommand(args []string) {
	if len(args) < 2 || !slices.Contains([]string{"plan", "apply", "sync"}, args[0]) {
		log.Fatal("usage: binnenkern fleet plan|apply|sync FLEET.json [RECEIPT] [HOST...]")
	}
	var hosts map[string]deployment
	readConfig(args[1], &hosts)
	if e := validateFleet(hosts); e != nil {
		log.Fatal(e)
	}
	names := args[2:]
	receipt := ""
	if args[0] == "apply" {
		if len(names) < 1 {
			log.Fatal("apply requires a plan receipt")
		}
		receipt, names = names[0], names[1:]
	}
	if len(names) == 0 {
		names = slices.Sorted(maps.Keys(hosts))
	}
	targets := map[string]deployment{}
	for _, h := range names {
		d, ok := hosts[h]
		if !ok || targets[h].Tenant != "" {
			log.Fatal("unknown or duplicate host")
		}
		targets[h] = d
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	enc := json.NewEncoder(os.Stdout)
	if args[0] == "sync" {
		var ops bk.OperatorDirectory
		readConfig(os.Getenv("BINNENKERN_OPERATORS"), &ops)
		store, e := portfolioStore(ops)
		if e != nil {
			log.Fatal("portfolio unavailable")
		}
		defer store.Close()
		failed := false
		for _, host := range names {
			d := targets[host]
			d.portfolio = store
			a, err := d.open(true)
			if err == nil {
				err = a.SendReport(ctx)
				a.Close()
			}
			if err != nil {
				failed = true
			}
			enc.Encode(bk.Row{"host": host, "reported": err == nil})
		}
		if failed {
			os.Exit(1)
		}
		return
	}
	p, err := planFleet(ctx, targets)
	if err != nil {
		log.Fatal(err)
	}
	enc.Encode(p)
	if args[0] == "plan" {
		return
	}
	if receipt != p.Receipt {
		log.Fatal("fleet changed since review, no changes applied")
	}
	for _, item := range p.Targets {
		err := applyTenant(ctx, targets[item.Host], item)
		if err != nil {
			log.Fatalf("%s stopped during %s. Check this tenant and re-plan before retrying. %v", item.Host, item.Operation, err)
		}
		enc.Encode(bk.Row{"host": item.Host, "verified": true})
	}
}
func planFleet(ctx context.Context, hosts map[string]deployment) (fleetPlan, error) {
	var p fleetPlan
	if e := validateFleet(hosts); e != nil {
		return p, e
	}
	used := map[string]bool{}
	for _, host := range slices.Sorted(maps.Keys(hosts)) {
		d := hosts[host]
		v, e := planTenant(ctx, host, d)
		if e != nil {
			return p, fmt.Errorf("%s: %w", host, e)
		}
		db := os.Getenv(d.DatabaseEnv)
		if used[db] {
			return p, fmt.Errorf("duplicate database binding")
		}
		used[db] = true
		p.Targets = append(p.Targets, v)
	}
	b, _ := json.Marshal(p.Targets)
	p.Receipt = fmt.Sprintf("%x", sha256.Sum256(b))
	return p, nil
}

var safeCatalog = regexp.MustCompile("^[a-z][a-z0-9_]{0,47}$")

func planTenant(ctx context.Context, host string, d deployment) (tenantPlan, error) {
	v := tenantPlan{Host: host, Tenant: d.Tenant}
	if !safeCatalog.MatchString(d.Tenant) || d.MaxResidentRows < 1 {
		return v, fmt.Errorf("explicit tenant key and row budget required")
	}
	o, e := d.options(true)
	if e != nil {
		return v, fmt.Errorf("check deployment configuration")
	}
	key, e := os.ReadFile(filepath.Join(d.Dir, "catalog.key"))
	v.App = strings.TrimSpace(string(key))
	if e != nil || !safeCatalog.MatchString(v.App) {
		return v, fmt.Errorf("invalid catalog key")
	}
	db, e := sql.Open("pgx", o.DatabaseURL)
	if e != nil {
		return v, fmt.Errorf("check database configuration")
	}
	defer db.Close()
	var exists bool
	if e = db.QueryRowContext(ctx, "SELECT to_regclass('kern.application_app') IS NOT NULL").Scan(&exists); e != nil {
		return v, fmt.Errorf("tenant database unavailable")
	}
	files := []string{d.IdentityFile, d.ProviderFile, d.DestinationFile, filepath.Join(d.Dir, "registry.json"), filepath.Join(d.Dir, "app.json")}
	if !exists {
		var empty bool
		if db.QueryRowContext(ctx, "SELECT NOT EXISTS(SELECT FROM pg_namespace WHERE nspname NOT LIKE 'pg_%' AND nspname NOT IN ('public','information_schema')) AND NOT EXISTS(SELECT FROM pg_tables WHERE schemaname='public')").Scan(&empty) != nil || !empty {
			return v, fmt.Errorf("new tenant requires an empty database")
		}
		if d.Bootstrap == "" || d.Snapshot != "" {
			return v, fmt.Errorf("select a Bootstrap data file explicitly for new tenants, without a Snapshot")
		}
		files = append(files, d.Bootstrap)
		v.Operation = "initialize"
	} else {
		var actual string
		if db.QueryRowContext(ctx, `SELECT tenant,app_active FROM "bk_`+v.App+`".runtime_version CROSS JOIN kern.application_app WHERE singleton AND app_key=$1`, v.App).Scan(&actual, &v.Base) != nil || actual != d.Tenant {
			return v, fmt.Errorf("tenant or application mismatch")
		}
		v.Operation = "verify"
		if d.Snapshot != "" {
			files = append(files, d.Snapshot)
			var s bk.Snapshot
			raw, e := os.ReadFile(d.Snapshot)
			if e == nil {
				e = bk.CheckFormat(raw)
			}
			if e != nil {
				return v, fmt.Errorf("invalid snapshot: %w", e)
			}
			if configError(d.Snapshot, &s) != nil || strings.ToLower(strings.ReplaceAll(s.Config.Name, " ", "_")) != v.App {
				return v, fmt.Errorf("invalid snapshot")
			}
			raw, _ = json.Marshal(s)
			var digest string
			if db.QueryRowContext(ctx, "SELECT ver_digest FROM kern.version_ver WHERE ver_id=$1 AND ver_app_fk=$2", v.Base, v.App).Scan(&digest) != nil {
				return v, fmt.Errorf("catalog unavailable")
			}
			if digest != fmt.Sprintf("%x", sha256.Sum256(raw)) {
				v.Operation = "publish"
			}
		}
	}
	h := sha256.New()
	json.NewEncoder(h).Encode(d)
	json.NewEncoder(h).Encode(o.DatabaseURL)
	for _, file := range files {
		if file == "" {
			continue
		}
		b, e := os.ReadFile(file)
		if e != nil {
			return v, fmt.Errorf("missing deployment input")
		}
		json.NewEncoder(h).Encode(b)
	}
	v.Digest = fmt.Sprintf("%x", h.Sum(nil))
	return v, nil
}
func applyTenant(ctx context.Context, d deployment, review tenantPlan) error {
	current, e := planTenant(ctx, review.Host, d)
	if e != nil || current != review {
		return fmt.Errorf("stale deployment plan")
	}
	o, e := d.options(true)
	if e != nil {
		return fmt.Errorf("deployment configuration unavailable")
	}
	if review.Operation == "initialize" {
		o.InitDatabase = true
		o.BootstrapFile = d.Bootstrap
	}
	a, e := bk.Open(o)
	if e != nil {
		return fmt.Errorf("open or initialization refused")
	}
	defer a.Close()
	if review.Operation == "publish" {
		if _, e = a.Catalog("publish", d.Snapshot, review.Base, 0); e != nil {
			return fmt.Errorf("catalog publication refused")
		}
	}
	if _, e = a.Inspect(); e != nil {
		return fmt.Errorf("inspection failed")
	}
	return nil
}
