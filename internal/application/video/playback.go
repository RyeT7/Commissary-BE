package video

import (
	"context"
	"io"
	"path"
	"strings"

	"commissary/internal/application/port"
	domain "commissary/internal/domain/video"
)

type PlaybackDeps struct {
	Repo  port.VideoRepository
	Blobs port.BlobStore
}

type Playback struct {
	repo  port.VideoRepository
	blobs port.BlobStore
}

func NewPlayback(d PlaybackDeps) *Playback {
	return &Playback{repo: d.Repo, blobs: d.Blobs}
}

type StreamResult struct {
	Video         *domain.Video
	Content       io.ReadCloser
	ContentLength int64
	TotalSize     int64
	Range         *port.ByteRange
}

func (p *Playback) Stream(ctx context.Context, id domain.ID, rng *port.ByteRange, viewer Viewer) (*StreamResult, error) {
	v, err := loadVisible(ctx, p.repo, id, viewer)
	if err != nil {
		return nil, err
	}
	if !v.Playable() && !v.OwnedBy(viewer.ChannelID) {
		return nil, domain.ErrNotReady
	}

	total, err := p.blobs.Size(ctx, v.StorageKey)
	if err != nil {
		return nil, err
	}

	if rng == nil {
		r, err := p.blobs.Get(ctx, v.StorageKey)
		if err != nil {
			return nil, err
		}
		return &StreamResult{Video: v, Content: r, ContentLength: total, TotalSize: total}, nil
	}

	resolved, err := ResolveRange(*rng, total)
	if err != nil {
		return nil, err
	}

	r, err := p.blobs.GetRange(ctx, v.StorageKey, resolved)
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

type Asset struct {
	Content  io.ReadCloser
	MIMEType string
}

func (p *Playback) OpenHLSAsset(ctx context.Context, id domain.ID, assetPath string, viewer Viewer) (*Asset, error) {
	v, err := loadVisible(ctx, p.repo, id, viewer)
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
	r, err := p.blobs.Get(ctx, key)
	if err != nil {
		return nil, domain.ErrNotFound
	}
	return &Asset{Content: r, MIMEType: AssetMIME(clean)}, nil
}

func (p *Playback) OpenThumbnail(ctx context.Context, v *domain.Video) (io.ReadCloser, string, error) {
	if v.ThumbnailKey == "" {
		return nil, "", domain.ErrNotFound
	}
	r, err := p.blobs.Get(ctx, v.ThumbnailKey)
	if err != nil {
		return nil, "", err
	}
	return r, v.ThumbnailMIME, nil
}
