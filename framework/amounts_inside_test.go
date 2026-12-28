package binnenkern

import (
	"fmt"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"
)

// What a file says is read as it is meant, or not at all.
func TestReadingNumbers(t *testing.T) {
	for _, c := range []struct {
		text, point string
		want        float64
		ok          bool
	}{
		{"1", ".", 1, true}, {"0", ".", 0, true}, {"-0", ".", 0, true}, {"1234.5", ".", 1234.5, true}, {"1,234.50", ".", 1234.5, true},
		{"1.234,50", ",", 1234.5, true}, {"1,234,567", ".", 1234567, true}, {".5", ".", .5, true}, {"5.", ".", 5, true}, {",5", ",", .5, true},
		{"-12.5", ".", -12.5, true}, {"12.5-", ".", -12.5, true}, {"\u221212.5", ".", -12.5, true}, {"+3", ".", 3, true}, {"(3.25)", ".", -3.25, true},
		{"(-3)", ".", 3, true}, {"3 DR", ".", -3, true}, {"3cr", ".", 3, true}, {"(3) ", ".", -3, true}, {"$ 1'000", ".", 1000, true}, {"1 000", ".", 1000, true},
		{"EUR 7", ".", 7, true}, {"7 USD", ".", 7, true}, {"-$7", ".", -7, true},
		{"12,34", ".", 0, false}, {"1234,567", ".", 1234567, true}, {"1,2345", ".", 0, false}, {"1.2.3", ".", 0, false}, {"1.234.5", ",", 0, false}, {"1,5.5", ",", 0, false},
		{"", ".", 0, false}, {"-", ".", 0, false}, {"x", ".", 0, false}, {"1x", ".", 0, false}, {"1e5", ".", 0, false}, {".", ".", 0, false}, {"--1", ".", 0, false},
	} {
		if n, ok := readNumber(c.text, c.point); ok != c.ok || n != c.want {
			t.Errorf("%q with %q: %v %v", c.text, c.point, n, ok)
		}
	}
	for _, c := range []struct {
		cells string
		point string
		sure  bool
	}{
		{"1|2", ".", true}, {"1.5", ".", true}, {"1,5", ",", true}, {"1,234", ".", false}, {"1.234", ".", false}, {"1,234.5", ".", true}, {"1.234,5", ",", true},
		{"1.234.567", ",", true}, {"1,234,567", ".", true}, {"1,234|7,25", ",", true}, {"1.234|7.25", ".", true}, {"1,2345", ",", true}, {"none|1,234", ".", false}, {".5", ".", true},
	} {
		if point, sure := decimalSign(strings.Split(c.cells, "|")); point != c.point || sure != c.sure {
			t.Errorf("%s: %q %v", c.cells, point, sure)
		}
	}
}

func TestReadingDays(t *testing.T) {
	for _, c := range []struct{ text, order, want string }{
		{"2026-03-04", "", "2026-03-04"}, {"2026/3/04", "dmy", "2026-03-04"}, {"03/04/2026", "mdy", "2026-03-04"}, {"03/04/2026", "dmy", "2026-04-03"}, {"3.4.26", "dmy", "2026-04-03"},
		{"2026-03-04T10:00:00Z", "", "2026-03-04"}, {"2026-03-04 10:00", "", "2026-03-04"}, {"20260304", "", "2026-03-04"}, {"4 Mar 2026", "", "2026-03-04"}, {"March 4, 2026", "", "2026-03-04"},
		{"01/01/1900", "dmy", "1900-01-01"}, {"29.02.2028", "dmy", "2028-02-29"},
		{"31/12/1899", "dmy", ""}, {"29.02.2026", "dmy", ""}, {"13/13/2026", "dmy", ""}, {"25/12/2026", "mdy", ""}, {"2026-03-0412", "", ""}, {"202-03-04", "", ""}, {"3/4/202", "dmy", ""},
		{"3/4/1", "dmy", ""}, {"", "", ""}, {"soon", "", ""}, {"2026-03-04" + strings.Repeat(" x", 20), "", ""},
	} {
		if got, ok := readDate(c.text, c.order); got != c.want || ok != (c.want != "") {
			t.Errorf("%q %s: %q %v", c.text, c.order, got, ok)
		}
	}
	for _, c := range []struct {
		cells, order string
		sure         bool
	}{
		{"03/04/2026|25/12/2026", "dmy", true}, {"03/04/2026|12/25/2026", "mdy", true}, {"03/04/2026", "", false}, {"04/04/2026", "", true}, {"2026-03-04", "", true}, {"12/12/2026|11/12/2026", "", false}, {"13/12/2026", "dmy", true}, {"12/13/2026", "mdy", true},
	} {
		if order, sure := dateOrder(strings.Split(c.cells, "|")); order != c.order || sure != c.sure {
			t.Errorf("%s: %q %v", c.cells, order, sure)
		}
	}
}

