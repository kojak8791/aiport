package main

import (
	"fmt"
	"strings"
	"time"
)

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func size(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(b)/(1<<10))
	}
	return fmt.Sprintf("%d B", b)
}

// tokens formats a token count compactly: 950, 12.3k, 4.5M.
func tokens(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1fB", float64(n)/1e9)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	}
	return fmt.Sprint(n)
}

func when(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Local().Format("2 Jan 2006 15:04")
}

// shortModel drops the vendor prefix: claude-opus-5-5 → opus-5-5.
func shortModel(m string) string { return strings.TrimPrefix(m, "claude-") }

func shortModels(ms []string) string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = shortModel(m)
	}
	return strings.Join(out, ", ")
}

// safeFileName turns a project name into a file name.
func safeFileName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == ':' || r < ' ' {
			return '-'
		}
		return r
	}, s)
	if s == "" {
		return "project"
	}
	return s
}
