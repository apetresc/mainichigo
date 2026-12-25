package sky

import (
	"math"
	"testing"
	"time"
)

func TestSun(t *testing.T) {
	// At solar noon the altitude is 90 - |latitude - declination|, and the
	// declination is +23.44 at midsummer, 0 at the equinox, -23.44 at midwinter.
	for _, tc := range []struct {
		name    string
		at      time.Time
		place   Place
		alt, az float64
	}{
		{"Greenwich, midsummer noon", time.Date(2026, 6, 21, 12, 2, 0, 0, time.UTC), Place{51.48, 0}, 61.96, 180},
		{"Quito, March equinox noon", time.Date(2026, 3, 20, 17, 21, 0, 0, time.UTC), Place{0, -78.5}, 89.6, -1},
		{"Sydney, midsummer noon", time.Date(2026, 12, 21, 1, 53, 0, 0, time.UTC), Place{-33.87, 151.21}, 79.57, 0},
	} {
		alt, az := Sun(tc.at, tc.place)
		if math.Abs(alt-tc.alt) > 0.5 {
			t.Errorf("%s: altitude %.2f, want %.2f", tc.name, alt, tc.alt)
		}
		if d := math.Abs(math.Mod(az-tc.az+540, 360) - 180); tc.az >= 0 && d > 2 {
			t.Errorf("%s: azimuth %.2f, want %.2f", tc.name, az, tc.az)
		}
	}
}

// The light must drift, never jump: the wallpaper only updates every few
// minutes and a visible step would give that away.
func TestLightIsContinuous(t *testing.T) {
	for _, p := range []Place{{43.7, -79.4}, {-33.9, 151.2}, {65, 25}, {1.3, 103.8}} {
		start := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
		prev := At(start, p)
		for m := 1; m <= 24*60; m++ {
			l := At(start.Add(time.Duration(m)*time.Minute), p)
			if d := math.Abs(l.Key.Luma() - prev.Key.Luma()); d > 0.03 { // the tropics' fast sunrise reaches 0.025
				t.Errorf("%v minute %d: key light jumped by %.3f", p, m, d)
			}
			turn := 1 - (l.Toward[0]*prev.Toward[0] + l.Toward[1]*prev.Toward[1] + l.Toward[2]*prev.Toward[2])
			if turn > 0.002 && l.Key.Luma() > 0.01 {
				t.Errorf("%v minute %d: a lit shadow swung by %.4f", p, m, turn)
			}
			if n := math.Hypot(math.Hypot(l.Toward[0], l.Toward[1]), l.Toward[2]); math.Abs(n-1) > 1e-9 || l.Toward[2] <= 0 {
				t.Errorf("%v minute %d: bad direction %v", p, m, l.Toward)
			}
			prev = l
		}
	}
}

func TestMorningLightComesFromTheLeft(t *testing.T) {
	toronto := Place{43.7, -79.4}
	if l := At(time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC), toronto); l.Toward[0] >= 0 { // 8:00 EDT
		t.Errorf("morning light comes from %v", l.Toward)
	}
	if l := At(time.Date(2026, 6, 21, 23, 0, 0, 0, time.UTC), toronto); l.Toward[0] <= 0 { // 19:00 EDT
		t.Errorf("evening light comes from %v", l.Toward)
	}
}

func TestZone(t *testing.T) {
	if p, ok := Zone("America/Toronto"); !ok || math.Abs(p.Lat-43.65) > 0.1 || math.Abs(p.Lon+79.4) > 0.1 {
		t.Errorf("Toronto is at %v %v", p, ok)
	}
	if _, ok := Zone("Nowhere/Atall"); ok {
		t.Error("found a zone that does not exist")
	}
}

func TestNearSettlesAtNight(t *testing.T) {
	toronto := Place{43.7, -79.4}
	redraws := 0
	start := time.Date(2026, 12, 25, 5, 0, 0, 0, time.UTC) // midnight EST
	shown := At(start, toronto)
	for m := 0; m < 24*60; m++ {
		if l := At(start.Add(time.Duration(m)*time.Minute), toronto); !l.Near(shown) {
			shown = l
			redraws++
			if hour := m / 60; hour < 5 || hour > 20 {
				t.Errorf("redrew for the light at %02d:%02d, in the dark", hour, m%60)
			}
		}
	}
	if redraws < 20 || redraws > 200 {
		t.Errorf("%d redraws for light in a day", redraws)
	}
	t.Logf("%d light redraws in a day", redraws)

	// A dial never settles, but does not need drawing often either.
	redraws, shown = 0, Dial(start, toronto)
	for m := 0; m < 24*60; m++ {
		if l := Dial(start.Add(time.Duration(m)*time.Minute), toronto); !l.Near(shown) {
			shown = l
			redraws++
		}
	}
	if redraws < 100 || redraws > 300 {
		t.Errorf("%d redraws for a dial in a day", redraws)
	}
	t.Logf("%d dial redraws in a day", redraws)
}

// On a flat board nothing explains a shadow that changes sides, so over a day
// it has to go round once, without a break, and never fade out on the way.
func TestDialGoesRoundOnce(t *testing.T) {
	for _, tc := range []struct {
		place Place
		turns float64 // clockwise on the screen
	}{{Place{43.7, -79.4}, 1}, {Place{-33.9, 151.2}, -1}, {Place{65, 25}, 1}} {
		for _, start := range []time.Time{
			time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 20, 0, 0, 0, 0, time.UTC), time.Date(2026, 6, 21, 0, 0, 0, 0, time.UTC),
		} {
			prev, turned := Dial(start, tc.place), 0.0
			for m := 1; m <= 24*60; m++ {
				l := Dial(start.Add(time.Duration(m)*time.Minute), tc.place)
				a, b := l.Toward, prev.Toward
				turned += math.Atan2(b[0]*a[1]-b[1]*a[0], b[0]*a[0]+b[1]*a[1]) / (2 * math.Pi)
				// How far the tip of a shadow moves, for a stone 1 high.
				if d := math.Hypot(a[0]/a[2]-b[0]/b[2], a[1]/a[2]-b[1]/b[2]); d > 0.03 {
					t.Errorf("%v %s, minute %d: a shadow jumped by %.3f", tc.place, start.Format("Jan"), m, d)
				}
				if d := math.Abs(l.Day - prev.Day); d > 0.011 {
					t.Errorf("%v %s, minute %d: daylight jumped by %.3f", tc.place, start.Format("Jan"), m, d)
				}
				prev = l
			}
			if math.Abs(turned-tc.turns) > 0.02 {
				t.Errorf("%v %s: the shadow turned %.2f times", tc.place, start.Format("Jan"), turned)
			}
		}
	}
}
