package http

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	authapp "commissary/internal/application/auth"
	channelapp "commissary/internal/application/channel"
	"commissary/internal/application/port"
	"commissary/internal/application/ratelimit"
	videoapp "commissary/internal/application/video"
	"commissary/internal/domain/account"
	domainvideo "commissary/internal/domain/video"
	"commissary/internal/metrics"
)

const sessionCookie = "session"

var (
	authPolicy      = ratelimit.Policy{Capacity: 10, RefillPerSec: 10.0 / 60}
	uploadPolicy    = ratelimit.Policy{Capacity: 5, RefillPerSec: 20.0 / 3600}
	heartbeatPolicy = ratelimit.Policy{Capacity: 20, RefillPerSec: 1}
	writePolicy     = ratelimit.Policy{Capacity: 30, RefillPerSec: 30.0 / 60}
)

type Options struct {
	AllowedOrigin  string
	SecureCookies  bool
	MaxUploadBytes int64
	Health         func(ctx context.Context) error
	IsUnavailable  func(error) bool
	Idempotency    port.IdempotencyStore
	Limiter        *ratelimit.Limiter
	Metrics        *metrics.Registry
	ViewSalt       string
}

type Handler struct {
	auth     *authapp.Service
	videos   *videoapp.Service
	channels *channelapp.Service
	opts     Options
}

func NewHandler(auth *authapp.Service, videos *videoapp.Service, channels *channelapp.Service, opts Options) *Handler {
	if opts.Health == nil {
		opts.Health = func(context.Context) error { return nil }
	}
	if opts.IsUnavailable == nil {
		opts.IsUnavailable = func(error) bool { return false }
	}
	if opts.MaxUploadBytes <= 0 {
		opts.MaxUploadBytes = 2 << 30
	}
	return &Handler{auth: auth, videos: videos, channels: channels, opts: opts}
}

func (h *Handler) Routes() http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("POST /auth/signup", h.signup)
	api.HandleFunc("POST /auth/login", h.login)
	api.HandleFunc("POST /auth/logout", h.logout)
	api.HandleFunc("GET /auth/me", h.me)

	api.HandleFunc("POST /videos", h.upload)
	api.HandleFunc("GET /videos", h.feed)
	api.HandleFunc("GET /videos/{id}", h.getVideo)
	api.HandleFunc("PATCH /videos/{id}", h.updateVideo)
	api.HandleFunc("DELETE /videos/{id}", h.deleteVideo)
	api.HandleFunc("POST /videos/{id}/heartbeat", h.heartbeat)
	api.HandleFunc("POST /videos/{id}/like", h.like)
	api.HandleFunc("DELETE /videos/{id}/like", h.unlike)
	api.HandleFunc("GET /videos/{id}/stream", h.stream)
	api.HandleFunc("GET /videos/{id}/hls/{path...}", h.hlsAsset)
	api.HandleFunc("GET /videos/{id}/thumbnail", h.thumbnail)

	api.HandleFunc("GET /channels/{id}", h.channelPage)
	api.HandleFunc("POST /channels/{id}/subscribe", h.subscribe)
	api.HandleFunc("DELETE /channels/{id}/subscribe", h.unsubscribe)

	root := http.NewServeMux()
	root.HandleFunc("GET /healthz", h.healthz)
	root.HandleFunc("GET /metrics", h.metrics)
	root.Handle("/v1/", http.StripPrefix("/v1", api))

	return recoverMW(h.metricsMW(logMW(h.corsMW(h.idempotencyMW(root)))))
}