func TestReadingColumns(t *testing.T) {
	for _, c := range []struct {
		text, header string
		rows, line   int
	}{
		{"Day,Amount\n2026-01-01,1\n2026-01-02,2\n", "Day|Amount", 2, 2},
		// Amounts with a comma do not make it a file with commas.
		{"Day;Amount;Text\n2026-01-01;1,50;a\n2026-01-02;2,50;b\n", "Day|Amount|Text", 2, 2},
		{"Day\tAmount\n2026-01-01\t1,5\n", "Day|Amount", 1, 2},
		{"\ufeffDay|Amount\n2026-01-01|1\n", "Day|Amount", 1, 2},
		// The bank writes something above it.
		{"Statement\nAccount,12\n\nDay,Amount,Text\n2026-01-01,1,a\n2026-01-02,1,b\n", "Day|Amount|Text", 2, 5},
		{"Account,12\n,,\nDay,Amount,Text\n2026-01-01,1,a\n2026-01-02,1,b\n", "Day|Amount|Text", 2, 4},
		// There is no header, and nothing of the table gets lost.
		{"WIDGET-1,5\nWIDGET-2,none,shelf A\nWIDGET-3,8,shelf B\nWIDGET-4,9,shelf C\n", "Column 1|Column 2|Column 3", 4, 1},
		{"WIDGET-1,5\nWIDGET-2,none,shelf A\nWIDGET-3,8,shelf B\n1004,9,shelf C\n", "Column 1|Column 2|Column 3", 4, 1},
		{"2026-01-01,n/a,Rent\n2026-01-02,none,Fee\nPending,none,Card,x\n2026-01-03,5,Pay,x\n2026-01-04,5,Pay,x\n2026-01-05,5,Pay,x\n", "Column 1|Column 2|Column 3|Column 4", 6, 1},
		{"\"WIDGET\n1\",5\nWIDGET-2,none,shelf A\nWIDGET-3,8,shelf B\nWIDGET-4,9,shelf C\n", "Column 1|Column 2|Column 3", 4, 1},
		{"Ada,12345\nBob,Baker,Paris\nEve,Cook,Rome\n", "Column 1|Column 2|Column 3", 3, 1},
		{"2026-01-01,5,x\n2026-01-02,6,x\nPending,Card,,note\n2026-01-03,7,x,y\n2026-01-04,8,x,y\n2026-01-05,9,x,y\n", "Column 1|Column 2|Column 3|Column 4", 6, 1},
		{"2026-01-01,1\n2026-01-02,2\n", "Column 1|Column 2", 2, 1},
	} {
		header, rows, lines, e := readCSV(c.text)
		if e != nil || strings.Join(header, "|") != c.header || len(rows) != c.rows || len(lines) != c.rows || lines[0] != c.line {
			t.Errorf("%q: %q %q %v %v", c.text, header, rows, lines, e)
		}
	}
	for _, text := range []string{"", "one\ntwo\n", "a,b\x00\n1,2\n", "a,b\xff\n1,2\n"} {
		if _, _, _, e := readCSV(text); e == nil {
			t.Errorf("%q was read", text)
		}
	}
}

