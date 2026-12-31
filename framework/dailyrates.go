package binnenkern

import (
	"cmp"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DailyRates fills a list of exchange rates by itself with the reference rates
// of the European Central Bank. Nothing is read until somebody turns it on and
// chooses the currencies.
//
// The bank publishes in the afternoon of a working day. Those rates count from
// the next day, so that a day never gets another rate halfway. A rate that is
// in the list already stays as it is, whoever wrote it.
type DailyRates struct {
	// Resource is the list, with a currency, the first day a rate counts and
	// what one unit is worth in the currency of the books.
	Resource, Currency, From, Worth string
	// Given is the day on which the bank published a rate. It is empty on a rate
	// of a person, also when that person changed one of the bank.
	Given string
	// Note tells how a rate follows from what the bank published.
	Note string `json:"Note,omitempty"`
	// Roles may turn it on and off. An administrator always can.
	Roles []string `json:"Roles,omitempty"`
	// Page shows whether they arrive, such as rates. The inbox leads there.
	Page string `json:"Page,omitempty"`
	// Lock names the one under Locks that closes the books. Days that are closed
	// in one of the companies get no rate afterwards.
	Lock     string `json:"Lock,omitempty"`
	Settings DailyRateSettings
}

// DailyRateSettings names the one record that says what arrives by itself.
type DailyRateSettings struct {
	Resource string
	// On turns it on, Currencies holds the codes with a comma in between, and
	// New those for which nothing was read yet.
	On, Currencies, New string
	// Day is the last day that was read, Checked when that was, and Problem what
	// a person has to look at.
	Day, Checked, Problem string
	// Skipped holds the rates that were left out because the books are closed.
	Skipped string `json:"Skipped,omitempty"`
	// Person turned it on.
	Person string
}

const (
	// What can be wrong. Those with currencies name each with the first day
	// that has no rate because of it, such as ?leapt TRY20260620.
	ratesAway     = "?away"
	ratesWrong    = "?wrong"
	ratesOld      = "?old"
	ratesBooks    = "?books"
	ratesNone     = "?missing"
	ratesLeapt    = "?leapt"
	mostBehind    = 4 // working days, which is more than the holidays in a row
	ratesLogin    = "european-central-bank"
	ratesHome     = "https://www.ecb.europa.eu/stats/eurofxref/"
	ratesDaily    = "eurofxref-daily.xml"
	ratesRecent   = "eurofxref-hist-90d.xml"
	mostRatesRaw  = 4 << 20
	ratesAgain    = time.Hour
	ratesOut      = 16*time.Hour + 5*time.Minute // when the bank is ready
	ratesNoMore   = 22 * time.Hour               // after this a day without rates was a holiday
	ratesPatience = 24 * time.Hour               // before an outage needs a person
	ratesKnownFor = 30                           // days in which a rate says what the next can be
)

var (
	// ratesZone is where the bank is.
	ratesZone = sync.OnceValue(func() *time.Location {
		if at, e := time.LoadLocation("Europe/Berlin"); e == nil {
			return at
		}
		return time.FixedZone("CET", 3600)
	})
	ratesGiven = regexp.MustCompile(`^[0-9]{1,9}(\.[0-9]{1,9})?$`)
	// ratesLeap is how much a rate can move before a person has to look.
	ratesLeap = big.NewRat(6, 5)
)

func (d *DailyRates) resources() []string {
	if d == nil {
		return nil
	}
	return []string{d.Settings.Resource}
}

func (a *Engine) checkDailyRates() error {
	d := a.config.DailyRates
	if d == nil {
		return nil
	}
	bad := func(why string, with ...any) error { return fmt.Errorf("DailyRates: "+why, with...) }
	if a.config.IdentityResource == "" || !isMoney(a.config.AccountingCurrency) {
		return bad("needs people and the AccountingCurrency")
	}
	r := a.resource(d.Resource)
	if r == nil || a.isLine(d.Resource) || len(a.linesOf(d.Resource)) > 0 {
		return bad("Resource names a list without lines")
	}
	for _, k := range []struct {
		name, kind        string
		optional, derived bool
	}{{d.Currency, "string", false, false}, {d.From, "date", false, false}, {d.Worth, "number", false, false}, {d.Given, "date", true, true}, {d.Note, "string", true, false}} {
		if k.name == "" && k.name == d.Note {
			continue
		}
		f := r.fieldOrNil(k.name)
		if f == nil || f.Type != k.kind || f.Optional != k.optional || f.Derived != k.derived || f.Formula != "" || f.Ref != "" || f.Unit != "" || f.protected() {
			return bad("%q is not a field of %s that suits", k.name, d.Resource)
		}
	}
	if code := r.field(d.Currency); !code.isCode() || slices.Contains(code.Enum, a.config.AccountingCurrency) {
		return bad("%s is a choice of the currencies other than that of the books", d.Currency)
	}
	if from := r.field(d.From); !slices.Equal(from.Within, []string{d.Currency}) {
		return bad("%s is unique within %s, so that a day has one rate", d.From, d.Currency)
	}
	if c := a.config.Companies; c != nil && c.Rates != nil && (c.Rates.Resource != d.Resource || c.Rates.Currency != d.Currency || c.Rates.From != d.From || c.Rates.Worth != d.Worth) {
		return bad("uses the same list and fields as Companies.Rates")
	}
	for _, name := range r.required() {
		if !slices.Contains([]string{d.Currency, d.From, d.Worth}, name) {
			return bad("nobody fills in %s", name)
		}
	}
	for _, role := range d.Roles {
		if _, ok := a.config.Policies[role]; !ok {
			return bad("names unknown role %s", role)
		}
	}
	if d.Page != "" && !ident.MatchString(d.Page) {
		return bad("names a page, such as rates")
	}
	if _, ok := a.config.Locks[d.Lock]; d.Lock != "" && !ok {
		return bad("names unknown lock %s", d.Lock)
	}
	if (d.Lock == "") != (d.Settings.Skipped == "") {
		return bad("needs Lock and Settings.Skipped together")
	}
	s := d.Settings
	if !slices.Contains(a.config.Singles, s.Resource) {
		return bad("%s has one record, so name it under Singles", s.Resource)
	}
	wanted := []wantedField{
		{s.On, "boolean", "", false, false, ""}, {s.Currencies, "string", "", false, true, ""}, {s.New, "string", "", false, true, ""},
		{s.Day, "date", "", false, true, ""}, {s.Checked, "string", "", false, true, ""}, {s.Problem, "string", "", false, true, ""},
		{s.Person, "integer", a.config.IdentityResource, false, true, ""},
	}
	if s.Skipped != "" {
		wanted = append(wanted, wantedField{s.Skipped, "string", "", false, true, ""})
	}
	if e := a.checkFields("the settings of daily rates", s.Resource, wanted); e != nil {
		return e
	}
	if s.Skipped != "" && a.resource(s.Resource).field(s.Skipped).Limit > 0 {
		return bad("%s has no Limit, because the list can be long", s.Skipped)
	}
	most, codes := a.resource(s.Resource).field(s.Problem).Limit, r.field(d.Currency).Enum
	if most > 0 && most < 50+12*len(codes) {
		return bad("%s has room for %d characters, and needs %d for %d currencies", s.Problem, most, 50+12*len(codes), len(codes))
	}
	return nil
}

// required lists the fields that a new record needs from somebody.
func (r *Resource) required() (out []string) {
	for _, f := range r.Fields {
		if !f.Managed && !f.Optional && !f.Derived && f.Formula == "" && f.Default == nil && f.Name != r.prefix()+"_id" && f.Name != r.prefix()+"_version" {
			out = append(out, f.Name)
		}
	}
	return out
}

// dailyRates reads and writes the settings. The first company reads the bank,
// and tells the others.
type dailyRates struct {
	*DailyRates
	full                                        *Engine
	list, r                                     *Resource
	currency, from, worth, given                string
	on, codes, fresh, day, checked, problem, by string
	skipped                                     string // empty without a lock
}

func (a *Engine) dailyRates() *dailyRates {
	d := a.config.DailyRates
	if d == nil || a.main().follower() {
		return nil
	}
	full := a.writer()
	list, r := full.resource(d.Resource), full.resource(d.Settings.Resource)
	k := func(name string) string { return r.field(name).Key }
	s := d.Settings
	out := &dailyRates{DailyRates: d, full: full, list: list, r: r,
		currency: list.field(d.Currency).Key, from: list.field(d.From).Key, worth: list.field(d.Worth).Key, given: list.field(d.Given).Key,
		on: k(s.On), codes: k(s.Currencies), fresh: k(s.New), day: k(s.Day), checked: k(s.Checked), problem: k(s.Problem), by: k(s.Person)}
	if s.Skipped != "" {
		out.skipped = k(s.Skipped)
	}
	return out
}

func (d *dailyRates) setting(s *State) Row {
	if list := s.all(d.r.Route); len(list) > 0 {
		return list[0]
	}
	return nil
}

// keep saves the settings, the first time as a new record.
func (d *dailyRates) keep(s *State, in Row) error {
	x := d.setting(s)
	id := 0
	if x != nil {
		id = num(x["id"])
		in[d.r.prefix()+"_version"] = x["version"]
	}
	_, e := d.full.applyOperation(s, *d.r, id, in, false, keptAction)
	return e
}

func codesIn(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' })
}

// orNone is a text for an optional field.
func orNone(text string) any {
	if text == "" {
		return nil
	}
	return text
}

func (a *Engine) mayDailyRates() bool {
	return a.actor.User > 0 && (a.policy == nil || slices.Contains(a.config.DailyRates.Roles, a.actor.Role))
}

// showDailyRates is what a page shows about them.
func (a *Engine) showDailyRates() (Row, error) {
	d := a.dailyRates()
	if d == nil || a.resource(d.Resource) == nil {
		return Row{"can": false}, nil
	}
	main := a.main()
	x := d.setting(&main.state)
	on := x != nil && x[d.on] == true
	chosen := codesIn(argString(x, d.codes))
	known := map[string]bool{}
	if !on {
		// Who turns it on finds the currencies they use chosen already.
		for _, y := range main.state.all(d.Resource) {
			known[argString(y, d.currency)] = true
		}
	}
	list := []Row{}
	for _, code := range d.list.field(d.Currency).Enum {
		list = append(list, Row{"code": code, "on": slices.Contains(chosen, code), "known": known[code], "given": code == "EUR" || slices.Contains(ratesCodes, code)})
	}
	problem, checked, skipped := d.open(x), argString(x, d.checked), []Row{}
	reading := on && argString(x, d.fresh) != "" && problem == ""
	if !a.mayDailyRates() {
		// Whoever cannot do anything about it need not worry about it.
		problem, checked = "", ""
	} else if on {
		for _, one := range d.left(&main.state, x) {
			skipped = append(skipped, Row{"currency": one.code, "from": one.from, "worth": one.worth})
		}
	}
	out := Row{"can": true, "may": a.mayDailyRates(), "on": on, "held": main.opt.HoldSchedules, "currencies": list, "chosen": chosen, "books": a.config.AccountingCurrency,
		"offered": a.config.AccountingCurrency == "EUR" || slices.Contains(ratesCodes, a.config.AccountingCurrency),
		"day":     argString(x, d.day), "checked": checked, "problem": a.dailyProblem(problem), "reading": reading, "skipped": skipped}
	return out, nil
}

// ratesToSee puts a problem in the inbox of whoever can turn the rates on.
func (a *Engine) ratesToSee() []Row {
	d := a.dailyRates()
	if d == nil || d.Page == "" || a.resource(d.Resource) == nil || !a.mayDailyRates() {
		return nil
	}
	x := d.setting(&a.main().state)
	problem := d.open(x)
	if problem == "" || x[d.on] != true {
		return nil
	}
	// Another problem is another item, also for whoever put the last one off.
	return []Row{{"key": "rates/" + tokenHash(problem)[:12], "resource": d.Resource, "id": 0, "title": a.say("Exchange rates that arrive by themselves"), "number": "", "detail": a.dailyProblem(problem), "value": "", "due": "", "href": "/" + d.Page, "actions": []Row{}}}
}

// ratesCodes are the currencies that the bank published when this was written.
// They only help to choose. What counts is what it publishes on a day.
var ratesCodes = []string{"USD", "JPY", "CZK", "DKK", "GBP", "HUF", "PLN", "RON", "SEK", "CHF", "ISK", "NOK", "TRY", "AUD", "BRL", "CAD", "CNY", "HKD", "IDR", "ILS", "INR", "KRW", "MXN", "MYR", "NZD", "PHP", "SGD", "THB", "ZAR"}

// setDailyRates turns the rates on or off, or asks to read them now.
func (a *Engine) setDailyRates(do string, codes []string) (Row, error) {
	d := a.dailyRates()
	if d == nil {
		return nil, missing
	}
	if !a.mayDailyRates() || a.resource(d.Resource) == nil {
		return nil, forbidden
	}
	main := a.main()
	s := main.state.clone()
	x := d.setting(&s)
	was := x != nil && x[d.on] == true
	c := d.Settings
	in := Row{}
	switch do {
	case "on":
		slices.Sort(codes)
		codes = slices.Compact(codes)
		if len(codes) == 0 {
			return nil, refuse("Choose at least one currency.")
		}
		for _, code := range codes {
			if !slices.Contains(d.list.field(d.Currency).Enum, code) {
				return nil, refuse("Choose the currencies from the list.")
			}
		}
		fresh := codes
		if was {
			// A currency that was there goes on where it was.
			had, still := codesIn(argString(x, d.codes)), codesIn(argString(x, d.fresh))
			fresh = slices.DeleteFunc(slices.Clone(codes), func(code string) bool { return slices.Contains(had, code) && !slices.Contains(still, code) })
			if slices.Equal(had, codes) {
				return a.showDailyRates()
			}
		} else {
			// The days in between are not made up for.
			in[c.Day], in[c.Checked], in[c.Problem] = nil, nil, nil
		}
		in[c.On], in[c.Currencies], in[c.New], in[c.Person] = true, strings.Join(codes, ","), orNone(strings.Join(fresh, ",")), float64(a.actor.User)
	case "off":
		if !was {
			return a.showDailyRates()
		}
		in[c.On], in[c.New], in[c.Problem] = false, nil, nil
		if d.skipped != "" {
			in[c.Skipped] = nil
		}
	case "leave":
		if d.skipped == "" || argString(x, d.skipped) == "" {
			return a.showDailyRates()
		}
		if e := d.keep(&s, Row{c.Skipped: nil}); e != nil {
			return nil, e
		}
		if e := main.commit(s); e != nil {
			return nil, e
		}
		return a.showDailyRates()
	case "read":
		if !was {
			return nil, refuse("Turn the daily rates on first.")
		}
		main.ratesRead.wake()
		return a.showDailyRates()
	default:
		return nil, badRequest("choose on, off, read or leave")
	}
	if e := d.keep(&s, in); e != nil {
		return nil, e
	}
	if e := main.commit(s); e != nil {
		return nil, e
	}
	main.ratesRead.wake()
	return a.showDailyRates()
}

func (a *Engine) dailyRatesHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if r.URL.Path != "/api/daily-rates" || a.config.DailyRates == nil || !editor && a.policy == nil {
		return false
	}
	switch r.Method {
	case "GET":
		x, e := a.showDailyRates()
		result(w, x, e)
	case "POST":
		var in struct {
			Do         string   `json:"do"`
			Currencies []string `json:"currencies"`
		}
		form := !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json")
		if form {
			if r.ParseForm() != nil {
				http.Error(w, "Invalid form", 400)
				return true
			}
			in.Do, in.Currencies = r.PostForm.Get("do"), r.PostForm["currency"]
		} else if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in) != nil {
			http.Error(w, "expected one JSON object", 400)
			return true
		}
		x, e := a.setDailyRates(in.Do, in.Currencies)
		if e == nil && form && r.Header.Get("Accept") != "application/json" {
			http.Redirect(w, r, a.formReturn(r), 303)
			return true
		}
		result(w, x, e)
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(405)
	}
	return true
}

