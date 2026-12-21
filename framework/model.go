// Package binnenkern exposes a filesystem application as HTTP, HTML and MCP.
package binnenkern

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

type Row map[string]any
type Field struct {
	CurrencyField string      `json:"currencyField,omitempty"`
	Minimum       *float64    `json:"minimum,omitempty"`
	Maximum       *float64    `json:"maximum,omitempty"`
	MultipleOf    *float64    `json:"multipleOf,omitempty"`
	Privacy       *DataPolicy `json:"privacy,omitempty"`
	Managed       bool        `json:"managed,omitempty"`
	Formula       string      `json:"formula,omitempty"`
	From          string      `json:"from,omitempty"`
	Default       any         `json:"default,omitempty"`
	Unique        bool        `json:"unique,omitempty"`
	Pattern       string      `json:"pattern,omitempty"`
	Name          string      `json:"name"`
	Key           string      `json:"key"`
	Label         string      `json:"label"`
	Type          string      `json:"type"`
	Description   string      `json:"description"`
	Ref           string      `json:"ref,omitempty"`
	Limit         int         `json:"limit,omitempty"`
	Unit          string      `json:"unit,omitempty"`
	Enum          []string    `json:"enum,omitempty"`
	Probabilities []int       `json:"probabilities,omitempty"`
	Synonyms      []string    `json:"synonyms,omitempty"`
	Private       bool        `json:"private,omitempty"`
	Optional      bool        `json:"optional,omitempty"`
}
type Resource struct {
	Route  string  `json:"route"`
	Table  string  `json:"table"`
	Alias  string  `json:"alias"`
	Fields []Field `json:"fields"`
}
type Rule struct {
	ChildParent, Marker             string
	Resource, Field, Equals, Create string
	Values                          Row
	Lines                           []LineRule `json:"Lines,omitempty"`
}
type Condition struct {
	Field, Op string
	Values    []string
}
type Config struct {
	Rollouts           map[string]Rollout                `json:"Rollouts,omitempty"`
	Regions            map[string]Region                 `json:"Regions,omitempty"`
	Translations       map[string]map[string]Translation `json:"Translations,omitempty"`
	Defaults           Preferences                       `json:"Defaults,omitzero"`
	AccountingCurrency string                            `json:"AccountingCurrency,omitempty"`
	ExchangeRates      map[string]ExchangeRate           `json:"ExchangeRates,omitempty"`
	Calendars          map[string]BusinessCalendar       `json:"Calendars,omitempty"`

	Evaluations  map[string]Evaluation   `json:"Evaluations,omitempty"`
	Quality      map[string]Quality      `json:"Quality,omitempty"`
	Presentation map[string]Presentation `json:"Presentation,omitempty"`
	TimeZone     string                  `json:"TimeZone,omitempty"`
	FiscalStart  int                     `json:"FiscalStart,omitempty"`

	Budgets           map[string]Budget    `json:"Budgets,omitempty"`
	Offers            map[string]Offer     `json:"Offers,omitempty"`
	Stewards          map[string]Steward   `json:"Stewards,omitempty"`
	Deliveries        map[string]Delivery  `json:"Deliveries,omitempty"`
	Lifecycles        map[string]Lifecycle `json:"Lifecycles,omitempty"`
	Lines             map[string]Lines     `json:"Lines,omitempty"`
	Notices           []Notice
	Checks            map[string]Check
	Workflows         map[string]Flow
	ReportPages       map[string]string
	FieldTerms        map[string][]string
	Reports           map[string]Report
	Actions           map[string]Action
	Policies          map[string]Policy
	DefaultUser       int
	IdentityResource  string
	Topics            []Topic
	Rollup            *Rollup
	Transitions       []Transition
	DefaultSort       map[string]map[string]string
	FeedbackWorkflows map[string]string
	ComponentLabels   map[string]string
	Views             map[string]map[string][]Condition
	Aliases           map[string]string
	Name, Home        string
	Workflow          *Rule
}
type Feedback struct {
	Verified bool `json:"verified,omitempty"`
	Review   int  `json:"review,omitempty"`
	Reopened int  `json:"reopened,omitempty"`

	Reporter   string `json:"reporter,omitempty"`
	Created    string `json:"created,omitempty"`
	Level      string `json:"level"`
	Target     string `json:"target"`
	Page       string `json:"page,omitempty"`
	Resolution string `json:"resolution,omitempty"`
	ID         int    `json:"id"`
	Field      string `json:"field"`
	Message    string `json:"message"`
	Alias      string `json:"alias"`
	Status     string `json:"status"`
}
type State struct {
	Rollouts       map[string]RolloutDecision `json:"rollouts,omitempty"`
	receipt        *actionReceipt
	held           []change
	made           map[string]int
	draft          string
	Sequences      map[string]int `json:"sequences,omitempty"`
	Subscription   *Subscription  `json:"subscription,omitempty"`
	delta          *change
	pendingCleanup *cleanup
	Checks         map[int]Check    `json:"checks,omitempty"`
	Runs           []Run            `json:"runs,omitempty"`
	Jobs           []Job            `json:"jobs,omitempty"`
	Rows           map[string][]Row `json:"rows"`
	Revision       int              `json:"revision"`
	Events         []Row            `json:"events"`
	Feedback       []Feedback       `json:"feedback"`
	Fired          map[string]bool  `json:"fired"`
}
type Options struct {
	BootstrapFile                                 string
	Portfolio                                     *Portfolio
	MaxResidentRows                               int
	AppPrefix                                     string
	Release                                       string
	DisableObservation                            bool
	Destinations                                  map[string]Destination
	Federation                                    *Federation
	Operations                                    map[string]Operation
	KeyDirectory, ErasureDirectory                string
	StrictText, ReplayPrivacy                     bool
	PrivacyKey                                    []byte
	Protect                                       bool
	ReadAPI                                       bool
	Tenant                                        string
	CatalogKey                                    string
	Adopt, ImportState                            bool
	CheckOnly                                     bool
	Identities                                    []Identity
	ReaderOwner                                   int
	Dir, File, Password, ReaderToken, DatabaseURL string
	InitDatabase                                  bool
}
type Engine struct {
	stopReports             context.CancelFunc
	reportsDone             chan struct{}
	recent                  []Outcome
	machine                 *Automation
	machineReceipt          string
	rec                     *recorder
	activeObservation       *meterWriter
	probes                  probes
	lastOperation           string
	deliveryFault           atomic.Bool
	cancelDelivery          func()
	deliveryDone            chan struct{}
	positions               map[string]map[int]int
	lastMode                string
	initialKey              []byte
	replayTicket            string
	commandKey, commandHash string
	readTx                  *sql.Tx
	principal, origin       string
	version                 int64
	compiled                *Graph
	root                    *Engine
	actor                   Identity
	policy                  *Policy
	stop                    chan struct{}
	stopped                 chan struct{}
	mu                      sync.RWMutex
	opt                     Options
	config                  Config
	model                   []Resource
	state                   State
	db                      *database
}

