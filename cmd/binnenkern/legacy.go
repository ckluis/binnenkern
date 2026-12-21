package main

import (
	"fmt"
	bk "github.com/ckluis/binnenkern/framework"
	"math"
)

// Compatibility for previously published Fieldwork catalogs. New projects
// declare the rate on the action, and embedded hosts can register their own.
func sampleOperations() map[string]bk.Operation {
	return map[string]bk.Operation{"discount15": func(row, input bk.Row) (bk.Row, error) {
		if n, ok := row["opp_amount"].(float64); ok && len(row) == 1 && n >= 0 {
			return bk.Row{"opp_amount": math.Round(n*85) / 100}, nil
		}
		return nil, fmt.Errorf("expected a deal amount")
	}}
}