// Amounts are exact, and rounded once, half away from zero.
func TestExactAmounts(t *testing.T) {
	for _, c := range []struct {
		v    any
		want string
	}{{0.1, "1/10"}, {1.005, "201/200"}, {-2.5, "-5/2"}, {0.000001, "1/1000000"}, {0.0000001, "1/10000000"}, {123456789012.34, "6172839450617/50"}, {-1e9, "-1000000000/1"}, {1e9, "1000000000/1"}, {true, "1/1"}, {nil, "0/1"}, {false, "0/1"}} {
		if got := decimal(c.v).String(); got != c.want {
			t.Errorf("%v is %s", c.v, got)
		}
	}
	for _, c := range []struct {
		f    Field
		v    string
		want float64
	}{
		{Field{Type: "integer"}, "5/2", 3}, {Field{Type: "integer"}, "-5/2", -3}, {Field{Type: "integer"}, "249/100", 2},
		{Field{Type: "number", Unit: "USD"}, "1005/1000", 1.01}, {Field{Type: "number", Unit: "USD"}, "-1005/1000", -1.01}, {Field{Type: "number", Unit: "USD"}, "10049/10000", 1},
		{Field{Type: "number", Unit: "JPY"}, "3/2", 2}, {Field{Type: "number", Unit: "KWD"}, "12345/10000", 1.235}, {Field{Type: "number"}, "1/3", .333333}, {Field{Type: "number"}, "2/3", .666667},
		{Field{Type: "number", Unit: "USD"}, "7", 7},
	} {
		v, _ := new(big.Rat).SetString(c.v)
		if got := c.f.round(v); got != c.want {
			t.Errorf("%s of %s %s is %v", c.v, c.f.Type, c.f.Unit, got)
		}
	}
}

// Each sign of a calculation does what it says.
func TestCalculations(t *testing.T) {
	r := Resource{Route: "sheets", Table: "sheet_shx", Fields: []Field{{Name: "shx_id", Key: "id", Type: "integer"}, {Name: "shx_a", Key: "a", Type: "number"}, {Name: "shx_b", Key: "b", Type: "number"}, {Name: "shx_yes", Key: "yes", Type: "boolean"},
		{Name: "shx_from", Key: "from", Type: "date"}, {Name: "shx_to", Key: "to", Type: "date"}, {Name: "shx_kind", Key: "kind", Type: "string", Enum: []string{"One", "Two"}}, {Name: "shx_other", Key: "other", Type: "string", Enum: []string{"One", "Two"}},
		{Name: "shx_sum", Key: "sum", Type: "number", Label: "Sum"}}}
	sum := &r.Fields[len(r.Fields)-1]
	a := &Engine{model: []Resource{r}}
	for _, c := range []struct {
		formula string
		want    float64
	}{
		{"shx_a + shx_b", 9.5}, {"shx_a - shx_b", 4.5}, {"shx_a * shx_b", 17.5}, {"shx_a / shx_b", 2.8}, {"shx_a - shx_b - 1", 3.5}, {"shx_a - (shx_b - 1)", 5.5}, {"shx_a + shx_b * 2", 12}, {"(shx_a + shx_b) * 2", 19},
		{"min(shx_a, shx_b)", 2.5}, {"max(shx_a, shx_b)", 7}, {"min(shx_b, shx_a)", 2.5}, {"max(shx_b, shx_a)", 7}, {"up(shx_b)", 3}, {"up(shx_a)", 7}, {"ratio(shx_a, shx_b)", 2.8}, {"ratio(shx_a, 0)", 0},
		{"shx_yes * 3", 3}, {"given(shx_kind)", 1}, {"is(shx_kind, One)", 1}, {"is(shx_kind, Two)", 0}, {"same(shx_kind, shx_other)", 0},
		{"by(shx_from, shx_to)", 1}, {"by(shx_to, shx_from)", 0}, {"by(shx_from, shx_from)", 1}, {strings.Repeat("(", 20) + "1" + strings.Repeat(")", 20), 1},
	} {
		sum.Formula = c.formula
		x := Row{"id": 1.0, "a": 7.0, "b": 2.5, "yes": true, "from": "2026-01-31", "to": "2026-02-01", "kind": "One", "other": "Two"}
		if changed, e := a.calculate(&State{}, r, x); e != nil || x["sum"] != c.want || !changed {
			t.Errorf("%s: %v %v %v", c.formula, x["sum"], changed, e)
		}
		if changed, e := a.calculate(&State{}, r, x); e != nil || changed {
			t.Errorf("%s changes again: %v %v", c.formula, x["sum"], e)
		}
	}
	// What is not there counts for nothing, and is never in time.
	for formula, want := range map[string]float64{"shx_a + 1": 1, "given(shx_kind)": 0, "by(shx_from, shx_to)": 0, "by(shx_to, shx_from)": 0, "given(shx_a)": 0} {
		sum.Formula = formula
		x := Row{"id": 1.0, "to": "2026-02-01"}
		if _, e := a.calculate(&State{}, r, x); e != nil || x["sum"] != want {
			t.Errorf("%s of nothing: %v %v", formula, x["sum"], e)
		}
	}
	for _, src := range []string{"", "shx_a +", "+ shx_a", "shx_a shx_b", "(shx_a", "shx_a)", "min(shx_a)", "min(shx_a, shx_b", "up()", "sum(1)", "sum(shx_a", "given(shx_a, x)", "is(shx_a)", "is(shx_a, )", "same(shx_a, 1 2)", "by(shx_from)", "1.2.3", strings.Repeat("9", 21), "shx_a % 2",
		strings.Repeat("(", 21) + "1" + strings.Repeat(")", 21), strings.Repeat("up(", 21) + "1" + strings.Repeat(")", 21), strings.Repeat("min(1,", 21) + "1" + strings.Repeat(")", 21)} {
		if _, e := parseFormula(src); e == nil {
			t.Errorf("%q is a calculation", src)
		}
	}
}

