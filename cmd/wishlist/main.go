package main

import (
	"context"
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

	ctx := context.Background()
	var st store.Store
	if cfg.UseNeo4j() {
		ns, err := store.NewNeo4jStore(ctx, cfg.Neo4jURI, cfg.Neo4jUser, cfg.Neo4jPass)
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
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		<-sigCh
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
	}()

	log.Printf("wishlist listening on %s (basePath=%s, noEnv=%v)", cfg.ListenAddr, cfg.BasePath, cfg.NoEnv)
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server error: %v", err)
	}
}
