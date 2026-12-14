package pricing

import (
	"fmt"
	"strings"
)

// USD formats a dollar amount for reason strings shown in the UI:
// $950, $20.8k, $1.25M (same style as the web's compact amounts).
func USD(v float64) string {
	trim := func(s string) string {
		if strings.Contains(s, ".") {
			s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		}
		return s
	}
	sign := ""
	if v < 0 {
		sign, v = "-", -v
	}
	switch {
	case v >= 1e9:
		return sign + "$" + trim(fmt.Sprintf("%.2f", v/1e9)) + "B"
	case v >= 1e6:
		return sign + "$" + trim(fmt.Sprintf("%.2f", v/1e6)) + "M"
	case v >= 1e3:
		return sign + "$" + trim(fmt.Sprintf("%.1f", v/1e3)) + "k"
	default:
		return sign + "$" + fmt.Sprintf("%.0f", v)
	}
}
