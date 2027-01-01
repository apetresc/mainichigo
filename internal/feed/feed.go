// Package feed reads and writes the game-a-day feed.
//
// It is ordinary RSS 2.0, so any feed reader can follow it, plus a few
// elements in a namespace of its own: the day a game is meant for, the SGF
// itself, and a suggested look. Reading also accepts plain RSS and Atom feeds
// whose entries merely link to SGF files.
package feed

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/apetresc/mainichigo/internal/theme"
)

// DefaultURL is the curated feed that a fresh install follows.
const DefaultURL = "https://mainichigo.lifein19x19.com/feed.xml"

// Namespace identifies the extra elements. It is a name, not a download, so it
// keeps the site's first address: programs out there only know this one.
const Namespace = "https://apetresc.github.io/mainichigo/ns/1"

// DayFormat is how days are written: 2026-12-25.
const DayFormat = "2006-01-02"

// Entry is one game in a feed.
type Entry struct {
	Day   string // the local calendar day it is for; "" in ordinary feeds
	Title string
	Note  string // plain text
	Link  string // web page
	SGF   string // the record itself, if included
	URL   string // where to download the record otherwise
	Theme theme.Theme
}

// The document types below match elements in any namespace unless one is
// given, which is what lets one struct read RSS from many publishers.
type document struct {
	XMLName xml.Name
	Items   []item      `xml:"channel>item"`
	Entries []atomEntry `xml:"entry"`
}

type item struct {
	Title       string      `xml:"title"`
	Link        string      `xml:"link"`
	Description string      `xml:"description"`
	Enclosures  []enclosure `xml:"enclosure"`
	Day         string      `xml:"https://apetresc.github.io/mainichigo/ns/1 day"`
	Note        string      `xml:"https://apetresc.github.io/mainichigo/ns/1 note"`
	SGF         string      `xml:"https://apetresc.github.io/mainichigo/ns/1 sgf"`
	Look        look        `xml:"https://apetresc.github.io/mainichigo/ns/1 look"`
}

type enclosure struct {
	URL string `xml:"url,attr"`
}

type atomEntry struct {
	Title   string `xml:"title"`
	Content string `xml:"content"`
	Links   []struct {
		Rel  string `xml:"rel,attr"`
		Href string `xml:"href,attr"`
	} `xml:"link"`
}

type look struct {
	Style string `xml:"style,attr"`
	Curve string `xml:"curve,attr"`
	Light string `xml:"light,attr"`
	Set   []set  `xml:"https://apetresc.github.io/mainichigo/ns/1 set"`
}

type set struct {
	Style string `xml:"style,attr"`
	Name  string `xml:"name,attr"`
	Value string `xml:",chardata"`
}

// Parse reads a feed. base resolves relative links.
func Parse(r io.Reader, base string) ([]Entry, error) {
	dec := xml.NewDecoder(r)
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	dec.CharsetReader = func(charset string, in io.Reader) (io.Reader, error) {
		switch strings.ToLower(charset) {
		case "iso-8859-1", "latin1", "windows-1252", "us-ascii":
			return &latin1{in: in}, nil
		}
		return nil, fmt.Errorf("feed: unsupported character set %q", charset)
	}
	var doc document
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("feed: %w", err)
	}
	abs := func(ref string) string {
		b, err := url.Parse(base)
		if err != nil {
			return ref
		}
		u, err := b.Parse(strings.TrimSpace(ref))
		if err != nil {
			return ref
		}
		return u.String()
	}
	var out []Entry
	for _, it := range doc.Items {
		e := Entry{
			Day: strings.TrimSpace(it.Day), Title: strings.TrimSpace(it.Title),
			Note: strings.TrimSpace(it.Note), Link: abs(it.Link), SGF: strings.TrimSpace(it.SGF),
			Theme: theme.Theme{Style: it.Look.Style, Curve: it.Look.Curve, Light: it.Look.Light},
		}
		for _, s := range it.Look.Set {
			if e.Theme.Styles == nil {
				e.Theme.Styles = map[string]map[string]any{}
			}
			if e.Theme.Styles[s.Style] == nil {
				e.Theme.Styles[s.Style] = map[string]any{}
			}
			e.Theme.Styles[s.Style][s.Name] = strings.TrimSpace(s.Value)
		}
		var links []string
		for _, x := range it.Enclosures {
			links = append(links, abs(x.URL))
		}
		e.locate(append(links, e.Link), it.Description)
		out = append(out, e)
	}
	for _, it := range doc.Entries {
		e := Entry{Title: strings.TrimSpace(it.Title)}
		var links []string
		for _, l := range it.Links {
			links = append(links, abs(l.Href))
			if l.Rel == "" || l.Rel == "alternate" {
				e.Link = abs(l.Href)
			}
		}
		e.locate(links, it.Content)
		out = append(out, e)
	}
	if len(out) == 0 {
		return nil, errors.New("feed: no entries")
	}
	return out, nil
}

// locate finds the record of an entry that did not include one outright.
func (e *Entry) locate(links []string, body string) {
	if e.SGF != "" {
		return
	}
	for _, l := range links {
		if u, err := url.Parse(l); err == nil && strings.EqualFold(path.Ext(u.Path), ".sgf") {
			e.URL = l
			return
		}
	}
	if i := strings.Index(body, "(;"); i >= 0 {
		e.SGF = body[i:]
	}
}

// ErrNoGame means the feed is fine but has nothing for the day in question.
var ErrNoGame = errors.New("the feed has no game for today")

