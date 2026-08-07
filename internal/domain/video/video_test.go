package video

import "testing"

func TestPipelineTransitions(t *testing.T) {
	v := &Video{Status: StatusPending}

	if err := v.MarkReady(10, "k", nil); err != ErrInvalidTransition {
		t.Fatalf("pending -> ready should be rejected, got %v", err)
	}
	if err := v.MarkProcessing(); err != nil {
		t.Fatalf("pending -> processing: %v", err)
	}
	if err := v.MarkReady(10, "videos/1/hls/master.m3u8", []Rendition{{Name: "360p"}}); err != nil {
		t.Fatalf("processing -> ready: %v", err)
	}
	if !v.Playable() || !v.HasAdaptiveStream() {
		t.Error("a ready video with renditions should be playable and adaptive")
	}
	if err := v.MarkFailed("late failure"); err != ErrInvalidTransition {
		t.Errorf("ready -> failed should be rejected, got %v", err)
	}
}

func TestHasAdaptiveStreamIgnoresUnloadedRenditions(t *testing.T) {
	listLoaded := &Video{
		Status:            StatusReady,
		MasterPlaylistKey: "videos/1/hls/master.m3u8",
	}
	if !listLoaded.HasAdaptiveStream() {
		t.Error("a video whose renditions were not loaded must still report its ladder; list queries omit them")
	}

	noLadder := &Video{Status: StatusReady}
	if noLadder.HasAdaptiveStream() {
		t.Error("a video with no master playlist has no ladder")
	}
}

func TestFailedVideoCanBeRetried(t *testing.T) {
	v := &Video{Status: StatusPending}
	_ = v.MarkProcessing()
	if err := v.MarkFailed("ffmpeg exploded"); err != nil {
		t.Fatalf("processing -> failed: %v", err)
	}
	if err := v.MarkProcessing(); err != nil {
		t.Fatalf("failed -> processing should be allowed for retries, got %v", err)
	}
	if v.FailureReason != "" {
		t.Error("re-processing should clear the previous failure reason")
	}
}

func TestVisibility(t *testing.T) {
	const owner = "chan-owner"
	const other = "chan-other"

	cases := []struct {
		name       string
		visibility Visibility
		status     Status
		viewer     string
		want       bool
	}{
		{"public ready is visible to anyone", VisibilityPublic, StatusReady, other, true},
		{"private is hidden from others", VisibilityPrivate, StatusReady, other, false},
		{"private is visible to the owner", VisibilityPrivate, StatusReady, owner, true},
		{"unlisted is visible via direct link", VisibilityUnlisted, StatusReady, other, true},
		{"processing is hidden from others", VisibilityPublic, StatusProcessing, other, false},
		{"processing is visible to the owner", VisibilityPublic, StatusProcessing, owner, true},
		{"anonymous cannot see private", VisibilityPrivate, StatusReady, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := &Video{ChannelID: owner, Visibility: c.visibility, Status: c.status}
			if got := v.VisibleTo(c.viewer); got != c.want {
				t.Errorf("VisibleTo(%q) = %v, want %v", c.viewer, got, c.want)
			}
		})
	}
}

func TestDeletedVideoIsInvisibleEvenToOwner(t *testing.T) {
	now := struct{}{}
	_ = now
	v := &Video{ChannelID: "c1", Visibility: VisibilityPublic, Status: StatusReady}
	stamp := v.CreatedAt
	v.DeletedAt = &stamp
	if v.VisibleTo("c1") {
		t.Error("a soft-deleted video must not be visible to its owner")
	}
	if v.Listable() {
		t.Error("a soft-deleted video must not appear in listings")
	}
}

func TestListable(t *testing.T) {
	ready := &Video{Visibility: VisibilityPublic, Status: StatusReady}
	if !ready.Listable() {
		t.Error("public ready video should be listable")
	}
	unlisted := &Video{Visibility: VisibilityUnlisted, Status: StatusReady}
	if unlisted.Listable() {
		t.Error("unlisted video must not appear in the feed")
	}
}

func TestParseVisibility(t *testing.T) {
	for _, ok := range []string{"public", "unlisted", "private"} {
		if _, err := ParseVisibility(ok); err != nil {
			t.Errorf("ParseVisibility(%q) failed: %v", ok, err)
		}
	}
	if _, err := ParseVisibility("everyone"); err != ErrInvalidVisibility {
		t.Errorf("want ErrInvalidVisibility, got %v", err)
	}
}
