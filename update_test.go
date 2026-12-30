package manazashi

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func requireUpdateTools(t *testing.T) {
	t.Helper()
	for _, name := range []string{"sqlite3", "git"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip(name + " command not found")
		}
	}
}

func writeTestFile(t *testing.T, root, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

// indexContents reads every source-derived row without internal IDs, which may
// differ between an updated and a rebuilt database.
func indexContents(t *testing.T, db string) []string {
	t.Helper()
	queries := []string{
		"select path, content_hash, index_status, calls_incomplete from files order by 1",
		"select f.path, l.line, l.text from lines l join files f on f.id = l.file_id order by 1, 2",
		"select path, line, kind, name, end_line, signature, context from symbols order by 1, 2, 3, 4",
		"select f.path, c.line, c.column, c.name from calls c join files f on f.id = c.file_id order by 1, 2, 3",
		"select f.path, r.line, r.column, r.target from relations r join files f on f.id = r.file_id order by 1, 2, 3",
		"select path, line_count, symbol_count from file_metrics order by 1",
	}
	if hasFTS5() {
		queries = append(queries,
			"select path, content from files_fts order by 1",
			"select path, name, kind, signature from symbols_fts order by 1, 2, 3, 4",
		)
	}
	contents := make([]string, len(queries))
	for i, query := range queries {
		out, err := sqliteQueryOutput(db, query)
		if err != nil {
			t.Fatal(err)
		}
		contents[i] = out
	}
	return contents
}

func assertUpdateMatchesRebuild(t *testing.T, db, root string) {
	t.Helper()
	captureRunOutput(t, []string{"update", "--db", db, root})
	fresh := filepath.Join(t.TempDir(), "fresh.sqlite")
	captureRunOutput(t, []string{"rebuild", "--db", fresh, root})
	if got, want := indexContents(t, db), indexContents(t, fresh); !reflect.DeepEqual(got, want) {
		t.Fatalf("updated index = %q, want rebuilt contents %q", got, want)
	}
}

func assertDirtyPaths(t *testing.T, db string, want ...string) {
	t.Helper()
	meta, err := loadMeta(db)
	if err != nil {
		t.Fatal(err)
	}
	record, known := indexedPathsRecord(meta)
	got := record.Paths
	if !known || len(got) != len(want) || len(want) > 0 && !reflect.DeepEqual(got, want) {
		t.Fatalf("indexed dirty paths = %q, %v, want %q", got, known, want)
	}
}

// updateWithoutDirtyPaths leaves vcs_dirty_paths as it was, like a version that
// does not know the key.
func updateWithoutDirtyPaths(t *testing.T, db, root string) {
	t.Helper()
	meta, err := loadMeta(db)
	if err != nil {
		t.Fatal(err)
	}
	captureRunOutput(t, []string{"update", "--db", db, root})
	query := "update meta set value = " + quote(meta["vcs_dirty_paths"]) + " where key = 'vcs_dirty_paths';"
	if out, err := exec.Command("sqlite3", "-batch", db, query).CombinedOutput(); err != nil {
		t.Fatalf("restore dirty paths: %v: %s", err, out)
	}
}

func TestUpdateIgnoresDirtyPathsFromEarlierState(t *testing.T) {
	requireUpdateTools(t)
	const original, edited = "def original; end\n", "def edited; end\n"
	tests := []struct {
		name  string
		setup func(t *testing.T, db, root string)
	}{
		{"recorded while clean", func(t *testing.T, db, root string) {
			captureRunOutput(t, []string{"rebuild", "--db", db, root})
		}},
		{"recorded while another file was dirty", func(t *testing.T, db, root string) {
			writeTestFile(t, root, "b.rb", edited)
			captureRunOutput(t, []string{"rebuild", "--db", db, root})
		}},
		{"recorded while clean after the same edit", func(t *testing.T, db, root string) {
			writeTestFile(t, root, "a.rb", edited)
			captureRunOutput(t, []string{"rebuild", "--db", db, root})
			writeTestFile(t, root, "a.rb", original)
			captureRunOutput(t, []string{"update", "--db", db, root})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeTestFile(t, root, "a.rb", original)
			writeTestFile(t, root, "b.rb", original)
			runGit(t, root, "init")
			commitTestRepo(t, root, "initial")
			db := filepath.Join(t.TempDir(), "index.sqlite")
			tt.setup(t, db, root)

			writeTestFile(t, root, "a.rb", edited)
			updateWithoutDirtyPaths(t, db, root)
			writeTestFile(t, root, "a.rb", original)
			assertUpdateMatchesRebuild(t, db, root)
		})
	}
}

func TestUpdateTreatsCandidatePathsLiterally(t *testing.T) {
	requireUpdateTools(t)
	if runtime.GOOS == "windows" {
		t.Skip("file names contain characters reserved on Windows")
	}
	for _, name := range []string{":foo.rb", ":(top)foo.rb", "[a].rb"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			original := "def original; end\n"
			writeTestFile(t, root, name, original)
			writeTestFile(t, root, "other.rb", original)
			runGit(t, root, "init")
			commitTestRepo(t, root, "initial")
			db := filepath.Join(t.TempDir(), "index.sqlite")
			captureRunOutput(t, []string{"rebuild", "--db", db, root})
			for _, contents := range []string{"def edited; end\n", original} {
				writeTestFile(t, root, name, contents)
				assertUpdateMatchesRebuild(t, db, root)
				assertSQLiteValue(t, db, "select count(*) from files;", "2")
			}
		})
	}
}

