// Package theme combines visual settings from several places. The day's feed
// can suggest a look; anything the user has set themselves wins over it.
package theme

import (
	"errors"
	"fmt"
	"time"

	"github.com/apetresc/mainichigo/internal/curve"
	"github.com/apetresc/mainichigo/internal/render"
	"github.com/apetresc/mainichigo/internal/sky"
)

// Theme is a partial set of visual settings. Empty fields mean "no opinion".
// The same type describes the config file, a feed entry and a queued game.
type Theme struct {
	Style  string                    `toml:"style,omitempty" json:"style,omitempty"`
	Curve  string                    `toml:"curve,omitempty" json:"curve,omitempty"`
	Light  string                    `toml:"light,omitempty" json:"light,omitempty"`
	Styles map[string]map[string]any `toml:"styles,omitempty" json:"styles,omitempty"`
}

// Look is a complete, validated set of visual settings.
type Look struct {
	Style  *render.Style
	Values render.Values
	Curve  curve.Curve

	light string
	fixed time.Duration // time since midnight, if the light is fixed
}

// Resolve layers themes, later ones winning. Mistakes are reported and
// ignored, so that a typo or a bad feed never leaves the desktop blank.
func Resolve(layers ...Theme) (Look, []error) {
	look := Look{Style: render.Styles[0], Curve: curve.Linear, light: "sun"}
	var errs []error
	for _, t := range layers {
		if t.Style != "" {
			if st, err := render.Find(t.Style); err != nil {
				errs = append(errs, err)
			} else {
				look.Style = st
			}
		}
		if t.Curve != "" {
			if c, err := curve.Parse(t.Curve); err != nil {
				errs = append(errs, err)
			} else {
				look.Curve = c
			}
		}
		if t.Light != "" {
			if err := look.setLight(t.Light); err != nil {
				errs = append(errs, err)
			}
		}
		for name := range t.Styles {
			if _, err := render.Find(name); err != nil {
				errs = append(errs, fmt.Errorf("[styles.%s]: %w", name, err))
			}
		}
	}
	// Settings are kept per style, so a feed's colours for one style never
	// leak into another that the user prefers.
	params := make([]map[string]any, len(layers))
	for i, t := range layers {
		params[i] = t.Styles[look.Style.Name]
	}
	v, bad := look.Style.Resolve(params...)
	look.Values = v
	return look, append(errs, bad...)
}

func (l *Look) setLight(s string) error {
	if s == "sun" || s == "off" {
		l.light = s
		return nil
	}
	t, err := time.Parse("15:04", s)
	if err != nil {
		return fmt.Errorf("light %q should be \"sun\", \"off\" or a time like \"17:30\"", s)
	}
	l.light = "fixed"
	l.fixed = time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute
	return nil
}

// LightAt returns the light to draw with at a given moment.
func (l Look) LightAt(now time.Time, p sky.Place) sky.Light {
	switch l.light {
	case "off":
		return sky.Studio
	case "fixed":
		y, m, d := now.Date()
		now = time.Date(y, m, d, 0, 0, 0, 0, now.Location()).Add(l.fixed)
	}
	return l.Style.Sky(now, p)
}

// Moves reports whether the picture changes with the time of day between moves.
func (l Look) Moves() bool { return l.light == "sun" && l.Style.FollowsLight(l.Values) }

// Check reports every mistake in a theme, including in settings for styles
// that are not showing. Use it for files that a person has just written.
func (t Theme) Check() error {
	_, errs := Resolve(t)
	for name, params := range t.Styles {
		if st, err := render.Find(name); err == nil && name != t.Style && !(t.Style == "" && st == render.Styles[0]) {
			_, bad := st.Resolve(params)
			errs = append(errs, bad...)
		}
	}
	return errors.Join(errs...)
}
