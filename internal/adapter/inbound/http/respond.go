package http

import (
	"encoding/json"
	"errors"
	"net/http"

	"commissary/internal/domain/account"
	domainvideo "commissary/internal/domain/video"
)

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (h *Handler) writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, account.ErrUserNotFound), errors.Is(err, account.ErrChannelNotFound), errors.Is(err, domainvideo.ErrNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, account.ErrInvalidLogin):
		http.Error(w, err.Error(), http.StatusUnauthorized)
	case errors.Is(err, domainvideo.ErrForbidden):
		http.Error(w, err.Error(), http.StatusForbidden)
	case errors.Is(err, domainvideo.ErrNotReady):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, account.ErrEmailTaken):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, account.ErrInvalidEmail), errors.Is(err, account.ErrWeakPassword),
		errors.Is(err, account.ErrInvalidName), errors.Is(err, domainvideo.ErrInvalidTitle),
		errors.Is(err, domainvideo.ErrEmptyContent), errors.Is(err, domainvideo.ErrInvalidRange),
		errors.Is(err, domainvideo.ErrInvalidVisibility):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case h.opts.IsUnavailable(err):
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
	default:
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}
