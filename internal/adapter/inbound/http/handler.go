package http

import (
	"context"
	"log/slog"
	"net/http"

	authapp "commissary/internal/application/auth"
	channelapp "commissary/internal/application/channel"
	"commissary/internal/application/port"
	"commissary/internal/application/ratelimit"
	videoapp "commissary/internal/application/video"
	"commissary/internal/metrics"
)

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
}

type VideoServices struct {
	Catalog    *videoapp.Catalog
	Playback   *videoapp.Playback
	Engagement *videoapp.Engagement
	Viewers    videoapp.ViewerHasher
}

type Handler struct {
	auth     *authapp.Service
	videos   VideoServices
	channels *channelapp.Service
	opts     Options
}

func NewHandler(auth *authapp.Service, videos VideoServices, channels *channelapp.Service, opts Options) *Handler {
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
