package symbols

import (
	"slices"
	"strings"
	"testing"
)

func indexFacts(t *testing.T, lang, src string) Facts {
	t.Helper()
	_, f := ExtractIndex(nil, "test", lang, strings.Split(src, "\n"))
	return f
}

func TestRubyCallSyntax(t *testing.T) {
	f := indexFacts(t, "ruby", "def run\n save! if ok?\n save\n obj.save\n :save!\nend")
	if f.Incomplete || len(f.Calls) != 3 {
		t.Fatal(f)
	}
	for name, line := range map[string]int{"save!": 2, "ok?": 2, "save": 4} {
		found := false
		for _, c := range f.Calls {
			if c.Name == name && c.Line == line {
				found = true
			}
		}
		if !found {
			t.Fatal(name, f)
		}
	}
	if !indexFacts(t, "ruby", "def broken(\n").Incomplete {
		t.Fatal("expected incomplete parse")
	}
}

func TestGoCallSyntax(t *testing.T) {
	f := indexFacts(t, "go", "package a\nfunc f(){ pkg.Do[T](); Do[int,string](); _ = a.Do }")
	if f.Incomplete || len(f.Calls) != 2 || f.Calls[0].Receiver != "pkg" || f.Calls[1].Name != "Do" {
		t.Fatal(f)
	}
}

func TestRustSites(t *testing.T) {
	src := `#[derive(Debug, serde::Serialize)]
struct Item;
impl api::Work for Item {
 fn run(&self) {
    self.write::<u8>();
    util::write();
    trace!(write());
    log::trace!("ready");
 }
}`
	f := indexFacts(t, "rust", src)
	if f.Incomplete || len(f.Relations) != 1 || f.Relations[0] != (Relation{3, 6, "Item", "implements", "api::Work"}) {
		t.Fatal(f)
	}
	want := []Call{{1, 10, "Debug", "", "derive"}, {1, 24, "Serialize", "", "derive"}, {5, 10, "write", "self", "call"}, {6, 11, "write", "util", "call"}, {7, 5, "trace", "", "macro"}, {8, 10, "trace", "log", "macro"}}
	if !slices.Equal(f.Calls, want) {
		t.Fatalf("calls: %+v", f.Calls)
	}
}

func TestRubyRelations(t *testing.T) {
	f := indexFacts(t, "ruby", `class User < App::Record
 include A, B::C
 self.extend D
 prepend E
 other.include F
 def run
   include G
 end
end`)
	want := []Relation{{1, 14, "User", "inherits", "App::Record"}, {2, 10, "User", "includes", "A"}, {2, 13, "User", "includes", "B::C"}, {3, 14, "User", "extends", "D"}, {4, 10, "User", "prepends", "E"}}
	if f.Incomplete || !slices.Equal(f.Relations, want) {
		t.Fatalf("relations: %+v", f)
	}
}

func TestGoNestedIndexedCalls(t *testing.T) {
	f := indexFacts(t, "go", `package p
func run(handlers [][]func(), obj struct{handlers [][]func()}) {
 handlers[0][0]()
 (obj.handlers[0])[0]()
 _ = handlers[0][0]
}`)
	want := []Call{{3, 2, "handlers", "", "call"}, {4, 7, "handlers", "obj", "call"}}
	if f.Incomplete || !slices.Equal(f.Calls, want) {
		t.Fatalf("got %+v, want %+v", f, want)
	}
}
