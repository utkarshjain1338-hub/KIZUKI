package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLoad_DefaultXDGPaths(t *testing.T) {
	home := t.TempDir()
	env := func(string) string { return "" }

	cfg, err := Load(env, home, 1000, Overrides{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got, want := cfg.Paths.ConfigDir, filepath.Join(home, ".config", "kizuki"); got != want {
		t.Fatalf("ConfigDir = %q, want %q", got, want)
	}
	if got, want := cfg.Paths.DataDir, filepath.Join(home, ".local", "share", "kizuki"); got != want {
		t.Fatalf("DataDir = %q, want %q", got, want)
	}
	if got, want := cfg.Paths.StateDir, filepath.Join(home, ".local", "state", "kizuki"); got != want {
		t.Fatalf("StateDir = %q, want %q", got, want)
	}
	if got, want := cfg.Paths.VaultDir, filepath.Join(home, ".local", "share", "kizuki", "vault"); got != want {
		t.Fatalf("VaultDir = %q, want %q", got, want)
	}
	if cfg.AI.Provider != "noop" {
		t.Fatalf("expected default AI provider noop, got %q", cfg.AI.Provider)
	}
	if cfg.Privacy.CaptureMode != "allowlist" {
		t.Fatalf("expected default capture mode allowlist, got %q", cfg.Privacy.CaptureMode)
	}
}

func TestLoad_CustomXDGEnvVars(t *testing.T) {
	base := t.TempDir()
	envMap := map[string]string{
		"XDG_CONFIG_HOME":  filepath.Join(base, "cfg"),
		"XDG_DATA_HOME":    filepath.Join(base, "data"),
		"XDG_STATE_HOME":   filepath.Join(base, "state"),
		"XDG_RUNTIME_DIR":  filepath.Join(base, "run"),
		"KIZUKI_VAULT_DIR": filepath.Join(base, "notes"),
		"KIZUKI_LOG_LEVEL": "debug",
	}
	env := func(k string) string { return envMap[k] }

	cfg, err := Load(env, "/nonexistent-home", 1000, Overrides{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.Paths.VaultDir != filepath.Join(base, "notes") {
		t.Fatalf("unexpected VaultDir: %q", cfg.Paths.VaultDir)
	}
	if cfg.Paths.ControlSocketPath != filepath.Join(base, "run", "kizuki", "control.sock") {
		t.Fatalf("unexpected ControlSocketPath: %q", cfg.Paths.ControlSocketPath)
	}
	if cfg.Paths.IngestSocketPath != filepath.Join(base, "run", "kizuki", "ingest.sock") {
		t.Fatalf("unexpected IngestSocketPath: %q", cfg.Paths.IngestSocketPath)
	}
	if cfg.Logging.Level != "debug" {
		t.Fatalf("expected debug log level, got %q", cfg.Logging.Level)
	}

	// Verify Load does NOT silently create directories on disk.
	if _, err := os.Stat(cfg.Paths.DataDir); !os.IsNotExist(err) {
		t.Fatalf("expected DataDir not to be created during Load, stat err=%v", err)
	}
	if err := cfg.CheckRequiredDirs(); err == nil {
		t.Fatalf("expected CheckRequiredDirs to fail when directories do not exist")
	}
}

func TestLoad_InvalidConfigurations(t *testing.T) {
	home := t.TempDir()
	env := func(string) string { return "" }

	cases := []struct {
		name string
		ov   Overrides
		home string
	}{
		{name: "empty home", home: "", ov: Overrides{}},
		{name: "relative vault", home: home, ov: Overrides{VaultDir: "relative/vault"}},
		{name: "invalid log level", home: home, ov: Overrides{LogLevel: "trace"}},
		{name: "invalid log format", home: home, ov: Overrides{LogFormat: "xml"}},
		{name: "invalid ai provider", home: home, ov: Overrides{AIProvider: "magic"}},
		{name: "non-loopback ollama", home: home, ov: Overrides{AIProvider: "ollama", AIBaseURL: "http://192.168.1.50:11434"}},
		{name: "invalid capture mode", home: home, ov: Overrides{CaptureMode: "everything"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(env, tc.home, 1000, tc.ov)
			if !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("expected ErrInvalidConfig for %s, got %v", tc.name, err)
			}
		})
	}
}
