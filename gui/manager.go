package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/kojak8791/aiport/internal/claudecli"
	"github.com/kojak8791/aiport/internal/core"
)

// refresh reads the projects again, off the main thread. It is read-only.
func (a *app) refresh() {
	if a.loading {
		return
	}
	a.loading = true
	go func() {
		projects, err := core.Discover(a.home)
		a.update(func() {
			a.loading, a.loadErr = false, err
			if err != nil {
				return
			}
			a.projects = projects
			if a.project(a.selected) == nil || !a.listed(a.project(a.selected)) {
				a.selected = ""
				if vis := a.visible(); len(vis) > 0 {
					a.selectProject(vis[0].Dir)
				}
			}
		})
	}()
}

func (a *app) project(dir string) *core.Project {
	for _, p := range a.projects {
		if p.Dir == dir {
			return p
		}
	}
	return nil
}

func (a *app) selectProject(dir string) {
	if dir != a.selected {
		a.selected, a.sessionRow, a.sessions = dir, -1, ui.ListState{}
	}
}

// listed reports whether p shows in the sidebar: folders without sessions
// only on request.
func (a *app) listed(p *core.Project) bool {
	return len(p.Sessions) > 0 || a.showEmpty
}

// visible returns the projects the sidebar shows, filtered by the search.
func (a *app) visible() []*core.Project {
	q := strings.ToLower(strings.TrimSpace(a.query))
	var out []*core.Project
	for _, p := range a.projects {
		if !a.listed(p) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(p.Name), q) && !strings.Contains(strings.ToLower(p.Root), q) &&
			!strings.Contains(strings.ToLower(p.RemoteID), q) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// clonesOf returns the other folders where the same repository (same origin
// remote) has Claude Code sessions. A folder name alone is not enough to
// call two projects clones.
func (a *app) clonesOf(p *core.Project) []*core.Project {
	if p.RemoteID == "" {
		return nil
	}
	var out []*core.Project
	for _, o := range a.projects {
		if o != p && strings.EqualFold(o.RemoteID, p.RemoteID) {
			out = append(out, o)
		}
	}
	return out
}

func (a *app) viewManager(c *ui.Context, t *ui.Theme) {
	ui.Split(c, &a.sidebarW, func() { a.viewSidebar(c, t) }, func() { a.viewDetail(c, t) }).Fill()
}

func (a *app) viewSidebar(c *ui.Context, t *ui.Theme) {
	ui.Column(c).Fill().Padding(12).Gap(10).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icExport).FontSize(18).TextColor(t.Accent)
			ui.Text(c, "aiport").FontSize(18).Bold().Grow(1)
			if ui.Button(c.Key("import-pkg"), "").Label("Import a package…").Tooltip("Import a package…").Children(func() {
				ui.Icon(c, icImport)
			}).Clicked() {
				a.choosePackage()
			}
			if ui.Button(c.Key("refresh"), "").Label("Refresh").Tooltip("Refresh").Disabled(a.loading).Children(func() {
				ui.Icon(c, icRefresh)
			}).Clicked() {
				a.refresh()
			}
		})
		ui.SearchField(c, &a.query).Label("Search projects")

		vis := a.visible()
		sel := a.selected
		if ui.Sidebar(c, &sel, func() {
			for _, p := range vis {
				ic := icRepo
				if !p.RootExists {
					ic = icMissing
				}
				ui.SidebarItem(c, p.Dir, ic, p.Name).Tooltip(p.Root).Children(func() {
					if n := len(a.clonesOf(p)); n > 0 {
						ui.Icon(c, icClones).FontSize(12).TextColor(t.TextMuted).Tooltip(fmt.Sprintf("Cloned in %d folders", n+1))
					}
					ui.Badge(c, fmt.Sprint(len(p.Sessions)))
				})
			}
		}).Grow(1).Changed() {
			a.selectProject(sel)
		}
		switch {
		case a.loading && len(a.projects) == 0:
			ui.Row(c).Gap(8).Children(func() {
				ui.Spinner(c)
				ui.Text(c, "Reading the projects…").TextColor(t.TextMuted)
			})
		case a.loadErr != nil:
			iconText(c, icError, a.loadErr.Error()).TextColor(t.Danger)
		}
		ui.Checkbox(c, &a.showEmpty, "Show folders without sessions").FontSize(12)
		ui.Text(c, a.home.ProjectsDir()).FontSize(11).TextColor(t.TextMuted).SingleLine().Tooltip("Claude Code data folder")
	})
}

