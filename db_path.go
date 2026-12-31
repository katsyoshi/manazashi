package manazashi

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// defaultDBPath groups the databases of one repository in a directory. A root
// outside Git has no project and keeps the flat path.
func defaultDBPath(root string) string {
	project, ok := projectIdentity(root)
	if !ok {
		return flatDBPath(root)
	}
	return filepath.Join(defaultCacheDir(), pathHash(project), pathHash(root)+".sqlite")
}

// flatDBPath is the default used before databases were grouped by project.
func flatDBPath(root string) string {
	return filepath.Join(defaultCacheDir(), pathHash(root)+".sqlite")
}

// existingDefaultDBPath returns the database that readers should use. Readers
// never move files, so an index at the flat path stays usable until the next
// update or rebuild.
func existingDefaultDBPath(root string) string {
	db := defaultDBPath(root)
	if flat := flatDBPath(root); !fileExists(db) && fileExists(flat) {
		return flat
	}
	return db
}

func pathHash(path string) string {
	sum := sha256.Sum256([]byte(path))
	return hex.EncodeToString(sum[:])[:16]
}

// projectIdentity returns the Git common directory, which linked worktrees
// share and separate clones and submodules do not.
func projectIdentity(root string) (string, bool) {
	cmd := exec.Command("git", "-C", root, "rev-parse", "--git-common-dir")
	// Git hooks export these for the repository that runs the hook. The path
	// must depend on root alone.
	cmd.Env = environmentWithout("GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR")
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	dir := strings.TrimSuffix(string(out), "\n")
	if dir == "" {
		return "", false
	}
	if !filepath.IsAbs(dir) {
		// Git reports a path relative to the physical directory.
		if resolved, err := filepath.EvalSymlinks(root); err == nil {
			root = resolved
		}
		dir = filepath.Join(root, dir)
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	return filepath.Clean(dir), true
}

func environmentWithout(names ...string) []string {
	var environment []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		excluded := false
		for _, candidate := range names {
			excluded = excluded || name == candidate
		}
		if !excluded {
			environment = append(environment, entry)
		}
	}
	return environment
}

// acquireBuildLock locks the target database. An index at the flat path is
// moved there first, so callers continue as if it had always been in place.
func acquireBuildLock(options buildOptions, operation string, recorder *buildRunRecorder) (*indexLock, error) {
	lock, err := acquireIndexLock(options.db, operation, options.root)
	if err != nil {
		return nil, err
	}
	if options.flatDB == "" || fileExists(options.db) || !fileExists(options.flatDB) {
		return lock, nil
	}
	if err := moveFlatDB(options, operation); err != nil {
		// The index is still at the flat path, and so is its log.
		recorder.db = options.flatDB
		lock.release()
		return nil, err
	}
	return lock, nil
}

func moveFlatDB(options buildOptions, operation string) error {
	// An earlier version locks only the flat path.
	lock, err := acquireIndexLock(options.flatDB, operation, options.root)
	if err != nil {
		return err
	}
	defer lock.release()
	// Reading also lets SQLite recover from an interrupted transaction, whose
	// journal is found by the name of the database.
	meta, err := loadMeta(options.flatDB)
	if err != nil || meta["root"] != options.root {
		// Not an index of this root. Leave it alone and build a new one.
		return nil
	}
	if hasDBSidecars(options.flatDB) {
		return fmt.Errorf("cannot move index %s: another program is using it", options.flatDB)
	}
	// Move the log first. Once the database is moved, the flat path is not
	// looked at again.
	oldLog, newLog := operationLogPath(options.flatDB), operationLogPath(options.db)
	if fileExists(oldLog) && !fileExists(newLog) && !hasDBSidecars(oldLog) {
		if err := os.Rename(oldLog, newLog); err != nil {
			return err
		}
	}
	return os.Rename(options.flatDB, options.db)
}

func hasDBSidecars(db string) bool {
	for _, suffix := range dbSidecarSuffixes {
		if fileExists(db + suffix) {
			return true
		}
	}
	return false
}
