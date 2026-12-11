package store

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// @spec STORE-001, STORE-005, STORE-006, STORE-007, STORE-008, STORE-009, STORE-010, STORE-011
type GraphStore struct {
	mu           sync.RWMutex
	users         map[string]User
	usernameIndex map[string]string
	lists        map[string]WishList
	tokenIndex   map[string]string
	items         map[string]Item
	claims        map[string]Claim
	canView       map[string]map[string]time.Time // listID -> userID -> grantedAt
	revokedTokens map[string]map[string]string    // listID -> userID -> inviteToken
	sessions      map[string]Session
	authTokens    map[string]AuthToken
}

func NewGraphStore() *GraphStore {
	return &GraphStore{
		users:         make(map[string]User),
		usernameIndex: make(map[string]string),
		lists:         make(map[string]WishList),
		tokenIndex:    make(map[string]string),
		items:         make(map[string]Item),
		claims:        make(map[string]Claim),
		canView:       make(map[string]map[string]time.Time),
		revokedTokens: make(map[string]map[string]string),
		sessions:      make(map[string]Session),
		authTokens:    make(map[string]AuthToken),
	}
}

func (g *GraphStore) Close(context.Context) error { return nil }

func canonicalUsername(u string) string {
	return strings.ToLower(strings.TrimSpace(u))
}

func randomURLToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// @spec STORE-005, STORE-011, STORE-012
func (g *GraphStore) CreateUser(_ context.Context, username, passwordHash string) (User, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	trimmed := strings.TrimSpace(username)
	key := canonicalUsername(trimmed)
	if _, exists := g.usernameIndex[key]; exists {
		return User{}, ErrUsernameExists
	}
	role := RoleUser
	status := StatusPending
	if len(g.users) == 0 {
		role = RoleAdmin
		status = StatusApproved
	}
	u := User{
		ID:           uuid.NewString(),
		Username:     trimmed,
		PasswordHash: passwordHash,
		Role:         role,
		Status:       status,
		Theme:        "minimal",
		CreatedAt:    time.Now().UTC(),
	}
	g.users[u.ID] = u
	g.usernameIndex[key] = u.ID
	return u, nil
}

// @spec STORE-013
func (g *GraphStore) ApproveUser(_ context.Context, adminID, targetUserID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	admin, ok := g.users[adminID]
	if !ok || admin.Role != RoleAdmin {
		return ErrForbidden
	}
	target, ok := g.users[targetUserID]
	if !ok {
		return ErrNotFound
	}
	target.Status = StatusApproved
	g.users[targetUserID] = target
	return nil
}

// @spec STORE-013
func (g *GraphStore) ListPendingUsers(_ context.Context, adminID string) ([]User, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	admin, ok := g.users[adminID]
	if !ok || admin.Role != RoleAdmin {
		return nil, ErrForbidden
	}
	var out []User
	for _, u := range g.users {
		if u.Status == StatusPending {
			out = append(out, u)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out, nil
}

// @spec STORE-013
func (g *GraphStore) CountPendingUsers(_ context.Context) (int, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	cnt := 0
	for _, u := range g.users {
		if u.Status == StatusPending {
			cnt++
		}
	}
	return cnt, nil
}

// @spec STORE-005
func (g *GraphStore) GetUserByUsername(_ context.Context, username string) (User, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	id, ok := g.usernameIndex[canonicalUsername(username)]
	if !ok {
		return User{}, ErrNotFound
	}
	u, ok := g.users[id]
	if !ok {
		return User{}, ErrNotFound
	}
	return u, nil
}

func (g *GraphStore) GetUserByID(_ context.Context, id string) (User, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	u, ok := g.users[id]
	if !ok {
		return User{}, ErrNotFound
	}
	return u, nil
}

func (g *GraphStore) UpdatePasswordHash(_ context.Context, userID, passwordHash string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	u, ok := g.users[userID]
	if !ok {
		return ErrNotFound
	}
	u.PasswordHash = passwordHash
	g.users[userID] = u
	return nil
}

// @spec STORE-012
func (g *GraphStore) UpdateUserTheme(_ context.Context, userID, theme string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	u, ok := g.users[userID]
	if !ok {
		return ErrNotFound
	}
	u.Theme = theme
	g.users[userID] = u
	return nil
}

func (g *GraphStore) CreateSession(_ context.Context, userID string, ttl time.Duration) (Session, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.users[userID]; !ok {
		return Session{}, ErrNotFound
	}
	sid, err := randomURLToken(32)
	if err != nil {
		return Session{}, err
	}
	csrf, err := randomURLToken(32)
	if err != nil {
		return Session{}, err
	}
	now := time.Now().UTC()
	s := Session{
		ID:        sid,
		UserID:    userID,
		CSRFToken: csrf,
		ExpiresAt: now.Add(ttl),
		CreatedAt: now,
	}
	g.sessions[sid] = s
	return s, nil
}

func (g *GraphStore) GetSession(_ context.Context, sessionID string) (Session, User, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	s, ok := g.sessions[sessionID]
	if !ok || time.Now().UTC().After(s.ExpiresAt) {
		return Session{}, User{}, ErrNotFound
	}
	u, ok := g.users[s.UserID]
	if !ok {
		return Session{}, User{}, ErrNotFound
	}
	return s, u, nil
}

// @spec AUTH-003
func (g *GraphStore) RefreshSession(_ context.Context, sessionID string, ttl time.Duration) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	s, ok := g.sessions[sessionID]
	if !ok {
		return ErrNotFound
	}
	s.ExpiresAt = time.Now().UTC().Add(ttl)
	g.sessions[sessionID] = s
	return nil
}

func (g *GraphStore) DeleteSession(_ context.Context, sessionID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.sessions, sessionID)
	return nil
}