// Pick chooses the entry for a day. In a feed that says which day each game is
// for, only that day's game will do. In any other feed it is the first entry
// with a game, which is the newest by convention.
func Pick(entries []Entry, day time.Time) (Entry, error) {
	want := day.Format(DayFormat)
	dated := false
	for _, e := range entries {
		dated = dated || e.Day != ""
		if e.Day == want && (e.SGF != "" || e.URL != "") {
			return e, nil
		}
	}
	if !dated {
		for _, e := range entries {
			if e.SGF != "" || e.URL != "" {
				return e, nil
			}
		}
	}
	return Entry{}, ErrNoGame
}

// Channel describes a feed to be written.
type Channel struct {
	Title, Description string
	Site, Self         string // URLs
	Built              time.Time
}

// Write produces the feed. Entries should be newest first. thumb returns the
// URL of a picture of the game, or "".
func Write(w io.Writer, ch Channel, entries []Entry, published func(Entry) time.Time, thumb func(Entry) string) error {
	type guid struct {
		Permalink bool   `xml:"isPermaLink,attr"`
		ID        string `xml:",chardata"`
	}
	type outEnclosure struct {
		URL    string `xml:"url,attr"`
		Length int    `xml:"length,attr"`
		Type   string `xml:"type,attr"`
	}
	type cdata struct {
		Text string `xml:",cdata"`
	}
	type outSet struct {
		Style string `xml:"style,attr"`
		Name  string `xml:"name,attr"`
		Value string `xml:",chardata"`
	}
	type outLook struct {
		Style string   `xml:"style,attr,omitempty"`
		Curve string   `xml:"curve,attr,omitempty"`
		Light string   `xml:"light,attr,omitempty"`
		Set   []outSet `xml:"go:set"`
	}
	type outItem struct {
		Title       string       `xml:"title"`
		Link        string       `xml:"link"`
		GUID        guid         `xml:"guid"`
		PubDate     string       `xml:"pubDate"`
		Description cdata        `xml:"description"`
		Enclosure   outEnclosure `xml:"enclosure"`
		Day         string       `xml:"go:day"`
		Note        string       `xml:"go:note,omitempty"`
		SGF         cdata        `xml:"go:sgf"`
		Look        *outLook     `xml:"go:look"`
	}
	type self struct {
		Href string `xml:"href,attr"`
		Rel  string `xml:"rel,attr"`
		Type string `xml:"type,attr"`
	}
	type channel struct {
		Title       string    `xml:"title"`
		Link        string    `xml:"link"`
		Self        self      `xml:"atom:link"`
		Description string    `xml:"description"`
		Language    string    `xml:"language"`
		Built       string    `xml:"lastBuildDate"`
		TTL         int       `xml:"ttl"`
		Items       []outItem `xml:"item"`
	}
	type rss struct {
		XMLName xml.Name `xml:"rss"`
		Version string   `xml:"version,attr"`
		Atom    string   `xml:"xmlns:atom,attr"`
		Go      string   `xml:"xmlns:go,attr"`
		Channel channel  `xml:"channel"`
	}

	doc := rss{Version: "2.0", Atom: "http://www.w3.org/2005/Atom", Go: Namespace, Channel: channel{
		Title: ch.Title, Link: ch.Site, Description: ch.Description, Language: "en",
		Self:  self{ch.Self, "self", "application/rss+xml"},
		Built: ch.Built.UTC().Format(time.RFC1123Z), TTL: 180,
	}}
	for _, e := range entries {
		body := ""
		if t := thumb(e); t != "" {
			body = `<p><img src="` + escape(t) + `" alt=""></p>`
		}
		for para := range strings.SplitSeq(e.Note, "\n\n") {
			if para = strings.TrimSpace(para); para != "" {
				body += "<p>" + escape(para) + "</p>"
			}
		}
		it := outItem{
			Title: e.Title, Link: e.Link, GUID: guid{false, "mainichigo:" + e.Day},
			PubDate:     published(e).UTC().Format(time.RFC1123Z),
			Description: cdata{body},
			Enclosure:   outEnclosure{e.URL, len(e.SGF), "application/x-go-sgf"},
			Day:         e.Day, Note: e.Note, SGF: cdata{e.SGF},
		}
		t := e.Theme
		l := &outLook{Style: t.Style, Curve: t.Curve, Light: t.Light}
		for style, params := range t.Styles {
			for name, v := range params {
				l.Set = append(l.Set, outSet{style, name, fmt.Sprint(v)})
			}
		}
		sort.Slice(l.Set, func(i, j int) bool {
			a, b := l.Set[i], l.Set[j]
			return a.Style+"\x00"+a.Name < b.Style+"\x00"+b.Name
		})
		if l.Style != "" || l.Curve != "" || l.Light != "" || l.Set != nil {
			it.Look = l
		}
		doc.Channel.Items = append(doc.Channel.Items, it)
	}
	if _, err := io.WriteString(w, xml.Header); err != nil {
		return err
	}
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\n")
	return err
}

func escape(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// latin1 re-encodes ISO 8859-1 as UTF-8.
type latin1 struct {
	in   io.Reader
	rest []byte
}

func (l *latin1) Read(p []byte) (int, error) {
	if len(l.rest) == 0 {
		var buf [512]byte
		n, err := l.in.Read(buf[:])
		for _, c := range buf[:n] {
			l.rest = append(l.rest, string(rune(c))...)
		}
		if n == 0 {
			return 0, err
		}
	}
	n := copy(p, l.rest)
	l.rest = l.rest[n:]
	return n, nil
}
