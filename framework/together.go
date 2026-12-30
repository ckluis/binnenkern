package binnenkern

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

// People who save at the same moment share one transaction. Each save is still
// decided on its own, in the order in which it came, and sees everything that
// was decided before it. So numbers, stock, balances and closed months come out
// as if they were saved one by one. Only the way to PostgreSQL is shared, which
// is where a save spends most of its time.
//
// Nobody gets an answer, and nobody reads what was decided, before PostgreSQL
// has it. While PostgreSQL writes one save, the next is decided. When it refuses
// one, or the connection breaks, none of the bundle is saved. All of its requests
// then run again, each in a transaction of its own.

// A bundle ends when it has this many saves or this age, so that readers and
// other servers get their turn.
const (
	bundleSaves = 64
	bundleAge   = 25 * time.Millisecond
)

var errUnknown = errors.New("The database stopped answering while this was saved. Look whether it is there before you try again.")

// line lets those who save take turns, in the order in which they came.
type line struct {
	mu      sync.Mutex
	taken   bool
	waiting []*turn
}

// turn is somebody in the line. Joins tells whether the save can share a
// transaction, and with is the bundle it was let into.
type turn struct {
	ready chan struct{}
	joins func() bool
	with  *bundle
}

func (l *line) wait(ctx context.Context, t *turn) error {
	l.mu.Lock()
	if !l.taken {
		l.taken = true
		l.mu.Unlock()
		return nil
	}
	t.ready = make(chan struct{})
	l.waiting = append(l.waiting, t)
	l.mu.Unlock()
	select {
	case <-t.ready:
		return nil
	case <-ctx.Done():
	}
	l.mu.Lock()
	i := slices.Index(l.waiting, t)
	if i >= 0 {
		l.waiting = slices.Delete(l.waiting, i, i+1)
	}
	l.mu.Unlock()
	if i < 0 {
		// The turn came at the same moment, and has to be passed on.
		<-t.ready
		return nil
	}
	return ctx.Err()
}

func (l *line) next() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.waiting) == 0 {
		l.taken = false
		return
	}
	t := l.waiting[0]
	l.waiting = slices.Delete(l.waiting, 0, 1)
	close(t.ready)
}

// joined lets the first in the line into a bundle, when it can and may.
func (l *line) joined(b *bundle) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.waiting) == 0 || l.waiting[0].joins == nil || !l.waiting[0].joins() {
		return false
	}
	t := l.waiting[0]
	l.waiting = slices.Delete(l.waiting, 0, 1)
	t.with = b
	close(t.ready)
	return true
}

// bundle is a transaction that several saves share. Whoever has the turn has
// the bundle, and the engine stays locked until it ends.
type bundle struct {
	a     *Engine
	free  func()
	ctx   context.Context
	began time.Time
	saves int
	conn  *sql.Conn
	tx    *sql.Tx
	// number is what PostgreSQL calls the transaction.
	number int64
	// What was decided goes to PostgreSQL in order, next to whoever decides. Queue
	// waits to be sent, and sending tells that the connection is in use.
	mu      sync.Mutex
	quiet   *sync.Cond
	queue   []statement
	sending bool
	broken  error
	// reads are the lines of the access log that still have to be written.
	reads []statement
	// before is the state to go back to, and tops the highest identifiers then.
	before  State
	tops    map[string]int
	touched map[string]map[int]bool
	whole   bool
	after   []func()
	// failed is overtaken when the requests have to run again.
	failed error
	done   chan struct{}
}

func (a *Engine) newBundle(free func()) *bundle {
	b := &bundle{a: a, free: free, began: time.Now(), before: a.state, tops: map[string]int{}, touched: map[string]map[int]bool{}, done: make(chan struct{})}
	b.quiet = sync.NewCond(&b.mu)
	if i := a.state.index; i != nil {
		for route, h := range i.far {
			h.mu.Lock()
			b.tops[route] = h.top
			h.mu.Unlock()
		}
	}
	return b
}

// sharesSave tells whether a request is a plain save, which can share a
// transaction. Whatever works on more than records does not, such as an import,
// a change of the definitions or the removal of personal data. The caller holds
// the engine.
func (a *Engine) sharesSave(r *http.Request) bool {
	if a.db == nil || a.opt.SaveApart || a.opt.CheckOnly || a.follower() || r.Method != "POST" && r.Method != "PATCH" {
		return false
	}
	if r.URL.Path == "/api/discussions" {
		return a.config.Discussions != nil && !holdsForm(r)
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) == 3 && parts[0] == "api" && parts[1] == "actions" {
		d, known := a.config.Actions[parts[2]]
		return known && d.Extension == nil
	}
	return (len(parts) == 2 || len(parts) == 3 && parseID(parts[2]) > 0) && (parts[0] == "api" || parts[0] == "actions") && a.resource(parts[1]) != nil
}

