// Package session manages study session lifecycles, pause state, and daily summaries.
package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/utkarshjain1338-hub/KIZUKI/internal/domain"
)

// Repository defines persistence operations required by the session service.
type Repository interface {
	Create(ctx context.Context, s domain.StudySession) error
	GetByID(ctx context.Context, id domain.SessionID) (domain.StudySession, error)
	GetActive(ctx context.Context) (domain.StudySession, error)
	Close(ctx context.Context, id domain.SessionID, endedAt time.Time) error
	CloseIdle(ctx context.Context, cutoff time.Time) (int, error)
	ListBetween(ctx context.Context, start, end time.Time) ([]domain.StudySession, error)
}

// Service coordinates study sessions and pause/resume state.
type Service struct {
	repo        Repository
	idleTimeout time.Duration
	paused      atomic.Bool
	pausedAt    atomic.Int64 // UTC unix ms
	nowFn       func() time.Time
}

// NewService constructs a session Service.
func NewService(repo Repository, idleTimeout time.Duration) *Service {
	if idleTimeout <= 0 {
		idleTimeout = 15 * time.Minute
	}
	return &Service{
		repo:        repo,
		idleTimeout: idleTimeout,
		nowFn:       func() time.Time { return time.Now().UTC() },
	}
}

// Pause halts activity collection without terminating the daemon.
func (s *Service) Pause() time.Time {
	now := s.nowFn()
	s.paused.Store(true)
	s.pausedAt.Store(now.UnixMilli())
	return now
}

// Resume re-enables activity collection.
func (s *Service) Resume() time.Time {
	now := s.nowFn()
	s.paused.Store(false)
	s.pausedAt.Store(0)
	return now
}

// IsPaused reports whether activity collection is currently paused.
func (s *Service) IsPaused() bool {
	return s.paused.Load()
}

// StartManual starts a new manual study session if none is currently active.
func (s *Service) StartManual(ctx context.Context, title string) (domain.StudySession, error) {
	if s.IsPaused() {
		return domain.StudySession{}, domain.ErrPaused
	}
	existing, err := s.repo.GetActive(ctx)
	if err == nil {
		return existing, fmt.Errorf("%w: active session %s already exists", domain.ErrConflict, existing.ID)
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return domain.StudySession{}, err
	}

	now := s.nowFn()
	ses := domain.StudySession{
		ID:             domain.SessionID(newID("ses")),
		Title:          title,
		Status:         domain.SessionActive,
		StartedAt:      now,
		LastActivityAt: now,
		CreatedMode:    "manual",
	}
	if err := s.repo.Create(ctx, ses); err != nil {
		return domain.StudySession{}, err
	}
	return ses, nil
}

// StopActive closes the currently active session.
func (s *Service) StopActive(ctx context.Context) (domain.StudySession, error) {
	active, err := s.repo.GetActive(ctx)
	if err != nil {
		return domain.StudySession{}, err
	}
	now := s.nowFn()
	if err := s.repo.Close(ctx, active.ID, now); err != nil {
		return domain.StudySession{}, err
	}
	active.Status = domain.SessionClosed
	active.EndedAt = &now
	return active, nil
}

// SweepIdle closes active sessions whose last activity exceeds idleTimeout.
func (s *Service) SweepIdle(ctx context.Context) (int, error) {
	cutoff := s.nowFn().Add(-s.idleTimeout)
	return s.repo.CloseIdle(ctx, cutoff)
}

// TodaySummary summarizes sessions for the current UTC day.
type TodaySummary struct {
	Date           string                `json:"date"`
	TotalActiveSec int                   `json:"total_active_sec"`
	Sessions       []domain.StudySession `json:"sessions"`
}

// Today returns study sessions for today (UTC).
func (s *Service) Today(ctx context.Context) (TodaySummary, error) {
	return s.ReportForDate(ctx, s.nowFn())
}

// ReportForDate returns study sessions for the UTC calendar day of date.
func (s *Service) ReportForDate(ctx context.Context, date time.Time) (TodaySummary, error) {
	d := date.UTC()
	start := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)

	sessions, err := s.repo.ListBetween(ctx, start, end)
	if err != nil {
		return TodaySummary{}, err
	}
	total := 0
	for _, ses := range sessions {
		total += ses.ActiveDurationSec
	}
	return TodaySummary{
		Date:           start.Format("2006-01-02"),
		TotalActiveSec: total,
		Sessions:       sessions,
	}, nil
}

func newID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s_%d_%s", prefix, time.Now().UTC().UnixMilli(), hex.EncodeToString(b[:]))
}
