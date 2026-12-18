package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/utkarshjain1338-hub/KIZUKI/internal/domain"
)

// SessionRepo persists StudySession entities in SQLite.
type SessionRepo struct {
	store *Store
}

// NewSessionRepo constructs a SessionRepo backed by Store.
func NewSessionRepo(store *Store) *SessionRepo {
	return &SessionRepo{store: store}
}

// Create inserts a new StudySession.
func (r *SessionRepo) Create(ctx context.Context, s domain.StudySession) error {
	if err := s.Validate(); err != nil {
		return err
	}
	var ended any
	if s.EndedAt != nil {
		ended = s.EndedAt.UTC().UnixMilli()
	}
	var topicID any
	if s.PrimaryTopicID != nil {
		topicID = string(*s.PrimaryTopicID)
	}

	return r.store.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO study_sessions(id, title, status, started_at, last_activity_at, ended_at, active_duration_sec, primary_topic_id, created_mode)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			string(s.ID), s.Title, string(s.Status),
			s.StartedAt.UTC().UnixMilli(), s.LastActivityAt.UTC().UnixMilli(),
			ended, s.ActiveDurationSec, topicID, s.CreatedMode)
		if err != nil {
			return fmt.Errorf("insert study_session: %w", err)
		}
		return nil
	})
}

// GetByID fetches a StudySession by its ID.
func (r *SessionRepo) GetByID(ctx context.Context, id domain.SessionID) (domain.StudySession, error) {
	row := r.store.Reader().QueryRowContext(ctx, `
		SELECT id, title, status, started_at, last_activity_at, ended_at, active_duration_sec, primary_topic_id, created_mode
		FROM study_sessions WHERE id = ?`, string(id))
	return scanSession(row)
}

// GetActive returns the most recently active non-closed session, or domain.ErrNotFound.
func (r *SessionRepo) GetActive(ctx context.Context) (domain.StudySession, error) {
	row := r.store.Reader().QueryRowContext(ctx, `
		SELECT id, title, status, started_at, last_activity_at, ended_at, active_duration_sec, primary_topic_id, created_mode
		FROM study_sessions WHERE status IN ('active', 'paused')
		ORDER BY last_activity_at DESC LIMIT 1`)
	return scanSession(row)
}

// Close marks an active/paused session as closed with an ended_at timestamp.
func (r *SessionRepo) Close(ctx context.Context, id domain.SessionID, endedAt time.Time) error {
	return r.store.WithTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
			UPDATE study_sessions
			SET status = 'closed', ended_at = ?, last_activity_at = ?
			WHERE id = ? AND status <> 'closed'`,
			endedAt.UTC().UnixMilli(), endedAt.UTC().UnixMilli(), string(id))
		if err != nil {
			return fmt.Errorf("close session: %w", err)
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return fmt.Errorf("%w: active session %s", domain.ErrNotFound, id)
		}
		return nil
	})
}

// CloseIdle closes all active sessions whose last_activity_at is older than cutoff.
func (r *SessionRepo) CloseIdle(ctx context.Context, cutoff time.Time) (int, error) {
	var closed int
	err := r.store.WithTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
			UPDATE study_sessions
			SET status = 'closed', ended_at = last_activity_at
			WHERE status = 'active' AND last_activity_at < ?`,
			cutoff.UTC().UnixMilli())
		if err != nil {
			return fmt.Errorf("close idle sessions: %w", err)
		}
		n, _ := res.RowsAffected()
		closed = int(n)
		return nil
	})
	return closed, err
}

// ListBetween returns all sessions whose started_at falls in [start, end).
func (r *SessionRepo) ListBetween(ctx context.Context, start, end time.Time) ([]domain.StudySession, error) {
	rows, err := r.store.Reader().QueryContext(ctx, `
		SELECT id, title, status, started_at, last_activity_at, ended_at, active_duration_sec, primary_topic_id, created_mode
		FROM study_sessions
		WHERE started_at >= ? AND started_at < ?
		ORDER BY started_at ASC`,
		start.UTC().UnixMilli(), end.UTC().UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []domain.StudySession
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanSession(rs rowScanner) (domain.StudySession, error) {
	var (
		s          domain.StudySession
		idStr      string
		statusStr  string
		startedMs  int64
		lastActMs  int64
		endedMs    sql.NullInt64
		topicIDStr sql.NullString
	)
	err := rs.Scan(&idStr, &s.Title, &statusStr, &startedMs, &lastActMs, &endedMs, &s.ActiveDurationSec, &topicIDStr, &s.CreatedMode)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.StudySession{}, domain.ErrNotFound
		}
		return domain.StudySession{}, fmt.Errorf("scan study_session: %w", err)
	}
	s.ID = domain.SessionID(idStr)
	s.Status = domain.SessionStatus(statusStr)
	s.StartedAt = time.UnixMilli(startedMs).UTC()
	s.LastActivityAt = time.UnixMilli(lastActMs).UTC()
	if endedMs.Valid {
		t := time.UnixMilli(endedMs.Int64).UTC()
		s.EndedAt = &t
	}
	if topicIDStr.Valid {
		tid := domain.TopicID(topicIDStr.String)
		s.PrimaryTopicID = &tid
	}
	return s, nil
}
