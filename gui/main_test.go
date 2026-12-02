package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/kojak8791/aiport/internal/core"
)

const sessionID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

func write(t *testing.T, p, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// addProject creates a clone at root (with an origin remote unless empty)
// and, under home, a session in it with the given title, last active at ts.
func addProject(t *testing.T, home core.Home, root, remote, id, title, ts string) string {
	t.Helper()
	if remote != "" {
		write(t, filepath.Join(root, ".git", "config"), "[remote \"origin\"]\n\turl = "+remote+"\n")
	} else if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home.ProjectsDir(), core.EncodeProjectPath(root))
	cwd := strings.ReplaceAll(root, `\`, `\\`)
	write(t, filepath.Join(dir, id+".jsonl"),
		`{"type":"user","cwd":"`+cwd+`","timestamp":"`+ts+`","message":{"role":"user","content":"hello from `+title+`"}}`+"\n"+
			`{"type":"assistant","cwd":"`+cwd+`","timestamp":"`+ts+`","requestId":"r1","message":{"id":"m1","model":"claude-opus-5-5","content":[{"type":"text","text":"hi, I am Claude"}],"usage":{"input_tokens":1200,"output_tokens":300}}}`+"\n"+
			`{"type":"ai-title","aiTitle":"`+title+`"}`+"\n")
	return dir
}

// makePackage exports a one-session project whose clone is root.
func makePackage(t *testing.T, root string) string {
	t.Helper()
	home := core.Home{Dir: filepath.Join(t.TempDir(), ".claude")}
	dir := addProject(t, home, root, "git@github.com:someone/demo.git", sessionID, "Fix the parser", "2026-11-30T10:00:00Z")
	p, err := core.LoadProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "demo.aipt")
	if _, err := core.Export(context.Background(), core.ExportOptions{Home: home, Project: p, Output: out}); err != nil {
		t.Fatal(err)
	}
	return out
}

// harness runs the app's view headlessly; the work the app starts reports
// to a queue that settle applies, as the main thread would.
type harness struct {
	t       *testing.T
	a       *app
	tt      *ui.Tester
	updates chan func()
}

func newHarness(t *testing.T, home core.Home) *harness {
	h := &harness{t: t, a: newApp(home), updates: make(chan func(), 1024)}
	h.a.update = func(fn func()) { h.updates <- fn }
	h.a.claudeVersion = func() string { return "9.9.9" }
	h.tt = ui.NewTester(h.a.view, 1100, 720)
	h.a.refresh() // as the window does when it opens
	h.settle()
	return h
}

func (h *harness) working() bool {
	return h.a.busy() || h.a.loading || h.a.tr != nil && h.a.tr.loading
}

// settle applies updates until no work runs, then redraws.
func (h *harness) settle() {
	h.t.Helper()
	deadline := time.After(10 * time.Second)
	for h.working() {
		select {
		case fn := <-h.updates:
			fn()
		case <-deadline:
			h.t.Fatal("the app is still busy")
		}
	}
	h.tt.Frame()
}

func (h *harness) want(texts ...string) {
	h.t.Helper()
	for _, s := range texts {
		if !h.tt.HasText(s) {
			h.t.Errorf("%q not shown; texts: %q", s, h.tt.Texts())
		}
	}
}

func (h *harness) dontWant(texts ...string) {
	h.t.Helper()
	for _, s := range texts {
		if h.tt.HasText(s) {
			h.t.Errorf("%q shown", s)
		}
	}
}

func (h *harness) click(s string) {
	h.t.Helper()
	if err := h.tt.Click(s); err != nil {
		h.t.Fatal(err)
	}
	h.settle()
}

func TestManagerListsProjectsAndClones(t *testing.T) {
	home := core.Home{Dir: filepath.Join(t.TempDir(), ".claude")}
	base := t.TempDir()
	remote := "https://github.com/someone/demo.git"
	addProject(t, home, filepath.Join(base, "demo"), remote, "11111111-0000-0000-0000-000000000001", "Newest work", "2026-12-01T10:00:00Z")
	addProject(t, home, filepath.Join(base, "demo-copy"), remote, "11111111-0000-0000-0000-000000000002", "Older work", "2026-11-01T10:00:00Z")
	addProject(t, home, filepath.Join(base, "notes"), "", "11111111-0000-0000-0000-000000000003", "Notes", "2026-10-01T10:00:00Z")
	if err := os.MkdirAll(filepath.Join(home.ProjectsDir(), "-empty-folder"), 0o755); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, home)
	// No click needed: the projects show as the window opens, the most
	// recent one selected.
	h.want("demo", "demo-copy", "notes", "Newest work", "github.com/someone/demo", "Also cloned in", filepath.Join(base, "demo-copy"))
	h.dontWant("-empty-folder", "Older work")

	// A clone is reached from the other.
	h.click(filepath.Join(base, "demo-copy"))
	h.want("Older work", "Also cloned in", filepath.Join(base, "demo"))

	// Without a remote, a project has no clones.
	h.a.selectProject(h.a.visible()[2].Dir)
	h.tt.Frame()
	h.want("Notes", "No git remote")
	h.dontWant("Also cloned in")

	// Folders without sessions only on request; the search filters.
	h.a.showEmpty = true
	h.tt.Frame()
	h.want("-empty-folder")
	h.a.query = "copy"
	h.tt.Frame()
	if vis := h.a.visible(); len(vis) != 1 || vis[0].Name != "demo-copy" {
		t.Errorf("search: %d projects", len(vis))
	}
}

func TestExportAndReadConversation(t *testing.T) {
	home := core.Home{Dir: filepath.Join(t.TempDir(), ".claude")}
	addProject(t, home, filepath.Join(t.TempDir(), "demo"), "git@github.com:someone/demo.git", sessionID, "Fix the parser", "2026-11-30T10:00:00Z")
	h := newHarness(t, home)
	p := h.a.project(h.a.selected)
	h.want("1.5k tokens", "opus-5-5")

	// As the save dialog would.
	out := filepath.Join(t.TempDir(), "out.aipt")
	h.a.startExport(p, nil, out)
	h.settle()
	h.want("Departed: 1 session in out.aipt", "Keep it private")
	m, err := core.ReadManifest(out)
	if err != nil {
		t.Fatal(err)
	}
	if m.Source.ClaudeVersion != "9.9.9" || len(m.Sessions) != 1 {
		t.Errorf("manifest: %+v", m.Source)
	}

	// Choose the session, then read it.
	h.click("Fix the parser")
	h.click("Read conversation")
	h.want("Fix the parser", "hello from Fix the parser", "hi, I am Claude", "Claude · opus-5-5")
	h.click("demo") // back
	h.want("Export project…")
}

func TestDropPreviewImport(t *testing.T) {
	root := filepath.Join(t.TempDir(), "demo")
	pkg := makePackage(t, root)
	dst := core.Home{Dir: filepath.Join(t.TempDir(), "claude-dst")}
	h := newHarness(t, dst)
	h.want("No Claude Code projects on this machine yet", "Drop an .aipt package here")

	// Not a package.
	if !h.tt.DropFiles(700, 360, filepath.Join(t.TempDir(), "notes.txt")) {
		t.Fatal("the window did not take the dropped file")
	}
	h.settle()
	h.want("notes.txt is not an .aipt package")

	// Nothing known about the project here: the app asks for the folder.
	h.tt.DropFiles(700, 360, pkg)
	h.settle()
	// The header already shows where the package comes from.
	h.want("Import · demo", "1 session · github.com/someone/demo", "Where is the project on this machine?", "Choose the folder…")

	// As the folder dialog would.
	h.a.target = root
	h.a.load(pkg)
	h.settle()
	h.want("Fix the parser", "new", "Import")
	if _, err := os.Stat(dst.Dir); !os.IsNotExist(err) {
		t.Fatal("the preview wrote to the Claude home")
	}

	h.click("Import")
	h.want("Landed", "1 new")
	if _, err := os.Stat(filepath.Join(dst.ProjectsDir(), core.EncodeProjectPath(root), sessionID+".jsonl")); err != nil {
		t.Fatal(err)
	}

	// Back to the manager, which now lists the project.
	h.click("Done")
	h.settle()
	h.want("demo", "Fix the parser", "Export project…")

	// Again: the clone is now known, the session is already there.
	h.tt.DropFiles(700, 360, pkg)
	h.settle()
	h.want("Fix the parser", "already here", "Everything in this package is already here")
	if err := h.tt.Click("Import"); err == nil && h.a.stage == stageImporting {
		t.Fatal("import started with nothing to import")
	}
	// Close resets the state while the preview is still being built.
	h.click("Close")
	h.want("Export project…")
}

func TestConflictNeedsAPolicy(t *testing.T) {
	root := filepath.Join(t.TempDir(), "demo")
	pkg := makePackage(t, root)
	dst := core.Home{Dir: filepath.Join(t.TempDir(), "claude-dst")}
	local := filepath.Join(dst.ProjectsDir(), core.EncodeProjectPath(root), sessionID+".jsonl")
	cwd := strings.ReplaceAll(root, `\`, `\\`)
	write(t, local, `{"type":"user","cwd":"`+cwd+`","message":{"role":"user","content":"continued here"}}`+"\n")

	h := newHarness(t, dst)
	h.a.target = root
	h.a.load(pkg)
	h.settle()
	h.want("conflict", "If a session differs:", "1 session changed here too: choose skip (keep yours) or overwrite (a backup is kept).")
	if err := h.tt.Click("Import"); err == nil && h.a.stage == stageImporting {
		t.Fatal("import started with an unresolved conflict")
	}

	h.a.policy = string(core.ConflictSkip)
	h.tt.Frame()
	h.click("Import")
	h.want("Landed", "1 kept local")
	if data, _ := os.ReadFile(local); !strings.Contains(string(data), "continued here") {
		t.Error("skip replaced the local session")
	}
}
