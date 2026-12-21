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
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/m41den/deepwell/internal/api"
	"github.com/m41den/deepwell/internal/auth"
	"github.com/m41den/deepwell/internal/classifier"
	"github.com/m41den/deepwell/internal/config"
	"github.com/m41den/deepwell/internal/crypto"
	"github.com/m41den/deepwell/internal/db"
	"github.com/m41den/deepwell/internal/events"
	"github.com/m41den/deepwell/internal/hfapi"
	"github.com/m41den/deepwell/internal/mirror"
	"github.com/m41den/deepwell/internal/pullthrough"
	"github.com/m41den/deepwell/internal/scheduler"
	"github.com/m41den/deepwell/internal/store"
	"github.com/m41den/deepwell/internal/upstream"
	"github.com/m41den/deepwell/internal/web"
)

// Version is set at build time via -ldflags "-X main.Version=...".
var Version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Printf("deepwell %s\n", Version)
		return
	}

	configPath := flag.String("config", "", "optional path to deepwell.yaml configuration file")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("deepwell %s\n", Version)
		return
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	if err := run(*configPath, logger); err != nil {
		logger.Error("deepwell exited with error", "error", err)
		os.Exit(1)
	}
}

func run(configPath string, logger *slog.Logger) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return fmt.Errorf("create data directory %q: %w", cfg.DataDir, err)
	}
	if err := os.MkdirAll(cfg.StagingDir(), 0o755); err != nil {
		return fmt.Errorf("create staging directory %q: %w", cfg.StagingDir(), err)
	}

	vault, err := crypto.NewVault(cfg.DataDir, cfg.EncryptionKey)
	if err != nil {
		return fmt.Errorf("init crypto vault: %w", err)
	}

	database, err := db.Open(cfg.DBPath())
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() {
		if closeErr := database.Close(); closeErr != nil {
			logger.Warn("close database error", "error", closeErr)
		}
	}()

	rootCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	authSvc := auth.NewService(database, vault)
	if err := authSvc.EnsureEnvAdmin(rootCtx, cfg.AdminUser, cfg.AdminPassword); err != nil {
		return fmt.Errorf("bootstrap env admin: %w", err)
	}

	blobStore, err := store.New(cfg.Storage)
	if err != nil {
		return fmt.Errorf("init blob store (%s): %w", cfg.Storage.Type, err)
	}

	upstreamClient := upstream.NewHTTPClient(upstream.Options{
		ConfigProvider: func(ctx context.Context) (string, string, error) {
			return database.GetUpstreamCredentials(ctx, vault)
		},
	})

	fileClassifier := classifier.New()
	eventHub := events.NewHub()

	mirrorSvc := mirror.NewService(
		database,
		vault,
		blobStore,
		upstreamClient,
		fileClassifier,
		eventHub,
		cfg.StagingDir(),
	)

	sched := scheduler.New(database, vault, mirrorSvc)
	if err := sched.Start(rootCtx); err != nil {
		return fmt.Errorf("start scheduler: %w", err)
	}

	resolver := pullthrough.NewResolver(pullthrough.Options{
		DB:         database,
		Vault:      vault,
		Store:      blobStore,
		Upstream:   upstreamClient,
		Classifier: fileClassifier,
		Events:     eventHub,
		SpoolDir:   filepath.Join(cfg.StagingDir(), "pullthrough"),
	})

	hfHandler := hfapi.NewHandler(hfapi.Options{
		DB:       database,
		Vault:    vault,
		Auth:     authSvc,
		Resolver: resolver,
	})

	apiHandler := api.NewHandler(api.Options{
		Config:     cfg,
		DB:         database,
		Vault:      vault,
		Store:      blobStore,
		Upstream:   upstreamClient,
		Classifier: fileClassifier,
		Auth:       authSvc,
		Mirror:     mirrorSvc,
		Scheduler:  sched,
		Events:     eventHub,
	})

	spaHandler := web.NewHandler()

	rootHandler := withRequestLogging(logger, newRootDispatcher(apiHandler, hfHandler, spaHandler))

	srv := &http.Server{
		Addr:              cfg.Server.ListenAddr,
		Handler:           rootHandler,
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("DeepWell server listening",
			"addr", cfg.Server.ListenAddr,
			"storage", cfg.Storage.Type,
			"data_dir", cfg.DataDir,
			"version", Version,
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	var serveErr error
	select {
	case <-rootCtx.Done():
		logger.Info("shutdown signal received; stopping server gracefully")
	case serveErr = <-errCh:
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("http server shutdown error", "error", err)
	}

	sched.Stop()
	mirrorSvc.Shutdown()

	if serveErr != nil {
		return serveErr
	}
	return nil
}

// newRootDispatcher routes incoming HTTP requests with strict precedence:
//  1. /healthz -> management API
//  2. /api/v1 and /api/v1/* -> management API
//  3. /api/whoami-v2, /api/models*, /api/datasets*, and any path containing /resolve/ or /raw/ -> HF Hub API
//  4. Everything else -> embedded React SPA
func newRootDispatcher(apiHandler, hfHandler, spaHandler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		escapedPath := r.URL.EscapedPath()

		switch {
		case escapedPath == "/healthz":
			apiHandler.ServeHTTP(w, r)
		case escapedPath == "/api/v1" || strings.HasPrefix(escapedPath, "/api/v1/"):
			apiHandler.ServeHTTP(w, r)
		case hfapi.IsHFPath(escapedPath):
			hfHandler.ServeHTTP(w, r)
		default:
			spaHandler.ServeHTTP(w, r)
		}
	})
}

type statusCapturingWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (w *statusCapturingWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusCapturingWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += int64(n)
	return n, err
}

func (w *statusCapturingWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusCapturingWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func withRequestLogging(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusCapturingWriter{ResponseWriter: w}

		defer func() {
			if rec := recover(); rec != nil {
				logger.Error("http handler panic recovered",
					"method", r.Method,
					"path", r.URL.Path,
					"panic", rec,
				)
				if sw.status == 0 {
					http.Error(w, "internal server error", http.StatusInternalServerError)
				}
			}
		}()

		next.ServeHTTP(sw, r)

		status := sw.status
		if status == 0 {
			status = http.StatusOK
		}
		path := r.URL.Path
		if path == "/healthz" || path == "/api/v1/events" {
			return
		}
		isAPI := strings.HasPrefix(path, "/api/") || hfapi.IsHFPath(r.URL.EscapedPath())
		dur := time.Since(start).Round(time.Millisecond)
		switch {
		case status >= 500:
			logger.Error("http request failed",
				"method", r.Method,
				"path", path,
				"status", status,
				"duration", dur,
				"bytes", sw.bytes,
			)
		case status >= 400 && isAPI:
			logger.Warn("http client error",
				"method", r.Method,
				"path", path,
				"status", status,
				"duration", dur,
			)
		case isAPI && (r.Method != http.MethodGet || strings.Contains(path, "/resolve/") || strings.Contains(path, "/raw/")):
			logger.Info("http request",
				"method", r.Method,
				"path", path,
				"status", status,
				"duration", dur,
				"bytes", sw.bytes,
			)
		}
	})
}
