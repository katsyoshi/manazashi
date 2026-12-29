package manazashi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

const maxPathArguments = 1000

type vcsStatus struct {
	kind     string
	revision string
	ref      string
	dirty    string
}

// currentVCSMeta describes the work tree after indexing. scannedDirty lists
// paths that were dirty before the scan; recording them as well means a file
// that was reverted while it was being indexed is checked again next time.
func currentVCSMeta(root string, scannedDirty []string) []metaPair {
	status, ok := currentVCSStatus(root)
	if !ok {
		return nil
	}
	pairs := []metaPair{{"vcs_kind", status.kind}}
	if status.revision != "" {
		pairs = append(pairs,
			metaPair{"vcs_revision", status.revision},
			metaPair{"vcs_head", status.revision},
		)
	}
	if status.ref != "" {
		pairs = append(pairs,
			metaPair{"vcs_ref", status.ref},
			metaPair{"vcs_branch", status.ref},
		)
	}
	indexedHash := ""
	if status.dirty != "" {
		pairs = append(pairs, metaPair{"vcs_dirty", status.dirty})
		if dirtyHash, ok, err := currentDirtyHash(root); err == nil && ok && dirtyHash != "" {
			indexedHash = dirtyHash
			pairs = append(pairs, metaPair{"vcs_dirty_hash", dirtyHash})
		}
	}
	pairs = append(pairs, metaPair{"vcs_dirty_paths", encodeDirtyPaths(root, status, indexedHash, scannedDirty)})
	return pairs
}

// dirtyPathsRecord is stored as vcs_dirty_paths. Versions that do not know the
// key leave it unchanged when they update an index, so it carries the state it
// describes and is ignored once the other metadata has moved on.
type dirtyPathsRecord struct {
	Revision  string   `json:"revision"`
	Dirty     string   `json:"dirty"`
	DirtyHash string   `json:"dirty_hash"`
	Paths     []string `json:"paths"`
}

// unknownDirtyPaths replaces any previous record and is deliberately not JSON,
// so the next update falls back to checking every tracked file.
const unknownDirtyPaths = "unknown"

func encodeDirtyPaths(root string, status vcsStatus, dirtyHash string, scannedDirty []string) string {
	if status.revision == "" || dirtyHash == "" {
		return unknownDirtyPaths
	}
	dirty, err := dirtyCandidatePaths(root)
	if err != nil {
		return unknownDirtyPaths
	}
	for _, path := range scannedDirty {
		dirty[path] = true
	}
	record := dirtyPathsRecord{
		Revision: status.revision, Dirty: status.dirty, DirtyHash: dirtyHash,
		Paths: make([]string, 0, len(dirty)),
	}
	for path := range dirty {
		// JSON would silently rewrite a path that is not valid UTF-8.
		if !utf8.ValidString(path) {
			return unknownDirtyPaths
		}
		record.Paths = append(record.Paths, path)
	}
	sort.Strings(record.Paths)
	data, err := json.Marshal(record)
	if err != nil {
		return unknownDirtyPaths
	}
	return string(data)
}

// indexedDirtyPaths returns paths whose indexed contents may differ from the
// indexed revision. It reports false when the index does not record them for
// its current state.
func indexedDirtyPaths(meta map[string]string) ([]string, bool) {
	value, ok := meta["vcs_dirty_paths"]
	if !ok {
		return nil, meta["vcs_dirty"] == boolText(false)
	}
	var record dirtyPathsRecord
	if err := json.Unmarshal([]byte(value), &record); err != nil {
		return nil, false
	}
	if record.DirtyHash == "" ||
		record.Revision != meta["vcs_revision"] ||
		record.Dirty != meta["vcs_dirty"] ||
		record.DirtyHash != meta["vcs_dirty_hash"] {
		return nil, false
	}
	return record.Paths, true
}

// dirtyPathsBeforeScan is best effort: the list recorded after indexing still
// covers the usual case.
func dirtyPathsBeforeScan(root string) []string {
	dirty, err := dirtyCandidatePaths(root)
	if err != nil {
		return nil
	}
	paths := make([]string, 0, len(dirty))
	for path := range dirty {
		paths = append(paths, path)
	}
	return paths
}

func currentVCSStatus(root string) (vcsStatus, bool) {
	if out, err := gitOutput(root, "rev-parse", "--is-inside-work-tree"); err != nil || out != "true" {
		return vcsStatus{}, false
	}
	status := vcsStatus{kind: "git"}
	if revision, err := gitOutput(root, "rev-parse", "--verify", "HEAD"); err == nil {
		status.revision = revision
	}
	if ref, err := gitOutput(root, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		status.ref = ref
	}
	if out, err := gitOutput(root, "status", "--porcelain", "--untracked-files=no"); err == nil {
		status.dirty = boolText(out != "")
	}
	return status, true
}

