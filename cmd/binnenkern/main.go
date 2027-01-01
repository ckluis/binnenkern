package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	bk "github.com/ckluis/binnenkern/framework"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func main() {
	name, words := guideArgs()
	if name == "" {
		commands()
	}
	oldUsage := flag.Usage
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), guidanceUsage+"\nServer and maintenance options")
		oldUsage()
	}
	server := flag.String("server", os.Getenv("BINNENKERN_URL"), "running application URL for guided commands")
	raw := flag.Bool("json", false, "return structured guidance")
	previous := flag.String("previous", "", "original question when following a choice")
	inputs := flag.String("inputs", "", "action preview inputs as a JSON object")
	prefix := flag.String("app-prefix", os.Getenv("BINNENKERN_APP_PREFIX"), "private page URL segment (default app)")
	capacity := flag.Int("fleet-capacity", 0, "maximum resident request engines, plus one maintenance slot (zero keeps all warm)")
	sweep := flag.Duration("fleet-sweep", time.Minute, "delay between bounded fleet maintenance passes")
	fleet := flag.String("fleet", "", "tenant deployment directory JSON")
	signup := flag.String("signup", "", "settings with which people make a workspace without help (needs -fleet-capacity)")
	impact := flag.String("impact", "", "show dependencies of one catalog node")
	inspect := flag.Bool("inspect", false, "show operational readiness and version")
	offer := flag.String("subscribe", "", "assign a catalog offer to a tenant")
	until := flag.String("until", "", "subscription expiry in RFC3339")
	revision := flag.Int("revision", 0, "expected data revision")
	dir := flag.String("app", "apps/fieldwork", "directory containing app.json")
	port := flag.Int("port", 8181, "loopback HTTP port")
	initDB := flag.Bool("init-db", false, "create a new PostgreSQL application schema and exit")
	verify := flag.Bool("verify", false, "require explicit topic and regression coverage of every operation")
	ready := flag.Bool("ready", false, "verify and require an authenticated tenant, database, row limit and healthy delivery")
	invite := flag.String("invite", "", "print a link with which this login sets a password, also for somebody who cannot get in any more, and exit")
	role := flag.String("invite-role", "admin", "role of somebody new")
	person := flag.Int("invite-person", 0, "record of somebody new (default the first user)")
	limit := flag.Int("max-resident-rows", 0, "reject a workspace above this resident row count (zero disables)")
	check := flag.Bool("check", false, "replay guidance checks without starting HTTP or jobs")
	totals := flag.String("totals", "", "check counts the stored daily totals again, repair also corrects them")
	files := flag.String("files", "", "check compares the files of records with their directory, clean also removes contents without a record")
	whole := flag.Bool("all", false, "with -catalog, look at every record again and not only at the lists that change")
	catalog := flag.String("catalog", "", "export, history, diff, validate, plan, extend, package, install, publish or rollback")
	snapshot := flag.String("snapshot", "", "path to a reviewed export")
	base := flag.Int64("base", 0, "expected active version for publish and rollback")
	target := flag.Int64("version", 0, "historical version to export or restore")
	key := flag.String("catalog-key", "", "application key for PostgreSQL")
	adopt := flag.Bool("adopt-db", false, "import definitions into an existing PostgreSQL installation")
	migrate := flag.Bool("import-state", false, "initialize from existing local .data/state.json")
	company := flag.String("company", "", "word of a company after the first, for a maintenance operation on it")
	readAPI := flag.Bool("read-api", false, "serve only authenticated SQL record reads without caching business data")
	protect := flag.Bool("protect", false, "offline migration to encrypted PostgreSQL fields")
	replay := flag.Bool("replay-privacy", false, "apply outstanding erasures to an isolated restore")
	flag.Parse()
	if *ready {
		*verify = true
	}
	if *verify {
		*check = true
	}
	if *limit < 0 {
		log.Fatal("negative row limit")
	}
	if len(flag.Args()) != 0 {
		log.Fatal("unexpected arguments")
	}
	var payload []byte
	if name != "" {
		flag.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "app", "json", "catalog-key", "server", "inputs", "previous", "app-prefix":
			default:
				log.Fatal("unexpected guide flag -" + f.Name)
			}
		})
		payload = guideRequest(name, words, *previous, *inputs)
		if *server != "" {
			readGuide(nil, *server, payload, *raw)
			return
		}
		if name == "feedback" || name == "retest" {
			log.Fatal("send reviewed feedback to a running application with -server URL")
		}
	}
	if *capacity < 0 || *sweep <= 0 || (*fleet == "" && *signup == "" && *capacity != 0) || (*capacity == 0 && *sweep != time.Minute) {
		log.Fatal("invalid fleet capacity or sweep interval")
	}
	if *signup != "" && *capacity == 0 {
		log.Fatal("signing up needs -fleet-capacity, because the number of workspaces grows")
	}
	if *fleet != "" || *signup != "" {
		if *initDB || *adopt || *catalog != "" || *check || *protect || *inspect || *replay || *offer != "" || *readAPI {
			log.Fatal("run -fleet and -signup without maintenance operations")
		}
		defer startCalls()()
		serveFleet(*fleet, *signup, *port, *capacity, *sweep)
		return
	}
	if (*inspect || *offer != "") && (*initDB || *adopt || *check || *catalog != "" || *protect || *replay || *readAPI || *inspect && *offer != "") {
		log.Fatal("choose one maintenance operation")
	}

	if *replay && (*initDB || *adopt || *check || *readAPI || *protect || *catalog != "") {
		log.Fatal("run -replay-privacy alone")
	}
	keyBytes, err := base64.StdEncoding.DecodeString(os.Getenv("BINNENKERN_PRIVACY_KEY"))
	if err != nil || len(keyBytes) != 0 && len(keyBytes) != 32 {
		log.Fatal("invalid BINNENKERN_PRIVACY_KEY")
	}
	if *protect && (*catalog != "" || *adopt || *check || *initDB || *readAPI) {
		log.Fatal("run -protect alone")
	}
	if *whole && *catalog == "" {
		log.Fatal("-all belongs to -catalog")
	}
	if (*initDB || *adopt) && (*catalog != "" || *check) || *initDB && *adopt || *migrate && !*initDB {
		log.Fatal("choose one catalog or initialization operation")
	}

	if *check && *initDB {
		log.Fatal("choose either -check or -init-db")
	}
	owner := 0
	if raw := os.Getenv("BINNENKERN_READER_OWNER"); raw != "" {
		var e error
		owner, e = strconv.Atoi(raw)
		if e != nil || owner < 1 {
			log.Fatal("BINNENKERN_READER_OWNER must be a positive integer")
		}
	}
	keep, e := keepRows()
	if e != nil {
		log.Fatal(e)
	}
	o := bk.Options{TimeZone: zoneHere(), Accounts: os.Getenv("BINNENKERN_ACCOUNTS") == "on", Address: os.Getenv("BINNENKERN_ADDRESS"), KeepRows: keep, MaxResidentRows: *limit, AppPrefix: *prefix, Release: os.Getenv("BINNENKERN_RELEASE"), HoldSchedules: os.Getenv("BINNENKERN_SCHEDULES") == "off", FixedPages: os.Getenv("BINNENKERN_FIXED_PAGES") == "1", Develop: developing, DisableObservation: os.Getenv("BINNENKERN_DISABLE_OBSERVATION") == "1", StrictText: os.Getenv("BINNENKERN_STRICT_TEXT") == "1", ErasureDirectory: os.Getenv("BINNENKERN_ERASURE_DIRECTORY"), KeyDirectory: os.Getenv("BINNENKERN_KEY_DIRECTORY"), FileDirectory: os.Getenv("BINNENKERN_FILES"), PrivacyKey: keyBytes, Protect: *protect, ReadAPI: *readAPI, Tenant: os.Getenv("BINNENKERN_TENANT"), CatalogKey: *key, Adopt: *adopt, Trusted: *catalog != "", Whole: *whole, ImportState: *migrate, ReplayPrivacy: *replay, CheckOnly: *replay || *protect || *check || *totals != "" || *files != "" || *catalog != "" || *adopt, Dir: *dir, File: filepath.Join(*dir, ".data", "state.json"), DatabaseURL: os.Getenv("BINNENKERN_DATABASE_URL"), InitDatabase: *initDB, Password: os.Getenv("BINNENKERN_PASSWORD"), ReaderToken: os.Getenv("BINNENKERN_READER_TOKEN"), ReaderOwner: owner}
	if *company != "" {
		if !o.CheckOnly || *adopt || *catalog != "" {
			log.Fatal("use -company with -check, -totals, -files, -protect or -replay-privacy")
		}
		o.Company, o.AppPrefix = *company, *company
	}
	if name != "" || *inspect || *offer != "" || *invite != "" {
		o.CheckOnly = true
	}
	if path := os.Getenv("BINNENKERN_PROVIDER"); path != "" {
		readConfig(path, &o.Federation)
	}
	if path := os.Getenv("BINNENKERN_MAIL"); path != "" {
		readConfig(path, &o.Mailer)
	}
	o.InsideServices = insideServices()
	if o.Market, e = marketOf(os.Getenv("BINNENKERN_MARKET")); e != nil {
		log.Fatal(e)
	}
	switch kind := os.Getenv("BINNENKERN_ASSISTANT"); kind {
	case "":
	case "practice":
		o.Model = bk.PracticeModel{}
	default:
		log.Fatal("BINNENKERN_ASSISTANT can be practice")
	}
	if path := os.Getenv("BINNENKERN_MODEL_ADDRESSES"); path != "" {
		readConfig(path, &o.ModelAddresses)
	}
	if path := os.Getenv("BINNENKERN_MAIL_ADDRESSES"); path != "" {
		readConfig(path, &o.MailAddresses)
	}
	if path := os.Getenv("BINNENKERN_PAYMENT_ADDRESSES"); path != "" {
		readConfig(path, &o.PaymentAddresses)
	}
	if o.RatesAddress = os.Getenv("BINNENKERN_RATES_ADDRESS"); o.RatesAddress != "" && !strings.HasSuffix(o.RatesAddress, "/") {
		o.RatesAddress += "/"
	}
	if !o.CheckOnly {
		defer startCalls()()
		o.Calls = callsHere
	}
	if path := os.Getenv("BINNENKERN_DESTINATIONS"); path != "" {
		readConfig(path, &o.Destinations)
	}
	if o.DatabaseURL == "" {
		local, err := os.ReadFile(filepath.Join(*dir, ".data", "postgres.local"))
		if err == nil {
			db := strings.TrimSpace(string(local))
			if !regexp.MustCompile(`^binnenkern_[a-z0-9_]{1,48}$`).MatchString(db) {
				log.Fatal("invalid local PostgreSQL database name")
			}
			o.DatabaseURL = "postgres://127.0.0.1/" + db + "?sslmode=disable"
		} else if !os.IsNotExist(err) {
			log.Fatal(err)
		}
	}
	if file := os.Getenv("BINNENKERN_IDENTITIES"); file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			log.Fatal(err)
		}
		if json.Unmarshal(data, &o.Identities) != nil || len(o.Identities) == 0 {
			log.Fatal("invalid or empty identities file")
		}
	}
	if (*initDB || *adopt) && o.DatabaseURL == "" {
		log.Fatal("Set BINNENKERN_DATABASE_URL first")
	}
	o.Operations = sampleOperations()
	app, e := bk.Open(o)
	if e != nil {
		log.Fatal(e)
	}
	defer app.Close()
	if name != "" {
		readGuide(app.Handler(), "", payload, *raw)
		return
	}
	if *invite != "" {
		link, e := app.Invite(*invite, *role, *person)
		if e != nil {
			log.Fatal(e)
		}
		if o.Address == "" {
			link = strings.Replace(link, "http://localhost/", fmt.Sprintf("http://localhost:%d/", *port), 1)
		}
		fmt.Println(link)
		return
	}
	if *totals != "" {
		if *totals != "check" && *totals != "repair" {
			log.Fatal("choose -totals check or -totals repair")
		}
		checked, wrong, e := app.CheckTotals(context.Background(), *totals == "repair")
		if e != nil {
			log.Fatal(e)
		}
		json.NewEncoder(os.Stdout).Encode(map[string]any{"checked": checked, "wrong": append([]string{}, wrong...), "repaired": *totals == "repair" && len(wrong) > 0})
		if len(wrong) > 0 && *totals == "check" {
			app.Close()
			os.Exit(1)
		}
		return
	}
	if *files != "" {
		if *files != "check" && *files != "clean" {
			log.Fatal("choose -files check or -files clean")
		}
		found, e := app.FileCheck(*files == "clean")
		if e != nil {
			log.Fatal(e)
		}
		json.NewEncoder(os.Stdout).Encode(found)
		return
	}
	if *inspect {
		if *impact != "" {
			value, err := app.Impact(*impact)
			if err != nil {
				log.Fatal(err)
			}
			out := json.NewEncoder(os.Stdout)
			out.SetIndent("", "  ")
			if err := out.Encode(value); err != nil {
				log.Fatal(err)
			}
			return
		}
		v, e := app.Inspect()
		if e != nil {
			log.Fatal(e)
		}
		examples := app.Examples()
		v["examples"] = examples
		json.NewEncoder(os.Stdout).Encode(v)
		for _, c := range examples {
			if !c.Pass {
				os.Exit(1)
			}
		}
		return
	}
	if *offer != "" {
		date, e := time.Parse(time.RFC3339, *until)
		if e != nil {
			log.Fatal(e)
		}
		if e = app.Subscribe(*offer, date, *revision); e != nil {
			log.Fatal(e)
		}
		fmt.Println("Subscription saved")
		return
	}
	if *replay {
		log.Print("Restore reconciliation complete")
		return
	}
	if *protect {
		log.Print("Private columns encrypted")
		return
	}
	if *adopt {
		log.Print("PostgreSQL catalog ready")
		return
	}
	if *catalog != "" {
		result, err := app.Catalog(*catalog, *snapshot, *base, *target)
		if err != nil {
			log.Fatal(err)
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err = enc.Encode(result); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *check {
		failed := false
		if *verify {
			v, e := app.Inspect()
			if e != nil {
				log.Fatal(e)
			}
			for _, finding := range v["findings"].([]bk.Row) {
				if finding["kind"] == "coverage" || finding["kind"] == "guidance" {
					fmt.Printf("%v  %v\n", finding["target"], finding["reason"])
					failed = true
				}
			}
			if *ready {
				for key, ok := range v["readiness"].(map[string]bool) {
					if !ok {
						fmt.Printf("readiness failed: %s\n", key)
						failed = true
					}
				}
			}
		}
		checks, examples := app.Checks(), app.Examples()
		if *verify {
			checks = append(append(checks, app.TopicChecks()...), app.StyleChecks()...)
		}
		fmt.Printf("%d guidance checks, %d page and outcome checks\n", len(checks), len(examples))
		for _, r := range append(checks, examples...) {
			fmt.Printf("%s  pass=%t  %s\n", r.Name, r.Pass, r.Actual)
			failed = failed || !r.Pass
		}
		if failed {
			log.Fatal("regression checks failed")
		}
		return
	}
	if *initDB {
		log.Print("Created application schema")
		return
	}
	addr := fmt.Sprintf("127.0.0.1:%d", *port)
	s := http.Server{Addr: addr, Handler: app.Handler(), ReadTimeout: 10 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second}
	if missing := app.Behind(); len(missing) > 0 {
		log.Printf("The database lacks %d definitions of %s, such as %s. Some pages will fail. Run plan and migrate first.", len(missing), *dir, missing[0])
	}
	log.Printf("%s at http://%s", *dir, addr)
	log.Fatal(s.ListenAndServe())
}

// insideServices names the computers in the own network that automations may
// call, such as "10.0.0.8:8080, 10.0.0.9:443".
func insideServices() []string {
	return strings.Fields(strings.ReplaceAll(os.Getenv("BINNENKERN_INSIDE_SERVICES"), ",", " "))
}
