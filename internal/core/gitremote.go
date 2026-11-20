package core

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// FindRepoRoot walks up from start looking for a .git entry and returns the
// working tree root and the git directory holding the shared config.
func FindRepoRoot(start string) (root, commonDir string, ok bool) {
	dir := filepath.Clean(start)
	for {
		gitPath := filepath.Join(dir, ".git")
		fi, err := os.Stat(gitPath)
		if err == nil {
			if fi.IsDir() {
				return dir, gitPath, true
			}
			// Worktree or submodule: ".git" is a file "gitdir: <path>".
			if gd, ok := readGitFile(gitPath, dir); ok {
				return dir, resolveCommonDir(gd), true
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", "", false
		}
		dir = parent
	}
}

func readGitFile(path, base string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	line := strings.TrimSpace(string(data))
	const prefix = "gitdir:"
	if !strings.HasPrefix(line, prefix) {
		return "", false
	}
	gd := strings.TrimSpace(line[len(prefix):])
	if !filepath.IsAbs(gd) {
		gd = filepath.Join(base, gd)
	}
	return filepath.Clean(gd), true
}

func resolveCommonDir(gitDir string) string {
	data, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	if err != nil {
		return gitDir
	}
	cd := strings.TrimSpace(string(data))
	if !filepath.IsAbs(cd) {
		cd = filepath.Join(gitDir, cd)
	}
	return filepath.Clean(cd)
}

// ReadOriginURL returns the URL of the "origin" remote of the repository
// containing dir, or "" if there is none. It reads .git/config directly so
// that git does not need to be installed.
func ReadOriginURL(dir string) string {
	_, common, ok := FindRepoRoot(dir)
	if !ok {
		return ""
	}
	f, err := os.Open(filepath.Join(common, "config"))
	if err != nil {
		return ""
	}
	defer f.Close()
	inOrigin := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' {
			sec := strings.Trim(line, "[]")
			sec = strings.Join(strings.Fields(sec), " ")
			inOrigin = sec == `remote "origin"`
			continue
		}
		if !inOrigin {
			continue
		}
		k, v, found := strings.Cut(line, "=")
		if found && strings.EqualFold(strings.TrimSpace(k), "url") {
			return strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	_ = sc.Err() // a read error simply means "no remote"
	return ""
}

// NormalizeRemote turns the various spellings of a git remote URL into a
// comparable identity, e.g. both "https://github.com/a/b.git" and
// "git@github.com:a/b.git" become "github.com/a/b".
func NormalizeRemote(u string) string {
	s := strings.TrimSpace(u)
	if s == "" {
		return ""
	}
	var host, path string
	if i := strings.Index(s, "://"); i >= 0 {
		rest := s[i+3:]
		slash := strings.IndexByte(rest, '/')
		if slash < 0 {
			slash = len(rest)
		}
		if at := strings.LastIndexByte(rest[:slash], '@'); at >= 0 {
			rest = rest[at+1:]
			slash -= at + 1
		}
		host, path = rest[:slash], rest[slash:]
		// ssh://host:port/path and scp-ish ssh://host:path
		if h, p, found := strings.Cut(host, ":"); found {
			host = h
			if !isDigits(p) {
				path = "/" + p + path
			}
		}
	} else if colon := strings.IndexByte(s, ':'); colon > 1 && !strings.ContainsAny(s[:colon], `/\`) {
		// scp-like syntax: [user@]host:path
		rest := s
		if at := strings.LastIndexByte(rest[:colon], '@'); at >= 0 {
			rest = rest[at+1:]
			colon -= at + 1
		}
		host, path = rest[:colon], "/"+rest[colon+1:]
	} else {
		// Local path remote: keep as is, only cleaned.
		return strings.TrimSuffix(filepath.ToSlash(filepath.Clean(s)), ".git")
	}
	path = strings.TrimRight(path, "/")
	path = strings.TrimSuffix(path, ".git")
	path = strings.TrimRight(path, "/")
	return strings.ToLower(host) + path
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
