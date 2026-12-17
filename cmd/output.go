package cmd

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"
)

// isTTY returns true if stdout is a terminal (not piped).
func isTTY() bool {
	return term.IsTerminal(int(os.Stdout.Fd()))
}

// printTSV prints rows as tab-separated values (for piping to awk/cut/grep).
func printTSV(headers []string, rows [][]string) {
	w := bufio.NewWriter(os.Stdout)
	clean := strings.NewReplacer("\t", " ", "\r", " ", "\n", " ")
	fmt.Fprintln(w, strings.Join(headers, "\t"))
	for _, row := range rows {
		for i, col := range row {
			if i != 0 {
				w.WriteByte('\t')
			}
			w.WriteString(clean.Replace(col))
		}
		w.WriteByte('\n')
	}
	w.Flush()
}

// printJSON marshals v as indented JSON to stdout.
func printJSON(v interface{}) error {
	return emitJSON(v, false)
}

// truncRunes shortens s to n characters, ending in "…" when cut.
func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 1 {
		return string(r[:n])
	}
	return string(r[:n-1]) + "…"
}

// termWidth is the terminal's width in columns, or def when there's none.
func termWidth(def int) int {
	if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 20 {
		return w
	}
	return def
}
