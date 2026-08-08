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

func TestViewerHashingIsStableAndSalted(t *testing.T) {
	h := NewViewerHasher("salt-a")
	other := NewViewerHasher("salt-b")

	signedIn := ViewerIdentity{UserID: "user-1"}
	if h.Viewer(signedIn).Hash != h.Viewer(signedIn).Hash {
		t.Error("the same identity must hash to the same value, or view dedupe breaks")
	}
	if h.Viewer(signedIn).Hash == other.Viewer(signedIn).Hash {
		t.Error("a different salt must produce a different hash")
	}

	anon := ViewerIdentity{IP: "203.0.113.7", UserAgent: "curl/8"}
	if h.Viewer(anon).Hash == h.Viewer(signedIn).Hash {
		t.Error("anonymous and signed-in identities must not collide")
	}
	if h.Viewer(anon).Hash == "" {
		t.Error("anonymous viewers still need a hash so their views can be deduped")
	}
}
