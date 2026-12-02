package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/kojak8791/aiport/internal/core"
)

type stage int

const (
	stageNone      stage = iota // no import in progress: the manager shows
	stageChecking               // verifying the package and planning the import
	stagePreview                // showing what the import would do
	stageImporting              // writing
	stageDone                   // showing the result
)

var policies = []string{string(core.ConflictFail), string(core.ConflictSkip), string(core.ConflictOverwrite)}

// load starts checking a package: dry run of the import, off the main thread.
func (a *app) load(pkg string) {
	if !strings.EqualFold(filepath.Ext(pkg), core.PackageExt) {
		a.notice = fmt.Sprintf("%s is not an %s package", filepath.Base(pkg), core.PackageExt)
		return
	}
	a.notice = ""
	if pkg != a.pkg {
		a.target, a.man = "", nil
	}
	a.pkg, a.plan, a.err, a.result = pkg, nil, nil, nil
	a.planRows = ui.ListState{}
	a.runImport(stageChecking, true)
}

// closeImport goes back to the manager; after an import the projects are
// read again, as they changed.
func (a *app) closeImport() {
	wrote := a.result != nil && a.result.FilesWritten > 0
	a.stage, a.pkg, a.man, a.plan, a.result, a.err = stageNone, "", nil, nil, nil, nil
	if wrote {
		a.refresh()
	}
}

// runImport executes the import (or its dry run) in a goroutine, reporting
// progress to the window, and moves to the next stage when it ends.
func (a *app) runImport(st stage, dryRun bool) {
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

func (a *app) viewImport(c *ui.Context, t *ui.Theme) {
	ui.Column(c).Fill().Padding(24).Gap(16).Children(func() {
		a.viewImportHeader(c, t)
		switch a.stage {
		case stageChecking:
			a.viewImportProgress(c, "Checking the package")
		case stagePreview:
			a.viewPreview(c, t)
		case stageImporting:
			a.viewImportProgress(c, "Importing")
		case stageDone:
			a.viewDone(c, t)
		}
	})
}

// viewImportHeader shows where the package comes from.
func (a *app) viewImportHeader(c *ui.Context, t *ui.Theme) {
	m := a.manifest()
	ui.Row(c).Gap(14).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icImport).FontSize(30).TextColor(t.Accent)
		ui.Column(c).Gap(4).Grow(1).Children(func() {
			name := filepath.Base(a.pkg)
			if m != nil {
				name = m.Source.ProjectName
			}
			ui.Text(c, "Import · "+name).FontSize(22).Bold()
			if m != nil {
				src := fmt.Sprintf("From %s (%s/%s) · %s · %s",
					m.Source.Hostname, m.Source.OS, m.Source.Arch, m.CreatedAt.Local().Format("2 Jan 2006 15:04"), plural(len(m.Sessions), "session"))
				if m.Source.GitRemoteID != "" {
					src += " · " + m.Source.GitRemoteID
				}
				ui.Text(c, src).TextColor(t.TextMuted)
			}
			iconText(c, icPackage, a.pkg).FontSize(12).TextColor(t.TextMuted)
		})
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

// pending reports whether importing plan would write anything with policy:
// new or conflicting sessions, new memory files, or memory files that differ
// here when the policy is overwrite.
func pending(plan *core.ImportResult, policy string) bool {
	for _, s := range plan.Sessions {
		if s.Status != core.StatusUnchanged {
			return true
		}
	}
	for _, m := range plan.Memory {
		switch m.Status {
		case core.StatusUnchanged:
		case core.StatusKeptLocal:
			if policy == string(core.ConflictOverwrite) {
				return true
			}
		default:
			return true
		}
	}
	return false
}

var phaseNames = map[core.Phase]string{
	core.PhaseExport:  "Packing the sessions",
	core.PhaseVerify:  "Verifying the files of the package",
	core.PhaseCompare: "Comparing with the sessions already here",
	core.PhaseWrite:   "Writing the sessions",
}

// progressBar shows a progress event as a bar and a line of detail.
func progressBar(c *ui.Context, p core.Progress, label string, width float32) {
	frac := -1.0
	if p.TotalBytes > 0 {
		frac = min(float64(p.Bytes)/float64(p.TotalBytes), 1)
	}
	ui.Progress(c, frac).Width(width).Label(label)
	detail := phaseNames[p.Phase]
	if p.TotalFiles > 0 {
		detail += fmt.Sprintf(" · %d of %d files · %s of %s", p.Files, p.TotalFiles, size(p.Bytes), size(p.TotalBytes))
	}
	ui.Text(c, detail).FontSize(12).TextColor(c.Theme().TextMuted)
}

func (a *app) viewImportProgress(c *ui.Context, title string) {
	ui.Column(c).Grow(1).Center().Gap(12).Children(func() {
		ui.Text(c, title).FontSize(18).Bold()
		progressBar(c, a.progress, title, 420)
		if iconButton(c, "cancel", icClose, "Cancel", false).Disabled(a.cancel == nil).Clicked() {
			a.cancel()
		}
	})
}

func (a *app) viewPreview(c *ui.Context, t *ui.Theme) {
	if a.err != nil {
		a.viewPlanError(c, t)
		return
	}
	// Everything this frame shows comes from these locals: a button below
	// (Close) resets the app's state while the frame is still being built.
	plan, policy := a.plan, a.policy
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
	todo := pending(plan, policy)

	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icRepo).TextColor(t.TextMuted)
		ui.Text(c, "Into").TextColor(t.TextMuted)
		ui.Text(c, plan.TargetRoot).Bold().SingleLine().Grow(1)
		if iconButton(c, "target", icReveal, "Change…", false).Clicked() {
			a.chooseTarget()
		}
	})
	a.viewPlanSessions(c, t, plan.Sessions)
	if len(plan.Memory) > 0 {
		msg := "Project memory: " + plural(len(plan.Memory), "file")
		if keptLocal > 0 {
			msg += fmt.Sprintf(", %d differ here and will be kept as they are (overwrite replaces them, with a backup)", keptLocal)
		}
		iconText(c, icMemory, msg).FontSize(12).TextColor(t.TextMuted)
	}
	for _, w := range plan.Warnings {
		iconText(c, icInfo, w.Message).FontSize(12).TextColor(t.Warning)
	}

	ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
		if conflicts > 0 || keptLocal > 0 {
			ui.Text(c, "If a session differs:").TextColor(t.TextMuted)
			ui.Select(c, &a.policy, policies).Label("Conflict policy").Width(140)
		}
		ui.Spacer(c)
		if iconButton(c, "clear", icClose, "Close", false).Clicked() {
			a.closeImport()
		}
		blocked := conflicts > 0 && policy == string(core.ConflictFail) || !todo
		if iconButton(c, "import", icImport, "Import", true).Disabled(blocked).Clicked() {
			a.target = plan.TargetRoot
			a.runImport(stageImporting, false)
		}
	})
	if !todo {
		iconText(c, icOK, "Everything in this package is already here: nothing to import.").FontSize(12).TextColor(t.TextMuted)
	}
	if conflicts > 0 && policy == string(core.ConflictFail) {
		ui.Text(c, plural(conflicts, "session")+" changed here too: choose skip (keep yours) or overwrite (a backup is kept).").
			Wrap().FontSize(12).TextColor(t.Danger)
	}
}

