package migrations

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestMigrations_ApplyIdempotentAndChecksumTamperDetection(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "mig.db")

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = db.Close() }()

	if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys = ON; PRAGMA journal_mode = WAL;`); err != nil {
		t.Fatalf("pragmas: %v", err)
	}

	n, err := Apply(ctx, db, nil)
	if err != nil {
		t.Fatalf("first Apply: %v", err)
	}
	if n != 1 {
		t.Fatalf("expected 1 applied migration, got %d", n)
	}

	// Second apply should be a no-op.
	n2, err := Apply(ctx, db, nil)
	if err != nil {
		t.Fatalf("second Apply: %v", err)
	}
	if n2 != 0 {
		t.Fatalf("expected 0 pending migrations, got %d", n2)
	}

	// Tamper with recorded checksum and verify Apply fails loudly.
	if _, err := db.ExecContext(ctx, `UPDATE schema_migrations SET checksum_sha256 = 'deadbeef' WHERE version = 1`); err != nil {
		t.Fatalf("tamper checksum: %v", err)
	}
	if _, err := Apply(ctx, db, nil); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum mismatch error, got %v", err)
	}
}
