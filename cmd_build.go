package manazashi

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
)

type initJSONResult struct {
	Operation      string `json:"operation"`
	Root           string `json:"root"`
	Config         string `json:"config"`
	ConfigCreated  bool   `json:"config_created"`
	ConfigReplaced bool   `json:"config_replaced"`
	DB             string `json:"db"`
	DBCreated      bool   `json:"db_created"`
	NextCommand    string `json:"next_command"`
}

type fullBuildJSONResult struct {
	Operation            string               `json:"operation"`
	DB                   string               `json:"db"`
	Root                 string               `json:"root"`
	Skipped              bool                 `json:"skipped"`
	Reason               *string              `json:"reason"`
	Files                *int                 `json:"files"`
	Symbols              *int                 `json:"symbols"`
	Lines                *int                 `json:"lines"`
	CodeLines            *int                 `json:"code_lines"`
	CommentLines         *int                 `json:"comment_lines"`
	BlankLines           *int                 `json:"blank_lines"`
	HashAlgorithm        *string              `json:"hash_algorithm"`
	FTS5                 *bool                `json:"fts5"`
	TranscodedFiles      *int                 `json:"transcoded_files"`
	EncodingSkippedFiles *int                 `json:"encoding_skipped_files"`
	Diagnostics          []encodingDiagnostic `json:"diagnostics,omitempty"`
}

type updateJSONResult struct {
	Operation            string               `json:"operation"`
	DB                   string               `json:"db"`
	Root                 string               `json:"root"`
	Skipped              bool                 `json:"skipped"`
	Reason               *string              `json:"reason"`
	AddedFiles           *int                 `json:"added_files"`
	UpdatedFiles         *int                 `json:"updated_files"`
	DeletedFiles         *int                 `json:"deleted_files"`
	Symbols              *int                 `json:"symbols"`
	HashAlgorithm        *string              `json:"hash_algorithm"`
	FTS5                 *bool                `json:"fts5"`
	TranscodedFiles      *int                 `json:"transcoded_files"`
	EncodingSkippedFiles *int                 `json:"encoding_skipped_files"`
	Diagnostics          []encodingDiagnostic `json:"diagnostics,omitempty"`
}

type encodingDiagnostic struct {
	Path           string  `json:"path"`
	Status         string  `json:"status"`
	Reason         string  `json:"reason"`
	SourceEncoding *string `json:"source_encoding"`
	EncodingSource *string `json:"encoding_source"`
}

func cmdInit(args []string) (resultErr error) {
	flags := flag.NewFlagSet("init", flag.ExitOnError)
	dbPath := flags.String("db", "", "repository-relative database path")
	force := flags.Bool("force", false, "replace an existing project configuration")
	formatFlag := flags.String("format", "text", "output format: text or json")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 1 {
		return errors.New(commandUsage("init"))
	}
	format, err := parseOutputFormat(*formatFlag)
	if err != nil {
		return err
	}
	if _, err := exec.LookPath("sqlite3"); err != nil {
		return errors.New("sqlite3 command not found")
	}
	rootOption := ""
	if flags.NArg() == 1 {
		rootOption = flags.Arg(0)
	}
	root, err := resolveGitRoot(rootOption)
	if err != nil {
		return err
	}
	configPath := filepath.Join(root, projectConfigName)
	oldConfig, oldMode, configExists, err := readExistingConfig(configPath)
	if err != nil {
		return err
	}
	if configExists && !*force {
		return fmt.Errorf("config already exists: %s; use --force to replace it", configPath)
	}

	db := existingDefaultDBPath(root)
	configDB := ""
	if *dbPath != "" {
		db, err = resolveProjectDB(root, *dbPath)
		if err != nil {
			return fmt.Errorf("invalid --db: %w", err)
		}
		configDB, err = filepath.Rel(root, db)
		if err != nil {
			return err
		}
		configDB = filepath.ToSlash(configDB)
	}
	configContents := initConfigContents(configDB)
	if err := writeFileAtomically(configPath, configContents, 0o644); err != nil {
		return err
	}
	rollbackConfig := func() {
		if configExists {
			if rollbackErr := writeFileAtomically(configPath, oldConfig, oldMode); rollbackErr != nil {
				fmt.Fprintf(os.Stderr, "warning: restore config %s: %v\n", configPath, rollbackErr)
			}
			return
		}
		if rollbackErr := os.Remove(configPath); rollbackErr != nil && !errors.Is(rollbackErr, os.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "warning: remove config %s: %v\n", configPath, rollbackErr)
		}
	}

	dbCreated := false
	if _, statErr := os.Stat(db); errors.Is(statErr, os.ErrNotExist) {
		recorder := beginBuildRun("init", db, root)
		defer recorder.finish(&resultErr)
		if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
			rollbackConfig()
			return err
		}
		lock, err := acquireIndexLock(db, "init", root)
		if err != nil {
			rollbackConfig()
			return err
		}
		defer lock.release()
		if _, err := os.Stat(db); errors.Is(err, os.ErrNotExist) {
			if err := createEmptyIndexDB(db, root, "init", hasFTS5(), defaultBuildConfig()); err != nil {
				rollbackConfig()
				return err
			}
			dbCreated = true
		} else if err != nil {
			rollbackConfig()
			return err
		}
	} else if statErr != nil {
		rollbackConfig()
		return statErr
	}

	result := initJSONResult{
		Operation:      "init",
		Root:           root,
		Config:         configPath,
		ConfigCreated:  !configExists,
		ConfigReplaced: configExists,
		DB:             db,
		DBCreated:      dbCreated,
		NextCommand:    "mzci update",
	}
	if format == outputFormatJSON {
		return writeJSON(os.Stdout, result)
	}
	fmt.Printf("root: %s\n", root)
	fmt.Printf("config: %s\n", configPath)
	fmt.Printf("config_created: %t\n", result.ConfigCreated)
	fmt.Printf("config_replaced: %t\n", result.ConfigReplaced)
	fmt.Printf("db: %s\n", db)
	fmt.Printf("db_created: %t\n", result.DBCreated)
	fmt.Printf("next: %s\n", result.NextCommand)
	return nil
}

