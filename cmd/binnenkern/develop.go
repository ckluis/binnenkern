package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/ckluis/binnenkern/apps"
	bk "github.com/ckluis/binnenkern/framework"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// developing is set by the dev command. Open pages then follow saved files.
var developing bool

func commands() {
	if len(os.Args) < 2 || strings.HasPrefix(os.Args[1], "-") {
		return
	}
	command := os.Args[1]
	args := os.Args[2:]
	switch command {
	case "receive":
		os.Exit(receiveCommand(args, os.Stdin, os.Stderr))
	case "rights":
		os.Exit(rightsCommand(args, os.Stdout, os.Stderr))
	case "api":
		os.Exit(apiCommand(args, os.Stdout, os.Stderr))
	case "words":
		os.Exit(wordsCommand(args, os.Stdout, os.Stderr))
	case "market":
		os.Exit(marketCommand(args, os.Stdout, os.Stderr))
	case "mistakes":
		os.Exit(mistakesCommand(args, os.Stdout, os.Stderr))
	case "workspaces":
		os.Exit(workspacesCommand(args, os.Stdout, os.Stderr))
	case "fleet":
		fleetCommand(args)
		os.Exit(0)
	case "new":
		if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
			fmt.Println("Usage: binnenkern new DIRECTORY")
			os.Exit(0)
		}
		if len(args) != 1 || strings.HasPrefix(args[0], "-") {
			log.Fatal("new requires a fresh directory")
		}
		name := strings.ReplaceAll(strings.ToLower(filepath.Base(args[0])), "-", "_")
		if !regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`).MatchString(name) {
			log.Fatal("use a directory name starting with a letter and up to 48 letters, numbers, hyphens or underscores")
		}
		template, err := fs.Sub(apps.Starter, "reading")
		if err != nil {
			log.Fatal(err)
		}
		if e := os.Mkdir(args[0], 0755); e != nil {
			log.Fatal(e)
		}
		e := fs.WalkDir(template, ".", func(path string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if path == "." || path == "catalog.key" {
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			dst := filepath.Join(args[0], path)
			if d.IsDir() {
				return os.Mkdir(dst, 0755)
			}
			if !d.Type().IsRegular() {
				return fmt.Errorf("invalid template entry")
			}
			b, e := fs.ReadFile(template, path)
			if e != nil {
				return e
			}
			if path == "app.json" || path == "pages/books.html" {
				b = []byte(strings.ReplaceAll(string(b), "Reading room", name))
			}
			return os.WriteFile(dst, b, 0644)
		})
		if e != nil {
			log.Fatal(e)
		}
		if err := os.WriteFile(filepath.Join(args[0], "catalog.key"), []byte(name+"\n"), 0644); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("Created %s with catalog key %s. Edit pages/books.html and components/book-card.html.\n", args[0], name)
		os.Exit(0)
	case "resource":
		if len(args) < 1 || strings.HasPrefix(args[0], "-") {
			log.Fatal("usage: binnenkern resource project_prj -app DIRECTORY")
		}
		for _, arg := range args[1:] {
			if strings.HasPrefix(strings.TrimLeft(arg, "-"), "catalog") || strings.HasPrefix(strings.TrimLeft(arg, "-"), "snapshot") {
				log.Fatal("resource takes a table name and application options")
			}
		}
		args = append([]string{"-catalog", "resource", "-snapshot", args[0]}, args[1:]...)
	case "impact":
		if len(args) == 0 || strings.HasPrefix(args[0], "-") {
			log.Fatal("impact requires a field or graph node")
		}
		args = append([]string{"-inspect", "-impact", args[0]}, args[1:]...)
	case "dev":
		developing = true
	case "verify":
		args = append([]string{"-verify"}, args...)
	case "test", "check":
		args = append([]string{"-check"}, args...)
	case "doctor", "inspect":
		args = append([]string{"-inspect"}, args...)
	case "migrate":
		args = append([]string{"-catalog", "extend"}, args...)
	case "validate", "diff", "publish", "rollback", "plan", "export", "history", "install", "package", "augment":
		args = append([]string{"-catalog", command}, args...)
	default:
		log.Fatal("unknown command")
	}
	os.Args = append([]string{os.Args[0]}, args...)
}
func readConfig(file string, out any) {
	if e := configError(file, out); e != nil {
		log.Fatal(e)
	}
}
func configError(file string, out any) error {
	f, e := os.Open(file)
	if e != nil {
		return e
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if dec.Decode(out) != nil || dec.Decode(new(any)) != io.EOF {
		return fmt.Errorf("invalid configuration in %s", file)
	}
	return nil
}

type deployment struct {
	Bootstrap, Snapshot                                                                                                                                            string
	portfolio                                                                                                                                                      *bk.Portfolio
	KeepRows, MaxResidentRows                                                                                                                                      int
	AppPrefix, Tenant, Dir, DatabaseEnv, IdentityFile, ProviderFile, DestinationFile, KeyDirectory, ErasureDirectory, FileDirectory, MailFile, MarketFile, Address string
	Accounts                                                                                                                                                       bool
	StrictText                                                                                                                                                     bool
	// A workspace that somebody made without help has its settings from there.
	hall  *bk.Hall
	space bk.Workspace
}

// keepRows reads how many records of one list stay in memory.
func keepRows() (int, error) {
	text := os.Getenv("BINNENKERN_KEEP_ROWS")
	if text == "" {
		return 0, nil
	}
	n, e := strconv.Atoi(text)
	if e != nil || n < 0 {
		return 0, fmt.Errorf("BINNENKERN_KEEP_ROWS must be a whole number, such as 20000")
	}
	if n == 0 {
		n = -1
	}
	return n, nil
}

func (d deployment) open(offline bool) (*bk.Engine, error) {
	o, e := d.options(offline)
	if e != nil {
		return nil, e
	}
	return bk.Open(o)
}
func (d deployment) options(offline bool) (bk.Options, error) {
	if d.hall != nil {
		o, e := d.hall.Options(d.space)
		o.CheckOnly, o.Portfolio = offline, d.portfolio
		return o, e
	}
	keep := d.KeepRows
	if keep == 0 {
		var e error
		if keep, e = keepRows(); e != nil {
			return bk.Options{}, e
		}
	}
	o := bk.Options{TimeZone: zoneHere(), Accounts: d.Accounts, Address: d.Address, KeepRows: keep, Portfolio: d.portfolio, CheckOnly: offline, MaxResidentRows: d.MaxResidentRows, AppPrefix: d.AppPrefix, Release: os.Getenv("BINNENKERN_RELEASE"), HoldSchedules: os.Getenv("BINNENKERN_SCHEDULES") == "off", FixedPages: os.Getenv("BINNENKERN_FIXED_PAGES") == "1", DisableObservation: os.Getenv("BINNENKERN_DISABLE_OBSERVATION") == "1", Dir: d.Dir, Tenant: d.Tenant, DatabaseURL: os.Getenv(d.DatabaseEnv), KeyDirectory: d.KeyDirectory, ErasureDirectory: d.ErasureDirectory, FileDirectory: d.FileDirectory, StrictText: d.StrictText, Operations: sampleOperations()}
	o.InsideServices = insideServices()
	if o.DatabaseURL == "" || d.IdentityFile == "" && !d.Accounts {
		return o, fmt.Errorf("database and identity file or accounts required")
	}
	if !offline {
		// Everybody shares the port. The rooms of each tenant are its own.
		o.Calls = callsHere
	}
	if d.IdentityFile != "" {
		if e := configError(d.IdentityFile, &o.Identities); e != nil {
			return o, e
		}
	}
	if d.ProviderFile != "" {
		if e := configError(d.ProviderFile, &o.Federation); e != nil {
			return o, e
		}
	}
	if d.DestinationFile != "" {
		if e := configError(d.DestinationFile, &o.Destinations); e != nil {
			return o, e
		}
	}
	if d.MailFile != "" {
		if e := configError(d.MailFile, &o.Mailer); e != nil {
			return o, e
		}
	}
	var e error
	if o.Market, e = marketOf(d.MarketFile); e != nil {
		return o, e
	}
	return o, nil
}

// Validate global bindings once. Each tenant becomes ready independently.
func validateFleet(deployments map[string]deployment) error {
	if len(deployments) == 0 {
		return fmt.Errorf("empty fleet")
	}
	tenants := map[string]bool{}
	for host, d := range deployments {
		if d.MaxResidentRows < 0 || d.Tenant == "" || tenants[d.Tenant] || host == "" || strings.ContainsAny(host, "/: @*") || strings.ToLower(host) != host {
			return fmt.Errorf("invalid or duplicate tenant binding")
		}
		tenants[d.Tenant] = true
	}
	return nil
}
func fleetHandler(deployments map[string]deployment) (http.Handler, error) {
	if e := validateFleet(deployments); e != nil {
		return nil, e
	}
	var ready sync.Map
	slots := make(chan struct{}, 4)
	for host, d := range deployments {
		go func() {
			for delay := time.Second; ; delay = min(time.Minute, delay*2) {
				slots <- struct{}{}
				app, err := d.open(false)
				<-slots
				if err == nil {
					h, e := bk.Fleet(map[string]*bk.Engine{host: app})
					if e == nil {
						ready.Store(host, h)
						return
					}
					app.Close()
				}
				log.Printf("Tenant %s unavailable, retrying in %s", host, delay)
				time.Sleep(delay)
			}
		}()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := strings.ToLower(strings.Split(r.Host, ":")[0])
		if _, ok := deployments[host]; !ok {
			http.NotFound(w, r)
			return
		}
		h, ok := ready.Load(host)
		if !ok {
			w.Header().Set("Retry-After", "5")
			http.Error(w, "Workspace unavailable", 503)
			return
		}
		h.(http.Handler).ServeHTTP(w, r)
	}), nil
}
func serveFleet(file, signup string, port, limit int, interval time.Duration) {
	var deployments map[string]deployment
	if file != "" {
		readConfig(file, &deployments)
	}
	var operators bk.OperatorDirectory
	hasDesk := os.Getenv("BINNENKERN_OPERATORS") != ""
	if hasDesk {
		readConfig(os.Getenv("BINNENKERN_OPERATORS"), &operators)
		if operators.StoreEnv != "" {
			var err error
			operators.Portfolio, err = portfolioStore(operators)
			if err != nil {
				log.Fatal("invalid portfolio database or age")
			}
			defer operators.Portfolio.Close()
			for host, d := range deployments {
				d.portfolio = operators.Portfolio
				deployments[host] = d
			}
		}
	}
	var h http.Handler
	var e error
	var hall *bk.Hall
	if signup != "" {
		hall = mustHall(signup, deployments)
		defer hall.Close()
	}
	if limit > 0 {
		pool, err := newPool(deployments, limit, hall)
		if err != nil {
			log.Fatal(err)
		}
		if hasDesk && hall != nil {
			// The desk reads what the workspaces told last. Opening all of them for
			// a page would push out those that people work in.
			if pool.reports = operators.Portfolio; pool.reports == nil {
				pool.reports = bk.KeptReports()
			}
			operators.Hall, operators.Reports, operators.Every = hall, pool.reports, pool.every
		}
		go pool.watch(context.Background())
		go pool.run(context.Background(), interval)
		h = pool
	} else {
		h, e = fleetHandler(deployments)
	}
	if e != nil {
		log.Fatal(e)
	}
	if hall != nil {
		h = besideHall(hall, h)
	}
	if hasDesk {
		hosts := map[string]string{}
		for host, d := range deployments {
			hosts[host] = d.Tenant
		}
		h, e = bk.OperatorFleet(h, hosts, operators)
		if e != nil {
			log.Fatal(e)
		}
	}
	s := http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", port), Handler: h, ReadTimeout: 12 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: time.Minute}
	log.Fatal(s.ListenAndServe())
}
func portfolioStore(d bk.OperatorDirectory) (*bk.Portfolio, error) {
	seconds := d.StaleSeconds
	if seconds == 0 {
		seconds = 300
	}
	if seconds < 60 || seconds > 86400 {
		return nil, fmt.Errorf("invalid stale threshold")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return bk.OpenPortfolio(ctx, os.Getenv(d.StoreEnv), time.Duration(seconds)*time.Second)
}
