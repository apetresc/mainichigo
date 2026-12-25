package theme

import "testing"

func TestUserBeatsFeed(t *testing.T) {
	feed := Theme{Style: "classic", Curve: "sigmoid", Styles: map[string]map[string]any{
		"classic": {"color": "#445566", "grain": "2"},
	}}

	look, errs := Resolve(feed, Theme{})
	if errs != nil || look.Style.Name != "classic" || look.Curve.String() != "sigmoid" || look.Values.Str("color") != "#445566" {
		t.Errorf("with no opinions of their own, the user gets the feed's look: %v %v", look.Values, errs)
	}

	look, _ = Resolve(feed, Theme{Styles: map[string]map[string]any{"classic": {"color": "#000000"}}})
	if look.Values.Str("color") != "#000000" || look.Values.Num("grain") != 2 {
		t.Errorf("one override should not discard the rest: %v", look.Values)
	}

	look, errs = Resolve(feed, Theme{Style: "kaya"})
	if errs != nil || look.Style.Name != "kaya" || look.Values.Num("grain") == 2 {
		t.Errorf("the feed's settings for classic leaked into kaya: %v %v", look.Values, errs)
	}
}

func TestBadThemesAreHarmless(t *testing.T) {
	look, errs := Resolve(Theme{Style: "nope", Curve: "nope", Light: "nope", Styles: map[string]map[string]any{
		"nope": {"a": 1}, "classic": {"size": "1e99", "color": "javascript:"},
	}})
	if look.Style == nil || look.Style.Name != "classic" || look.Values.Str("color") != "#826904" {
		t.Errorf("fell back to %+v", look)
	}
	if len(errs) != 6 {
		t.Errorf("want 6 complaints, got %d: %v", len(errs), errs)
	}
}
