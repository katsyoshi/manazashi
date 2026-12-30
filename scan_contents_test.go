package manazashi

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	originalSource = "def original; end\n"
	beforeSource   = "def before; end\n"
	afterSource    = "def after; end\n"
)

func setupTwoDirectories(t *testing.T) string {
	t.Helper()
	requireUpdateTools(t)
	repo := t.TempDir()
	for _, dir := range []string{"a", "b"} {
		if err := os.Mkdir(filepath.Join(repo, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, repo, dir+"/"+dir+".rb", "def "+dir+"; end\n")
	}
	runGit(t, repo, "init")
	commitTestRepo(t, repo, "initial")
	return repo
}

func assertAdoptMatchesRebuild(t *testing.T, db, root string) {
	t.Helper()
	captureRunOutput(t, []string{"update", "--adopt", "--db", db, root})
	assertUpdateMatchesRebuild(t, db, root)
	assertIndexStale(t, db, root, "no")
}

func TestAdoptReplacesRowsOfAnotherSubdirectory(t *testing.T) {
	for _, tt := range []struct{ from, to, want string }{
		{"a", "b", "b.rb"},
		{"a", ".", "a/a.rb,b/b.rb"},
		{".", "b", "b.rb"},
	} {
		t.Run(tt.from+" to "+tt.to, func(t *testing.T) {
			repo := setupTwoDirectories(t)
			db := filepath.Join(t.TempDir(), "index.sqlite")
			captureRunOutput(t, []string{"rebuild", "--db", db, filepath.Join(repo, tt.from)})
			target := filepath.Join(repo, tt.to)
			assertIndexStale(t, db, target, "yes")
			captureRunOutput(t, []string{"update", "--adopt", "--db", db, target})
			assertSQLiteValue(t, db, "select group_concat(path) from (select path from files order by path);", tt.want)
			assertAdoptMatchesRebuild(t, db, target)
		})
	}
}

func TestAdoptIgnoresScopeRecordedForAnotherRoot(t *testing.T) {
	repo := setupTwoDirectories(t)
	a, b := filepath.Join(repo, "a"), filepath.Join(repo, "b")
	db := filepath.Join(t.TempDir(), "index.sqlite")
	captureRunOutput(t, []string{"rebuild", "--db", db, a})
	meta, err := loadMeta(db)
	if err != nil {
		t.Fatal(err)
	}
	// An older version replaces the rows and root but keeps the record.
	captureRunOutput(t, []string{"update", "--adopt", "--db", db, b})
	setMeta(t, db, "vcs_dirty_paths", meta["vcs_dirty_paths"])
	assertAdoptMatchesRebuild(t, db, a)
}

func TestUpdateRepairsIndexWithoutRecordedScope(t *testing.T) {
	repo := setupTwoDirectories(t)
	a, b := filepath.Join(repo, "a"), filepath.Join(repo, "b")
	db := filepath.Join(t.TempDir(), "index.sqlite")
	captureRunOutput(t, []string{"rebuild", "--db", db, a})
	meta, err := loadMeta(db)
	if err != nil {
		t.Fatal(err)
	}
	// The state left by versions that kept rows of a while adopting b.
	setMeta(t, db, "root", b)
	setMeta(t, db, "vcs_dirty_paths", fmt.Sprintf(`{"revision":%q,"dirty":"0","dirty_hash":%q,"paths":[]}`, meta["vcs_revision"], meta["vcs_dirty_hash"]))
	assertUpdateMatchesRebuild(t, db, b)
	assertSQLiteValue(t, db, "select path from files;", "b.rb")
}

func setMeta(t *testing.T, db, key, value string) {
	t.Helper()
	query := "update meta set value = " + quote(value) + " where key = " + quote(key) + ";"
	if out, err := exec.Command("sqlite3", "-batch", db, query).CombinedOutput(); err != nil {
		t.Fatalf("set %s: %v: %s", key, err, out)
	}
}

func TestAdoptSiblingWorktreeStaysIncremental(t *testing.T) {
	for _, subdirectory := range []string{".", "a"} {
		t.Run(subdirectory, func(t *testing.T) {
			repo := setupTwoDirectories(t)
			sibling := filepath.Join(t.TempDir(), "sibling")
			runGit(t, repo, "worktree", "add", "-b", "topic", sibling)
			db := filepath.Join(t.TempDir(), "index.sqlite")
			captureRunOutput(t, []string{"rebuild", "--db", db, filepath.Join(repo, subdirectory)})

			writeTestFile(t, sibling, "a/a.rb", afterSource)
			root := filepath.Join(sibling, subdirectory)
			meta, err := loadMeta(db)
			if err != nil {
				t.Fatal(err)
			}
			existing, err := loadIndexedFileStates(db)
			if err != nil {
				t.Fatal(err)
			}
			candidates, known := updateCandidatePaths(root, existing, meta, beginScan(root))
			if !known || len(candidates) != 1 {
				t.Fatalf("candidates = %v, %v, want only the edited file", candidates, known)
			}
			assertAdoptMatchesRebuild(t, db, root)
		})
	}
}

// editDuringGit writes contents to path immediately before the first matching
// Git command runs. pattern is a shell pattern for the space-separated
// arguments.
type gitEdit struct{ pattern, path, contents string }

func editDuringGit(t *testing.T, edits ...gitEdit) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the Git wrapper is a shell script")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git command not found")
	}
	shellQuote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	dir := t.TempDir()
	script := "#!/bin/sh\n"
	for i, edit := range edits {
		pending := filepath.Join(dir, fmt.Sprintf("pending%d", i))
		if err := os.WriteFile(pending, []byte(edit.contents), 0o644); err != nil {
			t.Fatal(err)
		}
		script += fmt.Sprintf("case \" $* \" in %s) if [ -f %s ]; then mv %s %s; fi;; esac\n",
			edit.pattern, shellQuote(pending), shellQuote(pending), shellQuote(edit.path))
	}
	script += "exec " + shellQuote(git) + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Cleanup(func() {
		for i := range edits {
			if fileExists(filepath.Join(dir, fmt.Sprintf("pending%d", i))) {
				t.Errorf("edit %d was never applied", i)
			}
		}
	})
}