func (h *Handler) idempotencyMW(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("Idempotency-Key")
		if h.opts.Idempotency == nil || r.Method != http.MethodPost || key == "" {
			next.ServeHTTP(w, r)
			return
		}

		scope := idempotencyScope(r)
		rec, found, err := h.opts.Idempotency.Begin(r.Context(), key, scope)
		if err != nil {
			if h.opts.IsUnavailable(err) {
				http.Error(w, "service unavailable", http.StatusServiceUnavailable)
			} else {
				http.Error(w, "internal error", http.StatusInternalServerError)
			}
			return
		}

		if found {
			if rec.Scope != scope {
				http.Error(w, "idempotency key already used", http.StatusConflict)
				return
			}
			if !rec.Completed {
				http.Error(w, "a request with this idempotency key is still in progress", http.StatusConflict)
				return
			}
			w.Header().Set("Idempotent-Replayed", "true")
			if len(rec.Body) > 0 {
				w.Header().Set("Content-Type", "application/json")
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(rec.Body)))
			w.WriteHeader(rec.Status)
			_, _ = w.Write(rec.Body)
			return
		}

		cap := &captureWriter{ResponseWriter: w}
		next.ServeHTTP(cap, r)
		status := cap.status
		if status == 0 {
			status = http.StatusOK
		}
		if status >= 500 {
			_ = h.opts.Idempotency.Discard(r.Context(), key)
		} else {
			_ = h.opts.Idempotency.Complete(r.Context(), key, status, cap.body.Bytes())
		}
		w.Header().Set("Content-Length", strconv.Itoa(cap.body.Len()))
		w.WriteHeader(status)
		_, _ = w.Write(cap.body.Bytes())
	})
}

func idempotencyScope(r *http.Request) string {
	if c, err := r.Cookie(sessionCookie); err == nil {
		sum := sha256.Sum256([]byte(c.Value))
		return hex.EncodeToString(sum[:])
	}
	return "anon"
}

type captureWriter struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
	wrote  bool
}

func (c *captureWriter) WriteHeader(code int) {
	if !c.wrote {
		c.status = code
		c.wrote = true
	}
}

func (c *captureWriter) Write(b []byte) (int, error) {
	if !c.wrote {
		c.status = http.StatusOK
		c.wrote = true
	}
	return c.body.Write(b)
}

func recoverMW(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				slog.Error("panic recovered", "err", v, "path", r.URL.Path)
				http.Error(w, "internal error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	n, err := s.ResponseWriter.Write(b)
	s.bytes += int64(n)
	return n, err
}

func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func logMW(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		slog.Info("request",
			"method", r.Method, "path", r.URL.Path,
			"status", rec.status, "dur", time.Since(start).String())
	})
}

func (h *Handler) metricsMW(next http.Handler) http.Handler {
	if h.opts.Metrics == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		route := routeLabel(r.URL.Path)
		elapsed := time.Since(start).Seconds()
		h.opts.Metrics.CounterInc("commissary_http_requests_total", "Total HTTP requests.",
			[]string{"method", "route", "status"},
			[]string{r.Method, route, strconv.Itoa(rec.status)})
		h.opts.Metrics.Observe("commissary_http_request_duration_seconds", "HTTP request latency.",
			[]string{"method", "route"}, []string{r.Method, route}, elapsed)
		h.opts.Metrics.CounterAdd("commissary_http_response_bytes_total", "Bytes written to HTTP responses.",
			[]string{"route"}, []string{route}, float64(rec.bytes))
	})
}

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

func (h *Handler) corsMW(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", h.opts.AllowedOrigin)
		w.Header().Set("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Range, Idempotency-Key")
		w.Header().Set("Access-Control-Expose-Headers", "Content-Range, Content-Length, Accept-Ranges, Retry-After, Idempotent-Replayed")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *Handler) allow(w http.ResponseWriter, r *http.Request, key string, p ratelimit.Policy) bool {
	if h.opts.Limiter == nil {
		return true
	}
	decision, err := h.opts.Limiter.Allow(r.Context(), key, p)
	if err != nil {
		slog.Warn("rate limiter unavailable; allowing request", "err", err)
		return true
	}
	if decision.Allowed {
		return true
	}
	if h.opts.Metrics != nil {
		h.opts.Metrics.CounterInc("commissary_rate_limited_total", "Requests rejected by the rate limiter.",
			[]string{"route"}, []string{routeLabel(r.URL.Path)})
	}
	w.Header().Set("Retry-After", strconv.Itoa(int(decision.RetryAfter.Seconds()+0.999)))
	http.Error(w, "too many requests", http.StatusTooManyRequests)
	return false
}

func (h *Handler) healthz(w http.ResponseWriter, r *http.Request) {
	if err := h.opts.Health(r.Context()); err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write([]byte("ok"))
}

