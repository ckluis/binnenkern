package binnenkern

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
	"golang.org/x/text/unicode/norm"
)

// Accounts lets an application keep its own sign-ins: people with a password
// they chose themselves, and programs with a key. Without it, who may come in
// is only a setting of the server. That setting keeps working next to it.
type Accounts struct {
	// Style is a stylesheet in the public directory. It gives the sign-in pages
	// the look of the application, and everybody can read it.
	Style string `json:"Style,omitempty"`
	// Roles says in a few words what each role is for.
	Roles map[string]RoleNote `json:"Roles,omitempty"`
}
type RoleNote struct {
	Label string
	Note  string `json:"Note,omitempty"`
}

// account is a person or a program that may sign in. The password and the key
// are only here as a hash.
type account struct {
	ID      int    `json:"-"`
	Login   string `json:"-"`
	Name    string `json:"name,omitempty"`
	Program bool   `json:"program,omitempty"`
	Role    string `json:"role"`
	User    int    `json:"user"`
	Team    []int  `json:"team,omitempty"`
	// Companies are those somebody works in, see Identity.
	Companies []string `json:"companies,omitempty"`
	// Party is the customer of somebody from outside, see Portal.
	Party int `json:"party,omitempty"`
	// Secret is the hash of a password, or of the key of a program.
	Secret string `json:"secret,omitempty"`
	// Subject is what the identity provider calls this person.
	Subject string `json:"subject,omitempty"`
	// Provider is who this is for the identity provider of the company, see
	// signOn: its address, and its name for the person.
	Provider string `json:"provider,omitempty"`
	Stopped  bool   `json:"stopped,omitempty"`
	// Failed counts wrong passwords in a row from strange addresses, and Near
	// those from an address this person signed in from. Strangers who guess
	// until the password locks do not lock out the person at the usual place.
	Failed  int        `json:"failed,omitempty"`
	Near    int        `json:"near,omitempty"`
	Created time.Time  `json:"created"`
	Seen    *time.Time `json:"seen,omitempty"`
	Expires *time.Time `json:"expires,omitempty"`
	// Places are the addresses this person signed in from. Attempts from
	// anywhere else cannot keep the person out.
	Places []station `json:"places,omitempty"`
	// Handle is the name under which devices keep the passkeys of this person.
	Handle   string    `json:"handle,omitempty"`
	Passkeys []passkey `json:"passkeys,omitempty"`
	// Single lets the password do without a passkey, although there is one.
	Single bool `json:"single,omitempty"`
	// Listed is what the directory of the company says about this person.
	Listed *listing `json:"listed,omitempty"`
}
type station struct {
	Address string    `json:"address"`
	At      time.Time `json:"at"`
}
type session struct {
	Hash    string    `json:"hash"`
	Account int       `json:"account"`
	Started time.Time `json:"started"`
	Seen    time.Time `json:"seen"`
	Address string    `json:"address"`
	Device  string    `json:"device"`
}

// invitation is a link with which a person sets a password, once.
type invitation struct {
	Hash    string    `json:"hash"`
	Account int       `json:"account"`
	Expires time.Time `json:"expires"`
}
type try struct {
	Login   string    `json:"login"`
	Address string    `json:"address"`
	Known   bool      `json:"known,omitempty"`
	At      time.Time `json:"at"`
}

// accountNote is a line of the log. Nothing in the application changes one.
type accountNote struct {
	ID      int       `json:"-"`
	At      time.Time `json:"at"`
	Account int       `json:"account,omitempty"`
	Who     string    `json:"who,omitempty"`
	By      string    `json:"by,omitempty"`
	What    string    `json:"what"`
	Address string    `json:"address,omitempty"`
	Device  string    `json:"device,omitempty"`
}

const (
	sessionIdle   = 12 * time.Hour
	sessionLife   = 30 * 24 * time.Hour
	seenEvery     = 5 * time.Minute
	invitationFor = 72 * time.Hour
	resetFor      = 24 * time.Hour
	forgotFor     = time.Hour
	keepNotes     = 400 * 24 * time.Hour
	mostSessions  = 20
	mostPlaces    = 10
	// A password that is the only proof needs this length. See NIST SP 800-63B.
	shortestPassword = 15
	longestPassword  = 200
	// From one address five wrong passwords for a login are free. After that
	// every next one waits longer. Strange addresses share a limit as well.
	freeTries    = 5
	strangeTries = 10
	addressTries = 40
	tryWindow    = 15 * time.Minute
	// After this many wrong passwords in a row the password no longer works.
	mostFailures = 100
	keyPrefix    = "bkk_"
)

