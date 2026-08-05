package testsupport

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/textproto"
	"testing"
)

type Client struct {
	*http.Client
	BaseURL string
}

func NewClient(t *testing.T, baseURL string) *Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}
	return &Client{Client: &http.Client{Jar: jar}, BaseURL: baseURL}
}

func (c *Client) PostJSON(t *testing.T, path string, body any) *http.Response {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, c.BaseURL+path, bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	return resp
}

func (c *Client) GetPath(t *testing.T, path string) *http.Response {
	t.Helper()
	resp, err := c.Get(c.BaseURL + path)
	if err != nil {
		t.Fatalf("get %s: %v", path, err)
	}
	return resp
}

func (c *Client) send(t *testing.T, method, path string, body any) *http.Response {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, c.BaseURL+path, reader)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	return resp
}

func (c *Client) PatchJSON(t *testing.T, path string, body any) *http.Response {
	t.Helper()
	return c.send(t, http.MethodPatch, path, body)
}

func (c *Client) DeletePath(t *testing.T, path string) *http.Response {
	t.Helper()
	return c.send(t, http.MethodDelete, path, nil)
}

func (c *Client) PostEmpty(t *testing.T, path string) *http.Response {
	t.Helper()
	return c.send(t, http.MethodPost, path, nil)
}

func (c *Client) DecodeJSON(t *testing.T, resp *http.Response, into any) {
	t.Helper()
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
		t.Fatalf("decode response: %v", err)
	}
}

type UploadOptions struct {
	Title          string
	Description    string
	Visibility     string
	Content        []byte
	IdempotencyKey string
}

func (c *Client) UploadVideo(t *testing.T, title, description string, content []byte, idempotencyKey string) *http.Response {
	t.Helper()
	return c.UploadVideoWith(t, UploadOptions{
		Title:          title,
		Description:    description,
		Content:        content,
		IdempotencyKey: idempotencyKey,
	})
}

func (c *Client) UploadVideoWith(t *testing.T, opts UploadOptions) *http.Response {
	t.Helper()
	title, description, content, idempotencyKey := opts.Title, opts.Description, opts.Content, opts.IdempotencyKey
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)

	hdr := textproto.MIMEHeader{}
	hdr.Set("Content-Disposition", `form-data; name="video"; filename="test.mp4"`)
	hdr.Set("Content-Type", "video/mp4")
	part, err := mw.CreatePart(hdr)
	if err != nil {
		t.Fatalf("create video part: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("write video content: %v", err)
	}
	_ = mw.WriteField("title", title)
	_ = mw.WriteField("description", description)
	if opts.Visibility != "" {
		_ = mw.WriteField("visibility", opts.Visibility)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req, err := http.NewRequest(http.MethodPost, c.BaseURL+"/v1/videos", &buf)
	if err != nil {
		t.Fatalf("build upload request: %v", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("do upload: %v", err)
	}
	return resp
}
