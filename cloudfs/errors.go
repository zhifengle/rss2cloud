package cloudfs

import "errors"

var (
	ErrNotFound             = errors.New("cloudfs: not found")
	ErrNotDirectory         = errors.New("cloudfs: not a directory")
	ErrAlreadyExists        = errors.New("cloudfs: already exists")
	ErrInvalidPath          = errors.New("cloudfs: invalid path")
	ErrInvalidName          = errors.New("cloudfs: invalid name")
	ErrAmbiguousPath        = errors.New("cloudfs: ambiguous path")
	ErrUnsupported          = errors.New("cloudfs: unsupported operation")
	ErrRateLimited          = errors.New("cloudfs: rate limited")
	ErrProviderFailure      = errors.New("cloudfs: provider failure")
	ErrAuthRequired         = errors.New("cloudfs: authentication required")
	ErrAuthExpired          = errors.New("cloudfs: authentication expired")
	ErrSessionKicked        = errors.New("cloudfs: session kicked")
	ErrSecurityVerification = errors.New("cloudfs: security verification required")
	ErrMoveConflict         = errors.New("cloudfs: move conflict")
	ErrUploadNothing        = errors.New("cloudfs: upload nothing")
	ErrUploadTooLarge       = errors.New("cloudfs: upload too large")
)

// PartialError wraps an error from a serial batch operation that already
// applied one or more entries before failing.
type PartialError struct {
	Err      error
	FailedAt string
	Applied  []Entry
}

func (e *PartialError) Error() string {
	return e.Err.Error()
}

func (e *PartialError) Unwrap() error {
	return e.Err
}
