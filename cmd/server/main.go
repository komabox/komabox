// Command server runs the Komabox manga torrent aggregation and streaming server.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/eridil3/komabox/internal/config"
	"github.com/eridil3/komabox/internal/nyaa"
	"github.com/eridil3/komabox/internal/store"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg := config.Load()

	if err := os.MkdirAll(cfg.TorrentDir, 0o755); err != nil {
		logger.Error("failed to create torrent cache directory", "dir", cfg.TorrentDir, "err", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(cfg.RepoDir, 0o755); err != nil {
		logger.Error("failed to create repo directory", "dir", cfg.RepoDir, "err", err)
		os.Exit(1)
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		logger.Error("failed to open sqlite store", "db", cfg.DBPath, "err", err)
		os.Exit(1)
	}
	defer func() {
		if err := st.Close(); err != nil {
			logger.Error("failed to close sqlite store", "err", err)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if settings, err := st.GetAllSettings(ctx); err != nil {
		logger.Warn("failed to load runtime settings from sqlite", "err", err)
	} else {
		cfg = cfg.ApplySettings(settings)
	}

	if cfg.HasPermanentStorage() {
		if err := os.MkdirAll(cfg.PermanentStorageDir, 0o755); err != nil {
			logger.Error("failed to create permanent storage directory", "dir", cfg.PermanentStorageDir, "err", err)
			os.Exit(1)
		}
	}

	httpClient := &http.Client{Timeout: cfg.RequestTimeout}
	_ = nyaa.NewClient(cfg.NyaaURL, cfg.UserAgent, httpClient)

	startedAt := time.Now().UTC()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		dbErr := st.Ping(r.Context())
		status := http.StatusOK
		dbState := "ok"
		if dbErr != nil {
			status = http.StatusServiceUnavailable
			dbState = "error"
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"service":          "komabox",
			"status":           dbState,
			"uptimeSec":        int64(time.Since(startedAt).Seconds()),
			"nyaaUrl":          cfg.NyaaURL,
			"storageTier":      cfg.ActiveStorageTier(),
			"permanentStorage": cfg.HasPermanentStorage(),
		})
	})

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("komabox server listening",
			"addr", cfg.Addr,
			"db", cfg.DBPath,
			"nyaaUrl", cfg.NyaaURL,
			"storageTier", cfg.ActiveStorageTier(),
			"torrentDir", cfg.ActiveTorrentDir(),
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutting down komabox server")
	case err := <-errCh:
		if err != nil {
			logger.Error("server exited with error", "err", err)
			os.Exit(1)
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown failed", "err", err)
	}
}
