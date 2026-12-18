// Package logging provides structured log/slog loggers with strict privacy and secret redaction.
package logging

import (
	"io"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const redactedValue = "[REDACTED]"

// sensitiveKeySubstrings matches attribute or group keys that must never appear unredacted in logs.
var sensitiveKeySubstrings = []string{
	"authorization",
	"api_key",
	"apikey",
	"x-api-key",
	"token",
	"secret",
	"password",
	"credential",
	"raw_url",
	"url",
	"title",
	"content",
	"cleaned_text",
	"extracted_html",
	"raw_html",
	"provider_error",
	"error_body",
	"prompt",
	"body",
}

var httpURLPattern = regexp.MustCompile(`https?://[^\s"'<>]+`)

// Options configures a KIZUKI structured logger.
type Options struct {
	Level  string // "debug" | "info" | "warn" | "error"
	Format string // "json" | "text"
	Writer io.Writer
}

// New constructs a *slog.Logger with UTC timestamps and mandatory privacy redaction.
func New(opts Options) *slog.Logger {
	w := opts.Writer
	if w == nil {
		w = io.Discard
	}

	lvl := parseLevel(opts.Level)
	handlerOpts := &slog.HandlerOptions{
		Level:       lvl,
		ReplaceAttr: redactAttr,
	}

	var h slog.Handler
	if strings.EqualFold(opts.Format, "text") {
		h = slog.NewTextHandler(w, handlerOpts)
	} else {
		h = slog.NewJSONHandler(w, handlerOpts)
	}
	return slog.New(h)
}

func parseLevel(raw string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func hasSensitiveKey(key string) bool {
	keyLower := strings.ToLower(key)
	for _, sub := range sensitiveKeySubstrings {
		if strings.Contains(keyLower, sub) {
			return true
		}
	}
	return false
}

func redactAttr(groups []string, a slog.Attr) slog.Attr {
	if a.Key == slog.TimeKey {
		if t, ok := a.Value.Any().(time.Time); ok {
			return slog.String(slog.TimeKey, t.UTC().Format(time.RFC3339Nano))
		}
	}

	for _, g := range groups {
		if hasSensitiveKey(g) {
			return slog.String(a.Key, redactedValue)
		}
	}
	if hasSensitiveKey(a.Key) {
		return slog.String(a.Key, redactedValue)
	}

	switch a.Value.Kind() {
	case slog.KindString:
		if scrubbed, changed := scrubString(a.Value.String()); changed {
			return slog.String(a.Key, scrubbed)
		}
	case slog.KindAny:
		if err, ok := a.Value.Any().(error); ok && err != nil {
			if scrubbed, changed := scrubString(err.Error()); changed {
				return slog.String(a.Key, scrubbed)
			}
		}
	}
	return a
}

func scrubString(s string) (string, bool) {
	changed := false
	if idx := strings.Index(strings.ToLower(s), "bearer "); idx >= 0 {
		rest := s[idx+len("bearer "):]
		end := strings.IndexAny(rest, " \t\r\n,;\"'")
		if end < 0 {
			s = s[:idx] + "Bearer " + redactedValue
		} else {
			s = s[:idx] + "Bearer " + redactedValue + rest[end:]
		}
		changed = true
	}

	if strings.Contains(s, "http://") || strings.Contains(s, "https://") {
		scrubbed := httpURLPattern.ReplaceAllStringFunc(s, func(raw string) string {
			u, err := url.Parse(raw)
			if err != nil {
				return redactedValue
			}
			if u.RawQuery != "" || u.Fragment != "" {
				u.RawQuery = ""
				u.Fragment = ""
				changed = true
				return u.String() + "?[REDACTED]"
			}
			return raw
		})
		s = scrubbed
	}
	return s, changed
}