func (g *GraphStore) DeleteUserSessionsAndTokens(_ context.Context, userID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	for id, s := range g.sessions {
		if s.UserID == userID {
			delete(g.sessions, id)
		}
	}
	for hash, tok := range g.authTokens {
		if tok.UserID == userID {
			delete(g.authTokens, hash)
		}
	}
	return nil
}

func (g *GraphStore) CreateAuthToken(_ context.Context, userID, purpose, tokenHash string, ttl time.Duration) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.users[userID]; !ok {
		return ErrNotFound
	}
	g.authTokens[tokenHash] = AuthToken{
		TokenHash: tokenHash,
		UserID:    userID,
		Purpose:   purpose,
		ExpiresAt: time.Now().UTC().Add(ttl),
	}
	return nil
}

func (g *GraphStore) ValidateAuthToken(_ context.Context, tokenHash, purpose string) (User, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	tok, ok := g.authTokens[tokenHash]
	if !ok || tok.Purpose != purpose {
		return User{}, ErrTokenInvalid
	}
	if tok.UsedAt != nil || time.Now().UTC().After(tok.ExpiresAt) {
		return User{}, ErrTokenExpiredOrUsed
	}
	u, ok := g.users[tok.UserID]
	if !ok {
		return User{}, ErrNotFound
	}
	return u, nil
}

func (g *GraphStore) ConsumeAuthToken(_ context.Context, tokenHash, purpose string) (User, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	tok, ok := g.authTokens[tokenHash]
	if !ok || tok.Purpose != purpose {
		return User{}, ErrTokenInvalid
	}
	now := time.Now().UTC()
	if tok.UsedAt != nil || now.After(tok.ExpiresAt) {
		return User{}, ErrTokenExpiredOrUsed
	}
	tok.UsedAt = &now
	g.authTokens[tokenHash] = tok
	u, ok := g.users[tok.UserID]
	if !ok {
		return User{}, ErrNotFound
	}
	return u, nil
}

func (g *GraphStore) EnsurePrimaryList(_ context.Context, userID string) (WishList, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var owned []WishList
	for _, l := range g.lists {
		if l.OwnerID == userID {
			owned = append(owned, l)
		}
	}
	if len(owned) > 0 {
		sort.Slice(owned, func(i, j int) bool {
			return owned[i].CreatedAt.Before(owned[j].CreatedAt)
		})
		return owned[0], nil
	}
	u := g.users[userID]
	title := "List for " + u.Username
	if u.Username == "" {
		title = "My Wish List"
	}
	return g.createWishListLocked(userID, title)
}

func (g *GraphStore) GetUserLists(_ context.Context, userID string) ([]WishList, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	var owned []WishList
	for _, l := range g.lists {
		if l.OwnerID == userID {
			owned = append(owned, l)
		}
	}
	sort.Slice(owned, func(i, j int) bool {
		return owned[i].CreatedAt.Before(owned[j].CreatedAt)
	})
	return owned, nil
}

