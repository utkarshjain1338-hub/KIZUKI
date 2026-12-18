package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/utkarshjain1338-hub/KIZUKI/internal/app"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/cli"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/config"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/domain"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/logging"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/session"
)

func testConfig(t *testing.T) config.Config {
	t.Helper()
	base := t.TempDir()
	envMap := map[string]string{
		"XDG_CONFIG_HOME": filepath.Join(base, "cfg"),
		"XDG_DATA_HOME":   filepath.Join(base, "data"),
		"XDG_STATE_HOME":  filepath.Join(base, "state"),
		"XDG_RUNTIME_DIR": filepath.Join(base, "run"),
	}
	cfg, err := config.Load(func(k string) string { return envMap[k] }, base, os.Getuid(), config.Overrides{})
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	return cfg
}

func runCLI(ctx context.Context, cfg config.Config, args ...string) (int, string, string) {
	var out, errBuf bytes.Buffer
	code := cli.Run(ctx, cfg, args, &out, &errBuf)
	return code, out.String(), errBuf.String()
}

func TestM1_EndToEndDaemonCLILifecycleAndRestart(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig(t)
	logger := logging.New(logging.Options{Level: "info", Format: "json"})

	// 1. CLI status when daemon is stopped returns ExitUnreachable (3).
	code, _, errOut := runCLI(ctx, cfg, "status")
	if code != cli.ExitUnreachable || !strings.Contains(errOut, "kizukid is not running") {
		t.Fatalf("expected ExitUnreachable with helpful message, got code=%d stderr=%q", code, errOut)
	}

	// 2. init creates 0700 directories.
	if code, _, errOut = runCLI(ctx, cfg, "init"); code != cli.ExitOK {
		t.Fatalf("init failed: code=%d stderr=%q", code, errOut)
	}

	// 3. Start daemon, run session & privacy commands.
	d, err := app.StartDaemon(ctx, cfg, logger)
	if err != nil {
		t.Fatalf("StartDaemon: %v", err)
	}

	if code, out, errOut := runCLI(ctx, cfg, "status"); code != cli.ExitOK || !strings.Contains(out, "running") {
		t.Fatalf("status failed: code=%d out=%q err=%q", code, out, errOut)
	}

	if code, _, errOut := runCLI(ctx, cfg, "session", "start", "--title", "SQLite WAL"); code != cli.ExitOK {
		t.Fatalf("session start failed: code=%d err=%q", code, errOut)
	}

	// Pause blocks new sessions.
	if code, _, _ := runCLI(ctx, cfg, "pause"); code != cli.ExitOK {
		t.Fatalf("pause failed")
	}
	if code, _, _ := runCLI(ctx, cfg, "resume"); code != cli.ExitOK {
		t.Fatalf("resume failed")
	}

	// Privacy test & rules.
	if code, out, errOut := runCLI(ctx, cfg, "privacy", "rules"); code != cli.ExitOK || !strings.Contains(out, "allowlist") {
		t.Fatalf("privacy rules failed: code=%d out=%q err=%q", code, out, errOut)
	}
	if code, out, errOut := runCLI(ctx, cfg, "privacy", "test", "http://127.0.0.1:8080/admin"); code != cli.ExitOK || !strings.Contains(out, "Allowed=false") {
		t.Fatalf("privacy test failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// Delete without --confirm returns ExitConfirmReq (6).
	if code, _, _ := runCLI(ctx, cfg, "delete", "all"); code != cli.ExitConfirmReq {
		t.Fatalf("expected ExitConfirmReq, got %d", code)
	}

	// Graceful shutdown.
	shutCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := d.Shutdown(shutCtx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	// 4. Restart daemon and verify persistent session survived across restart.
	d2, err := app.StartDaemon(ctx, cfg, logger)
	if err != nil {
		t.Fatalf("StartDaemon (restart): %v", err)
	}
	defer func() {
		sCtx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		_ = d2.Shutdown(sCtx)
	}()

	code, out, errOut := runCLI(ctx, cfg, "--json", "today")
	if code != cli.ExitOK {
		t.Fatalf("today after restart failed: code=%d err=%q", code, errOut)
	}
	var sum session.TodaySummary
	if err := json.Unmarshal([]byte(out), &sum); err != nil {
		t.Fatalf("unmarshal today JSON: %v", err)
	}
	if len(sum.Sessions) != 1 || sum.Sessions[0].Title != "SQLite WAL" {
		t.Fatalf("expected persisted session after restart, got %+v", sum.Sessions)
	}

	// Export & stop session.
	exportPath := filepath.Join(t.TempDir(), "export.json")
	if code, _, errOut := runCLI(ctx, cfg, "export", exportPath); code != cli.ExitOK {
		t.Fatalf("export failed: code=%d err=%q", code, errOut)
	}
	if _, err := os.Stat(exportPath); err != nil {
		t.Fatalf("expected export file on disk: %v", err)
	}
	if code, _, errOut := runCLI(ctx, cfg, "session", "stop"); code != cli.ExitOK {
		t.Fatalf("session stop failed: code=%d err=%q", code, errOut)
	}
}

func TestM1_SymlinkRuntimeDirRejected(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig(t)
	logger := logging.New(logging.Options{Level: "info", Format: "json"})

	evilTarget := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(cfg.Paths.RuntimeDir), 0o700); err != nil {
		t.Fatalf("mkdir parent: %v", err)
	}
	if err := os.Symlink(evilTarget, cfg.Paths.RuntimeDir); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	if _, err := app.StartDaemon(ctx, cfg, logger); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for symlinked runtime dir, got %v", err)
	}
}
