package store

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
)

// @spec STORE-003, STORE-004, STORE-005, STORE-006, STORE-007, STORE-008, STORE-009, STORE-010, STORE-011
type Neo4jStore struct {
	driver neo4j.DriverWithContext
}

// @spec STORE-003, STORE-004
func NewNeo4jStore(ctx context.Context, uri, user, password string) (*Neo4jStore, error) {
	driver, err := neo4j.NewDriverWithContext(uri, neo4j.BasicAuth(user, password, ""))
	if err != nil {
		return nil, fmt.Errorf("neo4j driver: %w", err)
	}
	if err := driver.VerifyConnectivity(ctx); err != nil {
		_ = driver.Close(ctx)
		return nil, fmt.Errorf("neo4j connectivity: %w", err)
	}
	ns := &Neo4jStore{driver: driver}
	if err := ns.ensureSchema(ctx); err != nil {
		_ = driver.Close(ctx)
		return nil, fmt.Errorf("neo4j schema: %w", err)
	}
	return ns, nil
}

func (n *Neo4jStore) Close(ctx context.Context) error {
	return n.driver.Close(ctx)
}

// @spec STORE-003
func (n *Neo4jStore) ensureSchema(ctx context.Context) error {
	stmts := []string{
		`CREATE CONSTRAINT wl_user_id IF NOT EXISTS FOR (u:WL_User) REQUIRE u.id IS UNIQUE`,
		`CREATE CONSTRAINT wl_user_username IF NOT EXISTS FOR (u:WL_User) REQUIRE u.username_key IS UNIQUE`,
		`CREATE CONSTRAINT wl_wishlist_id IF NOT EXISTS FOR (w:WL_WishList) REQUIRE w.id IS UNIQUE`,
		`CREATE CONSTRAINT wl_wishlist_token IF NOT EXISTS FOR (w:WL_WishList) REQUIRE w.invite_token IS UNIQUE`,
		`CREATE CONSTRAINT wl_item_id IF NOT EXISTS FOR (i:WL_Item) REQUIRE i.id IS UNIQUE`,
		`CREATE CONSTRAINT wl_session_id IF NOT EXISTS FOR (s:WL_Session) REQUIRE s.id IS UNIQUE`,
		`CREATE CONSTRAINT wl_authtoken_hash IF NOT EXISTS FOR (t:WL_AuthToken) REQUIRE t.token_hash IS UNIQUE`,
		`CREATE CONSTRAINT wl_bootstrap_id IF NOT EXISTS FOR (b:WL_Bootstrap) REQUIRE b.id IS UNIQUE`,
		`CREATE INDEX wl_claimed_id IF NOT EXISTS FOR ()-[c:WL_CLAIMED]-() ON (c.id)`,
		`MERGE (:WL_Bootstrap {id: "singleton"})`,
	}
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	for _, q := range stmts {
		if _, err := sess.Run(ctx, q, nil); err != nil {
			return err
		}
	}
	return nil
}

func isNeo4jConstraintErr(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "ConstraintValidationFailed") || strings.Contains(s, "already exists with label")
}

func neo4jRandomToken(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func asTime(v any) time.Time {
	switch t := v.(type) {
	case time.Time:
		return t.UTC()
	default:
		return time.Time{}
	}
}

func asOptTime(v any) *time.Time {
	if v == nil {
		return nil
	}
	t := asTime(v)
	if t.IsZero() {
		return nil
	}
	return &t
}

func asInt(v any) int {
	switch x := v.(type) {
	case int64:
		return int(x)
	case int:
		return x
	default:
		return 0
	}
}

func asString(v any) string {
	if v == nil {
		return ""
	}
	s, _ := v.(string)
	return s
}

func asBool(v any) bool {
	if v == nil {
		return false
	}
	b, _ := v.(bool)
	return b
}

// @spec STORE-005, STORE-011, STORE-012
func (n *Neo4jStore) CreateUser(ctx context.Context, username, passwordHash string) (User, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	trimmed := strings.TrimSpace(username)
	key := canonicalUsername(trimmed)
	id := uuid.NewString()
	now := time.Now().UTC()
	res, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (b:WL_Bootstrap {id: "singleton"})
			SET b._lock = timestamp()
			WITH b
			OPTIONAL MATCH (existing:WL_User)
			WITH count(existing) AS userCount
			CREATE (u:WL_User {
				id: $id,
				username: $username,
				username_key: $usernameKey,
				password_hash: $passwordHash,
				role: CASE WHEN userCount = 0 THEN "ADMIN" ELSE "USER" END,
				status: CASE WHEN userCount = 0 THEN "APPROVED" ELSE "PENDING" END,
				theme: "minimal",
				created_at: $createdAt
			})
			RETURN u.id, u.username, u.password_hash, u.role, u.status, u.theme, u.created_at`,
			map[string]any{
				"id":           id,
				"username":     trimmed,
				"usernameKey":  key,
				"passwordHash": passwordHash,
				"createdAt":    now,
			})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, r.Err()
		}
		rec := r.Record()
		return User{
			ID:           asString(rec.Values[0]),
			Username:     asString(rec.Values[1]),
			PasswordHash: asString(rec.Values[2]),
			Role:         asString(rec.Values[3]),
			Status:       asString(rec.Values[4]),
			Theme:        asString(rec.Values[5]),
			CreatedAt:    asTime(rec.Values[6]),
		}, nil
	})
	if err != nil {
		if isNeo4jConstraintErr(err) {
			return User{}, ErrUsernameExists
		}
		return User{}, err
	}
	return res.(User), nil
}

// @spec STORE-013
func (n *Neo4jStore) ApproveUser(ctx context.Context, adminID, targetUserID string) error {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	_, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (admin:WL_User {id: $aid})
			RETURN coalesce(admin.role, "USER")`, map[string]any{"aid": adminID})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) || asString(r.Record().Values[0]) != RoleAdmin {
			return nil, ErrForbidden
		}
		r2, err := tx.Run(ctx, `
			MATCH (target:WL_User {id: $tid})
			SET target.status = "APPROVED"
			RETURN target.id`, map[string]any{"tid": targetUserID})
		if err != nil {
			return nil, err
		}
		if !r2.Next(ctx) {
			return nil, ErrNotFound
		}
		return nil, nil
	})
	return err
}

// @spec STORE-013
func (n *Neo4jStore) ListPendingUsers(ctx context.Context, adminID string) ([]User, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer sess.Close(ctx)
	res, err := sess.ExecuteRead(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `MATCH (admin:WL_User {id: $aid}) RETURN coalesce(admin.role, "USER")`, map[string]any{"aid": adminID})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) || asString(r.Record().Values[0]) != RoleAdmin {
			return nil, ErrForbidden
		}
		r2, err := tx.Run(ctx, `
			MATCH (u:WL_User)
			WHERE coalesce(u.status, "PENDING") = "PENDING"
			RETURN u.id, coalesce(u.username, u.email), u.password_hash, coalesce(u.role, "USER"), coalesce(u.status, "PENDING"), coalesce(u.theme, "minimal"), u.created_at
			ORDER BY u.created_at ASC`, nil)
		if err != nil {
			return nil, err
		}
		var out []User
		for r2.Next(ctx) {
			rec := r2.Record()
			out = append(out, User{
				ID:           asString(rec.Values[0]),
				Username:     asString(rec.Values[1]),
				PasswordHash: asString(rec.Values[2]),
				Role:         asString(rec.Values[3]),
				Status:       asString(rec.Values[4]),
				Theme:        asString(rec.Values[5]),
				CreatedAt:    asTime(rec.Values[6]),
			})
		}
		return out, r2.Err()
	})
	if err != nil {
		return nil, err
	}
	return res.([]User), nil
}