func (g *GraphStore) CreateWishList(_ context.Context, ownerID, title string) (WishList, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.createWishListLocked(ownerID, title)
}

func (g *GraphStore) createWishListLocked(ownerID, title string) (WishList, error) {
	if _, ok := g.users[ownerID]; !ok {
		return WishList{}, ErrNotFound
	}
	tok, err := randomURLToken(18)
	if err != nil {
		return WishList{}, err
	}
	now := time.Now().UTC()
	wl := WishList{
		ID:             uuid.NewString(),
		OwnerID:        ownerID,
		Title:          strings.TrimSpace(title),
		HideClaims:     true,
		InviteToken:    tok,
		InvitesEnabled: true,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	g.lists[wl.ID] = wl
	g.tokenIndex[tok] = wl.ID
	return wl, nil
}

func (g *GraphStore) GetWishListByID(_ context.Context, listID string) (WishList, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	wl, ok := g.lists[listID]
	if !ok {
		return WishList{}, ErrNotFound
	}
	return wl, nil
}

func (g *GraphStore) GetWishListByInviteToken(_ context.Context, token string) (WishList, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	id, ok := g.tokenIndex[token]
	if !ok {
		return WishList{}, ErrNotFound
	}
	wl, ok := g.lists[id]
	if !ok {
		return WishList{}, ErrNotFound
	}
	return wl, nil
}

func (g *GraphStore) GetUserListRole(_ context.Context, userID, listID string) (bool, bool, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	wl, ok := g.lists[listID]
	if !ok {
		return false, false, ErrNotFound
	}
	if wl.OwnerID == userID {
		return true, false, nil
	}
	if viewers, ok := g.canView[listID]; ok {
		if _, ok := viewers[userID]; ok {
			return false, true, nil
		}
	}
	return false, false, nil
}

func (g *GraphStore) IsInviteRevoked(_ context.Context, userID, listID, inviteToken string) (bool, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.revokedTokens[listID] == nil {
		return false, nil
	}
	return g.revokedTokens[listID][userID] == inviteToken, nil
}

func (g *GraphStore) GrantViewAccess(_ context.Context, userID, inviteToken string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	listID, ok := g.tokenIndex[inviteToken]
	if !ok {
		return ErrNotFound
	}
	wl, ok := g.lists[listID]
	if !ok {
		return ErrNotFound
	}
	if wl.OwnerID == userID {
		return nil
	}
	if g.revokedTokens[listID] != nil && g.revokedTokens[listID][userID] == inviteToken {
		return ErrRevokedLink
	}
	if g.revokedTokens[listID] != nil {
		delete(g.revokedTokens[listID], userID)
	}
	if g.canView[listID] == nil {
		g.canView[listID] = make(map[string]time.Time)
	}
	if _, exists := g.canView[listID][userID]; !exists {
		g.canView[listID][userID] = time.Now().UTC()
	}
	return nil
}

func (g *GraphStore) UpdateListSettings(_ context.Context, ownerID, listID string, title *string, invitesEnabled *bool) (WishList, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	wl, ok := g.lists[listID]
	if !ok {
		return WishList{}, ErrNotFound
	}
	if wl.OwnerID != ownerID {
		return WishList{}, ErrForbidden
	}
	if title != nil {
		wl.Title = strings.TrimSpace(*title)
	}
	if invitesEnabled != nil {
		wl.InvitesEnabled = *invitesEnabled
	}
	wl.UpdatedAt = time.Now().UTC()
	g.lists[listID] = wl
	return wl, nil
}

func (g *GraphStore) RegenerateInviteToken(_ context.Context, ownerID, listID string) (WishList, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	wl, ok := g.lists[listID]
	if !ok {
		return WishList{}, ErrNotFound
	}
	if wl.OwnerID != ownerID {
		return WishList{}, ErrForbidden
	}
	tok, err := randomURLToken(18)
	if err != nil {
		return WishList{}, err
	}
	delete(g.tokenIndex, wl.InviteToken)
	wl.InviteToken = tok
	wl.UpdatedAt = time.Now().UTC()
	g.lists[listID] = wl
	g.tokenIndex[tok] = wl.ID
	return wl, nil
}

// @spec STORE-009
func (g *GraphStore) RevokeAccess(_ context.Context, ownerID, listID, targetUserID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	wl, ok := g.lists[listID]
	if !ok {
		return ErrNotFound
	}
	if wl.OwnerID != ownerID {
		return ErrForbidden
	}
	if _, ok := g.users[targetUserID]; !ok {
		return ErrNotFound
	}
	if targetUserID == ownerID {
		return ErrForbidden
	}
	if g.canView[listID] != nil {
		delete(g.canView[listID], targetUserID)
	}
	if g.revokedTokens[listID] == nil {
		g.revokedTokens[listID] = make(map[string]string)
	}
	g.revokedTokens[listID][targetUserID] = wl.InviteToken
	for cid, c := range g.claims {
		if c.UserID != targetUserID {
			continue
		}
		it, ok := g.items[c.ItemID]
		if ok && it.ListID == listID && c.Status == ClaimStatusInCart {
			delete(g.claims, cid)
		}
	}
	return nil
}

// @spec STORE-010
func (g *GraphStore) AddItem(_ context.Context, ownerID, listID, title, itemURL, notes string, highPriority bool) (Item, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	wl, ok := g.lists[listID]
	if !ok {
		return Item{}, ErrNotFound
	}
	if wl.OwnerID != ownerID {
		return Item{}, ErrForbidden
	}
	maxPos := 0
	for _, it := range g.items {
		if it.ListID == listID && it.OwnerDeletedAt == nil && it.Position > maxPos {
			maxPos = it.Position
		}
	}
	now := time.Now().UTC()
	it := Item{
		ID:           uuid.NewString(),
		ListID:       listID,
		Title:        strings.TrimSpace(title),
		URL:          strings.TrimSpace(itemURL),
		Notes:        strings.TrimSpace(notes),
		HighPriority: highPriority,
		Position:     maxPos + 1,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	g.items[it.ID] = it
	return it, nil
}

func (g *GraphStore) GetItem(_ context.Context, itemID string) (Item, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	it, ok := g.items[itemID]
	if !ok {
		return Item{}, ErrNotFound
	}
	return it, nil
}

func (g *GraphStore) updateOwnedActiveItem(ownerID, itemID string, fn func(*Item)) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	it, ok := g.items[itemID]
	if !ok {
		return ErrNotFound
	}
	wl, ok := g.lists[it.ListID]
	if !ok {
		return ErrNotFound
	}
	if wl.OwnerID != ownerID {
		return ErrForbidden
	}
	if it.OwnerDeletedAt != nil {
		return ErrNotFound
	}
	fn(&it)
	it.UpdatedAt = time.Now().UTC()
	g.items[itemID] = it
	return nil
}

func (g *GraphStore) UpdateItemURL(_ context.Context, ownerID, itemID, itemURL string) error {
	return g.updateOwnedActiveItem(ownerID, itemID, func(it *Item) {
		it.URL = strings.TrimSpace(itemURL)
	})
}

func (g *GraphStore) UpdateItemNotes(_ context.Context, ownerID, itemID, notes string) error {
	return g.updateOwnedActiveItem(ownerID, itemID, func(it *Item) {
		it.Notes = strings.TrimSpace(notes)
	})
}

func (g *GraphStore) ToggleItemPriority(_ context.Context, ownerID, itemID string) (Item, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	it, ok := g.items[itemID]
	if !ok {
		return Item{}, ErrNotFound
	}
	wl, ok := g.lists[it.ListID]
	if !ok {
		return Item{}, ErrNotFound
	}
	if wl.OwnerID != ownerID {
		return Item{}, ErrForbidden
	}
	if it.OwnerDeletedAt != nil {
		return Item{}, ErrNotFound
	}
	it.HighPriority = !it.HighPriority
	it.UpdatedAt = time.Now().UTC()
	g.items[itemID] = it
	return it, nil
}

// @spec STORE-010
func (g *GraphStore) MoveItem(_ context.Context, ownerID, itemID, direction string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	it, ok := g.items[itemID]
	if !ok {
		return ErrNotFound
	}
	wl, ok := g.lists[it.ListID]
	if !ok {
		return ErrNotFound
	}
	if wl.OwnerID != ownerID {
		return ErrForbidden
	}
	if it.OwnerDeletedAt != nil {
		return ErrNotFound
	}
	var active []Item
	for _, x := range g.items {
		if x.ListID == it.ListID && x.OwnerDeletedAt == nil {
			active = append(active, x)
		}
	}
	sort.Slice(active, func(i, j int) bool {
		if active[i].Position != active[j].Position {
			return active[i].Position < active[j].Position
		}
		return active[i].CreatedAt.Before(active[j].CreatedAt)
	})
	idx := -1
	for i, x := range active {
		if x.ID == itemID {
			idx = i
			break
		}
	}
	if idx == -1 {
		return ErrNotFound
	}
	swapIdx := -1
	if direction == "up" && idx > 0 {
		swapIdx = idx - 1
	} else if direction == "down" && idx < len(active)-1 {
		swapIdx = idx + 1
	}
	if swapIdx == -1 {
		return nil
	}
	a, b := active[idx], active[swapIdx]
	a.Position, b.Position = b.Position, a.Position
	g.items[a.ID] = a
	g.items[b.ID] = b
	return nil
}

func (g *GraphStore) SoftDeleteItem(_ context.Context, ownerID, itemID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	it, ok := g.items[itemID]
	if !ok {
		return ErrNotFound
	}
	wl, ok := g.lists[it.ListID]
	if !ok {
		return ErrNotFound
	}
	if wl.OwnerID != ownerID {
		return ErrForbidden
	}
	if it.OwnerDeletedAt == nil {
		now := time.Now().UTC()
		it.OwnerDeletedAt = &now
		it.UpdatedAt = now
		g.items[itemID] = it
	}
	return nil
}

func sortItemsByFavoriteAndPosition(items []Item) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].HighPriority != items[j].HighPriority {
			return items[i].HighPriority
		}
		if items[i].Position != items[j].Position {
			return items[i].Position < items[j].Position
		}
		return items[i].CreatedAt.Before(items[j].CreatedAt)
	})
}

