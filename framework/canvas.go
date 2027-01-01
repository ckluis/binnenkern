package binnenkern

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Canvas gives the records of a list a surface without edges, on which several
// people put notes, shapes, lines and cards of other records at the same time.
// Each piece is an ordinary record of its own, so moving a note saves one small
// record and two people never overwrite each other's work.
//
// The right to see or change a canvas is the right to do so with its record. A
// card shows every reader what their own role allows, and otherwise the number.
type Canvas struct {
	// On names the lists with a canvas.
	On     map[string]DrawnFields
	Pieces PieceFields
}

// DrawnFields keep on the record who drew last and when. Copy links a new
// record to the one whose canvas it starts with, such as a template.
type DrawnFields struct {
	At   string `json:"At,omitempty"`
	By   string `json:"By,omitempty"`
	Copy string `json:"Copy,omitempty"`
}

// PieceFields describe a piece. Key is given by the page that made it, so a
// piece that is sent twice is still one. From and To are the keys of the pieces
// that a line joins, and Record is what a card shows.
type PieceFields struct {
	Resource, About, Key, Kind, Text, X, Y, Width, Height, Color, Record, From, To, Place, Author, At string
	// Look keeps how a piece looks beyond its color, such as a dashed line, large
	// words or that it stays where it is. Path keeps what somebody drew by hand.
	Look string `json:"Look,omitempty"`
	Path string `json:"Path,omitempty"`
}

//go:embed canvas.js
var canvasJS string

//go:embed canvas.css
var canvasCSS string

const (
	mostPieces     = 3000
	mostDrawSteps  = 1000
	mostPieceText  = 4000
	mostCanvasEdge = 100000 // how far from the middle a piece can stand
	leastPiece     = 16
	mostPieceSize  = 10000
	mostPath       = 8000 // characters of a stroke, about a thousand points
)

// The kinds of pieces the page knows. An application lists the ones it wants in
// the choices of Kind. The first is the usual one.
var pieceKinds = []string{"note", "text", "box", "oval", "diamond", "frame", "line", "record", "file", "pen"}

// Pieces of these kinds hold nothing but words, so one can turn into another.
var wordedKinds = []string{"note", "text", "box", "oval", "diamond"}

// A piece has at most one look of each group.
var (
	lineLooks  = [][]string{{"bent", "curved"}, {"dashed"}, {"plain", "both"}}
	wordLooks  = [][]string{{"small", "large", "huge"}, {"locked"}}
	otherLooks = [][]string{{"locked"}}
	strokes    = regexp.MustCompile(`^[0-9]{1,4},[0-9]{1,4}( [0-9]{1,4},[0-9]{1,4})+$`)
)

// lookOf brings the looks of a piece in one order. Those that a kind does not
// have are left out, because a box can turn into a note.
func lookOf(kind, look string) (string, error) {
	groups := otherLooks
	if kind == "line" {
		groups = lineLooks
	} else if slices.Contains(wordedKinds, kind) || kind == "pen" {
		groups = wordLooks
	}
	have, out := strings.Fields(look), []string{}
	for _, x := range have {
		if !slices.ContainsFunc(slices.Concat(lineLooks, wordLooks), func(g []string) bool { return slices.Contains(g, x) }) {
			return "", fmt.Errorf("a piece does not look like %q", x)
		}
	}
	for _, g := range groups {
		if i := slices.IndexFunc(have, func(x string) bool { return slices.Contains(g, x) }); i >= 0 {
			out = append(out, have[i])
		}
	}
	return strings.Join(out, " "), nil
}

func (c *Canvas) resources() []string {
	if c == nil {
		return nil
	}
	return []string{c.Pieces.Resource}
}

