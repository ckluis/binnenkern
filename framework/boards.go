package binnenkern

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// shownTile is a report on a board as its reader sees it.
type shownTile struct {
	Name, Href string
	Wide, At   int
	Report     string
	Answer     *reportAnswer
	// Always tells that the report has no period, so the one of the board does
	// not change it.
	Always bool
	// Gone tells the maker why there is nothing to see.
	Gone string
	Last bool
	// Card is there in place of a report, for a list, a record or a text.
	Card Row
	// Here tells that the report is only on this board. Change is where its
	// maker builds it further.
	Here   bool
	Change string
	// Periods and Charts are what the maker can choose for this tile alone.
	Periods, Charts []reportEntry
	// Fields are what the card of a record can show.
	Fields []reportEntry
	// Own is the period that the tile keeps.
	Own string
}

// Back and On are the places before and after this one, and Less and More the
// widths next to its own.
func (t shownTile) Back() int { return t.At - 1 }
func (t shownTile) On() int   { return t.At + 1 }
func (t shownTile) Less() int { return t.Wide - 1 }
func (t shownTile) More() int { return t.Wide + 1 }

type boardPage struct {
	Board  keptReport
	Boards []keptReport
	Tiles  []shownTile
	// Mark tells which reports and cards the board has now.
	Mark string
	// Hidden is how many reports count what the reader cannot see.
	Hidden  int
	Period  string
	Periods []reportEntry
	Edit    bool
	EditAt  string
	DoneAt  string
	// Reports and Lists can be added to the board.
	Reports []keptReport
	Lists   []Row
	// Build is where the maker makes a chart that is only on this board.
	Build string
	// First tells for whom this board opens first.
	First   []Row
	Roles   []reportEntry
	Missing bool
	// Send is there when the reader can send the board by email.
	Send *sendForm
}

// onTile finds the report of a tile, which can be only on that board.
func (a *Engine) onTile(t BoardTile) (keptReport, bool) {
	if t.Query != "" {
		return keptReport{Name: t.Name, Query: t.Query}, true
	}
	if t.Report == "" {
		return keptReport{}, false
	}
	return a.onBoard(t.Report)
}

// over puts the period and the chart of a tile, or the period of the whole
// board, in the address of its report.
func (t BoardTile) over(q url.Values, period string) {
	if q.Get("dated") != "" {
		if period = cmp.Or(t.Period, period); period == always {
			q.Del("period")
			q.Del("compare")
		} else if period != "" {
			q.Set("period", period)
		}
	}
	if t.Chart != "" {
		q.Set("chart", t.Chart)
	}
}

// always is the period of a tile that counts every day.
const always = "always"

func isChart(name string) bool {
	return slices.ContainsFunc(reportCharts, func(c [2]string) bool { return c[0] == name })
}

// onBoard finds a report by its name on a board. A board shows a report to
// everybody who sees the board, each with their own numbers.
func (a *Engine) onBoard(id string) (keptReport, bool) {
	c := a.config.OwnReports
	if x, ok := c.Ready[id]; ok {
		return keptReport{ID: id, Name: x.Name, Query: x.Query, Ready: true}, true
	}
	full := a.writer()
	r := full.resource(c.Resource)
	x := full.state.find(c.Resource, parseID(id))
	if x == nil || x[r.field(c.Removed).Key] == true {
		return keptReport{}, false
	}
	return keptReport{ID: id, Name: argString(x, r.field(c.Name).Key), Query: argString(x, r.field(c.Query).Key)}, true
}

// ownBoard is the dashboard that the address asks for, or the first one.
func (v *view) ownBoard() (*boardPage, error) {
	a, c := v.a, v.a.config.OwnReports
	if c == nil || c.Boards == nil {
		return nil, fmt.Errorf("this application has no dashboards")
	}
	out := &boardPage{Boards: a.ownBoards(), Period: v.args.Get("period")}
	here := "/" + c.Boards.Page
	if id := v.args.Get("board"); id != "" {
		i := slices.IndexFunc(out.Boards, func(k keptReport) bool { return k.ID == id })
		if i < 0 {
			out.Missing = true
			return out, nil
		}
		out.Board = out.Boards[i]
	} else if len(out.Boards) > 0 {
		// The ones for a role say more to it than those for everybody. An
		// administrator has them all, and starts with what is for everybody.
		out.Board = out.Boards[0]
		for _, k := range out.Boards {
			if x, ok := c.Boards.Ready[k.ID]; k.Mine || ok && (len(x.Roles) > 0) == (a.policy != nil) {
				out.Board = k
				break
			}
		}
		if first := a.firstBoard(""); first != "" {
			if i := slices.IndexFunc(out.Boards, func(k keptReport) bool { return k.ID == first }); i >= 0 {
				out.Board = out.Boards[i]
			}
		}
	} else {
		return out, nil
	}
	out.First = a.openFirst(out.Board)
	if _, _, ok := a.span(a.moving(out.Period)); !ok {
		out.Period = ""
	}
	base := url.Values{"board": {out.Board.ID}}
	at := func(key, value string) string {
		q := url.Values{"board": base["board"]}
		if out.Period != "" {
			q.Set("period", out.Period)
		}
		if v.args.Get("edit") == "yes" {
			q.Set("edit", "yes")
		}
		q.Set(key, value)
		return address(here, q)
	}
	out.Periods = append(out.Periods, reportEntry{Label: a.say("As each report says"), Href: at("period", ""), Active: out.Period == ""})
	for _, s := range spans {
		out.Periods = append(out.Periods, reportEntry{Label: a.spanName(s[0]), Href: at("period", s[0]), Active: out.Period == s[0]})
	}
	if out.Period != "" && !slices.ContainsFunc(spans, func(s [2]string) bool { return s[0] == out.Period }) {
		out.Periods = append(out.Periods, reportEntry{Label: a.periodName(out.Period), Href: at("period", out.Period), Active: true})
	}
	out.Edit = out.Board.Edits && v.args.Get("edit") == "yes"
	out.EditAt, out.DoneAt = at("edit", "yes"), at("edit", "")
	if out.Board.Edits {
		out.Reports = slices.DeleteFunc(a.ownReports(), func(k keptReport) bool { return k.Broken })
		out.Roles = a.shareWith(c.Page, out.Board.Shared)
		if a.config.OwnPages != nil {
			out.Lists = v.cardLists("")
		}
	}
	var e error
	out.Mark = markOf(out.Board.Tiles)
	out.Tiles, out.Hidden, e = a.tilesOf(out.Board.Tiles, out.Period, out.Board.Edits)
	if out.Edit {
		a.tileChoices(out)
	}
	if out.Board.Edits && a.opens(c.Page) {
		out.Build = address("/"+c.Page, url.Values{"board": {out.Board.ID}})
	}
	out.Send = a.sendForm("board", out.Board)
	return out, e
}

