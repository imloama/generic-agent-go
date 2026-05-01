package agent

import "errors"

var (
	// ErrRetryable indicates a transient error that can be retried.
	ErrRetryable = errors.New("retryable error")
	// ErrFatal indicates an unrecoverable error.
	ErrFatal = errors.New("fatal error")
	// ErrContextOverflow indicates the context window has exceeded limits.
	ErrContextOverflow = errors.New("context window overflow")
)
