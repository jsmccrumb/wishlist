package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jsmccrumb/wishlist/internal/config"
	"github.com/jsmccrumb/wishlist/internal/store"
)

const (
	SessionCookieName = "wl_session"
	CSRFCookieName    = "wl_csrf"
	SessionTTL        = 400 * 24 * time.Hour
	AuthTokenTTL      = 1 * time.Hour
)

func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// @spec AUTH-006
func SafeNextRedirect(cfg config.Config, next string) string {
	prefix := cfg.PathPrefix()
	fallback := prefix + "/"

	if next == "" {
		return fallback
	}
	for i := 0; i < len(next); i++ {
		if next[i] < 0x20 || next[i] == 0x7f {
			return fallback
		}
	}
	if strings.Contains(next, "\\") || strings.Contains(next, "://") {
		return fallback
	}
	if strings.HasPrefix(next, "//") {
		return fallback
	}

	pathOnly := next
	rawQuery := ""
	if idx := strings.IndexByte(next, '?'); idx != -1 {
		pathOnly = next[:idx]
		rawQuery = next[idx:]
	}

	if prefix != "" && strings.HasPrefix(pathOnly, prefix+"/") {
		pathOnly = strings.TrimPrefix(pathOnly, prefix)
	} else if prefix != "" && pathOnly == prefix {
		return fallback
	}

	if strings.HasPrefix(pathOnly, "//") {
		return fallback
	}

	allowed := strings.HasPrefix(pathOnly, "/invite/") ||
		strings.HasPrefix(pathOnly, "/lists/") ||
		pathOnly == "/shopping"
	if !allowed {
		return fallback
	}

	return prefix + pathOnly + rawQuery
}

// @spec AUTH-004, AUTH-005, UI-003
func SetSessionCookie(w http.ResponseWriter, r *http.Request, cfg config.Config, sessionID string) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    sessionID,
		Path:     config.NormalizeBasePath(cfg.BasePath),
		MaxAge:   int(SessionTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   cfg.ShouldSetSecureCookie(r.TLS != nil, r.Header.Get("X-Forwarded-Proto")),
	})
}

// @spec AUTH-007
func ClearSessionCookie(w http.ResponseWriter, r *http.Request, cfg config.Config) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     config.NormalizeBasePath(cfg.BasePath),
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   cfg.ShouldSetSecureCookie(r.TLS != nil, r.Header.Get("X-Forwarded-Proto")),
	})
}

// @spec AUTH-009, UI-003
func EnsurePreAuthCSRFCookie(w http.ResponseWriter, r *http.Request, cfg config.Config) string {
	if c, err := r.Cookie(CSRFCookieName); err == nil && len(c.Value) >= 16 {
		return c.Value
	}
	tok, err := RandomToken(32)
	if err != nil {
		tok = "fallback-csrf-token"
	}
	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookieName,
		Value:    tok,
		Path:     config.NormalizeBasePath(cfg.BasePath),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   cfg.ShouldSetSecureCookie(r.TLS != nil, r.Header.Get("X-Forwarded-Proto")),
	})
	return tok
}

// @spec AUTH-009
func ValidatePreAuthCSRF(r *http.Request) bool {
	c, err := r.Cookie(CSRFCookieName)
	if err != nil || c.Value == "" {
		return false
	}
	_ = r.ParseForm()
	formTok := r.FormValue("_csrf")
	if formTok == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(c.Value), []byte(formTok)) == 1
}

// @spec AUTH-008
func ValidateSessionCSRF(r *http.Request, sess store.Session) bool {
	tok := r.Header.Get("X-CSRF-Token")
	if tok == "" {
		_ = r.ParseForm()
		tok = r.FormValue("_csrf")
	}
	if tok == "" || sess.CSRFToken == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(sess.CSRFToken), []byte(tok)) == 1
}

// @spec AUTH-003
func SetNoStoreHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Vary", "HX-Request")
}

// @spec AUTH-002
func RedirectToLogin(w http.ResponseWriter, r *http.Request, cfg config.Config) {
	prefix := cfg.PathPrefix()
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", prefix+"/login")
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	target := prefix + "/login"
	reqPath := r.URL.RequestURI()
	// Preserve ?next= for allowlisted paths
	if SafeNextRedirect(cfg, reqPath) != prefix+"/" {
		target += "?next=" + url.QueryEscape(reqPath)
	}
	http.Redirect(w, r, target, http.StatusFound)
}