// tilesOf works out the reports of a board for the caller. Hidden counts those
// that the caller cannot see. Whoever may change the board finds them as gone.
func (a *Engine) tilesOf(list []BoardTile, period string, edits bool) ([]shownTile, int, error) {
	c, hidden := a.config.OwnReports, 0
	var asks []*reportAsk
	var tiles []shownTile
	cache := map[string][]Row{}
	for i, t := range list {
		tile := shownTile{Wide: min(max(t.Wide, 1), 4), At: i, Report: tileKey(list, i)}
		if t.Card != nil {
			if tile.Card = (&view{a: a, cache: map[string][]Row{}}).cardRow(*t.Card, "", Row{}); tile.Card != nil {
				tile.Name, tile.Href = cmp.Or(tile.Card["name"].(string), tile.Card["label"].(string)), tile.Card["href"].(string)
			} else if !edits {
				hidden++
				continue
			} else if tile.Gone = a.say("You cannot see what this list has."); t.Card.Kind == "record" {
				tile.Gone = a.say("This record is gone, or you cannot see it.")
			}
			asks, tiles = append(asks, nil), append(tiles, tile)
			continue
		}
		k, ok := a.onTile(t)
		var p *reportAsk
		e := errReport
		if ok {
			tile.Name = k.Name
			q, _ := url.ParseQuery(k.Query)
			t.over(q, period)
			tile.Always = period != "" && q.Get("dated") == ""
			if t.Period != "" && q.Get("dated") != "" {
				tile.Own = a.periodName(t.Period)
				if t.Period == always {
					tile.Own = a.say("Always")
				} else if slices.ContainsFunc(spans, func(s [2]string) bool { return s[0] == t.Period }) {
					tile.Own = a.spanName(t.Period)
				}
			}
			p, e = a.readReport(q, cache)
			if tile.Here = t.Query != ""; !tile.Here {
				q.Set("report", t.Report)
			}
			tile.Href = address("/"+c.Page, q)
		}
		if e != nil {
			if !edits {
				hidden++
				continue
			}
			if tile.Gone = a.say("This report was removed."); ok {
				tile.Gone, tile.Href = a.say("You cannot see what this report counts."), ""
			}
			p = nil
		}
		asks, tiles = append(asks, p), append(tiles, tile)
	}
	askTogether(asks)
	for i, p := range asks {
		if p != nil {
			x, e := p.work()
			if e != nil {
				return nil, 0, e
			}
			tiles[i].Answer = x
			if tiles[i].Name == "" {
				tiles[i].Name = x.Title
			}
		}
	}
	if len(tiles) > 0 {
		tiles[len(tiles)-1].Last = true
	}
	return tiles, hidden, nil
}

// key tells which report or card a tile has, so that two windows do not change
// each other's.
func (t BoardTile) key() string {
	if t.Card != nil {
		return fmt.Sprintf("%s%x", cardMark, sha256.Sum256(encode(t.Card)))[:20]
	}
	if t.Query != "" {
		return fmt.Sprintf("%s%x", hereMark, sha256.Sum256(encode([]string{t.Name, t.Query, t.Period, t.Chart})))[:20]
	}
	return t.Report
}

const hereMark = "here:"

// tileChoices gives every report on a board its own menu.
func (a *Engine) tileChoices(b *boardPage) {
	c := a.config.OwnReports
	for i := range b.Tiles {
		t := &b.Tiles[i]
		if t.Card != nil && t.Card["kind"] == "record" {
			chosen := b.Board.Tiles[t.At].Card.Fields
			for _, x := range cardFields(a.resource(t.Card["on"].(string))) {
				name := x["field"].(string)
				t.Fields = append(t.Fields, reportEntry{Key: name, Label: x["label"].(string), Active: slices.Contains(chosen, name)})
			}
		}
		if t.Card != nil || t.Gone != "" {
			continue
		}
		kept := b.Board.Tiles[t.At]
		k, _ := a.onTile(kept)
		q, _ := url.ParseQuery(k.Query)
		if q.Get("dated") != "" {
			t.Periods = append(t.Periods, reportEntry{Label: a.say("As the dashboard"), Active: kept.Period == ""})
			for _, s := range spans {
				t.Periods = append(t.Periods, reportEntry{Key: s[0], Label: a.spanName(s[0]), Active: kept.Period == s[0]})
			}
			t.Periods = append(t.Periods, reportEntry{Key: always, Label: a.say("Always"), Active: kept.Period == always})
			if t.Own != "" && kept.Period != always && !slices.ContainsFunc(spans, func(s [2]string) bool { return s[0] == kept.Period }) {
				t.Periods = append(t.Periods, reportEntry{Key: kept.Period, Label: t.Own, Active: true})
			}
		}
		if t.Answer != nil {
			for _, x := range reportCharts {
				t.Charts = append(t.Charts, reportEntry{Key: x[0], Label: a.word(x[1]), Active: t.Answer.Chart == x[0]})
			}
		}
		if t.Here && a.opens(c.Page) {
			t.Change = address("/"+c.Page, url.Values{"board": {b.Board.ID}, "tile": {strconv.Itoa(t.At)}, "at": {t.Report}})
		}
	}
}

