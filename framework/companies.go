package binnenkern

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Companies lets one workspace keep several companies. Each has records of its
// own, with its own numbers, totals, closed days and long lists, as if it were
// the only one. Lists that all of them use, such as customers and products,
// live in the first company. The others hold a copy that follows it, and pass
// on what somebody changes there.
type Companies struct {
	// Resource is the one record that describes a company, and Name its name.
	Resource, Name string
	// Shared lists what every company uses.
	Shared []string
	// Own names fields of shared lists that every company fills in by itself,
	// such as the quantity at which it orders more of a product. They start
	// with the value of the company that added the record.
	Own map[string][]string `json:"Own,omitempty"`
	// Fresh names those of them that start empty instead, or with their
	// default.
	Fresh []string `json:"Fresh,omitempty"`
	// Start is a file with the first records of a new company, written like
	// seed.json.
	Start string `json:"Start,omitempty"`
	// Together lists pages that show figures of several companies.
	Together []string `json:"Together,omitempty"`
	// Several names fields that say something only with more than one company.
	// Until then no list offers them as a column or a filter.
	Several []string `json:"Several,omitempty"`
	// Rates let a company keep its books in another currency than the first.
	Rates *Rates `json:"Rates,omitempty"`
	// Translation adds up the figures of such companies.
	Translation *CurrencyTranslation `json:"Translation,omitempty"`
	// Partners names the lists where a record can be one of the companies.
	Partners map[string]Partner `json:"Partners,omitempty"`
	// Dealings are what one company writes in another one.
	Dealings *Dealings `json:"Dealings,omitempty"`
	// Eliminations leave that out of the figures of all companies together.
	Eliminations *Eliminations `json:"Eliminations,omitempty"`
	// Stakes tell how much of a company belongs to others.
	Stakes *Stakes `json:"Stakes,omitempty"`
}

// Stakes name the list of the first company that tells how much of each other
// company it owns: the field with the word of the Company, its Share as a
// percentage, and the day From which it holds.
type Stakes struct{ Resource, Company, Share, From string }

func (a *Engine) checkStakes() error {
	d := a.config.Companies.Stakes
	if d == nil {
		return nil
	}
	bad := func(why string) error { return fmt.Errorf("Companies.Stakes: %s", why) }
	r := a.resource(d.Resource)
	if r == nil || a.isShared(d.Resource) {
		return bad("Resource names a list that companies do not share")
	}
	for _, x := range [][2]string{{d.Company, "string"}, {d.Share, "number"}, {d.From, "date"}} {
		if f := r.fieldOrNil(x[0]); f == nil || f.Type != x[1] || f.protected() {
			return bad("Company is a text, Share a number and From a date of " + r.Route)
		}
	}
	return nil
}

// stakesKnown refuses a share of something that is no other company. The list
// counts in the first company only, so the others keep none.
func (a *Engine) stakesKnown(s *State) error {
	if a.config.Companies == nil || a.config.Companies.Stakes == nil {
		return nil
	}
	d := a.config.Companies.Stakes
	f := a.resource(d.Resource).field(d.Company)
	for id := range s.touched[d.Resource] {
		x := s.find(d.Resource, id)
		if x == nil {
			continue
		}
		if a.main().follower() {
			return fmt.Errorf("write down who owns a company in the first company")
		}
		if word := argString(x, f.Key); word == "first" || a.nameOfOther(word) == "" {
			return fmt.Errorf("%s names no other company of this workspace", f.Label)
		}
	}
	return nil
}

// owned is the percentage of a company that the first one has on a day, or now.
// It is all of it, as long as nobody wrote down anything else.
func (a *Engine) owned(word, day string) float64 {
	d := a.config.Companies.Stakes
	if d == nil || word == "first" {
		return 100
	}
	r := a.resource(d.Resource)
	day = cmp.Or(day, a.day(0))
	share, last, seen := 100.0, "", 0
	for _, x := range a.state.where(d.Resource, r.field(d.Company).Key, word) {
		from, _ := x[r.field(d.From).Key].(string)
		if from > day || from < last || from == last && num(x["id"]) < seen {
			continue
		}
		if n, ok := x[r.field(d.Share).Key].(float64); ok {
			share, last, seen = min(100, max(0, n)), from, num(x["id"])
		}
	}
	return share
}

// Company is one of the companies after the first. Its word is the start of
// its addresses, such as harbour in /harbour/orders.
type Company struct {
	Word  string `json:"word"`
	Name  string `json:"name"`
	Since string `json:"since"`
	// Books is the currency of its books, when it is another one than that of
	// the first company.
	Books string `json:"books,omitempty"`
}

// errNotOpen is of a company that did not open a moment ago. It is there, so it
// is not the same as one that nobody knows.
var errNotOpen = errors.New("the company did not open, and is tried again in a moment")

// group holds the companies that this process serves.
type group struct {
	main *Engine
	// opening lets one company open at a time, which reads the first one. Mu is
	// for a moment only, and whoever holds it waits for no company.
	opening, mu sync.Mutex
	// members are open. One that did not open is tried again later.
	members map[string]*Engine
	doors   map[string]http.Handler
	retry   map[string]time.Time
	// unopened has those of them that exist and did not open.
	unopened map[string]bool
	closed   bool
	// words start the addresses of the companies, as far as a page knows them.
	words atomic.Pointer[[]string]
	// dealing lets one at a time carry dealings over, and waiting tells that
	// there are some.
	dealing       sync.Mutex
	waiting, busy atomic.Bool
	rest          atomic.Int64
	// only names the companies that a pass has open now, and until is when it
	// ends. Both are empty while a server stays open.
	only             []string
	until            time.Time
	started          bool
	wake, stop, done chan struct{}
}

// leader is what a company knows about the first one.
type leader struct {
	// seen is the revision up to which there is nothing left to take over.
	seen  atomic.Int64
	names atomic.Pointer[[]Company]
	name  atomic.Pointer[string]
	// taking is set while records come from the first company.
	taking bool
}

// recentChange is a changed record of a shared list, for a store in a file. PostgreSQL has a
// journal for it.
type recentChange struct {
	revision int
	route    string
	id       int
	erased   bool
}

const (
	mostCompanies = 50
	mostNews      = 20000
)

