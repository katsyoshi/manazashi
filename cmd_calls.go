package manazashi

import (
	"errors"
	"strings"

	"github.com/katsyoshi/manazashi/internal/symbols"
)

func loadCallResult(db, name, language, filter string, limit int) (refsJSONResult, error) {
	result := refsJSONResult{Query: refsQueryJSON{Name: name}}
	where := "f.language in ('ruby','go')"
	if language != "" {
		if language != "go" && language != "ruby" {
			return result, errors.New("--calls supports ruby and go")
		}
		where = "f.language = " + quote(language)
	}
	if filter != "" {
		where += " and f.path like " + quote("%"+filter+"%") + " collate nocase"
	}
	q := quote(name)
	if err := sqliteJSONQuery(db, formatEmbeddedSQL("call_definitions.sql", where, q), &result.Definitions); err != nil {
		return result, err
	}
	var ruby *symbols.RubyCalls
	const batch = 16
	after := ""
	for {
		var files []struct{ Path, Language, Source string }
		sql := formatEmbeddedSQL("call_sources.sql", where, quote(after), q, batch)
		if err := sqliteJSONQuery(db, sql, &files); err != nil {
			return result, err
		}
		for _, f := range files {
			after = f.Path
			var counts map[int]int
			var complete bool
			if f.Language == "ruby" {
				if ruby == nil {
					var err error
					ruby, err = symbols.NewRubyCalls()
					if err != nil {
						return result, err
					}
					defer ruby.Close()
				}
				counts, complete = ruby.Lines([]byte(f.Source), name)
			} else {
				counts, complete = symbols.GoCallLines(f.Source, name)
			}
			if !complete {
				result.incompleteFiles++
			}
			for i, text := range strings.Split(f.Source, "\n") {
				if count := counts[i+1]; count > 0 {
					result.Candidates = append(result.Candidates, refsCandidateJSON{Path: f.Path, Line: i + 1, Text: text, callSites: count})
					if len(result.Candidates) == limit {
						return result, nil
					}
				}
			}
		}
		if len(files) < batch {
			return result, nil
		}
	}
}