func resolveGitRoot(path string) (string, error) {
	start := path
	if start == "" {
		var err error
		start, err = os.Getwd()
		if err != nil {
			return "", err
		}
	}
	start, err := resolveRoot(start)
	if err != nil {
		return "", err
	}
	root, err := gitOutput(start, "rev-parse", "--show-toplevel")
	if err != nil || root == "" {
		return "", fmt.Errorf("not a Git work tree: %s", start)
	}
	return resolveRoot(root)
}

func initConfigContents(db string) []byte {
	prefix := ""
	if db != "" {
		prefix = "db = " + strconv.Quote(db) + "\n\n"
	}
	return []byte(prefix +
		"# max_bytes = 1000000\n" +
		"# ignore_dirs = [\"generated\", \"scratch\"]\n" +
		"# db = \".manazashi/index.sqlite\"\n\n" +
		"[encoding]\n" +
		"fallbacks = []\n")
}

func readExistingConfig(path string) ([]byte, fs.FileMode, bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, false, nil
	}
	if err != nil {
		return nil, 0, false, err
	}
	if info.IsDir() {
		return nil, 0, false, fmt.Errorf("config is a directory: %s", path)
	}
	data, err := os.ReadFile(path)
	return data, info.Mode().Perm(), true, err
}

func writeFileAtomically(path string, contents []byte, mode fs.FileMode) (resultErr error) {
	file, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := file.Name()
	defer func() {
		_ = file.Close()
		if resultErr != nil {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := file.Write(contents); err != nil {
		return err
	}
	if err := file.Chmod(mode); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	return nil
}

func resolveRoot(path string) (string, error) {
	root, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(root)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("not a directory: %s", root)
	}
	return root, nil
}

func cmdRebuild(args []string) error {
	return runRebuild(args)
}

func cmdUpdate(args []string) error {
	return runUpdate(args)
}

type buildOptions struct {
	// flatDB is the previous default path, set when db is the default.
	flatDB            string
	root              string
	db                string
	maxBytes          int64
	extraIgnored      repeatedFlag
	encodingFallbacks []string
	adopt             bool
	format            outputFormat
	verbose           bool
}

func parseBuildOptions(commandName string, args []string, allowAdopt bool) (buildOptions, error) {
	flags := flag.NewFlagSet(commandName, flag.ExitOnError)
	dbPath := flags.String("db", "", "database path")
	maxBytes := flags.Int64("max-bytes", defaultMaxBytes, "skip files larger than this")
	adopt := false
	formatFlag := flags.String("format", "text", "output format: text or json")
	verbose := false
	flags.BoolVar(&verbose, "v", false, "show per-file encoding diagnostics")
	flags.BoolVar(&verbose, "verbose", false, "show per-file encoding diagnostics")
	var extraIgnored repeatedFlag
	flags.Var(&extraIgnored, "ignore-dir", "extra directory name to ignore")
	if allowAdopt {
		flags.BoolVar(&adopt, "adopt", false, "adopt an index from another checkout or Git history")
	}
	if err := flags.Parse(args); err != nil {
		return buildOptions{}, err
	}
	if flags.NArg() > 1 {
		return buildOptions{}, errors.New(commandUsage(commandName))
	}
	format, err := parseOutputFormat(*formatFlag)
	if err != nil {
		return buildOptions{}, err
	}
	if _, err := exec.LookPath("sqlite3"); err != nil {
		return buildOptions{}, errors.New("sqlite3 command not found")
	}
	rootOption := ""
	if flags.NArg() == 1 {
		rootOption = flags.Arg(0)
	}
	root, err := resolveRootOrCurrent(rootOption)
	if err != nil {
		return buildOptions{}, err
	}
	config, err := resolveConfig(root)
	if err != nil {
		return buildOptions{}, err
	}
	maxBytesSet := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "max-bytes" {
			maxBytesSet = true
		}
	})
	if !maxBytesSet {
		*maxBytes = config.build.maxBytes
	}
	db, flatDB := *dbPath, ""
	if db == "" {
		db = config.db
		if db == "" {
			db = defaultDBPath(root)
			if flat := flatDBPath(root); flat != db {
				flatDB = flat
			}
		}
	}
	return buildOptions{
		root:              root,
		db:                db,
		flatDB:            flatDB,
		maxBytes:          *maxBytes,
		extraIgnored:      append(append(repeatedFlag{}, config.build.ignoreDirs...), extraIgnored...),
		encodingFallbacks: append([]string{}, config.build.encodingFallbacks...),
		adopt:             adopt,
		format:            format,
		verbose:           verbose,
	}, nil
}

