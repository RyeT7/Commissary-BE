package port

import (
	"context"
	"io"
	"time"

	"commissary/internal/domain/account"
	"commissary/internal/domain/video"
)

type ByteRange struct {
	Start int64
	End   int64
}

type BlobStore interface {
	Put(ctx context.Context, key video.StorageKey, r io.Reader, size int64) (written int64, err error)
	Get(ctx context.Context, key video.StorageKey) (io.ReadCloser, error)
	GetRange(ctx context.Context, key video.StorageKey, rng ByteRange) (io.ReadCloser, error)
	Size(ctx context.Context, key video.StorageKey) (int64, error)
	Delete(ctx context.Context, key video.StorageKey) error
	List(ctx context.Context, prefix video.StorageKey) ([]video.StorageKey, error)
	DeletePrefix(ctx context.Context, prefix video.StorageKey) error
}

type AccountRepository interface {
	Register(ctx context.Context, u *account.User, c *account.Channel) error
}

type UserRepository interface {
	FindByID(ctx context.Context, id account.UserID) (*account.User, error)
	FindByEmail(ctx context.Context, email string) (*account.User, error)
}

type ChannelRepository interface {
	FindByID(ctx context.Context, id account.ChannelID) (*account.Channel, error)
	FindByUserID(ctx context.Context, userID account.UserID) (*account.Channel, error)
}

type VideoRepository interface {
	Save(ctx context.Context, v *video.Video) error
	UpdateProcessing(ctx context.Context, v *video.Video) error
	UpdateMetadata(ctx context.Context, v *video.Video) error
	FindByID(ctx context.Context, id video.ID) (*video.Video, error)
	FindByIDs(ctx context.Context, ids []video.ID) (map[video.ID]*video.Video, error)
	ListRecent(ctx context.Context, limit int) ([]*video.Video, error)
	ListByChannel(ctx context.Context, channelID string, includeHidden bool) ([]*video.Video, error)
	ListBySubscriptions(ctx context.Context, userID account.UserID, limit int) ([]*video.Video, error)
	ListStalled(ctx context.Context, olderThan time.Time, limit int) ([]*video.Video, error)
	SoftDelete(ctx context.Context, id video.ID) error
	Purge(ctx context.Context, id video.ID) error
	ListPurgeable(ctx context.Context, limit int) ([]*video.Video, error)
}

type SearchIndex interface {
	Search(ctx context.Context, query string, limit int) ([]video.ID, error)
}

type Session struct {
	Token     string
	UserID    account.UserID
	ExpiresAt time.Time
}

type SessionRepository interface {
	Save(ctx context.Context, s Session) error
	Find(ctx context.Context, token string) (Session, error)
	Delete(ctx context.Context, token string) error
	DeleteExpired(ctx context.Context) error
}

type IdempotencyRecord struct {
	Scope     string
	Status    int
	Body      []byte
	Completed bool
}

type IdempotencyStore interface {
	Begin(ctx context.Context, key, scope string) (rec IdempotencyRecord, found bool, err error)
	Complete(ctx context.Context, key string, status int, body []byte) error
	Discard(ctx context.Context, key string) error
	DeleteExpired(ctx context.Context) error
}

type Job struct {
	ID       int64
	Kind     string
	Payload  []byte
	Attempts int
}

type EnqueueRequest struct {
	Kind        string
	Payload     []byte
	RunAt       time.Time
	MaxAttempts int
	DedupeKey   string
}

type JobQueue interface {
	Enqueue(ctx context.Context, req EnqueueRequest) error
	Claim(ctx context.Context, kinds []string, lease time.Duration) (Job, bool, error)
	Complete(ctx context.Context, id int64) error
	Retry(ctx context.Context, id int64, runAt time.Time, reason string) error
	Fail(ctx context.Context, id int64, reason string) error
	Depth(ctx context.Context) (map[string]int64, error)
	DeleteFinished(ctx context.Context, olderThan time.Time) error
}

type ViewEvent struct {
	VideoID        video.ID
	ViewerHash     string
	WindowStart    time.Time
	WatchedSeconds float64
}

type ViewRepository interface {
	Record(ctx context.Context, e ViewEvent) (recorded bool, err error)
	Rollup(ctx context.Context, batch int) (int64, error)
}

type WatchProgressRepository interface {
	Upsert(ctx context.Context, userID account.UserID, id video.ID, position float64) error
	Find(ctx context.Context, userID account.UserID, id video.ID) (float64, bool, error)
}

type EngagementRepository interface {
	Like(ctx context.Context, userID account.UserID, id video.ID) (int64, error)
	Unlike(ctx context.Context, userID account.UserID, id video.ID) (int64, error)
	HasLiked(ctx context.Context, userID account.UserID, id video.ID) (bool, error)
	Subscribe(ctx context.Context, userID account.UserID, channelID account.ChannelID) (int64, error)
	Unsubscribe(ctx context.Context, userID account.UserID, channelID account.ChannelID) (int64, error)
	IsSubscribed(ctx context.Context, userID account.UserID, channelID account.ChannelID) (bool, error)
}

type BucketState struct {
	Tokens    float64
	UpdatedAt time.Time
}

type RateLimitStore interface {
	Update(ctx context.Context, key string, decide func(state BucketState, found bool) (BucketState, bool)) (bool, error)
	DeleteStale(ctx context.Context, olderThan time.Time) error
}

type TranscodeRequest struct {
	VideoID       video.ID
	Source        video.StorageKey
	MIMEType      string
	NeedThumbnail bool
}

type TranscodeResult struct {
	DurationSeconds float64
	MasterPlaylist  video.StorageKey
	Renditions      []video.Rendition
	ThumbnailKey    video.StorageKey
	ThumbnailMIME   string
}

type Transcoder interface {
	Available() bool
	Transcode(ctx context.Context, req TranscodeRequest) (TranscodeResult, error)
}