// @spec STORE-013
func (n *Neo4jStore) CountPendingUsers(ctx context.Context) (int, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer sess.Close(ctx)
	res, err := sess.ExecuteRead(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `MATCH (u:WL_User) WHERE coalesce(u.status, "PENDING") = "PENDING" RETURN count(u)`, nil)
		if err != nil {
			return 0, err
		}
		if !r.Next(ctx) {
			return 0, r.Err()
		}
		return asInt(r.Record().Values[0]), nil
	})
	if err != nil {
		return 0, err
	}
	return res.(int), nil
}

// @spec STORE-005
func (n *Neo4jStore) GetUserByUsername(ctx context.Context, username string) (User, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer sess.Close(ctx)
	res, err := sess.ExecuteRead(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `MATCH (u:WL_User {username_key: $key}) RETURN u.id, u.username, u.password_hash, coalesce(u.role, "USER"), coalesce(u.status, "PENDING"), coalesce(u.theme, "minimal"), u.created_at`,
			map[string]any{"key": canonicalUsername(username)})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		rec := r.Record()
		return User{
			ID:           asString(rec.Values[0]),
			Username:     asString(rec.Values[1]),
			PasswordHash: asString(rec.Values[2]),
			Role:         asString(rec.Values[3]),
			Status:       asString(rec.Values[4]),
			Theme:        asString(rec.Values[5]),
			CreatedAt:    asTime(rec.Values[6]),
		}, nil
	})
	if err != nil {
		return User{}, err
	}
	return res.(User), nil
}

func (n *Neo4jStore) GetUserByID(ctx context.Context, id string) (User, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer sess.Close(ctx)
	res, err := sess.ExecuteRead(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `MATCH (u:WL_User {id: $id}) RETURN u.id, u.username, u.password_hash, coalesce(u.role, "USER"), coalesce(u.status, "PENDING"), coalesce(u.theme, "minimal"), u.created_at`,
			map[string]any{"id": id})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		rec := r.Record()
		return User{
			ID:           asString(rec.Values[0]),
			Username:     asString(rec.Values[1]),
			PasswordHash: asString(rec.Values[2]),
			Role:         asString(rec.Values[3]),
			Status:       asString(rec.Values[4]),
			Theme:        asString(rec.Values[5]),
			CreatedAt:    asTime(rec.Values[6]),
		}, nil
	})
	if err != nil {
		return User{}, err
	}
	return res.(User), nil
}

func (n *Neo4jStore) UpdatePasswordHash(ctx context.Context, userID, passwordHash string) error {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	_, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `MATCH (u:WL_User {id: $id}) SET u.password_hash = $hash RETURN u.id`,
			map[string]any{"id": userID, "hash": passwordHash})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		return nil, nil
	})
	return err
}

// @spec STORE-012
func (n *Neo4jStore) UpdateUserTheme(ctx context.Context, userID, theme string) error {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	_, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `MATCH (u:WL_User {id: $id}) SET u.theme = $theme RETURN u.id`,
			map[string]any{"id": userID, "theme": theme})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		return nil, nil
	})
	return err
}

func (n *Neo4jStore) CreateSession(ctx context.Context, userID string, ttl time.Duration) (Session, error) {
	sid, err := neo4jRandomToken(32)
	if err != nil {
		return Session{}, err
	}
	csrf, err := neo4jRandomToken(32)
	if err != nil {
		return Session{}, err
	}
	now := time.Now().UTC()
	exp := now.Add(ttl)
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	_, err = sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (u:WL_User {id: $userID})
			CREATE (s:WL_Session {id: $sid, user_id: $userID, csrf_token: $csrf, expires_at: $exp, created_at: $now})-[:WL_FOR_USER]->(u)
			RETURN s.id`,
			map[string]any{"userID": userID, "sid": sid, "csrf": csrf, "exp": exp, "now": now})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		return nil, nil
	})
	if err != nil {
		return Session{}, err
	}
	return Session{ID: sid, UserID: userID, CSRFToken: csrf, ExpiresAt: exp, CreatedAt: now}, nil
}

func (n *Neo4jStore) GetSession(ctx context.Context, sessionID string) (Session, User, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer sess.Close(ctx)
	type pair struct {
		s Session
		u User
	}
	res, err := sess.ExecuteRead(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (s:WL_Session {id: $sid})-[:WL_FOR_USER]->(u:WL_User)
			WHERE s.expires_at > datetime()
			RETURN s.id, s.user_id, s.csrf_token, s.expires_at, s.created_at,
			       u.id, u.username, u.password_hash, coalesce(u.role, "USER"), coalesce(u.status, "PENDING"), coalesce(u.theme, "minimal"), u.created_at`,
			map[string]any{"sid": sessionID})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		rec := r.Record()
		return pair{
			s: Session{
				ID:        asString(rec.Values[0]),
				UserID:    asString(rec.Values[1]),
				CSRFToken: asString(rec.Values[2]),
				ExpiresAt: asTime(rec.Values[3]),
				CreatedAt: asTime(rec.Values[4]),
			},
			u: User{
				ID:           asString(rec.Values[5]),
				Username:     asString(rec.Values[6]),
				PasswordHash: asString(rec.Values[7]),
				Role:         asString(rec.Values[8]),
				Status:       asString(rec.Values[9]),
				Theme:        asString(rec.Values[10]),
				CreatedAt:    asTime(rec.Values[11]),
			},
		}, nil
	})
	if err != nil {
		return Session{}, User{}, err
	}
	p := res.(pair)
	return p.s, p.u, nil
}

// @spec AUTH-003
func (n *Neo4jStore) RefreshSession(ctx context.Context, sessionID string, ttl time.Duration) error {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	_, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `MATCH (s:WL_Session {id: $sid}) SET s.expires_at = $exp RETURN s.id`,
			map[string]any{"sid": sessionID, "exp": time.Now().UTC().Add(ttl)})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		return nil, nil
	})
	return err
}

func (n *Neo4jStore) DeleteSession(ctx context.Context, sessionID string) error {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	_, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		_, err := tx.Run(ctx, `MATCH (s:WL_Session {id: $sid}) DETACH DELETE s`, map[string]any{"sid": sessionID})
		return nil, err
	})
	return err
}

func (n *Neo4jStore) DeleteUserSessionsAndTokens(ctx context.Context, userID string) error {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	_, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		if _, err := tx.Run(ctx, `MATCH (s:WL_Session)-[:WL_FOR_USER]->(u:WL_User {id: $uid}) DETACH DELETE s`, map[string]any{"uid": userID}); err != nil {
			return nil, err
		}
		if _, err := tx.Run(ctx, `MATCH (t:WL_AuthToken)-[:WL_FOR_USER]->(u:WL_User {id: $uid}) DETACH DELETE t`, map[string]any{"uid": userID}); err != nil {
			return nil, err
		}
		return nil, nil
	})
	return err
}

