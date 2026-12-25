package manazashi

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	codesymbols "github.com/katsyoshi/manazashi/internal/symbols"
)

type fileIndex struct {
	path           string
	language       string
	extension      string
	size           int64
	mtime          int64
	contentHash    string
	indexStatus    string
	sourceEncoding string
	encodingSource string
	transcoded     bool
	skipReason     string
	text           string
	lines          []string
	symbols        []codesymbols.Symbol
	facts          codesymbols.Facts
	metrics        fileMetrics
}

type indexedFileState struct {
	contentHash string
	size        int64
	mtime       int64
	indexStatus string
}

type sourceFile struct {
	path     string
	language string
	data     []byte
	decoded  decodedSource
}

// readSourceFile applies the size and text checks shared by indexing and dirty
// tree hashing, so both accept the same files.
func readSourceFile(root, path string, config buildConfig) (sourceFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return sourceFile{}, err
	}
	if int64(len(data)) > config.maxBytes {
		return sourceFile{}, errNotText
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return sourceFile{}, err
	}
	language := detectLanguage(path)
	decoded, err := decodeSource(data, language, config.encodingFallbacks)
	if err != nil {
		return sourceFile{}, err
	}
	return sourceFile{path: filepath.ToSlash(rel), language: language, data: data, decoded: decoded}, nil
}

func scanFileIndexWithExtractor(root, path string, info fs.FileInfo, config buildConfig, extractor *codesymbols.Extractor) (fileIndex, error) {
	source, err := readSourceFile(root, path, config)
	if err != nil {
		return fileIndex{}, err
	}
	rel, language, decoded := source.path, source.language, source.decoded
	index := fileIndex{
		path: rel, language: language, extension: strings.ToLower(filepath.Ext(path)),
		size: info.Size(), mtime: info.ModTime().Unix(), contentHash: contentHash(source.data),
		indexStatus: decoded.indexStatus, sourceEncoding: decoded.sourceEncoding,
		encodingSource: decoded.encodingSource, transcoded: decoded.transcoded, skipReason: decoded.skipReason,
	}
	if decoded.indexStatus == indexStatusSkipped {
		return index, nil
	}
	text := decoded.text
	lines := splitLines(text)
	index.symbols, index.facts = codesymbols.ExtractIndex(extractor, rel, language, lines)
	index.metrics = computeFileMetrics(language, lines, len(index.symbols))
	index.text = text
	index.lines = lines
	return index, nil
}

// writeFileIndexDeleteSQL removes every row of the given files. FTS5 tables
// have no index on path, so deleting all files together scans them once instead
// of once per file.
func writeFileIndexDeleteSQL(w io.Writer, paths []string, fts bool) {
	if len(paths) == 0 {
		return
	}
	writeSQL(w, "create temp table stale_paths(path text primary key) without rowid;\n")
	for _, path := range paths {
		writeSQL(w, "insert or ignore into stale_paths(path) values(%s);\n", quote(path))
	}
	if fts {
		writeSQL(w, "%s\n", mustEmbeddedSQL("file_index_delete_fts.sql"))
	}
	writeSQL(w, "%s\n", mustEmbeddedSQL("file_index_delete.sql"))
	writeSQL(w, "drop table temp.stale_paths;\n")
}