func (a *app) viewPlanError(c *ui.Context, t *ui.Theme) {
	err := a.err
	ui.Column(c).Grow(1).Center().Gap(12).Children(func() {
		var te *core.TargetError
		switch {
		case errors.As(err, &te):
			ui.Text(c, "Where is the project on this machine?").FontSize(18).Bold()
			msg := "No local clone of the project was found among the projects Claude Code knows here."
			if len(te.Candidates) > 0 {
				msg = "Several local clones of the project were found: choose one."
			}
			ui.Text(c, msg).Wrap().TextColor(t.TextMuted)
			for _, cand := range te.Candidates {
				if iconButton(c, "cand-"+cand, icRepo, cand, false).Clicked() {
					a.target = cand
					a.load(a.pkg)
				}
			}
			if iconButton(c, "target", icReveal, "Choose the folder…", true).Clicked() {
				a.chooseTarget()
			}
		case errors.Is(err, context.Canceled):
			ui.Text(c, "Check cancelled").FontSize(18).Bold()
			if iconButton(c, "retry", icRefresh, "Check again", false).Clicked() {
				a.load(a.pkg)
			}
		default:
			iconText(c, icError, "This package cannot be imported").FontSize(18).Bold().TextColor(t.Danger)
			ui.Text(c, err.Error()).Wrap().TextColor(t.Danger)
		}
		if iconButton(c, "clear", icClose, "Close", false).Clicked() {
			a.closeImport()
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

func (a *app) viewPlanSessions(c *ui.Context, t *ui.Theme, sessions []core.ImportedSession) {
	cols := []ui.TableColumn{
		{Title: "Session"},
		{Title: "Last activity", Width: 150},
		{Title: "Status", Width: 120},
	}
	ui.Table(c, &a.planRows, cols, len(sessions), func(row, col int) {
		s := sessions[row]
		switch col {
		case 0:
			title := s.Title
			if title == "" {
				title = s.SessionID
			}
			ui.Text(c, title).SingleLine()
		case 1:
			ui.Text(c, when(s.Last)).TextColor(t.TextMuted)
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
	res, err := a.result, a.err
	ui.Column(c).Grow(1).Center().Gap(12).Children(func() {
		switch {
		case errors.Is(err, context.Canceled):
			ui.Text(c, "Import interrupted").FontSize(18).Bold()
			written := 0
			if res != nil {
				written = res.FilesWritten
			}
			ui.Text(c, fmt.Sprintf("%s written before stopping. Importing the package again completes the job.", plural(written, "file"))).
				Wrap().TextColor(t.TextMuted)
		case err != nil:
			iconText(c, icError, "Import failed").FontSize(18).Bold().TextColor(t.Danger)
			ui.Text(c, err.Error()).Wrap().TextColor(t.Danger)
		default:
			counts := map[string]int{}
			for _, s := range res.Sessions {
				counts[s.Status]++
			}
			iconText(c, icOK, "Landed").FontSize(22).Bold().TextColor(t.Success)
			var parts []string
			for _, st := range []string{core.StatusImported, core.StatusOverwritten, core.StatusUnchanged, core.StatusSkipped} {
				if n := counts[st]; n > 0 {
					parts = append(parts, fmt.Sprintf("%d %s", n, statusLabels[st]))
				}
			}
			ui.Text(c, strings.Join(parts, " · ")).TextColor(t.TextMuted)
			iconText(c, icTerminal, "Resume them in "+res.TargetRoot+" with claude --resume").TextColor(t.TextMuted)
			if res.BackupDir != "" {
				ui.Text(c, "Backup of what was overwritten: "+res.BackupDir).Wrap().FontSize(12).TextColor(t.TextMuted)
			}
		}
		if iconButton(c, "again", icOK, "Done", true).Clicked() {
			a.closeImport()
		}
	})
}
