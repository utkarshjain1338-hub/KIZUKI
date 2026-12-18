// Package sqlite implements KIZUKI's SQLite persistence layer using modernc.org/sqlite.
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/utkarshjain1338-hub/KIZUKI/internal/domain"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/storage/migrations"
	_ "modernc.org/sqlite"
)

// Store owns the single writer pool and bounded reader pool for a SQLite database.
type Store struct {
	dbPath string
	writer *sql.DB
	reader *sql.DB
}

// Options configures SQLite pool sizing and timeouts.
type Options struct {
	DBPath        string
	BusyTimeoutMS int
	MaxReaders    int
}

// Open initializes the SQLite writer and reader pools, verifies PRAGMAs on every connection,
// and runs embedded forward-only migrations (with pre-migration backup if upgrading).
func Open(ctx context.Context, opts Options) (*Store, error) {
	if strings.TrimSpace(opts.DBPath) == "" {
		return nil, fmt.Errorf("%w: db path is required", domain.ErrValidation)
	}
	if opts.BusyTimeoutMS <= 0 {
		opts.BusyTimeoutMS = 5000
	}
	if opts.MaxReaders <= 0 {
		opts.MaxReaders = 4
	}

	writerDSN := buildDSN(opts.DBPath, opts.BusyTimeoutMS, false)
	writer, err := sql.Open("sqlite", writerDSN)
	if err != nil {
		return nil, fmt.Errorf("open writer pool: %w", err)
	}
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)

	if err := verifyConnectionPragmas(ctx, writer, opts.BusyTimeoutMS, false); err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("verify writer pragmas: %w", err)
	}

	backupHook := func() error {
		return createPreMigrationBackup(ctx, writer, opts.DBPath)
	}
	if _, err := migrations.Apply(ctx, writer, backupHook); err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("apply migrations: %w", err)
	}

	readerDSN := buildDSN(opts.DBPath, opts.BusyTimeoutMS, true)
	reader, err := sql.Open("sqlite", readerDSN)
	if err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("open reader pool: %w", err)
	}
	reader.SetMaxOpenConns(opts.MaxReaders)
	reader.SetMaxIdleConns(opts.MaxReaders)

	if err := verifyConnectionPragmas(ctx, reader, opts.BusyTimeoutMS, true); err != nil {
		_ = reader.Close()
		_ = writer.Close()
		return nil, fmt.Errorf("verify reader pragmas: %w", err)
	}

	return &Store{
		dbPath: opts.DBPath,
		writer: writer,
		reader: reader,
	}, nil
}

func buildDSN(dbPath string, busyTimeoutMS int, readOnly bool) string {
	q := url.Values{}
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "foreign_keys(ON)")
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", busyTimeoutMS))
	q.Add("_pragma", "temp_store(MEMORY)")
	q.Add("_pragma", "secure_delete(ON)")
	if readOnly {
		q.Add("_pragma", "query_only(ON)")
	}
	u := url.URL{
		Scheme:   "file",
		Path:     dbPath,
		RawQuery: q.Encode(),
	}
	return u.String()
}

func verifyConnectionPragmas(ctx context.Context, db *sql.DB, expectedBusyMS int, readOnly bool) error {
	var journalMode string
	if err := db.QueryRowContext(ctx, `PRAGMA journal_mode;`).Scan(&journalMode); err != nil {
		return fmt.Errorf("query journal_mode: %w", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		return fmt.Errorf("expected journal_mode=wal, got %q", journalMode)
	}

	var fk int
	if err := db.QueryRowContext(ctx, `PRAGMA foreign_keys;`).Scan(&fk); err != nil {
		return fmt.Errorf("query foreign_keys: %w", err)
	}
	if fk != 1 {
		return fmt.Errorf("expected foreign_keys=1, got %d", fk)
	}

	var busy int
	if err := db.QueryRowContext(ctx, `PRAGMA busy_timeout;`).Scan(&busy); err != nil {
		return fmt.Errorf("query busy_timeout: %w", err)
	}
	if busy != expectedBusyMS {
		return fmt.Errorf("expected busy_timeout=%d, got %d", expectedBusyMS, busy)
	}

	if readOnly {
		var qo int
		if err := db.QueryRowContext(ctx, `PRAGMA query_only;`).Scan(&qo); err != nil {
			return fmt.Errorf("query query_only: %w", err)
		}
		if qo != 1 {
			return fmt.Errorf("expected query_only=1 on reader, got %d", qo)
		}
	}
	return nil
}

func createPreMigrationBackup(ctx context.Context, db *sql.DB, dbPath string) error {
	backupDir := filepath.Join(filepath.Dir(dbPath), "backups")
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return err
	}
	backupPath := filepath.Join(backupDir, fmt.Sprintf("kizuki-pre-mig-%d.db", time.Now().UTC().Unix()))
	escaped := strings.ReplaceAll(backupPath, "'", "''")
	_, err := db.ExecContext(ctx, fmt.Sprintf("VACUUM INTO '%s';", escaped))
	return err
}