// ownRate makes a rate of the bank one of the person who changes it.
func (a *Engine) ownRate(r Resource, before, x, input Row, create bool) {
	if create {
		return
	}
	theirs := func(first string, more ...string) bool {
		return slices.ContainsFunc(append(more, first), func(name string) bool { k := r.field(name).Key; return x[k] != before[k] })
	}
	if c := a.config.Companies; c != nil && c.Rates != nil && c.Rates.Resource == r.Route {
		// What the first company tells names its source. A person cannot.
		if source := r.field(c.Rates.Source); source != nil && x[source.Key] != nil && input[source.Name] == nil && theirs(c.Rates.Currency, c.Rates.From, c.Rates.Worth) {
			delete(x, source.Key)
		}
	}
	d := a.config.DailyRates
	if d == nil || r.Route != d.Resource || r.field(d.Given) == nil || x[r.field(d.Given).Key] == nil || !theirs(d.Currency, d.From, d.Worth) {
		return
	}
	if given := r.field(d.Given).Key; x[given] != before[given] {
		return // The bank itself, which was late with this day.
	}
	delete(x, r.field(d.Given).Key)
	if d.Note != "" {
		if key := r.field(d.Note).Key; x[key] == before[key] {
			delete(x, key)
		}
	}
}

// The worker.