func (n *Neo4jStore) CreateAuthToken(ctx context.Context, userID, purpose, tokenHash string, ttl time.Duration) error {
	exp := time.Now().UTC().Add(ttl)
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	_, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (u:WL_User {id: $uid})
			CREATE (t:WL_AuthToken {token_hash: $hash, user_id: $uid, purpose: $purpose, expires_at: $exp, used_at: null})-[:WL_FOR_USER]->(u)
			RETURN t.token_hash`,
			map[string]any{"uid": userID, "hash": tokenHash, "purpose": purpose, "exp": exp})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		return nil, nil
	})
	return err
}

func (n *Neo4jStore) ValidateAuthToken(ctx context.Context, tokenHash, purpose string) (User, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer sess.Close(ctx)
	res, err := sess.ExecuteRead(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (t:WL_AuthToken {token_hash: $hash})-[:WL_FOR_USER]->(u:WL_User)
			RETURN t.purpose, t.expires_at, t.used_at, u.id, coalesce(u.username, u.email), u.password_hash, coalesce(u.role, "USER"), coalesce(u.status, "PENDING"), coalesce(u.theme, "minimal"), u.created_at`,
			map[string]any{"hash": tokenHash})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrTokenInvalid
		}
		rec := r.Record()
		if asString(rec.Values[0]) != purpose {
			return nil, ErrTokenInvalid
		}
		if rec.Values[2] != nil || time.Now().UTC().After(asTime(rec.Values[1])) {
			return nil, ErrTokenExpiredOrUsed
		}
		return User{
			ID:           asString(rec.Values[3]),
			Username:     asString(rec.Values[4]),
			PasswordHash: asString(rec.Values[5]),
			Role:         asString(rec.Values[6]),
			Status:       asString(rec.Values[7]),
			Theme:        asString(rec.Values[8]),
			CreatedAt:    asTime(rec.Values[9]),
		}, nil
	})
	if err != nil {
		return User{}, err
	}
	return res.(User), nil
}

func (n *Neo4jStore) ConsumeAuthToken(ctx context.Context, tokenHash, purpose string) (User, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	res, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (t:WL_AuthToken {token_hash: $hash})-[:WL_FOR_USER]->(u:WL_User)
			SET t._lock = timestamp()
			WITH t, u
			RETURN t.purpose, t.expires_at, t.used_at, u.id, coalesce(u.username, u.email), u.password_hash, coalesce(u.role, "USER"), coalesce(u.status, "PENDING"), coalesce(u.theme, "minimal"), u.created_at`,
			map[string]any{"hash": tokenHash})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrTokenInvalid
		}
		rec := r.Record()
		if asString(rec.Values[0]) != purpose {
			return nil, ErrTokenInvalid
		}
		if rec.Values[2] != nil || time.Now().UTC().After(asTime(rec.Values[1])) {
			return nil, ErrTokenExpiredOrUsed
		}
		if _, err := tx.Run(ctx, `MATCH (t:WL_AuthToken {token_hash: $hash}) SET t.used_at = datetime()`,
			map[string]any{"hash": tokenHash}); err != nil {
			return nil, err
		}
		return User{
			ID:           asString(rec.Values[3]),
			Username:     asString(rec.Values[4]),
			PasswordHash: asString(rec.Values[5]),
			Role:         asString(rec.Values[6]),
			Status:       asString(rec.Values[7]),
			Theme:        asString(rec.Values[8]),
			CreatedAt:    asTime(rec.Values[9]),
		}, nil
	})
	if err != nil {
		return User{}, err
	}
	return res.(User), nil
}

func (n *Neo4jStore) EnsurePrimaryList(ctx context.Context, userID string) (WishList, error) {
	lists, err := n.GetUserLists(ctx, userID)
	if err != nil {
		return WishList{}, err
	}
	if len(lists) > 0 {
		return lists[0], nil
	}
	u, err := n.GetUserByID(ctx, userID)
	if err != nil {
		return WishList{}, err
	}
	title := "List for " + u.Username
	if u.Username == "" {
		title = "My Wish List"
	}
	return n.CreateWishList(ctx, userID, title)
}

func (n *Neo4jStore) GetUserLists(ctx context.Context, userID string) ([]WishList, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer sess.Close(ctx)
	res, err := sess.ExecuteRead(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (u:WL_User {id: $uid})-[:WL_OWNS]->(w:WL_WishList)
			RETURN w.id, u.id, w.title, w.theme, w.hide_claims, w.invite_token, w.invites_enabled, w.created_at, w.updated_at
			ORDER BY w.created_at ASC`,
			map[string]any{"uid": userID})
		if err != nil {
			return nil, err
		}
		var out []WishList
		for r.Next(ctx) {
			rec := r.Record()
			out = append(out, WishList{
				ID:             asString(rec.Values[0]),
				OwnerID:        asString(rec.Values[1]),
				Title:          asString(rec.Values[2]),
				HideClaims:     asBool(rec.Values[4]),
				InviteToken:    asString(rec.Values[5]),
				InvitesEnabled: asBool(rec.Values[6]),
				CreatedAt:      asTime(rec.Values[7]),
				UpdatedAt:      asTime(rec.Values[8]),
			})
		}
		return out, r.Err()
	})
	if err != nil {
		return nil, err
	}
	return res.([]WishList), nil
}

func (n *Neo4jStore) CreateWishList(ctx context.Context, ownerID, title string) (WishList, error) {
	tok, err := neo4jRandomToken(18)
	if err != nil {
		return WishList{}, err
	}
	id := uuid.NewString()
	now := time.Now().UTC()
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	res, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (u:WL_User {id: $uid})
			CREATE (u)-[:WL_OWNS]->(w:WL_WishList {
				id: $id, title: $title, hide_claims: true,
				invite_token: $tok, invites_enabled: true, created_at: $now, updated_at: $now
			})
			RETURN w.id`,
			map[string]any{
				"uid":   ownerID,
				"id":    id,
				"title": strings.TrimSpace(title),
				"tok":   tok,
				"now":   now,
			})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		return WishList{
			ID:             id,
			OwnerID:        ownerID,
			Title:          strings.TrimSpace(title),
			HideClaims:     true,
			InviteToken:    tok,
			InvitesEnabled: true,
			CreatedAt:      now,
			UpdatedAt:      now,
		}, nil
	})
	if err != nil {
		return WishList{}, err
	}
	return res.(WishList), nil
}

func (n *Neo4jStore) GetWishListByID(ctx context.Context, listID string) (WishList, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer sess.Close(ctx)
	res, err := sess.ExecuteRead(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (u:WL_User)-[:WL_OWNS]->(w:WL_WishList {id: $id})
			RETURN w.id, u.id, w.title, w.theme, w.hide_claims, w.invite_token, w.invites_enabled, w.created_at, w.updated_at`,
			map[string]any{"id": listID})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		rec := r.Record()
		return WishList{
			ID:             asString(rec.Values[0]),
			OwnerID:        asString(rec.Values[1]),
			Title:          asString(rec.Values[2]),
			HideClaims:     asBool(rec.Values[4]),
			InviteToken:    asString(rec.Values[5]),
			InvitesEnabled: asBool(rec.Values[6]),
			CreatedAt:      asTime(rec.Values[7]),
			UpdatedAt:      asTime(rec.Values[8]),
		}, nil
	})
	if err != nil {
		return WishList{}, err
	}
	return res.(WishList), nil
}

