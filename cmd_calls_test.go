package manazashi

import (
	"os"
	"os/exec"
	"path/filepath"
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
	if err := Run(append(args, "--language", "rust", "Run")); err == nil {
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