func (o buildOptions) config() buildConfig {
	return buildConfig{
		maxBytes:          o.maxBytes,
		ignoreDirs:        ignoredDirNames(o.extraIgnored),
		encodingFallbacks: append([]string{}, o.encodingFallbacks...),
	}
}

func runRebuild(args []string) (resultErr error) {
	options, err := parseBuildOptions("rebuild", args, false)
	if err != nil {
		return err
	}
	root := options.root
	db := options.db
	recorder := beginBuildRun("rebuild", db, root)
	defer recorder.finish(&resultErr)
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		return err
	}
	lock, err := acquireBuildLock(options, "rebuild", recorder)
	if err != nil {
		if isIndexLocked(err) {
			recorder.skip()
			printLockSkipped(recorder.db)
			if options.format == outputFormatJSON {
				return writeJSON(os.Stdout, skippedFullBuildResult("rebuild", recorder.db, root))
			}
			return nil
		}
		return err
	}
	defer lock.release()
	tmpDB, err := createTempDBPath(db)
	if err != nil {
		return err
	}
	installed := false
	defer func() {
		if !installed {
			_ = removeDBFiles(tmpDB)
		}
	}()
	fts := hasFTS5()
	ignored := cloneIgnored(options.extraIgnored)
	start := beginScan(root)
	contents := newIndexedContents(options.config(), nil)
	writer, wait, err := sqliteWriter(tmpDB)
	if err != nil {
		return err
	}
	writerOK := false
	defer func() {
		if !writerOK {
			_ = writer.Close()
			_ = wait()
		}
	}()
	writeSchema(writer, fts)
	var fileCount, symbolCount, lineCount int
	var codeLineCount, commentLineCount, blankLineCount int
	var transcodedCount, encodingSkippedCount int
	diagnostics := []encodingDiagnostic{}
	nextFileID := 1
	nextSymbolID := 1
	walk := func(fn func(string, fs.FileInfo) error) error {
		return walkGitTrackedFiles(root, ignored, options.maxBytes, func(path string, info fs.FileInfo) error {
			contents.scanned[path] = info
			return fn(path, info)
		})
	}
	err = scanOrdered(root, options.config(), walk, func(index fileIndex, err error) error {
		if err != nil {
			return nil
		}
		contents.hashes[index.path] = index.contentHash
		writeFileIndexInsertSQL(writer, index, fts, nextFileID, &nextSymbolID)
		if index.indexStatus == indexStatusIndexed {
			fileCount++
			symbolCount += len(index.symbols)
			lineCount += len(index.lines)
			codeLineCount += index.metrics.codeLines
			commentLineCount += index.metrics.commentLines
			blankLineCount += index.metrics.blankLines
			if index.transcoded {
				transcodedCount++
			}
		} else {
			encodingSkippedCount++
			if options.verbose {
				diagnostics = append(diagnostics, diagnosticFromIndex(index))
			}
		}
		nextFileID++
		return nil
	})
	if err != nil {
		return err
	}
	writeOperationMetaSQL(writer, root, "rebuild", fts, options.config(), start, contents)
	writeSQL(writer, "commit;\n")
	if err := writer.Close(); err != nil {
		return err
	}
	if err := wait(); err != nil {
		return err
	}
	writerOK = true
	if err := installBuiltDB(tmpDB, db); err != nil {
		return err
	}
	installed = true
	result := successfulFullBuildResult("rebuild", db, root, fileCount, symbolCount, lineCount, codeLineCount, commentLineCount, blankLineCount, transcodedCount, encodingSkippedCount, fts, diagnostics)
	if options.format == outputFormatJSON {
		return writeJSON(os.Stdout, result)
	}
	fmt.Printf("db: %s\n", db)
	fmt.Printf("root: %s\n", root)
	fmt.Printf("files: %d\n", fileCount)
	fmt.Printf("symbols: %d\n", symbolCount)
	fmt.Printf("lines: %d\n", lineCount)
	fmt.Printf("code_lines: %d\n", codeLineCount)
	fmt.Printf("comment_lines: %d\n", commentLineCount)
	fmt.Printf("blank_lines: %d\n", blankLineCount)
	fmt.Printf("transcoded_files: %d\n", transcodedCount)
	fmt.Printf("encoding_skipped_files: %d\n", encodingSkippedCount)
	fmt.Printf("hash_algorithm: %s\n", contentHashAlgorithm)
	fmt.Printf("fts5: %s\n", yesNo(fts))
	printEncodingDiagnostics(diagnostics)
	return nil
}

