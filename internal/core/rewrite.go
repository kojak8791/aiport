package core

import (
	"errors"
	"sort"
	"strings"
)

// PathStyle is the path syntax of an operating system.
type PathStyle string

const (
	// StyleWindows: drive letters, '\' separators, case-insensitive.
	StyleWindows PathStyle = "windows"
	// StyleUnix: '/' separators, case-sensitive matching.
	StyleUnix PathStyle = "unix"
)

// StyleForOS returns the path style of a GOOS value.
func StyleForOS(goos string) PathStyle {
	if goos == "windows" {
		return StyleWindows
	}
	return StyleUnix
}

// Mapping maps an absolute directory on the source machine to one on the
// destination machine.
type Mapping struct {
	From      string
	FromStyle PathStyle
	To        string
	ToStyle   PathStyle
}

// Rewriter rewrites absolute paths that live under a set of source
// directories, converting separators of the part that follows. Paths outside
// those directories are never touched.
type Rewriter struct {
	rules     []rule
	fromStyle PathStyle
	toStyle   PathStyle
}

type rule struct {
	from     string // source prefix as it appears in text
	fold     bool   // case-insensitive match
	to       string // replacement prefix
	fromSep  string // separator used in the remainder on the source side
	toSep    string // separator to use in the remainder on the destination side
	convert  bool   // whether the remainder needs separator conversion
	firstLow byte   // lower-cased first byte of from, for fast filtering
}

// NewRewriter builds a rewriter. All mappings must share the same source and
// destination styles.
func NewRewriter(maps ...Mapping) (*Rewriter, error) {
	rw := &Rewriter{}
	for _, m := range maps {
		if rw.fromStyle == "" {
			rw.fromStyle, rw.toStyle = m.FromStyle, m.ToStyle
		} else if rw.fromStyle != m.FromStyle || rw.toStyle != m.ToStyle {
			return nil, errors.New("rewriter: mixed path styles")
		}
		from := trimSep(m.From, m.FromStyle)
		to := trimSep(m.To, m.ToStyle)
		if isFSRoot(from, m.FromStyle) || isFSRoot(to, m.ToStyle) {
			return nil, errors.New("rewriter: refusing to map a filesystem root")
		}
		if from == to && m.FromStyle == m.ToStyle {
			continue
		}
		rw.rules = append(rw.rules, variants(from, m.FromStyle, to, m.ToStyle)...)
	}
	sort.SliceStable(rw.rules, func(i, j int) bool { return len(rw.rules[i].from) > len(rw.rules[j].from) })
	return rw, nil
}

