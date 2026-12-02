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

// makePackage exports a one-session project whose clone is root.
func makePackage(t *testing.T, root string) string {
	t.Helper()
	write := func(p, data string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, ".git", "config"), "[remote \"origin\"]\n\turl = git@github.com:someone/demo.git\n")
	home := core.Home{Dir: filepath.Join(t.TempDir(), ".claude")}
	dir := filepath.Join(home.ProjectsDir(), core.EncodeProjectPath(root))
	cwd := strings.ReplaceAll(root, `\`, `\\`)
	write(filepath.Join(dir, sessionID+".jsonl"),
		`{"type":"user","cwd":"`+cwd+`","timestamp":"2026-11-30T10:00:00Z","message":{"role":"user","content":"hello"}}`+"\n"+
			`{"type":"ai-title","aiTitle":"Fix the parser"}`+"\n")
	p, err := core.LoadProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	p.Remote = "git@github.com:someone/demo.git"
	p.RemoteID = core.NormalizeRemote(p.Remote)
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
	h.tt = ui.NewTester(h.a.view, 760, 540)
	return h
}

// settle applies updates until the app is no longer busy, then redraws.
func (h *harness) settle() {
	h.t.Helper()
	deadline := time.After(10 * time.Second)
	for h.a.stage == stageChecking || h.a.stage == stageImporting {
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

func (h *harness) click(s string) {
	h.t.Helper()
	if err := h.tt.Click(s); err != nil {
		h.t.Fatal(err)
	}
	h.settle()
}

func TestDropPreviewImport(t *testing.T) {
	root := filepath.Join(t.TempDir(), "demo")
	pkg := makePackage(t, root)
	dst := core.Home{Dir: filepath.Join(t.TempDir(), "claude-dst")}
	h := newHarness(t, dst)
	h.want("Drop an .aipt package here")

	// Not a package.
	if !h.tt.DropFiles(380, 270, filepath.Join(t.TempDir(), "notes.txt")) {
		t.Fatal("the window did not take the dropped file")
	}
	h.settle()
	h.want("notes.txt is not an .aipt package")

	// Nothing known about the project here: the app asks for the folder.
	h.tt.DropFiles(380, 270, pkg)
	h.settle()
	// The header already shows where the package comes from.
	h.want("demo", "1 session · github.com/someone/demo", "Where is the project on this machine?", "Choose the folder…")

	// As the folder dialog would.
	h.a.target = root
	h.a.load(pkg)
	h.settle()
	h.want("Fix the parser", "new", "Import")
	if _, err := os.Stat(dst.Dir); !os.IsNotExist(err) {
		t.Fatal("the preview wrote to the Claude home")
	}

	h.click("Import")
	h.want("Landed ✓", "1 new")
	if _, err := os.Stat(filepath.Join(dst.ProjectsDir(), core.EncodeProjectPath(root), sessionID+".jsonl")); err != nil {
		t.Fatal(err)
	}

	// Again: the clone is now known, the session is already there.
	h.click("Done")
	h.tt.DropFiles(380, 270, pkg)
	h.settle()
	h.want("Fix the parser", "already here", "Everything in this package is already here")
	if err := h.tt.Click("Import"); err == nil && h.a.stage == stageImporting {
		t.Fatal("import started with nothing to import")
	}
}

func TestConflictNeedsAPolicy(t *testing.T) {
	root := filepath.Join(t.TempDir(), "demo")
	pkg := makePackage(t, root)
	dst := core.Home{Dir: filepath.Join(t.TempDir(), "claude-dst")}
	local := filepath.Join(dst.ProjectsDir(), core.EncodeProjectPath(root), sessionID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		t.Fatal(err)
	}
	cwd := strings.ReplaceAll(root, `\`, `\\`)
	if err := os.WriteFile(local, []byte(`{"type":"user","cwd":"`+cwd+`","message":{"role":"user","content":"continued here"}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, dst)
	h.a.target = root
	h.a.pkg = pkg
	h.a.load(pkg)
	h.settle()
	h.want("conflict", "If a session differs:", "1 session changed here too: choose skip (keep yours) or overwrite (a backup is kept).")
	if err := h.tt.Click("Import"); err == nil && h.a.stage == stageImporting {
		t.Fatal("import started with an unresolved conflict")
	}

	h.a.policy = string(core.ConflictSkip)
	h.tt.Frame()
	h.click("Import")
	h.want("Landed ✓", "1 kept local")
	if data, _ := os.ReadFile(local); !strings.Contains(string(data), "continued here") {
		t.Error("skip replaced the local session")
	}
}
