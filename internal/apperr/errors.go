// Package apperr defines errors shared across layers, so that handlers can
// turn them into HTTP status codes without knowing about GORM or Postgres.
//
// Wrap them to add detail: fmt.Errorf("%w: name is required", apperr.ErrValidation)
package apperr

import "errors"

var (
	ErrNotFound     = errors.New("resource not found")
	ErrValidation   = errors.New("validation failed")
	ErrConflict     = errors.New("conflict")
	ErrUnauthorized = errors.New("unauthorized")
	ErrForbidden    = errors.New("forbidden")
)
