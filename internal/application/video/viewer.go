package video

import "commissary/internal/domain/account"

type Viewer struct {
	UserID    account.UserID
	ChannelID string
	Hash      string
}

func (v Viewer) authenticated() bool { return v.UserID != "" }