func (x *account) invited() bool {
	return !x.Program && x.Secret == "" && x.Subject == "" && x.Provider == ""
}
func (x *account) locked() bool { return x.Failed >= mostFailures || x.Near >= mostFailures }

// shut tells whether the password no longer works from where somebody is.
func (x *account) shut(known bool) bool {
	return known && x.Near >= mostFailures || !known && x.locked()
}
func (x *account) live(now time.Time) bool {
	return !x.Stopped && !x.invited() && (x.Expires == nil || now.Before(*x.Expires))
}
func (x *account) knows(address string, now time.Time) bool {
	return slices.ContainsFunc(x.Places, func(p station) bool { return p.Address == address && now.Sub(p.At) < sessionLife })
}

// identity is what the rest of the framework knows about somebody.
func (x *account) identity() Identity {
	return Identity{Login: x.Login, Role: x.Role, User: x.User, Team: slices.Clone(x.Team), Expires: x.Expires, Companies: slices.Clone(x.Companies)}
}

// newToken makes a secret that nobody can guess, and the hash that is kept.
func newToken() (token, hash string) {
	b := make([]byte, 32)
	rand.Read(b)
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, tokenHash(token)
}
func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// A hash of a password takes this much memory and time. Hashing a few at once
// is enough for people, and keeps a flood of attempts from using up the server.
const hashMemory, hashTime = 19 * 1024, 2

var hashing = make(chan struct{}, 4)

func slowly(ctx context.Context, work func()) error {
	select {
	case hashing <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-hashing }()
	work()
	return nil
}
func hashPassword(ctx context.Context, password string) (string, error) {
	salt := make([]byte, 16)
	rand.Read(salt)
	var sum []byte
	if e := slowly(ctx, func() {
		sum = argon2.IDKey([]byte(norm.NFC.String(password)), salt, hashTime, hashMemory, 1, 32)
	}); e != nil {
		return "", e
	}
	b := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=1$%s$%s", hashMemory, hashTime, b.EncodeToString(salt), b.EncodeToString(sum)), nil
}

// passwordFits compares a password with its hash. Without a hash it takes as long,
// so the time of an answer does not tell which logins exist.
func passwordFits(ctx context.Context, password, hash string) (bool, error) {
	parts := strings.Split(hash, "$")
	var memory, rounds uint32
	salt, want := make([]byte, 16), make([]byte, 32)
	real := false
	if len(parts) == 6 && parts[1] == "argon2id" && parts[2] == "v=19" {
		if n, _ := fmt.Sscanf(parts[3], "m=%d,t=%d,p=1", &memory, &rounds); n == 2 && memory >= 8 && memory <= 1<<20 && rounds >= 1 && rounds <= 20 {
			s, e := base64.RawStdEncoding.DecodeString(parts[4])
			h, f := base64.RawStdEncoding.DecodeString(parts[5])
			if e == nil && f == nil && len(s) >= 8 && len(h) == 32 {
				salt, want, real = s, h, true
			}
		}
	}
	if !real {
		memory, rounds = hashMemory, hashTime
	}
	var sum []byte
	if e := slowly(ctx, func() { sum = argon2.IDKey([]byte(norm.NFC.String(password)), salt, rounds, memory, 1, 32) }); e != nil {
		return false, e
	}
	return subtle.ConstantTimeCompare(sum, want) == 1 && real, nil
}

// Passwords of fifteen letters and more that turn up in every leak.
var commonPasswords = strings.Fields(`passwordpassword password1234567 password12345678 password123456789 passw0rdpassw0rd
 qwertyuiop12345 qwertyuiop123456 qwertyuiopasdfgh qwertyuiopasdfghjkl qwertyuiopasdfghjklzxcvbnm 1qaz2wsx3edc4rfv 1q2w3e4r5t6y7u8i
 1q2w3e4r5t6y7u8i9o0p q1w2e3r4t5y6u7i8 zaq12wsxcde34rfv 1qazxsw23edcvfr4 qazwsxedcrfvtgb qazwsxedcrfvtgbyhnujm iloveyouiloveyou iloveyouforever
 iloveyousomuch1 correcthorsebatterystaple correct-horse-battery-staple thisismypassword thisisapassword mypasswordispassword
 changemechangeme changeme1234567 letmeinletmein1 letmeinletmeinletmein administrator123 administrator1234 administrator12345 administratoradministrator
 welcome123456789 welcomewelcome1 trustno1trustno1 asdfghjklasdfghjkl zxcvbnmzxcvbnm1 abcdefghijklmnop abcdefghijklmnopqrstuvwxyz abc123abc123abc123
 111111111111111 000000000000000 123456789012345 1234567890123456 12345678901234567890 123456789123456789 987654321098765 9876543210987654
 football1234567 superman1234567 princess1234567 sunshine1234567 dragon123456789 monkey123456789 jesuschristislord ilovejesuschrist
 donaudampfschiffahrt supercalifragilisticexpialidocious`)

