package manazashi

import "errors"

func loadCallResult(db, name, language, filter string, limit int) (refsJSONResult, error) {
	result := refsJSONResult{Query: refsQueryJSON{Name: name}}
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
	var rows []struct {
		Path, Text  string
		Line, Sites int
	}
	if err := sqliteJSONQuery(db, formatEmbeddedSQL("call_sites.sql", where, q, limit), &rows); err != nil {
		return result, err
	}
	for _, h := range rows {
		result.Candidates = append(result.Candidates, refsCandidateJSON{Path: h.Path, Line: h.Line, Text: h.Text, callSites: h.Sites})
	}
	var incomplete []struct{ Count int }
	if err := sqliteJSONQuery(db, formatEmbeddedSQL("call_incomplete.sql", where, q), &incomplete); err != nil {
		return result, err
	}
	result.incompleteFiles = incomplete[0].Count
	return result, nil
}
