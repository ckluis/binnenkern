package binnenkern

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// PortalShop lets a customer make a document with lines, such as an order. They
// choose products and quantities, and nothing else about a line: prices, tax
// and terms come from the same rules as when somebody here writes it. The
// document starts the way every other one does, so what has to be checked or
// approved here still is.
type PortalShop struct {
	// The title, the button and what somebody can add, such as a reference.
	// Values can use {items}, a few words about what was chosen.
	PortalForm
	// Placed is a view of the documents that customers made. They see those
	// before anybody here has confirmed them.
	Placed string
	// Contact is the link to the person who sent it.
	Contact string `json:"Contact,omitempty"`
	// Item is the link of a line to a product, and Scope the view of products
	// that customers may choose. Fields of a product are shown next to its name.
	Item, Scope string
	Fields      []string `json:"Fields,omitempty"`
	// Quantity is a number on the line, and Unit the link to what it counts. The
	// name of the unit is in Per, and what one costs this customer in Price.
	Quantity string
	Unit     string `json:"Unit,omitempty"`
	Per      string `json:"Per,omitempty"`
	Price    string
	// Columns are the fields of the lines on the page before sending.
	Columns []string
	// Offers is a text of the promotions, such as their name. It is next to the
	// products they cover.
	Offers string `json:"Offers,omitempty"`
	// Codes asks for a coupon code before sending.
	Codes bool `json:"Codes,omitempty"`
	// Again is the button on a document that starts a new one with its lines.
	Again string `json:"Again,omitempty"`
}

const (
	shopWord  = "order"
	codeWord  = "code"
	shopPage  = 25
	shopLines = 100
	shopMost  = 1e6
)

func (a *Engine) checkPortalShop(p *Portal, c *PortalRecord, shows func(*Resource, string) error) error {
	s := c.Shop
	if c.Lines == nil {
		return fmt.Errorf("ordering needs lines")
	}
	r, of := a.resource(c.Resource), a.resource(c.Lines.Resource)
	if len(a.config.Views[c.Resource][s.Placed]) == 0 {
		return fmt.Errorf("ordering needs a view of what customers placed, and %q is none", s.Placed)
	}
	if f := r.field(s.Contact); s.Contact != "" && (f == nil || f.Ref != p.People || f.Derived) {
		return fmt.Errorf("%s is no person of a customer", s.Contact)
	}
	item := of.field(s.Item)
	if item == nil || item.Derived || a.resource(item.Ref) == nil || item.Ref == p.People || item.Ref == a.config.IdentityResource || slices.Contains(a.internal(), item.Ref) || slices.Contains(a.guarded(), item.Ref) || a.headline(item.Ref) == nil || a.headline(item.Ref).protected() {
		return fmt.Errorf("%q is no link to a product", s.Item)
	}
	if len(a.config.Views[item.Ref][s.Scope]) == 0 {
		return fmt.Errorf("ordering needs a view of the products that customers may choose, and %q is none", s.Scope)
	}
	if f := of.field(s.Quantity); f == nil || f.Type != "number" || f.Derived || f.Formula != "" {
		return fmt.Errorf("%q is no quantity", s.Quantity)
	}
	if f := of.field(s.Unit); s.Unit != "" && (f == nil || f.Ref == "" || f.Derived) {
		return fmt.Errorf("%q is no unit", s.Unit)
	}
	if f := of.field(s.Price); f == nil || f.Type != "number" || f.Ref != "" {
		return fmt.Errorf("%q is no price", s.Price)
	}
	for _, name := range slices.Concat(s.Columns, []string{s.Price}, strings.Fields(s.Per)) {
		if e := shows(of, name); e != nil {
			return e
		}
	}
	for _, name := range s.Fields {
		if e := shows(a.resource(item.Ref), name); e != nil {
			return e
		}
	}
	if s.Offers != "" {
		p := a.config.Promotions
		if p == nil || p.Lines[c.Lines.Resource].Link == "" {
			return fmt.Errorf("ordering has no promotions to show")
		}
		if f := a.resource(p.Resource).field(s.Offers); f == nil || f.Type != "string" || f.protected() || f.Private {
			return fmt.Errorf("%q is no text of a promotion", s.Offers)
		}
	}
	if s.Codes && a.couponLines(*r) == nil {
		return fmt.Errorf("ordering has no codes to ask for")
	}
	if len(s.Columns) == 0 {
		return fmt.Errorf("ordering needs columns")
	}
	f := s.PortalForm
	if f.Talk || f.Opens != "" || slices.ContainsFunc(f.Inputs, func(in PortalInput) bool {
		return in.Name == "items" || in.Name == "total" || in.Name == "code" && s.Codes
	}) {
		return fmt.Errorf("invalid form for ordering")
	}
	f.Opens = c.Resource
	return a.checkPortalForm(&f, true)
}

