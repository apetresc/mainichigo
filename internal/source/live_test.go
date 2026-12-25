package source

import (
	"os"
	"testing"
	"time"

	"github.com/apetresc/mainichigo/internal/goban"
)

// TestLiveOGS talks to online-go.com itself. Run it with MAINICHIGO_LIVE=1 to
// find out whether their API has changed.
func TestLiveOGS(t *testing.T) {
	if os.Getenv("MAINICHIGO_LIVE") == "" {
		t.Skip("set MAINICHIGO_LIVE=1 to use the network")
	}
	p, err := ogsSource{ogsAPI, "anoek"}.Fetch(t.Context(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	g, err := goban.Load(p.SGF)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: %s, %d moves", p.From, g.Info.Title(), len(g.Moves))
}
