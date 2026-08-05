package video

import (
	"context"
	"encoding/json"
	"io"
	"path"
	"strings"
	"time"

	"commissary/internal/application/port"
	"commissary/internal/domain/account"
	domain "commissary/internal/domain/video"
)

const (
	JobTranscode = "video.transcode"
	JobPurge     = "video.purge"

	defaultViewWindow = time.Hour
	defaultMinWatch   = 5.0
)

type Viewer struct {
	UserID    account.UserID
	ChannelID string
	Hash      string
}

func (v Viewer) authenticated() bool { return v.UserID != "" }

type Deps struct {
	Repo     port.VideoRepository
	Blobs    port.BlobStore
	Queue    port.JobQueue
	Views    port.ViewRepository
	Progress port.WatchProgressRepository
	Engage   port.EngagementRepository
	Search   port.SearchIndex
}

type Service struct {
	repo       port.VideoRepository
	blobs      port.BlobStore
	queue      port.JobQueue
	views      port.ViewRepository
	progress   port.WatchProgressRepository
	engage     port.EngagementRepository
	search     port.SearchIndex
	viewWindow time.Duration
	minWatch   float64
}

func NewService(d Deps) *Service {
	return &Service{
		repo:       d.Repo,
		blobs:      d.Blobs,
		queue:      d.Queue,
		views:      d.Views,
		progress:   d.Progress,
		engage:     d.Engage,
		search:     d.Search,
		viewWindow: defaultViewWindow,
		minWatch:   defaultMinWatch,
	}
}

type UploadCommand struct {
	ChannelID     string
	Title         string
	Description   string
	Visibility    domain.Visibility
	MIMEType      string
	Size          int64
	Content       io.Reader
	Thumbnail     io.Reader
	ThumbnailMIME string
}

func (s *Service) Upload(ctx context.Context, cmd UploadCommand) (*domain.Video, error) {
	if cmd.Title == "" {
		return nil, domain.ErrInvalidTitle
	}
	if cmd.Content == nil {
		return nil, domain.ErrEmptyContent
	}
	if cmd.Visibility == "" {
		cmd.Visibility = domain.VisibilityPublic
	}
	if _, err := domain.ParseVisibility(string(cmd.Visibility)); err != nil {
		return nil, err
	}

	id := domain.NewID()
	key := domain.SourceKey(id)

	written, err := s.blobs.Put(ctx, key, cmd.Content, cmd.Size)
	if err != nil {
		return nil, err
	}
	if written == 0 {
		_ = s.blobs.DeletePrefix(ctx, domain.BlobPrefix(id))
		return nil, domain.ErrEmptyContent
	}

	v := &domain.Video{
		ID:          id,
		ChannelID:   cmd.ChannelID,
		Title:       cmd.Title,
		Description: cmd.Description,
		StorageKey:  key,
		MIMEType:    cmd.MIMEType,
		Size:        written,
		Status:      domain.StatusPending,
		Visibility:  cmd.Visibility,
		CreatedAt:   time.Now().UTC(),
	}

	if cmd.Thumbnail != nil {
		thumbKey := domain.ThumbnailKey(id)
		if _, err := s.blobs.Put(ctx, thumbKey, cmd.Thumbnail, -1); err != nil {
			_ = s.blobs.DeletePrefix(ctx, domain.BlobPrefix(id))
			return nil, err
		}
		v.ThumbnailKey = thumbKey
		v.ThumbnailMIME = cmd.ThumbnailMIME
	}

	if err := s.repo.Save(ctx, v); err != nil {
		_ = s.blobs.DeletePrefix(ctx, domain.BlobPrefix(id))
		return nil, err
	}

	payload, err := json.Marshal(jobPayload{VideoID: string(id)})
	if err != nil {
		return nil, err
	}
	if err := s.queue.Enqueue(ctx, port.EnqueueRequest{
		Kind:      JobTranscode,
		Payload:   payload,
		DedupeKey: JobTranscode + ":" + string(id),
	}); err != nil {
		return nil, err
	}
	return v, nil
}

type Detail struct {
	Video    *domain.Video
	Liked    bool
	Progress float64
}

func (s *Service) Get(ctx context.Context, id domain.ID, viewer Viewer) (*Detail, error) {
	v, err := s.load(ctx, id, viewer)
	if err != nil {
		return nil, err
	}
	detail := &Detail{Video: v}
	if viewer.authenticated() {
		if liked, err := s.engage.HasLiked(ctx, viewer.UserID, id); err == nil {
			detail.Liked = liked
		}
		if pos, ok, err := s.progress.Find(ctx, viewer.UserID, id); err == nil && ok {
			detail.Progress = pos
		}
	}
	return detail, nil
}

