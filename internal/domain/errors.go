package domain

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

var (
	// ErrNotFound is returned when the requested application does not exist.
	ErrNotFound = errors.New("application not found")

	// ErrValidation is wrapped by every input validation error, so callers can
	// detect them with errors.Is.
	ErrValidation = errors.New("validation failed")

	// ErrConflict is returned when a uniqueness constraint is violated, e.g. a
	// duplicate user email.
	ErrConflict = errors.New("conflict")

	// ErrUnauthorized is returned on invalid credentials or an invalid token.
	ErrUnauthorized = errors.New("unauthorized")
)

// ValidationError carries per-field validation messages. It wraps
// ErrValidation, so errors.Is(err, domain.ErrValidation) keeps working.
type ValidationError struct {
	Fields map[string]string
}

// Error implements the error interface with a deterministic field order.
func (e *ValidationError) Error() string {
	if len(e.Fields) == 0 {
		return ErrValidation.Error()
	}

	names := make([]string, 0, len(e.Fields))
	for name := range e.Fields {
		names = append(names, name)
	}
	sort.Strings(names)

	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, fmt.Sprintf("%s: %s", name, e.Fields[name]))
	}
	return ErrValidation.Error() + ": " + strings.Join(parts, "; ")
}

// Unwrap exposes ErrValidation to errors.Is/errors.As.
func (e *ValidationError) Unwrap() error {
	return ErrValidation
}
