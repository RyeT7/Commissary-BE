package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"commissary/internal/config"
)

func serveHTTP(ctx context.Context, cfg config.Config, h http.Handler, stop func()) {
	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		slog.Info("commissary video starting", "env", cfg.Env, "http", cfg.HTTPAddr,
			"blobDir", cfg.BlobDir, "origin", cfg.AllowedOrigin)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server error", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("shutdown error", "err", err)
	}
}
