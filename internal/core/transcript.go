package core

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

// TranscriptEntry is one message of a conversation, simplified for display.
// Assistant responses that Claude Code writes as several lines (one per
// content block, same message.id) are merged into a single entry.
type TranscriptEntry struct {
	Line       int        `json:"line"` // first line of the entry in the file
	UUID       string     `json:"uuid,omitempty"`
	ParentUUID string     `json:"parentUuid,omitempty"`
	Role       string     `json:"role"`              // user, assistant or system
	Subtype    string     `json:"subtype,omitempty"` // system records only, e.g. compact_boundary
	Timestamp  *time.Time `json:"timestamp,omitempty"`
	Model      string     `json:"model,omitempty"`
	// IsMeta marks messages injected by Claude Code rather than typed by the user.
	IsMeta bool `json:"isMeta,omitempty"`
	// IsSidechain marks messages of a side conversation (e.g. a subagent).
	IsSidechain bool `json:"isSidechain,omitempty"`
	// IsCompactSummary marks the summary that replaces the history after /compact.
	IsCompactSummary bool              `json:"isCompactSummary,omitempty"`
	Blocks           []TranscriptBlock `json:"blocks"`
}

// TranscriptBlock is one piece of content of a message.
type TranscriptBlock struct {
	// Type is text, thinking, tool_use, tool_result, image, or the raw type
	// of a block aiport does not know (with no content).
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ToolName  string          `json:"toolName,omitempty"`  // tool_use
	ToolUseID string          `json:"toolUseId,omitempty"` // tool_use and tool_result
	Input     json.RawMessage `json:"input,omitempty"`     // tool_use, unless truncated
	IsError   bool            `json:"isError,omitempty"`   // tool_result
	MediaType string          `json:"mediaType,omitempty"` // image (the data itself is never returned)
	// Truncated reports that Text was cut to TranscriptOptions.MaxText. For
	// a tool_use whose input is too long, Input is dropped and Text holds the
	// beginning of the raw JSON instead.
	Truncated bool `json:"truncated,omitempty"`
}

// TranscriptOptions configures ReadTranscript.
type TranscriptOptions struct {
	// MaxText caps the length in bytes of each block's text (0: no limit).
	// Tool results can hold whole files: a UI should set a limit.
	MaxText int
}

// ErrStopReading can be returned by a ReadTranscript callback to stop reading
// early without an error.
var ErrStopReading = errors.New("stop reading")

