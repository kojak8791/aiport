//go:build !windows

package main

import "os"

// enableVT reports whether f is a terminal; Unix terminals understand ANSI
// escapes natively.
func enableVT(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}
