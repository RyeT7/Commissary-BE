package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	videoapp "commissary/internal/application/video"
	domainvideo "commissary/internal/domain/video"
)

func (h *Handler) upload(w http.ResponseWriter, r *http.Request) {
	user, channel, ok := h.requireChannel(w, r)
	if !ok {
		return
	}
	if !h.allow(w, r, "upload:"+string(user.ID), uploadPolicy) {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, h.opts.MaxUploadBytes)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "upload too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "invalid multipart form", http.StatusBadRequest)
		return
	}

	file, header, err := r.FormFile("video")
	if err != nil {
		http.Error(w, "video file required", http.StatusBadRequest)
		return
	}
	defer file.Close()

	mimeType := header.Header.Get("Content-Type")
	if !strings.HasPrefix(mimeType, "video/") {
		http.Error(w, "the video must be a video/* file", http.StatusUnsupportedMediaType)
		return
	}

	visibility := domainvideo.VisibilityPublic
	if raw := strings.TrimSpace(r.FormValue("visibility")); raw != "" {
		parsed, err := domainvideo.ParseVisibility(raw)
		if err != nil {
			h.writeError(w, err)
			return
		}
		visibility = parsed
	}

	cmd := videoapp.UploadCommand{
		ChannelID:   string(channel.ID),
		Title:       strings.TrimSpace(r.FormValue("title")),
		Description: strings.TrimSpace(r.FormValue("description")),
		Visibility:  visibility,
		MIMEType:    mimeType,
		Size:        header.Size,
		Content:     file,
	}

	if thumb, thumbHeader, err := r.FormFile("thumbnail"); err == nil {
		defer thumb.Close()
		thumbMIME := thumbHeader.Header.Get("Content-Type")
		if !strings.HasPrefix(thumbMIME, "image/") {
			http.Error(w, "the thumbnail must be an image/* file", http.StatusUnsupportedMediaType)
			return
		}
		cmd.Thumbnail = thumb
		cmd.ThumbnailMIME = thumbMIME
	}

	v, err := h.videos.Catalog.Upload(r.Context(), cmd)
	if err != nil {
		h.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, videoDTO(v, channel, string(channel.ID)))
}

func (h *Handler) feed(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if q := r.URL.Query().Get("limit"); q != "" {
		if n, err := strconv.Atoi(q); err == nil {
			limit = n
		}
	}
	viewer := h.viewer(r)

	var (
		videos []*domainvideo.Video
		err    error
	)
	if r.URL.Query().Get("feed") == "subscriptions" {
		if viewer.UserID == "" {
			http.Error(w, "not authenticated", http.StatusUnauthorized)
			return
		}
		videos, err = h.videos.Catalog.Subscriptions(r.Context(), viewer.UserID, limit)
	} else {
		videos, err = h.videos.Catalog.Feed(r.Context(), r.URL.Query().Get("q"), limit)
	}
	if err != nil {
		h.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h.videoListDTO(r, videos, viewer.ChannelID))
}

func (h *Handler) getVideo(w http.ResponseWriter, r *http.Request) {
	id := domainvideo.ID(r.PathValue("id"))
	viewer := h.viewer(r)
	detail, err := h.videos.Catalog.Get(r.Context(), id, viewer)
	if err != nil {
		h.writeError(w, err)
		return
	}
	channel := h.lookupChannel(r, detail.Video.ChannelID)
	dto := videoDTO(detail.Video, channel, viewer.ChannelID)
	dto.Liked = detail.Liked
	dto.Progress = detail.Progress
	writeJSON(w, http.StatusOK, dto)
}

type updateVideoRequest struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Visibility  string `json:"visibility"`
}

func (h *Handler) updateVideo(w http.ResponseWriter, r *http.Request) {
	user, channel, ok := h.requireChannel(w, r)
	if !ok {
		return
	}
	if !h.allow(w, r, "write:"+string(user.ID), writePolicy) {
		return
	}
	var req updateVideoRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	v, err := h.videos.Catalog.Update(r.Context(), domainvideo.ID(r.PathValue("id")), videoapp.UpdateCommand{
		Title:       strings.TrimSpace(req.Title),
		Description: strings.TrimSpace(req.Description),
		Visibility:  domainvideo.Visibility(req.Visibility),
	}, videoapp.Viewer{UserID: user.ID, ChannelID: string(channel.ID)})
	if err != nil {
		h.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, videoDTO(v, channel, string(channel.ID)))
}

func (h *Handler) deleteVideo(w http.ResponseWriter, r *http.Request) {
	user, channel, ok := h.requireChannel(w, r)
	if !ok {
		return
	}
	if !h.allow(w, r, "write:"+string(user.ID), writePolicy) {
		return
	}
	err := h.videos.Catalog.Delete(r.Context(), domainvideo.ID(r.PathValue("id")),
		videoapp.Viewer{UserID: user.ID, ChannelID: string(channel.ID)})
	if err != nil {
		h.writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type heartbeatRequest struct {
	Position       float64 `json:"position_seconds"`
	WatchedSeconds float64 `json:"watched_seconds"`
}

func (h *Handler) heartbeat(w http.ResponseWriter, r *http.Request) {
	viewer := h.viewer(r)
	if !h.allow(w, r, "heartbeat:"+viewer.Hash, heartbeatPolicy) {
		return
	}
	var req heartbeatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	err := h.videos.Engagement.Heartbeat(r.Context(), videoapp.HeartbeatCommand{
		VideoID:        domainvideo.ID(r.PathValue("id")),
		Position:       req.Position,
		WatchedSeconds: req.WatchedSeconds,
	}, viewer)
	if err != nil {
		h.writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) like(w http.ResponseWriter, r *http.Request) { h.toggleLike(w, r, true) }

func (h *Handler) unlike(w http.ResponseWriter, r *http.Request) { h.toggleLike(w, r, false) }

func (h *Handler) toggleLike(w http.ResponseWriter, r *http.Request, on bool) {
	user, channel, ok := h.requireChannel(w, r)
	if !ok {
		return
	}
	if !h.allow(w, r, "write:"+string(user.ID), writePolicy) {
		return
	}
	count, err := h.videos.Engagement.Like(r.Context(), domainvideo.ID(r.PathValue("id")),
		videoapp.Viewer{UserID: user.ID, ChannelID: string(channel.ID)}, on)
	if err != nil {
		h.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, countResponse{Count: count})
}
