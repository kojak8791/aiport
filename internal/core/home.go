// Package core contains all of aiport's logic: discovery of Claude Code
// projects, session parsing and statistics, export/import of .aipt packages
// and path rewriting. It never prints anything nor reads stdin.
package core

import (
	"errors"
	"os"
	"path/filepath"
)

// Home is the Claude Code configuration directory (usually ~/.claude).
type Home struct {
	Dir string
}

// DefaultHome returns the Claude Code home directory, honouring
// CLAUDE_CONFIG_DIR like Claude Code itself does.
func DefaultHome() (Home, error) {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		abs, err := filepath.Abs(d)
		if err != nil {
			return Home{}, err
		}
		return Home{Dir: abs}, nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return Home{}, err
	}
	if h == "" {
		return Home{}, errors.New("cannot determine user home directory")
	}
	return Home{Dir: filepath.Join(h, ".claude")}, nil
}

// ProjectsDir is where Claude Code stores per-project session folders.
func (h Home) ProjectsDir() string { return filepath.Join(h.Dir, "projects") }

// FileHistoryDir is where Claude Code stores per-session file backups
// (used for rewinding/checkpoints).
func (h Home) FileHistoryDir() string { return filepath.Join(h.Dir, "file-history") }

// BackupsDir is where aiport stores copies of files it overwrites.
func (h Home) BackupsDir() string { return filepath.Join(h.Dir, "aiport-backups") }
