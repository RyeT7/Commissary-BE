package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"commissary/internal/testsupport"
)

type videoDTO struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	Status     string  `json:"status"`
	Visibility string  `json:"visibility"`
	Views      int64   `json:"views"`
	Likes      int64   `json:"likes"`
	Liked      bool    `json:"liked"`
	Progress   float64 `json:"progress_seconds"`
	HasHLS     bool    `json:"has_hls"`
	Owned      bool    `json:"owned"`
	ChannelID  string  `json:"channel_id"`
}

func signup(t *testing.T, c *testsupport.Client, email string) {
	t.Helper()
	resp := c.PostJSON(t, "/v1/auth/signup", map[string]string{
		"email":        email,
		"password":     "password123",
		"channel_name": "Test Channel",
	})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("signup status = %d, want 201", resp.StatusCode)
	}
}

func uploadReady(t *testing.T, h *testsupport.Harness, c *testsupport.Client, opts testsupport.UploadOptions) videoDTO {
	t.Helper()
	resp := c.UploadVideoWith(t, opts)
	if resp.StatusCode != http.StatusAccepted {
		resp.Body.Close()
		t.Fatalf("upload status = %d, want 202", resp.StatusCode)
	}
	var created videoDTO
	c.DecodeJSON(t, resp, &created)
	if created.Status != "pending" {
		t.Fatalf("upload status field = %q, want pending", created.Status)
	}
	h.DrainJobs(t, context.Background())
	return created
}

func getVideo(t *testing.T, c *testsupport.Client, id string) (videoDTO, int) {
	t.Helper()
	resp := c.GetPath(t, "/v1/videos/"+id)
	if resp.StatusCode != http.StatusOK {
		status := resp.StatusCode
		resp.Body.Close()
		return videoDTO{}, status
	}
	var v videoDTO
	c.DecodeJSON(t, resp, &v)
	return v, http.StatusOK
}

func feed(t *testing.T, c *testsupport.Client, query string) []videoDTO {
	t.Helper()
	resp := c.GetPath(t, "/v1/videos"+query)
	var out []videoDTO
	c.DecodeJSON(t, resp, &out)
	return out
}

func TestUploadIsAsyncAndBecomesReady(t *testing.T) {
	pool := testsupport.RequireDB(t)
	h := testsupport.NewHarness(t, pool)
	c := testsupport.NewClient(t, h.Server.URL)

	signup(t, c, "flow@example.com")

	resp := c.UploadVideo(t, "Integration Video", "made by the harness", []byte("fake video bytes"), "")
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("upload status = %d, want 202 (processing is asynchronous)", resp.StatusCode)
	}
	var created videoDTO
	c.DecodeJSON(t, resp, &created)
	if created.ID == "" {
		t.Fatal("upload returned an empty id")
	}
	if created.Status != "pending" {
		t.Errorf("status = %q, want pending immediately after upload", created.Status)
	}

	if got := feed(t, c, ""); len(got) != 0 {
		t.Errorf("feed length = %d, want 0 while the video is still processing", len(got))
	}

	h.DrainJobs(t, context.Background())

	v, _ := getVideo(t, c, created.ID)
	if v.Status != "ready" {
		t.Errorf("status = %q, want ready after the worker ran", v.Status)
	}
	if got := feed(t, c, ""); len(got) != 1 {
		t.Fatalf("feed length = %d, want 1 once ready", len(got))
	}

	req, _ := http.NewRequest(http.MethodGet, h.Server.URL+"/v1/videos/"+created.ID+"/stream", nil)
	req.Header.Set("Range", "bytes=0-3")
	streamResp, err := c.Do(req)
	if err != nil {
		t.Fatalf("stream request: %v", err)
	}
	defer streamResp.Body.Close()
	if streamResp.StatusCode != http.StatusPartialContent {
		t.Fatalf("stream status = %d, want 206", streamResp.StatusCode)
	}
}

