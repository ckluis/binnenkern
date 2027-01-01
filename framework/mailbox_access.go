package binnenkern

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/mail"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// mailApp is the application of a company as a provider of mail knows it. The
// company registers it there itself, and an administrator gives its two codes.
type mailApp struct {
	Client string `json:"client"`
	// Secret is encrypted. Local says that the key for it is a file of this
	// server and not the privacy key of the installation.
	Secret string `json:"secret"`
	Local  bool   `json:"local,omitempty"`
	// Tenant is the company at Microsoft, when the application is only for it.
	Tenant string    `json:"tenant,omitempty"`
	At     time.Time `json:"at"`
	By     string    `json:"by,omitempty"`
}

// mailAccess lets one mailbox read the emails of the person who signed in at
// the provider. It is not a record: no list, export, history or answer of the
// interface has it.
type mailAccess struct {
	Provider string `json:"provider"`
	Client   string `json:"client"`
	// Address is what the provider says that this mailbox is.
	Address string `json:"address"`
	// Send tells that emails also leave through it, and Able that the provider
	// would take them. After somebody chose only to read, the provider can still
	// allow more than this application does.
	Send bool `json:"send,omitempty"`
	Able bool `json:"able,omitempty"`
	// From is the moment before which nothing is read, and Days how it was
	// chosen.
	From time.Time `json:"from"`
	Days int       `json:"days"`
	// User is who signed in. The mailbox is read as long as they are in it.
	User  int       `json:"user"`
	Token string    `json:"token"`
	Local bool      `json:"local,omitempty"`
	At    time.Time `json:"at"`
	// Reached is how far an earlier sign-in for the same address had read, so
	// nothing between the two is missed.
	Reached []int64 `json:"reached,omitempty"`
	// Since is before when it takes nothing in, when that is not the same moment:
	// an email with an older date can still arrive.
	Since []int64 `json:"since,omitempty"`
	// Owed is what the ones before had not read yet, for the inbox and for what
	// was sent.
	Owed []mailOwed `json:"owed,omitempty"`
	// Later holds emails that the provider did not hand over. Reading went on
	// after them, and they are tried again for a week.
	Later map[string]mailLater `json:"later,omitempty"`
	// Ended tells that it is over, and Why when that is not the provider's doing.
	// Left says that the provider confirmed the end.
	Ended bool   `json:"ended,omitempty"`
	Why   string `json:"why,omitempty"`
	Left  bool   `json:"left,omitempty"`
	// Renewing is until when one server has the sign-in renewed. A provider can
	// take it back when two of them bring the same one.
	Renewing time.Time `json:"renewing,omitzero"`
}

// mailOwed starts where a sign-in stopped, and is over when a later one has read
// up to Until. At is when the sign-in that ended began, and nothing when it
// still worked. Days are the ones that somebody had chosen then.
type mailOwed struct {
	From  int64 `json:"from"`
	Until int64 `json:"until"`
	At    int64 `json:"at,omitempty"`
	Days  int   `json:"days"`
}

// mailLater is such an email, and when it was given up on first.
type mailLater struct {
	At    time.Time `json:"at"`
	Read  bool      `json:"read,omitempty"`
	Since time.Time `json:"since"`
	// From is before when it is left out, like Reached for the others.
	From time.Time `json:"from"`
}

// mailBook holds both for one company.
type mailBook struct {
	Apps  map[string]*mailApp `json:"apps"`
	Boxes map[int]*mailAccess `json:"boxes"`
}

// mailSigned keeps the book of a company at hand, and the short passes that
// the providers gave. Those are never saved.
type mailSigned struct {
	mu    sync.Mutex
	book  *mailBook
	read  time.Time
	ready bool // the table is there

	work    sync.Mutex
	passing map[int]*sync.Mutex // one for each mailbox, so a slow provider holds up no other
	passes  map[int]mailPass
	folders map[string]*signedFolderState
	rests   map[string]time.Time // until when a provider asked to wait
	running map[int]bool
	wake    chan struct{}
}

// signedFolderState is what a server remembers of one folder between rounds.
type signedFolderState struct {
	done map[string]time.Time // read, and when it came in
	bad  map[string]int       // how often it could not be read
	wide time.Time            // when the last week was compared
	more bool                 // something of that week waits for the next round
}
type mailPass struct {
	token string
	until time.Time
	at    time.Time // of the access it belongs to
}

const mailBookTable = "mailbox_access"

func readMailBook(raw []byte) (*mailBook, error) {
	b := &mailBook{}
	if len(raw) > 0 {
		if e := json.Unmarshal(raw, b); e != nil {
			return nil, fmt.Errorf("the sign-ins of the mailboxes cannot be read")
		}
	}
	if b.Apps == nil {
		b.Apps = map[string]*mailApp{}
	}
	if b.Boxes == nil {
		b.Boxes = map[int]*mailAccess{}
	}
	return b, nil
}

// mailBook reads it. Nobody changes what it returns.
func (a *Engine) mailBook() (*mailBook, error) {
	a = a.main()
	c := &a.signedMail
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.book != nil && time.Since(c.read) < connectionFor {
		return c.book, nil
	}
	raw, e := a.mailBookRaw()
	if e != nil {
		return nil, e
	}
	b, e := readMailBook(raw)
	if e == nil {
		c.book, c.read = b, time.Now()
	}
	return b, e
}
func (a *Engine) mailBookRaw() ([]byte, error) {
	c := &a.signedMail
	if a.db == nil {
		path := a.besideFile("mailboxes.json")
		if path == "" {
			if c.book == nil {
				return nil, nil
			}
			return encode(c.book), nil
		}
		raw, e := os.ReadFile(path)
		if os.IsNotExist(e) {
			e = nil
		}
		return raw, e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	table := a.db.schema + mailBookTable
	if !c.ready {
		if e := a.db.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&c.ready); e != nil || !c.ready {
			return nil, e
		}
	}
	var raw []byte
	e := a.db.QueryRowContext(ctx, "SELECT body FROM "+table).Scan(&raw)
	if e == sql.ErrNoRows {
		e = nil
	}
	return raw, e
}