func runUpdate(args []string) (resultErr error) {
	options, err := parseBuildOptions("update", args, true)
	if err != nil {
		return err
	}
	root := options.root
	db := options.db
	recorder := beginBuildRun("update", db, root)
	defer recorder.finish(&resultErr)
	if !fileExists(db) && (options.flatDB == "" || !fileExists(options.flatDB)) {
		if _, locked, err := readActiveIndexLock(db); err != nil {
			return err
		} else if locked {
			recorder.skip()
			printLockSkipped(db)
			if options.format == outputFormatJSON {
				return writeJSON(os.Stdout, skippedUpdateResult(db, root))
			}
			return nil
		}
		return newIndexNotFoundError(db, "run init or rebuild first, or pass --db")
	}
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil {
		return err
	}
	lock, err := acquireBuildLock(options, "update", recorder)
	if err != nil {
		if isIndexLocked(err) {
			recorder.skip()
			printLockSkipped(recorder.db)
			if options.format == outputFormatJSON {
				return writeJSON(os.Stdout, skippedUpdateResult(recorder.db, root))
			}
			return nil
		}
		return err
	}
	defer lock.release()
	if !fileExists(db) {
		return newIndexNotFoundError(db, "run init or rebuild first, or pass --db")
	}
	meta, err := loadMeta(db)
	if err != nil {
		return err
	}
	fts, err := dbHasFTS5Tables(db)
	if err != nil {
		return err
	}
	if err := validateUpdateCompatibility(meta, root, options.config(), fts, options.adopt); err != nil {
		return err
	}
	existing, err := loadIndexedFileStates(db)
	if err != nil {
		return err
	}
	start := beginScan(root)
	contents := newIndexedContents(options.config(), existing)
	candidates, candidateOnly := updateCandidatePaths(root, existing, meta, start)
	ignored := cloneIgnored(options.extraIgnored)
	// Decide what changed from content hashes alone, so unchanged files are
	// never parsed.
	type changedFile struct {
		path string
		info fs.FileInfo
	}
	var changed []changedFile
	var stalePaths []string
	seen := map[string]bool{}
	err = walkGitTrackedFileSet(root, ignored, options.maxBytes, candidates, func(path string, info fs.FileInfo) error {
		contents.scanned[path] = info
		source, err := readSourceFile(root, path, options.config())
		if err != nil {
			return nil
		}
		seen[source.path] = true
		state, existed := existing[source.path]
		if existed && state.contentHash == contentHash(source.data) {
			return nil
		}
		if existed {
			stalePaths = append(stalePaths, source.path)
		}
		changed = append(changed, changedFile{path, info})
		return nil
	})
	if err != nil {
		return err
	}
	var added, updated, deleted int
	for rel, state := range existing {
		if seen[rel] || candidateOnly && !candidates[rel] {
			continue
		}
		stalePaths = append(stalePaths, rel)
		if state.indexStatus == indexStatusIndexed {
			deleted++
		}
	}
	for _, path := range stalePaths {
		delete(contents.hashes, path)
	}
	writer, wait, err := sqliteWriter(db)
	if err != nil {
		return err
	}
	writerOK := false
	defer func() {
		if !writerOK {
			_ = writer.Close()
			_ = wait()
		}
	}()
	writeSQL(writer, ".bail on\n")
	writeSQL(writer, ".timeout 5000\n")
	writeSQL(writer, "begin immediate;\n")
	writeFileIndexDeleteSQL(writer, stalePaths, fts)
	var symbolCount int
	var transcodedCount, encodingSkippedCount int
	diagnostics := []encodingDiagnostic{}
	walk := func(fn func(string, fs.FileInfo) error) error {
		for _, file := range changed {
			if err := fn(file.path, file.info); err != nil {
				return err
			}
		}
		return nil
	}
	next := 0
	err = scanOrdered(root, options.config(), walk, func(index fileIndex, err error) error {
		rel, relErr := filepath.Rel(root, changed[next].path)
		next++
		if relErr != nil {
			return relErr
		}
		state, existed := existing[filepath.ToSlash(rel)]
		oldIndexed := existed && state.indexStatus == indexStatusIndexed
		if err != nil {
			// The file became unreadable after it was hashed. Its previous rows
			// are already gone, matching a file that was unreadable at the start.
			if oldIndexed {
				deleted++
			}
			return nil
		}
		newIndexed := index.indexStatus == indexStatusIndexed
		switch {
		case !oldIndexed && newIndexed:
			added++
		case oldIndexed && newIndexed:
			updated++
		case oldIndexed && !newIndexed:
			deleted++
		}
		contents.hashes[index.path] = index.contentHash
		writeFileIndexInsertSQL(writer, index, fts, 0, nil)
		if newIndexed {
			symbolCount += len(index.symbols)
			if index.transcoded {
				transcodedCount++
			}
		} else {
			encodingSkippedCount++
			if options.verbose {
				diagnostics = append(diagnostics, diagnosticFromIndex(index))
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	writeOperationMetaSQL(writer, root, "update", fts, options.config(), start, contents)
	writeSQL(writer, "commit;\n")
	if err := writer.Close(); err != nil {
		return err
	}
	if err := wait(); err != nil {
		return err
	}
	writerOK = true
	result := successfulUpdateResult(db, root, added, updated, deleted, symbolCount, transcodedCount, encodingSkippedCount, fts, diagnostics)
	if options.format == outputFormatJSON {
		return writeJSON(os.Stdout, result)
	}
	fmt.Printf("db: %s\n", db)
	fmt.Printf("root: %s\n", root)
	fmt.Printf("added_files: %d\n", added)
	fmt.Printf("updated_files: %d\n", updated)
	fmt.Printf("deleted_files: %d\n", deleted)
	fmt.Printf("symbols: %d\n", symbolCount)
	fmt.Printf("transcoded_files: %d\n", transcodedCount)
	fmt.Printf("encoding_skipped_files: %d\n", encodingSkippedCount)
	fmt.Printf("hash_algorithm: %s\n", contentHashAlgorithm)
	fmt.Printf("fts5: %s\n", yesNo(fts))
	printEncodingDiagnostics(diagnostics)
	return nil
}

func successfulFullBuildResult(operation, db, root string, files, symbols, lines, codeLines, commentLines, blankLines, transcodedFiles, encodingSkippedFiles int, fts bool, diagnostics []encodingDiagnostic) fullBuildJSONResult {
	hashAlgorithm := contentHashAlgorithm
	return fullBuildJSONResult{
		Operation:            operation,
		DB:                   db,
		Root:                 root,
		Files:                intResultPointer(files),
		Symbols:              intResultPointer(symbols),
		Lines:                intResultPointer(lines),
		CodeLines:            intResultPointer(codeLines),
		CommentLines:         intResultPointer(commentLines),
		BlankLines:           intResultPointer(blankLines),
		HashAlgorithm:        &hashAlgorithm,
		FTS5:                 boolPointer(fts),
		TranscodedFiles:      intResultPointer(transcodedFiles),
		EncodingSkippedFiles: intResultPointer(encodingSkippedFiles),
		Diagnostics:          diagnostics,
	}
}

func skippedFullBuildResult(operation, db, root string) fullBuildJSONResult {
	reason := "locked"
	return fullBuildJSONResult{Operation: operation, DB: db, Root: root, Skipped: true, Reason: &reason}
}

func successfulUpdateResult(db, root string, added, updated, deleted, symbols, transcodedFiles, encodingSkippedFiles int, fts bool, diagnostics []encodingDiagnostic) updateJSONResult {
	hashAlgorithm := contentHashAlgorithm
	return updateJSONResult{
		Operation:            "update",
		DB:                   db,
		Root:                 root,
		AddedFiles:           intResultPointer(added),
		UpdatedFiles:         intResultPointer(updated),
		DeletedFiles:         intResultPointer(deleted),
		Symbols:              intResultPointer(symbols),
		HashAlgorithm:        &hashAlgorithm,
		FTS5:                 boolPointer(fts),
		TranscodedFiles:      intResultPointer(transcodedFiles),
		EncodingSkippedFiles: intResultPointer(encodingSkippedFiles),
		Diagnostics:          diagnostics,
	}
}

func diagnosticFromIndex(index fileIndex) encodingDiagnostic {
	return encodingDiagnostic{
		Path:           index.path,
		Status:         index.indexStatus,
		Reason:         index.skipReason,
		SourceEncoding: diagnosticStringPointer(index.sourceEncoding),
		EncodingSource: diagnosticStringPointer(index.encodingSource),
	}
}

func diagnosticStringPointer(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func printEncodingDiagnostics(diagnostics []encodingDiagnostic) {
	if len(diagnostics) == 0 {
		return
	}
	fmt.Println("encoding_diagnostics:")
	for _, diagnostic := range diagnostics {
		encoding := "-"
		if diagnostic.SourceEncoding != nil {
			encoding = *diagnostic.SourceEncoding
		}
		fmt.Printf("  %s\t%s\t%s\t%s\n", diagnostic.Path, diagnostic.Status, diagnostic.Reason, encoding)
	}
}

func skippedUpdateResult(db, root string) updateJSONResult {
	reason := "locked"
	return updateJSONResult{Operation: "update", DB: db, Root: root, Skipped: true, Reason: &reason}
}

func intResultPointer(value int) *int {
	return &value
}

func validateUpdateCompatibility(meta map[string]string, root string, config buildConfig, fts bool, adopt bool) error {
	compatibility, err := checkUpdateCompatibility(meta, root, config, fts)
	if err != nil {
		return err
	}
	if compatibility.compatible || (adopt && compatibility.requiresAdopt) {
		return nil
	}
	switch compatibility.blocker {
	case "schema_version":
		return fmt.Errorf("index schema is incompatible: db schema_version=%s, tool schema_version=%s; run rebuild", meta["schema_version"], schemaVersion)
	case "file_source":
		return fmt.Errorf("index file source is incompatible: db file_source=%s, tool file_source=%s; run rebuild", meta["file_source"], fileSource)
	case "hash_algorithm":
		return fmt.Errorf("index hash algorithm is incompatible: db hash_algorithm=%s, tool hash_algorithm=%s; run rebuild", meta["hash_algorithm"], contentHashAlgorithm)
	case "fts5":
		return fmt.Errorf("index FTS5 setting is incompatible: db fts5=%s, current fts5=%s; run rebuild", meta["fts5"], boolText(fts))
	case "config_max_bytes":
		return fmt.Errorf("index max bytes setting is incompatible: db config_max_bytes=%s, requested config_max_bytes=%s; run rebuild", meta["config_max_bytes"], int64Text(config.maxBytes))
	case "config_ignore_dirs":
		return fmt.Errorf("index ignore dirs setting is incompatible: db config_ignore_dirs=%s, requested config_ignore_dirs=%s; run rebuild", meta["config_ignore_dirs"], stringListText(config.ignoreDirs))
	case "config_encoding_fallbacks":
		return fmt.Errorf("index encoding fallbacks setting is incompatible: db config_encoding_fallbacks=%s, requested config_encoding_fallbacks=%s; run rebuild", meta["config_encoding_fallbacks"], stringListText(config.encodingFallbacks))
	case "different_checkout":
		return fmt.Errorf("index belongs to a different checkout: indexed_root=%s current_root=%s; run rebuild, or run update --adopt if this DB should belong to the current checkout", meta["root"], root)
	case "unknown_git_history":
		indexedHead := meta["vcs_head"]
		if indexedHead == "" {
			indexedHead = meta["vcs_revision"]
		}
		return fmt.Errorf("index belongs to an unknown Git history: indexed_head=%s; run rebuild, or run update --adopt if this DB should belong to the current checkout", indexedHead)
	default:
		return fmt.Errorf("index is incompatible with update: %s; run rebuild", compatibility.blocker)
	}
}

type updateCompatibility struct {
	compatible      bool
	requiresAdopt   bool
	rebuildRequired bool
	blocker         string
}

func checkUpdateCompatibility(meta map[string]string, root string, config buildConfig, fts bool) (updateCompatibility, error) {
	if got := meta["schema_version"]; got != "" && got != schemaVersion {
		return updateCompatibility{rebuildRequired: true, blocker: "schema_version"}, nil
	}
	if got := meta["file_source"]; got != "" && got != fileSource {
		return updateCompatibility{rebuildRequired: true, blocker: "file_source"}, nil
	}
	if got := meta["hash_algorithm"]; got != "" && got != contentHashAlgorithm {
		return updateCompatibility{rebuildRequired: true, blocker: "hash_algorithm"}, nil
	}
	if got := meta["fts5"]; got != "" && got != boolText(fts) {
		return updateCompatibility{rebuildRequired: true, blocker: "fts5"}, nil
	}
	if got := meta["config_max_bytes"]; got != "" && got != int64Text(config.maxBytes) {
		return updateCompatibility{rebuildRequired: true, blocker: "config_max_bytes"}, nil
	}
	if got := meta["config_ignore_dirs"]; got != "" && got != stringListText(config.ignoreDirs) {
		return updateCompatibility{rebuildRequired: true, blocker: "config_ignore_dirs"}, nil
	}
	if got := meta["config_encoding_fallbacks"]; got != "" && got != stringListText(config.encodingFallbacks) {
		return updateCompatibility{rebuildRequired: true, blocker: "config_encoding_fallbacks"}, nil
	}
	indexedRoot := meta["root"]
	if indexedRoot != "" && indexedRoot != root {
		return updateCompatibility{requiresAdopt: true, blocker: "different_checkout"}, nil
	}
	indexedHead := meta["vcs_head"]
	if indexedHead == "" {
		indexedHead = meta["vcs_revision"]
	}
	if indexedHead != "" {
		exists, err := gitCommitExists(root, indexedHead)
		if err != nil {
			return updateCompatibility{}, err
		}
		if !exists {
			return updateCompatibility{requiresAdopt: true, blocker: "unknown_git_history"}, nil
		}
	}
	return updateCompatibility{compatible: true}, nil
}

func createEmptyIndexDB(db, root, operation string, fts bool, config buildConfig) error {
	tmpDB, err := createTempDBPath(db)
	if err != nil {
		return err
	}
	installed := false
	defer func() {
		if !installed {
			_ = removeDBFiles(tmpDB)
		}
	}()
	writer, wait, err := sqliteWriter(tmpDB)
	if err != nil {
		return err
	}
	writerOK := false
	defer func() {
		if !writerOK {
			_ = writer.Close()
			_ = wait()
		}
	}()
	writeSchema(writer, fts)
	writeOperationMetaSQL(writer, root, operation, fts, config, beginScan(root), nil)
	writeSQL(writer, "commit;\n")
	if err := writer.Close(); err != nil {
		return err
	}
	if err := wait(); err != nil {
		return err
	}
	writerOK = true
	if err := installBuiltDB(tmpDB, db); err != nil {
		return err
	}
	installed = true
	return nil
}