func (a *Engine) checkCompanies() error {
	c := a.config.Companies
	if c == nil {
		return nil
	}
	r := a.resource(c.Resource)
	if r == nil || !slices.Contains(a.config.Singles, c.Resource) || slices.Contains(c.Shared, c.Resource) {
		return fmt.Errorf("Companies needs a resource with one record that is not shared")
	}
	if f := r.field(c.Name); f == nil || f.Type != "string" || f.Optional || f.Formula != "" || f.protected() {
		return fmt.Errorf("invalid name %q in Companies", c.Name)
	}
	if !slices.Contains(c.Shared, a.config.IdentityResource) {
		return fmt.Errorf("companies share their people, so %s has to be in Companies.Shared", a.config.IdentityResource)
	}
	for route, names := range c.Own {
		r := a.resource(route)
		if r == nil || !slices.Contains(c.Shared, route) {
			return fmt.Errorf("Companies.Own names %s, which is not shared", route)
		}
		for _, name := range names {
			f := r.field(name)
			if f == nil || f.Name != name || f.Key == "id" || f.Key == "version" || f.Formula != "" {
				return fmt.Errorf("invalid field %q in Companies.Own", name)
			}
		}
	}
	for _, name := range c.Several {
		if !slices.ContainsFunc(a.model, func(r Resource) bool { return r.field(name) != nil }) {
			return fmt.Errorf("unknown field %q in Companies.Several", name)
		}
	}
	for _, name := range c.Fresh {
		fits := slices.ContainsFunc(a.model, func(r Resource) bool {
			f := r.field(name)
			return f != nil && slices.Contains(c.Own[r.Route], name) && (f.Optional || f.Default != nil)
		})
		if !fits {
			return fmt.Errorf("invalid field %q in Companies.Fresh. It stands in Own, and is optional or has a default", name)
		}
	}
	seen := map[string]bool{}
	for _, route := range c.Shared {
		r := a.resource(route)
		if r == nil || seen[route] {
			return fmt.Errorf("invalid list %q in Companies.Shared", route)
		}
		seen[route] = true
		if l, line := a.config.Lines[route]; line && !slices.Contains(c.Shared, l.Parent) {
			return fmt.Errorf("%s are lines of %s, so companies share both or neither", route, l.Parent)
		}
		for _, line := range a.linesOf(route) {
			if !slices.Contains(c.Shared, line) {
				return fmt.Errorf("%s are lines of %s, so companies share both or neither", line, route)
			}
		}
		if _, kept := a.config.Instalments[route]; kept {
			return fmt.Errorf("%s follow from documents, so companies cannot share them", route)
		}
		if _, kept := a.config.Billings[route]; kept || a.config.Trends[route].Of != "" {
			return fmt.Errorf("%s follow from agreements, so companies cannot share them", route)
		}
		if _, kept := a.config.Spreads[route]; kept {
			return fmt.Errorf("%s follow from documents, so companies cannot share them", route)
		}
		for _, f := range r.Fields {
			if f.Any {
				return fmt.Errorf("%s can link to any record, so companies cannot share %s", f.Name, route)
			}
			own := slices.Contains(c.Own[route], f.Name)
			if f.Ref == "" || slices.Contains(c.Shared, f.Ref) {
				continue
			}
			if !own {
				return fmt.Errorf("%s links to %s, which every company has for itself. Put the field into Companies.Own", f.Name, f.Ref)
			}
			if !f.Optional {
				return fmt.Errorf("%s links to %s, which every company has for itself, so it has to be optional", f.Name, f.Ref)
			}
		}
	}
	if c.Start != "" && (filepath.Base(c.Start) != c.Start || filepath.Ext(c.Start) != ".json") {
		return fmt.Errorf("Companies.Start is the name of a JSON file next to app.json")
	}
	for _, page := range c.Together {
		if !strings.HasPrefix(page, "/") || page == "/" {
			return fmt.Errorf("invalid page %q in Companies.Together", page)
		}
	}
	if e := a.checkBooks(); e != nil {
		return e
	}
	if e := a.checkStakes(); e != nil {
		return e
	}
	if e := a.checkEliminations(); e != nil {
		return e
	}
	return a.checkDealings()
}

// follower tells whether this is a company after the first.
func (a *Engine) follower() bool { return a.opt.Company != "" && a.opt.group != nil }

// isShared tells whether a list is the same in every company.
func (a *Engine) isShared(route string) bool {
	return a.config.Companies != nil && slices.Contains(a.config.Companies.Shared, route)
}

// common lists the keys of a shared list that are the same in every company.
func (a *Engine) common(r *Resource) []Field {
	var out []Field
	for _, f := range r.Fields {
		if f.Key != "id" && f.Key != "version" && f.Formula == "" && !slices.Contains(a.config.Companies.Own[r.Route], f.Name) {
			out = append(out, f)
		}
	}
	return out
}

// storeName is the name of the schema and the catalog of this company.
func (a *Engine) storeName() string { return storeName(a.config.Name, a.opt.Company) }
func storeName(app, company string) string {
	if company == "" {
		return appKey(app)
	}
	return appKey(app) + "__" + strings.ReplaceAll(company, "-", "_")
}

// ownDir is a directory for a company inside one of the first.
func ownDir(dir, word string) string {
	if dir == "" || word == "" {
		return dir
	}
	return filepath.Join(dir, "company-"+word)
}

// optionsFor are the settings with which a company opens.
func (a *Engine) optionsFor(word, books string) (Options, error) {
	o := a.opt
	o.Company, o.AppPrefix, o.group = word, word, a.group
	o.Portfolio, o.InitDatabase, o.BootstrapFile, o.CatalogKey = nil, false, "", ""
	o.PrivacyKey, o.books, o.home = a.initialKey, books, a.config.AccountingCurrency
	return o, o.places(true)
}

// places changes the files and directories of the first company into those of
// this one.
func (o *Options) places(create bool) error {
	if o.File != "" {
		o.File = filepath.Join(filepath.Dir(o.File), "companies", o.Company+".json")
	}
	for _, dir := range []*string{&o.FileDirectory, &o.KeyDirectory, &o.ErasureDirectory} {
		if *dir = ownDir(*dir, o.Company); *dir != "" && create {
			if e := os.MkdirAll(*dir, 0700); e != nil {
				return e
			}
		}
	}
	return nil
}

// alone prepares a maintenance operation on one company after the first.
func (o *Options) alone() error {
	if o.Company == "" || o.group != nil {
		return nil
	}
	if !o.CheckOnly || !segment.MatchString(o.Company) {
		return fmt.Errorf("a company opens by itself for a maintenance operation only, by its word")
	}
	o.firstFile = o.File
	o.places(false)
	if _, e := os.Stat(o.File); o.DatabaseURL == "" && e != nil {
		return fmt.Errorf("there is no company %q", o.Company)
	}
	return nil
}

