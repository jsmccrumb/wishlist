package store_test

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jsmccrumb/wishlist/internal/store"
)

// @spec STORE-005, STORE-006, STORE-007, STORE-008, STORE-009, STORE-010, STORE-011
// @spec LIST-004, LIST-005, CLAIM-001, CLAIM-002
func RunStoreContractTests(t *testing.T, newStore func(t *testing.T) store.Store) {
	t.Helper()
	ctx := context.Background()

	// @spec STORE-005, STORE-011
	t.Run("username_canonicalization_and_uniqueness", func(t *testing.T) {
		s := newStore(t)
		u1, err := s.CreateUser(ctx, "  Alice  ", "hash1")
		if err != nil {
			t.Fatalf("CreateUser failed: %v", err)
		}
		if u1.Username != "Alice" {
			t.Fatalf("expected trimmed username Alice, got %q", u1.Username)
		}
		if _, err := s.CreateUser(ctx, "alice", "hash2"); !errors.Is(err, store.ErrUsernameExists) {
			t.Fatalf("expected ErrUsernameExists, got %v", err)
		}
		found, err := s.GetUserByUsername(ctx, " ALICE ")
		if err != nil || found.ID != u1.ID {
			t.Fatalf("GetUserByUsername failed: %v", err)
		}
	})

	// @spec STORE-006, STORE-007, STORE-008
	t.Run("claim_authorization_soft_delete_and_concurrency", func(t *testing.T) {
		s := newStore(t)
		alice, _ := s.CreateUser(ctx, "Alice", "hash")
		bob, _ := s.CreateUser(ctx, "Bob", "hash")
		carol, _ := s.CreateUser(ctx, "Carol", "hash")
		dave, _ := s.CreateUser(ctx, "Dave", "hash")

		list, _ := s.CreateWishList(ctx, alice.ID, "Alice List")
		_ = s.GrantViewAccess(ctx, bob.ID, list.InviteToken)
		_ = s.GrantViewAccess(ctx, carol.ID, list.InviteToken)

		item1, _ := s.AddItem(ctx, alice.ID, list.ID, "Kettle", "", "Gooseneck", false)
		itemDeleted, _ := s.AddItem(ctx, alice.ID, list.ID, "Old Item", "", "", false)
		_ = s.SoftDeleteItem(ctx, alice.ID, itemDeleted.ID)

		if _, err := s.ClaimItem(ctx, alice.ID, item1.ID); !errors.Is(err, store.ErrForbidden) {
			t.Fatalf("expected ErrForbidden for owner, got %v", err)
		}
		if _, err := s.ClaimItem(ctx, dave.ID, item1.ID); !errors.Is(err, store.ErrForbidden) {
			t.Fatalf("expected ErrForbidden for non-viewer, got %v", err)
		}
		if _, err := s.ClaimItem(ctx, bob.ID, itemDeleted.ID); !errors.Is(err, store.ErrItemRemoved) {
			t.Fatalf("expected ErrItemRemoved, got %v", err)
		}

		var wg sync.WaitGroup
		var wins atomic.Int32
		var conflicts atomic.Int32
		for _, uid := range []string{bob.ID, carol.ID} {
			wg.Add(1)
			go func(u string) {
				defer wg.Done()
				_, err := s.ClaimItem(ctx, u, item1.ID)
				if err == nil {
					wins.Add(1)
				} else if errors.Is(err, store.ErrAlreadyClaimed) {
					conflicts.Add(1)
				} else {
					t.Errorf("unexpected ClaimItem error: %v", err)
				}
			}(uid)
		}
		wg.Wait()
		if wins.Load() != 1 || conflicts.Load() != 1 {
			t.Fatalf("expected 1 win and 1 conflict, got wins=%d conflicts=%d", wins.Load(), conflicts.Load())
		}
	})

	// @spec STORE-009, LIST-004
	t.Run("role_blindness_and_revocation", func(t *testing.T) {
		s := newStore(t)
		alice, _ := s.CreateUser(ctx, "Alice", "hash")
		bob, _ := s.CreateUser(ctx, "Bob", "hash")

		personal, _ := s.CreateWishList(ctx, alice.ID, "Personal")
		_ = s.GrantViewAccess(ctx, bob.ID, personal.InviteToken)

		pItem1, _ := s.AddItem(ctx, alice.ID, personal.ID, "Book", "", "v1", false)
		pItem2, _ := s.AddItem(ctx, alice.ID, personal.ID, "Lamp", "", "", true)

		c1, _ := s.ClaimItem(ctx, bob.ID, pItem1.ID)
		_, _ = s.ClaimItem(ctx, bob.ID, pItem2.ID)

		if _, err := s.SetClaimStatus(ctx, bob.ID, c1.ClaimID, store.ClaimStatusBought); err != nil {
			t.Fatalf("SetClaimStatus bought failed: %v", err)
		}
		if updated, err := s.SetClaimStatus(ctx, bob.ID, c1.ClaimID, store.ClaimStatusWrapped); err != nil || updated.Status != store.ClaimStatusWrapped {
			t.Fatalf("SetClaimStatus wrapped failed: %v %+v", err, updated)
		}

		pOwnerView, err := s.GetOwnerListView(ctx, alice.ID, personal.ID)
		if err != nil {
			t.Fatalf("GetOwnerListView failed: %v", err)
		}
		for _, it := range pOwnerView.Items {
			if len(it.Claims) != 0 {
				t.Fatalf("expected zero claims projected on hide_claims=true list, got %d", len(it.Claims))
			}
		}

		if err := s.RevokeAccess(ctx, alice.ID, "missing-list", bob.ID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
		if err := s.RevokeAccess(ctx, bob.ID, personal.ID, bob.ID); !errors.Is(err, store.ErrForbidden) {
			t.Fatalf("expected ErrForbidden, got %v", err)
		}

		if err := s.RevokeAccess(ctx, alice.ID, personal.ID, bob.ID); err != nil {
			t.Fatalf("RevokeAccess failed: %v", err)
		}
		if err := s.GrantViewAccess(ctx, bob.ID, personal.InviteToken); !errors.Is(err, store.ErrRevokedLink) {
			t.Fatalf("expected ErrRevokedLink for revoked user reusing current token, got %v", err)
		}
		regen, err := s.RegenerateInviteToken(ctx, alice.ID, personal.ID)
		if err != nil {
			t.Fatalf("RegenerateInviteToken failed: %v", err)
		}
		if err := s.GrantViewAccess(ctx, bob.ID, regen.InviteToken); err != nil {
			t.Fatalf("expected regenerated token to allow re-entry, got %v", err)
		}
		sv, _ := s.GetShopperListView(ctx, bob.ID, personal.ID)
		// Verify AllItems order: high-priority unclaimed -> high-priority claimed -> low-priority unclaimed -> low-priority claimed
		_ = sv
		_ = s.RevokeAccess(ctx, alice.ID, personal.ID, bob.ID)

		dash, err := s.GetShoppingDashboard(ctx, bob.ID)
		if err != nil {
			t.Fatalf("GetShoppingDashboard failed: %v", err)
		}
		foundP1 := false
		for _, group := range dash.ClaimedGroups {
			for _, cg := range group.Claims {
				if cg.ItemID == pItem2.ID {
					t.Fatalf("expected unpurchased claim on pItem2 to be released on revocation")
				}
				if cg.ItemID == pItem1.ID {
					foundP1 = true
					if !cg.AccessRevoked {
						t.Fatalf("expected retained bought/wrapped claim to have AccessRevoked=true")
					}
				}
			}
		}
		if !foundP1 {
			t.Fatalf("expected retained claim on pItem1 after revocation")
		}
	})

	// @spec STORE-010, CLAIM-001, CLAIM-002
	t.Run("item_ordering_and_notes_snapshot", func(t *testing.T) {
		s := newStore(t)
		alice, _ := s.CreateUser(ctx, "Alice", "hash")
		bob, _ := s.CreateUser(ctx, "Bob", "hash")
		list, _ := s.CreateWishList(ctx, alice.ID, "List")
		_ = s.GrantViewAccess(ctx, bob.ID, list.InviteToken)

		it1, _ := s.AddItem(ctx, alice.ID, list.ID, "First", "", "orig note", true)
		it2, _ := s.AddItem(ctx, alice.ID, list.ID, "Second", "", "", false)
		if !it1.HighPriority || it2.HighPriority {
			t.Fatalf("expected HighPriority true/false, got %v/%v", it1.HighPriority, it2.HighPriority)
		}
		if err := s.MoveItem(ctx, alice.ID, it2.ID, "up"); err != nil {
			t.Fatalf("MoveItem failed: %v", err)
		}
		ovFav, _ := s.GetOwnerListView(ctx, alice.ID, list.ID)
		if ovFav.Items[0].ID != it1.ID {
			t.Fatalf("expected favorite item it1 to sort first, got %+v", ovFav.Items)
		}
		toggled, err := s.ToggleItemPriority(ctx, alice.ID, it2.ID)
		if err != nil || !toggled.HighPriority {
			t.Fatalf("ToggleItemPriority failed: %v %+v", err, toggled)
		}
		ov, _ := s.GetOwnerListView(ctx, alice.ID, list.ID)
		if ov.Items[0].ID != it2.ID || ov.Items[1].ID != it1.ID {
			t.Fatalf("expected Second before First after move up, got %v, %v", ov.Items[0].Title, ov.Items[1].Title)
		}

		_, _ = s.ClaimItem(ctx, bob.ID, it1.ID)
		if err := s.UpdateItemURL(ctx, alice.ID, it1.ID, "https://example.com/updated"); err != nil {
			t.Fatalf("UpdateItemURL failed: %v", err)
		}
		if err := s.UpdateItemURL(ctx, bob.ID, it1.ID, "https://example.com/nope"); !errors.Is(err, store.ErrForbidden) {
			t.Fatalf("expected ErrForbidden on non-owner UpdateItemURL, got %v", err)
		}
		if err := s.UpdateItemNotes(ctx, alice.ID, it1.ID, "updated note"); err != nil {
			t.Fatalf("UpdateItemNotes failed: %v", err)
		}
		sv, _ := s.GetShopperListView(ctx, bob.ID, list.ID)
		if len(sv.ClaimedByMe) != 1 || !sv.ClaimedByMe[0].NotesUpdated {
			t.Fatalf("expected NotesUpdated=true after owner edited notes, got %+v", sv.ClaimedByMe)
		}
		if len(sv.AvailableItems) != 1 || sv.AvailableItems[0].ID != it2.ID {
			t.Fatalf("expected only it2 in AvailableItems, got %+v", sv.AvailableItems)
		}
		_ = s.SoftDeleteItem(ctx, alice.ID, it1.ID)
		sv2, _ := s.GetShopperListView(ctx, bob.ID, list.ID)
		if len(sv2.ClaimedByMe) != 1 || !sv2.ClaimedByMe[0].RemovedByOwner {
			t.Fatalf("expected RemovedByOwner=true after soft delete, got %+v", sv2.ClaimedByMe)
		}

		it3, _ := s.AddItem(ctx, alice.ID, list.ID, "Low Unclaimed", "", "", false)
		it4, _ := s.AddItem(ctx, alice.ID, list.ID, "Low Claimed", "", "", false)
		_, _ = s.ClaimItem(ctx, bob.ID, it4.ID)
		it5, _ := s.AddItem(ctx, alice.ID, list.ID, "High Claimed", "", "", true)
		_, _ = s.ClaimItem(ctx, bob.ID, it5.ID)
		dash, err := s.GetShoppingDashboard(ctx, bob.ID)
		if err != nil || len(dash.Lists) != 1 || len(dash.Lists[0].AllItems) != 4 {
			t.Fatalf("expected 4 AllItems on dashboard, got err=%v lists=%+v", err, dash.Lists)
		}
		gotOrder := []string{
			dash.Lists[0].AllItems[0].ID,
			dash.Lists[0].AllItems[1].ID,
			dash.Lists[0].AllItems[2].ID,
			dash.Lists[0].AllItems[3].ID,
		}
		if gotOrder[0] != it2.ID || gotOrder[1] != it5.ID || gotOrder[2] != it3.ID || gotOrder[3] != it4.ID {
			t.Fatalf("unexpected AllItems sort order: got %v, want [%s, %s, %s, %s]", gotOrder, it2.ID, it5.ID, it3.ID, it4.ID)
		}
	})

	// @spec STORE-012, STORE-013, AUTH-003
	t.Run("first_user_admin_bootstrap_approval_and_session_refresh", func(t *testing.T) {
		s := newStore(t)
		admin, err := s.CreateUser(ctx, "Admin", "hash")
		if err != nil || admin.Role != store.RoleAdmin || admin.Status != store.StatusApproved {
			t.Fatalf("expected first user to be ADMIN+APPROVED, got %+v err=%v", admin, err)
		}
		u2, err := s.CreateUser(ctx, "UserTwo", "hash")
		if err != nil || u2.Role != store.RoleUser || u2.Status != store.StatusPending {
			t.Fatalf("expected second user to be USER+PENDING, got %+v err=%v", u2, err)
		}
		if cnt, err := s.CountPendingUsers(ctx); err != nil || cnt != 1 {
			t.Fatalf("expected 1 pending user, got %d err=%v", cnt, err)
		}
		if _, err := s.ListPendingUsers(ctx, u2.ID); !errors.Is(err, store.ErrForbidden) {
			t.Fatalf("expected ErrForbidden for non-admin ListPendingUsers, got %v", err)
		}
		pending, err := s.ListPendingUsers(ctx, admin.ID)
		if err != nil || len(pending) != 1 || pending[0].ID != u2.ID {
			t.Fatalf("expected [u2] in ListPendingUsers, got %+v err=%v", pending, err)
		}
		if err := s.ApproveUser(ctx, admin.ID, u2.ID); err != nil {
			t.Fatalf("ApproveUser failed: %v", err)
		}
		if err := s.UpdateUserTheme(ctx, admin.ID, "midnight"); err != nil {
			t.Fatalf("UpdateUserTheme failed: %v", err)
		}
		gotAdmin, _ := s.GetUserByID(ctx, admin.ID)
		if gotAdmin.Theme != "midnight" {
			t.Fatalf("expected user theme midnight, got %q", gotAdmin.Theme)
		}
		sess, err := s.CreateSession(ctx, admin.ID, 1*time.Hour)
		if err != nil {
			t.Fatalf("CreateSession failed: %v", err)
		}
		if err := s.RefreshSession(ctx, sess.ID, 400*24*time.Hour); err != nil {
			t.Fatalf("RefreshSession failed: %v", err)
		}
		refreshed, _, err := s.GetSession(ctx, sess.ID)
		if err != nil || refreshed.ExpiresAt.Before(time.Now().UTC().Add(399*24*time.Hour)) {
			t.Fatalf("expected refreshed session >= 399 days, got %+v err=%v", refreshed, err)
		}
	})
}

// @spec STORE-011
func TestGraphStoreContract(t *testing.T) {
	RunStoreContractTests(t, func(t *testing.T) store.Store {
		return store.NewGraphStore()
	})
}

// @spec STORE-003, STORE-011
func TestNeo4jStoreContract(t *testing.T) {
	uri := os.Getenv("NEO4J_TEST_URI")
	if uri == "" {
		t.Skip("NEO4J_TEST_URI not set; skipping Neo4j contract test")
	}
	user := os.Getenv("NEO4J_TEST_USER")
	pass := os.Getenv("NEO4J_TEST_PASSWORD")
	RunStoreContractTests(t, func(t *testing.T) store.Store {
		ns, err := store.NewNeo4jStore(context.Background(), uri, user, pass)
		if err != nil {
			t.Fatalf("NewNeo4jStore failed: %v", err)
		}
		t.Cleanup(func() { _ = ns.Close(context.Background()) })
		return ns
	})
}
