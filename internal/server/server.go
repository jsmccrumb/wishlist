package server

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"html/template"
	"io/fs"
	"net/http"
	"strings"

	"github.com/jsmccrumb/wishlist/internal/auth"
	"github.com/jsmccrumb/wishlist/internal/config"
	"github.com/jsmccrumb/wishlist/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static/*
var staticFS embed.FS

type contextKey int

const (
	ctxUserKey contextKey = iota
	ctxSessionKey
)

type Server struct {
	cfg    config.Config
	store  store.Store
	mail   auth.MailSender
	outbox *auth.DevOutbox
	tmpl   *template.Template
	mux    *http.ServeMux
}

func New(cfg config.Config, st store.Store, outbox *auth.DevOutbox) (*Server, error) {
	return NewWithMail(cfg, st, outbox, outbox)
}

// @spec UI-001, UI-002, UI-005
func NewWithMail(cfg config.Config, st store.Store, mail auth.MailSender, outbox *auth.DevOutbox) (*Server, error) {
	funcs := template.FuncMap{
		"dict": func(kv ...any) (map[string]any, error) {
			if len(kv)%2 != 0 {
				return nil, errors.New("dict requires even number of args")
			}
			m := make(map[string]any, len(kv)/2)
			for i := 0; i < len(kv); i += 2 {
				k, ok := kv[i].(string)
				if !ok {
					return nil, errors.New("dict keys must be strings")
				}
				m[k] = kv[i+1]
			}
			return m, nil
		},
	}
	tmpl, err := template.New("root").Funcs(funcs).ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}

	s := &Server{
		cfg:    cfg,
		store:  st,
		mail:   mail,
		outbox: outbox,
		tmpl:   tmpl,
		mux:    http.NewServeMux(),
	}
	s.registerRoutes()
	return s, nil
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) prefix() string {
	return s.cfg.PathPrefix()
}

func (s *Server) route(p string) string {
	return s.prefix() + p
}

// @spec AUTH-001, AUTH-012, UI-001, UI-002
func (s *Server) registerRoutes() {
	p := s.prefix()

	// Health check (both prefixed and root when non-root BASE_PATH)
	s.mux.HandleFunc("GET "+p+"/healthz", s.handleHealthz)
	if p != "" {
		s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	}

	// Embedded static assets
	staticSub, _ := fs.Sub(staticFS, "static")
	s.mux.Handle("GET "+p+"/static/", http.StripPrefix(p+"/static/", http.FileServer(http.FS(staticSub))))

	// Public auth routes
	s.mux.HandleFunc("GET "+p+"/login", s.handleLoginGet)
	s.mux.HandleFunc("POST "+p+"/login", s.handleLoginPost)
	s.mux.HandleFunc("GET "+p+"/signup", s.handleSignupGet)
	s.mux.HandleFunc("POST "+p+"/signup", s.handleSignupPost)

	if s.cfg.NoEnv && s.outbox != nil {
		s.mux.HandleFunc("GET "+p+"/dev/outbox", s.handleDevOutbox)
	}

	// Authenticated routes
	s.mux.HandleFunc("POST "+p+"/logout", s.requireAuth(s.handleLogout))
	s.mux.HandleFunc("GET "+p+"/{$}", s.requireAuth(s.handleHome))
	if p != "" {
		s.mux.HandleFunc("GET "+p, s.requireAuth(s.handleHome))
	}
	s.mux.HandleFunc("POST "+p+"/lists", s.requireAuth(s.handleCreateList))
	s.mux.HandleFunc("GET "+p+"/lists/{id}", s.requireAuth(s.handleViewList))
	s.mux.HandleFunc("POST "+p+"/lists/{id}/items", s.requireAuth(s.handleAddItem))
	s.mux.HandleFunc("PATCH "+p+"/lists/{id}/settings", s.requireAuth(s.handleUpdateSettings))
	s.mux.HandleFunc("POST "+p+"/lists/{id}/invite/regenerate", s.requireAuth(s.handleRegenerateInvite))
	s.mux.HandleFunc("DELETE "+p+"/lists/{id}/access/{userId}", s.requireAuth(s.handleRevokeAccess))

	s.mux.HandleFunc("GET "+p+"/items/{id}/url", s.requireAuth(s.handleURLStatic))
	s.mux.HandleFunc("GET "+p+"/items/{id}/url/edit", s.requireAuth(s.handleURLEdit))
	s.mux.HandleFunc("PATCH "+p+"/items/{id}/url", s.requireAuth(s.handleURLUpdate))
	s.mux.HandleFunc("GET "+p+"/items/{id}/notes", s.requireAuth(s.handleNotesStatic))
	s.mux.HandleFunc("GET "+p+"/items/{id}/notes/edit", s.requireAuth(s.handleNotesEdit))
	s.mux.HandleFunc("PATCH "+p+"/items/{id}/notes", s.requireAuth(s.handleNotesUpdate))
	s.mux.HandleFunc("PATCH "+p+"/items/{id}/priority", s.requireAuth(s.handleToggleItemPriority))
	s.mux.HandleFunc("POST "+p+"/items/{id}/priority", s.requireAuth(s.handleToggleItemPriority))
	s.mux.HandleFunc("POST "+p+"/items/{id}/move", s.requireAuth(s.handleMoveItem))
	s.mux.HandleFunc("DELETE "+p+"/items/{id}", s.requireAuth(s.handleDeleteItem))

	s.mux.HandleFunc("GET "+p+"/invite/{token}", s.requireAuth(s.handleRedeemInvite))

	s.mux.HandleFunc("GET "+p+"/shopping", s.requireAuth(s.handleShopping))
	s.mux.HandleFunc("POST "+p+"/items/{id}/claim", s.requireAuth(s.handleClaimItem))
	s.mux.HandleFunc("POST "+p+"/claims/{claimId}/unclaim", s.requireAuth(s.handleUnclaimItem))
	s.mux.HandleFunc("DELETE "+p+"/claims/{claimId}/unclaim", s.requireAuth(s.handleUnclaimItem))
	s.mux.HandleFunc("PATCH "+p+"/claims/{claimId}/status", s.requireAuth(s.handleUpdateClaimStatus))
	s.mux.HandleFunc("POST "+p+"/claims/{claimId}/status", s.requireAuth(s.handleUpdateClaimStatus))
	s.mux.HandleFunc("PATCH "+p+"/claims/{claimId}/purchased", s.requireAuth(s.handleUpdateClaimStatus))
	s.mux.HandleFunc("POST "+p+"/claims/{claimId}/purchased", s.requireAuth(s.handleUpdateClaimStatus))

	// User settings (@spec UI-004)
	s.mux.HandleFunc("PATCH "+p+"/settings/theme", s.requireAuth(s.handleUpdateTheme))

	// Admin routes (@spec AUTH-014, AUTH-015)
	s.mux.HandleFunc("GET "+p+"/admin/users", s.requireAuth(s.handleAdminUsers))
	s.mux.HandleFunc("POST "+p+"/admin/users/{id}/approve", s.requireAuth(s.handleApproveUser))
	s.mux.HandleFunc("GET "+p+"/admin/pending-badge", s.requireAuth(s.handleAdminPendingBadge))

	// Catch-all 404 inside auth boundary & styled error shell (@spec AUTH-002, UI-006)
	s.mux.HandleFunc("/", s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		u := currentUser(r)
		sess := currentSession(r)
		s.renderError(w, r, &u, &sess, http.StatusNotFound, "Not Found", "The requested page was not found.")
	}))
}

