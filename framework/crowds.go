package binnenkern

import (
	"iter"
	"maps"
)

// A save changes a few records, so it looks through all of those for each
// question. A change of the definitions can touch a million. A crowd finds the
// touched records of one list by a value, such as the lines of an order.
type crowd struct {
	// log holds the records in the order they were touched, some repeatedly.
	log []int
	top int
	by  map[string]*crowdBy
}
type crowdBy struct {
	at  int // how much of the log is in ids
	ids map[any][]int
}

// recent is how many records at the end of the log are looked at one by one.
// Whoever asked for a record to change it may not have done so yet.
const recent = 256

func (s *State) crowd(route string, id int) {
	if s.crowds == nil {
		return
	}
	c := s.crowds[route]
	if c == nil {
		c = &crowd{by: map[string]*crowdBy{}}
		s.crowds[route] = c
	}
	if n := len(c.log); n == 0 || c.log[n-1] != id {
		c.log = append(c.log, id)
	}
	c.top = max(c.top, id)
}

// among passes every touched record that has, or had, a value. It can pass
// others too, so the caller looks at the value again.
func (s State) among(route, key string, value any) iter.Seq[int] {
	c := s.crowds[route]
	if c == nil || len(c.log) <= 2*recent {
		return maps.Keys(s.touched[route])
	}
	b := c.by[key]
	if b == nil {
		b = &crowdBy{ids: map[any][]int{}}
		c.by[key] = b
	}
	for ; b.at < len(c.log)-recent; b.at++ {
		id := c.log[b.at]
		was, is := s.before(route, id)[key], s.find(route, id)[key]
		for i, v := range []any{was, is} {
			if ids := b.ids[v]; v != nil && (i == 0 || was != is) && (len(ids) == 0 || ids[len(ids)-1] != id) {
				b.ids[v] = append(ids, id)
			}
		}
	}
	return func(yield func(int) bool) {
		seen := map[int]bool{}
		for _, list := range [][]int{b.ids[value], c.log[b.at:]} {
			for _, id := range list {
				if !seen[id] {
					seen[id] = true
					if !yield(id) {
						return
					}
				}
			}
		}
	}
}