func TestReadingAVideoDoesNotInflateViews(t *testing.T) {
	pool := testsupport.RequireDB(t)
	h := testsupport.NewHarness(t, pool)
	c := testsupport.NewClient(t, h.Server.URL)

	signup(t, c, "views@example.com")
	created := uploadReady(t, h, c, testsupport.UploadOptions{Title: "Counted", Content: []byte("bytes")})

	for i := 0; i < 5; i++ {
		if _, status := getVideo(t, c, created.ID); status != http.StatusOK {
			t.Fatalf("get video = %d", status)
		}
	}
	if _, err := h.Reconciler.RollupViews(context.Background(), 100); err != nil {
		t.Fatalf("rollup: %v", err)
	}

	v, _ := getVideo(t, c, created.ID)
	if v.Views != 0 {
		t.Errorf("views = %d, want 0 (opening the page is not a view)", v.Views)
	}
}

func TestHeartbeatThresholdAndDedupe(t *testing.T) {
	pool := testsupport.RequireDB(t)
	h := testsupport.NewHarness(t, pool)
	c := testsupport.NewClient(t, h.Server.URL)

	signup(t, c, "heartbeat@example.com")
	created := uploadReady(t, h, c, testsupport.UploadOptions{Title: "Watched", Content: []byte("bytes")})

	beat := func(watched float64) {
		t.Helper()
		resp := c.PostJSON(t, "/v1/videos/"+created.ID+"/heartbeat", map[string]float64{
			"position_seconds": watched,
			"watched_seconds":  watched,
		})
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("heartbeat status = %d, want 204", resp.StatusCode)
		}
	}

	beat(2)
	if _, err := h.Reconciler.RollupViews(context.Background(), 100); err != nil {
		t.Fatalf("rollup: %v", err)
	}
	if v, _ := getVideo(t, c, created.ID); v.Views != 0 {
		t.Errorf("views = %d, want 0 for a 2s watch below the threshold", v.Views)
	}

	beat(30)
	beat(45)
	beat(60)
	if _, err := h.Reconciler.RollupViews(context.Background(), 100); err != nil {
		t.Fatalf("rollup: %v", err)
	}
	v, _ := getVideo(t, c, created.ID)
	if v.Views != 1 {
		t.Errorf("views = %d, want 1 (repeat heartbeats in one window are deduped)", v.Views)
	}
	if v.Progress != 60 {
		t.Errorf("progress = %v, want 60 (resume position follows the last heartbeat)", v.Progress)
	}
}

func TestPrivateAndUnlistedVisibility(t *testing.T) {
	pool := testsupport.RequireDB(t)
	h := testsupport.NewHarness(t, pool)
	owner := testsupport.NewClient(t, h.Server.URL)
	stranger := testsupport.NewClient(t, h.Server.URL)

	signup(t, owner, "owner@example.com")
	signup(t, stranger, "stranger@example.com")

	private := uploadReady(t, h, owner, testsupport.UploadOptions{
		Title: "Private", Visibility: "private", Content: []byte("secret"),
	})
	unlisted := uploadReady(t, h, owner, testsupport.UploadOptions{
		Title: "Unlisted", Visibility: "unlisted", Content: []byte("linkonly"),
	})
	public := uploadReady(t, h, owner, testsupport.UploadOptions{
		Title: "Public", Visibility: "public", Content: []byte("open"),
	})

	if _, status := getVideo(t, stranger, private.ID); status != http.StatusNotFound {
		t.Errorf("stranger reading a private video = %d, want 404", status)
	}
	if _, status := getVideo(t, owner, private.ID); status != http.StatusOK {
		t.Errorf("owner reading their own private video = %d, want 200", status)
	}
	if _, status := getVideo(t, stranger, unlisted.ID); status != http.StatusOK {
		t.Errorf("stranger opening an unlisted link = %d, want 200", status)
	}

	got := feed(t, stranger, "")
	if len(got) != 1 || got[0].ID != public.ID {
		t.Fatalf("feed = %d videos, want only the public one", len(got))
	}
}