type rawTranscriptRecord struct {
	Type             string          `json:"type"`
	Subtype          string          `json:"subtype"`
	UUID             string          `json:"uuid"`
	ParentUUID       string          `json:"parentUuid"`
	Timestamp        string          `json:"timestamp"`
	IsMeta           bool            `json:"isMeta"`
	IsSidechain      bool            `json:"isSidechain"`
	IsCompactSummary bool            `json:"isCompactSummary"`
	Content          json.RawMessage `json:"content"` // system records
	Message          *struct {
		ID      string          `json:"id"`
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type rawBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"`
	Source    *struct {
		MediaType string `json:"media_type"`
	} `json:"source"`
}

// ReadTranscript streams the conversation in a transcript file (a session or
// a subagent .jsonl), calling fn for each message in file order. Records that
// are not messages (titles, snapshots, API metadata...) are skipped; malformed
// lines are skipped and reported as warnings. The file is only read.
//
// The order is the file order: after a rewind the file can hold several
// branches, which UUID and ParentUUID allow to tell apart.
func ReadTranscript(ctx context.Context, path string, opts TranscriptOptions, fn func(TranscriptEntry) error) ([]Warning, error) {
	ctx = orBackground(ctx)
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var warns []Warning
	var pending *TranscriptEntry
	var pendingMsgID string
	flush := func() error {
		if pending == nil {
			return nil
		}
		e := *pending
		pending, pendingMsgID = nil, ""
		return fn(e)
	}

	err = forEachLine(f, func(n int, line []byte, _ string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(strings.TrimSpace(string(line))) == 0 {
			return nil
		}
		var rec rawTranscriptRecord
		if err := json.Unmarshal(line, &rec); err != nil {
			warns = append(warns, Warning{File: path, Line: n, Message: "malformed line skipped: " + shortErr(err)})
			return nil
		}
		var e TranscriptEntry
		switch rec.Type {
		case "user", "assistant":
			if rec.Message == nil {
				return nil
			}
			blocks, err := convertContent(rec.Message.Content, opts.MaxText)
			if err != nil {
				warns = append(warns, Warning{File: path, Line: n, Message: "unreadable message content: " + shortErr(err)})
				return nil
			}
			// Continuation of the previous assistant response.
			if rec.Type == "assistant" && pending != nil && pending.Role == "assistant" &&
				rec.Message.ID != "" && rec.Message.ID == pendingMsgID {
				pending.Blocks = append(pending.Blocks, blocks...)
				return nil
			}
			e = TranscriptEntry{Role: rec.Type, Model: rec.Message.Model, Blocks: blocks}
		case "system":
			e = TranscriptEntry{Role: "system", Subtype: rec.Subtype, Blocks: []TranscriptBlock{}}
			var text string
			if json.Unmarshal(rec.Content, &text) == nil && text != "" {
				e.Blocks = append(e.Blocks, textBlock("text", text, opts.MaxText))
			}
		default:
			return nil
		}
		e.Line = n
		e.UUID, e.ParentUUID = rec.UUID, rec.ParentUUID
		e.IsMeta, e.IsSidechain, e.IsCompactSummary = rec.IsMeta, rec.IsSidechain, rec.IsCompactSummary
		if ts, err := time.Parse(time.RFC3339Nano, rec.Timestamp); err == nil {
			ts = ts.UTC()
			e.Timestamp = &ts
		}
		if err := flush(); err != nil {
			return err
		}
		pending = &e
		if rec.Type == "assistant" {
			pendingMsgID = rec.Message.ID
		}
		return nil
	})
	if err == nil {
		err = flush()
	}
	if errors.Is(err, ErrStopReading) {
		err = nil
	}
	return warns, err
}

// convertContent turns message.content (a string or an array of blocks) into
// display blocks.
func convertContent(raw json.RawMessage, max int) ([]TranscriptBlock, error) {
	out := []TranscriptBlock{}
	if len(raw) == 0 || string(raw) == "null" {
		return out, nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return append(out, textBlock("text", text, max)), nil
	}
	var blocks []rawBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil, err
	}
	for _, b := range blocks {
		switch b.Type {
		case "text":
			out = append(out, textBlock("text", b.Text, max))
		case "thinking":
			out = append(out, textBlock("thinking", b.Thinking, max))
		case "tool_use":
			tb := TranscriptBlock{Type: "tool_use", ToolName: b.Name, ToolUseID: b.ID, Input: b.Input}
			if max > 0 && len(b.Input) > max {
				tb.Input = nil
				tb.Text, tb.Truncated = truncateUTF8(string(b.Input), max), true
			}
			out = append(out, tb)
		case "tool_result":
			tb := textBlock("tool_result", toolResultText(b.Content), max)
			tb.ToolUseID, tb.IsError = b.ToolUseID, b.IsError
			out = append(out, tb)
		case "image":
			tb := TranscriptBlock{Type: "image"}
			if b.Source != nil {
				tb.MediaType = b.Source.MediaType
			}
			out = append(out, tb)
		default:
			out = append(out, TranscriptBlock{Type: b.Type})
		}
	}
	return out, nil
}

// toolResultText flattens a tool_result content (a string or an array of
// blocks) to text; images become a placeholder.
func toolResultText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []rawBlock
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		switch b.Type {
		case "text":
			parts = append(parts, b.Text)
		case "image":
			parts = append(parts, "[image]")
		default:
			parts = append(parts, "["+b.Type+"]")
		}
	}
	return strings.Join(parts, "\n")
}

func textBlock(typ, text string, max int) TranscriptBlock {
	b := TranscriptBlock{Type: typ, Text: text}
	if max > 0 && len(text) > max {
		b.Text, b.Truncated = truncateUTF8(text, max), true
	}
	return b
}

// truncateUTF8 cuts s to at most max bytes without splitting a character.
func truncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}
