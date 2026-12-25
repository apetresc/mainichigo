package sgf

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	root, err := Parse("junk (;GM[1]SZ[19]PB[Black \\] Bracket]GC[soft\\\nbreak];B[pd](;W[dp];B[aa])(;W[qq]))")
	if err != nil {
		t.Fatal(err)
	}
	if got := root.Get("PB"); got != "Black ] Bracket" {
		t.Errorf("PB = %q", got)
	}
	if got := root.Get("GC"); got != "softbreak" {
		t.Errorf("GC = %q", got)
	}
	var line []string
	for _, n := range root.MainLine()[1:] {
		line = append(line, n.Get("B")+n.Get("W"))
	}
	if want := []string{"pd", "dp", "aa"}; !reflect.DeepEqual(line, want) {
		t.Errorf("main line = %v, want %v", line, want)
	}
	if n := len(root.Children[0].Children); n != 2 {
		t.Errorf("variations = %d, want 2", n)
	}
}

func TestParseLenient(t *testing.T) {
	for _, s := range []string{
		"(;B[aa];W[bb]",               // never closed
		"\ufeff(;GaMe[1]Black[aa])",   // FF[3] long names, BOM
		"( ; GM [1] AB [aa] [bb] ; )", // stray whitespace
		"(;C[unterminated",            //
	} {
		if _, err := Parse(s); err != nil {
			t.Errorf("Parse(%q): %v", s, err)
		}
	}
	for _, s := range []string{"", "()", "(", "<html>nope</html>", "(a(b(c"} {
		if _, err := Parse(s); err == nil {
			t.Errorf("Parse(%q) should fail", s)
		}
	}
}

func TestPoints(t *testing.T) {
	got := Points([]string{"aa", "cb:bc", "zz9"})
	want := [][2]int{{0, 0}, {1, 1}, {2, 1}, {1, 2}, {2, 2}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v want %v", got, want)
	}
}

func FuzzParse(f *testing.F) {
	f.Add("(;GM[1]SZ[19];B[pd](;W[dp])(;W[qq]))")
	f.Add("(;C[a\\]b\\")
	f.Fuzz(func(t *testing.T, s string) {
		if root, err := Parse(s); err == nil {
			root.MainLine()
			root.Info()
		}
	})
}

func TestOutcome(t *testing.T) {
	for in, want := range map[string]string{
		"B+R": "Black won by resignation", "W+Resign": "White won by resignation", "w+2.50": "White won by 2.5 points",
		"B+1": "Black won by 1 point", "B+0.5": "Black won by 0.5 points", "W+T": "White won on time", "B+": "Black won",
		"0": "A draw", "Jigo": "A draw", "Void": "No result", "?": "", "": "",
		"Black wins": "Black wins", "B+lots": "B+lots",
	} {
		if got := (Info{Result: in}).Outcome(); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
