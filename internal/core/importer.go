package core

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// ConflictPolicy decides what happens when a session with the same ID but
// different content already exists on the destination.
type ConflictPolicy string

const (
	// ConflictFail aborts the import before writing anything (default).
	ConflictFail ConflictPolicy = "fail"
	// ConflictSkip keeps the local session and ignores the packaged one.
	ConflictSkip ConflictPolicy = "skip"
	// ConflictOverwrite replaces the local session, after backing it up.
	ConflictOverwrite ConflictPolicy = "overwrite"
)

// ParseConflictPolicy validates a policy name.
func ParseConflictPolicy(s string) (ConflictPolicy, error) {
	switch p := ConflictPolicy(s); p {
	case ConflictFail, ConflictSkip, ConflictOverwrite:
		return p, nil
	case "":
		return ConflictFail, nil
	}
	return "", fmt.Errorf("invalid conflict policy %q (use fail, skip or overwrite)", s)
}

// Session statuses reported by Import.
const (
	StatusImported    = "imported"
	StatusUnchanged   = "unchanged"
	StatusSkipped     = "skipped"
	StatusOverwritten = "overwritten"
	StatusConflict    = "conflict"
)

// ImportOptions configures Import.
type ImportOptions struct {
	Home    Home
	Package string
	// TargetRoot is the local clone of the project. If empty it is located
	// through the git remote among Projects and the current directory.
	TargetRoot string
	CWD        string
	Projects   []*Project
	// TargetOS defaults to runtime.GOOS.
	TargetOS   string
	Conflict   ConflictPolicy
	SessionIDs []string
	// SkipMemory ignores the project memory files in the package.
	SkipMemory bool
	DryRun     bool
	Now        time.Time
	// Progress, if set, receives PhaseVerify, PhaseCompare and PhaseWrite
	// events (PhaseWrite only when files are actually written).
	Progress ProgressFunc
}

// StatusKeptLocal: a memory file exists locally with different content and
// was kept (memory is merged additively, never replaced silently).
const StatusKeptLocal = "kept-local"

// ImportedMemory reports what happened to one project memory file.
type ImportedMemory struct {
	Path   string `json:"path"` // relative to the memory folder, slash-separated
	Status string `json:"status"`
}

// ImportedSession reports what happened to one session.
type ImportedSession struct {
	SessionID string     `json:"sessionId"`
	Status    string     `json:"status"`
	Title     string     `json:"title,omitempty"`
	Last      *time.Time `json:"lastTimestamp,omitempty"`
	Path      string     `json:"path"`
}

// ImportResult is returned by Import.
type ImportResult struct {
	Package      string            `json:"package"`
	Manifest     *Manifest         `json:"manifest"`
	TargetRoot   string            `json:"targetRoot"`
	TargetDir    string            `json:"targetDir"`
	CreatedDir   bool              `json:"createdDir"`
	Sessions     []ImportedSession `json:"sessions"`
	Memory       []ImportedMemory  `json:"memory"`
	FilesWritten int               `json:"filesWritten"`
	BackupDir    string            `json:"backupDir,omitempty"`
	DryRun       bool              `json:"dryRun"`
	Warnings     []Warning         `json:"warnings,omitempty"`
}

// ConflictError lists sessions that exist locally with different content.
type ConflictError struct {
	SessionIDs []string
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("%d session(s) already exist on this machine with different content: %s",
		len(e.SessionIDs), strings.Join(e.SessionIDs, ", "))
}

// TargetError means the destination clone could not be determined.
type TargetError struct {
	Reason     string
	Candidates []string
}

func (e *TargetError) Error() string {
	if len(e.Candidates) > 0 {
		return e.Reason + ": " + strings.Join(e.Candidates, ", ")
	}
	return e.Reason
}

// HashMismatchError means the package is corrupted or was modified.
type HashMismatchError struct{ Path string }

func (e *HashMismatchError) Error() string {
	return fmt.Sprintf("package is corrupted: checksum mismatch for %s", e.Path)
}

