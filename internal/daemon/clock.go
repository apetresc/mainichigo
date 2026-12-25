package daemon

import (
	"os"
	"strings"
	"time"
)

// localClock returns a clock that notices when the system's time zone changes.
// Go reads the zone once at start-up, which would leave a laptop that has
// travelled playing its game on yesterday's hours.
func localClock() func() time.Time {
	zone := func() string {
		if os.Getenv("TZ") != "" {
			return ""
		}
		target, err := os.Readlink("/etc/localtime")
		if err != nil {
			return ""
		}
		_, name, _ := strings.Cut(target, "zoneinfo/")
		return name
	}
	current, loc := zone(), time.Local
	return func() time.Time {
		if name := zone(); name != current {
			if l, err := time.LoadLocation(name); err == nil && name != "" {
				loc = l
			}
			current = name
		}
		return time.Now().In(loc)
	}
}
