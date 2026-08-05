package video

import (
	"testing"

	"commissary/internal/application/port"
	domain "commissary/internal/domain/video"
)

func TestResolveRangeFullContent(t *testing.T) {
	got, err := ResolveRange(port.ByteRange{Start: 0, End: -1}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if got.Start != 0 || got.End != 999 {
		t.Errorf("range = %d-%d, want 0-999", got.Start, got.End)
	}
}

func TestResolveRange(t *testing.T) {
	cases := []struct {
		name               string
		in                 port.ByteRange
		total              int64
		wantStart, wantEnd int64
	}{
		{"closed", port.ByteRange{Start: 0, End: 99}, 1000, 0, 99},
		{"open-ended", port.ByteRange{Start: 950, End: -1}, 1000, 950, 999},
		{"suffix", port.ByteRange{Start: -100, End: -1}, 1000, 900, 999},
		{"suffix-larger-than-file", port.ByteRange{Start: -5000, End: -1}, 1000, 0, 999},
		{"end-past-eof-clamps", port.ByteRange{Start: 10, End: 9999}, 1000, 10, 999},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ResolveRange(c.in, c.total)
			if err != nil {
				t.Fatal(err)
			}
			if got.Start != c.wantStart || got.End != c.wantEnd {
				t.Errorf("range = %d-%d, want %d-%d", got.Start, got.End, c.wantStart, c.wantEnd)
			}
		})
	}
}

func TestResolveRangeInvalid(t *testing.T) {
	if _, err := ResolveRange(port.ByteRange{Start: 2000, End: 3000}, 1000); err != domain.ErrInvalidRange {
		t.Errorf("want ErrInvalidRange for start past EOF, got %v", err)
	}
	if _, err := ResolveRange(port.ByteRange{Start: 0, End: 0}, 0); err != domain.ErrInvalidRange {
		t.Errorf("want ErrInvalidRange for empty blob, got %v", err)
	}
}

func TestCountsAsView(t *testing.T) {
	s := &Service{minWatch: defaultMinWatch}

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
			if got := s.countsAsView(v, c.watched); got != c.want {
				t.Errorf("countsAsView(%v, %v) = %v, want %v", c.duration, c.watched, got, c.want)
			}
		})
	}
}

func TestAssetMIME(t *testing.T) {
	cases := map[string]string{
		"master.m3u8":     "application/vnd.apple.mpegurl",
		"720p/index.m3u8": "application/vnd.apple.mpegurl",
		"720p/seg0001.ts": "video/mp2t",
		"720p/seg0001.m4s": "video/iso.segment",
		"captions.vtt":    "text/vtt",
		"mystery.bin":     "application/octet-stream",
	}
	for name, want := range cases {
		if got := AssetMIME(name); got != want {
			t.Errorf("AssetMIME(%q) = %q, want %q", name, got, want)
		}
	}
}
