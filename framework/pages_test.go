package binnenkern

import "os"

// Small pages show a mistake at their edges with the few records of a test.
func init() {
	if os.Getenv("BK_KEEP") == "0" {
		pageRows, storeRows, partMeanwhile = 3, 4, 3
	}
}

// AsideStep has a test told about every step of a change that rewrites records.
func AsideStep(f func(what string)) { asideStep = f }
