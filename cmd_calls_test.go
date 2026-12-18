package manazashi

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestImpactCalls(t *testing.T) {
	for _, tool := range []string{"git", "sqlite3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " unavailable")
		}
	}
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "calls.sqlite")
	files := map[string]string{
		"a.rb": `class Item
  def self.save!; end
  def save!; end
  def submit
    # save!
    puts "item.save!"
    send(:save!)
    item.save!; other&.save!
    save! item
    save!()
    item.save
    save = 1
    puts save
    puts "saved #{item.save!}"
  end
end
`,
		"b.go": "package b\nfunc Run(){ obj.Run(); Run() }\n// Run()\nvar _ = obj.Run\n",
	}
	for p, body := range files {
		if err := os.WriteFile(filepath.Join(root, p), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	initGitRepo(t, root, "a.rb", "b.go")
	if err := Run([]string{"rebuild", "--db", db, root}); err != nil {
		t.Fatal(err)
	}
	t.Run("refs", func(t *testing.T) {
		base := []string{"refs", "--db", db, "--calls"}
		var detail refsJSONResult
		decodeRunJSON(t, append(base, "--language", "ruby", "--path", "a.rb", "--kind", "method", "--limit", "1", "--details", "--format", "json", "save!"), &detail)
		q := detail.Query
		if !q.CallsOnly || !q.CaseSensitive || q.Limit != 1 || q.Language == nil || *q.Language != "ruby" || q.Path == nil || *q.Path != "a.rb" || len(q.Kinds) != 1 || len(detail.Definitions) != 2 || len(detail.Candidates) != 1 {
			t.Fatal(detail)
		}
		hit := detail.Candidates[0]
		if hit.Line != 8 || hit.Language == nil || *hit.Language != "ruby" {
			t.Fatal(hit)
		}
		var compact refsCompactJSONResult
		decodeRunJSON(t, append(base, "--format", "json", "--kind", "function", "save!"), &compact)
		if len(compact.Definitions) != 0 || len(compact.Candidates) != 1 || len(compact.Candidates[0].Lines) != 4 || !compact.Query.CallsOnly {
			t.Fatal(compact)
		}
		if got := captureRunOutput(t, append(base, "-q", "save!")); !strings.HasSuffix(got, "candidates\na.rb|8,9,10,14\n") {
			t.Fatal(got)
		}
		if got := captureRunOutput(t, append(base, "--format", "json", "--details", "Missing")); !strings.Contains(got, `"definitions":[],"candidates":[]`) {
			t.Fatal(got)
		}
		if err := Run(append(base, "--ignore-case", "save!")); err == nil {
			t.Fatal("expected incompatible flags")
		}
	})
	args := []string{"impact", "--db", db, "--calls", "--format", "json"}
	query := func(extra ...string) impactResult {
		var r impactResult
		decodeRunJSON(t, append(args, extra...), &r)
		return r
	}
	r := query("--language", "ruby", "save!")
	s := r.Summary
	if !s.CallsOnly || s.CallSites != 5 || s.CandidateLines != 4 || s.IncompleteFiles != 0 || !s.Ambiguous || s.EnclosingSymbols != 1 {
		t.Fatalf("%+v", r)
	}
	h := r.Files[0].Hits[0]
	if h.Line != 8 || h.CallSites != 2 || h.Scope == nil || h.Scope.Name != "submit" {
		t.Fatal(h)
	}
	if s := query("--limit", "1", "save!").Summary; !s.Truncated || s.CallSites != 2 {
		t.Fatal(s)
	}
	if s := query("save").Summary; s.CallSites != 1 {
		t.Fatal(s)
	}
	if s := query("Run").Summary; s.CallSites != 2 || s.CandidateLines != 1 {
		t.Fatal(s)
	}
	if err := Run(append(args, "--language", "java", "Run")); err == nil {
		t.Fatal("accepted unsupported language")
	}
	if err := os.WriteFile(filepath.Join(root, "a.rb"), []byte("obj.save!\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if s := query("save!").Summary; s.CallSites != 5 {
		t.Fatal(s)
	}
	if err := Run([]string{"update", "--db", db, root}); err != nil {
		t.Fatal(err)
	}
	if s := query("save!").Summary; s.CallSites != 1 || s.Definitions != 0 {
		t.Fatal(s)
	}
}

func TestCallIndexLifecycle(t *testing.T) {
	for _, tool := range []string{"git", "sqlite3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " unavailable")
		}
	}
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "sites.sqlite")
	write := func(p, s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, p), []byte(s), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("item.rb", "class Item < Base\n include M\n attr_reader :size\nend\n")
	write("item.rs", "impl Work for Item { fn run(&self) { trace!(a); trace!(b); } }")
	initGitRepo(t, root, "item.rb", "item.rs")
	build := func(cmd string) {
		t.Helper()
		if err := Run([]string{cmd, "--db", db, root}); err != nil {
			t.Fatal(err)
		}
	}
	build("rebuild")
	assertSQLiteValue(t, db, "select count(*) from relations", "3")
	assertSQLiteValue(t, db, "select name from ruby_declarations", "attr_reader")
	var r impactResult
	decodeRunJSON(t, []string{"impact", "--calls", "--language", "rust", "--format", "json", "--db", db, "trace"}, &r)
	if r.Summary.CallSites != 2 || r.Summary.CandidateLines != 1 {
		t.Fatal(r)
	}
	if got := captureRunOutput(t, []string{"refs", "--db", db, "--language", "rust", "--calls", "trace"}); !strings.Contains(got, "call sites:") || strings.Count(got, "trace!(a)") != 1 {
		t.Fatal(got)
	}
	write("item.rb", "class Item\n prepend Hooks\nend\n")
	runGit(t, root, "rm", "--cached", "item.rs")
	build("update")
	assertSQLiteValue(t, db, "select name from calls", "prepend")
	assertSQLiteValue(t, db, "select target from relations", "Hooks")
	assertSQLiteValue(t, db, "select count(*) from ruby_declarations", "0")
	assertSQLiteValue(t, db, "pragma foreign_key_check", "")
	assertSQLiteValue(t, db, "update meta set value='4' where key='schema_version'; select changes()", "1")
	if err := Run([]string{"impact", "--calls", "--db", db, "trace"}); err == nil || !strings.Contains(err.Error(), "rebuild") {
		t.Fatalf("old schema: %v", err)
	}
}
