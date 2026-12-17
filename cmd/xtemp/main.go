// Command xtemp runs the XTemp temporary file hub and its CLI tools.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/moechs/xtemp/internal/cleanup"
	"github.com/moechs/xtemp/internal/config"
	"github.com/moechs/xtemp/internal/httpapi"
	"github.com/moechs/xtemp/internal/repo"
	"github.com/moechs/xtemp/internal/store"
)

func main() {
	os.Exit(runCLI(os.Args[1:], os.Stdout, os.Stderr))
}

func runCLI(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		writeMainHelp(stdout)
		return 0
	}
	switch args[0] {
	case "help", "-h", "--help":
		if len(args) > 1 {
			fmt.Fprintf(stderr, "unexpected arguments: %v\n", args[1:])
			return 2
		}
		writeMainHelp(stdout)
		return 0
	case "version", "--version":
		return runVersion(args[1:], stdout, stderr)
	case "serve":
		if len(args) > 1 {
			if helpRequested(args[1:]) {
				writeServeHelp(stdout)
				return 0
			}
			fmt.Fprintf(stderr, "unexpected arguments: %v\n", args[1:])
			return 2
		}
		return runServe(stderr)
	case "audit":
		return runAudit(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n", args[0])
		writeMainHelp(stderr)
		return 2
	}
}

func writeMainHelp(w io.Writer) {
	fmt.Fprint(w, `xtemp - temporary file sharing service

Usage:
  xtemp <command> [options]

Commands:
  serve     Start the HTTP service and background cleaner
  audit     Inspect audit data and clean reclaimed upload history
            Run "xtemp audit --help" for audit commands
  version   Show version and build information
  help      Show this help message

Run "xtemp serve" to start the service. Use "xtemp version" for build metadata.
`)
}

func writeServeHelp(w io.Writer) {
	fmt.Fprint(w, `Usage: xtemp serve

Start the HTTP service and background cleaner. Configuration is loaded from
XTEMP_* environment variables.
`)
}

func runServe(stderr io.Writer) int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(stderr, "configuration error: %v\n", err)
		return 1
	}
	logger := newLogger(cfg.LogLevel)
	if err := serve(cfg, logger); err != nil {
		logger.Error("fatal error", "error", err)
		return 1
	}
	return 0
}

func newLogger(level string) *slog.Logger {
	var lvl slog.Level
	switch level {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: lvl}))
}

func buildStore(cfg *config.Config) (store.Store, error) {
	switch cfg.StorageType {
	case config.StorageLocal:
		return store.NewLocalStore(cfg.StoragePath, cfg.TmpPath)
	case config.StorageS3, config.StorageR2:
		return store.NewS3Store(store.S3Options{
			Endpoint:        cfg.S3Endpoint,
			Region:          cfg.S3Region,
			AccessKeyID:     cfg.S3AccessKeyID,
			SecretAccessKey: cfg.S3SecretAccessKey,
			Bucket:          cfg.S3BucketName,
			KeyPrefix:       cfg.S3KeyPrefix,
			ForcePathStyle:  cfg.S3ForcePathStyle,
		})
	default:
		return nil, fmt.Errorf("unsupported storage type %q", cfg.StorageType)
	}
}

func serve(cfg *config.Config, logger *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)

	if err := os.MkdirAll(cfg.TmpPath, 0o750); err != nil {
		stop()
		return fmt.Errorf("create temp directory: %w", err)
	}
	r, err := repo.Open(ctx, cfg.DBDriver, cfg.DBDSN)
	if err != nil {
		stop()
		return err
	}

	st, err := buildStore(cfg)
	if err != nil {
		_ = r.Close()
		stop()
		return err
	}

	srv := &http.Server{
		Addr:              cfg.ListenAddr(),
		Handler:           httpapi.New(cfg, r, st, logger),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	settings := cfg.Runtime().Snapshot()
	logger.Info("starting xtemp",
		"version", versionInfo(),
		"commit", commitInfo(),
		"listen_addr", cfg.ListenAddr(),
		"storage_type", cfg.StorageType,
		"db_driver", cfg.DBDriver,
		"max_upload_size", settings.MaxUploadSize,
		"retention_seconds", settings.RetentionSeconds,
		"cleanup_interval_seconds", settings.CleanupIntervalSeconds,
		"proxy_download", settings.ProxyDownload,
		"presign_expiry_seconds", settings.PresignExpirySeconds,
	)

	cleaner := cleanup.New(r, st, cfg, logger)
	var cleanerWG sync.WaitGroup
	cleanerWG.Add(1)
	go func() {
		defer cleanerWG.Done()
		defer func() {
			if rec := recover(); rec != nil {
				logger.Error("cleanup panic", "panic", rec)
			}
		}()
		cleaner.Run(ctx)
	}()
	defer func() {
		stop()
		cleanerWG.Wait()
		_ = r.Close()
	}()

	serveErr := make(chan error, 1)
	go func() {
		err := srv.ListenAndServe()
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		serveErr <- err
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
		stopCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := srv.Shutdown(stopCtx); err != nil {
			logger.Warn("graceful shutdown timed out; closing connections", "error", err)
			_ = srv.Close()
		}
		if err := <-serveErr; err != nil {
			return err
		}
	case err := <-serveErr:
		if err != nil {
			return err
		}
	}
	logger.Info("xtemp stopped")
	return nil
}