// pick is a product somebody chose. Without a unit it is the usual one.
type pick struct {
	item, unit int
	quantity   float64
}

var pickName = regexp.MustCompile(`^i([1-9][0-9]{0,8})(?:u([0-9]{1,9}))?$`)

func (x pick) name() string {
	if x.unit < 0 {
		return fmt.Sprintf("i%d", x.item)
	}
	return fmt.Sprintf("i%du%d", x.item, x.unit)
}
func (x pick) amount() string {
	if x.quantity == 0 {
		return ""
	}
	return strconv.FormatFloat(x.quantity, 'f', -1, 64)
}

// ware finds a product that this customer may order.
func (g *patron) ware(c *PortalRecord, id int) Row {
	route := g.a.resource(c.Lines.Resource).field(c.Shop.Item).Ref
	if x := g.a.state.find(route, id); id > 0 && x != nil && g.fits(route, c.Shop.Scope, x) {
		return x
	}
	return nil
}
func (g *patron) wares(c *PortalRecord) []Row {
	route := g.a.resource(c.Lines.Resource).field(c.Shop.Item).Ref
	title := g.a.headline(route).Key
	var out []Row
	for _, x := range g.a.state.all(route) {
		if g.fits(route, c.Shop.Scope, x) {
			out = append(out, x)
		}
	}
	slices.SortStableFunc(out, func(x, y Row) int {
		return strings.Compare(strings.ToLower(argString(x, title)), strings.ToLower(argString(y, title)))
	})
	return out
}

// sells tells whether there is anything to order.
func (g *patron) sells(c *PortalRecord) bool { return c.Shop != nil && len(g.wares(c)) > 0 }

// picked reads what somebody chose. Products they cannot order are left out,
// and the page says so without telling their names.
func (g *patron) picked(c *PortalRecord, form url.Values) (out []pick, gone []string, wrong error) {
	for _, name := range sortedKeys(form) {
		m := pickName.FindStringSubmatch(name)
		text := strings.TrimSpace(form.Get(name))
		if m == nil || text == "" || text == "0" {
			continue
		}
		x := pick{item: parseID(m[1]), unit: -1}
		if m[2] != "" && c.Shop.Unit != "" {
			x.unit, _ = strconv.Atoi(m[2])
		}
		ware := g.ware(c, x.item)
		if ware == nil || !g.counts(c, x.unit) {
			gone = append(gone, "One product")
			continue
		}
		n, e := strconv.ParseFloat(text, 64)
		if e != nil || math.IsNaN(n) || n <= 0 || n > shopMost || math.Abs(n*1000-math.Round(n*1000)) > 1e-6 {
			wrong = refuse("Enter a quantity such as 5 for %s.", argString(ware, g.a.headline(g.a.resource(c.Lines.Resource).field(c.Shop.Item).Ref).Key))
			continue
		}
		x.quantity = n
		if len(out) == shopLines {
			wrong = refuse("Choose up to %d products at once.", shopLines)
			break
		}
		out = append(out, x)
	}
	return
}

