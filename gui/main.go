// Command aiport-gui is the desktop interface of aiport: drop an .aipt
// package on the window, check what the import would do, then import it.
//
// It is a separate module so that the command-line tool keeps no
// dependencies: the logic is the same internal/core.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/kojak8791/aiport/internal/core"
)

type stage int

const (
	stageEmpty     stage = iota // waiting for a package
	stageChecking               // verifying the package and planning the import
	stagePreview                // showing what the import would do
	stageImporting              // writing
	stageDone                   // showing the result
)

var policies = []string{string(core.ConflictFail), string(core.ConflictSkip), string(core.ConflictOverwrite)}

type app struct {
	win  *mygo.Window
	home core.Home
	// update runs fn on the main thread and redraws: win.Update, replaced
	// in tests.
	update func(fn func())

	stage  stage
	pkg    string             // package path
	man    *core.Manifest     // manifest of pkg, read as soon as it is dropped
	target string             // project folder chosen by the user, if any
	policy string             // conflict policy
	plan   *core.ImportResult // dry run
	err    error              // last error, shown in the current stage
	result *core.ImportResult // real import

	progress core.Progress
	cancel   context.CancelFunc
	sessions ui.ListState
}

func main() {
	home, err := core.DefaultHome()
	if err != nil {
		log.Fatal(err)
	}
	a := newApp(home)
	mygo.App.WhenReady(func() {
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:   "aiport",
			Width:   760,
			Height:  540,
			Content: ui.View(a.view),
		})
		a.update = a.win.Update
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func newApp(home core.Home) *app {
	return &app{home: home, policy: string(core.ConflictFail)}
}

// load starts checking a package: dry run of the import, off the main thread.
func (a *app) load(pkg string) {
	if !strings.EqualFold(filepath.Ext(pkg), core.PackageExt) {
		a.stage, a.err = stageEmpty, fmt.Errorf("%s is not an %s package", filepath.Base(pkg), core.PackageExt)
		return
	}
	if pkg != a.pkg {
		a.target, a.man = "", nil
	}
	a.pkg, a.plan, a.err, a.result = pkg, nil, nil, nil
	a.run(stageChecking, true)
}

// run executes the import (or its dry run) in a goroutine, reporting progress
// to the window, and moves to the next stage when it ends.
func (a *app) run(st stage, dryRun bool) {
	ctx, cancel := context.WithCancel(context.Background())
	a.stage, a.cancel, a.progress = st, cancel, core.Progress{}
	opts := core.ImportOptions{
		Home: a.home, Package: a.pkg, TargetRoot: a.target,
		Conflict: core.ConflictPolicy(a.policy), DryRun: dryRun,
		Progress: func(p core.Progress) { a.update(func() { a.progress = p }) },
	}
	go func() {
		var res *core.ImportResult
		// The manifest alone, so that the header shows where the package
		// comes from even when the import cannot be planned.
		var man *core.Manifest
		if dryRun {
			man, _ = core.ReadManifest(opts.Package)
		}
		// The project is looked up among the known ones: the working
		// directory of a desktop app means nothing.
		projects, err := core.Discover(a.home)
		if err == nil {
			opts.Projects = projects
			res, err = core.Import(ctx, opts)
		}
		a.update(func() {
			cancel()
			a.cancel = nil
			if man != nil {
				a.man = man
			}
			if dryRun {
				a.plan, a.err, a.stage = res, err, stagePreview
				return
			}
			a.result, a.err, a.stage = res, err, stageDone
		})
	}()
}

func (a *app) chooseTarget() {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: a.win, Title: "Choose the project folder", Directory: true,
			Message: "The local clone of the project the sessions belong to",
		})
		if err != nil || len(paths) == 0 {
			return
		}
		a.update(func() {
			a.target = paths[0]
			a.load(a.pkg)
		})
	}()
}

func (a *app) choosePackage() {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: a.win, Title: "Open an aiport package",
			Filters: []mygo.FileFilter{{Name: "aiport package", Extensions: []string{"aipt"}}},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		a.update(func() { a.load(paths[0]) })
	}()
}