func (n *Neo4jStore) GetWishListByInviteToken(ctx context.Context, token string) (WishList, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer sess.Close(ctx)
	res, err := sess.ExecuteRead(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (u:WL_User)-[:WL_OWNS]->(w:WL_WishList {invite_token: $tok})
			RETURN w.id, u.id, w.title, w.theme, w.hide_claims, w.invite_token, w.invites_enabled, w.created_at, w.updated_at`,
			map[string]any{"tok": token})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		rec := r.Record()
		return WishList{
			ID:             asString(rec.Values[0]),
			OwnerID:        asString(rec.Values[1]),
			Title:          asString(rec.Values[2]),
			HideClaims:     asBool(rec.Values[4]),
			InviteToken:    asString(rec.Values[5]),
			InvitesEnabled: asBool(rec.Values[6]),
			CreatedAt:      asTime(rec.Values[7]),
			UpdatedAt:      asTime(rec.Values[8]),
		}, nil
	})
	if err != nil {
		return WishList{}, err
	}
	return res.(WishList), nil
}

func (n *Neo4jStore) GetUserListRole(ctx context.Context, userID, listID string) (bool, bool, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer sess.Close(ctx)
	type role struct {
		owner bool
		view  bool
	}
	res, err := sess.ExecuteRead(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (w:WL_WishList {id: $lid})
			OPTIONAL MATCH (u:WL_User {id: $uid})-[o:WL_OWNS]->(w)
			OPTIONAL MATCH (u2:WL_User {id: $uid})-[v:WL_CAN_VIEW]->(w)
			RETURN o IS NOT NULL, v IS NOT NULL`,
			map[string]any{"uid": userID, "lid": listID})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		rec := r.Record()
		return role{owner: asBool(rec.Values[0]), view: asBool(rec.Values[1])}, nil
	})
	if err != nil {
		return false, false, err
	}
	rl := res.(role)
	return rl.owner, rl.view, nil
}

func (n *Neo4jStore) IsInviteRevoked(ctx context.Context, userID, listID, inviteToken string) (bool, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer sess.Close(ctx)
	res, err := sess.ExecuteRead(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (:WL_User {id: $uid})-[rev:WL_REVOKED {invite_token: $tok}]->(:WL_WishList {id: $lid})
			RETURN count(rev) > 0`,
			map[string]any{"uid": userID, "lid": listID, "tok": inviteToken})
		if err != nil {
			return false, err
		}
		if !r.Next(ctx) {
			return false, nil
		}
		return asBool(r.Record().Values[0]), nil
	})
	if err != nil {
		return false, err
	}
	return res.(bool), nil
}

func (n *Neo4jStore) GrantViewAccess(ctx context.Context, userID, inviteToken string) error {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	_, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		rCheck, err := tx.Run(ctx, `
			MATCH (u:WL_User {id: $uid}), (w:WL_WishList {invite_token: $tok})
			OPTIONAL MATCH (u)-[rev:WL_REVOKED {invite_token: $tok}]->(w)
			OPTIONAL MATCH (u)-[o:WL_OWNS]->(w)
			RETURN o IS NOT NULL, rev IS NOT NULL`,
			map[string]any{"uid": userID, "tok": inviteToken})
		if err != nil {
			return nil, err
		}
		if !rCheck.Next(ctx) {
			return nil, ErrNotFound
		}
		if asBool(rCheck.Record().Values[0]) {
			return nil, nil
		}
		if asBool(rCheck.Record().Values[1]) {
			return nil, ErrRevokedLink
		}
		_, err = tx.Run(ctx, `
			MATCH (u:WL_User {id: $uid}), (w:WL_WishList {invite_token: $tok})
			OPTIONAL MATCH (u)-[oldRev:WL_REVOKED]->(w)
			DELETE oldRev
			MERGE (u)-[cv:WL_CAN_VIEW]->(w)
			ON CREATE SET cv.granted_at = datetime(), cv.via_token = $tok`,
			map[string]any{"uid": userID, "tok": inviteToken})
		return nil, err
	})
	return err
}

func (n *Neo4jStore) UpdateListSettings(ctx context.Context, ownerID, listID string, title *string, invitesEnabled *bool) (WishList, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	res, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (w:WL_WishList {id: $lid})
			OPTIONAL MATCH (u:WL_User {id: $uid})-[o:WL_OWNS]->(w)
			RETURN o IS NOT NULL`,
			map[string]any{"uid": ownerID, "lid": listID})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		if !asBool(r.Record().Values[0]) {
			return nil, ErrForbidden
		}
		params := map[string]any{"lid": listID, "uid": ownerID, "now": time.Now().UTC()}
		sets := []string{"w.updated_at = $now"}
		if title != nil {
			params["title"] = strings.TrimSpace(*title)
			sets = append(sets, "w.title = $title")
		}
		if invitesEnabled != nil {
			params["inv"] = *invitesEnabled
			sets = append(sets, "w.invites_enabled = $inv")
		}
		q := fmt.Sprintf(`MATCH (u:WL_User {id: $uid})-[:WL_OWNS]->(w:WL_WishList {id: $lid}) SET %s RETURN w.id, u.id, w.title, w.hide_claims, w.invite_token, w.invites_enabled, w.created_at, w.updated_at`, strings.Join(sets, ", "))
		r2, err := tx.Run(ctx, q, params)
		if err != nil {
			return nil, err
		}
		if !r2.Next(ctx) {
			return nil, ErrNotFound
		}
		rec := r2.Record()
		return WishList{
			ID:             asString(rec.Values[0]),
			OwnerID:        asString(rec.Values[1]),
			Title:          asString(rec.Values[2]),
			HideClaims:     asBool(rec.Values[3]),
			InviteToken:    asString(rec.Values[4]),
			InvitesEnabled: asBool(rec.Values[5]),
			CreatedAt:      asTime(rec.Values[6]),
			UpdatedAt:      asTime(rec.Values[7]),
		}, nil
	})
	if err != nil {
		return WishList{}, err
	}
	return res.(WishList), nil
}

func (n *Neo4jStore) RegenerateInviteToken(ctx context.Context, ownerID, listID string) (WishList, error) {
	tok, err := neo4jRandomToken(18)
	if err != nil {
		return WishList{}, err
	}
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	res, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (w:WL_WishList {id: $lid})
			OPTIONAL MATCH (u:WL_User {id: $uid})-[o:WL_OWNS]->(w)
			RETURN o IS NOT NULL`, map[string]any{"uid": ownerID, "lid": listID})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		if !asBool(r.Record().Values[0]) {
			return nil, ErrForbidden
		}
		r2, err := tx.Run(ctx, `
			MATCH (u:WL_User {id: $uid})-[:WL_OWNS]->(w:WL_WishList {id: $lid})
			SET w.invite_token = $tok, w.updated_at = $now
			RETURN w.id, u.id, w.title, w.theme, w.hide_claims, w.invite_token, w.invites_enabled, w.created_at, w.updated_at`,
			map[string]any{"uid": ownerID, "lid": listID, "tok": tok, "now": time.Now().UTC()})
		if err != nil || !r2.Next(ctx) {
			return nil, ErrNotFound
		}
		rec := r2.Record()
		return WishList{
			ID:             asString(rec.Values[0]),
			OwnerID:        asString(rec.Values[1]),
			Title:          asString(rec.Values[2]),
			HideClaims:     asBool(rec.Values[4]),
			InviteToken:    asString(rec.Values[5]),
			InvitesEnabled: asBool(rec.Values[6]),
			CreatedAt:      asTime(rec.Values[7]),
			UpdatedAt:      asTime(rec.Values[8]),
		}, nil
	})
	if err != nil {
		return WishList{}, err
	}
	return res.(WishList), nil
}

// @spec STORE-009
func (n *Neo4jStore) RevokeAccess(ctx context.Context, ownerID, listID, targetUserID string) error {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	_, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (w:WL_WishList {id: $lid})
			OPTIONAL MATCH (owner:WL_User {id: $oid})-[o:WL_OWNS]->(w)
			OPTIONAL MATCH (target:WL_User {id: $tid})
			RETURN o IS NOT NULL, target IS NOT NULL`, map[string]any{"lid": listID, "oid": ownerID, "tid": targetUserID})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		if !asBool(r.Record().Values[0]) {
			return nil, ErrForbidden
		}
		if !asBool(r.Record().Values[1]) {
			return nil, ErrNotFound
		}
		if targetUserID == ownerID {
			return nil, ErrForbidden
		}
		_, err = tx.Run(ctx, `
			MATCH (target:WL_User {id: $tid})
			SET target._lock = timestamp()
			WITH target
			MATCH (w:WL_WishList {id: $lid})
			OPTIONAL MATCH (target)-[cv:WL_CAN_VIEW]->(w)
			DELETE cv
			MERGE (target)-[rev:WL_REVOKED {invite_token: w.invite_token}]->(w)
			SET rev.revoked_at = datetime()
			WITH target, w
			OPTIONAL MATCH (target)-[c:WL_CLAIMED]->(i:WL_Item)<-[:WL_CONTAINS]-(w)
			WHERE coalesce(c.status, "in_cart") = "in_cart"
			DELETE c`,
			map[string]any{"tid": targetUserID, "lid": listID})
		return nil, err
	})
	return err
}

