// Package ipc implements KIZUKI's dual capability-scoped Unix domain socket servers and typed client.
package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/utkarshjain1338-hub/KIZUKI/internal/domain"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/security"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/session"
)

const maxRequestBodyBytes = 1 << 20 // 1 MiB

// ErrorEnvelope is the standard structured error payload returned by kizukid.
type ErrorEnvelope struct {
	Error ErrorDetail `json:"error"`
}

// ErrorDetail describes a structured IPC error.
type ErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}

// HealthResponse is returned by GET /v1/health.
type HealthResponse struct {
	State      string `json:"state"`
	UptimeSec  int64  `json:"uptime_sec"`
	DBOK       bool   `json:"db_ok"`
	AIProvider string `json:"ai_provider"`
}

// PolicyResponse is returned by GET /v1/privacy/policy.
type PolicyResponse struct {
	Paused          bool     `json:"paused"`
	Mode            string   `json:"mode"`
	AllowedDomains  []string `json:"allowed_domains"`
	ExcludedDomains []string `json:"excluded_domains"`
	PolicyVersion   int      `json:"policy_version"`
}

// Dependencies wires the IPC server to M1 domain services.
type Dependencies struct {
	ControlSocketPath string
	IngestSocketPath  string
	Logger            *slog.Logger
	Sessions          *session.Service
	URLPolicy         security.URLPolicy
	PolicySnapshot    PolicyResponse
	AIProviderName    string
	PingDB            func(context.Context) error
	ExportData        func(ctx context.Context, destPath string) error
	DeleteData        func(ctx context.Context, scope, targetID string) error
	OnShutdown        func()
}

// Server hosts the dual control.sock and ingest.sock Unix domain socket HTTP servers.
type Server struct {
	deps       Dependencies
	startedAt  time.Time
	ctrlLn     net.Listener
	ingestLn   net.Listener
	ctrlSrv    *http.Server
	ingestSrv  *http.Server
	shutdownMu sync.Mutex
	closed     bool
}

// Start binds both 0600 Unix domain sockets with SO_PEERCRED verification and starts serving.
func Start(deps Dependencies) (*Server, error) {
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}

	ctrlLn, err := listenSecureUnix(deps.ControlSocketPath)
	if err != nil {
		return nil, fmt.Errorf("bind control.sock: %w", err)
	}
	ingestLn, err := listenSecureUnix(deps.IngestSocketPath)
	if err != nil {
		_ = ctrlLn.Close()
		_ = os.Remove(deps.ControlSocketPath)
		return nil, fmt.Errorf("bind ingest.sock: %w", err)
	}

	s := &Server{
		deps:      deps,
		startedAt: time.Now().UTC(),
		ctrlLn:    ctrlLn,
		ingestLn:  ingestLn,
	}

	s.ctrlSrv = &http.Server{
		Handler:           s.controlMux(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
	}
	s.ingestSrv = &http.Server{
		Handler:           s.ingestMux(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
	}

	go func() {
		if err := s.ctrlSrv.Serve(ctrlLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			deps.Logger.Error("control socket server error", "err", err)
		}
	}()
	go func() {
		if err := s.ingestSrv.Serve(ingestLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			deps.Logger.Error("ingest socket server error", "err", err)
		}
	}()

	return s, nil
}

func listenSecureUnix(sockPath string) (net.Listener, error) {
	// Remove stale socket file if present (never follow symlinks).
	if info, err := os.Lstat(sockPath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: socket path %q must not be a symlink", domain.ErrUnauthorized, sockPath)
		}
		if err := os.Remove(sockPath); err != nil {
			return nil, fmt.Errorf("remove stale socket %q: %w", sockPath, err)
		}
	}

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(sockPath, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(sockPath)
		return nil, fmt.Errorf("chmod 0600 %q: %w", sockPath, err)
	}
	return security.NewPeerCredListener(ln, security.CurrentUID()), nil
}

// Shutdown gracefully stops both HTTP servers and removes socket files.
func (s *Server) Shutdown(ctx context.Context) error {
	s.shutdownMu.Lock()
	if s.closed {
		s.shutdownMu.Unlock()
		return nil
	}
	s.closed = true
	s.shutdownMu.Unlock()

	var errs []error
	if s.ingestSrv != nil {
		if err := s.ingestSrv.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if s.ctrlSrv != nil {
		if err := s.ctrlSrv.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	_ = os.Remove(s.deps.IngestSocketPath)
	_ = os.Remove(s.deps.ControlSocketPath)

	if len(errs) > 0 {
		return errs[0]
	}
	return nil
}

// ingestMux strictly restricts ingest.sock to ingestion/policy capabilities only.
func (s *Server) ingestMux() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/privacy/policy":
			s.handlePrivacyPolicy(w, r)
		default:
			writeError(w, http.StatusForbidden, "forbidden",
				"endpoint not permitted on ingest.sock",
				"use control.sock via kizuki CLI for administrative or query operations")
		}
	})
}

