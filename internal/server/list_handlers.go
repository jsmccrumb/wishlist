package server

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/jsmccrumb/wishlist/internal/store"
)

func validateItemURL(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", true
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < 0x20 || trimmed[i] == 0x7f {
			return "", false
		}
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return "", false
	}
	return trimmed, true
}

func (s *Server) renderInlineErrorTo(w http.ResponseWriter, target, msg string) {
	w.Header().Set("HX-Retarget", target)
	w.Header().Set("HX-Reswap", "innerHTML")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusUnprocessableEntity)
	_, _ = w.Write([]byte(`<p class="error-text">` + templateEscape(msg) + `</p>`))
}

func (s *Server) renderInlineError(w http.ResponseWriter, msg string) {
	s.renderInlineErrorTo(w, "#add-item-error", msg)
}

func (s *Server) mapStoreErr(w http.ResponseWriter, r *http.Request, u store.User, sess store.Session, err error) {
	if errors.Is(err, store.ErrNotFound) {
		s.renderError(w, r, &u, &sess, http.StatusNotFound, "Not Found", "The requested resource was not found.")
		return
	}
	if errors.Is(err, store.ErrForbidden) {
		s.renderError(w, r, &u, &sess, http.StatusForbidden, "Forbidden", "You do not have permission to perform this action.")
		return
	}
	s.renderError(w, r, &u, &sess, http.StatusInternalServerError, "Error", "An unexpected error occurred.")
}

// @spec LIST-001
func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	lists, err := s.store.GetUserLists(r.Context(), u.ID)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	if len(lists) == 0 {
		data := s.baseData(r, &u, &sess, "Create Your First Wish List")
		s.renderHTML(w, http.StatusOK, "create-first-list", data)
		return
	}
	http.Redirect(w, r, s.route("/lists/"+lists[0].ID), http.StatusFound)
}

// @spec LIST-002
func (s *Server) handleCreateList(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	_ = r.ParseForm()
	title := strings.TrimSpace(r.FormValue("recipient"))
	if title == "" {
		title = strings.TrimSpace(r.FormValue("title"))
	}
	if title == "" {
		s.renderError(w, r, &u, &sess, http.StatusUnprocessableEntity, "Invalid Input", "Recipient is required.")
		return
	}
	wl, err := s.store.CreateWishList(r.Context(), u.ID, title)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	http.Redirect(w, r, s.route("/lists/"+wl.ID), http.StatusFound)
}

// @spec LIST-003, LIST-004, LIST-005, CLAIM-001, CLAIM-002
func (s *Server) handleViewList(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	listID := r.PathValue("id")
	isOwner, canView, err := s.store.GetUserListRole(r.Context(), u.ID, listID)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	if isOwner {
		view, err := s.store.GetOwnerListView(r.Context(), u.ID, listID)
		if err != nil {
			s.mapStoreErr(w, r, u, sess, err)
			return
		}
		data := s.baseData(r, &u, &sess, view.List.Title)
		data["ActiveListID"] = view.List.ID
		data["View"] = view
		if u.Status != store.StatusPending {
			data["InviteURL"] = s.inviteURLForToken(r, view.List.InviteToken)
		}
		s.renderHTML(w, http.StatusOK, "owner-list", data)
		return
	}
	if u.Status == store.StatusPending {
		s.renderError(w, r, &u, &sess, http.StatusForbidden, "Pending Approval", "Your account is pending admin approval.")
		return
	}
	if canView {
		view, err := s.store.GetShopperListView(r.Context(), u.ID, listID)
		if err != nil {
			s.mapStoreErr(w, r, u, sess, err)
			return
		}
		data := s.baseData(r, &u, &sess, view.List.Title)
		data["ActiveNav"] = "shopping"
		data["View"] = view
		s.renderHTML(w, http.StatusOK, "shopper-list", data)
		return
	}
	s.renderError(w, r, &u, &sess, http.StatusForbidden, "Forbidden", "You do not have access to this wish list.")
}

