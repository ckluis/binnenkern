package binnenkern

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// weekOfTeam lists the stretches of a team in a week, in a view.
func (a *Engine) weekOfTeam(s *State, r *Resource, k stretchKeys, group int, start, view string) []Row {
	first, _ := dated(start)
	last := dayText(first.AddDate(0, 0, 6))
	in := a.inView(r, view)
	return orderBy(slices.DeleteFunc(slices.Clone(s.where(r.Route, r.field(k.Roster.Team).Key, float64(group))), func(x Row) bool {
		on := argString(x, k.day)
		return on < start || on > last || !in(x)
	}), k.start)
}

// copyWeek plans the weeks after one the same way, as drafts. Who is away, has
// other work or left the team is not planned, so that somebody else can be.
func (a *Engine) copyWeek(route string, group int, start string, weeks int) (Row, error) {
	full := a.writer()
	r := full.resource(route)
	k, _ := full.stretchOf(r)
	first, _ := dated(start)
	s := full.state.clone()
	made, free, there := 0, 0, 0
	list := full.weekOfTeam(&s, r, k, group, start, k.Open)
	if len(list) == 0 {
		return nil, fmt.Errorf("nothing is planned in the week of %s", readableDay(start))
	}
	for n := 1; n <= weeks; n++ {
		target := full.weekOfTeam(&s, r, k, group, dayText(first.AddDate(0, 0, 7*n)), k.Open)
		for _, x := range list {
			day, _ := dated(x[k.day])
			on := dayText(day.AddDate(0, 0, 7*n))
			same := slices.IndexFunc(target, func(y Row) bool {
				return y[k.day] == on && y[k.from] == x[k.from] && y[k.to] == x[k.to] && (y[k.person] == x[k.person] || y[k.person] == nil)
			})
			if same >= 0 {
				target = slices.Delete(target, same, same+1)
				there++
				continue
			}
			in, y := Row{}, Row{}
			for _, f := range r.Fields {
				if f.Derived || f.Managed || f.Formula != "" || f.Key == "id" || f.Key == "version" || f.protected() || x[f.Key] == nil || full.stateful(route, f.Name) {
					continue
				}
				in[f.Name], y[f.Key] = x[f.Key], x[f.Key]
			}
			in[k.Day], y[k.day] = on, on
			if e := full.countHours(&s, *r, Row{}, y); e != nil {
				return nil, e
			}
			if full.clash(&s, *r, k, y) != nil || full.lacksProof(&s, *r, y) != "" {
				delete(in, k.Person)
				free++
			}
			if _, e := full.applyDocument(&s, *r, 0, in, true, ""); e != nil {
				return nil, fmt.Errorf("%s: %w", readableDay(on), e)
			}
			made++
		}
	}
	if made > 0 {
		if e := a.main().commit(s); e != nil {
			return nil, e
		}
	}
	return Row{"made": made, "free": free, "there": there}, nil
}

// stateful tells whether a lifecycle decides about a field.
func (a *Engine) stateful(route, name string) bool {
	return a.config.Lifecycles[name].Resource == route
}

// publishWeek shows the drafts of a week to the team, all of them or none.
func (a *Engine) publishWeek(route string, group int, start string) (Row, error) {
	full := a.writer()
	r := full.resource(route)
	k, _ := full.stretchOf(r)
	s := full.state.clone()
	list := full.weekOfTeam(&s, r, k, group, start, k.Roster.Draft)
	if len(list) == 0 {
		return nil, errors.New("there is nothing to publish in this week")
	}
	for _, x := range list {
		if e := a.thenRun(&s, *r, num(x["id"]), k.Roster.Publish); e != nil {
			return nil, fmt.Errorf("%s: %w", readableDay(argString(x, k.day)), e)
		}
	}
	if e := a.main().commit(s); e != nil {
		return nil, e
	}
	return Row{"published": len(list)}, nil
}

func (a *Engine) saveRoster(route string, form url.Values) (Row, error) {
	group := parseID(form.Get("team"))
	home, _ := a.circleOf(route)
	if group < 1 || a.state.find(home, group) == nil {
		return nil, missing
	}
	if !a.plansFor(route, group) {
		return nil, refused{forbidden, a.config.Keepers[route].Explanation}
	}
	if _, ok := dated(form.Get("start")); !ok {
		return nil, errors.New("choose a week")
	}
	start := weekOf(form.Get("start"))
	switch form.Get("do") {
	case "copy":
		weeks := max(1, parseID(form.Get("weeks")))
		if weeks > mostCopies {
			return nil, fmt.Errorf("copy a week to %d weeks at most", mostCopies)
		}
		return a.copyWeek(route, group, start, weeks)
	case "publish":
		return a.publishWeek(route, group, start)
	}
	return nil, errors.New("choose copy or publish")
}

// rosterHTTP serves /api/roster/ROUTE.
func (a *Engine) rosterHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	route, ok := strings.CutPrefix(r.URL.Path, "/api/roster/")
	if !ok || !editor && a.policy == nil {
		return false
	}
	if a.resource(route) == nil || a.config.Stretches[route].Roster == nil {
		http.NotFound(w, r)
		return true
	}
	switch r.Method {
	case "GET":
		x, e := a.roster(route, r.URL.Query().Get("team"), r.URL.Query().Get("start"))
		result(w, x, e)
	case "POST":
		if r.ParseForm() != nil {
			http.Error(w, "Invalid form", 400)
			return true
		}
		x, e := a.saveRoster(route, r.PostForm)
		if e == nil && r.Header.Get("Accept") != "application/json" {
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