func TestSearch(t *testing.T) {
	pool := testsupport.RequireDB(t)
	h := testsupport.NewHarness(t, pool)
	c := testsupport.NewClient(t, h.Server.URL)

	signup(t, c, "search@example.com")
	uploadReady(t, h, c, testsupport.UploadOptions{
		Title: "Sourdough baking basics", Description: "bread from scratch", Content: []byte("a"),
	})
	uploadReady(t, h, c, testsupport.UploadOptions{
		Title: "Rebuilding a carburettor", Description: "engine teardown", Content: []byte("b"),
	})

	got := feed(t, c, "?q=sourdough")
	if len(got) != 1 || got[0].Title != "Sourdough baking basics" {
		t.Fatalf("search for sourdough returned %d results, want the baking video", len(got))
	}

	if got := feed(t, c, "?q=engine"); len(got) != 1 {
		t.Errorf("search matches descriptions too: got %d results, want 1", len(got))
	}
	if got := feed(t, c, "?q=nothingmatchesthis"); len(got) != 0 {
		t.Errorf("search for a missing term returned %d results, want 0", len(got))
	}
}

func TestLikesAndSubscriptions(t *testing.T) {
	pool := testsupport.RequireDB(t)
	h := testsupport.NewHarness(t, pool)
	owner := testsupport.NewClient(t, h.Server.URL)
	fan := testsupport.NewClient(t, h.Server.URL)

	signup(t, owner, "creator@example.com")
	signup(t, fan, "fan@example.com")

	created := uploadReady(t, h, owner, testsupport.UploadOptions{Title: "Likeable", Content: []byte("x")})

	var count struct {
		Count int64 `json:"count"`
	}
	fan.DecodeJSON(t, fan.PostEmpty(t, "/v1/videos/"+created.ID+"/like"), &count)
	if count.Count != 1 {
		t.Fatalf("likes = %d, want 1", count.Count)
	}
	fan.DecodeJSON(t, fan.PostEmpty(t, "/v1/videos/"+created.ID+"/like"), &count)
	if count.Count != 1 {
		t.Errorf("likes = %d, want 1 (liking twice must not double count)", count.Count)
	}

	if v, _ := getVideo(t, fan, created.ID); !v.Liked {
		t.Error("liked flag should be true for the user who liked it")
	}
	if v, _ := getVideo(t, owner, created.ID); v.Liked {
		t.Error("liked flag should be false for a different user")
	}

	fan.DecodeJSON(t, fan.DeletePath(t, "/v1/videos/"+created.ID+"/like"), &count)
	if count.Count != 0 {
		t.Errorf("likes after unlike = %d, want 0", count.Count)
	}

	fan.DecodeJSON(t, fan.PostEmpty(t, "/v1/channels/"+created.ChannelID+"/subscribe"), &count)
	if count.Count != 1 {
		t.Fatalf("subscribers = %d, want 1", count.Count)
	}

	subs := feed(t, fan, "?feed=subscriptions")
	if len(subs) != 1 || subs[0].ID != created.ID {
		t.Fatalf("subscription feed = %d videos, want the creator's video", len(subs))
	}

	if got := feed(t, owner, "?feed=subscriptions"); len(got) != 0 {
		t.Errorf("owner subscribes to nobody, got %d videos", len(got))
	}
}

func TestUpdateAndDeleteRequireOwnership(t *testing.T) {
	pool := testsupport.RequireDB(t)
	h := testsupport.NewHarness(t, pool)
	owner := testsupport.NewClient(t, h.Server.URL)
	stranger := testsupport.NewClient(t, h.Server.URL)

	signup(t, owner, "owner2@example.com")
	signup(t, stranger, "stranger2@example.com")

	created := uploadReady(t, h, owner, testsupport.UploadOptions{Title: "Mine", Content: []byte("x")})

	resp := stranger.PatchJSON(t, "/v1/videos/"+created.ID, map[string]string{
		"title": "Hijacked", "visibility": "public",
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("stranger editing = %d, want 403", resp.StatusCode)
	}

	resp = stranger.DeletePath(t, "/v1/videos/"+created.ID)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("stranger deleting = %d, want 403", resp.StatusCode)
	}

	resp = owner.PatchJSON(t, "/v1/videos/"+created.ID, map[string]string{
		"title": "Renamed", "description": "new words", "visibility": "unlisted",
	})
	var updated videoDTO
	owner.DecodeJSON(t, resp, &updated)
	if updated.Title != "Renamed" || updated.Visibility != "unlisted" {
		t.Errorf("update returned %+v, want the renamed unlisted video", updated)
	}
	if got := feed(t, owner, ""); len(got) != 0 {
		t.Errorf("feed = %d, want 0 after the video became unlisted", len(got))
	}

	resp = owner.DeletePath(t, "/v1/videos/"+created.ID)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("owner deleting = %d, want 204", resp.StatusCode)
	}
	if _, status := getVideo(t, owner, created.ID); status != http.StatusNotFound {
		t.Errorf("reading a deleted video = %d, want 404", status)
	}

	h.DrainJobs(t, context.Background())
	if _, status := getVideo(t, owner, created.ID); status != http.StatusNotFound {
		t.Errorf("after purge, reading a deleted video = %d, want 404", status)
	}
}

