package manazashi

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestStatsCommandRejectsExtraArgs(t *testing.T) {
	if err := Run([]string{"stats", "extra"}); err == nil {
		t.Fatal("stats with extra arg succeeded, want failure")
	}
}

func TestStatsCommandJSONOutputUsesNativeTypesAndNulls(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 command not found")
	}
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "index.sqlite")
	createTestIndex(t, db, root)

	var result statsJSONResult
	decodeRunJSON(t, []string{"stats", "--db", db, "--format", "json"}, &result)
	if result.Root == nil || *result.Root != root || result.SchemaVersion == nil || *result.SchemaVersion != 4 || result.FileSource == nil || *result.FileSource != fileSource {
		t.Fatalf("stats JSON metadata = %#v", result)
	}
	if result.Files != 0 || result.Symbols != 0 || result.Lines != 0 || result.CodeLines != 0 || result.CommentLines != 0 || result.BlankLines != 0 {
		t.Fatalf("stats JSON counts = %#v", result)
	}
	if result.FTS5 == nil || *result.FTS5 != hasFTS5() {
		t.Fatalf("stats JSON fts5 = %#v, want %t", result.FTS5, hasFTS5())
	}
	if result.VCSDirty != nil {
		t.Fatalf("stats JSON vcs_dirty = %#v, want null", result.VCSDirty)
	}
	if err := Run([]string{"stats", "--db", db, "--format", "yaml"}); err == nil || !strings.Contains(err.Error(), "unsupported output format") {
		t.Fatalf("stats with unsupported format error = %v", err)
	}
}

func TestComponentsRecordCompletedBuildState(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 command not found")
	}
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "index.sqlite")
	if err := createEmptyIndexDB(db, root, "init", false, defaultBuildConfig()); err != nil {
		t.Fatal(err)
	}
	components, known, err := loadComponents(db)
	if err != nil {
		t.Fatal(err)
	}
	if !known || len(components) != 5 {
		t.Fatalf("components = %#v, known = %t", components, known)
	}
	wantNames := []string{"files", "lines", "symbols", "metrics", "fts"}
	for index, component := range components {
		if component.Name != wantNames[index] {
			t.Fatalf("component %d = %#v, want name %q", index, component, wantNames[index])
		}
		wantStatus := "ready"
		if component.Name == "fts" {
			wantStatus = "unavailable"
		}
		if component.Status != wantStatus || component.UpdatedAt == "" {
			t.Fatalf("component %s = %#v, want status %q and timestamp", component.Name, component, wantStatus)
		}
	}
}

func TestSchemaCommandShowsUserTablesAndColumns(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 command not found")
	}
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "index.sqlite")
	createTestIndex(t, db, root)

	out := captureRunOutput(t, []string{"schema", "--db", db})
	for _, want := range []string{
		"table_name\tordinal\tcolumn_name\ttype\tnullable\tkey",
		"components\t1\tname\tTEXT\tno\tprimary(1)",
		"files\t1\tid\tINTEGER\tno\tprimary(1)",
		"lines\t2\tline\tINTEGER\tno\tprimary(2)",
		"symbols\t6\tname\tTEXT\tno\t-",
		"symbols\t8\tend_line\tINTEGER\tno\t-",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("schema output = %q, want %q", out, want)
		}
	}
	if strings.Contains(out, "files_fts_data") {
		t.Fatalf("schema output includes FTS shadow table: %q", out)
	}

	jsonOut := captureRunOutput(t, []string{"schema", "--db", db, "--format", "json"})
	var rows []map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &rows); err != nil {
		t.Fatalf("schema JSON = %q: %v", jsonOut, err)
	}
	if len(rows) == 0 {
		t.Fatal("schema JSON is empty")
	}
	findRow := func(table, column string) map[string]any {
		t.Helper()
		for _, row := range rows {
			if row["table_name"] == table && row["column_name"] == column {
				return row
			}
		}
		t.Fatalf("schema JSON has no %s.%s row: %q", table, column, jsonOut)
		return nil
	}
	line := findRow("lines", "line")
	if line["ordinal"] != float64(2) || line["type"] != "INTEGER" || line["nullable"] != false || line["key"] != "primary(2)" {
		t.Fatalf("schema JSON lines.line = %#v", line)
	}
	name := findRow("symbols", "name")
	if name["nullable"] != false || name["key"] != nil {
		t.Fatalf("schema JSON symbols.name = %#v", name)
	}
	for _, row := range rows {
		if strings.HasPrefix(row["table_name"].(string), "files_fts_") {
			t.Fatalf("schema JSON includes FTS shadow table: %q", jsonOut)
		}
	}
	if err := Run([]string{"schema", "--db", db, "--format", "yaml"}); err == nil || !strings.Contains(err.Error(), "unsupported output format") {
		t.Fatalf("schema with unsupported format error = %v", err)
	}
	if err := Run([]string{"schema", "--db", db, "extra"}); err == nil {
		t.Fatal("schema with extra arg succeeded, want failure")
	}
}

