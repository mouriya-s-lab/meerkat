package checkout

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type DeltaKind string

const (
	DeltaClean      DeltaKind = "clean"
	DeltaBehind     DeltaKind = "behind"
	DeltaDiverged   DeltaKind = "diverged"
	DeltaSyncFailed DeltaKind = "sync_failed"
)

type FileStatus string

const (
	FileAdded    FileStatus = "A"
	FileModified FileStatus = "M"
	FileDeleted  FileStatus = "D"
	FileRenamed  FileStatus = "R"
)

type ChangedFile struct {
	Status  FileStatus `json:"status"`
	Path    string     `json:"path"`
	OldPath string     `json:"oldPath,omitempty"`
}

type Delta struct {
	Kind          DeltaKind     `json:"kind"`
	BaseCommit    string        `json:"baseCommit,omitempty"`
	HeadCommit    string        `json:"headCommit,omitempty"`
	CommitsBehind int           `json:"commitsBehind,omitempty"`
	Files         []ChangedFile `json:"files,omitempty"`
	TotalFiles    int           `json:"totalFiles,omitempty"`
	Truncated     bool          `json:"truncated,omitempty"`
	SyncError     string        `json:"syncError,omitempty"`
}

const DefaultMaxDeltaFiles = 200

func (m *Manager) Delta(ctx context.Context, repo, baseCommit, headCommit string, maxFiles int) (Delta, error) {
	if baseCommit == "" || baseCommit == headCommit {
		return Delta{Kind: DeltaClean, BaseCommit: baseCommit, HeadCommit: headCommit}, nil
	}
	if !commitPattern.MatchString(baseCommit) {
		return Delta{}, fmt.Errorf("delta %s: %q is not a commit id", repo, baseCommit)
	}
	if !commitPattern.MatchString(headCommit) {
		return Delta{}, fmt.Errorf("delta %s: %q is not a commit id", repo, headCommit)
	}
	defer m.lock(repo)()
	if err := m.ensureClone(ctx, repo); err != nil {
		return Delta{}, err
	}
	cloneDir := m.clone(repo)
	for _, c := range []string{baseCommit, headCommit} {
		if _, err := git(ctx, cloneDir, "cat-file", "-e", c+"^{commit}"); err != nil {
			if _, ferr := git(ctx, cloneDir, "fetch", "origin", c); ferr != nil {
				return Delta{Kind: DeltaDiverged, BaseCommit: baseCommit, HeadCommit: headCommit}, nil
			}
		}
	}
	return computeDelta(ctx, cloneDir, baseCommit, headCommit, maxFiles)
}

func (m *Manager) LocalDelta(ctx context.Context, repo, baseCommit, headCommit string, maxFiles int) (Delta, bool, error) {
	if baseCommit == "" || baseCommit == headCommit {
		return Delta{Kind: DeltaClean, BaseCommit: baseCommit, HeadCommit: headCommit}, true, nil
	}
	if !commitPattern.MatchString(baseCommit) || !commitPattern.MatchString(headCommit) {
		return Delta{Kind: DeltaBehind, BaseCommit: baseCommit, HeadCommit: headCommit}, false, nil
	}
	defer m.lock(repo)()
	cloneDir := m.clone(repo)
	if _, err := os.Stat(filepath.Join(cloneDir, ".git")); err != nil {
		if os.IsNotExist(err) {
			return Delta{Kind: DeltaBehind, BaseCommit: baseCommit, HeadCommit: headCommit}, false, nil
		}
		return Delta{}, false, err
	}
	for _, c := range []string{baseCommit, headCommit} {
		if _, err := git(ctx, cloneDir, "cat-file", "-e", c+"^{commit}"); err != nil {
			return Delta{Kind: DeltaBehind, BaseCommit: baseCommit, HeadCommit: headCommit}, false, nil
		}
	}
	d, err := computeDelta(ctx, cloneDir, baseCommit, headCommit, maxFiles)
	if err != nil {
		return Delta{}, false, err
	}
	return d, true, nil
}

func computeDelta(ctx context.Context, dir, baseCommit, headCommit string, maxFiles int) (Delta, error) {
	if maxFiles <= 0 {
		maxFiles = DefaultMaxDeltaFiles
	}
	code, _, err := gitExit(ctx, dir, "merge-base", "--is-ancestor", baseCommit, headCommit)
	if err != nil {
		return Delta{}, err
	}
	if code == 1 {
		return Delta{Kind: DeltaDiverged, BaseCommit: baseCommit, HeadCommit: headCommit}, nil
	}
	if code != 0 {
		return Delta{}, fmt.Errorf("git merge-base --is-ancestor exited %d", code)
	}
	countOut, err := git(ctx, dir, "rev-list", "--count", baseCommit+".."+headCommit)
	if err != nil {
		return Delta{}, err
	}
	commitsBehind, err := strconv.Atoi(strings.TrimSpace(countOut))
	if err != nil {
		return Delta{}, fmt.Errorf("parse rev-list count %q: %w", countOut, err)
	}
	diffRaw, err := gitRaw(ctx, dir, "diff", "--name-status", "-z", "-M", baseCommit+".."+headCommit)
	if err != nil {
		return Delta{}, err
	}
	files, total, truncated := parseNameStatusZ(diffRaw, maxFiles)
	return Delta{
		Kind:          DeltaBehind,
		BaseCommit:    baseCommit,
		HeadCommit:    headCommit,
		CommitsBehind: commitsBehind,
		Files:         files,
		TotalFiles:    total,
		Truncated:     truncated,
	}, nil
}

func parseNameStatusZ(raw []byte, maxFiles int) (files []ChangedFile, total int, truncated bool) {
	if len(raw) == 0 {
		return nil, 0, false
	}
	parts := bytes.Split(raw, []byte{0})
	if len(parts) > 0 && len(parts[len(parts)-1]) == 0 {
		parts = parts[:len(parts)-1]
	}
	var all []ChangedFile
	for i := 0; i < len(parts); {
		status := string(parts[i])
		i++
		if status == "" || i >= len(parts) {
			break
		}
		switch status[0] {
		case 'R':
			if i+1 >= len(parts) {
				i = len(parts)
				break
			}
			oldPath := string(parts[i])
			newPath := string(parts[i+1])
			i += 2
			all = append(all, ChangedFile{Status: FileRenamed, Path: newPath, OldPath: oldPath})
		case 'C':
			if i+1 >= len(parts) {
				i = len(parts)
				break
			}
			newPath := string(parts[i+1])
			i += 2
			all = append(all, ChangedFile{Status: FileAdded, Path: newPath})
		case 'A':
			p := string(parts[i])
			i++
			all = append(all, ChangedFile{Status: FileAdded, Path: p})
		case 'D':
			p := string(parts[i])
			i++
			all = append(all, ChangedFile{Status: FileDeleted, Path: p})
		default:
			p := string(parts[i])
			i++
			all = append(all, ChangedFile{Status: FileModified, Path: p})
		}
	}
	total = len(all)
	if maxFiles > 0 && total > maxFiles {
		return all[:maxFiles], total, true
	}
	return all, total, false
}
