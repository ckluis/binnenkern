// Package binnenkern exposes a filesystem application as HTTP, HTML and MCP.
package binnenkern

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
	// CurrencyField names the field with the currency of this amount. An empty
	// one stands for the currency of the company.
	CurrencyField string `json:"currencyField,omitempty"`
	// Home names the field with this amount in the currency of the company.
	// Lists add it up and sort by it, because amounts in several currencies
	// have no order and no total.
	Home string `json:"home,omitempty"`
	// Rate names a field with a currency. This number is what one unit of it is
	// worth in the currency of the company.
	Rate    string   `json:"rate,omitempty"`
	Minimum *float64 `json:"minimum,omitempty"`
	// Quiet fields are not offered as a filter or a column of a list. Rules and
	// pages still use them.
	Quiet bool `json:"quiet,omitempty"`
	// Signed money can be below zero, such as a withdrawal.
	Signed     bool        `json:"signed,omitempty"`
	Maximum    *float64    `json:"maximum,omitempty"`
	MultipleOf *float64    `json:"multipleOf,omitempty"`
	Privacy    *DataPolicy `json:"privacy,omitempty"`
	Managed    bool        `json:"managed,omitempty"`
	Formula    string      `json:"formula,omitempty"`
	// Yields names a calculated field of this record that takes over once it is
	// not zero. The rate of a tax code is typed, until it is made up of others.
	Yields string `json:"yields,omitempty"`
	// Chosen is for the number of a record. Whoever adds one can give it, such
	// as the number of a ledger account. Without it the next one follows.
	Chosen bool `json:"chosen,omitempty"`
	// From copies a value when a link is set, such as the price of a product. A
	// list separated by commas takes the first that has a value. A number can be
	// multiplied and divided by fields of this record on the way, such as the
	// price of a piece for a line in boxes: "sol_prd_fk.prd_price * sol_size".
	From string `json:"from,omitempty"`
	// Join puts all of those values in one text instead of the first, with this
	// between them, such as a name made of the product, its size and its color.
	Join string `json:"join,omitempty"`
	// Once copies only into a new record. Linking one that is there already
	// leaves what it has.
	Once bool `json:"once,omitempty"`
	// Derived values are written by the rules of the application. People and
	// API clients can read them and not set them.
	Derived bool `json:"derived,omitempty"`
	// Follows keeps a derived value equal to a field of a linked record, such as
	// the status of the invoice that hours are on. It moves with that record.
	Follows string `json:"follows,omitempty"`
	// Was names the field that held this value on records from before this field
	// existed. An updated application copies it once.
	Was string `json:"was,omitempty"`
	// While names a view of this resource. The value is kept only for records in
	// it, such as orders that still wait, and is empty for the others. With From
	// it lets a copied value move along with its source for as long as the record
	// is in the view, unless it was given another one. On a line the view is of
	// the document.
	While string `json:"while,omitempty"`
	// Keep leaves the last value on a record that is no longer in that view, such
	// as the stock at the moment that something was booked.
	Keep bool `json:"keep,omitempty"`
	// Within limits Unique to the records that share these values, such as an
	// invoice number per supplier.
	Within []string `json:"within,omitempty"`
	// Infer fills this link in records from before it existed.
	Infer *Infer `json:"infer,omitempty"`
	// Any makes a text a link to a record of any kind, written as orders/9.
	Any bool `json:"any,omitempty"`
	// Many makes a text hold any number of records of this kind, such as the
	// labels of a task. It is written as their numbers, such as 3,7.
	Many string `json:"many,omitempty"`
	// Fits names a view that a linked record has to be in when it is chosen,
	// such as the products that are kept in stock.
	Fits string `json:"fits,omitempty"`
	// Outlives lets a workflow use a record that no longer fits, such as the
	// cost center of an old order. A person still chooses only what fits.
	Outlives bool `json:"outlives,omitempty"`
	// Differs names another link that cannot hold the same record, or the id of
	// this record, so that it cannot name itself.
	Differs string `json:"differs,omitempty"`
	// Apart is for the first day of a record. It names the last one, and no two
	// records cover the same day.
	Apart string `json:"apart,omitempty"`
	// Unless names another field. This one may only stay empty when that one
	// is filled in.
	Unless string `json:"unless,omitempty"`
	// Share takes a part of an amount that the lines of a document divide.
	Share *Share `json:"share,omitempty"`
	// Ends is a date that lies some months after another one.
	Ends *Span `json:"ends,omitempty"`
	// Starts is the first day of the week or month another date falls in.
	Starts *Opening `json:"starts,omitempty"`
	// Lasts is the hours between two moments, unless somebody gives them.
	Lasts *Lapse `json:"lasts,omitempty"`
	// Judges compares a measured value with its limits.
	Judges *Judge `json:"judges,omitempty"`
	// Finally judges the limits of a calculated value when the whole change is
	// in. On the way there it can be past them, such as while goods that come
	// back are held before they have arrived.
	Finally bool `json:"finally,omitempty"`
	// Refusal explains why a calculated value cannot go past its limits, in
	// words that say what to do.
	Refusal string `json:"refusal,omitempty"`
	// Agrees compares the linked record with this one. A task that hours are
	// written on has to belong to the project of those hours. The id of this record
	// asks for a record of its own, such as one of the units of this product.
	Agrees map[string]string `json:"agrees,omitempty"`
	// Common lets a linked record without that value agree with every record. A
	// product that belongs to one customer is only for that customer, and one that
	// belongs to nobody is for all of them.
	Common bool `json:"common,omitempty"`
	// Fixed names a field of this record. Once that has a value, nobody can
	// change this one by hand. Actions and rules still can.
	Fixed string `json:"fixed,omitempty"`
	// Rests names an amount of this record that has to be zero before the value
	// can change, such as the stock of a product before it gets another owner.
	Rests string `json:"rests,omitempty"`
	// Loose is a link that says nothing about the records that link here. A
	// product has a usual supplier, and others can sell it too.
	Loose bool `json:"loose,omitempty"`
	// None names the words for an empty choice, on a linked record or on this one,
	// such as the unit a product is counted in. The choice is then offered while a
	// line is written, and 0 chooses none although another value would be copied.
	None string `json:"none,omitempty"`
	// Cleared empties this link when the line it points at is removed.
	Cleared bool `json:"cleared,omitempty"`
	Default any  `json:"default,omitempty"`
	Unique  bool `json:"unique,omitempty"`
	// Bare keeps a code that people type or scan, such as the number of a gift
	// card, in capitals and without spaces and dashes. However it is written,
	// it is found again. The default "$code" makes one that nobody can guess.
	Bare          bool     `json:"bare,omitempty"`
	Pattern       string   `json:"pattern,omitempty"`
	Name          string   `json:"name"`
	Key           string   `json:"key"`
	Label         string   `json:"label"`
	Type          string   `json:"type"`
	Description   string   `json:"description"`
	Ref           string   `json:"ref,omitempty"`
	Limit         int      `json:"limit,omitempty"`
	Unit          string   `json:"unit,omitempty"`
	Enum          []string `json:"enum,omitempty"`
	Probabilities []int    `json:"probabilities,omitempty"`
	Synonyms      []string `json:"synonyms,omitempty"`
	Private       bool     `json:"private,omitempty"`
	Optional      bool     `json:"optional,omitempty"`
	// Own is set on a field that an administrator added, see OwnFields.
	Own *OwnField `json:"own,omitempty"`
}
type Resource struct {
	Route  string  `json:"route"`
	Table  string  `json:"table"`
	Alias  string  `json:"alias"`
	Fields []Field `json:"fields"`
	// Own is set on a list that an administrator added.
	Own *OwnList `json:"own,omitempty"`
	// many is what the list is called in the language of the reader.
	many string
}
type Rule struct {
	ChildParent, Marker             string
	Resource, Field, Equals, Create string
	Values                          Row
	Lines                           []LineRule `json:"Lines,omitempty"`
	// Each creates one record for every line of a document. With Lines, each of
	// those gets the lines of the source. If names a value,
	// and nothing is created when it is empty, zero or false.
	Each string `json:"Each,omitempty"`
	If   string `json:"If,omitempty"`
	// With Scope or Match, Each can name any records, such as everyone on the
	// payroll or the lines of a checklist that somebody chose. Until and Since leave out those that begin after a day of the
	// source, or ended before it.
	Scope string            `json:"Scope,omitempty"`
	Match Row               `json:"Match,omitempty"`
	Until map[string]string `json:"Until,omitempty"`
	Since map[string]string `json:"Since,omitempty"`
	// Split makes a record for each number of a line.
	Split *Split `json:"Split,omitempty"`
	// Filled leaves the document out when none of its lines remain. An action
	// can say so when a schedule repeats it.
	Filled bool `json:"Filled,omitempty"`
	// Nothing refuses the whole step in these words when Filled leaves every
	// document out, such as a pick list for each warehouse and no goods in any.
	Nothing string `json:"Nothing,omitempty"`
	// First makes the records this one needs, such as the account of a new
	// deal. Fills names the field that takes the new record. When the caller
	// gives that field a record, it is used and nothing is made. Same names
	// fields that identify a record: one with equal values is used again.
	First []Rule   `json:"First,omitempty"`
	Fills string   `json:"Fills,omitempty"`
	Same  []string `json:"Same,omitempty"`
	// Marks names a link on the source record that takes the new one.
	Marks string `json:"Marks,omitempty"`
	// Fitting names optional links that stay empty when what they name belongs
	// to somebody else by now, such as a contact who works elsewhere.
	Fitting []string `json:"Fitting,omitempty"`
}
type Condition struct {
	Field, Op string
	Values    []string
}
type Config struct {
	// Format is the version of the format these definitions are written in. None
	// means the first.
	Format int `json:"Format,omitempty"`
	// OwnFields lets an administrator add fields. Shelved holds the ones that
	// are put away with their values.
	OwnFields *OwnFields         `json:"OwnFields,omitempty"`
	Shelved   map[string][]Field `json:"Shelved,omitempty"`
	// Listed describes the lists that an administrator added, by resource. The
	// history of the definitions keeps it here, next to the policies.
	Listed map[string]OwnList `json:"Listed,omitempty"`
	// Drawn names the lists without a page of their own. The framework draws a
	// list, a record and a form for them, with every button the caller has.
	Drawn []string `json:"Drawn,omitempty"`
	// Addons are the ones that a workspace knows, by name.
	Addons map[string]Addon `json:"Addons,omitempty"`
	// Layouts are the forms that an administrator arranged.
	Layouts      map[string]Layout                 `json:"Layouts,omitempty"`
	Rollouts     map[string]Rollout                `json:"Rollouts,omitempty"`
	Regions      map[string]Region                 `json:"Regions,omitempty"`
	Translations map[string]map[string]Translation `json:"Translations,omitempty"`
	// Languages say which fields hold the language of the company, of a person
	// and of a customer.
	Languages          *Languages                  `json:"Languages,omitempty"`
	Defaults           Preferences                 `json:"Defaults,omitzero"`
	AccountingCurrency string                      `json:"AccountingCurrency,omitempty"`
	ExchangeRates      map[string]ExchangeRate     `json:"ExchangeRates,omitempty"`
	Calendars          map[string]BusinessCalendar `json:"Calendars,omitempty"`

	Evaluations  map[string]Evaluation   `json:"Evaluations,omitempty"`
	Quality      map[string]Quality      `json:"Quality,omitempty"`
	Presentation map[string]Presentation `json:"Presentation,omitempty"`
	TimeZone     string                  `json:"TimeZone,omitempty"`
	// Zone names a field in which people choose the time zone themselves.
	Zone        *ZoneField `json:"Zone,omitempty"`
	FiscalStart int        `json:"FiscalStart,omitempty"`

	Budgets    map[string]Budget    `json:"Budgets,omitempty"`
	Offers     map[string]Offer     `json:"Offers,omitempty"`
	Stewards   map[string]Steward   `json:"Stewards,omitempty"`
	Deliveries map[string]Delivery  `json:"Deliveries,omitempty"`
	Lifecycles map[string]Lifecycle `json:"Lifecycles,omitempty"`
	Lines      map[string]Lines     `json:"Lines,omitempty"`
	// Instalments spread what a document costs over the days it falls due.
	Instalments map[string]Instalments `json:"Instalments,omitempty"`
	Locks       map[string]Lock        `json:"Locks,omitempty"`
	// Spreads lay an amount out over months and book it part by part.
	Spreads map[string]Spread `json:"Spreads,omitempty"`
	// Billings say what the next bill of an agreement holds.
	Billings map[string]Billing `json:"Billings,omitempty"`
	// Trends write down how a number of a record goes up and down.
	Trends map[string]Trend `json:"Trends,omitempty"`
	// Arrangements let people arrange the groups of a report, such as accounts.
	Arrangements map[string]Arrangement `json:"Arrangements,omitempty"`
	SavedViews   *SavedViews            `json:"SavedViews,omitempty"`
	// OwnReports lets people build reports and put them on dashboards.
	OwnReports *OwnReports `json:"OwnReports,omitempty"`
	// OwnPages lets people arrange the pages of records and other pages.
	OwnPages *OwnPages `json:"OwnPages,omitempty"`
	// Discussions gives every record a conversation with mentions.
	Discussions *Discussions `json:"Discussions,omitempty"`
	Writing     *Writing     `json:"Writing,omitempty"`
	Canvas      *Canvas      `json:"Canvas,omitempty"`
	Calls       *Calls       `json:"Calls,omitempty"`
	Assistant   *Assistant   `json:"Assistant,omitempty"`
	Calendar    *Calendar    `json:"Calendar,omitempty"`
	// Tied names lists whose records can only be seen by who sees the record in
	// the field named here.
	Tied map[string]string `json:"Tied,omitempty"`
	// Blind keeps the judgement of others from who still owes their own.
	Blind map[string]Blind `json:"Blind,omitempty"`
	// Keepers name who may change the records of a list that others only use.
	Keepers map[string]Keeper `json:"Keepers,omitempty"`
	// Files keeps files with any record. Mail sends email about one.
	Files *Files `json:"Files,omitempty"`
	Mail  *Mail  `json:"Mail,omitempty"`
	// Accounts lets people sign in with a password of their own.
	Accounts *Accounts `json:"Accounts,omitempty"`
	// Portal lets the people of customers see and answer what is theirs.
	Portal *Portal `json:"Portal,omitempty"`
	// Companies lets one workspace keep several companies.
	Companies *Companies `json:"Companies,omitempty"`
	// SignUp says with what a workspace starts that somebody makes without help.
	SignUp *SignUp `json:"SignUp,omitempty"`
	// Support lets whoever runs the service look, once a company says yes.
	Support *Support `json:"Support,omitempty"`
	// Schedules run actions on a date or by the calendar.
	Schedules *Schedules `json:"Schedules,omitempty"`
	// SaveRules are rules of an administrator that refuse a record.
	SaveRules *SaveRules `json:"SaveRules,omitempty"`
	// Automations are rules that an administrator makes.
	Automations *Automations `json:"Automations,omitempty"`
	// Inbox lists what waits for a person. Homes has the numbers on the home
	// page of each role, and of the administrator under "admin".
	Inbox  *Inbox              `json:"Inbox,omitempty"`
	Homes  map[string][]Figure `json:"Homes,omitempty"`
	Prints map[string]Print    `json:"Prints,omitempty"`
	// Designs are the printed documents that an administrator arranged, and
	// Letterhead is the single record whose logo stands on them.
	Designs    map[string]Design `json:"Designs,omitempty"`
	Letterhead string            `json:"Letterhead,omitempty"`
	// Singles are resources with one record at most, such as the company.
	Singles []string `json:"Singles,omitempty"`
	// Plans put records on a timeline. Weeks let people enter a week at once.
	Plans map[string]Plan `json:"Plans,omitempty"`
	Weeks map[string]Week `json:"Weeks,omitempty"`
	// Stretches cover hours of a person, such as shifts and time on the clock.
	Stretches map[string]Stretch `json:"Stretches,omitempty"`
	// Extras pay more for some of those hours, such as nights and overtime.
	Extras map[string]Extra `json:"Extras,omitempty"`
	// Proofs show for some time what somebody may do, such as certificates.
	Proofs map[string]Proof `json:"Proofs,omitempty"`
	// Queues let records wait until there is a place for them.
	Queues map[string]Queue `json:"Queues,omitempty"`
	// Combinations make a record for each combination of choices, such as the
	// sizes and colors of a shirt.
	Combinations map[string]Combination `json:"Combinations,omitempty"`
	// Stages give each team its own steps for the same work, and Circles make the
	// records of a team private to its members.
	Stages  map[string]Stages `json:"Stages,omitempty"`
	Circles map[string]Circle `json:"Circles,omitempty"`
	// Relations tie two records of a kind to each other, and Trees put them
	// below each other.
	Relations map[string]Relations `json:"Relations,omitempty"`
	Trees     map[string]Tree      `json:"Trees,omitempty"`
	// Merges make one record of two that stand for the same thing.
	Merges map[string]Merge `json:"Merges,omitempty"`
	// Lookalikes warn whoever adds a record when there is one like it, in lists
	// that cannot be merged.
	Lookalikes map[string]Lookalike `json:"Lookalikes,omitempty"`
	// Promotions are discounts that look at all lines of a document.
	Promotions *Promotions `json:"Promotions,omitempty"`
	// Offline lets pages go on without a connection, such as a till.
	Offline map[string]Offline `json:"Offline,omitempty"`
	// Paying lets customers pay a document online.
	Paying *Paying `json:"Paying,omitempty"`
	// DailyRates fills in exchange rates by itself, once somebody turns it on.
	DailyRates *DailyRates `json:"DailyRates,omitempty"`
	// Moves give a record another parent, with the work around it.
	Moves map[string]Move `json:"Moves,omitempty"`
	// Rounds are periods that repeat for every team, such as cycles.
	Rounds map[string]Rounds `json:"Rounds,omitempty"`
	// Structures are things made of other things, over any number of levels.
	// Supply says what to make and buy, and Capacity when there is time for it.
	Structures map[string]Structure `json:"Structures,omitempty"`
	Supply     map[string]Supply    `json:"Supply,omitempty"`
	Capacity   map[string]Capacity  `json:"Capacity,omitempty"`
	// Loads put the hours of open work next to the hours people have for it.
	Loads map[string]Load `json:"Loads,omitempty"`
	// Analyses compare figures by any subject. Outlooks say what is expected per
	// week, and Envelopes how much of an amount is used.
	Analyses map[string]Analysis `json:"Analyses,omitempty"`
	Outlooks map[string]Outlook  `json:"Outlooks,omitempty"`
	// Forecasts say how a period will end next to its goals.
	Forecasts map[string]Forecast `json:"Forecasts,omitempty"`
	Envelopes map[string]Envelope `json:"Envelopes,omitempty"`
	// Dimensions say what the lines of a made document belong to, such as the
	// cost centre of every amount in the books.
	Dimensions map[string]Dimensions `json:"Dimensions,omitempty"`
	// Traces give goods batches and serial numbers that follow every move.
	// Codes are the fields a scanner finds records by.
	Traces map[string]Traces `json:"Traces,omitempty"`
	Codes  []Code            `json:"Codes,omitempty"`
	// Clocks measure how long something takes against a target.
	Clocks *Clocks `json:"Clocks,omitempty"`
	// People ties users to records about them and says who manages whom.
	People *People `json:"People,omitempty"`
	// Ranges are stretches of days, such as leave. Allowances build up a right
	// to such days, and Rulebooks work out amounts by rules that users write.
	Ranges     map[string]Range     `json:"Ranges,omitempty"`
	Allowances map[string]Allowance `json:"Allowances,omitempty"`
	Rulebooks  map[string]Rulebook  `json:"Rulebooks,omitempty"`
	// Statements are the running accounts of a customer or supplier.
	Statements  map[string]Statement  `json:"Statements,omitempty"`
	Imports     map[string]Import     `json:"Imports,omitempty"`
	Suggestions map[string]Suggestion `json:"Suggestions,omitempty"`
	Notices     []Notice
	Checks      map[string]Check
	Workflows   map[string]Flow
	ReportPages map[string]string
	FieldTerms  map[string][]string
	Reports     map[string]Report
	Actions     map[string]Action
	Policies    map[string]Policy
	// Everyone is what every role may do and see besides its own policy.
	Everyone *Policy `json:"Everyone,omitempty"`
	// Records are reference records the rules rely on, such as the accounts a
	// workflow posts to. They are added when missing and never overwritten.
	Records           map[string][]Row `json:"Records,omitempty"`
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
	Rollouts map[string]RolloutDecision `json:"rollouts,omitempty"`
	index    *index
	scope    *scoped
	touched  map[string]map[int]bool
	over     map[string]map[int]spot
	// idle are the lists that a change of the definitions is not about.
	idle map[string]bool
	// only are the records that such a change looks at when it takes over what
	// people saved meanwhile. Nil means all of them.
	only map[string]map[int]bool
	// crowds are set while a change of the definitions may touch every record.
	crowds map[string]*crowd
	// laid counts the records in over.
	laid   int
	owned  map[string]bool
	retold map[int]bool
	// past counts the events that stay in PostgreSQL, and recast holds the ones
	// among them that this transaction rewrites.
	past    int
	recast  map[int]Row
	receipt *actionReceipt
	held    []change
	made    map[string]int
	draft   string
	trial   bool
	// unruled lets records go back to what they were, also when a rule for saving
	// would refuse that today.
	unruled bool
	// single gives every line only the promotions it earns on its own. follows
	// names the lines whose discount nobody entered while a form is open.
	single         bool
	follows        map[string]map[int]bool
	Sequences      map[string]int `json:"sequences,omitempty"`
	Subscription   *Subscription  `json:"subscription,omitempty"`
	delta          *change
	pendingCleanup *cleanup
	// dropped names the contents of files to delete once this is committed.
	dropped  []string
	Checks   map[int]Check    `json:"checks,omitempty"`
	Runs     []Run            `json:"runs,omitempty"`
	Jobs     []Job            `json:"jobs,omitempty"`
	Rows     map[string][]Row `json:"rows"`
	Revision int              `json:"revision"`
	Events   []Row            `json:"events"`
	Feedback []Feedback       `json:"feedback"`
	Fired    map[string]bool  `json:"fired"`
	// Companies are those after the first. A company that follows the first
	// one keeps up to which revision and definitions it did, and what did not
	// fit here.
	Companies []Company         `json:"companies,omitempty"`
	Taken     int               `json:"taken,omitempty"`
	Follows   int64             `json:"follows,omitempty"`
	Behind    map[string]string `json:"behind,omitempty"`
	// Merged says which record another one became, such as accounts/7: 2. Apart
	// holds pairs that look alike and are different, such as accounts/2-7.
	Merged map[string]int  `json:"merged,omitempty"`
	Apart  map[string]bool `json:"apart,omitempty"`
	// Own are the fields of an administrator, for a store in a file. With
	// PostgreSQL they are part of the stored definitions.
	Own      map[string][]Field `json:"own,omitempty"`
	OwnLists []Resource         `json:"ownLists,omitempty"`
	Layouts  map[string]Layout  `json:"layouts,omitempty"`
	Designs  map[string]Design  `json:"designs,omitempty"`
	Addons   map[string]Addon   `json:"addons,omitempty"`
	Past     []OwnVersion       `json:"past,omitempty"`
	// Worked tells which definitions the calculated values come from, for a
	// store in a file.
	Worked string `json:"worked,omitempty"`
}
type Options struct {
	BootstrapFile   string
	Portfolio       *Portfolio
	MaxResidentRows int
	// KeepRows is how many records of one list stay in memory. A longer list is
	// read from PostgreSQL when it is needed. Zero means 20,000, and a negative
	// number keeps none.
	KeepRows int
	// WholeReads is told about every read of a whole list that stays in
	// PostgreSQL, and who asked for it. Those get slower as the list grows.
	WholeReads func(route, who string)
	// Trusted opens a database without looking at every record again. Each was
	// checked when it was saved.
	Trusted bool
	// Whole makes a change of the definitions read every record, and not only
	// the lists that it is about.
	Whole              bool
	AppPrefix          string
	Release            string
	DisableObservation bool
	// SaveApart gives every save a transaction of its own, also when many people
	// save at the same moment.
	SaveApart                      bool
	Destinations                   map[string]Destination
	Federation                     *Federation
	Operations                     map[string]Operation
	KeyDirectory, ErasureDirectory string
	// FileDirectory holds the contents of files. Several processes of one
	// application share it, and a backup copies it with the database.
	FileDirectory string
	// HoldSchedules keeps schedules from running by themselves, such as on a
	// copy of the data. A person can still run one.
	HoldSchedules bool
	// FixedPages reads pages and components once. Without it, an edited file
	// shows on the next request.
	FixedPages bool
	// Develop shows a saved page, component, style or script in pages that are
	// already open. The dev command sets it.
	Develop bool
	// TimeZone is where the server stands, such as America/Chicago. It counts
	// when neither the application nor the company says which zone is theirs.
	// Empty means UTC.
	TimeZone string
	// Now replaces the clock of this computer in tests.
	Now func() time.Time `json:"-"`
	// Mailer sends email. Without it, an email is written and kept.
	Mailer *Mailer
	// InsideServices names hosts with their port, such as erp.local:8443, that
	// automations can call although they are inside the network of the server.
	InsideServices []string
	// Market is a list of add-ons that others made. Without it there is none, and
	// an administrator can still bring in a file.
	Market *Market `json:"-"`
	// Model answers in the assistant until a company connects one of its own.
	Model Model `json:"-"`
	// Calls passes sound and pictures on. Without it there are no calls. Whoever
	// sets it closes it, after the engine.
	Calls CallServer `json:"-"`
	// ModelAddresses replaces where a provider of models is reached, by its
	// word, such as anthropic. It is for a relay of your own and for tests.
	ModelAddresses map[string]string
	// MailAddresses does the same for the providers of mailboxes, google and
	// microsoft.
	MailAddresses map[string]string
	// PaymentAddresses does the same for a provider of payments, for tests.
	PaymentAddresses map[string]string
	// RatesAddress replaces where the daily exchange rates are read. It is for a
	// relay of your own and for tests, and ends in a slash.
	RatesAddress              string
	StrictText, ReplayPrivacy bool
	PrivacyKey                []byte
	Protect                   bool
	ReadAPI                   bool
	Tenant                    string
	CatalogKey                string
	Adopt, ImportState        bool
	CheckOnly                 bool
	Identities                []Identity
	ReaderOwner               int
	// Accounts asks everybody to sign in, also before the first person has a
	// password. Address is where people open the application, for the links in
	// emails, such as https://crm.example.com.
	Accounts                                      bool
	Address                                       string
	Dir, File, Password, ReaderToken, DatabaseURL string
	InitDatabase                                  bool
	// Company is the word of a company after the first, see Companies. Only
	// maintenance opens one by itself.
	Company string
	// books is the currency of its books, home that of the first, and firstFile the file of the first
	// company, when maintenance opens this one by itself.
	books, home, firstFile string
	group                  *group
	seed                   map[string]json.RawMessage
	first                  *State
	// own is what an administrator made, for a new company to start with.
	own custom
}
type Engine struct {
	indexing *background
	// asker is the view of whoever asked for what this one writes in full.
	asker *Engine
	// tries marks a copy that tries out an add-on.
	tries bool
	// announced is the configuration for a request that does not hold the engine
	// yet. A copy, because another version can arrive meanwhile.
	announced     atomic.Pointer[Config]
	routes        atomic.Pointer[map[string]bool] // of the lists, for the same
	pulse         pulse
	sources       sources
	roles         roleModels
	spoken        spokenModels
	texts         textBook
	matched       matched
	stopReports   context.CancelFunc
	thinking      thinking
	connected     connected
	payKept       payKept
	paysOnline    paysOnline
	calling       calling
	stopMail      context.CancelFunc
	mailDone      chan struct{}
	outsideRead   outsideReader
	ratesRead     ratesReader
	stopBoxes     context.CancelFunc
	boxesDone     chan struct{}
	boxWork       boxWork
	boxLocks      boxLocks
	signedMail    mailSigned
	stopSigned    context.CancelFunc
	signedDone    chan struct{}
	stopSchedules context.CancelFunc
	schedulesDone chan struct{}
	// automatedAt is the state in which no automation had anything to do, and
	// chain lists the rules behind the change that is made now.
	stopAutomations    context.CancelFunc
	automationsDone    chan struct{}
	stopRecordings     func()
	stopSends          context.CancelFunc
	stopMailings       context.CancelFunc
	mailingsDone       chan struct{}
	mailingsHeld       map[int]heldMailing
	sendsDone          chan struct{}
	stopOutside        context.CancelFunc
	outsideDone        chan struct{}
	automatedAt, chain string
	// wakesAt is when the first run that waits goes on.
	wakesAt string
	// lostRuns counts how often a run could not reach the database.
	lostRuns map[int]int
	// untold are the people who could not open a record when an automation wrote
	// to them. The same run may give it to them.
	untold []untold
	// owing lists what the caller of this request still has to judge.
	owing map[string]map[int]bool
	// quietAt is the state in which no schedule had anything to do, and tried
	// names the records that failed in this version today.
	quietAt string
	// endings are the schedules and days that closeFinished looked at.
	endings map[string]bool
	tried   map[string]bool
	// also joins the commit of the next action.
	also              func(*State) error
	reportsDone       chan struct{}
	recent            []Outcome
	machine           *Automation
	machineReceipt    string
	rec               *recorder
	activeObservation *meterWriter
	probes            probes
	lastOperation     string
	deliveryFault     atomic.Bool
	counted           atomic.Pointer[keptHealth]
	offsite           atomic.Bool
	// unicode tells that PostgreSQL knows small letters in every language.
	unicode                 bool
	fresh                   []string
	adds                    []*daily
	cancelDelivery          func()
	deliveryDone            chan struct{}
	lastMode                string
	initialKey              []byte
	replayTicket            string
	commandKey, commandHash string
	// repeats answers a repeated request when there is no database.
	repeats []answered
	readTx  *sql.Tx
	// glimpse is set while everything has to see the records at one point in time.
	glimpse *glimpse
	// aside holds the changed records that a plan put away.
	aside *aside
	// unplaced tells that the long lists still need the indexes of new definitions.
	unplaced          bool
	principal, origin string
	// acting is the person who changes something, and echo the company whose
	// dealing is taken in, which does not have to hear of it again.
	acting int
	// caller is the person behind this request.
	caller Identity
	// itself is on while the application does something of its own that somebody
	// started, and byPerson while another company passes on what a person did.
	itself, byPerson bool
	echo             string
	version          int64
	compiled         *Graph
	root             *Engine
	actor            Identity
	policy           *Policy
	stop             chan struct{}
	stopped          chan struct{}
	mu               sync.RWMutex
	// line holds those who wait to save, and bundle the saves that share a
	// transaction at this moment.
	line line
	// waited closes when a save has its turn that waited long for readers.
	waited atomic.Pointer[chan struct{}]
	bundle *bundle
	opt    Options
	config Config
	model  []Resource
	state  State
	db     *database
	// group holds the companies next to this one, and first what this company
	// knows about the one it follows.
	group      *group
	first      leader
	sharedNews []recentChange
	newsFrom   int
	ranked     ranking
	// door holds who may sign in, when the application asks for that.
	door *book
	// lobby is the same for people outside, who have a book of their own.
	// external marks the engine that only serves their sign-in.
	lobby *Engine
	// hall is the same for the clock at the door, see Door.
	hall     *Engine
	external bool
	// The records a planned extension has to write.
	upgraded *State
}