// tileKey tells two tiles with the same content apart from one, so that whoever
// takes the first of the two off does not take the last one off as well.
func tileKey(tiles []BoardTile, i int) string {
	key, same := tiles[i].key(), 0
	for _, t := range tiles {
		if t.key() == key {
			same++
		}
	}
	if same > 1 {
		key += fmt.Sprintf(" %d", same)
	}
	return key
}

// markOf changes with everything on a board.
func markOf(tiles []BoardTile) string {
	return fmt.Sprintf("%x", sha256.Sum256(encode(tiles)))[:20]
}

// boardFor tells whether a role sees a board, so that it can open first there.
func (a *Engine) boardFor(k keptReport, role string) bool {
	c := a.config.OwnReports.Boards
	if q, there := a.config.Policies[role]; there && !slices.Contains(q.Pages, c.Page) {
		return false
	}
	roles := choices(k.Shared)
	if x, ready := c.Ready[k.ID]; ready {
		if roles = x.Roles; len(roles) == 0 || role == "admin" {
			return true
		}
	}
	return slices.Contains(roles, mostShared) || slices.Contains(roles, role) || role == "admin" && k.Shared != ""
}

// openFirst lists for whom the caller can let a board open first: for
// themselves, and an administrator also for a role or for everybody.
func (a *Engine) openFirst(k keptReport) []Row {
	out := []Row{}
	if a.config.OwnPages == nil || a.actor.User <= 0 {
		return out
	}
	add := func(role, label string) {
		x := a.placement("/"+a.config.OwnReports.Boards.Page, cmp.Or(role, "yes"))
		out = append(out, Row{"role": role, "label": label, "version": x.version, "active": x.own && x.kept != nil && x.kept.First == k.ID})
	}
	add("", a.say("Only me"))
	if a.policy == nil {
		for _, role := range append([]string{everyRole}, a.roleNames()...) {
			if !a.boardFor(k, role) {
				continue
			}
			if role == everyRole {
				add(role, a.say("Everybody"))
			} else {
				add(role, a.roleLabel(role))
			}
		}
	}
	return out
}

// askTogether asks PostgreSQL about several reports at once. The answers are
// remembered, so working out the reports one by one finds them.
func askTogether(asks []*reportAsk) {
	var work []func()
	for _, p := range asks {
		if p == nil {
			continue
		}
		both := []*reportAsk{p}
		if old, _, _ := p.earlier(); old != nil {
			both = append(both, old)
		}
		for _, p := range both {
			if p.v.lazily(p.r.Route) == nil {
				continue
			}
			rows, e := p.v.chosen(p.r)
			l, ok := rows.(*list)
			if e != nil || !ok || l.read {
				continue
			}
			if text, args, ok := p.question(l); ok {
				c := l.with()
				c.args = args
				work = append(work, func() { c.answer("json_agg(w.body)", text) })
			}
		}
	}
	if len(work) < 2 {
		return
	}
	var wait sync.WaitGroup
	var mu sync.Mutex
	var stopped any
	turns := make(chan struct{}, 4)
	for _, one := range work {
		wait.Add(1)
		go func() {
			defer wait.Done()
			turns <- struct{}{}
			defer func() {
				<-turns
				if v := recover(); v != nil {
					mu.Lock()
					stopped = v
					mu.Unlock()
				}
			}()
			one()
		}()
	}
	wait.Wait()
	if stopped != nil {
		// The request that asked decides what happens next.
		panic(stopped)
	}
}

