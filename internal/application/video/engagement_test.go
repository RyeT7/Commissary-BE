package video

import (
	"testing"

	domain "commissary/internal/domain/video"
)

func TestCountsAsView(t *testing.T) {
	e := &Engagement{minWatch: defaultMinWatch}

	cases := []struct {
		name     string
		duration float64
		watched  float64
		want     bool
	}{
		{"open-and-close does not count", 300, 0, false},
		{"below threshold does not count", 300, 4, false},
		{"at threshold counts", 300, 5, true},
		{"above threshold counts", 300, 90, true},
		{"short clip uses half its duration", 4, 2, true},
		{"short clip below half does not count", 4, 1, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := &domain.Video{DurationSeconds: c.duration}
			if got := e.countsAsView(v, c.watched); got != c.want {
				t.Errorf("countsAsView(%v, %v) = %v, want %v", c.duration, c.watched, got, c.want)
			}
		})
	}
}
