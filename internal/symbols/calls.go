package symbols

import (
	"go/ast"
	"go/parser"
	"go/token"

	treesitter "github.com/tree-sitter/go-tree-sitter"
	treesitterruby "github.com/tree-sitter/tree-sitter-ruby/bindings/go"
)

// RubyCalls reuses a parser and a call-only query across indexed files.
type RubyCalls struct {
	parser *treesitter.Parser
	query  *treesitter.Query
}

func NewRubyCalls() (*RubyCalls, error) {
	lang := treesitter.NewLanguage(treesitterruby.Language())
	p := treesitter.NewParser()
	if err := p.SetLanguage(lang); err != nil {
		p.Close()
		return nil, err
	}
	q, err := treesitter.NewQuery(lang, "(call method: (_) @method)")
	if err != nil {
		p.Close()
		return nil, err
	}
	return &RubyCalls{p, q}, nil
}

func (r *RubyCalls) Close() { r.query.Close(); r.parser.Close() }

// Lines counts explicit method sites by physical line, including multiple
// calls in one expression. Bare identifiers can denote local variables.
func (r *RubyCalls) Lines(source []byte, name string) (map[int]int, bool) {
	tree := r.parser.Parse(source, nil)
	if tree == nil {
		return nil, false
	}
	defer tree.Close()
	cursor := treesitter.NewQueryCursor()
	defer cursor.Close()
	root := tree.RootNode()
	matches := cursor.Matches(r.query, root, source)
	counts := map[int]int{}
	for m := matches.Next(); m != nil; m = matches.Next() {
		n := m.Captures[0].Node
		if n.Utf8Text(source) == name {
			counts[int(n.StartPosition().Row)+1]++
		}
	}
	return counts, !root.HasError()
}

func GoCallLines(source, name string) (map[int]int, bool) {
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, "", source, parser.SkipObjectResolution)
	if file == nil {
		return nil, false
	}
	counts := map[int]int{}
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		id := callName(call.Fun)
		if id != nil && id.Name == name {
			counts[physicalPosition(fs, id.Pos()).Line]++
		}
		return true
	})
	return counts, err == nil
}

func callName(expr ast.Expr) *ast.Ident {
	switch e := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return e
	case *ast.SelectorExpr:
		return e.Sel
	case *ast.IndexExpr:
		return callName(e.X)
	case *ast.IndexListExpr:
		return callName(e.X)
	}
	return nil
}
