package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/kojak8791/aiport/internal/core"
)

// common holds the flags shared by every command.
type common struct {
	json, verbose, noColor, noAnim *bool
}

func addCommon(fs *flag.FlagSet, withAnim bool) *common {
	c := &common{
		json:    fs.Bool("json", false, "machine-readable output"),
		verbose: fs.Bool("verbose", false, "show warnings"),
		noColor: fs.Bool("no-color", false, "disable colors (also: NO_COLOR=1)"),
		noAnim:  new(bool),
	}
	if withAnim {
		c.noAnim = fs.Bool("no-anim", false, "disable the animation (also: AIPORT_NO_ANIM=1)")
	}
	return c
}

// setup decides colors and animations once flags are parsed.
func (a *app) setup(c *common) {
	plain := *c.json
	a.out = painter{on: !plain && colorWanted(a.stdout, *c.noColor)}
	a.errp = painter{on: colorWanted(a.stderr, *c.noColor)}
	a.anim = !plain && animWanted(a.stdout, *c.noAnim)
	a.styled = true
}

func (a *app) cmdList(args []string) error {
	fs := a.newFlags("list", "list [--all] [--json]")
	c := addCommon(fs, false)
	all := fs.Bool("all", false, "also show project folders without sessions")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	a.setup(c)
	if len(pos) > 0 {
		return usageError{"list takes no arguments"}
	}
	projects, err := core.Discover(a.home)
	if err != nil {
		return a.fail(*c.json, err, nil)
	}
	if *c.json {
		return a.printJSON(map[string]any{"claudeHome": a.home.Dir, "projects": projects})
	}
	p := a.out
	if len(projects) == 0 {
		fmt.Fprintf(a.stdout, "No Claude Code projects found in %s\n", tildePath(a.home.ProjectsDir()))
		return nil
	}
	now := time.Now()
	t := &table{right: map[int]bool{0: true, 2: true, 4: true}}
	t.add(p.s(sDim, "#"), p.s(sDim, "PROJECT"), p.s(sDim, "SESS"), p.s(sDim, "LAST"), p.s(sDim, "TOKENS"), p.s(sDim, "PATH"))
	var warns []core.Warning
	hidden := 0
	for _, pr := range projects {
		if len(pr.Sessions) == 0 && !*all {
			hidden++
			continue
		}
		path := p.s(sGray, tildePath(orDash(pr.Root)))
		if pr.Root != "" && !pr.RootExists {
			path += " " + p.s(sRed, "(missing)")
		}
		t.add(p.s(sGray, fmt.Sprint(pr.Index)), p.s(sBCyan, pr.Name), fmt.Sprint(len(pr.Sessions)),
			relTime(pr.Last, now), p.s(sYellow, humanCount(pr.Tokens.Total())), path)
		warns = append(warns, collectWarnings(pr)...)
	}
	t.write(a.stdout, "")
	if hidden > 0 {
		fmt.Fprintln(a.stdout, p.s(sDim, fmt.Sprintf("+%d empty project folder(s), see --all", hidden)))
	}
	a.printWarnings(warns, *c.verbose)
	return nil
}

func collectWarnings(p *core.Project) []core.Warning {
	ws := append([]core.Warning{}, p.Warnings...)
	for _, s := range p.Sessions {
		ws = append(ws, s.Warnings...)
	}
	return ws
}

func (a *app) loadProject(arg string) (*core.Project, []*core.Project, error) {
	projects, err := core.Discover(a.home)
	if err != nil {
		return nil, nil, err
	}
	p, err := core.ResolveProject(projects, arg, a.cwd)
	return p, projects, err
}

