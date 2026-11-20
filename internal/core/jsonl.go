package core

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// Warning is a non-fatal problem found while reading or writing data.
type Warning struct {
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
}

// forEachLine streams r line by line (without size limits), calling fn with
// each line stripped of its line terminator. eol is the stripped terminator
// ("\n", "\r\n" or "" for a final unterminated line).
func forEachLine(r io.Reader, fn func(n int, line []byte, eol string) error) error {
	br := bufio.NewReaderSize(r, 256*1024)
	n := 0
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			n++
			eol := ""
			if bytes.HasSuffix(line, []byte("\n")) {
				line = line[:len(line)-1]
				eol = "\n"
				if bytes.HasSuffix(line, []byte("\r")) {
					line = line[:len(line)-1]
					eol = "\r\n"
				}
			}
			if ferr := fn(n, line, eol); ferr != nil {
				return ferr
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// stringVisitor is called for every JSON string token. key is the member name
// the string belongs to (for values) and parent is the member name of the
// enclosing container. isKey reports whether the string is itself a member
// name. It returns the replacement and whether it changed.
type stringVisitor func(s, key, parent string, isKey bool) (string, bool)

// rewriteJSONStrings applies visit to every string token of a JSON document,
// leaving every other byte untouched: member order, numbers, whitespace and
// unknown fields are preserved exactly. line must be valid JSON.
func rewriteJSONStrings(line []byte, visit stringVisitor) ([]byte, bool) {
	var out []byte
	last := 0 // bytes of line already copied to out
	changed := false
	var stack []string
	curKey := ""
	n := len(line)
	for i := 0; i < n; {
		switch line[i] {
		case '"':
			end := scanJSONString(line, i)
			raw := line[i:end]
			isKey := nextNonSpace(line, end) == ':'
			s, ok := decodeJSONString(raw)
			if !ok {
				i = end
				continue
			}
			parent := ""
			if len(stack) > 0 {
				parent = stack[len(stack)-1]
			}
			key := curKey
			if isKey {
				key = ""
			}
			if ns, ch := visit(s, key, parent, isKey); ch {
				if out == nil {
					out = make([]byte, 0, n+64)
				}
				out = append(out, line[last:i]...)
				out = append(out, encodeJSONString(ns)...)
				last = end
				changed = true
				s = ns
			}
			if isKey {
				curKey = s
			}
			i = end
		case '{':
			stack = append(stack, curKey)
			curKey = ""
			i++
		case '[':
			stack = append(stack, curKey)
			i++
		case '}', ']':
			if len(stack) > 0 {
				curKey = stack[len(stack)-1]
				stack = stack[:len(stack)-1]
			}
			i++
		default:
			i++
		}
	}
	if !changed {
		return line, false
	}
	out = append(out, line[last:]...)
	return out, true
}

// scanJSONString returns the index just past the closing quote of the string
// starting at line[i] == '"'.
func scanJSONString(line []byte, i int) int {
	for j := i + 1; j < len(line); j++ {
		switch line[j] {
		case '\\':
			j++
		case '"':
			return j + 1
		}
	}
	return len(line)
}

func nextNonSpace(line []byte, i int) byte {
	for ; i < len(line); i++ {
		switch line[i] {
		case ' ', '\t', '\r', '\n':
		default:
			return line[i]
		}
	}
	return 0
}

func decodeJSONString(raw []byte) (string, bool) {
	if bytes.IndexByte(raw, '\\') < 0 {
		return string(raw[1 : len(raw)-1]), true
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

func encodeJSONString(s string) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return bytes.TrimRight(buf.Bytes(), "\n")
}
