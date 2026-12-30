package binnenkern

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/mail"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

//go:embed portal.html
var portalHTML string

//go:embed portal.css
var portalCSS string

//go:embed portal.js
var portalJS string

//go:embed work.js
var workJS string

var portalTemplates = &ownPage{name: "portal", text: portalHTML}

const (
	portalPage = 25
	// A person writes less than this in an hour, and stays below it in a day.
	portalWrites = 40
	mostUploads  = 5
)

// portalHTTP answers every address of the portal, and tells whether it did. It
// never hands a request on: what it does not know does not exist.
func (a *Engine) portalHTTP(w http.ResponseWriter, r *http.Request, alone bool) bool {
	base := "/" + portalWord
	if a.opt.Company != "" {
		base = "/" + a.opt.Company + base
	}
	path, ok := strings.CutPrefix(r.URL.Path, base)
	if !ok || path != "" && path[0] != '/' {
		return false
	}
	if !rightPlace(w, r) {
		return true
	}
	c := a.announced.Load().Portal
	if c == nil || a.lobby == nil || a.opt.ReadAPI {
		http.NotFound(w, r)
		return true
	}
	w.Header().Set("Referrer-Policy", "same-origin")
	if path == "" {
		http.Redirect(w, r, base+"/", http.StatusSeeOther)
		return true
	}
	if strings.Contains(path, "//") || strings.Contains(path, "..") || strings.Contains(path, "\\") {
		a.portalMissing(w, r, c, nil)
		return true
	}
	if r.Method != "GET" && r.Method != "HEAD" && r.Method != "POST" {
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return true
	}
	// The page for the staff uses this style, also when a browser signs in with a
	// key each time. Nothing in it is secret.
	if path == "/portal.css" && r.Method != "POST" {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Write([]byte(portalCSS + mirrorCSS))
		return true
	}
	// Scripts speak to customers like the pages do.
	speakTo(w, textsOf(w).customers())
	if script := map[string]string{"/portal.js": portalJS, "/work.js": workJS, "/call.js": guestCallJS + callJS}[path]; script != "" && r.Method != "POST" {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Write([]byte(sayJS + script))
		return true
	}
	if path == "/call.css" && r.Method != "POST" {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Write([]byte(portalCallCSS))
		return true
	}
	// The keys of programs and the settings of the server are for people here.
	if r.Header.Get("Authorization") != "" {
		http.Error(w, "The portal takes no keys", http.StatusUnauthorized)
		return true
	}
	guest, inCall := strings.CutPrefix(path, "/call/")
	inCall = inCall && a.opt.Calls != nil
	if token, ok := strings.CutSuffix(guest, "/line"); ok && inCall {
		// This goes on as long as the call, so nothing may hold it back.
		a.guestLineHTTP(w, r, token)
		return true
	}
	// Only the choice of light or dark comes from this writer.
	out := &mountedWriter{ResponseWriter: w, theme: themeOf(r)}
	defer func() {
		if v := recover(); v != nil {
			panic(v)
		}
		out.flush()
	}()
	w = out
	c = c.in(textsOf(w))
	if name, ok := strings.CutPrefix(path, "/form/"); ok {
		a.portalFormHTTP(w, r, c, name, base)
		return true
	}
	if word, ok := strings.CutPrefix(path, "/meet/"); ok {
		a.portalMeetHTTP(w, r, c, word, base, alone)
		return true
	}
	if word, ok := strings.CutPrefix(path, "/stop/"); ok {
		a.portalStopHTTP(w, r, c, word, base)
		return true
	}
	if word, ok := strings.CutPrefix(path, "/answer/"); ok {
		a.portalAnswerHTTP(w, r, word, base, alone)
		return true
	}
	if inCall {
		a.portalCallHTTP(w, r, c, guest, base, alone)
		return true
	}
	if r.Method == "POST" && (path == "/login" || path == "/my_access") {
		// Passkeys, keys and roles are not for people outside.
		form, ok := formOf(w, r)
		if !ok {
			return true
		}
		if may := map[string][]string{"/login": {"", "leave", "forgot"}, "/my_access": {"password", "out"}}; !slices.Contains(may[path], form.Get("do")) {
			http.Error(w, "Unknown request", http.StatusBadRequest)
			return true
		}
	}
	q := r.Clone(r.Context())
	q.URL.Path, q.URL.RawPath = path, ""
	q, served := a.lobby.enter(w, q)
	if served {
		return true
	}
	v := visitOf(q)
	if v == nil || v.person == nil || v.session == nil {
		http.Error(w, "Sign in required", http.StatusUnauthorized)
		return true
	}
	a.portalInside(w, q, v, alone)
	return true
}