func load(path string, out any) error {
	b, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	if e = strictJSON(b, out); e != nil {
		return fmt.Errorf("%s: %w", path, e)
	}
	return nil
}
func Open(o Options) (*Engine, error) {
	if e := validatePrefix(&o); e != nil {
		return nil, e
	}
	if o.ReplayPrivacy && (!o.CheckOnly || o.ReadAPI || o.InitDatabase || o.Adopt || o.Protect) {
		return nil, fmt.Errorf("run restore reconciliation offline")
	}
	if o.InitDatabase {
		var config Config
		if err := load(filepath.Join(o.Dir, "app.json"), &config); err != nil {
			return nil, err
		}
		key := o.CatalogKey
		if key == "" {
			if data, err := os.ReadFile(filepath.Join(o.Dir, "catalog.key")); err == nil {
				key = strings.TrimSpace(string(data))
			}
		}
		if key != "" && key != appKey(config.Name) {
			return nil, fmt.Errorf("catalog key %q does not match %q", key, appKey(config.Name))
		}
	}
	if o.ReaderToken != "" && o.Password == "" {
		return nil, fmt.Errorf("set an editor password when enabling reader tokens")
	}
	if o.Tenant != "" && (!ident.MatchString(o.Tenant) || o.DatabaseURL == "" || len(o.Identities) == 0 && o.Password == "") {
		return nil, fmt.Errorf("tenant requires a valid key, PostgreSQL and authentication")
	}
	if len(o.PrivacyKey) != 0 && len(o.PrivacyKey) != 32 || o.Protect && (len(o.PrivacyKey) != 32 && o.KeyDirectory == "" || o.DatabaseURL == "" || o.ReadAPI || o.InitDatabase) {
		return nil, fmt.Errorf("privacy protection requires a 32-byte key and an existing writable database")
	}
	if o.Release != "" && !releaseLabel.MatchString(o.Release) {
		return nil, fmt.Errorf("invalid release label")
	}
	a := &Engine{opt: o, initialKey: o.PrivacyKey}
	if o.KeyDirectory != "" {
		if o.DatabaseURL == "" {
			return nil, fmt.Errorf("managed key generations require PostgreSQL")
		}
		if _, e := a.keyDir(); e != nil {
			return nil, e
		}
		if (o.InitDatabase || o.Protect) && len(o.PrivacyKey) == 0 {
			key, e := a.newKey()
			if e != nil {
				return nil, e
			}
			a.opt.PrivacyKey = key
		}
	}
	if err := a.checkDestinations(); err != nil {
		return nil, err
	}
	if err := a.checkDirectory(); err != nil {
		return nil, err
	}
	loaded, err := a.bootstrap()
	if err != nil {
		return nil, err
	}
	if o.ReadAPI {
		if err = a.openReader(); err != nil {
			a.Close()
			return nil, err
		}
		if e := a.checkArchive(); e != nil {
			a.Close()
			return nil, e
		}
		return a, nil
	}
	if !loaded {
		if e := load(filepath.Join(o.Dir, "app.json"), &a.config); e != nil {
			return nil, e
		}
		if e := load(filepath.Join(o.Dir, "registry.json"), &a.model); e != nil {
			return nil, e
		}
	}
	if w := a.config.Workflow; w != nil {
		if a.config.Workflows == nil {
			a.config.Workflows = map[string]Flow{}
		}
		a.config.Workflows["legacy"] = Flow{Resource: w.Resource, Field: w.Field, Equals: w.Equals, Once: true, Steps: []Step{{Create: w}}}
	}
	if e := a.checkModel(); e != nil {
		return nil, e
	}
	var raw map[string]json.RawMessage
	if o.DatabaseURL == "" || o.InitDatabase {
		seed := filepath.Join(o.Dir, "seed.json")
		if o.BootstrapFile != "" {
			if !o.InitDatabase || o.ImportState {
				return nil, fmt.Errorf("bootstrap requires a new database")
			}
			seed = o.BootstrapFile
		}
		if e := load(seed, &raw); e != nil {
			return nil, e
		}
	}
	for name := range raw {
		if !slices.Contains([]string{"events", "pins", "views", "revision"}, name) && !slices.ContainsFunc(a.model, func(r Resource) bool { return name == r.Alias }) {
			return nil, fmt.Errorf("seed.json: unknown collection %q, use a registered resource alias", name)
		}
	}
	s := State{Rows: map[string][]Row{}, Revision: 1, Fired: map[string]bool{}, Events: []Row{}, Feedback: []Feedback{}}
	for _, r := range a.model {
		var rows []Row
		if data, ok := raw[r.Alias]; ok {
			if e := json.Unmarshal(data, &rows); e != nil {
				return nil, e
			}
		}
		s.Rows[r.Route] = rows
	}
	if raw["events"] != nil {
		if e := json.Unmarshal(raw["events"], &s.Events); e != nil {
			return nil, e
		}
	}
	if len(raw) > 0 {
		if e := a.calculateAll(&s); e != nil {
			return nil, e
		}
	}
	if o.DatabaseURL != "" {
		if o.InitDatabase && o.ImportState {
			s = State{}
			if e := a.loadState(o.File, &s); e != nil {
				return nil, e
			}
		}
		if e := a.connect(&s); e != nil {
			a.Close()
			return nil, e
		}
	} else if o.File != "" {
		if _, e := os.Stat(o.File); e == nil {
			s = State{}
			if e = a.loadState(o.File, &s); e != nil {
				return nil, e
			}
		} else if !os.IsNotExist(e) {
			return nil, e
		}
	}
	a.refreshLinks(&s, true)
	if e := a.validate(s); e != nil {
		a.Close()
		return nil, e
	}
	for i := range s.Feedback {
		item := &s.Feedback[i]
		if item.Level == "" {
			item.Level = "field"
			item.Target = item.Field
		}
	}
	a.clean(&s)
	a.state = s
	a.actor = Identity{User: a.config.DefaultUser, Role: "admin"}
	if err := a.checkDefinitions(); err != nil {
		a.Close()
		return nil, err
	}
	if a.version != 0 {
		g := a.graph(true)
		a.compiled = &g
	}
	if e := a.checkArchive(); e != nil {
		a.Close()
		return nil, e
	}
	if !o.InitDatabase && !o.CheckOnly {
		a.startObservation()
		a.startJobs()
		a.startDelivery()
		if o.Portfolio != nil {
			ctx, cancel := context.WithCancel(context.Background())
			a.stopReports = cancel
			a.reportsDone = make(chan struct{})
			go a.reportWorker(ctx, a.reportsDone)
		}
	}
	return a, nil
}
func (a *Engine) Close() {
	if a.stopReports != nil {
		a.stopReports()
		<-a.reportsDone
		a.stopReports = nil
	}
	if a.cancelDelivery != nil {
		a.cancelDelivery()
		<-a.deliveryDone
		a.cancelDelivery = nil
	}
	if a.stop != nil {
		close(a.stop)
		<-a.stopped
		a.stop = nil
	}
	if a.rec != nil {
		close(a.rec.stop)
		<-a.rec.done
		a.rec = nil
	}
	if a.db != nil {
		a.db.Close()
	}
}

