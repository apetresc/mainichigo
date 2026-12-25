package config

import (
	"regexp"
	"strings"
	"testing"

	"github.com/apetresc/mainichigo/internal/feed"
)

func TestTemplateIsTheDefault(t *testing.T) {
	c, err := Parse(Template)
	if err != nil {
		t.Fatal(err)
	}
	if c.Style != "" || !c.ThemeOfTheDay || c.Output != Default().Output || len(c.Sources) != 1 || c.Sources[0].URL != feed.DefaultURL {
		t.Errorf("an untouched template changes something: %+v", c)
	}
}

// Every commented-out example in the template has to work when uncommented.
func TestTemplateExamples(t *testing.T) {
	on := regexp.MustCompile(`(?m)^#(\[|[a-z_]+ = )`).ReplaceAllString(Template, "$1")
	c, err := Parse(on)
	if err != nil {
		t.Fatalf("%v\n%s", err, on)
	}
	if len(c.Sources) != 6 || c.Styles["kaya"]["light"] != "window" || c.Location[0] != 43.65 {
		t.Errorf("got %+v", c)
	}
}

func TestMistakesAreExplained(t *testing.T) {
	for data, want := range map[string]string{
		`stile = "ink"`:                   "stile",
		`style = "inc"`:                   "inc",
		"[styles.ink]\npapper = \"#fff\"": "papper",
		"[styles.classic]\nsize = 20":     "size",
		`location = [200, 0]`:             "location",
		`curve = "bendy"`:                 "bendy",
		"[output]\nfade = 99":             "fade",
	} {
		if _, err := Parse(data); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Parse(%q) = %v, want something about %q", data, err, want)
		}
	}
}
