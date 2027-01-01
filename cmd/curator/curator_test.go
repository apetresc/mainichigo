package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apetresc/mainichigo/games"
	"github.com/apetresc/mainichigo/internal/feed"
	"github.com/apetresc/mainichigo/internal/goban"
	"github.com/apetresc/mainichigo/internal/theme"
)

// inCopy moves the test to a directory with the reserve and an empty queue.
func inCopy(t *testing.T) {
	t.Helper()
	top, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, "games", "reserve"), os.DirFS(filepath.Join(top, "games", "reserve"))); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(filepath.Join(dir, "site"), os.DirFS(filepath.Join(top, "site"))); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, queueDir), 0o755); err != nil {
		t.Fatal(err)
	}
	about := "title = \"T\"\ndescription = \"D\"\nsite = \"https://example.org/\"\nsource = \"https://example.org/src\"\nstart = \"2026-01-01\"\n"
	if err := os.WriteFile(filepath.Join(dir, "games", "feed.toml"), []byte(about), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
}

func TestAddThenPublish(t *testing.T) {
	inCopy(t)
	if err := os.WriteFile("mine.sgf", []byte("(;SZ[9]PB[Ann]PW[Bo]C[hello];B[ee]C[good](;W[cc])(;W[dd]))"), 0o644); err != nil {
		t.Fatal(err)
	}
	const note = "First \"line\" with a \\ in it.\n\nSecond."
	if err := add([]string{"-day", "2026-03-02", "-title", `A "small" game`, "-note", note, "-style", "kaya",
		"-curve", "linear 09:00-17:00", "-set", "kaya.tilt=10", "-set", "classic.color=#123456", "mine.sgf"}); err != nil {
		t.Fatal(err)
	}
	if err := add([]string{"-day", "2026-03-02", "mine.sgf"}); err == nil || !strings.Contains(err.Error(), "already") {
		t.Errorf("a taken day: %v", err)
	}
	if err := add([]string{"-day", "2026-03-03", "-set", "kaya.tlit=10", "mine.sgf"}); err == nil {
		t.Error("a misspelt setting was accepted")
	}
	c, err := load()
	if err != nil {
		t.Fatal(err)
	}
	g := c.Queue["2026-03-02"]
	if g == nil || g.Title() != `A "small" game` || g.Card.Note != note || g.Card.Styles["kaya"]["tilt"] != 10.0 {
		t.Fatalf("what came back is %+v", g)
	}
	if strings.Contains(g.SGF, "hello") || len(g.Go.Moves) != 2 {
		t.Errorf("the record was not cleaned: %s", g.SGF)
	}

	// Publish on the day before, and read it the way the desktop does.
	now := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	if err := c.writeFeed("feed.xml", c.days(now, 0), now); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("feed.xml")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := feed.Parse(bytes.NewReader(data), c.About.Site)
	if err != nil {
		t.Fatal(err)
	}
	got, err := feed.Pick(entries, now.AddDate(0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	look, errs := theme.Resolve(got.Theme)
	if errs != nil || got.Title != g.Title() || got.Note != note || got.SGF != strings.TrimSpace(g.SGF) ||
		look.Style.Name != "kaya" || look.Values.Num("tilt") != 10 || look.Curve.String() != "linear 09:00-17:00" {
		t.Errorf("the feed says %+v, %v", got, errs)
	}
}

// Wherever a reader is, and however late the daily build runs, the feed has to
// hold the game for their date.
func TestFeedCoversEveryone(t *testing.T) {
	inCopy(t)
	c, err := load()
	if err != nil {
		t.Fatal(err)
	}
	built := time.Date(2026, 3, 1, 6, 0, 0, 0, time.UTC)
	have := map[string]bool{}
	for _, d := range c.days(built, 0) {
		have[d.Day] = true
	}
	for late := time.Duration(0); late <= 34*time.Hour; late += time.Hour {
		for _, zone := range []int{-12, 0, 14} {
			day := built.Add(late).In(time.FixedZone("", zone*3600)).Format(feed.DayFormat)
			if !have[day] {
				t.Errorf("%v after the build, at UTC%+d, there is no game for %s", late, zone, day)
			}
		}
	}
}

// A game nobody picked must not get into the feed before its day. Anyone who
// read it there would stick with it, and miss a game that is picked late.
func TestLatePickStillCounts(t *testing.T) {
	inCopy(t)
	now := time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)
	published := func() map[string]string {
		t.Helper()
		c, err := load()
		if err != nil {
			t.Fatal(err)
		}
		if err := c.writeFeed("feed.xml", c.days(now, 0), now); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile("feed.xml")
		if err != nil {
			t.Fatal(err)
		}
		entries, err := feed.Parse(bytes.NewReader(data), c.About.Site)
		if err != nil {
			t.Fatal(err)
		}
		titles := map[string]string{}
		for _, e := range entries {
			titles[e.Day] = e.Title
		}
		return titles
	}

	before := published()
	if before["2026-03-01"] == "" || before["2026-03-02"] != "" || before["2026-03-03"] != "" {
		t.Errorf("with nothing picked, the feed has %v", before)
	}
	if err := os.WriteFile("late.sgf", []byte("(;SZ[9];B[ee])"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := add([]string{"-day", "2026-03-02", "-title", "Late", "late.sgf"}); err != nil {
		t.Fatal(err)
	}
	if after := published(); after["2026-03-02"] != "Late" || after["2026-03-03"] != "" {
		t.Errorf("with one day picked, the feed has %v", after)
	}
}

func TestDeadline(t *testing.T) {
	day := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	for hours, want := range map[int]string{-15: "10:00 UTC on Saturday 26 December,", -13: "will switch", 1: "will keep"} {
		if got := deadline(day, day.Add(time.Duration(hours)*time.Hour)); !strings.Contains(got, want) {
			t.Errorf("%d hours from midnight: %q", hours, got)
		}
	}
}

func TestMistakesAreNamed(t *testing.T) {
	inCopy(t)
	for name, text := range map[string]string{
		"christmas.sgf": "(;B[aa])", "2026-12-25.toml": `title = "no game"`, "2026-12-26.sgf": "not a game",
	} {
		path := filepath.Join(queueDir, name)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := load(); err == nil || !strings.Contains(err.Error(), strings.TrimSuffix(name, filepath.Ext(name))) {
			t.Errorf("%s: %v", name, err)
		}
		os.Remove(path)
	}
}

func TestPages(t *testing.T) {
	inCopy(t)
	c, err := load()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 3, 1, 6, 0, 0, 0, time.UTC)
	for _, name := range []string{"mainichigo.wasm", "wasm_exec.js"} {
		if err := os.WriteFile(name, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.writePages(".", c.days(now, 0), now); err != nil {
		t.Fatal(err)
	}
	page, _ := os.ReadFile("index.html")
	for _, want := range []string{"https://example.org/feed.xml", "https://example.org/src/releases", current(c.days(now, 0), now).Players} {
		if !bytes.Contains(page, []byte(want)) {
			t.Errorf("the page does not mention %s", want)
		}
	}
}

func TestRepeats(t *testing.T) {
	inCopy(t)
	c, err := load()
	if err != nil {
		t.Fatal(err)
	}
	// Another copy of a reserve game, under other names and cut short.
	old := c.Reserve[0]
	cut := *old.Go
	cut.Info.Black, cut.Moves = "Somebody", cut.Moves[:100]
	if err := os.WriteFile("again.sgf", []byte(cut.SGF()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := add([]string{"-day", "2026-03-02", "again.sgf"}); err == nil || !strings.Contains(err.Error(), old.Name) {
		t.Errorf("a game from the reserve: %v", err)
	}
	if err := add([]string{"-day", "2026-03-02", "-repeat", "again.sgf"}); err != nil {
		t.Errorf("a repeat on purpose: %v", err)
	}

	if err := os.WriteFile("new.sgf", []byte("(;SZ[9];B[ee];W[cc])"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := add([]string{"-day", "2026-03-03", "new.sgf"}); err != nil {
		t.Fatal(err)
	}
	if err := add([]string{"-day", "2026-03-04", "new.sgf"}); err == nil || !strings.Contains(err.Error(), "2026-03-03") {
		t.Errorf("a game from the queue: %v", err)
	}
	if err := add([]string{"-day", "2026-03-03", "-replace", "-title", "Better", "new.sgf"}); err != nil {
		t.Errorf("a new card for the same day: %v", err)
	}

	// The check sees the same, also in files that were written by hand.
	before := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	review := func(after time.Time) string {
		t.Helper()
		c, err := load()
		if err != nil {
			t.Fatal(err)
		}
		if err, _ := c.review(after); err != nil {
			return err.Error()
		}
		return ""
	}
	if got := review(before); got != "" {
		t.Errorf("a repeat on purpose: %s", got)
	}
	if err := os.WriteFile(filepath.Join(queueDir, "2026-03-04.sgf"), []byte("(;SZ[9]KM[7];B[ee];W[cc])"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := review(before); !strings.Contains(got, "2026-03-04: this game is already queued for 2026-03-03") {
		t.Errorf("a repeat by hand: %q", got)
	}
	if got := review(before.AddDate(0, 0, 3)); got != "" {
		t.Errorf("a repeat that has been shown still counts: %s", got)
	}
}

func TestBroken(t *testing.T) {
	inCopy(t)
	for text, want := range map[string]bool{
		"(;SZ[9]RE[B+R];B[ee];W[ee])":             true,
		"(;SZ[9]RE[B+R]AW[aa]AB[ab];B[ba];W[aa])": false, // taking a stone frees its point
	} {
		if err := os.WriteFile(filepath.Join(queueDir, "2026-03-02.sgf"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		c, err := load()
		if err != nil {
			t.Fatal(err)
		}
		if err, _ := c.review(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)); (err != nil) != want {
			t.Errorf("%s: %v", text, err)
		}
		if err := os.WriteFile("game.sgf", []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := add([]string{"-day", "2026-03-02", "-replace", "game.sgf"}); (err != nil) != want {
			t.Errorf("adding %s: %v", text, err)
		}
	}
}

func TestDoubts(t *testing.T) {
	good := games.Card{Title: "T", Note: "N"}
	for _, c := range []struct {
		sgf  string
		card games.Card
		want string
	}{
		{"(;SZ[9]RE[B+R];B[ee];W[cc])", good, ""},
		{"(;SZ[9]RE[?];B[ee];W[cc])", good, "no result"},
		{"(;SZ[9]RE[B+R];B[ee])", games.Card{Title: "T"}, "no note"},
	} {
		g, err := goban.Load(c.sgf)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(doubts(g, c.card), " "); !strings.Contains(got, c.want) || (c.want == "") != (got == "") {
			t.Errorf("%s: %q, want %q", c.sgf, got, c.want)
		}
	}
}