func TestUpdateFollowsDirtyWorkTree(t *testing.T) {
	requireUpdateTools(t)
	root := t.TempDir()
	original := map[string]string{
		"a.rb": "class A < Base\n  def a = helper(1)\nend\n",
		"b.rs": "fn b() { a(); }\n",
		"c.go": "package c\n\nfunc C() { d() }\n",
	}
	for name, contents := range original {
		writeTestFile(t, root, name, contents)
	}
	initGitRepo(t, root, ".")
	runGit(t, root, "-c", "user.email=test@example.com", "-c", "user.name=Test", "commit", "-m", "initial")
	db := filepath.Join(t.TempDir(), "index.sqlite")
	captureRunOutput(t, []string{"rebuild", "--db", db, root})

	writeTestFile(t, root, "a.rb", "class A\n  def dirty = other(1)\nend\n")
	writeTestFile(t, root, "b.rs", "fn dirty_b() {}\n")
	assertUpdateMatchesRebuild(t, db, root)
	assertDirtyPaths(t, db, "a.rb", "b.rs")

	// The reverted file is no longer dirty in Git, but the index still has its
	// dirty contents.
	writeTestFile(t, root, "a.rb", original["a.rb"])
	if err := os.Remove(filepath.Join(root, "c.go")); err != nil {
		t.Fatal(err)
	}
	assertUpdateMatchesRebuild(t, db, root)

	writeTestFile(t, root, "b.rs", original["b.rs"])
	writeTestFile(t, root, "c.go", original["c.go"])
	assertUpdateMatchesRebuild(t, db, root)
	assertDirtyPaths(t, db)
}

func TestUpdateCandidatesAfterDirtyIndex(t *testing.T) {
	requireUpdateTools(t)
	root := t.TempDir()
	writeTestFile(t, root, "a.go", "package a\n")
	initGitRepo(t, root, ".")
	runGit(t, root, "-c", "user.email=test@example.com", "-c", "user.name=Test", "commit", "-m", "initial")
	existing := map[string]indexedFileState{"a.go": {}}
	head := runGitOutput(t, root, "rev-parse", "HEAD")
	recorded := func(dirty, hash string) string {
		return fmt.Sprintf(`{"root":%q,"revision":%q,"dirty":%q,"dirty_hash":%q,"paths":["a.go"]}`, root, head, dirty, hash)
	}

	tests := []struct {
		name  string
		meta  map[string]string
		want  map[string]bool
		known bool
	}{
		{"recorded paths", map[string]string{"vcs_dirty": "1", "vcs_dirty_hash": "h", "vcs_dirty_paths": recorded("1", "h")}, map[string]bool{"a.go": true}, true},
		{"different hash", map[string]string{"vcs_dirty": "1", "vcs_dirty_hash": "new", "vcs_dirty_paths": recorded("1", "h")}, nil, false},
		{"different dirty state", map[string]string{"vcs_dirty": "1", "vcs_dirty_hash": "h", "vcs_dirty_paths": recorded("0", "h")}, nil, false},
		{"different revision", map[string]string{"vcs_dirty": "1", "vcs_dirty_hash": "h", "vcs_dirty_paths": fmt.Sprintf(`{"root":%q,"revision":"other","dirty":"1","dirty_hash":"h","paths":["a.go"]}`, root)}, nil, false},
		{"path list without state", map[string]string{"vcs_dirty": "0", "vcs_dirty_paths": `["a.go"]`}, nil, false},
		{"state without hash", map[string]string{"vcs_dirty": "1", "vcs_dirty_paths": recorded("1", "")}, nil, false},
		{"unknown paths", map[string]string{"vcs_dirty": "0", "vcs_dirty_paths": unknownDirtyPaths}, nil, false},
		{"older dirty index", map[string]string{"vcs_dirty": "1"}, nil, false},
		{"older clean index", map[string]string{"vcs_dirty": "0"}, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.meta["vcs_revision"] = head
			tt.meta["root"] = root
			got, known := updateCandidatePaths(root, existing, tt.meta, beginScan(root))
			if known != tt.known || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("candidates = %v, %v, want %v, %v", got, known, tt.want, tt.known)
			}
		})
	}
}

