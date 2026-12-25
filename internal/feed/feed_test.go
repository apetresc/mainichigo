package feed

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/apetresc/mainichigo/internal/theme"
)

func day(s string) time.Time {
	t, err := time.Parse(DayFormat, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestRoundTrip(t *testing.T) {
	want := []Entry{
		{
			Day: "2026-12-26", Title: "A & B <vs> C", Note: "First.\n\nSecond ]]> done.",
			Link: "https://example.org/g/2026-12-26/", URL: "https://example.org/g/2026-12-26.sgf",
			SGF: "(;GM[1]C[tricky ]]\\> text];B[pd])",
			Theme: theme.Theme{Style: "classic", Curve: "sigmoid", Light: "17:30",
				Styles: map[string]map[string]any{"classic": {"color": "#112233", "grain": "1.5"}, "kaya": {"tilt": "20"}}},
		},
		{Day: "2026-12-25", Title: "Plain", Link: "https://example.org/", URL: "https://example.org/a.sgf", SGF: "(;B[aa])"},
	}
	var buf bytes.Buffer
	err := Write(&buf, Channel{Title: "T", Site: "https://example.org/", Self: "https://example.org/feed.xml", Built: day("2026-12-24")},
		want, func(e Entry) time.Time { return day(e.Day) }, func(Entry) string { return "https://example.org/x.png" })
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(bytes.NewReader(buf.Bytes()), "https://example.org/feed.xml")
	if err != nil {
		t.Fatalf("%v\n%s", err, buf.String())
	}
	for i := range want {
		if got[i].URL == "" {
			got[i].URL = want[i].URL // not needed when the record is included
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip:\n got %+v\nwant %+v\n%s", got, want, buf.String())
	}
}

func TestPick(t *testing.T) {
	dated := []Entry{{Day: "2026-12-27", SGF: "c"}, {Day: "2026-12-26", SGF: "b"}, {Day: "2026-12-25", SGF: "a"}}
	if e, err := Pick(dated, day("2026-12-25")); err != nil || e.SGF != "a" {
		t.Errorf("picked %v %v", e, err)
	}
	if _, err := Pick(dated, day("2026-12-28")); err != ErrNoGame {
		t.Errorf("a dated feed must not serve another day's game, got %v", err)
	}
	if e, err := Pick([]Entry{{Title: "news"}, {URL: "x.sgf"}}, day("2026-12-25")); err != nil || e.URL != "x.sgf" {
		t.Errorf("picked %v %v", e, err)
	}
}

func TestOrdinaryFeeds(t *testing.T) {
	for name, tc := range map[string]struct{ xml, url, sgf string }{
		"rss link":      {`<rss><channel><item><link>/games/1.sgf</link></item></channel></rss>`, "https://x.org/games/1.sgf", ""},
		"rss enclosure": {`<rss><channel><item><link>http://x.org/p</link><enclosure url="http://y.org/a.SGF?x=1"/></item></channel></rss>`, "http://y.org/a.SGF?x=1", ""},
		"inline":        {`<rss><channel><item><description>Today: (;B[aa])</description></item></channel></rss>`, "", "(;B[aa])"},
		"atom":          {`<feed xmlns="http://www.w3.org/2005/Atom"><entry><title>t</title><link rel="enclosure" href="b.sgf"/></entry></feed>`, "https://x.org/b.sgf", ""},
		"latin1":        {"<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><rss><channel><item><title>S\xe9oul</title><link>c.sgf</link></item></channel></rss>", "https://x.org/c.sgf", ""},
	} {
		got, err := Parse(strings.NewReader(tc.xml), "https://x.org/feed")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got[0].URL != tc.url || got[0].SGF != tc.sgf {
			t.Errorf("%s: got %+v", name, got[0])
		}
	}
	if _, err := Parse(strings.NewReader("<html><p>not a feed"), ""); err == nil {
		t.Error("a web page is not a feed")
	}
}