func (a *app) viewDetail(c *ui.Context, t *ui.Theme) {
	p := a.project(a.selected)
	ui.Column(c).Fill().Padding(24).Gap(14).Children(func() {
		if a.notice != "" {
			notice := a.notice
			ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(8, 12).Radius(8).Background(t.Surface).Children(func() {
				ui.Icon(c, icInfo).TextColor(t.Warning)
				ui.Text(c, notice).Grow(1)
				if ui.Button(c.Key("notice-close"), "").Label("Dismiss").Children(func() { ui.Icon(c, icClose) }).Clicked() {
					a.notice = ""
				}
			})
		}
		if p == nil {
			a.viewNoProject(c, t)
			return
		}
		a.viewProjectHeader(c, t, p)
		a.viewProjectActions(c, t, p)
		a.viewProjectSessions(c, t, p)
	})
}

func (a *app) viewNoProject(c *ui.Context, t *ui.Theme) {
	ui.Column(c).Grow(1).Center().Gap(12).Children(func() {
		switch {
		case a.loading:
			ui.Spinner(c)
		case len(a.projects) == 0:
			ui.Icon(c, icSessions).FontSize(40).TextColor(t.TextMuted)
			ui.Text(c, "No Claude Code projects on this machine yet").FontSize(18).Bold()
		default:
			ui.Text(c, "Choose a project").FontSize(18).Bold()
		}
		ui.Text(c, "Drop an .aipt package here to import it.").TextColor(t.TextMuted)
		if iconButton(c, "open", icImport, "Import a package…", false).Clicked() {
			a.choosePackage()
		}
	})
}

func (a *app) viewProjectHeader(c *ui.Context, t *ui.Theme, p *core.Project) {
	ui.Row(c).Gap(14).AlignItems(ui.Center).Children(func() {
		ic := icRepo
		if !p.RootExists {
			ic = icMissing
		}
		ui.Icon(c, ic).FontSize(32).TextColor(t.Accent)
		ui.Column(c).Gap(2).Grow(1).Children(func() {
			ui.Text(c, p.Name).FontSize(24).Bold().SingleLine()
			ui.Text(c, p.Root).TextColor(t.TextMuted).SingleLine().Selectable()
		})
		if p.RootExists {
			if iconButton(c, "reveal", icReveal, "Show in Finder", false).Clicked() {
				_ = mygo.Shell.OpenPath(p.Root)
			}
		}
	})
	if !p.RootExists {
		iconText(c, icMissing, "This folder no longer exists here: its sessions can still be exported.").TextColor(t.Warning)
	}
	if p.RemoteID != "" {
		iconText(c, icRemote, p.RemoteID).TextColor(t.TextMuted)
	} else {
		iconText(c, icRemote, "No git remote: on import the project is matched by its folder name").TextColor(t.TextMuted)
	}
	if clones := a.clonesOf(p); len(clones) > 0 {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			iconText(c, icClones, "Also cloned in").TextColor(t.TextMuted)
			for _, o := range clones {
				if ui.Button(c.Key("clone-"+o.Dir), o.Root).Tooltip(plural(len(o.Sessions), "session")).Clicked() {
					a.selectProject(o.Dir)
				}
			}
		})
	}
	ui.Row(c).Gap(18).AlignItems(ui.Center).Children(func() {
		iconText(c, icSessions, plural(len(p.Sessions), "session"))
		if p.Last != nil {
			iconText(c, icClock, when(p.Last))
		}
		iconText(c, icTokens, tokens(p.Tokens.Total())+" tokens").Tooltip(fmt.Sprintf(
			"input %s · output %s · cache write %s · cache read %s",
			tokens(p.Tokens.Input), tokens(p.Tokens.Output), tokens(p.Tokens.CacheCreation), tokens(p.Tokens.CacheRead)))
		iconText(c, icSize, size(p.Size))
		if p.MemoryFiles > 0 {
			iconText(c, icMemory, plural(p.MemoryFiles, "memory file"))
		}
	})
	if len(p.Models) > 0 {
		iconText(c, icModel, shortModels(p.Models)).TextColor(t.TextMuted)
	}
}

// selectedSession returns the session chosen in the table, if any.
func (a *app) selectedSession(p *core.Project) *core.SessionInfo {
	if a.sessionRow >= 0 && a.sessionRow < len(p.Sessions) {
		return p.Sessions[a.sessionRow]
	}
	return nil
}

