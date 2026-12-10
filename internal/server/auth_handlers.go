package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jsmccrumb/wishlist/internal/auth"
	"github.com/jsmccrumb/wishlist/internal/store"
)

// @spec AUTH-001
func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

// @spec AUTH-012
func (s *Server) handleDevOutbox(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.NoEnv || s.outbox == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.outbox.Messages())
}

// @spec AUTH-006, AUTH-009, AUTH-013
func (s *Server) handleLoginGet(w http.ResponseWriter, r *http.Request) {
	if u, _ := s.currentUserOptional(r); u != nil {
		http.Redirect(w, r, s.route("/"), http.StatusFound)
		return
	}
	csrf := auth.EnsurePreAuthCSRFCookie(w, r, s.cfg)
	nextParam := r.URL.Query().Get("next")
	data := s.baseData(r, nil, nil, "Log In")
	data["PreAuthCSRF"] = csrf
	if nextParam != "" && auth.SafeNextRedirect(s.cfg, nextParam) != s.route("/") {
		data["Next"] = nextParam
	}
	s.renderHTML(w, http.StatusOK, "login", data)
}

// @spec AUTH-005, AUTH-006, AUTH-009
func (s *Server) handleLoginPost(w http.ResponseWriter, r *http.Request) {
	if !auth.ValidatePreAuthCSRF(r) {
		s.renderError(w, r, nil, nil, http.StatusForbidden, "Forbidden", "Invalid CSRF token.")
		return
	}
	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	nextParam := r.FormValue("next")

	renderFail := func(status int, msg string) {
		csrf := auth.EnsurePreAuthCSRFCookie(w, r, s.cfg)
		data := s.baseData(r, nil, nil, "Log In")
		data["PreAuthCSRF"] = csrf
		data["Username"] = username
		data["Next"] = nextParam
		data["Error"] = msg
		s.renderHTML(w, status, "login", data)
	}

	u, err := s.store.GetUserByUsername(r.Context(), username)
	if err != nil || !auth.VerifyPassword(password, u.PasswordHash) {
		renderFail(http.StatusUnauthorized, "Invalid username or password.")
		return
	}

	if oldCookie, err := r.Cookie(auth.SessionCookieName); err == nil && oldCookie.Value != "" {
		_ = s.store.DeleteSession(r.Context(), oldCookie.Value)
	}

	sess, err := s.store.CreateSession(r.Context(), u.ID, auth.SessionTTL)
	if err != nil {
		renderFail(http.StatusInternalServerError, "Failed to create session.")
		return
	}
	auth.SetSessionCookie(w, r, s.cfg, sess.ID)
	http.Redirect(w, r, auth.SafeNextRedirect(s.cfg, nextParam), http.StatusFound)
}

// @spec AUTH-006, AUTH-009, AUTH-013
func (s *Server) handleSignupGet(w http.ResponseWriter, r *http.Request) {
	if u, _ := s.currentUserOptional(r); u != nil {
		http.Redirect(w, r, s.route("/"), http.StatusFound)
		return
	}
	csrf := auth.EnsurePreAuthCSRFCookie(w, r, s.cfg)
	nextParam := r.URL.Query().Get("next")
	data := s.baseData(r, nil, nil, "Sign Up")
	data["PreAuthCSRF"] = csrf
	if nextParam != "" && auth.SafeNextRedirect(s.cfg, nextParam) != s.route("/") {
		data["Next"] = nextParam
	}
	s.renderHTML(w, http.StatusOK, "signup", data)
}

