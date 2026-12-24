package binnenkern

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// Combination makes one record for each combination of choices, such as a shirt
// in every size and color. The record it is about, here the shirt, names up to
// three lists with an Axis each, and Choices holds what is on those lists.
// Creates gets a record with a Link to the shirt and one choice per axis.
type Combination struct {
	Creates, Link, Choices string
	// Active is a view of the choices that can still be used.
	Active string
	Axes   []CombinationAxis
}

// CombinationAxis is a link to a list on the record it is about, and the Field
// for the choice from that list on the records it makes.
type CombinationAxis struct{ List, Field string }

const mostCombinations = 200

func (a *Engine) checkCombinations() error {
	for route, c := range a.config.Combinations {
		r, to, choices := a.resource(route), a.resource(c.Creates), a.resource(c.Choices)
		if r == nil || to == nil || choices == nil || a.isLine(c.Creates) || len(c.Axes) == 0 || len(c.Axes) > 3 || c.Active != "" && a.config.Views[c.Choices][c.Active] == nil {
			return fmt.Errorf("invalid combinations of %s", route)
		}
		if f := to.fieldOrNil(c.Link); f == nil || f.Ref != route || f.Derived || f.Managed || f.protected() {
			return fmt.Errorf("combinations of %s need a link from %s", route, c.Creates)
		}
		for _, x := range c.Axes {
			list, f := r.fieldOrNil(x.List), to.fieldOrNil(x.Field)
			if list == nil || list.Ref == "" || c.on(a, x) == nil || f == nil || f.Ref != c.Choices || !f.Optional || f.Derived || f.Managed || f.protected() {
				return fmt.Errorf("combinations of %s cannot use %s and %s", route, x.List, x.Field)
			}
		}
	}
	return nil
}

// on is the link that puts a choice on the list of an axis.
func (c Combination) on(a *Engine, x CombinationAxis) *Field {
	list, r := a.resource(c.Creates).field(c.Link).Ref, a.resource(c.Choices)
	i := slices.IndexFunc(r.Fields, func(f Field) bool { return f.Ref == a.resource(list).field(x.List).Ref })
	if i < 0 {
		return nil
	}
	return &r.Fields[i]
}

type combinationCell struct {
	// Key names the choices, such as 3-7.
	Key    string
	Choice Row
	// Record is the one that has this combination already.
	Record Row
}
type combinationRow struct {
	Choice Row
	Cells  []combinationCell
}
type combinationBlock struct {
	Choice Row
	Rows   []combinationRow
}

// combinationGrid lays out the choices: the first list across, the second one
// down and a block for each choice of the third.
type combinationGrid struct {
	// Lists are the records behind the axes, such as Size and Color.
	Lists   []Row
	Columns []Row
	Blocks  []combinationBlock
	// Others belong to the record and have no place in the grid.
	Others        []Row
	Made, Missing int
	Free          bool
}

func (a *Engine) combinations(route string, id int) (*combinationGrid, error) {
	r, c := a.resource(route), a.config.Combinations[route]
	if r == nil || c.Creates == "" {
		return nil, fmt.Errorf("%s has no combinations", route)
	}
	of := a.state.find(route, id)
	if of == nil {
		return nil, missing
	}
	to, choices := a.resource(c.Creates), a.resource(c.Choices)
	if to == nil || choices == nil {
		return nil, forbidden
	}
	g := &combinationGrid{Lists: []Row{}, Columns: []Row{}, Blocks: []combinationBlock{}, Others: []Row{}, Free: a.mayWrite(c.Creates, true, a.policy == nil)}
	made, used := map[string]Row{}, map[int]bool{}
	var lists [][]Row
	active := func(Row) bool { return true }
	if c.Active != "" {
		active = a.inView(choices, c.Active)
	}
	var axes []CombinationAxis
	records := a.state.where(c.Creates, to.field(c.Link).Key, float64(id))
	for _, x := range c.Axes {
		if list := num(of[r.field(x.List).Key]); list > 0 {
			axes = append(axes, x)
			for _, y := range records {
				used[num(y[to.field(x.Field).Key])] = true
			}
		}
	}
	key := func(x Row) (string, bool) {
		ids, whole := make([]string, len(axes)), len(axes) > 0
		for i, axis := range axes {
			n := num(x[to.field(axis.Field).Key])
			ids[i], whole = strconv.Itoa(n), whole && n > 0
		}
		return strings.Join(ids, "-"), whole
	}
	for _, x := range axes {
		link := r.field(x.List)
		list := num(of[link.Key])
		if y := a.state.find(link.Ref, list); y != nil {
			g.Lists = append(g.Lists, a.context(*a.resource(link.Ref), y, 0))
		} else {
			g.Lists = append(g.Lists, Row{})
		}
		var on []Row
		for _, y := range orderBy(a.state.where(c.Choices, c.on(a, x).Key, float64(list)), "id") {
			// A choice that is not used any more keeps its place while a record has it.
			if used[num(y["id"])] || active(y) {
				on = append(on, y)
			}
		}
		if place := choices.fieldOrNil(choices.prefix() + "_position"); place != nil {
			on = orderBy(on, place.Key)
		}
		lists = append(lists, on)
	}
	for _, y := range records {
		if k, whole := key(y); whole && made[k] == nil {
			made[k] = y
		} else {
			g.Others = append(g.Others, a.context(*to, y, 0))
		}
	}
	if len(lists) == 0 {
		return g, nil
	}
	size := 1
	for _, l := range lists {
		size *= len(l)
	}
	if size > 2000 {
		return nil, fmt.Errorf("%d combinations are too many. Take some choices off the lists", size)
	}
	shown := func(x Row) Row {
		if x == nil {
			return nil
		}
		return a.context(*choices, x, 0)
	}
	for _, x := range lists[0] {
		g.Columns = append(g.Columns, shown(x))
	}
	// A list that is not there counts as one empty choice.
	level := func(i int) []Row {
		if i < len(lists) {
			return lists[i]
		}
		return []Row{nil}
	}
	for _, z := range level(2) {
		block := combinationBlock{Choice: shown(z)}
		for _, y := range level(1) {
			row := combinationRow{Choice: shown(y)}
			for _, x := range lists[0] {
				ids := []string{}
				for _, v := range []Row{x, y, z} {
					if v != nil {
						ids = append(ids, strconv.Itoa(num(v["id"])))
					}
				}
				cell := combinationCell{Key: strings.Join(ids, "-"), Choice: shown(x)}
				if there := made[cell.Key]; there != nil {
					cell.Record = a.context(*to, there, 0)
					g.Made++
				} else {
					g.Missing++
				}
				row.Cells = append(row.Cells, cell)
			}
			block.Rows = append(block.Rows, row)
		}
		g.Blocks = append(g.Blocks, block)
	}
	return g, nil
}