var ident = regexp.MustCompile(`^[a-z][a-zA-Z0-9_]{0,58}$`)

func (a *Engine) checkModel() error {
	for alias := range a.config.Aliases {
		head, _, _ := strings.Cut(strings.TrimPrefix(alias, "/"), "/")
		// Older catalogs contain /app/ and /app/index.html home aliases.
		if head == a.opt.AppPrefix && alias != "/app/" && alias != "/app/index.html" {
			return fmt.Errorf("application prefix conflicts with alias %s", alias)
		}
	}
	if len(a.model) == 0 || a.config.Name == "" {
		return fmt.Errorf("missing app name or resources")
	}
	// Defaults are computed from the physical name; explicit routes and adapter keys are optional.
	refs := map[string]string{}
	for i := range a.model {
		r := &a.model[i]
		for _, f := range r.Fields {
			if len(a.opt.PrivacyKey) > 0 && f.protected() && (f.Type != "string" || f.Unique) {
				return fmt.Errorf("cannot encrypt %s without a non-unique text column", f.Name)
			}
			if err := f.validatePolicy(); err != nil {
				return err
			}
		}
		if r.Route == "" {
			r.Route = strings.TrimSuffix(r.Table, "_"+r.prefix()) + "s"
		}
		if slices.Contains([]string{"operator", "context", "measure", "evaluations", "quality", "diagnostics", "checks", "capabilities", "operations", "reports", "actions", "workflows", "improvements", "platform", "plan", "usage", "privacy", "history", "approvals", "changes", "contract", "fields", "snapshot", "revision", "batch"}, r.Route) {
			return fmt.Errorf("reserved API route %s", r.Route)
		}
		if r.Alias == "" {
			r.Alias = r.Route
		}
		refs[r.prefix()] = r.Route
	}
	for i := range a.model {
		r := &a.model[i]
		for j := range r.Fields {
			f := &r.Fields[j]
			if f.Key == "" {
				f.Key = strings.TrimPrefix(f.Name, r.prefix()+"_")
			}
			if f.Ref == "" && strings.HasSuffix(f.Name, "_fk") {
				f.Ref = refs[strings.Split(f.Name, "_")[1]]

			}
			if f.Pattern != "" {
				if c := browserClass(f.Pattern); c != "" {
					return fmt.Errorf("%s.%s pattern: escape %s inside brackets, browsers reject it otherwise", r.Route, f.Name, c)
				}
				if _, err := regexp.Compile(f.Pattern); err != nil {
					return err
				}
			}
			if f.Minimum != nil || f.Maximum != nil || f.MultipleOf != nil {
				if f.Type != "number" && f.Type != "integer" || f.Minimum != nil && f.Maximum != nil && *f.Minimum > *f.Maximum || f.MultipleOf != nil && *f.MultipleOf <= 0 {
					return fmt.Errorf("invalid numeric constraints on %s", f.Name)
				}
			}
			if f.Limit < 0 || f.Limit > 0 && f.Type != "string" {
				return fmt.Errorf("invalid length on %s", f.Name)
			}
			if len(f.Probabilities) > 0 && len(f.Enum) != len(f.Probabilities) {
				return fmt.Errorf("enum and probabilities disagree on %s", f.Name)
			}
		}
	}
	used := map[string]bool{}
	for _, r := range a.model {
		for _, v := range []string{r.Route, r.Alias, r.Table} {
			if !ident.MatchString(v) {
				return fmt.Errorf("invalid identifier %q", v)
			}
		}
		for _, v := range []string{"route:" + r.Route, "alias:" + r.Alias, "prefix:" + r.prefix()} {
			if used[v] {
				return fmt.Errorf("duplicate %s", v)
			}
			used[v] = true
		}
		if len(r.Fields) == 0 || len(r.prefix()) != 3 || r.prefix() == r.Table {
			return fmt.Errorf("expected table_suffix: %s", r.Table)
		}
		keys := map[string]bool{}
		for _, f := range r.Fields {
			if !ident.MatchString(f.Name) || !ident.MatchString(f.Key) || keys[f.Key] || used[f.Name] || !strings.HasPrefix(f.Name, r.prefix()+"_") || f.Label == "" || f.Description == "" || !slices.Contains([]string{"string", "date", "integer", "boolean", "number"}, f.Type) {
				return fmt.Errorf("invalid, duplicate or undocumented field %s", f.Name)
			}
			keys[f.Key] = true
			used[f.Name] = true
			if f.Ref != "" {
				target := a.resource(f.Ref)
				if target == nil || f.Type != "integer" || !strings.HasPrefix(f.Name, r.prefix()+"_"+target.prefix()+"_") || !strings.HasSuffix(f.Name, "_fk") {
					return fmt.Errorf("invalid relationship %s", f.Name)
				}
			} else if strings.HasSuffix(f.Name, "_fk") {
				return fmt.Errorf("missing relationship %s", f.Name)
			}
		}
		for _, key := range []string{"id", "version"} {
			f := r.field(r.prefix() + "_" + key)
			if f == nil || f.Key != key || f.Type != "integer" || f.Private || f.Optional {
				return fmt.Errorf("missing public %s on %s", key, r.Table)
			}
		}
	}
	for _, t := range a.config.Transitions {
		r := a.resource(t.Resource)
		if r == nil || !r.hasKey(t.Key) || !r.hasKey(t.Stamp) || t.Require != "" && !r.hasKey(t.Require) {
			return fmt.Errorf("invalid transition on %s", t.Resource)
		}
		if t.Assign != "" {
			from, to := r.byKey(t.Require), r.byKey(t.Assign)
			if from == nil || to == nil || from.Ref == "" || from.Ref != to.Ref || to.Managed || to.protected() {
				return fmt.Errorf("invalid assignment transition")
			}
		}
	}
	if c := a.config.Rollup; c != nil {
		p, h := a.resource(c.Parent), a.resource(c.Child)
		if p == nil || h == nil || !p.hasKey(c.Link) || !p.hasKey(c.Text) || !p.hasKey(c.Date) || !h.hasKey(c.Foreign) || !h.hasKey(c.Due) || !h.hasKey(c.Title) || !h.hasKey(c.Done) {
			return fmt.Errorf("invalid rollup configuration")
		}
		if phase := c.Phase; phase != nil && (!p.hasKey(phase.ParentField) || !h.hasKey(phase.Marker) || phase.Pending != "" && !h.byKey(phase.Marker).check(phase.Pending) || !p.byKey(phase.ParentField).check(phase.Value) || p.byKey(phase.ParentField).protected() || h.byKey(phase.Marker).protected()) {
			return fmt.Errorf("invalid rollup phase")
		}
		if phase := c.Phase; phase != nil {
			for _, stop := range phase.Stop {
				if stop == phase.Value || !p.byKey(phase.ParentField).check(stop) {
					return fmt.Errorf("invalid inactive phase %s", stop)
				}
			}
		}
	}
	for route, views := range a.config.Views {
		if r := a.resource(route); r != nil {
			for _, rules := range views {
				for _, rule := range rules {
					if f := r.field(rule.Field); f != nil && f.protected() {
						return fmt.Errorf("protected view predicate %s", f.Name)
					}
				}
			}
		}
	}
	if err := a.checkLifecycles(); err != nil {
		return err
	}
	if err := a.checkFormulas(); err != nil {
		return err
	}
	if err := a.checkLines(); err != nil {
		return err
	}
	if err := a.validateFlows(); err != nil {
		return err
	}
	return nil
}
func (r Resource) hasKey(key string) bool {
	for _, f := range r.Fields {
		if f.Key == key {
			return true
		}
	}
	return false
}
func (r Resource) prefix() string { return r.Table[strings.LastIndex(r.Table, "_")+1:] }
func (r Resource) byKey(key string) *Field {
	for i := range r.Fields {
		if r.Fields[i].Key == key {
			return &r.Fields[i]
		}
	}
	return nil
}
func (r Resource) field(n string) *Field {
	for i, f := range r.Fields {
		if f.Name == n {
			return &r.Fields[i]
		}
	}
	return nil
}
func (a *Engine) resource(name string) *Resource {
	for i, r := range a.model {
		if r.Route == name {
			return &a.model[i]
		}
	}
	return nil
}
func num(x any) int { n, _ := x.(float64); return int(n) }
func (s State) find(route string, id int) Row {
	for _, x := range s.Rows[route] {
		if num(x["id"]) == id {
			return x
		}
	}
	return nil
}