func writeFileIndexInsertSQL(w io.Writer, index fileIndex, fts bool, fileID int, symbolID *int) {
	quotedPath := quote(index.path)
	quotedLanguage := nullableQuote(index.language)
	quotedExtension := quote(index.extension)
	quotedContentHash := quote(index.contentHash)
	quotedIndexStatus := quote(index.indexStatus)
	quotedSourceEncoding := nullableQuote(index.sourceEncoding)
	quotedEncodingSource := nullableQuote(index.encodingSource)
	quotedSkipReason := nullableQuote(index.skipReason)
	fileIDExpr := "(select id from files where path = " + quotedPath + ")"
	if fileID > 0 {
		writeSQL(
			w,
			"%s\n",
			formatEmbeddedSQL(
				"file_insert_with_id.sql",
				fileID,
				quotedPath,
				quotedLanguage,
				quotedExtension,
				index.size,
				index.mtime,
				quotedContentHash,
				quotedIndexStatus,
				quotedSourceEncoding,
				quotedEncodingSource,
				boolInt(index.transcoded),
				quotedSkipReason,
			),
		)
		fileIDExpr = strconv.Itoa(fileID)
	} else {
		writeSQL(
			w,
			"%s\n",
			formatEmbeddedSQL(
				"file_insert.sql",
				quotedPath,
				quotedLanguage,
				quotedExtension,
				index.size,
				index.mtime,
				quotedContentHash,
				quotedIndexStatus,
				quotedSourceEncoding,
				quotedEncodingSource,
				boolInt(index.transcoded),
				quotedSkipReason,
			),
		)
	}
	if index.indexStatus != indexStatusIndexed {
		return
	}
	if index.facts.Incomplete {
		writeSQL(w, "update files set calls_incomplete = 1 where id = %s;\n", fileIDExpr)
	}
	for _, c := range index.facts.Calls {
		writeSQL(w, "insert into calls(file_id,line,column,name,receiver,kind) values(%s,%d,%d,%s,%s,%s);\n", fileIDExpr, c.Line, c.Column, quote(c.Name), nullableQuote(c.Receiver), quote(c.Kind))
	}
	for _, r := range index.facts.Relations {
		writeSQL(w, "insert into relations(file_id,line,column,source,kind,target) values(%s,%d,%d,%s,%s,%s);\n", fileIDExpr, r.Line, r.Column, quote(r.Source), quote(r.Kind), quote(r.Target))
	}
	for lineIndex, line := range index.lines {
		writeSQL(w, "insert into lines(file_id, line, text) values(%s, %d, %s);\n", fileIDExpr, lineIndex+1, quote(line))
	}
	writeSQL(
		w,
		"insert into file_metrics(file_id, path, language, line_count, blank_lines, comment_lines, code_lines, symbol_count) values(%s, %s, %s, %d, %d, %d, %d, %d);\n",
		fileIDExpr,
		quote(index.path),
		nullableQuote(index.language),
		index.metrics.lineCount,
		index.metrics.blankLines,
		index.metrics.commentLines,
		index.metrics.codeLines,
		index.metrics.symbolCount,
	)
	for _, sym := range index.symbols {
		if symbolID != nil {
			writeSQL(
				w,
				"insert into symbols(id, file_id, path, language, kind, name, line, end_line, column, signature, context) values(%d, %s, %s, %s, %s, %s, %d, %d, %d, %s, %s);\n",
				*symbolID,
				fileIDExpr,
				quote(sym.Path),
				nullableQuote(sym.Language),
				quote(sym.Kind),
				quote(sym.Name),
				sym.Line,
				sym.EndLine,
				sym.Column,
				quote(sym.Signature),
				quote(sym.Context),
			)
			*symbolID = *symbolID + 1
		} else {
			writeSQL(
				w,
				"insert into symbols(file_id, path, language, kind, name, line, end_line, column, signature, context) values(%s, %s, %s, %s, %s, %d, %d, %d, %s, %s);\n",
				fileIDExpr,
				quote(sym.Path),
				nullableQuote(sym.Language),
				quote(sym.Kind),
				quote(sym.Name),
				sym.Line,
				sym.EndLine,
				sym.Column,
				quote(sym.Signature),
				quote(sym.Context),
			)
		}
		if fts {
			writeSQL(
				w,
				"insert into symbols_fts(name, kind, language, path, signature, context) values(%s, %s, %s, %s, %s, %s);\n",
				quote(sym.Name),
				quote(sym.Kind),
				nullableQuote(sym.Language),
				quote(sym.Path),
				quote(sym.Signature),
				quote(sym.Context),
			)
		}
	}
	if fts {
		writeSQL(w, "insert into files_fts(path, language, content) values(%s, %s, %s);\n", quote(index.path), nullableQuote(index.language), quote(index.text))
	}
}

func bytesContainNUL(data []byte) bool {
	limit := len(data)
	if limit > 8192 {
		limit = 8192
	}
	for _, b := range data[:limit] {
		if b == 0 {
			return true
		}
	}
	return false
}

func detectLanguage(path string) string {
	base := filepath.Base(path)
	if lang, ok := langByName[base]; ok {
		return lang
	}
	lowerPath := strings.ToLower(path)
	if strings.HasSuffix(lowerPath, ".tfvars") || strings.HasSuffix(lowerPath, ".tf.json") || strings.HasSuffix(lowerPath, ".tfvars.json") {
		return "terraform"
	}
	return langByExt[strings.ToLower(filepath.Ext(path))]
}

func splitLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func contentHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