func (a *app) view(c *ui.Context) {
	t := c.Theme()
	busy := a.stage == stageChecking || a.stage == stageImporting
	root := ui.Column(c).Fill().Padding(24).Gap(16)
	if !busy {
		// The whole window takes a dropped package, in every quiet stage.
		if files := root.DroppedFiles(); len(files) > 0 {
			a.load(files[0])
		}
		if root.FileDragOver() {
			root.Background(t.Surface)
		}
	}
	root.Children(func() {
		switch a.stage {
		case stageEmpty:
			a.viewEmpty(c, t)
		case stageChecking:
			a.viewHeader(c, t)
			a.viewProgress(c, "Checking the package")
		case stagePreview:
			a.viewHeader(c, t)
			a.viewPreview(c, t)
		case stageImporting:
			a.viewHeader(c, t)
			a.viewProgress(c, "Importing")
		case stageDone:
			a.viewHeader(c, t)
			a.viewDone(c, t)
		}
	})
}

func (a *app) viewEmpty(c *ui.Context, t *ui.Theme) {
	ui.Column(c).Grow(1).Center().Gap(12).Radius(12).Border(2, t.Border).Children(func() {
		ui.Text(c, "Drop an .aipt package here").FontSize(22).Bold()
		ui.Text(c, "aiport checks it and shows what the import would do before writing anything.").TextColor(t.TextMuted)
		if ui.Button(c.Key("open"), "Open a package…").Clicked() {
			a.choosePackage()
		}
		if a.err != nil {
			ui.Text(c, a.err.Error()).TextColor(t.Danger)
		}
	})
}

// viewHeader shows where the package comes from.
func (a *app) viewHeader(c *ui.Context, t *ui.Theme) {
	m := a.manifest()
	ui.Column(c).Gap(4).Children(func() {
		name := filepath.Base(a.pkg)
		if m != nil {
			name = m.Source.ProjectName
		}
		ui.Text(c, name).FontSize(22).Bold()
		if m != nil {
			src := fmt.Sprintf("From %s (%s/%s) · %s · %s",
				m.Source.Hostname, m.Source.OS, m.Source.Arch, m.CreatedAt.Local().Format("2 Jan 2006 15:04"), plural(len(m.Sessions), "session"))
			if m.Source.GitRemoteID != "" {
				src += " · " + m.Source.GitRemoteID
			}
			ui.Text(c, src).TextColor(t.TextMuted)
		}
		ui.Text(c, a.pkg).FontSize(12).TextColor(t.TextMuted).SingleLine()
	})
}

func (a *app) manifest() *core.Manifest {
	switch {
	case a.result != nil && a.result.Manifest != nil:
		return a.result.Manifest
	case a.plan != nil && a.plan.Manifest != nil:
		return a.plan.Manifest
	}
	return a.man
}

// pending reports whether importing the plan would write anything with the
// chosen policy: new or conflicting sessions, new memory files, or memory
// files that differ here when the policy is overwrite.
func (a *app) pending() bool {
	for _, s := range a.plan.Sessions {
		if s.Status != core.StatusUnchanged {
			return true
		}
	}
	for _, m := range a.plan.Memory {
		switch m.Status {
		case core.StatusUnchanged:
		case core.StatusKeptLocal:
			if a.policy == string(core.ConflictOverwrite) {
				return true
			}
		default:
			return true
		}
	}
	return false
}

var phaseNames = map[core.Phase]string{
	core.PhaseVerify:  "Verifying the files of the package",
	core.PhaseCompare: "Comparing with the sessions already here",
	core.PhaseWrite:   "Writing the sessions",
}

