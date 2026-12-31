package manazashi

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path"
	"strings"
)

type impactSummary struct {
	CallsOnly        bool   `json:"calls_only,omitempty"`
	CallSites        int    `json:"call_sites"`
	IncompleteFiles  int    `json:"incomplete_files,omitempty"`
	Name             string `json:"name"`
	Definitions      int    `json:"definitions"`
	CandidateFiles   int    `json:"candidate_files"`
	CandidateLines   int    `json:"candidate_lines"`
	EnclosingSymbols int    `json:"enclosing_symbols"`
	LikelyTestFiles  int    `json:"likely_test_files"`
	Truncated        bool   `json:"truncated"`
	Ambiguous        bool   `json:"ambiguous"`
}

type impactResult struct {
	Summary     impactSummary        `json:"summary"`
	Definitions []defsCompactJSONRow `json:"definitions"`
	Files       []impactFile         `json:"files"`
}

type impactFile struct {
	Path       string      `json:"path"`
	LikelyTest bool        `json:"likely_test"`
	Hits       []impactHit `json:"hits"`
}

type impactHit struct {
	CallSites int          `json:"call_sites,omitempty"`
	Line      int          `json:"line"`
	Text      string       `json:"text"`
	Scope     *impactScope `json:"scope,omitempty"`
}

type impactScope struct {
	Name string `json:"name"`
	Line int    `json:"line"`
	Kind string `json:"kind"`
}

func cmdImpact(args []string) (resultErr error) {
	fs := flag.NewFlagSet("impact", flag.ContinueOnError)
	root := fs.String("root", "", "repository root")
	db := fs.String("db", "", "database path")
	lang := fs.String("language", "", "language filter")
	filter := fs.String("path", "", "path substring filter")
	limit := fs.Int("limit", 50, "maximum candidate lines (1-10000)")
	calls := fs.Bool("calls", false, "only Ruby, Go and Rust call syntax")
	summary := fs.Bool("summary", false, "only show counts")
	output := fs.String("format", "text", "text or json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 || fs.Arg(0) == "" || *limit < 1 || *limit > 10000 {
		return errors.New(commandUsage("impact") + " (limit must be 1-10000)")
	}
	format, err := parseOutputFormat(*output)
	if err != nil {
		return err
	}
	dbPath, dbRoot, err := resolveDB(*db, *root)
	if err != nil {
		return err
	}
	defer warnIfHeadChanged(dbPath, dbRoot, &resultErr)
	var refs refsJSONResult
	if *calls {
		refs, err = loadCallResult(dbPath, fs.Arg(0), nil, *lang, *filter, *limit+1)
	} else {
		refs, err = loadRefsResult(dbPath, fs.Arg(0), nil, *lang, *filter, true, *limit+1)
	}
	if err != nil {
		return err
	}
	result, err := buildImpact(dbPath, refs, *limit)
	if err != nil {
		return err
	}
	result.Summary.CallsOnly = *calls
	result.Summary.IncompleteFiles = refs.IncompleteFiles
	if format == outputFormatJSON {
		if *summary {
			return writeJSON(os.Stdout, result.Summary)
		}
		return writeJSON(os.Stdout, result)
	}
	writeImpactText(result, *summary)
	return nil
}

// Batch indexed ranges so lookups do not start a SQLite process per hit.
func impactScopes(db string, hits []refsCandidateJSON) (map[int]*impactScope, error) {
	scopes := make(map[int]*impactScope)
	for start := 0; start < len(hits); {
		var values []string
		size := 0
		for start < len(hits) && size < 60000 && len(values) < 200 {
			h := hits[start]
			v := fmt.Sprintf("(%d,%s,%d)", start, quote(h.Path), h.Line)
			values = append(values, v)
			size += len(v)
			start++
		}
		var rows []struct {
			Index int `json:"idx"`
			impactScope
		}
		if err := sqliteJSONQuery(db, formatEmbeddedSQL("impact_scopes.sql", strings.Join(values, ",")), &rows); err != nil {
			return nil, err
		}
		for i := range rows {
			scopes[rows[i].Index] = &rows[i].impactScope
		}
	}
	return scopes, nil
}

