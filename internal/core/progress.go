package core

import (
	"context"
	"io"
)

// Phase names a stage of a long-running operation.
type Phase string

const (
	// PhaseExport: session files are being packed into the package.
	PhaseExport Phase = "export"
	// PhaseVerify: package entries are being hashed against the manifest.
	PhaseVerify Phase = "verify"
	// PhaseCompare: sessions that already exist locally are being compared
	// with the packaged ones to detect conflicts.
	PhaseCompare Phase = "compare"
	// PhaseWrite: files are being written under the Claude home.
	PhaseWrite Phase = "write"
)

// Progress reports how far a phase has got. Totals are known when the phase
// starts; Bytes can exceed TotalBytes if a source file grows while it is read
// (e.g. a session in use).
type Progress struct {
	Phase      Phase  `json:"phase"`
	File       string `json:"file,omitempty"` // package path of the current file
	Files      int    `json:"files"`          // files completed in this phase
	TotalFiles int    `json:"totalFiles"`
	Bytes      int64  `json:"bytes"`
	TotalBytes int64  `json:"totalBytes"`
}

// ProgressFunc receives progress events. It is called synchronously from the
// goroutine doing the work, so it must return quickly.
type ProgressFunc func(Progress)

// progressStep is the minimum number of bytes between two events for the same
// file, so that callers are not flooded.
const progressStep = 256 << 10

// tracker emits the events of one phase and makes reads cancellable.
type tracker struct {
	ctx      context.Context
	fn       ProgressFunc
	p        Progress
	lastEmit int64
}

// startPhase emits the opening event of a phase (Files and Bytes at zero).
func startPhase(ctx context.Context, fn ProgressFunc, phase Phase, files int, bytes int64) *tracker {
	t := &tracker{ctx: ctx, fn: fn, p: Progress{Phase: phase, TotalFiles: files, TotalBytes: bytes}}
	t.emit()
	return t
}

func (t *tracker) emit() {
	if t.fn != nil {
		t.fn(t.p)
	}
	t.lastEmit = t.p.Bytes
}

// reader wraps r so that every read checks for cancellation and counts the
// bytes read towards the phase.
func (t *tracker) reader(r io.Reader, file string) io.Reader {
	t.p.File = file
	return &trackedReader{r: r, t: t}
}

// fileDone marks the current file as completed.
func (t *tracker) fileDone() {
	t.p.Files++
	t.emit()
}

type trackedReader struct {
	r io.Reader
	t *tracker
}

func (tr *trackedReader) Read(b []byte) (int, error) {
	if err := tr.t.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := tr.r.Read(b)
	tr.t.p.Bytes += int64(n)
	if tr.t.p.Bytes-tr.t.lastEmit >= progressStep {
		tr.t.emit()
	}
	return n, err
}

func orBackground(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
