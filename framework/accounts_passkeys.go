package binnenkern

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Passkeys follow Web Authentication, https://www.w3.org/TR/webauthn-3/. This
// server does not ask who made a passkey, so it needs neither certificates nor
// the formats around them: browsers hand over the public key as it is.

// passkey is one of the passkeys of a person. Only the public half is here.
type passkey struct {
	ID    string `json:"id"`
	Key   []byte `json:"key"`
	Place string `json:"place"`
	Name  string `json:"name"`
	Count uint32 `json:"count,omitempty"`
	// Verified tells that the device checked who holds it when the passkey was
	// made, with a finger, a face or a PIN. Only then it replaces a password.
	Verified bool       `json:"verified,omitempty"`
	Synced   bool       `json:"synced,omitempty"`
	Added    time.Time  `json:"added"`
	Used     *time.Time `json:"used,omitempty"`
}

// pending is something that was started and waits for a passkey. It works once.
type pending struct {
	Hash string `json:"hash"`
	// Kind is "enter" for signing in with only a passkey, "second" for the step
	// after a password, "first" for somebody who has to add a passkey before
	// going on, and "add" for one more.
	Kind    string    `json:"kind"`
	Account int       `json:"account,omitempty"`
	Address string    `json:"address"`
	Expires time.Time `json:"expires"`
	// Body is what somebody asked for and has to confirm, see bookingAsked.
	Body string `json:"body,omitempty"`
}

const (
	pendingFor   = 10 * time.Minute
	mostPending  = 300
	mostPasskeys = 20
)

var raw64 = base64.RawURLEncoding

// site is where the passkeys of this application belong.
type site struct{ origin, host string }

// passkeySite says for which site a browser may use passkeys. An address with
// numbers cannot have any.
func (a *Engine) passkeySite(r *http.Request) site {
	if a.opt.Federation != nil {
		return site{}
	}
	origin := a.opt.Address
	if origin == "" {
		origin = "http://" + r.Host
	}
	u, e := url.Parse(origin)
	if e != nil || u.Hostname() == "" || net.ParseIP(u.Hostname()) != nil || a.opt.Address == "" && u.Hostname() != "localhost" {
		return site{}
	}
	return site{strings.ToLower(origin), strings.ToLower(u.Hostname())}
}

// proof is what the browser sends after somebody used or made a passkey.
type proof struct {
	id, user         string
	client, data     []byte
	signature, key   []byte
	verified, synced bool
	count            uint32
}

var errPasskey = refuse("This passkey did not work. Try again, or sign in with your password.")

var errStranger = refuse("This passkey is not known here any more. Sign in with your password.")

const goneKey = "This passkey is not there any more."

func (x *account) passkey(id string) int {
	return slices.IndexFunc(x.Passkeys, func(k passkey) bool { return k.ID == id })
}

func readProof(form url.Values) (*proof, error) {
	p := &proof{id: form.Get("id"), user: form.Get("user")}
	for name, to := range map[string]*[]byte{"client": &p.client, "data": &p.data, "signature": &p.signature, "public": &p.key} {
		b, e := raw64.DecodeString(form.Get(name))
		if e != nil {
			return nil, errPasskey
		}
		*to = b
	}
	if id, e := raw64.DecodeString(p.id); e != nil || len(id) == 0 || len(id) > 1023 || raw64.EncodeToString(id) != p.id {
		return nil, errPasskey
	}
	return p, nil
}

// check holds what the browser and the device say against what was asked.
func (p *proof) check(kind, challenge string, at site) error {
	var c struct {
		Type        string `json:"type"`
		Challenge   string `json:"challenge"`
		Origin      string `json:"origin"`
		CrossOrigin bool   `json:"crossOrigin"`
		TopOrigin   string `json:"topOrigin"`
	}
	if at.host == "" || json.Unmarshal(p.client, &c) != nil || c.Type != kind || subtle.ConstantTimeCompare([]byte(c.Challenge), []byte(challenge)) != 1 || c.Origin != at.origin || c.CrossOrigin || c.TopOrigin != "" {
		return errPasskey
	}
	host := sha256.Sum256([]byte(at.host))
	if len(p.data) < 37 || subtle.ConstantTimeCompare(p.data[:32], host[:]) != 1 {
		return errPasskey
	}
	flags := p.data[32]
	present, eligible, backed := flags&1 != 0, flags&8 != 0, flags&16 != 0
	if !present || backed && !eligible {
		return errPasskey
	}
	p.verified, p.synced, p.count = flags&4 != 0, eligible, binary.BigEndian.Uint32(p.data[33:37])
	return nil
}