// weakPassword says why a password is refused, or nothing. The length and a
// comparison with known passwords are the only rules. Demands such as one
// capital and one digit make passwords worse.
func weakPassword(password string, names ...string) string {
	if !utf8.ValidString(password) || strings.ContainsFunc(password, unicode.IsControl) {
		return "Use letters, digits, spaces and signs only."
	}
	n := utf8.RuneCountInString(password)
	switch {
	case n < shortestPassword:
		return fmt.Sprintf("Use at least %d characters. Three or four words that do not belong together are easy to remember.", shortestPassword)
	case n > longestPassword || len(password) > 4*longestPassword:
		return fmt.Sprintf("Use at most %d characters.", longestPassword)
	}
	bare := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) {
				return unicode.ToLower(r)
			}
			return -1
		}, s)
	}
	const known = "This password is easy to guess, because many people use it or because it repeats itself. Choose another one."
	low := strings.ToLower(strings.TrimSpace(password))
	if slices.Contains(commonPasswords, low) {
		return known
	}
	runes := []rune(low)
	for period := 1; period <= len(runes)/2; period++ {
		same := true
		for i := period; i < len(runes) && same; i++ {
			same = runes[i] == runes[i-period]
		}
		if same {
			return known
		}
	}
	steps := true
	for i := 2; i < len(runes) && steps; i++ {
		steps = runes[i]-runes[i-1] == runes[1]-runes[0]
	}
	if steps {
		return known
	}
	letters := bare(password)
	for _, name := range names {
		if name = bare(name); name != "" && letters != "" && strings.ReplaceAll(letters, name, "") == "" {
			return "This password is only your name or that of the application. Choose another one."
		}
	}
	return ""
}

var loginName = regexp.MustCompile(`^[a-z0-9][a-z0-9._+-]{0,60}(@[a-z0-9][a-z0-9.-]{1,120})?$`)

// tidyLogin only knows the small letters of ASCII. Other alphabets have letters
// that become one of these, and then two addresses would be one.
func tidyLogin(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, strings.TrimSpace(s))
}

// book keeps the accounts of one application, outside its records. A list of
// records, an export, a history and a report never hold any of it.
type book struct {
	store accountStore
	mu    sync.Mutex
	// people is the list at this version. Another process may have a newer one.
	version int64
	people  []*account
	// closed stays true once an administrator has a password.
	closed bool
	// second are the roles that always need a passkey as well.
	second []string
	// through is the identity provider of the company, and issuers what it said
	// about itself.
	through *signOn
	issuers issuerKnown
	// directory keeps the people up to date, see there.
	directory *directory
	now       func() time.Time
	mailed    sync.WaitGroup
	// name and style belong to the application. The pages for people who are not
	// signed in use them without waiting for it.
	name, style string
}

// finish waits for links that are on their way by email, but not for a mail
// server that does not answer.
func (b *book) finish(most time.Duration) {
	done := make(chan struct{})
	go func() { b.mailed.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(most):
	}
}

func (b *book) time() time.Time {
	if b.now != nil {
		return b.now().UTC()
	}
	return time.Now().UTC()
}