// keepBoard makes a board or changes one thing about it.
func (a *Engine) keepBoard(id string, form url.Values) (Row, error) {
	c := a.config.OwnReports.Boards
	if !a.opens(c.Page) {
		return nil, forbidden
	}
	return a.put(c.shelf(), id, form, func(old string) (string, error) {
		tiles := []BoardTile{}
		if old != "" && json.Unmarshal([]byte(old), &tiles) != nil {
			return "", fmt.Errorf("this dashboard cannot be read")
		}
		if from := form.Get("copy"); id == "" && from != "" {
			i := slices.IndexFunc(a.ownBoards(), func(k keptReport) bool { return k.ID == from })
			if i < 0 {
				return "", missing
			}
			// A copy has only what its maker sees. The rest would tell its name
			// and its filters.
			v := &view{a: a, cache: map[string][]Row{}}
			for _, t := range a.ownBoards()[i].Tiles {
				if k, ok := a.onTile(t); t.Card != nil && v.cardRow(*t.Card, "", Row{}) != nil || ok && a.canAsk(k.Query) {
					tiles = append(tiles, t)
				}
			}
		}
		if name := form.Get("add"); name != "" {
			k, ok := a.ownReport(name)
			if !ok {
				return "", errReport
			}
			if len(tiles) >= mostTiles {
				return "", fmt.Errorf("a dashboard has room for %d reports", mostTiles)
			}
			tiles = append(tiles, BoardTile{Report: name, Wide: a.usualWidth(k.Query)})
		}
		if text, e := a.hereReport(form); e != nil {
			return "", e
		} else if text != "" {
			name, e := tileName(form.Get("title"))
			if e != nil {
				return "", e
			}
			if form.Has("tile") {
				// The tile keeps its place, and what was chosen for it alone.
				i, e := strconv.Atoi(form.Get("tile"))
				if e != nil || i < 0 || i >= len(tiles) || tileKey(tiles, i) != form.Get("report") || tiles[i].Query == "" {
					return "", conflict
				}
				q, _ := url.ParseQuery(text)
				if own := tiles[i].Period; q.Get("dated") == "" {
					tiles[i].Period = ""
				} else if own != "" && cmp.Or(q.Get("period"), always) == own {
					// The builder showed the period of the tile. The report keeps
					// the one below it.
					was, _ := url.ParseQuery(tiles[i].Query)
					keep := []string{"period"}
					if own == always {
						keep = append(keep, "compare")
					}
					for _, name := range keep {
						if q.Del(name); was.Get(name) != "" && was.Get("dated") != "" {
							q.Set(name, was.Get(name))
						}
					}
					text = reportQuery(q)
				} else if own != "" {
					tiles[i].Period = cmp.Or(q.Get("period"), always)
				}
				tiles[i].Name, tiles[i].Query, tiles[i].Chart = name, text, ""
				return string(encode(tiles)), nil
			}
			if len(tiles) >= mostTiles {
				return "", fmt.Errorf("a dashboard has room for %d reports", mostTiles)
			}
			tiles = append(tiles, BoardTile{Name: name, Query: text, Wide: a.usualWidth(text)})
		}
		// A name that somebody typed goes along with the record they pressed,
		// which is further down.
		if all := form["record"]; len(all) > 0 {
			about := all[len(all)-1]
			card, e := a.recordCard(about)
			if e != nil {
				return "", e
			}
			if len(tiles) >= mostTiles {
				return "", fmt.Errorf("a dashboard has room for %d reports", mostTiles)
			}
			tiles = append(tiles, BoardTile{Wide: 1, Card: &card})
		}
		text := form.Get("card")
		if form.Get("text") == "yes" {
			text = string(encode(PageCard{Kind: "text", Name: form.Get("heading"), Text: form.Get("said")}))
		}
		if text != "" && a.config.OwnPages != nil {
			var card PageCard
			if strictJSON([]byte(text), &card) != nil || card.Kind != "list" && card.Kind != "text" || card.Link != "" {
				return "", errCard
			}
			card, e := (&view{a: a, cache: map[string][]Row{}}).tidyCard(card, "")
			if e != nil {
				return "", e
			}
			if len(tiles) >= mostTiles {
				return "", fmt.Errorf("a dashboard has room for %d reports", mostTiles)
			}
			tiles = append(tiles, BoardTile{Wide: 1, Card: &card})
		}
		if form.Has("order") {
			// A drag tells which board it started from.
			if was := form.Get("was"); was != "" && was != markOf(tiles) {
				return "", conflict
			}
			var next []BoardTile
			var seen []int
			for _, text := range strings.Split(form.Get("order"), ",") {
				i, e := strconv.Atoi(text)
				if e != nil || i < 0 || i >= len(tiles) || slices.Contains(seen, i) {
					return "", conflict
				}
				seen, next = append(seen, i), append(next, tiles[i])
			}
			if len(next) != len(tiles) {
				return "", conflict
			}
			tiles = next
		}
		if form.Has("tile") {
			// Somebody else may have changed the board since this page was drawn.
			i, e := strconv.Atoi(form.Get("tile"))
			if e != nil || i < 0 || i >= len(tiles) || tileKey(tiles, i) != form.Get("report") {
				return "", conflict
			}
			switch {
			case form.Get("drop") == "yes":
				tiles = slices.Delete(tiles, i, i+1)
			case form.Has("wide"):
				tiles[i].Wide = min(max(parseID(form.Get("wide")), 1), 4)
			case form.Has("fields"):
				if tiles[i].Card == nil || tiles[i].Card.Kind != "record" {
					return "", errCard
				}
				card := *tiles[i].Card
				card.Fields = slices.DeleteFunc(slices.Clone(form["fields"]), func(name string) bool { return name == "" })
				card, e := (&view{a: a, cache: map[string][]Row{}}).tidyCard(card, "")
				if e != nil {
					return "", e
				}
				tiles[i].Card = &card
			case form.Has("period"):
				k, _ := a.onTile(tiles[i])
				q, _ := url.ParseQuery(k.Query)
				if period := form.Get("period"); period != "" {
					if _, _, ok := a.span(a.moving(period)); !ok && period != always || q.Get("dated") == "" {
						return "", errReport
					}
				}
				tiles[i].Period = form.Get("period")
			case form.Has("chart"):
				if tiles[i].Card != nil || !isChart(form.Get("chart")) {
					return "", errReport
				}
				tiles[i].Chart = form.Get("chart")
			case form.Has("move"):
				to := min(max(parseID(form.Get("move")), 0), len(tiles)-1)
				t := tiles[i]
				tiles = slices.Insert(slices.Delete(tiles, i, i+1), to, t)
			}
		}
		return string(encode(tiles)), nil
	})
}

