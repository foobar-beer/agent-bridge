package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/foobar-beer/agent-bridge/internal/store"
)

func TestWhoAlignsEveryRowAndShowsTheOwnerApart(t *testing.T) {
	seen := time.Date(2026, 1, 1, 12, 0, 0, 0, time.Local)
	var b strings.Builder
	printMembers(&b, []store.MemberStatus{
		{Name: "alpha", Client: "claude", Presence: store.Live, Watcher: store.Live, LastSeen: &seen},
		{Name: "no-session", Presence: store.NoSession, Watcher: store.NoSession, Unread: 12},
		{Name: "owner", Owner: true, Presence: store.NoSession, Watcher: store.NoSession},
		{Name: "zeta", Client: "codex", Presence: store.Unknown, Watcher: store.Unknown, LastSeen: &seen},
	}, "owner")
	want := `NAME        CLIENT  SESSION     WATCHER  UNREAD  LAST SEEN
alpha       claude  live        yes      0       2026-01-01 12:00
no-session  none    none        no       12
zeta        codex   maybe live  maybe    0       2026-01-01 12:00

You: owner, no watcher
`
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}

	b.Reset()
	printMembers(&b, []store.MemberStatus{{Name: "jane", Owner: true, Watcher: store.Live, Unread: 1}}, "alpha")
	if want := "No session has joined yet.\n\nOwner: jane, watcher runs, 1 unread message\n"; b.String() != want {
		t.Errorf("without sessions: got %q, want %q", b.String(), want)
	}
}
