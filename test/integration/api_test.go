package integration

import (
	"encoding/json"
	"net/http"
	"testing"

	"commissary/internal/testsupport"
)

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

func TestSignupUploadFeedStream(t *testing.T) {
	pool := testsupport.RequireDB(t)
	srv := testsupport.NewServer(t, pool)
	c := testsupport.NewClient(t, srv.URL)

	signup(t, c, "flow@example.com")

	resp := c.UploadVideo(t, "Integration Video", "made by the harness", []byte("fake video bytes"), "")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload status = %d, want 201", resp.StatusCode)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatalf("decode upload: %v", err)
	}
	resp.Body.Close()
	if created.ID == "" {
		t.Fatal("upload returned an empty id")
	}

	resp = c.GetPath(t, "/v1/videos")
	var feed []map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&feed); err != nil {
		t.Fatalf("decode feed: %v", err)
	}
	resp.Body.Close()
	if len(feed) != 1 {
		t.Fatalf("feed length = %d, want 1", len(feed))
	}

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/videos/"+created.ID+"/stream", nil)
	req.Header.Set("Range", "bytes=0-3")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("stream request: %v", err)
	}
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("stream status = %d, want 206", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestUploadIsIdempotent(t *testing.T) {
	pool := testsupport.RequireDB(t)
	srv := testsupport.NewServer(t, pool)
	c := testsupport.NewClient(t, srv.URL)

	signup(t, c, "idem@example.com")

	content := []byte("same content twice")
	const key = "integration-key-1"
	c.UploadVideo(t, "Once", "", content, key).Body.Close()

	resp := c.UploadVideo(t, "Once", "", content, key)
	if resp.Header.Get("Idempotent-Replayed") != "true" {
		t.Error("second upload with same key was not replayed")
	}
	resp.Body.Close()

	resp = c.GetPath(t, "/v1/videos")
	var feed []map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&feed); err != nil {
		t.Fatalf("decode feed: %v", err)
	}
	resp.Body.Close()
	if len(feed) != 1 {
		t.Fatalf("feed length = %d, want 1 (idempotency should dedupe the retry)", len(feed))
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