func (a *Engine) checkCanvas() error {
	c := a.config.Canvas
	if c == nil {
		return nil
	}
	people, p := a.config.IdentityResource, c.Pieces
	if people == "" || len(c.On) == 0 {
		return fmt.Errorf("a canvas needs people and a list that has one")
	}
	fields := []wantedField{{p.About, "string", "", true, false, ""}, {p.Key, "string", "", false, false, ""}, {p.Kind, "string", "", false, false, ""}, {p.Text, "string", "", false, true, "text"},
		{p.Color, "string", "", false, false, ""}, {p.Record, "string", "", true, true, ""}, {p.From, "string", "", false, true, ""}, {p.To, "string", "", false, true, ""},
		{p.Place, "number", "", false, false, ""}, {p.Author, "integer", people, false, false, ""}, {p.At, "string", "", false, false, ""}}
	for _, name := range []string{p.X, p.Y, p.Width, p.Height} {
		fields = append(fields, wantedField{name, "integer", "", false, false, ""})
	}
	if p.Look != "" {
		fields = append(fields, wantedField{p.Look, "string", "", false, true, ""})
	}
	if p.Path != "" {
		// Somebody can write a name by hand.
		fields = append(fields, wantedField{p.Path, "string", "", false, true, "text"})
	}
	if e := a.checkKept("canvases", p.Resource, fields); e != nil {
		return e
	}
	r := a.resource(p.Resource)
	kinds := r.field(p.Kind).Enum
	if len(kinds) == 0 || kinds[0] != pieceKinds[0] || slices.ContainsFunc(kinds, func(k string) bool { return !slices.Contains(pieceKinds, k) }) {
		return fmt.Errorf("%s needs kinds of pieces, first note and then others of %s", p.Kind, strings.Join(pieceKinds[1:], ", "))
	}
	if slices.Contains(kinds, "file") && a.config.Files == nil {
		return fmt.Errorf("files on a canvas need Files")
	}
	if slices.Contains(kinds, "pen") && p.Path == "" {
		return fmt.Errorf("drawing by hand needs Path")
	}
	if len(r.field(p.Color).Enum) == 0 {
		return fmt.Errorf("%s needs the colors to choose from", p.Color)
	}
	for route, on := range c.On {
		y := a.resource(route)
		if y == nil || a.isLine(route) || route == p.Resource {
			return fmt.Errorf("invalid list %q for a canvas", route)
		}
		for name, x := range map[string][2]string{on.At: {"string"}, on.By: {"integer", people}, on.Copy: {"integer", route}} {
			if name == "" {
				continue
			}
			if f := y.field(name); f == nil || f.Type != x[0] || f.Ref != x[1] || !f.Optional {
				return fmt.Errorf("invalid field %q for a canvas", name)
			}
		}
	}
	return nil
}

// easel gives the parts of the configuration their keys in stored records.
type easel struct {
	*Canvas
	full                                               *Engine
	r                                                  *Resource
	about, key, kind, text, x, y, w, h, color          string
	record, from, to, place, author, drew, fieldPrefix string
	look, path                                         string
}

func (a *Engine) easel() *easel {
	c := a.config.Canvas
	if c == nil {
		return nil
	}
	full := a.writer()
	d := &easel{Canvas: c, full: full, r: full.resource(c.Pieces.Resource)}
	k := func(name string) string { return d.r.field(name).Key }
	p := c.Pieces
	d.about, d.key, d.kind, d.text, d.color = k(p.About), k(p.Key), k(p.Kind), k(p.Text), k(p.Color)
	d.x, d.y, d.w, d.h = k(p.X), k(p.Y), k(p.Width), k(p.Height)
	d.record, d.from, d.to, d.place, d.author, d.drew = k(p.Record), k(p.From), k(p.To), k(p.Place), k(p.Author), k(p.At)
	d.fieldPrefix = d.r.prefix()
	if p.Look != "" {
		d.look = k(p.Look)
	}
	if p.Path != "" {
		d.path = k(p.Path)
	}
	return d
}

// of lists the pieces of a canvas from the back to the front.
func (d *easel) of(s *State, about string) []Row {
	out := slices.Clone(s.where(d.r.Route, d.about, about))
	slices.SortStableFunc(out, func(x, y Row) int {
		return cmp.Or(cmp.Compare(toFloat(x[d.place]), toFloat(y[d.place])), cmp.Compare(num(x["id"]), num(y["id"])))
	})
	return out
}

// hasCanvas tells whether a record has a canvas that the caller can see.
func (a *Engine) hasCanvas(route string, id int) bool {
	if a.config.Canvas == nil {
		return false
	}
	_, ok := a.config.Canvas.On[route]
	return ok && a.reads(route, id) && !a.shut(route, id, a.actor.User)
}

