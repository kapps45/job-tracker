package domain

import "errors"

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
