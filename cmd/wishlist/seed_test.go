package main

import (
	"context"
	"testing"

	"github.com/jsmccrumb/wishlist/internal/store"
)

func TestSeedDemoData(t *testing.T) {
	ctx := context.Background()
	st := store.NewGraphStore()

	if err := seedDemoData(ctx, st); err != nil {
		t.Fatalf("seedDemoData failed: %v", err)
	}
	// Idempotent on second call
	if err := seedDemoData(ctx, st); err != nil {
		t.Fatalf("second seedDemoData failed: %v", err)
	}

	admin, err := st.GetUserByUsername(ctx, "admin")
	if err != nil || admin.Role != store.RoleAdmin || admin.Status != store.StatusApproved {
		t.Fatalf("unexpected admin user: %+v err=%v", admin, err)
	}
	bob, err := st.GetUserByUsername(ctx, "bob")
	if err != nil || bob.Status != store.StatusApproved {
		t.Fatalf("unexpected bob user: %+v err=%v", bob, err)
	}

	adminList, err := st.EnsurePrimaryList(ctx, admin.ID)
	if err != nil {
		t.Fatalf("admin EnsurePrimaryList failed: %v", err)
	}
	bobList, err := st.EnsurePrimaryList(ctx, bob.ID)
	if err != nil {
		t.Fatalf("bob EnsurePrimaryList failed: %v", err)
	}

	if _, canView, err := st.GetUserListRole(ctx, bob.ID, adminList.ID); err != nil || !canView {
		t.Fatalf("expected bob to have view access to admin list, got canView=%v err=%v", canView, err)
	}
	if _, canView, err := st.GetUserListRole(ctx, admin.ID, bobList.ID); err != nil || !canView {
		t.Fatalf("expected admin to have view access to bob list, got canView=%v err=%v", canView, err)
	}

	adminView, _ := st.GetOwnerListView(ctx, admin.ID, adminList.ID)
	if len(adminView.Items) != 4 {
		t.Fatalf("expected 4 admin items, got %d", len(adminView.Items))
	}
	bobView, _ := st.GetOwnerListView(ctx, bob.ID, bobList.ID)
	if len(bobView.Items) != 4 {
		t.Fatalf("expected 4 bob items, got %d", len(bobView.Items))
	}
}