// draws tells whether the caller may change the canvas of a record.
func (a *Engine) draws(route string, id int) bool {
	return a.actor.User > 0 && a.hasCanvas(route, id) && (&view{a: a}).editable(route, id)
}

// ofCanvas lists the fields that only drawing changes.
func (a *Engine) ofCanvas(route string) []string {
	if a.config.Canvas == nil {
		return nil
	}
	on, ok := a.config.Canvas.On[route]
	if !ok {
		return nil
	}
	return slices.DeleteFunc([]string{on.At, on.By}, func(name string) bool { return name == "" })
}

func isLocked(look string) bool { return slices.Contains(strings.Fields(look), "locked") }

// mixedLook keeps what somebody else changed about a piece since the look that
// this person saw.
func mixedLook(saw, now, want string) string {
	out := []string{}
	has := func(look string, group []string) string {
		for _, x := range strings.Fields(look) {
			if slices.Contains(group, x) {
				return x
			}
		}
		return ""
	}
	for _, x := range strings.Fields(want) {
		if !slices.ContainsFunc(slices.Concat(lineLooks, wordLooks), func(g []string) bool { return slices.Contains(g, x) }) {
			return want // which is refused
		}
	}
	for _, g := range slices.Concat(lineLooks, wordLooks) {
		x := has(want, g)
		if x == has(saw, g) {
			x = has(now, g)
		}
		if x != "" {
			out = append(out, x)
		}
	}
	return strings.Join(out, " ")
}

// drawStep is one change to a canvas. What it leaves out stays as it is, so
// somebody who moves a note does not undo the words another one writes in it.
type drawStep struct {
	Key    string  `json:"key"`
	Do     string  `json:"do"`
	Was    string  `json:"was"`
	Text   *string `json:"text"`
	Kind   *string `json:"kind"`
	Color  *string `json:"color"`
	Record *string `json:"record"`
	From   *string `json:"from"`
	To     *string `json:"to"`
	X      *int    `json:"x"`
	Y      *int    `json:"y"`
	W      *int    `json:"w"`
	H      *int    `json:"h"`
	Layer  string  `json:"layer"` // front or back
	Look   *string `json:"look"`
	Saw    *string `json:"saw"`  // the look before, so that two people keep both
	Path   *string `json:"path"` // of a stroke, from 0,0 to 1000,1000
}
type drawRequest struct {
	About string     `json:"about"`
	Since string     `json:"since"`
	Steps []drawStep `json:"steps"`
}

