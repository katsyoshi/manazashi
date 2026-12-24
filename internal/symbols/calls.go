package symbols

import (
	"go/ast"
	"go/token"

	ts "github.com/tree-sitter/go-tree-sitter"
)

type Call struct {
	Line, Column         int
	Name, Receiver, Kind string
}

type Relation struct {
	Line, Column         int
	Source, Kind, Target string
}

type Facts struct {
	Calls      []Call
	Relations  []Relation
	Incomplete bool
}

// ExtractIndex uses the same syntax tree for definitions and call sites.
func ExtractIndex(e *Extractor, path, lang string, lines []string) ([]Symbol, Facts) {
	var facts Facts
	var out []Symbol
	var ok bool
	switch lang {
	case "go":
		out, ok = extractGo(path, lang, lines, &facts)
	case "ruby", "rust":
		if e == nil {
			e = NewExtractor()
			defer e.Close()
		}
		switch parser := e.forLanguage(lang).(type) {
		case *RubyExtractor:
			out, ok = parser.extractIndex(path, lang, lines, &facts)
		case *RustExtractor:
			out, ok = parser.extractIndex(path, lang, lines, &facts)
		}
	default:
		return ExtractWithExtractor(e, path, lang, lines), facts
	}
	if !ok {
		facts.Incomplete = true
		out, _ = regexSymbolExtractor{}.extract(path, lang, lines)
	}
	return out, facts
}

// goCallBase strips parentheses, type arguments and nested indexes from a callee.
func goCallBase(expr ast.Expr) ast.Expr {
	for {
		switch x := ast.Unparen(expr).(type) {
		case *ast.IndexExpr:
			expr = x.X
		case *ast.IndexListExpr:
			expr = x.X
		default:
			return x
		}
	}
}

func (f *Facts) goCalls(file *ast.File, fs *token.FileSet, source string) {
	ast.Inspect(file, func(n ast.Node) bool {
		c, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		var id *ast.Ident
		var receiver string
		switch x := goCallBase(c.Fun).(type) {
		case *ast.Ident:
			id = x
		case *ast.SelectorExpr:
			id = x.Sel
			start, end := physicalPosition(fs, x.X.Pos()).Offset, physicalPosition(fs, x.X.End()).Offset
			if start >= 0 && end >= start && end <= len(source) && end-start <= 256 {
				receiver = source[start:end]
			}
		default:
			return true
		}
		p := physicalPosition(fs, id.Pos())
		if p.Line > 0 && id.Name != "" {
			f.Calls = append(f.Calls, Call{p.Line, p.Column, id.Name, receiver, "call"})
		}
		return true
	})
}

func nodeText(n *ts.Node, src []byte) string {
	if n == nil {
		return ""
	}
	return n.Utf8Text(src)
}

func (f *Facts) call(name, receiver *ts.Node, kind string, src []byte) {
	if name == nil || name.IsMissing() || name.EndByte() == name.StartByte() {
		return
	}
	if receiver != nil && receiver.EndByte()-receiver.StartByte() > 256 {
		receiver = nil
	}
	p := name.StartPosition()
	f.Calls = append(f.Calls, Call{int(p.Row) + 1, int(p.Column) + 1, name.Utf8Text(src), nodeText(receiver, src), kind})
}

func (f *Facts) relation(owner, kind string, target *ts.Node, src []byte) {
	if owner == "" || target == nil || target.IsMissing() {
		return
	}
	p := target.StartPosition()
	f.Relations = append(f.Relations, Relation{int(p.Row) + 1, int(p.Column) + 1, owner, kind, target.Utf8Text(src)})
}

func (f *Facts) rubyNode(n *ts.Node, owner string, src []byte) {
	switch n.Kind() {
	case "class", "module":
		owner = nodeText(n.ChildByFieldName("name"), src)
		if parent := n.ChildByFieldName("superclass"); parent != nil {
			target := parent.NamedChild(0)
			if _, ok := rubyConstantPath(target, src); ok {
				f.relation(owner, "inherits", target, src)
			}
		}
	case "method", "singleton_method", "singleton_class", "block", "do_block", "lambda":
		owner = ""
	case "call":
		name, receiver := n.ChildByFieldName("method"), n.ChildByFieldName("receiver")
		f.call(name, receiver, "call", src)
		if owner != "" && (receiver == nil || receiver.Kind() == "self") {
			op := nodeText(name, src)
			args := n.ChildByFieldName("arguments")
			if args != nil && (op == "include" || op == "prepend" || op == "extend") {
				for i := uint(0); i < args.NamedChildCount(); i++ {
					target := args.NamedChild(i)
					if _, ok := rubyConstantPath(target, src); ok {
						f.relation(owner, op+"s", target, src)
					}
				}
			}
		}
	}
	for i, count := uint(0), n.NamedChildCount(); i < count; i++ {
		f.rubyNode(n.NamedChild(i), owner, src)
	}
}

func (f *Facts) rustNode(n *ts.Node, src []byte) {
	var name, receiver *ts.Node
	kind := "call"
	switch n.Kind() {
	case "attribute":
		if nodeText(n.NamedChild(0), src) == "derive" {
			f.rustDerives(n.ChildByFieldName("arguments"), src)
		}
		return
	case "impl_item":
		for i := uint(0); i < n.ChildCount(); i++ {
			if n.Child(i).Kind() == "!" {
				return
			} // Negative impls do not implement the trait.
		}
		f.relation(nodeText(n.ChildByFieldName("type"), src), "implements", n.ChildByFieldName("trait"), src)
		return
	case "macro_invocation":
		name = n.ChildByFieldName("macro")
		kind = "macro"
	case "call_expression":
		name = n.ChildByFieldName("function")
	default:
		return
	}
	if name != nil && name.Kind() == "generic_function" {
		name = name.ChildByFieldName("function")
	}
	if name == nil {
		return
	}
	switch name.Kind() {
	case "scoped_identifier":
		receiver = name.ChildByFieldName("path")
		name = name.ChildByFieldName("name")
	case "field_expression":
		receiver = name.ChildByFieldName("value")
		name = name.ChildByFieldName("field")
	case "identifier":
	default:
		return
	}
	f.call(name, receiver, kind, src)
}

// Tree-sitter represents derive arguments as a token tree. Keep the final
// identifier of each path, without trying to expand the macro.
func (f *Facts) rustDerives(args *ts.Node, src []byte) {
	if args == nil {
		return
	}
	var name *ts.Node
	for i := uint(0); i < args.ChildCount(); i++ {
		child := args.Child(i)
		switch child.Kind() {
		case "identifier":
			name = child
		case ",", ")":
			f.call(name, nil, "derive", src)
			name = nil
		}
	}
}
