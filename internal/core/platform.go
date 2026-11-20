package core

import "runtime"

// caseInsensitiveFS reports whether the default filesystem of the current OS
// is usually case-insensitive (Windows NTFS, macOS APFS).
func caseInsensitiveFS() bool {
	return runtime.GOOS == "windows" || runtime.GOOS == "darwin"
}