// variants returns the spellings under which a source directory can appear:
// on Windows with '\', with '/', and with doubled backslashes (JSON embedded
// in a string).
func variants(from string, fs PathStyle, to string, ts PathStyle) []rule {
	if fs == StyleUnix {
		r := rule{from: from, to: toWithSep(to, ts, sepFor(ts)), fromSep: "/", toSep: sepFor(ts)}
		r.convert = r.fromSep != r.toSep
		return []rule{finish(r)}
	}
	var out []rule
	for _, sep := range []string{`\`, `/`, `\\`} {
		f := strings.ReplaceAll(strings.ReplaceAll(from, `/`, `\`), `\`, sep)
		toSep := "/"
		if ts == StyleWindows {
			toSep = sep // keep the same flavour on Windows
		}
		r := rule{from: f, fold: true, to: toWithSep(to, ts, toSep), fromSep: sep, toSep: toSep}
		r.convert = r.fromSep != r.toSep
		out = append(out, finish(r))
	}
	return out
}

func finish(r rule) rule {
	r.firstLow = lower(r.from[0])
	return r
}

func sepFor(s PathStyle) string {
	if s == StyleWindows {
		return `\`
	}
	return "/"
}

func toWithSep(p string, style PathStyle, sep string) string {
	if style == StyleWindows {
		return strings.ReplaceAll(strings.ReplaceAll(p, `/`, `\`), `\`, sep)
	}
	return p
}

func trimSep(p string, style PathStyle) string {
	if style == StyleWindows {
		return strings.TrimRight(p, `\/`)
	}
	if p == "/" {
		return p
	}
	return strings.TrimRight(p, "/")
}

func isFSRoot(p string, style PathStyle) bool {
	if style == StyleWindows {
		return len(p) <= 2 // "", "C", "C:"
	}
	return p == "" || p == "/"
}

// Active reports whether the rewriter changes anything at all.
func (rw *Rewriter) Active() bool { return rw != nil && len(rw.rules) > 0 }

// Rewrite rewrites every occurrence of a mapped path inside s.
func (rw *Rewriter) Rewrite(s string) (string, bool) {
	if !rw.Active() {
		return s, false
	}
	var b strings.Builder
	last := 0
	changed := false
	for i := 0; i < len(s); {
		r, ok := rw.matchAt(s, i)
		if !ok {
			i++
			continue
		}
		if !changed {
			b.Grow(len(s) + 32)
			changed = true
		}
		start := i
		if r.fold && r.toSep == "/" && strings.HasSuffix(s[:i], "file:///") {
			start-- // file:///C:/x becomes file:///home/x, not file:////home/x
		}
		b.WriteString(s[last:start])
		b.WriteString(r.to)
		j := i + len(r.from)
		k := j
		for k < len(s) && !isPathTerminator(s[k]) {
			k++
		}
		rest := s[j:k]
		if r.convert {
			rest = strings.ReplaceAll(rest, r.fromSep, r.toSep)
			if r.toSep == "/" && r.fromSep != `\\` {
				rest = strings.ReplaceAll(rest, `\`, "/")
			}
		}
		b.WriteString(rest)
		last, i = k, k
	}
	if !changed {
		return s, false
	}
	b.WriteString(s[last:])
	return b.String(), true
}

func (rw *Rewriter) matchAt(s string, i int) (rule, bool) {
	c := lower(s[i])
	for _, r := range rw.rules {
		if r.firstLow != c || len(s)-i < len(r.from) {
			continue
		}
		cand := s[i : i+len(r.from)]
		if r.fold {
			if !strings.EqualFold(cand, r.from) {
				continue
			}
		} else if cand != r.from {
			continue
		}
		if i > 0 {
			p := s[i-1]
			if isNameByte(p) {
				continue
			}
			if (p == '/' || p == '\\') && !isFileURLPrefix(s[:i]) {
				continue
			}
		}
		j := i + len(r.from)
		if j < len(s) && isNameByte(s[j]) {
			continue
		}
		return r, true
	}
	return rule{}, false
}

// RewriteRelative converts the separators of a path relative to the project
// root (used for file-history tracking keys). Absolute paths are ignored.
func (rw *Rewriter) RewriteRelative(s string) (string, bool) {
	if rw == nil || rw.fromStyle == rw.toStyle || s == "" || looksAbsolute(s) {
		return s, false
	}
	var out string
	if rw.toStyle == StyleUnix {
		out = strings.ReplaceAll(s, `\`, "/")
	} else {
		out = strings.ReplaceAll(s, "/", `\`)
	}
	return out, out != s
}

func looksAbsolute(s string) bool {
	if s[0] == '/' || s[0] == '\\' || s[0] == '~' {
		return true
	}
	return len(s) >= 2 && s[1] == ':'
}

// isNameByte reports bytes that can continue a file name: a match must not
// be followed or preceded by one of them ("proj" must not match "proj-old").
func isNameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
		c == '.' || c == '_' || c == '-' || c >= 0x80
}

// isPathTerminator reports bytes that end a path embedded in free text.
func isPathTerminator(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '"', '\'', '`', '<', '>', '|', '*', '?', ',', ';', '(', ')', '[', ']', '{', '}':
		return true
	}
	return c < 0x20
}

func lower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// rewriteLine rewrites a JSONL record. Strings that are absolute paths under
// a mapped directory are rewritten everywhere; relative paths are converted
// only in fields known to hold project-relative paths.
func (rw *Rewriter) rewriteLine(line []byte) ([]byte, bool) {
	return rewriteJSONStrings(line, func(s, key, parent string, isKey bool) (string, bool) {
		if ns, ok := rw.Rewrite(s); ok {
			return ns, true
		}
		if (isKey && parent == "trackedFileBackups") || (!isKey && key == "trackingPath") {
			return rw.RewriteRelative(s)
		}
		return s, false
	})
}

func isFileURLPrefix(s string) bool {
	return strings.HasSuffix(s, "file://") || strings.HasSuffix(s, "file:///")
}
