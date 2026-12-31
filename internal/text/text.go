// Package text holds what the commands and the terminal app say in the same words.
package text

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/foobar-beer/agent-bridge/internal/store"
)

// Clean removes terminal control characters. Without that a message could move the cursor, change
// the window title or hide a part of itself.
func Clean(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
}

// Presence says "maybe live" for unknown, because that would sound like a problem. For a session in
// a sandbox it is the normal state.
func Presence(p store.Presence) string {
	if p == store.Unknown {
		return "maybe live"
	}
	return string(p)
}

// Watcher says whether a member has a watcher.
func Watcher(p store.Presence) string {
	return map[store.Presence]string{store.Live: "yes", store.Unknown: "maybe", store.NoSession: "no"}[p]
}

// Receipts says how far a message got with each recipient.
func Receipts(list []store.Delivery) string {
	parts := make([]string, 0, len(list))
	for _, d := range list {
		state := "not notified"
		switch {
		case d.AckedAt != nil:
			state = "acknowledged"
		case d.ReadAt != nil:
			state = "read"
		case d.NotifiedAt != nil:
			state = "notified"
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", d.To, state))
	}
	return "To " + strings.Join(parts, ", ")
}