// @spec LIST-007, LIST-015, UI-008
func (s *Server) handleAddItem(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	listID := r.PathValue("id")

	isOwner, _, err := s.store.GetUserListRole(r.Context(), u.ID, listID)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	if !isOwner {
		s.renderError(w, r, &u, &sess, http.StatusForbidden, "Forbidden", "Only the list owner can add items.")
		return
	}

	_ = r.ParseForm()
	title := strings.TrimSpace(r.FormValue("title"))
	rawURL := r.FormValue("url")
	notes := strings.TrimSpace(r.FormValue("notes"))
	hpRaw := strings.ToLower(strings.TrimSpace(r.FormValue("high_priority")))
	highPriority := hpRaw == "on" || hpRaw == "true" || hpRaw == "1"
	if title == "" {
		s.renderInlineError(w, "Title is required.")
		return
	}
	cleanURL, ok := validateItemURL(rawURL)
	if !ok {
		s.renderInlineError(w, "URL must be a valid http:// or https:// address.")
		return
	}

	it, err := s.store.AddItem(r.Context(), u.ID, listID, title, cleanURL, notes, highPriority)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	wl, _ := s.store.GetWishListByID(r.Context(), listID)
	ov := store.OwnerItemView{
		ID: it.ID, ListID: it.ListID, Title: it.Title, URL: it.URL, Notes: it.Notes, HighPriority: it.HighPriority, Position: it.Position,
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = s.tmpl.ExecuteTemplate(w, "owner-item-card", map[string]any{
		"Item":       ov,
		"HideClaims": wl.HideClaims,
		"Prefix":     s.prefix(),
	})
	_, _ = w.Write([]byte(`<div id="owner-empty" hx-swap-oob="delete"></div>`))
	_ = s.tmpl.ExecuteTemplate(w, "toast-oob", "Added "+it.Title)
}

// @spec LIST-017, LIST-015
func (s *Server) handleToggleItemPriority(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	itemID := r.PathValue("id")
	it, err := s.store.ToggleItemPriority(r.Context(), u.ID, itemID)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	view, err := s.store.GetOwnerListView(r.Context(), u.ID, it.ListID)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = s.tmpl.ExecuteTemplate(w, "owner-items", map[string]any{
		"Prefix": s.prefix(),
		"View":   view,
	})
}

func (s *Server) requireOwnedActiveItem(r *http.Request, u store.User, itemID string) (store.Item, error) {
	it, err := s.store.GetItem(r.Context(), itemID)
	if err != nil {
		return store.Item{}, err
	}
	isOwner, _, err := s.store.GetUserListRole(r.Context(), u.ID, it.ListID)
	if err != nil {
		return store.Item{}, err
	}
	if !isOwner {
		return store.Item{}, store.ErrForbidden
	}
	if it.OwnerDeletedAt != nil {
		return store.Item{}, store.ErrNotFound
	}
	return it, nil
}

// @spec LIST-018, LIST-015
func (s *Server) handleURLStatic(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	it, err := s.requireOwnedActiveItem(r, u, r.PathValue("id"))
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	ov := store.OwnerItemView{ID: it.ID, URL: it.URL}
	s.renderHTML(w, http.StatusOK, "item-url", map[string]any{"Item": ov, "Prefix": s.prefix()})
}

// @spec LIST-018, LIST-015
func (s *Server) handleURLEdit(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	it, err := s.requireOwnedActiveItem(r, u, r.PathValue("id"))
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	ov := store.OwnerItemView{ID: it.ID, URL: it.URL}
	s.renderHTML(w, http.StatusOK, "item-url-edit", map[string]any{"Item": ov, "Prefix": s.prefix()})
}

// @spec LIST-018, LIST-015
func (s *Server) handleURLUpdate(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	itemID := r.PathValue("id")
	if _, err := s.requireOwnedActiveItem(r, u, itemID); err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	_ = r.ParseForm()
	cleanURL, ok := validateItemURL(r.FormValue("url"))
	if !ok {
		s.renderInlineErrorTo(w, "#item-url-error-"+itemID, "URL must be a valid http:// or https:// address.")
		return
	}
	if err := s.store.UpdateItemURL(r.Context(), u.ID, itemID, cleanURL); err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	ov := store.OwnerItemView{ID: itemID, URL: cleanURL}
	s.renderHTML(w, http.StatusOK, "item-url", map[string]any{"Item": ov, "Prefix": s.prefix()})
}

// @spec LIST-008, LIST-015
func (s *Server) handleNotesStatic(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	it, err := s.requireOwnedActiveItem(r, u, r.PathValue("id"))
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	ov := store.OwnerItemView{ID: it.ID, Notes: it.Notes}
	s.renderHTML(w, http.StatusOK, "item-notes", map[string]any{"Item": ov, "Prefix": s.prefix()})
}

func (s *Server) handleNotesEdit(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	it, err := s.requireOwnedActiveItem(r, u, r.PathValue("id"))
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	ov := store.OwnerItemView{ID: it.ID, Notes: it.Notes}
	s.renderHTML(w, http.StatusOK, "item-notes-edit", map[string]any{"Item": ov, "Prefix": s.prefix()})
}

func (s *Server) handleNotesUpdate(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	itemID := r.PathValue("id")
	if _, err := s.requireOwnedActiveItem(r, u, itemID); err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	_ = r.ParseForm()
	notes := strings.TrimSpace(r.FormValue("notes"))
	if err := s.store.UpdateItemNotes(r.Context(), u.ID, itemID, notes); err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	ov := store.OwnerItemView{ID: itemID, Notes: notes}
	s.renderHTML(w, http.StatusOK, "item-notes", map[string]any{"Item": ov, "Prefix": s.prefix()})
}

// @spec LIST-009, LIST-015
func (s *Server) handleMoveItem(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	itemID := r.PathValue("id")
	it, err := s.requireOwnedActiveItem(r, u, itemID)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	dir := r.URL.Query().Get("direction")
	if dir == "" {
		_ = r.ParseForm()
		dir = r.FormValue("direction")
	}
	if dir != "up" && dir != "down" {
		s.renderError(w, r, &u, &sess, http.StatusBadRequest, "Bad Request", "Invalid move direction.")
		return
	}
	if err := s.store.MoveItem(r.Context(), u.ID, itemID, dir); err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	view, err := s.store.GetOwnerListView(r.Context(), u.ID, it.ListID)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	data := s.baseData(r, &u, &sess, view.List.Title)
	data["View"] = view
	s.renderHTML(w, http.StatusOK, "owner-items", data)
}

// @spec LIST-010, LIST-015
func (s *Server) handleDeleteItem(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	itemID := r.PathValue("id")
	if err := s.store.SoftDeleteItem(r.Context(), u.ID, itemID); err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
}

// @spec LIST-006, LIST-011, LIST-015
func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	listID := r.PathValue("id")

	isOwner, _, err := s.store.GetUserListRole(r.Context(), u.ID, listID)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	if !isOwner {
		s.renderError(w, r, &u, &sess, http.StatusForbidden, "Forbidden", "Only the owner can update settings.")
		return
	}

	_ = r.ParseForm()
	if r.Form.Has("hide_claims") {
		s.renderError(w, r, &u, &sess, http.StatusBadRequest, "Bad Request", "hide_claims is immutable after list creation.")
		return
	}
	var titlePtr *string
	var invPtr *bool
	if r.Form.Has("title") {
		t := strings.TrimSpace(r.FormValue("title"))
		if t == "" {
			s.renderError(w, r, &u, &sess, http.StatusUnprocessableEntity, "Invalid Input", "Title cannot be empty.")
			return
		}
		titlePtr = &t
	}
	if r.Form.Has("invites_enabled") {
		if u.Status == store.StatusPending {
			s.renderError(w, r, &u, &sess, http.StatusForbidden, "Pending Approval", "Pending admin approval — sharing is disabled until approved.")
			return
		}
		rawInv := strings.TrimSpace(r.FormValue("invites_enabled"))
		if rawInv == "true" {
			v := true
			invPtr = &v
		} else if rawInv == "false" {
			v := false
			invPtr = &v
		} else {
			s.renderError(w, r, &u, &sess, http.StatusBadRequest, "Bad Request", "Invalid invites_enabled value.")
			return
		}
	}

	if _, err := s.store.UpdateListSettings(r.Context(), u.ID, listID, titlePtr, invPtr); err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	view, err := s.store.GetOwnerListView(r.Context(), u.ID, listID)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	data := s.baseData(r, &u, &sess, view.List.Title)
	data["ActiveListID"] = view.List.ID
	data["View"] = view
	if u.Status != store.StatusPending {
		data["InviteURL"] = s.inviteURLForToken(r, view.List.InviteToken)
	}
	s.renderHTML(w, http.StatusOK, "owner-list-container", data)
}

