package binnenkern

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"math/bits"
	"net/http"
	"net/mail"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// Everybody can reach a public form, so it takes little, slowly, and says
// nothing about what is already here.
const (
	formQuick   = 3 * time.Second
	formOld     = 12 * time.Hour
	formPerHour = 5
	// Addresses next to each other often belong to one sender.
	formPerNet = 20
	formHourly = 60
	// A busy form asks the browser for a number that takes work to find. The
	// work doubles with each step, from a blink to several seconds.
	formWork     = 18
	formMostWork = 22
	// trap is an input that people do not see. Programs fill in everything.
	trap = "website"
)

// portalFormHTTP shows and takes a public form. It needs no sign-in, and does
// not look whether there is one.
func (a *Engine) portalFormHTTP(w http.ResponseWriter, r *http.Request, c *Portal, name, base string) {
	name, thanks := strings.CutSuffix(name, "/thanks")
	f, ok := c.Forms[name]
	if !ok {
		a.portalMissing(w, r, c, nil)
		return
	}
	b := a.lobby.door
	page := func(code int, data Row) {
		data["Title"], data["App"], data["Style"], data["Base"], data["Form"], data["Action"] = f.Title, c.Title, c.Style, base, f, base+"/form/"+name
		data["Lang"], data["Dir"] = "en", "ltr"
		if data["Asked"] == nil {
			data["Asked"] = portalAsks(f.Inputs, r.PostForm)
		}
		if data["Nonce"] == nil {
			data["Nonce"] = fmt.Sprintf("%d-%s", b.time().Unix(), newNonce())
		}
		showPortal(w, code, "form", data)
	}
	if thanks && r.Method != "POST" {
		page(200, Row{"Done": cmpOr(f.Done, "Thank you. We have your message.")})
		return
	}
	if r.Method != "POST" || thanks {
		// The browser starts early, so that nobody waits for it later.
		work, e := b.formAsks(r.Context(), "form:"+name, caller(r).address, cmp.Or(f.Hourly, formHourly), nil)
		if e != nil {
			var w waiting
			if !errors.As(e, &w) {
				log.Print("portal: ", e)
			}
		}
		page(200, Row{"Work": work})
		return
	}
	form, ok := formOf(w, r)
	if !ok {
		return
	}
	refused := func(e error) {
		data := Row{"Wrong": toldOutside(e)}
		page(wrongCode(w, e), data)
	}
	if form.Get(trap) != "" {
		refused(refuse("Leave the last box empty. It only catches programs."))
		return
	}
	stamp, nonce, _ := strings.Cut(form.Get("form"), "-")
	at, e := strconv.ParseInt(stamp, 10, 64)
	age := b.time().Sub(time.Unix(at, 0))
	switch {
	case e != nil || len(nonce) != 24 || age < -time.Minute || age > formOld:
		refused(refuse("This page was open for a long time. Look at what you wrote and send it again."))
		return
	case age < formQuick:
		refused(refuse("That was very quick. Look at what you wrote and send it again."))
		return
	}
	said, e := saidIn(f.Inputs, form)
	if e != nil {
		refused(e)
		return
	}
	// The limits come before the lock of the records, so a flood does not keep
	// the people who work here waiting.
	from := caller(r).address
	done := workDone(form.Get("form"), form.Get("work"))
	work, e := b.formAsks(r.Context(), "form:"+name, from, cmp.Or(f.Hourly, formHourly), &done)
	if e != nil {
		refused(e)
		return
	}
	if done < work {
		// Nothing is lost: the browser finds the number and sends it again.
		page(http.StatusUnprocessableEntity, Row{"Work": work, "Busy": true, "Nonce": form.Get("form")})
		return
	}
	// A page works once. Sending it again leads to the same thanks.
	again := false
	hash := tokenHash("form:" + name + ":" + form.Get("form"))
	if e = b.store.change(r.Context(), func(t accountTx) error {
		p, e := t.pending(hash, b.time())
		if e != nil {
			return e
		}
		if again = p != nil; again {
			return nil
		}
		return t.pend(pending{hash, "form", 0, "form " + from, b.time().Add(formOld + time.Hour)})
	}); e != nil {
		refused(e)
		return
	}
	if !again {
		if e = a.portalTakes(r, name, said, form.Get("form")); e != nil {
			if e := b.store.change(r.Context(), func(t accountTx) error { return t.settle(hash) }); e != nil {
				log.Print("portal: ", e)
			}
			refused(e)
			return
		}
	}
	http.Redirect(w, r, base+"/form/"+name+"/thanks", http.StatusSeeOther)
}

