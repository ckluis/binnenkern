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
	forms, e := a.formsNow(name)
	if e != nil {
		log.Print("portal: ", e)
		a.portalStop(w, http.StatusServiceUnavailable, "This page does not answer now", "Try again in a moment.")
		return
	}
	name, f, id, thanks, ok := formAddress(name, forms)
	if !ok {
		a.portalMissing(w, r, c, nil)
		return
	}
	b := a.lobby.door
	action := base + "/form/" + name
	draw := func(code int, kind string, data Row) {
		data["App"], data["Style"], data["Base"] = cmp.Or(f.Brand, c.Title), c.Style, base
		data["Lang"], data["Dir"] = textsOf(w).code(), textsOf(w).side()
		showPortal(w, code, kind, data)
	}
	var about *portalSubject
	if f.About != nil {
		if id == 0 {
			if r.Method == "POST" {
				a.portalMissing(w, r, c, nil)
				return
			}
			a.portalChoice(w, &f, base, name, asks(r), draw)
			return
		}
		found, e := a.portalSubjects(&f, action, id, asks(r))
		if e != nil {
			log.Print("portal: ", e)
			a.portalStop(w, http.StatusServiceUnavailable, "This page does not answer now", "Try again in a moment.")
			return
		}
		if len(found) > 0 {
			about = &found[0]
		} else if !thanks {
			draw(http.StatusNotFound, "closed", Row{"Title": "This is no longer open", "Text": "It may have closed in the meantime. Look at what else is open.", "Back": Row{"Href": action, "Label": f.About.Label}})
			return
		}
		action += "/" + strconv.Itoa(id)
	}
	page := func(code int, data Row) {
		data["Title"], data["Form"], data["Action"] = f.Title, f, action
		if f.About != nil {
			data["Back"] = Row{"Href": base + "/form/" + name, "Label": f.About.Label}
			if about != nil {
				data["Subject"], data["Title"], data["Found"] = about, about.Title, true
			}
		}
		if f.Files != nil {
			data["Files"] = f.Files
		}
		if data["Asked"] == nil {
			data["Asked"] = portalAsks(f.Inputs, r.PostForm)
		}
		if data["Nonce"] == nil {
			data["Nonce"] = fmt.Sprintf("%d-%s", b.time().Unix(), newNonce())
		}
		draw(code, "form", data)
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
	form, ok := openForm(w, r, &f)
	if !ok {
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
		// What somebody wrote stays in the form when something is wrong.
		r.PostForm = form
	}
	sent := r.MultipartForm != nil && len(r.MultipartForm.File["files"]) > 0
	refused := func(e error) {
		data := Row{"Wrong": toldOutside(e), "Again": sent}
		page(wrongCode(w, e), data)
	}
	if e := b.fair(form); e != nil {
		refused(e)
		return
	}
	said, e := saidIn(f.Inputs, form)
	if e != nil {
		refused(e)
		return
	}
	files, e := openFiles(r, f.Files)
	if e != nil {
		refused(e)
		return
	}
	work, e := b.onceOnly(r, name, form, cmp.Or(f.Hourly, formHourly), func() error { return a.portalTakes(r, name, id, said, files, form.Get("form")) })
	if e != nil {
		refused(e)
		return
	}
	if work > 0 && len(files) > 0 {
		// A page cannot keep a file, so somebody has to choose it once more.
		page(http.StatusUnprocessableEntity, Row{"Work": work, "Again": true, "Wrong": "Many messages are coming in, so we check that this one comes from a browser. Choose your file again and send it once more."})
		return
	}
	if work > 0 {
		// Nothing is lost: the browser finds the number and sends it again.
		page(http.StatusUnprocessableEntity, Row{"Work": work, "Busy": true, "Nonce": form.Get("form")})
		return
	}
	http.Redirect(w, r, action+"/thanks", http.StatusSeeOther)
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
func (a *Engine) portalTakes(r *http.Request, name string, about int, said Row, files []receivedFile, nonce string) error {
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
	var own Row
	if !ok {
		// Somebody may have switched it off meanwhile.
		if f, own, ok = a.ownForm(name); !ok {
			return refuse("This is no longer open.")
		}
	}
	a.principal, a.origin = portalForm, "form "+name
	who := a.actor
	a.actor = Identity{Role: "admin", Login: portalForm}
	defer func() { a.actor = who }()
	values := a.formValues(&f, f.Opens, said)
	if own != nil {
		values = a.ownFormValues(own, f.Inputs, said)
	}
	if f.About != nil {
		if a.openTo(f.About, about) == nil {
			return refuse("This is no longer open.")
		}
		values[f.About.Link] = float64(about)
	}
	if f.Talk {
		_, e = a.take(a.mailing(), &received{from: &mail.Address{Name: argString(said, "name"), Address: argString(said, "address")}, subject: argString(said, "subject"), text: argString(said, "text"), key: portalWord + ":form:" + tokenHash(nonce)[:32]}, wrote{values: values, ready: true, login: portalForm})
		return e
	}
	s := a.state.clone()
	by := ""
	if own != nil {
		// Only this sets which form a record came in with.
		by = keptAction
	}
	x, e := a.applyDocument(&s, *a.resource(f.Opens), 0, values, true, by)
	if e != nil {
		return e
	}
	stores, e := a.filesAlong(&s, joinRecord(f.Opens, num(x["id"])), files)
	if e != nil {
		return e
	}
	if e = a.commit(s); e != nil {
		a.dropBlobs(stores)
	}
	return e
}
