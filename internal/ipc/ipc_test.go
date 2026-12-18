package ipc

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/utkarshjain1338-hub/KIZUKI/internal/logging"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/security"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/session"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/storage/sqlite"
)

func TestServer_DualSocketCapabilityIsolationAndLifecycle(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	ctrlSock := filepath.Join(dir, "control.sock")
	ingestSock := filepath.Join(dir, "ingest.sock")

	store, err := sqlite.Open(ctx, sqlite.Options{DBPath: filepath.Join(dir, "kizuki.db")})
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	pe, err := security.NewPolicyEngine(security.PolicyConfig{
		Mode:           "allowlist",
		AllowedDomains: []string{"go.dev"},
	})
	if err != nil {
		t.Fatalf("NewPolicyEngine: %v", err)
	}

	srv, err := Start(Dependencies{
		ControlSocketPath: ctrlSock,
		IngestSocketPath:  ingestSock,
		Logger:            logging.New(logging.Options{Level: "info", Format: "json"}),
		Sessions:          session.NewService(sqlite.NewSessionRepo(store), 15*time.Minute),
		URLPolicy:         pe,
		PolicySnapshot: PolicyResponse{
			Mode:           "allowlist",
			AllowedDomains: []string{"go.dev"},
			PolicyVersion:  1,
		},
		AIProviderName: "noop",
		PingDB:         store.Ping,
		ExportData:     store.ExportJSON,
		DeleteData:     store.DeleteScope,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Verify 0600 permissions on both sockets.
	for _, sp := range []string{ctrlSock, ingestSock} {
		info, err := os.Stat(sp)
		if err != nil {
			t.Fatalf("stat %s: %v", sp, err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 on %s, got %o", sp, info.Mode().Perm())
		}
	}

	ctrlClient := NewClient(ctrlSock)
	ingestClient := NewClient(ingestSock)

	// 1. ingest.sock allows GET /v1/privacy/policy...
	var pol PolicyResponse
	if err := ingestClient.DoJSON(ctx, http.MethodGet, "/v1/privacy/policy", nil, &pol); err != nil {
		t.Fatalf("ingest GET /v1/privacy/policy failed: %v", err)
	}
	if pol.Mode != "allowlist" {
		t.Fatalf("unexpected policy mode: %q", pol.Mode)
	}

	// 2. ...but ingest.sock MUST reject control/admin/delete endpoints with 403 Forbidden.
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPost, "/v1/control/shutdown", nil},
		{http.MethodPost, "/v1/data/delete", map[string]any{"scope": "all", "confirm": true}},
		{http.MethodGet, "/v1/sessions/today", nil},
		{http.MethodGet, "/v1/health", nil},
	} {
		err := ingestClient.DoJSON(ctx, tc.method, tc.path, tc.body, nil)
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 Forbidden on ingest.sock %s %s, got %v", tc.method, tc.path, err)
		}
	}

	// 3. control.sock rejects malformed JSON and oversized payloads.
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix/v1/sessions/start", strings.NewReader("{bad json"))
	resp, err := ctrlClient.httpClient.Do(req)
	if err != nil {
		t.Fatalf("malformed request failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request, got %d", resp.StatusCode)
	}

	oversized := bytes.Repeat([]byte("a"), (1<<20)+100)
	reqBig, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix/v1/sessions/start", bytes.NewReader(oversized))
	respBig, err := ctrlClient.httpClient.Do(reqBig)
	if err != nil {
		t.Fatalf("oversized request failed: %v", err)
	}
	_ = respBig.Body.Close()
	if respBig.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on oversized body, got %d", respBig.StatusCode)
	}

	// 4. Graceful shutdown cleans up both socket files.
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	for _, sp := range []string{ctrlSock, ingestSock} {
		if _, err := os.Stat(sp); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be removed on shutdown, err=%v", sp, err)
		}
	}

	// 5. Client reports ErrDaemonUnreachable after shutdown.
	var h HealthResponse
	if err := ctrlClient.DoJSON(ctx, http.MethodGet, "/v1/health", nil, &h); !errors.Is(err, ErrDaemonUnreachable) {
		t.Fatalf("expected ErrDaemonUnreachable, got %v", err)
	}
}
