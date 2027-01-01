package goban

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func load(t *testing.T, s string) *Game {
	t.Helper()
	g, err := Load(s)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func board(p *Position) string {
	var b strings.Builder
	for i, c := range p.Points {
		if i > 0 && i%p.Size == 0 {
			b.WriteByte('/')
		}
		b.WriteByte("O.#"[c+1])
	}
	return b.String()
}

func TestReplay(t *testing.T) {
	for _, tc := range []struct{ name, sgf, want string }{
		{"capture in the corner", "(;SZ[3];B[ba];W[aa];B[ab])", ".#./#../..."},
		{"capture beats suicide", "(;SZ[3]AW[ba][ab]AB[ca][bb][ac];B[aa])", "#.#/.#./#.."},
		{"group capture", "(;SZ[3]AW[aa][ba]AB[ab][bb];B[ca])", "..#/##./..."},
		{"suicide removes own stones", "(;SZ[3]AB[ba][ab];W[aa])", ".#./#../..."},
		{"handicap then same colour twice", "(;SZ[3]HA[2]AB[aa][cc];W[bb];W[ca])", "#.O/.O./..#"},
		{"setup mid-game", "(;SZ[3];B[aa];AE[aa]AW[bb];W[cc])", ".../.O./..O"},
		{"passes", "(;SZ[3];B[aa];W[];B[tt];W[bb])", "#../.O./..."},
	} {
		g := load(t, tc.sgf)
		if got := board(g.At(len(g.Moves))); got != tc.want {
			t.Errorf("%s: got %s want %s", tc.name, got, tc.want)
		}
	}
}

func TestLast(t *testing.T) {
	g := load(t, "(;SZ[3];B[aa];W[];B[cc])")
	if p := g.At(0); p.HasLast {
		t.Error("the empty board has no last move")
	}
	if p := g.At(2); !p.HasLast || p.Last != [2]int{0, 0} {
		t.Errorf("a pass should leave the marker on the previous stone, got %v", p)
	}
	if p := g.At(99); p.Number != 3 || p.Last != [2]int{2, 2} {
		t.Errorf("At should clamp, got %+v", p)
	}
}

func TestRejects(t *testing.T) {
	for _, s := range []string{"(;SZ[19:13];B[aa])", "(;SZ[99];B[aa])", "(;GM[2];B[aa])", "(;C[no moves])", "(;SZ[x];B[aa])"} {
		if _, err := Load(s); err == nil {
			t.Errorf("Load(%q) should fail", s)
		}
	}
}

// TestCorpus replays every SGF under $SGF_CORPUS to the end and checks that no
// group is ever left without liberties. It is skipped unless a corpus is given.
func TestCorpus(t *testing.T) {
	dir := os.Getenv("SGF_CORPUS")
	if dir == "" {
		t.Skip("set SGF_CORPUS to a directory of SGF files")
	}
	paths := make(chan string, 256)
	var wg sync.WaitGroup
	var mu sync.Mutex
	files, moves, rejected := 0, 0, map[string][]string{}
	for range max(1, runtime.NumCPU()/2) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for path := range paths {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Error(err)
					continue
				}
				g, err := Load(string(data))
				mu.Lock()
				files++
				if err != nil {
					rejected[err.Error()] = append(rejected[err.Error()], path)
					mu.Unlock()
					continue
				}
				moves += len(g.Moves)
				mu.Unlock()
				p := g.At(len(g.Moves))
				for i, c := range p.Points {
					if c != Empty && p.removeIfDead(i%p.Size, i/p.Size) {
						t.Errorf("%s: dead group left at %d,%d", path, i%p.Size, i/p.Size)
						break
					}
				}
			}
		}()
	}
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".sgf") {
			paths <- path
		}
		return err
	})
	close(paths)
	wg.Wait()
	t.Logf("%d files, %d moves", files, moves)
	for why, which := range rejected {
		t.Logf("rejected %d: %s (e.g. %s)", len(which), why, which[0])
	}
}

func TestWriteRoundTrip(t *testing.T) {
	for _, s := range []string{
		"(;SZ[9]PB[A \\] B\\\\]RU[Japanese]KM[0.5]HA[2]AB[cc][gg];W[ee]C[gone];B[](;W[aa])(;W[bb]))",
		"(;SZ[3];B[aa];AE[aa]AW[bb];W[cc])",
	} {
		a := load(t, s)
		b := load(t, a.SGF())
		if a.Info != b.Info || len(a.Moves) != len(b.Moves) {
			t.Errorf("%s became %s", s, a.SGF())
		}
		for _, fact := range []string{"RU[Japanese]", "KM[0.5]", "HA[2]"} {
			if strings.Contains(s, fact) && !strings.Contains(a.SGF(), fact) {
				t.Errorf("%s was lost from %s", fact, a.SGF())
			}
		}
		for n := range len(a.Moves) + 1 {
			if x, y := board(a.At(n)), board(b.At(n)); x != y {
				t.Errorf("%s: move %d: %s became %s", s, n, x, y)
			}
		}
		if strings.Contains(a.SGF(), "gone") {
			t.Error("comments should be dropped")
		}
	}
}
