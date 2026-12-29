package main

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// zoneHere names the time zone of this computer, such as America/Chicago. A
// company that did not choose one works in it. It is empty when the computer
// does not say, and then a day begins in UTC.
func zoneHere() string { return zoneOf(os.Getenv("TZ"), "/etc/localtime", "/etc/timezone") }

func zoneOf(asked, link, file string) string {
	known := func(name string) string {
		if _, e := time.LoadLocation(name); e != nil || name == "Local" {
			return ""
		}
		return name
	}
	if asked = strings.TrimPrefix(asked, ":"); asked != "" {
		return known(asked)
	}
	if to, e := filepath.EvalSymlinks(link); e == nil {
		if _, name, ok := strings.Cut(filepath.ToSlash(to), "/zoneinfo/"); ok && known(name) != "" {
			return name
		}
	}
	// The link itself can say more than where it ends.
	if to, e := os.Readlink(link); e == nil {
		if _, name, ok := strings.Cut(filepath.ToSlash(to), "zoneinfo/"); ok && known(name) != "" {
			return name
		}
	}
	raw, _ := os.ReadFile(file)
	return known(strings.TrimSpace(string(raw)))
}