// @spec AUTH-002, AUTH-003, AUTH-008
func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(auth.SessionCookieName)
		if err != nil || c.Value == "" {
			auth.RedirectToLogin(w, r, s.cfg)
			return
		}
		sess, user, err := s.store.GetSession(r.Context(), c.Value)
		if err != nil {
			auth.RedirectToLogin(w, r, s.cfg)
			return
		}
		// @spec AUTH-003: refresh session for another 400 days on every interaction
		_ = s.store.RefreshSession(r.Context(), sess.ID, auth.SessionTTL)
		auth.SetSessionCookie(w, r, s.cfg, sess.ID)
		auth.SetNoStoreHeaders(w)

		if r.Method == http.MethodPost || r.Method == http.MethodPatch || r.Method == http.MethodPut || r.Method == http.MethodDelete {
			if !auth.ValidateSessionCSRF(r, sess) {
				s.renderError(w, r, &user, &sess, http.StatusForbidden, "Forbidden", "Invalid or missing CSRF token.")
				return
			}
		}

		ctx := context.WithValue(r.Context(), ctxUserKey, user)
		ctx = context.WithValue(ctx, ctxSessionKey, sess)
		next(w, r.WithContext(ctx))
	}
}

func currentUser(r *http.Request) store.User {
	u, _ := r.Context().Value(ctxUserKey).(store.User)
	return u
}

func currentSession(r *http.Request) store.Session {
	s, _ := r.Context().Value(ctxSessionKey).(store.Session)
	return s
}

func (s *Server) currentUserOptional(r *http.Request) (*store.User, *store.Session) {
	c, err := r.Cookie(auth.SessionCookieName)
	if err != nil || c.Value == "" {
		return nil, nil
	}
	sess, u, err := s.store.GetSession(r.Context(), c.Value)
	if err != nil {
		return nil, nil
	}
	return &u, &sess
}

func (s *Server) baseData(r *http.Request, u *store.User, sess *store.Session, title string) map[string]any {
	relPath := strings.TrimPrefix(r.URL.Path, s.prefix())
	activeNav := ""
	switch {
	case strings.HasPrefix(relPath, "/shopping"):
		activeNav = "shopping"
	case strings.HasPrefix(relPath, "/admin"):
		activeNav = "admin"
	case relPath == "" || relPath == "/" || strings.HasPrefix(relPath, "/lists"):
		activeNav = "lists"
	}
	data := map[string]any{
		"Prefix":    s.prefix(),
		"Title":     title,
		"User":      u,
		"Theme":     "minimal",
		"ActiveNav": activeNav,
	}
	if sess != nil {
		data["CSRFToken"] = sess.CSRFToken
	}
	if u != nil {
		if u.Theme != "" {
			data["Theme"] = u.Theme
		}
		lists, _ := s.store.GetUserLists(r.Context(), u.ID)
		data["UserLists"] = lists
		data["IsAdmin"] = u.Role == store.RoleAdmin
		data["IsPending"] = u.Status == store.StatusPending
		if u.Role == store.RoleAdmin {
			cnt, _ := s.store.CountPendingUsers(r.Context())
			data["PendingCount"] = cnt
		}
	}
	return data
}

func (s *Server) renderHTML(w http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		http.Error(w, "template error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

// @spec UI-006, UI-008
func (s *Server) renderError(w http.ResponseWriter, r *http.Request, u *store.User, sess *store.Session, status int, heading, msg string) {
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Reswap", "none")
		s.renderHTML(w, status, "toast-oob", msg)
		return
	}
	data := s.baseData(r, u, sess, heading)
	data["Status"] = status
	data["Heading"] = heading
	data["Message"] = msg
	s.renderHTML(w, status, "error-page", data)
}

func (s *Server) externalOrigin(r *http.Request) string {
	if s.cfg.BaseURL != "" {
		return s.cfg.BaseURL
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (s *Server) inviteURLForToken(r *http.Request, token string) string {
	return s.externalOrigin(r) + s.route("/invite/"+token)
}