func (a *app) cmdInfo(args []string) error {
	fs := a.newFlags("info", "info [project] [--json]")
	c := addCommon(fs, false)
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	a.setup(c)
	if len(pos) > 1 {
		return usageError{"info takes at most one project"}
	}
	pr, _, err := a.loadProject(first(pos))
	if err != nil {
		return a.fail(*c.json, err, nil)
	}
	if *c.json {
		return a.printJSON(pr)
	}
	w, p, now := a.stdout, a.out, time.Now()
	sep := p.s(sGray, " · ")

	head := p.s(sBCyan, pr.Name)
	if pr.RemoteID != "" {
		head += "  " + p.s(sGray, pr.RemoteID)
	}
	fmt.Fprintln(w, head)
	path := tildePath(orDash(pr.Root))
	if pr.Root != "" && !pr.RootExists {
		path += " " + p.s(sRed, "(not found on this machine)")
	}
	fmt.Fprintln(w, p.s(sGray, path))
	fmt.Fprintln(w, strings.Join([]string{
		plural(len(pr.Sessions), "session"),
		humanBytes(pr.Size),
		p.s(sYellow, humanCount(pr.Tokens.Total())) + " tokens",
		shortDate(pr.First, now) + " → " + relTime(pr.Last, now),
	}, sep))
	var models []string
	for _, m := range pr.Models {
		models = append(models, shortModel(m))
	}
	tk := pr.Tokens
	fmt.Fprintln(w, p.s(sDim, fmt.Sprintf("in %s · out %s · cache %s write / %s read · %s",
		humanCount(tk.Input), humanCount(tk.Output), humanCount(tk.CacheCreation), humanCount(tk.CacheRead),
		orDash(strings.Join(models, ", ")))))
	if pr.MemoryFiles > 0 {
		fmt.Fprintln(w, p.s(sDim, "memory: "+plural(pr.MemoryFiles, "file")))
	}
	if len(pr.Extras) > 0 {
		fmt.Fprintln(w, p.s(sDim, "not exported: "+strings.Join(pr.Extras, ", ")))
	}
	if len(pr.Sessions) > 0 {
		fmt.Fprintln(w)
		t := &table{right: map[int]bool{2: true, 3: true}}
		t.add(p.s(sDim, "ID"), p.s(sDim, "LAST"), p.s(sDim, "PROMPTS"), p.s(sDim, "TOKENS"), p.s(sDim, "TITLE"))
		for _, s := range pr.Sessions {
			title := truncate(orDash(s.Title), 56)
			if s.Subagents > 0 {
				title += p.s(sGray, fmt.Sprintf(" +%d agent", s.Subagents))
			}
			t.add(p.s(sGray, shortID(s.ID)), relTime(s.Last, now), fmt.Sprint(s.UserPrompts),
				p.s(sYellow, humanCount(s.Tokens.Total())), title)
		}
		t.write(w, "")
	}
	a.printWarnings(collectWarnings(pr), *c.verbose)
	return nil
}