func TestUploadIsIdempotent(t *testing.T) {
	pool := testsupport.RequireDB(t)
	h := testsupport.NewHarness(t, pool)
	c := testsupport.NewClient(t, h.Server.URL)

	signup(t, c, "idem@example.com")

	content := []byte("same content twice")
	const key = "integration-key-1"
	c.UploadVideo(t, "Once", "", content, key).Body.Close()

	resp := c.UploadVideo(t, "Once", "", content, key)
	if resp.Header.Get("Idempotent-Replayed") != "true" {
		t.Error("second upload with same key was not replayed")
	}
	resp.Body.Close()

	h.DrainJobs(t, context.Background())
	if got := feed(t, c, ""); len(got) != 1 {
		t.Fatalf("feed length = %d, want 1 (idempotency should dedupe the retry)", len(got))
	}
}

func TestUnauthenticatedUploadRejected(t *testing.T) {
	pool := testsupport.RequireDB(t)
	srv := testsupport.NewServer(t, pool)
	c := testsupport.NewClient(t, srv.URL)

	resp := c.UploadVideo(t, "nope", "", []byte("x"), "")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("upload without auth = %d, want 401", resp.StatusCode)
	}
}

func TestRateLimitRejectsAuthFlood(t *testing.T) {
	pool := testsupport.RequireDB(t)
	srv := testsupport.NewServer(t, pool)
	c := testsupport.NewClient(t, srv.URL)

	limited := false
	for i := 0; i < 25; i++ {
		resp := c.PostJSON(t, "/v1/auth/login", map[string]string{
			"email": "nobody@example.com", "password": "wrong-password",
		})
		status := resp.StatusCode
		retryAfter := resp.Header.Get("Retry-After")
		resp.Body.Close()
		if status == http.StatusTooManyRequests {
			if retryAfter == "" {
				t.Error("a 429 should carry a Retry-After header")
			}
			limited = true
			break
		}
	}
	if !limited {
		t.Error("repeated failed logins from one address were never rate limited")
	}
}

func TestMetricsEndpoint(t *testing.T) {
	pool := testsupport.RequireDB(t)
	srv := testsupport.NewServer(t, pool)
	c := testsupport.NewClient(t, srv.URL)

	c.GetPath(t, "/v1/videos").Body.Close()

	resp := c.GetPath(t, "/metrics")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("metrics status = %d, want 200", resp.StatusCode)
	}
	buf := make([]byte, 8192)
	n, _ := resp.Body.Read(buf)
	body := string(buf[:n])
	for _, want := range []string{
		"commissary_http_requests_total",
		`route="/v1/videos"`,
		"commissary_http_request_duration_seconds_bucket",
	} {
		if !contains(body, want) {
			t.Errorf("metrics output is missing %q", want)
		}
	}
}

func TestHealthz(t *testing.T) {
	pool := testsupport.RequireDB(t)
	srv := testsupport.NewServer(t, pool)
	c := testsupport.NewClient(t, srv.URL)

	resp := c.GetPath(t, "/healthz")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz = %d, want 200", resp.StatusCode)
	}
}

func contains(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}

var _ = json.Marshal