// changeMailBook changes what is saved now, also when another server changed it
// a moment ago. What is encrypted meanwhile goes by key: another server may have
// changed the privacy key, and this one does not know it yet.
func (a *Engine) changeMailBook(change func(b *mailBook, key *Engine) error) error {
	a = a.main()
	c := &a.signedMail
	c.mu.Lock()
	defer c.mu.Unlock()
	var b *mailBook
	if a.db == nil {
		raw, e := a.mailBookRaw()
		if e != nil {
			return e
		}
		if b, e = readMailBook(raw); e != nil {
			return e
		}
		if e = change(b, a); e != nil {
			return e
		}
		if path := a.besideFile("mailboxes.json"); path != "" {
			if e = ownFile(path, encode(b)); e != nil {
				return e
			}
		}
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		table := a.db.schema + mailBookTable
		tx, e := a.db.BeginTx(ctx, nil)
		if e != nil {
			return e
		}
		defer tx.Rollback()
		if !c.ready {
			if _, e = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", table); e != nil {
				return e
			}
			if _, e = tx.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS "+table+"(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),body jsonb NOT NULL)"); e != nil {
				return e
			}
		}
		if _, e = tx.ExecContext(ctx, "INSERT INTO "+table+"(body) VALUES('{}') ON CONFLICT(singleton) DO NOTHING"); e != nil {
			return e
		}
		var raw []byte
		if e = tx.QueryRowContext(ctx, "SELECT body FROM "+table+" FOR UPDATE").Scan(&raw); e != nil {
			return e
		}
		if b, e = readMailBook(raw); e != nil {
			return e
		}
		key := &Engine{config: a.config, opt: a.opt, db: a.db}
		if len(key.opt.PrivacyKey) > 0 {
			if e = key.resolveKey(ctx, tx); e != nil {
				return e
			}
		}
		if e = change(b, key); e != nil {
			return e
		}
		if _, e = tx.ExecContext(ctx, "UPDATE "+table+" SET body=$1", string(encode(b))); e != nil {
			return e
		}
		if e = tx.Commit(); e != nil {
			return e
		}
		c.ready = true
	}
	c.book, c.read = b, time.Now()
	return nil
}

// appSecret and accessToken encrypt or read what a provider gave. Each belongs
// to its place, so nobody uses it elsewhere by moving it in the database.
func (a *Engine) appSecret(provider string, x *mailApp, value string, seal bool) (string, error) {
	return a.sealed("mailbox/app/"+provider+"/"+x.Client, x.Local, value, seal)
}
func (a *Engine) accessToken(box int, x *mailAccess, value string, seal bool) (string, error) {
	return a.sealed(fmt.Sprintf("mailbox/%d/%s/%s/%s", box, x.Provider, x.Client, strings.ToLower(x.Address)), x.Local, value, seal)
}

// rotateMailBook encrypts both again when the privacy key changes.
func (a *Engine) rotateMailBook(ctx context.Context, tx *sql.Tx, next *Engine) error {
	table, ready := a.db.schema+mailBookTable, false
	if e := tx.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&ready); e != nil || !ready {
		return e
	}
	var raw []byte
	if e := tx.QueryRowContext(ctx, "SELECT body FROM "+table+" FOR UPDATE").Scan(&raw); e != nil {
		if e == sql.ErrNoRows {
			return nil
		}
		return e
	}
	b, e := readMailBook(raw)
	if e != nil {
		return e
	}
	// What could not be read before cannot be read after it either, and the
	// page says so.
	for id, x := range b.Apps {
		if v, e := a.appSecret(id, x, x.Secret, false); e == nil && !x.Local {
			if x.Secret, e = next.appSecret(id, x, v, true); e != nil {
				return e
			}
		}
	}
	for id, x := range b.Boxes {
		if v, e := a.accessToken(id, x, x.Token, false); e == nil && !x.Local {
			if x.Token, e = next.accessToken(id, x, v, true); e != nil {
				return e
			}
		}
	}
	_, e = tx.ExecContext(ctx, "UPDATE "+table+" SET body=$1", string(encode(b)))
	return e
}

// signedIn is how a mailbox is connected, or nothing. A mailbox in the mail
// settings of the server goes by those.
func (a *Engine) signedIn(box int) (*mailAccess, error) {
	b, e := a.mailBook()
	if e != nil {
		return nil, e
	}
	return b.Boxes[box], nil
}

// inSettings tells whether the server itself knows how to reach a mailbox.
func (a *Engine) inSettings(address string) bool {
	set := a.main().opt.Mailer
	return set != nil && slices.ContainsFunc(set.Boxes, func(b BoxServer) bool { return strings.EqualFold(b.Address, address) })
}

