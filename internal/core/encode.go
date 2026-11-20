package core

import "strings"

// EncodeProjectPath returns the folder name Claude Code uses under
// ~/.claude/projects for a project rooted at path: every character that is
// not an ASCII letter or digit becomes '-'. Claude Code works on UTF-16 code
// units, so characters outside the BMP become two dashes.
//
// The encoding is lossy: never try to decode it.
func EncodeProjectPath(path string) string {
	var b strings.Builder
	b.Grow(len(path))
	for _, r := range path {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r > 0xFFFF:
			b.WriteString("--")
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// maxEncodedLen is the length above which Claude Code is known to shorten
// folder names; aiport does not reproduce that scheme.
const maxEncodedLen = 200
