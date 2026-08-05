package http

import "testing"

func TestRouteLabelCollapsesIdentifiers(t *testing.T) {
	cases := map[string]string{
		"/healthz":                          "/healthz",
		"/metrics":                          "/metrics",
		"/v1/auth/login":                    "/v1/auth/login",
		"/v1/auth/me":                       "/v1/auth/me",
		"/v1/videos":                        "/v1/videos",
		"/v1/videos/abc123":                 "/v1/videos/{id}",
		"/v1/videos/abc123/stream":          "/v1/videos/{id}/stream",
		"/v1/videos/abc123/thumbnail":       "/v1/videos/{id}/thumbnail",
		"/v1/videos/abc123/heartbeat":       "/v1/videos/{id}/heartbeat",
		"/v1/videos/abc123/like":            "/v1/videos/{id}/like",
		"/v1/videos/abc/hls/master.m3u8":    "/v1/videos/{id}/hls",
		"/v1/videos/abc/hls/720p/seg001.ts": "/v1/videos/{id}/hls",
		"/v1/channels/xyz":                  "/v1/channels/{id}",
		"/v1/channels/xyz/subscribe":        "/v1/channels/{id}/subscribe",
	}
	for path, want := range cases {
		if got := routeLabel(path); got != want {
			t.Errorf("routeLabel(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestRouteLabelRejectsUnknownPaths(t *testing.T) {
	for _, path := range []string{
		"/v1/videos/abc/unknown",
		"/v1/auth/../../etc",
		"/v1/nope",
		"/random",
		"/v1/",
	} {
		if got := routeLabel(path); got != "other" {
			t.Errorf("routeLabel(%q) = %q, want \"other\" so metric cardinality stays bounded", path, got)
		}
	}
}