// Limits hold at the limit itself.
func TestLimitsOfAmounts(t *testing.T) {
	at := func(n float64) *float64 { return &n }
	for _, c := range []struct {
		f    Field
		good []float64
		bad  []float64
	}{
		{Field{Type: "number", Unit: "USD"}, []float64{0, .01, 1000}, []float64{-.01, .001}},
		{Field{Type: "number", Unit: "USD", Signed: true}, []float64{0, -5.25, 5.25}, []float64{-.001}},
		{Field{Type: "integer", Minimum: at(2), Maximum: at(5)}, []float64{2, 3, 5}, []float64{1, 6, 2.5}},
		{Field{Type: "number", Minimum: at(-1.5), Maximum: at(0)}, []float64{-1.5, 0, -1}, []float64{-1.6, .1}},
	} {
		for _, n := range c.good {
			if e := c.f.bounds(n); e != nil {
				t.Error(n, e)
			}
		}
		for _, n := range c.bad {
			if c.f.bounds(n) == nil {
				t.Error(n, "is accepted by", fmt.Sprintf("%+v", c.f))
			}
		}
	}
	// A total below its minimum waits for the other lines, unless nothing can
	// still make up for it.
	least := Field{Type: "number", Minimum: at(10)}
	if got := []bool{least.settles(5), least.settles(0), least.settles(-1), (Field{Type: "number", Minimum: at(0)}).settles(5), (Field{Type: "number"}).settles(5), (Field{Finally: true}).settles(-1)}; !slices.Equal(got, []bool{true, true, false, false, false, true}) {
		t.Error(got)
	}
}

