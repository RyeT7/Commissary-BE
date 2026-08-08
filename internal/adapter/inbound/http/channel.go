package http

import (
	"net/http"

	"commissary/internal/domain/account"
)

func (h *Handler) channelPage(w http.ResponseWriter, r *http.Request) {
	id := account.ChannelID(r.PathValue("id"))
	c, err := h.channels.Get(r.Context(), id)
	if err != nil {
		h.writeError(w, err)
		return
	}
	viewer := h.viewer(r)
	videos, err := h.videos.Catalog.ByChannel(r.Context(), string(c.ID), viewer)
	if err != nil {
		h.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, channelPageDTO{
		Channel: channelDTO(c, h.channels.IsSubscribed(r.Context(), viewer.UserID, c.ID)),
		Videos:  h.videoListDTO(r, videos, viewer.ChannelID),
	})
}

func (h *Handler) subscribe(w http.ResponseWriter, r *http.Request) { h.toggleSubscribe(w, r, true) }

func (h *Handler) unsubscribe(w http.ResponseWriter, r *http.Request) { h.toggleSubscribe(w, r, false) }

func (h *Handler) toggleSubscribe(w http.ResponseWriter, r *http.Request, on bool) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return
	}
	if !h.allow(w, r, "write:"+string(user.ID), writePolicy) {
		return
	}
	count, err := h.channels.Subscribe(r.Context(), user.ID, account.ChannelID(r.PathValue("id")), on)
	if err != nil {
		h.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, countResponse{Count: count})
}
