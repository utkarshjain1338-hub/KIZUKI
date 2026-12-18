// Command kizukid runs the KIZUKI local background daemon.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/utkarshjain1338-hub/KIZUKI/internal/app"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/config"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/logging"
)

func main() {
	cfg, err := config.LoadDefault(config.Overrides{})
	if err != nil {
		fmt.Fprintf(os.Stderr, "kizukid config error: %v\n", err)
		os.Exit(2)
	}

	logger := logging.New(logging.Options{
		Level:  cfg.Logging.Level,
		Format: cfg.Logging.Format,
		Writer: os.Stderr,
	})

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	daemon, err := app.StartDaemon(sigCtx, cfg, logger)
	if err != nil {
		logger.Error("failed to start kizukid", "err", err)
		os.Exit(1)
	}

	select {
	case <-sigCtx.Done():
	case <-daemon.Done():
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := daemon.Shutdown(shutCtx); err != nil {
		logger.Error("graceful shutdown error", "err", err)
		os.Exit(1)
	}
}
