package session

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/utkarshjain1338-hub/KIZUKI/internal/domain"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/storage/sqlite"
)

func TestService_LifecyclePauseAndIdleSweep(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, sqlite.Options{DBPath: filepath.Join(t.TempDir(), "ses.db")})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	svc := NewService(sqlite.NewSessionRepo(store), 15*time.Minute)
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	svc.nowFn = func() time.Time { return base }

	svc.Pause()
	if !svc.IsPaused() {
		t.Fatalf("expected paused")
	}
	if _, err := svc.StartManual(ctx, "Blocked"); !errors.Is(err, domain.ErrPaused) {
		t.Fatalf("expected ErrPaused while paused, got %v", err)
	}

	svc.Resume()
	ses, err := svc.StartManual(ctx, "Linux IPC")
	if err != nil {
		t.Fatalf("StartManual: %v", err)
	}

	// Second concurrent StartManual should return ErrConflict.
	if _, err := svc.StartManual(ctx, "Duplicate"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}

	today, err := svc.Today(ctx)
	if err != nil {
		t.Fatalf("Today: %v", err)
	}
	if len(today.Sessions) != 1 || today.Sessions[0].ID != ses.ID {
		t.Fatalf("unexpected today sessions: %+v", today.Sessions)
	}

	// Advance clock past idle timeout and sweep.
	svc.nowFn = func() time.Time { return base.Add(20 * time.Minute) }
	closed, err := svc.SweepIdle(ctx)
	if err != nil {
		t.Fatalf("SweepIdle: %v", err)
	}
	if closed != 1 {
		t.Fatalf("expected 1 closed session, got %d", closed)
	}
}
