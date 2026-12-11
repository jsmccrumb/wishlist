package store

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound           = errors.New("not found")
	ErrForbidden          = errors.New("forbidden")
	ErrUsernameExists     = errors.New("username already exists")
	ErrAlreadyClaimed     = errors.New("already claimed")
	ErrItemRemoved        = errors.New("item removed by owner")
	ErrTokenInvalid       = errors.New("invalid token")
	ErrTokenExpiredOrUsed = errors.New("token expired or already used")
	ErrRevokedLink        = errors.New("revoked invite link")
)

const (
	ClaimStatusInCart  = "in_cart"
	ClaimStatusBought  = "bought"
	ClaimStatusWrapped = "wrapped"
)

var ValidClaimStatuses = map[string]bool{
	ClaimStatusInCart:  true,
	ClaimStatusBought:  true,
	ClaimStatusWrapped: true,
}

var ValidThemes = map[string]bool{
	"minimal":   true,
	"festive":   true,
	"botanical": true,
	"midnight":  true,
}

const (
	RoleAdmin = "ADMIN"
	RoleUser  = "USER"

	StatusApproved = "APPROVED"
	StatusPending  = "PENDING"
)

type User struct {
	ID           string
	Username     string
	PasswordHash string
	Role         string
	Status       string
	Theme        string
	CreatedAt    time.Time
}

type WishList struct {
	ID             string
	OwnerID        string
	Title          string
	HideClaims     bool
	InviteToken    string
	InvitesEnabled bool
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type Item struct {
	ID             string
	ListID         string
	Title          string
	URL            string
	Notes          string
	HighPriority   bool
	Position       int
	CreatedAt      time.Time
	UpdatedAt      time.Time
	OwnerDeletedAt *time.Time
}

type Claim struct {
	ID           string
	UserID       string
	ItemID       string
	ClaimedAt    time.Time
	Status       string
	NotesAtClaim string
}

type Session struct {
	ID        string
	UserID    string
	CSRFToken string
	ExpiresAt time.Time
	CreatedAt time.Time
}

type AuthToken struct {
	TokenHash string
	UserID    string
	Purpose   string // "reset" or "magic"
	ExpiresAt time.Time
	UsedAt    *time.Time
}

type OwnerClaimSummary struct {
	ClaimerName string
	Status      string
}

type OwnerItemView struct {
	ID       string
	ListID   string
	Title    string
	URL      string
	Notes        string
	HighPriority bool
	Claimed      bool
	Position     int
	// Claims is ALWAYS nil/empty when WishList.HideClaims is true.
	Claims []OwnerClaimSummary
}

type ViewerAccess struct {
	UserID    string
	Username  string
	GrantedAt time.Time
}

type OwnerListView struct {
	List    WishList
	Items   []OwnerItemView
	Viewers []ViewerAccess
}

type AvailableItemView struct {
	ID             string
	ListID         string
	Title          string
	URL            string
	Notes        string
	HighPriority bool
	Claimed      bool
	Position     int
}

type ClaimedItemView struct {
	ClaimID        string
	ItemID         string
	ListID         string
	ListTitle      string
	OwnerName      string
	Title          string
	URL            string
	Notes          string
	NotesAtClaim   string
	NotesUpdated   bool
	Status         string
	RemovedByOwner bool
	AccessRevoked  bool
	ClaimedAt      time.Time
}

type ShopperListView struct {
	List           WishList
	OwnerName      string
	AvailableItems []AvailableItemView
	AllItems       []AvailableItemView
	ClaimedByMe    []ClaimedItemView
}

type ShoppingForList struct {
	List           WishList
	OwnerName      string
	ClaimableCount int
	AvailableItems []AvailableItemView
	AllItems       []AvailableItemView
	ClaimedByMe    []ClaimedItemView
}

type ClaimedGroup struct {
	OwnerName string
	Claims    []ClaimedItemView
}

type ShoppingDashboard struct {
	Lists         []ShoppingForList
	ClaimedGroups []ClaimedGroup
}

type Store interface {
	Close(ctx context.Context) error

	// Users & Auth
	CreateUser(ctx context.Context, username, passwordHash string) (User, error)
	GetUserByUsername(ctx context.Context, username string) (User, error)
	GetUserByID(ctx context.Context, id string) (User, error)
	UpdatePasswordHash(ctx context.Context, userID, passwordHash string) error
	UpdateUserTheme(ctx context.Context, userID, theme string) error
	ApproveUser(ctx context.Context, adminID, targetUserID string) error
	ListPendingUsers(ctx context.Context, adminID string) ([]User, error)
	CountPendingUsers(ctx context.Context) (int, error)

	// Sessions & AuthTokens
	CreateSession(ctx context.Context, userID string, ttl time.Duration) (Session, error)
	GetSession(ctx context.Context, sessionID string) (Session, User, error)
	RefreshSession(ctx context.Context, sessionID string, ttl time.Duration) error
	DeleteSession(ctx context.Context, sessionID string) error
	DeleteUserSessionsAndTokens(ctx context.Context, userID string) error
	CreateAuthToken(ctx context.Context, userID, purpose, tokenHash string, ttl time.Duration) error
	ConsumeAuthToken(ctx context.Context, tokenHash, purpose string) (User, error)
	ValidateAuthToken(ctx context.Context, tokenHash, purpose string) (User, error)

	// Lists & Access
	EnsurePrimaryList(ctx context.Context, userID string) (WishList, error)
	GetUserLists(ctx context.Context, userID string) ([]WishList, error)
	CreateWishList(ctx context.Context, ownerID, title string) (WishList, error)
	GetWishListByID(ctx context.Context, listID string) (WishList, error)
	GetWishListByInviteToken(ctx context.Context, token string) (WishList, error)
	GetUserListRole(ctx context.Context, userID, listID string) (isOwner bool, canView bool, err error)
	IsInviteRevoked(ctx context.Context, userID, listID, inviteToken string) (bool, error)
	GrantViewAccess(ctx context.Context, userID, inviteToken string) error
	UpdateListSettings(ctx context.Context, ownerID, listID string, title *string, invitesEnabled *bool) (WishList, error)
	RegenerateInviteToken(ctx context.Context, ownerID, listID string) (WishList, error)
	RevokeAccess(ctx context.Context, ownerID, listID, targetUserID string) error

	// Items
	AddItem(ctx context.Context, ownerID, listID, title, itemURL, notes string, highPriority bool) (Item, error)
	GetItem(ctx context.Context, itemID string) (Item, error)
	UpdateItemURL(ctx context.Context, ownerID, itemID, itemURL string) error
	UpdateItemNotes(ctx context.Context, ownerID, itemID, notes string) error
	ToggleItemPriority(ctx context.Context, ownerID, itemID string) (Item, error)
	MoveItem(ctx context.Context, ownerID, itemID, direction string) error
	SoftDeleteItem(ctx context.Context, ownerID, itemID string) error

	// Views & Claims
	GetOwnerListView(ctx context.Context, ownerID, listID string) (OwnerListView, error)
	GetShopperListView(ctx context.Context, viewerID, listID string) (ShopperListView, error)
	ClaimItem(ctx context.Context, userID, itemID string) (ClaimedItemView, error)
	UnclaimItem(ctx context.Context, userID, claimID string) (itemListID string, itemDeleted bool, err error)
	SetClaimStatus(ctx context.Context, userID, claimID, status string) (ClaimedItemView, error)
	GetShoppingDashboard(ctx context.Context, userID string) (ShoppingDashboard, error)
}
