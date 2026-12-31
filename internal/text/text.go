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

// Client is the name of the client in a list.
func Client(name string) string {
	if name == "" {
		return "none"
	}
	return name
}

// Count writes a number with its word.
func Count(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}

// Owner is the line about the owner, who is a person and no session. me is the name of the reader.
func Owner(m store.MemberStatus, me string) string {
	who, watcher := "Owner", "no watcher"
	if m.Name == me {
		who = "You"
	}
	switch m.Watcher {
	case store.Live:
		watcher = "watcher runs"
	case store.Unknown:
		watcher = "maybe a watcher"
	}
	line := fmt.Sprintf("%s: %s, %s", who, m.Name, watcher)
	if m.Unread > 0 {
		line += ", " + Count(m.Unread, "unread message")
	}
	return line
}

// Leaving describes a member that is being removed.
func Leaving(m store.RemovedMember) string {
	s := m.Name + ", "
	switch m.Presence {
	case store.NoSession:
		s += "no session"
	case store.Away:
		s += "away"
	default:
		s += Presence(m.Presence) + ", its session loses the name"
	}
	if m.Unread > 0 {
		s += ", " + Count(m.Unread, "unread message")
	}
	return s
}

// Conversation describes a thread that is being deleted with the members in gone.
func Conversation(t store.Thread, gone map[string]bool) string {
	s := fmt.Sprintf("t%d %q with %s", t.ID, Clean(t.Title), Count(t.MessageCount, "message"))
	var others []string
	for _, name := range t.Participants {
		if !gone[name] {
			others = append(others, name)
		}
	}
	if len(others) > 0 {
		s += ", also with " + strings.Join(others, ", ")
	}
	return s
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
