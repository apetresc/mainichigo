// Package source finds the game of the day.
package source

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/apetresc/mainichigo/games"
	"github.com/apetresc/mainichigo/internal/config"
	"github.com/apetresc/mainichigo/internal/feed"
	"github.com/apetresc/mainichigo/internal/goban"
	"github.com/apetresc/mainichigo/internal/theme"
)

// Pick is a game chosen for a day.
type Pick struct {
	SGF   string
	Title string // may be empty
	Note  string
	Theme theme.Theme
	From  string // description of the source, for people
}

// Source is somewhere games come from. Fetch must return the same game every
// time it is asked about the same day, as far as it can.
type Source interface {
	Fetch(ctx context.Context, day time.Time) (Pick, error)
	String() string
}

// New builds a source from its configuration.
func New(c config.Source, cacheDir string) (Source, error) {
	need := func(field, value string) error {
		if value == "" {
			return fmt.Errorf("a %q source needs %s", c.Type, field)
		}
		return nil
	}
	switch c.Type {
	case "feed":
		return feedSource{c.URL, cacheDir}, need("url", c.URL)
	case "url":
		return urlSource{c.URL}, need("url", c.URL)
	case "file":
		return fileSource{config.Expand(c.Path)}, need("path", c.Path)
	case "dir":
		return dirSource{config.Expand(c.Path)}, need("path", c.Path)
	case "ogs":
		return ogsSource{ogsAPI, c.Player}, need("player", c.Player)
	case "command":
		return commandSource{c.Command}, need("command", c.Command)
	case "builtin":
		return builtin{}, nil
	}
	return nil, fmt.Errorf("unknown source type %q (want feed, ogs, dir, file, url, command or builtin)", c.Type)
}

// Version is sent to web servers; the main package fills it in.
var Version = "dev"

var client = &http.Client{Timeout: 20 * time.Second}

// maxDownload is generous for a feed and enormous for a game.
const maxDownload = 8 << 20

// Download fetches a small file from the web.
func Download(ctx context.Context, address string) ([]byte, error) { return get(ctx, address) }

func get(ctx context.Context, address string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	if s := req.URL.Scheme; s != "http" && s != "https" {
		return nil, fmt.Errorf("%s: only web addresses can be downloaded", address)
	}
	req.Header.Set("User-Agent", "mainichigo/"+Version)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", address, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDownload+1))
	if len(data) > maxDownload {
		return nil, fmt.Errorf("%s: too large", address)
	}
	return data, err
}

type feedSource struct{ url, cache string }

func (s feedSource) String() string {
	if s.url == feed.DefaultURL {
		return "the game of the day"
	}
	return s.url
}

func (s feedSource) Fetch(ctx context.Context, day time.Time) (Pick, error) {
	// Feeds carry the next day's game too, so the last copy will usually do
	// when the network is not up yet at midnight.
	sum := sha256.Sum256([]byte(s.url))
	saved := filepath.Join(s.cache, "feed-"+hex.EncodeToString(sum[:6])+".xml")
	data, netErr := get(ctx, s.url)
	if netErr != nil {
		var err error
		if data, err = os.ReadFile(saved); err != nil {
			return Pick{}, netErr
		}
	}
	entries, err := feed.Parse(strings.NewReader(string(data)), s.url)
	if err != nil {
		return Pick{}, errors.Join(netErr, err)
	}
	if netErr == nil && s.cache != "" {
		_ = os.WriteFile(saved, data, 0o644) // only an optimisation
	}
	e, err := feed.Pick(entries, day)
	if err != nil {
		return Pick{}, errors.Join(netErr, err)
	}
	if e.SGF == "" {
		body, err := get(ctx, e.URL)
		if err != nil {
			return Pick{}, err
		}
		e.SGF = string(body)
	}
	p := Pick{SGF: e.SGF, Theme: e.Theme, From: s.String()}
	if e.Day != "" { // other feeds' titles are about the post, not the game
		p.Title, p.Note = e.Title, e.Note
	}
	return p, nil
}

type urlSource struct{ url string }

func (s urlSource) String() string { return s.url }

func (s urlSource) Fetch(ctx context.Context, day time.Time) (Pick, error) {
	data, err := get(ctx, strings.ReplaceAll(s.url, "{date}", day.Format(feed.DayFormat)))
	return Pick{SGF: string(data), From: s.url}, err
}

type fileSource struct{ path string }

func (s fileSource) String() string { return s.path }

func (s fileSource) Fetch(context.Context, time.Time) (Pick, error) {
	data, err := os.ReadFile(s.path)
	return Pick{SGF: string(data), From: s.path}, err
}

