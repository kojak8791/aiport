// Package claudecli invokes the Claude Code CLI ("claude") as an external
// child process. Claude Code is optional: every caller must cope with it
// being unavailable.
package claudecli

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
)

// ErrNotInstalled is returned when the claude command is not in PATH.
var ErrNotInstalled = errors.New("the claude command was not found in PATH")

// CLI is the subset of Claude Code that aiport uses.
type CLI interface {
	// Available reports whether claude can be run.
	Available() bool
	// Version returns the Claude Code version, e.g. "2.1.329".
	Version(ctx context.Context) (string, error)
	// Resume runs "claude --resume <id>" interactively in dir.
	Resume(ctx context.Context, dir, sessionID string, stdin io.Reader, stdout, stderr io.Writer) error
}

// Detect looks for claude in PATH.
func Detect() CLI {
	p, err := exec.LookPath("claude")
	if err != nil {
		return execCLI{}
	}
	return execCLI{path: p}
}

type execCLI struct{ path string }

func (c execCLI) Available() bool { return c.path != "" }

func (c execCLI) Version(ctx context.Context) (string, error) {
	if c.path == "" {
		return "", ErrNotInstalled
	}
	out, err := exec.CommandContext(ctx, c.path, "--version").Output()
	if err != nil {
		return "", err
	}
	return ParseVersion(string(out)), nil
}

func (c execCLI) Resume(ctx context.Context, dir, sessionID string, stdin io.Reader, stdout, stderr io.Writer) error {
	if c.path == "" {
		return ErrNotInstalled
	}
	cmd := exec.CommandContext(ctx, c.path, "--resume", sessionID)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	return cmd.Run()
}

// ParseVersion extracts the version number from "claude --version" output
// such as "2.1.329 (Claude Code)".
func ParseVersion(out string) string {
	f := strings.Fields(out)
	if len(f) == 0 {
		return ""
	}
	return f[0]
}
