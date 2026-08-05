package localfs

import (
	"context"
	"io"
	"sort"
	"strings"
	"testing"

	"commissary/internal/application/port"
	"commissary/internal/domain/video"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	return New(t.TempDir())
}

func put(t *testing.T, s *Store, key video.StorageKey, body string) {
	t.Helper()
	if _, err := s.Put(context.Background(), key, strings.NewReader(body), int64(len(body))); err != nil {
		t.Fatalf("put %s: %v", key, err)
	}
}

func TestPutGetNestedHLSKeys(t *testing.T) {
	s := newStore(t)
	put(t, s, "videos/abc/hls/720p/seg0001.ts", "segment-bytes")

	r, err := s.Get(context.Background(), "videos/abc/hls/720p/seg0001.ts")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer r.Close()
	got, _ := io.ReadAll(r)
	if string(got) != "segment-bytes" {
		t.Errorf("content = %q, want %q", got, "segment-bytes")
	}
}

func TestGetRangeReturnsOnlyTheRequestedSlice(t *testing.T) {
	s := newStore(t)
	put(t, s, "videos/abc/source", "0123456789")

	r, err := s.GetRange(context.Background(), "videos/abc/source", port.ByteRange{Start: 2, End: 5})
	if err != nil {
		t.Fatalf("get range: %v", err)
	}
	defer r.Close()
	got, _ := io.ReadAll(r)
	if string(got) != "2345" {
		t.Errorf("range content = %q, want %q", got, "2345")
	}
}

func TestListWalksThePrefix(t *testing.T) {
	s := newStore(t)
	put(t, s, "videos/abc/source", "src")
	put(t, s, "videos/abc/hls/master.m3u8", "master")
	put(t, s, "videos/abc/hls/720p/index.m3u8", "index")
	put(t, s, "videos/other/source", "elsewhere")

	keys, err := s.List(context.Background(), "videos/abc")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	got := make([]string, 0, len(keys))
	for _, k := range keys {
		got = append(got, string(k))
	}
	sort.Strings(got)

	want := []string{"videos/abc/hls/720p/index.m3u8", "videos/abc/hls/master.m3u8", "videos/abc/source"}
	if len(got) != len(want) {
		t.Fatalf("listed %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("listed[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestListOfMissingPrefixIsEmpty(t *testing.T) {
	s := newStore(t)
	keys, err := s.List(context.Background(), "videos/nothing-here")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(keys) != 0 {
		t.Errorf("listed %d keys for a missing prefix, want 0", len(keys))
	}
}

func TestDeletePrefixRemovesEveryRendition(t *testing.T) {
	s := newStore(t)
	put(t, s, "videos/abc/source", "src")
	put(t, s, "videos/abc/hls/720p/seg0001.ts", "seg")
	put(t, s, "videos/keep/source", "keep")

	if err := s.DeletePrefix(context.Background(), "videos/abc"); err != nil {
		t.Fatalf("delete prefix: %v", err)
	}

	if keys, _ := s.List(context.Background(), "videos/abc"); len(keys) != 0 {
		t.Errorf("%d blobs survived the purge, want 0", len(keys))
	}
	kept, err := s.Get(context.Background(), "videos/keep/source")
	if err != nil {
		t.Fatalf("purging one video deleted another's blobs: %v", err)
	}
	kept.Close()
}

func TestDeleteIsIdempotent(t *testing.T) {
	s := newStore(t)
	if err := s.Delete(context.Background(), "videos/never-existed"); err != nil {
		t.Errorf("deleting a missing blob should be a no-op, got %v", err)
	}
	if err := s.DeletePrefix(context.Background(), "videos/never-existed"); err != nil {
		t.Errorf("purging a missing prefix should be a no-op, got %v", err)
	}
}

func TestTraversalKeysAreRejected(t *testing.T) {
	s := newStore(t)
	for _, key := range []video.StorageKey{
		"../escape",
		"videos/../../escape",
		"..",
		"",
		`..\escape`,
	} {
		if _, err := s.Put(context.Background(), key, strings.NewReader("x"), 1); err == nil {
			t.Errorf("Put(%q) succeeded, want rejection", key)
		}
	}
}

func TestRedundantSegmentsNormalise(t *testing.T) {
	s := newStore(t)
	put(t, s, "videos/abc/hls/./720p//index.m3u8", "normalised")

	r, err := s.Get(context.Background(), "videos/abc/hls/720p/index.m3u8")
	if err != nil {
		t.Fatalf("a key with redundant segments should normalise inside the root: %v", err)
	}
	r.Close()
}

func TestSize(t *testing.T) {
	s := newStore(t)
	put(t, s, "videos/abc/source", "0123456789")
	n, err := s.Size(context.Background(), "videos/abc/source")
	if err != nil {
		t.Fatalf("size: %v", err)
	}
	if n != 10 {
		t.Errorf("size = %d, want 10", n)
	}
}