func TestWalkGitTrackedFileSetHandlesManyCandidates(t *testing.T) {
	requireUpdateTools(t)
	root := t.TempDir()
	candidates := map[string]bool{}
	for i := 0; i <= maxPathArguments; i++ {
		name := fmt.Sprintf("f%d.txt", i)
		writeTestFile(t, root, name, "x\n")
		candidates[name] = true
	}
	writeTestFile(t, root, "other.txt", "x\n")
	initGitRepo(t, root, ".")
	got := map[string]bool{}
	err := walkGitTrackedFileSet(root, cloneIgnored(nil), defaultMaxBytes, candidates, func(path string, _ fs.FileInfo) error {
		got[filepath.Base(path)] = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, candidates) {
		t.Fatalf("walked %d files, want %d candidates", len(got), len(candidates))
	}
}

func commitTestRepo(t *testing.T, root, message string) {
	t.Helper()
	runGit(t, root, "add", "-A")
	runGit(t, root, "-c", "user.email=test@example.com", "-c", "user.name=Test", "commit", "-m", message)
}

func TestIndexingDuringMergeConflict(t *testing.T) {
	requireUpdateTools(t)
	root := t.TempDir()
	writeTestFile(t, root, "a.rb", "def base; end\n")
	writeTestFile(t, root, "b.rb", "def other; end\n")
	runGit(t, root, "init", "-b", "main")
	commitTestRepo(t, root, "initial")
	db := filepath.Join(t.TempDir(), "index.sqlite")
	captureRunOutput(t, []string{"rebuild", "--db", db, root})

	runGit(t, root, "switch", "-c", "topic")
	writeTestFile(t, root, "a.rb", "def topic; end\n")
	commitTestRepo(t, root, "topic")
	runGit(t, root, "switch", "main")
	writeTestFile(t, root, "a.rb", "def main; end\n")
	commitTestRepo(t, root, "main")
	merge := exec.Command("git", "-C", root, "-c", "user.email=test@example.com", "-c", "user.name=Test", "merge", "topic")
	if out, err := merge.CombinedOutput(); err == nil {
		t.Fatalf("merge succeeded, want conflict: %s", out)
	}
	if got := runGitOutput(t, root, "ls-files", "--unmerged"); got == "" {
		t.Fatal("merge left no unmerged index entries")
	}

	// Covers both update and rebuild while a.rb has several index stages.
	assertUpdateMatchesRebuild(t, db, root)
	assertSQLiteValue(t, db, "select count(*) from files;", "2")
}

func TestUpdateSubdirectoryRoot(t *testing.T) {
	requireUpdateTools(t)
	original := "def original; end\n"
	for _, dirtyIndex := range []bool{false, true} {
		t.Run(fmt.Sprintf("dirty index %t", dirtyIndex), func(t *testing.T) {
			repo := t.TempDir()
			root := filepath.Join(repo, "sub")
			if err := os.Mkdir(root, 0o755); err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, repo, "outside.rb", "def outside; end\n")
			writeTestFile(t, root, "a.rb", original)
			runGit(t, repo, "init")
			commitTestRepo(t, repo, "initial")
			if dirtyIndex {
				writeTestFile(t, root, "a.rb", "def dirty; end\n")
			}
			db := filepath.Join(t.TempDir(), "index.sqlite")
			captureRunOutput(t, []string{"rebuild", "--db", db, root})

			writeTestFile(t, repo, "outside.rb", "def outside_dirty; end\n")
			for _, contents := range []string{"def edited; end\n", original, "def committed; end\n"} {
				writeTestFile(t, root, "a.rb", contents)
				assertUpdateMatchesRebuild(t, db, root)
			}
			commitTestRepo(t, repo, "edit")
			assertUpdateMatchesRebuild(t, db, root)
			runGit(t, repo, "checkout", "-q", "HEAD~1")
			assertUpdateMatchesRebuild(t, db, root)
			assertSQLiteValue(t, db, "select group_concat(name) from symbols;", "original")
		})
	}
}