func buildImpact(db string, refs refsJSONResult, limit int) (impactResult, error) {
	s := impactSummary{Name: refs.Query.Name, Definitions: len(refs.Definitions), Ambiguous: len(refs.Definitions) > 1, Truncated: len(refs.Candidates) > limit}
	hits := refs.Candidates[:min(limit, len(refs.Candidates))]
	s.CandidateLines = len(hits)
	result := impactResult{Definitions: []defsCompactJSONRow{}, Files: []impactFile{}}
	for _, d := range refs.Definitions {
		result.Definitions = append(result.Definitions, defsCompactJSONRow{Path: d.Path, Line: d.Line, Kind: d.Kind, Name: d.Name, Signature: d.Signature})
	}
	scopes, err := impactScopes(db, hits)
	if err != nil {
		return result, err
	}
	var seen map[impactScope]bool
	for i, h := range hits {
		if i == 0 || hits[i-1].Path != h.Path {
			test := likelyTestPath(h.Path)
			if test {
				s.LikelyTestFiles++
			}
			result.Files = append(result.Files, impactFile{Path: h.Path, LikelyTest: test})
			seen = make(map[impactScope]bool)
		}
		s.CallSites += h.callSites
		scope := scopes[i]
		if scope != nil && !seen[*scope] {
			seen[*scope] = true
			s.EnclosingSymbols++
		}
		f := &result.Files[len(result.Files)-1]
		f.Hits = append(f.Hits, impactHit{CallSites: h.callSites, Line: h.Line, Text: strings.TrimSpace(h.Text), Scope: scope})
	}
	s.CandidateFiles = len(result.Files)
	result.Summary = s
	return result, nil
}

func likelyTestPath(p string) bool {
	for _, part := range strings.Split(path.Dir(p), "/") {
		switch strings.ToLower(part) {
		case "test", "tests", "spec", "__tests__":
			return true
		}
	}
	base := path.Base(p)
	stem := strings.TrimSuffix(base, path.Ext(base))
	return strings.HasPrefix(stem, "test_") || strings.HasSuffix(stem, "_test") || strings.HasSuffix(stem, "_spec") || strings.HasSuffix(stem, ".test") || strings.HasSuffix(stem, ".spec") || strings.HasSuffix(stem, "Test")
}

func writeImpactText(result impactResult, summary bool) {
	s := result.Summary
	fmt.Printf("%s: %d definitions, %d candidate files (%d likely tests), %d lines, %d enclosing symbols", s.Name, s.Definitions, s.CandidateFiles, s.LikelyTestFiles, s.CandidateLines, s.EnclosingSymbols)
	if s.CallsOnly {
		fmt.Printf(", %d call sites (Ruby/Go/Rust syntax)", s.CallSites)
	}
	if s.IncompleteFiles > 0 {
		fmt.Printf(" [%d incomplete parses]", s.IncompleteFiles)
	}
	if s.Ambiguous {
		fmt.Print(" [ambiguous name]")
	}
	if s.Truncated {
		fmt.Print(" [partial counts: raise --limit]")
	}
	fmt.Println()
	if summary {
		return
	}
	for _, d := range result.Definitions {
		fmt.Printf("def %s:%d %s\n", d.Path, d.Line, d.Signature)
	}
	for _, f := range result.Files {
		fmt.Print(f.Path)
		if f.LikelyTest {
			fmt.Print(" [likely test]")
		}
		fmt.Println()
		for _, h := range f.Hits {
			fmt.Printf("  %d ", h.Line)
			if h.CallSites > 1 {
				fmt.Printf("[%d calls] ", h.CallSites)
			}
			if h.Scope != nil {
				fmt.Printf("[%s@%d] ", h.Scope.Name, h.Scope.Line)
			}
			fmt.Println(h.Text)
		}
	}
}