// @spec STORE-010
func (n *Neo4jStore) AddItem(ctx context.Context, ownerID, listID, title, itemURL, notes string, highPriority bool) (Item, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	id := uuid.NewString()
	now := time.Now().UTC()
	res, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (w:WL_WishList {id: $lid})
			OPTIONAL MATCH (u:WL_User {id: $uid})-[o:WL_OWNS]->(w)
			RETURN o IS NOT NULL`, map[string]any{"lid": listID, "uid": ownerID})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		if !asBool(r.Record().Values[0]) {
			return nil, ErrForbidden
		}
		r2, err := tx.Run(ctx, `
			MATCH (w:WL_WishList {id: $lid})
			SET w._lock = timestamp()
			WITH w
			OPTIONAL MATCH (w)-[:WL_CONTAINS]->(existing:WL_Item)
			WHERE existing.owner_deleted_at IS NULL
			WITH w, coalesce(max(existing.position), 0) + 1 AS nextPos
			CREATE (w)-[:WL_CONTAINS]->(i:WL_Item {
				id: $id, title: $title, url: $url, notes: $notes, high_priority: $hp,
				position: nextPos, created_at: $now, updated_at: $now, owner_deleted_at: null
			})
			RETURN i.position`,
			map[string]any{
				"lid":   listID,
				"id":    id,
				"title": strings.TrimSpace(title),
				"url":   strings.TrimSpace(itemURL),
				"notes": strings.TrimSpace(notes),
				"hp":    highPriority,
				"now":   now,
			})
		if err != nil || !r2.Next(ctx) {
			return nil, err
		}
		pos := asInt(r2.Record().Values[0])
		return Item{
			ID:           id,
			ListID:       listID,
			Title:        strings.TrimSpace(title),
			URL:          strings.TrimSpace(itemURL),
			Notes:        strings.TrimSpace(notes),
			HighPriority: highPriority,
			Position:     pos,
			CreatedAt:    now,
			UpdatedAt:    now,
		}, nil
	})
	if err != nil {
		return Item{}, err
	}
	return res.(Item), nil
}

func (n *Neo4jStore) GetItem(ctx context.Context, itemID string) (Item, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer sess.Close(ctx)
	res, err := sess.ExecuteRead(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (w:WL_WishList)-[:WL_CONTAINS]->(i:WL_Item {id: $id})
			RETURN i.id, w.id, i.title, i.url, i.notes, coalesce(i.high_priority, false), i.position, i.created_at, i.updated_at, i.owner_deleted_at`,
			map[string]any{"id": itemID})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		rec := r.Record()
		return Item{
			ID:             asString(rec.Values[0]),
			ListID:         asString(rec.Values[1]),
			Title:          asString(rec.Values[2]),
			URL:            asString(rec.Values[3]),
			Notes:          asString(rec.Values[4]),
			HighPriority:   asBool(rec.Values[5]),
			Position:       asInt(rec.Values[6]),
			CreatedAt:      asTime(rec.Values[7]),
			UpdatedAt:      asTime(rec.Values[8]),
			OwnerDeletedAt: asOptTime(rec.Values[9]),
		}, nil
	})
	if err != nil {
		return Item{}, err
	}
	return res.(Item), nil
}

func (n *Neo4jStore) updateOwnedActiveItemField(ctx context.Context, ownerID, itemID, cypherSet string, params map[string]any) error {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	_, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (w:WL_WishList)-[:WL_CONTAINS]->(i:WL_Item {id: $iid})
			OPTIONAL MATCH (u:WL_User {id: $uid})-[o:WL_OWNS]->(w)
			RETURN o IS NOT NULL, i.owner_deleted_at`,
			map[string]any{"iid": itemID, "uid": ownerID})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		rec := r.Record()
		if !asBool(rec.Values[0]) {
			return nil, ErrForbidden
		}
		if rec.Values[1] != nil {
			return nil, ErrNotFound
		}
		params["iid"] = itemID
		params["now"] = time.Now().UTC()
		_, err = tx.Run(ctx, cypherSet, params)
		return nil, err
	})
	return err
}

func (n *Neo4jStore) UpdateItemURL(ctx context.Context, ownerID, itemID, itemURL string) error {
	return n.updateOwnedActiveItemField(
		ctx,
		ownerID,
		itemID,
		`MATCH (i:WL_Item {id: $iid}) SET i.url = $url, i.updated_at = $now`,
		map[string]any{"url": strings.TrimSpace(itemURL)},
	)
}

func (n *Neo4jStore) UpdateItemNotes(ctx context.Context, ownerID, itemID, notes string) error {
	return n.updateOwnedActiveItemField(
		ctx,
		ownerID,
		itemID,
		`MATCH (i:WL_Item {id: $iid}) SET i.notes = $notes, i.updated_at = $now`,
		map[string]any{"notes": strings.TrimSpace(notes)},
	)
}

func (n *Neo4jStore) ToggleItemPriority(ctx context.Context, ownerID, itemID string) (Item, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	res, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (w:WL_WishList)-[:WL_CONTAINS]->(i:WL_Item {id: $iid})
			OPTIONAL MATCH (u:WL_User {id: $uid})-[o:WL_OWNS]->(w)
			RETURN o IS NOT NULL, i.owner_deleted_at, w.id`,
			map[string]any{"iid": itemID, "uid": ownerID})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		rec := r.Record()
		if !asBool(rec.Values[0]) {
			return nil, ErrForbidden
		}
		if rec.Values[1] != nil {
			return nil, ErrNotFound
		}
		listID := asString(rec.Values[2])
		now := time.Now().UTC()
		r2, err := tx.Run(ctx, `
			MATCH (i:WL_Item {id: $iid})
			SET i.high_priority = NOT coalesce(i.high_priority, false), i.updated_at = $now
			RETURN i.id, i.title, i.url, i.notes, i.high_priority, i.position, i.created_at, i.updated_at`,
			map[string]any{"iid": itemID, "now": now})
		if err != nil || !r2.Next(ctx) {
			return nil, err
		}
		ir := r2.Record()
		return Item{
			ID:           asString(ir.Values[0]),
			ListID:       listID,
			Title:        asString(ir.Values[1]),
			URL:          asString(ir.Values[2]),
			Notes:        asString(ir.Values[3]),
			HighPriority: asBool(ir.Values[4]),
			Position:     asInt(ir.Values[5]),
			CreatedAt:    asTime(ir.Values[6]),
			UpdatedAt:    asTime(ir.Values[7]),
		}, nil
	})
	if err != nil {
		return Item{}, err
	}
	return res.(Item), nil
}