// portalInside answers somebody who is signed in.
func (a *Engine) portalInside(w http.ResponseWriter, r *http.Request, v *visit, alone bool) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if r.Method == "POST" {
		// What is sent is read before anything waits for it.
		limit := int64(64 * 1024)
		if f := a.announced.Load().Files; f != nil && strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			limit = f.limit() + formRoom
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		if e := r.ParseMultipartForm(limit); e != nil && !errors.Is(e, http.ErrNotMultipart) {
			a.portalStop(w, http.StatusRequestEntityTooLarge, "This is too large", "Send fewer or smaller files.")
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		if e := a.lobby.door.allow(r.Context(), fmt.Sprintf("writes:%d", v.account), "", time.Hour, portalWrites, 0); e != nil {
			a.portalStop(w, wrongCode(w, e), "One moment", complain(e))
			return
		}
		if len(parts) == 3 && parts[2] == "pay" && a.announced.Load().Paying != nil {
			a.portalPays(w, r, v, parts)
			return
		}
	}
	var release func()
	var e error
	if r.Method == "POST" {
		release, e = a.commandDecision(r.Context())
	} else {
		release, e = a.acquire(!alone)
	}
	if e != nil {
		log.Print("portal: ", e)
		a.portalStop(w, http.StatusServiceUnavailable, "The portal does not answer now", "Try again in a moment.")
		return
	}
	defer release()
	g := a.patron(v.person, asks(r))
	if g == nil {
		a.lobby.writeCookie(w, r, "")
		a.lobby.doorPage(w, http.StatusForbidden, "dead", Row{"Title": "This sign-in no longer works", "Text": "Your details have changed since you were invited. Ask your contact for a new invitation."})
		return
	}
	if r.Method == "POST" {
		a.principal, a.origin = portalName(g.contact), "POST "+portalWord
	}
	// The log of who read what holds people outside as well.
	seen := r.Clone(r.Context())
	seen.URL.Path = "/" + portalWord
	if e := a.access(seen, Identity{Login: portalName(g.contact)}); e != nil {
		a.portalStop(w, http.StatusServiceUnavailable, "The portal does not answer now", "Try again in a moment.")
		return
	}
	speakTo(w, g.a.words().customers())
	w.Header().Set("Content-Language", g.a.execution().Language)
	w.Header().Add("Vary", "Accept-Language")
	if r.Method == "POST" {
		a.portalWrite(w, r, g, parts)
		return
	}
	q := r.URL.Query()
	c := g.c.record(parts[0])
	id := 0
	if len(parts) > 1 {
		id = parseID(parts[1])
	}
	switch {
	case r.URL.Path == "/":
		g.show(w, 200, "home", g.homePage())
	case r.URL.Path == "/my_access":
		g.show(w, 200, "mine", Row{"Title": "Your sign-in", "At": "my_access", "Wrong": v.wrong, "Done": map[string]string{"password": "Your password is changed. You are signed out everywhere else.", "out": "You are signed out everywhere else."}[q.Get("done")], "Shortest": shortestPassword})
	case parts[0] == "statement" && g.c.Statement != nil && (len(parts) == 1 || len(parts) == 2 && parts[1] == "pdf" && g.c.Statement.Print):
		g.statementPage(w, r, len(parts) == 2)
	case g.c.Help != nil && parts[0] == g.c.Help.Resource:
		g.helpHTTP(w, r, parts)
	case c == nil:
		a.portalMissing(w, r, g.c, g)
	case len(parts) == 1:
		g.show(w, 200, "list", g.listPage(c, q))
	case len(parts) == 2 && parts[1] == "new" && c.New != nil:
		g.show(w, 200, "write", g.writePage(c, q.Get("about"), nil, ""))
	case len(parts) == 2 && parts[1] == shopWord && c.Shop != nil:
		g.shopHTTP(w, c, q)
	case id == 0 || parts[1] != strconv.Itoa(id) || g.sees(c.Resource, id) == nil:
		a.portalMissing(w, r, g.c, g)
	case len(parts) == 2:
		done, wrong := g.payReturn(w, r, c, id)
		g.show(w, 200, "record", g.recordPage(c, id, cmpOr(done, doneWord(g.c, c, q.Get("done"))), wrong, nil, ""))
	case len(parts) == 3 && parts[2] == "pay" && g.payGoes(w, r, c, id):
	case len(parts) == 3 && parts[2] == "pdf" && c.Print && g.fits(c.Resource, c.Scope, g.sees(c.Resource, id)):
		name, raw, e := g.a.printPDF(c.Resource, id, "")
		g.send(w, r, name, "application/pdf", raw, e)
	case len(parts) == 4 && parts[2] == "file" && c.Talk:
		g.sendAttached(w, r, c, id, parts[3])
	default:
		a.portalMissing(w, r, g.c, g)
	}
}

func (g *patron) send(w http.ResponseWriter, r *http.Request, name, kind string, raw []byte, e error) {
	if e != nil {
		log.Print("portal: ", e)
		g.show(w, http.StatusInternalServerError, "lost", Row{"Title": "This document cannot be made now", "Text": "Try again in a moment. If it stays like this, ask your contact for it."})
		return
	}
	g.a.sendFile(w, r, name, kind, raw)
}

// sendAttached sends a file that went along with an email this customer can
// read. No other file has an address here.
func (g *patron) sendAttached(w http.ResponseWriter, r *http.Request, c *PortalRecord, id int, text string) {
	file := parseID(text)
	m, k := g.a.mailing(), g.a.filing()
	for _, x := range g.emails(c.Resource, id) {
		if file == 0 || k == nil || !slices.Contains(strings.Split(argString(x, m.files), ","), strconv.Itoa(file)) {
			continue
		}
		y := k.full.state.find(k.r.Route, file)
		if y == nil || y[k.removed] == true {
			break
		}
		raw, e := g.a.readBlob(argString(y, k.store), argString(y, k.key))
		g.send(w, r, argString(y, k.title), argString(y, k.kind), raw, e)
		return
	}
	g.a.main().portalMissing(w, r, g.c, g)
}

