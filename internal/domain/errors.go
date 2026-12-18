package domain

import "errors"

// Sentinel errors for KIZUKI domain and boundary failures.
var (
	ErrNotFound            = errors.New("resource not found")
	ErrPaused              = errors.New("activity collection is paused")
	ErrExcludedURL         = errors.New("url excluded by privacy policy")
	ErrUnauthorized        = errors.New("unauthorized")
	ErrForbidden           = errors.New("forbidden")
	ErrConflict            = errors.New("conflict detected")
	ErrValidation          = errors.New("validation failed")
	ErrProviderUnavailable = errors.New("ai provider unavailable")
	ErrSchemaViolation     = errors.New("schema violation")
)
