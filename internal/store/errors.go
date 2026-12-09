package store

import (
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrNotFound marks a missing row.
	ErrNotFound = errors.New("not found")
	// ErrInvalid marks errors caused by the caller's input.
	ErrInvalid = errors.New("invalid input")
	// ErrConflict marks requests that are fine in themselves but clash with
	// the current data (slug taken, address taken, set up already).
	ErrConflict = errors.New("conflict")
	// ErrSlugTaken is the conflict of a space slug that another space has.
	// It matches ErrConflict.
	ErrSlugTaken = &kindError{ErrConflict, "this address name is taken by another space"}
)

// kindError keeps a human-readable message unchanged while still matching
// one of the sentinel errors above.
type kindError struct {
	kind error
	msg  string
}

func (e *kindError) Error() string        { return e.msg }
func (e *kindError) Is(target error) bool { return target == e.kind || target == error(e) }

func invalidf(format string, args ...any) error {
	return &kindError{ErrInvalid, fmt.Sprintf(format, args...)}
}

func notFoundf(format string, args ...any) error {
	return &kindError{ErrNotFound, fmt.Sprintf(format, args...)}
}

func conflictf(format string, args ...any) error {
	return &kindError{ErrConflict, fmt.Sprintf(format, args...)}
}

// NormalizeEmail is how user addresses and account addresses are stored
// and compared.
func NormalizeEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }
