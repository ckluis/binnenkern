package binnenkern

import (
	"fmt"
	"slices"
	"strings"
)

// legalForms are words that companies add to their name, or leave out.
var legalForms = strings.Fields("inc incorporated llc ltd limited corp corporation co company plc gmbh ag kg bv nv sa sas sarl srl spa oy ab as pty the and")

// core is what stays of a name without case, punctuation and legal forms. An
// address of a person stays whole.
func core(s string) string {
	if strings.Contains(s, "@") {
		return strings.ToLower(strings.TrimSpace(s))
	}
	words := strings.Fields(normalize(strings.ReplaceAll(s, ".", "")))
	kept := slices.DeleteFunc(slices.Clone(words), func(w string) bool { return slices.Contains(legalForms, w) })
	if len(kept) == 0 {
		kept = words
	}
	return strings.Join(kept, "")
}

// alike lists visible records whose value is probably the same as the given
// one, such as the account "Northwind Inc." for the name "northwind".
func (v *view) alike(route, name string, value any) ([]Row, error) {
	r := v.a.resource(route)
	if r == nil {
		return nil, nil
	}
	f := r.field(name)
	if f == nil {
		return nil, nil
	}
	if f.Type != "string" {
		return nil, fmt.Errorf("%s is not a text", name)
	}
	text, _ := value.(string)
	want := core(text)
	if len(want) < 3 {
		return nil, nil
	}
	var out []Row
	for _, x := range v.a.state.all(route) {
		if s, ok := x[f.Key].(string); ok && core(s) == want {
			out = append(out, v.a.context(*r, x, 0))
		}
	}
	return out, nil
}