// put saves some pieces of the caller. It gives the keys of the pieces that it
// left alone because they are locked.
func (d *easel) put(a *Engine, s *State, about string, steps []drawStep) ([]string, error) {
	if len(steps) > mostDrawSteps {
		return nil, fmt.Errorf("send up to %d changes at once", mostDrawSteps)
	}
	p, now := d.Pieces, a.now().Format(time.RFC3339Nano)
	have, locked := map[string]Row{}, []string{}
	low, high := 0.0, 0.0
	for _, x := range d.of(s, about) {
		have[argString(x, d.key)] = x
		low, high = min(low, toFloat(x[d.place])), max(high, toFloat(x[d.place]))
	}
	limit := cmp.Or(d.r.field(p.Text).Limit, mostPieceText)
	kinds, colors := d.r.field(p.Kind).Enum, d.r.field(p.Color).Enum
	// A line needs two pieces to join, and they stay on the canvas.
	joins := func(key string) bool { return have[key] != nil && have[key][d.kind] != "line" }
	shut := func(x Row) bool { return x != nil && d.look != "" && isLocked(argString(x, d.look)) }
	// A piece that somebody locked, or went on writing in, does not go.
	stays, open, wrote := map[string]string{}, map[string]bool{}, map[string]bool{}
	for _, x := range steps {
		if old := have[x.Key]; x.Do == "remove" && old != nil && old[d.kind] != "line" {
			if shut(old) && !open[x.Key] {
				stays[x.Key] = "locked"
			} else if argString(old, d.text) != x.Was && !wrote[x.Key] {
				stays[x.Key] = "written"
			}
		}
		open[x.Key] = open[x.Key] || x.Look != nil && !isLocked(*x.Look)
		wrote[x.Key] = wrote[x.Key] || x.Text != nil
	}
	for _, x := range steps {
		if !blockKey.MatchString(x.Key) {
			return nil, fmt.Errorf("invalid piece")
		}
		old := have[x.Key]
		// The lines of a piece that does not go stay with it.
		if old != nil && old[d.kind] == "line" && (x.Do == "remove" || x.From != nil || x.To != nil) {
			if from, to := stays[argString(old, d.from)], stays[argString(old, d.to)]; from != "" || to != "" {
				if from == "locked" || to == "locked" {
					locked = append(locked, x.Key)
				}
				continue
			}
		}
		// A locked piece stays as it is until a step takes the lock off.
		if shut(old) {
			look := argString(old, d.look)
			if x.Look != nil {
				saw := look
				if x.Saw != nil {
					saw = *x.Saw
				}
				look = mixedLook(saw, look, *x.Look)
			}
			if x.Do == "remove" || isLocked(look) {
				locked = append(locked, x.Key)
				continue
			}
		}
		if x.Do == "remove" {
			// Somebody else may have gone on writing in it. Then it stays.
			if old == nil || argString(old, d.text) != x.Was {
				continue
			}
			s.remove(d.r.Route, num(old["id"]))
			delete(have, x.Key)
			for key, y := range have {
				if y[d.kind] == "line" && (y[d.from] == x.Key || y[d.to] == x.Key) {
					s.remove(d.r.Route, num(y["id"]))
					delete(have, key)
				}
			}
			continue
		}
		if x.Do != "" && x.Do != "put" {
			return nil, fmt.Errorf("choose put or remove")
		}
		in, kind := Row{}, ""
		if old != nil {
			kind = argString(old, d.kind)
		} else {
			if x.Kind == nil || x.Was != "" && (x.Text == nil || *x.Text == x.Was) {
				continue // somebody took it away, and this only moved it
			}
			if len(have) >= mostPieces {
				return nil, fmt.Errorf("a canvas has up to %d pieces", mostPieces)
			}
			high++
			in = Row{p.About: about, p.Key: x.Key, p.Color: colors[0], p.X: 0.0, p.Y: 0.0, p.Width: 200.0, p.Height: 120.0, p.Place: high}
		}
		if x.Kind != nil && *x.Kind != kind {
			switch {
			case !slices.Contains(kinds, *x.Kind):
				return nil, fmt.Errorf("unknown kind of piece")
			case old != nil && (!slices.Contains(wordedKinds, kind) || !slices.Contains(wordedKinds, *x.Kind) && *x.Kind != "record"):
				return nil, fmt.Errorf("a %s does not turn into a %s", kind, *x.Kind)
			}
			kind = *x.Kind
			in[p.Kind] = kind
		}
		if x.Text != nil {
			text := cleaned(*x.Text)
			if old != nil && kind != "file" {
				text = merged(x.Was, argString(old, d.text), text)
			}
			if utf8.RuneCountInString(text) > limit {
				return nil, fmt.Errorf("a piece has up to %d characters", limit)
			}
			if old == nil || text != argString(old, d.text) {
				in[p.Text] = orNil(text)
			}
		}
		if x.Color != nil && (old == nil || old[d.color] != *x.Color) {
			if !slices.Contains(colors, *x.Color) {
				return nil, fmt.Errorf("unknown color")
			}
			in[p.Color] = *x.Color
		}
		for _, y := range []struct {
			v          *int
			name, key  string
			least, top int
		}{{x.X, p.X, d.x, -mostCanvasEdge, mostCanvasEdge}, {x.Y, p.Y, d.y, -mostCanvasEdge, mostCanvasEdge}, {x.W, p.Width, d.w, leastPiece, mostPieceSize}, {x.H, p.Height, d.h, leastPiece, mostPieceSize}} {
			if y.v == nil {
				continue
			}
			if n := min(max(*y.v, y.least), y.top); old == nil || num(old[y.key]) != n {
				in[y.name] = float64(n)
			}
		}
		if d.look != "" && (x.Look != nil || in[p.Kind] != nil && old != nil) {
			look := argString(old, d.look)
			if x.Look != nil {
				look = *x.Look
				if x.Saw != nil && old != nil {
					look = mixedLook(*x.Saw, argString(old, d.look), look)
				}
			}
			look, e := lookOf(kind, look)
			if e != nil {
				return nil, e
			}
			if look != argString(old, d.look) {
				in[p.Look] = orNil(look)
			}
		}
		if x.Layer == "front" {
			high++
			in[p.Place] = high
		} else if x.Layer == "back" {
			low--
			in[p.Place] = low
		}
		switch kind {
		case "pen":
			if old == nil {
				if x.Path == nil || len(*x.Path) > mostPath || !strokes.MatchString(*x.Path) {
					return nil, fmt.Errorf("a stroke needs two points or more")
				}
				in[p.Path] = *x.Path
			}
		case "line":
			from, to := argString(old, d.from), argString(old, d.to)
			if x.From != nil {
				from = *x.From
			}
			if x.To != nil {
				to = *x.To
			}
			if from == to {
				return nil, fmt.Errorf("a line joins two pieces")
			}
			if !joins(from) || !joins(to) {
				continue // one of them is gone meanwhile
			}
			if old == nil || old[d.from] != from {
				in[p.From] = from
			}
			if old == nil || old[d.to] != to {
				in[p.To] = to
			}
		case "record":
			link := argString(old, d.record)
			if x.Record != nil && *x.Record != link {
				link = argString(Row{"to": a.recordLink(*x.Record)}, "to")
				if route, id := splitRecord(link); !a.reads(route, id) || slices.Contains(d.full.internal(), route) {
					return nil, missing
				}
			}
			if link == "" {
				return nil, fmt.Errorf("choose a record for the card")
			}
			if old == nil || old[d.record] != link {
				in[p.Record] = link
			}
		case "file":
			if old == nil || x.Text != nil {
				k := a.filing()
				if k == nil || x.Text == nil {
					return nil, missing
				}
				if y := a.opened(parseID(*x.Text)); y == nil || y[k.about] != about {
					return nil, missing
				}
			}
		}
		if len(in) == 0 {
			continue
		}
		in[p.Author], in[p.At] = float64(a.actor.User), now
		id := 0
		if old != nil {
			id = num(old["id"])
			in[d.fieldPrefix+"_version"] = old["version"]
		}
		y, e := d.full.applyDocument(s, *d.r, id, in, true, keptAction)
		if e != nil {
			return nil, e
		}
		have[x.Key] = y
	}
	return locked, nil
}