// gatherCompanies makes room for the companies next to the first.
func (a *Engine) gatherCompanies() {
	if a.config.Companies != nil && a.opt.Company == "" {
		a.group = &group{main: a, members: map[string]*Engine{}, doors: map[string]http.Handler{}, retry: map[string]time.Time{}}
		if a.config.Companies.Dealings != nil && a.opt.seed == nil {
			// Work that begins before the dealings do can already tell of one.
			a.group.wake = make(chan struct{}, 1)
		}
	}
}

// openCompanies opens them. The caller holds no lock, and the first one may
// work already.
func (a *Engine) openCompanies() {
	list, e := a.group.listed()
	if e != nil {
		log.Printf("The companies did not open: %v", e)
	}
	for _, c := range list {
		if _, _, e := a.group.member(c.Word); e != nil {
			log.Printf("Company %s did not open: %v", c.Word, e)
		}
	}
}

// listed are the companies after the first, as every process knows them.
func (g *group) listed() ([]Company, error) {
	free, e := g.main.acquire(true)
	if e != nil {
		return nil, e
	}
	defer free()
	return slices.Clone(g.main.state.Companies), nil
}

// member opens a company at its first use. The caller holds no lock.
func (g *group) member(word string) (*Engine, http.Handler, error) {
	// known tells also whether there is no use in trying to open it now.
	var no error
	known := func() (*Engine, http.Handler, bool) {
		g.mu.Lock()
		defer g.mu.Unlock()
		if no = missing; g.unopened[word] && !g.closed {
			no = errNotOpen
		}
		return g.members[word], g.doors[word], g.members[word] != nil || g.closed || time.Now().Before(g.retry[word])
	}
	later := func(wait time.Duration, there bool) {
		g.mu.Lock()
		defer g.mu.Unlock()
		// Somebody who tries addresses does not ask the database each time.
		if len(g.retry) > 1000 {
			clear(g.retry)
			clear(g.unopened)
		}
		if g.unopened == nil {
			g.unopened = map[string]bool{}
		}
		if g.retry[word] = time.Now().Add(wait); there {
			g.unopened[word] = true
		} else {
			delete(g.unopened, word)
		}
	}
	m, door, done := known()
	if !done {
		g.opening.Lock()
		defer g.opening.Unlock()
		m, door, done = known()
	}
	if done && m == nil {
		return nil, nil, no
	} else if done {
		return m, door, nil
	}
	free, e := g.main.acquire(true)
	if e != nil {
		return nil, nil, e
	}
	list := slices.Clone(g.main.state.Companies)
	at := slices.IndexFunc(list, func(c Company) bool { return c.Word == word })
	if at < 0 {
		// Whoever adds it now comes after this, and lets it open at once.
		later(time.Second, false)
	}
	free()
	// Whoever added it may have opened it meanwhile.
	if m, door, _ = known(); m != nil {
		return m, door, nil
	}
	if at < 0 {
		return nil, nil, missing
	}
	o, e := g.main.optionsFor(word, list[at].Books)
	if e == nil {
		m, e = Open(o)
	}
	if e != nil {
		later(10*time.Second, true)
		return nil, nil, e
	}
	door = m.Handler()
	g.mu.Lock()
	closed := g.closed
	if !closed {
		g.members[word], g.doors[word] = m, door
		delete(g.unopened, word)
	}
	g.mu.Unlock()
	if closed {
		m.Close()
		return nil, nil, missing
	}
	return m, door, nil
}

// know keeps the words, so that links from one company to another stay whole.
func (g *group) know(list []Company) {
	words := []string{g.main.opt.AppPrefix}
	for _, c := range list {
		words = append(words, c.Word)
	}
	g.words.Store(&words)
}

// leads tells whether an address belongs to one of the companies.
func (g *group) leads(path string) bool {
	if g == nil || g.words.Load() == nil {
		return false
	}
	head, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	return slices.Contains(*g.words.Load(), head)
}

// close ends the companies before the first one, which they follow.
func (g *group) close() {
	if g.stop != nil {
		close(g.stop)
		<-g.done
	}
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
	// One that is opening now closes again before this goes on.
	g.opening.Lock()
	defer g.opening.Unlock()
	g.mu.Lock()
	members := slices.Collect(maps.Values(g.members))
	clear(g.members)
	g.mu.Unlock()
	for _, m := range members {
		m.Close()
	}
}

// handler sends each request to the company its address starts with.
func (g *group) handler(first http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		head, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		if head == g.main.opt.AppPrefix || !segment.MatchString(head) || reserved(head) || !g.main.freeWord(head) {
			first.ServeHTTP(w, r)
			return
		}
		_, door, e := g.member(head)
		switch {
		case e == nil:
			door.ServeHTTP(w, r)
		case errors.Is(e, missing):
			first.ServeHTTP(w, r)
		default:
			if !errors.Is(e, errNotOpen) {
				log.Printf("Company %s: %v", head, e)
			}
			w.Header().Set("Retry-After", "10")
			http.Error(w, "This company cannot be opened now. Try again in a moment.", http.StatusServiceUnavailable)
		}
	})
}

// freeWord tells whether a word can start the addresses of a company. A page
// or a list keeps its own. It needs no lock, because every request asks it.
func (a *Engine) freeWord(word string) bool {
	if !segment.MatchString(word) || reserved(word) || word == "app" || word == a.opt.AppPrefix {
		return false
	}
	if a.announced.Load() == nil {
		a.announce()
	}
	return a.announced.Load().Aliases["/"+word] == "" && !(*a.routes.Load())[word] && !a.hasPage(word, "index.html")
}

