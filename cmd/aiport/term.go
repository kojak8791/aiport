package main

import (
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

// style is an ANSI SGR sequence ("" = no styling).
type style string

const (
	sReset   style = "\x1b[0m"
	sBold    style = "\x1b[1m"
	sDim     style = "\x1b[2m"
	sRed     style = "\x1b[31m"
	sGreen   style = "\x1b[32m"
	sYellow  style = "\x1b[33m"
	sBlue    style = "\x1b[34m"
	sMagenta style = "\x1b[35m"
	sCyan    style = "\x1b[36m"
	sGray    style = "\x1b[90m"
	sBCyan   style = "\x1b[1;36m"
	sBWhite  style = "\x1b[1;97m"
)

// painter applies styles only when colors are enabled.
type painter struct{ on bool }

func (p painter) s(st style, text string) string {
	if !p.on || st == "" || text == "" {
		return text
	}
	return string(st) + text + string(sReset)
}

// isTerminal reports whether w is an interactive terminal. On Windows it also
// enables ANSI escape processing for the console.
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	return enableVT(f)
}

// colorWanted decides whether to use colors on w.
func colorWanted(w io.Writer, noColor bool) bool {
	if noColor || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	if f := os.Getenv("FORCE_COLOR"); f != "" && f != "0" {
		isTerminal(w) // still enable VT processing on Windows consoles
		return true
	}
	return isTerminal(w)
}

// animWanted decides whether to play animations on w.
func animWanted(w io.Writer, noAnim bool) bool {
	if noAnim || os.Getenv("AIPORT_NO_ANIM") != "" || os.Getenv("CI") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	return isTerminal(w)
}

// visibleLen is the display width of s, ignoring ANSI escape sequences.
// Every rune counts as one column, which is right for the text aiport prints.
func visibleLen(s string) int {
	n := 0
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			j := strings.IndexByte(s[i:], 'm')
			if j < 0 {
				break
			}
			i += j + 1
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
		n++
	}
	return n
}

// table renders aligned columns, with colors that do not break alignment.
type table struct {
	right map[int]bool // right-aligned columns
	rows  [][]string
}

func (t *table) add(cells ...string) { t.rows = append(t.rows, cells) }

func (t *table) write(w io.Writer, indent string) {
	var widths []int
	for _, r := range t.rows {
		for i, c := range r {
			if i >= len(widths) {
				widths = append(widths, 0)
			}
			if l := visibleLen(c); l > widths[i] {
				widths[i] = l
			}
		}
	}
	var b strings.Builder
	for _, r := range t.rows {
		b.WriteString(indent)
		for i, c := range r {
			pad := widths[i] - visibleLen(c)
			last := i == len(r)-1
			if t.right[i] {
				b.WriteString(strings.Repeat(" ", pad))
				b.WriteString(c)
			} else {
				b.WriteString(c)
				if !last {
					b.WriteString(strings.Repeat(" ", pad))
				}
			}
			if !last {
				b.WriteString("  ")
			}
		}
		b.WriteString("\n")
	}
	io.WriteString(w, b.String())
}
