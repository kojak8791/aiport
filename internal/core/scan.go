package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// TokenUsage sums the token counters reported by the API.
type TokenUsage struct {
	Input         int64 `json:"input"`
	Output        int64 `json:"output"`
	CacheCreation int64 `json:"cacheCreation"`
	CacheRead     int64 `json:"cacheRead"`
}

// Total is the sum of all counters.
func (t TokenUsage) Total() int64 { return t.Input + t.Output + t.CacheCreation + t.CacheRead }

// Add accumulates o into t.
func (t *TokenUsage) Add(o TokenUsage) {
	t.Input += o.Input
	t.Output += o.Output
	t.CacheCreation += o.CacheCreation
	t.CacheRead += o.CacheRead
}

// SessionInfo summarises one Claude Code session transcript.
type SessionInfo struct {
	ID                string                `json:"sessionId"`
	Path              string                `json:"path"`
	Size              int64                 `json:"size"`
	ModTime           time.Time             `json:"modTime"`
	First             *time.Time            `json:"firstTimestamp,omitempty"`
	Last              *time.Time            `json:"lastTimestamp,omitempty"`
	Title             string                `json:"title,omitempty"`
	GitBranch         string                `json:"gitBranch,omitempty"`
	ClaudeVersion     string                `json:"claudeVersion,omitempty"`
	Models            []string              `json:"models"`
	Tokens            TokenUsage            `json:"tokens"`
	TokensByModel     map[string]TokenUsage `json:"tokensByModel,omitempty"`
	UserPrompts       int                   `json:"userPrompts"`
	AssistantMessages int                   `json:"assistantMessages"`
	Lines             int                   `json:"lines"`
	Subagents         int                   `json:"subagents"`
	DataFiles         []string              `json:"dataFiles,omitempty"`
	Warnings          []Warning             `json:"warnings,omitempty"`

	// cwds counts the working directories seen in the transcript.
	cwds map[string]int
}

type rawUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
}

