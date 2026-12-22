package binnenkern

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"sync"
	"testing"
)

// BK_KEEP sets how many records of a list stay in memory, so that every test
// with a database can also run with its lists in PostgreSQL. BK_SCANS prints
// who reads a whole list.
func TestMain(m *testing.M) {
	if n, e := strconv.Atoi(os.Getenv("BK_KEEP")); e == nil {
		keepRows = n
	}
	seen, mu := map[string]int{}, sync.Mutex{}
	if os.Getenv("BK_SCANS") != "" {
		watchScans = func(route, who string) { mu.Lock(); seen[who]++; mu.Unlock() }
	}
	code := m.Run()
	var lines []string
	for who, n := range seen {
		lines = append(lines, fmt.Sprintf("%6d %s", n, who))
	}
	slices.Sort(lines)
	for _, line := range lines {
		fmt.Println(line)
	}
	os.Exit(code)
}