func sortAvailableItemsForAllView(items []AvailableItemView) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].HighPriority != items[j].HighPriority {
			return items[i].HighPriority
		}
		if items[i].Claimed != items[j].Claimed {
			return !items[i].Claimed
		}
		return items[i].Position < items[j].Position
	})
}

// @spec LIST-004, LIST-005
func (g *GraphStore) GetOwnerListView(_ context.Context, ownerID, listID string) (OwnerListView, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	wl, ok := g.lists[listID]
	if !ok {
		return OwnerListView{}, ErrNotFound
	}
	if wl.OwnerID != ownerID {
		return OwnerListView{}, ErrForbidden
	}
	var items []Item
	for _, it := range g.items {
		if it.ListID == listID && it.OwnerDeletedAt == nil {
			items = append(items, it)
		}
	}
	sortItemsByFavoriteAndPosition(items)
	itemViews := make([]OwnerItemView, 0, len(items))
	for _, it := range items {
		ov := OwnerItemView{
			ID:           it.ID,
			ListID:       it.ListID,
			Title:        it.Title,
			URL:          it.URL,
			Notes:        it.Notes,
			HighPriority: it.HighPriority,
			Position:     it.Position,
		}
		if !wl.HideClaims {
			for _, c := range g.claims {
				if c.ItemID == it.ID {
					u := g.users[c.UserID]
					ov.Claims = append(ov.Claims, OwnerClaimSummary{
						ClaimerName: u.Username,
						Status:      c.Status,
					})
				}
			}
		}
		itemViews = append(itemViews, ov)
	}
	var viewers []ViewerAccess
	for uid, grantedAt := range g.canView[listID] {
		if u, ok := g.users[uid]; ok {
			viewers = append(viewers, ViewerAccess{
				UserID:    u.ID,
				Username:  u.Username,
				GrantedAt: grantedAt,
			})
		}
	}
	sort.Slice(viewers, func(i, j int) bool {
		return viewers[i].Username < viewers[j].Username
	})
	return OwnerListView{List: wl, Items: itemViews, Viewers: viewers}, nil
}

