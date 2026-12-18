// Package app is KIZUKI's sole composition root, wiring configuration, storage,
// security, domain services, and IPC without global mutable state.
package app

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/utkarshjain1338-hub/KIZUKI/internal/config"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/ipc"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/security"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/session"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/storage/sqlite"
)

// Daemon owns the running kizukid subsystems and coordinates graceful shutdown.
type Daemon struct {
	cfg      config.Config
	logger   *slog.Logger
	store    *sqlite.Store
	sessions *session.Service
	ipcSrv   *ipc.Server
	cancelBg context.CancelFunc
	wg       sync.WaitGroup
	doneCh   chan struct{}
	once     sync.Once
}

// StartDaemon validates runtime directories, initializes SQLite + migrations,
// and starts the dual-socket IPC server.
func StartDaemon(ctx context.Context, cfg config.Config, logger *slog.Logger) (*Daemon, error) {
	for _, dir := range []string{
		cfg.Paths.ConfigDir,
		cfg.Paths.DataDir,
		cfg.Paths.StateDir,
		cfg.Paths.RuntimeDir,
		cfg.Paths.VaultDir,
	} {
		if err := security.EnsureSecureDir(dir); err != nil {
			return nil, fmt.Errorf("prepare secure dir %q: %w", dir, err)
		}
	}

	store, err := sqlite.Open(ctx, sqlite.Options{
		DBPath:        cfg.Paths.DBPath,
		BusyTimeoutMS: cfg.Database.BusyTimeoutMS,
		MaxReaders:    cfg.Database.MaxReaders,
	})
	if err != nil {
		return nil, fmt.Errorf("open sqlite store: %w", err)
	}

	pe, err := security.NewPolicyEngine(security.PolicyConfig{
		Mode: cfg.Privacy.CaptureMode,
	})
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("init url policy: %w", err)
	}

	sesSvc := session.NewService(
		sqlite.NewSessionRepo(store),
		time.Duration(cfg.Privacy.IdleTimeoutMins)*time.Minute,
	)

	d := &Daemon{
		cfg:      cfg,
		logger:   logger,
		store:    store,
		sessions: sesSvc,
		doneCh:   make(chan struct{}),
	}

	ipcSrv, err := ipc.Start(ipc.Dependencies{
		ControlSocketPath: cfg.Paths.ControlSocketPath,
		IngestSocketPath:  cfg.Paths.IngestSocketPath,
		Logger:            logger,
		Sessions:          sesSvc,
		URLPolicy:         pe,
		PolicySnapshot: ipc.PolicyResponse{
			Mode:          cfg.Privacy.CaptureMode,
			PolicyVersion: 1,
		},
		AIProviderName: cfg.AI.Provider,
		PingDB:         store.Ping,
		ExportData:     store.ExportJSON,
		DeleteData:     store.DeleteScope,
		OnShutdown:     d.TriggerShutdown,
	})
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("start ipc server: %w", err)
	}
	d.ipcSrv = ipcSrv

	bgCtx, cancelBg := context.WithCancel(context.Background())
	d.cancelBg = cancelBg
	d.wg.Add(1)
	go d.runIdleSweeper(bgCtx)

	logger.Info("kizukid started",
		"ai_provider", cfg.AI.Provider,
		"capture_mode", cfg.Privacy.CaptureMode,
	)
	return d, nil
}

// Done returns a channel closed when Shutdown is requested via IPC.
func (d *Daemon) Done() <-chan struct{} {
	return d.doneCh
}

// TriggerShutdown signals the daemon's main loop to begin graceful shutdown.
func (d *Daemon) TriggerShutdown() {
	d.once.Do(func() {
		close(d.doneCh)
	})
}

func (d *Daemon) runIdleSweeper(ctx context.Context) {
	defer d.wg.Done()
	ticker := time.NewTicker(60 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if n, err := d.sessions.SweepIdle(ctx); err != nil {
				d.logger.Warn("idle session sweep failed", "err", err)
			} else if n > 0 {
				d.logger.Info("closed idle sessions", "count", n)
			}
		}
	}
}

// Shutdown stops background workers, closes IPC sockets, and closes SQLite cleanly.
func (d *Daemon) Shutdown(ctx context.Context) error {
	d.TriggerShutdown()
	if d.cancelBg != nil {
		d.cancelBg()
	}
	d.wg.Wait()

	var firstErr error
	if d.ipcSrv != nil {
		if err := d.ipcSrv.Shutdown(ctx); err != nil {
			firstErr = err
		}
	}
	if d.store != nil {
		if err := d.store.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	d.logger.Info("kizukid stopped cleanly")
	return firstErr
}