// made checks a new passkey. Nothing proves which device made it, and nothing
// has to: people can only add one to their own sign-in.
func (p *proof) made(challenge string, at site) error {
	if e := p.check("webauthn.create", challenge, at); e != nil {
		return e
	}
	// After the counter: the make of the device, and the name of the passkey.
	if p.data[32]&64 == 0 || len(p.data) < 55 {
		return errPasskey
	}
	n := int(binary.BigEndian.Uint16(p.data[53:55]))
	if len(p.data) < 55+n || raw64.EncodeToString(p.data[55:55+n]) != p.id {
		return errPasskey
	}
	if publicKey(p.key) == nil {
		return refuse("This device makes a kind of passkey that does not work here. Try another one.")
	}
	return nil
}

func publicKey(der []byte) crypto.PublicKey {
	k, e := x509.ParsePKIXPublicKey(der)
	if e != nil {
		return nil
	}
	switch k := k.(type) {
	case *ecdsa.PublicKey:
		if k.Curve == elliptic.P256() {
			return k
		}
	case ed25519.PublicKey:
		return k
	case *rsa.PublicKey:
		if k.N.BitLen() >= 2048 && k.N.BitLen() <= 8192 {
			return k
		}
	}
	return nil
}

// signed checks the signature of a passkey that is known here.
func (p *proof) signed(der []byte) bool {
	client := sha256.Sum256(p.client)
	message := append(slices.Clone(p.data), client[:]...)
	sum := sha256.Sum256(message)
	switch k := publicKey(der).(type) {
	case *ecdsa.PublicKey:
		return ecdsa.VerifyASN1(k, sum[:], p.signature)
	case ed25519.PublicKey:
		return ed25519.Verify(k, message, p.signature)
	case *rsa.PublicKey:
		return rsa.VerifyPKCS1v15(k, crypto.SHA256, sum[:], p.signature) == nil
	}
	return false
}

// used checks a passkey of this person and notes that it was used.
func (x *account) used(p *proof, challenge string, at site, now time.Time, alone bool) (what string, e error) {
	i := x.passkey(p.id)
	if i < 0 {
		return "", errPasskey
	}
	k := &x.Passkeys[i]
	if e := p.check("webauthn.get", challenge, at); e != nil {
		return "Passkey refused", e
	}
	if k.Place != at.host || k.Synced != p.synced || !p.signed(k.Key) {
		return "Passkey refused", errPasskey
	}
	// Alone it has to stand for two things: the device, and whoever holds it.
	if alone && (!p.verified || !k.Verified) {
		return "Passkey refused, the device did not check who holds it", refuse("Your device did not check that it is you. Sign in with your password, then use this passkey as the second step.")
	}
	if (p.count != 0 || k.Count != 0) && p.count <= k.Count {
		return "Passkey refused, it may have been copied", errPasskey
	}
	k.Count, k.Used = p.count, &now
	// After a password a device may show for the first time that it can check.
	k.Verified = k.Verified || !alone && p.verified
	return "", nil
}

// step says what has to follow a right password, if anything does. Roles are
// those that always need a passkey as well.
func (x *account) step(roles []string) string {
	required := slices.Contains(roles, x.Role)
	switch {
	case len(x.Passkeys) > 0 && (required || !x.Single):
		return "second"
	case len(x.Passkeys) == 0 && required:
		return "first"
	}
	return ""
}

// asks tells whether a role always needs a passkey as well.
func (b *book) asks(role string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Contains(b.second, role)
}

// begin starts something that waits for a passkey, and returns its token.
func (b *book) begin(t accountTx, kind string, id int, address string) (string, error) {
	token, hash := newToken()
	return token, t.pend(pending{Hash: hash, Kind: kind, Account: id, Address: address, Expires: b.time().Add(pendingFor)})
}

// challenge is what a passkey signs. For a step with a cookie it is not the
// token itself, which only the cookie holds.
func challenge(token string) string {
	sum := sha256.Sum256([]byte("challenge:" + token))
	return raw64.EncodeToString(sum[:])
}

// ask makes a challenge for somebody who wants to come in with only a passkey.
func (b *book) ask(ctx context.Context, address string) (token string, e error) {
	e = b.store.change(ctx, func(t accountTx) error {
		if e := t.prune(b.time()); e != nil {
			return e
		}
		n, e := t.pendings(address)
		if e != nil {
			return e
		}
		if n >= mostPending {
			return waiting{pendingFor}
		}
		token, e = b.begin(t, "enter", 0, address)
		return e
	})
	return token, e
}