// ratesReader remembers when the bank is asked again.
type ratesReader struct {
	mu   sync.Mutex
	next time.Time
	// read is when the bank was last asked, so that a person who keeps asking
	// does not reach it more than once a minute.
	read time.Time
	kick chan struct{}
	stop context.CancelFunc
	done chan struct{}
}

func (r *ratesReader) wake() {
	select {
	case r.kick <- struct{}{}:
	default:
	}
}
func (r *ratesReader) close() {
	if r.stop != nil {
		r.stop()
		<-r.done
		r.stop = nil
	}
}

func (a *Engine) startDailyRates() {
	if a.config.DailyRates == nil || a.follower() || a.opt.ReadAPI || a.opt.HoldSchedules {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &a.ratesRead
	r.kick, r.stop, r.done = make(chan struct{}, 1), cancel, make(chan struct{})
	go func() {
		defer close(r.done)
		wait := time.NewTimer(3 * time.Second)
		defer wait.Stop()
		for {
			asked := false
			select {
			case <-ctx.Done():
				return
			case <-wait.C:
			case <-r.kick:
				asked = true
			}
			steady(func() error { return a.readDailyRates(ctx, asked) })
			wait.Reset(time.Minute)
		}
	}()
}

func working(day time.Time) bool {
	return day.Weekday() != time.Saturday && day.Weekday() != time.Sunday
}

// ratesExpected is the last day for which the bank must have been ready, not
// counting holidays, and the hour of the day it is there.
func ratesExpected(now time.Time) (day string, late bool) {
	here := now.In(ratesZone())
	at := time.Date(here.Year(), here.Month(), here.Day(), 0, 0, 0, 0, time.UTC)
	clock := time.Duration(here.Hour())*time.Hour + time.Duration(here.Minute())*time.Minute
	if !working(at) || clock < ratesOut {
		for at = at.AddDate(0, 0, -1); !working(at); at = at.AddDate(0, 0, -1) {
		}
		return dayText(at), true
	}
	return dayText(at), clock >= ratesNoMore
}

// ratesReady is the moment at which the rates of a day were due.
func ratesReady(day string) time.Time {
	at, _ := dated(day)
	return time.Date(at.Year(), at.Month(), at.Day(), 0, int(ratesOut/time.Minute), 0, 0, ratesZone())
}

// ratesMissed is the first working day after one that was read.
func ratesMissed(day string) string {
	at, ok := dated(day)
	if !ok {
		return ""
	}
	for at = at.AddDate(0, 0, 1); !working(at); at = at.AddDate(0, 0, 1) {
	}
	return dayText(at)
}

// dailyDue tells whether there can be news, and in which of the two files.
func dailyDue(now time.Time, day, checked string, fresh bool) (file string) {
	expected, over := ratesExpected(now)
	if fresh || day == "" {
		return ratesRecent
	}
	if day >= expected {
		return ""
	}
	if at, e := time.Parse(time.RFC3339, checked); e == nil && over {
		// It was asked after the last hour of that day, so that was a holiday.
		last, _ := dated(expected)
		if !at.Before(time.Date(last.Year(), last.Month(), last.Day(), int(ratesNoMore/time.Hour), 0, 0, 0, ratesZone())) {
			return ""
		}
	}
	if ratesMissed(day) < expected {
		return ratesRecent
	}
	return ratesDaily
}

// readDailyRates asks the bank when there can be news. It holds no lock while
// it waits. A person who asks does not wait for the next hour.
func (a *Engine) readDailyRates(ctx context.Context, asked bool) error {
	r := &a.ratesRead
	r.mu.Lock()
	defer r.mu.Unlock()
	release, e := a.acquire(true)
	if e != nil {
		return e
	}
	now, file, last, today := a.now(), "", "", ""
	func() {
		defer release()
		today = a.day(0)
		d := a.dailyRates()
		if d == nil {
			return
		}
		if x := d.setting(&a.state); x != nil && x[d.on] == true {
			last = argString(x, d.day)
			if file = dailyDue(now, last, argString(x, d.checked), argString(x, d.fresh) != ""); file == "" && asked {
				file = ratesDaily
			}
		}
	}()
	if soon := r.read.Add(time.Minute); asked && soon.Before(r.next) {
		r.next = soon
	}
	if file == "" || now.Before(r.next) {
		return nil
	}
	if u, e := url.Parse(cmp.Or(a.main().opt.RatesAddress, ratesHome)); e == nil && saysNothing(ctx, u.Host) {
		return nil
	}
	r.read = now
	days, e := a.fetchRates(ctx, file)
	if e == nil && file == ratesDaily && days[0].day > ratesMissed(last) {
		// The short file skips a day that was never read.
		file = ratesRecent
		days, e = a.fetchRates(ctx, file)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	r.next = now.Add(ratesAgain)
	closed := ""
	if e == nil {
		closed = a.ratesClosed(today)
	}
	if e = steady(func() error { return a.takeDailyRates(file, days, closed, e) }); e != nil {
		// Another save came between, or the store was away.
		r.next = now.Add(time.Minute)
	}
	return e
}

// ratesDay is what one euro was worth on a day.
type ratesDay struct {
	day   string
	worth map[string]*big.Rat
}

func (a *Engine) fetchRates(ctx context.Context, file string) ([]ratesDay, error) {
	away := errors.New(ratesAway)
	base := a.main().opt.RatesAddress
	client := &http.Client{Timeout: callFor, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	u, e := url.Parse(cmp.Or(base, ratesHome) + file)
	if e != nil {
		return nil, away
	}
	if base == "" {
		client = a.serviceClient(u)
	}
	req, e := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if e != nil {
		return nil, away
	}
	req.Header.Set("User-Agent", "Binnenkern")
	req.Header.Set("Accept", "application/xml, text/xml")
	began := time.Now()
	res, e := client.Do(req)
	noteAnswer(ctx, u.Host, began, e)
	if e != nil {
		return nil, away
	}
	defer res.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(res.Body, mostRatesRaw+1))
	if e != nil || res.StatusCode != 200 {
		return nil, away
	}
	return readRates(raw, dayText(a.now().In(ratesZone())))
}

// readRates reads a file of the bank. One value that makes no sense is reason
// to use none of it.
func readRates(raw []byte, today string) ([]ratesDay, error) {
	wrong := errors.New(ratesWrong)
	var x struct {
		XMLName xml.Name
		Days    []struct {
			Day   string `xml:"time,attr"`
			Rates []struct {
				Code string `xml:"currency,attr"`
				Rate string `xml:"rate,attr"`
			} `xml:"Cube"`
		} `xml:"Cube>Cube"`
	}
	if len(raw) > mostRatesRaw || xml.Unmarshal(raw, &x) != nil || x.XMLName.Local != "Envelope" || len(x.Days) == 0 {
		return nil, wrong
	}
	seen := map[string]bool{}
	var out []ratesDay
	for _, day := range x.Days {
		at, ok := dated(day.Day)
		if !ok || dayText(at) != day.Day || day.Day > today || seen[day.Day] || len(day.Rates) == 0 {
			return nil, wrong
		}
		seen[day.Day] = true
		one := ratesDay{day.Day, map[string]*big.Rat{"EUR": big.NewRat(1, 1)}}
		for _, rate := range day.Rates {
			n, ok := new(big.Rat).SetString(rate.Rate)
			if !ok || !ratesGiven.MatchString(rate.Rate) || n.Sign() <= 0 || len(rate.Code) != 3 || one.worth[rate.Code] != nil {
				return nil, wrong
			}
			one.worth[rate.Code] = n
		}
		out = append(out, one)
	}
	slices.SortFunc(out, func(x, y ratesDay) int { return cmp.Compare(x.day, y.day) })
	return out, nil
}

func nextDay(day string) string {
	at, _ := dated(day)
	return dayText(at.AddDate(0, 0, 1))
}

// ratesClosed is the last day that is closed in one of the other companies. A
// rate counts in the figures of all of them. The caller holds no lock.
func (a *Engine) ratesClosed(today string) string {
	d := a.config.DailyRates
	if d.Lock == "" || a.group == nil {
		return ""
	}
	last := ""
	list, e := a.group.listed()
	for _, c := range list {
		e2 := steady(func() error {
			m, _, e := a.group.member(c.Word)
			if e != nil {
				return e
			}
			free, e := m.acquire(true)
			if e != nil {
				return e
			}
			defer free()
			last = max(last, m.closedThrough(&m.state, m.config.Locks[d.Lock], 0))
			return nil
		})
		if a.opt.CheckOnly {
			a.group.empty() // A pass keeps only one of them open.
		}
		e = cmp.Or(e, e2)
	}
	if e != nil {
		// Nobody can tell, and the months before this one are closed as a rule.
		at, _ := dated(today)
		last = max(last, dayText(at.AddDate(0, 0, -at.Day())))
	}
	return last
}

// aSkipped is a rate that was left out because its day is closed.
type aSkipped struct{ code, from, worth string }

// left is what was left out and is still not there, for the currencies that
// arrive by themselves.
func (d *dailyRates) left(s *State, x Row) (out []aSkipped) {
	if d.skipped == "" || argString(x, d.skipped) == "" {
		return nil
	}
	chosen, have := codesIn(argString(x, d.codes)), map[string]bool{}
	for _, y := range s.all(d.Resource) {
		have[argString(y, d.currency)+argString(y, d.from)] = true
	}
	for _, text := range codesIn(argString(x, d.skipped)) {
		key, worth, ok := strings.Cut(text, "=")
		if ok && len(key) == 13 && slices.Contains(chosen, key[:3]) && !have[key] {
			out = append(out, aSkipped{key[:3], key[3:], worth})
		}
	}
	return out
}

func skippedText(list []aSkipped) string {
	slices.SortFunc(list, func(x, y aSkipped) int { return cmp.Or(cmp.Compare(x.from, y.from), cmp.Compare(x.code, y.code)) })
	var out []string
	for _, x := range slices.Compact(list) {
		out = append(out, x.code+x.from+"="+x.worth)
	}
	return strings.Join(out, ",")
}

// takeDailyRates adds what is new to the list, or keeps why there is nothing.
// Closed is the last day that is closed in another company.
func (a *Engine) takeDailyRates(file string, days []ratesDay, closed string, failed error) error {
	done, e := a.beginDecision()
	if e != nil {
		return e
	}
	defer done()
	a.principal, a.origin = "worker", "daily rates"
	// Nobody did this, so the history names the bank.
	d := a.as(Identity{Login: ratesLogin, Role: "admin"}).dailyRates()
	s := a.state.clone()
	x := d.setting(&s)
	if x == nil || x[d.on] != true {
		return nil
	}
	c, now := d.Settings, a.now()
	last, checked := argString(x, d.day), argString(x, d.checked)
	home, today := a.config.AccountingCurrency, a.day(0)
	chosen, fresh := codesIn(argString(x, d.codes)), codesIn(argString(x, d.fresh))
	was := problemsIn(d.open(x))
	if failed != nil {
		// A bank that is away for an hour needs nobody. Somebody who just
		// turned it on is looking.
		if last != "" && len(fresh) == 0 {
			// It is away since the first day that nobody could ask about.
			day := ratesMissed(last)
			if at, e := time.Parse(time.RFC3339, checked); e == nil {
				for ; ratesReady(day).Before(at); day = ratesMissed(day) {
				}
			}
			if now.Before(ratesReady(day).Add(ratesPatience)) {
				return nil
			}
		}
		// The first thing that went wrong stays, or an item in the inbox would be
		// another one every hour.
		was.word = cmp.Or(was.word, failed.Error())
		return d.trouble(a, &s, x, Row{}, was)
	}
	if file == ratesDaily && (last == "" || len(fresh) > 0) {
		// Somebody chose currencies in the meantime. They need the long file,
		// which is read next.
		return nil
	}
	in := Row{c.Checked: now.UTC().Format(time.RFC3339)}
	newest := days[len(days)-1].day
	if expected, _ := ratesExpected(now); daysBehind(max(newest, last), expected) > mostBehind {
		if was.word = ratesOld + " " + max(newest, last); last == "" || len(fresh) > 0 {
			in = Row{} // It asks again anyway.
		}
		return d.trouble(a, &s, x, in, was)
	} else if newest < last {
		return nil // An old copy of the list says nothing.
	}
	was.word = ""
	if d.Lock != "" {
		closed = max(closed, d.full.closedThrough(&s, d.full.config.Locks[d.Lock], 0))
	}
	skipped, late := d.left(&s, x), map[string]ratesDay{}
	starts := func(code string) bool { return last == "" || slices.Contains(fresh, code) }
	// The bank can be late with a day. Its rate takes the place of an earlier one
	// that counted until then.
	early := func(code, from, day string) Row {
		for _, y := range s.all(d.Resource) {
			if given := argString(y, d.given); argString(y, d.currency) == code && argString(y, d.from) == from && given != "" && given < day {
				return y
			}
		}
		return nil
	}
	add := func(one ratesDay, code, from string) error {
		worth := new(big.Rat).Quo(one.worth[home], one.worth[code])
		in := Row{d.Currency: code, d.From: from, d.Worth: shortRate(worth), d.Given: one.day}
		if d.Note != "" {
			in[d.Note] = ratesNote(one, home, code)
		}
		id := 0
		if y := early(code, from, one.day); y != nil {
			id, in[d.list.prefix()+"_version"] = num(y["id"]), y["version"]
		}
		_, e := d.full.applyOperation(&s, *d.list, id, in, id == 0, keptAction)
		return e
	}
	have, typed := map[string][]aRate{}, map[string][]string{}
	for _, y := range s.all(d.Resource) {
		if code := argString(y, d.currency); slices.Contains(chosen, code) {
			have[code] = append(have[code], aRate{argString(y, d.from), decimal(y[d.worth])})
			if y[d.given] == nil {
				typed[code] = append(typed[code], argString(y, d.from))
			}
		}
	}
	// A currency that is new starts with the rate that counts today.
	first := days[0].day
	for _, one := range days {
		if nextDay(one.day) <= today {
			first = one.day
		}
	}
	for _, one := range days {
		for _, code := range chosen {
			if starts(code) {
				if one.day < first {
					continue
				}
			} else if one.day <= last {
				continue
			}
			ours, theirs, from := one.worth[home], one.worth[code], nextDay(one.day)
			if was.books = ours == nil; was.books {
				continue
			}
			if slices.ContainsFunc(have[code], func(x aRate) bool { return x.from == from }) && (theirs == nil || early(code, from, one.day) == nil || closed != "" && !slices.ContainsFunc(have[code], func(x aRate) bool { return x.from < from })) {
				was.settle(code)
				continue
			}
			if theirs == nil {
				at, _ := dated(from)
				counts := ""
				for _, x := range have[code] {
					if x.from < from {
						counts = max(counts, x.from)
					}
				}
				if counts >= dayText(at.AddDate(0, 0, -ratesKnownFor)) && slices.Contains(typed[code], counts) {
					// Somebody enters it, such as once a month.
					was.settle(code)
					continue
				}
				was.mark(was.missing, code, from)
				continue
			}
			worth := new(big.Rat).Quo(ours, theirs)
			if !d.list.field(d.Worth).check(shortRate(worth)) || leaps(have[code], from, worth, was.missing[code] != "" || was.leapt[code] != "") {
				was.mark(was.leapt, code, from)
				continue
			}
			// Figures of a closed month do not change by themselves. The first rate
			// also counts before its day, so one before that changes them as well.
			before := closed != "" && len(have[code]) > 0 && !slices.ContainsFunc(have[code], func(x aRate) bool { return x.from <= from })
			if before && starts(code) && slices.ContainsFunc(have[code], func(x aRate) bool { return x.from <= today }) {
				was.settle(code) // The rate that is there counts already.
				continue
			}
			if before || from <= closed && from <= today {
				if !before {
					late[code] = one
				}
				skipped = append(skipped, aSkipped{code, from, strconv.FormatFloat(shortRate(worth), 'f', -1, 64)})
				if before {
					was.settle(code)
					continue
				}
			} else if e = add(one, code, from); e != nil {
				return e
			}
			have[code] = append(have[code], aRate{from, worth})
			was.settle(code)
		}
	}
	// The last one that was left out still counts on the days that are open.
	if len(late) > 0 {
		if open := nextDay(closed); open <= nextDay(today) {
			for _, code := range slices.Sorted(maps.Keys(late)) {
				one := late[code]
				if starts(code) {
					// It starts now, so nothing is missing before.
					skipped = slices.DeleteFunc(skipped, func(x aSkipped) bool { return x.code == code && x.from == nextDay(one.day) })
				}
				if slices.ContainsFunc(s.all(d.Resource), func(y Row) bool {
					from := argString(y, d.from)
					return argString(y, d.currency) == code && from > nextDay(one.day) && from <= open
				}) {
					continue
				}
				if e = add(one, code, open); e != nil {
					return e
				}
			}
		}
	}
	if d.skipped != "" {
		if text := skippedText(skipped); text != argString(x, d.skipped) {
			in[c.Skipped] = orNone(text)
		}
	}
	in[c.New] = nil
	if newest > last {
		in[c.Day] = newest
	}
	return d.trouble(a, &s, x, in, was)
}

// trouble saves the settings with what a person has to look at.
func (d *dailyRates) trouble(a *Engine, s *State, x, in Row, all ratesProblems) error {
	if text := all.text(a.config.AccountingCurrency); text != argString(x, d.problem) {
		in[d.Settings.Problem] = orNone(text)
	}
	if len(in) == 0 {
		return nil
	}
	if e := d.keep(s, in); e != nil {
		return e
	}
	return a.commit(*s)
}

// daysBehind counts the working days after one day, up to another.
func daysBehind(day, until string) int {
	n := 0
	for at := ratesMissed(day); at != "" && at <= until && n <= mostBehind; at = ratesMissed(at) {
		n++
	}
	return n
}

// leaps tells whether a rate is far from the one before it. That is a mistake
// of somebody more often than a real change. While one waits for a person, the
// rate before it is never too old to compare with.
func leaps(have []aRate, from string, worth *big.Rat, waits bool) bool {
	var before aRate
	for _, x := range have {
		if x.from < from && x.from > before.from {
			before = x
		}
	}
	at, _ := dated(from)
	if before.worth == nil || before.worth.Sign() <= 0 || !waits && before.from < dayText(at.AddDate(0, 0, -ratesKnownFor)) {
		return false
	}
	moved := new(big.Rat).Quo(worth, before.worth)
	return moved.Cmp(ratesLeap) > 0 || moved.Cmp(new(big.Rat).Inv(ratesLeap)) < 0
}

// ratesNote says how a rate follows from what the bank published, in figures
// that need no translation.
func ratesNote(one ratesDay, home, code string) string {
	out := "ECB: 1 EUR"
	for _, x := range []string{home, code} {
		if x != "EUR" {
			out += " = " + strings.TrimRight(strings.TrimRight(one.worth[x].FloatString(9), "0"), ".") + " " + x
		}
	}
	return out
}

// ratesProblems is what a person has to look at. It is kept as codes, which
// become sentences in the language of the reader.
type ratesProblems struct {
	word           string // about the bank as a whole
	books          bool
	missing, leapt map[string]string // by currency, the first day without a rate
}

func problemsIn(text string) ratesProblems {
	out := ratesProblems{missing: map[string]string{}, leapt: map[string]string{}}
	for part := range strings.SplitSeq(text, ";") {
		word, rest, _ := strings.Cut(part, " ")
		into := out.missing
		switch word {
		case ratesBooks:
			out.books = true
			continue
		case ratesLeapt:
			into = out.leapt
		case ratesNone:
		default:
			out.word = part
			continue
		}
		for _, x := range codesIn(rest) {
			if len(x) == 11 {
				into[x[:3]] = x[3:7] + "-" + x[7:9] + "-" + x[9:]
			}
		}
	}
	return out
}

func (p ratesProblems) mark(into map[string]string, code, from string) {
	first := cmp.Or(p.missing[code], p.leapt[code], from)
	p.settle(code)
	into[code] = first
}
func (p ratesProblems) settle(code string) {
	delete(p.missing, code)
	delete(p.leapt, code)
}

func (p ratesProblems) text(home string) string {
	var out []string
	if p.word != "" {
		out = append(out, p.word)
	}
	if p.books {
		out = append(out, ratesBooks+" "+home)
	}
	for _, x := range []struct {
		word string
		list map[string]string
	}{{ratesNone, p.missing}, {ratesLeapt, p.leapt}} {
		var codes []string
		for _, code := range slices.Sorted(maps.Keys(x.list)) {
			codes = append(codes, code+strings.ReplaceAll(x.list[code], "-", ""))
		}
		if len(codes) > 0 {
			out = append(out, x.word+" "+strings.Join(codes, ","))
		}
	}
	return strings.Join(out, ";")
}

// open is what is still wrong. A currency that is not chosen any more needs
// nobody.
func (d *dailyRates) open(x Row) string {
	text := argString(x, d.problem)
	if text == "" {
		return ""
	}
	p, chosen := problemsIn(text), codesIn(argString(x, d.codes))
	for _, list := range []map[string]string{p.missing, p.leapt} {
		maps.DeleteFunc(list, func(code, _ string) bool { return !slices.Contains(chosen, code) })
	}
	return p.text(d.full.config.AccountingCurrency)
}

// settlesRate takes a currency off what a person has to look at once they
// entered or changed the rate that counts since then. One for a later day does
// not settle what counts now.
func (a *Engine) settlesRate(s *State, r Resource, before, x Row, action string) error {
	if a.config.DailyRates == nil || r.Route != a.config.DailyRates.Resource || action == keptAction {
		return nil
	}
	d := a.dailyRates()
	if d == nil {
		return nil // The first company keeps what is wrong.
	}
	if !slices.ContainsFunc([]string{d.currency, d.from, d.worth}, func(key string) bool { return before[key] != x[key] }) {
		return nil // Somebody wrote a note, and the rate is the same.
	}
	set := d.setting(s)
	p, code := problemsIn(d.open(set)), argString(x, d.currency)
	since := cmp.Or(p.missing[code], p.leapt[code])
	if since == "" {
		return nil
	}
	since, counts := max(since, a.day(1)), ""
	for _, y := range s.all(d.Resource) {
		if from := argString(y, d.from); argString(y, d.currency) == code && from <= since {
			counts = max(counts, from)
		}
	}
	if argString(x, d.from) != counts {
		return nil
	}
	p.settle(code)
	return d.keep(s, Row{d.Settings.Problem: orNone(p.text(a.config.AccountingCurrency))})
}

func (a *Engine) dailyProblem(text string) string {
	if text == "" {
		return ""
	}
	var out []string
	p := problemsIn(text)
	names := func(list map[string]string) string { return strings.Join(slices.Sorted(maps.Keys(list)), ", ") }
	switch word, day, _ := strings.Cut(p.word, " "); word {
	case ratesAway:
		out = append(out, a.say("The European Central Bank did not answer. We try again every hour. Until then the last rates count."))
	case ratesWrong:
		out = append(out, a.say("The European Central Bank sent something that is not a list of rates. We try again every hour. Until then the last rates count."))
	case ratesOld:
		out = append(out, a.sayWith("The newest rates of the European Central Bank are of {1}. No others arrived since. Enter the rates yourself until they do.", a.readableDay(day)))
	}
	if p.books {
		out = append(out, a.sayWith("The European Central Bank publishes no rate for {1}, the currency of your books. Enter the rates yourself.", a.main().config.AccountingCurrency))
	}
	if len(p.missing) > 0 {
		out = append(out, a.sayWith("The European Central Bank published no rate for {1}. Enter it yourself, or take it off the list.", names(p.missing)))
	}
	if len(p.leapt) > 0 {
		out = append(out, a.sayWith("The rate for {1} is more than a fifth away from the one before it, so it was not used. Check both, and enter the right one.", names(p.leapt)))
	}
	return strings.Join(out, " ")
}
