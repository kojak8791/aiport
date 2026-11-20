package core

import (
	"archive/zip"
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
func Export(opts ExportOptions) (*ExportResult, error) {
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

	zw := zip.NewWriter(tmp)
	for _, s := range sessions {
		zpath := "sessions/" + s.ID + ".jsonl"
		mf, err := addFile(zw, s.Path, zpath, KindSession, s.ID)
		if err != nil {
			return nil, err
		}
		m.Files = append(m.Files, mf)
		m.Sessions = append(m.Sessions, ManifestSession{
			SessionID: s.ID, Path: zpath, Size: mf.Size, SHA256: mf.SHA256,
			FirstTimestamp: s.First, LastTimestamp: s.Last, Models: s.Models,
			Title: s.Title, GitBranch: s.GitBranch, ClaudeVersion: s.ClaudeVersion,
		})
		dataDir := filepath.Join(p.Dir, s.ID)
		if err := addTree(zw, dataDir, "sessions/"+s.ID, KindSessionData, s.ID, &m.Files); err != nil {
			return nil, err
		}
		if !opts.SkipFileHistory {
			fh := filepath.Join(opts.Home.FileHistoryDir(), s.ID)
			if err := addTree(zw, fh, "file-history/"+s.ID, KindFileHistory, s.ID, &m.Files); err != nil {
				return nil, err
			}
		}
	}
	if !opts.SkipMemory {
		if err := addTree(zw, filepath.Join(p.Dir, "memory"), memoryZipDir, KindMemory, "", &m.Files); err != nil {
			return nil, err
		}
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

func addTree(zw *zip.Writer, root, zroot, kind, id string, files *[]ManifestFile) error {
	st, err := os.Stat(root)
	if err != nil || !st.IsDir() {
		return nil // optional
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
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
		mf, err := addFile(zw, p, path.Join(zroot, filepath.ToSlash(rel)), kind, id)
		if err != nil {
			return err
		}
		*files = append(*files, mf)
		return nil
	})
}

func addFile(zw *zip.Writer, src, zpath, kind, id string) (ManifestFile, error) {
	f, err := os.Open(src)
	if err != nil {
		return ManifestFile{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ManifestFile{}, err
	}
	hdr := &zip.FileHeader{Name: zpath, Method: zip.Deflate, Modified: st.ModTime()}
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return ManifestFile{}, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), f)
	if err != nil {
		return ManifestFile{}, fmt.Errorf("reading %s: %w", src, err)
	}
	return ManifestFile{
		Path: zpath, Kind: kind, SessionID: id, Size: n,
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