func (s *Server) controlMux() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", s.handleHealth)
	mux.HandleFunc("POST /v1/control/pause", s.handlePause)
	mux.HandleFunc("POST /v1/control/resume", s.handleResume)
	mux.HandleFunc("POST /v1/control/shutdown", s.handleShutdown)
	mux.HandleFunc("GET /v1/sessions/today", s.handleSessionsToday)
	mux.HandleFunc("POST /v1/sessions/start", s.handleSessionStart)
	mux.HandleFunc("POST /v1/sessions/stop", s.handleSessionStop)
	mux.HandleFunc("GET /v1/reports/daily", s.handleDailyReport)
	mux.HandleFunc("GET /v1/privacy/policy", s.handlePrivacyPolicy)
	mux.HandleFunc("POST /v1/privacy/test", s.handlePrivacyTest)
	mux.HandleFunc("POST /v1/data/export", s.handleDataExport)
	mux.HandleFunc("POST /v1/data/delete", s.handleDataDelete)
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	dbOK := s.deps.PingDB(r.Context()) == nil
	state := "running"
	if s.deps.Sessions.IsPaused() {
		state = "paused"
	}
	writeJSON(w, http.StatusOK, HealthResponse{
		State:      state,
		UptimeSec:  int64(time.Since(s.startedAt).Seconds()),
		DBOK:       dbOK,
		AIProvider: s.deps.AIProviderName,
	})
}

func (s *Server) handlePause(w http.ResponseWriter, _ *http.Request) {
	at := s.deps.Sessions.Pause()
	writeJSON(w, http.StatusOK, map[string]any{
		"state":     "paused",
		"paused_at": at.Format(time.RFC3339),
	})
}

func (s *Server) handleResume(w http.ResponseWriter, _ *http.Request) {
	at := s.deps.Sessions.Resume()
	writeJSON(w, http.StatusOK, map[string]any{
		"state":      "running",
		"resumed_at": at.Format(time.RFC3339),
	})
}

func (s *Server) handleShutdown(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"accepted": true})
	if s.deps.OnShutdown != nil {
		go s.deps.OnShutdown()
	}
}

func (s *Server) handleSessionsToday(w http.ResponseWriter, r *http.Request) {
	sum, err := s.deps.Sessions.Today(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to load today summary", "")
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) handleSessionStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title string `json:"title"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), "")
		return
	}
	ses, err := s.deps.Sessions.StartManual(r.Context(), strings.TrimSpace(req.Title))
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrPaused):
			writeError(w, http.StatusConflict, "paused", err.Error(), "run: kizuki resume")
		case errors.Is(err, domain.ErrConflict):
			writeError(w, http.StatusConflict, "session_active", err.Error(), "stop current session first")
		default:
			writeError(w, http.StatusInternalServerError, "internal_error", "failed to start session", "")
		}
		return
	}
	writeJSON(w, http.StatusCreated, ses)
}

func (s *Server) handleSessionStop(w http.ResponseWriter, r *http.Request) {
	ses, err := s.deps.Sessions.StopActive(r.Context())
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "no active session", "")
			return
		}
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to stop session", "")
		return
	}
	writeJSON(w, http.StatusOK, ses)
}

func (s *Server) handleDailyReport(w http.ResponseWriter, r *http.Request) {
	dateStr := strings.TrimSpace(r.URL.Query().Get("date"))
	target := time.Now().UTC()
	if dateStr != "" {
		parsed, err := time.Parse("2006-01-02", dateStr)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_date", "date must be YYYY-MM-DD", "")
			return
		}
		target = parsed
	}
	rep, err := s.deps.Sessions.ReportForDate(r.Context(), target)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to generate report", "")
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handlePrivacyPolicy(w http.ResponseWriter, _ *http.Request) {
	snap := s.deps.PolicySnapshot
	snap.Paused = s.deps.Sessions.IsPaused()
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handlePrivacyTest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL       string `json:"url"`
		Incognito bool   `json:"incognito"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), "")
		return
	}
	if strings.TrimSpace(req.URL) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "url is required", "")
		return
	}
	dec := s.deps.URLPolicy.Evaluate(req.URL, req.Incognito)
	writeJSON(w, http.StatusOK, dec)
}

func (s *Server) handleDataExport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DestPath string `json:"dest_path"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), "")
		return
	}
	if strings.TrimSpace(req.DestPath) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "dest_path is required", "")
		return
	}
	if err := s.deps.ExportData(r.Context(), req.DestPath); err != nil {
		writeError(w, http.StatusInternalServerError, "export_failed", "failed to export data", "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"exported_to": req.DestPath})
}

func (s *Server) handleDataDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Scope    string `json:"scope"`
		TargetID string `json:"target_id"`
		Confirm  bool   `json:"confirm"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), "")
		return
	}
	if !req.Confirm {
		writeError(w, http.StatusBadRequest, "confirmation_required", "deletion requires confirm=true", "pass --confirm")
		return
	}
	if err := s.deps.DeleteData(r.Context(), req.Scope, req.TargetID); err != nil {
		switch {
		case errors.Is(err, domain.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", err.Error(), "")
		case errors.Is(err, domain.ErrValidation):
			writeError(w, http.StatusBadRequest, "validation_error", err.Error(), "")
		default:
			writeError(w, http.StatusInternalServerError, "delete_failed", "failed to delete data", "")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "scope": req.Scope})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("malformed json payload: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg, hint string) {
	writeJSON(w, status, ErrorEnvelope{
		Error: ErrorDetail{
			Code:    code,
			Message: msg,
			Hint:    hint,
		},
	})
}