func TestQueryCommandsJSONOutput(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 command not found")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git command not found")
	}
	root := t.TempDir()
	content := "package main\n\n// RunTask documents the function.\nfunc main() {\n\tRunTask()\n\tfileRunTask := 1\n\t_ = fileRunTask\n}\n\nfunc RunTask() {}\n"
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, root, "main.go")
	db := filepath.Join(t.TempDir(), "index.sqlite")
	if err := Run([]string{"rebuild", "--db", db, root}); err != nil {
		t.Fatal(err)
	}

	var definitions []defsJSONRow
	decodeRunJSON(t, []string{"defs", "--db", db, "--details", "--format", "json", "main"}, &definitions)
	if len(definitions) != 1 || definitions[0].Path != "main.go" || definitions[0].Line != 4 || definitions[0].Name != "main" || definitions[0].Language == nil || *definitions[0].Language != "go" {
		t.Fatalf("defs JSON = %#v", definitions)
	}
	var listedDefinitions []defsJSONRow
	decodeRunJSON(t, []string{"defs", "--db", db, "--list", "--language", "go", "--kind", "function", "--format", "json"}, &listedDefinitions)
	if len(listedDefinitions) != 2 || listedDefinitions[0].Name != "main" || listedDefinitions[1].Name != "RunTask" {
		t.Fatalf("defs --list JSON = %#v", listedDefinitions)
	}
	var noDefinitions []defsJSONRow
	decodeRunJSON(t, []string{"defs", "--db", db, "--list", "--kind", "class", "--format", "json"}, &noDefinitions)
	if noDefinitions == nil || len(noDefinitions) != 0 {
		t.Fatalf("empty defs --list JSON = %#v, want []", noDefinitions)
	}
	defsText := captureRunOutput(t, []string{"defs", "--db", db, "--list", "--details"})
	if !strings.Contains(defsText, "path\tline\tkind\tname\tlanguage\tsignature") || !strings.Contains(defsText, "main.go\t4\tfunction\tmain") {
		t.Fatalf("defs --list text = %q", defsText)
	}

	var outline []defsJSONRow
	decodeRunJSON(t, []string{"outline", "--db", db, "--details", "--format", "json", "main.go"}, &outline)
	if len(outline) != 2 || outline[0].Path != "main.go" || outline[0].Line != 4 || outline[0].Name != "main" || outline[1].Name != "RunTask" {
		t.Fatalf("outline JSON = %#v", outline)
	}
	outlineText := captureRunOutput(t, []string{"outline", "--db", db, "--details", "main.go"})
	if !strings.Contains(outlineText, "path\tline\tkind\tname\tlanguage\tsignature") || !strings.Contains(outlineText, "main.go\t4\tfunction\tmain") {
		t.Fatalf("outline text = %q", outlineText)
	}
	var missingOutline []defsJSONRow
	decodeRunJSON(t, []string{"outline", "--db", db, "--format", "json", "missing.go"}, &missingOutline)
	if missingOutline == nil || len(missingOutline) != 0 {
		t.Fatalf("missing outline JSON = %#v, want []", missingOutline)
	}

	for _, tc := range []struct{ cmd, arg, want string }{
		{"defs", "RunTask", "main.go|10|function|RunTask\n"},
		{"outline", "main.go", "4|function|main\n10|function|RunTask\n"},
		{"refs", "RunTask", "definitions\nmain.go|10|function|RunTask\ncandidates\nmain.go|3,5\n"},
		{"refs", "Missing", ""},
	} {
		args := []string{tc.cmd, "--db", db, "-q"}
		if got := captureRunOutput(t, append(args, tc.arg)); got != tc.want {
			t.Errorf("%s -q = %q, want %q", tc.cmd, got, tc.want)
		}
		for _, flags := range [][]string{{"--details"}, {"--format", "json"}} {
			if err := Run(append(append(args, flags...), tc.arg)); err == nil || !strings.Contains(err.Error(), "-q") {
				t.Errorf("%s -q %v: %v", tc.cmd, flags, err)
			}
		}
	}

	var references refsJSONResult
	decodeRunJSON(t, []string{"refs", "--db", db, "--kind", "function", "--kind", "class", "--language", "go", "--details", "--format", "json", "RunTask"}, &references)
	if references.Query.Name != "RunTask" || !references.Query.CaseSensitive || len(references.Query.Kinds) != 2 || references.Query.Kinds[0] != "class" || references.Query.Kinds[1] != "function" {
		t.Fatalf("refs query = %#v", references.Query)
	}
	if len(references.Definitions) != 1 || references.Definitions[0].Name != "RunTask" || references.Definitions[0].Line != 10 {
		t.Fatalf("refs definitions = %#v", references.Definitions)
	}
	if len(references.Candidates) != 2 || references.Candidates[0].Line != 3 || references.Candidates[1].Line != 5 || references.Candidates[1].Text != "\tRunTask()" || references.Candidates[1].Language == nil || *references.Candidates[1].Language != "go" {
		t.Fatalf("refs candidates = %#v", references.Candidates)
	}
	refsJSON := captureRunOutput(t, []string{"refs", "--db", db, "--format", "json", "RunTask"})
	if strings.Contains(refsJSON, `"scope"`) {
		t.Fatalf("refs JSON includes structural scope: %q", refsJSON)
	}
	refsText := captureRunOutput(t, []string{"refs", "--db", db, "RunTask"})
	if !strings.Contains(refsText, "query: RunTask (kinds: all, case-sensitive)") || !strings.Contains(refsText, "main.go:10  function RunTask") || !strings.Contains(refsText, "5  RunTask()") || strings.Contains(refsText, "[function main]") {
		t.Fatalf("refs text = %q", refsText)
	}
	var noReferences refsJSONResult
	decodeRunJSON(t, []string{"refs", "--db", db, "--format", "json", "missing"}, &noReferences)
	if noReferences.Definitions == nil || noReferences.Candidates == nil || len(noReferences.Definitions) != 0 || len(noReferences.Candidates) != 0 {
		t.Fatalf("empty refs JSON = %#v, want empty arrays", noReferences)
	}
	var wrongCase refsJSONResult
	decodeRunJSON(t, []string{"refs", "--db", db, "--format", "json", "runtask"}, &wrongCase)
	if len(wrongCase.Definitions) != 0 || len(wrongCase.Candidates) != 0 {
		t.Fatalf("case-sensitive refs JSON = %#v, want no matches", wrongCase)
	}
	var ignoredCase refsJSONResult
	decodeRunJSON(t, []string{"refs", "--db", db, "--ignore-case", "--details", "--format", "json", "runtask"}, &ignoredCase)
	if ignoredCase.Query.CaseSensitive || len(ignoredCase.Definitions) != 1 || len(ignoredCase.Candidates) != 2 {
		t.Fatalf("ignore-case refs JSON = %#v", ignoredCase)
	}

	var files []filesJSONRow
	decodeRunJSON(t, []string{"files", "--db", db, "--details", "--format", "json", "main"}, &files)
	if len(files) != 1 || files[0].Path != "main.go" || files[0].Size != int64(len(content)) || files[0].Language == nil || *files[0].Language != "go" {
		t.Fatalf("files JSON = %#v", files)
	}
	var listedFiles []filesJSONRow
	decodeRunJSON(t, []string{"files", "--db", db, "--list", "--language", "go", "--format", "json"}, &listedFiles)
	if len(listedFiles) != 1 || listedFiles[0].Path != "main.go" {
		t.Fatalf("files --list JSON = %#v", listedFiles)
	}
	filesText := captureRunOutput(t, []string{"files", "--db", db, "--list", "--details"})
	if !strings.Contains(filesText, "path\tlanguage\tsize") || !strings.Contains(filesText, "main.go\tgo") {
		t.Fatalf("files --list text = %q", filesText)
	}
	var noFiles []filesJSONRow
	decodeRunJSON(t, []string{"files", "--db", db, "--format", "json", "missing"}, &noFiles)
	if noFiles == nil || len(noFiles) != 0 {
		t.Fatalf("empty files JSON = %#v, want []", noFiles)
	}

	var shown showJSONResult
	decodeRunJSON(t, []string{"show", "--db", db, "--line", "5", "--context", "0", "--format", "json", "main.go"}, &shown)
	if !shown.Found || shown.Path == nil || *shown.Path != "main.go" || shown.StartLine != 5 || len(shown.Lines) != 1 || shown.Lines[0] != "\tRunTask()" {
		t.Fatalf("show JSON = %#v", shown)
	}
	var missingShow showJSONResult
	decodeRunJSON(t, []string{"show", "--db", db, "--line", "1", "--format", "json", "missing.go"}, &missingShow)
	if missingShow.Found || missingShow.Reason == nil || *missingShow.Reason != "missing" || missingShow.Lines == nil {
		t.Fatalf("missing show JSON = %#v", missingShow)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("draft\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var unexplained filesExplainJSONResult
	decodeRunJSON(t, []string{"files", "--db", db, "--explain", "--format", "json", "notes.txt"}, &unexplained)
	if unexplained.Found || unexplained.Reason == nil || *unexplained.Reason != "untracked" || unexplained.Matches == nil {
		t.Fatalf("untracked files explanation = %#v", unexplained)
	}
	var found filesExplainJSONResult
	decodeRunJSON(t, []string{"files", "--db", db, "--explain", "--format", "json", "main.go"}, &found)
	if !found.Found || found.Reason != nil || len(found.Matches) != 1 {
		t.Fatalf("found files explanation = %#v", found)
	}
	if err := Run([]string{"files", "--db", db, "--explain", "main.go"}); err == nil {
		t.Fatal("files --explain with text output succeeded, want failure")
	}
	var pathDefinitions []defsJSONRow
	decodeRunJSON(t, []string{"defs", "--db", db, "--path", "missing", "--format", "json", "main"}, &pathDefinitions)
	if len(pathDefinitions) != 0 {
		t.Fatalf("path-filtered definitions = %#v, want []", pathDefinitions)
	}
	var pathReferences refsJSONResult
	decodeRunJSON(t, []string{"refs", "--db", db, "--path", "missing", "--format", "json", "RunTask"}, &pathReferences)
	if pathReferences.Query.Path == nil || *pathReferences.Query.Path != "missing" || len(pathReferences.Definitions) != 0 || len(pathReferences.Candidates) != 0 {
		t.Fatalf("path-filtered references = %#v", pathReferences)
	}

	var summary []metricsSummaryJSONRow
	decodeRunJSON(t, []string{"metrics", "--db", db, "--format", "json"}, &summary)
	if len(summary) != 1 || summary[0].Language != "go" || summary[0].Files != 1 || summary[0].Lines != 10 || summary[0].Symbols != 2 {
		t.Fatalf("metrics summary JSON = %#v", summary)
	}
	var fileMetrics []metricsFileJSONRow
	decodeRunJSON(t, []string{"metrics", "--db", db, "--format", "json", "main"}, &fileMetrics)
	if len(fileMetrics) != 1 || fileMetrics[0].Path != "main.go" || fileMetrics[0].Lines != 10 || fileMetrics[0].Symbols != 2 {
		t.Fatalf("metrics files JSON = %#v", fileMetrics)
	}

	invalidFormatArgs := [][]string{
		{"defs", "--db", db, "--format", "yaml", "main"},
		{"outline", "--db", db, "--format", "yaml", "main.go"},
		{"refs", "--db", db, "--format", "yaml", "main"},
		{"files", "--db", db, "--format", "yaml", "main"},
		{"show", "--db", db, "--line", "1", "--format", "yaml", "main.go"},
		{"metrics", "--db", db, "--format", "yaml"},
	}
	for _, args := range invalidFormatArgs {
		if err := Run(args); err == nil || !strings.Contains(err.Error(), "unsupported output format") {
			t.Fatalf("%s with unsupported format error = %v", args[0], err)
		}
	}
	if err := Run([]string{"outline", "--db", db}); err == nil {
		t.Fatal("outline without path succeeded, want failure")
	}
	if err := Run([]string{"refs", "--db", db}); err == nil {
		t.Fatal("refs without name succeeded, want failure")
	}
	if err := Run([]string{"refs", "--db", db, ""}); err == nil {
		t.Fatal("refs with empty name succeeded, want failure")
	}
	if err := Run([]string{"refs", "--db", db, "--limit", "0", "main"}); err == nil {
		t.Fatal("refs with non-positive limit succeeded, want failure")
	}
	invalidListArgs := [][]string{
		{"defs", "--db", db, "--list", "main"},
		{"defs", "--db", db},
		{"files", "--db", db, "--list", "main"},
		{"files", "--db", db},
	}
	for _, args := range invalidListArgs {
		if err := Run(args); err == nil {
			t.Fatalf("%s with invalid list/query arguments succeeded", args[0])
		}
	}
}

func TestSQLCommandJSONOutputPreservesDynamicTypes(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 command not found")
	}
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "index.sqlite")
	createTestIndex(t, db, root)

	var rows []struct {
		IntegerValue int64   `json:"integer_value"`
		RealValue    float64 `json:"real_value"`
		Missing      *string `json:"missing"`
		TextValue    string  `json:"text_value"`
	}
	decodeRunJSON(t, []string{
		"sql", "--db", db, "--format", "json",
		"select 9007199254740993 as integer_value, 1.5 as real_value, null as missing, 'a' || char(9) || 'b' as text_value",
	}, &rows)
	if len(rows) != 1 || rows[0].IntegerValue != 9007199254740993 || rows[0].RealValue != 1.5 || rows[0].Missing != nil || rows[0].TextValue != "a\tb" {
		t.Fatalf("sql JSON = %#v", rows)
	}

	var empty []map[string]any
	decodeRunJSON(t, []string{"sql", "--db", db, "--format", "json", "select 1 as value where 0"}, &empty)
	if empty == nil || len(empty) != 0 {
		t.Fatalf("empty sql JSON = %#v, want []", empty)
	}
	if err := Run([]string{"sql", "--db", db, "--format", "yaml", "select 1"}); err == nil || !strings.Contains(err.Error(), "unsupported output format") {
		t.Fatalf("sql with unsupported format error = %v", err)
	}
}