type rawRecord struct {
	Type      string `json:"type"`
	CWD       string `json:"cwd"`
	Timestamp string `json:"timestamp"`
	GitBranch string `json:"gitBranch"`
	Version   string `json:"version"`
	RequestID string `json:"requestId"`
	IsMeta    bool   `json:"isMeta"`
	AITitle   string `json:"aiTitle"`
	Message   *struct {
		ID      string          `json:"id"`
		Model   string          `json:"model"`
		Usage   *rawUsage       `json:"usage"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

// sessionScanner accumulates statistics over one or more transcript files
// (the main session plus its subagents).
type sessionScanner struct {
	info   *SessionInfo
	seen   map[string]bool
	models map[string]bool
}

// ScanSession reads the transcript at path (and the subagent transcripts in
// the sibling folder named after the session, if any) and returns its summary.
// Malformed lines are skipped with a warning.
func ScanSession(path string) (*SessionInfo, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	id := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	info := &SessionInfo{
		ID:            id,
		Path:          path,
		Size:          fi.Size(),
		ModTime:       fi.ModTime(),
		TokensByModel: map[string]TokenUsage{},
		cwds:          map[string]int{},
	}
	sc := &sessionScanner{info: info, seen: map[string]bool{}, models: map[string]bool{}}
	if err := sc.scanFile(path, false); err != nil {
		return nil, err
	}

	dataDir := strings.TrimSuffix(path, ".jsonl")
	if st, err := os.Stat(dataDir); err == nil && st.IsDir() {
		_ = filepath.WalkDir(dataDir, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				info.Warnings = append(info.Warnings, Warning{File: p, Message: err.Error()})
				return nil
			}
			if d.IsDir() {
				return nil
			}
			rel, _ := filepath.Rel(dataDir, p)
			info.DataFiles = append(info.DataFiles, filepath.ToSlash(rel))
			if strings.HasSuffix(p, ".jsonl") && filepath.Base(filepath.Dir(p)) == "subagents" {
				info.Subagents++
				if err := sc.scanFile(p, true); err != nil {
					info.Warnings = append(info.Warnings, Warning{File: p, Message: err.Error()})
				}
			}
			return nil
		})
	}

	for m := range sc.models {
		info.Models = append(info.Models, m)
	}
	sort.Strings(info.Models)
	if info.Models == nil {
		info.Models = []string{}
	}
	return info, nil
}

func (sc *sessionScanner) scanFile(path string, subagent bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info := sc.info
	return forEachLine(f, func(n int, line []byte, _ string) error {
		if len(strings.TrimSpace(string(line))) == 0 {
			return nil
		}
		if !subagent {
			info.Lines++
		}
		var rec rawRecord
		if err := json.Unmarshal(line, &rec); err != nil {
			info.Warnings = append(info.Warnings, Warning{File: path, Line: n, Message: "malformed line skipped: " + shortErr(err)})
			return nil
		}
		if ts, err := time.Parse(time.RFC3339Nano, rec.Timestamp); err == nil {
			ts = ts.UTC()
			if info.First == nil || ts.Before(*info.First) {
				t := ts
				info.First = &t
			}
			if info.Last == nil || ts.After(*info.Last) {
				t := ts
				info.Last = &t
			}
		}
		if subagent {
			sc.addUsage(&rec)
			return nil
		}
		if rec.CWD != "" {
			info.cwds[rec.CWD]++
		}
		if rec.GitBranch != "" {
			info.GitBranch = rec.GitBranch
		}
		if rec.Version != "" {
			info.ClaudeVersion = rec.Version
		}
		switch rec.Type {
		case "ai-title":
			if rec.AITitle != "" {
				info.Title = rec.AITitle
			}
		case "assistant":
			sc.addUsage(&rec)
		case "user":
			if !rec.IsMeta && rec.Message != nil && isUserPrompt(rec.Message.Content) {
				info.UserPrompts++
			}
		}
		return nil
	})
}

func (sc *sessionScanner) addUsage(rec *rawRecord) {
	if rec.Type != "assistant" || rec.Message == nil {
		return
	}
	m := rec.Message
	// The same API response is split over several lines (one per content
	// block) that all repeat the same usage: count it once.
	if m.ID != "" {
		key := m.ID + "|" + rec.RequestID
		if sc.seen[key] {
			return
		}
		sc.seen[key] = true
	}
	sc.info.AssistantMessages++
	if m.Model != "" && !strings.HasPrefix(m.Model, "<") {
		sc.models[m.Model] = true
	}
	if m.Usage == nil {
		return
	}
	u := TokenUsage{
		Input:         m.Usage.InputTokens,
		Output:        m.Usage.OutputTokens,
		CacheCreation: m.Usage.CacheCreationInputTokens,
		CacheRead:     m.Usage.CacheReadInputTokens,
	}
	sc.info.Tokens.Add(u)
	if m.Model != "" {
		t := sc.info.TokensByModel[m.Model]
		t.Add(u)
		sc.info.TokensByModel[m.Model] = t
	}
}

// isUserPrompt reports whether a user message content is something the user
// typed (as opposed to a tool result fed back to the model).
func isUserPrompt(content json.RawMessage) bool {
	if len(content) == 0 {
		return false
	}
	if content[0] == '"' {
		return true
	}
	var blocks []struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(content, &blocks); err != nil {
		return false
	}
	text := false
	for _, b := range blocks {
		switch b.Type {
		case "tool_result":
			return false
		case "text":
			text = true
		}
	}
	return text
}

func shortErr(err error) string {
	s := err.Error()
	if len(s) > 120 {
		s = s[:120] + "…"
	}
	return s
}

// dominantCWD returns the most frequent cwd among the given counts,
// preferring one whose encoding matches dirName.
func dominantCWD(cwds map[string]int, dirName string) string {
	best, bestN := "", -1
	bestMatch := false
	keys := make([]string, 0, len(cwds))
	for k := range cwds {
		keys = append(keys, k)
	}
	sort.Strings(keys) // deterministic tie-break
	for _, c := range keys {
		n := cwds[c]
		match := strings.EqualFold(EncodeProjectPath(c), dirName)
		switch {
		case match && !bestMatch:
			best, bestN, bestMatch = c, n, true
		case match == bestMatch && n > bestN:
			best, bestN = c, n
		}
	}
	return best
}