// look reads the session of a request, and the accounts when they changed.
func (b *book) look(ctx context.Context, hash string) (*session, error) {
	version, closed, s, e := b.store.status(ctx, hash)
	if e != nil {
		return nil, e
	}
	b.mu.Lock()
	fresh := version == b.version
	b.closed = b.closed || closed
	b.mu.Unlock()
	if !fresh {
		var people []*account
		var second []string
		var through *signOn
		var from *directory
		if e = b.store.change(ctx, func(t accountTx) error {
			people, e = t.accounts()
			if e == nil {
				version, _, e = t.version()
			}
			if e == nil {
				second, e = t.second()
			}
			if e == nil {
				through, e = t.signOn()
			}
			if e == nil {
				from, e = t.directory()
			}
			return e
		}); e != nil {
			return nil, e
		}
		b.mu.Lock()
		if version > b.version || b.people == nil {
			b.version, b.people, b.second, b.through, b.directory = version, people, second, through, from
		}
		b.mu.Unlock()
	}
	return s, nil
}
func (b *book) list() []*account {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.people
}
func (b *book) find(fits func(*account) bool) *account {
	for _, x := range b.list() {
		if fits(x) {
			return x
		}
	}
	return nil
}

// signins lists everybody who can come in, by a setting or by an account.
func (a *Engine) signins() []Identity {
	root := a.main()
	if root.door == nil {
		return root.opt.Identities
	}
	out := slices.Clone(root.opt.Identities)
	for _, x := range root.door.list() {
		if x.live(root.door.time()) {
			out = append(out, x.identity())
		}
	}
	return out
}

// open tells whether everybody on this computer comes in as an administrator.
// That is only for a local try, before anybody has a password.
func (a *Engine) open() bool {
	if len(a.opt.Identities) > 0 || a.opt.Password != "" || a.opt.Accounts || a.opt.Federation != nil {
		return false
	}
	if a.door == nil {
		return true
	}
	// An address on the internet is no local try.
	if strings.HasPrefix(a.opt.Address, "https://") {
		return false
	}
	a.door.mu.Lock()
	defer a.door.mu.Unlock()
	return !a.door.closed
}

