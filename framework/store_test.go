package binnenkern

import (
	"fmt"
	"math/rand"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func storeFixture(t *testing.T, dir string) *Engine {
	t.Helper()
	a, e := Open(Options{Dir: dir})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(a.Close)
	return a
}

// Every commit must leave the same state and indexes as a fresh load of the
// same records, and must never change a record of an earlier state.
func TestStoreMatchesRebuild(t *testing.T) {
	for _, dir := range []string{"testdata/books", "../apps/fieldwork", "../apps/dispatch"} {
		t.Run(filepath.Base(dir), func(t *testing.T) { rebuild(t, storeFixture(t, dir)) })
	}
}
func rebuild(t *testing.T, a *Engine) {
	r := rand.New(rand.NewSource(7))
	fill := func() {
		for i := range a.model {
			m := &a.model[i]
			for j := range m.Fields {
				if f := &m.Fields[j]; f.Ref != "" || f.Unique {
					a.state.index.ids(m.Route, f.Key, nil)
				}
			}
		}
		a.known()
	}
	fill()
	committed := 0
	for step := range 300 {
		held := a.state
		image := encode(held)
		before := a.state.Revision
		route := a.model[r.Intn(len(a.model))].Route
		m := a.resource(route)
		s := a.state.clone()
		rows := s.all(route)
		if len(rows) == 0 {
			continue
		}
		x := rows[r.Intn(len(rows))]
		id := num(x["id"])
		var e error
		if a.isLine(route) && r.Intn(2) == 0 {
			s.remove(route, id)
			e = a.carry(&s, *m, x, nil)
		} else {
			y := s.edit(route, id)
			old := rows[r.Intn(len(rows))]
			for i := range m.Fields {
				f := &m.Fields[i]
				if !f.Managed && f.Key != "id" && f.Formula == "" && r.Intn(3) == 0 {
					y[f.Key] = old[f.Key]
				}
			}
			y["version"] = float64(num(y["version"]) + 1)
			e = a.carry(&s, *m, x, y)
		}
		if e == nil {
			// A partial check must agree with a full one.
			full := s
			full.touched = nil
			partial, whole := a.validate(s), a.validate(full)
			if (partial == nil) != (whole == nil) {
				t.Fatalf("step %d on %s #%d: partial %v, full %v", step, route, id, partial, whole)
			}
			if partial == nil {
				if e = a.commit(s); e != nil {
					t.Fatal(e)
				}
				committed++
			}
		}
		if string(encode(held)) != string(image) || held.Revision != before {
			t.Fatalf("step %d changed a committed record of %s", step, route)
		}
		fresh := a.state
		fresh.Rows = map[string][]Row{}
		for k, v := range a.state.Rows {
			fresh.Rows[k] = slices.Clone(v)
		}
		fresh.ready()
		for c, m := range a.state.index.keys {
			fresh.index.ids(c.route, c.key, nil)
			if want := fresh.index.keys[c]; !reflect.DeepEqual(m, want) {
				t.Fatalf("step %d: index %v holds %v, want %v", step, c, m, want)
			}
		}
		for k, list := range a.state.index.sums {
			for id, v := range list {
				k.id = id
				if want := fresh.index.sum(k, a.inView(a.resource(k.route), k.view)); v.Cmp(want) != 0 {
					t.Fatalf("step %d: sum %v is %v, want %v", step, k, v, want)
				}
			}
		}
		if want := a.secrets(&fresh); !reflect.DeepEqual(a.known(), want) {
			t.Fatalf("step %d: private words differ", step)
		}
	}
	if committed < 30 {
		t.Fatalf("only %d of the random changes were valid", committed)
	}
	if len(a.config.Lines) > 0 && len(a.state.index.sums) == 0 {
		t.Fatal("no totals were kept")
	}
}

func TestVocabulary(t *testing.T) {
	w := &vocabulary{}
	for _, v := range []string{"Ann Lee", "ann lee", "Ann Lee Jones", "Éva Szabó", "Kay", "abc", "xy.z", "日本"} {
		w.add(v, 1)
	}
	for _, c := range [][2]string{
		{"call ANN LEE now", "call [redacted] now"},
		{"Ann Lee Jones and Ann Lee", "[redacted] and [redacted]"},
		{"éVA SZABÓ, Kay", "[redacted], Kay"},
		{"ANN \u212Aay xy.z xyaz", "ANN \u212Aay [redacted] xyaz"},
		{"to 日本 and 日", "to [redacted] and 日"},
		{"", ""},
		{"nothing private", "nothing private"},
	} {
		if got := w.redact(c[0]); got != c[1] {
			t.Errorf("%q became %q, want %q", c[0], got, c[1])
		}
	}
	w.add("Ann Lee", -1)
	if w.redact("Ann Lee") != "[redacted]" {
		t.Error("a value one record still holds was forgotten")
	}
	w.add("Ann Lee", -1)
	if w.redact("Ann Lee") != "Ann Lee" {
		t.Error("a value no record holds is still private")
	}
	for i := range 2000 {
		w.add(fmt.Sprintf("person %d", i), 1)
	}
	if got := w.redact("ask Person 1999 or person 7"); got != "ask [redacted] or [redacted]" {
		t.Error(got)
	}
	if n := strings.Count(w.redact(strings.Repeat("person 12 ", 50)), "[redacted]"); n != 50 {
		t.Error(n)
	}
}
