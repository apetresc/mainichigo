// Package config reads the user's settings.
package config

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/apetresc/mainichigo/internal/feed"
	"github.com/apetresc/mainichigo/internal/sky"
	"github.com/apetresc/mainichigo/internal/theme"
)

// Config is the contents of config.toml. An empty file is a good config.
type Config struct {
	theme.Theme

	// ThemeOfTheDay lets a game bring its own look with it.
	ThemeOfTheDay bool      `toml:"theme_of_the_day"`
	Location      []float64 `toml:"location"`
	Sources       []Source  `toml:"source"`
	Output        Output    `toml:"output"`
}

// Source says where to get games. Which fields matter depends on Type.
type Source struct {
	Type    string `toml:"type"`
	URL     string `toml:"url"`
	Path    string `toml:"path"`
	Player  string `toml:"player"`
	Command string `toml:"command"`
}

// Output says how the picture gets onto the desktop.
type Output struct {
	Method    string  `toml:"method"`
	Command   string  `toml:"command"`
	Fade      float64 `toml:"fade"`
	Save      string  `toml:"save"`
	AllSpaces bool    `toml:"all_spaces"`
}

// Template is the commented file that "mainichigo config" creates.
//
//go:embed template.toml
var Template string

// Default is the configuration of someone who has not written one.
func Default() Config {
	return Config{ThemeOfTheDay: true, Output: Output{Method: "auto", Fade: 0.8}}
}

// Path returns where the config file lives, whether or not it exists.
func Path() (string, error) {
	if p := os.Getenv("MAINICHIGO_CONFIG"); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "mainichigo", "config.toml"), nil
}

// Load reads the config file. A missing file means the defaults.
func Load() (Config, error) {
	path, err := Path()
	if err != nil {
		return Default().complete(), err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Default().complete(), nil
	}
	if err != nil {
		return Default().complete(), err
	}
	c, err := Parse(string(data))
	if err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Parse decodes and checks a config file.
func Parse(data string) (Config, error) {
	c := Default()
	md, err := toml.Decode(data, &c)
	if err != nil {
		return Default().complete(), err
	}
	if extra := md.Undecoded(); len(extra) > 0 {
		keys := make([]string, len(extra))
		for i, k := range extra {
			keys[i] = k.String()
		}
		return Default().complete(), fmt.Errorf("unknown setting: %s", strings.Join(keys, ", "))
	}
	if n := len(c.Location); n != 0 && (n != 2 || abs(c.Location[0]) > 90 || abs(c.Location[1]) > 180) {
		return Default().complete(), errors.New("location should be [latitude, longitude], for example [43.65, -79.38]")
	}
	if c.Output.Fade < 0 || c.Output.Fade > 10 {
		return Default().complete(), errors.New("output.fade should be between 0 and 10 seconds")
	}
	if err := c.Theme.Check(); err != nil {
		return Default().complete(), err
	}
	return c.complete(), nil
}

func (c Config) complete() Config {
	if len(c.Sources) == 0 {
		c.Sources = []Source{{Type: "feed", URL: feed.DefaultURL}}
	}
	return c
}

// Place is where the sun is worked out for.
func (c Config) Place(now time.Time) sky.Place {
	if len(c.Location) == 2 {
		return sky.Place{Lat: c.Location[0], Lon: c.Location[1]}
	}
	return sky.Guess(now)
}

// Expand resolves a leading ~ in a path.
func Expand(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[1:])
		}
	}
	return path
}

func abs(v float64) float64 { return max(v, -v) }
