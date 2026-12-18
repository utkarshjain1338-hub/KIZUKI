// Package config loads and validates KIZUKI's XDG-compliant configuration without global mutable state.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrInvalidConfig indicates a configuration validation failure.
var ErrInvalidConfig = errors.New("invalid configuration")

// Config holds KIZUKI's resolved runtime configuration.
// Secrets (such as cloud AI API keys) are never stored in Config.
type Config struct {
	Paths    PathsConfig
	Logging  LoggingConfig
	Privacy  PrivacyConfig
	AI       AIConfig
	Database DatabaseConfig
}

// PathsConfig stores resolved XDG directories and file locations.
type PathsConfig struct {
	ConfigDir         string
	DataDir           string
	StateDir          string
	RuntimeDir        string
	VaultDir          string
	DBPath            string
	ControlSocketPath string
	IngestSocketPath  string
}

// LoggingConfig governs structured logging output.
type LoggingConfig struct {
	Level  string // "debug" | "info" | "warn" | "error"
	Format string // "json" | "text"
}

// PrivacyConfig governs capture policy and transient retention.
type PrivacyConfig struct {
	CaptureMode     string // "allowlist" | "denylist"
	StagingTTLDays  int
	IdleTimeoutMins int
}

// AIConfig holds non-secret AI provider selection and limits.
type AIConfig struct {
	Provider          string // "noop" | "ollama" | "openai_compat"
	BaseURL           string
	Model             string
	AllowRemoteOllama bool
	WorkerConcurrency int
	RequestTimeout    time.Duration
}

// DatabaseConfig holds SQLite connection tuning.
type DatabaseConfig struct {
	BusyTimeoutMS int
	MaxReaders    int
}

// Overrides allows callers (e.g. CLI flags or tests) to override defaults without globals.
type Overrides struct {
	VaultDir    string
	LogLevel    string
	LogFormat   string
	AIProvider  string
	AIBaseURL   string
	CaptureMode string
}

// Load resolves configuration from XDG environment variables and optional overrides.
// It never creates directories on disk during loading.
func Load(getenv func(string) string, userHome string, uid int, ov Overrides) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if strings.TrimSpace(userHome) == "" {
		return Config{}, fmt.Errorf("%w: user home directory is empty", ErrInvalidConfig)
	}

	xdgConfig := cleanEnvPath(getenv("XDG_CONFIG_HOME"))
	if xdgConfig == "" {
		xdgConfig = filepath.Join(userHome, ".config")
	}
	xdgData := cleanEnvPath(getenv("XDG_DATA_HOME"))
	if xdgData == "" {
		xdgData = filepath.Join(userHome, ".local", "share")
	}
	xdgState := cleanEnvPath(getenv("XDG_STATE_HOME"))
	if xdgState == "" {
		xdgState = filepath.Join(userHome, ".local", "state")
	}
	xdgRuntime := cleanEnvPath(getenv("XDG_RUNTIME_DIR"))
	if xdgRuntime == "" {
		xdgRuntime = filepath.Join(os.TempDir(), fmt.Sprintf("kizuki-runtime-%d", uid))
	}

	configDir := filepath.Join(xdgConfig, "kizuki")
	dataDir := filepath.Join(xdgData, "kizuki")
	stateDir := filepath.Join(xdgState, "kizuki")
	runtimeDir := filepath.Join(xdgRuntime, "kizuki")

	vaultDir := cleanEnvPath(getenv("KIZUKI_VAULT_DIR"))
	if ov.VaultDir != "" {
		vaultDir = strings.TrimSpace(ov.VaultDir)
	}
	if vaultDir == "" {
		vaultDir = filepath.Join(dataDir, "vault")
	}

	logLevel := strings.ToLower(strings.TrimSpace(getenv("KIZUKI_LOG_LEVEL")))
	if ov.LogLevel != "" {
		logLevel = strings.ToLower(strings.TrimSpace(ov.LogLevel))
	}
	if logLevel == "" {
		logLevel = "info"
	}

	logFormat := strings.ToLower(strings.TrimSpace(getenv("KIZUKI_LOG_FORMAT")))
	if ov.LogFormat != "" {
		logFormat = strings.ToLower(strings.TrimSpace(ov.LogFormat))
	}
	if logFormat == "" {
		logFormat = "json"
	}

	aiProvider := strings.ToLower(strings.TrimSpace(getenv("KIZUKI_AI_PROVIDER")))
	if ov.AIProvider != "" {
		aiProvider = strings.ToLower(strings.TrimSpace(ov.AIProvider))
	}
	if aiProvider == "" {
		aiProvider = "noop"
	}

	aiBaseURL := strings.TrimSpace(getenv("KIZUKI_AI_BASE_URL"))
	if ov.AIBaseURL != "" {
		aiBaseURL = strings.TrimSpace(ov.AIBaseURL)
	}
	if aiProvider == "ollama" && aiBaseURL == "" {
		aiBaseURL = "http://127.0.0.1:11434"
	}

	captureMode := strings.ToLower(strings.TrimSpace(ov.CaptureMode))
	if captureMode == "" {
		captureMode = "allowlist"
	}

	cfg := Config{
		Paths: PathsConfig{
			ConfigDir:         configDir,
			DataDir:           dataDir,
			StateDir:          stateDir,
			RuntimeDir:        runtimeDir,
			VaultDir:          vaultDir,
			DBPath:            filepath.Join(dataDir, "kizuki.db"),
			ControlSocketPath: filepath.Join(runtimeDir, "control.sock"),
			IngestSocketPath:  filepath.Join(runtimeDir, "ingest.sock"),
		},
		Logging: LoggingConfig{
			Level:  logLevel,
			Format: logFormat,
		},
		Privacy: PrivacyConfig{
			CaptureMode:     captureMode,
			StagingTTLDays:  7,
			IdleTimeoutMins: 15,
		},
		AI: AIConfig{
			Provider:          aiProvider,
			BaseURL:           aiBaseURL,
			WorkerConcurrency: 1,
			RequestTimeout:    60 * time.Second,
		},
		Database: DatabaseConfig{
			BusyTimeoutMS: 5000,
			MaxReaders:    4,
		},
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// LoadDefault resolves configuration from the current OS environment and user home directory.
func LoadDefault(ov Overrides) (Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Config{}, fmt.Errorf("%w: resolve home dir: %v", ErrInvalidConfig, err)
	}
	return Load(os.Getenv, home, os.Getuid(), ov)
}

