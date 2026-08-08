package http

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"time"

	videoapp "commissary/internal/application/video"
	"commissary/internal/domain/account"
)

const sessionCookie = "session"

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (h *Handler) requireUser(w http.ResponseWriter, r *http.Request) (*account.User, bool) {
	user, err := h.currentUser(r)
	if err != nil {
		if h.opts.IsUnavailable(err) {
			http.Error(w, "service unavailable", http.StatusServiceUnavailable)
			return nil, false
		}
		http.Error(w, "not authenticated", http.StatusUnauthorized)
		return nil, false
	}
	if user == nil {
		http.Error(w, "not authenticated", http.StatusUnauthorized)
		return nil, false
	}
	return user, true
}

func (h *Handler) currentUser(r *http.Request) (*account.User, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil, nil
	}
	return h.auth.Authenticate(r.Context(), c.Value)
}

func (h *Handler) viewer(r *http.Request) videoapp.Viewer {
	v := videoapp.Viewer{}
	user, err := h.currentUser(r)
	if err == nil && user != nil {
		v.UserID = user.ID
		if c, err := h.channels.GetByUser(r.Context(), user.ID); err == nil {
			v.ChannelID = string(c.ID)
		}
		v.Hash = h.viewerHash("u:" + string(user.ID))
		return v
	}
	v.Hash = h.viewerHash("a:" + clientIP(r) + "|" + r.UserAgent())
	return v
}

func (h *Handler) viewerHash(identity string) string {
	sum := sha256.Sum256([]byte(h.opts.ViewSalt + "|" + identity))
	return hex.EncodeToString(sum[:16])
}

func (h *Handler) requireChannel(w http.ResponseWriter, r *http.Request) (*account.User, *account.Channel, bool) {
	user, ok := h.requireUser(w, r)
	if !ok {
		return nil, nil, false
	}
	channel, err := h.channels.GetByUser(r.Context(), user.ID)
	if err != nil {
		h.writeError(w, err)
		return nil, nil, false
	}
	return user, channel, true
}

func (h *Handler) setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   h.opts.SecureCookies,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(30 * 24 * time.Hour),
	})
}

func (h *Handler) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   h.opts.SecureCookies,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}
