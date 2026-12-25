package curve

import (
	"testing"
	"time"
)

func at(h, m, s int) time.Time { return time.Date(2026, 12, 25, h, m, s, 0, time.UTC) }

func TestMove(t *testing.T) {
	for _, tc := range []struct {
		spec string
		at   time.Time
		want int
	}{
		{"linear", at(0, 0, 0), 0},
		{"linear", at(12, 0, 0), 100},
		{"linear", at(23, 59, 59), 199},
		{"sigmoid", at(0, 0, 0), 0},
		{"sigmoid", at(12, 0, 0), 100},
		{"sigmoid", at(9, 0, 0), 36},
		{"sigmoid", at(23, 59, 59), 199},
		{"linear 09:00-17:00", at(8, 59, 0), 0},
		{"linear 09:00-17:00", at(13, 0, 0), 100},
		{"linear 09:00-17:00", at(17, 0, 0), 199},
		{"09:00 0%, 12:00 50%, 18:00 100%", at(10, 30, 0), 50},
		{"09:00 0%, 12:00 50%, 18:00 100%", at(20, 0, 0), 199},
	} {
		c, err := Parse(tc.spec)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.Move(tc.at, 199); got != tc.want {
			t.Errorf("%s at %s: move %d, want %d", tc.spec, tc.at.Format("15:04:05"), got, tc.want)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for _, s := range []string{"wobbly", "linear 9-17", "linear 17:00-09:00", "09:00 50%, 08:00 60%", "09:00 50%, 10:00 40%", "09:00 NaN%", "25:00 1%"} {
		if _, err := Parse(s); err == nil {
			t.Errorf("Parse(%q) should fail", s)
		}
	}
}

// Following Next all day must visit every position once, in order.
func TestNextVisitsEveryMove(t *testing.T) {
	for _, spec := range []string{"linear", "sigmoid", "sigmoid 08:00-23:00", "09:00 0%, 12:00 40%, 18:00 100%"} {
		for _, total := range []int{1, 60, 180, 411} {
			c, err := Parse(spec)
			if err != nil {
				t.Fatal(err)
			}
			now, move := at(0, 0, 0), 0
			for {
				next, ok := c.Next(now, total)
				if !ok {
					break
				}
				if got := c.Move(next, total); got != move+1 {
					t.Fatalf("%s/%d: at %s jumped from %d to %d", spec, total, next, move, got)
				}
				if before := c.Move(next.Add(-time.Second), total); before != move {
					t.Fatalf("%s/%d: %s is not the first second of move %d", spec, total, next, move+1)
				}
				now, move = next, move+1
			}
			if move != total {
				t.Errorf("%s: the day ended on move %d of %d", spec, move, total)
			}
		}
	}
}
