// Package hue is the small amount of colour science the renderer needs.
package hue

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// RGB is a colour with components nominally in [0,1]. Whether it is linear
// light or sRGB-encoded depends on context; functions say which they expect.
type RGB struct{ R, G, B float64 }

// Hex parses "#rgb" or "#rrggbb" into an sRGB-encoded colour.
func Hex(s string) (RGB, error) {
	h := strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil || len(h) != 6 {
		return RGB{}, fmt.Errorf("%q is not a colour like #826904", s)
	}
	return RGB{float64(v>>16&255) / 255, float64(v>>8&255) / 255, float64(v&255) / 255}, nil
}

// MustHex is Hex for constants.
func MustHex(s string) RGB {
	c, err := Hex(s)
	if err != nil {
		panic(err)
	}
	return c
}

// Scale multiplies every component.
func (c RGB) Scale(k float64) RGB { return RGB{c.R * k, c.G * k, c.B * k} }

// Mul multiplies two colours, as a filter would.
func (c RGB) Mul(d RGB) RGB { return RGB{c.R * d.R, c.G * d.G, c.B * d.B} }

// Add sums two colours, as two lights would.
func (c RGB) Add(d RGB) RGB { return RGB{c.R + d.R, c.G + d.G, c.B + d.B} }

// Lerp blends from c to d.
func (c RGB) Lerp(d RGB, t float64) RGB {
	return RGB{c.R + (d.R-c.R)*t, c.G + (d.G-c.G)*t, c.B + (d.B-c.B)*t}
}

// HSB converts an sRGB-encoded colour to hue, saturation and brightness, all
// in [0,1].
func (c RGB) HSB() (h, s, b float64) {
	hi, lo := max(c.R, c.G, c.B), min(c.R, c.G, c.B)
	d := hi - lo
	if hi > 0 {
		s = d / hi
	}
	if d > 0 {
		switch hi {
		case c.R:
			h = math.Mod((c.G-c.B)/d+6, 6)
		case c.G:
			h = (c.B-c.R)/d + 2
		default:
			h = (c.R-c.G)/d + 4
		}
		h /= 6
	}
	return h, s, hi
}

// FromHSB is the inverse of HSB. Saturation and brightness are clamped.
func FromHSB(h, s, b float64) RGB {
	s, b = max(0, min(1, s)), max(0, min(1, b))
	f := func(n float64) float64 {
		k := math.Mod(n+h*6, 6)
		return b - b*s*max(0, min(k, 4-k, 1))
	}
	return RGB{f(5), f(3), f(1)}
}

// Linear decodes sRGB into linear light.
func (c RGB) Linear() RGB { return RGB{decode(c.R), decode(c.G), decode(c.B)} }

func decode(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func encode(v float64) float64 {
	if v <= 0.0031308 {
		return v * 12.92
	}
	return 1.055*math.Pow(v, 1/2.4) - 0.055
}

// encodeTable is indexed by the square root of the input, which spaces the
// samples about evenly in brightness and keeps the shadows accurate.
var encodeTable = func() (t [1026]float64) {
	for i := range t {
		x := float64(i) / 1024
		t[i] = encode(x * x)
	}
	return
}()

func fastEncode(v float64) float64 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 1
	}
	x := math.Sqrt(v) * 1024
	i := int(x)
	return encodeTable[i] + (encodeTable[i+1]-encodeTable[i])*(x-float64(i))
}

// SRGB encodes linear light for display, clamping to [0,1]. It is table-driven
// because it runs for every pixel.
func (c RGB) SRGB() RGB { return RGB{fastEncode(c.R), fastEncode(c.G), fastEncode(c.B)} }

// Mix blends two sRGB colours perceptually (in OKLab), so that a blend between
// two saturated colours does not go muddy in the middle.
func Mix(a, b RGB, t float64) RGB {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	x, y := toLab(a.Linear()), toLab(b.Linear())
	c := fromLab(x.Lerp(y, t))
	return RGB{encode(max(0, min(1, c.R))), encode(max(0, min(1, c.G))), encode(max(0, min(1, c.B)))}
}

func toLab(c RGB) RGB {
	l := math.Cbrt(0.4122214708*c.R + 0.5363325363*c.G + 0.0514459929*c.B)
	m := math.Cbrt(0.2119034982*c.R + 0.6806995451*c.G + 0.1073969566*c.B)
	s := math.Cbrt(0.0883024619*c.R + 0.2817188376*c.G + 0.6299787005*c.B)
	return RGB{
		0.2104542553*l + 0.7936177850*m - 0.0040720468*s,
		1.9779984951*l - 2.4285922050*m + 0.4505937099*s,
		0.0259040371*l + 0.7827717662*m - 0.8086757660*s,
	}
}

func fromLab(c RGB) RGB {
	l := c.R + 0.3963377774*c.G + 0.2158037573*c.B
	m := c.R - 0.1055613458*c.G - 0.0638541728*c.B
	s := c.R - 0.0894841775*c.G - 1.2914855480*c.B
	l, m, s = l*l*l, m*m*m, s*s*s
	return RGB{
		4.0767416621*l - 3.3077115913*m + 0.2309699292*s,
		-1.2684380046*l + 2.6097574011*m - 0.3413193965*s,
		-0.0041960863*l - 0.7034186147*m + 1.7076147010*s,
	}
}

// Luma is the relative luminance of a linear colour.
func (c RGB) Luma() float64 { return 0.2126*c.R + 0.7152*c.G + 0.0722*c.B }

// Turn blends two sRGB colours by going round the colour wheel from one hue to
// the other, so the colours on the way are as rich as the ends. It takes the
// shorter way, except that between nearly opposite hues, where a straight blend
// would be grey and either way round is about as long, it goes by way of the
// hue of the colour via.
func Turn(a, b, via RGB, t float64) RGB {
	x, y, v := toLab(a.Linear()), toLab(b.Linear()), toLab(via.Linear())
	cx, cy := math.Hypot(x.G, x.B), math.Hypot(y.G, y.B)
	if t <= 0 || t >= 1 || min(cx, cy) < 0.02 { // a grey has no hue to turn from
		return Mix(a, b, t)
	}
	from := math.Atan2(x.B, x.G)
	ahead := func(c RGB) float64 { return math.Mod(math.Atan2(c.B, c.G)-from+4*math.Pi, 2*math.Pi) }
	turn := ahead(y)
	back := turn > math.Pi
	if math.Abs(turn-math.Pi) < 0.7 {
		back = ahead(v) > turn
	}
	if back {
		turn -= 2 * math.Pi
	}
	sin, cos := math.Sincos(from + turn*t)
	chroma := cx + (cy-cx)*t
	c := fromLab(RGB{x.R + (y.R-x.R)*t, chroma * cos, chroma * sin})
	return RGB{encode(max(0, min(1, c.R))), encode(max(0, min(1, c.G))), encode(max(0, min(1, c.B)))}
}