func TestEditDuringIndexingIsReportedAsStale(t *testing.T) {
	// "status" runs after every file was read, and "ls-files" before any.
	const afterScan, beforeScan = `*" status "*`, `*" ls-files "*`
	tests := []struct {
		name    string
		initial string
		edits   []gitEdit
		indexed string
	}{
		{"dirty file edited", beforeSource, []gitEdit{{afterScan, "a.rb", afterSource}}, "before"},
		{"dirty file reverted", beforeSource, []gitEdit{{afterScan, "a.rb", originalSource}}, "before"},
		{"clean file edited", originalSource, []gitEdit{{afterScan, "a.rb", afterSource}}, "original"},
		{"clean file edited and reverted", originalSource, []gitEdit{
			{beforeScan, "a.rb", beforeSource}, {afterScan, "a.rb", originalSource},
		}, "before"},
	}
	for _, operation := range []string{"rebuild", "update"} {
		for _, tt := range tests {
			t.Run(operation+" "+tt.name, func(t *testing.T) {
				requireUpdateTools(t)
				root := t.TempDir()
				writeTestFile(t, root, "a.rb", originalSource)
				writeTestFile(t, root, "b.rb", originalSource)
				runGit(t, root, "init")
				commitTestRepo(t, root, "initial")
				db := filepath.Join(t.TempDir(), "index.sqlite")
				if operation == "update" {
					captureRunOutput(t, []string{"rebuild", "--db", db, root})
					// Check every file, so that clean files are read as well.
					setMeta(t, db, "vcs_dirty_paths", unknownDirtyPaths)
				}
				writeTestFile(t, root, "a.rb", tt.initial)
				edits := append([]gitEdit{}, tt.edits...)
				for i := range edits {
					edits[i].path = filepath.Join(root, edits[i].path)
				}
				editDuringGit(t, edits...)
				captureRunOutput(t, []string{operation, "--db", db, root})
				assertSQLiteValue(t, db, "select name from symbols where path = 'a.rb';", tt.indexed)
				assertIndexStale(t, db, root, "yes")

				// Only the affected file needs to be checked again.
				assertDirtyPaths(t, db, "a.rb")
				assertUpdateMatchesRebuild(t, db, root)
				assertIndexStale(t, db, root, "no")
			})
		}
	}
}
