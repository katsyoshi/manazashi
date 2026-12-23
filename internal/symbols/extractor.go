package symbols

type reusableExtractor interface {
	extract(path, language string, lines []string) ([]Symbol, bool)
	Close()
}

// Extractor owns reusable parser-backed symbol extractors. It is intended for
// sequential use by a build operation; callers must not use it concurrently.
type Extractor struct {
	extractors map[string]reusableExtractor
}

// NewExtractor returns an extractor that initializes each language's parser on
// first use, since compiling a grammar's queries can cost more than parsing a
// small repository.
func NewExtractor() *Extractor {
	return &Extractor{extractors: map[string]reusableExtractor{}}
}

// forLanguage returns the reusable extractor for language, or nil when the
// language has none or its parser cannot be initialized.
func (extractor *Extractor) forLanguage(language string) reusableExtractor {
	if reusable, ok := extractor.extractors[language]; ok {
		return reusable
	}
	var reusable reusableExtractor
	switch language {
	case "ruby":
		if ruby := NewRubyExtractor(); ruby != nil {
			reusable = ruby
		}
	case "java":
		if java := NewJavaExtractor(); java != nil {
			reusable = java
		}
	case "rust":
		if rust := NewRustExtractor(); rust != nil {
			reusable = rust
		}
	}
	extractor.extractors[language] = reusable
	return reusable
}

// Close releases all parser-backed extractor resources.
func (extractor *Extractor) Close() {
	if extractor == nil {
		return
	}
	for _, reusable := range extractor.extractors {
		if reusable != nil {
			reusable.Close()
		}
	}
}

// ExtractWithExtractor uses reusable parser-backed extraction where available
// and preserves Extract's fallback behavior for all other languages.
func ExtractWithExtractor(extractor *Extractor, path, language string, lines []string) []Symbol {
	if extractor == nil {
		return Extract(path, language, lines)
	}
	if reusable := extractor.forLanguage(language); reusable != nil {
		symbols, ok := reusable.extract(path, language, lines)
		if ok {
			return symbols
		}
	}
	return Extract(path, language, lines)
}
