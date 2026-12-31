package manazashi

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func setupCache(t *testing.T) string {
	t.Helper()
	requireUpdateTools(t)
	cache := t.TempDir()
	t.Setenv("MANAZASHI_CACHE_DIR", cache)
	return cache
}

func setupIndexedRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, root, "a.rb", originalSource)
	runGit(t, root, "init")
	commitTestRepo(t, root, "initial")
	return root
}

func assertSameProject(t *testing.T, a, b string, want bool) {
	t.Helper()
	if got := filepath.Dir(defaultDBPath(a)) == filepath.Dir(defaultDBPath(b)); got != want {
		t.Fatalf("%s and %s in the same project = %t, want %t", a, b, got, want)
	}
	if defaultDBPath(a) == defaultDBPath(b) {
		t.Fatalf("%s and %s share a database", a, b)
	}
}

func TestDefaultDBPathGroupsByProject(t *testing.T) {
	cache := setupCache(t)
	base := t.TempDir()
	main := filepath.Join(base, "main")
	if err := os.MkdirAll(filepath.Join(main, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, main, "sub/a.rb", originalSource)
	runGit(t, main, "init")
	commitTestRepo(t, main, "initial")
	path := func(name string) string { return filepath.Join(base, name) }
	runGit(t, main, "worktree", "add", "-b", "topic", path("linked"))
	runGit(t, base, "clone", main, "clone")
	runGit(t, base, "clone", "--bare", main, "bare.git")
	runGit(t, path("bare.git"), "worktree", "add", "-b", "one", path("bare-one"))
	runGit(t, path("bare.git"), "worktree", "add", "-b", "two", path("bare-two"))
	runGit(t, main, "-c", "protocol.file.allow=always", "submodule", "add", path("clone"), "module")

	assertSameProject(t, main, path("linked"), true)
	assertSameProject(t, main, filepath.Join(main, "sub"), true)
	assertSameProject(t, path("bare-one"), path("bare-two"), true)
	assertSameProject(t, main, path("clone"), false)
	assertSameProject(t, main, filepath.Join(main, "module"), false)
	if err := os.Symlink(main, path("link")); err != nil {
		t.Skip("symbolic links are not available")
	}
	assertSameProject(t, main, path("link"), true)
	assertSameProject(t, main, filepath.Join(path("link"), "sub"), true)

	outside := t.TempDir()
	if got := defaultDBPath(outside); filepath.Dir(got) != cache {
		t.Fatalf("path outside Git = %s, want it directly in %s", got, cache)
	}

	want := defaultDBPath(main)
	t.Setenv("GIT_DIR", filepath.Join(path("clone"), ".git"))
	if got := defaultDBPath(main); got != want {
		t.Fatalf("path with GIT_DIR = %s, want %s", got, want)
	}
}

// moveToFlatPath leaves the files as an earlier version did.
func moveToFlatPath(t *testing.T, root string) (db, flat string) {
	t.Helper()
	db, flat = defaultDBPath(root), flatDBPath(root)
	for _, path := range []func(string) string{func(db string) string { return db }, operationLogPath} {
		if err := os.Rename(path(db), path(flat)); err != nil {
			t.Fatal(err)
		}
	}
	return db, flat
}

func assertExists(t *testing.T, path string, want bool) {
	t.Helper()
	if got := fileExists(path); got != want {
		t.Fatalf("%s exists = %t, want %t", path, got, want)
	}
}

func TestReadersUseFlatIndexWithoutMovingIt(t *testing.T) {
	setupCache(t)
	root := setupIndexedRepo(t)
	captureRunOutput(t, []string{"rebuild", root})
	db, flat := moveToFlatPath(t, root)
	for _, args := range [][]string{
		{"defs", "-q", "--root", root, "original"},
		{"status", "--root", root},
		{"logs", "--root", root},
		{"path", root},
	} {
		if out := captureRunOutput(t, args); !strings.Contains(out, "a.rb") && !strings.Contains(out, flat) && args[0] != "logs" {
			t.Fatalf("%v = %q, want the flat index", args, out)
		}
	}
	if out := captureRunOutput(t, []string{"logs", "--root", root}); !strings.Contains(out, "rebuild") {
		t.Fatalf("logs = %q, want the flat log", out)
	}
	captureRunOutput(t, []string{"init", "--format", "json", root})
	assertExists(t, flat, true)
	assertExists(t, db, false)
}

func TestBuildsMoveFlatIndex(t *testing.T) {
	for _, operation := range []string{"update", "rebuild"} {
		t.Run(operation, func(t *testing.T) {
			setupCache(t)
			root := setupIndexedRepo(t)
			captureRunOutput(t, []string{"rebuild", root})
			db, flat := moveToFlatPath(t, root)
			writeTestFile(t, root, "a.rb", afterSource)
			captureRunOutput(t, []string{operation, root})
			for _, path := range []string{flat, operationLogPath(flat), indexLockPath(flat), indexLockPath(db)} {
				assertExists(t, path, false)
			}
			assertSQLiteValue(t, db, "select name from symbols;", "after")
			assertSQLiteValue(t, operationLogPath(db), "select group_concat(operation) from (select operation from build_runs order by id);", "rebuild,"+operation)
		})
	}
}

func TestBuildsPreferProjectIndex(t *testing.T) {
	setupCache(t)
	root := setupIndexedRepo(t)
	captureRunOutput(t, []string{"rebuild", root})
	db, flat := moveToFlatPath(t, root)
	captureRunOutput(t, []string{"rebuild", "--db", db, root})
	writeTestFile(t, root, "a.rb", afterSource)
	captureRunOutput(t, []string{"update", root})
	assertSQLiteValue(t, db, "select name from symbols;", "after")
	assertSQLiteValue(t, flat, "select name from symbols;", "original")
}

func TestExplicitFlatDBIsNotMoved(t *testing.T) {
	setupCache(t)
	root := setupIndexedRepo(t)
	captureRunOutput(t, []string{"rebuild", root})
	db, flat := moveToFlatPath(t, root)
	captureRunOutput(t, []string{"update", "--db", flat, root})
	assertExists(t, flat, true)
	assertExists(t, db, false)
}

func TestFlatIndexOfAnotherRootIsNotMoved(t *testing.T) {
	setupCache(t)
	root := setupIndexedRepo(t)
	captureRunOutput(t, []string{"rebuild", root})
	db, flat := moveToFlatPath(t, root)
	setMeta(t, flat, "root", "/another/root")
	if err := Run([]string{"update", root}); err == nil || !strings.Contains(err.Error(), "index not found") {
		t.Fatalf("update error = %v, want index not found", err)
	}
	assertExists(t, db, false)
	captureRunOutput(t, []string{"rebuild", root})
	assertSQLiteValue(t, db, "select name from symbols;", "original")
	assertMetaValue(t, flat, "root", "/another/root")
}

func TestBuildsSkipWhileFlatIndexIsLocked(t *testing.T) {
	for _, operation := range []string{"update", "rebuild"} {
		t.Run(operation, func(t *testing.T) {
			setupCache(t)
			root := setupIndexedRepo(t)
			captureRunOutput(t, []string{"rebuild", root})
			db, flat := moveToFlatPath(t, root)
			lock := "operation=update\npid=" + strconv.Itoa(os.Getpid()) + "\n"
			if err := os.WriteFile(indexLockPath(flat), []byte(lock), 0o644); err != nil {
				t.Fatal(err)
			}
			var result struct {
				Skipped bool   `json:"skipped"`
				DB      string `json:"db"`
			}
			decodeRunJSON(t, []string{operation, "--format", "json", root}, &result)
			if !result.Skipped || result.DB != flat {
				t.Fatalf("result = %#v, want a skip for %s", result, flat)
			}
			assertExists(t, db, false)
			assertExists(t, indexLockPath(db), false)
			assertExists(t, indexLockPath(flat), true)

			// The skip is logged next to the index, so the log still moves.
			if err := os.Remove(indexLockPath(flat)); err != nil {
				t.Fatal(err)
			}
			captureRunOutput(t, []string{operation, root})
			assertSQLiteValue(t, operationLogPath(db), "select group_concat(status) from (select status from build_runs order by id);", "succeeded,skipped,succeeded")
		})
	}
}

func TestInterruptedFlatIndexIsNotMovedWithoutItsJournal(t *testing.T) {
	setupCache(t)
	root := setupIndexedRepo(t)
	captureRunOutput(t, []string{"rebuild", root})
	db, flat := moveToFlatPath(t, root)
	if err := os.WriteFile(flat+"-wal", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Run([]string{"update", root}); err == nil || !strings.Contains(err.Error(), "cannot move index") {
		t.Fatalf("update error = %v, want a refusal to move", err)
	}
	assertExists(t, flat, true)
	assertExists(t, db, false)
}