// waits finds what a token is waiting for.
func (b *book) waits(ctx context.Context, token string) (w *pending, x *account, e error) {
	if token == "" {
		return nil, nil, nil
	}
	e = b.store.change(ctx, func(t accountTx) error {
		if w, e = t.pending(tokenHash(token), b.time()); e != nil || w == nil || w.Account == 0 {
			return e
		}
		x, e = t.byID(w.Account)
		return e
	})
	return w, x, e
}

const stepOver = "This took too long. Sign in again."

// enterWith signs somebody in with a passkey, alone or after the password.
func (b *book) enterWith(ctx context.Context, token string, p *proof, at site, v visitor) (string, error) {
	now := b.time()
	made := ""
	var refused error
	e := b.store.change(ctx, func(t accountTx) error {
		hash := tokenHash(token)
		w, e := t.pending(hash, now)
		if e != nil {
			return e
		}
		if w == nil || w.Kind != "enter" && w.Kind != "second" {
			refused = refuse(stepOver)
			return nil
		}
		alone := w.Kind == "enter"
		var x *account
		if alone {
			// Whatever comes of it, a challenge is good for one answer.
			if e = t.settle(hash); e != nil {
				return e
			}
			all, e := t.accounts()
			if e != nil {
				return e
			}
			for _, y := range all {
				if y.passkey(p.id) >= 0 {
					x = y
				}
			}
			if x == nil || p.user == "" || p.user != x.Handle {
				refused = errStranger
				return nil
			}
		} else {
			// Only a passkey of the person whose password was right counts.
			if x, e = t.byID(w.Account); e != nil {
				return e
			}
			if x == nil || p.user != "" && p.user != x.Handle {
				refused = errPasskey
				return nil
			}
		}
		line := accountNote{At: now, Account: x.ID, Who: x.Login, Address: v.address, Device: v.device}
		if line.What, refused = x.used(p, challenge(token), at, now, alone); refused != nil {
			if line.What == "" {
				return nil
			}
			return t.note(line)
		}
		if !x.live(now) {
			line.What, refused = "Refused, access is stopped", refuse("Your access was stopped. Ask an administrator.")
			return t.note(line)
		}
		on, e := t.signOn()
		if e != nil {
			return e
		}
		if alone && on.closes(x) {
			line.What, refused = "Right passkey, but only the provider counts", on.refusal()
			return t.note(line)
		}
		if e = t.settle(hash); e != nil {
			return e
		}
		what := "Signed in with a password and a passkey"
		if alone {
			what = "Signed in with a passkey"
		}
		made, e = b.admit(t, x, v, what)
		return e
	})
	if e == nil {
		e = refused
	}
	if e != nil {
		return "", e
	}
	return made, nil
}

// admit starts a session for somebody who showed enough.
func (b *book) admit(t accountTx, x *account, v visitor, what string) (string, error) {
	now := b.time()
	x.Failed, x.Near, x.Seen = 0, 0, &now
	if x.Listed != nil && x.Listed.Moved {
		// The person knows the new address too.
		l := *x.Listed
		l.Moved = false
		x.Listed = &l
	}
	x.Places = slices.DeleteFunc(x.Places, func(p station) bool { return p.Address == v.address })
	x.Places = append(x.Places, station{v.address, now})
	x.Places = x.Places[max(0, len(x.Places)-mostPlaces):]
	if e := t.save(x); e != nil {
		return "", e
	}
	if e := t.forget(tokenHash("login:"+x.Login), v.address); e != nil {
		return "", e
	}
	token, id := newToken()
	if e := t.start(session{id, x.ID, now, now, v.address, v.device}); e != nil {
		return "", e
	}
	return token, t.note(accountNote{At: now, Account: x.ID, Who: x.Login, By: x.Login, What: what, Address: v.address, Device: v.device})
}

func wantedText(x Row) string { b, _ := json.Marshal(x); return string(b) }

// tidyName keeps the name of a passkey short and on one line.
func tidyName(s, otherwise string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }), " ")
	if r := []rune(s); len(r) > 60 {
		s = string(r[:60])
	}
	return cmpOr(s, otherwise)
}