// formAsks tells how much work a browser has to do before a form takes
// something from this address. A form never closes for everybody: one address
// and its neighbors get a few an hour, and once many arrive the others only pay
// with a little work. With done it also counts the message, when that is enough.
func (b *book) formAsks(ctx context.Context, key, from string, free int, done *int) (work int, e error) {
	now := b.time()
	key = tokenHash("portal:" + key)
	here, near := "form "+from, "form near "+neighbors(from)
	e = b.store.change(ctx, func(t accountTx) error {
		work = 0
		if done != nil {
			if e := t.prune(now); e != nil {
				return e
			}
		}
		tries, e := t.tries(key, here, now.Add(-time.Hour))
		if e != nil {
			return e
		}
		around, e := t.tries(near, near, now.Add(-time.Hour))
		if e != nil {
			return e
		}
		total, own := 0, 0
		for _, y := range tries {
			if y.Login == key {
				total++
			}
			if y.Address == here {
				own++
			}
		}
		if own >= formPerHour || len(around) >= formPerNet {
			return waiting{time.Hour}
		}
		if total >= free {
			work = formWork + own
			for n := total / free; n > 1; n /= 2 {
				work++
			}
			work = min(work, formMostWork)
		}
		if done == nil || *done < work {
			return nil
		}
		if e := t.try(try{near, near, false, now}); e != nil {
			return e
		}
		return t.try(try{key, here, false, now})
	})
	return
}

// neighbors is the network an address belongs to.
func neighbors(address string) string {
	p, e := netip.ParsePrefix(address)
	if e != nil {
		ip, e := netip.ParseAddr(address)
		if e != nil {
			return address
		}
		p = netip.PrefixFrom(ip, ip.BitLen())
	}
	size := 48
	if p.Addr().Is4() {
		size = 24
	}
	near, e := p.Addr().Prefix(size)
	if e != nil {
		return address
	}
	return near.String()
}

// workDone counts the zeros that a number gives the hash of a form. Finding one
// with many takes long, and checking it takes nothing.
func workDone(stamp, number string) int {
	if number == "" || len(number) > 20 {
		return 0
	}
	n := 0
	for _, c := range sha256.Sum256([]byte(stamp + ":" + number)) {
		n += bits.LeadingZeros8(c)
		if c != 0 {
			break
		}
	}
	return n
}

// portalTakes makes the record of a public form. It never ties it to a
// customer who is here already: anybody can type an address, and an answer
// would then show in the portal of somebody else.
func (a *Engine) portalTakes(r *http.Request, name string, said Row, nonce string) error {
	done, e := a.commandDecision(r.Context())
	if e != nil {
		return e
	}
	defer done()
	c := a.config.Portal
	if c == nil {
		return missing
	}
	f, ok := c.Forms[name]
	if !ok {
		return missing
	}
	a.principal, a.origin = portalForm, "form "+name
	who := a.actor
	a.actor = Identity{Role: "admin", Login: portalForm}
	defer func() { a.actor = who }()
	values := a.formValues(&f, f.Opens, said)
	if f.Talk {
		_, e = a.take(a.mailing(), &received{from: &mail.Address{Name: argString(said, "name"), Address: argString(said, "address")}, subject: argString(said, "subject"), text: argString(said, "text"), key: portalWord + ":form:" + tokenHash(nonce)[:32]}, wrote{values: values, ready: true, login: portalForm})
		return e
	}
	s := a.state.clone()
	if _, e = a.applyDocument(&s, *a.resource(f.Opens), 0, values, true, ""); e == nil {
		e = a.commit(s)
	}
	return e
}