// @spec CLAIM-001, CLAIM-002
func (g *GraphStore) GetShopperListView(_ context.Context, viewerID, listID string) (ShopperListView, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	wl, ok := g.lists[listID]
	if !ok {
		return ShopperListView{}, ErrNotFound
	}
	if wl.OwnerID == viewerID || g.canView[listID] == nil {
		return ShopperListView{}, ErrForbidden
	}
	if _, ok := g.canView[listID][viewerID]; !ok {
		return ShopperListView{}, ErrForbidden
	}
	owner := g.users[wl.OwnerID]

	claimCountByItem := make(map[string]int)
	for _, c := range g.claims {
		claimCountByItem[c.ItemID]++
	}

	var items []Item
	for _, it := range g.items {
		if it.ListID == listID {
			items = append(items, it)
		}
	}
	sortItemsByFavoriteAndPosition(items)

	var avail []AvailableItemView
	var allItems []AvailableItemView
	for _, it := range items {
		if it.OwnerDeletedAt != nil {
			continue
		}
		claimed := claimCountByItem[it.ID] > 0
		viewItem := AvailableItemView{
			ID:           it.ID,
			ListID:       it.ListID,
			Title:        it.Title,
			URL:          it.URL,
			Notes:        it.Notes,
			HighPriority: it.HighPriority,
			Claimed:      claimed,
			Position:     it.Position,
		}
		allItems = append(allItems, viewItem)
		if !claimed {
			avail = append(avail, viewItem)
		}
	}
	sortAvailableItemsForAllView(allItems)

	var myClaims []ClaimedItemView
	for _, c := range g.claims {
		if c.UserID != viewerID {
			continue
		}
		it, ok := g.items[c.ItemID]
		if !ok || it.ListID != listID {
			continue
		}
		myClaims = append(myClaims, g.buildClaimedItemView(c, it, wl, owner, false))
	}
	sort.Slice(myClaims, func(i, j int) bool {
		return myClaims[i].ClaimedAt.Before(myClaims[j].ClaimedAt)
	})

	return ShopperListView{
		List:           wl,
		OwnerName:      owner.Username,
		AvailableItems: avail,
		AllItems:       allItems,
		ClaimedByMe:    myClaims,
	}, nil
}

