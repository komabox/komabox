// Command server runs the Komabox manga torrent aggregation and streaming server.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/eridil3/komabox/internal/api"
	"github.com/eridil3/komabox/internal/catalog"
	"github.com/eridil3/komabox/internal/config"
	"github.com/eridil3/komabox/internal/debrid"
	"github.com/eridil3/komabox/internal/metadata"
	"github.com/eridil3/komabox/internal/nyaa"
	"github.com/eridil3/komabox/internal/p2p"
	"github.com/eridil3/komabox/internal/store"
	"github.com/eridil3/komabox/internal/stream"
	"github.com/eridil3/komabox/web"
)

func main() {
	logLevel := parseLogLevel(os.Getenv("KOMABOX_LOG_LEVEL"))
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel}))
	slog.SetDefault(logger)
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
	nyaaClient := nyaa.NewClient(cfg.NyaaURL, cfg.UserAgent, httpClient)
	anilistClient := metadata.NewAniListClient(cfg.AniListURL, cfg.UserAgent, httpClient)

	torboxClient := debrid.NewTorBoxClient(cfg.TorBoxURL, cfg.TorBoxAPIKey, cfg.UserAgent, httpClient)
	debridMgr := debrid.NewManager(torboxClient, st)

	p2pMgr, err := p2p.NewManager(cfg, st, p2p.Options{})
	if err != nil {
		logger.Error("failed to initialize p2p manager", "err", err)
		os.Exit(1)
	}
	defer func() {
		if err := p2pMgr.Close(); err != nil {
			logger.Error("failed to close p2p manager", "err", err)
		}
	}()

	if cfg.HasPermanentStorage() {
		scanRes, scanErr := p2pMgr.ScanPermanentStorage(ctx)
		if scanErr != nil {
			logger.Warn("permanent storage initial scan failed", "err", scanErr)
		} else {
			logger.Info("permanent storage scanned", "torrents", scanRes.ScannedTorrents, "adopted", scanRes.AdoptedEntries)
		}
	}
	if restoreErr := p2pMgr.RestoreTorrents(ctx); restoreErr != nil {
		logger.Warn("failed to restore persisted p2p torrents", "err", restoreErr)
	}
	go p2pMgr.RunMaintenance(ctx)

	catalogSvc := catalog.NewService(st, nyaaClient, anilistClient)
	catalogSvc.SetDebridChecker(debridMgr)
	catalogSvc.SetLocalChecker(p2pMgr)

	streamEng := stream.NewEngine(cfg, st, debridMgr, p2pMgr, httpClient)
	defer streamEng.Close()

	handler := api.NewRouterWithDeps(api.Dependencies{
		Config:     cfg,
		Store:      st,
		Catalog:    catalogSvc,
		Stream:     streamEng,
		Nyaa:       nyaaClient,
		Metadata:   anilistClient,
		Debrid:     debridMgr,
		P2P:        p2pMgr,
		HTTPClient: httpClient,
		WebHandler: web.Handler(),
	})

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("komabox server listening",
			"addr", cfg.Addr,
			"logLevel", logLevel.String(),
			"db", cfg.DBPath,
			"nyaaUrl", cfg.NyaaURL,
			"anilistUrl", cfg.AniListURL,
			"storageTier", cfg.ActiveStorageTier(),
			"torrentDir", cfg.ActiveTorrentDir(),
			"debridEnabled", debridMgr.Enabled(),
			"apiAuthEnabled", cfg.APIToken != "",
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

func parseLogLevel(raw string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
