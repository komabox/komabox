// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Command server runs the Komabox manga torrent aggregation and streaming server.
package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/komabox/komabox/internal/api"
	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/debrid"
	"github.com/komabox/komabox/internal/logging"
	"github.com/komabox/komabox/internal/metadata"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/p2p"
	"github.com/komabox/komabox/internal/reload"
	"github.com/komabox/komabox/internal/storage"
	"github.com/komabox/komabox/internal/store"
	"github.com/komabox/komabox/internal/stream"
	"github.com/komabox/komabox/internal/transfer"
	"github.com/komabox/komabox/internal/version"
	"github.com/komabox/komabox/web"
)

func main() {
	cfg := config.Load()

	logMgr, err := logging.Setup(logging.Options{
		Writer:           os.Stdout,
		Level:            cfg.LogLevel,
		Format:           cfg.LogFormat,
		Color:            cfg.LogColor,
		SensitiveInfo:    cfg.LogSensitiveInfo,
		LogsDir:          cfg.LogsDir(),
		ViewerMaxMB:      cfg.LogViewerMaxMB,
		BufferMaxEntries: cfg.LogBufferMaxEntries,
		Secrets:          cfg.SensitiveSecrets(),
	})
	if err != nil {
		// Fall back to in-memory-only logging if disk log directory cannot be created.
		logMgr, _ = logging.Setup(logging.Options{
			Writer:           os.Stdout,
			Level:            cfg.LogLevel,
			Format:           cfg.LogFormat,
			Color:            cfg.LogColor,
			SensitiveInfo:    cfg.LogSensitiveInfo,
			ViewerMaxMB:      cfg.LogViewerMaxMB,
			BufferMaxEntries: cfg.LogBufferMaxEntries,
			Secrets:          cfg.SensitiveSecrets(),
		})
	}
	defer func() {
		if logMgr != nil {
			_ = logMgr.Close()
		}
	}()

	logger := logging.Module("server")
	logger.Info("starting komabox", "version", version.Version, "commit", version.Commit)
	if err != nil {
		logger.Warn("failed to initialize persistent log store, using memory-only log buffer", "logsDir", cfg.LogsDir(), "err", err)
	}

	if err := os.MkdirAll(cfg.TorrentDir, 0o755); err != nil {
		logging.Fatal(context.Background(), logger, "failed to create torrent cache directory", "dir", cfg.TorrentDir, "err", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(cfg.RepoDir, 0o755); err != nil {
		logging.Fatal(context.Background(), logger, "failed to create repo directory", "dir", cfg.RepoDir, "err", err)
		os.Exit(1)
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		logging.Fatal(context.Background(), logger, "failed to open sqlite store", "db", cfg.DBPath, "err", err)
		os.Exit(1)
	}
	defer func() {
		if err := st.Close(); err != nil {
			logger.Error("failed to close sqlite store", "err", err)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	rt, err := config.NewRuntime(ctx, cfg, st)
	if err != nil {
		logging.Fatal(ctx, logger, "failed to load runtime settings from sqlite", "err", err)
		os.Exit(1)
	}
	cfg = rt.Current()
	if logMgr != nil {
		logMgr.SetLevel(cfg.LogLevel)
		logMgr.SetFormat(cfg.LogFormat)
		logMgr.RegisterSecrets(cfg.SensitiveSecrets()...)
	}

	if err := os.MkdirAll(cfg.DebridCacheDir(), 0o700); err != nil {
		logger.Warn("failed to create debrid cache directory", "dir", cfg.DebridCacheDir(), "err", err)
	}

	httpClient := &http.Client{
		Timeout:   cfg.RequestTimeout,
		Transport: logging.NewHTTPTransport(http.DefaultTransport),
	}
	nyaaHTTPClient := nyaa.NewSafeHTTPClient(httpClient, cfg.AllowPrivateIndexer)
	nyaaClient := nyaa.NewClient(cfg.NyaaURL, cfg.UserAgent, nyaaHTTPClient)
	anilistClient := metadata.NewAniListClient(cfg.AniListURL, cfg.UserAgent, httpClient)

	debridMgr := debrid.NewMultiManager(debrid.BuildClients(cfg, httpClient), st)

	storageMgr := storage.NewManager(cfg, st)

	p2pMgr, err := p2p.NewManager(cfg, st, storageMgr, p2p.Options{DisableNetwork: cfg.P2PDisabled})
	if err != nil {
		logging.Fatal(ctx, logger, "failed to initialize p2p manager", "err", err)
		os.Exit(1)
	}
	defer func() {
		if err := p2pMgr.Close(); err != nil {
			logger.Error("failed to close p2p manager", "err", err)
		}
	}()

	transferMgr := transfer.NewManager(cfg, st, storageMgr, debridMgr, p2pMgr, nyaaClient, httpClient)
	storageMgr.SetController(transferMgr)
	defer func() {
		if err := transferMgr.Close(); err != nil {
			logger.Error("failed to close transfer manager", "err", err)
		}
	}()

	pruneRes, pruneErr := storageMgr.PruneMissing(ctx)
	if pruneErr != nil {
		logger.Warn("startup storage prune failed", "err", pruneErr)
	} else if pruneRes > 0 {
		logger.Info("startup storage prune removed stale records", "pruned", pruneRes)
	}
	if restoreErr := p2pMgr.RestoreTorrents(ctx); restoreErr != nil {
		logger.Warn("failed to restore persisted p2p torrents", "err", restoreErr)
	}
	if err := storageMgr.EnforceStorageLimit(ctx); err != nil {
		logger.Warn("startup storage limit enforcement failed", "err", err)
	}
	maintDone := make(chan struct{})
	go func() {
		defer close(maintDone)
		p2pMgr.RunMaintenance(ctx)
	}()
	defer func() {
		stop()
		<-maintDone
	}()

	catalogSvc := catalog.NewService(st, nyaaClient, anilistClient)
	catalogSvc.SetDebridChecker(debridMgr)
	catalogSvc.SetLocalChecker(transferMgr)

	streamEng := stream.NewEngine(cfg, st, storageMgr, debridMgr, p2pMgr, httpClient)
	streamEng.SetBeforeP2P(func(hash string) {
		transferMgr.StopDebridJob(hash)
	})
	transferMgr.SetOnStop(streamEng.EvictInfoHash)
	if err := streamEng.EnforceDebridCacheLimit(ctx); err != nil {
		logger.Warn("startup debrid cache limit enforcement failed", "err", err)
	}
	defer streamEng.Close()

	reload.Subscribe(rt, reload.Targets{
		Context:  ctx,
		Logs:     logMgr,
		Nyaa:     nyaaClient,
		Debrid:   debridMgr,
		Transfer: transferMgr,
		Storage:  storageMgr,
		Stream:   streamEng,
		HTTP:     httpClient,
	})

	handler := api.NewRouterWithDeps(api.Dependencies{
		Runtime:    rt,
		Store:      st,
		Catalog:    catalogSvc,
		Stream:     streamEng,
		Nyaa:       nyaaClient,
		Metadata:   anilistClient,
		Debrid:     debridMgr,
		Storage:    storageMgr,
		Transfers:  transferMgr,
		Logs:       logMgr,
		HTTPClient: httpClient,
		WebHandler: web.Handler(),
	})

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("komabox server listening",
			"addr", cfg.Addr,
			"logLevel", cfg.LogLevel,
			"logFormat", cfg.LogFormat,
			"logViewerMaxMb", cfg.LogViewerMaxMB,
			"db", cfg.DBPath,
			"nyaaUrl", cfg.NyaaURL,
			"anilistUrl", cfg.AniListURL,
			"storageLimitBytes", cfg.StorageLimitBytes,
			"torrentDir", cfg.TorrentDir,
			"debridEnabled", debridMgr.Enabled(),
			"p2pDisabled", cfg.P2PDisabled,
			"apiAuthEnabled", cfg.APIToken != "",
			"adminDashboardEnabled", cfg.AdminKey != "",
		)
		if cfg.AdminKey == "" {
			logger.Info("admin dashboard is disabled (KOMABOX_ADMIN_KEY is unset); configure settings via .env or set KOMABOX_ADMIN_KEY to enable /admin")
		}
		if cfg.APIToken == "" {
			logger.Warn("client API authentication is disabled (KOMABOX_ACCESS_TOKEN is unset); set KOMABOX_ACCESS_TOKEN before exposing Komabox outside a trusted network")
		}
		if cfg.AdminKey != "" && len(cfg.AdminKey) < 12 {
			logger.Warn("KOMABOX_ADMIN_KEY is shorter than 12 characters; consider using a stronger secret (e.g. openssl rand -hex 16)")
		}
		if cfg.APIToken != "" && len(cfg.APIToken) < 12 {
			logger.Warn("KOMABOX_ACCESS_TOKEN is shorter than 12 characters; consider using a stronger secret (e.g. openssl rand -hex 16)")
		}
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
			logging.Fatal(context.Background(), logger, "server exited with error", "err", err)
			os.Exit(1)
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown failed", "err", err)
	}
}