// start opens the transaction with the first save.
func (b *bundle) start() error {
	if b.tx != nil {
		return b.trouble()
	}
	e := func() (e error) {
		if b.conn, e = b.a.db.Conn(b.ctx); e != nil {
			return e
		}
		tx, e := b.conn.BeginTx(b.ctx, nil)
		if e != nil {
			return e
		}
		b.tx = tx
		if e = tx.QueryRowContext(b.ctx, "SELECT txid_current()").Scan(&b.number); e != nil {
			return e
		}
		if e = b.a.guardVersion(b.ctx, tx); e != nil {
			return e
		}
		return b.a.verifyKey(b.ctx, tx)
	}()
	if e != nil {
		b.breaks(e)
	}
	return e
}
func (b *bundle) trouble() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.broken
}
func (b *bundle) breaks(e error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.broken == nil {
		b.broken = e
	}
}

// send passes statements on without waiting for the outcome.
func (b *bundle) send(list []statement) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.queue = append(b.queue, list...)
	if !b.sending && b.broken == nil {
		b.sending = true
		go b.pump()
	}
}
func (b *bundle) pump() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for len(b.queue) > 0 && b.broken == nil {
		list := b.queue
		b.queue = nil
		b.mu.Unlock()
		e := sendAll(b.ctx, b.conn, list)
		b.mu.Lock()
		if b.broken == nil {
			b.broken = e
		}
	}
	b.sending = false
	b.quiet.Broadcast()
}

// settled waits until PostgreSQL has everything that was sent. The connection
// is free after it.
func (b *bundle) settled() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for b.sending {
		b.quiet.Wait()
	}
	return b.broken
}

// store sends what one save writes.
func (b *bundle) store(s State) error {
	if e := b.start(); e != nil {
		return e
	}
	w := &writes{ctx: b.ctx, tx: b.tx, in: b, list: b.reads}
	b.reads = nil
	if e := b.a.storeIn(w, s); e != nil {
		// Part of it may be written already.
		b.breaks(e)
		return e
	}
	b.send(w.list)
	return nil
}

// note remembers what changed, for the pages that are open.
func (b *bundle) note(touched map[string]map[int]bool, whole bool) {
	b.whole = b.whole || whole
	for route, ids := range touched {
		if b.touched[route] == nil {
			b.touched[route] = map[int]bool{}
		}
		maps.Copy(b.touched[route], ids)
	}
}

// query reads what the saves before this one wrote. One connection answers one
// question at a time, so all rows are read before any is used.
func (b *bundle) query(text string, args []any, row func([]byte) error) {
	ctx, cancel := context.WithTimeout(b.ctx, time.Minute)
	defer cancel()
	if b.settled() != nil {
		panic(overtaken{})
	}
	revision, list := 0, [][]byte{}
	e := func() error {
		rows, e := b.tx.QueryContext(ctx, text, args...)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var body []byte
			if e = rows.Scan(&revision, &body); e != nil {
				return e
			}
			if body != nil {
				list = append(list, body)
			}
		}
		return rows.Err()
	}()
	if e != nil {
		b.breaks(e)
	} else if revision != b.a.state.index.revision {
		b.breaks(conflict)
		panic(overtaken{})
	}
	for i := 0; i < len(list) && e == nil; i++ {
		e = row(list[i])
	}
	if e != nil {
		panic(unreachable{e})
	}
}

// commit saves the bundle for good. It gives nil only when that is certain.
func (b *bundle) commit() error {
	again := func(e error) error {
		log.Printf("%d saves run again, one at a time: %v", b.saves, e)
		return overtaken{}
	}
	if b.tx == nil {
		if e := b.trouble(); e != nil {
			return again(e)
		}
		for _, x := range b.reads {
			if _, e := b.a.db.ExecContext(b.ctx, x.text, x.args...); e != nil {
				return again(e)
			}
		}
		return nil
	}
	if len(b.reads) > 0 {
		b.send(b.reads)
	}
	if e := b.settled(); e != nil {
		return again(e)
	}
	e := b.tx.Commit()
	var refused *pgconn.PgError
	if e == nil {
		return nil
	} else if errors.As(e, &refused) {
		return again(e)
	}
	// Only the answer may be lost. PostgreSQL remembers what became of it.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		var status string
		switch x := b.a.db.QueryRowContext(ctx, "SELECT coalesce(txid_status($1),'')", b.number).Scan(&status); {
		case x == nil && status == "committed":
			return nil
		case x == nil && status == "aborted":
			return again(e)
		}
		time.Sleep(50 * time.Millisecond)
	}
	log.Printf("%d saves may be lost: %v", b.saves, e)
	return errUnknown
}