type dirSource struct{ path string }

func (s dirSource) String() string { return s.path }

// Fetch goes through the folder in a shuffled order, so nothing repeats until
// everything has been shown.
func (s dirSource) Fetch(ctx context.Context, day time.Time) (Pick, error) {
	var names []string
	err := filepath.WalkDir(s.path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == s.path {
				return err
			}
			return nil // an unreadable corner should not spoil the rest
		}
		if !d.IsDir() && strings.EqualFold(filepath.Ext(p), ".sgf") {
			rel, _ := filepath.Rel(s.path, p)
			names = append(names, rel)
		}
		return ctx.Err()
	})
	if err != nil {
		return Pick{}, err
	}
	if len(names) == 0 {
		return Pick{}, fmt.Errorf("no SGF files in %s", s.path)
	}
	y, m, d := day.Date()
	n := int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400)
	round, turn := n/len(names), n%len(names)
	keys := make(map[string]uint64, len(names))
	for _, name := range names {
		h := fnv.New64a()
		fmt.Fprintf(h, "%d/%s", round, filepath.ToSlash(name))
		keys[name] = h.Sum64()
	}
	sort.Slice(names, func(i, j int) bool { return keys[names[i]] < keys[names[j]] })
	// Collections often hold a few broken files; step over them.
	var last error
	for i := range min(20, len(names)) {
		name := names[(turn+i)%len(names)]
		data, err := os.ReadFile(filepath.Join(s.path, name))
		if err == nil {
			if _, err = goban.Load(string(data)); err == nil {
				return Pick{SGF: string(data), From: filepath.Join(s.path, name)}, nil
			}
		}
		last = fmt.Errorf("%s: %w", name, err)
	}
	return Pick{}, last
}

const ogsAPI = "https://online-go.com/api/v1"

type ogsSource struct{ api, player string }

func (s ogsSource) String() string { return s.player + " on online-go.com" }

func (s ogsSource) Fetch(ctx context.Context, _ time.Time) (Pick, error) {
	var players struct {
		Results []struct {
			ID       int    `json:"id"`
			Username string `json:"username"`
		} `json:"results"`
	}
	if err := getJSON(ctx, s.api+"/players/?username="+url.QueryEscape(s.player), &players); err != nil {
		return Pick{}, err
	}
	if len(players.Results) == 0 {
		return Pick{}, fmt.Errorf("online-go.com has no player called %q", s.player)
	}
	var list struct {
		Results []struct {
			ID       int  `json:"id"`
			Annulled bool `json:"annulled"`
		} `json:"results"`
	}
	if err := getJSON(ctx, fmt.Sprintf("%s/players/%d/games/?ended__isnull=false&ordering=-ended&page_size=8", s.api, players.Results[0].ID), &list); err != nil {
		return Pick{}, err
	}
	for _, g := range list.Results {
		if g.Annulled {
			continue
		}
		data, err := get(ctx, fmt.Sprintf("%s/games/%d/sgf", s.api, g.ID))
		if err != nil {
			return Pick{}, err
		}
		// Skip games abandoned after a few moves.
		if game, err := goban.Load(string(data)); err == nil && len(game.Moves) >= 20 {
			return Pick{SGF: string(data), From: fmt.Sprintf("https://online-go.com/game/%d", g.ID)}, nil
		}
	}
	return Pick{}, fmt.Errorf("%s has no recent finished games on online-go.com", s.player)
}

func getJSON(ctx context.Context, address string, v any) error {
	data, err := get(ctx, address)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

type commandSource struct{ command string }

func (s commandSource) String() string { return s.command }

func (s commandSource) Fetch(ctx context.Context, _ time.Time) (Pick, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := Shell(ctx, s.command).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exit.Stderr)))
		}
		return Pick{}, err
	}
	return Pick{SGF: string(out), From: s.command}, nil
}

// Shell runs a line the user wrote in the config file.
func Shell(ctx context.Context, line string) *exec.Cmd {
	if runtime.GOOS == "windows" {
		return exec.CommandContext(ctx, "cmd", "/C", line)
	}
	return exec.CommandContext(ctx, "sh", "-c", line)
}

type builtin struct{}

func (builtin) String() string { return "the built-in collection" }

func (b builtin) Fetch(_ context.Context, day time.Time) (Pick, error) {
	g := games.ForDay(games.Builtin(), day)
	return Pick{SGF: g.SGF, Title: g.Title(), Note: g.Card.Note, Theme: g.Card.Theme, From: b.String()}, nil
}
