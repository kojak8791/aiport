package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Project is a Claude Code project folder under ~/.claude/projects.
type Project struct {
	Index      int        `json:"index"`
	Name       string     `json:"name"`
	Root       string     `json:"root,omitempty"`
	RootExists bool       `json:"rootExists"`
	DirName    string     `json:"dirName"`
	Dir        string     `json:"dir"`
	Remote     string     `json:"remote,omitempty"`
	RemoteID   string     `json:"remoteId,omitempty"`
	First      *time.Time `json:"firstTimestamp,omitempty"`
	Last       *time.Time `json:"lastTimestamp,omitempty"`
	Size       int64      `json:"size"`
	Tokens     TokenUsage `json:"tokens"`
	Models     []string   `json:"models"`
	// Sessions is sorted by last activity, most recent first.
	Sessions []*SessionInfo `json:"sessions"`
	// MemoryFiles counts the files of the project auto-memory ("memory/"),
	// which is exported together with the sessions.
	MemoryFiles int `json:"memoryFiles"`
	// Extras lists other entries of the project folder that are not
	// sessions (e.g. "sessions-index.json"). They are not exported.
	Extras   []string  `json:"extras,omitempty"`
	Warnings []Warning `json:"warnings,omitempty"`
}

// Identity returns the identity used to match the same project on another
// machine: the normalized origin remote, or the root folder name.
func (p *Project) Identity() string {
	if p.RemoteID != "" {
		return p.RemoteID
	}
	return p.Name
}

// FindSession returns the session with the given ID (or unique ID prefix).
func (p *Project) FindSession(id string) (*SessionInfo, error) {
	var found *SessionInfo
	for _, s := range p.Sessions {
		if s.ID == id {
			return s, nil
		}
		if strings.HasPrefix(s.ID, id) {
			if found != nil {
				return nil, fmt.Errorf("session prefix %q is ambiguous", id)
			}
			found = s
		}
	}
	if found == nil {
		return nil, fmt.Errorf("session %q not found in project %s", id, p.Name)
	}
	return found, nil
}

// Discover lists all projects under home. It is read-only.
func Discover(home Home) ([]*Project, error) {
	entries, err := os.ReadDir(home.ProjectsDir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []*Project{}, nil
		}
		return nil, err
	}
	var projects []*Project
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p, err := LoadProject(filepath.Join(home.ProjectsDir(), e.Name()))
		if err != nil {
			return nil, err
		}
		projects = append(projects, p)
	}
	sort.SliceStable(projects, func(i, j int) bool {
		a, b := projects[i].Last, projects[j].Last
		switch {
		case a == nil && b == nil:
			return projects[i].DirName < projects[j].DirName
		case a == nil:
			return false
		case b == nil:
			return true
		}
		if a.Equal(*b) {
			return projects[i].DirName < projects[j].DirName
		}
		return a.After(*b)
	})
	for i, p := range projects {
		p.Index = i + 1
	}
	if projects == nil {
		projects = []*Project{}
	}
	return projects, nil
}

