package manazashi

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const staleWarning = "index may be outdated"

// runCaptured returns both streams, because warnings must not reach stdout.
func runCaptured(t *testing.T, args ...string) (stdout, stderr string, runErr error) {
	t.Helper()
	dir := t.TempDir()
	open := func(name string) *os.File {
		file, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return file
	}
	out, errOut := open("stdout"), open("stderr")
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = out, errOut
	defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()
	runErr = Run(args)
	read := func(file *os.File) string {
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	return read(out), read(errOut), runErr
}

func setupStaleWarning(t *testing.T) (root, db string) {
	t.Helper()
	requireUpdateTools(t)
	root = t.TempDir()
	writeTestFile(t, root, "a.rb", "def original; end\noriginal\n")
	runGit(t, root, "init")
	commitTestRepo(t, root, "initial")
	db = filepath.Join(t.TempDir(), "index.sqlite")
	captureRunOutput(t, []string{"rebuild", "--db", db, root})
	return root, db
}

func assertStaleWarnings(t *testing.T, want int, args ...string) {
	t.Helper()
	_, stderr, err := runCaptured(t, args...)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(stderr, staleWarning); got != want {
		t.Fatalf("%v wrote %d stale warnings, want %d: %q", args, got, want, stderr)
	}
}

func TestQueriesWarnWhenHeadDiffersFromIndex(t *testing.T) {
	root, db := setupStaleWarning(t)
	queries := [][]string{
		{"defs", "original"},
		{"outline", "a.rb"},
		{"refs", "original"},
		{"impact", "original"},
		{"files", "a.rb"},
		{"show", "--line", "1", "a.rb"},
		{"sql", "select path from files"},
		{"stats"},
		{"metrics"},
	}
	type variant struct {
		name string
		args []string
	}
	var variants []variant
	fresh := map[string]string{}
	for _, query := range queries {
		for _, format := range []string{"text", "json"} {
			args := append([]string{query[0], "--db", db, "--format", format}, query[1:]...)
			v := variant{query[0] + " " + format, args}
			variants = append(variants, v)
			stdout, stderr, err := runCaptured(t, args...)
			if err != nil || strings.Contains(stderr, staleWarning) {
				t.Fatalf("%s on a current index: stderr = %q, err = %v", v.name, stderr, err)
			}
			fresh[v.name] = stdout
		}
	}

	oldHead := runGitOutput(t, root, "rev-parse", "HEAD")
	writeTestFile(t, root, "a.rb", "def changed; end\n")
	commitTestRepo(t, root, "change")
	newHead := runGitOutput(t, root, "rev-parse", "HEAD")
	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			stdout, stderr, err := runCaptured(t, v.args...)
			if err != nil {
				t.Fatal(err)
			}
			if stdout != fresh[v.name] {
				t.Fatalf("stdout = %q, want unchanged %q", stdout, fresh[v.name])
			}
			if strings.Count(stderr, "\n") != 1 || !strings.Contains(stderr, staleWarning) ||
				!strings.Contains(stderr, oldHead[:12]) || !strings.Contains(stderr, newHead[:12]) || !strings.Contains(stderr, "update") {
				t.Fatalf("stderr = %q, want one warning naming both revisions and update", stderr)
			}
		})
	}
	assertStaleWarnings(t, 0, "schema", "--db", db)

	captureRunOutput(t, []string{"update", "--db", db, root})
	assertStaleWarnings(t, 0, "defs", "--db", db, "changed")
}

func TestStaleWarningFollowsBranchSwitch(t *testing.T) {
	root, db := setupStaleWarning(t)
	branch := runGitOutput(t, root, "symbolic-ref", "--short", "HEAD")
	runGit(t, root, "switch", "-c", "topic")
	assertStaleWarnings(t, 0, "defs", "--db", db, "original")
	writeTestFile(t, root, "a.rb", "def topic; end\n")
	commitTestRepo(t, root, "topic")
	assertStaleWarnings(t, 1, "defs", "--db", db, "original")
	runGit(t, root, "switch", branch)
	assertStaleWarnings(t, 0, "defs", "--db", db, "original")
}

func TestStaleWarningUsesSelectedRoot(t *testing.T) {
	root, db := setupStaleWarning(t)
	sibling := filepath.Join(t.TempDir(), "sibling")
	runGit(t, root, "worktree", "add", "-b", "topic", sibling)
	writeTestFile(t, sibling, "a.rb", "def topic; end\n")
	commitTestRepo(t, sibling, "topic")
	assertStaleWarnings(t, 0, "defs", "--db", db, "original")
	assertStaleWarnings(t, 1, "defs", "--db", db, "--root", sibling, "original")
}

func TestStaleWarningIsOmitted(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, root, db string)
	}{
		{"for uncommitted changes", func(t *testing.T, root, db string) {
			runGit(t, root, "reset", "--soft", runGitOutput(t, root, "rev-parse", "HEAD~1"))
		}},
		{"while the index is being updated", func(t *testing.T, root, db string) {
			lock := "operation=update\npid=" + strconv.Itoa(os.Getpid()) + "\n"
			if err := os.WriteFile(indexLockPath(db), []byte(lock), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"without a recorded revision", func(t *testing.T, root, db string) {
			setMeta(t, db, "vcs_head", "")
			setMeta(t, db, "vcs_revision", "")
		}},
		{"when the root is gone", func(t *testing.T, root, db string) {
			setMeta(t, db, "root", filepath.Join(root, "missing"))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, db := setupStaleWarning(t)
			writeTestFile(t, root, "a.rb", "def changed; end\n")
			commitTestRepo(t, root, "change")
			assertStaleWarnings(t, 1, "defs", "--db", db, "original")
			tt.setup(t, root, db)
			assertStaleWarnings(t, 0, "defs", "--db", db, "original")
		})
	}
}

func TestStaleWarningDoesNotPrecedeJSONError(t *testing.T) {
	root, db := setupStaleWarning(t)
	writeTestFile(t, root, "a.rb", "def changed; end\n")
	commitTestRepo(t, root, "change")
	args := []string{"sql", "--db", db, "--format", "json", "select missing from files"}
	_, stderr, runErr := runCaptured(t, args...)
	if runErr == nil {
		t.Fatal("query succeeded, want an error")
	}
	var rendered strings.Builder
	rendered.WriteString(stderr)
	if err := WriteError(&rendered, args, runErr); err != nil {
		t.Fatal(err)
	}
	if !json.Valid([]byte(rendered.String())) {
		t.Fatalf("stderr = %q, want one JSON document", rendered.String())
	}
}