// Validate checks all configuration invariants.
func (c Config) Validate() error {
	paths := []struct {
		name string
		val  string
	}{
		{"config_dir", c.Paths.ConfigDir},
		{"data_dir", c.Paths.DataDir},
		{"state_dir", c.Paths.StateDir},
		{"runtime_dir", c.Paths.RuntimeDir},
		{"vault_dir", c.Paths.VaultDir},
		{"db_path", c.Paths.DBPath},
	}
	for _, p := range paths {
		if !filepath.IsAbs(p.val) {
			return fmt.Errorf("%w: %s must be an absolute path (%q)", ErrInvalidConfig, p.name, p.val)
		}
	}

	switch c.Logging.Level {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("%w: unsupported log level %q", ErrInvalidConfig, c.Logging.Level)
	}

	switch c.Logging.Format {
	case "json", "text":
	default:
		return fmt.Errorf("%w: unsupported log format %q", ErrInvalidConfig, c.Logging.Format)
	}

	switch c.Privacy.CaptureMode {
	case "allowlist", "denylist":
	default:
		return fmt.Errorf("%w: unsupported capture mode %q", ErrInvalidConfig, c.Privacy.CaptureMode)
	}
	if c.Privacy.StagingTTLDays < 1 {
		return fmt.Errorf("%w: staging_ttl_days must be >= 1", ErrInvalidConfig)
	}
	if c.Privacy.IdleTimeoutMins < 1 {
		return fmt.Errorf("%w: idle_timeout_mins must be >= 1", ErrInvalidConfig)
	}

	switch c.AI.Provider {
	case "noop", "ollama", "openai_compat":
	default:
		return fmt.Errorf("%w: unsupported ai provider %q", ErrInvalidConfig, c.AI.Provider)
	}
	if c.AI.Provider == "ollama" && !c.AI.AllowRemoteOllama {
		if err := validateLoopbackURL(c.AI.BaseURL); err != nil {
			return fmt.Errorf("%w: ollama base_url: %v", ErrInvalidConfig, err)
		}
	}
	if c.AI.WorkerConcurrency < 1 {
		return fmt.Errorf("%w: ai worker concurrency must be >= 1", ErrInvalidConfig)
	}
	if c.AI.RequestTimeout <= 0 {
		return fmt.Errorf("%w: ai request timeout must be > 0", ErrInvalidConfig)
	}

	if c.Database.BusyTimeoutMS < 0 || c.Database.MaxReaders < 1 {
		return fmt.Errorf("%w: invalid database pool/timeout settings", ErrInvalidConfig)
	}

	return nil
}

// CheckRequiredDirs verifies whether the primary data and vault directories exist on disk
// without creating them.
func (c Config) CheckRequiredDirs() error {
	for _, dir := range []string{c.Paths.DataDir, c.Paths.VaultDir} {
		info, err := os.Stat(dir)
		if err != nil {
			return fmt.Errorf("directory %q unavailable: %w", dir, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("%w: %q exists but is not a directory", ErrInvalidConfig, dir)
		}
	}
	return nil
}

func cleanEnvPath(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	return filepath.Clean(v)
}

func validateLoopbackURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("invalid scheme %q", u.Scheme)
	}
	host := u.Hostname()
	if host == "localhost" {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("non-loopback host %q rejected when allow_remote_ollama is false", host)
	}
	return nil
}
