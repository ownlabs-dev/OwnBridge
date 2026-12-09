package jmap

import (
	"errors"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

const requestErrorPrefix = "urn:ietf:params:jmap:error:"

// Request-level error types (RFC 8620 3.6.1), without the
// "urn:ietf:params:jmap:error:" prefix.
const (
	ErrUnknownCapability = "unknownCapability"
	ErrNotJSON           = "notJSON"
	ErrNotRequest        = "notRequest"
	ErrLimit             = "limit"
)

// Method-level error types (RFC 8620 3.6.2, RFC 8621).
const (
	ErrServerUnavailable           = "serverUnavailable"
	ErrServerFail                  = "serverFail"
	ErrServerPartialFail           = "serverPartialFail"
	ErrUnknownMethod               = "unknownMethod"
	ErrInvalidArguments            = "invalidArguments"
	ErrInvalidResultReference      = "invalidResultReference"
	ErrForbidden                   = "forbidden"
	ErrAccountNotFound             = "accountNotFound"
	ErrAccountNotSupportedByMethod = "accountNotSupportedByMethod"
	ErrAccountReadOnly             = "accountReadOnly"
	ErrRequestTooLarge             = "requestTooLarge"
	ErrStateMismatch               = "stateMismatch"
	ErrCannotCalculateChanges      = "cannotCalculateChanges"
	ErrAnchorNotFound              = "anchorNotFound"
	ErrUnsupportedSort             = "unsupportedSort"
	ErrUnsupportedFilter           = "unsupportedFilter"
	ErrTooManyChanges              = "tooManyChanges"
)

// Set error types (RFC 8620 5.3, RFC 8621).
const (
	SetForbidden         = "forbidden"
	SetOverQuota         = "overQuota"
	SetTooLarge          = "tooLarge"
	SetRateLimit         = "rateLimit"
	SetNotFound          = "notFound"
	SetInvalidPatch      = "invalidPatch"
	SetWillDestroy       = "willDestroy"
	SetInvalidProperties = "invalidProperties"
	SetSingleton         = "singleton"
	SetAlreadyExists     = "alreadyExists"
	SetMailboxHasChild   = "mailboxHasChild"
	SetMailboxHasEmail   = "mailboxHasEmail"
	SetBlobNotFound      = "blobNotFound"
	SetTooManyKeywords   = "tooManyKeywords"
	SetTooManyMailboxes  = "tooManyMailboxes"
	SetInvalidEmail      = "invalidEmail"
	SetTooManyRecipients = "tooManyRecipients"
	SetNoRecipients      = "noRecipients"
	SetInvalidRecipients = "invalidRecipients"
	SetForbiddenMailFrom = "forbiddenMailFrom"
	SetForbiddenFrom     = "forbiddenFrom"
	SetForbiddenToSend   = "forbiddenToSend"
)

// RequestError is a refused request (RFC 8620 3.6.1). Detail and Limit
// are cleaned server text.
type RequestError struct {
	Type   string // ErrLimit, ErrNotJSON, …
	Status int
	Limit  string // which limit, for ErrLimit
	Detail string
}

func (e *RequestError) Error() string {
	s := "jmap request refused: " + e.Type
	if e.Limit != "" {
		s += " (" + e.Limit + ")"
	}
	if e.Detail != "" {
		s += ": " + e.Detail
	}
	return s
}

// Unwrap gives the stable code of the refusal, so remote.Code and
// remote.Result work on it.
func (e *RequestError) Unwrap() error {
	code := remote.CodeProtocol
	if e.Type == ErrLimit {
		code = remote.CodeTooLarge
	}
	return &remote.Error{Code: code, Detail: e.Error()}
}

// MethodError is an "error" answer to one method call (RFC 8620 3.6.2).
// Description is cleaned server text.
type MethodError struct {
	Method      string // the method that was called
	Type        string // ErrInvalidArguments, ErrStateMismatch, …
	Description string
}

func (e *MethodError) Error() string {
	s := "jmap " + e.Method + ": " + e.Type
	if e.Description != "" {
		s += ": " + e.Description
	}
	return s
}

// SetError is the failure of one object in a /set or /import (RFC 8620
// 5.3). Description is cleaned server text; Properties names the
// properties at fault for SetInvalidProperties.
type SetError struct {
	Type        string   `json:"type"`
	Description string   `json:"description,omitempty"`
	Properties  []string `json:"properties,omitempty"`
	// ExistingID is the id of the existing Email of SetAlreadyExists.
	ExistingID string `json:"existingId,omitempty"`
}

func (e *SetError) Error() string {
	s := "jmap: " + e.Type
	if len(e.Properties) > 0 {
		s += " ("
		for i, p := range e.Properties {
			if i > 0 {
				s += ", "
			}
			s += p
		}
		s += ")"
	}
	if e.Description != "" {
		s += ": " + e.Description
	}
	return s
}

func (e *SetError) clean(secrets []string) {
	e.Type = remote.Clean(e.Type)
	e.Description = remote.Clean(e.Description, secrets...)
	if len(e.Properties) > 20 {
		e.Properties = e.Properties[:20]
	}
	for i, p := range e.Properties {
		e.Properties[i] = remote.Clean(p)
	}
	e.ExistingID = remote.Clean(e.ExistingID)
}

// IsType tells whether err is a MethodError, SetError or RequestError of
// the given type.
func IsType(err error, typ string) bool {
	var me *MethodError
	if errors.As(err, &me) {
		return me.Type == typ
	}
	var se *SetError
	if errors.As(err, &se) {
		return se.Type == typ
	}
	var re *RequestError
	if errors.As(err, &re) {
		return re.Type == typ
	}
	return false
}