// hereReport reads a report that somebody builds for one board.
func (a *Engine) hereReport(form url.Values) (string, error) {
	if !form.Has("query") {
		return "", nil
	}
	if !a.opens(a.config.OwnReports.Page) {
		return "", forbidden
	}
	return a.keptText(form.Get("query"))
}

// usualWidth is one column for numbers and two for a chart.
func (a *Engine) usualWidth(query string) int {
	q, _ := url.ParseQuery(query)
	if p, e := a.readReport(q, nil); e == nil && (len(p.by) == 0 || p.chart == "number") {
		return 1
	}
	return 2
}
func tileName(text string) (string, error) {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) > 80 {
		return "", fmt.Errorf("a name can have 80 characters at most")
	}
	return text, nil
}

// recordCard is the card of the record that somebody names, by its number, its
// address or orders/5. It starts with what the lists show about such a record.
func (a *Engine) recordCard(about string) (PageCard, error) {
	route, id := a.recordAt(about)
	if id < 1 || !a.canOpen(route, id) {
		return PageCard{}, fmt.Errorf("no record has this number")
	}
	r, p := a.resource(route), a.config.Presentation[route]
	c := PageCard{Kind: "record", On: route, Of: id}
	add := func(f *Field) {
		if f != nil && cardField(f) && !f.Quiet && len(c.Fields) < mostOnCard && !slices.Contains(c.Fields, f.Name) && f.Name != a.titleField(r) && (f.Ref == "" || a.resource(f.Ref) != nil) {
			c.Fields = append(c.Fields, f.Name)
		}
	}
	for _, name := range []string{p.State, p.Value, p.Due} {
		if name != "" {
			add(r.fieldOrNil(name))
		}
	}
	listed := r.listed()
	for i := range listed {
		add(&listed[i])
	}
	return (&view{a: a, cache: map[string][]Row{}}).tidyCard(c, "")
}

// recordAt reads what people type or paste for a record.
func (a *Engine) recordAt(text string) (string, int) {
	text = strings.TrimSpace(text)
	if u, e := url.Parse(text); e == nil && strings.Contains(u.Path, "/") {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if n := len(parts); n > 1 {
			return splitRecord(joinRecord(parts[n-2], parseID(parts[n-1])))
		}
	}
	return splitRecord(a.recordLink(text))
}

// nowAt follows a record that was made one with another.
func (a *Engine) nowAt(route string, id int) int {
	if a.resource(route) != nil {
		if to := a.main().state.into(route, id); to > 0 {
			return to
		}
	}
	return id
}

// canOpen tells whether the caller can open the page of a record.
func (a *Engine) canOpen(route string, id int) bool {
	return a.reads(route, id) && !a.shut(route, id, a.actor.User) && a.recordPath(route, id) != ""
}

// What follows is what the page of a report offers.

// reportEntry is one choice in a menu.
type reportEntry struct {
	Key, Label, Href string
	Active           bool
	// Line tells that these are the lines of a document.
	Line bool
}
type reportMenu struct {
	Title   string
	Entries []reportEntry
}

// reportPick is a part of the report that has been chosen.
type reportPick struct {
	Label, Remove string
	// Ways are the periods of a group, or the ways to work out a number.
	Ways  []reportEntry
	Menus []reportMenu
	// First is the number that the chart shows. Lead puts another one there.
	First bool
	Lead  string
	// Formula is there for a calculation.
	Formula *reportFormula
}
type reportPage struct {
	// Here is the page of reports, and Query what is asked now.
	Here, Query string
	// Reports is the library, when the address asks for none.
	Reports []keptReport
	Asked   bool
	Report  keptReport
	Changed bool
	Missing bool
	Problem string
	Answer  *reportAnswer
	Sources []reportEntry
	Scopes  []reportEntry
	By      []reportPick
	AddBy   []reportMenu
	Sums    []reportPick
	AddSum  []reportPick
	// Formula is the form for a new calculation, and Numbers what it can use.
	Formula *reportFormula
	Numbers []calcNumber
	Days    []reportEntry
	Dated   []reportEntry
	Periods []reportEntry
	Compare []reportEntry
	Charts  []reportEntry
	Sorts   []reportEntry
	Limits  []reportEntry
	Filters []Row
	Keep    []Row
	Export  string
	// Back is the report as it was saved.
	Back   string
	Boards []keptReport
	// Boarding tells that the reader may keep dashboards.
	Boarding bool
	// For is the board that the report is built for, and At its tile there when
	// it has one already.
	For    *keptReport
	At     string
	AtMark string
	Title  string
	Roles  []reportEntry
	// Send is there when the reader can send the report by email, and Sends lists
	// all that the reader sends or gets.
	Send  *sendForm
	Sends []shownSend
	// CalcProblem is what is wrong with a calculation that was sent.
	CalcProblem string
}

// Yours, Others and Ones are the three parts of a library: what the reader made,
// what others share, and what comes with the application.
func (p *reportPage) Yours() []keptReport  { return yours(p.Reports) }
func (p *reportPage) Others() []keptReport { return others(p.Reports) }
func (p *reportPage) Ones() []keptReport   { return ones(p.Reports) }
func (p *boardPage) Yours() []keptReport   { return yours(p.Boards) }
func (p *boardPage) Others() []keptReport  { return others(p.Boards) }
func (p *boardPage) Ones() []keptReport    { return ones(p.Boards) }

