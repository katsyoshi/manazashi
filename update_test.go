package manazashi

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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
	assertMetaValue(t, db, "vcs_dirty_paths", `["a.rb","b.rs"]`)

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
	assertMetaValue(t, db, "vcs_dirty_paths", "[]")
}

func TestUpdateCandidatesAfterDirtyIndex(t *testing.T) {
	requireUpdateTools(t)
	root := t.TempDir()
	writeTestFile(t, root, "a.go", "package a\n")
	initGitRepo(t, root, ".")
	runGit(t, root, "-c", "user.email=test@example.com", "-c", "user.name=Test", "commit", "-m", "initial")
	existing := map[string]indexedFileState{"a.go": {}}
	head := runGitOutput(t, root, "rev-parse", "HEAD")

	tests := []struct {
		name  string
		meta  map[string]string
		want  map[string]bool
		known bool
	}{
		{"recorded paths", map[string]string{"vcs_dirty": "1", "vcs_dirty_paths": `["a.go"]`}, map[string]bool{"a.go": true}, true},
		{"unknown paths", map[string]string{"vcs_dirty": "0", "vcs_dirty_paths": unknownDirtyPaths}, nil, false},
		{"older dirty index", map[string]string{"vcs_dirty": "1"}, nil, false},
		{"older clean index", map[string]string{"vcs_dirty": "0"}, map[string]bool{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.meta["vcs_revision"] = head
			got, known := updateCandidatePaths(root, existing, tt.meta)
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
