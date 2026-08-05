package video

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"commissary/internal/application/jobs"
	"commissary/internal/application/port"
	domain "commissary/internal/domain/video"
)

type Processor struct {
	repo       port.VideoRepository
	blobs      port.BlobStore
	transcoder port.Transcoder
}

func NewProcessor(repo port.VideoRepository, blobs port.BlobStore, transcoder port.Transcoder) *Processor {
	return &Processor{repo: repo, blobs: blobs, transcoder: transcoder}
}

func (p *Processor) Handlers() map[string]jobs.Handler {
	return map[string]jobs.Handler{
		JobTranscode: p.handleTranscode,
		JobPurge:     p.handlePurge,
	}
}

func (p *Processor) handleTranscode(ctx context.Context, job port.Job) error {
	var payload jobPayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return jobs.Permanent(fmt.Errorf("decode payload: %w", err))
	}

	v, err := p.repo.FindByID(ctx, domain.ID(payload.VideoID))
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return jobs.Permanent(err)
		}
		return err
	}
	if v.Status == domain.StatusReady || v.DeletedAt != nil {
		return nil
	}

	if err := v.MarkProcessing(); err != nil {
		return jobs.Permanent(err)
	}
	if err := p.repo.UpdateProcessing(ctx, v); err != nil {
		return err
	}

	result, err := p.transcoder.Transcode(ctx, port.TranscodeRequest{
		VideoID:       v.ID,
		Source:        v.StorageKey,
		MIMEType:      v.MIMEType,
		NeedThumbnail: v.ThumbnailKey == "",
	})
	if err != nil {
		slog.Error("transcode failed", "video", v.ID, "attempt", job.Attempts, "err", err)
		if markErr := v.MarkFailed(fmt.Sprintf("attempt %d: %v", job.Attempts, err)); markErr == nil {
			if updateErr := p.repo.UpdateProcessing(ctx, v); updateErr != nil {
				slog.Warn("could not persist transcode failure", "video", v.ID, "err", updateErr)
			}
		}
		return err
	}

	if result.ThumbnailKey != "" {
		v.ThumbnailKey = result.ThumbnailKey
		v.ThumbnailMIME = result.ThumbnailMIME
	}
	if err := v.MarkReady(result.DurationSeconds, result.MasterPlaylist, result.Renditions); err != nil {
		return jobs.Permanent(err)
	}
	if err := p.repo.UpdateProcessing(ctx, v); err != nil {
		return err
	}
	slog.Info("video ready", "video", v.ID, "renditions", len(result.Renditions),
		"duration", result.DurationSeconds)
	return nil
}

func (p *Processor) handlePurge(ctx context.Context, job port.Job) error {
	var payload jobPayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return jobs.Permanent(fmt.Errorf("decode payload: %w", err))
	}
	id := domain.ID(payload.VideoID)

	if err := p.blobs.DeletePrefix(ctx, domain.BlobPrefix(id)); err != nil {
		return err
	}
	if err := p.blobs.Delete(ctx, domain.StorageKey("thumbnails/"+string(id))); err != nil {
		return err
	}
	if err := p.repo.Purge(ctx, id); err != nil {
		return err
	}
	slog.Info("video purged", "video", id)
	return nil
}
