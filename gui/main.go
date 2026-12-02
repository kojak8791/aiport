// Command aiport-gui is the desktop interface of aiport: a manager of the
// Claude Code projects on this machine, which exports their sessions,
// imports .aipt packages dropped on the window and shows conversations.
//
// It is a separate module so that the command-line tool keeps no
// dependencies: the logic is the same internal/core.
package main

import (
	"context"
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/kojak8791/aiport/internal/core"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

type app struct {
	win  *mygo.Window
	home core.Home
	// update runs fn on the main thread and redraws: win.Update, replaced
	// in tests.
	update func(fn func())
	// claudeVersion returns the version of the installed Claude Code, for
	// the manifest of exported packages; replaced in tests.
	claudeVersion func() string

	// Projects (manager.go).
	loading    bool
	loadErr    error
	projects   []*core.Project
	selected   string // Dir of the selected project
	query      string
	showEmpty  bool
	sidebarW   float32
	sessionRow int
	sessions   ui.ListState
	export     exportState
	notice     string // a message shown above the project, e.g. a wrong file dropped

	// Import of a package (importflow.go): active unless stage is stageNone.
	stage    stage
	pkg      string
	man      *core.Manifest
	target   string
	policy   string
	plan     *core.ImportResult
	err      error
	result   *core.ImportResult
	progress core.Progress
	cancel   context.CancelFunc
	planRows ui.ListState

	// Conversation shown (transcript.go), nil when none.
	tr *transcriptState
}

func main() {
	home, err := core.DefaultHome()
	if err != nil {
		log.Fatal(err)
	}
	// A packaged app knows its version (mygo.json, or mygo build -version).
	if v := mygo.App.Version(); version == "dev" && v != "" {
		version = v
	}
	a := newApp(home)
	mygo.App.WhenReady(func() {
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:     "aiport",
			Width:     1100,
			Height:    720,
			MinWidth:  760,
			MinHeight: 480,
			Content:   ui.View(a.view),
		})
		a.update = a.win.Update
		a.refresh()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func newApp(home core.Home) *app {
	return &app{
		home:          home,
		policy:        string(core.ConflictFail),
		sidebarW:      280,
		sessionRow:    -1,
		claudeVersion: detectClaudeVersion,
	}
}

// busy reports whether work is running that a dropped package must not
// interrupt.
func (a *app) busy() bool {
	return a.stage == stageChecking || a.stage == stageImporting || a.export.running
}

func (a *app) view(c *ui.Context) {
	t := c.Theme()
	root := ui.Column(c).Fill()
	if !a.busy() {
		// The whole window takes a dropped package.
		if files := root.DroppedFiles(); len(files) > 0 {
			a.tr = nil
			a.load(files[0])
		}
		if root.FileDragOver() {
			root.Background(t.Surface)
		}
	}
	root.Children(func() {
		switch {
		case a.stage != stageNone:
			a.viewImport(c, t)
		case a.tr != nil:
			a.viewTranscript(c, t)
		default:
			a.viewManager(c, t)
		}
	})
}

// iconText shows an icon followed by a text, in a row.
func iconText(c *ui.Context, svg *ui.SVG, text string) ui.Element {
	return ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, svg)
		ui.Text(c, text).SingleLine()
	})
}

// iconButton is a button with an icon before its label.
func iconButton(c *ui.Context, key string, svg *ui.SVG, label string, primary bool) ui.Element {
	var b ui.Element
	if primary {
		b = ui.PrimaryButton(c.Key(key), "")
	} else {
		b = ui.Button(c.Key(key), "")
	}
	return b.Label(label).Children(func() {
		ui.Icon(c, svg)
		ui.Text(c, label).SingleLine()
	})
}
