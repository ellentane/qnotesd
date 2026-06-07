package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/ellentane/qnotesd/internal/classify"
	"github.com/ellentane/qnotesd/internal/config"
	"github.com/ellentane/qnotesd/internal/ingest"
	"github.com/ellentane/qnotesd/internal/notify"
	"github.com/ellentane/qnotesd/internal/store"
)

func runMigrate(ctx context.Context, stdout io.Writer, args []string) error {
	configPath, rest, err := parseGlobal(args)
	if err != nil {
		return err
	}
	if len(rest) != 0 {
		return fmt.Errorf("unexpected arguments: %v", rest)
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, store.DBConfig{Path: cfg.Database.ExpandedPath})
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		return err
	}
	version, err := st.CurrentSchemaVersion(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "migrated %s to version %d\n", st.Path(), version)
	return nil
}

func runDaemon(ctx context.Context, stderr io.Writer, args []string) error {
	configPath, rest, err := parseGlobal(args)
	if err != nil {
		return err
	}
	if len(rest) != 0 {
		return fmt.Errorf("unexpected arguments: %v", rest)
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, store.DBConfig{Path: cfg.Database.ExpandedPath})
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger := log.New(stderr, "", log.LstdFlags|log.LUTC)
	logger.Printf("component=daemon event=start capture_path=%q db_path=%q", cfg.Capture.ExpandedTodoPath, cfg.Database.ExpandedPath)
	startClassifier(ctx, logger, st, cfg)
	startNotifications(ctx, logger, st, cfg)
	return ingest.Watcher{Store: st, Config: cfg.Capture, Logger: logger}.Run(ctx)
}

func startClassifier(ctx context.Context, logger *log.Logger, st *store.Store, cfg config.Config) {
	secrets, err := config.LoadSecrets(cfg.EnvPath)
	if err != nil {
		if !os.IsNotExist(err) {
			logger.Printf("component=classify event=env_load_failed severity=warn error=%q", err)
		}
		return
	}
	if secrets.OpenRouterAPIKey == "" {
		return
	}
	worker := classify.Worker{
		Store:   st,
		Logger:  logger,
		Timeout: cfg.Classifier.TimeoutDuration,
		Client: classify.OpenRouterClient{
			APIKey: secrets.OpenRouterAPIKey,
			Model:  cfg.Classifier.Model,
		},
	}
	go func() {
		if err := worker.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Printf("component=classify event=worker_stopped severity=warn error=%q", err)
		}
	}()
}

func startNotifications(ctx context.Context, logger *log.Logger, st *store.Store, cfg config.Config) {
	if !cfg.Notifications.Enabled {
		return
	}
	scheduler := notify.Scheduler{
		Store:        st,
		Logger:       logger,
		PollInterval: cfg.Notifications.PollIntervalDuration,
	}
	go func() {
		if err := scheduler.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Printf("component=notify event=scheduler_stopped severity=warn error=%q", err)
		}
	}()
}