// Each unit of a promotion is used once, and the amount that a promotion asks
// for is in the money of the books.
func TestSharingOutPromotions(t *testing.T) {
	number := func(names ...string) (out []Field) {
		for _, name := range names {
			out = append(out, Field{Name: name, Key: name[4:], Type: "number"})
		}
		return
	}
	deals := Resource{Route: "deals", Table: "deal_dea", Fields: number("dea_id", "dea_buy", "dea_get", "dea_off", "dea_amount", "dea_thing", "dea_gift")}
	lines := &Resource{Route: "lines", Table: "line_lin", Fields: number("lin_thing")}
	a := &Engine{model: []Resource{deals, *lines}, config: Config{Promotions: &Promotions{Resource: "deals", Buy: "dea_buy", Get: "dea_get", Percent: "dea_off", Amount: "dea_amount"}}}
	l := PromotionLines{Covers: map[string]string{"dea_thing": "lin_thing"}, Gets: map[string]string{"dea_gift": "lin_thing"}}
	// A line is its thing, units, price and what one unit of its money is worth.
	basket := func(rows ...[4]float64) (out []*goods) {
		for _, x := range rows {
			out = append(out, &goods{row: Row{"thing": x[0]}, units: x[1], left: x[1], price: x[2], worth: x[3], off: new(big.Rat)})
		}
		return
	}
	deal := func(id, buy, get, off, amount float64, more ...float64) Row {
		x := Row{"id": id, "buy": buy, "get": get, "off": off, "amount": amount}
		for i, key := range []string{"thing", "gift"}[:len(more)] {
			if more[i] > 0 {
				x[key] = more[i]
			}
		}
		return x
	}
	for _, c := range []struct {
		about string
		deals []Row
		lines []*goods
		// The percentages times units that each line gets, and the units left.
		off, left []float64
	}{
		{"two of three lines", []Row{deal(1, 2, 1, 100, 0)}, basket([4]float64{1, 1, 30, 1}, [4]float64{1, 1, 10, 1}, [4]float64{1, 1, 20, 1}), []float64{0, 100, 0}, []float64{0, 0, 0}},
		{"cheapest in the books", []Row{deal(1, 1, 1, 100, 0)}, basket([4]float64{1, 1, 10, 3}, [4]float64{1, 1, 20, 1}), []float64{0, 100}, []float64{0, 0}},
		{"too few", []Row{deal(1, 2, 1, 100, 0)}, basket([4]float64{1, 2, 10, 1}), []float64{0}, []float64{2}},
		{"twice, and one is left", []Row{deal(1, 2, 1, 100, 0)}, basket([4]float64{1, 7, 10, 1}), []float64{200}, []float64{1}},
		{"over two lines", []Row{deal(1, 2, 1, 100, 0)}, basket([4]float64{1, 1, 10, 1}, [4]float64{1, 5, 20, 1}), []float64{100, 100}, []float64{0, 0}},
		{"exactly the amount", []Row{deal(1, 0, 0, 10, 100)}, basket([4]float64{1, 5, 10, 2}), []float64{50}, []float64{0}},
		{"not the amount", []Row{deal(1, 0, 0, 10, 100.01)}, basket([4]float64{1, 5, 10, 2}), []float64{0}, []float64{5}},
		{"exactly the number", []Row{deal(1, 5, 0, 10, 0)}, basket([4]float64{1, 3, 10, 1}, [4]float64{1, 2, 10, 1}), []float64{30, 20}, []float64{0, 0}},
		{"no discount", []Row{deal(1, 0, 0, 0, 0)}, basket([4]float64{1, 5, 10, 1}), []float64{0}, []float64{5}},
		{"another thing", []Row{deal(1, 0, 0, 10, 0, 2)}, basket([4]float64{1, 5, 10, 1}, [4]float64{2, 1, 10, 1}), []float64{0, 10}, []float64{5, 0}},
		{"a gift for each two", []Row{deal(1, 2, 1, 100, 0, 1, 2)}, basket([4]float64{1, 5, 10, 1}, [4]float64{2, 3, 7, 1}), []float64{0, 200}, []float64{1, 1}},
		{"fewer gifts than there could be", []Row{deal(1, 1, 1, 100, 0, 1, 2)}, basket([4]float64{1, 5, 10, 1}, [4]float64{2, 2, 7, 1}), []float64{0, 200}, []float64{3, 0}},
		{"all of the other thing", []Row{deal(1, 1, 0, 50, 0, 1, 2)}, basket([4]float64{1, 1, 10, 1}, [4]float64{2, 4, 7, 1}), []float64{0, 200}, []float64{0, 0}},
		// The better one goes first, and what it leaves is for the next.
		{"one after the other", []Row{deal(1, 0, 0, 10, 0), deal(2, 1, 1, 100, 0)}, basket([4]float64{1, 3, 10, 1}), []float64{110}, []float64{0}},
	} {
		a.deal(l, c.deals, lines, c.lines)
		for i, g := range c.lines {
			if off, _ := g.off.Float64(); off != c.off[i] || g.left != c.left[i] {
				t.Errorf("%s: line %d has %v off and %v left, wanted %v and %v", c.about, i+1, off, g.left, c.off[i], c.left[i])
			}
		}
	}
	// The discount of a line has as few decimals as give the exact amount.
	for _, c := range []struct {
		units, off, quantity, price string
		places                      int
		want                        float64
	}{
		{"3", "100", "3", "10", 2, 33.33}, {"7", "200", "7", "10", 2, 28.57}, {"7000", "233300", "7000", "10", 2, 33.32857}, {"2", "300", "2", "10", 2, 100}, {"4", "100", "4", "10", 2, 25}, {"3", "100", "3", "10", 0, 33.33},
	} {
		n := func(s string) *big.Rat { r, _ := new(big.Rat).SetString(s); return r }
		units, _ := n(c.units).Float64()
		g := &goods{units: units, off: n(c.off)}
		if got := g.percent(c.places, n(c.quantity), n(c.price)); got != c.want {
			t.Errorf("%s of %s: %v, wanted %v", c.off, c.units, got, c.want)
		}
	}
}