// repeats reads the lines of a document that this customer has. It names what
// they cannot order again, because the document does.
func (g *patron) repeats(c *PortalRecord, id int) (out []pick, gone []string) {
	if g.sees(c.Resource, id) == nil {
		return
	}
	of := g.a.resource(c.Lines.Resource)
	key := func(name string) string { return of.field(name).Key }
	left := func(y Row) {
		name := "One product"
		if f := g.a.headline(of.Route); f != nil && slices.Contains(slices.Concat(c.Lines.Columns, c.Shop.Columns), f.Name) {
			name = argString(y, f.Key)
		}
		gone = append(gone, name)
	}
	at := map[string]int{}
	rows := slices.Clone(g.a.state.where(c.Lines.Resource, key(g.a.config.Lines[c.Lines.Resource].Link), float64(id)))
	slices.SortStableFunc(rows, func(x, y Row) int { return num(x["id"]) - num(y["id"]) })
	for _, y := range rows {
		x := pick{item: num(y[key(c.Shop.Item)]), unit: -1}
		x.quantity, _ = y[key(c.Shop.Quantity)].(float64)
		if c.Shop.Unit != "" {
			x.unit = num(y[key(c.Shop.Unit)])
		}
		if g.ware(c, x.item) == nil || x.quantity <= 0 || !g.counts(c, x.unit) {
			left(y)
			continue
		}
		if i, ok := at[x.name()]; ok {
			out[i].quantity += x.quantity
			continue
		}
		if len(out) == shopLines {
			left(y)
			continue
		}
		at[x.name()] = len(out)
		out = append(out, x)
	}
	return
}

// counts tells whether a unit is still in use.
func (g *patron) counts(c *PortalRecord, unit int) bool {
	if unit <= 0 {
		return true
	}
	f := g.a.resource(c.Lines.Resource).field(c.Shop.Unit)
	x := g.a.state.find(f.Ref, unit)
	return x != nil && (f.Fits == "" || g.fits(f.Ref, f.Fits, x))
}

// orderOf are the values of a new document. The customer and the person come
// from the sign-in, and nothing else can say otherwise.
func (g *patron) orderOf(c *PortalRecord, said Row, picks []pick) Row {
	s, of := c.Shop, g.a.resource(c.Lines.Resource)
	said["items"] = ""
	if len(picks) > 0 {
		to := of.field(s.Item).Ref
		said["items"] = argString(g.ware(c, picks[0].item), g.a.headline(to).Key)
		if n := len(picks) - 1; n > 0 {
			said["items"] = fmt.Sprintf("%s and %d more", said["items"], n)
		}
	}
	values := g.a.formValues(&s.PortalForm, c.Resource, said)
	var lines []Row
	for _, x := range picks {
		line := Row{s.Item: float64(x.item), s.Quantity: x.quantity}
		if x.unit == 0 {
			line[s.Unit] = nil
		} else if x.unit > 0 {
			line[s.Unit] = float64(x.unit)
		}
		lines = append(lines, line)
	}
	values[c.Lines.Resource] = lines
	if s.Contact != "" {
		values[s.Contact] = float64(g.contact)
	}
	values[c.Party] = float64(g.party)
	if g.coupon > 0 {
		values[g.a.couponLines(*g.a.resource(c.Resource)).Coupon] = float64(g.coupon)
	}
	return values
}

// takeCode reads the coupon code that goes with an order. It has to make the
// order cheaper, because nobody types one for nothing.
func (g *patron) takeCode(c *PortalRecord, form url.Values, picks []pick) error {
	g.coupon, g.coded = 0, cut(strings.TrimSpace(form.Get("code")), 60)
	if !c.Shop.Codes || g.coded == "" {
		return nil
	}
	y := g.a.couponOf(&g.a.state, g.coded)
	if y == nil {
		return refuse("We do not know this code.")
	}
	price := g.a.resource(c.Lines.Resource).field(c.Shop.Price).Key
	sum := func() (float64, error) {
		_, lines, e := g.priced(c, Row{}, picks, false)
		n := 0.0
		for _, y := range lines {
			x, _ := y[price].(float64)
			n += x
		}
		return n, e
	}
	usual, e := sum()
	if e != nil {
		return e
	}
	g.coupon = num(y["id"])
	less, e := sum()
	if n := (notTheirs{}); errors.As(e, &n) {
		e = refuse("We do not know this code.")
	}
	if e == nil && less > usual-0.005 {
		e = refuse("This code does not make your order cheaper.")
	}
	if e != nil {
		g.coupon = 0
	}
	return e
}

