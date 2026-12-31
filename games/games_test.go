package games

import (
	"os"
	"testing"
	"time"

	"github.com/apetresc/mainichigo/internal/render"
)

func TestReserve(t *testing.T) {
	list := Builtin()
	if len(list) < 12 {
		t.Fatalf("only %d games in reserve", len(list))
	}
	for _, g := range list {
		if g.Card.Title == "" || g.Card.Note == "" || g.Card.Style == "" {
			t.Errorf("%s needs a title, a note and a style", g.Name)
		}
		if g.SGF != g.Go.SGF() {
			t.Errorf("%s.sgf is not in clean form", g.Name)
		}
	}
}

func TestQueue(t *testing.T) {
	list, err := Load(os.DirFS("."), "queue")
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range list {
		if _, err := time.Parse("2006-01-02", g.Name); err != nil {
			t.Errorf("queue/%s.sgf should be named after a day", g.Name)
		}
	}
}

func TestForDay(t *testing.T) {
	list := Builtin()
	start := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	for start.Unix()/86400%int64(len(list)) != 0 {
		start = start.AddDate(0, 0, 1)
	}
	for round := range 4 {
		seen := map[string]bool{}
		for i := range list {
			day := start.AddDate(0, 0, round*len(list)+i)
			g := ForDay(list, day)
			if seen[g.Name] {
				t.Errorf("round %d repeats %s", round, g.Name)
			}
			seen[g.Name] = true
			evening := time.Date(day.Year(), day.Month(), day.Day(), 23, 0, 0, 0, time.FixedZone("", -11*3600))
			if ForDay(list, evening) != g {
				t.Error("the time zone should not change the choice")
			}
		}
	}
}

func TestUnfinishedStylesAreRefused(t *testing.T) {
	for _, st := range render.Styles {
		for _, text := range []string{"style = \"" + st.Name + "\"", "[styles." + st.Name + "]\nsize = 1.0"} {
			err := ParseCard(text, &Card{})
			if (err != nil) != st.Unfinished {
				t.Errorf("%s: %v", text, err)
			}
		}
	}
}