// The days of a round add up what was done, in records and in points.
func TestDaysOfARound(t *testing.T) {
	field := func(name, kind string) Field { return Field{Name: name, Key: name[4:], Type: kind} }
	rounds := Resource{Route: "cycles", Table: "cycle_cyc", Fields: []Field{field("cyc_id", "integer"), field("cyc_from", "date"), field("cyc_until", "date"), field("cyc_closed", "boolean")}}
	work := Resource{Route: "jobs", Table: "job_job", Fields: []Field{field("job_id", "integer"), field("job_cycle", "integer"), field("job_done", "boolean"), field("job_stage", "string"), field("job_ended", "date"), field("job_points", "number")}}
	now := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	a := &Engine{model: []Resource{rounds, work}, opt: Options{Now: func() time.Time { return now }}, config: Config{
		Rounds: map[string]Rounds{"cycles": {From: "cyc_from", Until: "cyc_until", Closed: "cyc_closed", Work: "jobs", Link: "job_cycle", Points: "job_points"}},
		Stages: map[string]Stages{"jobs": {Stage: "job_stage", Done: "job_done", Ended: "job_ended", Finished: []string{"Done", "Dropped"}, Active: []string{"Doing"}}},
	}}
	job := func(id int, stage, ended string, points any) Row {
		x := Row{"id": float64(id), "cycle": 1.0, "stage": stage, "done": stage == "Done" || stage == "Dropped", "points": points}
		if ended != "" {
			x["ended"] = ended
		}
		return x
	}
	a.state = State{Rows: map[string][]Row{"cycles": {{"id": 1.0, "from": "2026-03-02", "until": "2026-03-08"}}, "jobs": {
		job(1, "Done", "2026-02-27", 1.5), job(2, "Done", "2026-02-28", 2.0), job(3, "Done", "2026-03-02", 3.0), job(4, "Done", "2026-03-02", 4.0), job(5, "Done", "2026-03-04", 5.0),
		job(6, "Doing", "", 6.0), job(7, "Doing", "", nil), job(8, "To do", "", 7.0), job(9, "Dropped", "2026-03-03", 90.0)}}}
	x, e := (&view{a: a}).round("cycles", 1.0)
	if e != nil {
		t.Fatal(e)
	}
	got := fmt.Sprint(x["state"], x["count"], x["points"], x["done"], x["donePoints"], x["active"], x["activePoints"], x["blank"], x["left"])
	if want := fmt.Sprint("now", 8, 28.5, 5, 15.5, 2, 6.0, 1, 5); got != want {
		t.Errorf("%s, wanted %s", got, want)
	}
	var days []string
	for _, day := range x["days"].([]Row) {
		days = append(days, fmt.Sprint(day["day"], " ", day["done"], " ", day["donePoints"], " ", day["passed"], " ", day["rest"]))
	}
	want := []string{"2026-03-02 4 10.5 true false", "2026-03-03 4 10.5 true false", "2026-03-04 5 15.5 true false", "2026-03-05 5 15.5 false false", "2026-03-06 5 15.5 false false", "2026-03-07 5 15.5 false true", "2026-03-08 5 15.5 false true"}
	if !slices.Equal(days, want) {
		t.Errorf("%q", days)
	}
	for day, want := range map[string]string{"2026-03-01": "ahead", "2026-03-02": "now", "2026-03-08": "now", "2026-03-09": "over"} {
		now, _ = time.Parse(time.DateOnly, day)
		if x, _ := (&view{a: a}).round("cycles", 1.0); x["state"] != want {
			t.Errorf("on %s it is %v", day, x["state"])
		}
	}
}

