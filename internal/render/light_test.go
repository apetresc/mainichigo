package render

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/apetresc/mainichigo/internal/sky"
)

// The light may change a lot over a day but never all at once: at dusk, one
// picture has to lead into the next.
func TestLightNeverJumps(t *testing.T) {
	g := game(t)
	const w, h = 160, 100
	each(t, func(t *testing.T, st *Style, v Values) {
		var before []byte
		dusk := time.Date(2026, 12, 25, 19, 0, 0, 0, time.UTC) // 14:00 in Toronto
		for m := 0; m <= 5*60; m += 4 {
			now := dusk.Add(time.Duration(m) * time.Minute)
			s := &Scene{Pos: g.At(120), Light: st.Sky(now, sky.Place{Lat: 43.7, Lon: -79.4}), W: w, H: h}
			pix := make([]byte, w*h*4)
			st.New(s, v).Draw(s, Surface{Pix: pix, Stride: w * 4, Order: RGBA}, image.Rect(0, 0, w, h))
			change := 0.0
			for i := range before {
				change += math.Abs(float64(pix[i])-float64(before[i])) / (w * h * 3)
			}
			if change > 3 {
				t.Errorf("the average pixel changes by %.1f in the 4 minutes before %s UTC", change, now.Format("15:04"))
			}
			before = pix
		}
	})
}