// FindTargetRoot locates the local clone matching the packaged project.
func FindTargetRoot(m *Manifest, projects []*Project, cwd string) (string, error) {
	id := m.Source.GitRemoteID
	matches := func(rootPath, remoteID string) bool {
		if id != "" {
			return strings.EqualFold(remoteID, id)
		}
		return strings.EqualFold(baseName(rootPath), m.Source.ProjectName)
	}
	if cwd != "" {
		if root, _, ok := FindRepoRoot(cwd); ok && matches(root, NormalizeRemote(ReadOriginURL(root))) {
			return root, nil
		}
	}
	var cands []string
	for _, p := range projects {
		if !p.RootExists || !matches(p.Root, p.RemoteID) {
			continue
		}
		dup := false
		for _, c := range cands {
			if samePath(c, p.Root) {
				dup = true
			}
		}
		if !dup {
			cands = append(cands, p.Root)
		}
	}
	what := m.Source.ProjectName
	if id != "" {
		what = id
	}
	switch len(cands) {
	case 1:
		return cands[0], nil
	case 0:
		return "", &TargetError{Reason: "no local clone of " + what + " found: run the import from inside the clone or pass --to"}
	default:
		return "", &TargetError{Reason: "several local clones of " + what + " found, choose one with --to", Candidates: cands}
	}
}