func (h *Handler) metrics(w http.ResponseWriter, r *http.Request) {
	if h.opts.Metrics == nil {
		http.Error(w, "metrics disabled", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	if err := h.opts.Metrics.WritePrometheus(w); err != nil {
		slog.Warn("metrics write failed", "err", err)
	}
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (h *Handler) requireUser(w http.ResponseWriter, r *http.Request) (*account.User, bool) {
	user, err := h.currentUser(r)
	if err != nil {
		if h.opts.IsUnavailable(err) {
			http.Error(w, "service unavailable", http.StatusServiceUnavailable)
			return nil, false
		}
		http.Error(w, "not authenticated", http.StatusUnauthorized)
		return nil, false
	}
	if user == nil {
		http.Error(w, "not authenticated", http.StatusUnauthorized)
		return nil, false
	}
	return user, true
}

func (h *Handler) currentUser(r *http.Request) (*account.User, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil, nil
	}
	return h.auth.Authenticate(r.Context(), c.Value)
}

func (h *Handler) viewer(r *http.Request) videoapp.Viewer {
	v := videoapp.Viewer{}
	user, err := h.currentUser(r)
	if err == nil && user != nil {
		v.UserID = user.ID
		if c, err := h.channels.GetByUser(r.Context(), user.ID); err == nil {
			v.ChannelID = string(c.ID)
		}
		v.Hash = h.viewerHash("u:" + string(user.ID))
		return v
	}
	v.Hash = h.viewerHash("a:" + clientIP(r) + "|" + r.UserAgent())
	return v
}

func (h *Handler) viewerHash(identity string) string {
	sum := sha256.Sum256([]byte(h.opts.ViewSalt + "|" + identity))
	return hex.EncodeToString(sum[:16])
}

func (h *Handler) requireChannel(w http.ResponseWriter, r *http.Request) (*account.User, *account.Channel, bool) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return nil, nil, false
	}
	channel, err := h.channels.GetByUser(r.Context(), user.ID)
	if err != nil {
		h.writeError(w, err)
		return nil, nil, false
	}
	return user, channel, true
}

func (h *Handler) setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   h.opts.SecureCookies,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(30 * 24 * time.Hour),
	})
}

func (h *Handler) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   h.opts.SecureCookies,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

type signupRequest struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	ChannelName string `json:"channel_name"`
}