// priced works a document out on a copy of the records, and saves nothing.
// Single is for a list of prices, where one product does not make another one
// cheaper.
func (g *patron) priced(c *PortalRecord, said Row, picks []pick, single bool) (doc Row, lines []Row, e error) {
	s := g.a.state.clone()
	s.trial, s.single = true, single
	x, e := g.a.applyDocument(&s, *g.a.resource(c.Resource), 0, g.orderOf(c, said, picks), true, "")
	if e != nil {
		return nil, nil, e
	}
	if e = g.a.main().settle(&s, false, false); e != nil {
		return nil, nil, e
	}
	id := num(x["id"])
	return s.find(c.Resource, id), g.a.lineRows(s, c.Lines.Resource, id), nil
}

// orderTotal is what a customer agrees to, as a text that a page sends back.
func (g *patron) orderTotal(c *PortalRecord, doc Row, lines []Row) string {
	out := []string{}
	r, of := g.a.resource(c.Resource), g.a.resource(c.Lines.Resource)
	for _, name := range c.Totals {
		out = append(out, fmt.Sprint(doc[r.field(name).Key]))
	}
	for _, y := range lines {
		out = append(out, fmt.Sprint(y[of.field(c.Shop.Price).Key]))
	}
	return tokenHash(strings.Join(out, "|"))[:32]
}

type shopItem struct {
	Name, Title, Per, Price, Quantity, Text, Offer string
}

// shopHTTP shows the products, and then what the chosen ones cost.
func (g *patron) shopHTTP(w http.ResponseWriter, c *PortalRecord, q url.Values) {
	if from := parseID(q.Get("from")); from > 0 {
		picks, gone := g.repeats(c, from)
		if len(picks) > 0 {
			g.show(w, 200, "check", g.checkPage(c, picks, gone, nil, ""))
			return
		}
	}
	picks, gone, wrong := g.picked(c, q)
	if q.Get("go") == "check" && wrong == nil && len(picks) > 0 {
		g.show(w, 200, "check", g.checkPage(c, picks, gone, nil, ""))
		return
	}
	text := ""
	if wrong != nil {
		text = wrong.Error()
	} else if q.Get("go") == "check" {
		text = "Enter how many you want of at least one product."
	}
	g.show(w, 200, "shop", g.shopPage(c, q, picks, text))
}

