package binnenkern

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// portalPays begins a payment. It runs before anything is held, because it
// waits for the provider.
func (a *Engine) portalPays(w http.ResponseWriter, r *http.Request, v *visit, parts []string) {
	route, id := parts[0], parseID(parts[1])
	base := "/" + portalWord
	if a.opt.Company != "" {
		base = "/" + a.opt.Company + base
	}
	here := strings.TrimSuffix(a.opt.Address, "/")
	if here == "" {
		here = "http://" + r.Host
		if a.overHTTPS(r) {
			here = "https://" + r.Host
		}
	}
	key, wrong := "", error(nil)
	amount, ok := numberIn(strings.TrimSpace(r.PostFormValue("amount")))
	if !ok {
		wrong = refuse("%q is not a number.", "Amount")
	} else {
		// Somebody who leaves does not leave half a payment behind.
		key, wrong = a.payStart(context.WithoutCancel(r.Context()), v.person, asks(r), route, id, amount, r.PostFormValue("save") == "yes", here+base)
	}
	if wrong == nil {
		http.Redirect(w, r, fmt.Sprintf("%s/%s/%d/pay?key=%s", base, route, id, key), http.StatusSeeOther)
		return
	}
	release, e := a.acquire(!a.distant())
	if e != nil {
		a.portalStop(w, http.StatusServiceUnavailable, "The portal does not answer now", "Try again in a moment.")
		return
	}
	defer release()
	g := a.patron(v.person, asks(r))
	if g == nil || errors.Is(wrong, missing) || g.c.record(route) == nil || g.sees(route, id) == nil {
		a.portalMissing(w, r, a.config.Portal, g)
		return
	}
	speakTo(w, g.a.words().customers())
	text := toldOutside(wrong)
	var t *payTrouble
	if errors.As(wrong, &t) {
		// What is wrong with a key is for people here.
		if text = t.text; t.key {
			text = "Paying online is not possible now. Tell your contact."
		}
	}
	g.show(w, http.StatusUnprocessableEntity, "record", g.recordPage(g.c.record(route), id, "", text, r.PostForm, "pay"))
}

// payGoes sends somebody on to the page of the provider. A form cannot do that
// by itself, because the pages here only send forms to this server.
func (g *patron) payGoes(w http.ResponseWriter, r *http.Request, c *PortalRecord, id int) bool {
	root := g.a.main()
	k := root.cashier()
	if k == nil || !g.pays(c.Resource) {
		return false
	}
	y := k.byKey(&root.state, r.URL.Query().Get("key"))
	if y == nil || num(k.of(y, k.Documents[c.Resource].Link)) != id || num(k.of(y, k.Payments.Person)) != g.contact {
		return false
	}
	at := k.text(y, k.Payments.Address)
	if k.of(y, k.Payments.Status) != payOpen || !payPlace(at, root.payAddress(k.text(y, k.Payments.Provider))) {
		http.Redirect(w, r, fmt.Sprintf("%s/%s/%d?paid=%s", g.base, c.Resource, id, k.text(y, k.Payments.Key)), http.StatusSeeOther)
		return true
	}
	w.Header().Set("Refresh", "0; url="+at)
	g.show(w, 200, "paygo", Row{"Title": "Pay", "At": c.Resource, "Back": Row{"Href": fmt.Sprintf("%s/%s/%d", g.base, c.Resource, id), "Label": g.number(c.Resource, id)},
		"Amount": g.payText(k, y), "Provider": payNames[k.text(y, k.Payments.Provider)], "Address": at, "Test": k.of(y, k.Payments.Test) == true})
	return true
}

func (g *patron) payText(k *cashier, y Row) string {
	return (&view{a: g.a}).cell(*k.list.field(k.Payments.Amount), k.list.project(y, true))
}

// payPanel is what the page of a document says about paying it online.
func (g *patron) payPanel(c *PortalRecord, x Row, sent string) Row {
	offer := g.offers(c.Resource, x)
	root := g.a.main()
	k := root.cashier()
	if k == nil || k.Documents[c.Resource].Link == "" {
		return nil
	}
	out := Row{}
	for _, y := range k.ofDocument(&root.state, c.Resource, num(x["id"])) {
		if k.of(y, k.Payments.Status) == payWorking {
			out["Working"] = append(asTexts(out["Working"]), g.payText(k, y))
		}
	}
	if offer != nil {
		r := g.a.resource(c.Resource)
		f := *r.field(k.Documents[c.Resource].Open)
		most := cloneRow(x)
		most[f.Key] = offer.Most
		scale := moneyScale(argString(x, r.field(f.CurrencyField).Key))
		out["Offer"], out["Most"], out["Test"], out["Provider"] = true, (&view{a: g.a}).cell(f, r.project(most, true)), offer.Test, offer.Provider
		if out["Amount"] = strconv.FormatFloat(offer.Amount, 'f', max(0, scale), 64); sent != "" {
			out["Amount"] = sent
		}
		out["Currency"], out["Step"], out["Limit"] = argString(x, r.field(f.CurrencyField).Key), strconv.FormatFloat(math.Pow(10, -float64(max(0, scale))), 'f', max(0, scale), 64), strconv.FormatFloat(offer.Most, 'f', max(0, scale), 64)
	}
	if offer != nil {
		g.savedOffer(k, c.Resource, x, out)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
func asTexts(v any) []string { x, _ := v.([]string); return x }
func cloneRow(x Row) Row {
	out := make(Row, len(x))
	for k, v := range x {
		out[k] = v
	}
	return out
}

// payReturn says how a payment ended, for somebody who comes back from the page
// of the provider. The address only names the payment. How it ended is what the
// provider said to this server.
func (g *patron) payReturn(w http.ResponseWriter, r *http.Request, c *PortalRecord, id int) (done, wrong string) {
	root, q := g.a.main(), r.URL.Query()
	k := root.cashier()
	if k == nil || k.Documents[c.Resource].Link == "" {
		return
	}
	key, left := q.Get("paid"), false
	if key == "" {
		key, left = q.Get("left"), true
	}
	y := k.byKey(&root.state, key)
	if y == nil || num(k.of(y, k.Documents[c.Resource].Link)) != id || num(k.of(y, k.Payments.Person)) != g.contact {
		return
	}
	status := k.text(y, k.Payments.Status)
	switch status {
	case payPaid:
		return "Your payment has arrived. Thank you.", ""
	case payWorking:
		return "Your payment is under way. With some ways to pay that takes a few days.", ""
	case payFailed:
		return "", "The payment was refused, and nothing was paid. You can try again."
	case payEnded:
		return "", "Nothing was paid."
	}
	if root.now().Sub(k.time(y, k.Payments.Checked)) > 2*time.Second {
		root.wake(num(y["id"]))
	}
	if left {
		return "", "Nothing was paid yet. You can go on whenever you like."
	}
	// The worker asks the provider in a moment. The page looks a few times.
	if n := parseID(q.Get("look")); n >= 0 && n < 15 {
		w.Header().Set("Refresh", fmt.Sprintf("%d; url=%s/%s/%d?paid=%s&look=%d", 2+n/3, g.base, c.Resource, id, key, n+1))
		return "We are checking your payment. This page shows it in a moment.", ""
	}
	log.Print("online payments: no answer yet for somebody who came back")
	return "We do not know yet whether your payment arrived. Look again later, and do not pay twice.", ""
}
