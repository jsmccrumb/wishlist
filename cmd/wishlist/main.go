package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jsmccrumb/wishlist/internal/auth"
	"github.com/jsmccrumb/wishlist/internal/config"
	"github.com/jsmccrumb/wishlist/internal/server"
	"github.com/jsmccrumb/wishlist/internal/store"
)

// @spec STORE-001, STORE-002, STORE-003, STORE-004, UI-001
func main() {
	cfg, err := config.Load(os.Args[1:])
	if err != nil {
		log.Fatalf("configuration error: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var st store.Store
	if cfg.UseNeo4j() {
		ns, err := connectWithRetry(ctx, 5*time.Minute, 10*time.Second, func(attemptCtx context.Context) (store.Store, error) {
			return store.NewNeo4jStore(attemptCtx, cfg.Neo4jURI, cfg.Neo4jUser, cfg.Neo4jPass)
		})
		if err != nil {
			log.Fatalf("failed to connect to Neo4j: %v", err)
		}
		st = ns
		log.Printf("connected to Neo4j at %s", cfg.Neo4jURI)
	} else {
		log.Printf("WARNING: using mock in-memory GraphStore (data resets on restart)")
		st = store.NewGraphStore()
	}
	defer func() { _ = st.Close(context.Background()) }()

	if os.Getenv("SEED") == "1" {
		if err := seedDemoData(ctx, st); err != nil {
			log.Fatalf("failed to seed demo data: %v", err)
		}
		log.Printf("seeded demo accounts admin/11111111 and bob/11111111")
	}

	var mail auth.MailSender
	var outbox *auth.DevOutbox
	if cfg.SMTPHost != "" && !cfg.NoEnv {
		mail = &auth.SMTPSender{
			Host: cfg.SMTPHost,
			Port: cfg.SMTPPort,
			User: cfg.SMTPUser,
			Pass: cfg.SMTPPass,
			From: cfg.SMTPFrom,
		}
	} else {
		outbox = auth.NewDevOutbox()
		mail = outbox
	}

	srv, err := server.NewWithMail(cfg, st, mail, outbox)
	if err != nil {
		log.Fatalf("failed to initialize server: %v", err)
	}

	httpSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
	}()

	log.Printf("wishlist listening on %s (basePath=%s, noEnv=%v)", cfg.ListenAddr, cfg.BasePath, cfg.NoEnv)
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server error: %v", err)
	}
}

// @spec STORE-004
func connectWithRetry(ctx context.Context, maxWait, retryInterval time.Duration, dial func(context.Context) (store.Store, error)) (store.Store, error) {
	deadline := time.Now().Add(maxWait)
	for attempt := 1; ; attempt++ {
		attemptCtx, cancel := context.WithTimeout(ctx, retryInterval)
		st, err := dial(attemptCtx)
		cancel()
		if err == nil {
			return st, nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 || ctx.Err() != nil {
			return nil, fmt.Errorf("after %s (%d attempts): %w", maxWait, attempt, err)
		}
		wait := retryInterval
		if remaining < wait {
			wait = remaining
		}
		log.Printf("Neo4j not ready (attempt %d), retrying in %s: %v", attempt, wait.Round(time.Second), err)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func seedDemoData(ctx context.Context, st store.Store) error {
	adminUser, err := ensureSeedUser(ctx, st, "admin", "11111111")
	if err != nil {
		return fmt.Errorf("seed admin: %w", err)
	}
	bobUser, err := ensureSeedUser(ctx, st, "bob", "11111111")
	if err != nil {
		return fmt.Errorf("seed bob: %w", err)
	}
	if bobUser.Status != store.StatusApproved && adminUser.Role == store.RoleAdmin {
		if err := st.ApproveUser(ctx, adminUser.ID, bobUser.ID); err != nil {
			return fmt.Errorf("approve bob: %w", err)
		}
	}

	adminList, err := st.EnsurePrimaryList(ctx, adminUser.ID)
	if err != nil {
		return fmt.Errorf("admin list: %w", err)
	}
	bobList, err := st.EnsurePrimaryList(ctx, bobUser.ID)
	if err != nil {
		return fmt.Errorf("bob list: %w", err)
	}

	adminItems := []struct {
		title string
		url   string
		notes string
		hp    bool
	}{
		{"Pour-Over Coffee Kettle", "https://example.com/kettle", "Matte black, 1L", true},
		{"Wool Crewneck Sweater", "https://example.com/sweater", "Size M, forest green", false},
		{"Hardcover Cookbook", "", "Any vegetarian baking book", true},
		{"Insulated Travel Mug", "https://example.com/mug", "", false},
	}
	bobItems := []struct {
		title string
		url   string
		notes string
		hp    bool
	}{
		{"Mechanical Keyboard", "https://example.com/keyboard", "Tactile switches", true},
		{"Desk Lamp", "https://example.com/lamp", "Warm white LED", false},
		{"Cozy Throw Blanket", "", "Plaid or charcoal gray", false},
		{"Board Game Expansion", "https://example.com/board-game", "Base game edition", true},
	}

	if err := ensureSeedItems(ctx, st, adminUser.ID, adminList.ID, adminItems); err != nil {
		return fmt.Errorf("seed admin items: %w", err)
	}
	if err := ensureSeedItems(ctx, st, bobUser.ID, bobList.ID, bobItems); err != nil {
		return fmt.Errorf("seed bob items: %w", err)
	}

	if err := st.GrantViewAccess(ctx, bobUser.ID, adminList.InviteToken); err != nil {
		return fmt.Errorf("grant bob access to admin list: %w", err)
	}
	if err := st.GrantViewAccess(ctx, adminUser.ID, bobList.InviteToken); err != nil {
		return fmt.Errorf("grant admin access to bob list: %w", err)
	}
	return nil
}

func ensureSeedUser(ctx context.Context, st store.Store, username, password string) (store.User, error) {
	u, err := st.GetUserByUsername(ctx, username)
	if err == nil {
		return u, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return store.User{}, err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return store.User{}, err
	}
	return st.CreateUser(ctx, username, hash)
}

func ensureSeedItems(ctx context.Context, st store.Store, ownerID, listID string, items []struct {
	title string
	url   string
	notes string
	hp    bool
}) error {
	view, err := st.GetOwnerListView(ctx, ownerID, listID)
	if err != nil {
		return err
	}
	if len(view.Items) > 0 {
		return nil
	}
	for _, it := range items {
		if _, err := st.AddItem(ctx, ownerID, listID, it.title, it.url, it.notes, it.hp); err != nil {
			return err
		}
	}
	return nil
}
