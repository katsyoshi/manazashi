package manazashi

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode"
)

type stringListFlag []string

func (values *stringListFlag) String() string {
	return strings.Join(*values, ",")
}

func (values *stringListFlag) Set(value string) error {
	if value == "" {
		return errors.New("kind must not be empty")
	}
	*values = append(*values, value)
	return nil
}

type refsQueryJSON struct {
	CallsOnly     bool     `json:"calls_only,omitempty"`
	Name          string   `json:"name"`
	Kinds         []string `json:"kinds"`
	Language      *string  `json:"language"`
	Path          *string  `json:"path"`
	CaseSensitive bool     `json:"case_sensitive"`
	Limit         int      `json:"limit"`
}

type refsCandidateJSON struct {
	callSites int
	Path      string  `json:"path"`
	Line      int     `json:"line"`
	Language  *string `json:"language"`
	Text      string  `json:"text"`
}

type refsJSONResult struct {
	IncompleteFiles int                 `json:"incomplete_files,omitempty"`
	Query           refsQueryJSON       `json:"query"`
	Definitions     []defsJSONRow       `json:"definitions"`
	Candidates      []refsCandidateJSON `json:"candidates"`
}

// refsCandidateGroupJSON holds one file's candidates as [line, text] pairs.
type refsCandidateGroupJSON struct {
	Path  string   `json:"path"`
	Lines [][2]any `json:"lines"`
}

type refsCompactJSONResult struct {
	IncompleteFiles int                      `json:"incomplete_files,omitempty"`
	Query           refsQueryJSON            `json:"query"`
	Definitions     []defsCompactJSONRow     `json:"definitions"`
	Candidates      []refsCandidateGroupJSON `json:"candidates"`
}

type refsRawCandidate struct {
	Path     string  `json:"path"`
	Line     int     `json:"line"`
	Language *string `json:"language"`
	Text     string  `json:"text"`
}

func cmdRefs(args []string) (resultErr error) {
	fs := flag.NewFlagSet("refs", flag.ExitOnError)
	root := fs.String("root", "", "repository root for default database path")
	db := fs.String("db", "", "database path")
	language := fs.String("language", "", "language filter")
	pathFilter := fs.String("path", "", "repository-relative path substring filter")
	calls := fs.Bool("calls", false, "only indexed Ruby, Go and Rust call sites")
	ignoreCase := fs.Bool("ignore-case", false, "match identifiers without case sensitivity")
	limit := fs.Int("limit", 100, "maximum reference candidates")
	locations := fs.Bool("q", false, "show locations without source text")
	details := fs.Bool("details", false, "include all fields")
	formatFlag := fs.String("format", "text", "output format: text or json")
	var kinds stringListFlag
	fs.Var(&kinds, "kind", "symbol kind filter; may be repeated")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 || fs.Arg(0) == "" || *limit <= 0 {
		return errors.New(commandUsage("refs"))
	}
	format, err := parseOutputFormat(*formatFlag)
	if err != nil {
		return err
	}
	if *locations && (*details || format != outputFormatText) {
		return errors.New("-q requires text output without --details")
	}
	if *calls && *ignoreCase {
		return errors.New("--calls requires exact names and cannot be combined with --ignore-case")
	}
	dbPath, dbRoot, err := resolveDB(*db, *root)
	if err != nil {
		return err
	}
	defer warnIfHeadChanged(dbPath, dbRoot, &resultErr)
	name := fs.Arg(0)
	normalizedKinds := sortStringsUnique([]string(kinds))
	var result refsJSONResult
	if *calls {
		result, err = loadCallResult(dbPath, name, normalizedKinds, *language, *pathFilter, *limit)
	} else {
		result, err = loadRefsResult(dbPath, name, normalizedKinds, *language, *pathFilter, !*ignoreCase, *limit)
	}
	if err != nil {
		return err
	}
	if format == outputFormatText && result.IncompleteFiles > 0 {
		fmt.Fprintf(os.Stderr, "warning: %d incomplete parses in matching files\n", result.IncompleteFiles)
	}
	if *locations {
		return writeRefsLocations(result)
	}
	if format == outputFormatJSON {
		if *details {
			return writeJSON(os.Stdout, result)
		}
		return writeJSON(os.Stdout, compactRefsResult(result))
	}
	writeRefsText(result)
	return nil
}