// leavesBy tells whether emails of a mailbox leave: through the sign-in, or
// else through the mail server. One that is only read sends nothing at all.
func (a *Engine) leavesBy(box Row) (signed *mailAccess, leaves bool, e error) {
	server := a.main().opt.Mailer != nil
	if box == nil || a.inSettings(argString(box, a.post().address)) {
		return nil, server, nil
	}
	x, e := a.signedIn(num(box["id"]))
	if e != nil || x == nil {
		return nil, server && e == nil, e
	}
	return x, x.Send, nil
}

// leavesFrom tells the same about the record an email is about.
func (a *Engine) leavesFrom(route string, id int) bool {
	_, ok, e := a.leavesBy(a.post().letterBox(route, id))
	return ok && e == nil
}

var (
	errSignedOut = errors.New("signed out")
	mailCodes    = regexp.MustCompile(`^[\x21-\x7e]{8,300}$`)
	mailTenants  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,99}$`)
)

// signOutText is what stands at the mailbox when a sign-in ended.
func signOutText(p *mailMaker) string {
	return "The sign-in with " + p.name + " has ended. Sign in again."
}

// boxPassing is the lock for the pass of one mailbox.
func (c *mailSigned) boxPassing(box int) *sync.Mutex {
	c.work.Lock()
	defer c.work.Unlock()
	if c.passing == nil {
		c.passing, c.passes = map[int]*sync.Mutex{}, map[int]mailPass{}
	}
	if c.passing[box] == nil {
		c.passing[box] = &sync.Mutex{}
	}
	return c.passing[box]
}

// unsealed reads something encrypted from the book. When that fails, the privacy
// key may just have changed, so it looks once more at both.
func (a *Engine) unsealed(read func(b *mailBook) (string, error)) (string, error) {
	b, e := a.mailBook()
	if e != nil {
		return "", e
	}
	text, e := read(b)
	if e == nil || errors.Is(e, errSignedOut) {
		return text, e
	}
	c := &a.signedMail
	c.mu.Lock()
	c.read = time.Time{}
	c.mu.Unlock()
	if f := a.looks(func(*post) {}); f != nil {
		return "", e
	}
	if b, f := a.mailBook(); f == nil {
		return read(b)
	}
	return "", e
}

// appCodes gives the application as a provider knows it, with its secret.
func (a *Engine) appCodes(p *mailMaker, client string) (app *mailApp, secret string, e error) {
	secret, e = a.unsealed(func(b *mailBook) (string, error) {
		if app = b.Apps[p.id]; app == nil || app.Client != client {
			return "", errSignedOut
		}
		return a.appSecret(p.id, app, app.Secret, false)
	})
	if e != nil && !errors.Is(e, errSignedOut) {
		e = fmt.Errorf("The code of the application at %s cannot be read any more. An administrator can give it again.", p.name)
	}
	return
}

// renewFor is longer than a provider can take to renew a sign-in.
const renewFor = 40 * time.Second

// takeSignIn gives the sign-in of a mailbox to renew. Of several servers one at
// a time has it, until mark at most. The others wait, and then find the newest.
func (a *Engine) takeSignIn(ctx context.Context, p *mailMaker, box int, x *mailAccess) (token string, mark time.Time, e error) {
	closed := fmt.Errorf("This server cannot read the sign-in of this mailbox. Sign in again when this stays.")
	of := func(b *mailBook) (*mailAccess, error) {
		if y := b.Boxes[box]; y != nil && y.At.Equal(x.At) && !y.Ended {
			return y, nil
		}
		return nil, errSignedOut
	}
	if a.db == nil {
		token, e = a.unsealed(func(b *mailBook) (string, error) {
			y, e := of(b)
			if e != nil {
				return "", e
			}
			return a.accessToken(box, y, y.Token, false)
		})
		if e != nil && !errors.Is(e, errSignedOut) {
			e = closed
		}
		return
	}
	for {
		busy := false
		now := time.Now()
		// The servers can have other clocks, and the database has one.
		if e := a.db.QueryRowContext(ctx, "SELECT clock_timestamp()").Scan(&now); e != nil {
			return "", mark, fmt.Errorf("%s cannot be reached.", p.name)
		}
		mark = now.Add(renewFor).Round(0)
		e = a.changeMailBook(func(b *mailBook, key *Engine) error {
			y, e := of(b)
			if e != nil {
				return e
			}
			// A time that is too far away is of a server with another clock.
			if busy = y.Renewing.After(now) && y.Renewing.Before(now.Add(2*renewFor)); busy {
				return conflict
			}
			if token, e = key.accessToken(box, y, y.Token, false); e != nil {
				return closed // Another server may be able to, so this does not end it.
			}
			y.Renewing = mark
			return nil
		})
		if !busy {
			return
		}
		select {
		case <-ctx.Done():
			return "", mark, fmt.Errorf("%s cannot be reached.", p.name)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// mailToken gives a pass for the provider, and asks for a new one when the old
// one is over or was refused.
func (a *Engine) mailToken(ctx context.Context, box int, x *mailAccess, refused string) (string, error) {
	a = a.main()
	c := &a.signedMail
	one := c.boxPassing(box)
	one.Lock()
	defer one.Unlock()
	c.work.Lock()
	y, ok := c.passes[box]
	c.work.Unlock()
	if ok && y.at.Equal(x.At) && y.token != refused && time.Now().Before(y.until) {
		return y.token, nil
	}
	p := mailMakerOf(x.Provider)
	if p == nil {
		return "", errSignedOut
	}
	app, secret, e := a.appCodes(p, x.Client)
	if e != nil {
		return "", e
	}
	token, mark, e := a.takeSignIn(ctx, p, box, x)
	if e != nil {
		return "", e
	}
	got, e := a.askToken(ctx, p, app, secret, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}, "scope": {strings.Join(p.scopes(x.Send), " ")}})
	renewed := ""
	if e == nil && got.Refresh != token {
		renewed = got.Refresh
	}
	if renewed != "" || !mark.IsZero() {
		// The provider can replace it. Losing the new one would end the sign-in
		// later.
		if e := a.changeMailBook(func(b *mailBook, key *Engine) (e error) {
			y := b.Boxes[box]
			if y == nil || !y.At.Equal(x.At) {
				return nil
			}
			if y.Renewing.Equal(mark) {
				y.Renewing = time.Time{}
			}
			if renewed != "" && !y.Ended {
				y.Token, e = key.accessToken(box, y, renewed, true)
			}
			return
		}); e != nil && renewed != "" {
			log.Printf("Mailbox %d: the renewed sign-in could not be saved", box)
		}
	}
	if e != nil {
		return "", e
	}
	c.work.Lock()
	c.passes[box] = mailPass{got.Access, time.Now().Add(got.lasts()), x.At}
	c.work.Unlock()
	return got.Access, nil
}

// withPass does something at the provider, once more with a new pass when it
// refuses the old one.
func (a *Engine) withPass(ctx context.Context, box int, x *mailAccess, work func(pass string) error) error {
	token, e := a.mailToken(ctx, box, x, "")
	if e != nil {
		return e
	}
	e = work(token)
	if no := (&mailRefusal{}); errors.As(e, &no) && no.code == 401 {
		if token, e = a.mailToken(ctx, box, x, token); e != nil {
			return e
		}
		if e = work(token); errors.As(e, &no) && no.code == 401 {
			return errSignedOut
		}
	}
	return e
}

// endAccess remembers that somebody has to sign in again.
func (a *Engine) endAccess(box int, x *mailAccess) error {
	return a.changeMailBook(func(b *mailBook, _ *Engine) error {
		if y := b.Boxes[box]; y != nil && y.At.Equal(x.At) {
			y.Ended = true
		}
		return nil
	})
}

// leaveMail forgets how a mailbox is connected and takes the access back at the
// provider. It tells whether the provider confirmed that.
func (a *Engine) leaveMail(ctx context.Context, box int) (provider string, confirmed bool, e error) {
	a = a.main()
	x, token := (*mailAccess)(nil), ""
	if e = a.changeMailBook(func(b *mailBook, key *Engine) error {
		if x = b.Boxes[box]; x == nil {
			return missing
		}
		delete(b.Boxes, box)
		if x.Token != "" {
			token, _ = key.accessToken(box, x, x.Token, false)
		}
		return nil
	}); e != nil {
		return "", false, e
	}
	return x.Provider, x.Left || a.takesBack(ctx, box, x, token), nil
}

// gaveUp ends an access because of what happened here: whoever signed in may no
// longer read the mailbox. The reason stays on its page.
func (a *Engine) gaveUp(ctx context.Context, box int, x *mailAccess, why string) error {
	token := ""
	if e := a.changeMailBook(func(b *mailBook, key *Engine) error {
		if y := b.Boxes[box]; y != nil && y.At.Equal(x.At) && y.Token != "" {
			token, _ = key.accessToken(box, y, y.Token, false)
			y.Token, y.Ended, y.Why = "", true, why
		}
		return nil
	}); e != nil || token == "" {
		return e
	}
	if !a.takesBack(ctx, box, x, token) {
		return nil
	}
	return a.changeMailBook(func(b *mailBook, _ *Engine) error {
		if y := b.Boxes[box]; y != nil && y.At.Equal(x.At) {
			y.Left = true
		}
		return nil
	})
}

// takesBack ends an access at the provider that is gone from the book already.
// The provider ends everything of one address together, so not when another
// mailbox lives by the same.
func (a *Engine) takesBack(ctx context.Context, box int, x *mailAccess, token string) bool {
	c := &a.signedMail
	c.work.Lock()
	delete(c.passes, box)
	c.work.Unlock()
	p := mailMakerOf(x.Provider)
	if token == "" || p == nil || a.alsoUsed(p, x.Address) {
		return false
	}
	return a.withdraw(context.WithoutCancel(ctx), p, token)
}

// alsoUsed tells whether a mailbox here or in another company lives by an
// address at a provider, or by any address when it is not known. When a company
// cannot say, it counts as yes.
func (a *Engine) alsoUsed(p *mailMaker, address string) bool {
	all := []*Engine{a}
	if g := cmp.Or(a.group, a.opt.group); g != nil {
		all = []*Engine{g.main}
		g.mu.Lock()
		all = slices.AppendSeq(all, maps.Values(g.members))
		g.mu.Unlock()
		// While the companies are opening, nobody knows yet.
		if w := g.words.Load(); w == nil || len(all) < len(*w) {
			return true
		}
	}
	return slices.ContainsFunc(all, func(m *Engine) bool {
		b, e := m.mailBook()
		return e != nil || slices.ContainsFunc(mailValues(b.Boxes), func(y *mailAccess) bool {
			return y.Provider == p.id && y.Token != "" && (address == "" || strings.EqualFold(y.Address, address))
		})
	})
}

// mayStill tells why a mailbox may not be read with a sign-in any more, or
// nothing. The caller holds the engine.
func (a *Engine) mayStill(p *post, box Row, x *mailAccess) string {
	switch {
	case x.Why != "":
		return x.Why
	case mailMakerOf(x.Provider) == nil || x.Ended:
		return "The sign-in has ended. Sign in again."
	case !strings.EqualFold(argString(box, p.address), x.Address):
		return "The address of this mailbox changed. Sign in again."
	case !a.maySign(p, num(box["id"]), x.User):
		return signerLeft
	}
	return ""
}

const signerLeft = "Whoever signed in is no longer in this mailbox. Somebody who is can sign in."

// maySign tells whether somebody is in a mailbox and comes in with a sign-in of
// their own. The key of a program does not count.
func (a *Engine) maySign(p *post, box, user int) bool {
	door := a.main().door
	return door != nil && a.member(&p.full.state, p.Resource, box, user) && door.find(func(y *account) bool {
		return y.User == user && !y.Program && y.live(door.time()) && a.main().works(y.identity())
	}) != nil
}

const (
	mailOverlap = time.Hour // an email can arrive a little later than its time says
	// What comes back to the inbox keeps its old time, so the last week is
	// compared as well, not every minute.
	mailWeek      = 7 * 24 * time.Hour
	compareWeek   = 15 * time.Minute
	mostMailTries = 10  // then an email holds nothing up, and is tried with the week
	mostLater     = 300 // of those in one folder
	signedMark    = "signed"
)

// startSigned reads the mailboxes that somebody signed in for, every minute.
func (a *Engine) startSigned() {
	if a.config.Mail == nil || a.config.Mail.Boxes == nil || a.opt.ReadAPI || a.door == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.stopSigned, a.signedDone = cancel, make(chan struct{})
	c := &a.signedMail
	c.work.Lock()
	c.wake = make(chan struct{}, 1)
	c.running = map[int]bool{}
	c.work.Unlock()
	go func() {
		defer close(a.signedDone)
		var all sync.WaitGroup
		defer all.Wait()
		busy := make(chan struct{}, 4)
		wait := time.NewTimer(2 * time.Second)
		defer wait.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-wait.C:
			case <-c.wake:
			}
			b, e := a.mailBook()
			if e != nil {
				log.Print("Mailboxes with a sign-in: ", e)
			} else {
				for _, id := range slices.Sorted(maps.Keys(b.Boxes)) {
					c.work.Lock()
					skip := c.running[id]
					c.running[id] = true
					c.work.Unlock()
					if skip {
						continue // A slow one keeps no other mailbox waiting.
					}
					all.Go(func() {
						defer func() {
							c.work.Lock()
							delete(c.running, id)
							c.work.Unlock()
						}()
						select {
						case <-ctx.Done():
							return
						case busy <- struct{}{}:
						}
						defer func() { <-busy }()
						if e := steady(func() error { return a.collectSigned(ctx, id) }); e != nil && ctx.Err() == nil {
							log.Printf("Mailbox %d could not be read: %s", id, plainFault(e))
						}
					})
				}
			}
			wait.Reset(fetchEvery)
		}
	}()
}

// plainFault leaves out whatever is not our own words.
func plainFault(e error) string {
	if no := (&mailRefusal{}); errors.As(e, &no) {
		return fmt.Sprintf("the provider answered %d", no.code)
	}
	if errors.Is(e, errSignedOut) {
		return "the sign-in has ended"
	}
	return "see the mailbox"
}

func (a *Engine) wakeSigned() {
	c := &a.main().signedMail
	c.work.Lock()
	defer c.work.Unlock()
	if c.wake != nil {
		select {
		case c.wake <- struct{}{}:
		default:
		}
	}
}

// collectSigned reads what is new in one mailbox. It only asks, and changes
// nothing at the provider.
func (a *Engine) collectSigned(ctx context.Context, id int) error {
	x, e := a.signedIn(id)
	if e != nil || x == nil {
		return e
	}
	c, rest := &a.signedMail, fmt.Sprint(id, " ", x.At.UnixNano())
	c.work.Lock()
	waits := time.Now().Before(c.rests[rest])
	c.work.Unlock()
	if waits {
		return nil
	}
	// Another server may have stopped somebody.
	if _, e = a.door.look(ctx, ""); e != nil {
		return e
	}
	gone := false
	var box Row
	seen, before, why, address, settled := "", "", "", "", false
	if e = a.looks(func(p *post) {
		if p == nil {
			return
		}
		gone = true
		if box = p.full.state.find(p.Resource, id); box != nil {
			address = argString(box, p.address)
			seen, before, why, settled = p.kept(box, p.Seen), p.kept(box, p.Problem), a.mayStill(p, box, x), a.inSettings(address)
		}
	}); e != nil || settled {
		return e
	}
	if box == nil {
		if gone { // Nobody could disconnect it any more.
			_, _, e = a.leaveMail(ctx, id)
		}
		return e
	}
	lock := a.onlyOne(BoxServer{Address: address})
	if lock == nil {
		return nil // Another server has it.
	}
	if why != "" {
		if why == signerLeft && x.Token != "" {
			if e = a.gaveUp(ctx, id, x, why); e != nil {
				return e
			}
		}
		return a.boxNote(id, seen, why, lock)
	}
	stopped := ctx
	ctx, cancel := context.WithTimeout(ctx, roundTime)
	defer cancel()
	places, now := x.places(seen), a.now().Unix()
	start, left := places, 0
	for i, sent := range []bool{false, true} {
		var at time.Time
		n := 0
		// One email with a time to come would hide all that follow it.
		at, n, e = a.signedFolder(ctx, id, x, sent, time.Unix(min(places[i], now), 0), time.Unix(x.starts()[i], 0), lock)
		places[i], left = min(max(at.Unix(), places[i]), now), left+n
		if e != nil {
			break
		}
	}
	seen = x.mark(places)
	problem := ""
	p := mailMakerOf(x.Provider)
	no, slow := &mailRefusal{}, false
	switch {
	case e == nil && left > 0:
		problem = fmt.Sprintf("Some new emails (%d) could not be taken in. The next tries follow.", left)
	case e == nil:
	case ctx.Err() != nil && stopped.Err() == nil && places == start:
		slow = true
		if problem = "The mailbox answers too slowly. The next round tries again."; left > 0 {
			problem = fmt.Sprintf("Some new emails (%d) could not be taken in. The next tries follow.", left)
		}
		e = nil
	case errors.Is(e, errAway) || ctx.Err() != nil:
		// It was stopped, or goes on in the next round.
		problem, e = before, nil
	case errors.Is(e, errSignedOut):
		problem = signOutText(p)
		if e := a.endAccess(id, x); e != nil {
			return e
		}
	case errors.As(e, &no):
		problem = no.text(p)
		if no.wait || no.code == 429 {
			c.work.Lock()
			if c.rests == nil {
				c.rests = map[string]time.Time{}
			}
			maps.DeleteFunc(c.rests, func(_ string, t time.Time) bool { return time.Now().After(t) })
			c.rests[rest] = time.Now().Add(min(max(no.after, 2*time.Minute), time.Hour))
			c.work.Unlock()
		}
	default:
		problem = e.Error()
	}
	// One that asks for patience asks it of every server.
	if (e != nil || slow) && places == start && stopped.Err() == nil && !no.wait && no.code != 429 {
		defer lock.free() // Perhaps another server can reach it.
	}
	// Somebody may have disconnected it meanwhile, or signed in again.
	if y, f := a.signedIn(id); f != nil || y == nil || !y.At.Equal(x.At) {
		return f
	}
	if f := a.boxNote(id, seen, problem, lock); f != nil {
		return f
	}
	return e
}

// mark says how far a sign-in has read, and which one, so that a late word about
// an older one counts for nothing.
func (x *mailAccess) mark(places [2]int64) string {
	return fmt.Sprintf("%s %d %d %d", signedMark, places[0], places[1], x.At.UnixMicro())
}

// starts is before when nothing is read, for the inbox and for what was sent.
// Only what came in after an earlier sign-in ended goes before what somebody
// chose.
func (x *mailAccess) starts() (out [2]int64) {
	for i := range out {
		out[i] = x.From.Unix()
		if len(x.Reached) == len(out) {
			out[i] = min(out[i], x.Reached[i])
		}
		if len(x.Since) == len(out) {
			out[i] = min(out[i], x.Since[i])
		}
	}
	return
}

// places reads a mark again.
func (x *mailAccess) places(seen string) (out [2]int64) {
	f := strings.Fields(seen)
	for i := range out {
		out[i] = x.From.Unix()
		if len(x.Reached) == len(out) {
			out[i] = x.Reached[i]
		}
		if len(f) == 4 && f[0] == signedMark && f[3] == strconv.FormatInt(x.At.UnixMicro(), 10) {
			n, _ := strconv.ParseInt(f[i+1], 10, 64)
			out[i] = max(out[i], n)
		}
	}
	return
}

// follows lets a new sign-in go on where an older one for the same address
// stopped.
//
// With as many days as before, it just goes on. With more days it starts
// earlier. Fewer days hold at once, and only what came in since a sign-in that
// had ended is read as well. What a sign-in had not read yet is owed: it goes
// along to the ones after it, until one of them has read past it.
func (x *mailAccess) follows(old *mailAccess, seen string) {
	if old == nil || old.Provider != x.Provider || !strings.EqualFold(old.Address, x.Address) {
		return
	}
	from, now, fewer := x.From.Unix(), x.From.AddDate(0, 0, x.Days).Unix(), x.Days < old.Days
	places, starts, limits := old.places(seen), old.starts(), [2]int64{}
	owed, since := make([]mailOwed, len(places)), make([]int64, len(places))
	for i, place := range places {
		o, ended := mailOwed{}, int64(0)
		if old.Ended {
			ended = old.At.Unix()
		}
		if len(old.Owed) == len(owed) && old.Owed[i].Days > 0 && place < old.Owed[i].Until {
			o = old.Owed[i]
			o.From, o.Until, o.At = max(o.From, place), now, cmp.Or(o.At, ended)
		} else if old.Ended || !fewer {
			o = mailOwed{place, now, ended, old.Days}
		}
		if x.Days < o.Days {
			if o.At == 0 {
				o = mailOwed{} // Somebody chose less than what was still to come.
			} else {
				o.From = max(o.From, min(o.At, from))
			}
		}
		switch {
		case fewer:
			places[i] = max(place, from)
		case x.Days > old.Days:
			places[i] = min(place, from)
		}
		limits[i] = from
		if o.Days > 0 {
			places[i], limits[i] = min(places[i], o.From), min(from, o.From)
		}
		since[i] = starts[i]
		if fewer {
			since[i] = places[i]
			if o.At > 0 {
				// Also what the one that ended noted, or what has a slightly older date.
				limits[i] = min(from, o.At)
				since[i] = min(since[i], max(o.From-int64(mailOverlap/time.Second), o.At))
			}
		}
		owed[i] = o
	}
	x.Reached, x.Since, x.Owed, x.Later = places[:], since, owed, map[string]mailLater{}
	for id, y := range old.Later {
		i := 0
		if strings.HasPrefix(id, "sent ") {
			i = 1
		}
		if y.From.IsZero() {
			y.From = time.Unix(starts[i], 0).UTC()
		}
		if limit := time.Unix(limits[i], 0).UTC(); fewer && y.From.Before(limit) {
			y.From = limit
		}
		x.Later[id] = y
	}
}

// signedFolder reads what came in, or what left, since a moment. It returns up
// to when everything is done, and how many emails could not be taken in.
func (a *Engine) signedFolder(ctx context.Context, box int, x *mailAccess, sent bool, place, from time.Time, lock *boxLock) (time.Time, int, error) {
	p, c, now := mailMakerOf(x.Provider), &a.signedMail, a.now()
	since := place.Add(-mailOverlap)
	if since.Before(from) {
		since = from
	}
	lists := func(since time.Time) (list []mailItem, e error) {
		e = a.withPass(ctx, box, x, func(pass string) (e error) {
			list, e = p.list(ctx, a, pass, sent, since)
			return
		})
		return
	}
	list, e := lists(since)
	if e != nil {
		return place, 0, e
	}
	// Only one round at a time works on a mailbox, so what this holds is ours.
	name := fmt.Sprintf("%d %v ", box, sent)
	key := name + strconv.FormatInt(x.At.UnixNano(), 10)
	c.work.Lock()
	st := c.folders[key]
	if st == nil {
		if c.folders == nil {
			c.folders = map[string]*signedFolderState{}
		}
		maps.DeleteFunc(c.folders, func(k string, _ *signedFolderState) bool { return strings.HasPrefix(k, name) })
		st = &signedFolderState{done: map[string]time.Time{}, bad: map[string]int{}}
		c.folders[key] = st
	}
	c.work.Unlock()

	there := map[string]bool{}
	for _, y := range list {
		there[y.id] = true
	}
	week, late := now.Add(-mailWeek), []mailItem(nil)
	if week.Before(from) {
		week = from
	}
	all := !week.Before(since)
	compare := st.more || time.Since(st.wide) >= compareWeek
	if compare && !all {
		wider, e := lists(week)
		if no := (&mailRefusal{}); errors.Is(e, errSignedOut) || errors.As(e, &no) && no.whole() {
			return place, 0, e
		} else if e != nil {
			compare = false // The next round tries again.
		}
		for _, y := range wider {
			if !there[y.id] {
				there[y.id] = true
				late = append(late, y)
			}
		}
	}
	// Those that were given up on come along, however old they are.
	given := map[string]mailLater{}
	folder := map[bool]string{false: "inbox ", true: "sent "}[sent]
	listed := maps.Clone(there)
	for id, y := range x.Later {
		if id, ok := strings.CutPrefix(id, folder); ok {
			given[id] = y
			if compare && !there[id] {
				there[id] = true
				late = append(late, mailItem{id: id, at: y.At, read: y.Read})
			}
		}
	}
	left := map[string]bool{} // of those, what is not in the folder any more
	missing := func() int {
		n := len(st.bad)
		for id := range given {
			if _, ok := st.done[id]; !ok && st.bad[id] == 0 && !left[id] {
				n++
			}
		}
		return n
	}
	if compare {
		st.wide = time.Now()
		gone := func(id string) bool { return !there[id] }
		maps.DeleteFunc(st.done, func(id string, _ time.Time) bool { return gone(id) })
		maps.DeleteFunc(st.bad, func(id string, _ int) bool { return gone(id) })
	}
	// What failed before goes last, so it keeps nothing else waiting.
	waits := func(list []mailItem) []mailItem {
		out := slices.DeleteFunc(slices.Clone(list), func(y mailItem) bool {
			_, ok := st.done[y.id]
			_, later := given[y.id]
			return ok || later && !compare
		})
		return out
	}
	todo, late := waits(list), waits(late)
	st.more = compare && len(late) > 0 && len(todo)+len(late) > mostFetched
	todo = append(todo, late...)
	slices.SortStableFunc(todo, func(y, z mailItem) int { return st.bad[y.id] - st.bad[z.id] })
	defer func() { a.givesUp(box, x, folder, list, st, given, left, from, now) }()
	note := func(y mailItem, at time.Time) {
		st.done[y.id] = at
		delete(st.bad, y.id)
	}
	reached := func() time.Time {
		at := place
		for _, y := range list {
			when, ok := st.done[y.id]
			if _, later := given[y.id]; !ok && !later {
				break
			}
			if when.After(at) && !when.After(now) {
				at = when
			}
		}
		return at
	}
	may := func() error {
		if e := lock.held(); e != nil {
			return e
		}
		y, e := a.signedIn(box)
		if e != nil {
			return e
		}
		// Somebody disconnected it or left it, so nothing more comes in.
		o := a.post()
		if at := o.full.state.find(o.Resource, box); y == nil || !y.At.Equal(x.At) || at == nil || a.mayStill(o, at, y) != "" {
			return errAway
		}
		return nil
	}
	broke := 0
	for _, y := range todo[:min(len(todo), mostFetched)] {
		var got *mailWhole
		away := false
		e := a.withPass(ctx, box, x, func(pass string) (e error) {
			got, e = p.whole(ctx, a, pass, y)
			if _, later := given[y.id]; later && !listed[y.id] && e == nil {
				away, e = p.moved(ctx, a, pass, sent, y, got)
			}
			return
		})
		no := &mailRefusal{}
		switch {
		case errors.As(e, &no) && no.code == 404:
			note(y, y.at) // It is gone meanwhile.
			continue
		case errors.Is(e, errTooLarge):
			log.Printf("An email in mailbox %d is too large to be read", box)
			note(y, y.at)
			continue
		case errors.Is(e, errSignedOut), ctx.Err() != nil, errors.As(e, &no) && no.whole():
			return reached(), missing(), cmp.Or(e, ctx.Err())
		case e != nil:
			st.bad[y.id]++
			if broke++; broke < 3 {
				continue
			}
			if no.code == 403 {
				e = nil // The list was allowed, so it is about these emails.
			}
			return reached(), missing(), e
		}
		if got.at.IsZero() {
			got.at = y.at
		}
		first := from
		if z, later := given[y.id]; later && z.From.Before(first) && !z.From.IsZero() {
			first = z.From
		}
		if away {
			left[y.id] = true // When it comes back, it is found like any other.
			delete(st.bad, y.id)
			continue
		}
		if got.at.Before(first) {
			note(y, got.at) // Older than what somebody chose.
			continue
		}
		ours := false
		if sent {
			ours, e = a.sentHere(box, got.raw, may)
		}
		if e == nil && !ours {
			e = a.fetchedMail(box, fetched{raw: got.raw, read: got.read, sent: sent, may: may})
		}
		if errors.Is(e, errAway) {
			return reached(), missing(), e
		}
		if e != nil {
			log.Printf("An email in mailbox %d cannot be saved yet", box)
			st.bad[y.id]++
			continue
		}
		note(y, got.at)
	}
	at := reached()
	// In a quiet folder nothing moves the place, so the day does.
	if day := now.Add(-24 * time.Hour); missing() == 0 && !st.more && len(todo) <= mostFetched && at.Before(day) {
		at = day
	}
	return at, missing(), nil
}

// givesUp keeps which emails of a folder were tried often enough, so that
// reading goes on after them, and forgets the ones that came in after all or
// that failed for a week.
func (a *Engine) givesUp(box int, x *mailAccess, folder string, list []mailItem, st *signedFolderState, given map[string]mailLater, left map[string]bool, from, now time.Time) {
	fresh, over := map[string]mailLater{}, []string{}
	for _, y := range list {
		if _, ok := given[y.id]; !ok && st.bad[y.id] >= mostMailTries && len(given)+len(fresh) < mostLater {
			fresh[folder+y.id] = mailLater{y.at, y.read, now, from}
		}
	}
	for id, y := range given {
		_, ok := st.done[id]
		ok = ok || left[id]
		if old := now.Sub(y.Since) > mailWeek; ok || old {
			if over = append(over, folder+id); !ok {
				log.Printf("An email in mailbox %d could not be read for a week", box)
				st.done[id] = y.At
				delete(st.bad, id)
			}
		}
	}
	if len(fresh)+len(over) == 0 {
		return
	}
	if e := a.changeMailBook(func(b *mailBook, _ *Engine) error {
		if y := b.Boxes[box]; y != nil && y.At.Equal(x.At) {
			if y.Later == nil {
				y.Later = map[string]mailLater{}
			}
			maps.Copy(y.Later, fresh)
			for _, id := range over {
				delete(y.Later, id)
			}
		}
		return nil
	}); e != nil {
		log.Printf("Mailbox %d: what could not be read is not noted yet", box)
	}
}

// sentHere tells whether an email in the folder with what was sent left from
// here. The provider may have given it a name of its own, and answers refer to
// that one, so the email here takes it over.
func (a *Engine) sentHere(box int, raw []byte, may func() error) (bool, error) {
	m, e := mail.ReadMessage(bytes.NewReader(raw))
	if e != nil {
		return false, nil
	}
	own := messageName.FindStringSubmatch(m.Header.Get(ownNameHeader))
	if own == nil {
		return false, nil
	}
	done, e := a.beginDecision()
	if e != nil {
		return false, e
	}
	defer done()
	if e := may(); e != nil {
		return false, e
	}
	a.principal, a.origin = "worker", "mail"
	p := a.post()
	y := p.holds(box, own[1])
	if y == nil {
		return false, nil
	}
	x, e := takeApart(raw)
	if e != nil || x.key == own[1] || y[p.m.key] != nil {
		return true, nil
	}
	return true, a.mailChange(num(y["id"]), func(m *mailing, z Row) { z[m.key] = x.key })
}

// sendSigned lets an email leave through the provider of its mailbox.
func (a *Engine) sendSigned(ctx context.Context, box int, x *mailAccess, l *letter) error {
	p := mailMakerOf(x.Provider)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	why := ""
	if e := a.looks(func(o *post) {
		if y := o.full.state.find(o.Resource, box); y == nil {
			why = "This mailbox is gone."
		} else {
			why = a.mayStill(o, y, x)
		}
	}); e != nil {
		return &mailFault{"The mailbox cannot be read now.", true}
	}
	if why != "" {
		return &mailFault{why, false}
	}
	if !x.Send {
		return &mailFault{mailOnlyRead, false}
	}
	e := a.withPass(ctx, box, x, func(pass string) error { return p.send(ctx, a, pass, l.raw) })
	no, own := &mailRefusal{}, &mailFault{}
	switch {
	case e == nil:
		return nil
	case errors.Is(e, errSignedOut):
		a.endAccess(box, x)
		return &mailFault{signOutText(p), false}
	case errors.As(e, &own):
		return own
	case errors.As(e, &no):
		return &mailFault{no.sending(p), no.code == 429 || no.wait}
	}
	return &mailFault{e.Error(), true}
}

const mailOnlyRead = "This mailbox is only read here, so nothing leaves from it."