func (g *patron) shopPage(c *PortalRecord, q url.Values, picks []pick, wrong string) Row {
	s, of := c.Shop, g.a.resource(c.Lines.Resource)
	route := of.field(s.Item).Ref
	r, title := g.a.resource(route), g.a.headline(route).Key
	search := cut(strings.TrimSpace(q.Get("q")), 100)
	all := g.wares(c)
	var found []Row
	text := func(x Row) string {
		var out []string
		for _, name := range s.Fields {
			if y := g.cell(c, r, name, x).Text; y != "" {
				out = append(out, y)
			}
		}
		return strings.Join(out, " · ")
	}
	for _, x := range all {
		if search == "" || strings.Contains(strings.ToLower(argString(x, title)+" "+text(x)), strings.ToLower(search)) {
			found = append(found, x)
		}
	}
	pages := max(1, (len(found)+shopPage-1)/shopPage)
	page := min(max(1, parseID(q.Get("page"))), pages)
	switch q.Get("go") {
	case "find":
		page = 1
	case "after":
		page = min(page+1, pages)
	case "before":
		page = max(page-1, 1)
	}
	found = found[(page-1)*shopPage : min(page*shopPage, len(found))]
	chosen, kept := map[string]pick{}, []shopItem{}
	for _, x := range picks {
		chosen[x.name()] = x
	}
	var items []shopItem
	var ask []pick
	for _, x := range found {
		one := pick{item: num(x["id"]), unit: -1, quantity: 1}
		ask = append(ask, one)
		items = append(items, shopItem{Name: one.name(), Title: argString(x, title), Text: text(x), Quantity: chosen[one.name()].amount()})
		delete(chosen, one.name())
	}
	if len(ask) > 0 {
		// One document with one of each gives the prices of this customer.
		if doc, lines, e := g.priced(c, Row{}, ask, true); e != nil {
			log.Print("portal: ", e)
		} else if len(lines) == len(items) {
			for i, y := range lines {
				items[i].Price = g.cell(c, of, s.Price, y).Text
				if s.Per != "" {
					items[i].Per = g.cell(c, of, s.Per, y).Text
				}
				if s.Offers != "" {
					var names []string
					for _, x := range g.a.promotionsOn(&g.a.state, of.Route, doc, y) {
						if name := argString(x, g.a.resource(g.a.config.Promotions.Resource).field(s.Offers).Key); name != "" && !slices.Contains(names, name) {
							names = append(names, name)
						}
					}
					items[i].Offer = strings.Join(names, " · ")
				}
			}
		}
	}
	// What was chosen on another page goes along.
	for _, x := range picks {
		if _, ok := chosen[x.name()]; ok {
			kept = append(kept, shopItem{Name: x.name(), Title: argString(g.ware(c, x.item), title), Quantity: x.amount()})
		}
	}
	return Row{"Title": s.Title, "Text": s.Text, "At": c.Resource, "Action": g.base + "/" + c.Resource + "/" + shopWord, "Back": Row{"Href": g.base + "/" + c.Resource, "Label": c.Label},
		"Items": items, "Kept": kept, "Whole": len(all), "Search": search, "Page": page, "Pages": pages, "Wrong": wrong}
}

func (g *patron) checkPage(c *PortalRecord, picks []pick, gone []string, sent url.Values, wrong string) Row {
	s, of, r := c.Shop, g.a.resource(c.Lines.Resource), g.a.resource(c.Resource)
	back := url.Values{}
	var hidden []shopItem
	for _, x := range picks {
		back.Set(x.name(), x.amount())
		hidden = append(hidden, shopItem{Name: x.name(), Quantity: x.amount()})
	}
	base := g.base + "/" + c.Resource
	out := Row{"Title": s.Title, "At": c.Resource, "Form": s.PortalForm, "Asked": portalAsks(s.Inputs, sent), "Action": base, "Back": Row{"Href": base + "/" + shopWord + "?" + back.Encode(), "Label": g.a.say("Change what you order")}, "Nonce": newNonce(), "Hidden": hidden, "Gone": strings.Join(gone, ", "), "Many": len(gone) > 1, "Wrong": wrong, "Codes": s.Codes, "Code": g.coded, "Coupon": g.coupon > 0}
	doc, lines, e := g.priced(c, Row{}, picks, false)
	if e != nil {
		log.Print("portal: ", e)
		out["Wrong"], out["Failed"] = "This cannot be ordered here now. Change what you order, or ask us.", true
		return out
	}
	var heads, totals []portalCell
	var rows [][]portalCell
	for _, name := range s.Columns {
		heads = append(heads, g.cell(c, of, name, Row{}))
	}
	for _, y := range lines {
		var line []portalCell
		for _, name := range s.Columns {
			line = append(line, g.cell(c, of, name, y))
		}
		rows = append(rows, line)
	}
	for _, name := range c.Totals {
		if y := g.cell(c, r, name, doc); y.Text != "" {
			totals = append(totals, y)
		}
	}
	out["Heads"], out["Lines"] = filledCells(heads, rows)
	out["Totals"], out["Total"] = totals, g.orderTotal(c, doc, lines)
	return out
}

