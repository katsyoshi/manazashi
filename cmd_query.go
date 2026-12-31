package manazashi

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

type schemaJSONRow struct {
	TableName  string  `json:"table_name"`
	Ordinal    int     `json:"ordinal"`
	ColumnName string  `json:"column_name"`
	Type       string  `json:"type"`
	Nullable   bool    `json:"nullable"`
	Key        *string `json:"key"`
}

type defsJSONRow struct {
	Path      string  `json:"path"`
	Line      int     `json:"line"`
	Kind      string  `json:"kind"`
	Name      string  `json:"name"`
	Language  *string `json:"language"`
	Signature string  `json:"signature"`
}

type defsCompactJSONRow struct {
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Signature string `json:"signature"`
}

type outlineCompactJSONRow struct {
	Line      int    `json:"line"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Signature string `json:"signature"`
}

type filesJSONRow struct {
	Path           string  `json:"path"`
	Language       *string `json:"language"`
	Size           int64   `json:"size"`
	Status         string  `json:"status"`
	SourceEncoding *string `json:"source_encoding"`
	EncodingSource *string `json:"encoding_source"`
	Transcoded     bool    `json:"transcoded"`
	SkipReason     *string `json:"skip_reason"`
}

type filesCompactJSONRow struct {
	Path string `json:"path"`
}

type filesJSONRawRow struct {
	Path           string  `json:"path"`
	Language       *string `json:"language"`
	Size           int64   `json:"size"`
	Status         string  `json:"index_status"`
	SourceEncoding *string `json:"source_encoding"`
	EncodingSource *string `json:"encoding_source"`
	Transcoded     int     `json:"transcoded"`
	SkipReason     *string `json:"skip_reason"`
}

type showJSONRow struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

type filesExplainJSONResult struct {
	Query   string         `json:"query"`
	Found   bool           `json:"found"`
	Reason  *string        `json:"reason"`
	Matches []filesJSONRow `json:"matches"`
}

type showJSONResult struct {
	Path      *string  `json:"path"`
	Found     bool     `json:"found"`
	Reason    *string  `json:"reason"`
	StartLine int      `json:"start_line"`
	Lines     []string `json:"lines"`
}

type metricsSummaryJSONRow struct {
	Language string `json:"language"`
	Files    int    `json:"files"`
	Lines    int    `json:"lines"`
	Code     int    `json:"code"`
	Comments int    `json:"comments"`
	Blank    int    `json:"blank"`
	Symbols  int    `json:"symbols"`
}

type metricsFileJSONRow struct {
	Path     string  `json:"path"`
	Language *string `json:"language"`
	Lines    int     `json:"lines"`
	Code     int     `json:"code"`
	Comments int     `json:"comments"`
	Blank    int     `json:"blank"`
	Symbols  int     `json:"symbols"`
}

type statsJSONRaw struct {
	Root          *string `json:"root"`
	SchemaVersion *int64  `json:"schema_version"`
	FileSource    *string `json:"file_source"`
	IndexedAt     *string `json:"indexed_at"`
	UpdatedAt     *string `json:"updated_at"`
	LastOperation *string `json:"last_operation"`
	VCSKind       *string `json:"vcs_kind"`
	VCSRevision   *string `json:"vcs_revision"`
	VCSRef        *string `json:"vcs_ref"`
	VCSHead       *string `json:"vcs_head"`
	VCSBranch     *string `json:"vcs_branch"`
	VCSDirty      *int    `json:"vcs_dirty"`
	Files         int64   `json:"files"`
	SkippedFiles  int64   `json:"skipped_files"`
	Symbols       int64   `json:"symbols"`
	Lines         int64   `json:"lines"`
	CodeLines     int64   `json:"code_lines"`
	CommentLines  int64   `json:"comment_lines"`
	BlankLines    int64   `json:"blank_lines"`
	HashAlgorithm *string `json:"hash_algorithm"`
	FTS5          *int    `json:"fts5"`
}

type statsJSONResult struct {
	Root          *string `json:"root"`
	SchemaVersion *int64  `json:"schema_version"`
	FileSource    *string `json:"file_source"`
	IndexedAt     *string `json:"indexed_at"`
	UpdatedAt     *string `json:"updated_at"`
	LastOperation *string `json:"last_operation"`
	VCSKind       *string `json:"vcs_kind"`
	VCSRevision   *string `json:"vcs_revision"`
	VCSRef        *string `json:"vcs_ref"`
	VCSHead       *string `json:"vcs_head"`
	VCSBranch     *string `json:"vcs_branch"`
	VCSDirty      *bool   `json:"vcs_dirty"`
	Files         int64   `json:"files"`
	SkippedFiles  int64   `json:"skipped_files"`
	Symbols       int64   `json:"symbols"`
	Lines         int64   `json:"lines"`
	CodeLines     int64   `json:"code_lines"`
	CommentLines  int64   `json:"comment_lines"`
	BlankLines    int64   `json:"blank_lines"`
	HashAlgorithm *string `json:"hash_algorithm"`
	FTS5          *bool   `json:"fts5"`
}

// defsColumns selects the default or --details field set for defs.
func defsColumns(details bool) string {
	if details {
		return "path, line, kind, name, language, signature"
	}
	return "path, line, kind, name, signature"
}

// outlineColumns selects the default or --details field set for outline.
func outlineColumns(details bool) string {
	if details {
		return "target.path as path, symbols.line as line, symbols.kind as kind, symbols.name as name, symbols.language as language, symbols.signature as signature"
	}
	return "symbols.line as line, symbols.kind as kind, symbols.name as name, symbols.signature as signature"
}

// filesColumns selects the default or full field set for files.
func filesColumns(details bool) string {
	if details {
		return "path, language, size, index_status, source_encoding, encoding_source, transcoded, skip_reason"
	}
	return "path"
}

// queryJSONRows decodes SQL rows into a non-nil slice and writes them as JSON.
func queryJSONRows[T any](dbPath, sql string) error {
	rows := make([]T, 0)
	if err := sqliteJSONQuery(dbPath, sql, &rows); err != nil {
		return err
	}
	return writeJSON(os.Stdout, rows)
}

func cmdDefs(args []string) (resultErr error) {
	fs := flag.NewFlagSet("defs", flag.ExitOnError)
	root := fs.String("root", "", "repository root for default database path")
	db := fs.String("db", "", "database path")
	kind := fs.String("kind", "", "symbol kind filter")
	language := fs.String("language", "", "language filter")
	pathFilter := fs.String("path", "", "repository-relative path substring filter")
	limit := fs.Int("limit", 50, "maximum rows")
	list := fs.Bool("list", false, "list definitions without a query")
	locations := fs.Bool("q", false, "show locations without source text")
	details := fs.Bool("details", false, "include all fields")
	formatFlag := fs.String("format", "text", "output format: text or json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if (*list && fs.NArg() != 0) || (!*list && fs.NArg() != 1) {
		return errors.New(commandUsage("defs"))
	}
	format, err := parseOutputFormat(*formatFlag)
	if err != nil {
		return err
	}
	if *locations && (*details || format != outputFormatText) {
		return errors.New("-q requires text output without --details")
	}
	where := "1 = 1"
	if !*list {
		query := fs.Arg(0)
		where = "name = " + quote(query) + " collate nocase"
	}
	if *kind != "" {
		where += " and kind = " + quote(*kind)
	}
	if *language != "" {
		where += " and language = " + quote(*language)
	}
	if *pathFilter != "" {
		where += " and path like " + quote("%"+filepath.ToSlash(*pathFilter)+"%") + " collate nocase"
	}
	columns := defsColumns(*details)
	if *locations {
		columns = "path, line, kind, name"
	}
	var sql string
	if *list {
		sql = formatEmbeddedSQL("defs_list.sql", columns, where, *limit)
	} else {
		query := fs.Arg(0)
		sql = formatEmbeddedSQL("defs.sql", columns, where, quote(query), quote(query+"%"), *limit)
	}
	dbPath, dbRoot, err := resolveDB(*db, *root)
	if err != nil {
		return err
	}
	defer warnIfHeadChanged(dbPath, dbRoot, &resultErr)
	if *locations {
		return runSQLiteLocations(dbPath, sql)
	}
	if format == outputFormatText {
		return runSQLitePrint(dbPath, sql)
	}
	if *details {
		return queryJSONRows[defsJSONRow](dbPath, sql)
	}
	return queryJSONRows[defsCompactJSONRow](dbPath, sql)
}

func cmdOutline(args []string) (resultErr error) {
	fs := flag.NewFlagSet("outline", flag.ExitOnError)
	root := fs.String("root", "", "repository root for default database path")
	db := fs.String("db", "", "database path")
	locations := fs.Bool("q", false, "show locations without source text")
	details := fs.Bool("details", false, "include all fields")
	formatFlag := fs.String("format", "text", "output format: text or json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New(commandUsage("outline"))
	}
	format, err := parseOutputFormat(*formatFlag)
	if err != nil {
		return err
	}
	if *locations && (*details || format != outputFormatText) {
		return errors.New("-q requires text output without --details")
	}
	path := strings.TrimPrefix(filepath.ToSlash(fs.Arg(0)), "/")
	columns := outlineColumns(*details)
	if *locations {
		columns = "symbols.line, symbols.kind, symbols.name"
	}
	sql := formatEmbeddedSQL("outline.sql", quote(path), quote("%/"+path), quote(path), columns)
	dbPath, dbRoot, err := resolveDB(*db, *root)
	if err != nil {
		return err
	}
	defer warnIfHeadChanged(dbPath, dbRoot, &resultErr)
	if *locations {
		return runSQLiteLocations(dbPath, sql)
	}
	if format == outputFormatText {
		return runSQLitePrint(dbPath, sql)
	}
	if *details {
		return queryJSONRows[defsJSONRow](dbPath, sql)
	}
	return queryJSONRows[outlineCompactJSONRow](dbPath, sql)
}

func cmdFiles(args []string) (resultErr error) {
	fs := flag.NewFlagSet("files", flag.ExitOnError)
	root := fs.String("root", "", "repository root for default database path")
	db := fs.String("db", "", "database path")
	language := fs.String("language", "", "language filter")
	status := fs.String("status", "indexed", "file status: indexed, skipped, or all")
	limit := fs.Int("limit", 100, "maximum rows")
	list := fs.Bool("list", false, "list indexed files without a query")
	explain := fs.Bool("explain", false, "explain an empty path result in JSON")
	details := fs.Bool("details", false, "include all fields")
	formatFlag := fs.String("format", "text", "output format: text or json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if (*list && fs.NArg() != 0) || (!*list && fs.NArg() != 1) {
		return errors.New(commandUsage("files"))
	}
	format, err := parseOutputFormat(*formatFlag)
	if err != nil {
		return err
	}
	if *explain && (*list || format != outputFormatJSON) {
		return errors.New("files --explain requires --format json and a path query")
	}
	where := "1 = 1"
	if !*list {
		query := fs.Arg(0)
		where = "path like " + quote("%"+query+"%") + " collate nocase"
	}
	if *language != "" {
		where += " and language = " + quote(*language)
	}
	switch *status {
	case "indexed":
		where += " and index_status = 'indexed'"
	case "skipped":
		where += " and index_status = 'skipped'"
	case "all":
	default:
		return fmt.Errorf("unsupported file status %q: use indexed, skipped, or all", *status)
	}
	// Skipped-file listings and --explain exist to diagnose files, so they
	// always include the decoding fields.
	full := *details || *status != "indexed" || *explain
	sql := formatEmbeddedSQL("files.sql", filesColumns(full), where, *limit)
	dbPath, dbRoot, err := resolveDB(*db, *root)
	if err != nil {
		return err
	}
	defer warnIfHeadChanged(dbPath, dbRoot, &resultErr)
	if format == outputFormatText {
		return runSQLitePrint(dbPath, sql)
	}
	if !full {
		return queryJSONRows[filesCompactJSONRow](dbPath, sql)
	}
	rawRows := make([]filesJSONRawRow, 0)
	if err := sqliteJSONQuery(dbPath, sql, &rawRows); err != nil {
		return err
	}
	rows := make([]filesJSONRow, 0, len(rawRows))
	for _, row := range rawRows {
		rows = append(rows, filesJSONRow{
			Path: row.Path, Language: row.Language, Size: row.Size, Status: row.Status,
			SourceEncoding: row.SourceEncoding, EncodingSource: row.EncodingSource,
			Transcoded: row.Transcoded != 0, SkipReason: row.SkipReason,
		})
	}
	if *explain {
		result := filesExplainJSONResult{Query: fs.Arg(0), Found: len(rows) > 0, Matches: rows}
		if !result.Found {
			_, reason, err := resolveIndexedPath(dbPath, fs.Arg(0))
			if err != nil {
				return err
			}
			result.Reason = stringPointer(reason)
		}
		return writeJSON(os.Stdout, result)
	}
	return writeJSON(os.Stdout, rows)
}

func cmdSQL(args []string) (resultErr error) {
	fs := flag.NewFlagSet("sql", flag.ExitOnError)
	root := fs.String("root", "", "repository root for default database path")
	db := fs.String("db", "", "database path")
	formatFlag := fs.String("format", "text", "output format: text or json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	format, err := parseOutputFormat(*formatFlag)
	if err != nil {
		return err
	}
	var query string
	if fs.NArg() == 0 {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		query = string(data)
	} else if fs.NArg() == 1 {
		query = fs.Arg(0)
	} else {
		return errors.New(commandUsage("sql"))
	}
	if err := validateReadOnlySQL(query); err != nil {
		return err
	}
	dbPath, dbRoot, err := resolveDB(*db, *root)
	if err != nil {
		return err
	}
	defer warnIfHeadChanged(dbPath, dbRoot, &resultErr)
	if format == outputFormatText {
		return runSQLitePrint(dbPath, query)
	}
	rows := make([]map[string]any, 0)
	if err := sqliteJSONQuery(dbPath, query, &rows); err != nil {
		return err
	}
	return writeJSON(os.Stdout, rows)
}

func cmdShow(args []string) (resultErr error) {
	fs := flag.NewFlagSet("show", flag.ExitOnError)
	root := fs.String("root", "", "repository root for default database path")
	db := fs.String("db", "", "database path")
	line := fs.Int("line", 0, "1-based line number")
	context := fs.Int("context", 3, "context lines")
	formatFlag := fs.String("format", "text", "output format: text or json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 || *line <= 0 {
		return errors.New(commandUsage("show"))
	}
	format, err := parseOutputFormat(*formatFlag)
	if err != nil {
		return err
	}
	path := strings.TrimPrefix(filepath.ToSlash(fs.Arg(0)), "/")
	start := *line - *context
	if start < 1 {
		start = 1
	}
	end := *line + *context
	sql := formatEmbeddedSQL("show.sql", quote(path), quote("%"+path), quote(path), start, end)
	dbPath, dbRoot, err := resolveDB(*db, *root)
	if err != nil {
		return err
	}
	defer warnIfHeadChanged(dbPath, dbRoot, &resultErr)
	if format == outputFormatText {
		return runSQLitePrint(dbPath, sql)
	}
	selected, reason, err := resolveIndexedPath(dbPath, path)
	if err != nil {
		return err
	}
	result := showJSONResult{Found: selected != nil && selected.Status == "indexed", Reason: stringPointer(reason), StartLine: start, Lines: make([]string, 0)}
	if selected != nil {
		result.Path = &selected.Path
	}
	if selected == nil || selected.Status != "indexed" {
		return writeJSON(os.Stdout, result)
	}
	rows := make([]showJSONRow, 0)
	if err := sqliteJSONQuery(dbPath, sql, &rows); err != nil {
		return err
	}
	if len(rows) > 0 {
		result.StartLine = rows[0].Line
		for _, row := range rows {
			result.Lines = append(result.Lines, row.Text)
		}
	}
	return writeJSON(os.Stdout, result)
}

func resolveIndexedPath(db, requested string) (*filesJSONRawRow, string, error) {
	path := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(requested)), "./")
	sql := "select path, language, size, index_status, source_encoding, encoding_source, transcoded, skip_reason from files where path = " + quote(path) + " or path like " + quote("%/"+path) + " order by case when path = " + quote(path) + " then 0 else 1 end, length(path), path limit 1"
	rows := make([]filesJSONRawRow, 0, 1)
	if err := sqliteJSONQuery(db, sql, &rows); err != nil {
		return nil, "", err
	}
	if len(rows) == 1 {
		if rows[0].Status == "skipped" {
			return &rows[0], "skipped", nil
		}
		return &rows[0], "", nil
	}
	meta, err := loadMeta(db)
	if err != nil {
		return nil, "", err
	}
	root := meta["root"]
	if root == "" || filepath.IsAbs(requested) || path == "." || strings.HasPrefix(path, "../") {
		return nil, "unknown", nil
	}
	absPath := filepath.Join(root, filepath.FromSlash(path))
	if _, err := os.Stat(absPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, "missing", nil
		}
		return nil, "unknown", nil
	}
	cmd := exec.Command("git", "-C", root, "ls-files", "--error-unmatch", "--", path)
	if err := cmd.Run(); err != nil {
		return nil, "untracked", nil
	}
	return nil, "excluded", nil
}

func cmdStats(args []string) (resultErr error) {
	fs := flag.NewFlagSet("stats", flag.ExitOnError)
	root := fs.String("root", "", "repository root for default database path")
	db := fs.String("db", "", "database path")
	formatFlag := fs.String("format", "text", "output format: text or json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New(commandUsage("stats"))
	}
	format, err := parseOutputFormat(*formatFlag)
	if err != nil {
		return err
	}
	dbPath, dbRoot, err := resolveDB(*db, *root)
	if err != nil {
		return err
	}
	defer warnIfHeadChanged(dbPath, dbRoot, &resultErr)
	if format == outputFormatText {
		return runSQLitePrint(dbPath, mustEmbeddedSQL("stats.sql"))
	}
	rows := make([]statsJSONRaw, 0, 1)
	if err := sqliteJSONQuery(dbPath, mustEmbeddedSQL("stats_json.sql"), &rows); err != nil {
		return err
	}
	if len(rows) != 1 {
		return fmt.Errorf("unexpected stats row count: %d", len(rows))
	}
	raw := rows[0]
	result := statsJSONResult{
		Root:          raw.Root,
		SchemaVersion: raw.SchemaVersion,
		FileSource:    raw.FileSource,
		IndexedAt:     raw.IndexedAt,
		UpdatedAt:     raw.UpdatedAt,
		LastOperation: raw.LastOperation,
		VCSKind:       raw.VCSKind,
		VCSRevision:   raw.VCSRevision,
		VCSRef:        raw.VCSRef,
		VCSHead:       raw.VCSHead,
		VCSBranch:     raw.VCSBranch,
		VCSDirty:      integerBoolPointer(raw.VCSDirty),
		Files:         raw.Files,
		SkippedFiles:  raw.SkippedFiles,
		Symbols:       raw.Symbols,
		Lines:         raw.Lines,
		CodeLines:     raw.CodeLines,
		CommentLines:  raw.CommentLines,
		BlankLines:    raw.BlankLines,
		HashAlgorithm: raw.HashAlgorithm,
		FTS5:          integerBoolPointer(raw.FTS5),
	}
	return writeJSON(os.Stdout, result)
}

func integerBoolPointer(value *int) *bool {
	if value == nil || (*value != 0 && *value != 1) {
		return nil
	}
	return boolPointer(*value == 1)
}

func cmdSchema(args []string) error {
	fs := flag.NewFlagSet("schema", flag.ExitOnError)
	root := fs.String("root", "", "repository root for default database path")
	db := fs.String("db", "", "database path")
	formatFlag := fs.String("format", "text", "output format: text or json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New(commandUsage("schema"))
	}
	format, err := parseOutputFormat(*formatFlag)
	if err != nil {
		return err
	}
	dbPath, _, err := resolveDB(*db, *root)
	if err != nil {
		return err
	}
	if format == outputFormatText {
		return runSQLitePrint(dbPath, mustEmbeddedSQL("schema_query.sql"))
	}
	rows, err := loadSchemaJSONRows(dbPath)
	if err != nil {
		return err
	}
	return writeJSON(os.Stdout, rows)
}

func loadSchemaJSONRows(db string) ([]schemaJSONRow, error) {
	notice, err := queryLockNotice(db)
	if err != nil {
		return nil, err
	}
	if notice != "" {
		fmt.Fprint(os.Stderr, notice)
	}
	out, err := sqliteQueryOutput(db, mustEmbeddedSQL("schema_query_json.sql"))
	if err != nil {
		return nil, err
	}
	rows := make([]schemaJSONRow, 0)
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if line == "" {
			continue
		}
		columns := strings.Split(line, "\t")
		if len(columns) != 6 {
			return nil, fmt.Errorf("unexpected schema row from sqlite3: %q", line)
		}
		ordinal, err := strconv.Atoi(columns[1])
		if err != nil {
			return nil, fmt.Errorf("invalid schema ordinal %q: %w", columns[1], err)
		}
		row := schemaJSONRow{
			TableName:  columns[0],
			Ordinal:    ordinal,
			ColumnName: columns[2],
			Type:       columns[3],
			Nullable:   columns[4] == "1",
			Key:        stringPointer(columns[5]),
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func cmdMetrics(args []string) (resultErr error) {
	fs := flag.NewFlagSet("metrics", flag.ExitOnError)
	root := fs.String("root", "", "repository root for default database path")
	db := fs.String("db", "", "database path")
	language := fs.String("language", "", "language filter")
	limit := fs.Int("limit", 100, "maximum rows")
	formatFlag := fs.String("format", "text", "output format: text or json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return errors.New(commandUsage("metrics"))
	}
	format, err := parseOutputFormat(*formatFlag)
	if err != nil {
		return err
	}
	where := "1 = 1"
	if *language != "" {
		where += " and language = " + quote(*language)
	}
	var sql string
	dbPath, dbRoot, err := resolveDB(*db, *root)
	if err != nil {
		return err
	}
	defer warnIfHeadChanged(dbPath, dbRoot, &resultErr)
	if fs.NArg() == 0 {
		sql = formatEmbeddedSQL("metrics_summary.sql", where, *limit)
		if format == outputFormatJSON {
			rows := make([]metricsSummaryJSONRow, 0)
			if err := sqliteJSONQuery(dbPath, sql, &rows); err != nil {
				return err
			}
			return writeJSON(os.Stdout, rows)
		}
	} else {
		query := fs.Arg(0)
		where += " and path like " + quote("%"+query+"%") + " collate nocase"
		sql = formatEmbeddedSQL("metrics_files.sql", where, *limit)
		if format == outputFormatJSON {
			rows := make([]metricsFileJSONRow, 0)
			if err := sqliteJSONQuery(dbPath, sql, &rows); err != nil {
				return err
			}
			return writeJSON(os.Stdout, rows)
		}
	}
	return runSQLitePrint(dbPath, sql)
}