// draw changes a canvas for the caller.
func (a *Engine) draw(in drawRequest) (Row, error) {
	d := a.easel()
	about := argString(Row{"about": a.recordLink(in.About)}, "about")
	route, id := splitRecord(about)
	if d == nil || !a.hasCanvas(route, id) {
		return nil, missing
	}
	if !a.draws(route, id) {
		return nil, forbidden
	}
	s := d.full.state.clone()
	before := d.of(&s, about)
	locked, e := d.put(a, &s, about, in.Steps)
	if e != nil {
		return nil, e
	}
	if after := d.of(&s, about); slices.EqualFunc(before, after, func(x, y Row) bool { return x["id"] == y["id"] && x["version"] == y["version"] }) {
		return a.drawingBack(route, id, in, locked), nil
	}
	// The record says who drew last, but not again for every movement.
	on, main, now := d.On[route], d.full.resource(route), a.now()
	x, by, at := s.find(route, id), 0, time.Time{}
	if on.By != "" {
		by = num(x[main.field(on.By).Key])
	}
	if on.At != "" {
		at, _ = time.Parse(time.RFC3339Nano, argString(x, main.field(on.At).Key))
	}
	if (on.By != "" || on.At != "") && (by != a.actor.User || now.Sub(at) > pauseOfText) {
		stamp := Row{main.prefix() + "_version": x["version"]}
		if on.By != "" {
			stamp[on.By] = float64(a.actor.User)
		}
		if on.At != "" {
			stamp[on.At] = now.Format(time.RFC3339Nano)
		}
		if _, e := d.full.applyDocument(&s, *main, id, stamp, true, keptAction); e != nil {
			return nil, e
		}
	}
	if e := a.main().commit(s); e != nil {
		return nil, e
	}
	if a.root != nil {
		// Answer with what is saved now.
		a.state = a.root.as(a.actor).state
	}
	return a.drawingBack(route, id, in, locked), nil
}

