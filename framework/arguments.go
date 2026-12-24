package binnenkern

import (
	"fmt"
	"math"
	"slices"
	"unicode/utf8"
)

// Check the vocabulary emitted by schema before resolving any record.
// Domain constraints are also enforced by Field.check at the mutation boundary.
func validateArguments(spec, in Row) error {
	props, _ := spec["properties"].(Row)
	present := func(s Row) bool {
		keys, _ := s["required"].([]string)
		for _, key := range keys {
			if _, ok := in[key]; !ok {
				return false
			}
		}
		return true
	}
	if !present(spec) {
		return fmt.Errorf("required fields: %v", spec["required"])
	}
	if choices, ok := spec["anyOf"].([]Row); ok && !slices.ContainsFunc(choices, present) {
		return fmt.Errorf("provide one of %v", choices)
	}
	for name, value := range in {
		rule, ok := props[name].(Row)
		if !ok {
			return fmt.Errorf("unknown argument %s", name)
		}
		typ, _ := rule["type"].(string)
		if types, ok := rule["type"].([]string); ok {
			if value == nil && slices.Contains(types, "null") {
				continue
			}
			typ = types[0]
		}
		valid := false
		switch typ {
		case "integer", "number":
			n, ok := value.(float64)
			valid = ok && (typ != "integer" || math.Trunc(n) == n && math.Abs(n) <= 9007199254740991)
			if m, ok := rule["minimum"].(int); ok {
				valid = valid && n >= float64(m)
			}
			if m, ok := rule["maximum"].(int); ok {
				valid = valid && n <= float64(m)
			}
			if c, ok := rule["const"].(int); ok {
				valid = valid && n == float64(c)
			}
		case "string":
			s, ok := value.(string)
			valid = ok
			if min, ok := rule["minLength"].(int); ok {
				valid = valid && utf8.RuneCountInString(s) >= min
			}
			if max, ok := rule["maxLength"].(int); ok {
				valid = valid && utf8.RuneCountInString(s) <= max
			}
			if allowed, ok := rule["enum"].([]string); ok {
				valid = valid && slices.Contains(allowed, s)
			}
		case "boolean":
			_, valid = value.(bool)
		case "array":
			list, ok := value.([]any)
			item, _ := rule["items"].(Row)
			valid = ok
			if min, ok := rule["minItems"].(int); ok {
				valid = valid && len(list) >= min
			}
			if max, ok := rule["maxItems"].(int); ok {
				valid = valid && len(list) <= max
			}
			if item["type"] == "string" {
				valid = valid && !slices.ContainsFunc(list, func(v any) bool { _, ok := v.(string); return !ok })
				break
			}
			if item["type"] == "integer" {
				min, _ := item["minimum"].(int)
				valid = valid && !slices.ContainsFunc(list, func(v any) bool { n, ok := v.(float64); return !ok || math.Trunc(n) != n || n < float64(min) })
				break
			}
			for i, v := range list {
				entry, ok := v.(map[string]any)
				if !ok {
					valid = false
					break
				}
				if err := validateArguments(item, entry); err != nil {
					return fmt.Errorf("%s line %d: %w", name, i+1, err)
				}
			}
		case "object":
			_, valid = value.(map[string]any)
			if !valid {
				_, valid = value.(Row)
			}
		}
		if !valid {
			return fmt.Errorf("invalid %s: expected %s within the declared constraints", name, typ)
		}
	}
	return nil
}
