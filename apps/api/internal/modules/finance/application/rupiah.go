package application

import (
	"strconv"
	"strings"
)

// rupiah writes an amount the way the screens do ("Rp 1.250.000"), for
// sentences that are shown to people as they are.
func rupiah(v int64) string {
	digits, sign := strconv.FormatInt(v, 10), ""
	if v < 0 {
		digits, sign = digits[1:], "-"
	}
	var b strings.Builder
	for i, d := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(d)
	}
	return sign + "Rp " + b.String()
}