func (s *Service) load(ctx context.Context, id domain.ID, viewer Viewer) (*domain.Video, error) {
	v, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !v.VisibleTo(viewer.ChannelID) {
		return nil, domain.ErrNotFound
	}
	return v, nil
}

func (s *Service) Feed(ctx context.Context, query string, limit int) ([]*domain.Video, error) {
	limit = clampLimit(limit)
	query = strings.TrimSpace(query)
	if query == "" {
		return s.repo.ListRecent(ctx, limit)
	}
	return s.searchFeed(ctx, query, limit)
}

func (s *Service) searchFeed(ctx context.Context, query string, limit int) ([]*domain.Video, error) {
	ids, err := s.search.Search(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	byID, err := s.repo.FindByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]*domain.Video, 0, len(ids))
	for _, id := range ids {
		if v, ok := byID[id]; ok {
			out = append(out, v)
		}
	}
	return out, nil
}

func (s *Service) Subscriptions(ctx context.Context, userID account.UserID, limit int) ([]*domain.Video, error) {
	return s.repo.ListBySubscriptions(ctx, userID, clampLimit(limit))
}

func (s *Service) ByChannel(ctx context.Context, channelID string, viewer Viewer) ([]*domain.Video, error) {
	return s.repo.ListByChannel(ctx, channelID, channelID == viewer.ChannelID)
}

type HeartbeatCommand struct {
	VideoID        domain.ID
	Position       float64
	WatchedSeconds float64
}

func (s *Service) Heartbeat(ctx context.Context, cmd HeartbeatCommand, viewer Viewer) error {
	v, err := s.load(ctx, cmd.VideoID, viewer)
	if err != nil {
		return err
	}

	if viewer.authenticated() && cmd.Position >= 0 {
		if err := s.progress.Upsert(ctx, viewer.UserID, v.ID, cmd.Position); err != nil {
			return err
		}
	}

	if !s.countsAsView(v, cmd.WatchedSeconds) || viewer.Hash == "" {
		return nil
	}
	_, err = s.views.Record(ctx, port.ViewEvent{
		VideoID:        v.ID,
		ViewerHash:     viewer.Hash,
		WindowStart:    time.Now().UTC().Truncate(s.viewWindow),
		WatchedSeconds: cmd.WatchedSeconds,
	})
	return err
}

func (s *Service) countsAsView(v *domain.Video, watched float64) bool {
	if watched <= 0 {
		return false
	}
	threshold := s.minWatch
	if v.DurationSeconds > 0 && v.DurationSeconds < threshold {
		threshold = v.DurationSeconds / 2
	}
	return watched >= threshold
}

func (s *Service) RollupViews(ctx context.Context, batch int) (int64, error) {
	return s.views.Rollup(ctx, batch)
}

func (s *Service) RequeueStalled(ctx context.Context, olderThan time.Duration, limit int) (int, error) {
	stalled, err := s.repo.ListStalled(ctx, time.Now().UTC().Add(-olderThan), limit)
	if err != nil {
		return 0, err
	}
	requeued := 0
	for _, v := range stalled {
		payload, err := json.Marshal(jobPayload{VideoID: string(v.ID)})
		if err != nil {
			return requeued, err
		}
		if err := s.queue.Enqueue(ctx, port.EnqueueRequest{
			Kind:      JobTranscode,
			Payload:   payload,
			DedupeKey: JobTranscode + ":" + string(v.ID),
		}); err != nil {
			return requeued, err
		}
		requeued++
	}
	return requeued, nil
}

func (s *Service) RequeuePurges(ctx context.Context, limit int) (int, error) {
	pending, err := s.repo.ListPurgeable(ctx, limit)
	if err != nil {
		return 0, err
	}
	requeued := 0
	for _, v := range pending {
		payload, err := json.Marshal(jobPayload{VideoID: string(v.ID)})
		if err != nil {
			return requeued, err
		}
		if err := s.queue.Enqueue(ctx, port.EnqueueRequest{
			Kind:      JobPurge,
			Payload:   payload,
			DedupeKey: JobPurge + ":" + string(v.ID),
		}); err != nil {
			return requeued, err
		}
		requeued++
	}
	return requeued, nil
}

func (s *Service) OpenThumbnail(ctx context.Context, v *domain.Video) (io.ReadCloser, string, error) {
	if v.ThumbnailKey == "" {
		return nil, "", domain.ErrNotFound
	}
	r, err := s.blobs.Get(ctx, v.ThumbnailKey)
	if err != nil {
		return nil, "", err
	}
	return r, v.ThumbnailMIME, nil
}

type StreamResult struct {
	Video         *domain.Video
	Content       io.ReadCloser
	ContentLength int64
	TotalSize     int64
	Range         *port.ByteRange
}

