package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/utkarshjain1338-hub/KIZUKI/internal/domain"
)

func TestStore_PerConnectionPragmasAndForeignKeys(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "test.db")

	store, err := Open(ctx, Options{DBPath: dbPath, BusyTimeoutMS: 5000, MaxReaders: 4})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = store.Close() }()

	// Verify all 4 concurrent reader connections have query_only=1 and foreign_keys=1.
	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			conn, err := store.Reader().Conn(ctx)
			if err != nil {
				errCh <- err
				return
			}
			defer func() { _ = conn.Close() }()

			var qo, fk int
			if err := conn.QueryRowContext(ctx, `PRAGMA query_only;`).Scan(&qo); err != nil {
				errCh <- err
				return
			}
			if err := conn.QueryRowContext(ctx, `PRAGMA foreign_keys;`).Scan(&fk); err != nil {
				errCh <- err
				return
			}
			if qo != 1 || fk != 1 {
				errCh <- fmt.Errorf("unexpected reader pragmas: query_only=%d foreign_keys=%d", qo, fk)
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("reader conn pragma check failed: %v", err)
	}

	// Verify foreign key constraint is enforced on writer.
	if err := store.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO activity_events(id, session_id, source_id, event_type, collector, occurred_at) VALUES ('e1', 'missing_ses', 'missing_src', 'page_view', 'cli', 1)`)
		return err
	}); err == nil {
		t.Fatalf("expected foreign key error on missing session/source")
	}
}

func TestSessionRepo_LifecycleAndDeleteIntegrity(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "ses.db")

	store, err := Open(ctx, Options{DBPath: dbPath})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	repo := NewSessionRepo(store)
	now := time.Now().UTC().Truncate(time.Millisecond)

	s := domain.StudySession{
		ID:                "ses_01",
		Title:             "Go Concurrency",
		Status:            domain.SessionActive,
		StartedAt:         now,
		LastActivityAt:    now,
		ActiveDurationSec: 120,
		CreatedMode:       "manual",
	}
	if err := repo.Create(ctx, s); err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := repo.GetActive(ctx)
	if err != nil {
		t.Fatalf("GetActive: %v", err)
	}
	if got.ID != s.ID || got.Title != s.Title {
		t.Fatalf("GetActive mismatch: got %+v", got)
	}

	// Seed a source + event and verify DeleteScope("source") recalculates active_duration_sec.
	if err := store.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO sources(id, kind, canonical_uri, domain, title, first_seen_at, last_seen_at) VALUES ('src_1', 'web', 'https://go.dev', 'go.dev', 'Go', ?, ?)`,
			now.UnixMilli(), now.UnixMilli()); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx,
			`INSERT INTO activity_events(id, session_id, source_id, event_type, collector, occurred_at, duration_sec) VALUES ('evt_1', 'ses_01', 'src_1', 'heartbeat', 'cli', ?, 120)`,
			now.UnixMilli())
		return err
	}); err != nil {
		t.Fatalf("seed source/event: %v", err)
	}

	if err := store.DeleteScope(ctx, "source", "src_1"); err != nil {
		t.Fatalf("DeleteScope(source): %v", err)
	}
	afterDel, err := repo.GetByID(ctx, "ses_01")
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if afterDel.ActiveDurationSec != 0 {
		t.Fatalf("expected active_duration_sec recalculated to 0, got %d", afterDel.ActiveDurationSec)
	}

	if err := repo.Close(ctx, "ses_01", now.Add(5*time.Minute)); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := repo.GetActive(ctx); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after Close, got %v", err)
	}
}
