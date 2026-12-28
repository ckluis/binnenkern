package binnenkern

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// A page mirrors by itself for a language that runs from right to left, as long
// as its styles speak of the start and the end of a line and not of left and
// right. These are the styles that do not.
var (
	styleComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	styleRule    = regexp.MustCompile(`([^{}]*)\{([^{}]*)\}`)
	styleSided   = regexp.MustCompile(`(?:^|[;\s])((?:margin|padding|scroll-margin|scroll-padding|border)-(?:left|right)(?:-(?:width|color|style))?|border-(?:top|bottom)-(?:left|right)-radius|left|right)\s*:\s*([^;]+)|(?:^|[;\s])((?:text-align|float|clear)\s*:\s*(?:left|right|start|end))\b`)
	styleOwnSide = regexp.MustCompile(`\[dir\b|:dir\(|@page|either-side`)
)

// sidedStyles lists the declarations of a stylesheet that stay on one side. A
// rule for one direction is free to, and so is one with the word either-side in a
// comment in front of it.
func sidedStyles(css string) []string {
	css = styleComment.ReplaceAllStringFunc(css, func(s string) string {
		if strings.Contains(s, "either-side") {
			return "either-side "
		}
		return ""
	})
	var out []string
	for _, rule := range styleRule.FindAllStringSubmatch(css, -1) {
		if styleOwnSide.MatchString(rule[1]) {
			continue
		}
		middle := strings.Contains(rule[2], "translateX(-50%)") || strings.Contains(rule[2], "translate(-50%")
		for _, m := range styleSided.FindAllStringSubmatch(rule[2], -1) {
			if m[1] == "left" && strings.TrimSpace(m[2]) == "50%" && middle {
				continue
			}
			out = append(out, strings.TrimSpace(rule[1])+" { "+strings.Trim(m[0], "; \n\t")+" }")
		}
	}
	return out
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
	files, _ := filepath.Glob(filepath.Join(a.opt.Dir, "public", "*.css"))
	slices.Sort(files)
	var out []CheckResult
	for _, name := range files {
		raw, e := os.ReadFile(name)
		one := CheckResult{Name: "public/" + filepath.Base(name) + " from right to left", Pass: e == nil, Actual: "mirrors"}
		if e != nil {
			one.Actual = e.Error()
		} else if found := sidedStyles(string(raw)); len(found) > 0 {
			one.Pass, one.Actual = false, "write start and end instead of left and right: "+strings.Join(found[:min(len(found), 5)], "  ")
		}
		out = append(out, one)
	}
	return out
}