func (a *Engine) portalMissing(w http.ResponseWriter, r *http.Request, c *Portal, g *patron) {
	data := Row{"Title": "This page does not exist", "Text": "It may have been removed, or the address is not complete."}
	if g != nil {
		g.show(w, http.StatusNotFound, "lost", data)
		return
	}
	a.lobby.doorPage(w, http.StatusNotFound, "dead", data)
}

// portalStop says why something did not go on.
func (a *Engine) portalStop(w http.ResponseWriter, code int, title, text string) {
	a.lobby.doorPage(w, code, "dead", Row{"Title": title, "Text": text})
}

func showPortal(w http.ResponseWriter, code int, name string, data Row) {
	var out bytes.Buffer
	data["Tongues"] = tongues(w)
	if e := portalTemplates.execute(&out, name, data, textsOf(w)); e != nil {
		log.Print("portal: ", e)
		http.Error(w, "The page cannot be shown", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	w.Write(out.Bytes())
}

// show writes a page with the menu around it.
func (g *patron) show(w http.ResponseWriter, code int, name string, data Row) {
	at, _ := data["At"].(string)
	type link struct {
		Href, Label string
		On          bool
		Count       int
	}
	menu := []link{{g.base + "/", "Home", name == "home", 0}}
	for i := range g.c.Records {
		c := &g.c.Records[i]
		n := 0
		if c.Waits != nil {
			n = len(g.all(c, c.Waits.Scope))
		}
		menu = append(menu, link{g.base + "/" + c.Resource, c.Label, at == c.Resource, n})
	}
	if s := g.c.Statement; s != nil {
		menu = append(menu, link{g.base + "/statement", s.Label, at == "statement", 0})
	}
	if h := g.c.Help; h != nil {
		menu = append(menu, link{g.base + "/" + h.Resource, h.Label, at == h.Resource, 0})
	}
	data["Menu"], data["Base"], data["App"], data["Style"] = menu, g.base, g.c.Title, g.c.Style
	data["Customer"], data["Person"], data["Login"] = g.customer, g.name, g.address
	data["Places"] = g.places()
	x := g.a.execution()
	data["Lang"], data["Dir"] = x.Language, x.Direction
	showPortal(w, code, name, data)
}

type portalPlace struct {
	Name, Href string
	Here       bool
}

// places are the companies here that this customer deals with.
func (g *patron) places() []portalPlace {
	root := g.a.main()
	all := root.places(Identity{Role: "admin"})
	if len(all) < 2 {
		return nil
	}
	var out []portalPlace
	for _, p := range all {
		href := "/" + portalWord + "/"
		if p.Word != "first" {
			href = "/" + p.Word + href
		}
		out = append(out, portalPlace{p.Name, href, p.Here})
	}
	return out
}

// portalItem is a record in a list.
type portalItem struct {
	Href, Number, Title, State, Tone string
	Cells                            []portalCell
}
type portalCell struct {
	Label, Text, Href string
	Number            bool
}

// filledCells leaves out a column without anything in it, such as the unit.
func filledCells(heads []portalCell, lines [][]portalCell) ([]portalCell, [][]portalCell) {
	for i := len(heads) - 1; i > 0 && len(lines) > 0; i-- {
		if slices.ContainsFunc(lines, func(line []portalCell) bool { return line[i].Text != "" }) {
			continue
		}
		heads = slices.Delete(heads, i, i+1)
		for j := range lines {
			lines[j] = slices.Delete(lines[j], i, i+1)
		}
	}
	return heads, lines
}

func (g *patron) number(route string, id int) string {
	return numberOf(g.a.resource(route), id)
}

// cell writes a field in words. A link to a record that this customer cannot
// see is empty.
func (g *patron) cell(c *PortalRecord, r *Resource, name string, x Row) portalCell {
	f := r.field(name)
	out := portalCell{Label: cmpOr(c.Names[name], f.Label), Number: f.Type == "number" && f.Ref == ""}
	if x[f.Key] == nil {
		return out
	}
	if to := g.c.record(f.Ref); f.Ref != "" && to != nil {
		if id := num(x[f.Key]); g.sees(f.Ref, id) != nil {
			out.Text, out.Href = g.number(f.Ref, id), fmt.Sprintf("%s/%s/%d", g.base, f.Ref, id)
		}
		return out
	}
	if name == c.State {
		out.Text, _ = g.state(c, x)
		return out
	}
	out.Text = (&view{a: g.a}).cell(*f, r.project(x, true))
	return out
}

// state is where a record stands, in the words of the portal.
func (g *patron) state(c *PortalRecord, x Row) (text, tone string) {
	for _, m := range c.Marks {
		if g.fits(c.Resource, m.Scope, x) {
			return m.Label, m.Tone
		}
	}
	if c.State == "" {
		return "", ""
	}
	value := argString(x, g.a.resource(c.Resource).field(c.State).Key)
	if s, ok := c.States[value]; ok {
		return s.Label, s.Tone
	}
	return g.a.word(value), ""
}
func (g *patron) title(c *PortalRecord, x Row) string {
	if f := g.a.headline(c.Resource); f != nil {
		return argString(x, f.Key)
	}
	return ""
}
func (g *patron) item(c *PortalRecord, x Row) portalItem {
	r, id := g.a.resource(c.Resource), num(x["id"])
	out := portalItem{Href: fmt.Sprintf("%s/%s/%d", g.base, c.Resource, id), Number: numberOf(r, id), Title: g.title(c, x)}
	out.State, out.Tone = g.state(c, x)
	for _, name := range c.Columns {
		out.Cells = append(out.Cells, g.cell(c, r, name, x))
	}
	return out
}

func (g *patron) homePage() Row {
	type part struct {
		Label, Href, More string
		Items             []portalItem
		Count             int
	}
	var waits, latest []part
	news := []Row{}
	for i := range g.c.Records {
		c := &g.c.Records[i]
		if c.Waits != nil {
			rows := g.all(c, c.Waits.Scope)
			// Those that wait longest come first.
			slices.Reverse(rows)
			p := part{Label: c.Waits.Label, Href: g.base + "/" + c.Resource + "?view=" + url.QueryEscape(c.Waits.Scope), Count: len(rows)}
			for _, x := range rows[:min(len(rows), 5)] {
				p.Items = append(p.Items, g.item(c, x))
			}
			if len(rows) > 0 {
				waits = append(waits, p)
			}
		}
		rows := g.all(c, "")
		p := part{Label: c.Label, Href: g.base + "/" + c.Resource, Count: len(rows)}
		for _, x := range rows[:min(len(rows), 3)] {
			p.Items = append(p.Items, g.item(c, x))
		}
		if len(rows) > 0 {
			latest = append(latest, p)
		}
		if g.sells(c) {
			news = append(news, Row{"Href": g.base + "/" + c.Resource + "/" + shopWord, "Label": c.Shop.Title})
		}
		if c.New != nil {
			news = append(news, Row{"Href": g.base + "/" + c.Resource + "/new", "Label": c.New.Title})
		}
	}
	first, _, _ := strings.Cut(g.name, " ")
	if strings.Contains(first, "@") {
		first = ""
	}
	out := Row{"Title": "Home", "First": first, "Text": g.c.Text, "Waits": waits, "Latest": latest, "New": news}
	if h := g.c.Help; h != nil && len(g.toldAll()) > 0 {
		out["Help"] = Row{"Href": g.base + "/" + h.Resource, "Label": h.Label, "Text": h.Text}
	}
	return out
}

func (g *patron) listPage(c *PortalRecord, q url.Values) Row {
	type tab struct {
		Label, Href string
		On          bool
		Count       int
	}
	base := g.base + "/" + c.Resource
	search := strings.TrimSpace(q.Get("q"))
	search = cut(search, 100)
	address := func(view string, page int) string {
		v := url.Values{}
		if view != "" {
			v.Set("view", view)
		}
		if search != "" {
			v.Set("q", search)
		}
		if page > 1 {
			v.Set("page", strconv.Itoa(page))
		}
		if len(v) == 0 {
			return base
		}
		return base + "?" + v.Encode()
	}
	view := ""
	views := slices.Clone(c.Views)
	if c.Waits != nil && !slices.ContainsFunc(views, func(v PortalView) bool { return v.Scope == c.Waits.Scope }) {
		views = append([]PortalView{*c.Waits}, views...)
	}
	for _, v := range views {
		if v.Scope == q.Get("view") {
			view = v.Scope
		}
	}
	whole := g.all(c, "")
	tabs := []tab{{g.a.say("All"), address("", 1), view == "", len(whole)}}
	for _, v := range views {
		tabs = append(tabs, tab{v.Label, address(v.Scope, 1), view == v.Scope, len(g.all(c, v.Scope))})
	}
	rows := whole
	if view != "" {
		rows = g.all(c, view)
	}
	var found []portalItem
	for _, x := range rows {
		item := g.item(c, x)
		if search != "" {
			text := item.Number + " " + item.Title + " " + item.State
			for _, y := range item.Cells {
				text += " " + y.Text
			}
			if !strings.Contains(strings.ToLower(text), strings.ToLower(search)) {
				continue
			}
		}
		found = append(found, item)
	}
	pages := max(1, (len(found)+portalPage-1)/portalPage)
	page := min(max(1, parseID(q.Get("page"))), pages)
	out := Row{"Title": c.Label, "At": c.Resource, "Empty": c.Text, "Tabs": tabs, "Search": search, "View": view, "Count": len(found), "Whole": len(whole), "Items": found[(page-1)*portalPage : min(page*portalPage, len(found))], "Page": page, "Pages": pages}
	if page > 1 {
		out["Before"] = address(view, page-1)
	}
	if page < pages {
		out["After"] = address(view, page+1)
	}
	if c.New != nil {
		out["New"] = Row{"Href": base + "/new", "Label": c.New.Title}
	} else if g.sells(c) {
		out["New"] = Row{"Href": base + "/" + shopWord, "Label": c.Shop.Title}
	}
	var heads []portalCell
	r := g.a.resource(c.Resource)
	for _, name := range c.Columns {
		heads = append(heads, g.cell(c, r, name, Row{}))
	}
	out["Heads"], out["States"] = heads, c.State != ""
	return out
}

type portalWay struct {
	PortalAction
	Asked []portalAsk
	Wrong string
}
type portalAsk struct {
	PortalInput
	Value string
	Most  int
	// Unit stands next to a number, such as EUR.
	Unit string
}

func portalAsks(inputs []PortalInput, sent url.Values) []portalAsk {
	var out []portalAsk
	for _, in := range inputs {
		out = append(out, portalAsk{in, sent.Get(in.Name), in.most(), ""})
	}
	return out
}

type portalFile struct{ Name, Size, Href string }
type portalMail struct {
	By, At, Subject, Body string
	Styled                template.HTML
	Mine                  bool
	Files                 []portalFile
}

// doneWord says what an action did. The address only names it.
func doneWord(p *Portal, c *PortalRecord, name string) string {
	switch name {
	case "":
		return ""
	case savedWord:
		return "The card is not used any more, and it is being removed."
	case "sent":
		return "Your message is sent. The answer appears here."
	case shopWord:
		if c.Shop != nil {
			return cmpOr(c.Shop.Done, "Thank you. We have your order.")
		}
	case "new":
		if c.New != nil {
			return cmpOr(c.New.Done, "Thank you. We have your message.")
		}
	}
	for _, x := range c.Actions {
		if x.Action == name {
			return x.Done
		}
	}
	return ""
}

func (g *patron) recordPage(c *PortalRecord, id int, done, wrong string, sent url.Values, do string) Row {
	x, r := g.sees(c.Resource, id), g.a.resource(c.Resource)
	item := g.item(c, x)
	out := Row{"Title": item.Number + " " + item.Title, "At": c.Resource, "Item": item, "One": c.One, "Back": Row{"Href": g.base + "/" + c.Resource, "Label": c.Label}, "Version": num(x["version"]), "Done": done, "Print": c.Print && g.fits(c.Resource, c.Scope, x), "Nonce": newNonce()}
	var fields, totals, texts []portalCell
	for _, name := range c.Fields {
		y := g.cell(c, r, name, x)
		if y.Text == "" {
			continue
		}
		if strings.Contains(y.Text, "\n") || utf8.RuneCountInString(y.Text) > 80 {
			texts = append(texts, y)
			continue
		}
		fields = append(fields, y)
	}
	for _, name := range c.Totals {
		if y := g.cell(c, r, name, x); y.Text != "" {
			totals = append(totals, y)
		}
	}
	out["Fields"], out["Totals"], out["Texts"] = fields, totals, texts
	if l := c.Lines; l != nil {
		rule, of := g.a.config.Lines[l.Resource], g.a.resource(l.Resource)
		rows := slices.Clone(g.a.state.where(l.Resource, of.field(rule.Link).Key, float64(id)))
		place := of.field(rule.Position).Key
		slices.SortStableFunc(rows, func(x, y Row) int { return num(x[place]) - num(y[place]) })
		var heads []portalCell
		var lines [][]portalCell
		for _, name := range l.Columns {
			heads = append(heads, g.cell(c, of, name, Row{}))
		}
		for _, y := range rows {
			var line []portalCell
			for _, name := range l.Columns {
				line = append(line, g.cell(c, of, name, y))
			}
			lines = append(lines, line)
		}
		out["Heads"], out["Lines"] = filledCells(heads, lines)
	}
	out["Related"] = g.related(c, x)
	if c.Shop != nil && c.Shop.Again != "" {
		if picks, _ := g.repeats(c, id); len(picks) > 0 {
			out["Again"] = Row{"Href": fmt.Sprintf("%s/%s/%s?from=%d", g.base, c.Resource, shopWord, id), "Label": c.Shop.Again}
		}
	}
	var ways []portalWay
	for _, way := range c.Actions {
		if g.a.unavailable(way.Action, x, true) != "" {
			continue
		}
		y := portalWay{PortalAction: way, Asked: portalAsks(way.Inputs, nil)}
		if do == way.Action {
			y.Asked, y.Wrong = portalAsks(way.Inputs, sent), wrong
			wrong = ""
		}
		ways = append(ways, y)
	}
	out["Ways"] = ways
	paying := ""
	if do == "pay" {
		paying = sent.Get("amount")
	}
	if y := g.savedPanel(c.Resource, x); y != nil {
		out["Card"] = y
	}
	if y := g.payPanel(c, x, paying); y != nil {
		out["Pay"] = y
	}
	if c.Talk {
		out["Talk"], out["Mails"] = true, g.thread(c, id)
		out["Upload"] = g.upload()
		if do == "message" {
			out["Text"], out["TalkWrong"] = sent.Get("text"), wrong
			wrong = ""
		}
	}
	for i := range g.c.Records {
		if y := &g.c.Records[i]; y.New != nil && y.About[c.Resource] != "" {
			out["Ask"] = Row{"Href": g.base + "/" + y.Resource + "/new?about=" + joinRecord(c.Resource, id), "Label": y.New.Title}
		}
	}
	out["Wrong"] = wrong
	return out
}

// upload says how much of a file somebody can send along, or nothing.
func (g *patron) upload() string {
	if k := g.a.filing(); k != nil {
		return weight(g.a.words(), int(k.limit()>>20*1000*1000))
	}
	return ""
}

// related lists the records that lead here, and those this one leads to.
func (g *patron) related(c *PortalRecord, x Row) []portalItem {
	var out []portalItem
	seen := map[string]bool{}
	add := func(to *PortalRecord, id int) {
		if y := g.sees(to.Resource, id); y != nil && !seen[joinRecord(to.Resource, id)] {
			seen[joinRecord(to.Resource, id)] = true
			item := g.item(to, y)
			item.Cells = []portalCell{{Text: to.One}}
			out = append(out, item)
		}
	}
	r := g.a.resource(c.Resource)
	for _, name := range c.Links {
		f := r.field(name)
		add(g.c.record(f.Ref), num(x[f.Key]))
	}
	for i := range g.c.Records {
		from := &g.c.Records[i]
		of := g.a.resource(from.Resource)
		for _, name := range from.Links {
			if f := of.field(name); f.Ref == c.Resource {
				for _, y := range g.a.state.where(from.Resource, f.Key, x["id"]) {
					add(from, num(y["id"]))
				}
			}
		}
	}
	return out
}

func (g *patron) thread(c *PortalRecord, id int) []portalMail {
	m, k := g.a.mailing(), g.a.filing()
	var out []portalMail
	for _, x := range g.emails(c.Resource, id) {
		y := portalMail{At: g.a.moment(argString(x, m.at)), Subject: argString(x, m.subject), Body: g.a.answersShown(argString(x, m.body)), Styled: g.a.styledIn(m, x)}
		if s := argString(x, m.status); s == mailReceived || s == mailRead {
			from, e := mail.ParseAddress(argString(x, m.from))
			if e == nil {
				y.By, y.Mine = cmpOr(from.Name, from.Address), strings.EqualFold(from.Address, g.address)
			}
		} else {
			y.By = cmp.Or(g.a.named(num(x[m.author])), g.a.companyName(), g.c.Title)
		}
		for text := range strings.SplitSeq(argString(x, m.files), ",") {
			if k == nil {
				break
			}
			if f := k.full.state.find(k.r.Route, parseID(text)); f != nil && f[k.removed] != true {
				y.Files = append(y.Files, portalFile{argString(f, k.title), weight(g.a.words(), num(f[k.size])), fmt.Sprintf("%s/%s/%d/file/%d", g.base, c.Resource, id, num(f["id"]))})
			}
		}
		out = append(out, y)
	}
	return out
}

func (g *patron) statementPage(w http.ResponseWriter, r *http.Request, pdf bool) {
	s := g.c.Statement
	years, _ := g.a.periods("year", 3)
	quarters, _ := g.a.periods("quarter", 2)
	type choice struct {
		Label, Href string
		On          bool
	}
	period := cmpOr(r.URL.Query().Get("period"), years[0])
	var choices []choice
	known := false
	for _, p := range slices.Concat(years, quarters) {
		known = known || p == period
	}
	if !known {
		period = years[0]
	}
	for _, p := range slices.Concat(years, quarters) {
		choices = append(choices, choice{g.a.periodName(p), g.base + "/statement?period=" + p, p == period})
	}
	if pdf {
		name, raw, e := g.a.printWith(g.a.config.Statements[s.Statement].Party, g.party, url.Values{"period": {period}})
		g.send(w, r, name, "application/pdf", raw, e)
		return
	}
	x, e := g.a.statement(s.Statement, g.party, period, true, 500)
	if e != nil {
		g.send(w, r, "", "", nil, e)
		return
	}
	unit, _ := x["unit"].(string)
	money := func(v any) string {
		n, _ := v.(float64)
		return g.a.exact(unit, n)
	}
	type line struct{ Date, Label, Number, Href, Plus, Less, Balance string }
	var lines []line
	rows, _ := x["rows"].([]Row)
	for _, y := range rows {
		route, id := y["route"].(string), num(y["id"])
		l := line{Date: g.a.viewerDate(y["date"]), Label: plain(y["label"]), Balance: money(y["balance"])}
		if g.sees(route, id) != nil {
			l.Number, l.Href = plain(y["number"]), fmt.Sprintf("%s/%s/%d", g.base, route, id)
		}
		if y["plus"] != 0.0 {
			l.Plus = money(y["plus"])
		}
		if y["less"] != 0.0 {
			l.Less = money(y["less"])
		}
		lines = append(lines, l)
	}
	earlier, _ := x["earlier"].(Row)
	opening := x["opening"]
	if earlier != nil && num(earlier["count"]) > 0 {
		opening = earlier["balance"]
	}
	out := Row{"Title": s.Label, "At": "statement", "Text": s.Text, "Choices": choices, "Lines": lines, "Opening": money(opening), "Closing": money(x["closing"]), "Plus": money(x["plus"]), "Less": money(x["less"])}
	if s.Print {
		out["PDF"] = g.base + "/statement/pdf?period=" + period
	}
	g.show(w, 200, "statement", out)
}

func (g *patron) writePage(c *PortalRecord, about string, sent url.Values, wrong string) Row {
	out := Row{"Title": c.New.Title, "At": c.Resource, "Form": *c.New, "Asked": portalAsks(c.New.Inputs, sent), "Action": g.base + "/" + c.Resource, "Back": Row{"Href": g.base + "/" + c.Resource, "Label": c.Label}, "Nonce": newNonce(), "Wrong": wrong, "Upload": g.upload()}
	if h := g.c.Help; h != nil {
		out["Likely"] = g.base + "/" + h.Resource
	}
	if route, id := splitRecord(about); c.About[route] != "" {
		if x := g.sees(route, id); x != nil {
			out["About"], out["AboutItem"] = about, g.item(g.c.record(route), x)
		}
	}
	return out
}

// saidIn reads the inputs of a form, and says what is wrong with them.
func saidIn(inputs []PortalInput, form url.Values) (Row, error) {
	out := Row{}
	for _, in := range inputs {
		text := cleanText(form.Get(in.Name))
		if in.Kind != "long" {
			text = strings.Join(strings.Fields(text), " ")
		}
		switch {
		case text == "" && in.Optional:
			continue
		case text == "":
			return nil, refuse("Fill in %q.", in.Label)
		case utf8.RuneCountInString(text) > in.most():
			return nil, refuse("%q takes up to %d characters.", in.Label, in.most())
		case len(in.Choices) > 0 && !slices.Contains(in.Choices, text):
			return nil, refuse("Choose one of the choices for %q.", in.Label)
		case in.Kind == "date":
			if _, e := time.Parse(time.DateOnly, text); e != nil {
				return nil, refuse("%q is not a day.", in.Label)
			}
		case in.Kind == "number":
			n, ok := numberIn(text)
			if !ok {
				return nil, refuse("%q is not a number.", in.Label)
			}
			out[in.Name] = n
			continue
		case in.Kind == "email":
			x, e := mail.ParseAddress(text)
			if e != nil || x.Address != text || !strings.Contains(text[strings.LastIndex(text, "@"):], ".") {
				return nil, refuse("%q is not a complete email address.", in.Label)
			}
			// An answer has to be able to reach it.
			if onlyAddress(text) == "" {
				return nil, refuse("%q is not a complete email address.", in.Label)
			}
		}
		out[in.Name] = text
	}
	return out, nil
}

func newNonce() string {
	token, _ := newToken()
	return token[:24]
}

// portalWrite does what somebody who is signed in asks for. The caller holds
// the lock for writing.
func (a *Engine) portalWrite(w http.ResponseWriter, r *http.Request, g *patron, parts []string) {
	c := g.c.record(parts[0])
	form := r.PostForm
	if r.MultipartForm != nil {
		form = r.MultipartForm.Value
	}
	orders := c != nil && c.Shop != nil && len(parts) == 1 && (form.Get("do") == shopWord || c.Shop.Codes && form.Get("do") == codeWord)
	if c == nil || len(parts) > 2 || len(parts) == 1 && c.New == nil && !orders {
		a.portalMissing(w, r, g.c, g)
		return
	}
	if orders {
		a.portalOrders(r.Context(), w, g, c, form)
		return
	}
	files, wrong := readFiles(r, a)
	if len(parts) == 1 {
		about := form.Get("about")
		in, e := saidIn(c.New.Inputs, form)
		if e == nil {
			e = wrong
		}
		if e == nil {
			var id int
			if id, e = a.portalOpens(g, c, about, form.Get("form"), in, files); e == nil {
				http.Redirect(w, r, fmt.Sprintf("%s/%s/%d?done=new", g.base, c.Resource, id), http.StatusSeeOther)
				return
			}
		}
		if g = g.again(a); g == nil {
			a.portalStop(w, http.StatusUnprocessableEntity, "This did not work", toldOutside(e))
			return
		}
		g.show(w, http.StatusUnprocessableEntity, "write", g.writePage(c, about, form, toldOutside(e)))
		return
	}
	id := parseID(parts[1])
	x := g.sees(c.Resource, id)
	if x == nil || parts[1] != strconv.Itoa(id) {
		a.portalMissing(w, r, g.c, g)
		return
	}
	do := form.Get("do")
	var e error
	done := do
	if do == "message" && c.Talk {
		done = "sent"
		if e = wrong; e == nil {
			e = a.portalMessage(g, c, x, form, files)
		}
	} else if do == savedWord && g.savedPanel(c.Resource, x) != nil {
		e = a.portalCard(g, c, id)
	} else {
		e = a.portalAct(g, c, x, do, form)
	}
	if e == nil {
		http.Redirect(w, r, fmt.Sprintf("%s/%s/%d?done=%s", g.base, c.Resource, id, url.QueryEscape(done)), http.StatusSeeOther)
		return
	}
	code := http.StatusUnprocessableEntity
	if errors.Is(e, conflict) {
		code = http.StatusConflict
	}
	if g = g.again(a); g == nil || g.sees(c.Resource, id) == nil {
		a.portalStop(w, code, "This is no longer here", toldOutside(e))
		return
	}
	g.show(w, code, "record", g.recordPage(c, id, "", toldOutside(e), form, do))
}

// again reads the records after a write, or after one that was refused.
func (g *patron) again(a *Engine) *patron {
	h := a.patron(g.who, "")
	if h != nil {
		h.a.actor.Preferences = g.a.actor.Preferences
	}
	return h
}

// toldOutside keeps the words of the application from people outside, because
// those can tell how it works inside.
func toldOutside(e error) string {
	var w waiting
	switch {
	case errors.Is(e, errAccount), errors.As(e, &w):
		return e.Error()
	case errors.Is(e, conflict):
		return "This changed in the meantime. Look at it again before you go on."
	}
	log.Print("portal: ", e)
	return "That did not work. Try again in a moment, or tell your contact."
}

func readFiles(r *http.Request, a *Engine) (out []receivedFile, e error) {
	k := a.filing()
	if k == nil || r.MultipartForm == nil {
		return nil, nil
	}
	for _, part := range r.MultipartForm.File["files"] {
		if part.Size == 0 && part.Filename == "" {
			continue
		}
		if len(out) == mostUploads {
			return nil, refuse("Send up to %d files at once.", mostUploads)
		}
		in, e := part.Open()
		if e != nil {
			return nil, e
		}
		raw, e := io.ReadAll(io.LimitReader(in, k.limit()+1))
		in.Close()
		if e != nil {
			return nil, e
		}
		name := fileName(part.Filename)
		if len(raw) == 0 {
			return nil, refuse("%s is empty.", name)
		}
		if int64(len(raw)) > k.limit() {
			return nil, refuse("%s is larger than %d MB.", name, k.limit()>>20)
		}
		out = append(out, receivedFile{name, raw})
	}
	return out, nil
}

// portalAct runs one of the actions of the portal on a record that the caller
// found for this customer.
func (a *Engine) portalAct(g *patron, c *PortalRecord, x Row, name string, form url.Values) error {
	i := slices.IndexFunc(c.Actions, func(y PortalAction) bool { return y.Action == name })
	if i < 0 {
		return refuse("Choose what to do.")
	}
	way := c.Actions[i]
	if form.Get("version") != strconv.Itoa(num(x["version"])) || g.a.unavailable(way.Action, x, true) != "" {
		return conflict
	}
	said, e := saidIn(way.Inputs, form)
	if e != nil {
		return e
	}
	in := Row{"id": x["id"], "version": x["version"]}
	for key, v := range said {
		in[key] = v
	}
	for key, text := range way.Values {
		if text == "{contact}" {
			in[key] = float64(g.contact)
			continue
		}
		f := a.input(a.config.Actions[name], key)
		in[key] = cut(strings.ReplaceAll(text, "{person}", g.name), f.Limit)
	}
	who := a.actor
	a.actor = Identity{Role: "admin", Login: portalName(g.contact)}
	defer func() { a.actor = who }()
	_, e = a.act(name, in, true, nil)
	return e
}

// from is the sender of whatever somebody writes here. It comes from the
// sign-in and never from the form.
func (g *patron) from() *mail.Address { return &mail.Address{Name: g.name, Address: g.address} }

// key names a message, so that the same one sent twice counts once.
func (g *patron) key(nonce string) string {
	return fmt.Sprintf("%s:%d:%s", portalWord, g.contact, tokenHash(cmpOr(nonce, newNonce()))[:32])
}

func (a *Engine) portalMessage(g *patron, c *PortalRecord, x Row, form url.Values, files []receivedFile) error {
	m := a.mailing()
	said, e := saidIn([]PortalInput{{Name: "text", Label: "Message", Kind: "long", Limit: cmp.Or(m.r.field(m.Emails.Body).Limit, 5000)}}, form)
	if e != nil {
		return e
	}
	key := g.key(form.Get("form"))
	if len(a.state.where(m.r.Route, m.key, key)) > 0 {
		return nil
	}
	id := num(x["id"])
	author := 0
	if f := a.resource(c.Resource).field(c.Owner); f != nil {
		author = num(x[f.Key])
	}
	subject := strings.TrimSpace("Re: " + g.title(c, x) + " [" + g.number(c.Resource, id) + "]")
	_, e = a.take(m, &received{from: g.from(), subject: subject, text: argString(said, "text"), key: key, files: files}, wrote{route: c.Resource, id: id, author: author, login: portalName(g.contact)})
	return e
}

// portalOpens makes a record from what a customer writes.
func (a *Engine) portalOpens(g *patron, c *PortalRecord, about, nonce string, in Row, files []receivedFile) (int, error) {
	m := a.mailing()
	key := g.key(nonce)
	if list := a.state.where(m.r.Route, m.key, key); len(list) > 0 {
		_, id := splitRecord(list[0][m.about])
		return id, nil
	}
	values := a.formValues(c.New, c.Resource, in)
	if route, id := splitRecord(about); c.About[route] != "" && g.sees(route, id) != nil {
		values[c.About[route]] = float64(id)
	}
	// Whose it is comes last, so nothing in a form can say otherwise.
	values[c.Party] = float64(g.party)
	if name := a.config.Mail.Records[c.Resource].Person; name != "" && a.resource(c.Resource).field(name).Ref == g.c.People {
		values[name] = float64(g.contact)
	}
	out, e := a.take(m, &received{from: g.from(), subject: argString(in, "subject"), text: argString(in, "text"), key: key, files: files}, wrote{values: values, ready: true, login: portalName(g.contact)})
	if e != nil {
		return 0, e
	}
	_, id := splitRecord(out["about"])
	return id, nil
}

// formValues puts what somebody wrote in the fields of a new record.
func (a *Engine) formValues(f *PortalForm, route string, in Row) Row {
	r, out := a.resource(route), Row{}
	for name, v := range f.Values {
		if text, ok := v.(string); ok && incomingWord.MatchString(text) {
			text = incomingWord.ReplaceAllStringFunc(text, func(w string) string { return argString(in, w[1:len(w)-1]) })
			if text = strings.TrimSpace(text); text == "" {
				continue
			}
			v = cut(text, r.field(name).Limit)
		}
		out[name] = v
	}
	return out
}

// allow counts what somebody does, and says no when it is too much. mine is
// the limit for one address, all the one for everybody together.
func (b *book) allow(ctx context.Context, key, from string, window time.Duration, all, mine int) error {
	now := b.time()
	key = tokenHash("portal:" + key)
	return b.store.change(ctx, func(t accountTx) error {
		if e := t.prune(now); e != nil {
			return e
		}
		here := "form " + from
		if from == "" {
			here = key
		}
		tries, e := t.tries(key, here, now.Add(-window))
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
		if total >= all || mine > 0 && own >= mine {
			return waiting{window}
		}
		return t.try(try{key, here, false, now})
	})
}
