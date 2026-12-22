package binnenkern

import (
	"math/big"
	"math/rand"
	"strconv"
	"testing"
)

// The short way to an exact amount has to give what the text of the number says.
func TestDecimalIsWhatTheNumberSays(t *testing.T) {
	check := func(n float64) {
		want, _ := new(big.Rat).SetString(strconv.FormatFloat(n, 'f', -1, 64))
		if got := decimal(n); got.Cmp(want) != 0 {
			t.Fatalf("%v became %v, want %v", n, got, want)
		}
	}
	for _, n := range []float64{0, 1, -1, 0.1, 0.07, 1.005, 0.000001, 0.0000001, 999999999.99, 1e9, 123456789.123456, 1e15, 0.1 + 0.2, 1.0 / 3} {
		check(n)
		check(-n)
	}
	r := rand.New(rand.NewSource(7))
	for range 200000 {
		check(float64(r.Int63n(1e11)-5e10) / 100)
		check(float64(r.Int63n(2e15)-1e15) / 1e6)
		check(r.NormFloat64() * 1000)
	}
}
