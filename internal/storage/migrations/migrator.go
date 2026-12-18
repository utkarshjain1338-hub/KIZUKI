// Package migrations embeds and applies forward-only SQLite schema migrations.
package migrations

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed *.sql
var embeddedSQL embed.FS

// Migration represents a single embedded SQL migration file.
type Migration struct {
	Version  int
	Name     string
	SQL      string
	Checksum string
}

// Load reads and sorts all embedded .sql migrations by numeric version prefix.
func Load() ([]Migration, error) {
	entries, err := fs.ReadDir(embeddedSQL, ".")
	if err != nil {
		return nil, fmt.Errorf("read embedded migrations: %w", err)
	}

	var migrations []Migration
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		parts := strings.SplitN(entry.Name(), "_", 2)
		if len(parts) < 2 {
			return nil, fmt.Errorf("invalid migration filename %q", entry.Name())
		}
		ver, err := strconv.Atoi(parts[0])
		if err != nil || ver <= 0 {
			return nil, fmt.Errorf("invalid migration version in %q: %w", entry.Name(), err)
		}
		raw, err := fs.ReadFile(embeddedSQL, entry.Name())
		if err != nil {
			return nil, fmt.Errorf("read migration %q: %w", entry.Name(), err)
		}
		sum := sha256.Sum256(raw)
		migrations = append(migrations, Migration{
			Version:  ver,
			Name:     entry.Name(),
			SQL:      string(raw),
			Checksum: hex.EncodeToString(sum[:]),
		})
	}

	sort.Slice(migrations, func(i, j int) bool {
		return migrations[i].Version < migrations[j].Version
	})
	for i := 1; i < len(migrations); i++ {
		if migrations[i].Version == migrations[i-1].Version {
			return nil, fmt.Errorf("duplicate migration version %d", migrations[i].Version)
		}
	}
	return migrations, nil
}

// Apply verifies applied migration checksums and runs any pending migrations inside transactions.
// If onBeforeApply is non-nil and pending migrations exist, it is invoked once before applying.
func Apply(ctx context.Context, db *sql.DB, onBeforeApply func() error) (int, error) {
	if _, err := db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			checksum_sha256 TEXT NOT NULL,
			applied_at INTEGER NOT NULL
		);
	`); err != nil {
		return 0, fmt.Errorf("ensure schema_migrations: %w", err)
	}

	migrations, err := Load()
	if err != nil {
		return 0, err
	}

	applied := make(map[int]string)
	rows, err := db.QueryContext(ctx, `SELECT version, checksum_sha256 FROM schema_migrations`)
	if err != nil {
		return 0, fmt.Errorf("query applied migrations: %w", err)
	}
	for rows.Next() {
		var ver int
		var sum string
		if err := rows.Scan(&ver, &sum); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("scan applied migration: %w", err)
		}
		applied[ver] = sum
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, fmt.Errorf("iterate applied migrations: %w", err)
	}
	_ = rows.Close()

	var pending []Migration
	for _, m := range migrations {
		if existingSum, ok := applied[m.Version]; ok {
			if existingSum != m.Checksum {
				return 0, fmt.Errorf("migration %d (%s) checksum mismatch: db=%s embedded=%s",
					m.Version, m.Name, existingSum, m.Checksum)
			}
			continue
		}
		pending = append(pending, m)
	}

	if len(pending) == 0 {
		return 0, nil
	}
	if onBeforeApply != nil && len(applied) > 0 {
		if err := onBeforeApply(); err != nil {
			return 0, fmt.Errorf("pre-migration hook: %w", err)
		}
	}

	for _, m := range pending {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return 0, fmt.Errorf("begin migration %d: %w", m.Version, err)
		}
		if _, err := tx.ExecContext(ctx, m.SQL); err != nil {
			_ = tx.Rollback()
			return 0, fmt.Errorf("exec migration %d (%s): %w", m.Version, m.Name, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO schema_migrations(version, name, checksum_sha256, applied_at) VALUES (?, ?, ?, ?)`,
			m.Version, m.Name, m.Checksum, time.Now().UTC().UnixMilli()); err != nil {
			_ = tx.Rollback()
			return 0, fmt.Errorf("record migration %d: %w", m.Version, err)
		}
		if err := tx.Commit(); err != nil {
			return 0, fmt.Errorf("commit migration %d: %w", m.Version, err)
		}
	}
	return len(pending), nil
}
