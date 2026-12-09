package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"

	"xamt-bot/internal/config"
	"xamt-bot/internal/handlers"
	"xamt-bot/internal/httpapi"
	"xamt-bot/internal/nomio"
	"xamt-bot/internal/runtime"
	"xamt-bot/internal/store"
	"xamt-bot/internal/worker"
	"xamt-bot/internal/xamtclient"
)

func main() {
	if len(os.Args) < 2 {
		runServe()
		return
	}

	switch os.Args[1] {
	case "serve":
		runServe()
	case "register":
		runRegister(os.Args[2:])
	case "migrate":
		runMigrate(os.Args[2:])
	case "prune":
		runPrune()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q (expected: serve | register | migrate | prune)\n", os.Args[1])
		os.Exit(1)
	}
}

func runServe() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg, err := config.Load()
	if err != nil {
		logger.Error("config error", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := store.NewPool(ctx, cfg.DatabaseURL, cfg.PoolSize)
	if err != nil {
		logger.Error("database connect failed", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	botStore := store.NewBotStore(pool)
	eventStore := store.NewEventStore(pool)
	auditStore := store.NewAuditStore(pool)

	client := xamtclient.New(cfg.XamtBaseURL, cfg.XamtTimeout, auditStore, logger)
	registry := runtime.NewRegistry(map[string]runtime.Handler{
		"echo":           handlers.NewEcho(client),
		nomio.HandlerKey: handlers.NewNomioReview(client),
	})
	processor := runtime.NewProcessor(botStore, eventStore, auditStore, registry, logger)
	workerPool := worker.NewPool(eventStore, processor, cfg.WorkerConcurrency, cfg.WorkerPollInterval, logger)

	nomioSvc := nomio.NewService(
		botStore,
		cfg.NomioServiceKeyID,
		cfg.NomioServiceSecret,
		cfg.NomioServiceKeys,
		cfg.WebhookTimestampTolerance,
	)
	webhookHandler := httpapi.NewWebhookHandler(botStore, eventStore, nomioSvc, cfg.WebhookTimestampTolerance, logger)
	opsHandler := httpapi.NewOpsHandler(botStore, eventStore, auditStore)
	router := httpapi.NewRouter(webhookHandler, opsHandler, cfg.OpsToken, logger)

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		workerPool.Run(ctx)
	}()

	if cfg.PruneEnabled {
		pruneStore := store.NewPruneStore(pool)
		pruner := worker.NewPruner(pruneStore, cfg.PruneInterval, store.PruneOptions{
			EventRetention:    cfg.PruneEventRetention,
			LogRetention:      cfg.PruneLogRetention,
			OutboundRetention: cfg.PruneOutboundRetention,
			BatchSize:         cfg.PruneBatchSize,
		}, logger)

		wg.Add(1)
		go func() {
			defer wg.Done()
			pruner.Run(ctx)
		}()
	}

	go func() {
		logger.Info("xamt-bot listening", "addr", srv.Addr, "worker_concurrency", cfg.WorkerConcurrency)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server failed", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down gracefully")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	wg.Wait()
	logger.Info("shutdown complete")
}

func runPrune() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	pool, err := store.NewPool(ctx, cfg.DatabaseURL, 2)
	if err != nil {
		fmt.Fprintf(os.Stderr, "db error: %v\n", err)
		os.Exit(1)
	}
	defer pool.Close()

	pruner := worker.NewPruner(store.NewPruneStore(pool), cfg.PruneInterval, store.PruneOptions{
		EventRetention:    cfg.PruneEventRetention,
		LogRetention:      cfg.PruneLogRetention,
		OutboundRetention: cfg.PruneOutboundRetention,
		BatchSize:         cfg.PruneBatchSize,
	}, logger)

	stats, err := pruner.RunOnce(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "prune failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Pruned: execution_logs=%d event_inbox=%d outbound_requests=%d\n",
		stats.ExecutionLogsDeleted, stats.EventsDeleted, stats.OutboundRequestsDeleted)
}

func runMigrate(args []string) {
	fs := flag.NewFlagSet("migrate", flag.ExitOnError)
	path := fs.String("file", "migrations/001_init.sql", "Path to SQL migration file")
	_ = fs.Parse(args)

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := store.NewPool(ctx, cfg.DatabaseURL, 2)
	if err != nil {
		fmt.Fprintf(os.Stderr, "db error: %v\n", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := store.RunMigrationFile(ctx, pool, *path); err != nil {
		fmt.Fprintf(os.Stderr, "migration failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("Migration applied successfully.")
}

func runRegister(args []string) {
	fs := flag.NewFlagSet("register", flag.ExitOnError)
	externalBotID := fs.String("external-bot-id", "", "External Bot UUID")
	name := fs.String("name", "", "Bot display name")
	handlerKey := fs.String("handler", "", "Handler key (echo | nomio_review)")
	signingSecret := fs.String("signing-secret", "", "Webhook signing secret")
	apiToken := fs.String("api-token", "", "Xamt Bot API bearer token")
	status := fs.String("status", "", "Bot status (active | disabled)")
	channelID := fs.String("channel-id", "", "Default Xamt channel UUID")
	_ = fs.Parse(args)

	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })

	if strings.TrimSpace(*externalBotID) == "" ||
		strings.TrimSpace(*name) == "" ||
		strings.TrimSpace(*signingSecret) == "" ||
		strings.TrimSpace(*apiToken) == "" {
		fmt.Fprintln(os.Stderr, "missing required options: --external-bot-id, --name, --signing-secret, --api-token")
		os.Exit(1)
	}

	extUUID, err := uuid.Parse(strings.TrimSpace(*externalBotID))
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid --external-bot-id UUID: %v\n", err)
		os.Exit(1)
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pool, err := store.NewPool(ctx, cfg.DatabaseURL, 2)
	if err != nil {
		fmt.Fprintf(os.Stderr, "db error: %v\n", err)
		os.Exit(1)
	}
	defer pool.Close()

	botStore := store.NewBotStore(pool)
	existing, err := botStore.GetByExternalID(ctx, extUUID.String())
	if err != nil {
		fmt.Fprintf(os.Stderr, "lookup error: %v\n", err)
		os.Exit(1)
	}

	botCfg := map[string]any{}
	if existing != nil && existing.Config != nil {
		for k, v := range existing.Config {
			botCfg[k] = v
		}
	}
	if visited["channel-id"] {
		if strings.TrimSpace(*channelID) == "" {
			delete(botCfg, "default_channel_id")
		} else {
			botCfg["default_channel_id"] = strings.TrimSpace(*channelID)
		}
	}

	resolvedHandler := strings.TrimSpace(*handlerKey)
	if resolvedHandler == "" {
		if existing != nil && existing.HandlerKey != "" {
			resolvedHandler = existing.HandlerKey
		} else {
			resolvedHandler = "echo"
		}
	}

	resolvedStatus := strings.TrimSpace(*status)
	if resolvedStatus == "" {
		if existing != nil && existing.Status != "" {
			resolvedStatus = existing.Status
		} else {
			resolvedStatus = "active"
		}
	}

	inst, err := botStore.Upsert(ctx, store.UpsertBotInput{
		ExternalBotID: extUUID,
		Name:          strings.TrimSpace(*name),
		HandlerKey:    resolvedHandler,
		Status:        resolvedStatus,
		Config:        botCfg,
		SigningSecret: strings.TrimSpace(*signingSecret),
		APIToken:      strings.TrimSpace(*apiToken),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to register bot: %v\n", err)
		os.Exit(1)
	}

	defaultCh, _ := inst.Config["default_channel_id"].(string)
	if defaultCh == "" {
		defaultCh = "-"
	}
	fmt.Printf(
		"Registered bot instance:\n  id=%s\n  external_bot_id=%s\n  handler=%s\n  status=%s\n  default_channel_id=%s\n  webhook_path=/webhooks/xamt/%s\n",
		inst.ID, inst.ExternalBotID, inst.HandlerKey, inst.Status, defaultCh, inst.ExternalBotID,
	)
}
