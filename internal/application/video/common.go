package video

import (
	"context"
	"encoding/json"
	"time"

	"commissary/internal/application/port"
	domain "commissary/internal/domain/video"
)

const (
	JobTranscode = "video.transcode"
	JobPurge     = "video.purge"

	defaultViewWindow = time.Hour
	defaultMinWatch   = 5.0
)

type jobPayload struct {
	VideoID string `json:"video_id"`
}

func loadVisible(ctx context.Context, repo port.VideoRepository, id domain.ID, viewer Viewer) (*domain.Video, error) {
	v, err := repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !v.VisibleTo(viewer.ChannelID) {
		return nil, domain.ErrNotFound
	}
	return v, nil
}

func enqueueVideoJob(ctx context.Context, queue port.JobQueue, kind string, id domain.ID) error {
	payload, err := json.Marshal(jobPayload{VideoID: string(id)})
	if err != nil {
		return err
	}
	return queue.Enqueue(ctx, port.EnqueueRequest{
		Kind:      kind,
		Payload:   payload,
		DedupeKey: kind + ":" + string(id),
	})
}

func clampLimit(limit int) int {
	if limit <= 0 || limit > 100 {
		return 50
	}
	return limit
}
