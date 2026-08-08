package video

import (
	"crypto/sha256"
	"encoding/hex"

	"commissary/internal/domain/account"
)

type Viewer struct {
	UserID    account.UserID
	ChannelID string
	Hash      string
}

func (v Viewer) authenticated() bool { return v.UserID != "" }

type ViewerIdentity struct {
	UserID    account.UserID
	ChannelID string
	IP        string
	UserAgent string
}

type ViewerHasher struct {
	salt string
}

func NewViewerHasher(salt string) ViewerHasher {
	return ViewerHasher{salt: salt}
}

func (h ViewerHasher) Viewer(id ViewerIdentity) Viewer {
	v := Viewer{UserID: id.UserID, ChannelID: id.ChannelID}
	if id.UserID != "" {
		v.Hash = h.hash("u:" + string(id.UserID))
		return v
	}
	v.Hash = h.hash("a:" + id.IP + "|" + id.UserAgent)
	return v
}

func (h ViewerHasher) hash(identity string) string {
	sum := sha256.Sum256([]byte(h.salt + "|" + identity))
	return hex.EncodeToString(sum[:16])
}
