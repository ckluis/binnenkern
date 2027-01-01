package binnenkern

import (
	"net/url"
	"strings"
	"testing"
)

// A tile with a period of its own keeps it, and only a report over time has one.
func TestTilePeriods(t *testing.T) {
	for _, x := range []struct {
		tile          BoardTile
		query, period string
		want          string
	}{
		{BoardTile{}, "on=a&dated=d&period=month&compare=yes", "", "compare=yes&dated=d&on=a&period=month"},
		{BoardTile{}, "on=a&dated=d&period=month", "year", "dated=d&on=a&period=year"},
		{BoardTile{Period: "week"}, "on=a&dated=d&period=month", "year", "dated=d&on=a&period=week"},
		{BoardTile{Period: always}, "on=a&dated=d&period=month&compare=yes", "year", "dated=d&on=a"},
		{BoardTile{}, "on=a&dated=d&period=month&compare=yes", always, "dated=d&on=a"},
		{BoardTile{Period: "week", Chart: "pie"}, "on=a", "year", "chart=pie&on=a"},
		{BoardTile{Chart: "pie"}, "on=a&chart=bar", "", "chart=pie&on=a"},
	} {
		q, _ := url.ParseQuery(x.query)
		if x.tile.over(q, x.period); q.Encode() != x.want {
			t.Errorf("%+v: %s", x, q.Encode())
		}
	}
	q := url.Values{"chart": {"bar"}}
	if got := otherList("sales", q).Encode(); got != "chart=bar&on=sales" {
		t.Error(got)
	}
	if q.Set("on", "goods"); otherList("sales", q).Encode() != "on=sales" {
		t.Error("the chart belongs to the other list")
	}
}

func TestWhoSeesABoard(t *testing.T) {
	a := &Engine{config: Config{Policies: map[string]Policy{"agent": {Pages: []string{"board"}}, "chief": {Pages: []string{"board"}}, "clerk": {Pages: []string{"sales"}}},
		OwnReports: &OwnReports{Boards: &OwnBoards{Page: "board", Ready: map[string]ReadyBoard{"all": {}, "some": {Roles: []string{"agent"}}}}}}}
	for _, x := range []struct {
		id, shared, role string
		want             bool
	}{
		{"all", "", "agent", true}, {"all", "", "clerk", false}, {"all", "", "admin", true}, {"all", "", everyRole, true},
		{"some", "", "agent", true}, {"some", "", "chief", false}, {"some", "", "admin", true}, {"some", "", everyRole, false},
		{"1", "*", "agent", true}, {"1", "*", "clerk", false}, {"1", "*", everyRole, true}, {"1", "agent", "agent", true}, {"1", "agent", "chief", false}, {"1", "agent", everyRole, false}, {"1", "agent", "admin", true}, {"1", "", "admin", false}, {"1", "", "agent", false}, {"some", "*", "chief", false},
	} {
		if got := a.boardFor(keptReport{ID: x.id, Shared: x.shared}, x.role); got != x.want {
			t.Errorf("%+v", x)
		}
	}
}

func TestReadsARecordInWords(t *testing.T) {
	a := &Engine{config: Config{}, model: []Resource{{Route: "sales", Alias: "sal"}}}
	for text, want := range map[string]int{" sales/5 ": 5, "https://erp.example/app/sales/12?tab=x": 12, "/sales/7/": 7, "sales/x": 0, "sales/": 0, "/": 0, "%zz/5": 0} {
		if route, id := a.recordAt(text); id != want || want > 0 && route != "sales" {
			t.Errorf("%q is %s %d", text, route, id)
		}
	}
}

func TestTilesAlikeStayApart(t *testing.T) {
	text := &PageCard{Kind: "text", Text: "x"}
	tiles := []BoardTile{{Report: "1"}, {Card: text}, {Report: "1"}, {Query: "on=a"}, {Card: text}, {Report: "1"}, {Query: "on=a", Name: "b"}}
	for i, want := range []string{"1 3", "card:", "1 3", "here:", "card:", "1 3", "here:"} {
		if got := tileKey(tiles, i); !strings.HasPrefix(got, want) || strings.HasSuffix(got, " 2") != (i == 1 || i == 4) {
			t.Errorf("%d: %s", i, got)
		}
	}
	if markOf(tiles) == markOf(tiles[1:]) || markOf(tiles) != markOf(append([]BoardTile{}, tiles...)) {
		t.Error("the mark of a board does not follow its tiles")
	}
}
