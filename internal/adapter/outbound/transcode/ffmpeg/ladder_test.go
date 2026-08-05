package ffmpeg

import "testing"

func TestSelectRungsNeverUpscales(t *testing.T) {
	rungs := SelectRungs(DefaultLadder, 480)
	if len(rungs) != 3 {
		t.Fatalf("got %d rungs, want 3 (240p, 360p, 480p)", len(rungs))
	}
	for _, r := range rungs {
		if r.Height > 480 {
			t.Errorf("rung %s (%dp) upscales beyond the 480p source", r.Name, r.Height)
		}
	}
}

func TestSelectRungsAlwaysReturnsAtLeastOne(t *testing.T) {
	if got := len(SelectRungs(DefaultLadder, 120)); got != 1 {
		t.Errorf("a source shorter than the lowest rung should still get 1 rendition, got %d", got)
	}
	if got := len(SelectRungs(DefaultLadder, 0)); got != 1 {
		t.Errorf("an unprobed height should fall back to 1 rendition, got %d", got)
	}
}

func TestSelectRungsFullLadder(t *testing.T) {
	if got := len(SelectRungs(DefaultLadder, 2160)); got != len(DefaultLadder) {
		t.Errorf("a 4K source should use the whole ladder, got %d rungs", got)
	}
}

func TestBuildArgsIncludesEveryRendition(t *testing.T) {
	rungs := SelectRungs(DefaultLadder, 720)
	args := buildArgs("src.mp4", "out", rungs, probeResult{Width: 1280, Height: 720, HasAudio: true}, 6)

	joined := ""
	for _, a := range args {
		joined += a + " "
	}
	for _, r := range rungs {
		if !contains(joined, "name:"+r.Name) {
			t.Errorf("var_stream_map is missing rendition %s", r.Name)
		}
	}
	if !contains(joined, "-hls_playlist_type vod ") {
		t.Error("HLS output should be a VOD playlist")
	}
}

func TestBuildArgsSkipsAudioMapsWhenSourceHasNoAudio(t *testing.T) {
	rungs := SelectRungs(DefaultLadder, 360)
	args := buildArgs("src.mp4", "out", rungs, probeResult{Width: 640, Height: 360}, 6)
	for _, a := range args {
		if a == "a:0" {
			t.Fatal("a silent source must not be mapped to an audio stream")
		}
	}
}

func contains(haystack, needle string) bool {
	return len(haystack) >= len(needle) && indexOf(haystack, needle) >= 0
}

func indexOf(haystack, needle string) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}
