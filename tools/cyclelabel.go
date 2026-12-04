package tools

import (
	"fmt"
	"strings"
)

// cycleLabel is a cycle length as "1h", "30m" or "1h 30m" (seconds below a minute: "45s").
func cycleLabel(sec int) string {
	h, m, s := sec/3600, sec%3600/60, sec%60
	var parts []string
	if h > 0 {
		parts = append(parts, fmt.Sprintf("%dh", h))
	}
	if m > 0 {
		parts = append(parts, fmt.Sprintf("%dm", m))
	}
	if s > 0 || len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("%ds", s))
	}
	return strings.Join(parts, " ")
}