// @spec STORE-010
func (n *Neo4jStore) MoveItem(ctx context.Context, ownerID, itemID, direction string) error {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	_, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (w:WL_WishList)-[:WL_CONTAINS]->(i:WL_Item {id: $iid})
			OPTIONAL MATCH (u:WL_User {id: $uid})-[o:WL_OWNS]->(w)
			RETURN w.id, o IS NOT NULL, i.owner_deleted_at`,
			map[string]any{"iid": itemID, "uid": ownerID})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		rec := r.Record()
		if !asBool(rec.Values[1]) {
			return nil, ErrForbidden
		}
		if rec.Values[2] != nil {
			return nil, ErrNotFound
		}
		listID := asString(rec.Values[0])
		r2, err := tx.Run(ctx, `
			MATCH (w:WL_WishList {id: $lid})
			SET w._lock = timestamp()
			WITH w
			MATCH (w)-[:WL_CONTAINS]->(x:WL_Item)
			WHERE x.owner_deleted_at IS NULL
			RETURN x.id, x.position
			ORDER BY x.position ASC, x.created_at ASC`,
			map[string]any{"lid": listID})
		if err != nil {
			return nil, err
		}
		type itemPos struct {
			id  string
			pos int
		}
		var active []itemPos
		for r2.Next(ctx) {
			active = append(active, itemPos{id: asString(r2.Record().Values[0]), pos: asInt(r2.Record().Values[1])})
		}
		idx := -1
		for i, x := range active {
			if x.id == itemID {
				idx = i
				break
			}
		}
		if idx == -1 {
			return nil, ErrNotFound
		}
		swapIdx := -1
		if direction == "up" && idx > 0 {
			swapIdx = idx - 1
		} else if direction == "down" && idx < len(active)-1 {
			swapIdx = idx + 1
		}
		if swapIdx == -1 {
			return nil, nil
		}
		a, b := active[idx], active[swapIdx]
		if _, err := tx.Run(ctx, `MATCH (i:WL_Item {id: $id}) SET i.position = $pos`, map[string]any{"id": a.id, "pos": b.pos}); err != nil {
			return nil, err
		}
		if _, err := tx.Run(ctx, `MATCH (i:WL_Item {id: $id}) SET i.position = $pos`, map[string]any{"id": b.id, "pos": a.pos}); err != nil {
			return nil, err
		}
		return nil, nil
	})
	return err
}

func (n *Neo4jStore) SoftDeleteItem(ctx context.Context, ownerID, itemID string) error {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	_, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (w:WL_WishList)-[:WL_CONTAINS]->(i:WL_Item {id: $iid})
			OPTIONAL MATCH (u:WL_User {id: $uid})-[o:WL_OWNS]->(w)
			RETURN o IS NOT NULL`,
			map[string]any{"iid": itemID, "uid": ownerID})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		if !asBool(r.Record().Values[0]) {
			return nil, ErrForbidden
		}
		_, err = tx.Run(ctx, `
			MATCH (i:WL_Item {id: $iid})
			WHERE i.owner_deleted_at IS NULL
			SET i.owner_deleted_at = datetime(), i.updated_at = datetime()`,
			map[string]any{"iid": itemID})
		return nil, err
	})
	return err
}