// compactRefsResult drops fields that are only returned with --details and
// groups candidates by path. Candidates are already ordered by path and line.
func compactRefsResult(result refsJSONResult) refsCompactJSONResult {
	compact := refsCompactJSONResult{
		Query:           result.Query,
		IncompleteFiles: result.IncompleteFiles,
		Definitions:     make([]defsCompactJSONRow, 0, len(result.Definitions)),
		Candidates:      make([]refsCandidateGroupJSON, 0),
	}
	for _, definition := range result.Definitions {
		compact.Definitions = append(compact.Definitions, defsCompactJSONRow{
			Path: definition.Path, Line: definition.Line, Kind: definition.Kind,
			Name: definition.Name, Signature: definition.Signature,
		})
	}
	for _, candidate := range result.Candidates {
		last := len(compact.Candidates) - 1
		if last < 0 || compact.Candidates[last].Path != candidate.Path {
			compact.Candidates = append(compact.Candidates, refsCandidateGroupJSON{Path: candidate.Path})
			last++
		}
		compact.Candidates[last].Lines = append(compact.Candidates[last].Lines, [2]any{candidate.Line, strings.TrimSpace(candidate.Text)})
	}
	return compact
}

func loadRefsResult(db, name string, kinds []string, language, pathFilter string, caseSensitive bool, limit int) (refsJSONResult, error) {
	query := refsQueryJSON{
		Name:          name,
		Kinds:         append([]string{}, kinds...),
		Language:      optionalString(language),
		Path:          optionalString(pathFilter),
		CaseSensitive: caseSensitive,
		Limit:         limit,
	}
	result := refsJSONResult{
		Query:       query,
		Definitions: make([]defsJSONRow, 0),
		Candidates:  make([]refsCandidateJSON, 0),
	}
	allDefinitions, err := loadExactDefinitions(db, name, language, pathFilter, caseSensitive)
	if err != nil {
		return result, err
	}
	definitionLines := make(map[string]bool, len(allDefinitions))
	for _, definition := range allDefinitions {
		definitionLines[definition.Path+":"+fmt.Sprint(definition.Line)] = true
		if len(kinds) == 0 || containsString(kinds, definition.Kind) {
			result.Definitions = append(result.Definitions, definition)
		}
	}
	candidates, err := loadReferenceCandidates(db, name, language, pathFilter, caseSensitive, limit, definitionLines)
	if err != nil {
		return result, err
	}
	result.Candidates = candidates
	return result, nil
}

