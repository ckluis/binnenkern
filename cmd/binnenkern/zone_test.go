package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestZoneOfThisComputer(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	if e := os.WriteFile(at("timezone"), []byte("Asia/Tokyo\n"), 0600); e != nil {
		t.Fatal(e)
	}
	for name, to := range map[string]string{"new york": "/var/db/timezone/zoneinfo/America/New_York", "nowhere": "/usr/share/zoneinfo/Nowhere/Land"} {
		if e := os.Symlink(to, at(name)); e != nil {
			t.Skip(e)
		}
	}
	for _, x := range [][4]string{
		{"", "new york", "timezone", "America/New_York"}, {":Europe/Paris", "new york", "timezone", "Europe/Paris"}, {"/usr/share/zoneinfo/Europe/Amsterdam", "new york", "timezone", "Europe/Amsterdam"}, {":" + at("new york"), "new york", "timezone", "America/New_York"}, {"UTC", "new york", "timezone", "UTC"},
		{"Local", "new york", "timezone", ""}, {"EST5EDT4", "new york", "timezone", ""}, {"", "nowhere", "timezone", "Asia/Tokyo"}, {"", "nowhere", "nothing", ""}, {"", "none", "nothing", ""},
	} {
		if got := zoneOf(x[0], at(x[1]), at(x[2])); got != x[3] {
			t.Errorf("%v: %q", x, got)
		}
	}
}
