package hue

import (
	"math"
	"testing"
)

func TestTurn(t *testing.T) {
	gold, navy, red := MustHex("#826904"), MustHex("#26324a"), MustHex("#a03030")
	near := func(a, b RGB) bool {
		return math.Abs(a.R-b.R)+math.Abs(a.G-b.G)+math.Abs(a.B-b.B) < 0.01
	}
	if !near(Turn(gold, navy, red, 0), gold) || !near(Turn(gold, navy, red, 1), navy) {
		t.Error("the ends are not the colours asked for")
	}
	if !near(Turn(gold, navy, red, 0.3), Turn(navy, gold, red, 0.7)) {
		t.Error("the way back is different from the way there")
	}
	// Opposite hues go by way of red.
	if c := Turn(gold, navy, red, 0.5); c.R < 1.4*c.G || c.R < c.B {
		t.Errorf("gold to navy passes through %v", c)
	}
	// Neighbours take the short way, whatever via is.
	teal, blue := MustHex("#2f6f7a"), MustHex("#1c2350")
	if c := Turn(teal, blue, red, 0.5); c.R > c.G || c.R > c.B {
		t.Errorf("teal to blue passes through %v", c)
	}
	// It is continuous, and copes with greys.
	for _, end := range []RGB{navy, MustHex("#1b1b1f"), MustHex("#000000"), MustHex("#ffffff"), gold} {
		before := Turn(gold, end, red, 0)
		for i := 1; i <= 200; i++ {
			c := Turn(gold, end, red, float64(i)/200)
			if d := math.Abs(c.R-before.R) + math.Abs(c.G-before.G) + math.Abs(c.B-before.B); !(d < 0.03) {
				t.Errorf("gold to %v jumps by %.3f at %d/200", end, d, i)
			}
			before = c
		}
	}
}