func first(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

func (a *app) cmdExport(args []string) error {
	fs := a.newFlags("export", "export [project] [-o file.aipt] [--session id]... [--json]")
	c := addCommon(fs, true)
	var output string
	fs.StringVar(&output, "o", "", "output file (default: <project>-<date>.aipt)")
	fs.StringVar(&output, "output", "", "same as -o")
	var sessions stringList
	fs.Var(&sessions, "session", "export only this session (ID or prefix; repeatable)")
	noHistory := fs.Bool("no-file-history", false, "do not include file checkpoints (~/.claude/file-history)")
	noMemory := fs.Bool("no-memory", false, "do not include the project auto-memory (memory/)")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	a.setup(c)
	if len(pos) > 1 {
		return usageError{"export takes at most one project"}
	}
	pr, _, err := a.loadProject(first(pos))
	if err != nil {
		return a.fail(*c.json, err, nil)
	}
	if output == "" {
		output = fmt.Sprintf("%s-%s%s", safeFileName(pr.Name), time.Now().Format("20060102-150405"), core.PackageExt)
	} else if filepath.Ext(output) == "" {
		output += core.PackageExt
	}
	output, err = filepath.Abs(output)
	if err != nil {
		return a.fail(*c.json, err, nil)
	}
	if pr.Root != "" && isInside(output, pr.Root) {
		a.warn("%s is inside the project folder: make sure it never ends up in git (add *.aipt to .gitignore)", output)
	}
	opts := core.ExportOptions{
		Home: a.home, Project: pr, Output: output, SessionIDs: sessions,
		SkipFileHistory: *noHistory, SkipMemory: *noMemory, AiportVersion: version, ClaudeVersion: a.claudeVersion(),
	}
	var res *core.ExportResult
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	work := func() (err error) { res, err = core.Export(ctx, opts); return err }
	if a.anim {
		err = playWhile(a.stdout, a.out, animTakeoff, "depart · "+pr.Name, work)
	} else {
		err = work()
	}
	if err != nil {
		return a.fail(*c.json, err, nil)
	}
	if *c.json {
		return a.printJSON(res)
	}
	p := a.out
	what := plural(len(res.Manifest.Sessions), "session")
	if n := res.Manifest.MemoryFiles(); n > 0 {
		what += " + memory (" + plural(n, "file") + ")"
	}
	fmt.Fprintf(a.stdout, "%s %s departed: %s → %s %s\n", p.s(sGreen, "✓"), p.s(sBCyan, pr.Name),
		what, tildePath(res.Output), p.s(sGray, "("+humanBytes(res.Size)+")"))
	fmt.Fprintln(a.stdout, p.s(sDim, "  keep it private: it may contain secrets from your sessions"))
	return nil
}

func safeFileName(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?* `, r) || r < 0x20 {
			return '_'
		}
		return r
	}, s)
	if s == "" {
		return "project"
	}
	return s
}

func isInside(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// extractResume handles "--resume [id]", whose value is optional.
func extractResume(args []string) (rest []string, resume bool, id string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--resume" || a == "-resume":
			resume = true
			if i+1 < len(args) && looksLikeSessionID(args[i+1]) {
				id = args[i+1]
				i++
			}
		case strings.HasPrefix(a, "--resume=") || strings.HasPrefix(a, "-resume="):
			resume = true
			id = a[strings.IndexByte(a, '=')+1:]
		default:
			rest = append(rest, a)
		}
	}
	return rest, resume, id
}

func looksLikeSessionID(s string) bool {
	if len(s) < 4 || strings.HasPrefix(s, "-") {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' || c == '-') {
			return false
		}
	}
	return true
}

func (a *app) cmdImport(args []string) error {
	args, resume, resumeID := extractResume(args)
	fs := a.newFlags("import", "import <file.aipt> [--to dir] [--on-conflict fail|skip|overwrite] [--dry-run] [--resume [id]] [--json]")
	c := addCommon(fs, true)
	to := fs.String("to", "", "local clone of the project (default: found through the git remote)")
	onConflict := fs.String("on-conflict", "fail", "when a session exists locally with different content: fail, skip or overwrite (a backup is kept)")
	dryRun := fs.Bool("dry-run", false, "verify the package and show what would happen, without writing")
	noMemory := fs.Bool("no-memory", false, "do not import the project auto-memory")
	var sessions stringList
	fs.Var(&sessions, "session", "import only this session (ID or prefix; repeatable)")
	fs.Bool("resume", false, "after the import, run \"claude --resume\" on the most recent (or given) session")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	a.setup(c)
	if len(pos) != 1 {
		return usageError{"import needs exactly one .aipt file"}
	}
	policy, err := core.ParseConflictPolicy(*onConflict)
	if err != nil {
		return usageError{err.Error()}
	}
	if resume && *c.json {
		return usageError{"--resume cannot be combined with --json"}
	}
	if resume && *dryRun {
		return usageError{"--resume cannot be combined with --dry-run"}
	}
	if resume && !a.claude.Available() {
		return errors.New("--resume needs Claude Code, but the claude command was not found in PATH")
	}
	projects, err := core.Discover(a.home)
	if err != nil {
		return a.fail(*c.json, err, nil)
	}
	opts := core.ImportOptions{
		Home: a.home, Package: pos[0], TargetRoot: *to, CWD: a.cwd, Projects: projects,
		Conflict: policy, SessionIDs: sessions, SkipMemory: *noMemory, DryRun: *dryRun,
	}
	var res *core.ImportResult
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	work := func() (err error) { res, err = core.Import(ctx, opts); return err }
	if a.anim && !*dryRun {
		label := "land"
		if m, err := core.ReadManifest(pos[0]); err == nil {
			label += " · " + m.Source.ProjectName
		}
		err = playWhile(a.stdout, a.out, animLanding, label, work)
	} else {
		err = work()
	}
	if err != nil {
		var ce *core.ConflictError
		var te *core.TargetError
		switch {
		case errors.As(err, &ce):
			if *c.json {
				return a.fail(true, err, map[string]any{"conflicts": ce.SessionIDs, "result": res})
			}
			e := a.errp
			fmt.Fprintf(a.stderr, "%s %v\n", e.s(sRed, "✗ aiport import:"), err)
			fmt.Fprintln(a.stderr, e.s(sDim, "  They were probably continued on both machines. Nothing was written."))
			fmt.Fprintf(a.stderr, "  Re-run with %s (keep the local ones) or %s (replace them, with a backup).\n",
				e.s(sBold, "--on-conflict skip"), e.s(sBold, "--on-conflict overwrite"))
			return errReported
		case errors.As(err, &te) && *c.json:
			return a.fail(true, err, map[string]any{"candidates": te.Candidates})
		}
		return a.fail(*c.json, err, nil)
	}
	if *c.json {
		return a.printJSON(res)
	}
	a.printImport(res)
	a.printWarnings(res.Warnings, *c.verbose)
	if !resume {
		return nil
	}
	id, err := pickResume(res, resumeID)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "%s claude --resume %s\n", a.out.s(sCyan, "→"), id)
	return a.claude.Resume(context.Background(), res.TargetRoot, id, a.stdin, a.stdout, a.stderr)
}

// maxImportRows limits the per-session lines printed after an import.
const maxImportRows = 8

func (a *app) printImport(res *core.ImportResult) {
	w, p, now := a.stdout, a.out, time.Now()
	m := res.Manifest
	from := p.s(sGray, fmt.Sprintf("(from %s, %s, packed %s)", m.Source.Hostname, m.Source.OS, relTime(&m.CreatedAt, now)))
	counts := map[string]int{}
	var changed []core.ImportedSession
	for _, s := range res.Sessions {
		counts[s.Status]++
		if s.Status != core.StatusUnchanged {
			changed = append(changed, s)
		}
	}
	memCounts := map[string]int{}
	for _, f := range res.Memory {
		memCounts[f.Status]++
	}
	memChanged := memCounts[core.StatusImported]+memCounts[core.StatusOverwritten] > 0
	name, where := p.s(sBCyan, m.Source.ProjectName), tildePath(res.TargetRoot)
	switch {
	case memChanged && len(changed) == 0 && res.DryRun:
		fmt.Fprintf(w, "%s %s sessions are up to date in %s, memory would be updated %s\n", p.s(sYellow, "dry run:"), name, where, from)
	case memChanged && len(changed) == 0:
		fmt.Fprintf(w, "%s %s sessions are up to date in %s, memory updated %s\n", p.s(sGreen, "✓"), name, where, from)
	case len(changed) == 0 && res.DryRun:
		fmt.Fprintf(w, "%s %s is already up to date in %s, nothing to do %s\n", p.s(sYellow, "dry run:"), name, where, from)
	case len(changed) == 0:
		fmt.Fprintf(w, "%s %s is already up to date in %s, nothing written %s\n", p.s(sGreen, "✓"), name, where, from)
	case res.DryRun:
		fmt.Fprintf(w, "%s %s would land in %s %s\n", p.s(sYellow, "dry run:"), name, where, from)
	default:
		fmt.Fprintf(w, "%s %s landed in %s %s\n", p.s(sGreen, "✓"), name, where, from)
	}
	// Only sessions that change are listed; unchanged ones are just counted.
	t := &table{}
	for i, s := range changed {
		if i == maxImportRows {
			break
		}
		t.add(p.s(sGray, shortID(s.SessionID)), statusLabel(p, s.Status), relTime(s.Last, now), truncate(orDash(s.Title), 56))
	}
	t.write(w, "  ")
	if more := len(changed) - maxImportRows; more > 0 {
		fmt.Fprintln(w, p.s(sDim, fmt.Sprintf("  … +%d more (use --json for the full list)", more)))
	}
	var parts []string
	for _, st := range []string{core.StatusImported, core.StatusOverwritten, core.StatusUnchanged, core.StatusSkipped, core.StatusConflict} {
		if n := counts[st]; n > 0 {
			parts = append(parts, statusLabel(p, st)+" "+fmt.Sprint(n))
		}
	}
	fmt.Fprintln(w, "  "+strings.Join(parts, p.s(sGray, " · ")))
	if len(res.Memory) > 0 {
		var mp []string
		for _, st := range []string{core.StatusImported, core.StatusOverwritten, core.StatusUnchanged, core.StatusKeptLocal} {
			if n := memCounts[st]; n > 0 {
				mp = append(mp, statusLabel(p, st)+" "+fmt.Sprint(n))
			}
		}
		fmt.Fprintln(w, "  "+p.s(sDim, "memory:")+" "+strings.Join(mp, p.s(sGray, " · ")))
		if n := memCounts[core.StatusKeptLocal]; n > 0 {
			var kept []string
			for _, f := range res.Memory {
				if f.Status == core.StatusKeptLocal {
					kept = append(kept, f.Path)
				}
			}
			fmt.Fprintln(w, p.s(sDim, fmt.Sprintf("  kept the local version of %s (it differs); --on-conflict overwrite replaces it, with a backup",
				strings.Join(kept, ", "))))
		}
	}
	if res.BackupDir != "" {
		fmt.Fprintln(w, p.s(sDim, "  backup of overwritten files: "+tildePath(res.BackupDir)))
	}
	if !res.DryRun {
		fmt.Fprintf(w, "  %s cd %s && claude --resume\n", p.s(sCyan, "→"), tildePath(res.TargetRoot))
	}
}

func statusLabel(p painter, st string) string {
	switch st {
	case core.StatusImported:
		return p.s(sGreen, st)
	case core.StatusOverwritten:
		return p.s(sMagenta, st)
	case core.StatusSkipped, core.StatusKeptLocal:
		return p.s(sYellow, st)
	case core.StatusConflict:
		return p.s(sRed, st)
	}
	return p.s(sGray, st)
}

func pickResume(res *core.ImportResult, want string) (string, error) {
	var best *core.ImportedSession
	for i := range res.Sessions {
		s := &res.Sessions[i]
		if s.Status == core.StatusSkipped || s.Status == core.StatusConflict {
			continue
		}
		if want != "" {
			if strings.HasPrefix(s.SessionID, want) {
				if best != nil {
					return "", fmt.Errorf("session prefix %q is ambiguous", want)
				}
				best = s
			}
			continue
		}
		if best == nil || (s.Last != nil && (best.Last == nil || s.Last.After(*best.Last))) {
			best = s
		}
	}
	if best == nil {
		if want != "" {
			return "", fmt.Errorf("session %q was not imported", want)
		}
		return "", errors.New("no session to resume")
	}
	return best.SessionID, nil
}
