package improve

import (
	"math"
	"strconv"
	"strings"
)

// Amount is a number as it is read, with its unit: what lies between two
// whole numbers keeps three digits.
func Amount(v float64, unit string) string {
	digits := 0
	if a := math.Abs(v); a < 1000 && a != math.Trunc(a) {
		digits = 2 - min(int(math.Floor(math.Log10(max(a, 1e-6)))), 2)
	}
	return strings.TrimSpace(strconv.FormatFloat(v, 'f', digits, 64) + " " + unit)
}
