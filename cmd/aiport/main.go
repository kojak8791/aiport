// Command aiport moves Claude Code sessions between machines.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/kojak8791/aiport/internal/claudecli"
	"github.com/kojak8791/aiport/internal/core"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

type app struct {
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
	cwd    string
	home   core.Home
	claude claudecli.CLI

	out  painter // styles for stdout
	errp painter // styles for stderr
	anim bool    // play animations on stdout
	// styled is set once the command flags decided the styles.
	styled bool
}

func main() {
	a := &app{stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr}
	os.Exit(a.run(os.Args[1:]))
}

// usageError marks errors caused by wrong command line usage (exit code 2).
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

const usage = `aiport moves Claude Code sessions between machines.

Usage:
  aiport list                         list projects with a summary   (alias: board)
  aiport info [project]               show the sessions of a project
  aiport export [project] [-o file]   create a .aipt package         (alias: depart)
  aiport import <file.aipt> [--to dir] [--resume [id]]               (alias: land)
  aiport version

[project] is an index from "aiport list", a name or a path. If omitted, the
project containing the current directory is used.

Every command accepts --json for machine-readable output.
Run "aiport <command> -h" for the options of a command.
`

func (a *app) run(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(a.stderr, usage)
		return 2
	}
	cmd, rest := args[0], args[1:]
	var run func([]string) error
	switch cmd {
	case "list", "board", "ls":
		run = a.cmdList
	case "info":
		run = a.cmdInfo
	case "export", "depart":
		run = a.cmdExport
	case "import", "land":
		run = a.cmdImport
	case "version", "--version", "-v":
		run = a.cmdVersion
	case "help", "-h", "--help":
		fmt.Fprint(a.stdout, usage)
		return 0
	default:
		fmt.Fprintf(a.stderr, "aiport: unknown command %q\n\n%s", cmd, usage)
		return 2
	}
	if err := a.init(); err != nil {
		fmt.Fprintf(a.stderr, "aiport: %v\n", err)
		return 1
	}
	err := run(rest)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, flag.ErrHelp):
		return 0
	case errors.As(err, new(usageError)):
		fmt.Fprintf(a.stderr, "%s %v\n", a.errPainter().s(sRed, "✗ aiport "+cmd+":"), err)
		return 2
	case errors.Is(err, errReported):
		return 1
	case errors.Is(err, context.Canceled):
		fmt.Fprintf(a.stderr, "%s interrupted\n", a.errPainter().s(sRed, "✗ aiport "+cmd+":"))
		return 130
	default:
		fmt.Fprintf(a.stderr, "%s %v\n", a.errPainter().s(sRed, "✗ aiport "+cmd+":"), err)
		return 1
	}
}

// errReported means the error was already printed (e.g. as JSON).
var errReported = errors.New("reported")

func (a *app) init() error {
	if a.home.Dir == "" {
		h, err := core.DefaultHome()
		if err != nil {
			return err
		}
		a.home = h
	}
	if a.cwd == "" {
		if wd, err := os.Getwd(); err == nil {
			a.cwd = wd
		}
	}
	if a.claude == nil {
		a.claude = claudecli.Detect()
	}
	return nil
}

// newFlags creates a flag set that reports errors instead of exiting.
func (a *app) newFlags(name, synopsis string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	fs.Usage = func() {
		fmt.Fprintf(a.stderr, "Usage: aiport %s\n\nOptions:\n", synopsis)
		fs.PrintDefaults()
	}
	return fs
}

// parseInterspersed parses flags that may appear after positional arguments.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, usageError{err.Error()}
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		if args[0] == "--" {
			return append(pos, args[1:]...), nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

// stringList is a repeatable string flag.
type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

func (a *app) printJSON(v any) error {
	enc := json.NewEncoder(a.stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// fail reports err as JSON when asJSON is set, otherwise returns it.
func (a *app) fail(asJSON bool, err error, extra map[string]any) error {
	if !asJSON {
		return err
	}
	out := map[string]any{"error": err.Error()}
	for k, v := range extra {
		out[k] = v
	}
	_ = a.printJSON(out)
	return errReported
}

func (a *app) printWarnings(ws []core.Warning, verbose bool) {
	if len(ws) == 0 {
		return
	}
	if !verbose {
		fmt.Fprintln(a.stderr, a.errp.s(sDim, fmt.Sprintf("%d warning(s), see --verbose", len(ws))))
		return
	}
	for _, w := range ws {
		loc := w.File
		if w.Line > 0 {
			loc = fmt.Sprintf("%s:%d", w.File, w.Line)
		}
		if loc != "" {
			a.warn("%s %s", a.errp.s(sGray, loc+":"), w.Message)
		} else {
			a.warn("%s", w.Message)
		}
	}
}

func (a *app) warn(format string, args ...any) {
	fmt.Fprintf(a.stderr, "%s %s\n", a.errp.s(sYellow, "!"), fmt.Sprintf(format, args...))
}

// errPainter returns the stderr painter, also when a command failed before
// its flags (and thus --no-color) were parsed.
func (a *app) errPainter() painter {
	if a.styled {
		return a.errp
	}
	return painter{on: colorWanted(a.stderr, false)}
}

func (a *app) claudeVersion() string {
	if a.claude == nil || !a.claude.Available() {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	v, err := a.claude.Version(ctx)
	if err != nil {
		return ""
	}
	return v
}