// Catalog fields and journal event values are scalars. Keep all mutable
// collections isolated without serializing a tenant for each transaction.
func (s State) clone() State {
	c := s
	c.delta, c.receipt, c.pendingCleanup = nil, nil, nil
	if s.Subscription != nil {
		v := *s.Subscription
		c.Subscription = &v
	}
	c.Rollouts = maps.Clone(s.Rollouts)
	c.Checks = maps.Clone(s.Checks)
	c.Fired = maps.Clone(s.Fired)
	c.Sequences = maps.Clone(s.Sequences)
	c.Feedback = slices.Clone(s.Feedback)
	c.Jobs = slices.Clone(s.Jobs)
	c.Runs = slices.Clone(s.Runs)
	for i := range c.Runs {
		c.Runs[i].History = slices.Clone(c.Runs[i].History)
	}
	rows := func(src []Row) []Row {
		dst := slices.Clone(src)
		for i, row := range src {
			dst[i] = maps.Clone(row)
		}
		return dst
	}
	c.Events = rows(s.Events)
	c.Rows = maps.Clone(s.Rows)
	for k, v := range s.Rows {
		c.Rows[k] = rows(v)
	}
	return c
}
func (f Field) check(v any) bool {
	if v == nil {
		return f.Optional
	}
	switch f.Type {
	case "string", "date":
		t, ok := v.(string)
		if !ok || strings.ContainsRune(t, 0) || (!f.Optional && strings.TrimSpace(t) == "") || f.Limit > 0 && utf8.RuneCountInString(t) > f.Limit {
			return false
		}
		if f.Pattern != "" && !regexp.MustCompile(f.Pattern).MatchString(t) {
			return false
		}
		if f.Type == "date" {
			_, e := time.Parse("2006-01-02", t)
			return e == nil
		}
		return len(f.Enum) == 0 || slices.Contains(f.Enum, t)
	case "integer", "number":
		n, ok := v.(float64)
		if !ok || f.Minimum != nil && n < *f.Minimum || f.Maximum != nil && n > *f.Maximum {
			return false
		}
		if f.MultipleOf != nil {
			q := n / *f.MultipleOf
			if math.IsInf(q, 0) || math.Abs(q-math.Round(q)) > 1e-8 {
				return false
			}
		}
		return ok && math.Abs(n) < 1e13 && (f.Type != "integer" || n == math.Trunc(n)) && (!isMoney(f.Unit) || validMinor(n, f.Unit))
	case "boolean":
		_, ok := v.(bool)
		return ok
	}
	return false
}
func (a *Engine) validate(s State) error {
	if limit := a.opt.MaxResidentRows; limit != 0 {
		n := 0
		for _, rows := range s.Rows {
			n += len(rows)
		}
		if n > limit {
			return fmt.Errorf("resident row budget %d exceeded", limit)
		}
	}
	if s.Fired == nil || s.Revision < 1 || s.Rows == nil {
		return fmt.Errorf("invalid workspace")
	}
	index := map[string]map[int]Row{}
	for _, r := range a.model {
		index[r.Route] = map[int]Row{}
		for _, x := range s.Rows[r.Route] {
			index[r.Route][num(x["id"])] = x
		}
	}
	for _, r := range a.model {
		known := map[string]bool{}
		for _, f := range r.Fields {
			known[f.Key] = true
		}
		ids := map[int]bool{}
		unique := map[string]bool{}
		for _, x := range s.Rows[r.Route] {
			if err := a.enforceState(r, nil, x, false, ""); err != nil {
				return err
			}
			for _, w := range a.creationRules(r.Route) {
				if x[w.Marker] == nil || x[w.ChildParent] == nil {
					continue
				}
				key := "marker:" + w.Marker + ":" + fmt.Sprint(x[w.ChildParent])
				if unique[key] {
					return fmt.Errorf("%s already exist for this record", r.Route)
				}
				unique[key] = true
			}
			for k := range x {
				if !known[k] {
					return fmt.Errorf("unregistered field %s.%s", r.Table, k)
				}
			}
			id := num(x["id"])
			if id < 1 || ids[id] || num(x["version"]) < 1 {
				return fmt.Errorf("%s: invalid identity", r.Route)
			}
			ids[id] = true
			for _, f := range r.Fields {
				v := x[f.Key]
				if !f.check(v) || !f.currencyValid(r, x) {
					return fmt.Errorf("invalid %s on %s #%d", f.Name, r.Route, id)
				}
				if f.Unique && v != nil {
					k := f.Name + ":" + fmt.Sprint(v)
					if unique[k] {
						return fmt.Errorf("duplicate %s", f.Label)
					}
					unique[k] = true
				}
				if f.Ref != "" && v != nil {
					ref := index[f.Ref][num(v)]
					if ref == nil {
						return fmt.Errorf("missing target for %s", f.Name)
					}
					for _, parent := range a.resource(f.Ref).Fields {
						if parent.Ref == "" || parent.Ref == f.Ref {
							continue
						}
						for _, own := range r.Fields {
							if own.Ref == parent.Ref && own.From == "" && own.Name == r.prefix()+"_"+a.resource(parent.Ref).prefix()+"_fk" && ref[parent.Key] != x[own.Key] {
								return fmt.Errorf("inconsistent parent for %s", f.Name)
							}
						}
					}
				}
			}
		}
	}
	return a.checkDocuments(s)
}
func (a *Engine) commit(s State) error {
	if a.root != nil {
		if a.policy != nil {
			return forbidden
		}
		err := a.root.commit(s)
		if err == nil {
			a.state = a.root.state
		}
		return err
	}
	if s.receipt != nil && !a.included("action:"+s.receipt.Name) {
		return forbidden
	}
	a.clean(&s)
	a.refreshLinks(&s, false)
	if e := a.validate(s); e != nil {
		return e
	}
	s.Revision++
	if a.db != nil {
		if e := a.storeSQL(s); e != nil {
			return e
		}
	} else if file := a.opt.File; file != "" {
		if e := os.MkdirAll(filepath.Dir(file), 0700); e != nil {
			return e
		}
		out, e := os.CreateTemp(filepath.Dir(file), ".save-*")
		if e != nil {
			return e
		}
		defer os.Remove(out.Name())
		e = a.saveState(out, s)
		if e == nil {
			e = out.Sync()
		}
		ce := out.Close()
		if e != nil {
			return e
		}
		if ce != nil {
			return ce
		}
		if e = os.Rename(out.Name(), file); e != nil {
			return e
		}
	}
	if s.receipt != nil && a.db == nil {
		a.remember(a.score(s))
	}
	a.positions = nil
	s.pendingCleanup = nil
	s.receipt = nil
	a.state = s
	return nil
}

// browserClass finds a character that Go accepts bare inside brackets but the
// HTML pattern attribute does not. A browser ignores the whole pattern then.
func browserClass(pattern string) string {
	class, first := false, false
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		switch {
		case c == '\\':
			i++
			first = false
		case !class:
			if c == '[' {
				class, first = true, true
				if i+1 < len(pattern) && pattern[i+1] == '^' {
					i++
				}
			}
		case c == ']':
			class = false
		case strings.IndexByte("()[{}/|", c) >= 0, c == '-' && (first || i+1 < len(pattern) && pattern[i+1] == ']'):
			return string(c)
		default:
			first = false
		}
	}
	return ""
}