// drawingBack answers a request. Every piece that it names is there, because what it
// asked may not have happened.
func (a *Engine) drawingBack(route string, id int, in drawRequest, locked []string) Row {
	named := []string{}
	for _, x := range in.Steps {
		named = append(named, x.Key)
	}
	out := a.drawing(route, id, in.Since, named...)
	if out != nil {
		out["locked"] = locked
	}
	return out
}

// drawing gives the canvas of a record: all of it, or the pieces that changed
// after a moment and those that are named. The order is always complete, so a page sees what is gone, and
// so are the cards, because their records change by themselves.
func (a *Engine) drawing(route string, id int, since string, named ...string) Row {
	if !a.hasCanvas(route, id) {
		return nil
	}
	d, about := a.easel(), joinRecord(route, id)
	from := ""
	if at, e := time.Parse(time.RFC3339Nano, since); e == nil {
		from = at.Add(-overlap).UTC().Format(time.RFC3339Nano)
	}
	rows, people := d.of(&d.full.state, about), a.people()
	items, order, last, cards := []Row{}, make([]string, 0, len(rows)), "", map[string]Row{}
	for _, x := range rows {
		at, key, kind := argString(x, d.drew), argString(x, d.key), argString(x, d.kind)
		order, last = append(order, key), max(last, at)
		if kind == "record" {
			cards[key] = a.cardOf(argString(x, d.record))
		}
		if from != "" && at < from && !slices.Contains(named, key) {
			continue
		}
		text := a.textValue(argString(x, d.text))
		item := Row{"key": key, "kind": kind, "text": text, "html": template.HTML(""), "x": num(x[d.x]), "y": num(x[d.y]), "w": num(x[d.w]), "h": num(x[d.h]), "color": x[d.color], "place": x[d.place], "from": argString(x, d.from), "to": argString(x, d.to), "by": a.named(num(x[d.author]))}
		if d.look != "" {
			item["look"] = argString(x, d.look)
		}
		if kind == "pen" {
			item["path"] = ""
			if path := argString(x, d.path); !a.opt.StrictText && strokes.MatchString(path) {
				item["path"] = path
			}
		}
		switch kind {
		case "file":
			item["html"] = template.HTML("<p>This file was removed.</p>")
			if k := a.filing(); k != nil {
				if y := a.opened(parseID(text)); y != nil && y[k.about] == about {
					item["html"] = fileHTML(a.fileRow(k, y))
				}
			}
		case "record":
		default:
			item["html"] = a.textHTML(text, people)
		}
		items = append(items, item)
	}
	p := d.r.field(d.Pieces.Kind)
	return Row{"about": about, "at": last, "may": a.draws(route, id), "order": order, "items": items, "cards": cards, "locked": []string{}, "rev": d.full.state.Revision, "looks": d.look != "", "kinds": p.Enum, "colors": d.r.field(d.Pieces.Color).Enum, "most": mostPieces, "limit": cmp.Or(d.r.field(d.Pieces.Text).Limit, mostPieceText)}
}

// cardOf is what a card on a canvas shows of a record to the caller. Without
// the right to open it, that is the number and the kind of record.
func (a *Engine) cardOf(link string) Row {
	route, id := splitRecord(link)
	r := a.writer().resource(route)
	if r == nil {
		return Row{"open": false, "number": "", "noun": "Record", "record": ""}
	}
	out := Row{"open": false, "number": numberOf(r, id), "noun": r.noun(), "record": link}
	if !a.reads(route, id) || a.shut(route, id, a.actor.User) {
		return out
	}
	r = a.resource(route)
	x := a.state.find(route, id)
	facts := []Row{}
	for _, f := range a.highlights(*r, x) {
		if f["kind"] == "due" {
			f["value"] = a.viewerDate(f["value"])
		}
		facts = append(facts, Row{"label": f["label"], "value": f["value"], "kind": f["kind"]})
	}
	out["open"], out["title"], out["href"], out["facts"] = true, a.readTitle(*r, x), a.recordPath(route, id), facts
	return out
}