// @spec LIST-012, LIST-015, LIST-016
func (s *Server) handleRegenerateInvite(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	listID := r.PathValue("id")
	isOwner, _, err := s.store.GetUserListRole(r.Context(), u.ID, listID)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	if !isOwner || u.Status == store.StatusPending {
		s.renderError(w, r, &u, &sess, http.StatusForbidden, "Forbidden", "Pending admin approval — sharing is disabled until approved.")
		return
	}
	wl, err := s.store.RegenerateInviteToken(r.Context(), u.ID, listID)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	s.renderHTML(w, http.StatusOK, "invite-box", map[string]any{
		"InviteURL": s.inviteURLForToken(r, wl.InviteToken),
	})
}

// @spec LIST-013, LIST-015, LIST-016
func (s *Server) handleRevokeAccess(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	listID := r.PathValue("id")
	isOwner, _, err := s.store.GetUserListRole(r.Context(), u.ID, listID)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	if !isOwner || u.Status == store.StatusPending {
		s.renderError(w, r, &u, &sess, http.StatusForbidden, "Forbidden", "Pending admin approval — sharing is disabled until approved.")
		return
	}
	if err := s.store.RevokeAccess(r.Context(), u.ID, listID, r.PathValue("userId")); err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
}

// @spec LIST-014, LIST-016
func (s *Server) handleRedeemInvite(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	sess := currentSession(r)
	tok := r.PathValue("token")
	wl, err := s.store.GetWishListByInviteToken(r.Context(), tok)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	isOwner, canView, err := s.store.GetUserListRole(r.Context(), u.ID, wl.ID)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	if isOwner {
		http.Redirect(w, r, s.route("/lists/"+wl.ID), http.StatusFound)
		return
	}
	if u.Status == store.StatusPending {
		s.renderError(w, r, &u, &sess, http.StatusForbidden, "Pending Approval", "Your account is pending admin approval.")
		return
	}
	owner, err := s.store.GetUserByID(r.Context(), wl.OwnerID)
	if err != nil {
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	if owner.Status == store.StatusPending {
		s.renderError(w, r, &u, &sess, http.StatusForbidden, "Sharing Disabled", "This list cannot be shared while its owner is pending approval.")
		return
	}
	if canView {
		http.Redirect(w, r, s.route("/lists/"+wl.ID), http.StatusFound)
		return
	}
	if revoked, err := s.store.IsInviteRevoked(r.Context(), u.ID, wl.ID, wl.InviteToken); err == nil && revoked {
		s.renderError(w, r, &u, &sess, http.StatusForbidden, "Link Expired", "This link is expired, ask for a new one.")
		return
	}
	if !wl.InvitesEnabled {
		data := s.baseData(r, &u, &sess, "Invites Disabled")
		s.renderHTML(w, http.StatusForbidden, "invite-disabled", data)
		return
	}
	if err := s.store.GrantViewAccess(r.Context(), u.ID, tok); err != nil {
		if errors.Is(err, store.ErrRevokedLink) {
			s.renderError(w, r, &u, &sess, http.StatusForbidden, "Link Expired", "This link is expired, ask for a new one.")
			return
		}
		s.mapStoreErr(w, r, u, sess, err)
		return
	}
	http.Redirect(w, r, s.route("/lists/"+wl.ID), http.StatusFound)
}
