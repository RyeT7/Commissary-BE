package http

import (
	"net/http"
	"time"

	"commissary/internal/domain/account"
	domainvideo "commissary/internal/domain/video"
)

type userResponse struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

type channelResponse struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Handle      string `json:"handle"`
	Subscribers int64  `json:"subscribers"`
	Subscribed  bool   `json:"subscribed"`
}

type sessionResponse struct {
	User    userResponse    `json:"user"`
	Channel channelResponse `json:"channel"`
}

type renditionResponse struct {
	Name      string `json:"name"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Bandwidth int    `json:"bandwidth"`
}

type videoResponse struct {
	ID            string              `json:"id"`
	Title         string              `json:"title"`
	Description   string              `json:"description"`
	ChannelID     string              `json:"channel_id"`
	ChannelName   string              `json:"channel_name"`
	ChannelHandle string              `json:"channel_handle"`
	MIMEType      string              `json:"mime_type"`
	Status        string              `json:"status"`
	FailureReason string              `json:"failure_reason,omitempty"`
	Visibility    string              `json:"visibility"`
	Duration      float64             `json:"duration_seconds"`
	Views         int64               `json:"views"`
	Likes         int64               `json:"likes"`
	Liked         bool                `json:"liked"`
	Progress      float64             `json:"progress_seconds"`
	HasThumbnail  bool                `json:"has_thumbnail"`
	HasHLS        bool                `json:"has_hls"`
	Renditions    []renditionResponse `json:"renditions,omitempty"`
	Owned         bool                `json:"owned"`
	CreatedAt     string              `json:"created_at"`
}

type channelPageDTO struct {
	Channel channelResponse `json:"channel"`
	Videos  []videoResponse `json:"videos"`
}

type countResponse struct {
	Count int64 `json:"count"`
}

func sessionDTO(u *account.User, c *account.Channel) sessionResponse {
	return sessionResponse{User: userDTO(u), Channel: channelDTO(c, false)}
}

func userDTO(u *account.User) userResponse {
	return userResponse{ID: string(u.ID), Email: u.Email}
}

func channelDTO(c *account.Channel, subscribed bool) channelResponse {
	if c == nil {
		return channelResponse{}
	}
	return channelResponse{
		ID:          string(c.ID),
		Name:        c.Name,
		Handle:      c.Handle,
		Subscribers: c.SubscriberCount,
		Subscribed:  subscribed,
	}
}

func (h *Handler) lookupChannel(r *http.Request, channelID string) *account.Channel {
	c, err := h.channels.Get(r.Context(), account.ChannelID(channelID))
	if err != nil {
		return nil
	}
	return c
}

func (h *Handler) videoListDTO(r *http.Request, videos []*domainvideo.Video, viewerChannelID string) []videoResponse {
	cache := make(map[string]*account.Channel)
	out := make([]videoResponse, 0, len(videos))
	for _, v := range videos {
		c, ok := cache[v.ChannelID]
		if !ok {
			c = h.lookupChannel(r, v.ChannelID)
			cache[v.ChannelID] = c
		}
		out = append(out, videoDTO(v, c, viewerChannelID))
	}
	return out
}

func videoDTO(v *domainvideo.Video, c *account.Channel, viewerChannelID string) videoResponse {
	dto := videoResponse{
		ID:           string(v.ID),
		Title:        v.Title,
		Description:  v.Description,
		ChannelID:    v.ChannelID,
		MIMEType:     v.MIMEType,
		Status:       string(v.Status),
		Visibility:   string(v.Visibility),
		Duration:     v.DurationSeconds,
		Views:        v.Views,
		Likes:        v.Likes,
		HasThumbnail: v.ThumbnailKey != "",
		HasHLS:       v.HasAdaptiveStream(),
		Owned:        v.OwnedBy(viewerChannelID),
		CreatedAt:    v.CreatedAt.Format(time.RFC3339),
	}
	if dto.Owned {
		dto.FailureReason = v.FailureReason
	}
	for _, r := range v.Renditions {
		dto.Renditions = append(dto.Renditions, renditionResponse{
			Name:      r.Name,
			Width:     r.Width,
			Height:    r.Height,
			Bandwidth: r.Bandwidth,
		})
	}
	if c != nil {
		dto.ChannelName = c.Name
		dto.ChannelHandle = c.Handle
	}
	return dto
}