func (a *Engine) canvasHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if r.URL.Path != "/api/canvas" || a.config.Canvas == nil || !editor && a.policy == nil {
		return false
	}
	switch r.Method {
	case "GET":
		route, id := splitRecord(a.recordLink(r.URL.Query().Get("about")))
		x := a.drawing(route, id, r.URL.Query().Get("since"))
		if x == nil {
			result(w, nil, missing)
			return true
		}
		reply(w, x)
	case "POST":
		var in drawRequest
		if e := json.NewDecoder(r.Body).Decode(&in); e != nil {
			http.Error(w, "expected one JSON object", 400)
			return true
		}
		x, e := a.draw(in)
		result(w, x, e)
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(405)
	}
	return true
}

// copiesCanvas gives a new record the canvas of the one it names, such as a
// template.
func (a *Engine) copiesCanvas(s *State, r Resource, x Row) error {
	c := a.config.Canvas
	if c == nil || c.On[r.Route].Copy == "" {
		return nil
	}
	from := num(x[r.field(c.On[r.Route].Copy).Key])
	if from == 0 {
		return nil
	}
	d := a.easel()
	p, now := c.Pieces, a.now().Format(time.RFC3339Nano)
	left := map[string]bool{}
	list := d.of(s, joinRecord(r.Route, from))
	for _, y := range list {
		// Files belong to the record they were added to.
		left[argString(y, d.key)] = y[d.kind] == "file"
	}
	for _, y := range list {
		if left[argString(y, d.key)] || left[argString(y, d.from)] || left[argString(y, d.to)] {
			continue
		}
		in := Row{p.About: joinRecord(r.Route, num(x["id"])), p.Author: float64(a.actor.User), p.At: now}
		for name, key := range map[string]string{p.Look: d.look, p.Path: d.path, p.Key: d.key, p.Kind: d.kind, p.Text: d.text, p.X: d.x, p.Y: d.y, p.Width: d.w, p.Height: d.h, p.Color: d.color, p.Record: d.record, p.From: d.from, p.To: d.to, p.Place: d.place} {
			if name != "" {
				in[name] = y[key]
			}
		}
		if _, e := d.full.applyOperation(s, *d.r, 0, in, false, keptAction); e != nil {
			return e
		}
	}
	return nil
}

var plainColor = regexp.MustCompile(`^[a-z]+$`)

// sketch draws a canvas small, for a list of them. It has no words: it shows
// where things stand.
func (a *Engine) sketch(route string, id int) template.HTML {
	if !a.hasCanvas(route, id) {
		return ""
	}
	d := a.easel()
	rows := d.of(&d.full.state, joinRecord(route, id))
	if len(rows) == 0 {
		return ""
	}
	at := map[string]Row{}
	left, top, right, bottom := mostCanvasEdge*2, mostCanvasEdge*2, -mostCanvasEdge*2, -mostCanvasEdge*2
	for _, x := range rows {
		if x[d.kind] == "line" {
			continue
		}
		at[argString(x, d.key)] = x
		left, top = min(left, num(x[d.x])), min(top, num(x[d.y]))
		right, bottom = max(right, num(x[d.x])+num(x[d.w])), max(bottom, num(x[d.y])+num(x[d.h]))
	}
	if len(at) == 0 {
		return ""
	}
	var frames, lines, pieces strings.Builder
	// A small picture of a large canvas needs no more than this.
	for _, x := range rows[:min(len(rows), 400)] {
		color := argString(x, d.color)
		if !plainColor.MatchString(color) {
			color = ""
		}
		switch kind := argString(x, d.kind); kind {
		case "line":
			if from, to := at[argString(x, d.from)], at[argString(x, d.to)]; from != nil && to != nil {
				fmt.Fprintf(&lines, `<line x1="%d" y1="%d" x2="%d" y2="%d"/>`, num(from[d.x])+num(from[d.w])/2, num(from[d.y])+num(from[d.h])/2, num(to[d.x])+num(to[d.w])/2, num(to[d.y])+num(to[d.h])/2)
			}
		case "oval":
			fmt.Fprintf(&pieces, `<ellipse data-kind="oval" data-color="%s" cx="%d" cy="%d" rx="%d" ry="%d"/>`, color, num(x[d.x])+num(x[d.w])/2, num(x[d.y])+num(x[d.h])/2, num(x[d.w])/2, num(x[d.h])/2)
		case "diamond":
			x, y, w, h := num(x[d.x]), num(x[d.y]), num(x[d.w]), num(x[d.h])
			fmt.Fprintf(&pieces, `<polygon data-kind="diamond" data-color="%s" points="%d,%d %d,%d %d,%d %d,%d"/>`, color, x+w/2, y, x+w, y+h/2, x+w/2, y+h, x, y+h/2)
		case "pen":
			if !a.opt.StrictText {
				fmt.Fprintf(&pieces, `<polyline data-kind="pen" data-color="%s" points="%s"/>`, color, d.stroke(x))
			}
		default:
			b := &pieces
			if kind == "frame" {
				b = &frames
			}
			fmt.Fprintf(b, `<rect data-kind="%s" data-color="%s" x="%d" y="%d" width="%d" height="%d" rx="8"/>`, kind, color, num(x[d.x]), num(x[d.y]), num(x[d.w]), num(x[d.h]))
		}
	}
	const room = 40
	return template.HTML(fmt.Sprintf(`<svg class="bk-sketch" viewBox="%d %d %d %d" preserveAspectRatio="xMidYMid meet" aria-hidden="true">`, left-room, top-room, right-left+2*room, bottom-top+2*room) + frames.String() + lines.String() + pieces.String() + `</svg>`)
}

