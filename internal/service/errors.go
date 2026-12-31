// Package service holds YIV's business rules and transaction orchestration
// (decisions/0009). Each service declares a narrow Store interface listing only
// the methods it uses ("accept interfaces, return structs"), enforces
// ownership, computes derived state, and wraps compound writes in one
// transaction via the store's WithTx. The web layer maps the domain errors
// below to the HTTP error envelope.
package service

import (
	"errors"
	"fmt"
)

// Domain errors, defined once. The web layer maps them to codes + statuses:
// ErrNotFound → 404 not_found, ErrForbidden → 403 forbidden, ErrValidation →
// 400 validation, ErrConflict → 409 conflict, ErrSealed → 409 sealed. The *f
// helpers wrap a client-facing message while still matching errors.Is against
// the sentinel.
var (
	ErrNotFound   = errors.New("not found")
	ErrForbidden  = errors.New("forbidden")
	ErrValidation = errors.New("validation")
	ErrConflict   = errors.New("conflict")
	ErrSealed     = errors.New("sealed")
	// GitHub sync (v1.5): ErrNeedsReconnect → 409 needs_reconnect (no live
	// connection, or GitHub rejected the token); ErrCooldown → 429 cooldown
	// (synced too recently). Mapped to HTTP in the web layer (decisions/0017).
	ErrNeedsReconnect = errors.New("needs_reconnect")
	ErrCooldown       = errors.New("cooldown")
)

// validationf builds a validation error carrying a client-facing message while
// still matching errors.Is(err, ErrValidation).
func validationf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrValidation, fmt.Sprintf(format, args...))
}

// conflictf builds a conflict error (e.g. creating an edition that already
// exists) carrying a client-facing message while matching errors.Is(err,
// ErrConflict).
func conflictf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrConflict, fmt.Sprintf(format, args...))
}

// forbiddenf builds a forbidden error (e.g. a bulk selection naming a row that
// is not the user's) carrying a client-facing message while matching
// errors.Is(err, ErrForbidden).
func forbiddenf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrForbidden, fmt.Sprintf(format, args...))
}

// sealedf builds a sealed-edition error (a plan write after the year froze)
// carrying a client-facing message while matching errors.Is(err, ErrSealed).
func sealedf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrSealed, fmt.Sprintf(format, args...))
}

// reconnectf builds a needs-reconnect error carrying a client-facing message
// while matching errors.Is(err, ErrNeedsReconnect).
func reconnectf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrNeedsReconnect, fmt.Sprintf(format, args...))
}

// cooldownf builds a cooldown error carrying a client-facing message while
// matching errors.Is(err, ErrCooldown).
func cooldownf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrCooldown, fmt.Sprintf(format, args...))
}