// Writer returns the serialized single-writer *sql.DB handle.
func (s *Store) Writer() *sql.DB { return s.writer }

// Reader returns the read-only *sql.DB pool.
func (s *Store) Reader() *sql.DB { return s.reader }

// WithTx executes fn inside an explicit write transaction on the serialized writer pool.
func (s *Store) WithTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

// Ping verifies database connectivity.
func (s *Store) Ping(ctx context.Context) error {
	var one int
	if err := s.reader.QueryRowContext(ctx, `SELECT 1;`).Scan(&one); err != nil {
		return fmt.Errorf("db ping: %w", err)
	}
	return nil
}

// Close checkpoints WAL passively and closes reader then writer pools.
func (s *Store) Close() error {
	var errs []error
	if s.reader != nil {
		if err := s.reader.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close reader: %w", err))
		}
	}
	if s.writer != nil {
		_, _ = s.writer.Exec(`PRAGMA wal_checkpoint(PASSIVE);`)
		if err := s.writer.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close writer: %w", err))
		}
	}
	if len(errs) > 0 {
		return errs[0]
	}
	return nil
}

// ExportJSON writes a portable JSON snapshot of M1 core tables to destPath (0600).
func (s *Store) ExportJSON(ctx context.Context, destPath string) error {
	rows, err := s.reader.QueryContext(ctx, `
		SELECT id, title, status, started_at, last_activity_at, ended_at, active_duration_sec, created_mode
		FROM study_sessions ORDER BY started_at ASC`)
	if err != nil {
		return fmt.Errorf("export sessions: %w", err)
	}
	defer func() { _ = rows.Close() }()

	type sessionExport struct {
		ID                string `json:"id"`
		Title             string `json:"title"`
		Status            string `json:"status"`
		StartedAt         int64  `json:"started_at"`
		LastActivityAt    int64  `json:"last_activity_at"`
		EndedAt           *int64 `json:"ended_at,omitempty"`
		ActiveDurationSec int    `json:"active_duration_sec"`
		CreatedMode       string `json:"created_mode"`
	}
	var sessions []sessionExport
	for rows.Next() {
		var item sessionExport
		var ended sql.NullInt64
		if err := rows.Scan(&item.ID, &item.Title, &item.Status, &item.StartedAt, &item.LastActivityAt, &ended, &item.ActiveDurationSec, &item.CreatedMode); err != nil {
			return err
		}
		if ended.Valid {
			v := ended.Int64
			item.EndedAt = &v
		}
		sessions = append(sessions, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	payload := map[string]any{
		"exported_at":    time.Now().UTC().Format(time.RFC3339),
		"study_sessions": sessions,
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o700); err != nil {
		return err
	}
	return os.WriteFile(destPath, raw, 0o600)
}

// DeleteScope performs transactional scoped deletion while preserving session duration integrity.
func (s *Store) DeleteScope(ctx context.Context, scope, targetID string) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		switch scope {
		case "session":
			res, err := tx.ExecContext(ctx, `DELETE FROM study_sessions WHERE id = ?`, targetID)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			if n == 0 {
				return fmt.Errorf("%w: session %s", domain.ErrNotFound, targetID)
			}
		case "source":
			// Identify affected sessions before deleting source (which cascades activity_events).
			rows, err := tx.QueryContext(ctx, `SELECT DISTINCT session_id FROM activity_events WHERE source_id = ?`, targetID)
			if err != nil {
				return err
			}
			var sessionIDs []string
			for rows.Next() {
				var sid string
				if err := rows.Scan(&sid); err != nil {
					_ = rows.Close()
					return err
				}
				sessionIDs = append(sessionIDs, sid)
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return err
			}
			_ = rows.Close()

			res, err := tx.ExecContext(ctx, `DELETE FROM sources WHERE id = ?`, targetID)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			if n == 0 {
				return fmt.Errorf("%w: source %s", domain.ErrNotFound, targetID)
			}
			// Recompute active_duration_sec for affected sessions from remaining events.
			for _, sid := range sessionIDs {
				if _, err := tx.ExecContext(ctx, `
					UPDATE study_sessions
					SET active_duration_sec = COALESCE((SELECT SUM(duration_sec) FROM activity_events WHERE session_id = ?), 0)
					WHERE id = ?`, sid, sid); err != nil {
					return err
				}
			}
		case "all":
			for _, tbl := range []string{
				"ai_jobs", "revision_recommendations", "knowledge_gaps",
				"mastery_evidence", "topic_familiarity", "learning_observations",
				"learner_preferences", "user_feedback", "notes_fts",
				"note_versions", "notes", "concept_links", "source_concepts",
				"concepts", "topic_transitions", "activity_events",
				"source_staging", "sources", "study_sessions", "topics", "subjects",
			} {
				if _, err := tx.ExecContext(ctx, fmt.Sprintf("DELETE FROM %s;", tbl)); err != nil {
					return fmt.Errorf("clear %s: %w", tbl, err)
				}
			}
		default:
			return fmt.Errorf("%w: unsupported delete scope %q", domain.ErrValidation, scope)
		}
		return nil
	})
}
