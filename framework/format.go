package binnenkern

import (
	"encoding/json"
	"fmt"
)

// FormatVersion is the newest format of definitions that this version reads. A
// change that an older application or client would trip over needs a new one,
// see docs/STABILITY.md.
const FormatVersion = 1

// readableFormat tells whether this version knows a format. Definitions that do not
// say which one they are in are in the first.
func readableFormat(n int) error {
	if n < 0 {
		return fmt.Errorf("Format is a number from 1 to %d", FormatVersion)
	}
	if n > FormatVersion {
		return fmt.Errorf("these definitions are in format %d, and this version of Binnenkern reads up to format %d. Update Binnenkern first", n, FormatVersion)
	}
	return nil
}

// checkFormat looks at the format before anything else is read. A newer one can
// hold words that this version does not know, and the first of those would be a
// confusing thing to complain about.
func checkFormat(data []byte, out any) error {
	switch out.(type) {
	case *Config, *Package, *Snapshot:
		return CheckFormat(data)
	}
	return nil
}

// CheckFormat tells whether this version reads the format that the text of
// definitions says it is in.
func CheckFormat(data []byte) error {
	var said struct {
		Format int
		Config struct{ Format int } `json:"config"`
	}
	if json.Unmarshal(data, &said) != nil {
		return nil // whoever reads the whole text says what is wrong with it
	}
	if e := readableFormat(said.Format); e != nil {
		return e
	}
	// An export has the number with the rest of the configuration.
	return readableFormat(said.Config.Format)
}

// retired tells whether a steward announced that a definition will go.
func (a *Engine) retired(key string) bool { return a.config.Stewards[key].Status == "deprecated" }

// markRetired says so in the description of an operation or a field.
func (a *Engine) markRetired(key string, x Row) {
	if a.retired(key) {
		x["deprecated"] = true
	}
}

func (a *Engine) markRetiredFields(props Row) {
	for name, x := range props {
		if x, ok := x.(Row); ok {
			a.markRetired("field:"+name, x)
		}
	}
}
