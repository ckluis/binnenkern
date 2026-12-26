package binnenkern

import "os"

// Small pages show a mistake at their edges with the few records of a test.
func init() {
	if os.Getenv("BK_KEEP") == "0" {
		pageRows = 3
	}
}
