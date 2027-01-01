package binnenkern

import "testing"

func TestPeopleOfACallFitTheirField(t *testing.T) {
	for _, x := range []struct {
		users []int
		limit int
		want  string
	}{{[]int{1, 20, 300}, 0, "1,20,300"}, {[]int{1, 20, 300}, 8, "1,20,300"}, {[]int{1, 20, 300}, 7, "1,20"}, {[]int{1, 20, 300}, 1, "1"}, {[]int{20}, 1, ""}, {nil, 5, ""}} {
		if got := fitting(x.users, x.limit); got != x.want {
			t.Errorf("%v in %d: %q", x.users, x.limit, got)
		}
	}
}
