package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// checkPhase verifies that the events of one phase start at zero, never go
// backwards and end with every file done.
func checkPhase(t *testing.T, events []Progress, phase Phase) {
	t.Helper()
	var got []Progress
	for _, e := range events {
		if e.Phase == phase {
			got = append(got, e)
		}
	}
	if len(got) < 2 {
		t.Fatalf("phase %s: %d events, want at least 2", phase, len(got))
	}
	if got[0].Files != 0 || got[0].Bytes != 0 {
		t.Errorf("phase %s: first event %+v, want zero progress", phase, got[0])
	}
	for i := 1; i < len(got); i++ {
		if got[i].Files < got[i-1].Files || got[i].Bytes < got[i-1].Bytes {
			t.Errorf("phase %s: progress went backwards: %+v -> %+v", phase, got[i-1], got[i])
		}
	}
	last := got[len(got)-1]
	if last.Files != last.TotalFiles || last.Bytes != last.TotalBytes || last.TotalFiles == 0 {
		t.Errorf("phase %s: last event %+v, want complete", phase, last)
	}
}

func TestExportProgress(t *testing.T) {
	home, p := setupSource(t)
	var events []Progress
	out := filepath.Join(t.TempDir(), "demo.aipt")
	res, err := Export(context.Background(), ExportOptions{Home: home, Project: p, Output: out, Progress: func(e Progress) { events = append(events, e) }})
	if err != nil {
		t.Fatal(err)
	}
	checkPhase(t, events, PhaseExport)
	if last := events[len(events)-1]; last.TotalFiles != len(res.Manifest.Files) {
		t.Errorf("total files = %d, want %d", last.TotalFiles, len(res.Manifest.Files))
	}
}

func TestImportProgress(t *testing.T) {
	pkg, m := exportFixture(t)
	dst := Home{Dir: filepath.Join(t.TempDir(), "claude-mac")}
	target := t.TempDir()
	var events []Progress
	opts := ImportOptions{Home: dst, Package: pkg, TargetRoot: target, TargetOS: "darwin", Progress: func(e Progress) { events = append(events, e) }}
	res, err := Import(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	checkPhase(t, events, PhaseVerify)
	checkPhase(t, events, PhaseWrite)
	for _, e := range events {
		if e.Phase == PhaseCompare && e.TotalFiles != 0 {
			t.Errorf("nothing to compare on a first import, got %+v", e)
		}
		if e.Phase == PhaseVerify && e.TotalFiles != len(m.Files) {
			t.Errorf("verify total = %d, want %d", e.TotalFiles, len(m.Files))
		}
		if e.Phase == PhaseWrite && e.TotalFiles != res.FilesWritten {
			t.Errorf("write total = %d, want %d", e.TotalFiles, res.FilesWritten)
		}
	}

	// Importing again: the existing session is compared, nothing is written.
	events = nil
	if _, err := Import(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	checkPhase(t, events, PhaseCompare)
}

func TestExportCancelled(t *testing.T) {
	home, p := setupSource(t)
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	// Cancel as soon as the first file starts.
	progress := func(e Progress) {
		if e.Phase == PhaseExport {
			cancel()
		}
	}
	_, err := Export(ctx, ExportOptions{Home: home, Project: p, Output: filepath.Join(dir, "demo.aipt"), Progress: progress})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("cancelled export left files behind: %v", entries)
	}
}

func TestImportCancelledBeforeWriting(t *testing.T) {
	pkg, _ := exportFixture(t)
	dst := Home{Dir: filepath.Join(t.TempDir(), "claude-mac")}
	ctx, cancel := context.WithCancel(context.Background())
	progress := func(e Progress) {
		if e.Phase == PhaseVerify && e.Files == 1 {
			cancel()
		}
	}
	_, err := Import(ctx, ImportOptions{Home: dst, Package: pkg, TargetRoot: t.TempDir(), TargetOS: "darwin", Progress: progress})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(dst.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("cancelled import touched the Claude home: %v", err)
	}
}

func TestImportCancelledWhileWriting(t *testing.T) {
	pkg, _ := exportFixture(t)
	dst := Home{Dir: filepath.Join(t.TempDir(), "claude-mac")}
	target := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	progress := func(e Progress) {
		if e.Phase == PhaseWrite && e.Files == 1 {
			cancel()
		}
	}
	res, err := Import(ctx, ImportOptions{Home: dst, Package: pkg, TargetRoot: target, TargetOS: "darwin", Progress: progress})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if res == nil || res.FilesWritten != 1 {
		t.Fatalf("result = %+v, want 1 file written", res)
	}
	// Transcripts are written last: the session must not be visible yet.
	if fileExists(filepath.Join(res.TargetDir, fixtureID+".jsonl")) {
		t.Error("transcript written before its data files")
	}
	// Importing again completes the job.
	res, err = Import(context.Background(), ImportOptions{Home: dst, Package: pkg, TargetRoot: target, TargetOS: "darwin"})
	if err != nil {
		t.Fatal(err)
	}
	if !fileExists(filepath.Join(res.TargetDir, fixtureID+".jsonl")) {
		t.Error("second import did not write the transcript")
	}
}
