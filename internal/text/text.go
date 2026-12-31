// Package text holds what the commands and the terminal app say in the same words.
package text

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"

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

// Watcher says whether a member has a watcher or is pinged instead.
func Watcher(m store.MemberStatus) string {
	if m.Ping == store.PingActive && m.Watcher == store.NoSession {
		return "ping"
	}
	return map[store.Presence]string{store.Live: "yes", store.Unknown: "maybe", store.NoSession: "no"}[m.Watcher]
}

// PingNotice says what the owner should know about the ping of a member, or nothing. todo is true when
// the owner can set it now.
func PingNotice(m store.MemberStatus) (notice string, todo bool) {
	switch {
	case m.PingProposed:
		return m.Name + " proposed how to wake it. That is not used before the owner confirms it.", true
	case m.Ping == store.PingStopped && m.Presence == store.NoSession:
		return "The ping of " + m.Name + " is stopped, because no session has the name now.", false
	case m.Ping == store.PingStopped:
		return "The ping of " + m.Name + " is stopped, because another session has the name now.", true
	}
	return "", false
}

// Ping tells a sender what became of the ping of a recipient.
func Ping(p store.Ping) string {
	at := ""
	if p.At != nil {
		if at = p.At.Local().Format("15:04"); time.Until(*p.At).Abs() > 12*time.Hour {
			at = p.At.Local().Format("2006-01-02 15:04")
		}
	}
	switch p.State {
	case store.Pinged:
		return fmt.Sprintf("%s was pinged (%s).", p.Member, Clean(p.Detail))
	case store.PingUnanswered:
		return fmt.Sprintf("%s was pinged, but it may not wake up (%s).", p.Member, Clean(p.Detail))
	case store.PingStarted:
		return fmt.Sprintf("A ping for %s is on its way. Its result is not known yet.", p.Member)
	case store.PingScheduled:
		return fmt.Sprintf("The next ping for %s is planned for %s, because the last one was a moment ago. It is left out when %[1]s looks at its inbox before.", p.Member, at)
	case store.PingedBefore:
		return fmt.Sprintf("%s was pinged at %s already and has not looked at its inbox since. It gets no new ping now.", p.Member, at)
	}
	s := fmt.Sprintf("%s could not be pinged: %s. It sees the message at its next inbox check.", p.Member, Clean(p.Detail))
	if at != "" {
		s += " The next try is possible from " + at + "."
	}
	return s
}

// OwnerNotice tells the owner on the desktop about a thread. The title is the only part that an agent
// chooses. It stands in the summary, which a desktop shows as plain text.
func OwnerNotice(n store.OwnerNotice) (summary, body string) {
	title := `"` + ansi.Truncate(Clean(n.Title), 80, "…") + `"`
	body = fmt.Sprintf("t%d with %s", n.ThreadID, strings.Join(n.Others, ", "))
	switch {
	case n.NeedsOwner:
		summary = n.From + " needs you in " + title
	case n.Paused:
		return "Paused: " + title, body + " got too many messages without you. Nobody is woken there until you continue it."
	default:
		summary = n.From + " wrote to you in " + title
	}
	if n.Unread > 0 {
		body += ", " + Count(n.Unread, "unread message")
	}
	if n.Paused {
		body += ", paused"
	}
	return summary, body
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
	if m.Ping != store.PingOff {
		s += ", its ping is deleted for good"
	}
	if m.PingProposed {
		s += ", its proposal for a ping is deleted"
	}
	return s
}

// KeptWithPing says who is away and was left out of a removal. It is empty without anybody.
func KeptWithPing(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return "Away, but kept because a ping still wakes them: " + strings.Join(names, ", ") + "."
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

// Meanwhile says how a removal differs from the one that was shown before.
func Meanwhile(before, after store.Removal) string {
	var news []string
	for _, b := range before.Members {
		if !slices.ContainsFunc(after.Members, func(a store.RemovedMember) bool { return a.Name == b.Name }) {
			news = append(news, b.Name+" came back, got a ping or was removed")
		}
	}
	for _, a := range after.Members {
		i := slices.IndexFunc(before.Members, func(b store.RemovedMember) bool { return a.Name == b.Name })
		switch {
		case i < 0:
			news = append(news, a.Name+" is away too")
			continue
		case before.Members[i].ID != a.ID:
			news = append(news, a.Name+" is a new member with that name")
			continue
		}
		if b := before.Members[i]; b.Presence != a.Presence {
			state := Presence(a.Presence) + " now"
			if a.Presence == store.NoSession {
				state = "without a session now"
			}
			news = append(news, a.Name+" is "+state)
		}
		if b := before.Members[i]; b.Ping != a.Ping || b.PingProposed != a.PingProposed {
			news = append(news, "the ping of "+a.Name+" changed")
		}
		if before.Members[i].Unread != a.Unread {
			news = append(news, fmt.Sprintf("%s has %s now", a.Name, Count(a.Unread, "unread message")))
		}
	}
	for _, b := range before.Threads {
		if !slices.ContainsFunc(after.Threads, func(a store.Thread) bool { return a.ID == b.ID }) {
			news = append(news, fmt.Sprintf("t%d does not belong to it any more", b.ID))
		}
	}
	for _, a := range after.Threads {
		if i := slices.IndexFunc(before.Threads, func(b store.Thread) bool { return a.ID == b.ID }); i < 0 {
			news = append(news, fmt.Sprintf("t%d belongs to it too", a.ID))
		} else if s := MeanwhileIn(before.Threads[i], a); s != "" {
			news = append(news, s)
		}
	}
	return strings.Join(news, ", ")
}

// MeanwhileIn says what happened in a thread since it was shown before.
func MeanwhileIn(before, after store.Thread) string {
	switch n := after.MessageCount - before.MessageCount; {
	case n > 0:
		return fmt.Sprintf("t%d has %s", after.ID, Count(n, "new message"))
	case !slices.Equal(before.Participants, after.Participants):
		return fmt.Sprintf("other members take part in t%d", after.ID)
	}
	return ""
}

// Receipts says how far a message got with each recipient. Nobody knows that for an imported one.
func Receipts(list []store.Delivery) string {
	parts := make([]string, 0, len(list))
	for _, d := range list {
		if store.Imported(d.To) {
			parts = append(parts, d.To)
			continue
		}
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