// @spec LIST-004, LIST-005
func (n *Neo4jStore) GetOwnerListView(ctx context.Context, ownerID, listID string) (OwnerListView, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer sess.Close(ctx)
	res, err := sess.ExecuteRead(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (owner:WL_User)-[:WL_OWNS]->(w:WL_WishList {id: $lid})
			RETURN owner.id, w.id, w.title, w.theme, w.hide_claims, w.invite_token, w.invites_enabled, w.created_at, w.updated_at`,
			map[string]any{"lid": listID})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		rec := r.Record()
		if asString(rec.Values[0]) != ownerID {
			return nil, ErrForbidden
		}
		wl := WishList{
			ID:             asString(rec.Values[1]),
			OwnerID:        asString(rec.Values[0]),
			Title:          asString(rec.Values[2]),
			HideClaims:     asBool(rec.Values[4]),
			InviteToken:    asString(rec.Values[5]),
			InvitesEnabled: asBool(rec.Values[6]),
			CreatedAt:      asTime(rec.Values[7]),
			UpdatedAt:      asTime(rec.Values[8]),
		}

		rItems, err := tx.Run(ctx, `
			MATCH (w:WL_WishList {id: $lid})-[:WL_CONTAINS]->(i:WL_Item)
			WHERE i.owner_deleted_at IS NULL
			RETURN i.id, i.title, i.url, i.notes, coalesce(i.high_priority, false), i.position
			ORDER BY coalesce(i.high_priority, false) DESC, i.position ASC, i.created_at ASC`,
			map[string]any{"lid": listID})
		if err != nil {
			return nil, err
		}
		var items []OwnerItemView
		for rItems.Next(ctx) {
			ir := rItems.Record()
			ov := OwnerItemView{
				ID:           asString(ir.Values[0]),
				ListID:       listID,
				Title:        asString(ir.Values[1]),
				URL:          asString(ir.Values[2]),
				Notes:        asString(ir.Values[3]),
				HighPriority: asBool(ir.Values[4]),
				Position:     asInt(ir.Values[5]),
			}
			items = append(items, ov)
		}

		if !wl.HideClaims && len(items) > 0 {
			rClaims, err := tx.Run(ctx, `
				MATCH (w:WL_WishList {id: $lid})-[:WL_CONTAINS]->(i:WL_Item)<-[c:WL_CLAIMED]-(claimer:WL_User)
				WHERE i.owner_deleted_at IS NULL
				RETURN i.id, coalesce(claimer.username, claimer.email), coalesce(c.status, "in_cart")`,
				map[string]any{"lid": listID})
			if err != nil {
				return nil, err
			}
			claimMap := make(map[string][]OwnerClaimSummary)
			for rClaims.Next(ctx) {
				cr := rClaims.Record()
				iid := asString(cr.Values[0])
				claimMap[iid] = append(claimMap[iid], OwnerClaimSummary{
					ClaimerName: asString(cr.Values[1]),
					Status:      asString(cr.Values[2]),
				})
			}
			for idx := range items {
				items[idx].Claims = claimMap[items[idx].ID]
			}
		}

		rViewers, err := tx.Run(ctx, `
			MATCH (v:WL_User)-[cv:WL_CAN_VIEW]->(w:WL_WishList {id: $lid})
			RETURN v.id, coalesce(v.username, v.email), cv.granted_at
			ORDER BY coalesce(v.username, v.email) ASC`,
			map[string]any{"lid": listID})
		if err != nil {
			return nil, err
		}
		var viewers []ViewerAccess
		for rViewers.Next(ctx) {
			vr := rViewers.Record()
			viewers = append(viewers, ViewerAccess{
				UserID:    asString(vr.Values[0]),
				Username:  asString(vr.Values[1]),
				GrantedAt: asTime(vr.Values[2]),
			})
		}

		return OwnerListView{List: wl, Items: items, Viewers: viewers}, nil
	})
	if err != nil {
		return OwnerListView{}, err
	}
	return res.(OwnerListView), nil
}

// @spec CLAIM-001, CLAIM-002
func (n *Neo4jStore) GetShopperListView(ctx context.Context, viewerID, listID string) (ShopperListView, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer sess.Close(ctx)
	res, err := sess.ExecuteRead(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (owner:WL_User)-[:WL_OWNS]->(w:WL_WishList {id: $lid})
			OPTIONAL MATCH (v:WL_User {id: $vid})-[cv:WL_CAN_VIEW]->(w)
			RETURN owner.id, coalesce(owner.username, owner.email), cv IS NOT NULL, w.title, w.hide_claims, w.invite_token, w.invites_enabled, w.created_at, w.updated_at`,
			map[string]any{"lid": listID, "vid": viewerID})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		rec := r.Record()
		ownerID := asString(rec.Values[0])
		ownerName := asString(rec.Values[1])
		hasView := asBool(rec.Values[2])
		if ownerID == viewerID || !hasView {
			return nil, ErrForbidden
		}
		wl := WishList{
			ID:             listID,
			OwnerID:        ownerID,
			Title:          asString(rec.Values[3]),
			HideClaims:     asBool(rec.Values[4]),
			InviteToken:    asString(rec.Values[5]),
			InvitesEnabled: asBool(rec.Values[6]),
			CreatedAt:      asTime(rec.Values[7]),
			UpdatedAt:      asTime(rec.Values[8]),
		}

		rAvail, err := tx.Run(ctx, `
			MATCH (w:WL_WishList {id: $lid})-[:WL_CONTAINS]->(i:WL_Item)
			WHERE i.owner_deleted_at IS NULL
			OPTIONAL MATCH ()-[c:WL_CLAIMED]->(i)
			WITH i, count(c) > 0 AS isClaimed
			RETURN i.id, i.title, i.url, i.notes, coalesce(i.high_priority, false), isClaimed, i.position
			ORDER BY coalesce(i.high_priority, false) DESC, isClaimed ASC, i.position ASC, i.created_at ASC`,
			map[string]any{"lid": listID})
		if err != nil {
			return nil, err
		}
		var avail []AvailableItemView
		var allItems []AvailableItemView
		for rAvail.Next(ctx) {
			ar := rAvail.Record()
			claimed := asBool(ar.Values[5])
			viewItem := AvailableItemView{
				ID:           asString(ar.Values[0]),
				ListID:       listID,
				Title:        asString(ar.Values[1]),
				URL:          asString(ar.Values[2]),
				Notes:        asString(ar.Values[3]),
				HighPriority: asBool(ar.Values[4]),
				Claimed:      claimed,
				Position:     asInt(ar.Values[6]),
			}
			allItems = append(allItems, viewItem)
			if !claimed {
				avail = append(avail, viewItem)
			}
		}

		rMy, err := tx.Run(ctx, `
			MATCH (v:WL_User {id: $vid})-[c:WL_CLAIMED]->(i:WL_Item)<-[:WL_CONTAINS]-(w:WL_WishList {id: $lid})
			RETURN c.id, i.id, i.title, i.url, i.notes, c.notes_at_claim, coalesce(c.status, "in_cart"), i.owner_deleted_at, c.claimed_at`,
			map[string]any{"vid": viewerID, "lid": listID})
		if err != nil {
			return nil, err
		}
		var myClaims []ClaimedItemView
		for rMy.Next(ctx) {
			mr := rMy.Record()
			notes := asString(mr.Values[4])
			notesAt := asString(mr.Values[5])
			myClaims = append(myClaims, ClaimedItemView{
				ClaimID:        asString(mr.Values[0]),
				ItemID:         asString(mr.Values[1]),
				ListID:         listID,
				ListTitle:      wl.Title,
				OwnerName:      ownerName,
				Title:          asString(mr.Values[2]),
				URL:            asString(mr.Values[3]),
				Notes:          notes,
				NotesAtClaim:   notesAt,
				NotesUpdated:   notes != notesAt,
				Status:         asString(mr.Values[6]),
				RemovedByOwner: mr.Values[7] != nil,
				ClaimedAt:      asTime(mr.Values[8]),
			})
		}

		return ShopperListView{
			List:           wl,
			OwnerName:      ownerName,
			AvailableItems: avail,
			AllItems:       allItems,
			ClaimedByMe:    myClaims,
		}, nil
	})
	if err != nil {
		return ShopperListView{}, err
	}
	return res.(ShopperListView), nil
}

// @spec STORE-006, STORE-007, STORE-008
func (n *Neo4jStore) ClaimItem(ctx context.Context, userID, itemID string) (ClaimedItemView, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	claimID := uuid.NewString()
	now := time.Now().UTC()
	res, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (u:WL_User {id: $uid}), (i:WL_Item {id: $iid})<-[:WL_CONTAINS]-(w:WL_WishList)<-[:WL_OWNS]-(owner:WL_User)
			SET u._lock = timestamp(), i._lock = timestamp()
			WITH u, i, w, owner
			OPTIONAL MATCH (u)-[o:WL_OWNS]->(w)
			OPTIONAL MATCH (u)-[cv:WL_CAN_VIEW]->(w)
			OPTIONAL MATCH ()-[c:WL_CLAIMED]->(i)
			WITH u, i, w, owner, o IS NOT NULL AS isOwner, cv IS NOT NULL AS canView, count(c) AS activeClaims
			RETURN isOwner, canView, i.owner_deleted_at, activeClaims, i.notes, i.title, i.url, w.id, w.title, coalesce(owner.username, owner.email)`,
			map[string]any{"uid": userID, "iid": itemID})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		rec := r.Record()
		isOwner := asBool(rec.Values[0])
		canView := asBool(rec.Values[1])
		if isOwner || !canView {
			return nil, ErrForbidden
		}
		if rec.Values[2] != nil {
			return nil, ErrItemRemoved
		}
		activeClaims := asInt(rec.Values[3])
		if activeClaims >= 1 {
			return nil, ErrAlreadyClaimed
		}
		notes := asString(rec.Values[4])
		if _, err := tx.Run(ctx, `
			MATCH (u:WL_User {id: $uid}), (i:WL_Item {id: $iid})
			CREATE (u)-[:WL_CLAIMED {id: $cid, claimed_at: $now, status: "in_cart", notes_at_claim: $notes}]->(i)`,
			map[string]any{"uid": userID, "iid": itemID, "cid": claimID, "now": now, "notes": notes}); err != nil {
			return nil, err
		}
		return ClaimedItemView{
			ClaimID:      claimID,
			ItemID:       itemID,
			ListID:       asString(rec.Values[7]),
			ListTitle:    asString(rec.Values[8]),
			OwnerName:    asString(rec.Values[9]),
			Title:        asString(rec.Values[5]),
			URL:          asString(rec.Values[6]),
			Notes:        notes,
			NotesAtClaim: notes,
			Status:       ClaimStatusInCart,
			ClaimedAt:    now,
		}, nil
	})
	if err != nil {
		return ClaimedItemView{}, err
	}
	return res.(ClaimedItemView), nil
}

func (n *Neo4jStore) UnclaimItem(ctx context.Context, userID, claimID string) (string, bool, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	type unclaimRes struct {
		listID  string
		deleted bool
	}
	res, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (claimer:WL_User)-[c:WL_CLAIMED {id: $cid}]->(i:WL_Item)<-[:WL_CONTAINS]-(w:WL_WishList)
			RETURN claimer.id, w.id, i.owner_deleted_at IS NOT NULL`,
			map[string]any{"cid": claimID})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		rec := r.Record()
		if asString(rec.Values[0]) != userID {
			return nil, ErrForbidden
		}
		if _, err := tx.Run(ctx, `MATCH (:WL_User {id: $uid})-[c:WL_CLAIMED {id: $cid}]->(:WL_Item) DELETE c`,
			map[string]any{"uid": userID, "cid": claimID}); err != nil {
			return nil, err
		}
		return unclaimRes{listID: asString(rec.Values[1]), deleted: asBool(rec.Values[2])}, nil
	})
	if err != nil {
		return "", false, err
	}
	ur := res.(unclaimRes)
	return ur.listID, ur.deleted, nil
}