// wordOf makes the start of an address from a name.
func wordOf(name string) string {
	var b strings.Builder
	// Letters with an accent count as the letter.
	for _, c := range strings.ToLower(norm.NFD.String(name)) {
		switch {
		case c >= 'a' && c <= 'z' || c >= '0' && c <= '9' && b.Len() > 0:
			b.WriteRune(c)
		case unicode.Is(unicode.Mn, c):
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String()[:min(b.Len(), 24)], "-")
}

// news tells whether the first company changed something this one has to take
// over. The caller holds a lock on this company, so no lock on the first is
// ever held while waiting for this one.
func (a *Engine) news(ctx context.Context) (bool, error) {
	if !a.follower() {
		return false, nil
	}
	main := a.opt.group.main
	seen := int(a.first.seen.Load())
	if a.db != nil {
		// The first company is not locked here, and both have the same name.
		key := storeName(a.config.Name, main.opt.Company)
		var revision int
		var version int64
		if e := a.db.QueryRowContext(ctx, "SELECT revision,(SELECT app_active FROM kern.application_app WHERE app_key=$1) FROM "+main.db.schema+"registry WHERE id=1", key).Scan(&revision, &version); e != nil {
			return false, e
		}
		if version != a.state.Follows {
			return true, nil
		}
		if revision == seen {
			return false, nil
		}
	}
	free, e := main.look(true)
	if e != nil {
		return false, e
	}
	defer free()
	if main.state.Revision == seen {
		return false, nil
	}
	if a.db == nil && !main.state.custom().same(a.state.custom()) {
		return true, nil
	}
	a.learnNames()
	changed, e := a.changes(ctx)
	if e != nil || changed == nil || len(changed) > 0 {
		return e == nil, e
	}
	a.first.seen.Store(int64(main.state.Revision))
	return false, nil
}

// learnNames keeps the names of the companies. The caller holds the first one.
func (a *Engine) learnNames() {
	main := a.opt.group.main
	list, first := slices.Clone(main.state.Companies), main.nameOfCompany()
	a.first.names.Store(&list)
	a.first.name.Store(&first)
}

// nameOfCompany is the name in the record that describes this company.
func (a *Engine) nameOfCompany() string {
	c := a.config.Companies
	for _, x := range a.main().state.all(c.Resource) {
		return argString(x, a.main().resource(c.Resource).field(c.Name).Key)
	}
	return a.config.Name
}

// changes lists the shared records that changed in the first company since the
// last time, by list. It is nil when nobody can tell, and all have to be
// compared. The caller holds the first company.
func (a *Engine) changes(ctx context.Context) (map[string][]int, error) {
	main, out := a.opt.group.main, map[string][]int{}
	since := max(int(a.first.seen.Load()), a.state.Taken)
	if a.db == nil {
		if since < main.newsFrom {
			return nil, nil
		}
		for _, x := range main.sharedNews {
			if x.revision > since && !slices.Contains(out[x.route], x.id) {
				out[x.route] = append(out[x.route], x.id)
			}
		}
		return out, nil
	}
	rows, e := a.db.QueryContext(ctx, "SELECT DISTINCT resource,record_id FROM "+main.db.schema+"record_changes WHERE revision>$1 AND revision<=$2 AND resource=ANY($3) ORDER BY 1,2", since, main.state.Revision, main.config.Companies.Shared)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var route string
		var id int
		if e = rows.Scan(&route, &id); e != nil {
			return nil, e
		}
		out[route] = append(out[route], id)
	}
	return out, rows.Err()
}

