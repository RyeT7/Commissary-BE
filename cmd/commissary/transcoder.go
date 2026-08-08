package main

import (
	"log/slog"

	"commissary/internal/adapter/outbound/transcode/ffmpeg"
	"commissary/internal/adapter/outbound/transcode/passthrough"
	"commissary/internal/application/port"
	"commissary/internal/config"
)

func selectTranscoder(cfg config.Config, blobs port.BlobStore) port.Transcoder {
	candidate := ffmpeg.New(blobs, ffmpeg.Options{
		FFmpegPath:  cfg.FFmpegPath,
		FFprobePath: cfg.FFprobePath,
		WorkDir:     cfg.TranscodeTmpDir,
	})
	if candidate.Available() {
		return candidate
	}
	slog.Warn("ffmpeg not found; uploads will be published without transcoding and played back progressively",
		"ffmpeg", cfg.FFmpegPath, "ffprobe", cfg.FFprobePath)
	return passthrough.New()
}

func transcoderName(t port.Transcoder) string {
	if t.Available() {
		return "ffmpeg"
	}
	return "passthrough"
}
