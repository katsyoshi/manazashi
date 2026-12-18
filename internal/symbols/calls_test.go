package symbols

import "testing"

func TestRubyCallSyntax(t *testing.T) {
	r, err := NewRubyCalls()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	src := []byte("def run\n save! if ok?\n save\n obj.save\n :save!\nend")
	for name, line := range map[string]int{"save!": 2, "ok?": 2, "save": 4} {
		counts, ok := r.Lines(src, name)
		if !ok || len(counts) != 1 || counts[line] != 1 {
			t.Errorf("%s: %v, complete=%v", name, counts, ok)
		}
	}
	if _, ok := r.Lines([]byte("def broken(\n"), "run"); ok {
		t.Fatal("expected incomplete parse")
	}
}

func TestGoCallSyntax(t *testing.T) {
	counts, ok := GoCallLines("package a\nfunc f(){ pkg.Do[T](); Do[int,string](); _ = a.Do }", "Do")
	if !ok || counts[2] != 2 {
		t.Fatal(counts, ok)
	}
}
