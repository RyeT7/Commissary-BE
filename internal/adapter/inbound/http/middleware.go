package http

import (
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"commissary/internal/application/ratelimit"
)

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
