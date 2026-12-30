package manazashi

import (
	"io/fs"
	"os"
	"path/filepath"
)

// indexedContents tracks what an operation stores, so the result can be
// compared with the work tree once every file has been read.
type indexedContents struct {
	config buildConfig
	hashes map[string]string
	// scanned holds the state of each file from before it was read.
	scanned map[string]fs.FileInfo
}

func newIndexedContents(config buildConfig, existing map[string]indexedFileState) *indexedContents {
	contents := &indexedContents{
		config:  config,
		hashes:  make(map[string]string, len(existing)),
		scanned: map[string]fs.FileInfo{},
	}
	for path, state := range existing {
		contents.hashes[path] = state.contentHash
	}
	return contents
}

// changedPaths returns files whose indexed contents differ from the work tree.
// It compares the given dirty paths and every scanned file that was modified
// since it was read. The latter finds files that Git reports as clean because
// an edit was indexed and then reverted.
func (c *indexedContents) changedPaths(root string, dirty map[string]bool) ([]string, error) {
	candidates := make(map[string]bool, len(dirty))
	for path := range dirty {
		candidates[path] = true
	}
	for path, before := range c.scanned {
		after, err := os.Lstat(path)
		if err == nil && os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime()) {
			continue
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil, err
		}
		candidates[filepath.ToSlash(rel)] = true
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	current := map[string]string{}
	err := walkGitTrackedFileSet(root, cloneIgnored(c.config.ignoreDirs), c.config.maxBytes, candidates, func(path string, _ fs.FileInfo) error {
		// Files that cannot be read are not indexed either.
		if source, err := readSourceFile(root, path, c.config); err == nil {
			current[source.path] = contentHash(source.data)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var changed []string
	for path := range candidates {
		if c.hashes[path] != current[path] {
			changed = append(changed, path)
		}
	}
	return changed, nil
}