// erasures lists the shared records whose personal data the first company
// removed since the last time. A copy has a history of its own that has to
// lose it as well. The caller holds the first company.
func (a *Engine) erasures(ctx context.Context) (out []sharedRecord, e error) {
	main := a.opt.group.main
	since := max(int(a.first.seen.Load()), a.state.Taken)
	if a.db == nil {
		for _, x := range main.sharedNews {
			if x.revision > since && x.erased {
				out = append(out, sharedRecord{route: x.route, id: x.id})
			}
		}
		return out, nil
	}
	rows, e := a.db.QueryContext(ctx, "SELECT resource,record_id FROM "+main.db.schema+"privacy_orders WHERE revision>$1 AND revision<=$2 AND operation='pseudonymize' AND resource=ANY($3) ORDER BY revision", since, main.state.Revision, a.config.Companies.Shared)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var x sharedRecord
		if e = rows.Scan(&x.route, &x.id); e != nil {
			return nil, e
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// tell remembers what changed for the companies that follow this one.
func (a *Engine) tell(s State, erased *cleanup) {
	if a.group == nil || a.db != nil {
		return
	}
	for _, route := range a.config.Companies.Shared {
		for id := range s.touched[route] {
			a.sharedNews = append(a.sharedNews, recentChange{s.Revision, route, id, erased != nil && erased.operation == "pseudonymize" && erased.resource == route && erased.id == id})
		}
	}
	if n := len(a.sharedNews) - mostNews; n > 0 {
		a.newsFrom = a.sharedNews[n-1].revision
		a.sharedNews = slices.Clone(a.sharedNews[n:])
	}
}

// sharedRecord is what one company tells another about a record: the values that
// all share, or nothing when it is gone.
type sharedRecord struct {
	route  string
	id     int
	values Row
	// into is the record that it became, when it is gone.
	into int
	// first are the values that every company fills in by itself, for a
	// company that does not have the record yet.
	first Row
}

// tellOf copies what another company needs to know about a record.
func (a *Engine) tellOf(route string, id int, x Row) sharedRecord {
	out := sharedRecord{route: route, id: id}
	if x == nil {
		return out
	}
	r := a.resource(route)
	out.values, out.first = Row{}, Row{}
	for _, f := range a.common(r) {
		out.values[f.Key] = x[f.Key]
	}
	for _, name := range a.config.Companies.Own[route] {
		f := r.field(name)
		switch {
		case slices.Contains(a.config.Companies.Fresh, name):
			if f.Default != nil {
				out.first[f.Key] = a.defaultFor(*f)
			}
		case f.Ref == "" || a.isShared(f.Ref):
			out.first[f.Key] = x[f.Key]
		}
	}
	return out
}

// catchUpWithFirst takes over what changed in the first company. The caller may
// write. When another server saves there meanwhile it reads once more, and the
// saves of the first company wait for that.
func (a *Engine) catchUpWithFirst(ctx context.Context) error {
	if !a.follower() {
		return nil
	}
	read := false
	e := steady(func() error { return a.takeNews(ctx, true, &read) })
	if e == conflict && !read {
		e = steady(func() error { return a.takeNews(ctx, false, &read) })
	}
	return e
}

// takeNews does that. Read tells that nothing more is needed of the first
// company.
func (a *Engine) takeNews(ctx context.Context, together bool, read *bool) error {
	fresh, e := a.news(ctx)
	if e != nil || !fresh {
		return e
	}
	main := a.opt.group.main
	free, e := main.look(together)
	if e != nil {
		return e
	}
	// A read of a long list can stop halfway, and nobody may stay locked out.
	free = sync.OnceFunc(free)
	defer free()
	a.learnNames()
	version, definitions, own := main.version, main.snapshotModel(), main.state.custom()
	var rates []aNewRate
	changed, e := a.changes(ctx)
	var erased []sharedRecord
	if e == nil {
		erased, e = a.erasures(ctx)
	}
	if e != nil {
		return e
	}
	// What could not be taken over before gets another chance.
	if changed != nil {
		for key := range a.state.Behind {
			route, id := splitRecord(key)
			if !slices.Contains(changed[route], id) {
				changed[route] = append(changed[route], id)
			}
		}
	}
	var told []sharedRecord
	for _, route := range a.config.Companies.Shared {
		ids := changed[route]
		if changed == nil {
			for _, x := range main.state.all(route) {
				ids = append(ids, num(x["id"]))
			}
			for _, x := range a.state.all(route) {
				if main.state.find(route, num(x["id"])) == nil {
					ids = append(ids, num(x["id"]))
				}
			}
		}
		slices.Sort(ids)
		for _, id := range ids {
			x := main.tellOf(route, id, main.state.find(route, id))
			x.into = main.state.into(route, id)
			told = append(told, x)
		}
	}
	revision, tops := main.state.Revision, map[string]int{}
	for _, route := range a.config.Companies.Shared {
		tops[route] = max(main.state.Sequences[route], main.state.last(route))
	}
	if route := cmp.Or(a.config.Companies.Rates, &Rates{}).Resource; !a.sameBooks() && (changed == nil || len(changed[route]) > 0) {
		rates = main.ratesFor(&main.state, a.config.AccountingCurrency, changed[route], changed == nil)
	}
	free()
	*read = true

	principal, origin := a.principal, a.origin
	a.principal, a.origin = "companies", "shared lists"
	a.first.taking = true
	defer func() { a.first.taking, a.principal, a.origin = false, principal, origin }()
	if a.version != 0 && version != a.state.Follows {
		if definitions, e = definitions.inBooks(a.config.AccountingCurrency); e != nil {
			return e
		}
		if definitions.digest() != a.snapshotModel().digest() {
			if _, e = a.publishPlan(definitions, a.version, "companies", "Follow the first company", true); e != nil {
				return fmt.Errorf("the definitions of the first company do not fit: %w", e)
			}
		}
	}
	key, hash := a.commandKey, a.commandHash
	a.commandKey, a.commandHash = "", ""
	defer func() { a.commandKey, a.commandHash = key, hash }()
	if a.db == nil && !own.same(a.state.custom()) {
		s := a.snapshotModel().withOwn(own)
		if !a.sameBooks() {
			// The fields are in the currency of the first company.
			s, e = definitions.inBooks(a.config.AccountingCurrency)
		}
		if e == nil {
			e = a.redefineFile(s, own, "Follow the first company")
		}
		if e != nil {
			return fmt.Errorf("the fields of the first company do not fit: %w", e)
		}
	}

	for _, x := range erased {
		if a.state.find(x.route, x.id) == nil {
			continue
		}
		if _, e = a.runCleanup(Row{"operation": "pseudonymize", "resource": x.route, "id": float64(x.id)}, a.now(), true); e != nil {
			return e
		}
	}
	if len(rates) > 0 {
		// New records need them, so they come first. One that does not fit is
		// tried again when the first company changes it.
		s := a.state.clone()
		if some, e := a.takeRates(&s, rates); e != nil {
			log.Printf("Company %s: exchange rates of the first company: %v", a.opt.Company, e)
		} else if some {
			if e = a.commit(s); e != nil {
				return e
			}
		}
	}
	start := func() State {
		s := a.state.clone()
		s.Taken, s.Follows = revision, version
		if s.Sequences == nil {
			s.Sequences = map[string]int{}
		}
		for route, top := range tops {
			s.Sequences[route] = max(s.Sequences[route], top)
		}
		return s
	}
	s := start()
	s.Behind = nil
	moved, e := a.takeOver(&s, told)
	if e == nil && !moved && len(erased) == 0 && len(a.state.Behind) == 0 && version == a.state.Follows {
		// The number is saved with the next change. Until then the same
		// records would only be compared again.
		a.first.seen.Store(int64(revision))
		a.state.Sequences = s.Sequences
		return nil
	}
	if e == nil {
		e = a.commit(s)
	}
	if e != nil {
		// One record that does not fit must not hold up the others.
		behind := map[string]string{}
		for _, one := range a.together(told) {
			s = start()
			s.Behind = maps.Clone(a.state.Behind)
			if _, e = a.takeOver(&s, one); e == nil {
				e = a.commit(s)
			}
			if e != nil {
				if errors.Is(e, conflict) {
					return e
				}
				behind[fmt.Sprintf("%s/%d", one[0].route, one[0].id)] = e.Error()
			}
		}
		s = start()
		s.Behind = behind
		if len(behind) == 0 {
			s.Behind = nil
		}
		if e = a.commit(s); e != nil {
			return e
		}
	}
	a.first.seen.Store(int64(revision))
	return nil
}

// together puts the lines of a record next to it, because neither fits without
// the other.
func (a *Engine) together(told []sharedRecord) [][]sharedRecord {
	var out [][]sharedRecord
	at := map[string]int{}
	for _, x := range told {
		key := fmt.Sprintf("%s/%d", x.route, x.id)
		if l, line := a.config.Lines[x.route]; line {
			parent := 0
			if x.values != nil {
				parent = num(x.values[a.resource(x.route).field(l.Link).Key])
			} else if old := a.state.find(x.route, x.id); old != nil {
				parent = num(old[a.resource(x.route).field(l.Link).Key])
			}
			key = fmt.Sprintf("%s/%d", l.Parent, parent)
		}
		if i, ok := at[key]; ok {
			out[i] = append(out[i], x)
			continue
		}
		at[key] = len(out)
		out = append(out, []sharedRecord{x})
	}
	return out
}

// takeOver writes what another company told into a transaction, and says
// whether anything differs.
func (a *Engine) takeOver(s *State, told []sharedRecord) (bool, error) {
	type step struct {
		r           Resource
		before, now Row
	}
	var steps []step
	var lost []sharedRecord
	moved := false
	for _, x := range told {
		r := a.resource(x.route)
		old := s.find(x.route, x.id)
		if a.follower() && !a.sameBooks() {
			var e error
			if x, e = a.inOwnBooks(s, x); e != nil {
				return moved, e
			}
		}
		if x.values == nil {
			if old != nil {
				lost = append(lost, x)
			}
			continue
		}
		if old != nil && !slices.ContainsFunc(a.common(r), func(f Field) bool { return old[f.Key] != x.values[f.Key] }) {
			continue
		}
		moved = true
		before := maps.Clone(old)
		row := s.edit(x.route, x.id)
		if row == nil {
			row = Row{"id": float64(x.id), "version": 1.0}
			maps.Copy(row, x.first)
			s.put(x.route, row)
		}
		for key, v := range x.values {
			if v == nil {
				delete(row, key)
			} else {
				row[key] = v
			}
		}
		steps = append(steps, step{*r, before, row})
	}
	for _, x := range lost {
		moved = true
		if x.into > 0 && s.find(x.route, x.into) != nil {
			if _, e := a.repoint(s, *a.resource(x.route), x.id, x.into, nil); e != nil {
				return moved, e
			}
			continue
		}
		a.filesUp(s, x.route, x.id)
		s.remove(x.route, x.id)
	}
	for _, x := range steps {
		if x.before != nil {
			if e := a.keepsCurrency(s, x.r, x.before, x.now); e != nil {
				return moved, e
			}
		}
		if _, e := a.calculate(s, x.r, x.now); e != nil {
			return moved, e
		}
		if e := a.settlesRate(s, x.r, x.before, x.now, ""); e != nil {
			return moved, e
		}
		a.touch(x.r, x.now)
		before := x.before
		if before == nil {
			before = Row{}
		}
		if e := a.carry(s, x.r, before, x.now); e != nil {
			return moved, e
		}
		if e := a.keepUp(s, x.r, before, x.now); e != nil {
			return moved, e
		}
		if x.before != nil && len(a.config.Traces) > 0 {
			if e := a.numbersItem(s, x.r, x.before, x.now); e != nil {
				return moved, e
			}
		}
	}
	return moved, nil
}

// passToFirst saves changes of shared lists in the first company, before they
// are saved here. When it refuses one, nothing is saved in either.
func (a *Engine) passToFirst(s *State) error {
	if !a.follower() || a.first.taking {
		return nil
	}
	var told []sharedRecord
	c := a.config.Companies
	for _, route := range c.Shared {
		r := a.resource(route)
		for _, id := range slices.Sorted(maps.Keys(s.touched[route])) {
			before, after := s.before(route, id), s.find(route, id)
			if before == nil && after == nil || before != nil && after != nil && !slices.ContainsFunc(a.common(r), func(f Field) bool { return before[f.Key] != after[f.Key] }) {
				continue
			}
			x := a.tellOf(route, id, after)
			x.into = s.into(route, id)
			if before != nil {
				x.first = nil
			}
			if !a.sameBooks() {
				var e error
				if x, e = a.inFirstBooks(s, x); e != nil {
					return e
				}
			}
			told = append(told, x)
		}
	}
	name := ""
	if len(s.touched[c.Resource]) > 0 {
		for _, x := range s.all(c.Resource) {
			name = argString(x, a.resource(c.Resource).field(c.Name).Key)
		}
	}
	if len(told) == 0 && name == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	main := a.opt.group.main
	done, e := main.commandDecision(ctx)
	if e != nil {
		return e
	}
	defer done()
	t := main.state.clone()
	for _, x := range told {
		// A new record has a number that is free in the first company as well.
		if x.first != nil && main.state.find(x.route, x.id) != nil {
			return conflict
		}
	}
	moved, e := main.takeOver(&t, told)
	if e != nil {
		return e
	}
	t.Companies = slices.Clone(t.Companies)
	for i, x := range t.Companies {
		if x.Word == a.opt.Company && name != "" && x.Name != name {
			t.Companies[i].Name = name
			moved = true
		}
	}
	if !moved {
		return nil
	}
	main.principal, main.origin = a.principal, a.opt.Company+": "+a.origin
	// The rules of the first company know who asks as well.
	main.caller, main.itself = a.caller, a.unattended()
	main.byPerson = !main.itself
	defer func() { main.caller, main.itself, main.byPerson = Identity{}, false, false }()
	t.unruled = t.unruled || s.unruled || s.pendingCleanup != nil
	return main.commit(t)
}

// addCompany makes a new company with a copy of the shared lists. The caller
// may write in the first one. Its books can be in another currency, of which one
// unit is worth so much in the first company.
func (a *Engine) addCompany(name, word, books string, worth float64) (string, error) {
	c := a.config.Companies
	if c == nil || a.group == nil {
		return "", missing
	}
	name = strings.Join(strings.Fields(name), " ")
	if f := a.resource(c.Resource).field(c.Name); name == "" || !f.check(name) {
		return "", fmt.Errorf("enter the name of the company")
	}
	if name == a.nameOfCompany() || slices.ContainsFunc(a.state.Companies, func(x Company) bool { return strings.EqualFold(x.Name, name) }) {
		return "", fmt.Errorf("there is a company called %s already", name)
	}
	if word == "" {
		word = wordOf(name)
	}
	if !a.freeWord(word) || len(word) > 24 {
		return "", fmt.Errorf("choose another word for the address. It has small letters, digits and hyphens, and is not the name of a page")
	}
	if slices.ContainsFunc(a.state.Companies, func(x Company) bool { return storeName("", x.Word) == storeName("", word) }) {
		return "", fmt.Errorf("another company has %s in its address already", word)
	}
	if len(a.state.Companies) >= mostCompanies {
		return "", fmt.Errorf("a workspace has room for %d companies", mostCompanies)
	}
	seed := map[string]json.RawMessage{}
	if c.Start != "" {
		if e := load(filepath.Join(a.opt.Dir, c.Start), &seed); e != nil {
			return "", e
		}
	}
	s := a.state.clone()
	if books == a.config.AccountingCurrency {
		books = ""
	}
	var other *Engine
	if books != "" {
		rates, e := a.newBooks(&s, books, worth)
		if e != nil {
			return "", e
		}
		definitions, e := a.snapshotModel().inBooks(books)
		if e != nil {
			return "", e
		}
		o := a.opt
		o.Company, o.group, o.home = word, a.group, a.config.AccountingCurrency
		other = &Engine{config: definitions.Config, model: definitions.Model, opt: o}
		if e = other.checkModel(); e != nil {
			return "", fmt.Errorf("the books cannot be in %s: %w", books, e)
		}
		r := other.resource(c.Rates.Resource)
		if _, given := seed[r.Alias]; given {
			return "", fmt.Errorf("%s has %s, which come from the first company", c.Start, r.Route)
		}
		seed[r.Alias] = encode(rates)
		other.state = State{Rows: map[string][]Row{r.Route: rates}}
		other.state.ready()
	}
	for _, route := range c.Shared {
		if other != nil && !other.isShared(route) {
			continue
		}
		r := a.resource(route)
		if _, given := seed[r.Alias]; given {
			return "", fmt.Errorf("%s has %s, which come from the first company", c.Start, route)
		}
		rows := []Row{}
		for _, x := range a.state.all(route) {
			told := a.tellOf(route, num(x["id"]), x)
			if other != nil {
				var e error
				if told, e = other.inOwnBooks(&other.state, told); e != nil {
					return "", e
				}
			}
			row := Row{"id": x["id"], "version": 1.0}
			for _, part := range []Row{told.first, told.values} {
				for key, v := range part {
					if v != nil {
						row[key] = v
					}
				}
			}
			rows = append(rows, row)
		}
		seed[r.Alias] = encode(rows)
	}
	r := a.resource(c.Resource)
	about := Row{"id": 1.0, "version": 1.0}
	if raw, given := seed[r.Alias]; given {
		var rows []Row
		if json.Unmarshal(raw, &rows) != nil || len(rows) != 1 {
			return "", fmt.Errorf("%s describes one company", c.Start)
		}
		about = rows[0]
	}
	about[r.field(c.Name).Key] = name
	seed[r.Alias] = encode([]Row{about})

	o, e := a.optionsFor(word, books)
	if e != nil {
		return "", e
	}
	o.own = a.snapshotModel().own()
	o.seed, o.first = seed, &State{Taken: a.state.Revision, Follows: a.version}
	o.InitDatabase = o.DatabaseURL != ""
	if !o.InitDatabase {
		if _, e = os.Stat(o.File); e == nil {
			return "", fmt.Errorf("%s exists already. Move it away first", o.File)
		}
	}
	m, e := Open(o)
	if e != nil {
		return "", fmt.Errorf("the company could not be set up: %w", e)
	}
	if o.File != "" && !o.InitDatabase {
		if e = m.saveFile(m.state); e != nil {
			m.Close()
			return "", e
		}
	}
	// Without a file or a database it only lives in this process.
	kept := o.File == "" && !o.InitDatabase
	if !kept {
		m.Close()
	}
	s.Companies = append(slices.Clone(s.Companies), Company{word, name, a.now().Format(time.RFC3339), books})
	if e = a.commit(s); e != nil {
		return "", e
	}
	a.group.know(s.Companies)
	a.group.mu.Lock()
	delete(a.group.retry, word)
	delete(a.group.unopened, word)
	if kept {
		a.group.members[word], a.group.doors[word] = m, m.Handler()
	}
	a.group.mu.Unlock()
	return word, nil
}

// works tells whether somebody may open this company. Nobody has to be allowed
// into the first one while it is the only one.
func (a *Engine) works(id Identity) bool {
	if a.config.Companies == nil || a.opt.Company == "" && len(a.state.Companies) == 0 || id.Role == "admin" {
		return true
	}
	return id.worksIn(a.opt.Company)
}

// worksIn takes a word, or nothing for the first company. Without a list,
// somebody works in the first company only.
func (id Identity) worksIn(word string) bool {
	if id.Role == "admin" {
		return true
	}
	if len(id.Companies) == 0 {
		return word == "" && id.Role != ""
	}
	return slices.Contains(id.Companies, cmpOr(word, "first"))
}

// branch is a company as a page shows it.
type branch struct {
	Word, Name, Address string
	Here                bool
	// Books is the currency of its books.
	Books string `json:",omitempty"`
}

// places lists the companies somebody may open, when there are several. The
// caller holds this company.
func (a *Engine) places(id Identity) []branch {
	root := a.main()
	if root.config.Companies == nil || root.group == nil && !root.follower() {
		return nil
	}
	list, first := root.state.Companies, ""
	prefix, home := root.opt.AppPrefix, root.config.AccountingCurrency
	if root.follower() {
		home = root.opt.home
		if names := root.first.names.Load(); names != nil {
			list, first = *names, *root.first.name.Load()
		}
		prefix = root.opt.group.main.opt.AppPrefix
	} else {
		first = root.nameOfCompany()
	}
	if len(list) == 0 {
		return nil
	}
	cmp.Or(root.opt.group, root.group).know(list)
	var out []branch
	for _, c := range append([]Company{{Name: first}}, list...) {
		if id.worksIn(c.Word) {
			out = append(out, branch{cmpOr(c.Word, "first"), c.Name, "/" + cmpOr(c.Word, prefix) + "/", c.Word == root.opt.Company, cmp.Or(c.Books, home)})
		}
	}
	return out
}

// noEntry answers somebody who does not work in this company. Whoever works in
// another one goes there from the start page.
func (a *Engine) noEntry(w http.ResponseWriter, r *http.Request, id Identity, home bool) {
	if list := a.places(id); home && len(list) > 0 {
		http.Redirect(w, r, list[0].Address, http.StatusSeeOther)
		return
	}
	http.Error(w, "You do not work in this company. An administrator can change that.", http.StatusForbidden)
}

// late lists the records of the first company that do not fit here, with the
// reason.
func (a *Engine) late() []Row {
	a = a.main()
	var out []Row
	for _, key := range slices.Sorted(maps.Keys(a.state.Behind)) {
		route, id := splitRecord(key)
		row := Row{"resource": route, "id": id, "title": "", "href": a.recordPath(route, id), "why": a.state.Behind[key]}
		if r := a.resource(route); r != nil {
			if x := a.state.find(route, id); x != nil {
				row["title"] = a.recordTitle(*r, x)
			}
		}
		out = append(out, row)
	}
	return out
}

// companiesHTTP lists the companies and adds one.
func (a *Engine) companiesHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if r.URL.Path != "/api/companies" || a.config.Companies == nil {
		return false
	}
	switch {
	case !editor || a.policy != nil:
		result(w, nil, forbidden)
	case r.Method == "GET":
		out := Row{"companies": append([]branch{}, a.places(a.actor)...)}
		if late := a.main().late(); len(late) > 0 {
			out["behind"] = late
		}
		reply(w, out)
	case r.Method != "POST":
		w.WriteHeader(http.StatusMethodNotAllowed)
	case a.main().group == nil:
		result(w, nil, fmt.Errorf("add a company from the first one"))
	default:
		var in Row
		var e error
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			in, e = parse(r)
		} else if form, ok := formOf(w, r); ok {
			in = Row{"name": form.Get("name"), "word": form.Get("word"), "currency": form.Get("currency")}
			// The page asks for a rate next to the currency, and it may be empty.
			if text := strings.TrimSpace(form.Get("rate")); text != "" {
				n, bad := strconv.ParseFloat(text, 64)
				if bad != nil || n <= 0 {
					e = fmt.Errorf("write the rate as a number, such as 1.08")
				}
				in["rate"] = n
			}
		} else {
			return true
		}
		word := ""
		if e == nil {
			worth, _ := in["rate"].(float64)
			word, e = a.main().addCompany(argString(in, "name"), argString(in, "word"), argString(in, "currency"), worth)
		}
		if e == nil && strings.Contains(r.Header.Get("Accept"), "text/html") {
			http.Redirect(w, r, "/"+word+"/"+a.config.Companies.Resource, http.StatusSeeOther)
			return true
		}
		result(w, Row{"word": word, "address": "/" + word + "/"}, e)
	}
	return true
}

