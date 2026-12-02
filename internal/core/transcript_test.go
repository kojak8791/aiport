package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

const fixturePath = "../../testdata/windows-session.jsonl"

func readAll(t *testing.T, path string, opts TranscriptOptions) ([]TranscriptEntry, []Warning) {
	t.Helper()
	var got []TranscriptEntry
	warns, err := ReadTranscript(context.Background(), path, opts, func(e TranscriptEntry) error {
		got = append(got, e)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return got, warns
}

func TestReadTranscript(t *testing.T) {
	got, warns := readAll(t, fixturePath, TranscriptOptions{})
	if len(warns) != 1 || warns[0].Line != 6 {
		t.Errorf("warnings = %+v, want the malformed line 6", warns)
	}
	roles := ""
	for _, e := range got {
		roles += e.Role[:1]
	}
	// user, assistant (two lines merged), tool result, assistant, user.
	if roles != "uauau" {
		t.Fatalf("roles = %q, want uauau: %+v", roles, got)
	}

	u := got[0]
	if u.UUID != "u-1" || u.Timestamp == nil || len(u.Blocks) != 1 || u.Blocks[0].Type != "text" ||
		u.Blocks[0].Text != `Look at C:\Users\dev\work\demo\src\app\main.ts please` {
		t.Errorf("first user message = %+v", u)
	}

	a := got[1]
	if a.Model != "claude-opus-5-5" || len(a.Blocks) != 2 || a.Blocks[0].Type != "thinking" || a.Blocks[1].Type != "tool_use" {
		t.Fatalf("merged assistant message = %+v", a)
	}
	if tu := a.Blocks[1]; tu.ToolName != "Read" || tu.ToolUseID != "toolu_1" || len(tu.Input) == 0 {
		t.Errorf("tool_use = %+v", tu)
	}

	tr := got[2].Blocks[0]
	if tr.Type != "tool_result" || tr.ToolUseID != "toolu_1" || tr.Text == "" {
		t.Errorf("tool_result = %+v", tr)
	}
	if got[3].Model != "claude-sonnet-5-5" {
		t.Errorf("second assistant model = %q", got[3].Model)
	}
}

func TestReadTranscriptTruncates(t *testing.T) {
	got, _ := readAll(t, fixturePath, TranscriptOptions{MaxText: 10})
	b := got[0].Blocks[0]
	if !b.Truncated || b.Text != "Look at C:" {
		t.Errorf("text block = %+v", b)
	}
	tu := got[1].Blocks[1]
	if !tu.Truncated || tu.Input != nil || len(tu.Text) != 10 {
		t.Errorf("tool_use block = %+v", tu)
	}
}

func TestReadTranscriptContentShapes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	data := `{"type":"user","uuid":"1","message":{"role":"user","content":[{"type":"text","text":"hi"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}}]}}
{"type":"user","uuid":"2","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","is_error":true,"content":[{"type":"text","text":"boom"},{"type":"image","source":{}}]}]}}
{"type":"assistant","uuid":"3","message":{"id":"m1","content":[{"type":"server_tool_use","id":"x"}]}}
{"type":"assistant","uuid":"4","message":{"id":"m2","content":[{"type":"text","text":"a"}]}}
{"type":"system","subtype":"compact_boundary","uuid":"5","content":"Conversation compacted"}
{"type":"user","uuid":"6","isCompactSummary":true,"message":{"role":"user","content":"summary"}}
{"type":"ai-title","aiTitle":"ignored"}
`
	mustWrite(t, path, []byte(data))
	got, warns := readAll(t, path, TranscriptOptions{})
	if len(warns) != 0 || len(got) != 6 {
		t.Fatalf("got %d entries, %d warnings: %+v", len(got), len(warns), got)
	}
	if img := got[0].Blocks[1]; img.Type != "image" || img.MediaType != "image/png" || img.Text != "" {
		t.Errorf("image block = %+v", img)
	}
	if r := got[1].Blocks[0]; !r.IsError || r.Text != "boom\n[image]" {
		t.Errorf("tool_result = %+v", r)
	}
	if u := got[2].Blocks[0]; u.Type != "server_tool_use" {
		t.Errorf("unknown block = %+v", u)
	}
	if got[3].UUID != "4" {
		t.Error("assistant messages with different ids must not be merged")
	}
	if s := got[4]; s.Role != "system" || s.Subtype != "compact_boundary" || s.Blocks[0].Text != "Conversation compacted" {
		t.Errorf("system entry = %+v", s)
	}
	if !got[5].IsCompactSummary {
		t.Error("compact summary not flagged")
	}
}

func TestReadTranscriptStopAndCancel(t *testing.T) {
	n := 0
	_, err := ReadTranscript(context.Background(), fixturePath, TranscriptOptions{}, func(TranscriptEntry) error {
		n++
		return ErrStopReading
	})
	if err != nil || n != 1 {
		t.Errorf("stop: err = %v, entries = %d", err, n)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = ReadTranscript(ctx, fixturePath, TranscriptOptions{}, func(TranscriptEntry) error { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancel: err = %v", err)
	}

	if _, err := ReadTranscript(context.Background(), filepath.Join(t.TempDir(), "none.jsonl"), TranscriptOptions{}, nil); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: err = %v", err)
	}
}

func TestTruncateUTF8(t *testing.T) {
	for _, c := range []struct {
		in   string
		max  int
		want string
	}{
		{"abc", 5, "abc"},
		{"abc", 2, "ab"},
		{"perché", 6, "perch"}, // é is two bytes: never split it
		{"perché", 7, "perché"},
		{"€", 2, ""},
	} {
		if got := truncateUTF8(c.in, c.max); got != c.want {
			t.Errorf("truncateUTF8(%q, %d) = %q, want %q", c.in, c.max, got, c.want)
		}
	}
}