// LoadProject scans one project folder.
func LoadProject(dir string) (*Project, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	p := &Project{DirName: filepath.Base(dir), Dir: dir, Models: []string{}, Sessions: []*SessionInfo{}}
	sessionIDs := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
			sessionIDs[strings.TrimSuffix(e.Name(), ".jsonl")] = true
		}
	}
	cwds := map[string]int{}
	models := map[string]bool{}
	for _, e := range entries {
		name := e.Name()
		switch {
		case !e.IsDir() && strings.HasSuffix(name, ".jsonl"):
			s, err := ScanSession(filepath.Join(dir, name))
			if err != nil {
				p.Warnings = append(p.Warnings, Warning{File: filepath.Join(dir, name), Message: err.Error()})
				continue
			}
			p.Sessions = append(p.Sessions, s)
			p.Size += s.Size
			p.Tokens.Add(s.Tokens)
			for _, m := range s.Models {
				models[m] = true
			}
			for c, n := range s.cwds {
				cwds[c] += n
			}
			if s.First != nil && (p.First == nil || s.First.Before(*p.First)) {
				p.First = s.First
			}
			if s.Last != nil && (p.Last == nil || s.Last.After(*p.Last)) {
				p.Last = s.Last
			}
		case e.IsDir() && sessionIDs[name]:
			// session data folder (subagents, tool-results): part of the session
		case e.IsDir() && name == "memory":
			_ = filepath.WalkDir(filepath.Join(dir, name), func(_ string, d os.DirEntry, err error) error {
				if err == nil && d.Type().IsRegular() {
					p.MemoryFiles++
				}
				return nil
			})
		case e.IsDir():
			p.Extras = append(p.Extras, name+"/")
		default:
			p.Extras = append(p.Extras, name)
		}
	}
	for m := range models {
		p.Models = append(p.Models, m)
	}
	sort.Strings(p.Models)
	sort.SliceStable(p.Sessions, func(i, j int) bool {
		return sessionTime(p.Sessions[i]).After(sessionTime(p.Sessions[j]))
	})

	p.Root = dominantCWD(cwds, p.DirName)
	if p.Root != "" {
		// cwd may be a subfolder: prefer the repository root if it encodes
		// to the folder name.
		if root, _, ok := FindRepoRoot(p.Root); ok && strings.EqualFold(EncodeProjectPath(root), p.DirName) {
			p.Root = root
		}
		if st, err := os.Stat(p.Root); err == nil && st.IsDir() {
			p.RootExists = true
			p.Remote = ReadOriginURL(p.Root)
			p.RemoteID = NormalizeRemote(p.Remote)
		}
		p.Name = baseName(p.Root)
	} else {
		p.Name = p.DirName
	}
	return p, nil
}

func sessionTime(s *SessionInfo) time.Time {
	if s.Last != nil {
		return *s.Last
	}
	return s.ModTime
}

// baseName returns the last element of a path written in either Windows or
// Unix style, independently of the current OS.
func baseName(p string) string {
	p = strings.TrimRight(p, `/\`)
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// ErrNoProject is returned when no project matches.
var ErrNoProject = errors.New("project not found")

// ResolveProject finds a project by index (as shown by list), name, path or
// folder name. If arg is empty, the project containing cwd is used.
func ResolveProject(projects []*Project, arg, cwd string) (*Project, error) {
	if arg == "" {
		if cwd == "" {
			return nil, errors.New("no project given")
		}
		var best *Project
		for _, p := range projects {
			if p.Root != "" && isWithin(cwd, p.Root) && (best == nil || len(p.Root) > len(best.Root)) {
				best = p
			}
		}
		if best == nil {
			return nil, fmt.Errorf("%w: current directory %s is not a Claude Code project; pass a project index, name or path", ErrNoProject, cwd)
		}
		return best, nil
	}
	if n, err := strconv.Atoi(arg); err == nil {
		for _, p := range projects {
			if p.Index == n {
				return p, nil
			}
		}
		return nil, fmt.Errorf("%w: no project with index %d", ErrNoProject, n)
	}
	// Path (absolute or relative)
	if strings.ContainsAny(arg, `/\`) || arg == "." || arg == ".." {
		abs, err := filepath.Abs(arg)
		if err == nil {
			for _, p := range projects {
				if p.Root != "" && samePath(abs, p.Root) {
					return p, nil
				}
			}
			enc := EncodeProjectPath(abs)
			for _, p := range projects {
				if strings.EqualFold(p.DirName, enc) {
					return p, nil
				}
			}
		}
	}
	var matches []*Project
	for _, p := range projects {
		if strings.EqualFold(p.Name, arg) || strings.EqualFold(p.DirName, arg) {
			matches = append(matches, p)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return nil, fmt.Errorf("%w: %q", ErrNoProject, arg)
	default:
		var idx []string
		for _, m := range matches {
			idx = append(idx, strconv.Itoa(m.Index))
		}
		return nil, fmt.Errorf("project name %q is ambiguous (indexes %s): use the index or the path", arg, strings.Join(idx, ", "))
	}
}

// samePath compares two native paths, case-insensitively where the
// filesystem usually is.
func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if caseInsensitiveFS() {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// isWithin reports whether path is root or inside it (native paths).
func isWithin(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	if caseInsensitiveFS() {
		if r2, err := filepath.Rel(strings.ToLower(root), strings.ToLower(path)); err == nil {
			rel = r2
		}
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
