// Package sky works out where the sun is and what light it throws on a board
// by a window. Nothing here touches the network: the location comes from the
// config file, or is guessed from the system's time zone.
package sky

import (
	"math"
	"time"

	"github.com/apetresc/mainichigo/internal/hue"
)

// Place is a location in degrees, north and east positive.
type Place struct{ Lat, Lon float64 }

// Sun returns the sun's altitude above the horizon and its compass azimuth
// (0 = north, 90 = east), in degrees. Good to a fraction of a degree, by the
// low-precision formulas of the Astronomical Almanac.
func Sun(t time.Time, p Place) (altitude, azimuth float64) {
	const rad = math.Pi / 180
	d := float64(t.Unix())/86400 + 2440587.5 - 2451545
	g := (357.529 + 0.98560028*d) * rad
	l := (280.459+0.98564736*d)*rad + (1.915*math.Sin(g)+0.020*math.Sin(2*g))*rad
	e := (23.439 - 0.00000036*d) * rad
	ra := math.Atan2(math.Cos(e)*math.Sin(l), math.Cos(l))
	dec := math.Asin(math.Sin(e) * math.Sin(l))
	sidereal := (280.46061837 + 360.98564736629*d + p.Lon) * rad
	ha := sidereal - ra
	lat := p.Lat * rad
	alt := math.Asin(math.Sin(lat)*math.Sin(dec) + math.Cos(lat)*math.Cos(dec)*math.Cos(ha))
	az := math.Atan2(-math.Sin(ha), math.Tan(dec)*math.Cos(lat)-math.Sin(lat)*math.Cos(ha))
	return alt / rad, math.Mod(az/rad+360, 360)
}

// Light is the light falling on the board. Colours are linear.
type Light struct {
	// Toward points from the board to the main light: x right, y down the
	// screen, z out of it. Unit length.
	Toward [3]float64
	Key    hue.RGB // main light: the sun by day, a lamp after dark
	Fill   hue.RGB // light from everywhere else

	Lamp bool    // the main light is the lamp
	Day  float64 // 0 at night, 1 in full daylight; left at 0 by At
}

// Studio is a steady neutral light, for when the time of day should not show.
var Studio = Light{
	Toward: toward(-35, 52),
	Key:    hue.RGB{R: 1, G: 0.97, B: 0.92}.Scale(0.95),
	Fill:   hue.RGB{R: 0.86, G: 0.93, B: 1}.Scale(0.42),
	Day:    1,
}

// At returns the light at a moment in a place.
//
// The screen is a board seen by someone facing the midday sun, so the light
// comes in from the left in the morning, from the top at noon and from the
// right in the evening; south of the equator it goes the other way, as it does
// outside.
func At(t time.Time, p Place) Light {
	alt, az := Sun(t, p)
	bearing := az - 180
	if p.Lat < 0 {
		bearing = math.Mod(az+180, 360) - 180
	}
	var l Light

	switch sun := smooth(-1.5, 14, alt); {
	case sun > 0:
		// Low sun is redder. Shadows stop lengthening before they get silly.
		c := hue.RGB{R: 1, G: 0.50, B: 0.20}.Lerp(hue.RGB{R: 1, G: 0.80, B: 0.56}, smooth(0, 12, alt))
		c = c.Lerp(hue.RGB{R: 1, G: 0.95, B: 0.87}, smooth(10, 38, alt))
		l.Key = c.Scale(1.15 * sun)
		l.Toward = toward(max(-100, min(100, bearing)), 17+48*smooth(-5, 70, alt))
	default:
		// The lamp comes up as the last of the sun goes, so there is no
		// moment when the light visibly jumps from one to the other.
		l.Lamp = true
		l.Key = hue.RGB{R: 1, G: 0.66, B: 0.34}.Scale(0.52 * smooth(-1.5, -9, alt))
		l.Toward = toward(-42, 46)
	}
	night := hue.RGB{R: 0.42, G: 0.50, B: 0.86}.Scale(0.085)
	dusk := hue.RGB{R: 0.74, G: 0.68, B: 0.94}.Scale(0.24)
	noon := hue.RGB{R: 0.82, G: 0.91, B: 1}.Scale(0.42)
	l.Fill = night.Lerp(dusk, smooth(-12, 0, alt)).Lerp(noon, smooth(0, 25, alt))
	return l
}

// Dial returns the light at a moment for a style too flat to have a lamp in the
// room. One steady light goes right round the board once a day, carrying on
// below the horizon, so that shadows follow a single unbroken path like the one
// on a sundial. They are longest at sunrise and sunset.
func Dial(t time.Time, p Place) Light {
	const rad = math.Pi / 180
	alt, az := Sun(t, p)
	sin, cos := math.Sincos(az * rad)
	x, y := -sin*math.Cos(alt*rad), cos*math.Cos(alt*rad) // facing south
	if p.Lat < 0 {
		x, y = -x, -y
	}
	// Raise the light so that shadows stay within reach of their stones, and
	// round off the turning point at the horizon.
	z := 0.23 + 0.77*math.Hypot(math.Sin(alt*rad), 0.1)
	r := math.Sqrt(x*x + y*y + z*z)
	return Light{Toward: [3]float64{x / r, y / r, z / r}, Key: Studio.Key, Fill: Studio.Fill, Day: daylight(alt)}
}

// daylight is how far it is from night to day. Dawn and dusk are drawn out to
// a few hours each, for a change nobody notices happening.
func daylight(alt float64) float64 { return smooth(-20, 20, alt) }

// toward builds a direction from a bearing (degrees clockwise from the top of
// the screen) and an elevation above the board.
func toward(bearing, elevation float64) [3]float64 {
	b, e := bearing*math.Pi/180, elevation*math.Pi/180
	return [3]float64{math.Sin(b) * math.Cos(e), -math.Cos(b) * math.Cos(e), math.Sin(e)}
}

// smooth is smoothstep; from may be greater than to.
func smooth(from, to, v float64) float64 {
	t := max(0, min(1, (v-from)/(to-from)))
	return t * t * (3 - 2*t)
}

// Wash is the light's overall colour on a flat, matt surface, scaled so that
// full daylight is white. Flat styles multiply by it to follow the day.
func (l Light) Wash(amount float64) hue.RGB {
	c := l.Key.Scale(l.Toward[2]).Add(l.Fill)
	const noon = 1.05
	c = c.Scale(1 / noon)
	// Eyes adapt: the room gets darker by far less than the light does.
	c = hue.RGB{R: math.Pow(c.R, 0.5), G: math.Pow(c.G, 0.5), B: math.Pow(c.B, 0.5)}
	return hue.RGB{R: 1, G: 1, B: 1}.Lerp(hue.RGB{R: min(1, c.R), G: min(1, c.G), B: min(1, c.B)}, amount)
}

// Near reports whether two lights look the same. The daemon redraws when the
// light stops being near the one on screen, which is every few minutes around
// sunrise and sunset and hardly at all in the middle of the night.
func (l Light) Near(m Light) bool {
	far := func(a, b hue.RGB) bool {
		return math.Abs(a.R-b.R) > 0.025 || math.Abs(a.G-b.G) > 0.025 || math.Abs(a.B-b.B) > 0.025
	}
	if far(l.Key, m.Key) || far(l.Fill, m.Fill) || math.Abs(l.Day-m.Day) > 0.025 {
		return false
	}
	cos := l.Toward[0]*m.Toward[0] + l.Toward[1]*m.Toward[1] + l.Toward[2]*m.Toward[2]
	return cos > 0.9994 || max(l.Key.Luma(), m.Key.Luma()) < 0.01 // 2 degrees
}