// changeDuringScan runs change while the given transcoding call is in progress.
// The caller has already read the file at that point, so the scan continues
// with its previous contents.
func changeDuringScan(t *testing.T, call int, change func()) {
	t.Helper()
	original := iconvTranscode
	t.Cleanup(func() { iconvTranscode = original })
	var mu sync.Mutex
	calls := 0
	iconvTranscode = func(data []byte, encoding string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if calls++; calls == call {
			change()
		}
		return string(data), nil
	}
}

func assertIndexStale(t *testing.T, db, root, want string) {
	t.Helper()
	out := captureRunOutput(t, []string{"status", "--db", db, "--root", root})
	if !strings.Contains(out, "index_stale\t"+want) {
		t.Fatalf("status output = %q, want index_stale %s", out, want)
	}
}

func TestRevisionChangeDuringIndexing(t *testing.T) {
	requireUpdateTools(t)
	contents := func(name string) string { return "# coding: EUC-JP\ndef " + name + "; end\n" }
	setup := func(t *testing.T) (string, string) {
		root := t.TempDir()
		writeTestFile(t, root, "a.rb", contents("original"))
		writeTestFile(t, root, "b.rb", "def b; end\n")
		runGit(t, root, "init")
		commitTestRepo(t, root, "initial")
		return root, filepath.Join(t.TempDir(), "index.sqlite")
	}
	commitEdit := func(t *testing.T, root string) func() {
		return func() {
			// Runs on a scan worker, which must not call t.Fatal.
			if err := os.WriteFile(filepath.Join(root, "a.rb"), []byte(contents("committed")), 0o644); err != nil {
				t.Error(err)
			}
			commit := exec.Command("git", "-C", root, "-c", "user.email=test@example.com", "-c", "user.name=Test", "commit", "-am", "during indexing")
			if out, err := commit.CombinedOutput(); err != nil {
				t.Errorf("commit during indexing: %v: %s", err, out)
			}
		}
	}

	t.Run("rebuild", func(t *testing.T) {
		root, db := setup(t)
		changeDuringScan(t, 1, commitEdit(t, root))
		captureRunOutput(t, []string{"rebuild", "--db", db, root})
		assertSQLiteValue(t, db, "select name from symbols where path = 'a.rb';", "original")
		assertIndexStale(t, db, root, "yes")
		assertUpdateMatchesRebuild(t, db, root)
		assertIndexStale(t, db, root, "no")
	})
	t.Run("update", func(t *testing.T) {
		root, db := setup(t)
		changeDuringScan(t, 0, nil)
		captureRunOutput(t, []string{"rebuild", "--db", db, root})
		writeTestFile(t, root, "a.rb", contents("dirty"))
		// The first call hashes the file and the second one indexes it.
		changeDuringScan(t, 2, commitEdit(t, root))
		captureRunOutput(t, []string{"update", "--db", db, root})
		assertSQLiteValue(t, db, "select name from symbols where path = 'a.rb';", "dirty")
		assertIndexStale(t, db, root, "yes")
		assertUpdateMatchesRebuild(t, db, root)
		assertIndexStale(t, db, root, "no")
	})
	t.Run("return to the first revision", func(t *testing.T) {
		root, db := setup(t)
		changeDuringScan(t, 0, nil)
		captureRunOutput(t, []string{"rebuild", "--db", db, root})
		writeTestFile(t, root, "a.rb", contents("dirty"))
		// The commit lands before indexing reads the file again.
		changeDuringScan(t, 1, commitEdit(t, root))
		captureRunOutput(t, []string{"update", "--db", db, root})
		runGit(t, root, "checkout", "-q", "HEAD~1")
		assertSQLiteValue(t, db, "select name from symbols where path = 'a.rb';", "committed")
		assertIndexStale(t, db, root, "yes")
		assertUpdateMatchesRebuild(t, db, root)
		assertIndexStale(t, db, root, "no")
	})
}

func TestStatusReportsRevertedDirtyIndexAsStale(t *testing.T) {
	requireUpdateTools(t)
	root := t.TempDir()
	writeTestFile(t, root, "a.rb", "def original; end\n")
	runGit(t, root, "init")
	commitTestRepo(t, root, "initial")
	writeTestFile(t, root, "a.rb", "def dirty; end\n")
	db := filepath.Join(t.TempDir(), "index.sqlite")
	captureRunOutput(t, []string{"rebuild", "--db", db, root})
	assertIndexStale(t, db, root, "no")
	writeTestFile(t, root, "a.rb", "def original; end\n")
	assertIndexStale(t, db, root, "yes")
	assertUpdateMatchesRebuild(t, db, root)
	assertIndexStale(t, db, root, "no")
}