// Import verifies a package and installs its sessions for a local clone,
// rewriting paths for this machine.
//
// Cancelling ctx before the write phase leaves the disk untouched. During the
// write phase every file is still written atomically, but the files written
// so far stay (res.FilesWritten counts them): transcripts are written last,
// and importing the same package again completes the job.
func Import(ctx context.Context, opts ImportOptions) (*ImportResult, error) {
	ctx = orBackground(ctx)
	zr, err := zip.OpenReader(opts.Package)
	if err != nil {
		return nil, fmt.Errorf("%s is not a valid .aipt package: %w", opts.Package, err)
	}
	defer zr.Close()
	m, err := readManifestZip(&zr.Reader)
	if err != nil {
		return nil, err
	}
	res := &ImportResult{Package: opts.Package, Manifest: m, DryRun: opts.DryRun, Sessions: []ImportedSession{}, Memory: []ImportedMemory{}}

	// Select sessions.
	selected := map[string]bool{}
	if len(opts.SessionIDs) == 0 {
		for _, s := range m.Sessions {
			selected[s.SessionID] = true
		}
	} else {
		for _, want := range opts.SessionIDs {
			var hit []string
			for _, s := range m.Sessions {
				if strings.HasPrefix(s.SessionID, want) {
					hit = append(hit, s.SessionID)
				}
			}
			if len(hit) != 1 {
				return nil, fmt.Errorf("session %q: %d matches in package", want, len(hit))
			}
			selected[hit[0]] = true
		}
	}

	// Validate and verify every file before touching the disk.
	entries := map[string]*zip.File{}
	for _, f := range zr.File {
		entries[f.Name] = f
	}
	known := map[string]bool{manifestName: true}
	var files []ManifestFile
	var verifyBytes int64
	for _, mf := range m.Files {
		if err := validatePackagePath(mf); err != nil {
			return nil, err
		}
		known[mf.Path] = true
		if mf.Kind == KindMemory {
			if opts.SkipMemory {
				continue
			}
		} else if !selected[mf.SessionID] {
			continue
		}
		zf, ok := entries[mf.Path]
		if !ok {
			return nil, fmt.Errorf("package is incomplete: %s is missing", mf.Path)
		}
		verifyBytes += int64(zf.UncompressedSize64)
		files = append(files, mf)
	}
	tr := startPhase(ctx, opts.Progress, PhaseVerify, len(files), verifyBytes)
	for _, mf := range files {
		sum, err := hashZipFile(entries[mf.Path], tr)
		if err != nil {
			return nil, err
		}
		if sum != mf.SHA256 {
			return nil, &HashMismatchError{Path: mf.Path}
		}
		tr.fileDone()
	}
	for name := range entries {
		if !known[name] && !strings.HasSuffix(name, "/") {
			res.Warnings = append(res.Warnings, Warning{File: name, Message: "file not listed in manifest, ignored"})
		}
	}
	for _, s := range m.Sessions {
		if selected[s.SessionID] && !known[s.Path] {
			return nil, fmt.Errorf("package is incomplete: %s is missing", s.Path)
		}
	}

	// Destination.
	targetRoot := opts.TargetRoot
	if targetRoot != "" {
		targetRoot, err = filepath.Abs(targetRoot)
		if err != nil {
			return nil, err
		}
		st, err := os.Stat(targetRoot)
		if err != nil || !st.IsDir() {
			return nil, fmt.Errorf("target %s is not an existing directory", targetRoot)
		}
		if root, _, ok := FindRepoRoot(targetRoot); ok && m.Source.GitRemoteID != "" {
			if rid := NormalizeRemote(ReadOriginURL(root)); rid != "" && !strings.EqualFold(rid, m.Source.GitRemoteID) {
				res.Warnings = append(res.Warnings, Warning{Message: fmt.Sprintf("target remote %s differs from package remote %s", rid, m.Source.GitRemoteID)})
			}
		}
	} else {
		targetRoot, err = FindTargetRoot(m, opts.Projects, opts.CWD)
		if err != nil {
			return nil, err
		}
	}
	res.TargetRoot = targetRoot
	dirName := EncodeProjectPath(targetRoot)
	if existing := findProjectDir(opts.Home, dirName); existing != "" {
		dirName = existing
	}
	if len(dirName) > maxEncodedLen {
		res.Warnings = append(res.Warnings, Warning{Message: "project path is very long: Claude Code may use a different folder name"})
	}
	targetDir := filepath.Join(opts.Home.ProjectsDir(), dirName)
	res.TargetDir = targetDir
	if _, err := os.Stat(targetDir); errors.Is(err, os.ErrNotExist) {
		res.CreatedDir = true
	}

	targetOS := opts.TargetOS
	if targetOS == "" {
		targetOS = runtime.GOOS
	}
	rw, err := buildRewriter(m, opts.Home, targetRoot, targetDir, StyleForOS(targetOS))
	if err != nil {
		return nil, err
	}

	// Pass 1: decide the status of each session.
	type plan struct {
		ms     ManifestSession
		status string
		dst    string
	}
	var plans []plan
	var conflicts []string
	var compareFiles int
	var compareBytes int64
	for _, ms := range m.Sessions {
		if selected[ms.SessionID] && fileExists(filepath.Join(targetDir, ms.SessionID+".jsonl")) {
			compareFiles++
			compareBytes += int64(entries[ms.Path].UncompressedSize64)
		}
	}
	tr = startPhase(ctx, opts.Progress, PhaseCompare, compareFiles, compareBytes)
	for _, ms := range m.Sessions {
		if !selected[ms.SessionID] {
			continue
		}
		dst := filepath.Join(targetDir, ms.SessionID+".jsonl")
		status := StatusImported
		if _, err := os.Stat(dst); err == nil {
			h := sha256.New()
			if err := rewriteZipEntry(entries[ms.Path], h, rw, ms.Path, nil, tr); err != nil {
				return nil, err
			}
			tr.fileDone()
			local, err := hashFile(dst)
			if err != nil {
				return nil, err
			}
			switch {
			case local == hex.EncodeToString(h.Sum(nil)):
				status = StatusUnchanged
			case opts.Conflict == ConflictSkip:
				status = StatusSkipped
			case opts.Conflict == ConflictOverwrite:
				status = StatusOverwritten
			default:
				status = StatusConflict
				conflicts = append(conflicts, ms.SessionID)
			}
		}
		plans = append(plans, plan{ms: ms, status: status, dst: dst})
		res.Sessions = append(res.Sessions, ImportedSession{
			SessionID: ms.SessionID, Status: status, Title: ms.Title, Last: ms.LastTimestamp, Path: dst,
		})
	}
	// Project memory: merged additively. A file that differs locally is kept,
	// unless the user asked to overwrite.
	memStatus := map[string]string{}
	for _, mf := range files {
		if mf.Kind != KindMemory {
			continue
		}
		dst, _ := destinationFor(mf, opts.Home, targetDir)
		status := StatusImported
		if fileExists(dst) {
			local, err := hashFile(dst)
			if err != nil {
				return nil, err
			}
			switch {
			case local == mf.SHA256:
				status = StatusUnchanged
			case opts.Conflict == ConflictOverwrite:
				status = StatusOverwritten
			default:
				status = StatusKeptLocal
			}
		}
		memStatus[mf.Path] = status
		res.Memory = append(res.Memory, ImportedMemory{Path: strings.TrimPrefix(mf.Path, memoryZipDir+"/"), Status: status})
	}

	if len(conflicts) > 0 && !opts.DryRun {
		return res, &ConflictError{SessionIDs: conflicts}
	}
	if opts.DryRun {
		return res, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Pass 2: write.
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return nil, err
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	backupRoot := filepath.Join(opts.Home.BackupsDir(), now.Format("20060102-150405"))
	status := map[string]string{}
	for _, pl := range plans {
		status[pl.ms.SessionID] = pl.status
	}
	// Data files first, transcripts last: a session becomes visible to
	// Claude Code only once everything it refers to is in place.
	sort.SliceStable(files, func(i, j int) bool { return files[i].Kind != KindSession && files[j].Kind == KindSession })
	type write struct {
		mf      ManifestFile
		dst     string
		rewrite bool
		backup  bool
	}
	var writes []write
	var writeBytes int64
	for _, mf := range files {
		st := status[mf.SessionID]
		if mf.Kind == KindMemory {
			st = memStatus[mf.Path]
			if st != StatusImported && st != StatusOverwritten {
				continue
			}
		}
		if st == StatusSkipped || st == StatusConflict {
			continue
		}
		dst, rewrite := destinationFor(mf, opts.Home, targetDir)
		backup := false
		if fileExists(dst) {
			switch {
			case mf.Kind == KindSession && st == StatusUnchanged:
				continue
			case st == StatusOverwritten:
				backup = true
			default:
				// Additive only: keep what is already there.
				continue
			}
		}
		writes = append(writes, write{mf: mf, dst: dst, rewrite: rewrite, backup: backup})
		writeBytes += int64(entries[mf.Path].UncompressedSize64)
	}

	tr = startPhase(ctx, opts.Progress, PhaseWrite, len(writes), writeBytes)
	for _, wr := range writes {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if wr.backup {
			rel, _ := filepath.Rel(opts.Home.Dir, wr.dst)
			if err := copyFile(wr.dst, filepath.Join(backupRoot, rel)); err != nil {
				return res, fmt.Errorf("backing up %s: %w", wr.dst, err)
			}
			res.BackupDir = backupRoot
		}
		zf := entries[wr.mf.Path]
		var warns []Warning
		// Imported files get the current time as mtime, not the original one:
		// Claude Code deletes transcripts older than cleanupPeriodDays (30 by
		// default, judged by mtime) when it starts.
		err := writeAtomic(wr.dst, time.Time{}, func(w io.Writer) error {
			if wr.rewrite {
				return rewriteZipEntry(zf, w, rw, wr.mf.Path, &warns, tr)
			}
			rc, err := zf.Open()
			if err != nil {
				return err
			}
			defer rc.Close()
			_, err = io.Copy(w, tr.reader(rc, wr.mf.Path))
			return err
		})
		if err != nil {
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			return res, fmt.Errorf("writing %s: %w", wr.dst, err)
		}
		res.Warnings = append(res.Warnings, warns...)
		res.FilesWritten++
		tr.fileDone()
	}
	return res, nil
}

func buildRewriter(m *Manifest, home Home, targetRoot, targetDir string, toStyle PathStyle) (*Rewriter, error) {
	fromStyle := m.Source.PathStyle
	if fromStyle == "" {
		fromStyle = StyleForOS(m.Source.OS)
	}
	var maps []Mapping
	if m.Source.ProjectRoot != "" {
		maps = append(maps, Mapping{From: m.Source.ProjectRoot, FromStyle: fromStyle, To: targetRoot, ToStyle: toStyle})
	}
	if m.Source.ClaudeHome != "" {
		sep := sepFor(fromStyle)
		srcProjDir := trimSep(m.Source.ClaudeHome, fromStyle) + sep + "projects" + sep + m.Source.ProjectDirName
		maps = append(maps,
			Mapping{From: srcProjDir, FromStyle: fromStyle, To: targetDir, ToStyle: toStyle},
			Mapping{From: m.Source.ClaudeHome, FromStyle: fromStyle, To: home.Dir, ToStyle: toStyle},
		)
	}
	return NewRewriter(maps...)
}

// destinationFor returns where a packaged file goes and whether its content
// must be path-rewritten.
func destinationFor(mf ManifestFile, home Home, targetDir string) (string, bool) {
	switch mf.Kind {
	case KindSession:
		return filepath.Join(targetDir, mf.SessionID+".jsonl"), true
	case KindSessionData:
		rel := strings.TrimPrefix(mf.Path, "sessions/")
		return filepath.Join(targetDir, filepath.FromSlash(rel)), strings.HasSuffix(rel, ".jsonl")
	case KindMemory:
		rel := strings.TrimPrefix(mf.Path, "project/") // memory/...
		return filepath.Join(targetDir, filepath.FromSlash(rel)), false
	default: // KindFileHistory
		rel := strings.TrimPrefix(mf.Path, "file-history/")
		return filepath.Join(home.FileHistoryDir(), filepath.FromSlash(rel)), false
	}
}

func validatePackagePath(mf ManifestFile) error {
	bad := func() error { return fmt.Errorf("package contains an unsafe path: %q", mf.Path) }
	if mf.Kind == KindMemory {
		if mf.SessionID != "" {
			return bad()
		}
	} else if !validID(mf.SessionID) {
		return fmt.Errorf("package contains an invalid session id: %q", mf.SessionID)
	}
	p := mf.Path
	if p == "" || strings.Contains(p, `\`) || strings.HasPrefix(p, "/") || path.Clean(p) != p || strings.Contains(p, ":") {
		return bad()
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "." || seg == "" {
			return bad()
		}
	}
	var prefix string
	switch mf.Kind {
	case KindSession:
		if p != "sessions/"+mf.SessionID+".jsonl" {
			return bad()
		}
		return nil
	case KindSessionData:
		prefix = "sessions/" + mf.SessionID + "/"
	case KindFileHistory:
		prefix = "file-history/" + mf.SessionID + "/"
	case KindMemory:
		prefix = memoryZipDir + "/"
	default:
		return fmt.Errorf("package contains an unknown file kind %q", mf.Kind)
	}
	if !strings.HasPrefix(p, prefix) {
		return bad()
	}
	return nil
}

func validID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// findProjectDir returns the name of an existing project folder that matches
// dirName case-insensitively (Claude Code may have used "c--" or "C--").
func findProjectDir(home Home, dirName string) string {
	entries, err := os.ReadDir(home.ProjectsDir())
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() && e.Name() == dirName {
			return e.Name()
		}
	}
	for _, e := range entries {
		if e.IsDir() && strings.EqualFold(e.Name(), dirName) {
			return e.Name()
		}
	}
	return ""
}

func rewriteZipEntry(zf *zip.File, w io.Writer, rw *Rewriter, name string, warns *[]Warning, tr *tracker) error {
	rc, err := zf.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	return rewriteStream(tr.reader(rc, name), w, rw, name, warns)
}

// rewriteStream copies a JSONL stream rewriting paths line by line. Lines
// that are not valid JSON are copied unchanged.
func rewriteStream(r io.Reader, w io.Writer, rw *Rewriter, name string, warns *[]Warning) error {
	if !rw.Active() {
		_, err := io.Copy(w, r)
		return err
	}
	return forEachLine(r, func(n int, line []byte, eol string) error {
		out := line
		if json.Valid(line) {
			out, _ = rw.rewriteLine(line)
		} else if warns != nil && len(line) > 0 {
			*warns = append(*warns, Warning{File: name, Line: n, Message: "malformed line copied unchanged"})
		}
		if _, err := w.Write(out); err != nil {
			return err
		}
		_, err := io.WriteString(w, eol)
		return err
	})
}

func hashZipFile(zf *zip.File, tr *tracker) (string, error) {
	rc, err := zf.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	return hashReader(tr.reader(rc, zf.Name), sha256.New())
}

func hashFile(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return hashReader(f, sha256.New())
}

func hashReader(r io.Reader, h hash.Hash) (string, error) {
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// writeAtomic writes dst through a temporary file in the same directory and
// renames it into place, so a crash never leaves a half-written file.
func writeAtomic(dst string, modTime time.Time, fill func(io.Writer) error) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".aiport-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if err := fill(tmp); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, dst); err != nil {
		os.Remove(name)
		return err
	}
	if !modTime.IsZero() {
		_ = os.Chtimes(dst, modTime, modTime)
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	return writeAtomic(dst, st.ModTime(), func(w io.Writer) error {
		_, err := io.Copy(w, in)
		return err
	})
}