// end saves the bundle for good and lets go of the engine.
func (b *bundle) end() {
	a := b.a
	b.failed = b.commit()
	if b.tx != nil {
		b.tx.Rollback()
	}
	if b.conn != nil {
		b.conn.Close()
	}
	a.bundle = nil
	if b.failed != nil {
		b.undo()
	} else {
		if b.whole || len(b.touched) > 0 {
			a.ripple(b.touched, b.whole)
		}
		for _, do := range b.after {
			do()
		}
	}
	b.free()
	close(b.done)
}

// undo puts back the state from before the bundle. PostgreSQL may have taken it
// after all when only its answer was lost. The next save or page finds out.
func (b *bundle) undo() {
	a := b.a
	a.state = b.before
	if i := a.state.index; i != nil {
		for route, h := range i.far {
			h.refresh()
			h.mu.Lock()
			h.size, h.top = -1, b.tops[route]
			h.mu.Unlock()
		}
	}
	a.state.ready()
	// These remember answers by revision, which will be used again.
	a.matched.Lock()
	a.matched.views = nil
	a.matched.Unlock()
	a.ranked.mu.Lock()
	a.ranked.key, a.ranked.rows = "", nil
	a.ranked.mu.Unlock()
}

// takeTurn waits for the turn to read, decide and write. Finish ends the turn, and
// returns when everything is saved or with an error when it is not.
func (a *Engine) takeTurn(parent context.Context, joins func() bool) (finish func() error, shared bool, e error) {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	t := &turn{joins: joins}
	if e = a.line.wait(ctx, t); e != nil {
		cancel()
		return nil, false, e
	}
	b, free := t.with, func() {}
	if e = ctx.Err(); e == nil && b == nil {
		b, free, e = a.lockAlone(ctx, joins)
	}
	done := func() error {
		defer cancel()
		if b == nil {
			free()
			a.line.next()
			return nil
		}
		a.forgetCaller()
		if b.trouble() == nil && b.saves < bundleSaves && time.Since(b.began) < bundleAge && a.line.joined(b) {
			<-b.done
			return b.failed
		}
		b.end()
		a.line.next()
		return b.failed
	}
	if e != nil {
		done()
		return nil, false, e
	}
	if b != nil {
		b.saves++
	}
	return done, b != nil, nil
}

func (a *Engine) forgetCaller() {
	a.commandKey = ""
	a.commandHash = ""
	a.origin = ""
	a.principal = ""
	a.acting, a.caller, a.itself, a.byPerson = 0, Identity{}, false, false
}

// lockAlone locks the engine for one save, or for the first of a bundle. Hold a
// bounded transaction-scoped mutex across read/decide/write. The registry CAS
// and catalog guard remain authoritative if the connection dies.
func (a *Engine) lockAlone(ctx context.Context, joins func() bool) (b *bundle, free func(), e error) {
	// Only the first in the line gets here, so nobody else tries.
	if e = a.lockAfterReaders(ctx); e != nil {
		return nil, func() {}, e
	}
	unlock := func() { a.forgetCaller(); a.mu.Unlock() }
	if a.db == nil {
		if e := a.catchUpWithFirst(ctx); e != nil {
			unlock()
			return nil, func() {}, e
		}
		return nil, unlock, nil
	}
	// A bundle outlives the request that began it.
	shared, life, stop := joins != nil && joins(), ctx, func() {}
	if shared {
		life, stop = context.WithTimeout(context.Background(), 2*time.Minute)
	}
	gate, e := a.db.BeginTx(life, nil)
	if e != nil {
		stop()
		unlock()
		return nil, func() {}, e
	}
	done := func() { gate.Rollback(); stop(); unlock() }
	if _, e = gate.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", a.db.schema); e == nil {
		e = steady(func() error { return a.refreshCatalog(ctx) })
	}
	if e == nil {
		e = steady(func() error { return a.syncRecords(ctx) })
	}
	if e == nil {
		e = a.catchUpWithFirst(ctx)
	}
	if e != nil {
		done()
		return nil, func() {}, e
	}
	if !shared {
		return nil, done, nil
	}
	b = a.newBundle(done)
	b.ctx = life
	a.bundle = b
	return b, func() {}, nil
}

