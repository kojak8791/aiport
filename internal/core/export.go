package core

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"time"
)

// ExportOptions configures Export.
type ExportOptions struct {
	Home    Home
	Project *Project
	// Output is the package path to create. It must not exist.
	Output string
	// SessionIDs restricts the export to these sessions (all if empty).
	SessionIDs []string
	// SkipFileHistory leaves out ~/.claude/file-history/<id> (checkpoints).
	SkipFileHistory bool
	// SkipMemory leaves out the project auto-memory folder.
	SkipMemory    bool
	AiportVersion string
	ClaudeVersion string
	Now           time.Time
	// SourceOS overrides runtime.GOOS (for tests).
	SourceOS string
	// Progress, if set, receives PhaseExport events.
	Progress ProgressFunc
}

// ExportResult is returned by Export.
type ExportResult struct {
	Output   string    `json:"output"`
	Size     int64     `json:"size"`
	Manifest *Manifest `json:"manifest"`
}

// MemoryFiles counts the project memory files in the package.
func (m *Manifest) MemoryFiles() int {
	n := 0
	for _, f := range m.Files {
		if f.Kind == KindMemory {
			n++
		}
	}
	return n
}

// Export writes the sessions of a project to a new .aipt package. Session
// files are stored byte-for-byte; nothing under ~/.claude is modified.
// Cancelling ctx stops the export and removes the partial package.
func Export(ctx context.Context, opts ExportOptions) (*ExportResult, error) {
	ctx = orBackground(ctx)
	p := opts.Project
	if p == nil {
		return nil, errors.New("export: no project")
	}
	sessions := p.Sessions
	if len(opts.SessionIDs) > 0 {
		sessions = nil
		for _, id := range opts.SessionIDs {
			s, err := p.FindSession(id)
			if err != nil {
				return nil, err
			}
			sessions = append(sessions, s)
		}
	}
	if len(sessions) == 0 {
		return nil, fmt.Errorf("project %s has no sessions to export", p.Name)
	}
	if _, err := os.Stat(opts.Output); err == nil {
		return nil, fmt.Errorf("%s already exists", opts.Output)
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	host, _ := os.Hostname()
	srcOS := opts.SourceOS
	if srcOS == "" {
		srcOS = runtime.GOOS
	}
	m := &Manifest{
		FormatVersion: FormatVersion,
		AiportVersion: opts.AiportVersion,
		CreatedAt:     now.UTC().Truncate(time.Second),
		Source: SourceInfo{
			OS:             srcOS,
			Arch:           runtime.GOARCH,
			Hostname:       host,
			PathStyle:      StyleForOS(srcOS),
			ClaudeHome:     opts.Home.Dir,
			ProjectDirName: p.DirName,
			ProjectRoot:    p.Root,
			ProjectName:    p.Name,
			GitRemote:      p.Remote,
			GitRemoteID:    p.RemoteID,
			ClaudeVersion:  opts.ClaudeVersion,
		},
		Sessions: []ManifestSession{},
		Files:    []ManifestFile{},
	}

	dir := filepath.Dir(opts.Output)
	tmp, err := os.CreateTemp(dir, ".aiport-export-*.tmp")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(tmpName)
		}
	}()

	// Collect first, so that the totals are known before packing.
	var items []exportItem
	for _, s := range sessions {
		items = append(items, exportItem{src: s.Path, zpath: "sessions/" + s.ID + ".jsonl", kind: KindSession, id: s.ID, size: s.Size, session: s})
		if items, err = collectTree(items, filepath.Join(p.Dir, s.ID), "sessions/"+s.ID, KindSessionData, s.ID); err != nil {
			return nil, err
		}
		if !opts.SkipFileHistory {
			fh := filepath.Join(opts.Home.FileHistoryDir(), s.ID)
			if items, err = collectTree(items, fh, "file-history/"+s.ID, KindFileHistory, s.ID); err != nil {
				return nil, err
			}
		}
	}
	if !opts.SkipMemory {
		if items, err = collectTree(items, filepath.Join(p.Dir, "memory"), memoryZipDir, KindMemory, ""); err != nil {
			return nil, err
		}
	}
	var total int64
	for _, it := range items {
		total += it.size
	}

	tr := startPhase(ctx, opts.Progress, PhaseExport, len(items), total)
	zw := zip.NewWriter(tmp)
	for _, it := range items {
		mf, err := addFile(zw, it, tr)
		if err != nil {
			return nil, err
		}
		m.Files = append(m.Files, mf)
		if s := it.session; s != nil {
			m.Sessions = append(m.Sessions, ManifestSession{
				SessionID: s.ID, Path: mf.Path, Size: mf.Size, SHA256: mf.SHA256,
				FirstTimestamp: s.First, LastTimestamp: s.Last, Models: s.Models,
				Title: s.Title, GitBranch: s.GitBranch, ClaudeVersion: s.ClaudeVersion,
			})
		}
		tr.fileDone()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	mdata, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	w, err := zw.CreateHeader(&zip.FileHeader{Name: manifestName, Method: zip.Deflate, Modified: m.CreatedAt})
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(mdata); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(tmpName, opts.Output); err != nil {
		return nil, err
	}
	ok = true
	st, _ := os.Stat(opts.Output)
	res := &ExportResult{Output: opts.Output, Manifest: m}
	if st != nil {
		res.Size = st.Size()
	}
	return res, nil
}

// exportItem is one file to pack.
type exportItem struct {
	src, zpath, kind, id string
	size                 int64
	session              *SessionInfo // set for the main transcript
}

// collectTree appends the regular files under root (if it exists) to items.
func collectTree(items []exportItem, root, zroot, kind, id string) ([]exportItem, error) {
	st, err := os.Stat(root)
	if err != nil || !st.IsDir() {
		return items, nil // optional
	}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil // directories, symlinks and special files are skipped
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		var size int64
		if fi, err := d.Info(); err == nil {
			size = fi.Size()
		}
		items = append(items, exportItem{src: p, zpath: path.Join(zroot, filepath.ToSlash(rel)), kind: kind, id: id, size: size})
		return nil
	})
	return items, err
}

func addFile(zw *zip.Writer, it exportItem, tr *tracker) (ManifestFile, error) {
	f, err := os.Open(it.src)
	if err != nil {
		return ManifestFile{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ManifestFile{}, err
	}
	hdr := &zip.FileHeader{Name: it.zpath, Method: zip.Deflate, Modified: st.ModTime()}
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return ManifestFile{}, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), tr.reader(f, it.zpath))
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return ManifestFile{}, err
		}
		return ManifestFile{}, fmt.Errorf("reading %s: %w", it.src, err)
	}
	return ManifestFile{
		Path: it.zpath, Kind: it.kind, SessionID: it.id, Size: n,
		SHA256: hex.EncodeToString(h.Sum(nil)), ModTime: st.ModTime().UTC(),
	}, nil
}

// ReadManifest opens a package and returns its manifest without verifying
// file hashes.
func ReadManifest(pkg string) (*Manifest, error) {
	zr, err := zip.OpenReader(pkg)
	if err != nil {
		return nil, fmt.Errorf("%s is not a valid .aipt package: %w", pkg, err)
	}
	defer zr.Close()
	return readManifestZip(&zr.Reader)
}

func readManifestZip(zr *zip.Reader) (*Manifest, error) {
	for _, f := range zr.File {
		if f.Name == manifestName {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			data, err := io.ReadAll(io.LimitReader(rc, 64<<20))
			if err != nil {
				return nil, err
			}
			return decodeManifest(data)
		}
	}
	return nil, errors.New("package has no manifest.json")
}