// portalOrders saves what a customer orders. The caller holds the lock for
// writing.
func (a *Engine) portalOrders(ctx context.Context, w http.ResponseWriter, g *patron, c *PortalRecord, form url.Values) {
	done := func(id int) {
		w.Header().Set("Location", fmt.Sprintf("%s/%s/%d?done=%s", g.base, c.Resource, id, shopWord))
		w.WriteHeader(http.StatusSeeOther)
	}
	picks, gone, wrong := g.picked(c, form)
	if wrong != nil || len(picks) == 0 {
		text := "Enter how many you want of at least one product."
		if wrong != nil {
			text = wrong.Error()
		}
		g.show(w, http.StatusUnprocessableEntity, "shop", g.shopPage(c, url.Values{}, picks, text))
		return
	}
	stop := func(code int, text string) { g.show(w, code, "check", g.checkPage(c, picks, gone, form, text)) }
	e := g.takeCode(c, form, picks)
	if e != nil {
		stop(http.StatusUnprocessableEntity, toldOutside(e))
		return
	}
	if form.Get("do") == codeWord {
		stop(http.StatusOK, "")
		return
	}
	said, e := saidIn(c.Shop.Inputs, form)
	if e != nil {
		stop(http.StatusUnprocessableEntity, toldOutside(e))
		return
	}
	for _, in := range c.Shop.Inputs {
		if day := argString(said, in.Name); in.Kind == "date" && day != "" && day < a.now().Format(time.DateOnly) {
			stop(http.StatusUnprocessableEntity, "Choose a day from today on.")
			return
		}
	}
	// A page orders once. Sending it again leads to the same order.
	b, hash := a.lobby.door, tokenHash(g.base+":"+g.key(form.Get("form")))
	var before *pending
	if e = b.store.change(ctx, func(t accountTx) (e error) { before, e = t.pending(hash, b.time()); return e }); e != nil {
		stop(http.StatusUnprocessableEntity, toldOutside(e))
		return
	}
	if before != nil && before.Account == g.who.ID {
		if route, id := splitRecord(before.Address); route == c.Resource && g.sees(route, id) != nil {
			done(id)
			return
		}
	}
	// The customer saw a price. When it changed since, they look again.
	doc, lines, e := g.priced(c, Row{}, picks, false)
	if e == nil && (len(gone) > 0 || g.orderTotal(c, doc, lines) != form.Get("total")) {
		text := "Prices or products changed in the meantime. Look at your order again before you send it."
		if g.coupon > 0 && len(gone) == 0 {
			text = "This is the price with your code. Look at your order again before you send it."
		}
		stop(http.StatusConflict, text)
		return
	}
	id := 0
	if e == nil {
		id, e = a.saveOrder(g, c, said, picks)
	}
	if e != nil {
		text := toldOutside(e)
		if h := g.again(a); h != nil {
			h.coupon, h.coded = g.coupon, g.coded
			g = h
		}
		stop(http.StatusUnprocessableEntity, text)
		return
	}
	if e = b.store.change(ctx, func(t accountTx) error {
		return t.pend(pending{Hash: hash, Kind: shopWord, Account: g.who.ID, Address: joinRecord(c.Resource, id), Expires: b.time().Add(formOld)})
	}); e != nil {
		log.Print("portal: ", e)
	}
	done(id)
}

func (a *Engine) saveOrder(g *patron, c *PortalRecord, said Row, picks []pick) (int, error) {
	who := a.actor
	a.actor = Identity{Role: "admin", Login: portalName(g.contact)}
	defer func() { a.actor = who }()
	s := a.state.clone()
	x, e := a.applyDocument(&s, *a.resource(c.Resource), 0, g.orderOf(c, said, picks), true, "")
	if e == nil {
		e = a.commit(s)
	}
	if e != nil {
		return 0, e
	}
	return num(x["id"]), nil
}