// stroke gives up to fifty points of what somebody drew, for a small picture.
func (d *easel) stroke(x Row) string {
	path := argString(x, d.path)
	if !strokes.MatchString(path) {
		return ""
	}
	points := strings.Fields(path)
	every := len(points)/50 + 1
	out := []string{}
	for i, point := range points {
		if i%every != 0 && i != len(points)-1 {
			continue
		}
		a, b, _ := strings.Cut(point, ",")
		out = append(out, fmt.Sprintf("%d,%d", num(x[d.x])+parseID(a)*num(x[d.w])/1000, num(x[d.y])+parseID(b)*num(x[d.h])/1000))
	}
	return strings.Join(out, " ")
}

// placesOf gives the pieces of a canvas in the order somebody reads them.
func (a *Engine) placesOf(about string) map[string]int {
	out := map[string]int{}
	d := a.easel()
	if d == nil {
		return out
	}
	list := d.of(&d.full.state, about)
	slices.SortStableFunc(list, func(x, y Row) int {
		return cmp.Or(cmp.Compare(num(x[d.y])/80, num(y[d.y])/80), cmp.Compare(num(x[d.x]), num(y[d.x])))
	})
	for i, x := range list {
		out[argString(x, d.key)] = i + 1
	}
	return out
}

// quotesPiece is what a comment on a piece says it is about. The page does not
// send it: everybody who sees the canvas reads it, also those who may not open
// the record on a card. Of such a card it is the number.
func (a *Engine) quotesPiece(about, key string) (string, bool) {
	route, id := splitRecord(about)
	if !a.hasCanvas(route, id) {
		return "", false
	}
	d := a.easel()
	for _, x := range d.of(&d.full.state, about) {
		if argString(x, d.key) != key {
			continue
		}
		switch kind := argString(x, d.kind); kind {
		case "record":
			card := a.cardOf(argString(x, d.record))
			return argString(card, "number"), true
		case "file":
			return "", true
		default:
			return argString(x, d.text), true
		}
	}
	return "", false
}

// onCanvas finds the records whose canvas has the words of a search, each once.
func (a *Engine) onCanvas(q string, most int) []Row {
	out := []Row{}
	d := a.easel()
	if d == nil {
		return out
	}
	seen := map[string]bool{}
	for _, x := range holding(d.r, d.full, d.Pieces.Text, d.kind, q) {
		about := argString(x, d.about)
		route, id := splitRecord(about)
		text := plainText(a.textValue(argString(x, d.text)))
		if len(out) == most || seen[about] || !a.hasCanvas(route, id) || !strings.Contains(strings.ToLower(text), q) {
			continue
		}
		seen[about] = true
		row := a.found(*a.resource(route), a.state.find(route, id))
		row["text"], row["at"] = around(text, q, 140), argString(x, d.drew)
		if href := argString(row, "href"); href != "" {
			row["href"] = href + "#k-" + argString(x, d.key)
		}
		out = append(out, row)
	}
	return out
}
