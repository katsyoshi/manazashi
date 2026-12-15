package manazashi

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestImpact(t *testing.T) {
	for _, tool := range []string{"git", "sqlite3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " unavailable")
		}
	}
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "impact.sqlite")
	files := map[string]string{
		"a.go":      "package a\nfunc Work() {}\n// Work example\nfunc use(){\n Work()\n Work()\n}\n",
		"a_test.go": "package a\nfunc TestUse(){ Work() }\n",
		"b.go":      "package a\ntype B struct{}\nfunc (B) Work() {}\n// Worker\n",
	}
	for p, body := range files {
		if err := os.WriteFile(filepath.Join(root, p), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	initGitRepo(t, root, "a.go", "a_test.go", "b.go")
	if err := Run([]string{"rebuild", "--db", db, root}); err != nil {
		t.Fatal(err)
	}
	args := []string{"impact", "--db", db, "--format", "json"}
	var result impactResult
	decodeRunJSON(t, append(args, "--limit", "4", "Work"), &result)
	want := impactSummary{Name: "Work", Definitions: 2, Ambiguous: true, CandidateFiles: 2, CandidateLines: 4, EnclosingSymbols: 2, LikelyTestFiles: 1}
	if result.Summary != want || len(result.Files) != 2 || len(result.Definitions) != 2 {
		t.Fatalf("%+v", result)
	}
	hits := result.Files[0].Hits
	if len(hits) != 3 || hits[0].Scope != nil || hits[1].Scope == nil || hits[1].Scope.Name != "use" || hits[1].Scope.Line != 4 || hits[1].Text != "Work()" || !result.Files[1].LikelyTest {
		t.Fatalf("%+v", hits)
	}
	var s impactSummary
	decodeRunJSON(t, append(args, "--summary", "--limit", "2", "Work"), &s)
	if !s.Truncated || s.CandidateFiles != 1 || s.CandidateLines != 2 || s.EnclosingSymbols != 1 || s.LikelyTestFiles != 0 {
		t.Fatal(s)
	}
	decodeRunJSON(t, append(args, "--summary", "--path", "a_test", "Work"), &s)
	if s.Truncated || s.Definitions != 0 || s.CandidateLines != 1 || s.LikelyTestFiles != 1 {
		t.Fatal(s)
	}
	out := captureRunOutput(t, []string{"impact", "--db", db, "--limit", "2", "Work"})
	for _, part := range []string{"ambiguous name", "partial counts", "[use@4] Work()"} {
		if !strings.Contains(out, part) {
			t.Fatal(out)
		}
	}
	decodeRunJSON(t, append(args, "Unknown"), &result)
	if result.Summary.CandidateLines != 0 || len(result.Files) != 0 || len(result.Definitions) != 0 {
		t.Fatal(result)
	}
}