func (g *GraphStore) buildClaimedItemView(c Claim, it Item, wl WishList, owner User, revoked bool) ClaimedItemView {
	return ClaimedItemView{
		ClaimID:        c.ID,
		ItemID:         it.ID,
		ListID:         wl.ID,
		ListTitle:      wl.Title,
		OwnerName:      owner.Username,
		Title:          it.Title,
		URL:            it.URL,
		Notes:          it.Notes,
		NotesAtClaim:   c.NotesAtClaim,
		NotesUpdated:   it.Notes != c.NotesAtClaim,
		Status:         c.Status,
		RemovedByOwner: it.OwnerDeletedAt != nil,
		AccessRevoked:  revoked,
		ClaimedAt:      c.ClaimedAt,
	}
}

// @spec STORE-006, STORE-007, STORE-008
func (g *GraphStore) ClaimItem(_ context.Context, userID, itemID string) (ClaimedItemView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	it, ok := g.items[itemID]
	if !ok {
		return ClaimedItemView{}, ErrNotFound
	}
	wl, ok := g.lists[it.ListID]
	if !ok {
		return ClaimedItemView{}, ErrNotFound
	}
	if wl.OwnerID == userID {
		return ClaimedItemView{}, ErrForbidden
	}
	if g.canView[wl.ID] == nil {
		return ClaimedItemView{}, ErrForbidden
	}
	if _, ok := g.canView[wl.ID][userID]; !ok {
		return ClaimedItemView{}, ErrForbidden
	}
	if it.OwnerDeletedAt != nil {
		return ClaimedItemView{}, ErrItemRemoved
	}
	activeClaims := 0
	for _, c := range g.claims {
		if c.ItemID == itemID {
			activeClaims++
		}
	}
	if activeClaims >= 1 {
		return ClaimedItemView{}, ErrAlreadyClaimed
	}
	c := Claim{
		ID:           uuid.NewString(),
		UserID:       userID,
		ItemID:       itemID,
		ClaimedAt:    time.Now().UTC(),
		Status:       ClaimStatusInCart,
		NotesAtClaim: it.Notes,
	}
	g.claims[c.ID] = c
	owner := g.users[wl.OwnerID]
	return g.buildClaimedItemView(c, it, wl, owner, false), nil
}

func (g *GraphStore) UnclaimItem(_ context.Context, userID, claimID string) (string, bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	c, ok := g.claims[claimID]
	if !ok {
		return "", false, ErrNotFound
	}
	if c.UserID != userID {
		return "", false, ErrForbidden
	}
	it := g.items[c.ItemID]
	delete(g.claims, claimID)
	return it.ListID, it.OwnerDeletedAt != nil, nil
}