// Watch names the records of the page for data-watch, so it draws itself again
// when they change and not for anything else.
func (p *reportPage) Watch() string {
	if p.Answer == nil {
		return "none"
	}
	return strings.Join(p.Answer.ask.watches(), " ")
}
func (p *boardPage) Watch() string {
	out := []string{"none"}
	for _, t := range p.Tiles {
		if t.Answer != nil {
			out = append(out, t.Answer.ask.watches()...)
		} else if t.Card != nil && t.Card["on"] != "" {
			out = append(out, t.Card["on"].(string))
		}
	}
	slices.Sort(out)
	return strings.Join(slices.Compact(out), " ")
}

func yours(all []keptReport) []keptReport {
	return some(all, func(k keptReport) bool { return k.Mine })
}
func others(all []keptReport) []keptReport {
	return some(all, func(k keptReport) bool { return !k.Mine && !k.Ready })
}
func ones(all []keptReport) []keptReport {
	return some(all, func(k keptReport) bool { return k.Ready })
}

func (a *Engine) shareWith(page, shared string) []reportEntry {
	var out []reportEntry
	for _, role := range a.roleNames() {
		if role != "admin" && slices.Contains(a.config.Policies[role].Pages, page) {
			out = append(out, reportEntry{Key: role, Label: a.roleLabel(role), Active: slices.Contains(strings.Split(shared, ","), role)})
		}
	}
	return out
}

