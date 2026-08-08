package video

import (
	"context"
	"io"
	"strings"
	"time"

	"commissary/internal/application/port"
	"commissary/internal/domain/account"
	domain "commissary/internal/domain/video"
)

type CatalogDeps struct {
	Repo     port.VideoRepository
	Blobs    port.BlobStore
	Queue    port.JobQueue
	Search   port.SearchIndex
	Progress port.WatchProgressRepository
	Engage   port.EngagementRepository
}

type Catalog struct {
	repo     port.VideoRepository
	blobs    port.BlobStore
	queue    port.JobQueue
	search   port.SearchIndex
	progress port.WatchProgressRepository
	engage   port.EngagementRepository
}

func NewCatalog(d CatalogDeps) *Catalog {
	return &Catalog{
		repo:     d.Repo,
		blobs:    d.Blobs,
		queue:    d.Queue,
		search:   d.Search,
		progress: d.Progress,
		engage:   d.Engage,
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

func (c *Catalog) Upload(ctx context.Context, cmd UploadCommand) (*domain.Video, error) {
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

	written, err := c.blobs.Put(ctx, key, cmd.Content, cmd.Size)
	if err != nil {
		return nil, err
	}
	if written == 0 {
		_ = c.blobs.DeletePrefix(ctx, domain.BlobPrefix(id))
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
		if _, err := c.blobs.Put(ctx, thumbKey, cmd.Thumbnail, -1); err != nil {
			_ = c.blobs.DeletePrefix(ctx, domain.BlobPrefix(id))
			return nil, err
		}
		v.ThumbnailKey = thumbKey
		v.ThumbnailMIME = cmd.ThumbnailMIME
	}

	if err := c.repo.Save(ctx, v); err != nil {
		_ = c.blobs.DeletePrefix(ctx, domain.BlobPrefix(id))
		return nil, err
	}

	if err := enqueueVideoJob(ctx, c.queue, JobTranscode, id); err != nil {
		return nil, err
	}
	return v, nil
}

type Detail struct {
	Video    *domain.Video
	Liked    bool
	Progress float64
}

func (c *Catalog) Get(ctx context.Context, id domain.ID, viewer Viewer) (*Detail, error) {
	v, err := loadVisible(ctx, c.repo, id, viewer)
	if err != nil {
		return nil, err
	}
	detail := &Detail{Video: v}
	if viewer.authenticated() {
		if liked, err := c.engage.HasLiked(ctx, viewer.UserID, id); err == nil {
			detail.Liked = liked
		}
		if pos, ok, err := c.progress.Find(ctx, viewer.UserID, id); err == nil && ok {
			detail.Progress = pos
		}
	}
	return detail, nil
}

func (c *Catalog) Feed(ctx context.Context, query string, limit int) ([]*domain.Video, error) {
	limit = clampLimit(limit)
	query = strings.TrimSpace(query)
	if query == "" {
		return c.repo.ListRecent(ctx, limit)
	}
	return c.searchFeed(ctx, query, limit)
}

func (c *Catalog) searchFeed(ctx context.Context, query string, limit int) ([]*domain.Video, error) {
	ids, err := c.search.Search(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	byID, err := c.repo.FindByIDs(ctx, ids)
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

func (c *Catalog) Subscriptions(ctx context.Context, userID account.UserID, limit int) ([]*domain.Video, error) {
	return c.repo.ListBySubscriptions(ctx, userID, clampLimit(limit))
}

func (c *Catalog) ByChannel(ctx context.Context, channelID string, viewer Viewer) ([]*domain.Video, error) {
	return c.repo.ListByChannel(ctx, channelID, channelID == viewer.ChannelID)
}

type UpdateCommand struct {
	Title       string
	Description string
	Visibility  domain.Visibility
}

func (c *Catalog) Update(ctx context.Context, id domain.ID, cmd UpdateCommand, viewer Viewer) (*domain.Video, error) {
	v, err := c.repo.FindByID(ctx, id)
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
	if err := c.repo.UpdateMetadata(ctx, v); err != nil {
		return nil, err
	}
	return v, nil
}

func (c *Catalog) Delete(ctx context.Context, id domain.ID, viewer Viewer) error {
	v, err := c.repo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if !v.OwnedBy(viewer.ChannelID) {
		return domain.ErrForbidden
	}
	if err := c.repo.SoftDelete(ctx, id); err != nil {
		return err
	}
	return enqueueVideoJob(ctx, c.queue, JobPurge, id)
}