func (g *GraphStore) SetClaimStatus(_ context.Context, userID, claimID, status string) (ClaimedItemView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	c, ok := g.claims[claimID]
	if !ok {
		return ClaimedItemView{}, ErrNotFound
	}
	if c.UserID != userID {
		return ClaimedItemView{}, ErrForbidden
	}
	c.Status = status
	g.claims[claimID] = c
	it := g.items[c.ItemID]
	wl := g.lists[it.ListID]
	owner := g.users[wl.OwnerID]
	_, hasView := g.canView[wl.ID][userID]
	return g.buildClaimedItemView(c, it, wl, owner, !hasView), nil
}

// @spec CLAIM-009, CLAIM-010
func (g *GraphStore) GetShoppingDashboard(_ context.Context, userID string) (ShoppingDashboard, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	claimCountByItem := make(map[string]int)
	for _, c := range g.claims {
		claimCountByItem[c.ItemID]++
	}

	var lists []ShoppingForList
	for listID, viewers := range g.canView {
		if _, ok := viewers[userID]; !ok {
			continue
		}
		wl, ok := g.lists[listID]
		if !ok {
			continue
		}
		owner := g.users[wl.OwnerID]
		var listItems []Item
		for _, it := range g.items {
			if it.ListID == listID {
				listItems = append(listItems, it)
			}
		}
		sortItemsByFavoriteAndPosition(listItems)
		var avail []AvailableItemView
		var allItems []AvailableItemView
		for _, it := range listItems {
			if it.OwnerDeletedAt == nil {
				claimed := claimCountByItem[it.ID] > 0
				viewItem := AvailableItemView{
					ID:           it.ID,
					ListID:       it.ListID,
					Title:        it.Title,
					URL:          it.URL,
					Notes:        it.Notes,
					HighPriority: it.HighPriority,
					Claimed:      claimed,
					Position:     it.Position,
				}
				allItems = append(allItems, viewItem)
				if !claimed {
					avail = append(avail, viewItem)
				}
			}
		}
		sortAvailableItemsForAllView(allItems)
		var listClaims []ClaimedItemView
		for _, c := range g.claims {
			if c.UserID != userID {
				continue
			}
			it, ok := g.items[c.ItemID]
			if ok && it.ListID == listID {
				listClaims = append(listClaims, g.buildClaimedItemView(c, it, wl, owner, false))
			}
		}
		sort.Slice(listClaims, func(i, j int) bool {
			return listClaims[i].ClaimedAt.Before(listClaims[j].ClaimedAt)
		})
		lists = append(lists, ShoppingForList{
			List:           wl,
			OwnerName:      owner.Username,
			ClaimableCount: len(avail),
			AvailableItems: avail,
			AllItems:       allItems,
			ClaimedByMe:    listClaims,
		})
	}
	sort.Slice(lists, func(i, j int) bool {
		if lists[i].OwnerName != lists[j].OwnerName {
			return lists[i].OwnerName < lists[j].OwnerName
		}
		return lists[i].List.Title < lists[j].List.Title
	})

	groupMap := make(map[string][]ClaimedItemView)
	for _, c := range g.claims {
		if c.UserID != userID {
			continue
		}
		it, ok := g.items[c.ItemID]
		if !ok {
			continue
		}
		wl, ok := g.lists[it.ListID]
		if !ok {
			continue
		}
		owner := g.users[wl.OwnerID]
		_, hasView := g.canView[wl.ID][userID]
		view := g.buildClaimedItemView(c, it, wl, owner, !hasView)
		groupMap[owner.Username] = append(groupMap[owner.Username], view)
	}

	var ownerNames []string
	for name := range groupMap {
		ownerNames = append(ownerNames, name)
	}
	sort.Strings(ownerNames)

	var groups []ClaimedGroup
	for _, name := range ownerNames {
		cs := groupMap[name]
		sort.Slice(cs, func(i, j int) bool {
			return cs[i].ClaimedAt.Before(cs[j].ClaimedAt)
		})
		groups = append(groups, ClaimedGroup{OwnerName: name, Claims: cs})
	}

	return ShoppingDashboard{Lists: lists, ClaimedGroups: groups}, nil
}