// @spec AUTH-004, AUTH-006, AUTH-009
func (s *Server) handleSignupPost(w http.ResponseWriter, r *http.Request) {
	if !auth.ValidatePreAuthCSRF(r) {
		s.renderError(w, r, nil, nil, http.StatusForbidden, "Forbidden", "Invalid CSRF token.")
		return
	}
	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	nextParam := r.FormValue("next")

	renderFail := func(status int, msg string) {
		csrf := auth.EnsurePreAuthCSRFCookie(w, r, s.cfg)
		data := s.baseData(r, nil, nil, "Sign Up")
		data["PreAuthCSRF"] = csrf
		data["Username"] = username
		data["Next"] = nextParam
		data["Error"] = msg
		s.renderHTML(w, status, "signup", data)
	}

	if username == "" {
		renderFail(http.StatusUnprocessableEntity, "Username is required.")
		return
	}
	if len(password) < 8 {
		renderFail(http.StatusUnprocessableEntity, "Password must be at least 8 characters.")
		return
	}

	hash, err := auth.HashPassword(password)
	if err != nil {
		renderFail(http.StatusInternalServerError, "Failed to hash password.")
		return
	}
	u, err := s.store.CreateUser(r.Context(), username, hash)
	if err != nil {
		if errors.Is(err, store.ErrUsernameExists) {
			renderFail(http.StatusConflict, "That username is already taken.")
			return
		}
		renderFail(http.StatusInternalServerError, "Failed to create account.")
		return
	}
	if _, err := s.store.EnsurePrimaryList(r.Context(), u.ID); err != nil {
		renderFail(http.StatusInternalServerError, "Failed to initialize wish list.")
		return
	}

	sess, err := s.store.CreateSession(r.Context(), u.ID, auth.SessionTTL)
	if err != nil {
		renderFail(http.StatusInternalServerError, "Failed to create session.")
		return
	}
	auth.SetSessionCookie(w, r, s.cfg, sess.ID)
	http.Redirect(w, r, auth.SafeNextRedirect(s.cfg, nextParam), http.StatusFound)
}

// @spec AUTH-007
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	sess := currentSession(r)
	_ = s.store.DeleteSession(r.Context(), sess.ID)
	auth.ClearSessionCookie(w, r, s.cfg)
	http.Redirect(w, r, s.route("/login"), http.StatusFound)
}

// @spec AUTH-014
func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	if u.Role != store.RoleAdmin {
		s.renderError(w, r, &u, &sess, http.StatusForbidden, "Forbidden", "Admin access required.")
		return
	}
	pending, err := s.store.ListPendingUsers(r.Context(), u.ID)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	data := s.baseData(r, &u, &sess, "Approve Users")
	data["PendingUsers"] = pending
	s.renderHTML(w, http.StatusOK, "admin-users", data)
}

// @spec AUTH-014
func (s *Server) handleApproveUser(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	if u.Role != store.RoleAdmin {
		s.renderError(w, r, &u, &sess, http.StatusForbidden, "Forbidden", "Admin access required.")
		return
	}
	targetID := r.PathValue("id")
	if err := s.store.ApproveUser(r.Context(), u.ID, targetID); err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	cnt, _ := s.store.CountPendingUsers(r.Context())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = s.tmpl.ExecuteTemplate(w, "admin-pending-badge-oob", map[string]any{
		"Prefix":       s.prefix(),
		"PendingCount": cnt,
	})
}

// @spec AUTH-015
func (s *Server) handleAdminPendingBadge(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	if u.Role != store.RoleAdmin {
		s.renderError(w, r, &u, &sess, http.StatusForbidden, "Forbidden", "Admin access required.")
		return
	}
	cnt, _ := s.store.CountPendingUsers(r.Context())
	s.renderHTML(w, http.StatusOK, "admin-pending-badge", map[string]any{
		"Prefix":       s.prefix(),
		"PendingCount": cnt,
	})
}

// @spec UI-004
func (s *Server) handleUpdateTheme(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	_ = r.ParseForm()
	theme := strings.TrimSpace(r.FormValue("theme"))
	if !store.ValidThemes[theme] {
		s.renderError(w, r, &u, &sess, http.StatusBadRequest, "Bad Request", "Invalid theme.")
		return
	}
	if err := s.store.UpdateUserTheme(r.Context(), u.ID, theme); err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	s.renderHTML(w, http.StatusOK, "settings-popover", map[string]any{
		"Prefix": s.prefix(),
		"Theme":  theme,
	})
}
