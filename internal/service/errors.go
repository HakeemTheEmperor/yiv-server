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
// 400 validation, ErrConflict → 409 conflict. The *f helpers wrap a
// client-facing message while still matching errors.Is against the sentinel.
var (
	ErrNotFound   = errors.New("not found")
	ErrForbidden  = errors.New("forbidden")
	ErrValidation = errors.New("validation")
	ErrConflict   = errors.New("conflict")
)

// validationf builds a validation error carrying a client-facing message while
// still matching errors.Is(err, ErrValidation).
func validationf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrValidation, fmt.Sprintf(format, args...))
}

// conflictf builds a conflict error (e.g. a write to a sealed edition) carrying
// a client-facing message while still matching errors.Is(err, ErrConflict).
func conflictf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrConflict, fmt.Sprintf(format, args...))
}