func (a *app) viewProgress(c *ui.Context, title string) {
	p := a.progress
	ui.Column(c).Grow(1).Center().Gap(12).Children(func() {
		ui.Text(c, title).FontSize(18).Bold()
		frac := -1.0
		if p.TotalBytes > 0 {
			frac = min(float64(p.Bytes)/float64(p.TotalBytes), 1)
		}
		ui.Progress(c, frac).Width(420).Label(title)
		detail := phaseNames[p.Phase]
		if p.TotalFiles > 0 {
			detail += fmt.Sprintf(" · %d of %d files · %s of %s", p.Files, p.TotalFiles, size(p.Bytes), size(p.TotalBytes))
		}
		ui.Text(c, detail).FontSize(12).TextColor(c.Theme().TextMuted)
		if ui.Button(c.Key("cancel"), "Cancel").Disabled(a.cancel == nil).Clicked() {
			a.cancel()
		}
	})
}

func (a *app) viewPreview(c *ui.Context, t *ui.Theme) {
	if a.err != nil {
		a.viewPlanError(c, t)
		return
	}
	plan := a.plan
	conflicts, keptLocal := 0, 0
	for _, s := range plan.Sessions {
		if s.Status == core.StatusConflict {
			conflicts++
		}
	}
	for _, m := range plan.Memory {
		if m.Status == core.StatusKeptLocal {
			keptLocal++
		}
	}

	ui.Row(c).Gap(8).Children(func() {
		ui.Text(c, "Into").TextColor(t.TextMuted)
		ui.Text(c, plan.TargetRoot).Bold().SingleLine().Grow(1)
		if ui.Button(c.Key("target"), "Change…").Clicked() {
			a.chooseTarget()
		}
	})
	a.viewSessions(c, t, plan.Sessions)
	if len(plan.Memory) > 0 {
		msg := "Project memory: " + plural(len(plan.Memory), "file")
		if keptLocal > 0 {
			msg += fmt.Sprintf(", %d differ here and will be kept as they are (overwrite replaces them, with a backup)", keptLocal)
		}
		ui.Text(c, msg).Wrap().FontSize(12).TextColor(t.TextMuted)
	}
	for _, w := range plan.Warnings {
		ui.Text(c, "⚠ "+w.Message).Wrap().FontSize(12).TextColor(t.Warning)
	}

	ui.Row(c).Gap(12).Children(func() {
		if conflicts > 0 || keptLocal > 0 {
			ui.Text(c, "If a session differs:").TextColor(t.TextMuted)
			ui.Select(c, &a.policy, policies).Label("Conflict policy").Width(140)
		}
		ui.Spacer(c)
		if ui.Button(c.Key("clear"), "Close").Clicked() {
			a.stage, a.pkg, a.man, a.plan, a.err = stageEmpty, "", nil, nil, nil
		}
		blocked := conflicts > 0 && a.policy == string(core.ConflictFail) || !a.pending()
		if ui.PrimaryButton(c.Key("import"), "Import").Disabled(blocked).Clicked() {
			a.target = plan.TargetRoot
			a.run(stageImporting, false)
		}
	})
	if !a.pending() {
		ui.Text(c, "Everything in this package is already here: nothing to import.").Wrap().FontSize(12).TextColor(t.TextMuted)
	}
	if conflicts > 0 && a.policy == string(core.ConflictFail) {
		ui.Text(c, plural(conflicts, "session")+" changed here too: choose skip (keep yours) or overwrite (a backup is kept).").
			Wrap().FontSize(12).TextColor(t.Danger)
	}
}