func (n *Neo4jStore) SetClaimStatus(ctx context.Context, userID, claimID, status string) (ClaimedItemView, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer sess.Close(ctx)
	res, err := sess.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		r, err := tx.Run(ctx, `
			MATCH (claimer:WL_User)-[c:WL_CLAIMED {id: $cid}]->(i:WL_Item)<-[:WL_CONTAINS]-(w:WL_WishList)<-[:WL_OWNS]-(owner:WL_User)
			OPTIONAL MATCH (claimer)-[cv:WL_CAN_VIEW]->(w)
			RETURN claimer.id, i.id, w.id, w.title, coalesce(owner.username, owner.email), i.title, i.url, i.notes, c.notes_at_claim, i.owner_deleted_at IS NOT NULL, cv IS NULL, c.claimed_at`,
			map[string]any{"cid": claimID})
		if err != nil {
			return nil, err
		}
		if !r.Next(ctx) {
			return nil, ErrNotFound
		}
		rec := r.Record()
		if asString(rec.Values[0]) != userID {
			return nil, ErrForbidden
		}
		if _, err := tx.Run(ctx, `MATCH (:WL_User {id: $uid})-[c:WL_CLAIMED {id: $cid}]->(:WL_Item) SET c.status = $st`,
			map[string]any{"uid": userID, "cid": claimID, "st": status}); err != nil {
			return nil, err
		}
		notes := asString(rec.Values[7])
		notesAt := asString(rec.Values[8])
		return ClaimedItemView{
			ClaimID:        claimID,
			ItemID:         asString(rec.Values[1]),
			ListID:         asString(rec.Values[2]),
			ListTitle:      asString(rec.Values[3]),
			OwnerName:      asString(rec.Values[4]),
			Title:          asString(rec.Values[5]),
			URL:            asString(rec.Values[6]),
			Notes:          notes,
			NotesAtClaim:   notesAt,
			NotesUpdated:   notes != notesAt,
			Status:         status,
			RemovedByOwner: asBool(rec.Values[9]),
			AccessRevoked:  asBool(rec.Values[10]),
			ClaimedAt:      asTime(rec.Values[11]),
		}, nil
	})
	if err != nil {
		return ClaimedItemView{}, err
	}
	return res.(ClaimedItemView), nil
}

// @spec CLAIM-009, CLAIM-010
func (n *Neo4jStore) GetShoppingDashboard(ctx context.Context, userID string) (ShoppingDashboard, error) {
	sess := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer sess.Close(ctx)
	res, err := sess.ExecuteRead(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		rLists, err := tx.Run(ctx, `
			MATCH (me:WL_User {id: $uid})-[:WL_CAN_VIEW]->(w:WL_WishList)<-[:WL_OWNS]-(owner:WL_User)
			OPTIONAL MATCH (w)-[:WL_CONTAINS]->(i:WL_Item)
			WHERE i.owner_deleted_at IS NULL
			OPTIONAL MATCH ()-[c:WL_CLAIMED]->(i)
			WITH w, owner, i, count(c) AS activeClaims
			WITH w, owner, sum(CASE WHEN i IS NOT NULL AND activeClaims = 0 THEN 1 ELSE 0 END) AS claimable
			RETURN w.id, owner.id, coalesce(owner.username, owner.email), w.title, w.hide_claims, w.invite_token, w.invites_enabled, w.created_at, w.updated_at, claimable
			ORDER BY coalesce(owner.username, owner.email) ASC, w.title ASC`,
			map[string]any{"uid": userID})
		if err != nil {
			return nil, err
		}
		var lists []ShoppingForList
		for rLists.Next(ctx) {
			rec := rLists.Record()
			lists = append(lists, ShoppingForList{
				List: WishList{
					ID:             asString(rec.Values[0]),
					OwnerID:        asString(rec.Values[1]),
					Title:          asString(rec.Values[3]),
					HideClaims:     asBool(rec.Values[4]),
					InviteToken:    asString(rec.Values[5]),
					InvitesEnabled: asBool(rec.Values[6]),
					CreatedAt:      asTime(rec.Values[7]),
					UpdatedAt:      asTime(rec.Values[8]),
				},
				OwnerName:      asString(rec.Values[2]),
				ClaimableCount: asInt(rec.Values[9]),
			})
		}
		for idx := range lists {
			sv, err := n.GetShopperListView(ctx, userID, lists[idx].List.ID)
			if err == nil {
				lists[idx].AvailableItems = sv.AvailableItems
				lists[idx].AllItems = sv.AllItems
				lists[idx].ClaimedByMe = sv.ClaimedByMe
				lists[idx].ClaimableCount = len(sv.AvailableItems)
			}
		}

		rClaims, err := tx.Run(ctx, `
			MATCH (me:WL_User {id: $uid})-[c:WL_CLAIMED]->(i:WL_Item)<-[:WL_CONTAINS]-(w:WL_WishList)<-[:WL_OWNS]-(owner:WL_User)
			OPTIONAL MATCH (me)-[cv:WL_CAN_VIEW]->(w)
			RETURN c.id, i.id, w.id, w.title, coalesce(owner.username, owner.email), i.title, i.url, i.notes, c.notes_at_claim, coalesce(c.status, "in_cart"), i.owner_deleted_at IS NOT NULL, cv IS NULL, c.claimed_at`,
			map[string]any{"uid": userID})
		if err != nil {
			return nil, err
		}
		groupMap := make(map[string][]ClaimedItemView)
		for rClaims.Next(ctx) {
			cr := rClaims.Record()
			ownerName := asString(cr.Values[4])
			notes := asString(cr.Values[7])
			notesAt := asString(cr.Values[8])
			groupMap[ownerName] = append(groupMap[ownerName], ClaimedItemView{
				ClaimID:        asString(cr.Values[0]),
				ItemID:         asString(cr.Values[1]),
				ListID:         asString(cr.Values[2]),
				ListTitle:      asString(cr.Values[3]),
				OwnerName:      ownerName,
				Title:          asString(cr.Values[5]),
				URL:            asString(cr.Values[6]),
				Notes:          notes,
				NotesAtClaim:   notesAt,
				NotesUpdated:   notes != notesAt,
				Status:         asString(cr.Values[9]),
				RemovedByOwner: asBool(cr.Values[10]),
				AccessRevoked:  asBool(cr.Values[11]),
				ClaimedAt:      asTime(cr.Values[12]),
			})
		}
		var names []string
		for name := range groupMap {
			names = append(names, name)
		}
		sort.Strings(names)
		var groups []ClaimedGroup
		for _, name := range names {
			groups = append(groups, ClaimedGroup{OwnerName: name, Claims: groupMap[name]})
		}
		return ShoppingDashboard{Lists: lists, ClaimedGroups: groups}, nil
	})
	if err != nil {
		return ShoppingDashboard{}, err
	}
	return res.(ShoppingDashboard), nil
}
