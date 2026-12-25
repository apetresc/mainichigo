package sky

import (
	_ "embed"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// zones maps each IANA time zone to its principal city's coordinates, one
// "Area/City lat lon" per line. Generated from the public-domain tz database.
//
//go:embed zones.txt
var zones string

// Guess estimates the user's location from the system time zone. It is only
// used to work out roughly when the sun rises, so a few hundred kilometres
// either way do not matter.
func Guess(now time.Time) Place {
	if p, ok := Zone(zoneName(now)); ok {
		return p
	}
	// No zone name (Windows, containers). The UTC offset pins the longitude
	// and a middling northern latitude suits most people.
	_, offset := now.Zone()
	return Place{Lat: 40, Lon: float64(offset) / 240}
}

// Zone looks up a zone such as "America/Toronto".
func Zone(name string) (Place, bool) {
	if name == "" {
		return Place{}, false
	}
	for line := range strings.Lines(zones) {
		f := strings.Fields(line)
		if len(f) == 3 && f[0] == name {
			lat, _ := strconv.ParseFloat(f[1], 64)
			lon, _ := strconv.ParseFloat(f[2], 64)
			return Place{lat, lon}, true
		}
	}
	return Place{}, false
}

func zoneName(now time.Time) string {
	if n := now.Location().String(); strings.Contains(n, "/") {
		return n
	}
	if n := strings.TrimPrefix(os.Getenv("TZ"), ":"); strings.Contains(n, "/") {
		return n
	}
	if target, err := filepath.EvalSymlinks("/etc/localtime"); err == nil {
		if _, n, ok := strings.Cut(target, "zoneinfo/"); ok {
			return n
		}
	}
	return ""
}
