package http

import "strings"

var videoSubroutes = map[string]bool{
	"stream": true, "thumbnail": true, "heartbeat": true, "like": true, "hls": true,
}

func routeLabel(path string) string {
	switch path {
	case "/healthz", "/metrics":
		return path
	}
	trimmed := strings.Trim(strings.TrimPrefix(path, "/v1"), "/")
	if trimmed == "" {
		return "other"
	}
	segs := strings.Split(trimmed, "/")

	switch segs[0] {
	case "auth":
		if len(segs) == 2 {
			switch segs[1] {
			case "signup", "login", "logout", "me":
				return "/v1/auth/" + segs[1]
			}
		}
	case "videos":
		switch len(segs) {
		case 1:
			return "/v1/videos"
		case 2:
			return "/v1/videos/{id}"
		default:
			if videoSubroutes[segs[2]] {
				return "/v1/videos/{id}/" + segs[2]
			}
		}
	case "channels":
		switch len(segs) {
		case 2:
			return "/v1/channels/{id}"
		case 3:
			if segs[2] == "subscribe" {
				return "/v1/channels/{id}/subscribe"
			}
		}
	}
	return "other"
}