// ownReportPage gives the page of reports everything it can show.
func (v *view) ownReportPage() (*reportPage, error) {
	a, c := v.a, v.a.config.OwnReports
	if c == nil {
		return nil, fmt.Errorf("this application has no reports")
	}
	out := &reportPage{Here: "/" + c.Page}
	ask := v.args
	if id := ask.Get("board"); id != "" && c.Boards != nil {
		boards := a.ownBoards()
		i := slices.IndexFunc(boards, func(k keptReport) bool { return k.ID == id && k.Edits })
		if i < 0 {
			out.Missing = true
			return out, nil
		}
		out.For = &boards[i]
		if ask.Has("tile") {
			n, e := strconv.Atoi(ask.Get("tile"))
			tiles := out.For.Tiles
			if e != nil || n < 0 || n >= len(tiles) || tiles[n].Query == "" || tileKey(tiles, n) != ask.Get("at") || !a.canAsk(tiles[n].Query) {
				out.Missing = true
				return out, nil
			}
			out.At, out.AtMark, out.Title = ask.Get("tile"), ask.Get("at"), tiles[n].Name
			if !ask.Has("on") {
				ask, _ = url.ParseQuery(tiles[n].Query)
				tiles[n].over(ask, "")
			}
		}
	}
	// Every link of the page stays with the board.
	stay := func(q url.Values) url.Values {
		if out.For != nil {
			q.Set("board", out.For.ID)
			if out.At != "" {
				q.Set("tile", out.At)
				q.Set("at", out.AtMark)
			}
		}
		return q
	}
	if id := ask.Get("report"); id != "" {
		k, ok := a.ownReport(id)
		if !ok && !ask.Has("on") {
			out.Missing = true
			return out, nil
		}
		// A report that somebody opened from a board may not be shared itself.
		if out.Report = k; !ask.Has("on") {
			ask, _ = url.ParseQuery(k.Query)
		}
		if saved, _ := url.ParseQuery(k.Query); ok {
			out.Changed = reportQuery(ask) != reportQuery(saved)
			out.Back = k.Href
		}
	}
	for i := range a.model {
		if r := a.reportable(a.model[i].Route); r != nil {
			out.Sources = append(out.Sources, reportEntry{Key: r.Route, Label: r.plural(), Href: address(out.Here, stay(otherList(r.Route, ask))), Active: r.Route == ask.Get("on"), Line: a.isLine(r.Route)})
		}
	}
	slices.SortFunc(out.Sources, func(x, y reportEntry) int { return strings.Compare(x.Label, y.Label) })
	if !ask.Has("on") {
		out.Reports, out.Sends = a.ownReports(), a.sends("")
		return out, nil
	}
	out.Asked, out.Query = true, reportQuery(ask)
	p, e := a.readReport(ask, nil)
	if e != nil {
		out.Problem = e.Error()
		return out, nil
	}
	now, _ := url.ParseQuery(out.Query)
	at := func(change func(q url.Values)) string {
		q, _ := url.ParseQuery(out.Query)
		change(q)
		if out.Report.ID != "" {
			q.Set("report", out.Report.ID)
		}
		return address(out.Here, stay(q))
	}
	set := func(key, value string) string { return at(func(q url.Values) { q.Set(key, value) }) }
	put := func(key string, i int, value ...string) string {
		return at(func(q url.Values) {
			list := slices.Clone(now[key])
			q[key] = slices.Concat(list[:i], value, list[min(i+1, len(list)):])
		})
	}
	r := p.r
	for i, b := range p.by {
		text := strings.TrimSuffix(b.Path+":"+b.Step, ":")
		pick := reportPick{Label: b.Label, Remove: put("by", i)}
		if b.Step != "" {
			for _, s := range reportSteps {
				pick.Ways = append(pick.Ways, reportEntry{Key: s[0], Label: a.say(s[1]), Href: put("by", i, b.Path+":"+s[0]), Active: s[0] == b.Step})
			}
		}
		pick.Menus = v.byMenus(r, func(path string) reportEntry {
			return reportEntry{Href: put("by", i, path), Active: path == b.Path || path+":"+b.Step == text}
		})
		out.By = append(out.By, pick)
	}
	if len(p.by) < 2 {
		out.AddBy = v.byMenus(r, func(path string) reportEntry { return reportEntry{Href: put("by", len(p.by), path)} })
	}
	// The address leaves count out when it is all there is.
	sums := now["sum"]
	if len(sums) == 0 {
		sums = []string{"count"}
		now["sum"] = sums
	}
	out.Numbers = v.calcNumbers(r, p.sums)
	sent, problem := (*reportFormula)(nil), error(nil)
	if ask := v.args; ask.Has("calcText") {
		_, problem = a.addCalc(ask)
		sent = &reportFormula{Text: ask.Get("calcText"), Name: ask.Get("calcName"), Show: ask.Get("calcShow"), At: ask.Get("calcAt")}
		if problem != nil {
			sent.Problem = problem.Error()
			out.CalcProblem = sent.Problem
		}
	}
	for i, m := range p.sums {
		pick := reportPick{Label: m.Label, First: i == 0}
		if m.calc != nil {
			pick.Formula = &reportFormula{Text: calcText(m.calc.src, out.Numbers), Name: m.Label, Show: m.calc.show, At: strconv.Itoa(i)}
			if sent != nil && sent.At == pick.Formula.At {
				pick.Formula = sent
			}
		}
		if len(p.sums) > 1 {
			pick.Remove = put("sum", i)
		}
		if i > 0 {
			pick.Lead = at(func(q url.Values) {
				q["sum"] = append([]string{m.Key}, slices.Delete(slices.Clone(sums), i, i+1)...)
			})
		}
		kind := "days"
		if m.f != nil && m.until == nil {
			kind = m.f.kind()
		}
		if name, _, ok := strings.Cut(m.Key, ":"); ok && m.calc == nil {
			for _, how := range reportHows[kind] {
				pick.Ways = append(pick.Ways, reportEntry{Key: how[0], Label: a.word(how[1]), Href: put("sum", i, name+":"+how[0]), Active: how[0] == m.How})
			}
		}
		out.Sums = append(out.Sums, pick)
	}
	if len(p.sums) < mostSums {
		if out.Formula = (&reportFormula{}); sent != nil && sent.At == "" {
			out.Formula = sent
		}
		out.AddSum = v.sumMenus(r, func(key string) reportEntry {
			return reportEntry{Href: put("sum", len(sums), key), Active: slices.Contains(sums, key)}
		})
	}
	several := v.unused()
	for _, f := range r.listed() {
		if f.kind() == "date" && !f.Quiet && reportField(&f) && !slices.Contains(several, f.Name) {
			out.Days = append(out.Days, reportEntry{Key: f.Name, Label: f.Label})
			out.Dated = append(out.Dated, reportEntry{Key: f.Name, Label: f.Label, Href: at(func(q url.Values) {
				q.Set("dated", f.Name)
				if q.Get("period") == "" {
					q.Set("period", "thisYear")
				}
			}), Active: p.dated == f.Name})
		}
	}
	// A line has the days of its document.
	if l := a.config.Lines[r.Route]; l.Parent != "" {
		if to := a.resource(l.Parent); to != nil && r.field(l.Link) != nil {
			for _, f := range to.listed() {
				if path := l.Link + "." + f.Name; f.kind() == "date" && !f.Quiet && reportField(&f) {
					out.Dated = append(out.Dated, reportEntry{Key: path, Label: to.noun() + " · " + lowerFirst(f.Label), Href: at(func(q url.Values) {
						q.Set("dated", path)
						if q.Get("period") == "" {
							q.Set("period", "thisYear")
						}
					}), Active: p.dated == path})
				}
			}
		}
	}
	if p.dated != "" {
		out.Periods = append(out.Periods, reportEntry{Label: a.say("All time"), Href: at(func(q url.Values) { q.Del("period"); q.Del("compare") }), Active: p.period == ""})
		for _, s := range spans {
			out.Periods = append(out.Periods, reportEntry{Key: s[0], Label: a.spanName(s[0]), Href: set("period", s[0]), Active: p.period == s[0]})
		}
		if p.period != "" && !slices.ContainsFunc(spans, func(s [2]string) bool { return s[0] == p.period }) {
			out.Periods = append(out.Periods, reportEntry{Key: p.period, Label: a.periodName(p.period), Href: set("period", p.period), Active: true})
		}
	}
	if p.period != "" {
		for _, x := range [][2]string{{"", "Nothing"}, {"prior", "The period before"}, {"year", "A year earlier"}} {
			out.Compare = append(out.Compare, reportEntry{Key: x[0], Label: a.word(x[1]), Href: set("compare", x[0]), Active: p.compare == x[0]})
		}
	}
	for _, name := range a.viewsOf(r.Route) {
		out.Scopes = append(out.Scopes, reportEntry{Key: name, Label: a.word(strings.ReplaceAll(name, "_", " ")), Href: set("scope", name), Active: name == ask.Get("scope")})
	}
	if len(out.Scopes) > 0 {
		if name := ask.Get("scope"); name != "" && !slices.ContainsFunc(out.Scopes, func(x reportEntry) bool { return x.Active }) {
			out.Scopes = append(out.Scopes, reportEntry{Key: name, Label: a.word(strings.ReplaceAll(name, "_", " ")), Href: set("scope", name), Active: true})
		}
		out.Scopes = slices.Insert(out.Scopes, 0, reportEntry{Label: a.sayWith("All {1}", strings.ToLower(r.plural())), Href: set("scope", ""), Active: ask.Get("scope") == ""})
	}
	if out.Answer, e = p.work(); e != nil {
		return nil, e
	}
	for _, x := range reportCharts {
		out.Charts = append(out.Charts, reportEntry{Key: x[0], Label: a.word(x[1]), Href: set("chart", x[0]), Active: out.Answer.Chart == x[0]})
	}
	if len(p.by) > 0 {
		for _, m := range p.sums {
			out.Sorts = append(out.Sorts, reportEntry{Key: "-" + m.Key, Label: a.sayWith("{1}, highest first", m.Label), Href: set("sort", "-"+m.Key), Active: p.sort == "-"+m.Key},
				reportEntry{Key: m.Key, Label: a.sayWith("{1}, lowest first", m.Label), Href: set("sort", m.Key), Active: p.sort == m.Key})
		}
		first, last := "A to Z", "Z to A"
		if p.by[0].Step != "" {
			first, last = "oldest first", "newest first"
		}
		out.Sorts = append(out.Sorts, reportEntry{Key: "name", Label: p.by[0].Label + ", " + a.say(first), Href: set("sort", "name"), Active: p.sort == "name"},
			reportEntry{Key: "-name", Label: p.by[0].Label + ", " + a.say(last), Href: set("sort", "-name"), Active: p.sort == "-name"})
		if p.sort == "" {
			usual := "-" + p.sums[0].Key
			if p.by[0].Step != "" || p.by[0].f.kind() == "choice" {
				usual = "name"
			}
			for i := range out.Sorts {
				out.Sorts[i].Active = out.Sorts[i].Key == usual
			}
		}
		for _, n := range []int{0, 5, 10, 20, 50} {
			text := strconv.Itoa(n)
			label := a.sayWith("First {1}", text)
			if n == 0 {
				text, label = "", a.say("All")
			}
			out.Limits = append(out.Limits, reportEntry{Key: text, Label: label, Href: set("limit", text), Active: p.limit == n})
		}
	}
	here := &view{a: a, path: out.Here, args: now, cache: map[string][]Row{}}
	if len(now["sum"]) == 1 && now["sum"][0] == "count" {
		now.Del("sum")
	}
	if out.Report.ID != "" {
		now.Set("report", out.Report.ID)
	}
	export := "/api/own-reports?format=csv&" + now.Encode()
	stay(now)
	if out.Filters, e = here.activeFilters(r.Route); e != nil {
		return nil, e
	}
	out.Keep = here.keep()
	out.Export = export
	if c.Boards != nil && a.opens(c.Boards.Page) {
		out.Boarding = true
		out.Boards = slices.DeleteFunc(a.ownBoards(), func(k keptReport) bool { return !k.Edits })
	}
	out.Roles, out.Send = a.shareWith(c.Page, out.Report.Shared), a.sendForm("report", out.Report)
	return out, nil
}

