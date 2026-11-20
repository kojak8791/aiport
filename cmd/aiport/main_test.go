package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kojak8791/aiport/internal/core"
)

func TestExtractResume(t *testing.T) {
	cases := []struct {
		in     []string
		rest   []string
		resume bool
		id     string
	}{
		{[]string{"x.aipt"}, []string{"x.aipt"}, false, ""},
		{[]string{"x.aipt", "--resume"}, []string{"x.aipt"}, true, ""},
		{[]string{"--resume", "x.aipt"}, []string{"x.aipt"}, true, ""},
		{[]string{"x.aipt", "--resume", "8250729b"}, []string{"x.aipt"}, true, "8250729b"},
		{[]string{"--resume=abcd-1234", "x.aipt", "--to", "d"}, []string{"x.aipt", "--to", "d"}, true, "abcd-1234"},
		{[]string{"--resume", "--dry-run", "x.aipt"}, []string{"--dry-run", "x.aipt"}, true, ""},
	}
	for _, c := range cases {
		rest, resume, id := extractResume(c.in)
		if !reflect.DeepEqual(rest, c.rest) || resume != c.resume || id != c.id {
			t.Errorf("extractResume(%v) = %v %v %q", c.in, rest, resume, id)
		}
	}
}

type fakeClaude struct {
	resumed []string
}

func (f *fakeClaude) Available() bool                             { return true }
func (f *fakeClaude) Version(ctx context.Context) (string, error) { return "9.9.9", nil }
func (f *fakeClaude) Resume(ctx context.Context, dir, id string, _ io.Reader, _, _ io.Writer) error {
	f.resumed = append(f.resumed, dir+"|"+id)
	return nil
}

func TestCLIEndToEnd(t *testing.T) {
	// Source machine with one session for a project rooted in a temp dir.
	root := t.TempDir()
	srcHome := core.Home{Dir: filepath.Join(t.TempDir(), "src")}
	pdir := filepath.Join(srcHome.ProjectsDir(), core.EncodeProjectPath(root))
	os.MkdirAll(pdir, 0o755)
	line, _ := json.Marshal(map[string]any{
		"type": "user", "cwd": root, "sessionId": "aaaa-1111", "timestamp": "2026-01-01T00:00:00Z",
		"message": map[string]any{"role": "user", "content": "hi " + filepath.Join(root, "a.txt")},
	})
	os.WriteFile(filepath.Join(pdir, "aaaa-1111.jsonl"), append(line, '\n'), 0o644)

	var out, errb bytes.Buffer
	claude := &fakeClaude{}
	src := &app{stdout: &out, stderr: &errb, home: srcHome, cwd: root, claude: claude}
	if code := src.run([]string{"list", "--json"}); code != 0 {
		t.Fatalf("list: %d %s", code, errb.String())
	}
	if !strings.Contains(out.String(), `"sessionId": "aaaa-1111"`) {
		t.Fatalf("list output: %s", out.String())
	}

	pkg := filepath.Join(t.TempDir(), "p.aipt")
	out.Reset()
	if code := src.run([]string{"depart", "-o", pkg, "--json"}); code != 0 { // project from cwd
		t.Fatalf("export: %d %s", code, errb.String())
	}
	var exp struct{ Manifest core.Manifest }
	if err := json.Unmarshal(out.Bytes(), &exp); err != nil {
		t.Fatal(err)
	}
	if exp.Manifest.Source.ClaudeVersion != "9.9.9" {
		t.Errorf("claude version not recorded: %+v", exp.Manifest.Source)
	}

	// Destination machine.
	dstRoot := t.TempDir()
	dstHome := core.Home{Dir: filepath.Join(t.TempDir(), "dst")}
	dst := &app{stdout: &out, stderr: &errb, home: dstHome, cwd: t.TempDir(), claude: claude}
	out.Reset()
	if code := dst.run([]string{"land", pkg, "--json"}); code != 1 {
		t.Fatalf("import without target should fail, got %d", code)
	}
	if !strings.Contains(out.String(), `"error"`) {
		t.Errorf("expected JSON error, got %s", out.String())
	}
	out.Reset()
	if code := dst.run([]string{"import", pkg, "--to", dstRoot, "--resume"}); code != 0 {
		t.Fatalf("import: %d %s", code, errb.String())
	}
	if len(claude.resumed) != 1 || claude.resumed[0] != dstRoot+"|aaaa-1111" {
		t.Errorf("resume calls: %v", claude.resumed)
	}
	data, err := os.ReadFile(filepath.Join(dstHome.ProjectsDir(), core.EncodeProjectPath(dstRoot), "aaaa-1111.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), jsonString(filepath.Join(dstRoot, "a.txt"))) {
		t.Errorf("path not rewritten: %s", data)
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return strings.Trim(string(b), `"`)
}
