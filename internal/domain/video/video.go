package video

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"
)

type ID string

type StorageKey string

type Status string

const (
	StatusPending    Status = "pending"
	StatusProcessing Status = "processing"
	StatusReady      Status = "ready"
	StatusFailed     Status = "failed"
)

func ParseStatus(s string) (Status, error) {
	switch Status(s) {
	case StatusPending, StatusProcessing, StatusReady, StatusFailed:
		return Status(s), nil
	}
	return "", ErrInvalidStatus
}

type Visibility string

const (
	VisibilityPublic   Visibility = "public"
	VisibilityUnlisted Visibility = "unlisted"
	VisibilityPrivate  Visibility = "private"
)

func ParseVisibility(s string) (Visibility, error) {
	switch Visibility(s) {
	case VisibilityPublic, VisibilityUnlisted, VisibilityPrivate:
		return Visibility(s), nil
	}
	return "", ErrInvalidVisibility
}

type Rendition struct {
	Name        string
	Width       int
	Height      int
	Bandwidth   int
	Codecs      string
	PlaylistKey StorageKey
}

type Video struct {
	ID                ID
	ChannelID         string
	Title             string
	Description       string
	StorageKey        StorageKey
	MIMEType          string
	Size              int64
	ThumbnailKey      StorageKey
	ThumbnailMIME     string
	Views             int64
	Likes             int64
	Status            Status
	FailureReason     string
	Visibility        Visibility
	DurationSeconds   float64
	MasterPlaylistKey StorageKey
	Renditions        []Rendition
	CreatedAt         time.Time
	DeletedAt         *time.Time
}

func (v *Video) MarkProcessing() error {
	if v.Status != StatusPending && v.Status != StatusFailed {
		return ErrInvalidTransition
	}
	v.Status = StatusProcessing
	v.FailureReason = ""
	return nil
}

func (v *Video) MarkReady(duration float64, master StorageKey, renditions []Rendition) error {
	if v.Status != StatusProcessing {
		return ErrInvalidTransition
	}
	v.Status = StatusReady
	v.DurationSeconds = duration
	v.MasterPlaylistKey = master
	v.Renditions = renditions
	v.FailureReason = ""
	return nil
}

func (v *Video) MarkFailed(reason string) error {
	if v.Status == StatusReady {
		return ErrInvalidTransition
	}
	v.Status = StatusFailed
	v.FailureReason = reason
	return nil
}

func (v *Video) Playable() bool {
	return v.Status == StatusReady && v.DeletedAt == nil
}

func (v *Video) HasAdaptiveStream() bool {
	return v.MasterPlaylistKey != "" && len(v.Renditions) > 0
}

func (v *Video) OwnedBy(channelID string) bool {
	return channelID != "" && v.ChannelID == channelID
}

func (v *Video) VisibleTo(channelID string) bool {
	if v.DeletedAt != nil {
		return false
	}
	if v.OwnedBy(channelID) {
		return true
	}
	return v.Visibility != VisibilityPrivate && v.Status == StatusReady
}

func (v *Video) Listable() bool {
	return v.DeletedAt == nil && v.Visibility == VisibilityPublic && v.Status == StatusReady
}

func NewID() ID {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return ID(hex.EncodeToString(b[:]))
}

func BlobPrefix(id ID) StorageKey {
	return StorageKey("videos/" + string(id))
}

func SourceKey(id ID) StorageKey {
	return StorageKey("videos/" + string(id) + "/source")
}

func ThumbnailKey(id ID) StorageKey {
	return StorageKey("videos/" + string(id) + "/thumbnail")
}

func HLSPrefix(id ID) StorageKey {
	return StorageKey("videos/" + string(id) + "/hls")
}

var (
	ErrNotFound          = errors.New("video: not found")
	ErrInvalidTitle      = errors.New("video: title required")
	ErrEmptyContent      = errors.New("video: empty content")
	ErrInvalidRange      = errors.New("video: invalid byte range")
	ErrInvalidStatus     = errors.New("video: invalid status")
	ErrInvalidVisibility = errors.New("video: invalid visibility")
	ErrInvalidTransition = errors.New("video: invalid status transition")
	ErrNotReady          = errors.New("video: still processing")
	ErrForbidden         = errors.New("video: not permitted")
)