// lockAfterReaders waits until nobody reads. Pages that follow each other closely
// leave no moment in between, so after a while new ones let the save go first.
func (a *Engine) lockAfterReaders(ctx context.Context) error {
	var gone chan struct{}
	defer func() {
		if gone != nil {
			a.waited.Store(nil)
			close(gone)
		}
	}()
	turn := time.Now().Add(readersFirst)
	for pause := 20 * time.Microsecond; !a.mu.TryLock(); pause = min(2*pause, time.Millisecond) {
		if now := time.Now(); now.After(turn) {
			// Those who were held up go on together, and the next ones wait again.
			next := make(chan struct{})
			a.waited.Store(&next)
			if gone != nil {
				close(gone)
			}
			gone, turn = next, now.Add(saveFirst)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pause):
		}
	}
	return nil
}

// letSaveGoFirst holds up a reader while a save waits for its turn. It takes a
// second at most, because the save may wait for a long report.
func (a *Engine) letSaveGoFirst() {
	if gone := a.waited.Load(); gone != nil {
		<-*gone
	}
}

const (
	readersFirst = 20 * time.Millisecond
	saveFirst    = time.Second
)

// reader is what reads what the current save has to see.
type reader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// latest gives the connection that sees what is decided but not saved yet. The
// caller holds the engine. A shared connection must not close when one of the
// callers goes away.
func (a *Engine) latest(ctx context.Context) (reader, context.Context) {
	if b := a.main().bundle; b != nil && b.tx != nil {
		// What went wrong shows at the end of the bundle.
		b.settled()
		return b.tx, context.WithoutCancel(ctx)
	}
	return a.db, ctx
}

// writes collects the statements of a save. Those of a bundle wait in the list
// and need no answer. Others are executed at once.
type writes struct {
	ctx  context.Context
	tx   *sql.Tx
	in   *bundle
	list []statement
}

// statement has to change one record when it is exact.
type statement struct {
	text  string
	args  []any
	exact bool
}

func directly(ctx context.Context, tx *sql.Tx) *writes { return &writes{ctx: ctx, tx: tx} }

func (w *writes) add(text string, args ...any) error  { return w.put(statement{text, args, false}) }
func (w *writes) only(text string, args ...any) error { return w.put(statement{text, args, true}) }
func (w *writes) put(x statement) error {
	if w.in != nil {
		w.list = append(w.list, x)
		return nil
	}
	out, e := w.tx.ExecContext(w.ctx, x.text, x.args...)
	if e != nil {
		return e
	}
	if n, _ := out.RowsAffected(); x.exact && n != 1 {
		return conflict
	}
	return nil
}

// now gives the transaction itself, for a question that needs its answer.
func (w *writes) now() (*sql.Tx, error) {
	if w.in == nil {
		return w.tx, nil
	}
	w.in.send(w.list)
	w.list = nil
	return w.tx, w.in.settled()
}

// sendAll sends statements in one go.
func sendAll(ctx context.Context, conn *sql.Conn, list []statement) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return conn.Raw(func(c any) (e error) {
		all := &pgx.Batch{}
		for _, x := range list {
			all.Queue(x.text, x.args...)
		}
		out := c.(*stdlib.Conn).Conn().SendBatch(ctx, all)
		defer func() {
			if x := out.Close(); e == nil {
				e = x
			}
		}()
		for _, x := range list {
			tag, e := out.Exec()
			if e != nil {
				return e
			}
			if x.exact && tag.RowsAffected() != 1 {
				return conflict
			}
		}
		return nil
	})
}

// keptAnswer holds an answer back until what it tells is saved.
type keptAnswer struct {
	http.ResponseWriter
	header http.Header
	code   int
	body   bytes.Buffer
}

func keepAnswer(w http.ResponseWriter) *keptAnswer {
	return &keptAnswer{ResponseWriter: w, header: w.Header().Clone()}
}
func (w *keptAnswer) Unwrap() http.ResponseWriter { return nil }
func (w *keptAnswer) Header() http.Header         { return w.header }
func (w *keptAnswer) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
}
func (w *keptAnswer) Write(b []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	return w.body.Write(b)
}
func (w *keptAnswer) give(e error) {
	if e != nil {
		http.Error(w.ResponseWriter, e.Error(), http.StatusServiceUnavailable)
		return
	}
	header := w.ResponseWriter.Header()
	clear(header)
	maps.Copy(header, w.header)
	if w.code != 0 {
		w.ResponseWriter.WriteHeader(w.code)
	}
	if w.body.Len() > 0 {
		w.ResponseWriter.Write(w.body.Bytes())
	}
}