func (a *app) viewProjectActions(c *ui.Context, t *ui.Theme, p *core.Project) {
	s := a.selectedSession(p)
	ex := a.export
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		if iconButton(c, "export", icExport, "Export project…", true).Disabled(ex.running || len(p.Sessions) == 0).Clicked() {
			a.chooseExport(p, nil)
		}
		if iconButton(c, "export-one", icExport, "Export session…", false).Disabled(ex.running || s == nil).Clicked() {
			a.chooseExport(p, s)
		}
		if iconButton(c, "read", icRead, "Read conversation", false).Disabled(s == nil).Clicked() {
			a.openTranscript(p, s)
		}
	})
	if ex.project != p.Dir {
		return
	}
	switch {
	case ex.running:
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(4).Grow(1).Children(func() { progressBar(c, ex.progress, "Exporting", 0) })
			if iconButton(c, "export-cancel", icClose, "Cancel", false).Disabled(ex.cancel == nil).Clicked() {
				ex.cancel()
			}
		})
	case errors.Is(ex.err, context.Canceled):
		iconText(c, icInfo, "Export cancelled: no package was written.").TextColor(t.TextMuted)
	case ex.err != nil:
		iconText(c, icError, "Export failed: "+ex.err.Error()).TextColor(t.Danger)
	case ex.result != nil:
		res := ex.result
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			iconText(c, icOK, fmt.Sprintf("Departed: %s in %s (%s)", plural(len(res.Manifest.Sessions), "session"), filepath.Base(res.Output), size(res.Size))).
				TextColor(t.Success)
			if ui.Button(c.Key("export-reveal"), "").Label("Show the package").Tooltip(res.Output).Children(func() { ui.Icon(c, icReveal) }).Clicked() {
				mygo.Shell.ShowItemInFolder(res.Output)
			}
		})
		iconText(c, icInfo, "Keep it private: it may contain secrets from your sessions.").FontSize(12).TextColor(t.TextMuted)
	}
}

func (a *app) viewProjectSessions(c *ui.Context, t *ui.Theme, p *core.Project) {
	sessions := p.Sessions
	cols := []ui.TableColumn{
		{Title: "Session"},
		{Title: "Branch", Width: 130},
		{Title: "Models", Width: 150},
		{Title: "Tokens", Width: 80, Align: ui.End},
		{Title: "Size", Width: 80, Align: ui.End},
		{Title: "Last activity", Width: 140},
	}
	a.sessions.Selected = &a.sessionRow
	tb := ui.Table(c, &a.sessions, cols, len(sessions), func(row, col int) {
		s := sessions[row]
		switch col {
		case 0:
			title := s.Title
			if title == "" {
				title = s.ID
			}
			ui.Text(c, title).SingleLine().Tooltip(s.ID)
		case 1:
			if s.GitBranch != "" {
				iconText(c, icBranch, s.GitBranch).TextColor(t.TextMuted)
			}
		case 2:
			ui.Text(c, shortModels(s.Models)).SingleLine().TextColor(t.TextMuted)
		case 3:
			ui.Text(c, tokens(s.Tokens.Total())).TextColor(t.TextMuted)
		case 4:
			ui.Text(c, size(s.Size)).TextColor(t.TextMuted)
		case 5:
			ui.Text(c, when(s.Last)).TextColor(t.TextMuted)
		}
	}).Grow(1)
	tb.Children(func() {
		if len(sessions) == 0 {
			ui.Text(c, "No sessions in this folder.").TextColor(t.TextMuted).Padding(12)
		}
	})
	if tb.Submitted() {
		if s := a.selectedSession(p); s != nil {
			a.openTranscript(p, s)
		}
	}
}

// exportState follows one export at a time.
type exportState struct {
	project  string // Dir of the exported project
	running  bool
	progress core.Progress
	cancel   context.CancelFunc
	result   *core.ExportResult
	err      error
}

// chooseExport asks where to save the package, then exports the project, or
// only session s if not nil.
func (a *app) chooseExport(p *core.Project, s *core.SessionInfo) {
	name := fmt.Sprintf("%s-%s%s", safeFileName(p.Name), time.Now().Format("20060102-150405"), core.PackageExt)
	dir, _ := os.UserHomeDir()
	if d := filepath.Join(dir, "Desktop"); isDir(d) {
		dir = d
	}
	go func() {
		out, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent: a.win, Title: "Export " + p.Name, DefaultPath: filepath.Join(dir, name),
			Message: "The package can contain secrets from your sessions: keep it private, never put it in git.",
			Filters: []mygo.FileFilter{{Name: "aiport package", Extensions: []string{"aipt"}}},
		})
		if err != nil || out == "" {
			return
		}
		a.update(func() { a.startExport(p, s, out) })
	}()
}

// startExport writes the package to out in a goroutine.
func (a *app) startExport(p *core.Project, s *core.SessionInfo, out string) {
	if filepath.Ext(out) == "" {
		out += core.PackageExt
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.export = exportState{project: p.Dir, running: true, cancel: cancel}
	opts := core.ExportOptions{
		Home: a.home, Project: p, Output: out, AiportVersion: version,
		Progress: func(pr core.Progress) { a.update(func() { a.export.progress = pr }) },
	}
	if s != nil {
		opts.SessionIDs = []string{s.ID}
	}
	go func() {
		opts.ClaudeVersion = a.claudeVersion()
		res, err := core.Export(ctx, opts)
		a.update(func() {
			cancel()
			a.export.running, a.export.cancel, a.export.result, a.export.err = false, nil, res, err
		})
	}()
}

func detectClaudeVersion() string {
	cli := claudecli.Detect()
	if !cli.Available() {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	v, _ := cli.Version(ctx)
	return v
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}