func gitOutput(root string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s failed: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func walkGitTrackedFiles(root string, ignored map[string]bool, maxBytes int64, fn func(path string, info fs.FileInfo) error) error {
	return walkGitTrackedFileSet(root, ignored, maxBytes, nil, fn)
}

func walkGitTrackedFileSet(root string, ignored map[string]bool, maxBytes int64, candidates map[string]bool, fn func(path string, info fs.FileInfo) error) error {
	if err := requireGitWorkTree(root); err != nil {
		return err
	}
	// Candidates are file names, not patterns; "--" alone does not stop Git from
	// interpreting names such as ":foo.rb".
	args := []string{"-C", root, "--literal-pathspecs", "ls-files", "-z", "--"}
	if candidates != nil && len(candidates) == 0 {
		return nil
	}
	// A branch switch can change more paths than fit on a command line.
	filter := len(candidates) > maxPathArguments
	if candidates == nil || filter {
		args = append(args, ".")
	} else {
		paths := make([]string, 0, len(candidates))
		for path := range candidates {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		args = append(args, paths...)
	}
	cmd := exec.Command("git", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git ls-files failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	previous := ""
	for _, rel := range strings.Split(string(out), "\x00") {
		// Unmerged paths are listed once per index stage, next to each other.
		if rel == "" || rel == previous {
			continue
		}
		previous = rel
		rel = filepath.ToSlash(filepath.Clean(rel))
		if rel == "." || strings.HasPrefix(rel, "../") || filepath.IsAbs(rel) || ignoredPath(rel, ignored) {
			continue
		}
		if filter && !candidates[rel] {
			continue
		}
		if binaryExts[strings.ToLower(filepath.Ext(rel))] {
			continue
		}
		path := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Lstat(path)
		if err != nil || info.IsDir() || !info.Mode().IsRegular() || info.Size() > maxBytes {
			continue
		}
		if err := fn(path, info); err != nil {
			return err
		}
	}
	return nil
}

func updateCandidatePaths(root string, existing map[string]indexedFileState, meta map[string]string) (map[string]bool, bool) {
	if len(existing) == 0 || meta["vcs_revision"] == "" {
		return nil, false
	}
	indexedDirty, ok := indexedDirtyPaths(meta)
	if !ok {
		return nil, false
	}
	current, ok := currentVCSStatus(root)
	if !ok || current.revision == "" {
		return nil, false
	}
	candidates := map[string]bool{}
	for _, path := range indexedDirty {
		candidates[path] = true
	}
	if current.revision != meta["vcs_revision"] {
		paths, err := gitDiffNameOnly(root, meta["vcs_revision"], current.revision)
		if err != nil {
			return nil, false
		}
		for _, path := range paths {
			candidates[path] = true
		}
	}
	dirty, err := dirtyCandidatePaths(root)
	if err != nil {
		return nil, false
	}
	for path := range dirty {
		candidates[path] = true
	}
	return candidates, true
}

func dirtyCandidatePaths(root string) (map[string]bool, error) {
	candidates := map[string]bool{}
	for _, args := range [][]string{
		{"diff", "--name-only", "--relative", "-z", "--no-renames", "--", "."},
		{"diff", "--name-only", "--relative", "-z", "--no-renames", "--cached", "--", "."},
	} {
		paths, err := gitNameOnly(root, args...)
		if err != nil {
			return nil, err
		}
		for _, path := range paths {
			candidates[path] = true
		}
	}
	return candidates, nil
}

func currentDirtyHash(root string) (string, bool, error) {
	candidates, err := dirtyCandidatePaths(root)
	if err != nil {
		return "", false, err
	}
	parts := []string{}
	seen := map[string]bool{}
	err = walkGitTrackedFileSet(root, cloneIgnored(nil), defaultMaxBytes, candidates, func(path string, info fs.FileInfo) error {
		source, err := readSourceFile(root, path, defaultBuildConfig())
		if err != nil {
			return nil
		}
		seen[source.path] = true
		parts = append(parts, source.path+"\t"+contentHash(source.data))
		return nil
	})
	if err != nil {
		return "", false, err
	}
	for rel := range candidates {
		if !seen[rel] {
			parts = append(parts, rel+"\t-")
		}
	}
	sort.Strings(parts)
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:]), true, nil
}

func gitDiffNameOnly(root, oldRevision, newRevision string) ([]string, error) {
	return gitNameOnly(root, "diff", "--name-only", "--relative", "-z", "--no-renames", oldRevision, newRevision, "--", ".")
}

func gitCommitExists(root, revision string) (bool, error) {
	if revision == "" {
		return false, nil
	}
	if err := requireGitWorkTree(root); err != nil {
		return false, err
	}
	cmd := exec.Command("git", "-C", root, "cat-file", "-e", revision+"^{commit}")
	if err := cmd.Run(); err != nil {
		return false, nil
	}
	return true, nil
}

// gitNameOnly returns paths relative to root, matching indexed paths. Diff
// commands need --relative because root may be a repository subdirectory.
func gitNameOnly(root string, args ...string) ([]string, error) {
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("git %s failed: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	paths := []string{}
	for _, rel := range strings.Split(string(out), "\x00") {
		if rel == "" {
			continue
		}
		rel = filepath.ToSlash(filepath.Clean(rel))
		if rel == "." || strings.HasPrefix(rel, "../") || filepath.IsAbs(rel) {
			continue
		}
		paths = append(paths, rel)
	}
	return paths, nil
}

func requireGitWorkTree(root string) error {
	cmd := exec.Command("git", "-C", root, "rev-parse", "--is-inside-work-tree")
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "true" {
		return fmt.Errorf("rebuild and update require a Git work tree: %s", root)
	}
	return nil
}

func ignoredPath(path string, ignored map[string]bool) bool {
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if ignored[part] {
			return true
		}
	}
	return false
}