// allTogether holds every company for a page that reads several of them. They
// are taken in the order in which a company that writes takes them: itself, and
// then the first one.
func (a *Engine) allTogether(alone bool) (func(), error) {
	g := a.opt.group
	if g == nil {
		g = a.group
	}
	// A company that was added a moment ago may not be open yet. One that does
	// not open is missed by the page, which says so.
	if fresh, e := g.listed(); e == nil {
		for _, c := range fresh {
			if _, _, e = g.member(c.Word); e != nil {
				log.Printf("Company %s did not open: %v", c.Word, e)
			}
		}
	}
	g.mu.Lock()
	words := slices.Sorted(maps.Keys(g.members))
	list := make([]*Engine, 0, len(words)+1)
	for _, word := range words {
		list = append(list, g.members[word])
	}
	g.mu.Unlock()
	var held []func()
	free := func() {
		for _, f := range slices.Backward(held) {
			f()
		}
	}
	a.letSaveGoFirst()
	for _, m := range append(list, g.main) {
		f, e := m.look(!alone || m != a)
		if e != nil {
			free()
			return nil, e
		}
		held = append(held, f)
	}
	return free, nil
}

// readsTogether tells whether a page reads several companies.
func (a *Engine) readsTogether(path string) bool {
	c := a.announced.Load().Companies
	return c != nil && (a.group != nil || a.follower()) && slices.Contains(c.Together, path)
}

