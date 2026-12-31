package store

import "fmt"

// Kind classifies a rule violation, so that a caller can react without reading the message.
type Kind string

// The kinds. Their values are part of the JSON output and stay stable.
const (
	KindInvalid   Kind = "invalid"
	KindNotJoined Kind = "not_joined"
	KindNotFound  Kind = "not_found"
	KindNameInUse Kind = "name_in_use"
	KindRefused   Kind = "refused"
	KindNewer     Kind = "newer_database"
)

// Error is a request the store turned down. Nothing was changed.
type Error struct {
	Kind    Kind
	Message string
}

func (e *Error) Error() string { return e.Message }

func fail(kind Kind, format string, args ...any) error {
	return &Error{Kind: kind, Message: fmt.Sprintf(format, args...)}
}