// A statement lists its documents by day, then by list and number, and the
// balance beside each one is what the party owed after it.
func TestRunningBalance(t *testing.T) {
	field := func(name, kind, ref string) Field { return Field{Name: name, Key: name[4:], Type: kind, Ref: ref} }
	parties := Resource{Route: "parties", Table: "party_par", Fields: []Field{field("par_id", "integer", ""), field("par_name", "string", "")}}
	bills := Resource{Route: "bills", Table: "bill_bil", Fields: []Field{field("bil_id", "integer", ""), field("bil_name", "string", ""), field("bil_party", "integer", "parties"), field("bil_day", "date", ""), field("bil_total", "number", ""), field("bil_fee", "number", "")}}
	receipts := Resource{Route: "receipts", Table: "receipt_rec", Fields: []Field{field("rec_id", "integer", ""), field("rec_name", "string", ""), field("rec_party", "integer", "parties"), field("rec_day", "date", ""), field("rec_total", "number", "")}}
	a := &Engine{model: []Resource{parties, bills, receipts}, config: Config{Statements: map[string]Statement{"account": {Party: "parties", Entries: []StatementEntry{
		{Resource: "bills", Party: []string{"bil_party"}, Date: "bil_day", Amount: "bil_total", Label: "Bill"},
		{Resource: "receipts", Party: []string{"rec_party"}, Date: "rec_day", Amount: "rec_total", Less: true, Label: "Receipt"},
		{Resource: "bills", Party: []string{"bil_party"}, Date: "bil_day", Amount: "bil_fee", Label: "Fee"},
	}}}}}
	bill := func(id, party float64, day any, total, fee float64) Row {
		return Row{"id": id, "name": "B", "party": party, "day": day, "total": total, "fee": fee}
	}
	receipt := func(id float64, day string, total float64) Row {
		return Row{"id": id, "name": "R", "party": 1.0, "day": day, "total": total}
	}
	a.state = State{Rows: map[string][]Row{"parties": {{"id": 1.0, "name": "Ann"}, {"id": 2.0, "name": "Bo"}},
		"bills":    {bill(4, 1, "2026-03-02", 40.4, 0), bill(2, 1, "2026-03-02", 20.2, 1.5), bill(1, 1, "2026-02-10", 10.1, 0), bill(3, 1, nil, 5, 0), bill(5, 2, "2026-03-02", 900, 0), bill(6, 1, "2026-03-09", -7, 0)},
		"receipts": {receipt(1, "2026-03-02", 30), receipt(2, "2026-02-28", 12), receipt(3, "2026-03-05", 25)}}}
	show := func(period string, newest int) string {
		t.Helper()
		x, e := a.statement("account", 1, period, true, newest)
		if e != nil {
			t.Fatal(e)
		}
		early := x["earlier"].(Row)
		out := fmt.Sprint(x["opening"], " +", x["plus"], " -", x["less"], " =", x["closing"], " of ", x["count"], ", earlier ", early["count"], " ", early["balance"])
		for _, row := range x["rows"].([]Row) {
			out += fmt.Sprint("; ", row["date"], " ", row["label"], " ", row["id"], " +", row["plus"], " -", row["less"], " =", row["balance"])
		}
		return out
	}
	const march = "; 2026-03-02 Bill 2 +20.2 -0 =23.3; 2026-03-02 Fee 2 +1.5 -0 =24.8; 2026-03-02 Bill 4 +40.4 -0 =65.2; 2026-03-02 Receipt 1 +0 -30 =35.2"
	const later = "; 2026-03-05 Receipt 3 +0 -25 =10.2; 2026-03-09 Bill 6 +-7 -0 =3.2"
	for _, x := range []struct {
		period string
		newest int
		want   string
	}{
		{"", 0, "5 +72.2 -74 =3.2 of 8, earlier 0 5; 2026-02-10 Bill 1 +10.1 -0 =15.1; 2026-02-28 Receipt 2 +0 -12 =3.1" + march + later},
		{"2026-03", 0, "3.1 +62.1 -62 =3.2 of 6, earlier 0 3.1" + march + later},
		{"2026-02", 0, "5 +10.1 -12 =3.1 of 2, earlier 0 5; 2026-02-10 Bill 1 +10.1 -0 =15.1; 2026-02-28 Receipt 2 +0 -12 =3.1"},
		// As many as there are, one fewer, and a day that is cut in two.
		{"2026-03", 6, "3.1 +62.1 -62 =3.2 of 6, earlier 0 3.1" + march + later},
		{"2026-03", 2, "3.1 +62.1 -62 =3.2 of 6, earlier 4 35.2" + later},
		{"2026-03", 3, "3.1 +62.1 -62 =3.2 of 6, earlier 3 65.2; 2026-03-02 Receipt 1 +0 -30 =35.2" + later},
		{"2026-03-02..2026-03-05", 1, "3.1 +62.1 -55 =10.2 of 5, earlier 4 35.2; 2026-03-05 Receipt 3 +0 -25 =10.2"},
	} {
		if got := show(x.period, x.newest); got != x.want {
			t.Errorf("%q, %d:\n got %s\nwant %s", x.period, x.newest, got, x.want)
		}
	}
}

