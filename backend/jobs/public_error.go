package jobs

import (
	"context"
	"errors"
)

// A job's failure is shown to the person who started it (the importing tray,
// the upload dialog, the detail pane). What went wrong inside — a parser's
// exit status and stderr, an upstream API's response body, a file path on
// the worker — is for the logs and the admin console, never for them.
//
// So a failure reads as one of a few plain sentences unless the code that
// failed says otherwise by wrapping the error with Public: the text given
// there was written to be read by the uploader, and is shown as it is.

// GenericFailure is what a failure says when nothing more specific was
// written for the person who will read it.
const GenericFailure = "Something went wrong on our side. Try again in a moment."

// CancelledFailure is what a job ended by its context's cancellation says.
const CancelledFailure = "Cancelled."

type publicError struct {
	msg   string
	cause error
}

func (e *publicError) Error() string {
	if e.cause == nil {
		return e.msg
	}
	return e.msg + ": " + e.cause.Error()
}

func (e *publicError) Unwrap() error { return e.cause }

// Public marks msg as safe to show the person whose job failed. cause, which
// may be nil, is kept for errors.Is/As and for the logs and admin console,
// and is never shown to them.
func Public(msg string, cause error) error {
	return &publicError{msg: msg, cause: cause}
}

// PublicMessage is the text a failure shows to the person whose job it was:
// the outermost message marked with Public, or a plain generic sentence.
func PublicMessage(err error) string {
	if err == nil {
		return ""
	}
	var pe *publicError
	if errors.As(err, &pe) {
		return pe.msg
	}
	if errors.Is(err, context.Canceled) {
		return CancelledFailure
	}
	return GenericFailure
}

// IsPublic reports whether err carries a message marked with Public.
func IsPublic(err error) bool {
	var pe *publicError
	return errors.As(err, &pe)
}
