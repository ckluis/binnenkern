package binnenkern

import (
	"fmt"
	"html/template"
	"strings"
)

// barcode draws a text as a Code 128 bar code, which every hand scanner and
// phone reads. It covers printable ASCII. Anything else has no bar code.
func barcode(text string) template.HTML {
	if text == "" || len(text) > 80 {
		return ""
	}
	codes, sum := []int{104}, 104
	for i, r := range []byte(text) {
		if r < 32 || r > 126 {
			return ""
		}
		codes = append(codes, int(r)-32)
		sum += (i + 1) * (int(r) - 32)
	}
	codes = append(codes, sum%103, 106)
	var bars strings.Builder
	x := 10
	for _, c := range codes {
		for i, w := range code128[c] {
			if n := int(w - '0'); i%2 == 0 {
				fmt.Fprintf(&bars, "M%d 0h%dv40h-%dz", x, n, n)
				x += n
			} else {
				x += n
			}
		}
	}
	return template.HTML(fmt.Sprintf(`<svg class="barcode" viewBox="0 0 %d 40" preserveAspectRatio="none" role="img" aria-label="%s"><path d="%s"/></svg>`, x+10, template.HTMLEscapeString("Bar code "+text), bars.String()))
}

// The widths of bars and gaps for each symbol of Code 128.
var code128 = strings.Fields(`212222 222122 222221 121223 121322 131222 122213 122312 132212 221213 221312 231212 112232 122132 122231 113222 123122 123221 223211 221132 221231 213212 223112 312131 311222 321122 321221 312212 322112 322211
212123 212321 232121 111323 131123 131321 112313 132113 132311 211313 231113 231311 112133 112331 132131 113123 113321 133121 313121 211331 231131 213113 213311 213131 311123 311321 331121 312113 312311 332111
314111 221411 431111 111224 111422 121124 121421 141122 141221 112214 112412 122114 122411 142112 142211 241211 221114 413111 241112 134111 111242 121142 121241 114212 124112 124211 411212 421112 421211 212141
214121 412121 111143 111341 131141 114113 114311 411113 411311 113141 114131 311141 411131 211412 211214 211232 2331112`)
