package server

import (
	"bytes"
	"errors"
	"net/http"
	"strings"

	"github.com/jsmccrumb/wishlist/internal/store"
)

// @spec CLAIM-009, CLAIM-010, CLAIM-011
func (s *Server) handleShopping(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	if u.Status == store.StatusPending {
		s.renderError(w, r, &u, &sess, http.StatusForbidden, "Pending Approval", "Your account is pending admin approval.")
		return
	}
	dash, err := s.store.GetShoppingDashboard(r.Context(), u.ID)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	data := s.baseData(r, &u, &sess, "Shopping For")
	data["Dashboard"] = dash
	s.renderHTML(w, http.StatusOK, "shopping", data)
}

// @spec CLAIM-003, CLAIM-004, CLAIM-005, CLAIM-011
func (s *Server) handleClaimItem(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	if u.Status == store.StatusPending {
		s.renderError(w, r, &u, &sess, http.StatusForbidden, "Pending Approval", "Your account is pending admin approval.")
		return
	}
	itemID := r.PathValue("id")
	viewMode := r.URL.Query().Get("view")
	if viewMode == "" {
		viewMode = "list"
	}

	claimed, err := s.store.ClaimItem(r.Context(), u.ID, itemID)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrAlreadyClaimed):
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusConflict)
			_ = s.tmpl.ExecuteTemplate(w, "toast-oob", "Already in someone else's cart")
		case errors.Is(err, store.ErrItemRemoved):
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusConflict)
			_ = s.tmpl.ExecuteTemplate(w, "toast-oob", "Item was removed by owner")
		case errors.Is(err, store.ErrForbidden):
			s.renderError(w, r, &u, &sess, http.StatusForbidden, "Forbidden", "Access revoked or forbidden.")
		default:
			s.mapStoreErr(w, r, u, sess, err)
		}
		return
	}

	view, err := s.store.GetShopperListView(r.Context(), u.ID, claimed.ListID)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}

	var buf bytes.Buffer
	if viewMode == "shopping" {
		// If slots remain for this item, re-render the single available-item card; otherwise empty outerHTML removes it.
		for _, av := range view.AvailableItems {
			if av.ID == itemID {
				_ = s.tmpl.ExecuteTemplate(&buf, "available-item-card", map[string]any{
					"Item":   av,
					"View":   "shopping",
					"Prefix": s.prefix(),
				})
				break
			}
		}
		_ = s.tmpl.ExecuteTemplate(&buf, "toast-oob", "Added to your cart")
	} else {
		var availBuf bytes.Buffer
		_ = s.tmpl.ExecuteTemplate(&availBuf, "available-items", map[string]any{
			"Prefix": s.prefix(),
			"View":   view,
		})
		availHTML := strings.Replace(availBuf.String(), `<div id="available-items">`, `<div id="available-items" hx-swap-oob="outerHTML:#available-items">`, 1)
		buf.WriteString(availHTML)
		buf.WriteString(`<div id="claimed-empty" hx-swap-oob="delete"></div>`)
		buf.WriteString(`<div id="claimed-drawer" hx-swap-oob="beforeend:#claimed-drawer">`)
		_ = s.tmpl.ExecuteTemplate(&buf, "claimed-card", map[string]any{
			"Claim":  claimed,
			"View":   "list",
			"Prefix": s.prefix(),
		})
		buf.WriteString(`</div>`)
		_ = s.tmpl.ExecuteTemplate(&buf, "toast-oob", "Added to your cart")
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = buf.WriteTo(w)
}

// @spec CLAIM-006, CLAIM-007, CLAIM-011
func (s *Server) handleUnclaimItem(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	if u.Status == store.StatusPending {
		s.renderError(w, r, &u, &sess, http.StatusForbidden, "Pending Approval", "Your account is pending admin approval.")
		return
	}
	claimID := r.PathValue("claimId")
	viewMode := r.URL.Query().Get("view")
	if viewMode == "" {
		viewMode = "list"
	}

	listID, deleted, err := s.store.UnclaimItem(r.Context(), u.ID, claimID)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}

	var buf bytes.Buffer
	if viewMode == "list" {
		view, err := s.store.GetShopperListView(r.Context(), u.ID, listID)
		if err == nil {
			if len(view.ClaimedByMe) == 0 {
				buf.WriteString(`<div id="claimed-drawer" hx-swap-oob="beforeend:#claimed-drawer"><p id="claimed-empty" class="text-muted">Your cart is empty for this list.</p></div>`)
			}
			if !deleted {
				var availBuf bytes.Buffer
				_ = s.tmpl.ExecuteTemplate(&availBuf, "available-items", map[string]any{
					"Prefix": s.prefix(),
					"View":   view,
				})
				buf.WriteString(strings.Replace(availBuf.String(), `<div id="available-items">`, `<div id="available-items" hx-swap-oob="outerHTML:#available-items">`, 1))
			}
		}
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = buf.WriteTo(w)
}

// @spec CLAIM-008, CLAIM-011
func (s *Server) handleUpdateClaimStatus(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	if u.Status == store.StatusPending {
		s.renderError(w, r, &u, &sess, http.StatusForbidden, "Pending Approval", "Your account is pending admin approval.")
		return
	}
	claimID := r.PathValue("claimId")
	viewMode := r.URL.Query().Get("view")
	if viewMode == "" {
		viewMode = "list"
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status == "" {
		_ = r.ParseForm()
		status = strings.TrimSpace(r.FormValue("status"))
	}
	if !store.ValidClaimStatuses[status] {
		s.renderError(w, r, &u, &sess, http.StatusBadRequest, "Bad Request", "Status must be in_cart, bought, or wrapped.")
		return
	}
	claimed, err := s.store.SetClaimStatus(r.Context(), u.ID, claimID, status)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	s.renderHTML(w, http.StatusOK, "claimed-card", map[string]any{
		"Claim":  claimed,
		"View":   viewMode,
		"Prefix": s.prefix(),
	})
}

func templateEscape(s string) string {
	var b bytes.Buffer
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&#34;")
		case '\'':
			b.WriteString("&#39;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func intStr(n int) string {
	if n == 0 {
		return "0"
	}
	neg := false
	if n < 0 {
		neg = true
		n = -n
	}
	var digits [20]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		digits[i] = '-'
	}
	return string(digits[i:])
}
