package core

import (
	"encoding/json"
	"fmt"
	"time"
)

// FormatVersion is the version of the .aipt format written by this build.
const FormatVersion = 1

// PackageExt is the file extension of aiport packages.
const PackageExt = ".aipt"

const manifestName = "manifest.json"

// Manifest describes the content of an .aipt package.
type Manifest struct {
	FormatVersion int               `json:"formatVersion"`
	AiportVersion string            `json:"aiportVersion"`
	CreatedAt     time.Time         `json:"createdAt"`
	Source        SourceInfo        `json:"source"`
	Sessions      []ManifestSession `json:"sessions"`
	Files         []ManifestFile    `json:"files"`
}

// SourceInfo describes the machine and project a package comes from.
type SourceInfo struct {
	OS             string    `json:"os"`
	Arch           string    `json:"arch"`
	Hostname       string    `json:"hostname"`
	PathStyle      PathStyle `json:"pathStyle"`
	ClaudeHome     string    `json:"claudeHome"`
	ProjectDirName string    `json:"projectDirName"`
	ProjectRoot    string    `json:"projectRoot"`
	ProjectName    string    `json:"projectName"`
	GitRemote      string    `json:"gitRemote,omitempty"`
	GitRemoteID    string    `json:"gitRemoteId,omitempty"`
	ClaudeVersion  string    `json:"claudeVersion,omitempty"`
}

// ManifestSession describes one exported session.
type ManifestSession struct {
	SessionID      string     `json:"sessionId"`
	Path           string     `json:"path"`
	Size           int64      `json:"size"`
	SHA256         string     `json:"sha256"`
	FirstTimestamp *time.Time `json:"firstTimestamp,omitempty"`
	LastTimestamp  *time.Time `json:"lastTimestamp,omitempty"`
	Models         []string   `json:"models"`
	Title          string     `json:"title,omitempty"`
	GitBranch      string     `json:"gitBranch,omitempty"`
	ClaudeVersion  string     `json:"claudeVersion,omitempty"`
}

// File kinds inside a package.
const (
	KindSession     = "session"      // sessions/<id>.jsonl
	KindSessionData = "session-data" // sessions/<id>/... (subagents, tool results)
	KindFileHistory = "file-history" // file-history/<id>/...
	KindMemory      = "memory"       // project/memory/... (project auto-memory, no session)
)

const memoryZipDir = "project/memory"

// ManifestFile describes every file stored in the package.
type ManifestFile struct {
	Path      string    `json:"path"`
	Kind      string    `json:"kind"`
	SessionID string    `json:"sessionId,omitempty"` // empty for project-level files
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	ModTime   time.Time `json:"modTime"`
}

// decodeManifest parses a manifest, adapting older format versions.
func decodeManifest(data []byte) (*Manifest, error) {
	var probe struct {
		FormatVersion int `json:"formatVersion"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, fmt.Errorf("invalid manifest: %w", err)
	}
	switch probe.FormatVersion {
	case 1:
		var m Manifest
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, fmt.Errorf("invalid manifest: %w", err)
		}
		return &m, nil
	case 0:
		return nil, fmt.Errorf("invalid manifest: missing formatVersion")
	default:
		return nil, fmt.Errorf("package format version %d is newer than this aiport supports (%d): please upgrade aiport", probe.FormatVersion, FormatVersion)
	}
}
