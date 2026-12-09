package control

// From ownmail internal/control/errors.go (main), adapted: OwnBridge's
// kinds; the {name} filling of internal/textcode is inlined (fill).

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ownlabs-dev/ownbridge/internal/store"
)

// Kind tells callers what went wrong without string matching.
type Kind int

const (
	// Internal is everything that is not the caller's fault (the zero value,
	// so unclassified errors land here).
	Internal Kind = iota
	// NotFound: the thing does not exist, or the actor may not see it.
	NotFound
	// Invalid: bad input.
	Invalid
	// Conflict: the request is fine but cannot be done in the current state
	// (slug taken, set up already, the space cannot be deleted).
	Conflict
	// Forbidden: the actor is known but may not do this.
	Forbidden
	// Unauthenticated: nobody is signed in, or the credentials are wrong.
	Unauthenticated
	// Throttled: too many attempts or messages; try again later.
	Throttled
	// Unavailable: an outside server (the account's mail server) could not
	// be reached or failed on its side, or a part of OwnBridge is missing.
	Unavailable
	// TooLarge: something is over a limit.
	TooLarge
)

func (k Kind) String() string {
	switch k {
	case NotFound:
		return "not found"
	case Invalid:
		return "invalid"
	case Conflict:
		return "conflict"
	case Forbidden:
		return "forbidden"
	case Unauthenticated:
		return "unauthenticated"
	case Throttled:
		return "throttled"
	case Unavailable:
		return "unavailable"
	case TooLarge:
		return "too large"
	}
	return "internal"
}

// Error is the error type of every Service method.
type Error struct {
	Kind Kind
	// Msg is meant to be shown to people as it is (English); for Internal
	// errors it may contain details, so front doors must not forward it.
	Msg string
	Err error // underlying cause, if any
	// Code, when set, tells programs what happened independent of Msg (the
	// API answers it as "code"). With Params, a program can put the
	// message into words itself (the web, in the person's language).
	Code string
	// Params are the named values of the message ({name} in its text).
	Params map[string]string
}

func (e *Error) Error() string { return e.Msg }
func (e *Error) Unwrap() error { return e.Err }

// CodeOf returns the code of err, or "".
func CodeOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// ParamsOf returns the named values of err's message, or nil.
func ParamsOf(err error) map[string]string {
	var e *Error
	if errors.As(err, &e) {
		return e.Params
	}
	return nil
}

// KindOf returns the kind of err, or Internal if it is not an *Error.
func KindOf(err error) Kind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return Internal
}

func newError(kind Kind, err error) *Error {
	return &Error{Kind: kind, Msg: err.Error(), Err: err}
}

func errorf(kind Kind, format string, args ...any) *Error {
	return &Error{Kind: kind, Msg: fmt.Sprintf(format, args...)}
}

// coded is an error with a stable code: text is its English message with
// values as {name}, params the names and values (name, value, …). The web
// words each code in the person's language.
func coded(kind Kind, code, text string, params ...string) *Error {
	msg, m := fill(text, params...)
	return &Error{Kind: kind, Msg: msg, Code: code, Params: m}
}

// fill puts the values into text: params are name, value, name, value, …
// and {name} in text is replaced by the value.
func fill(text string, params ...string) (string, map[string]string) {
	if len(params) == 0 {
		return text, nil
	}
	m := map[string]string{}
	pairs := make([]string, 0, len(params))
	for i := 0; i+1 < len(params); i += 2 {
		m[params[i]] = params[i+1]
		pairs = append(pairs, "{"+params[i]+"}", params[i+1])
	}
	return strings.NewReplacer(pairs...).Replace(text), m
}

// storeError classifies errors of the store.
func storeError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, store.ErrSlugTaken):
		return errSlugTaken
	case errors.Is(err, store.ErrNotFound):
		return newError(NotFound, err)
	case errors.Is(err, store.ErrInvalid):
		return newError(Invalid, err)
	case errors.Is(err, store.ErrConflict):
		return newError(Conflict, err)
	}
	return newError(Internal, err)
}

var errSlugTaken = coded(Conflict, "slug_taken", "this address name is taken by another space; choose another one")