// reportOf is a report of one of the companies.
type reportOf struct {
	branch
	Report Row
	// Rate is what one unit of its currency is worth at the end of the period,
	// when its figures are translated.
	Rate float64
	// Owned is the percentage that belongs to the group at the end of the period.
	Owned float64
	in    map[string]*translator
}

// reportsOf is the same report of several companies.
type reportsOf []reportOf

// nets are the balances of some groups in each company and in all.
type nets struct {
	Each []float64
	Sum  float64
	Any  bool
}

// wanted reads groups as the text of their ids.
func wanted(groups []any) map[string]bool {
	want := map[string]bool{}
	for _, group := range groups {
		if _, lazy := group.(*list); !lazy {
			if _, rows := group.([]Row); !rows {
				want[plain(group)] = true
				continue
			}
		}
		for _, x := range rowsOf(group) {
			for key, v := range x {
				if len(key) == 6 && strings.HasSuffix(key, "_id") {
					want[plain(v)] = true
				}
			}
		}
	}
	return want
}

// Nets adds up what a collection says about some groups, such as an account or
// every record of a list.
func (l reportsOf) Nets(collection string, groups ...any) (nets, error) {
	want := wanted(groups)
	var out nets
	all := new(big.Rat)
	for _, x := range l {
		sets, _ := x.Report["collections"].(map[string]*collectionResult)
		c := sets[collection]
		if c == nil {
			return out, fmt.Errorf("the report has no collection %q", collection)
		}
		sum := new(big.Rat)
		for _, b := range c.Balances {
			if want[b.Value] {
				n, _ := new(big.Rat).SetString(b.Net.String())
				sum.Add(sum, n)
				out.Any = out.Any || n.Sign() != 0
			}
		}
		all.Add(all, sum)
		f, _ := sum.Float64()
		out.Each = append(out.Each, f)
	}
	out.Sum, _ = all.Float64()
	return out, nil
}

