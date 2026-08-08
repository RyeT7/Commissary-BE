package http

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"commissary/internal/application/port"
	domainvideo "commissary/internal/domain/video"
)

func (h *Handler) stream(w http.ResponseWriter, r *http.Request) {
	id := domainvideo.ID(r.PathValue("id"))
	rng, err := parseRange(r.Header.Get("Range"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusRequestedRangeNotSatisfiable)
		return
	}
	result, err := h.videos.Playback.Stream(r.Context(), id, rng, h.viewer(r))
	if err != nil {
		if errors.Is(err, domainvideo.ErrInvalidRange) {
			http.Error(w, err.Error(), http.StatusRequestedRangeNotSatisfiable)
			return
		}
		h.writeError(w, err)
		return
	}
	defer result.Content.Close()

	w.Header().Set("Accept-Ranges", "bytes")
	if ct := result.Video.MIMEType; ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Content-Length", strconv.FormatInt(result.ContentLength, 10))
	if result.Range != nil {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", result.Range.Start, result.Range.End, result.TotalSize))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.WriteHeader(http.StatusOK)
	}
	_, _ = io.Copy(w, result.Content)
}

func (h *Handler) hlsAsset(w http.ResponseWriter, r *http.Request) {
	asset, err := h.videos.Playback.OpenHLSAsset(r.Context(), domainvideo.ID(r.PathValue("id")),
		r.PathValue("path"), h.viewer(r))
	if err != nil {
		h.writeError(w, err)
		return
	}
	defer asset.Content.Close()

	w.Header().Set("Content-Type", asset.MIMEType)
	if strings.HasSuffix(r.PathValue("path"), ".m3u8") {
		w.Header().Set("Cache-Control", "public, max-age=60")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, asset.Content)
}

func (h *Handler) thumbnail(w http.ResponseWriter, r *http.Request) {
	id := domainvideo.ID(r.PathValue("id"))
	detail, err := h.videos.Catalog.Get(r.Context(), id, h.viewer(r))
	if err != nil {
		h.writeError(w, err)
		return
	}
	reader, mime, err := h.videos.Playback.OpenThumbnail(r.Context(), detail.Video)
	if err != nil {
		http.Error(w, "no thumbnail", http.StatusNotFound)
		return
	}
	defer reader.Close()
	if mime == "" {
		mime = "image/jpeg"
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = io.Copy(w, reader)
}

func parseRange(header string) (*port.ByteRange, error) {
	if header == "" {
		return nil, nil
	}
	const prefix = "bytes="
	if !strings.HasPrefix(header, prefix) {
		return nil, errors.New("unsupported range unit")
	}
	spec := strings.TrimPrefix(header, prefix)
	if strings.Contains(spec, ",") {
		return nil, errors.New("multiple ranges not supported")
	}
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return nil, errors.New("malformed range")
	}
	startStr, endStr := parts[0], parts[1]
	if startStr == "" {
		n, err := strconv.ParseInt(endStr, 10, 64)
		if err != nil || n <= 0 {
			return nil, errors.New("malformed range")
		}
		return &port.ByteRange{Start: -n, End: -1}, nil
	}
	start, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil || start < 0 {
		return nil, errors.New("malformed range")
	}
	if endStr == "" {
		return &port.ByteRange{Start: start, End: -1}, nil
	}
	end, err := strconv.ParseInt(endStr, 10, 64)
	if err != nil || end < start {
		return nil, errors.New("malformed range")
	}
	return &port.ByteRange{Start: start, End: end}, nil
}
