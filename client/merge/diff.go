package merge

import (
	"fmt"
	"strings"
)

// Diff renders zero-context unified hunks using the bounded merge algorithm.
func Diff(oldName, newName, before, after string) string {
	if before == after {
		return ""
	}
	lines := func(body string) []string {
		rows := splitLines(body)
		if len(rows) > 0 && rows[len(rows)-1] == "" {
			rows = rows[:len(rows)-1]
		}
		return rows
	}
	old, current := lines(before), lines(after)
	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s\n", oldName, newName)
	write := func(prefix byte, rows []string) {
		for _, row := range rows {
			out.WriteByte(prefix)
			out.WriteString(row)
			if !strings.HasSuffix(row, "\n") {
				out.WriteString("\n\\ No newline at end of file\n")
			}
		}
	}
	start := func(lo, hi int) int {
		if lo == hi {
			return lo
		}
		return lo + 1
	}
	for _, h := range editHunks(old, current) {
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", start(h.baseLo, h.baseHi), h.baseHi-h.baseLo, start(h.sideLo, h.sideHi), h.sideHi-h.sideLo)
		write('-', old[h.baseLo:h.baseHi])
		write('+', current[h.sideLo:h.sideHi])
	}
	return out.String()
}
