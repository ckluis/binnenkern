package binnenkern

import (
	"fmt"
	"testing"
)

func TestOrderBy(t *testing.T) {
	entry := func(id float64, date string) Row {
		return Row{"jln_id": id, "links": Row{"jln_jrn_fk": Row{"jrn_date": date}}}
	}
	rows := []Row{entry(10, "2026-01-02"), entry(9, "2026-03-01"), entry(100, "2026-01-01")}
	for key, want := range map[string]string{"jln_id": "[9 10 100]", "jln_jrn_fk.jrn_date": "[100 10 9]"} {
		var got []any
		for _, x := range orderBy(rows, key) {
			got = append(got, x["jln_id"])
		}
		if fmt.Sprint(got) != want {
			t.Fatalf("%s: got %v, want %s", key, got, want)
		}
	}
}

func TestBrowserPatterns(t *testing.T) {
	for pattern, want := range map[string]string{
		"^[0-9]{4}-Q[1-4]$": "", `^[A-Z0-9\-]+$`: "", `[^a-z\/]`: "",
		"[A-Z0-9-]": "-", "[-a]": "-", "[a/b]": "/", "[a(]": "(",
	} {
		if got := browserClass(pattern); got != want {
			t.Fatalf("%s: got %q, want %q", pattern, got, want)
		}
	}
}