func load(path string, out any) error {
	b, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	if e = checkFormat(b, out); e == nil {
		e = strictJSON(b, out)
	}
	if e != nil {
		return fmt.Errorf("%s: %w", path, e)
	}
	return nil
}

// Open opens an application. Long lists stay in PostgreSQL, so somebody else
// can save while it reads them. Then it starts again.
func Open(o Options) (*Engine, error) {
	for try := 1; ; try++ {
		var a, begun *Engine
		whole := false
		e := steady(func() (e error) {
			a, e = open(o, &begun, try > 3)
			whole = true
			return e
		})
		if whole {
			return a, e
		}
		if begun != nil {
			begun.Close()
		}
		if e != conflict || try == 8 {
			return nil, e
		}
		time.Sleep(time.Duration(try) * 50 * time.Millisecond)
	}
}

// open does that once, and tells which engine it began with. With alone, the
// others wait with their saves while it reads.
func open(o Options, begun **Engine, alone bool) (*Engine, error) {
	if e := o.alone(); e != nil {
		return nil, e
	}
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
	if o.Tenant != "" && (!ident.MatchString(o.Tenant) || o.DatabaseURL == "" || len(o.Identities) == 0 && o.Password == "" && !o.Accounts) {
		return nil, fmt.Errorf("tenant requires a valid key, PostgreSQL and authentication")
	}
	if len(o.PrivacyKey) != 0 && len(o.PrivacyKey) != 32 || o.Protect && (len(o.PrivacyKey) != 32 && o.KeyDirectory == "" || o.DatabaseURL == "" || o.ReadAPI || o.InitDatabase) {
		return nil, fmt.Errorf("privacy protection requires a 32-byte key and an existing writable database")
	}
	if e := checkAddress(o.Address); e != nil {
		return nil, e
	}
	if o.Release != "" && !releaseLabel.MatchString(o.Release) {
		return nil, fmt.Errorf("invalid release label")
	}
	a := &Engine{opt: o, initialKey: o.PrivacyKey}
	*begun = a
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
	if err := o.Mailer.check(); err != nil {
		return nil, err
	}
	if err := a.checkMarket(); err != nil {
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
		if o.Company != "" && o.firstFile != "" && o.books == "" {
			if e := a.learnBooks(); e != nil {
				return nil, e
			}
		}
		files, e := a.filesWith(o.own)
		if e != nil {
			return nil, e
		}
		a.config, a.model = files.Config, files.Model
	}
	if o.Company != "" {
		a.opt.books = a.config.AccountingCurrency
	}
	a.config.expand()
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
		if o.seed != nil {
			raw = o.seed
		} else if e := load(seed, &raw); e != nil {
			return nil, e
		}
	}
	for name := range raw {
		if !slices.Contains([]string{"events", "pins", "views", "revision"}, name) && !slices.ContainsFunc(a.model, func(r Resource) bool { return name == r.Alias }) {
			return nil, fmt.Errorf("seed.json: unknown collection %q, use a registered resource alias", name)
		}
	}
	s := State{Rows: map[string][]Row{}, Revision: 1, Fired: map[string]bool{}, Events: []Row{}, Feedback: []Feedback{}}
	if o.first != nil {
		s.Taken, s.Follows = o.first.Taken, o.first.Follows
	}
	if o.DatabaseURL == "" {
		s.keepCustom(o.own)
	}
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
	s.ready()
	if len(raw) > 0 {
		if e := a.addRecords(&s); e != nil {
			return nil, e
		}
		if len(a.config.Instalments)+len(a.config.Spreads)+len(a.config.Allowances)+len(a.config.Rulebooks) > 0 {
			s.ready()
			// The parts of a document exist before anything links to them. What
			// cannot be calculated yet is settled again below.
			_ = a.calculateAll(&s)
			s = s.clone()
			if e := a.settled(&s, true, false, false); e != nil {
				return nil, e
			}
		}
		s.ready()
		s = s.clone()
		if e := a.infer(&s); e != nil {
			return nil, e
		}
		if e := a.fillRequired(&s); e != nil {
			return nil, e
		}
		s.ready()
		if e := a.calculateAll(&s); e != nil {
			return nil, e
		}
		s.ready()
		s = s.clone()
		if e := a.settle(&s, true, false); e != nil {
			return nil, e
		}
		s.ready()
	}
	if o.DatabaseURL != "" {
		if o.InitDatabase && o.ImportState {
			s = State{}
			if e := a.loadState(o.File, &s); e != nil {
				return nil, e
			}
			var e error
			if s, e = a.current(s); e != nil {
				return nil, e
			}
			s.Worked = ""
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
			if made := s.custom(); !made.empty() {
				files, e := a.filesWith(made)
				if e != nil {
					return nil, e
				}
				a.config, a.model = files.Config, files.Model
				if e = a.checkModel(); e != nil {
					return nil, e
				}
			}
			// The file itself changes at the next save.
			if s, e = a.current(s); e != nil {
				return nil, e
			}
		} else if !os.IsNotExist(e) {
			return nil, e
		} else {
			s.Worked = a.snapshotModel().digest()
		}
	}
	s.ready()
	letGo := func() {}
	if len(s.index.far) > 0 {
		// Every record was checked when it was saved. Looking at all of them
		// again would read the lists that stay in PostgreSQL.
		a.state = s
		if alone {
			done, e := a.beginDecision()
			if e != nil {
				a.Close()
				return nil, e
			}
			letGo = sync.OnceFunc(done)
			defer letGo()
		}
		s = a.state.clone()
	}
	a.refreshLinks(&s, true)
	if e := a.validate(s); e != nil {
		letGo()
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
	s.ready()
	a.state = s
	letGo()
	a.actor = Identity{User: a.config.DefaultUser, Role: "admin"}
	err = steady(a.checkDefinitions)
	if err == conflict && a.db != nil {
		// Another server saved in the meantime. Take that over and let the
		// others wait while this looks again.
		var done func()
		if done, err = a.beginDecision(); err == nil {
			err = steady(a.checkDefinitions)
			done()
		}
	}
	if err == nil && o.CheckOnly && !o.Trusted && !o.InitDatabase && len(s.index.far) > 0 {
		err = a.checkAll(context.Background())
	}
	if err != nil {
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
	if e := a.openAccounts(); e != nil {
		a.Close()
		return nil, e
	}
	if e := a.openLobby(); e != nil {
		a.Close()
		return nil, e
	}
	if e := a.openHall(); e != nil {
		a.Close()
		return nil, e
	}
	if o.InitDatabase {
		if e := a.scatter(context.Background()); e != nil {
			a.Close()
			return nil, e
		}
	}
	a.gatherWords(nil, true)
	a.first.seen.Store(int64(a.state.Taken))
	a.newsFrom = a.state.Revision
	if !o.InitDatabase && !o.CheckOnly {
		// A company takes over what changed before it does any work.
		if a.follower() && o.seed == nil {
			done, e := a.beginDecision()
			if e != nil {
				a.Close()
				return nil, e
			}
			done()
		}
		a.gatherCompanies()
	}
	if !o.InitDatabase && !o.CheckOnly && o.seed == nil {
		a.startObservation()
		a.startJobs()
		a.endCalls()
		a.startDelivery()
		a.startMail()
		a.startBoxes()
		a.startSigned()
		a.startSchedules()
		a.startAutomations()
		a.startSends()
		a.startMailings()
		a.startRecordings()
		a.startOutsideCalendars()
		a.startDailyRates()
		a.startOutside()
		a.startPaying()
		if o.Portfolio != nil {
			ctx, cancel := context.WithCancel(context.Background())
			a.stopReports = cancel
			a.reportsDone = make(chan struct{})
			go a.reportWorker(ctx, a.reportsDone)
		}
	}
	if a.group != nil {
		// Their work changes what this one holds, so they open when it is ready.
		a.openCompanies()
		if o.seed == nil && !o.ReadAPI {
			a.group.startDealings()
		}
	}
	return a, nil
}
func (a *Engine) Close() {
	defer a.leaveOutside()
	a.Quiet()
	a.ratesRead.close() // It looks in the other companies.
	if a.group != nil {
		a.group.close()
	}
	if a.door != nil && a.opt.group == nil {
		a.door.finish(10 * time.Second)
	}
	if a.lobby != nil && a.opt.group == nil {
		a.lobby.door.finish(10 * time.Second)
	}
	a.pauseIndexes()
	if a.stopReports != nil {
		a.stopReports()
		<-a.reportsDone
		a.stopReports = nil
	}
	a.stopPaying()
	if a.stopOutside != nil {
		a.stopOutside()
		<-a.outsideDone
		a.stopOutside = nil
	}
	if a.stopMailings != nil {
		a.stopMailings()
		<-a.mailingsDone
		a.stopMailings = nil
	}
	if a.stopSends != nil {
		a.stopSends()
		<-a.sendsDone
		a.stopSends = nil
	}
	if a.stopAutomations != nil {
		a.stopAutomations()
		<-a.automationsDone
		a.stopAutomations = nil
	}
	if a.stopSchedules != nil {
		a.stopSchedules()
		<-a.schedulesDone
		a.stopSchedules = nil
	}
	if a.stopRecordings != nil {
		a.stopRecordings()
		a.stopRecordings = nil
	}
	a.thinking.close()
	if a.opt.Calls != nil {
		a.calling.close(a.opt.Calls, a.callRoom)
	}
	a.outsideRead.close()
	if a.stopSigned != nil {
		a.stopSigned()
		<-a.signedDone
		a.stopSigned = nil
	}
	if a.stopBoxes != nil {
		a.stopBoxes()
		<-a.boxesDone
		a.stopBoxes = nil
	}
	a.boxLocks.close()
	if a.stopMail != nil {
		a.stopMail()
		<-a.mailDone
		a.stopMail = nil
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

// named gives a resource the route of its table when it has none of its own.
func (r *Resource) named() {
	if r.Route == "" {
		r.Route = strings.TrimSuffix(r.Table, "_"+r.prefix()) + "s"
	}
}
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
		r.named()
		if slices.Contains([]string{"operator", "context", "measure", "evaluations", "quality", "diagnostics", "checks", "capabilities", "operations", "reports", "actions", "workflows", "improvements", "platform", "plan", "usage", "privacy", "history", "approvals", "changes", "contract", "fields", "snapshot", "revision", "batch", "layouts", "observe", "commands", "live", "language", "mailbox"}, r.Route) || r.Route == "texts" && a.config.Writing != nil {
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
			if f.Chosen && (f.Key != "id" || a.isLine(r.Route)) {
				return fmt.Errorf("only the number of a record can be chosen, not %s", f.Name)
			}
			if f.Pattern != "" {
				if c := browserClass(f.Pattern); c != "" {
					return fmt.Errorf("%s.%s pattern: escape %s inside brackets, browsers reject it otherwise", r.Route, f.Name, c)
				}
				if _, err := regexp.Compile(f.Pattern); err != nil {
					return err
				}
			}
			if f.Signed && (!f.money() || f.Minimum != nil && *f.Minimum >= 0) {
				return fmt.Errorf("%s cannot be signed", f.Name)
			}
			if f.Minimum != nil || f.Maximum != nil || f.MultipleOf != nil {
				if f.Type != "number" && f.Type != "integer" || f.Minimum != nil && f.Maximum != nil && *f.Minimum > *f.Maximum || f.MultipleOf != nil && *f.MultipleOf <= 0 {
					return fmt.Errorf("invalid numeric constraints on %s", f.Name)
				}
			}
			if f.Bare && (f.Type != "string" || len(f.Enum) > 0 || f.Any || f.Many != "" || f.Formula != "" || f.protected()) {
				return fmt.Errorf("%s cannot be a bare code", f.Name)
			}
			if f.Any && (f.Type != "string" || len(f.Enum) > 0 || f.Pattern != "" || f.Formula != "" || f.protected() || f.Unique) {
				return fmt.Errorf("invalid link to any record %s", f.Name)
			}
			if err := a.checkSeveral(r, *f); err != nil {
				return err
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
		if r == nil || !r.hasKey(t.Key) || !r.hasKey(t.Stamp) || t.Require != "" && !r.hasKey(t.Require) || slices.ContainsFunc(t.Clears, func(k string) bool { return !r.hasKey(k) || !r.byKey(k).Optional }) {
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
	if err := a.checkRecords(); err != nil {
		return err
	}
	if err := a.checkOwn(); err != nil {
		return err
	}
	if err := a.checkSavedViews(); err != nil {
		return err
	}
	if err := a.checkOwnPages(); err != nil {
		return err
	}
	if err := a.checkDrawn(); err != nil {
		return err
	}
	if err := a.checkOwnReports(); err != nil {
		return err
	}
	if err := a.checkDiscussions(); err != nil {
		return err
	}
	if err := a.checkAssistant(); err != nil {
		return err
	}
	if err := a.checkCalls(); err != nil {
		return err
	}
	if err := a.checkCanvas(); err != nil {
		return err
	}
	if err := a.checkWriting(); err != nil {
		return err
	}
	if err := a.checkCalendar(); err != nil {
		return err
	}
	if err := a.checkKeepers(); err != nil {
		return err
	}
	if err := a.checkTied(); err != nil {
		return err
	}
	if err := a.checkBlind(); err != nil {
		return err
	}
	if err := a.checkFiles(); err != nil {
		return err
	}
	if err := a.checkMail(); err != nil {
		return err
	}
	if err := a.checkPortal(); err != nil {
		return err
	}
	if err := a.checkActionEmails(); err != nil {
		return err
	}
	if err := a.checkActionWaits(); err != nil {
		return err
	}
	if err := a.checkSchedules(); err != nil {
		return err
	}
	if err := a.checkSupport(); err != nil {
		return err
	}
	if err := a.checkSaveRules(); err != nil {
		return err
	}
	if err := a.checkAutomations(); err != nil {
		return err
	}
	if err := a.checkDailyRates(); err != nil {
		return err
	}
	if err := a.checkInbox(); err != nil {
		return err
	}
	if err := a.checkCompanies(); err != nil {
		return err
	}
	if err := a.checkSignUp(); err != nil {
		return err
	}
	if err := a.checkLocks(); err != nil {
		return err
	}
	if err := a.checkArrangements(); err != nil {
		return err
	}
	if err := a.checkSpreads(); err != nil {
		return err
	}
	if err := a.checkBillings(); err != nil {
		return err
	}
	if err := a.checkTrends(); err != nil {
		return err
	}
	if err := a.checkLifecycles(); err != nil {
		return err
	}
	if err := a.checkFormulas(); err != nil {
		return err
	}
	if err := a.checkInstalments(); err != nil {
		return err
	}
	if err := a.checkInfer(); err != nil {
		return err
	}
	if err := a.checkLines(); err != nil {
		return err
	}
	if err := a.checkPromotions(); err != nil {
		return err
	}
	if err := a.checkOffline(); err != nil {
		return err
	}
	if err := a.checkPaying(); err != nil {
		return err
	}
	if err := a.checkPlans(); err != nil {
		return err
	}
	if err := a.checkCircles(); err != nil {
		return err
	}
	if err := a.checkStages(); err != nil {
		return err
	}
	if err := a.checkRelations(); err != nil {
		return err
	}
	if err := a.checkTrees(); err != nil {
		return err
	}
	if err := a.checkRounds(); err != nil {
		return err
	}
	if err := a.checkClocks(); err != nil {
		return err
	}
	if err := a.checkStructures(); err != nil {
		return err
	}
	if err := a.checkSupply(); err != nil {
		return err
	}
	if err := a.checkRanges(); err != nil {
		return err
	}
	if err := a.checkZone(); err != nil {
		return err
	}
	if err := a.checkStretches(); err != nil {
		return err
	}
	if err := a.checkExtras(); err != nil {
		return err
	}
	if err := a.checkQueues(); err != nil {
		return err
	}
	if err := a.checkProofs(); err != nil {
		return err
	}
	if err := a.checkRulebooks(); err != nil {
		return err
	}
	if err := a.checkCapacity(); err != nil {
		return err
	}
	if err := a.checkLoads(); err != nil {
		return err
	}
	if err := a.checkShares(); err != nil {
		return err
	}
	if err := a.checkAnalyses(); err != nil {
		return err
	}
	if err := a.checkForecasts(); err != nil {
		return err
	}
	if err := a.checkOutlooks(); err != nil {
		return err
	}
	if err := a.checkEnvelopes(); err != nil {
		return err
	}
	if err := a.checkDimensions(); err != nil {
		return err
	}
	if err := a.checkTraces(); err != nil {
		return err
	}
	if err := a.checkCodes(); err != nil {
		return err
	}
	if err := a.checkCombinations(); err != nil {
		return err
	}
	if err := a.checkWeeks(); err != nil {
		return err
	}
	if err := a.checkStatements(); err != nil {
		return err
	}
	if err := a.checkMoves(); err != nil {
		return err
	}
	if err := a.checkMerges(); err != nil {
		return err
	}
	if err := a.checkLookalikes(); err != nil {
		return err
	}
	if err := a.checkImports(); err != nil {
		return err
	}
	if err := a.checkSuggestions(); err != nil {
		return err
	}
	if err := a.checkPrints(); err != nil {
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
	for i := range r.Fields {
		if r.Fields[i].Name == n {
			return &r.Fields[i]
		}
	}
	return nil
}
func (a *Engine) resource(name string) *Resource {
	for i := range a.model {
		if a.model[i].Route == name {
			return &a.model[i]
		}
	}
	return nil
}
func num(x any) int { n, _ := x.(float64); return int(n) }

// A clone shares records and events with its source. Records change through
// edit, which copies one first. Events are replaced and never changed.
func (s State) clone() State {
	c := s
	c.held, c.made, c.draft, c.trial, c.unruled = nil, nil, "", false, false
	c.single, c.follows = false, nil
	c.touched, c.owned = map[string]map[int]bool{}, map[string]bool{}
	c.Rows, c.over = maps.Clone(s.Rows), nil
	c.crowds, c.laid = nil, 0
	if s.scope != nil {
		c.Rows = maps.Clone(s.scope.everything())
		c.scope, c.index = nil, nil
	}
	c.delta, c.receipt, c.pendingCleanup, c.dropped = nil, nil, nil, nil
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
		c.Runs[i].History = slices.Clip(c.Runs[i].History)
	}
	c.Events = slices.Clone(s.Events)
	c.retold, c.recast = maps.Clone(s.retold), maps.Clone(s.recast)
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
		if f.Pattern != "" && !compiled(f.Pattern).MatchString(t) {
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
		return ok && math.Abs(n) < 1e13 && (f.Type != "integer" || n == math.Trunc(n)) && f.minor(n)
	case "boolean":
		_, ok := v.(bool)
		return ok
	}
	return false
}

// because says what is wrong with a value, in words that fit after the name of
// the field. It is empty when the rule has no simple words.
func (f Field) because(v any) string {
	text, isText := v.(string)
	n, isNumber := v.(float64)
	switch {
	case f.check(v):
		return ""
	case v == nil || isText && strings.TrimSpace(text) == "":
		return ": cannot be empty"
	case f.Type == "date":
		return ": must be a day such as 2026-12-31"
	case f.Type == "boolean":
		return ": must be yes or no"
	case f.Type == "string" && isText && f.Limit > 0 && utf8.RuneCountInString(text) > f.Limit:
		return fmt.Sprintf(": can have %d characters at most", f.Limit)
	case f.Type == "string" && isText && len(f.Enum) > 0:
		return ": must be one of " + strings.Join(f.Enum, ", ")
	case (f.Type == "integer" || f.Type == "number") && !isNumber:
		return ": must be a number"
	case isNumber && f.Minimum != nil && n < *f.Minimum:
		return ": must be at least " + plain(*f.Minimum)
	case isNumber && f.Maximum != nil && n > *f.Maximum:
		return ": can be " + plain(*f.Maximum) + " at most"
	case isNumber && f.money() && !f.Signed && n < 0:
		return ": cannot be below zero"
	case isNumber && f.Type == "integer" && n != math.Trunc(n):
		return ": must be a whole number"
	}
	return ""
}

// taken says that a value belongs to another record already.
func (f Field) taken(v any, by string) error {
	if text, ok := v.(string); ok {
		return fmt.Errorf("%s %s is already used by another %s", f.Label, text, by)
	}
	return fmt.Errorf("this %s is already used by another %s", strings.ToLower(f.Label), by)
}

// minor tells whether an amount of money has no more digits than its currency.
func (f Field) minor(n float64) bool {
	if f.CurrencyField != "" {
		return f.Signed || n >= 0
	}
	if !isMoney(f.Unit) {
		return true
	}
	_, ok := minorUnits(n, f.Unit)
	return ok && (f.Signed || n >= 0)
}
func (a *Engine) validate(s State) error {
	if limit := a.opt.MaxResidentRows; limit != 0 {
		n := 0
		for _, rows := range s.Rows {
			// A server leaves a longer list in PostgreSQL. Only a check of the
			// database reads it here.
			if a.db == nil || len(rows) <= a.keeps() {
				n += len(rows)
			}
		}
		if n > limit {
			return fmt.Errorf("resident row budget %d exceeded", limit)
		}
	}
	if s.Fired == nil || s.Revision < 1 || s.Rows == nil {
		return fmt.Errorf("invalid workspace")
	}
	pick := a.affected(s)
	for i := range a.model {
		r := &a.model[i]
		only := pick
		if s.idle != nil && !s.idle[r.Route] {
			only = nil
		} else if (pick != nil || s.idle != nil) && len(pick[r.Route]) == 0 {
			continue // Nothing to check, and there are many lists.
		}
		if e := a.validateRecords(s, r, only); e != nil {
			return e
		}
	}
	return a.checkDocuments(s)
}

// affected lists the records a transaction can have made invalid. That is
// every record it changed, plus the ones that point at a record it removed or
// moved to another parent. Nil means that all records need the check.
func (a *Engine) affected(s State) map[string]map[int]bool {
	if s.touched == nil || s.index == nil {
		return nil
	}
	out := map[string]map[int]bool{}
	add := func(route string, id int) {
		if out[route] == nil {
			out[route] = map[int]bool{}
		}
		out[route][id] = true
	}
	for route, ids := range s.touched {
		r := a.resource(route)
		for id := range ids {
			before, after := s.before(route, id), s.find(route, id)
			if after != nil {
				add(route, id)
			}
			if before == nil {
				continue
			}
			moved := after == nil
			for i := range r.Fields {
				f := &r.Fields[i]
				moved = moved || f.Ref != "" && before[f.Key] != after[f.Key]
			}
			if !moved {
				continue
			}
			for i := range a.model {
				other := &a.model[i]
				for j := range other.Fields {
					if f := &other.Fields[j]; f.Ref == route && (s.idle == nil || s.idle[other.Route]) {
						for _, x := range s.where(other.Route, f.Key, float64(id)) {
							add(other.Route, num(x["id"]))
						}
					}
				}
			}
		}
	}
	return out
}
func (a *Engine) validateRecords(s State, r *Resource, pick map[string]map[int]bool) error {
	known := map[string]bool{}
	for _, f := range a.physical(*r).Fields {
		known[f.Key] = true
	}
	rules := a.creationRules(r.Route)
	unique := map[string]bool{}
	// The first use of a value is fine. A partial check asks the index whether
	// a second record holds it.
	var double map[string]bool
	h, current := s.far(r.Route), 0
	if pick == nil && h != nil && h.comparable(r, rules) {
		double = a.doubles(h, r, rules)
	}
	repeated := func(kind, key string, v any, counts func(Row) bool) bool {
		if double != nil {
			// PostgreSQL compared the stored records. That leaves those that
			// change now, and the ones that only seem to be the same.
			name, _, _ := strings.Cut(kind, "/")
			if _, changed := s.over[r.Route][current]; !changed && !double[name+":"+fmt.Sprint(v)] {
				return false
			}
		} else if pick == nil {
			k := kind + ":" + fmt.Sprint(v)
			seen := unique[k]
			unique[k] = true
			return seen
		}
		n := 0
		if f := r.byKey(key); double != nil && len(f.Within) > 0 {
			// Few records share a link, and many can share a number.
			x := s.find(r.Route, current)
			for _, name := range f.Within {
				if g := r.field(name); g.Ref != "" && x[g.Key] != nil {
					for _, y := range s.where(r.Route, g.Key, x[g.Key]) {
						if y[key] == v && counts(y) {
							n++
						}
					}
					return n > 1
				}
			}
		}
		for _, x := range s.where(r.Route, key, v) {
			if counts(x) {
				n++
			}
		}
		return n > 1
	}
	check := func(x Row) error {
		current = num(x["id"])
		if err := a.enforceState(*r, nil, x, false, ""); err != nil {
			return err
		}
		for _, w := range rules {
			if x[w.Marker] == nil || x[w.ChildParent] == nil {
				continue
			}
			if repeated("marker:"+w.Marker, w.ChildParent, x[w.ChildParent], func(x Row) bool { return x[w.Marker] != nil }) {
				link := strings.ToLower(w.ChildParent)
				for i := range r.Fields {
					if r.Fields[i].Key == w.ChildParent {
						link = strings.ToLower(r.Fields[i].Label)
					}
				}
				return fmt.Errorf("this %s already has a %s", link, strings.ToLower(r.noun()))
			}
		}
		for k := range x {
			if !known[k] {
				return fmt.Errorf("unregistered field %s.%s", r.Table, k)
			}
		}
		id := num(x["id"])
		if id < 1 || num(x["version"]) < 1 {
			return fmt.Errorf("%s: invalid identity", r.Route)
		}
		if e := a.ratesKnown(*r, x); e != nil {
			return e
		}
		for i := range r.Fields {
			f := &r.Fields[i]
			v := x[f.Key]
			if n, ok := v.(float64); ok && f.Formula != "" {
				if e := f.bounds(n); e != nil {
					return e
				}
			}
			if !f.check(v) || !a.currencyValid(*r, *f, x) {
				return fmt.Errorf("invalid %s on %s #%d%s", f.Name, r.Route, id, f.because(v))
			}
			if len(f.Within) > 0 && v != nil {
				group := f.Name
				for _, k := range f.Within {
					group += fmt.Sprintf("/%v", x[r.field(k).Key])
				}
				if repeated(group, f.Key, v, func(y Row) bool {
					return !slices.ContainsFunc(f.Within, func(k string) bool { return y[r.field(k).Key] != x[r.field(k).Key] })
				}) {
					if f.Refusal != "" {
						return errors.New(f.Refusal)
					}
					// Name what they share. What both leave empty says nothing.
					by := strings.ToLower(r.noun())
					var same []string
					for _, k := range f.Within {
						if x[r.field(k).Key] != nil {
							same = append(same, strings.ToLower(r.field(k).Label))
						}
					}
					if len(same) > 0 {
						by += " of this " + strings.Join(same, " and ")
					}
					return f.taken(v, by)
				}
			}
			// What an administrator asks for never stops the application from
			// starting, so that only counts for records that change.
			if f.Unique && v != nil && (f.Own == nil || pick != nil) && repeated(f.Name, f.Key, v, func(Row) bool { return true }) {
				return f.taken(v, strings.ToLower(r.noun()))
			}
			if f.Any && v != nil {
				if route, to := splitRecord(v); a.resource(route) == nil || s.find(route, to) == nil {
					return fmt.Errorf("missing record for %s", f.Name)
				}
			}
			if f.Many != "" {
				for _, id := range several(v) {
					if s.find(f.Many, id) == nil {
						return fmt.Errorf("missing record for %s", f.Name)
					}
				}
			}
			if f.Ref == "" || v == nil {
				continue
			}
			ref := s.find(f.Ref, num(v))
			if ref == nil {
				return fmt.Errorf("missing target for %s", f.Name)
			}
			if f.Derived {
				// The application sets it, such as the invoice that covers a cost.
				continue
			}
			if f.Ref == r.Route {
				// So can two records of a kind, such as somebody and their manager.
				continue
			}
			target := a.resource(f.Ref)
			for j := range target.Fields {
				parent := &target.Fields[j]
				// Two records can well belong to different people, such as the hours of
				// one person on an issue that another looks after.
				if parent.Ref == "" || parent.Ref == f.Ref || parent.Ref == a.config.IdentityResource {
					continue
				}
				for k := range r.Fields {
					own := &r.Fields[k]
					// An optional link left empty, here or on the parent, makes no claim, and
					// neither does a link with a role, such as the account it was booked to.
					// A link that the application sets says nothing about the others.
					if own.Derived || parent.Derived || parent.Loose || own.Optional && x[own.Key] == nil || parent.Optional && own.Optional && ref[parent.Key] == nil {
						continue
					}
					if own.Ref == parent.Ref && own.From == "" && own.Name == r.prefix()+"_"+a.resource(parent.Ref).prefix()+"_fk" && parent.Name == target.prefix()+"_"+a.resource(parent.Ref).prefix()+"_fk" && ref[parent.Key] != x[own.Key] && !a.stayedBehind(s, r, f, parent, own, x, pick == nil) {
						here := "this " + strings.ToLower(r.noun())
						if id := num(x["id"]); id > 0 {
							here = fmt.Sprintf("%s-%d", r.code(), id)
						}
						return fmt.Errorf("%s-%d and %s would belong to different %s", target.code(), num(v), here, strings.ToLower(a.resource(parent.Ref).plural()))
					}
				}
			}
		}
		return nil
	}
	if pick != nil {
		for _, id := range slices.Sorted(maps.Keys(pick[r.Route])) {
			if e := check(s.find(r.Route, id)); e != nil {
				return e
			}
		}
		return nil
	}
	last := 0
	for x := range a.each(&s, r.Route) {
		if id := num(x["id"]); id == last && id > 0 {
			return fmt.Errorf("%s: two records have ID %d", r.Route, id)
		} else {
			last = id
		}
		if e := check(x); e != nil {
			return e
		}
	}
	return nil
}

var patterns sync.Map

func compiled(pattern string) *regexp.Regexp {
	if v, ok := patterns.Load(pattern); ok {
		return v.(*regexp.Regexp)
	}
	re := regexp.MustCompile(pattern)
	patterns.Store(pattern, re)
	return re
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
	// Another server that hears of this gets the conversations as they are now.
	a.eraseTyped(&s, a.namesGone(&s, a.known()))
	a.clean(&s)
	if e := a.moveUp(&s); e != nil {
		return e
	}
	if e := a.settle(&s, false, false); e != nil {
		return e
	}
	broken := a.breaksRules(&s)
	if e := a.queueRuns(&s); e != nil {
		return e
	}
	a.refreshLinks(&s, false)
	if e := a.keepsRules(&s, broken); e != nil {
		return e
	}
	if e := a.informs(&s); e != nil {
		return e
	}
	if e := a.stakesKnown(&s); e != nil {
		return e
	}
	if e := a.partnersKnown(&s); e != nil {
		return e
	}
	if e := a.handOver(&s); e != nil {
		return e
	}
	if e := a.validate(s); e != nil {
		return e
	}
	if e := a.passToFirst(&s); e != nil {
		return e
	}
	s.Revision++
	if a.db != nil {
		if e := a.storeSQL(s); e != nil {
			return e
		}
	} else {
		// PostgreSQL refuses this as well. Without this check a test with a file
		// would not show it.
		for route, ids := range s.touched {
			for id := range ids {
				if s.find(route, id) == nil && s.before(route, id) != nil {
					if e := a.mayRemove(*a.resource(route)); e != nil {
						return e
					}
				}
			}
		}
		if e := a.saveFile(s); e != nil {
			return e
		}
	}
	if a.db == nil && a.commandKey != "" {
		a.repeats = append(a.repeats, answered{a.commandKey, a.commandHash, s.Revision})
		a.repeats = a.repeats[max(0, len(a.repeats)-mostRepeats):]
	}
	if s.receipt != nil && a.db == nil {
		a.remember(a.score(s))
	}
	erased := s.pendingCleanup
	s.pendingCleanup = nil
	s.receipt = nil
	s.retold, s.recast = nil, nil
	dropped := s.dropped
	s.dropped = nil
	dealt := a.dealt(s)
	a.tell(s, erased)
	a.adopt(s)
	after := func() {
		a.dropBlobs(dropped)
		if dealt {
			cmp.Or(a.group, a.opt.group).stir()
		}
	}
	if b := a.bundle; b != nil {
		b.after = append(b.after, after)
	} else {
		after()
	}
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

// saveFile replaces the file of a workspace without a database.
func (a *Engine) saveFile(s State) error {
	file := a.opt.File
	if file == "" {
		return nil
	}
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
	return os.Rename(out.Name(), file)
}
