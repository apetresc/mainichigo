package source

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apetresc/mainichigo/games"
	"github.com/apetresc/mainichigo/internal/config"
)

const aGame = "(;PB[A]PW[B];B[aa];W[bb])"

var today = time.Date(2026, 12, 25, 9, 0, 0, 0, time.Local)

func daily(t *testing.T, sources ...config.Source) *Daily {
	return &Daily{Sources: sources, CacheDir: t.TempDir(), Log: t.Logf}
}

func feedFor(day, sgf string) string {
	return `<rss xmlns:go="https://apetresc.github.io/mainichigo/ns/1"><channel><item><title>T</title><go:day>` + day +
		`</go:day><go:sgf>` + sgf + `</go:sgf><go:look style="ink"/></item></channel></rss>`
}

func TestFallsThroughAndRecovers(t *testing.T) {
	up := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up {
			http.Error(w, "no", http.StatusBadGateway)
			return
		}
		fmt.Fprint(w, feedFor("2026-12-25", aGame))
	}))
	defer srv.Close()
	d := daily(t, config.Source{Type: "feed", URL: srv.URL}, config.Source{Type: "file", Path: "/does/not/exist.sgf"})

	first := d.Get(t.Context(), today)
	if !first.Provisional || first.From != "the built-in collection" || first.Theme.Style == "" {
		t.Fatalf("with everything down we should get a built-in game, got %+v", first)
	}
	up = true
	second := d.Get(t.Context(), today)
	if second.Provisional || second.Title != "T" || second.Theme.Style != "ink" {
		t.Fatalf("once the feed is back its game should replace the stand-in, got %+v", second)
	}
	up = false
	if third := d.Get(t.Context(), today); third.SGF != aGame || third.Provisional {
		t.Errorf("the day's game should then stay put, got %+v", third)
	}
}

func TestTomorrowsGameSurvivesBeingOffline(t *testing.T) {
	up := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up {
			http.Error(w, "no", http.StatusBadGateway)
			return
		}
		items := strings.TrimSuffix(feedFor("2026-12-26", "(;PB[Tomorrow];B[cc])"), "</channel></rss>")
		_, rest, _ := strings.Cut(feedFor("2026-12-25", aGame), "<channel>")
		fmt.Fprint(w, items+rest)
	}))
	defer srv.Close()
	d := daily(t, config.Source{Type: "feed", URL: srv.URL})
	d.Get(t.Context(), today)
	up = false
	if got := d.Get(t.Context(), today.AddDate(0, 0, 1)); !strings.Contains(got.SGF, "Tomorrow") {
		t.Errorf("should have used the saved feed, got %+v", got)
	}
}

func TestDirShowsEverythingOnce(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	for i := range 7 {
		os.WriteFile(filepath.Join(dir, "sub", fmt.Sprintf("%d.SGF", i)), []byte(aGame), 0o644)
	}
	s, err := New(config.Source{Type: "dir", Path: dir}, "")
	if err != nil {
		t.Fatal(err)
	}
	day := today
	for day.Unix()/86400%7 != 0 {
		day = day.AddDate(0, 0, 1)
	}
	seen := map[string]bool{}
	for i := range 7 {
		p, err := s.Fetch(t.Context(), day.AddDate(0, 0, i))
		if err != nil {
			t.Fatal(err)
		}
		seen[p.From] = true
	}
	if len(seen) != 7 {
		t.Errorf("a week showed %d of 7 games", len(seen))
	}
}

func TestDirStepsOverBrokenFiles(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "good.sgf"), []byte(aGame), 0o644)
	for i := range 5 {
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("bad%d.sgf", i)), []byte("nope"), 0o644)
	}
	s := dirSource{dir}
	for i := range 6 {
		if _, err := s.Fetch(t.Context(), today.AddDate(0, 0, i)); err != nil {
			t.Error(err)
		}
	}
}

func TestOGS(t *testing.T) {
	long := "(;PB[A]PW[B]" + strings.Repeat(";B[];W[]", 10) + ")"
	mux := http.NewServeMux()
	mux.HandleFunc("/players/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("username") == "me & you" {
			fmt.Fprint(w, `{"results":[{"id":7,"username":"me & you"}]}`)
		} else {
			fmt.Fprint(w, `{"results":[]}`)
		}
	})
	mux.HandleFunc("/players/7/games/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"results":[{"id":1,"annulled":true},{"id":2},{"id":3}]}`)
	})
	mux.HandleFunc("/games/2/sgf", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, aGame) })
	mux.HandleFunc("/games/3/sgf", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, long) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	p, err := ogsSource{srv.URL, "me & you"}.Fetch(t.Context(), today)
	if err != nil || p.SGF != long {
		t.Errorf("got %+v %v", p, err)
	}
	if _, err := (ogsSource{srv.URL, "nobody"}).Fetch(t.Context(), today); err == nil {
		t.Error("an unknown player should be an error")
	}
}

func TestBuiltinAgreesWithTheFeedsReserve(t *testing.T) {
	p, err := builtin{}.Fetch(context.Background(), today)
	if err != nil {
		t.Fatal(err)
	}
	if want := games.ForDay(games.Builtin(), today); p.SGF != want.SGF {
		t.Error("offline copies would show a different game from the feed")
	}
}

func TestCommandAndFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "g.sgf")
	os.WriteFile(path, []byte(aGame), 0o644)
	for _, c := range []config.Source{{Type: "file", Path: path}, {Type: "command", Command: "cat '" + path + "'"}} {
		if got := daily(t, c).Get(t.Context(), today); got.SGF != aGame || got.Title != "A vs B" || got.Provisional {
			t.Errorf("%s: got %+v", c.Type, got)
		}
	}
}

func TestRefusesOtherSchemes(t *testing.T) {
	if _, err := get(t.Context(), "file:///etc/passwd"); err == nil {
		t.Error("a feed must not be able to make us read local files")
	}
}