// otherList asks for another list, and keeps the chart that somebody began with.
func otherList(route string, ask url.Values) url.Values {
	q := url.Values{"on": {route}}
	if !ask.Has("on") && ask.Get("chart") != "" {
		q.Set("chart", ask.Get("chart"))
	}
	return q
}

// byMenus lists what records can be grouped by: their own fields, and those of
// the records they link to.
func (v *view) byMenus(r *Resource, entry func(path string) reportEntry) []reportMenu {
	several := v.unused()
	own := reportMenu{}
	var out []reportMenu
	fits := func(r *Resource, f *Field) bool {
		return dividing(f) && !f.Quiet && !f.Unique && !slices.Contains(several, f.Name) && f.Name != v.a.titleField(r)
	}
	for i := range r.Fields {
		f := &r.Fields[i]
		if !fits(r, f) {
			continue
		}
		e := entry(f.Name)
		e.Key, e.Label = f.Name, f.Label
		own.Entries = append(own.Entries, e)
		to := v.a.resource(f.Ref)
		if f.Ref == "" || f.Managed || to == nil || to.Route == v.a.config.IdentityResource {
			continue
		}
		menu := reportMenu{Title: f.Label}
		for j := range to.Fields {
			if g := &to.Fields[j]; fits(to, g) && (g.kind() != "date" || v.a.config.Lines[r.Route].Link == f.Name) && g.Ref != r.Route {
				e := entry(f.Name + "." + g.Name)
				e.Key, e.Label = f.Name+"."+g.Name, g.Label
				menu.Entries = append(menu.Entries, e)
			}
		}
		if len(menu.Entries) > 0 {
			out = append(out, menu)
		}
	}
	return append([]reportMenu{own}, out...)
}

// titleField is the name of a record, which says nothing in a group.
func (a *Engine) titleField(r *Resource) string {
	return cmp.Or(a.config.Presentation[r.Route].Title, r.prefix()+"_name")
}

// sumMenus lists the numbers that can be worked out, each with its ways.
func (v *view) sumMenus(r *Resource, entry func(key string) reportEntry) []reportPick {
	a := v.a
	count := entry("count")
	count.Label = a.sayWith("Number of {1}", strings.ToLower(r.plural()))
	out := []reportPick{{Label: count.Label, Ways: []reportEntry{count}}}
	homes := map[string]bool{}
	for _, f := range r.Fields {
		homes[f.Home] = true
	}
	several := v.unused()
	for i := range r.Fields {
		f := &r.Fields[i]
		kind := f.kind()
		if f.Quiet || f.Ref == "" && homes[f.Name] || slices.Contains(several, f.Name) {
			continue
		}
		pick := reportPick{Label: f.Label}
		for _, how := range reportHows[kind] {
			m, ok := a.readSum(r, f.Name+":"+how[0])
			if !ok {
				break
			}
			e := entry(m.Key)
			e.Key, e.Label = m.Key, a.word(how[1])
			if kind == "link" {
				pick.Label = m.Label
			}
			pick.Ways = append(pick.Ways, e)
		}
		if len(pick.Ways) > 0 {
			out = append(out, pick)
		}
	}
	return out
}
