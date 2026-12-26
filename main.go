package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/openilink/openilink-hub/internal/api"
	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/bot"
	"github.com/openilink/openilink-hub/internal/config"
	"github.com/openilink/openilink-hub/internal/daemon"
	"github.com/openilink/openilink-hub/internal/push"
	"github.com/openilink/openilink-hub/internal/sink"
	"github.com/openilink/openilink-hub/internal/storage"
	"github.com/openilink/openilink-hub/internal/store/sqlite"

	// Register providers
	_ "github.com/openilink/openilink-hub/internal/provider/ilink"
)

// Set by goreleaser ldflags.
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version":
			fmt.Printf("webot %s (%s, %s)\n", version, commit, date)
			return
		case "install":
			listen := ":9800"
			if len(os.Args) > 2 {
				listen = os.Args[2]
			}
			if err := daemon.Install(listen, config.DataDir()); err != nil {
				fmt.Fprintf(os.Stderr, "install failed: %v\n", err)
				os.Exit(1)
			}
			return
		case "uninstall":
			if err := daemon.Uninstall(); err != nil {
				fmt.Fprintf(os.Stderr, "uninstall failed: %v\n", err)
				os.Exit(1)
			}
			return
		}
	}

	cfg := config.Parse()

	if err := config.EnsureDataDir(); err != nil {
		slog.Error("create data directory failed", "err", err)
		os.Exit(1)
	}

	// Database (SQLite v2)
	s, err := sqlite.Open(cfg.DBPath)
	if err != nil {
		slog.Error("database open failed", "err", err)
		os.Exit(1)
	}
	defer s.Close()

	// Seed built-in skills (ai-control, ai-chat)
	if err := s.SeedBuiltinSkills(); err != nil {
		slog.Error("seed builtin skills failed", "err", err)
	}

	// WebAuthn
	wa, err := webauthn.New(&webauthn.Config{
		RPDisplayName: cfg.RPName,
		RPID:          cfg.RPID,
		RPOrigins:     []string{cfg.RPOrigin},
	})
	if err != nil {
		slog.Error("webauthn init failed", "err", err)
		os.Exit(1)
	}

	// Server components
	srv := &api.Server{
		Store:        s,
		WebAuthn:     wa,
		SessionStore: auth.NewSessionStore(),
		Config:       cfg,
		Version:      version,
	}

	// Storage (optional): S3 > local FS > proxy fallback
	var objStore storage.Store
	if cfg.StorageEndpoint != "" {
		publicURL := cfg.StoragePublicURL
		if publicURL == "" {
			publicURL = cfg.RPOrigin + "/api/v1/media"
		}
		objStore, err = storage.NewS3(storage.S3Config{
			Endpoint:  cfg.StorageEndpoint,
			AccessKey: cfg.StorageAccessKey,
			SecretKey: cfg.StorageSecretKey,
			Bucket:    cfg.StorageBucket,
			UseSSL:    cfg.StorageSSL,
			PublicURL: publicURL,
		})
		if err != nil {
			slog.Error("storage init failed (s3)", "err", err)
			os.Exit(1)
		}
		slog.Info("storage connected (s3)", "endpoint", cfg.StorageEndpoint, "bucket", cfg.StorageBucket)
	} else if cfg.StoragePath != "" {
		objStore, err = storage.NewFS(cfg.StoragePath, cfg.RPOrigin+"/api/v1/media")
		if err != nil {
			slog.Error("storage init failed (fs)", "err", err)
			os.Exit(1)
		}
		slog.Info("storage connected (fs)", "dir", cfg.StoragePath)
	} else {
		slog.Info("storage not configured, media will use CDN proxy")
	}
	if objStore != nil {
		srv.ObjectStore = objStore
	}

	aiSink := &sink.AI{Store: s, Storage: objStore}
	mgr := bot.NewManager(s, aiSink, objStore, cfg.RPOrigin)
	aiSink.BotManager = mgr
	srv.BotManager = mgr
	srv.PushHub = push.NewHub()
	mgr.SetPushHub(srv.PushHub)

	if err := srv.SetupAIControl(); err != nil {
		slog.Error("AI control initialization failed", "err", err)
		os.Exit(1)
	}
	srv.SetupSkillHub()

	// Start all saved bots
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	mgr.StartAll(ctx)
	var workers sync.WaitGroup
	workers.Go(func() { srv.RunAIControlWorker(ctx) })
	workers.Go(func() { srv.RunScheduleWorker(ctx) })
	workers.Go(func() { srv.RunRuleWorker(ctx) })
	workers.Go(func() { srv.RunWorkflowWorker(ctx) })
	workers.Go(func() { srv.RunWebhookWorker(ctx) })
	workers.Go(func() { srv.RunSendWorker(ctx) })
	workersDone := make(chan struct{})
	go func() {
		workers.Wait()
		close(workersDone)
	}()

	// Periodic cleanup
	go func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				auth.CleanExpiredSessions(s)
			}
		}
	}()

	// HTTP server
	httpSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		slog.Info("shutting down...")
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer shutCancel()
		if err := httpSrv.Shutdown(shutCtx); err != nil {
			slog.Warn("HTTP shutdown deadline exceeded", "err", err)
		}
		select {
		case <-workersDone:
		case <-shutCtx.Done():
			slog.Warn("background workers did not stop before the shutdown deadline")
		}
		mgr.StopAll()
	}()

	fmt.Printf("webot %s (%s, %s) running at %s\n", version, commit, date, cfg.RPOrigin)
	fmt.Printf("Data: %s\n", config.DataDir())
	if err := httpSrv.ListenAndServe(); err != http.ErrServerClosed {
		slog.Error("server error", "err", err)
		os.Exit(1)
	}
	<-shutdownDone
}
