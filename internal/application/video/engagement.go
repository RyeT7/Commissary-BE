package video

import (
	"context"
	"time"

	"commissary/internal/application/port"
	domain "commissary/internal/domain/video"
)

type EngagementDeps struct {
	Repo     port.VideoRepository
	Views    port.ViewRepository
	Progress port.WatchProgressRepository
	Engage   port.EngagementRepository
}

type Engagement struct {
	repo       port.VideoRepository
	views      port.ViewRepository
	progress   port.WatchProgressRepository
	engage     port.EngagementRepository
	viewWindow time.Duration
	minWatch   float64
}

func NewEngagement(d EngagementDeps) *Engagement {
	return &Engagement{
		repo:       d.Repo,
		views:      d.Views,
		progress:   d.Progress,
		engage:     d.Engage,
		viewWindow: defaultViewWindow,
		minWatch:   defaultMinWatch,
	}
}

type HeartbeatCommand struct {
	VideoID        domain.ID
	Position       float64
	WatchedSeconds float64
}

func (e *Engagement) Heartbeat(ctx context.Context, cmd HeartbeatCommand, viewer Viewer) error {
	v, err := loadVisible(ctx, e.repo, cmd.VideoID, viewer)
	if err != nil {
		return err
	}

	if viewer.authenticated() && cmd.Position >= 0 {
		if err := e.progress.Upsert(ctx, viewer.UserID, v.ID, cmd.Position); err != nil {
			return err
		}
	}

	if !e.countsAsView(v, cmd.WatchedSeconds) || viewer.Hash == "" {
		return nil
	}
	_, err = e.views.Record(ctx, port.ViewEvent{
		VideoID:        v.ID,
		ViewerHash:     viewer.Hash,
		WindowStart:    time.Now().UTC().Truncate(e.viewWindow),
		WatchedSeconds: cmd.WatchedSeconds,
	})
	return err
}

func (e *Engagement) countsAsView(v *domain.Video, watched float64) bool {
	if watched <= 0 {
		return false
	}
	threshold := e.minWatch
	if v.DurationSeconds > 0 && v.DurationSeconds < threshold {
		threshold = v.DurationSeconds / 2
	}
	return watched >= threshold
}

func (e *Engagement) Like(ctx context.Context, id domain.ID, viewer Viewer, on bool) (int64, error) {
	if _, err := loadVisible(ctx, e.repo, id, viewer); err != nil {
		return 0, err
	}
	if on {
		return e.engage.Like(ctx, viewer.UserID, id)
	}
	return e.engage.Unlike(ctx, viewer.UserID, id)
}
