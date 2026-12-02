package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/kojak8791/aiport/internal/core"
)

// maxBlockText caps each block of a conversation: tool results can hold
// whole files.
const maxBlockText = 4000

// transcriptState is the conversation shown.
type transcriptState struct {
	project  string
	session  *core.SessionInfo
	loading  bool
	err      error
	warnings int
	entries  []core.TranscriptEntry
	showMeta bool
	list     ui.ListState
	cancel   context.CancelFunc
}

// openTranscript reads a session's conversation, off the main thread.
func (a *app) openTranscript(p *core.Project, s *core.SessionInfo) {
	ctx, cancel := context.WithCancel(context.Background())
	tr := &transcriptState{project: p.Name, session: s, loading: true, cancel: cancel}
	a.tr = tr
	go func() {
		var entries []core.TranscriptEntry
		warns, err := core.ReadTranscript(ctx, s.Path, core.TranscriptOptions{MaxText: maxBlockText}, func(e core.TranscriptEntry) error {
			entries = append(entries, e)
			return nil
		})
		a.update(func() {
			tr.loading, tr.err, tr.warnings, tr.entries = false, err, len(warns), entries
		})
	}()
}

func (a *app) closeTranscript() {
	if a.tr != nil && a.tr.cancel != nil {
		a.tr.cancel()
	}
	a.tr = nil
}

// shown returns the indexes of the entries to show.
func (tr *transcriptState) shown() []int {
	var out []int
	for i, e := range tr.entries {
		if e.IsMeta && !tr.showMeta {
			continue
		}
		if len(e.Blocks) == 0 {
			continue
		}
		out = append(out, i)
	}
	return out
}

func (a *app) viewTranscript(c *ui.Context, t *ui.Theme) {
	tr := a.tr
	s := tr.session
	ui.Column(c).Fill().Padding(20).Gap(12).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			if iconButton(c, "back", icBack, tr.project, false).Clicked() {
				a.closeTranscript()
			}
			ui.Column(c).Gap(2).Grow(1).Children(func() {
				title := s.Title
				if title == "" {
					title = s.ID
				}
				ui.Text(c, title).FontSize(20).Bold().SingleLine()
				info := []string{when(s.First) + " → " + when(s.Last), plural(s.UserPrompts, "prompt"), tokens(s.Tokens.Total()) + " tokens"}
				if s.GitBranch != "" {
					info = append(info, s.GitBranch)
				}
				ui.Text(c, strings.Join(info, " · ")).TextColor(t.TextMuted).SingleLine()
			})
			ui.Checkbox(c, &tr.showMeta, "Show messages added by Claude Code").FontSize(12)
		})
		switch {
		case tr.loading:
			ui.Column(c).Grow(1).Center().Gap(8).Children(func() {
				ui.Spinner(c)
				ui.Text(c, "Reading the conversation…").TextColor(t.TextMuted)
			})
			return
		case tr.err != nil:
			iconText(c, icError, tr.err.Error()).TextColor(t.Danger)
			return
		}
		rows := tr.shown()
		ui.List(c, &tr.list, len(rows), func(i int) {
			viewEntry(c, t, tr.entries[rows[i]])
		}).Grow(1).Gap(14).Children(func() {
			if len(rows) == 0 {
				ui.Text(c, "No messages.").TextColor(t.TextMuted)
			}
		})
		if tr.warnings > 0 {
			iconText(c, icInfo, plural(tr.warnings, "unreadable line")+" skipped").FontSize(12).TextColor(t.Warning)
		}
	})
}

func viewEntry(c *ui.Context, t *ui.Theme, e core.TranscriptEntry) {
	ic, who := icUser, "You"
	switch e.Role {
	case "assistant":
		ic, who = icAssistant, "Claude"
		if e.Model != "" {
			who += " · " + shortModel(e.Model)
		}
	case "system":
		ic, who = icTerminal, "Claude Code"
		if e.Subtype != "" {
			who += " · " + e.Subtype
		}
	}
	if e.IsCompactSummary {
		who += " · summary of the compacted conversation"
	}
	ui.Row(c).Gap(12).AlignItems(ui.Start).Padding(4, 8).Children(func() {
		icon := ui.Icon(c, ic).FontSize(18)
		if e.Role == "assistant" {
			icon.TextColor(t.Accent)
		} else {
			icon.TextColor(t.TextMuted)
		}
		ui.Column(c).Gap(6).Grow(1).Children(func() {
			head := who
			if e.Timestamp != nil {
				head += " · " + e.Timestamp.Local().Format("15:04:05")
			}
			ui.Text(c, head).FontSize(12).Bold().TextColor(t.TextMuted)
			for _, b := range e.Blocks {
				viewBlock(c, t, b)
			}
		})
	})
}

func viewBlock(c *ui.Context, t *ui.Theme, b core.TranscriptBlock) {
	more := ""
	if b.Truncated {
		more = " …"
	}
	switch b.Type {
	case "text":
		ui.Text(c, b.Text+more).Wrap().Selectable()
	case "thinking":
		if strings.TrimSpace(b.Text) == "" {
			return
		}
		ui.Row(c).Gap(6).AlignItems(ui.Start).Children(func() {
			ui.Icon(c, icThinking).FontSize(12).TextColor(t.TextMuted)
			ui.Text(c, b.Text+more).Wrap().MaxLines(4).FontSize(12).TextColor(t.TextMuted).Selectable()
		})
	case "tool_use":
		ui.Row(c).Gap(6).AlignItems(ui.Start).Padding(6, 10).Radius(6).Background(t.Surface).Children(func() {
			ui.Icon(c, icTool).FontSize(12).TextColor(t.TextMuted)
			ui.Text(c, b.ToolName).FontSize(12).Bold()
			ui.Text(c, toolInput(b)).Wrap().MaxLines(3).FontSize(12).TextColor(t.TextMuted).Grow(1)
		})
	case "tool_result":
		ui.Row(c).Gap(6).AlignItems(ui.Start).Padding(6, 10).Radius(6).Border(1, t.Border).Children(func() {
			ic, col := icTerminal, t.TextMuted
			if b.IsError {
				ic, col = icError, t.Danger
			}
			ui.Icon(c, ic).FontSize(12).TextColor(col)
			ui.Text(c, b.Text+more).Wrap().MaxLines(8).FontSize(12).TextColor(col).Grow(1).Selectable()
		})
	case "image":
		label := "Image"
		if b.MediaType != "" {
			label += " (" + b.MediaType + ")"
		}
		iconText(c, icImage, label).FontSize(12).TextColor(t.TextMuted)
	default:
		ui.Text(c, "["+b.Type+"]").FontSize(12).TextColor(t.TextMuted)
	}
}

// toolInput summarizes a tool call's input on one line: the JSON object's
// values, as "file_path: x · limit: 10".
func toolInput(b core.TranscriptBlock) string {
	if b.Input == nil {
		return b.Text + " …"
	}
	var obj map[string]any
	if json.Unmarshal(b.Input, &obj) != nil {
		return string(b.Input)
	}
	var parts []string
	for k, v := range obj {
		val := fmt.Sprint(v)
		if s, ok := v.(string); ok {
			val = s
		}
		if len(val) > 200 {
			val = val[:200] + "…"
		}
		parts = append(parts, k+": "+strings.ReplaceAll(val, "\n", " "))
	}
	sort.Strings(parts)
	return strings.Join(parts, " · ")
}