func TestDaysOfTheWeek(t *testing.T) {
	for i, name := range []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "saturday"} {
		if got := weekdayOf(name); got != i {
			t.Errorf("%s is day %d", name, got)
		}
	}
	if got := weekdayOf("Someday"); got != -1 {
		t.Error(got)
	}
}

// Lines that are full leave the rest to the others, by their own weights.
func TestPortionWithAMost(t *testing.T) {
	for _, x := range []struct{ amount, weights, most, want string }{
		{"100", "1 1 2", "10 100 100", "10 30 60"},
		{"-100", "1 1 2", "10 100 100", "-10 -30 -60"},
		{"100", "1 1 2", "10 20 100", "10 20 70"},
		{"100", "1 1 2", "10 20 30", "10 20 30"},
		{"10", "1 1 1", "2 9 9", "2 4 4"},
		{"0.05", "1 1 1", "0.01 1 1", "0.01 0.02 0.02"},
	} {
		list := func(text string) (out []*big.Rat) {
			for _, n := range strings.Fields(text) {
				r, _ := new(big.Rat).SetString(n)
				out = append(out, r)
			}
			return
		}
		got := portion(list(x.amount)[0], list(x.weights), list(x.most), 2)
		for i, want := range list(x.want) {
			if got[i].Cmp(want) != 0 {
				t.Errorf("%v: %v", x, got)
				break
			}
		}
	}
}