// addPasskey keeps a new passkey. For somebody who had to add one before going
// on it also starts the session.
func (b *book) addPasskey(ctx context.Context, token string, p *proof, name string, at site, v visitor, mine int) (string, error) {
	now := b.time()
	made := ""
	e := b.store.change(ctx, func(t accountTx) error {
		hash := tokenHash(token)
		w, e := t.pending(hash, now)
		if e != nil {
			return e
		}
		if w == nil || w.Kind != "add" && w.Kind != "first" || w.Kind == "add" && w.Account != mine {
			return refuse(stepOver)
		}
		if e = p.made(challenge(token), at); e != nil {
			return e
		}
		all, e := t.accounts()
		if e != nil {
			return e
		}
		var x *account
		for _, y := range all {
			// Nobody can take over the passkey of somebody else.
			if y.passkey(p.id) >= 0 {
				return refuse("This passkey is already in use.")
			}
			if y.ID == w.Account {
				x = y
			}
		}
		if x == nil || !x.live(now) {
			return forbidden
		}
		if w.Kind == "first" && len(x.Passkeys) > 0 {
			return refuse(stepOver)
		}
		if len(x.Passkeys) >= mostPasskeys {
			return refuse("Remove a passkey first. Twenty is the most.")
		}
		if e = t.settle(hash); e != nil {
			return e
		}
		k := passkey{ID: p.id, Key: p.key, Place: at.host, Name: tidyName(name, v.device), Count: p.count, Verified: p.verified, Synced: p.synced, Added: now}
		x.Passkeys = append(x.Passkeys, k)
		if e = t.save(x); e != nil {
			return e
		}
		if e = t.note(accountNote{At: now, Account: x.ID, Who: x.Login, By: x.Login, What: "Added the passkey " + k.Name, Address: v.address, Device: v.device}); e != nil {
			return e
		}
		if w.Kind == "first" {
			made, e = b.admit(t, x, v, "Signed in with a password and a new passkey")
		}
		return e
	})
	if e != nil {
		return "", e
	}
	return made, nil
}

// ownPassword asks for the present password before something that decides who
// can come in. A computer that was left open is not enough.
func (b *book) ownPassword(ctx context.Context, id int, password string, v visitor) (*account, error) {
	x := b.find(func(x *account) bool { return x.ID == id })
	if x == nil {
		return nil, forbidden
	}
	key := tokenHash("change:" + x.Login)
	now := b.time()
	if e := b.store.change(ctx, func(t accountTx) error {
		tries, e := t.tries(key, v.address, now.Add(-tryWindow))
		if e != nil {
			return e
		}
		if n := len(slices.DeleteFunc(tries, func(y try) bool { return y.Login != key })); n >= freeTries {
			return waiting{tryWindow}
		}
		return t.try(try{key, v.address, true, now})
	}); e != nil {
		return nil, e
	}
	ok, e := passwordFits(ctx, password, x.Secret)
	if e != nil {
		return nil, e
	}
	if e = b.store.change(ctx, func(t accountTx) error {
		if ok {
			return t.forget(key, "")
		}
		return t.note(accountNote{At: now, Account: x.ID, Who: x.Login, By: x.Login, What: "Wrong password while changing the sign-in", Address: v.address, Device: v.device})
	}); e != nil {
		return nil, e
	}
	if !ok {
		return nil, refuse("Your present password is not right.")
	}
	return x, nil
}

// alterMine changes something about the passkeys of whoever is signed in.
func (b *book) alterMine(ctx context.Context, id int, v visitor, change func(x *account) (string, error)) error {
	return b.store.change(ctx, func(t accountTx) error {
		x, e := t.byID(id)
		if e != nil {
			return e
		}
		if x == nil || !x.live(b.time()) {
			return forbidden
		}
		what, e := change(x)
		if e != nil {
			return e
		}
		if e = t.save(x); e != nil {
			return e
		}
		return t.note(accountNote{At: b.time(), Account: x.ID, Who: x.Login, By: x.Login, What: what, Address: v.address, Device: v.device})
	})
}

// ready starts adding a passkey for somebody who is signed in.
func (b *book) ready(ctx context.Context, id int, v visitor) (token string, x *account, e error) {
	e = b.store.change(ctx, func(t accountTx) error {
		if x, e = t.byID(id); e != nil {
			return e
		}
		if x == nil || !x.live(b.time()) {
			return forbidden
		}
		if e = b.handle(t, x); e != nil {
			return e
		}
		token, e = b.begin(t, "add", id, v.address)
		return e
	})
	return token, x, e
}

// handle gives a person the name under which devices keep their passkeys. It
// says nothing about the person.
func (b *book) handle(t accountTx, x *account) error {
	if x.Handle != "" {
		return nil
	}
	x.Handle, _ = newToken()
	return t.save(x)
}

// wanted describes the passkey a browser has to make or use.
func (a *Engine) wanted(token string, x *account, at site) Row {
	ids := []string{}
	out := Row{"challenge": challenge(token), "host": at.host}
	if x != nil {
		for _, k := range x.Passkeys {
			ids = append(ids, k.ID)
		}
		out["user"], out["login"], out["name"] = x.Handle, x.Login, cmpOr(x.Name, x.Login)
	}
	out["known"], out["app"] = ids, a.door.name
	return out
}
