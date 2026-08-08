package http

import (
	"encoding/json"
	"net/http"

	authapp "commissary/internal/application/auth"
)

type signupRequest struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	ChannelName string `json:"channel_name"`
}

func (h *Handler) signup(w http.ResponseWriter, r *http.Request) {
	if !h.allow(w, r, "auth:"+clientIP(r), authPolicy) {
		return
	}
	var req signupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	user, channel, token, err := h.auth.Signup(r.Context(), authapp.SignupCommand{
		Email:       req.Email,
		Password:    req.Password,
		ChannelName: req.ChannelName,
	})
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.setSessionCookie(w, token)
	writeJSON(w, http.StatusCreated, sessionDTO(user, channel))
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	if !h.allow(w, r, "auth:"+clientIP(r), authPolicy) {
		return
	}
	var req loginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	token, err := h.auth.Login(r.Context(), req.Email, req.Password)
	if err != nil {
		h.writeError(w, err)
		return
	}
	user, err := h.auth.Authenticate(r.Context(), token)
	if err != nil {
		h.writeError(w, err)
		return
	}
	channel, err := h.channels.GetByUser(r.Context(), user.ID)
	if err != nil {
		h.writeError(w, err)
		return
	}
	h.setSessionCookie(w, token)
	writeJSON(w, http.StatusOK, sessionDTO(user, channel))
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		_ = h.auth.Logout(r.Context(), c.Value)
	}
	h.clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	user, channel, ok := h.requireChannel(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, sessionDTO(user, channel))
}
