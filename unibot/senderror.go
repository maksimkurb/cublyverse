package unibot

import (
	"errors"
	"time"
)

// permanentError marks a failure that a repeat of the same call cannot fix.
type permanentError struct{ err error }

func (e *permanentError) Error() string   { return e.err.Error() }
func (e *permanentError) Unwrap() error   { return e.err }
func (e *permanentError) Permanent() bool { return true }

// PermanentError marks err as permanent, see IsPermanent.
func PermanentError(err error) error {
	if err == nil {
		return nil
	}
	return &permanentError{err: err}
}

// IsPermanent reports that repeating the failed call makes no sense: the
// messenger refused the message or the chat, or the message cannot be rendered.
// Everything else (network, limits, a transport that is not running) may pass.
func IsPermanent(err error) bool {
	var marked interface{ Permanent() bool }
	return errors.As(err, &marked) && marked.Permanent()
}

// RetryAfter is the pause the messenger asked for, or 0.
func RetryAfter(err error) time.Duration {
	var limited interface{ RetryAfter() time.Duration }
	if errors.As(err, &limited) {
		return limited.RetryAfter()
	}
	return 0
}