// combine makes the records for the named combinations, all of them or none.
func (a *Engine) combine(route string, id int, keys []string) (Row, error) {
	g, e := a.combinations(route, id)
	if e != nil {
		return nil, e
	}
	if !g.Free {
		return nil, forbidden
	}
	keys = slices.DeleteFunc(slices.Clone(keys), func(k string) bool { return k == "" })
	if len(keys) == 0 {
		return nil, fmt.Errorf("choose at least one combination")
	}
	if len(keys) > mostCombinations {
		return nil, fmt.Errorf("make at most %d at once", mostCombinations)
	}
	cells := map[string]combinationCell{}
	for _, b := range g.Blocks {
		for _, row := range b.Rows {
			for _, cell := range row.Cells {
				cells[cell.Key] = cell
			}
		}
	}
	c, of := a.config.Combinations[route], a.state.find(route, id)
	var axes []CombinationAxis
	for _, x := range c.Axes {
		if num(of[a.resource(route).field(x.List).Key]) > 0 {
			axes = append(axes, x)
		}
	}
	full := a.writer()
	r := *full.resource(c.Creates)
	s := full.state.clone()
	ids := []int{}
	for _, k := range keys {
		cell, ok := cells[k]
		if !ok {
			return nil, fmt.Errorf("unknown combination %s", k)
		}
		if cell.Record != nil {
			return nil, conflict
		}
		// The same one twice in a request is one record.
		delete(cells, k)
		cell.Record = Row{}
		cells[k] = cell
		in := Row{c.Link: float64(id)}
		for i, n := range strings.Split(k, "-") {
			in[axes[i].Field] = float64(parseID(n))
		}
		if a.policy != nil {
			if e = a.checkRoleInput(*a.resource(c.Creates), 0, in); e != nil {
				return nil, e
			}
		}
		x, e := full.applyDocument(&s, r, 0, in, true, "")
		if e != nil {
			return nil, e
		}
		for _, f := range r.Fields {
			if !f.check(x[f.Key]) {
				return nil, fmt.Errorf("%s is missing", f.Label)
			}
		}
		if a.policy != nil && a.state.scope.show(c.Creates, x) == nil {
			return nil, forbidden
		}
		ids = append(ids, num(x["id"]))
	}
	if e = a.main().commit(s); e != nil {
		return nil, e
	}
	return Row{"added": len(ids), "ids": ids}, nil
}

// combinationsHTTP serves /api/combinations/ROUTE/ID. A form sends make once
// for each combination, and keeps the page it came from.
func (a *Engine) combinationsHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	path, ok := strings.CutPrefix(r.URL.Path, "/api/combinations/")
	if !ok || !editor && a.policy == nil {
		return false
	}
	route, number, _ := strings.Cut(path, "/")
	id := parseID(number)
	if a.resource(route) == nil || a.config.Combinations[route].Creates == "" || id == 0 {
		http.NotFound(w, r)
		return true
	}
	switch r.Method {
	case "GET":
		g, e := a.combinations(route, id)
		result(w, g, e)
	case "POST":
		var in struct{ Make []string }
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			if json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in) != nil {
				http.Error(w, "Invalid JSON", 400)
				return true
			}
		} else if r.ParseForm() != nil {
			http.Error(w, "Invalid form", 400)
			return true
		} else {
			in.Make = r.PostForm["make"]
		}
		x, e := a.combine(route, id, in.Make)
		if e == nil && r.Header.Get("Accept") != "application/json" && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			http.Redirect(w, r, a.formReturn(r), 303)
			return true
		}
		result(w, x, e)
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(405)
	}
	return true
}
