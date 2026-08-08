package video

import (
	"path"
	"strings"

	"commissary/internal/application/port"
	domain "commissary/internal/domain/video"
)

func ResolveRange(rng port.ByteRange, total int64) (port.ByteRange, error) {
	resolved := rng
	if resolved.Start < 0 {
		n := -resolved.Start
		if n > total {
			n = total
		}
		resolved.Start = total - n
		resolved.End = total - 1
	}
	if resolved.End < 0 || resolved.End >= total {
		resolved.End = total - 1
	}
	if total == 0 || resolved.Start < 0 || resolved.Start > resolved.End {
		return port.ByteRange{}, domain.ErrInvalidRange
	}
	return resolved, nil
}

func AssetMIME(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".m3u8":
		return "application/vnd.apple.mpegurl"
	case ".ts":
		return "video/mp2t"
	case ".m4s":
		return "video/iso.segment"
	case ".mp4":
		return "video/mp4"
	case ".vtt":
		return "text/vtt"
	default:
		return "application/octet-stream"
	}
}