func (a *Engine) checkAccounts() error {
	c := a.config.Accounts
	if c == nil {
		return nil
	}
	if r := a.resource(a.config.IdentityResource); r == nil {
		return fmt.Errorf("accounts need a resource with the people who sign in")
	}
	if c.Style != "" && !regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*\.css$`).MatchString(c.Style) {
		return fmt.Errorf("the style of the sign-in pages is a stylesheet in the public directory")
	}
	for role, n := range c.Roles {
		if _, ok := a.config.Policies[role]; !ok && role != "admin" || n.Label == "" {
			return fmt.Errorf("unknown role or missing label for the accounts of %s", role)
		}
	}
	return nil
}

func checkAddress(s string) error {
	if s == "" {
		return nil
	}
	u, e := url.Parse(s)
	if e != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Scheme != "https" && !(u.Scheme == "http" && (slices.Contains([]string{"localhost", "127.0.0.1"}, u.Hostname()) || strings.HasSuffix(u.Hostname(), ".localhost"))) {
		return fmt.Errorf("the address of the application is its https address without a path")
	}
	return nil
}

// openAccounts opens the accounts, and refuses to start open to everybody when
// there are accounts that the application no longer asks for.
func (a *Engine) openAccounts() error {
	if a.opt.Company != "" {
		// One sign-in opens every company.
		if a.opt.group != nil {
			a.door = a.opt.group.main.door
		}
		return nil
	}
	asked := a.config.Accounts != nil
	if a.opt.Accounts && !asked {
		return fmt.Errorf("the application does not ask for accounts")
	}
	var store accountStore
	if a.db != nil {
		s := &accountTables{db: a.db}
		if !asked {
			if found, e := s.exists(context.Background()); e != nil || !found {
				return e
			}
			if len(a.opt.Identities) == 0 && a.opt.Password == "" {
				return fmt.Errorf("this workspace has accounts, so its application has to ask for them")
			}
			return nil
		}
		if e := s.prepare(context.Background()); e != nil {
			return e
		}
		store = s
	} else {
		f := &accountFile{path: a.accountPath()}
		if !asked {
			if f.exists() && len(a.opt.Identities) == 0 && a.opt.Password == "" {
				return fmt.Errorf("this workspace has accounts, so its application has to ask for them")
			}
			return nil
		}
		store = f
	}
	a.door = &book{store: store, issuers: issuerKnown{reading: make(chan struct{}, 4)}, version: -1, now: a.opt.Now, name: a.config.Name, style: a.config.Accounts.Style}
	if _, e := a.door.look(context.Background(), ""); e != nil {
		a.door = nil
		return e
	}
	for _, id := range a.opt.Identities {
		if a.door.find(func(x *account) bool { return x.Login == strings.ToLower(id.Login) }) != nil {
			a.door = nil
			return fmt.Errorf("%q is in the identities file and has an account", id.Login)
		}
	}
	return nil
}

var errAccount = errors.New("account")

// accountFault is a refusal in words for whoever asked.
type accountFault struct{ text string }

func (e *accountFault) Error() string { return e.text }
func (e *accountFault) Is(x error) bool {
	return x == errAccount
}
func refuse(format string, args ...any) error { return &accountFault{fmt.Sprintf(format, args...)} }

// visitor is who does something, for the log.
type visitor struct {
	login           string
	account         int
	address, device string
}

// waiting says how long somebody has to wait before the next attempt.
type waiting struct{ time.Duration }

func (w waiting) Error() string {
	n := int((w.Duration + time.Minute - 1) / time.Minute)
	if n <= 1 {
		return "Too many attempts. Try again in a minute."
	}
	return fmt.Sprintf("Too many attempts. Try again in %d minutes.", n)
}

const wrongPassword = "This login and password do not match. If you cannot get in, ask an administrator for a new link."

// signIn checks a password and starts a session. Logins that do not exist get
// the same answers, after the same time and with the same limits.
func (b *book) signIn(ctx context.Context, login, password string, v visitor) (token, step string, e error) {
	login = tidyLogin(login)
	key := tokenHash("login:" + login)
	now := b.time()
	var x *account
	known := false
	// The attempt counts before the password is checked. Many at the same time
	// cannot slip through together.
	e = b.store.change(ctx, func(t accountTx) error {
		if e := t.prune(now); e != nil {
			return e
		}
		var e error
		if x, e = t.byLogin(login); e != nil {
			return e
		}
		if x != nil && x.Program {
			x = nil
		}
		known = x != nil && x.knows(v.address, now)
		tries, e := t.tries(key, v.address, now.Add(-24*time.Hour))
		if e != nil {
			return e
		}
		here, strange, total := 0, 0, 0
		var last time.Time
		for _, y := range tries {
			recent := now.Sub(y.At) < tryWindow
			if y.Login == key && y.Address == v.address {
				here++
				if y.At.After(last) {
					last = y.At
				}
			}
			if y.Login == key && !y.Known && recent {
				strange++
			}
			if y.Address == v.address && recent {
				total++
			}
		}
		if here >= freeTries {
			wait := min(tryWindow, time.Minute<<min(here-freeTries, 10))
			if left := wait - now.Sub(last); left > 0 {
				return waiting{left}
			}
		}
		if total >= addressTries || !known && strange >= strangeTries {
			return waiting{tryWindow}
		}
		return t.try(try{key, v.address, known, now})
	})
	if e != nil {
		return "", "", e
	}
	hash := ""
	if x != nil && !x.shut(known) && len(password) <= 4*longestPassword {
		hash = x.Secret
	}
	if len(password) > 4*longestPassword {
		password = ""
	}
	ok, e := passwordFits(ctx, password, hash)
	if e != nil {
		return "", "", e
	}
	better := ""
	if ok && !strings.HasPrefix(hash, fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=1$", hashMemory, hashTime)) {
		if better, e = hashPassword(ctx, password); e != nil {
			return "", "", e
		}
	}
	var refused error
	e = b.store.change(ctx, func(t accountTx) error {
		line := accountNote{At: now, What: "Wrong password", Address: v.address, Device: v.device}
		if x == nil {
			// What was typed may be a password in the wrong place.
			line.What = "Attempt with an unknown login"
			refused = refuse(wrongPassword)
			return t.note(line)
		}
		y, e := t.byID(x.ID)
		if e != nil {
			return e
		}
		line.Account, line.Who = x.ID, x.Login
		// The password may have changed while this one was checked.
		if !ok || y == nil || y.Secret != hash {
			refused = refuse(wrongPassword)
			if y != nil && !y.shut(known) {
				if known {
					y.Near++
				} else {
					y.Failed++
				}
				if y.shut(known) {
					line.What = "Password locked after many wrong attempts"
				}
				if e = t.save(y); e != nil {
					return e
				}
			}
			return t.note(line)
		}
		if !y.live(now) {
			line.What = "Refused, access is stopped"
			refused = refuse("Your access was stopped. Ask an administrator.")
			return t.note(line)
		}
		on, e := t.signOn()
		if e != nil {
			return e
		}
		if on.closes(y) {
			line.What, refused = "Right password, but passwords are closed", on.refusal()
			return t.note(line)
		}
		if better != "" {
			y.Secret = better
		}
		roles, e := t.second()
		if e != nil {
			return e
		}
		if step = y.step(roles); step == "" {
			token, e = b.admit(t, y, v, "Signed in")
			return e
		}
		// The password was right. That is only half of it.
		y.Failed, y.Near = 0, 0
		if e = b.handle(t, y); e != nil {
			return e
		}
		if e = t.save(y); e != nil {
			return e
		}
		if token, e = b.begin(t, step, y.ID, v.address); e != nil {
			return e
		}
		line.What = "Right password, waiting for a passkey"
		return t.note(line)
	})
	if e == nil {
		e = refused
	}
	if e != nil {
		return "", "", e
	}
	return token, step, nil
}

// invitation says for whom a link is, if it still works.
func (b *book) invitation(ctx context.Context, key string) (x *account, e error) {
	e = b.store.change(ctx, func(t accountTx) error {
		x, e = t.linked(tokenHash(key), b.time())
		return e
	})
	return x, e
}

const deadLink = "This link was used already, was replaced by a newer one, or is too old. Ask an administrator for a new one."

// join sets the password of a link, and ends the link and every session.
func (b *book) join(ctx context.Context, key, password string, v visitor, names func(*account) []string) (*account, error) {
	x, e := b.invitation(ctx, key)
	if e != nil {
		return nil, e
	}
	if x == nil {
		return nil, refuse(deadLink)
	}
	if why := weakPassword(password, names(x)...); why != "" {
		return x, refuse("%s", why)
	}
	hash, e := hashPassword(ctx, password)
	if e != nil {
		return x, e
	}
	e = b.store.change(ctx, func(t accountTx) error {
		// Two people with the same link: only the first one gets in.
		y, e := t.linked(tokenHash(key), b.time())
		if e != nil {
			return e
		}
		if y == nil {
			x = nil
			return refuse(deadLink)
		}
		on, e := t.signOn()
		if e != nil {
			return e
		}
		if on.closes(y) {
			return on.refusal()
		}
		y.Secret, y.Failed, y.Near = hash, 0, 0
		if e = t.save(y); e != nil {
			return e
		}
		if e = t.unlink(y.ID); e != nil {
			return e
		}
		if e = t.end(y.ID, "", ""); e != nil {
			return e
		}
		if e = t.forget(tokenHash("login:"+y.Login), ""); e != nil {
			return e
		}
		if y.Role == "admin" {
			if e = t.close(); e != nil {
				return e
			}
		}
		x = y
		return t.note(accountNote{At: b.time(), Account: y.ID, Who: y.Login, By: y.Login, What: "Set a password with a link", Address: v.address, Device: v.device})
	})
	return x, e
}

// newPassword changes the password of somebody who is signed in. The other
// sessions end, and this one goes on under a new name.
func (b *book) newPassword(ctx context.Context, s *session, old, password string, v visitor, names []string) (string, error) {
	x, e := b.ownPassword(ctx, s.Account, old, v)
	if e != nil {
		return "", e
	}
	now := b.time()
	if why := weakPassword(password, names...); why != "" {
		return "", refuse("%s", why)
	}
	if old == password {
		return "", refuse("The new password is the same as the present one.")
	}
	hash, e := hashPassword(ctx, password)
	if e != nil {
		return "", e
	}
	token, id := newToken()
	e = b.store.change(ctx, func(t accountTx) error {
		y, e := t.byID(x.ID)
		if e != nil {
			return e
		}
		if y == nil || !y.live(now) || y.Secret != x.Secret {
			return forbidden
		}
		y.Secret = hash
		if e = t.save(y); e != nil {
			return e
		}
		for _, step := range []func() error{
			func() error { return t.end(y.ID, "", "") },
			func() error { return t.unlink(y.ID) },
			func() error { return t.start(session{id, y.ID, s.Started, now, v.address, v.device}) },
			func() error {
				return t.note(accountNote{At: now, Account: y.ID, Who: y.Login, By: y.Login, What: "Changed the password", Address: v.address, Device: v.device})
			},
		} {
			if e = step(); e != nil {
				return e
			}
		}
		return nil
	})
	return token, e
}

// alter changes one account for an administrator and keeps the rules that hold
// for every change.
func (b *book) alter(ctx context.Context, id int, by visitor, what string, change func(t accountTx, x *account) (string, error)) error {
	now := b.time()
	return b.store.change(ctx, func(t accountTx) error {
		x, e := t.byID(id)
		if e != nil {
			return e
		}
		if x == nil {
			return missing
		}
		was := *x
		more, e := change(t, x)
		if e != nil {
			return e
		}
		weaker := was.Role == "admin" && !was.Stopped && (x.Role != "admin" || x.Stopped)
		if weaker && by.account == id {
			return refuse("Another administrator has to do this for you.")
		}
		if weaker && was.live(now) {
			all, e := t.accounts()
			if e != nil {
				return e
			}
			if !slices.ContainsFunc(all, func(y *account) bool { return y.ID != id && y.Role == "admin" && y.live(now) && !y.shut(true) }) {
				return refuse("This is the last administrator. Give somebody else that role first.")
			}
		}
		if e = t.save(x); e != nil {
			return e
		}
		if x.Role != was.Role || x.Stopped != was.Stopped || !slices.Equal(x.Team, was.Team) || !slices.Equal(x.Companies, was.Companies) || len(x.Passkeys) != len(was.Passkeys) {
			if e = t.end(id, "", ""); e != nil {
				return e
			}
		}
		if x.Stopped {
			if e = t.unlink(id); e != nil {
				return e
			}
		}
		if what+more == "" {
			// The change wrote its own lines, or nobody would notice it.
			return nil
		}
		return t.note(accountNote{At: now, Account: id, Who: x.Login, By: by.login, What: what + more, Address: by.address, Device: by.device})
	})
}

func dropPasskeys(_ accountTx, x *account) (string, error) {
	x.Passkeys, x.Single = nil, false
	return "", nil
}

// require decides whether a role always needs a passkey as well.
func (b *book) require(ctx context.Context, role, label string, on bool, by visitor, mine string) error {
	return b.store.change(ctx, func(t accountTx) error {
		roles, e := t.second()
		if e != nil {
			return e
		}
		if slices.Contains(roles, role) == on {
			return nil
		}
		what := " no longer needs a passkey"
		roles = slices.DeleteFunc(slices.Clone(roles), func(s string) bool { return s == role })
		if on {
			what = " now always needs a passkey"
			roles = append(roles, role)
			all, e := t.accounts()
			if e != nil {
				return e
			}
			for _, x := range all {
				if x.Program || x.Role != role {
					continue
				}
				if x.ID == by.account && len(x.Passkeys) == 0 {
					return refuse("Add a passkey to your own sign-in first. Otherwise you are the first one who cannot go on.")
				}
				// Who came in with only a password comes in again.
				if e = t.end(x.ID, "", mine); e != nil {
					return e
				}
			}
		}
		if e = t.setSecond(roles); e != nil {
			return e
		}
		return t.note(accountNote{At: b.time(), Who: by.login, Account: by.account, By: by.login, What: label + what, Address: by.address, Device: by.device})
	})
}

// link makes a new link for an account. An older one stops working.
func (b *book) link(ctx context.Context, id int, by visitor, during time.Duration, what string) (token string, e error) {
	token, hash := newToken()
	e = b.store.change(ctx, func(t accountTx) error {
		x, e := t.byID(id)
		if e != nil {
			return e
		}
		if x == nil || x.Program || x.Subject != "" {
			return missing
		}
		if x.Stopped {
			return refuse("Let this person back in first.")
		}
		on, e := t.signOn()
		if e != nil {
			return e
		}
		if on.closes(x) {
			return refuse("%s signs in with %s and needs no password.", cmpOr(x.Name, x.Login), on.Name)
		}
		if e = t.unlink(id); e != nil {
			return e
		}
		if e = t.link(invitation{hash, id, b.time().Add(during)}); e != nil {
			return e
		}
		return t.note(accountNote{At: b.time(), Account: id, Who: x.Login, By: by.login, What: what, Address: by.address, Device: by.device})
	})
	return token, e
}

// add makes an account.
func (b *book) add(ctx context.Context, x *account, by visitor, what string) error {
	x.Created = b.time()
	return b.store.change(ctx, func(t accountTx) error {
		all, e := t.accounts()
		if e != nil {
			return e
		}
		for _, y := range all {
			switch {
			case y.Login == x.Login:
				return refuse("%s is already in use.", x.Login)
			case x.Subject != "" && y.Subject == x.Subject:
				return refuse("Somebody else has this name at the identity provider.")
			case !x.Program && !y.Program && y.User == x.User:
				return refuse("This person already has a sign-in: %s.", y.Login)
			}
		}
		if e = t.save(x); e != nil {
			return e
		}
		if x.Subject != "" && x.Role == "admin" {
			if e = t.close(); e != nil {
				return e
			}
		}
		return t.note(accountNote{At: x.Created, Account: x.ID, Who: x.Login, By: by.login, What: what, Address: by.address, Device: by.device})
	})
}

// Invite prepares the sign-in of a person who has a record, and returns the
// address where the person sets a password. For somebody who has a sign-in it
// makes a new link. It is the way back in when no administrator can.
func (a *Engine) Invite(login, role string, user int) (string, error) {
	b := a.door
	if b == nil {
		return "", fmt.Errorf("the application does not ask for accounts")
	}
	if a.opt.Federation != nil {
		return "", fmt.Errorf("the identity provider checks who signs in here")
	}
	ctx := context.Background()
	login = tidyLogin(login)
	by := visitor{login: "the server"}
	if _, e := b.look(ctx, ""); e != nil {
		return "", e
	}
	during := resetFor
	x := b.find(func(x *account) bool { return x.Login == login && !x.Program })
	if x == nil {
		if user == 0 {
			user = a.config.DefaultUser
		}
		x = &account{Login: login, Name: a.userName(user), Role: role, User: user}
		if e := a.checkAccount(x); e != nil {
			return "", e
		}
		if e := b.add(ctx, x, by, "Invited as "+a.roleLabel(role)); e != nil {
			return "", e
		}
		during = invitationFor
	} else if x.Stopped {
		if e := b.alter(ctx, x.ID, by, "Let back in", func(_ accountTx, x *account) (string, error) { x.letIn(); return "", nil }); e != nil {
			return "", e
		}
	}
	// Whoever runs this may have lost the device with the passkeys too.
	if len(x.Passkeys) > 0 {
		if e := b.alter(ctx, x.ID, by, "Passkeys removed", dropPasskeys); e != nil {
			return "", e
		}
	}
	token, e := b.link(ctx, x.ID, by, during, "Got a link to set a password")
	if e != nil {
		return "", e
	}
	return a.joinAddress(cmpOr(a.opt.Address, "http://localhost"), token), nil
}
func (a *Engine) joinAddress(base, token string) string {
	return base + "/" + a.opt.AppPrefix + "/join?key=" + token
}

// checkAccount refuses a login, role or person that cannot be.
func (a *Engine) checkAccount(x *account) error {
	if !loginName.MatchString(x.Login) || x.Login == "demo" {
		return refuse("Use an email address or a short name for the login, such as ann or ann@example.com.")
	}
	if slices.ContainsFunc(a.opt.Identities, func(id Identity) bool { return strings.EqualFold(id.Login, x.Login) }) {
		return refuse("%s is already in use.", x.Login)
	}
	if _, ok := a.config.Policies[x.Role]; !ok && x.Role != "admin" {
		return refuse("Choose a role.")
	}
	if x.User < 1 || a.state.find(a.config.IdentityResource, x.User) == nil {
		return refuse("Choose a person.")
	}
	for _, id := range x.Team {
		if a.state.find(a.config.IdentityResource, id) == nil {
			return refuse("Choose people for the team.")
		}
	}
	return nil
}
func (a *Engine) roleLabel(role string) string {
	if c := a.config.Accounts; c != nil && c.Roles[role].Label != "" {
		return c.Roles[role].Label
	}
	if role == "admin" {
		return a.say("Administrator")
	}
	s := strings.ReplaceAll(role, "_", " ")
	return strings.ToUpper(s[:min(1, len(s))]) + s[min(1, len(s)):]
}
func (a *Engine) roleNames() []string {
	out := slices.Sorted(maps.Keys(a.config.Policies))
	slices.SortStableFunc(out, func(x, y string) int { return strings.Compare(a.roleLabel(x), a.roleLabel(y)) })
	return append([]string{"admin"}, out...)
}

// complain keeps what went wrong inside for the log of the server, and gives
// the person words that say nothing about it.
func complain(e error) string {
	var w waiting
	switch {
	case errors.Is(e, errAccount), errors.As(e, &w):
		return e.Error()
	case errors.Is(e, missing):
		return "This sign-in does not exist any more."
	case errors.Is(e, forbidden):
		return "Your session has ended. Sign in again."
	}
	log.Print("accounts: ", e)
	return "That did not work. Try again in a moment."
}