func (h *Handler) signup(w http.ResponseWriter, r *http.Request) {
	if !h.allow(w, r, "auth:"+clientIP(r), authPolicy) {
		return
	}
	var req signupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	user, channel, token, err := h.auth.Signup(r.Context(), authapp.SignupCommand{
		Email:       req.Email,
		Password:    req.Password,
		ChannelName: req.ChannelName,
	})
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.setSessionCookie(w, token)
	writeJSON(w, http.StatusCreated, sessionDTO(user, channel))
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	if !h.allow(w, r, "auth:"+clientIP(r), authPolicy) {
		return
	}
	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	token, err := h.auth.Login(r.Context(), req.Email, req.Password)
	if err != nil {
		h.writeError(w, err)
		return
	}
	user, err := h.auth.Authenticate(r.Context(), token)
	if err != nil {
		h.writeError(w, err)
		return
	}
	channel, err := h.channels.GetByUser(r.Context(), user.ID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.setSessionCookie(w, token)
	writeJSON(w, http.StatusOK, sessionDTO(user, channel))
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		_ = h.auth.Logout(r.Context(), c.Value)
	}
	h.clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	user, channel, ok := h.requireChannel(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, sessionDTO(user, channel))
}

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

	v, err := h.videos.Upload(r.Context(), cmd)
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
		videos, err = h.videos.Subscriptions(r.Context(), viewer.UserID, limit)
	} else {
		videos, err = h.videos.Feed(r.Context(), r.URL.Query().Get("q"), limit)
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
	detail, err := h.videos.Get(r.Context(), id, viewer)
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
	v, err := h.videos.Update(r.Context(), domainvideo.ID(r.PathValue("id")), videoapp.UpdateCommand{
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
	err := h.videos.Delete(r.Context(), domainvideo.ID(r.PathValue("id")),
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
	err := h.videos.Heartbeat(r.Context(), videoapp.HeartbeatCommand{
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
	count, err := h.videos.Like(r.Context(), domainvideo.ID(r.PathValue("id")),
		videoapp.Viewer{UserID: user.ID, ChannelID: string(channel.ID)}, on)
	if err != nil {
		h.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, countResponse{Count: count})
}

func (h *Handler) subscribe(w http.ResponseWriter, r *http.Request) { h.toggleSubscribe(w, r, true) }

func (h *Handler) unsubscribe(w http.ResponseWriter, r *http.Request) { h.toggleSubscribe(w, r, false) }

func (h *Handler) toggleSubscribe(w http.ResponseWriter, r *http.Request, on bool) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}
	if !h.allow(w, r, "write:"+string(user.ID), writePolicy) {
		return
	}
	count, err := h.channels.Subscribe(r.Context(), user.ID, account.ChannelID(r.PathValue("id")), on)
	if err != nil {
		h.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, countResponse{Count: count})
}

func (h *Handler) stream(w http.ResponseWriter, r *http.Request) {
	id := domainvideo.ID(r.PathValue("id"))
	rng, err := parseRange(r.Header.Get("Range"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusRequestedRangeNotSatisfiable)
		return
	}
	result, err := h.videos.Stream(r.Context(), id, rng, h.viewer(r))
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
	asset, err := h.videos.OpenHLSAsset(r.Context(), domainvideo.ID(r.PathValue("id")),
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
	detail, err := h.videos.Get(r.Context(), id, h.viewer(r))
	if err != nil {
		h.writeError(w, err)
		return
	}
	reader, mime, err := h.videos.OpenThumbnail(r.Context(), detail.Video)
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

func (h *Handler) channelPage(w http.ResponseWriter, r *http.Request) {
	id := account.ChannelID(r.PathValue("id"))
	c, err := h.channels.Get(r.Context(), id)
	if err != nil {
		h.writeError(w, err)
		return
	}
	viewer := h.viewer(r)
	videos, err := h.videos.ByChannel(r.Context(), string(c.ID), viewer)
	if err != nil {
		h.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, channelPageDTO{
		Channel: channelDTO(c, h.channels.IsSubscribed(r.Context(), viewer.UserID, c.ID)),
		Videos:  h.videoListDTO(r, videos, viewer.ChannelID),
	})
}

func (h *Handler) lookupChannel(r *http.Request, channelID string) *account.Channel {
	c, err := h.channels.Get(r.Context(), account.ChannelID(channelID))
	if err != nil {
		return nil
	}
	return c
}

func (h *Handler) videoListDTO(r *http.Request, videos []*domainvideo.Video, viewerChannelID string) []videoResponse {
	cache := make(map[string]*account.Channel)
	out := make([]videoResponse, 0, len(videos))
	for _, v := range videos {
		c, ok := cache[v.ChannelID]
		if !ok {
			c = h.lookupChannel(r, v.ChannelID)
			cache[v.ChannelID] = c
		}
		out = append(out, videoDTO(v, c, viewerChannelID))
	}
	return out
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

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (h *Handler) writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, account.ErrUserNotFound), errors.Is(err, account.ErrChannelNotFound), errors.Is(err, domainvideo.ErrNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, account.ErrInvalidLogin):
		http.Error(w, err.Error(), http.StatusUnauthorized)
	case errors.Is(err, domainvideo.ErrForbidden):
		http.Error(w, err.Error(), http.StatusForbidden)
	case errors.Is(err, domainvideo.ErrNotReady):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, account.ErrEmailTaken):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, account.ErrInvalidEmail), errors.Is(err, account.ErrWeakPassword),
		errors.Is(err, account.ErrInvalidName), errors.Is(err, domainvideo.ErrInvalidTitle),
		errors.Is(err, domainvideo.ErrEmptyContent), errors.Is(err, domainvideo.ErrInvalidRange),
		errors.Is(err, domainvideo.ErrInvalidVisibility):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case h.opts.IsUnavailable(err):
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
	default:
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}