func (a *app) viewPlanError(c *ui.Context, t *ui.Theme) {
	ui.Column(c).Grow(1).Center().Gap(12).Children(func() {
		var te *core.TargetError
		switch {
		case errors.As(a.err, &te):
			ui.Text(c, "Where is the project on this machine?").FontSize(18).Bold()
			msg := "No local clone of the project was found among the projects Claude Code knows here."
			if len(te.Candidates) > 0 {
				msg = "Several local clones of the project were found: choose one."
			}
			ui.Text(c, msg).Wrap().TextColor(t.TextMuted)
			for _, cand := range te.Candidates {
				if ui.Button(c.Key("cand-"+cand), cand).Clicked() {
					a.target = cand
					a.load(a.pkg)
				}
			}
			if ui.PrimaryButton(c.Key("target"), "Choose the folder…").Clicked() {
				a.chooseTarget()
			}
		case errors.Is(a.err, context.Canceled):
			ui.Text(c, "Check cancelled").FontSize(18).Bold()
			if ui.Button(c.Key("retry"), "Check again").Clicked() {
				a.load(a.pkg)
			}
		default:
			ui.Text(c, "This package cannot be imported").FontSize(18).Bold()
			ui.Text(c, a.err.Error()).Wrap().TextColor(t.Danger)
		}
	})
}

var statusLabels = map[string]string{
	core.StatusImported:    "new",
	core.StatusUnchanged:   "already here",
	core.StatusSkipped:     "kept local",
	core.StatusOverwritten: "overwrite",
	core.StatusConflict:    "conflict",
}

func (a *app) viewSessions(c *ui.Context, t *ui.Theme, sessions []core.ImportedSession) {
	cols := []ui.TableColumn{
		{Title: "Session"},
		{Title: "Last activity", Width: 150},
		{Title: "Status", Width: 110},
	}
	ui.Table(c, &a.sessions, cols, len(sessions), func(row, col int) {
		s := sessions[row]
		switch col {
		case 0:
			title := s.Title
			if title == "" {
				title = s.SessionID
			}
			ui.Text(c, title).SingleLine()
		case 1:
			if s.Last != nil {
				ui.Text(c, s.Last.Local().Format("2 Jan 2006 15:04")).TextColor(t.TextMuted)
			}
		case 2:
			txt := ui.Text(c, statusLabels[s.Status])
			switch s.Status {
			case core.StatusConflict:
				txt.TextColor(t.Danger)
			case core.StatusImported, core.StatusOverwritten:
				txt.TextColor(t.Success)
			default:
				txt.TextColor(t.TextMuted)
			}
		}
	}).Grow(1)
}

func (a *app) viewDone(c *ui.Context, t *ui.Theme) {
	res := a.result
	ui.Column(c).Grow(1).Center().Gap(12).Children(func() {
		switch {
		case errors.Is(a.err, context.Canceled):
			ui.Text(c, "Import interrupted").FontSize(18).Bold()
			written := 0
			if res != nil {
				written = res.FilesWritten
			}
			ui.Text(c, fmt.Sprintf("%s written before stopping. Importing the package again completes the job.", plural(written, "file"))).
				Wrap().TextColor(t.TextMuted)
		case a.err != nil:
			ui.Text(c, "Import failed").FontSize(18).Bold()
			ui.Text(c, a.err.Error()).Wrap().TextColor(t.Danger)
		default:
			counts := map[string]int{}
			for _, s := range res.Sessions {
				counts[s.Status]++
			}
			ui.Text(c, "Landed ✓").FontSize(22).Bold().TextColor(t.Success)
			var parts []string
			for _, st := range []string{core.StatusImported, core.StatusOverwritten, core.StatusUnchanged, core.StatusSkipped} {
				if n := counts[st]; n > 0 {
					parts = append(parts, fmt.Sprintf("%d %s", n, statusLabels[st]))
				}
			}
			ui.Text(c, strings.Join(parts, " · ")).TextColor(t.TextMuted)
			ui.Text(c, "Resume them in "+res.TargetRoot+" with claude --resume").Wrap().TextColor(t.TextMuted)
			if res.BackupDir != "" {
				ui.Text(c, "Backup of what was overwritten: "+res.BackupDir).Wrap().FontSize(12).TextColor(t.TextMuted)
			}
		}
		if ui.Button(c.Key("again"), "Done").Clicked() {
			a.stage, a.pkg, a.man, a.plan, a.result, a.err = stageEmpty, "", nil, nil, nil, nil
		}
	})
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func size(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(b)/(1<<10))
	}
	return fmt.Sprintf("%d B", b)
}
