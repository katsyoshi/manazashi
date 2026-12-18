package manazashi

import "errors"

func loadCallResult(db, name string, kinds []string, language, filter string, limit int) (refsJSONResult, error) {
	result := refsJSONResult{
		Query:       refsQueryJSON{Name: name, CallsOnly: true, Kinds: append([]string{}, kinds...), Language: optionalString(language), Path: optionalString(filter), CaseSensitive: true, Limit: limit},
		Definitions: []defsJSONRow{}, Candidates: []refsCandidateJSON{},
	}
	where := "f.language in ('ruby','go','rust')"
	if language != "" {
		if language != "go" && language != "ruby" && language != "rust" {
			return result, errors.New("--calls supports ruby, go and rust")
		}
		where = "f.language = " + quote(language)
	}
	if filter != "" {
		where += " and f.path like " + quote("%"+filter+"%") + " collate nocase"
	}
	meta, err := loadMeta(db)
	if err != nil {
		return result, err
	}
	if meta["schema_version"] != schemaVersion {
		return result, errors.New("incompatible call index: run mzci rebuild")
	}
	q := quote(name)
	if err := sqliteJSONQuery(db, formatEmbeddedSQL("call_definitions.sql", where, q), &result.Definitions); err != nil {
		return result, err
	}
	if len(kinds) > 0 {
		filtered := result.Definitions[:0]
		for _, d := range result.Definitions {
			if containsString(kinds, d.Kind) {
				filtered = append(filtered, d)
			}
		}
		result.Definitions = filtered
	}
	var rows []struct {
		Language    *string
		Path, Text  string
		Line, Sites int
	}
	if err := sqliteJSONQuery(db, formatEmbeddedSQL("call_sites.sql", where, q, limit), &rows); err != nil {
		return result, err
	}
	for _, h := range rows {
		result.Candidates = append(result.Candidates, refsCandidateJSON{Language: h.Language, Path: h.Path, Line: h.Line, Text: h.Text, callSites: h.Sites})
	}
	var incomplete []struct{ Count int }
	if err := sqliteJSONQuery(db, formatEmbeddedSQL("call_incomplete.sql", where, q), &incomplete); err != nil {
		return result, err
	}
	result.IncompleteFiles = incomplete[0].Count
	return result, nil
}
