package core

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fixtureID = "11111111-2222-3333-4444-555555555555"

// setupSource builds a fake Windows Claude home containing the fixture.
func setupSource(t *testing.T) (Home, *Project) {
	t.Helper()
	home := Home{Dir: filepath.Join(t.TempDir(), ".claude")}
	pdir := filepath.Join(home.ProjectsDir(), "C--Users-dev-work-demo")
	data, err := os.ReadFile("../../testdata/windows-session.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(pdir, fixtureID+".jsonl"), data)
	mustWrite(t, filepath.Join(pdir, fixtureID, "subagents", "agent-x.jsonl"),
		[]byte(`{"type":"assistant","cwd":"C:\\Users\\dev\\work\\demo","message":{"id":"msg_S","model":"claude-haiku-5-5","usage":{"input_tokens":1,"output_tokens":2}}}`+"\n"))
	mustWrite(t, filepath.Join(pdir, fixtureID, "tool-results", "r1.txt"), []byte(`raw C:\Users\dev\work\demo\x`))
	mustWrite(t, filepath.Join(pdir, "memory", "note.md"), []byte("memo"))
	mustWrite(t, filepath.Join(home.FileHistoryDir(), fixtureID, "abc@v1"), []byte("old file content"))
	p, err := LoadProject(pdir)
	if err != nil {
		t.Fatal(err)
	}
	if p.Root != `C:\Users\dev\work\demo` {
		t.Fatalf("root = %q", p.Root)
	}
	p.Remote = "git@github.com:someone/demo.git"
	p.RemoteID = NormalizeRemote(p.Remote)
	return home, p
}

func mustWrite(t *testing.T, p string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func exportFixture(t *testing.T) (string, *Manifest) {
	t.Helper()
	home, p := setupSource(t)
	out := filepath.Join(t.TempDir(), "demo.aipt")
	res, err := Export(context.Background(), ExportOptions{Home: home, Project: p, Output: out, AiportVersion: "test", SourceOS: "windows"})
	if err != nil {
		t.Fatal(err)
	}
	// Record the Claude home the fixture paths refer to.
	rewriteManifestHome(t, out, `C:\Users\dev\.claude`)
	m, err := ReadManifest(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Manifest.Files) != 5 || res.Manifest.MemoryFiles() != 1 {
		t.Fatalf("files in package = %d, want 5 (1 memory): %+v", len(res.Manifest.Files), res.Manifest.Files)
	}
	if p.MemoryFiles != 1 || len(p.Extras) != 0 {
		t.Fatalf("memory files = %d, extras = %v", p.MemoryFiles, p.Extras)
	}
	return out, m
}

// rewriteManifestHome replaces source.claudeHome inside a package.
func rewriteManifestHome(t *testing.T, pkg, home string) {
	t.Helper()
	zr, err := zip.OpenReader(pkg)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range zr.File {
		rc, _ := f.Open()
		data, _ := io.ReadAll(rc)
		rc.Close()
		if f.Name == manifestName {
			m, err := decodeManifest(data)
			if err != nil {
				t.Fatal(err)
			}
			m.Source.ClaudeHome = home
			data = mustJSON(t, m)
		}
		w, _ := zw.Create(f.Name)
		w.Write(data)
	}
	zw.Close()
	zr.Close()
	if err := os.WriteFile(pkg, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestExportImportRoundTripToUnix(t *testing.T) {
	pkg, m := exportFixture(t)
	if m.FormatVersion != 1 || m.Source.ProjectRoot != `C:\Users\dev\work\demo` || m.Source.GitRemoteID != "github.com/someone/demo" {
		t.Fatalf("unexpected manifest: %+v", m.Source)
	}

	dst := Home{Dir: filepath.Join(t.TempDir(), "claude-mac")}
	target := filepath.Join(t.TempDir(), "demo")
	os.MkdirAll(target, 0o755)
	res, err := Import(context.Background(), ImportOptions{Home: dst, Package: pkg, TargetRoot: target, TargetOS: "darwin"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Sessions) != 1 || res.Sessions[0].Status != StatusImported {
		t.Fatalf("sessions = %+v", res.Sessions)
	}
	wantDir := filepath.Join(dst.ProjectsDir(), EncodeProjectPath(target))
	if res.TargetDir != wantDir {
		t.Errorf("target dir = %s, want %s", res.TargetDir, wantDir)
	}
	got, err := os.ReadFile(filepath.Join(wantDir, fixtureID+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(got)
	tgt := target // the target root is written as given; the remainder uses "/"
	for _, want := range []string{
		`"cwd":"` + jsonEsc(tgt) + `"`,
		`Look at ` + jsonEsc(tgt) + `/src/app/main.ts please`,
		`"file_path":"` + jsonEsc(tgt) + `/src/app/main.ts"`,
		`"cwd":"` + jsonEsc(tgt) + `/src"`, // lower-case drive letter variant
		`saved to ` + jsonEsc(tgt) + `/out/report.md`,
		`"src/app/main.ts":{`,                  // trackedFileBackups key
		`C:\\Users\\dev\\work\\demo-old\\x.ts`, // sibling folder untouched
		`C:\\Windows\\System32`,                // outside root untouched
		`Done <ok> & saved`,                    // no HTML escaping
		"this line is not json",                // malformed line kept
		`"futureField":{"z":1,"a":[1,2,3]}`,    // unknown fields kept
		jsonEsc(wantDir) + `/memory/note.md`,   // claude storage dir remapped
	} {
		if !strings.Contains(s, want) {
			t.Errorf("imported session lacks %q", want)
		}
	}
	if strings.Contains(s, `C:\\Users\\dev\\work\\demo\\`) || strings.Contains(s, `C:/Users/dev/work/demo/`) {
		t.Errorf("source root still present:\n%s", s)
	}
	// Same number of lines, same order.
	src, _ := os.ReadFile("../../testdata/windows-session.jsonl")
	if strings.Count(s, "\n") != strings.Count(string(src), "\n") {
		t.Error("line count changed")
	}
	// Session data and file history.
	sub, _ := os.ReadFile(filepath.Join(wantDir, fixtureID, "subagents", "agent-x.jsonl"))
	if !strings.Contains(string(sub), jsonEsc(tgt)) {
		t.Errorf("subagent not rewritten: %s", sub)
	}
	raw, _ := os.ReadFile(filepath.Join(wantDir, fixtureID, "tool-results", "r1.txt"))
	if string(raw) != `raw C:\Users\dev\work\demo\x` {
		t.Errorf("tool result should be copied verbatim: %s", raw)
	}
	if fh, _ := os.ReadFile(filepath.Join(dst.FileHistoryDir(), fixtureID, "abc@v1")); string(fh) != "old file content" {
		t.Errorf("file history = %q", fh)
	}
	memFile := filepath.Join(wantDir, "memory", "note.md")
	if b, _ := os.ReadFile(memFile); string(b) != "memo" {
		t.Errorf("memory not imported: %q", b)
	}
	if len(res.Memory) != 1 || res.Memory[0].Status != StatusImported || res.Memory[0].Path != "note.md" {
		t.Errorf("memory result = %+v", res.Memory)
	}

	// Importing again is a no-op.
	res, err = Import(context.Background(), ImportOptions{Home: dst, Package: pkg, TargetRoot: target, TargetOS: "darwin"})
	if err != nil || res.Sessions[0].Status != StatusUnchanged || res.Memory[0].Status != StatusUnchanged {
		t.Fatalf("re-import: %v %+v", err, res)
	}

	// Memory that differs locally is kept, and does not block the import.
	mustWrite(t, memFile, []byte("memo, updated on this machine"))
	res, err = Import(context.Background(), ImportOptions{Home: dst, Package: pkg, TargetRoot: target, TargetOS: "darwin"})
	if err != nil || res.Memory[0].Status != StatusKeptLocal {
		t.Fatalf("memory kept-local: %v %+v", err, res.Memory)
	}
	if b, _ := os.ReadFile(memFile); string(b) != "memo, updated on this machine" {
		t.Error("local memory must be kept")
	}
	// --no-memory ignores it entirely.
	res, err = Import(context.Background(), ImportOptions{Home: dst, Package: pkg, TargetRoot: target, TargetOS: "darwin", SkipMemory: true})
	if err != nil || len(res.Memory) != 0 {
		t.Fatalf("skip memory: %v %+v", err, res.Memory)
	}

	// Local changes => conflict, nothing written.
	local := filepath.Join(wantDir, fixtureID+".jsonl")
	mustWrite(t, local, append(got, []byte(`{"type":"user","note":"continued here"}`+"\n")...))
	_, err = Import(context.Background(), ImportOptions{Home: dst, Package: pkg, TargetRoot: target, TargetOS: "darwin"})
	var ce *ConflictError
	if !errors.As(err, &ce) {
		t.Fatalf("expected conflict, got %v", err)
	}
	if b, _ := os.ReadFile(local); !strings.Contains(string(b), "continued here") {
		t.Error("conflict must not modify the local session")
	}
	res, err = Import(context.Background(), ImportOptions{Home: dst, Package: pkg, TargetRoot: target, TargetOS: "darwin", Conflict: ConflictSkip})
	if err != nil || res.Sessions[0].Status != StatusSkipped {
		t.Fatalf("skip: %v %+v", err, res)
	}
	res, err = Import(context.Background(), ImportOptions{Home: dst, Package: pkg, TargetRoot: target, TargetOS: "darwin", Conflict: ConflictOverwrite, Now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)})
	if err != nil || res.Sessions[0].Status != StatusOverwritten {
		t.Fatalf("overwrite: %v %+v", err, res)
	}
	if b, _ := os.ReadFile(local); string(b) != s {
		t.Error("overwrite did not restore packaged content")
	}
	bk, err := os.ReadFile(filepath.Join(res.BackupDir, "projects", filepath.Base(wantDir), fixtureID+".jsonl"))
	if err != nil || !strings.Contains(string(bk), "continued here") {
		t.Errorf("backup missing: %v", err)
	}
	// Overwrite also replaces differing memory, keeping a backup.
	if res.Memory[0].Status != StatusOverwritten {
		t.Errorf("memory status on overwrite = %s", res.Memory[0].Status)
	}
	if b, _ := os.ReadFile(memFile); string(b) != "memo" {
		t.Error("memory not overwritten")
	}
	if b, _ := os.ReadFile(filepath.Join(res.BackupDir, "projects", filepath.Base(wantDir), "memory", "note.md")); string(b) != "memo, updated on this machine" {
		t.Errorf("memory backup = %q", b)
	}
	// No temp files left behind.
	filepath.WalkDir(dst.Dir, func(p string, d os.DirEntry, err error) error {
		if strings.HasSuffix(p, ".tmp") {
			t.Errorf("temp file left: %s", p)
		}
		return nil
	})
}

func TestDryRunWritesNothing(t *testing.T) {
	pkg, _ := exportFixture(t)
	// Same root, same home, same OS: the content must be byte-identical.
	tmp := t.TempDir()
	dst := Home{Dir: filepath.Join(tmp, "h")}
	res, err := Import(context.Background(), ImportOptions{Home: dst, Package: pkg, TargetRoot: tmp, TargetOS: "windows", DryRun: true})
	if err != nil || len(res.Sessions) != 1 {
		t.Fatalf("dry run: %v", err)
	}
	if _, err := os.Stat(res.TargetDir); err == nil {
		t.Error("dry run must not write")
	}
	rw, _ := buildRewriter(&Manifest{Source: SourceInfo{OS: "windows", ProjectRoot: `C:\Users\dev\work\demo`}}, dst, `C:\Users\dev\work\demo`, "", StyleWindows)
	if rw.Active() {
		t.Error("identity mapping should not rewrite")
	}
}

func TestImportDetectsTampering(t *testing.T) {
	pkg, _ := exportFixture(t)
	zr, _ := zip.OpenReader(pkg)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range zr.File {
		rc, _ := f.Open()
		data, _ := io.ReadAll(rc)
		rc.Close()
		if strings.HasSuffix(f.Name, ".jsonl") && !strings.Contains(f.Name, "subagents") {
			data = append(data, '\n')
		}
		w, _ := zw.Create(f.Name)
		w.Write(data)
	}
	zw.Close()
	zr.Close()
	os.WriteFile(pkg, buf.Bytes(), 0o644)
	dst := Home{Dir: filepath.Join(t.TempDir(), "h")}
	_, err := Import(context.Background(), ImportOptions{Home: dst, Package: pkg, TargetRoot: t.TempDir(), TargetOS: "darwin"})
	var hm *HashMismatchError
	if !errors.As(err, &hm) {
		t.Fatalf("expected hash mismatch, got %v", err)
	}
	if _, err := os.Stat(dst.Dir); err == nil {
		t.Error("nothing should be written for a corrupted package")
	}
}

func TestValidatePackagePath(t *testing.T) {
	ok := []ManifestFile{
		{Path: "sessions/abc.jsonl", Kind: KindSession, SessionID: "abc"},
		{Path: "sessions/abc/subagents/a.jsonl", Kind: KindSessionData, SessionID: "abc"},
		{Path: "file-history/abc/x@v1", Kind: KindFileHistory, SessionID: "abc"},
		{Path: "project/memory/MEMORY.md", Kind: KindMemory},
		{Path: "project/memory/sub/note.md", Kind: KindMemory},
	}
	for _, f := range ok {
		if err := validatePackagePath(f); err != nil {
			t.Errorf("%s: %v", f.Path, err)
		}
	}
	bad := []ManifestFile{
		{Path: "sessions/../../evil.jsonl", Kind: KindSession, SessionID: "abc"},
		{Path: "sessions/abc/../../x", Kind: KindSessionData, SessionID: "abc"},
		{Path: "/etc/passwd", Kind: KindSessionData, SessionID: "abc"},
		{Path: `sessions\abc\x`, Kind: KindSessionData, SessionID: "abc"},
		{Path: "sessions/other/x", Kind: KindSessionData, SessionID: "abc"},
		{Path: "file-history/abc/C:/x", Kind: KindFileHistory, SessionID: "abc"},
		{Path: "sessions/..jsonl", Kind: KindSession, SessionID: ".."},
		{Path: "project/memory/../../../x", Kind: KindMemory},
		{Path: "project/other/x", Kind: KindMemory},
		{Path: "project/memory/x", Kind: KindMemory, SessionID: "abc"},
		{Path: "sessions/abc.jsonl", Kind: KindSession},
	}
	for _, f := range bad {
		if err := validatePackagePath(f); err == nil {
			t.Errorf("%s should be rejected", f.Path)
		}
	}
}

func TestFindTargetRootByRemote(t *testing.T) {
	m := &Manifest{Source: SourceInfo{GitRemoteID: "github.com/someone/demo", ProjectName: "demo"}}
	projects := []*Project{
		{Root: "/a/demo", RootExists: true, RemoteID: "github.com/someone/demo"},
		{Root: "/a/other", RootExists: true, RemoteID: "github.com/someone/other"},
	}
	if got, err := FindTargetRoot(m, projects, ""); err != nil || got != "/a/demo" {
		t.Errorf("got %q, %v", got, err)
	}
	projects = append(projects, &Project{Root: "/b/demo", RootExists: true, RemoteID: "github.com/someone/demo"})
	var te *TargetError
	if _, err := FindTargetRoot(m, projects, ""); !errors.As(err, &te) || len(te.Candidates) != 2 {
		t.Errorf("expected ambiguity, got %v", err)
	}
	if _, err := FindTargetRoot(m, nil, ""); !errors.As(err, &te) {
		t.Errorf("expected not found, got %v", err)
	}
}

func jsonEsc(s string) string {
	return strings.ReplaceAll(s, `\`, `\\`)
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