func navigationFixtureDB(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 command not found")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git command not found")
	}
	root := t.TempDir()
	content := "package main\n\n// RunTask documents the function.\nfunc main() {\n\tRunTask()\n}\n\nfunc RunTask() {}\n"
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	initGitRepo(t, root, "main.go")
	db := filepath.Join(t.TempDir(), "index.sqlite")
	if err := Run([]string{"rebuild", "--db", db, root}); err != nil {
		t.Fatal(err)
	}
	return db
}

// jsonKeys decodes a JSON array of objects and returns each object's sorted keys.
func jsonKeys(t *testing.T, raw string) [][]string {
	t.Helper()
	var rows []map[string]any
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		t.Fatalf("JSON = %q: %v", raw, err)
	}
	keys := make([][]string, 0, len(rows))
	for _, row := range rows {
		keys = append(keys, sortedKeys(row))
	}
	return keys
}

func sortedKeys(row map[string]any) []string {
	keys := make([]string, 0, len(row))
	for key := range row {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func assertRowKeys(t *testing.T, label string, rows [][]string, want ...string) {
	t.Helper()
	if len(rows) == 0 {
		t.Fatalf("%s returned no rows", label)
	}
	for _, keys := range rows {
		if strings.Join(keys, ",") != strings.Join(want, ",") {
			t.Fatalf("%s keys = %v, want %v", label, keys, want)
		}
	}
}

func TestNavigationOutputFields(t *testing.T) {
	db := navigationFixtureDB(t)

	assertRowKeys(t, "defs", jsonKeys(t, captureRunOutput(t, []string{"defs", "--db", db, "--format", "json", "main"})),
		"kind", "line", "name", "path", "signature")
	assertRowKeys(t, "defs --details", jsonKeys(t, captureRunOutput(t, []string{"defs", "--db", db, "--details", "--format", "json", "main"})),
		"kind", "language", "line", "name", "path", "signature")
	if out := captureRunOutput(t, []string{"defs", "--db", db, "--list", "--kind", "class", "--format", "json"}); out != "[]\n" {
		t.Fatalf("empty defs JSON = %q, want []", out)
	}
	defsText := captureRunOutput(t, []string{"defs", "--db", db, "--list"})
	if !strings.HasPrefix(defsText, "path\tline\tkind\tname\tsignature\n") || strings.Contains(defsText, "language") {
		t.Fatalf("defs text = %q", defsText)
	}
	if out := captureRunOutput(t, []string{"defs", "--db", db, "--list", "--details"}); !strings.HasPrefix(out, "path\tline\tkind\tname\tlanguage\tsignature\n") {
		t.Fatalf("defs --details text = %q", out)
	}

	assertRowKeys(t, "outline", jsonKeys(t, captureRunOutput(t, []string{"outline", "--db", db, "--format", "json", "main.go"})),
		"kind", "line", "name", "signature")
	assertRowKeys(t, "outline --details", jsonKeys(t, captureRunOutput(t, []string{"outline", "--db", db, "--details", "--format", "json", "main.go"})),
		"kind", "language", "line", "name", "path", "signature")
	if out := captureRunOutput(t, []string{"outline", "--db", db, "--format", "json", "missing.go"}); out != "[]\n" {
		t.Fatalf("missing outline JSON = %q, want []", out)
	}
	if out := captureRunOutput(t, []string{"outline", "--db", db, "main.go"}); !strings.HasPrefix(out, "line\tkind\tname\tsignature\n") {
		t.Fatalf("outline text = %q", out)
	}
	if out := captureRunOutput(t, []string{"outline", "--db", db, "--details", "main.go"}); !strings.HasPrefix(out, "path\tline\tkind\tname\tlanguage\tsignature\n") {
		t.Fatalf("outline --details text = %q", out)
	}

	var refs map[string]json.RawMessage
	if err := json.Unmarshal([]byte(captureRunOutput(t, []string{"refs", "--db", db, "--format", "json", "RunTask"})), &refs); err != nil {
		t.Fatal(err)
	}
	if len(refs) != 3 || refs["query"] == nil || refs["definitions"] == nil || refs["candidates"] == nil {
		t.Fatalf("refs JSON = %v, want query, definitions, and candidates", refs)
	}
	assertRowKeys(t, "refs definitions", jsonKeys(t, string(refs["definitions"])), "kind", "line", "name", "path", "signature")
	if got, want := string(refs["candidates"]), `[{"path":"main.go","lines":[[3,"// RunTask documents the function."],[5,"RunTask()"]]}]`; got != want {
		t.Fatalf("refs candidates = %s, want %s", got, want)
	}
	var detailedRefs map[string]json.RawMessage
	if err := json.Unmarshal([]byte(captureRunOutput(t, []string{"refs", "--db", db, "--details", "--format", "json", "RunTask"})), &detailedRefs); err != nil {
		t.Fatal(err)
	}
	assertRowKeys(t, "refs --details definitions", jsonKeys(t, string(detailedRefs["definitions"])), "kind", "language", "line", "name", "path", "signature")
	assertRowKeys(t, "refs --details candidates", jsonKeys(t, string(detailedRefs["candidates"])), "language", "line", "path", "text")
	if !strings.Contains(string(detailedRefs["candidates"]), `"text":"\tRunTask()"`) {
		t.Fatalf("refs --details candidates = %s, want untrimmed text", detailedRefs["candidates"])
	}
	if out := captureRunOutput(t, []string{"refs", "--db", db, "--format", "json", "missing"}); !strings.Contains(out, `"definitions":[]`) || !strings.Contains(out, `"candidates":[]`) {
		t.Fatalf("empty refs JSON = %q", out)
	}
	if plain, detailed := captureRunOutput(t, []string{"refs", "--db", db, "RunTask"}), captureRunOutput(t, []string{"refs", "--db", db, "--details", "RunTask"}); plain != detailed {
		t.Fatalf("refs text changed with --details:\n%s\n---\n%s", plain, detailed)
	}

	assertRowKeys(t, "files", jsonKeys(t, captureRunOutput(t, []string{"files", "--db", db, "--format", "json", "main"})), "path")
	assertRowKeys(t, "files --details", jsonKeys(t, captureRunOutput(t, []string{"files", "--db", db, "--details", "--format", "json", "main"})),
		"encoding_source", "language", "path", "size", "skip_reason", "source_encoding", "status", "transcoded")
	assertRowKeys(t, "files --status all", jsonKeys(t, captureRunOutput(t, []string{"files", "--db", db, "--list", "--status", "all", "--format", "json"})),
		"encoding_source", "language", "path", "size", "skip_reason", "source_encoding", "status", "transcoded")
	var explained map[string]json.RawMessage
	if err := json.Unmarshal([]byte(captureRunOutput(t, []string{"files", "--db", db, "--explain", "--format", "json", "main"})), &explained); err != nil {
		t.Fatal(err)
	}
	assertRowKeys(t, "files --explain matches", jsonKeys(t, string(explained["matches"])),
		"encoding_source", "language", "path", "size", "skip_reason", "source_encoding", "status", "transcoded")
	if out := captureRunOutput(t, []string{"files", "--db", db, "--format", "json", "missing"}); out != "[]\n" {
		t.Fatalf("empty files JSON = %q, want []", out)
	}
	if out := captureRunOutput(t, []string{"files", "--db", db, "--list"}); out != "path\nmain.go\n" {
		t.Fatalf("files text = %q", out)
	}
	if out := captureRunOutput(t, []string{"files", "--db", db, "--list", "--details"}); !strings.HasPrefix(out, "path\tlanguage\tsize") {
		t.Fatalf("files --details text = %q", out)
	}
}