func (s *Service) Stream(ctx context.Context, id domain.ID, rng *port.ByteRange, viewer Viewer) (*StreamResult, error) {
	v, err := s.load(ctx, id, viewer)
	if err != nil {
		return nil, err
	}
	if !v.Playable() && !v.OwnedBy(viewer.ChannelID) {
		return nil, domain.ErrNotReady
	}

	total, err := s.blobs.Size(ctx, v.StorageKey)
	if err != nil {
		return nil, err
	}

	if rng == nil {
		r, err := s.blobs.Get(ctx, v.StorageKey)
		if err != nil {
			return nil, err
		}
		return &StreamResult{Video: v, Content: r, ContentLength: total, TotalSize: total}, nil
	}

	resolved, err := ResolveRange(*rng, total)
	if err != nil {
		return nil, err
	}

	r, err := s.blobs.GetRange(ctx, v.StorageKey, resolved)
	if err != nil {
		return nil, err
	}
	return &StreamResult{
		Video:         v,
		Content:       r,
		ContentLength: resolved.End - resolved.Start + 1,
		TotalSize:     total,
		Range:         &resolved,
	}, nil
}

func ResolveRange(rng port.ByteRange, total int64) (port.ByteRange, error) {
	resolved := rng
	if resolved.Start < 0 {
		n := -resolved.Start
		if n > total {
			n = total
		}
		resolved.Start = total - n
		resolved.End = total - 1
	}
	if resolved.End < 0 || resolved.End >= total {
		resolved.End = total - 1
	}
	if total == 0 || resolved.Start < 0 || resolved.Start > resolved.End {
		return port.ByteRange{}, domain.ErrInvalidRange
	}
	return resolved, nil
}

type Asset struct {
	Content  io.ReadCloser
	MIMEType string
}

func (s *Service) OpenHLSAsset(ctx context.Context, id domain.ID, assetPath string, viewer Viewer) (*Asset, error) {
	v, err := s.load(ctx, id, viewer)
	if err != nil {
		return nil, err
	}
	if !v.HasAdaptiveStream() {
		return nil, domain.ErrNotFound
	}

	clean := path.Clean("/" + assetPath)
	clean = strings.TrimPrefix(clean, "/")
	if clean == "" || clean == "." || strings.HasPrefix(clean, "../") {
		return nil, domain.ErrNotFound
	}

	key := domain.StorageKey(string(domain.HLSPrefix(id)) + "/" + clean)
	r, err := s.blobs.Get(ctx, key)
	if err != nil {
		return nil, domain.ErrNotFound
	}
	return &Asset{Content: r, MIMEType: AssetMIME(clean)}, nil
}

func AssetMIME(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".m3u8":
		return "application/vnd.apple.mpegurl"
	case ".ts":
		return "video/mp2t"
	case ".m4s":
		return "video/iso.segment"
	case ".mp4":
		return "video/mp4"
	case ".vtt":
		return "text/vtt"
	default:
		return "application/octet-stream"
	}
}

type UpdateCommand struct {
	Title       string
	Description string
	Visibility  domain.Visibility
}

func (s *Service) Update(ctx context.Context, id domain.ID, cmd UpdateCommand, viewer Viewer) (*domain.Video, error) {
	v, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !v.OwnedBy(viewer.ChannelID) {
		return nil, domain.ErrForbidden
	}
	if cmd.Title == "" {
		return nil, domain.ErrInvalidTitle
	}
	visibility, err := domain.ParseVisibility(string(cmd.Visibility))
	if err != nil {
		return nil, err
	}
	v.Title = cmd.Title
	v.Description = cmd.Description
	v.Visibility = visibility
	if err := s.repo.UpdateMetadata(ctx, v); err != nil {
		return nil, err
	}
	return v, nil
}

func (s *Service) Delete(ctx context.Context, id domain.ID, viewer Viewer) error {
	v, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if !v.OwnedBy(viewer.ChannelID) {
		return domain.ErrForbidden
	}
	if err := s.repo.SoftDelete(ctx, id); err != nil {
		return err
	}
	payload, err := json.Marshal(jobPayload{VideoID: string(id)})
	if err != nil {
		return err
	}
	return s.queue.Enqueue(ctx, port.EnqueueRequest{
		Kind:      JobPurge,
		Payload:   payload,
		DedupeKey: JobPurge + ":" + string(id),
	})
}

func (s *Service) Like(ctx context.Context, id domain.ID, viewer Viewer, on bool) (int64, error) {
	if _, err := s.load(ctx, id, viewer); err != nil {
		return 0, err
	}
	if on {
		return s.engage.Like(ctx, viewer.UserID, id)
	}
	return s.engage.Unlike(ctx, viewer.UserID, id)
}

func clampLimit(limit int) int {
	if limit <= 0 || limit > 100 {
		return 50
	}
	return limit
}

type jobPayload struct {
	VideoID string `json:"video_id"`
}