func loadExactDefinitions(db, name, language, pathFilter string, caseSensitive bool) ([]defsJSONRow, error) {
	comparison := "name = " + quote(name)
	if !caseSensitive {
		comparison += " collate nocase"
	}
	if language != "" {
		comparison += " and language = " + quote(language)
	}
	if pathFilter != "" {
		comparison += " and path like " + quote("%"+pathFilter+"%") + " collate nocase"
	}
	sql := "select path, line, kind, name, language, signature from symbols where " + comparison + " order by path, line, column, name"
	rows := make([]defsJSONRow, 0)
	if err := sqliteJSONQuery(db, sql, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func loadReferenceCandidates(db, name, language, pathFilter string, caseSensitive bool, limit int, definitionLines map[string]bool) ([]refsCandidateJSON, error) {
	const batchSize = 500
	result := make([]refsCandidateJSON, 0, limit)
	for offset := 0; len(result) < limit; offset += batchSize {
		where := "instr(lines.text, " + quote(name) + ") > 0"
		if !caseSensitive {
			if isASCII(name) {
				where = "instr(lower(lines.text), lower(" + quote(name) + ")) > 0"
			} else {
				// SQLite's built-in lower() only guarantees ASCII case folding.
				// Scan all filtered lines and apply strings.EqualFold in Go for
				// non-ASCII identifiers.
				where = "1 = 1"
			}
		}
		if language != "" {
			where += " and files.language = " + quote(language)
		}
		if pathFilter != "" {
			where += " and files.path like " + quote("%"+pathFilter+"%") + " collate nocase"
		}
		sql := fmt.Sprintf(
			"select files.path as path, lines.line as line, files.language as language, lines.text as text from lines join files on files.id = lines.file_id where %s order by files.path, lines.line limit %d offset %d",
			where,
			batchSize,
			offset,
		)
		raw := make([]refsRawCandidate, 0)
		if err := sqliteJSONQuery(db, sql, &raw); err != nil {
			return nil, err
		}
		for _, row := range raw {
			if definitionLines[row.Path+":"+fmt.Sprint(row.Line)] || !containsIdentifier(row.Text, name, caseSensitive) {
				continue
			}
			result = append(result, refsCandidateJSON{
				Path:     row.Path,
				Line:     row.Line,
				Language: row.Language,
				Text:     row.Text,
			})
			if len(result) == limit {
				break
			}
		}
		if len(raw) < batchSize {
			break
		}
	}
	return result, nil
}

func containsIdentifier(line, name string, caseSensitive bool) bool {
	lineRunes := []rune(line)
	nameRunes := []rune(name)
	if len(nameRunes) == 0 || len(nameRunes) > len(lineRunes) {
		return false
	}
	for i := 0; i+len(nameRunes) <= len(lineRunes); i++ {
		candidate := string(lineRunes[i : i+len(nameRunes)])
		matches := candidate == name
		if !caseSensitive {
			matches = strings.EqualFold(candidate, name)
		}
		if !matches {
			continue
		}
		if i > 0 && isIdentifierRune(lineRunes[i-1]) {
			continue
		}
		end := i + len(nameRunes)
		if end < len(lineRunes) && isIdentifierRune(lineRunes[end]) {
			continue
		}
		return true
	}
	return false
}

func isIdentifierRune(value rune) bool {
	return value == '_' || value == '$' || unicode.IsLetter(value) || unicode.IsDigit(value)
}

func isASCII(value string) bool {
	for _, char := range value {
		if char > unicode.MaxASCII {
			return false
		}
	}
	return true
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func writeRefsText(result refsJSONResult) {
	kinds := "all"
	if len(result.Query.Kinds) > 0 {
		kinds = strings.Join(result.Query.Kinds, ", ")
	}
	caseLabel := "case-sensitive"
	if !result.Query.CaseSensitive {
		caseLabel = "ignore-case"
	}
	fmt.Printf("query: %s (kinds: %s, %s)\n\n", result.Query.Name, kinds, caseLabel)
	fmt.Println("definitions:")
	for _, definition := range result.Definitions {
		fmt.Printf("  %s:%d  %s %s\n", definition.Path, definition.Line, definition.Kind, definition.Name)
	}
	fmt.Println()
	if result.Query.CallsOnly {
		fmt.Println("call sites:")
	} else {
		fmt.Println("references:")
	}
	currentPath := ""
	for _, candidate := range result.Candidates {
		if candidate.Path != currentPath {
			if currentPath != "" {
				fmt.Println()
			}
			currentPath = candidate.Path
			fmt.Printf("  %s\n", candidate.Path)
		}
		fmt.Printf("      %d  %s\n", candidate.Line, strings.TrimSpace(candidate.Text))
	}
}

func sortStringsUnique(values []string) []string {
	seen := map[string]bool{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	sort.Strings(result)
	return result
}

func writeRefsLocations(result refsJSONResult) error {
	var out strings.Builder
	if len(result.Definitions) > 0 {
		out.WriteString("definitions\n")
		for _, d := range result.Definitions {
			fmt.Fprintf(&out, "%s|%d|%s|%s\n", d.Path, d.Line, d.Kind, d.Name)
		}
	}
	if len(result.Candidates) > 0 {
		out.WriteString("candidates\n")
		for i, c := range result.Candidates {
			if i == 0 || c.Path != result.Candidates[i-1].Path {
				if i > 0 {
					out.WriteByte('\n')
				}
				fmt.Fprintf(&out, "%s|%d", c.Path, c.Line)
			} else {
				fmt.Fprintf(&out, ",%d", c.Line)
			}
		}
		out.WriteByte('\n')
	}
	_, err := fmt.Print(out.String())
	return err
}