// Translated is the difference that comes from translating each company, as
// debits less credits. It is what a collection of balances lacks to add up to
// nothing.
func (l reportsOf) Translated(collection string) (nets, error) {
	var every []any
	seen := map[string]bool{}
	for _, x := range l {
		sets, _ := x.Report["collections"].(map[string]*collectionResult)
		if c := sets[collection]; c != nil {
			for _, b := range c.Balances {
				if !seen[b.Value] {
					seen[b.Value] = true
					every = append(every, b.Value)
				}
			}
		}
	}
	out, e := l.Nets(collection, every...)
	out.Any, out.Sum = false, tidy(-out.Sum)
	for i, x := range l {
		out.Each[i] = tidy(-out.Each[i])
		out.Any = out.Any || x.Rate != 0
	}
	return out, e
}

// Others is the part of some balances that belongs to other owners than the
// group.
func (l reportsOf) Others(of nets) nets {
	out := nets{Each: slices.Clone(of.Each)}
	all := 0.0
	for i := range min(len(out.Each), len(l)) {
		out.Each[i] = math.Round(out.Each[i]*(100-l[i].Owned))/100 + 0
		all += out.Each[i]
		out.Any = out.Any || l[i].Owned < 100
	}
	out.Sum = tidy(all)
	return out
}

// Plus adds up two rows of balances.
func (n nets) Plus(o nets) nets {
	out := nets{Each: slices.Clone(n.Each), Sum: tidy(n.Sum + o.Sum), Any: n.Any || o.Any}
	for i := range min(len(out.Each), len(o.Each)) {
		out.Each[i] = tidy(out.Each[i] + o.Each[i])
	}
	return out
}

// across runs a report in every company that the viewer may open.
func (v *view) across(name, period string) (reportsOf, error) {
	root := v.a.main()
	if !root.readsTogether(v.path) {
		return nil, fmt.Errorf("name this page in Companies.Together")
	}
	g := cmp.Or(root.opt.group, root.group)
	list := v.a.places(v.a.actor)
	if list == nil {
		list = []branch{{"first", root.nameOfCompany(), "/" + root.opt.AppPrefix + "/", true, root.config.AccountingCurrency}}
	}
	var out reportsOf
	for _, p := range list {
		m := g.main
		if p.Word != "first" {
			g.mu.Lock()
			m = g.members[p.Word]
			g.mu.Unlock()
		}
		if m == nil {
			return nil, fmt.Errorf("%s cannot be opened now", p.Name)
		}
		b := m.as(v.a.actor)
		x, e := b.runReport(name, period, b.policy == nil)
		if e != nil {
			return nil, e
		}
		until, _ := x["until"].(string)
		one := reportOf{branch: p, Report: x, Owned: g.main.owned(p.Word, until)}
		if e = m.inOneCurrency(root, name, period, &one); e != nil {
			return nil, e
		}
		out = append(out, one)
	}
	return out, nil
}
