package binnenkern

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// A page mirrors by itself for a language that runs from right to left, as long
// as its styles speak of the start and the end of a line and not of left and
// right. These are the styles that do not.
var (
	styleSided   = regexp.MustCompile(`^(?:margin|padding|scroll-margin|scroll-padding|border)-(left|right)(?:-(?:width|color|style))?$|^border-(?:top|bottom)-(left|right)-radius$|^(left|right)$`)
	styleFour    = regexp.MustCompile(`^(?:margin|padding|inset|scroll-margin|scroll-padding|border-width|border-color|border-style)$`)
	styleOwnSide = regexp.MustCompile(`\[dir\b|:dir\(|^@page|either-side`)
)

// sidedStyles lists the declarations of a stylesheet that stay on one side. A
// rule for one direction is free to, and so is one with the word either-side in a
// comment in front of it. What is the same on the left and on the right mirrors.
func sidedStyles(css string) []string {
	type block struct {
		name   string
		free   bool
		order  []string
		values map[string]string
	}
	var out []string
	open := []*block{{values: map[string]string{}}}
	var text strings.Builder
	note, inside := "", 0
	declare := func() {
		b := open[len(open)-1]
		name, value, found := strings.Cut(strings.TrimSpace(text.String()), ":")
		text.Reset()
		if !found || b.name == "" {
			return
		}
		name = strings.ToLower(strings.TrimSpace(name))
		if _, twice := b.values[name]; !twice {
			b.order = append(b.order, name)
		}
		b.values[name] = strings.ToLower(strings.Join(strings.Fields(strings.ReplaceAll(value, "!important", "")), " "))
	}
	closes := func() {
		b := open[len(open)-1]
		if len(open) > 1 {
			open = open[:len(open)-1]
		}
		if b.free {
			return
		}
		moved := strings.Contains(b.values["transform"], "translatex(-50%)") || strings.Contains(b.values["transform"], "translate(-50%") || strings.Contains(b.values["transform"], "translate3d(-50%") || strings.HasPrefix(b.values["translate"], "-50%")
		for _, name := range b.order {
			value, wrong := b.values[name], false
			switch {
			case styleSided.MatchString(name):
				other := strings.Replace(name, "left", "\x00", 1)
				if other == name {
					other = strings.Replace(name, "right", "left", 1)
				} else {
					other = strings.Replace(other, "\x00", "right", 1)
				}
				same, both := b.values[other]
				wrong = (!both || same != value) && !(moved && b.values["left"] == "50%" && (name == "left" || value == "auto"))
			case styleFour.MatchString(name):
				parts := styleParts(value)
				// A turned corner is an arrow, and that one points down.
				turned := strings.HasPrefix(name, "border-") && strings.Contains(b.values["transform"]+b.values["rotate"], "rotate(")
				wrong = len(parts) == 4 && parts[1] != parts[3] && !turned
			case name == "border-radius" && !strings.Contains(value, "/"):
				parts := styleParts(value)
				wrong = len(parts) == 4 && (parts[0] != parts[1] || parts[2] != parts[3]) || len(parts) == 3 || len(parts) == 2 && parts[0] != parts[1]
			case name == "text-align" || name == "text-align-last":
				wrong = value == "left" || value == "right" || value == "start" || value == "end"
			case name == "float" || name == "clear":
				wrong = value == "left" || value == "right"
			}
			if wrong {
				out = append(out, b.name+" { "+name+": "+value+" }")
			}
		}
	}
	for i := 0; i < len(css); i++ {
		switch c := css[i]; {
		case inside == 0 && strings.HasPrefix(css[i:], "/*"):
			end := strings.Index(css[i+2:], "*/")
			if end < 0 {
				return out
			}
			if strings.TrimSpace(text.String()) == "" {
				note += css[i : i+2+end]
			}
			i += end + 3
		case (c == '"' || c == '\'') && !(inside > 0 && !strings.HasSuffix(text.String(), "(")):
			text.WriteByte(c)
			for i++; i < len(css) && css[i] != c && css[i] != '\n'; i++ {
				if css[i] == '\\' {
					i++
				}
			}
			text.WriteByte(c)
		case c == '(':
			inside++
			text.WriteByte(c)
		case c == ')':
			inside = max(0, inside-1)
			text.WriteByte(c)
		case inside > 0:
			text.WriteByte(c)
		case c == ';':
			declare()
			note = ""
		case c == '{':
			name := strings.Join(strings.Fields(text.String()), " ")
			text.Reset()
			open = append(open, &block{name: name, free: open[len(open)-1].free || styleOwnSide.MatchString(name) || strings.Contains(note, "either-side"), values: map[string]string{}})
			note = ""
		case c == '}':
			declare()
			closes()
			note = ""
		default:
			text.WriteByte(c)
		}
	}
	for len(open) > 1 {
		declare()
		closes()
	}
	return out
}

// styleParts splits a value at its spaces, but not inside calc(1px + 2px).
func styleParts(value string) []string {
	depth := 0
	return strings.FieldsFunc(value, func(r rune) bool {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		}
		return r == ' ' && depth == 0
	})
}

// StyleChecks tells which styles of the application would not mirror. It has
// something to say only when a region runs from right to left.
func (a *Engine) StyleChecks() []CheckResult {
	mirrors := false
	for _, r := range a.config.Regions {
		mirrors = mirrors || r.Direction == "rtl"
	}
	if !mirrors {
		return nil
	}
	var out []CheckResult
	filepath.WalkDir(filepath.Join(a.opt.Dir, "public"), func(name string, d fs.DirEntry, e error) error {
		if e != nil || d.IsDir() || filepath.Ext(name) != ".css" {
			return nil
		}
		short, _ := filepath.Rel(a.opt.Dir, name)
		raw, e := os.ReadFile(name)
		one := CheckResult{Name: filepath.ToSlash(short) + " from right to left", Pass: e == nil, Actual: "mirrors"}
		if e != nil {
			one.Actual = e.Error()
		} else if found := sidedStyles(string(raw)); len(found) > 0 {
			one.Pass, one.Actual = false, "write start and end instead of left and right: "+strings.Join(found[:min(len(found), 5)], "  ")
		}
		out = append(out, one)
		return nil
	})
	return out
}
